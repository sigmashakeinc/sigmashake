using System.Diagnostics;
using System.Globalization;
using System.Net.Http;
using System.Net.Http.Headers;
using System.Text.Json;
using System.Text.RegularExpressions;
using SigmaShake.Desktop.Core;
using SigmaShake.Desktop.Integration;
using SigmaShake.Desktop.Rpc;
using SigmaShake.Desktop.Ui;

namespace SigmaShake.Desktop.Daemon;

public sealed class DaemonManager
{
    private static readonly int[] DefaultPorts = PortProbe.DefaultPorts;

    private static readonly HttpClient Http = new(new SocketsHttpHandler
    {
        AllowAutoRedirect = false,
        PooledConnectionLifetime = TimeSpan.FromSeconds(2),
    })
    {
        Timeout = Timeout.InfiniteTimeSpan,
    };

    internal const int SpawnReadyAttempts = 150;

    internal Func<string, IEnumerable<string>, IDictionary<string, string>?, string?, string, SpawnResult> SpawnProcess = ProcessRunner.Spawn;
    internal Func<int?, bool> SuperviseChild = JobObject.SuperviseChild;

    internal Func<bool> KeepSessionsActive = static () => false;

    internal Func<bool, bool> SetJobKillOnClose = JobObject.SetKillOnClose;

    internal Func<string, int, bool> RecordOwned = static (_, _) => false;

    internal Func<string, int, bool> OwnedProof = static (_, _) => false;

    internal Func<int, Process?> OpenProcessById = static pid =>
    {
        try { return Process.GetProcessById(pid); }
        catch { return null; }
    };

    internal static DaemonManager CreateForShell() => new()
    {
        KeepSessionsActive = Integration.KeepSessions.IsActive,
        RecordOwned = OwnedProcessRecord.Record,
        OwnedProof = OwnedProcessRecord.Matches,
    };

    private readonly object _ownedLock = new();
    private readonly List<Process> _owned = new();
    private readonly Dictionary<string, Process> _taken = new();

    internal Func<Task<int?>> FindFreePort = PortProbe.FindFreePortAsync;
    internal Func<string?, Task<ScanResult>> ScanPorts;

    private long _startBundledCommitUnix;
    private string? _startSsgPath;
    internal Func<int, Task<bool>> WaitForPort;
    internal Func<string, string?> BundledVersionProbe = SsgPath.BundledSsgVersion;

    internal Func<IReadOnlyList<SsgBinaryResolver.Candidate>> DiscoverReconcileCandidates = SsgBinaryResolver.DiscoverCandidates;

    internal Func<string, string?> ReconcileVersionReader =
        path => SsgBinaryResolver.CachedVersion(path, SsgPath.BundledSsgVersion);

    internal Func<string, SsgBuildInfo> ReconcileBuildInfoReader =
        path => SsgBuildInfo.Cached(path, SsgBuildInfo.Probe);

    internal Func<bool> ReconcileAllowDowngrade =
        () => Environment.GetEnvironmentVariable(SsgBuildInfo.AllowDowngradeEnv) == "1";

    internal Func<string?>? ResolveSsgForRespawn;

    internal string? PickInstalledSsg()
    {
        var best = SsgBinaryResolver.SelectHighestVersion(
            DiscoverReconcileCandidates(), c => ReconcileVersionReader(c.Path));
        return best?.Path ?? SsgPath.ResolveSsgBinary();
    }

    internal string ChooseRespawnPath(string ssgPath)
    {
        string? resolved = null;
        try { resolved = (ResolveSsgForRespawn ?? PickInstalledSsg)(); }
        catch (Exception e) { LogLine($"health-monitor: could not resolve ssg for respawn: {e.Message}"); }
        if (string.IsNullOrEmpty(resolved)
            || string.Equals(resolved, ssgPath, StringComparison.OrdinalIgnoreCase)) return ssgPath;
        try
        {
            if (!File.Exists(ssgPath)) return resolved;
            long resolvedUnix = ReconcileBuildInfoReader(resolved).CommitUnix;
            long capturedUnix = ReconcileBuildInfoReader(ssgPath).CommitUnix;
            if (resolvedUnix > 0 && capturedUnix > 0 && resolvedUnix >= capturedUnix) return resolved;
            LogLine(
                $"health-monitor: respawn keeps {ssgPath} (commitUnix {capturedUnix}), " +
                $"re-resolved {resolved} (commitUnix {resolvedUnix}) is not known to be newer");
        }
        catch (Exception e) { LogLine($"health-monitor: could not compare ssg builds for respawn: {e.Message}"); }
        return ssgPath;
    }

    private string? _lastRefusedDowngradeKey;

    internal Func<int, Task<ServeInfo?>> ProbeServeForReconcile = port => ProbeServeAsync(port);

    internal Func<int, string, Task<bool>> RequestGracefulShutdown =
        (port, operationId) => RequestServeShutdownAsync(port, operationId);

    internal TimeSpan ReconcileActionCooldown = TimeSpan.FromSeconds(30);

    private DateTime? _lastReconcileActionAt;

    internal string? ForeignDashboardVersionWarning { get; private set; }

    internal Func<LifecycleMarker.ReadResult> ReadLifecycleMarker = LifecycleMarker.ReadForAdoptSpawn;

    internal Func<DateTime> Clock = () => DateTime.UtcNow;

    internal int HealthMonitorIntervalMs = 10_000;

    internal RespawnState RespawnState { get; private set; } = RespawnState.Initial;

    internal RespawnState ServeRespawnState { get; private set; } = RespawnState.Initial;

    internal int? ActiveDashboardPort
    {
        get => _activeDashboardPort;
        set
        {
            _activeDashboardPort = value;
            if (value is int p && p > 0)
            {
                LiveDashboardPort.ClearRevoked();
                LiveDashboardPort.Set(p);
            }
            else
            {
                LiveDashboardPort.Clear();
            }
        }
    }

    private int? _activeDashboardPort;

    private void RevokeActivePort(int port)
    {
        _activeDashboardPort = null;
        LiveDashboardPort.Revoke(port);
        try { PortRevoked?.Invoke(port); }
        catch (Exception e) { LogLine($"port-revoked handler failed: {e.Message}"); }
    }

    private int? _adoptedPid;
    private long? _adoptedStartMs;
    private int? _adoptedPort;

    internal void RecordAdopted(int? pid, int port)
    {
        _adoptedPid = pid;
        _adoptedStartMs = pid is { } p ? ServeProof.StartMsOf(p) : null;
        _adoptedPort = port;
    }

    private void ClearAdopted()
    {
        _adoptedPid = null;
        _adoptedStartMs = null;
        _adoptedPort = null;
    }

    internal void TickAdoptedServe()
    {
        if (_adoptedPid is not { } pid || _adoptedPort is not { } port || ActiveDashboardPort != port) return;
        var generation = Volatile.Read(ref _sessionGeneration);

        string? why = null;
        var start = ServeProof.StartMsOf(pid);
        if (start is null)
        {
            why = "the adopted serve is gone (its start time is not readable)";
        }
        else if (_adoptedStartMs is { } adopted && Math.Abs(start.Value - adopted) > ServeProof.StartToleranceMs)
        {
            why = "the pid of the adopted serve was reused (another start time)";
        }
        else
        {
            try
            {
                if (!ServeProof.ListenersOf(port).Contains(pid))
                    why = "the adopted serve no longer holds the listening socket on the port";
            }
            catch
            {
            }
        }

        if (why is null) return;
        if (Volatile.Read(ref _sessionGeneration) != generation || _operatorStopRequested) return;
        LogLine($"health-monitor: {why} - revoking :{port}, no token goes to it");
        ClearAdopted();
        RevokeActivePort(port);
    }

    internal void TickSupervisedServe()
    {
        if (SupervisedServer is not { } proc || ActiveDashboardPort is not { } port) return;
        if (SafeHasExited(proc)) return;
        var generation = Volatile.Read(ref _sessionGeneration);

        IReadOnlySet<int> holders;
        try
        {
            holders = ServeProof.ListenersOf(port);
        }
        catch
        {
            return;
        }

        if (holders.Count == 0 || holders.Contains(proc.Id)) return;
        if (Volatile.Read(ref _sessionGeneration) != generation || _operatorStopRequested) return;
        LogLine(
            $"health-monitor: :{port} is held by another process, not by our ssg serve PID={proc.Id} - " +
            "revoking the port, no token goes to it");
        RevokeActivePort(port);
    }

    internal event Action<int>? PortRevoked;

    private int _sessionGeneration;

    private int NextSession() => Interlocked.Increment(ref _sessionGeneration);

    internal Process? SupervisedServer { get; set; }

    private CancellationTokenSource? _healthMonitorCts;

    private volatile bool _operatorStopRequested;

    private long _evalRespawnPausedUntilTicks;

    public DaemonManager()
    {
        WaitForPort = port => PortProbe.WaitForPortAsync(port, SpawnReadyAttempts);
        ScanPorts = bundledVersion => ScanDefaultPortsAsync(
            bundledVersion, _startBundledCommitUnix, ReconcileAllowDowngrade(), _startSsgPath);
    }

    internal enum ReapStatus
    {
        CleanedOrphan,
        CleanedDead,
        Live,
        Blocked,
        Absent,
    }

    internal readonly record struct ReapResult(ReapStatus Status, string Detail);

    private static string SigmashakeHome() => Paths.SigmashakeHome();

    internal static string ServePidPath() => Path.Combine(SigmashakeHome(), "servd.pid");

    private static void LogLine(string line) => Logging.Log(line);

    internal static void UnlinkIfExists(string path)
    {
        try
        {
            if (File.Exists(path)) File.Delete(path);
        }
        catch
        {
        }
    }

    internal static string? BundledSsgVersion(string ssgPath) => SsgPath.BundledSsgVersion(ssgPath);

    internal readonly record struct ServeInfo(string? Version, int? Pid, long CommitUnix = 0);

    internal static async Task<ServeInfo?> ProbeServeAsync(int port, int timeoutMs = 1500)
    {
        using var cts = new CancellationTokenSource(timeoutMs);
        try
        {
            using var req = new HttpRequestMessage(HttpMethod.Get, $"http://127.0.0.1:{port}/api/health");
            using var res = await Http.SendAsync(req, HttpCompletionOption.ResponseContentRead, cts.Token)
                .ConfigureAwait(false);
            if (!res.IsSuccessStatusCode) return null;
            var body = await res.Content.ReadAsStringAsync(cts.Token).ConfigureAwait(false);
            using var doc = JsonDocument.Parse(body);
            var root = doc.RootElement;
            string? version = null;
            int? pid = null;
            long commitUnix = 0;
            if (root.ValueKind == JsonValueKind.Object)
            {
                if (root.TryGetProperty("commitUnix", out var cu) && cu.ValueKind == JsonValueKind.Number
                    && cu.TryGetInt64(out var cuVal) && cuVal > 0)
                    commitUnix = cuVal;
                if (root.TryGetProperty("version", out var v) && v.ValueKind == JsonValueKind.String)
                    version = v.GetString();
                if (root.TryGetProperty("pid", out var p) && p.ValueKind == JsonValueKind.Number
                    && p.TryGetInt32(out var pidVal))
                    pid = pidVal;
            }
            return new ServeInfo(version, pid, commitUnix);
        }
        catch
        {
            return null;
        }
    }

    internal static async Task<bool> RequestServeShutdownAsync(int port, string operationId, int timeoutMs = 3000)
    {
        using var cts = new CancellationTokenSource(timeoutMs);
        try
        {
            var token = TokenReader.ReadToken();
            string payload = "{\"operation_id\":\"" + operationId + "\"}";
            using var req = new HttpRequestMessage(HttpMethod.Post, $"http://127.0.0.1:{port}/api/internal/shutdown")
            {
                Content = new StringContent(payload, System.Text.Encoding.UTF8, "application/json"),
            };
            if (!string.IsNullOrEmpty(token))
            {
                req.Headers.Authorization = new AuthenticationHeaderValue("Bearer", token);
            }
            using var res = await Http.SendAsync(req, cts.Token).ConfigureAwait(false);
            return res.IsSuccessStatusCode;
        }
        catch
        {
            return false;
        }
    }

    internal readonly record struct SsgUpdateProbe(bool Available, string? Latest);

    internal static async Task<SsgUpdateProbe> ProbeSsgUpdateAsync(int port, int timeoutMs = 3000)
    {
        using var cts = new CancellationTokenSource(timeoutMs);
        try
        {
            var token = TokenReader.ReadToken();
            using var req = new HttpRequestMessage(HttpMethod.Get, $"http://127.0.0.1:{port}/api/health");
            if (!string.IsNullOrEmpty(token))
            {
                req.Headers.Authorization = new AuthenticationHeaderValue("Bearer", token);
            }
            using var res = await Http.SendAsync(req, HttpCompletionOption.ResponseContentRead, cts.Token)
                .ConfigureAwait(false);
            if (!res.IsSuccessStatusCode) return new SsgUpdateProbe(false, null);
            var body = await res.Content.ReadAsStringAsync(cts.Token).ConfigureAwait(false);
            using var doc = JsonDocument.Parse(body);
            var root = doc.RootElement;
            if (root.ValueKind != JsonValueKind.Object) return new SsgUpdateProbe(false, null);

            var available = root.TryGetProperty("updateAvailable", out var ua)
                && ua.ValueKind == JsonValueKind.True;
            string? latest = root.TryGetProperty("latestVersion", out var lv)
                && lv.ValueKind == JsonValueKind.String
                ? lv.GetString()
                : null;
            return new SsgUpdateProbe(available, latest);
        }
        catch
        {
            return new SsgUpdateProbe(false, null);
        }
    }

    internal static async Task<ProtectionStatus> ProbeConfigGuardHealthAsync(int port, int timeoutMs = 3000)
    {
        using var cts = new CancellationTokenSource(timeoutMs);
        try
        {
            var token = TokenReader.ReadToken();
            using var req = new HttpRequestMessage(HttpMethod.Get, $"http://127.0.0.1:{port}/api/health");
            if (!string.IsNullOrEmpty(token))
            {
                req.Headers.Authorization = new AuthenticationHeaderValue("Bearer", token);
            }
            using var res = await Http.SendAsync(req, HttpCompletionOption.ResponseContentRead, cts.Token)
                .ConfigureAwait(false);
            if (!res.IsSuccessStatusCode) return new ProtectionStatus();
            var body = await res.Content.ReadAsStringAsync(cts.Token).ConfigureAwait(false);
            using var doc = JsonDocument.Parse(body);
            var root = doc.RootElement;
            if (root.ValueKind != JsonValueKind.Object
                || !root.TryGetProperty("configGuard", out var cg)
                || cg.ValueKind != JsonValueKind.Object)
            {
                return new ProtectionStatus();
            }

            bool boolOf(string key) =>
                cg.TryGetProperty(key, out var p) && p.ValueKind == JsonValueKind.True;
            int intOf(string key) =>
                cg.TryGetProperty(key, out var p) && p.ValueKind == JsonValueKind.Number
                    && p.TryGetInt32(out var v) ? v : 0;
            long longOf(string key) =>
                cg.TryGetProperty(key, out var p) && p.ValueKind == JsonValueKind.Number
                    && p.TryGetInt64(out var v) ? v : 0;
            string strOf(string key) =>
                cg.TryGetProperty(key, out var p) && p.ValueKind == JsonValueKind.String
                    ? (p.GetString() ?? "") : "";

            return new ProtectionStatus(
                Present: true,
                Enabled: boolOf("protectionEnabled"),
                Status: strOf("status"),
                ProtectedFileCount: intOf("protectedFileCount"),
                DriftOpenCount: intOf("driftOpenCount"),
                DriftCriticalOpen: intOf("driftCriticalOpen"),
                LastEventAt: longOf("lastEventAt"));
        }
        catch
        {
            return new ProtectionStatus();
        }
    }

    internal static async Task<MemoryProtectionStatus> ProbeMemoryGuardHealthAsync(int port, int timeoutMs = 3000)
    {
        using var cts = new CancellationTokenSource(timeoutMs);
        try
        {
            var token = TokenReader.ReadToken();
            using var req = new HttpRequestMessage(HttpMethod.Get, $"http://127.0.0.1:{port}/api/health");
            if (!string.IsNullOrEmpty(token))
            {
                req.Headers.Authorization = new AuthenticationHeaderValue("Bearer", token);
            }
            using var res = await Http.SendAsync(req, HttpCompletionOption.ResponseContentRead, cts.Token)
                .ConfigureAwait(false);
            if (!res.IsSuccessStatusCode) return new MemoryProtectionStatus();
            var body = await res.Content.ReadAsStringAsync(cts.Token).ConfigureAwait(false);
            using var doc = JsonDocument.Parse(body);
            var root = doc.RootElement;
            if (root.ValueKind != JsonValueKind.Object
                || !root.TryGetProperty("memoryGuard", out var mg)
                || mg.ValueKind != JsonValueKind.Object)
            {
                return new MemoryProtectionStatus();
            }

            bool boolOf(string key) =>
                mg.TryGetProperty(key, out var p) && p.ValueKind == JsonValueKind.True;
            int intOf(string key) =>
                mg.TryGetProperty(key, out var p) && p.ValueKind == JsonValueKind.Number
                    && p.TryGetInt32(out var v) ? v : 0;
            long longOf(string key) =>
                mg.TryGetProperty(key, out var p) && p.ValueKind == JsonValueKind.Number
                    && p.TryGetInt64(out var v) ? v : 0;
            string strOf(string key) =>
                mg.TryGetProperty(key, out var p) && p.ValueKind == JsonValueKind.String
                    ? (p.GetString() ?? "") : "";

            return new MemoryProtectionStatus(
                Present: true,
                Enabled: boolOf("protectionEnabled"),
                Status: strOf("status"),
                ProtectedFileCount: intOf("protectedFileCount"),
                DriftOpenCount: intOf("driftOpenCount"),
                DriftCriticalOpen: intOf("driftCriticalOpen"),
                LastEventAt: longOf("lastEventAt"));
        }
        catch
        {
            return new MemoryProtectionStatus();
        }
    }

    internal static int? ReadServePidIfAlive()
    {
        var (liveness, pid) = ProcQuery.CheckPidLiveness(ServePidPath());
        return liveness == ProcQuery.Liveness.Alive ? pid : null;
    }

    internal static int? CurrentServePid() => ReadServePidIfAlive();

    internal readonly record struct ScanResult(
        int? AdoptPort, IReadOnlyList<int> StaleServePids, bool DowngradeRefused = false,
        IReadOnlyDictionary<int, StaleServe>? StaleServes = null, int? AdoptPid = null);

    internal readonly record struct StaleServe(int Port, long? StartMs);

    internal static Task<ScanResult> ScanDefaultPortsAsync(
        string? bundledVersion, long bundledCommitUnix = 0, bool allowDowngrade = false, string? ssgPath = null) =>
        ScanPortsAsync(bundledVersion, DefaultPorts, bundledCommitUnix, allowDowngrade, ssgPath);

    internal static async Task<ScanResult> ScanPortsAsync(
        string? bundledVersion, IReadOnlyList<int> ports, long bundledCommitUnix = 0, bool allowDowngrade = false,
        string? ssgPath = null)
    {
        var stale = new HashSet<int>();
        var claims = new Dictionary<int, StaleServe>();
        foreach (var p in ports)
        {
            if (!await PortProbe.ProbePortAsync(p).ConfigureAwait(false)) continue;
            var info = await ProbeServeAsync(p).ConfigureAwait(false);
            var pid = info?.Pid ?? ReadServePidIfAlive();
            if (info is { } i && bundledVersion is not null && i.Version == bundledVersion)
            {
                if (RefusesAdopt(p, pid, ssgPath)) continue;
                return new ScanResult(p, Array.Empty<int>(), AdoptPid: pid);
            }
            if (info is { } live && !allowDowngrade
                && SsgBuildInfo.RefusesDowngrade(live.CommitUnix, bundledCommitUnix))
            {
                if (RefusesAdopt(p, pid, ssgPath)) continue;
                LogLine(
                    $"downgrade refused: live ssg serve v{live.Version ?? "unknown"} (commitUnix {live.CommitUnix}) " +
                    $"on :{p} is newer than the launched build v{bundledVersion ?? "unknown"} " +
                    $"(commitUnix {bundledCommitUnix}, 0 = unknown) — adopting it. " +
                    $"Set {SsgBuildInfo.AllowDowngradeEnv}=1 to override.");
                return new ScanResult(p, Array.Empty<int>(), DowngradeRefused: true, AdoptPid: pid);
            }
            if (pid is not null)
            {
                stale.Add(pid.Value);
                claims.TryAdd(pid.Value, new StaleServe(p, ServeProof.StartMsOf(pid.Value)));
            }
        }
        return new ScanResult(null, stale.ToArray(), StaleServes: claims);
    }

    internal static bool RefusesAdopt(int port, int? pid, string? ssgPath)
    {
        var why = ServeProof.AdoptRefusalOf(pid, port, ssgPath);
        if (why is null) return false;
        LogLine(
            $"refused to adopt serve on :{port} (PID={(pid is { } id ? id.ToString(CultureInfo.InvariantCulture) : "unknown")}): " +
            $"{why} - not adopted, not signalled, no token sent; a new cohort starts on a free port");
        SecurityEvents.Log("serve_ownership_refused", "high",
            ("port", port.ToString(CultureInfo.InvariantCulture)), ("reason", why));
        return true;
    }

    internal static void ReapStaleCohort(
        IReadOnlyList<int> staleServePids, long shellCommitUnix = 0, Func<long>? daemonCommitUnixReader = null,
        IReadOnlyDictionary<int, StaleServe>? claims = null)
    {
        var ownPid = ProcQuery.CheckPidLiveness(ServePidPath()).Item2;
        var killed = new HashSet<int>();
        foreach (var pid in staleServePids)
        {
            if (pid != ownPid)
            {
                LogLine($"serve PID={pid} is not the serve of this install (servd.pid names {(ownPid is { } o ? o.ToString(CultureInfo.InvariantCulture) : "none")}) - leaving it alone");
                continue;
            }
            if (claims is null || !claims.TryGetValue(pid, out var claim) || claim.StartMs is null)
            {
                LogLine($"stale serve PID={pid} is not proven (no port or start time from the scan) - not signalled");
                continue;
            }
            try
            {
                var why = KillServeIfProven(pid, claim.Port, claim.StartMs);
                if (why is not null)
                {
                    LogLine($"serve on :{claim.Port} names PID={pid}, but {why} - not signalled, leaving it alone");
                    continue;
                }
                killed.Add(pid);
                LogLine($"reaped version-mismatched ssg serve PID={pid}");
            }
            catch (Exception e)
            {
                LogLine($"could not reap stale serve PID={pid}: {e.Message}");
            }
        }
        if (staleServePids.Count > 0 && killed.Count == 0)
        {
            LogLine("reapStaleCohort: no stale serve was proven and ended - servd.pid and the eval daemon stay");
            return;
        }
        if (ReadServePidIfAlive() is { } recorded && !killed.Contains(recorded) && staleServePids.Count > 0)
            LogLine($"reapStaleCohort: servd.pid names a live serve PID={recorded} that was not reaped - keeping the file");
        else
            UnlinkIfExists(ServePidPath());

        var (liveness, pid2) = ProcQuery.CheckPidLiveness(ProcQuery.DaemonPidPath());
        if (liveness == ProcQuery.Liveness.Alive && pid2 is not null)
        {
            long daemonUnix = (daemonCommitUnixReader ?? ReadDaemonCommitUnix)();
            if (KeepsDaemon(daemonUnix, shellCommitUnix))
            {
                LogLine(
                    $"downgrade refused: keeping eval daemon PID={pid2} (commitUnix {daemonUnix}), " +
                    $"it is not older than the launched build (commitUnix {shellCommitUnix})");
                return;
            }
            try
            {
                KillPid(pid2.Value);
                LogLine($"reaped stale eval daemon PID={pid2} (paired with mismatched serve)");
            }
            catch (Exception e)
            {
                LogLine($"could not reap stale daemon PID={pid2}: {e.Message}");
            }
        }
        UnlinkIfExists(ProcQuery.DaemonSocketPath());
        UnlinkIfExists(ProcQuery.DaemonPidPath());
    }

    internal static bool KeepsDaemon(long daemonCommitUnix, long shellCommitUnix) =>
        daemonCommitUnix > 0 && shellCommitUnix > 0 && daemonCommitUnix >= shellCommitUnix;

    internal static long ReadDaemonCommitUnix()
    {
        try
        {
            var sidecar = ProcQuery.DaemonSocketPath() + ".build";
            if (!File.Exists(sidecar)) return 0;
            using var doc = JsonDocument.Parse(File.ReadAllText(sidecar));
            var root = doc.RootElement;
            if (root.ValueKind != JsonValueKind.Object) return 0;
            if (!root.TryGetProperty("pid", out var pidEl) || !pidEl.TryGetInt32(out int sidecarPid)) return 0;
            if (!root.TryGetProperty("commit_unix", out var cuEl) || !cuEl.TryGetInt64(out long unix)) return 0;
            var firstLine = File.ReadAllText(ProcQuery.DaemonPidPath()).Split('\n')[0].Trim();
            if (!int.TryParse(firstLine, NumberStyles.Integer, CultureInfo.InvariantCulture, out int filePid)
                || filePid != sidecarPid) return 0;
            return unix > 0 ? unix : 0;
        }
        catch
        {
            return 0;
        }
    }

    internal static void KillPid(int pid)
    {
        using var proc = Process.GetProcessById(pid);
        proc.Kill();
    }

    internal static string? KillServeIfProven(int pid, int? port, long? scanStartMs)
    {
        using var proc = OpenForKill(pid);
        var why = ServeProof.Refusal(pid, port, scanStartMs);
        if (why is not null) return why;
        proc.Kill();
        return null;
    }

    internal static Func<int, IKillHandle> OpenForKill = static pid => KillHandle.Open(pid);

    internal static bool ReapRecordedServe(int? pid, int port, string failPrefix)
    {
        if (pid is not { } id) return true;
        try
        {
            var why = KillServeIfProven(id, port, null);
            if (why is null) return true;
            LogLine($"{failPrefix} PID={id}: {why} - not signalled, leaving it alone");
            return false;
        }
        catch (System.ComponentModel.Win32Exception e) when (e.NativeErrorCode == 5)
        {
            LogLine($"{failPrefix} PID={id}: access denied - the serve runs under another elevation");
            throw new StaleUnreapableException(
                "serve",
                id,
                BuildServeRecoveryText(
                    $"serve PID={id} is alive but not signalable from this process " +
                    "(likely launched with different elevation)"));
        }
        catch (Exception e)
        {
            LogLine($"{failPrefix} PID={id}: {e.Message}");
            return true;
        }
    }

    internal static ReapResult ReapStaleDaemon()
    {
        var sock = ProcQuery.DaemonSocketPath();
        var pidPath = ProcQuery.DaemonPidPath();

        if (!ProcQuery.DaemonSocketLikelyExists(sock, pidPath))
        {
            if (File.Exists(pidPath)) UnlinkIfExists(pidPath);
            return new ReapResult(ReapStatus.Absent, "no stale socket");
        }

        var (liveness, pidNum) = ProcQuery.CheckPidLiveness(pidPath);
        switch (liveness)
        {
            case ProcQuery.Liveness.NoPid:
                UnlinkIfExists(sock);
                return new ReapResult(ReapStatus.CleanedOrphan, $"orphan socket at {sock}");

            case ProcQuery.Liveness.Dead:
                UnlinkIfExists(sock);
                UnlinkIfExists(pidPath);
                return new ReapResult(ReapStatus.CleanedDead, $"reaped dead daemon PID={pidNum}");

            case ProcQuery.Liveness.Alive:
                {
                    if (pidNum is not null && ProcQuery.PidFileHolderReused(pidPath, pidNum.Value))
                    {
                        UnlinkIfExists(pidPath);
                        return new ReapResult(
                            ReapStatus.Live,
                            $"pidfile-reused signal for PID={pidNum}, but the holder is alive — " +
                            "leaving socket intact (dropped only the stale pidfile)");
                    }
                    var cmdline = pidNum is not null ? ProcQuery.ProcessCmdline(pidNum.Value) : null;
                    if (cmdline is not null && !ProcQuery.IsSsgDaemonCmdline(cmdline))
                    {
                        UnlinkIfExists(pidPath);
                        return new ReapResult(
                            ReapStatus.Live,
                            $"PID={pidNum} is alive with a non-daemon cmdline — leaving socket " +
                            "intact (dropped only the stale pidfile); a cmdline query failure is " +
                            "not proof of anything either way, so this only fires when the cmdline " +
                            "was actually read");
                    }
                    return new ReapResult(ReapStatus.Live, $"live daemon PID={pidNum}");
                }

            case ProcQuery.Liveness.Unsignalable:
                if (pidNum is not null && ProcQuery.PidFileHolderReused(pidPath, pidNum.Value))
                {
                    UnlinkIfExists(pidPath);
                    return new ReapResult(
                        ReapStatus.Blocked,
                        $"daemon PID={pidNum} pidfile looks reused, but the unsignalable holder is " +
                        "alive — leaving socket intact (dropped only the stale pidfile; likely " +
                        "launched with different elevation)");
                }
                return new ReapResult(
                    ReapStatus.Blocked,
                    $"daemon PID={pidNum} is alive but not signalable from this process " +
                    "(likely launched with different elevation)");

            default:
                return new ReapResult(ReapStatus.Absent, "no stale socket");
        }
    }

    internal static ReapResult ReapStaleServe()
    {
        var (liveness, pid) = ProcQuery.CheckPidLiveness(ServePidPath());
        switch (liveness)
        {
            case ProcQuery.Liveness.NoPid:
                return new ReapResult(ReapStatus.Absent, "no serve PID file");

            case ProcQuery.Liveness.Dead:
                UnlinkIfExists(ServePidPath());
                return new ReapResult(ReapStatus.CleanedDead, $"reaped dead serve PID={pid}");

            case ProcQuery.Liveness.Alive:
                if (pid is not null && ProcQuery.PidFileHolderReused(ServePidPath(), pid.Value))
                {
                    UnlinkIfExists(ServePidPath());
                    return new ReapResult(
                        ReapStatus.CleanedDead,
                        $"reaped PID-reused serve PID={pid} (holder newer than pidfile)");
                }
                return new ReapResult(ReapStatus.Live, $"live serve PID={pid}");

            case ProcQuery.Liveness.Unsignalable:
                if (pid is not null && ProcQuery.PidFileHolderReused(ServePidPath(), pid.Value))
                {
                    UnlinkIfExists(ServePidPath());
                    return new ReapResult(
                        ReapStatus.CleanedDead,
                        $"reaped PID-reused serve PID={pid} (unsignalable holder newer than pidfile)");
                }
                return new ReapResult(
                    ReapStatus.Blocked,
                    $"serve PID={pid} is alive but not signalable from this process " +
                    "(likely launched with different elevation)");

            default:
                return new ReapResult(ReapStatus.Absent, "no serve PID file");
        }
    }

    private static readonly Regex PidInDetail = new(@"PID=(\d+)", RegexOptions.Compiled);

    internal static int? PidFromDetail(string detail)
    {
        var m = PidInDetail.Match(detail);
        if (m.Success && int.TryParse(m.Groups[1].Value, NumberStyles.Integer,
                CultureInfo.InvariantCulture, out var pid))
        {
            return pid;
        }
        return null;
    }

    public async Task<DaemonHandles> StartAsync(string ssgPath, IDictionary<string, string> env,
        bool forceRespawn = false)
    {
        NextSession();
        ClearAdopted();
        var lifecycle = ReadLifecycleMarker();
        if (!lifecycle.MayAdoptOrSpawn)
        {
            LogLine(
                $"lifecycle marker blocks adopt/spawn (state={lifecycle.State ?? "unreadable"}, " +
                $"failClosed={lifecycle.FailClosed}): {lifecycle.Message}");
            throw new LifecycleBlockedException(lifecycle.State, lifecycle.FailClosed, lifecycle.Message);
        }

        var bundledVersion = BundledVersionProbe(ssgPath);
        _startBundledCommitUnix = ReconcileBuildInfoReader(ssgPath).CommitUnix;
        _startSsgPath = ssgPath;
        var scan = await ScanPorts(bundledVersion).ConfigureAwait(false);

        if ((!forceRespawn || scan.DowngradeRefused) && scan.AdoptPort is not null)
        {
            var adoptedPort = scan.AdoptPort.Value;
            LogLine($"adopted existing ssg serve (v{bundledVersion}) on :{adoptedPort}");
            ActiveDashboardPort = adoptedPort;
            RecordAdopted(scan.AdoptPid, adoptedPort);
            SupervisedServer = null;
            TakeOverRecorded();
            Telemetry.Shared.Emit(TelemetryEvent.DaemonAdopted, daemonHealthy: true);
            return new DaemonHandles(null, null, adoptedPort, true);
        }

        if (forceRespawn && scan.AdoptPort is not null && !scan.DowngradeRefused)
        {
            LogLine(
                $"forceRespawn: reaping same-version serve on :{scan.AdoptPort} " +
                "so the fresh spawn reads the new sign-in state");
            if (ReapRecordedServe(ReadServePidIfAlive(), scan.AdoptPort.Value, "forceRespawn: reap serve"))
                UnlinkIfExists(ServePidPath());
            await Task.Delay(600).ConfigureAwait(false);
        }
        if (scan.StaleServePids.Count > 0)
        {
            LogLine(
                $"found stale ssg serve(s) {string.Join(", ", scan.StaleServePids)} " +
                $"not matching bundled v{bundledVersion ?? "?"} — reaping");
            ReapStaleCohort(scan.StaleServePids, _startBundledCommitUnix, claims: scan.StaleServes);
            await Task.Delay(600).ConfigureAwait(false);
        }

        var daemonReap = ReapStaleDaemon();
        LogLine($"reap daemon: {ReapStatusText(daemonReap.Status)} — {daemonReap.Detail}");
        if (daemonReap.Status == ReapStatus.Blocked)
        {
            var pidNum = PidFromDetail(daemonReap.Detail);
            throw new StaleUnreapableException(
                "daemon",
                pidNum,
                BuildDaemonRecoveryText(daemonReap.Detail));
        }

        var serveReap = ReapStaleServe();
        LogLine($"reap serve: {ReapStatusText(serveReap.Status)} — {serveReap.Detail}");
        if (serveReap.Status == ReapStatus.Blocked)
        {
            var pidNum = PidFromDetail(serveReap.Detail);
            throw new StaleUnreapableException(
                "serve",
                pidNum,
                BuildServeRecoveryText(serveReap.Detail));
        }

        var spawnCwd = SigmashakeHome();
        try { Directory.CreateDirectory(spawnCwd); }
        catch (Exception e)
        {
            LogLine($"warning: could not create spawn cwd {spawnCwd}: {e.Message} — falling back to null");
            spawnCwd = null!;
        }

        Process? daemon = null;
        if (daemonReap.Status != ReapStatus.Live)
        {
            var daemonResult = SpawnScrubbed(
                ssgPath,
                new[] { "daemon" },
                env,
                spawnCwd,
                "ssg daemon");
            if (!daemonResult.Ok || daemonResult.Child is null)
            {
                var err = daemonResult.Error ?? new FormattedSpawnError("ssg daemon failed", "ssg daemon spawn failed");
                LogLine($"ssg daemon spawn failed:\n{err.Detail}");
                throw new SpawnFailedException("daemon", err);
            }
            daemon = daemonResult.Child;
            if (!BindChild(daemon, OwnedProcessRecord.Daemon))
            {
                LogLine(
                    $"warning: ssg daemon PID={daemon.Id} not assigned to the Windows Job Object — " +
                    "a desktop crash may orphan it (graceful quit still reaps)");
            }
            PipeChildOutput(daemon, "daemon");
        }

        void KillSpawnedDaemon()
        {
            if (daemon is null) return;
            try
            {
                if (!daemon.HasExited) daemon.Kill();
            }
            catch
            {
            }
        }

        var port = await FindFreePort().ConfigureAwait(false);
        if (port is null)
        {
            KillSpawnedDaemon();
            var msg = $"No free port for ssg serve in {string.Join(", ", DefaultPorts)}";
            LogLine(msg);
            throw new InvalidOperationException(msg);
        }

        var serverResult = SpawnScrubbed(
            ssgPath,
            new[] { "serve", "--port", port.Value.ToString(CultureInfo.InvariantCulture) },
            env,
            spawnCwd,
            "ssg serve");
        if (!serverResult.Ok || serverResult.Child is null)
        {
            KillSpawnedDaemon();
            var err = serverResult.Error ?? new FormattedSpawnError("ssg serve failed", "ssg serve spawn failed");
            LogLine($"ssg serve spawn failed:\n{err.Detail}");
            throw new SpawnFailedException("serve", err);
        }
        var server = serverResult.Child;
        if (!BindChild(server, OwnedProcessRecord.Serve))
        {
            LogLine(
                $"warning: ssg serve PID={server.Id} not assigned to the Windows Job Object — " +
                "a desktop crash may orphan it (graceful quit still reaps)");
        }
        var serveStderr = new List<string>();
        PipeChildOutput(server, "serve", serveStderr);

        var ok = await WaitForPort(port.Value).ConfigureAwait(false);
        var foreignHolder = false;
        if (ok && !await ServeProof.SpawnOwnerProofOf(server.Id, port.Value).ConfigureAwait(false))
        {
            ok = false;
            foreignHolder = true;
            SecurityEvents.Log("serve_ownership_refused", "high",
                ("port", port.Value.ToString(CultureInfo.InvariantCulture)), ("reason", "foreign_holder_after_spawn"));
        }
        if (!ok)
        {
            KillSpawnedDaemon();

            bool serveExited;
            int? serveCode = null;
            try
            {
                serveExited = server.HasExited;
                if (serveExited) serveCode = server.ExitCode;
            }
            catch
            {
                serveExited = false;
            }
            try { if (!server.HasExited) server.Kill(); } catch { }

            string tail;
            lock (serveStderr)
            {
                tail = serveStderr.Count == 0 ? "<no stderr captured>" : string.Join("\n  ", serveStderr);
            }

            int budgetSeconds = SpawnReadyAttempts * 200 / 1000;
            string classification = foreignHolder
                ? $" - :{port} is held by another process, not by the ssg serve that we spawned (PID={server.Id})"
                : serveExited
                ? $" - ssg serve exited (code={serveCode?.ToString(CultureInfo.InvariantCulture) ?? "unknown"}) " +
                  $"before binding. last serve stderr:\n  {tail}"
                : $" - serve stayed alive but :{port} never answered /healthz within ~{budgetSeconds}s " +
                  "(the listener never bound)" +
                  (daemonReap.Status == ReapStatus.Live
                      ? " (an adopted live daemon may be unhealthy)"
                      : "");
            var readyMsg = $"ssg serve did not become ready on :{port}{classification}";
            LogLine(readyMsg);
            throw new InvalidOperationException(readyMsg);
        }

        LogLine(
            $"spawned ssg {(daemon is not null ? "daemon + " : "")}serve on :{port}" +
            $"{(daemon is not null ? "" : " (adopted live daemon)")}");
        ActiveDashboardPort = port.Value;
        SupervisedServer = server;
        TakeOverRecorded();
        Telemetry.Shared.Emit(TelemetryEvent.DaemonSpawned, daemonHealthy: true);
        return new DaemonHandles(daemon, server, port.Value, false);
    }

    internal static IDictionary<string, string>? ScrubTokens(IDictionary<string, string>? env)
    {
        if (env is null) return null;
        var copy = new Dictionary<string, string>(env, StringComparer.OrdinalIgnoreCase);
        copy.Remove(SsgCli.InstallTokenEnv);
        copy.Remove(SsgCli.AuthTokenEnv);
        return copy;
    }

    private SpawnResult SpawnScrubbed(
        string exe, IEnumerable<string> args, IDictionary<string, string>? env, string? cwd, string label) =>
        SpawnProcess(exe, args, ScrubTokens(env), cwd, label);

    private bool BindChild(Process child, string kind)
    {
        lock (_ownedLock)
        {
            _owned.RemoveAll(SafeHasExited);
            _owned.Add(child);
        }
        var keep = KeepSessionsActive();
        if (!RecordOwned(kind, child.Id) && keep)
        {
            LogLine($"keep-sessions: could not record ssg {kind} PID={child.Id}; a later session cannot take it over");
        }
        if (keep)
        {
            LogLine($"keep-sessions: ssg {kind} PID={child.Id} starts outside the Job Object and stays after quit");
            return true;
        }
        return SuperviseChild(child.Id);
    }

    internal bool ApplyKeepSessions()
    {
        if (KeepSessionsActive())
        {
            var cleared = SetJobKillOnClose(false);
            LogLine(cleared
                ? "keep-sessions: on - the ssg children stay after quit"
                : "keep-sessions: warning - the Job Object limit could not be cleared; a quit may still end the children");
            return cleared;
        }

        TakeOverRecorded();
        Process[] live;
        lock (_ownedLock)
        {
            _owned.RemoveAll(SafeHasExited);
            live = _owned.Where(p => !SafeHasExited(p)).ToArray();
        }
        var failed = 0;
        foreach (var child in live)
        {
            if (SuperviseChild(child.Id)) continue;
            failed++;
            LogLine($"keep-sessions: ssg PID={child.Id} could not join the Job Object - a quit still ends it, a crash of the shell does not");
        }
        var armed = SetJobKillOnClose(true);
        LogLine(armed
            ? "keep-sessions: off - the Job Object ends the ssg children with the shell"
            : "keep-sessions: warning - the Job Object limit could not be set; a crash of the shell may leave the children");
        return armed && failed == 0;
    }

    private static int? ReadDaemonPidIfAlive()
    {
        var (liveness, pid) = ProcQuery.CheckPidLiveness(ProcQuery.DaemonPidPath());
        return liveness == ProcQuery.Liveness.Alive ? pid : null;
    }

    internal void TakeOverRecorded(bool force = false)
    {
        if (!force && KeepSessionsActive()) return;
        TakeOver(OwnedProcessRecord.Serve, ReadServePidIfAlive());
        TakeOver(OwnedProcessRecord.Daemon, ReadDaemonPidIfAlive());
    }

    private void TakeOver(string kind, int? pid)
    {
        if (pid is not { } id) return;
        lock (_ownedLock)
        {
            if (_taken.TryGetValue(kind, out var known) && known.Id == id) return;
            if (_owned.Exists(p => p.Id == id)) return;
        }
        var proc = OpenProcessById(id);
        if (proc is null) return;
        try
        {
            _ = proc.SafeHandle;
        }
        catch (Exception e)
        {
            LogLine($"keep-sessions: could not hold ssg {kind} PID={id}: {e.Message} - left alone");
            proc.Dispose();
            return;
        }
        if (!OwnedProof(kind, id))
        {
            LogLine($"keep-sessions: ssg {kind} PID={id} has no matching owned record - left alone");
            proc.Dispose();
            return;
        }
        if (!SuperviseChild(id))
        {
            LogLine($"keep-sessions: taken-over ssg {kind} PID={id} could not join the Job Object - a quit still ends it, a crash of the shell does not");
        }
        lock (_ownedLock)
        {
            _taken[kind] = proc;
        }
        LogLine($"keep-sessions: took over ssg {kind} PID={id} from an earlier session");
    }

    private void EndTakenOver()
    {
        KeyValuePair<string, Process>[] taken;
        lock (_ownedLock)
        {
            taken = _taken.ToArray();
            _taken.Clear();
        }
        foreach (var (kind, proc) in taken)
        {
            try
            {
                if (SafeHasExited(proc)) continue;
                if (!OwnedProof(kind, proc.Id))
                {
                    LogLine($"keep-sessions: ssg {kind} PID={proc.Id} no longer matches the owned record - left alone");
                    continue;
                }
                proc.Kill();
                LogLine($"keep-sessions: ended the taken-over ssg {kind} PID={proc.Id}");
            }
            catch (Exception e)
            {
                LogLine($"keep-sessions: could not end the taken-over ssg {kind}: {e.Message}");
            }
        }
    }

    internal bool Shutdown(DaemonHandles? handles, string initiator)
    {
        if (KeepSessions.KeepsOnShutdown(initiator, KeepSessionsActive()))
        {
            Detach();
            return true;
        }
        TakeOverRecorded(force: true);
        Stop(handles);
        return false;
    }

    internal void Detach()
    {
        StopHealthMonitor();
        SupervisedServer = null;
        ActiveDashboardPort = null;
        lock (_ownedLock)
        {
            _owned.Clear();
            _taken.Clear();
        }
        if (!SetJobKillOnClose(false))
        {
            LogLine("keep-sessions: warning - the Job Object limit could not be cleared; the OS may end the children at exit");
        }
        LogLine("keep-sessions: quit leaves the ssg serve and daemon running");
    }

    public void Stop(DaemonHandles? handles)
    {
        StopHealthMonitor();
        SupervisedServer = null;
        ActiveDashboardPort = null;
        EndTakenOver();
        Process[] owned;
        lock (_ownedLock)
        {
            owned = _owned.ToArray();
            _owned.Clear();
        }
        foreach (var child in owned)
        {
            try
            {
                if (!child.HasExited) child.Kill();
            }
            catch { }
        }
        if (handles is null) return;
        if (handles.Adopted) return;
        try
        {
            if (handles.Server is { } srv && !srv.HasExited) srv.Kill();
        }
        catch { }
        try
        {
            if (handles.Daemon is { } dmn && !dmn.HasExited) dmn.Kill();
        }
        catch { }
    }

    public async Task<bool> StopOwnedAsync(DaemonHandles? handles, TimeSpan wait)
    {
        TakeOverRecorded(force: true);
        if (handles is null || handles.Adopted)
        {
            Stop(handles);
            return false;
        }

        StopHealthMonitor();
        if (handles.Server is { } serve && !SafeHasExited(serve))
        {
            if (LiveDashboardPort.IsRevoked(handles.DashboardPort))
            {
                LogLine("quit-and-stop: the port of the handles is revoked (a foreign process holds it); the serve is ended directly");
            }
            else
            {
                var accepted = await RequestGracefulShutdown(handles.DashboardPort, $"desktop-windows-quit-and-stop-{Guid.NewGuid():N}")
                    .ConfigureAwait(false);
                if (accepted)
                {
                    await Task.Run(() => WaitForExit(serve, wait)).ConfigureAwait(false);
                }
                else
                {
                    LogLine("quit-and-stop: the graceful shutdown request was not accepted; the serve is ended directly");
                }
            }
        }

        Stop(handles);
        return true;
    }

    internal Func<Process, TimeSpan, bool> WaitForExit = static (process, wait) =>
    {
        try { return process.WaitForExit((int)Math.Min(wait.TotalMilliseconds, int.MaxValue)); }
        catch { return true; }
    };

    public void StartHealthMonitor(string ssgPath, IDictionary<string, string> env)
    {
        _healthMonitorCts?.Cancel();
        NextSession();
        _operatorStopRequested = false;
        Volatile.Write(ref _evalRespawnPausedUntilTicks, 0);
        RespawnState = RespawnState.Initial;
        ServeRespawnState = RespawnState.Initial;
        var cts = new CancellationTokenSource();
        _healthMonitorCts = cts;
        _ = HealthMonitorLoopAsync(ssgPath, env, cts.Token);
    }

    public void StopHealthMonitor()
    {
        _operatorStopRequested = true;
        NextSession();
        ClearAdopted();
        _healthMonitorCts?.Cancel();
        _healthMonitorCts = null;
    }

    private async Task HealthMonitorLoopAsync(string ssgPath, IDictionary<string, string> env, CancellationToken ct)
    {
        try
        {
            while (!ct.IsCancellationRequested)
            {
                await Task.Delay(HealthMonitorIntervalMs, ct).ConfigureAwait(false);
                if (ct.IsCancellationRequested) break;
                TickHealthMonitor(ssgPath, env);

                if (!_operatorStopRequested)
                {
                    try
                    {
                        await TickVersionReconcileAsync(env).ConfigureAwait(false);
                    }
                    catch (Exception e)
                    {
                        LogLine($"health-monitor: version-reconcile tick threw — continuing loop: {e.Message}");
                    }
                }
            }
        }
        catch (OperationCanceledException)
        {
        }
        catch (Exception e)
        {
            LogLine($"health-monitor: loop ended unexpectedly: {e.Message}");
        }
    }

    internal void TickHealthMonitor(string ssgPath, IDictionary<string, string> env)
    {
        if (!_operatorStopRequested)
        {
            try
            {
                TickEvalDaemonRespawn(ssgPath, env);
            }
            catch (Exception e)
            {
                LogLine($"health-monitor: eval daemon tick threw — continuing loop: {e.Message}");
            }
        }

        if (!_operatorStopRequested)
        {
            try
            {
                TickAdoptedServe();
                TickSupervisedServe();
                TickServeRespawn(ssgPath, env);
            }
            catch (Exception e)
            {
                LogLine($"health-monitor: ssg serve tick threw — continuing loop: {e.Message}");
            }
        }
    }

    private void TickEvalDaemonRespawn(string ssgPath, IDictionary<string, string> env)
    {
        if (Clock().Ticks < Volatile.Read(ref _evalRespawnPausedUntilTicks)) return;

        var reap = ReapStaleDaemon();
        bool crashDetected = reap.Status is ReapStatus.CleanedDead or ReapStatus.CleanedOrphan;
        bool wasSurfaced = RespawnState.MaxAttemptsSurfaced;
        var priorState = RespawnState;

        var decision = DaemonRespawnPolicy.Evaluate(RespawnState, crashDetected, _operatorStopRequested, Clock());
        RespawnState = decision.NextState;

        switch (decision.Action)
        {
            case RespawnAction.RespawnNow:
                LogLine(
                    $"health-monitor: eval daemon crash detected ({reap.Detail}) — " +
                    $"respawn attempt {RespawnState.AttemptCount}/{DaemonRespawnPolicy.MaxAttempts}");
                Telemetry.Shared.Emit(TelemetryEvent.DaemonUnhealthy, daemonHealthy: false);
                RespawnEvalDaemon(ssgPath, env, priorState);
                break;

            case RespawnAction.MaxAttemptsExceeded:
                if (!wasSurfaced)
                {
                    LogLine(
                        $"health-monitor: eval daemon crash-looped {DaemonRespawnPolicy.MaxAttempts} times " +
                        $"({reap.Detail}) — giving up auto-respawn until it stays healthy or the app restarts");
                }
                break;

            case RespawnAction.NoAction:
            case RespawnAction.WaitBackoff:
            case RespawnAction.Suppressed:
            default:
                break;
        }
    }

    private void TickServeRespawn(string ssgPath, IDictionary<string, string> env)
    {
        var reap = ReapStaleServe();
        bool pidfileCrash = reap.Status is ReapStatus.CleanedDead or ReapStatus.CleanedOrphan;

        bool handleCrash = false;
        string detail = reap.Detail;
        if (SupervisedServer is { } proc)
        {
            bool exited;
            try { exited = proc.HasExited; }
            catch { exited = true; }
            if (exited)
            {
                handleCrash = true;
                int? code = null;
                try { code = proc.ExitCode; } catch { }
                detail = $"supervised serve PID={proc.Id} exited " +
                    $"(code={(code?.ToString(CultureInfo.InvariantCulture) ?? "unknown")}) — {reap.Detail}";
                SupervisedServer = null;
            }
        }

        bool crashDetected = pidfileCrash || handleCrash;
        bool wasSurfaced = ServeRespawnState.MaxAttemptsSurfaced;

        var stateBefore = ServeRespawnState;
        var decision = DaemonRespawnPolicy.Evaluate(ServeRespawnState, crashDetected, _operatorStopRequested, Clock());
        ServeRespawnState = decision.NextState;

        switch (decision.Action)
        {
            case RespawnAction.RespawnNow:
                LogLine(
                    $"health-monitor: ssg serve crash detected ({detail}) — " +
                    $"respawn attempt {ServeRespawnState.AttemptCount}/{DaemonRespawnPolicy.MaxAttempts}");
                Telemetry.Shared.Emit(TelemetryEvent.DaemonUnhealthy, daemonHealthy: false);
                if (RespawnServe(ssgPath, env))
                {
                    ServeRespawnState = stateBefore;
                }
                break;

            case RespawnAction.MaxAttemptsExceeded:
                if (!wasSurfaced)
                {
                    LogLine(
                        $"health-monitor: ssg serve crash-looped {DaemonRespawnPolicy.MaxAttempts} times " +
                        $"({detail}) — giving up auto-respawn until it stays healthy or the app restarts");
                }
                break;

            case RespawnAction.NoAction:
            case RespawnAction.WaitBackoff:
            case RespawnAction.Suppressed:
            default:
                break;
        }
    }

    internal const string OwnedDaemonAlreadyListeningMarker = "an owned daemon is already listening";

    private void RespawnEvalDaemon(string ssgPath, IDictionary<string, string> env, RespawnState rollbackState)
    {
        var spawnCwd = SigmashakeHome();
        try { Directory.CreateDirectory(spawnCwd); }
        catch (Exception e)
        {
            LogLine($"health-monitor: warning: could not create spawn cwd {spawnCwd}: {e.Message} — falling back to null");
            spawnCwd = null!;
        }

        var respawnPath = ChooseRespawnPath(ssgPath);
        if (!string.Equals(respawnPath, ssgPath, StringComparison.OrdinalIgnoreCase))
        {
            LogLine($"health-monitor: respawn uses re-resolved ssg {respawnPath} (startup path was {ssgPath})");
        }

        var result = SpawnScrubbed(respawnPath, new[] { "daemon" }, env, spawnCwd, "ssg daemon (auto-respawn)");
        if (!result.Ok || result.Child is null)
        {
            var err = result.Error ?? new FormattedSpawnError("ssg daemon respawn failed", "ssg daemon auto-respawn spawn failed");
            LogLine($"health-monitor: eval daemon respawn spawn failed:\n{err.Detail}");
            return;
        }

        if (!BindChild(result.Child, OwnedProcessRecord.Daemon))
        {
            LogLine(
                $"health-monitor: warning: respawned eval daemon PID={result.Child.Id} not assigned to " +
                "the Windows Job Object — a desktop crash may orphan it (graceful quit still reaps)");
        }
        var stderrTail = new List<string>();
        PipeChildOutput(result.Child, "daemon (auto-respawn)", stderrTail);
        var child = result.Child;
        child.Exited += (_, _) =>
        {
            bool benign;
            lock (stderrTail)
            {
                benign = stderrTail.Exists(line =>
                    line.IndexOf(OwnedDaemonAlreadyListeningMarker, StringComparison.OrdinalIgnoreCase) >= 0);
            }
            if (benign)
            {
                var pausedUntil = Clock() + DaemonRespawnPolicy.MaxBackoff;
                Volatile.Write(ref _evalRespawnPausedUntilTicks, pausedUntil.Ticks);
                RespawnState = rollbackState;
                LogLine(
                    "health-monitor: eval daemon respawn PID=" +
                    $"{child.Id} exited benign (\"{OwnedDaemonAlreadyListeningMarker}\") — " +
                    "an owned daemon already serves eval; not counted as a crash attempt; " +
                    $"no respawn for {DaemonRespawnPolicy.MaxBackoff.TotalSeconds:0}s");
            }
        };
        LogLine($"health-monitor: respawned eval daemon PID={result.Child.Id}");
    }

    private bool RespawnServe(string ssgPath, IDictionary<string, string> env)
    {
        var port = ActiveDashboardPort;
        if (port is null)
        {
            LogLine("health-monitor: cannot respawn ssg serve — no active dashboard port recorded");
            return false;
        }
        var generation = Volatile.Read(ref _sessionGeneration);

        var holders = ServeProof.Holders(port.Value);
        if (holders.Count > 0)
        {
            bool Stale() => Volatile.Read(ref _sessionGeneration) != generation || _operatorStopRequested;
            var provenHolder = (int?)null;
            foreach (var holder in holders)
            {
                if (ServeProof.AdoptRefusalOf(holder, port.Value, ssgPath) is null)
                {
                    provenHolder = holder;
                    break;
                }
            }
            if (Stale())
            {
                LogLine($"health-monitor: the session changed while :{port} was checked - the old tick does nothing");
                return false;
            }
            if (provenHolder is { } proven)
            {
                LogLine($"health-monitor: :{port} is held by ssg serve PID={proven}, which passes the adopt proof - no respawn");
                return true;
            }
            LogLine($"health-monitor: :{port} is held by another process that is not our ssg serve - not respawning, not using the port");
            RevokeActivePort(port.Value);
            return false;
        }

        var spawnCwd = SigmashakeHome();
        try { Directory.CreateDirectory(spawnCwd); }
        catch (Exception e)
        {
            LogLine($"health-monitor: warning: could not create spawn cwd {spawnCwd}: {e.Message} — falling back to null");
            spawnCwd = null!;
        }

        var result = SpawnScrubbed(
            ssgPath,
            new[] { "serve", "--port", port.Value.ToString(CultureInfo.InvariantCulture) },
            env,
            spawnCwd,
            "ssg serve (auto-respawn)");
        if (!result.Ok || result.Child is null)
        {
            var err = result.Error ?? new FormattedSpawnError("ssg serve respawn failed", "ssg serve auto-respawn spawn failed");
            LogLine($"health-monitor: ssg serve respawn spawn failed:\n{err.Detail}");
            return false;
        }

        if (!BindChild(result.Child, OwnedProcessRecord.Serve))
        {
            LogLine(
                $"health-monitor: warning: respawned ssg serve PID={result.Child.Id} not assigned to " +
                "the Windows Job Object — a desktop crash may orphan it (graceful quit still reaps)");
        }
        PipeChildOutput(result.Child, "serve (auto-respawn)");
        var owned = ServeProof.SpawnOwnerProofOf(result.Child.Id, port.Value).GetAwaiter().GetResult();
        if (Volatile.Read(ref _sessionGeneration) != generation || _operatorStopRequested)
        {
            LogLine($"health-monitor: the session changed while the respawned ssg serve PID={result.Child.Id} was proven - ending it, writing no state");
            try { result.Child.Kill(); } catch { }
            return false;
        }
        if (!owned)
        {
            if (ServeProof.HasForeignHolder(result.Child.Id, port.Value))
            {
                LogLine(
                    $"health-monitor: :{port} is held by another process, not by the respawned ssg serve " +
                    $"PID={result.Child.Id} - ending our child, not using the port");
                try { result.Child.Kill(); } catch { }
                SupervisedServer = null;
                RevokeActivePort(port.Value);
                SecurityEvents.Log("serve_ownership_refused", "high",
                    ("port", port.Value.ToString(CultureInfo.InvariantCulture)), ("reason", "foreign_holder_after_respawn"));
                return false;
            }
            LogLine($"health-monitor: respawned ssg serve PID={result.Child.Id} does not hold :{port} yet - the next tick decides");
        }
        SupervisedServer = result.Child;
        LogLine($"health-monitor: respawned ssg serve PID={result.Child.Id} on :{port}");
        return false;
    }

    internal enum ReconcileAction
    {
        None,

        RefuseDowngrade,

        RateLimited,

        Recycle,

        ReportForeign,
    }

    internal readonly record struct ReconcileDecision(ReconcileAction Action, string Detail);

    internal static ReconcileDecision DecideReconcile(
        string? liveVersion,
        string? onDiskVersion,
        bool ownPid,
        DateTime? lastActionAt,
        DateTime now,
        TimeSpan cooldown,
        long liveCommitUnix = 0,
        long onDiskCommitUnix = 0,
        bool allowDowngrade = false)
    {
        if (SsgVersion.Compare(liveVersion, onDiskVersion) == 0)
        {
            return new ReconcileDecision(ReconcileAction.None, "live and on-disk versions match");
        }

        if (!allowDowngrade && SsgBuildInfo.RefusesDowngrade(liveCommitUnix, onDiskCommitUnix))
        {
            return new ReconcileDecision(ReconcileAction.RefuseDowngrade,
                onDiskCommitUnix <= 0
                    ? "on-disk build has unknown commit time while the live build is known — refusing to replace it"
                    : "on-disk build is older than the live build — refusing to downgrade");
        }

        if (lastActionAt is { } last && now - last < cooldown)
        {
            return new ReconcileDecision(ReconcileAction.RateLimited, "version differs, but the last reconcile action is still within cooldown");
        }

        return ownPid
            ? new ReconcileDecision(ReconcileAction.Recycle, "version differs and the live pid is our own supervised child")
            : new ReconcileDecision(ReconcileAction.ReportForeign, "version differs but the live pid is not ours — reporting only, never signaling it");
    }

    internal async Task TickVersionReconcileAsync(IDictionary<string, string> env)
    {
        if (_operatorStopRequested) return;

        int? port = ActiveDashboardPort;
        if (port is null) return;

        IReadOnlyList<SsgBinaryResolver.Candidate> candidates = DiscoverReconcileCandidates();
        SsgBinaryResolver.Candidate? chosen =
            SsgBinaryResolver.SelectHighestVersion(candidates, c => ReconcileVersionReader(c.Path));
        if (chosen is null) return;

        string? onDiskVersion = ReconcileVersionReader(chosen.Value.Path);
        long onDiskCommitUnix = ReconcileBuildInfoReader(chosen.Value.Path).CommitUnix;
        ServeInfo? info = await ProbeServeForReconcile(port.Value).ConfigureAwait(false);
        if (info is null) return;

        bool ownPid = info.Value.Pid is { } pid && SupervisedServer is { } sp && pid == sp.Id;
        ReconcileDecision decision = DecideReconcile(
            info.Value.Version, onDiskVersion, ownPid, _lastReconcileActionAt, Clock(), ReconcileActionCooldown,
            info.Value.CommitUnix, onDiskCommitUnix, ReconcileAllowDowngrade());

        switch (decision.Action)
        {
            case ReconcileAction.None:
                ForeignDashboardVersionWarning = null;
                _lastRefusedDowngradeKey = null;
                break;

            case ReconcileAction.RefuseDowngrade:
                {
                    string key = $"{chosen.Value.Path}|{info.Value.CommitUnix}|{onDiskCommitUnix}";
                    if (key != _lastRefusedDowngradeKey)
                    {
                        _lastRefusedDowngradeKey = key;
                        LogLine(
                            $"version-reconcile: refusing downgrade on :{port} — live v{info.Value.Version ?? "unknown"} " +
                            $"(commitUnix {info.Value.CommitUnix}), on-disk v{onDiskVersion ?? "unknown"} " +
                            $"(commitUnix {onDiskCommitUnix}) at {chosen.Value.Path}. {decision.Detail}. " +
                            $"Set {SsgBuildInfo.AllowDowngradeEnv}=1 to override.");
                    }
                    ForeignDashboardVersionWarning = null;
                    break;
                }

            case ReconcileAction.RateLimited:
                break;

            case ReconcileAction.ReportForeign:
                _lastReconcileActionAt = Clock();
                ForeignDashboardVersionWarning =
                    $"stale dashboard on :{port} (pid {(info.Value.Pid?.ToString(CultureInfo.InvariantCulture) ?? "?")}, " +
                    $"version {info.Value.Version ?? "unknown"}) not owned by Desktop — on-disk build is v{onDiskVersion ?? "unknown"}";
                LogLine($"version-reconcile: {ForeignDashboardVersionWarning}");
                break;

            case ReconcileAction.Recycle:
                _lastReconcileActionAt = Clock();
                await RecycleOwnServeAsync(chosen.Value.Path, env, port.Value, onDiskVersion).ConfigureAwait(false);
                ForeignDashboardVersionWarning = null;
                break;
        }
    }

    private async Task RecycleOwnServeAsync(string newBinaryPath, IDictionary<string, string> env, int port, string? onDiskVersion)
    {
        var generation = Volatile.Read(ref _sessionGeneration);
        LogLine($"version-reconcile: recycling ssg serve on :{port} — on-disk build is v{onDiskVersion ?? "unknown"} ({newBinaryPath})");

        string operationId = Guid.NewGuid().ToString("N");
        bool accepted = await RequestGracefulShutdown(port, operationId).ConfigureAwait(false);
        LogLine(accepted
            ? $"version-reconcile: POST /api/internal/shutdown on :{port} accepted"
            : $"version-reconcile: POST /api/internal/shutdown on :{port} was not accepted (unreachable/non-2xx) — will terminate our own child directly if it is still up after the wait");

        DateTime exitDeadline = Clock().AddSeconds(10);
        while (Clock() < exitDeadline)
        {
            if (SupervisedServer is not { } watched || SafeHasExited(watched)) break;
            await Task.Delay(200).ConfigureAwait(false);
        }
        if (SupervisedServer is { } stillUp && !SafeHasExited(stillUp))
        {
            LogLine($"version-reconcile: :{port} still up after the shutdown wait — terminating our own supervised child PID={stillUp.Id}");
            try { stillUp.Kill(); } catch { }
        }
        SupervisedServer = null;

        bool freed = false;
        DateTime freeDeadline = Clock().AddSeconds(10);
        while (Clock() < freeDeadline)
        {
            if (await PortProbe.IsPortBindableAsync(port).ConfigureAwait(false)) { freed = true; break; }
            await Task.Delay(200).ConfigureAwait(false);
        }
        if (!freed)
        {
            LogLine($"version-reconcile: :{port} did not free within 10s after shutdown — aborting this recycle, the next health-monitor tick will retry");
            return;
        }

        var spawnCwd = SigmashakeHome();
        try { Directory.CreateDirectory(spawnCwd); }
        catch (Exception e)
        {
            LogLine($"version-reconcile: warning: could not create spawn cwd {spawnCwd}: {e.Message} — falling back to null");
            spawnCwd = null!;
        }

        var result = SpawnScrubbed(
            newBinaryPath,
            new[] { "serve", "--port", port.ToString(CultureInfo.InvariantCulture) },
            env,
            spawnCwd,
            "ssg serve (version-reconcile)");
        if (!result.Ok || result.Child is null)
        {
            var err = result.Error ?? new FormattedSpawnError("ssg serve respawn failed", "ssg serve version-reconcile spawn failed");
            LogLine($"version-reconcile: recycle spawn failed:\n{err.Detail}");
            return;
        }
        if (!BindChild(result.Child, OwnedProcessRecord.Serve))
        {
            LogLine($"version-reconcile: warning: recycled ssg serve PID={result.Child.Id} not assigned to the Windows Job Object — a desktop crash may orphan it");
        }
        PipeChildOutput(result.Child, "serve (version-reconcile)");
        SupervisedServer = result.Child;

        bool ready = await WaitForPort(port).ConfigureAwait(false);
        if (!ready)
        {
            LogLine($"version-reconcile: recycled ssg serve did not become ready on :{port} within budget");
            return;
        }
        var recycledOwnsPort = await ServeProof.SpawnOwnerProofOf(result.Child.Id, port).ConfigureAwait(false);
        if (Volatile.Read(ref _sessionGeneration) != generation || _operatorStopRequested)
        {
            LogLine($"version-reconcile: the session changed during the recycle - ending the recycled ssg serve PID={result.Child.Id}, writing no state");
            try { result.Child.Kill(); } catch { }
            if (ReferenceEquals(SupervisedServer, result.Child)) SupervisedServer = null;
            return;
        }
        if (!recycledOwnsPort)
        {
            LogLine($"version-reconcile: :{port} is held by another process, not by the recycled ssg serve PID={result.Child.Id} - ending our child, not using the port");
            try { result.Child.Kill(); } catch { }
            SupervisedServer = null;
            RevokeActivePort(port);
            return;
        }

        string? seenVersion = null;
        DateTime verifyDeadline = Clock().AddSeconds(10);
        while (Clock() < verifyDeadline)
        {
            ServeInfo? info = await ProbeServeForReconcile(port).ConfigureAwait(false);
            seenVersion = info?.Version;
            if (SsgVersion.Compare(seenVersion, onDiskVersion) == 0) break;
            await Task.Delay(300).ConfigureAwait(false);
        }
        LogLine(SsgVersion.Compare(seenVersion, onDiskVersion) == 0
            ? $"version-reconcile: recycle complete — :{port} now reports v{seenVersion ?? "unknown"}"
            : $"version-reconcile: recycle finished spawning but :{port} reports v{seenVersion ?? "unknown"}, expected v{onDiskVersion ?? "unknown"} within the verify window");
    }

    private static bool SafeHasExited(Process p)
    {
        try { return p.HasExited; }
        catch { return true; }
    }

    internal static void PipeChildOutput(Process child, string label, List<string>? stderrTail = null)
    {
        try
        {
            child.Exited += (_, _) =>
            {
                int? code = null;
                try { code = child.ExitCode; } catch { }
                LogLine($"{label} exited code={(code?.ToString(CultureInfo.InvariantCulture) ?? "null")}");
            };
            child.EnableRaisingEvents = true;
            var stdout = child.StandardOutput.BaseStream;
            var stderr = child.StandardError.BaseStream;
            _ = PumpLinesSafeAsync(stdout, line => LogLine($"[{label} stdout] {line}"));
            _ = PumpLinesSafeAsync(stderr, line =>
            {
                LogLine($"[{label} stderr] {line}");
                if (stderrTail is not null)
                {
                    lock (stderrTail)
                    {
                        stderrTail.Add(Logging.Redact(line));
                        if (stderrTail.Count > 10) stderrTail.RemoveAt(0);
                    }
                }
            });
        }
        catch
        {
        }
    }

    internal const int MaxChildLineBytes = 8193;

    private static async Task PumpLinesSafeAsync(Stream stream, Action<string> onLine)
    {
        try
        {
            await PumpLinesAsync(stream, onLine).ConfigureAwait(false);
        }
        catch
        {
        }
    }

    internal static async Task PumpLinesAsync(Stream stream, Action<string> onLine)
    {
        var chunk = new byte[4096];
        var lines = new ChildLineAssembler(onLine);
        while (true)
        {
            var read = await stream.ReadAsync(chunk.AsMemory()).ConfigureAwait(false);
            if (read == 0) break;
            lines.Feed(chunk, read);
        }
        lines.Flush();
    }

    internal sealed class ChildLineAssembler
    {
        private readonly Action<string> _onLine;
        private readonly byte[] _line = new byte[MaxChildLineBytes];
        private int _length;
        private bool _any;

        public ChildLineAssembler(Action<string> onLine) => _onLine = onLine;

        public void Feed(byte[] chunk, int count)
        {
            var offset = 0;
            while (offset < count)
            {
                var span = chunk.AsSpan(offset, count - offset);
                var newline = span.IndexOf((byte)'\n');
                var take = newline < 0 ? span.Length : newline;
                if (take > 0) _any = true;
                var copy = Math.Min(MaxChildLineBytes - _length, take);
                if (copy > 0)
                {
                    span.Slice(0, copy).CopyTo(_line.AsSpan(_length));
                    _length += copy;
                }
                if (newline < 0) return;
                Emit();
                offset += newline + 1;
            }
        }

        public void Flush()
        {
            if (_any) Emit();
        }

        private void Emit()
        {
            var end = _length;
            if (end > 0 && _line[end - 1] == (byte)'\r') end--;
            _length = 0;
            _any = false;
            if (end == 0) return;
            _onLine(System.Text.Encoding.UTF8.GetString(_line, 0, end));
        }
    }

    internal static string ReapStatusText(ReapStatus status) => status switch
    {
        ReapStatus.CleanedOrphan => "cleaned-orphan",
        ReapStatus.CleanedDead => "cleaned-dead",
        ReapStatus.Live => "live",
        ReapStatus.Blocked => "blocked",
        _ => "absent",
    };

    internal static string BuildDaemonRecoveryText(string detail)
    {
        var lines = new[]
        {
            "A previous SigmaShake install left an ssg daemon running that this",
            "process can't terminate (likely launched as Administrator).",
            "",
            detail,
            "",
            "Unblock it from an elevated PowerShell:",
            "  Get-Process ssg | Stop-Process -Force",
            "  Remove-Item -Recurse -Force \"$env:USERPROFILE\\.sigmashake\\run\"",
            "",
            "Then relaunch SigmaShake Desktop.",
        };
        return string.Join("\n", lines);
    }

    internal static string BuildServeRecoveryText(string detail)
    {
        var lines = new[]
        {
            "A previous SigmaShake install left an ssg serve process running that",
            "this process can't terminate (likely launched as Administrator).",
            "",
            detail,
            "",
            "Unblock it from an elevated PowerShell:",
            "  Get-Process ssg | Stop-Process -Force",
            "  Remove-Item -Force \"$env:USERPROFILE\\.sigmashake\\servd.pid\"",
            "",
            "Then relaunch SigmaShake Desktop.",
        };
        return string.Join("\n", lines);
    }
}

internal readonly record struct RespawnState(
    int AttemptCount,
    DateTime? LastAttemptAt,
    DateTime? LastHealthyAt,
    bool MaxAttemptsSurfaced)
{
    public static readonly RespawnState Initial = new(0, null, null, false);
}

internal enum RespawnAction
{
    NoAction,

    RespawnNow,

    WaitBackoff,

    Suppressed,

    MaxAttemptsExceeded,
}

internal readonly record struct RespawnDecision(RespawnAction Action, RespawnState NextState);

internal static class DaemonRespawnPolicy
{
    internal const int MaxAttempts = 5;

    internal static readonly TimeSpan BaseBackoff = TimeSpan.FromSeconds(2);

    internal static readonly TimeSpan MaxBackoff = TimeSpan.FromSeconds(60);

    internal static readonly TimeSpan SustainedHealthyReset = TimeSpan.FromMinutes(2);

    internal static TimeSpan BackoffFor(int attemptNumber)
    {
        if (attemptNumber <= 1) return TimeSpan.Zero;
        double ms = BaseBackoff.TotalMilliseconds * Math.Pow(2, attemptNumber - 2);
        return TimeSpan.FromMilliseconds(Math.Min(ms, MaxBackoff.TotalMilliseconds));
    }

    internal static RespawnDecision Evaluate(
        RespawnState state, bool crashDetected, bool cleanStopRequested, DateTime now)
    {
        if (cleanStopRequested)
        {
            return new RespawnDecision(RespawnAction.Suppressed, state);
        }

        if (!crashDetected)
        {
            var streakStart = state.LastHealthyAt ?? now;
            bool sustained = state.AttemptCount > 0 && now - streakStart >= SustainedHealthyReset;
            var healthyState = sustained
                ? RespawnState.Initial with { LastHealthyAt = streakStart }
                : state with { LastHealthyAt = streakStart };
            return new RespawnDecision(RespawnAction.NoAction, healthyState);
        }

        var broken = state with { LastHealthyAt = null };

        if (broken.AttemptCount >= MaxAttempts)
        {
            return new RespawnDecision(RespawnAction.MaxAttemptsExceeded, broken with { MaxAttemptsSurfaced = true });
        }

        int nextAttempt = broken.AttemptCount + 1;
        var backoff = BackoffFor(nextAttempt);
        if (broken.LastAttemptAt is { } last && now - last < backoff)
        {
            return new RespawnDecision(RespawnAction.WaitBackoff, broken);
        }

        return new RespawnDecision(
            RespawnAction.RespawnNow,
            broken with { AttemptCount = nextAttempt, LastAttemptAt = now, MaxAttemptsSurfaced = false });
    }
}
