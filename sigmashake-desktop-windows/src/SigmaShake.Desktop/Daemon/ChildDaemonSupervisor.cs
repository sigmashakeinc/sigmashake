using System.Diagnostics;
using System.Globalization;
using System.Net.Http;
using System.Text.Json;
using SigmaShake.Desktop.Core;

namespace SigmaShake.Desktop.Daemon;

internal enum ChildIdentityKind
{
    ServiceHeader,

    ServiceJson,
}

internal sealed record ChildDaemonSpec(
    string Name,
    string ExeName,
    int Port,
    string ServiceId,
    ChildIdentityKind Identity,
    string[] Args,
    IReadOnlyDictionary<string, string> Env)
{
    internal const int VitalsPort = 7914;
    internal const int OpenrigPort = 7957;

    internal static ChildDaemonSpec Vitals() => new(
        "vitals",
        "sigmashake-vitals.exe",
        VitalsPort,
        "sigmashake-vitals",
        ChildIdentityKind.ServiceHeader,
        new[] { "daemon", "--no-ui", "--listen", "127.0.0.1:" + VitalsPort.ToString(CultureInfo.InvariantCulture) },
        new Dictionary<string, string>());

    internal static ChildDaemonSpec Openrig(string logFile) => new(
        "openrig",
        "openrigd.exe",
        OpenrigPort,
        "openrigd",
        ChildIdentityKind.ServiceJson,
        new[] { "--no-ui", "--log-file", logFile },
        new Dictionary<string, string>
        {
            ["OPENRIG_ADDR"] = "127.0.0.1:" + OpenrigPort.ToString(CultureInfo.InvariantCulture),
        });

    internal static IReadOnlyList<ChildDaemonSpec> Defaults(string home) => new[]
    {
        Vitals(),
        Openrig(Path.Combine(home, "openrigd.log")),
    };
}

internal enum ChildOutcome
{
    Started,
    Adopted,
    AlreadyRunning,
    SkippedNoBinary,
    SkippedPortBusy,
    SkippedSpawnFailed,
    SkippedNotReady,
    SkippedForeignHolder,
    Failed,
}

internal readonly record struct ChildResult(string Name, ChildOutcome Outcome, string Detail);

internal readonly record struct ChildProbe(bool Reachable, bool IsSameDaemon);

internal interface IChildProcess
{
    int Id { get; }

    bool HasExited { get; }

    int? ExitCode { get; }

    void Kill();
}

internal sealed class ProcessChild : IChildProcess
{
    private readonly Process? _process;

    internal ProcessChild(Process? process) => _process = process;

    public int Id => _process?.Id ?? 0;

    public bool HasExited
    {
        get
        {
            if (_process is null) return true;
            try { return _process.HasExited; }
            catch { return true; }
        }
    }

    public int? ExitCode
    {
        get
        {
            try { return _process is { HasExited: true } p ? p.ExitCode : null; }
            catch { return null; }
        }
    }

    public void Kill()
    {
        try
        {
            if (_process is { HasExited: false } p) p.Kill(entireProcessTree: true);
        }
        catch
        {
        }
    }
}

internal sealed record ChildLaunch(
    string Exe,
    string[] Args,
    IDictionary<string, string> Env,
    string? Cwd,
    string Label);

internal sealed record ChildLaunchResult(IChildProcess? Child, string? Error);

internal sealed class ChildDaemonSupervisor
{
    internal const int ReadyAttempts = 50;

    internal const int ProbeTimeoutMs = 1500;

    internal const string DashboardUrlEnv = "SSG_DASHBOARD_URL";

    private static readonly HttpClient Http = new(new SocketsHttpHandler
    {
        AllowAutoRedirect = false,
        UseProxy = false,
        PooledConnectionLifetime = TimeSpan.FromSeconds(2),
    })
    {
        Timeout = Timeout.InfiniteTimeSpan,
    };

    internal Func<string, string?> FindBinary = exe => BundledBinary(AppContext.BaseDirectory, exe);

    internal Func<ChildLaunch, ChildLaunchResult> Launch = DefaultLaunch;

    internal Func<int?, bool> Supervise = JobObject.SuperviseChildDaemon;

    internal Func<ChildDaemonSpec, int, Task<ChildProbe>> Probe = ProbeAsync;

    internal Func<int, Task<bool>> IsPortBindable = PortProbe.IsPortBindableAsync;

    internal Func<int, Task<bool>> WaitReady =
        port => PortProbe.WaitForPortAsync(port, ReadyAttempts, 200, 250);

    internal Func<int, int, Task<bool>> OwnerProof = (pid, port) => ServeProof.SpawnOwnerProofOf(pid, port);

    internal Func<int, IReadOnlySet<int>> HoldersOf = port => ServeProof.Holders(port);

    internal Func<int, string?> ImagePathOf = pid => ServeProof.ImagePathOf(pid);

    internal Func<IDictionary<string, string>> BaseEnv = () => SsgPath.SsgEnv();

    internal Func<string> HomeDir = () =>
    {
        var home = Paths.SigmashakeHome();
        try { Directory.CreateDirectory(home); }
        catch { }
        return home;
    };

    internal Action<string> Log = Logging.Log;

    internal Action<IChildProcess>? AfterLaunch;

    private readonly SemaphoreSlim _gate = new(1, 1);
    private readonly object _lock = new();
    private readonly Dictionary<string, IChildProcess> _owned = new(StringComparer.Ordinal);
    private bool _stopped;

    internal int OwnedCount
    {
        get
        {
            lock (_lock) return _owned.Count;
        }
    }

    internal async Task<IReadOnlyList<ChildResult>> StartAllAsync(DaemonHandles? handles)
    {
        var results = new List<ChildResult>();
        if (handles is null) return results;
        await _gate.WaitAsync().ConfigureAwait(false);
        try
        {
            string home;
            try { home = HomeDir(); }
            catch (Exception e)
            {
                Log($"child daemons: skipped - the user-data folder is not readable: {e.Message}");
                return results;
            }
            foreach (var spec in ChildDaemonSpec.Defaults(home))
            {
                if (IsStopped) break;
                results.Add(await StartOneAsync(spec, home, handles.DashboardPort).ConfigureAwait(false));
            }
        }
        finally
        {
            _gate.Release();
        }
        return results;
    }

    private bool IsStopped
    {
        get
        {
            lock (_lock) return _stopped;
        }
    }

    private async Task<ChildResult> StartOneAsync(ChildDaemonSpec spec, string home, int servePort)
    {
        try
        {
            return await StartOneCoreAsync(spec, home, servePort).ConfigureAwait(false);
        }
        catch (Exception e)
        {
            var line = $"child daemons: {spec.Name} failed to start: {e.Message}";
            Log(line);
            return new ChildResult(spec.Name, ChildOutcome.Failed, line);
        }
    }

    private ChildResult Done(ChildDaemonSpec spec, ChildOutcome outcome, string line)
    {
        Log(line);
        return new ChildResult(spec.Name, outcome, line);
    }

    private async Task<ChildResult> StartOneCoreAsync(ChildDaemonSpec spec, string home, int servePort)
    {
        lock (_lock)
        {
            if (_owned.TryGetValue(spec.Name, out var running))
            {
                if (!running.HasExited)
                {
                    return new ChildResult(spec.Name, ChildOutcome.AlreadyRunning, "already running");
                }
                _owned.Remove(spec.Name);
            }
        }

        var probe = await Probe(spec, ProbeTimeoutMs).ConfigureAwait(false);
        if (probe.Reachable)
        {
            if (probe.IsSameDaemon && HolderIsThisDaemon(spec))
            {
                return Done(spec, ChildOutcome.Adopted,
                    $"child daemons: adopted the running {spec.Name} on 127.0.0.1:{spec.Port}; " +
                    "this app does not own it and leaves it running at quit");
            }
            return Done(spec, ChildOutcome.SkippedPortBusy, BusyLine(spec));
        }
        if (!await IsPortBindable(spec.Port).ConfigureAwait(false))
        {
            return Done(spec, ChildOutcome.SkippedPortBusy, BusyLine(spec));
        }

        var exe = FindBinary(spec.ExeName);
        if (exe is null)
        {
            return Done(spec, ChildOutcome.SkippedNoBinary,
                $"child daemons: {spec.Name} skipped - {spec.ExeName} is not bundled in this install " +
                $"(expected in {Path.Combine(AppContext.BaseDirectory, "binaries")}). " +
                "Reinstall SigmaShake Desktop to restore it. The app works without it.");
        }

        var env = BuildEnv(spec, servePort);
        var launched = Launch(new ChildLaunch(exe, spec.Args, env, home, spec.Name));
        if (launched.Child is not { } child)
        {
            return Done(spec, ChildOutcome.SkippedSpawnFailed,
                $"child daemons: {spec.Name} skipped - {spec.ExeName} did not start: {launched.Error ?? "unknown error"}");
        }
        AfterLaunch?.Invoke(child);
        lock (_lock)
        {
            _owned[spec.Name] = child;
        }

        if (!Supervise(child.Id))
        {
            Log($"child daemons: warning - {spec.Name} PID={child.Id} not assigned to the Windows Job Object - " +
                "a crash of the app may leave it running (a normal quit still ends it)");
        }

        if (!await WaitReady(spec.Port).ConfigureAwait(false))
        {
            var why = child.HasExited
                ? $"exited (code {child.ExitCode?.ToString(CultureInfo.InvariantCulture) ?? "unknown"}) before it answered"
                : "did not answer";
            End(spec.Name, child);
            return Done(spec, ChildOutcome.SkippedNotReady,
                $"child daemons: {spec.Name} skipped - {spec.ExeName} {why} on port {spec.Port}. " +
                $"See {Path.Combine(home, spec.Name == "openrig" ? "openrigd.log" : "desktop.<date>.log")} for the reason.");
        }

        if (!await OwnerProof(child.Id, spec.Port).ConfigureAwait(false))
        {
            End(spec.Name, child);
            return Done(spec, ChildOutcome.SkippedForeignHolder,
                $"child daemons: {spec.Name} skipped - port {spec.Port} is held by another program, not by the " +
                $"{spec.ExeName} that this app started (PID={child.Id}). The child was ended.");
        }
        var verify = await Probe(spec, ProbeTimeoutMs).ConfigureAwait(false);
        if (!verify.IsSameDaemon)
        {
            End(spec.Name, child);
            return Done(spec, ChildOutcome.SkippedForeignHolder,
                $"child daemons: {spec.Name} skipped - port {spec.Port} does not answer as {spec.ServiceId}. " +
                "The child was ended.");
        }

        if (IsStopped)
        {
            End(spec.Name, child);
            return new ChildResult(spec.Name, ChildOutcome.SkippedNotReady, "the app is stopping");
        }

        return Done(spec, ChildOutcome.Started,
            $"child daemons: started {spec.Name} PID={child.Id} on 127.0.0.1:{spec.Port}");
    }

    private static string BusyLine(ChildDaemonSpec spec) =>
        $"child daemons: {spec.Name} skipped - port {spec.Port} is in use by another program. " +
        $"Close that program ('netstat -ano | findstr :{spec.Port}' shows its process id), then restart " +
        $"SigmaShake Desktop. The {spec.Name} page stays unavailable until then.";

    private bool HolderIsThisDaemon(ChildDaemonSpec spec)
    {
        IReadOnlySet<int> holders;
        try { holders = HoldersOf(spec.Port); }
        catch { return false; }
        foreach (var pid in holders)
        {
            string? image;
            try { image = ImagePathOf(pid); }
            catch { image = null; }
            if (image is not null
                && string.Equals(image[(image.LastIndexOfAny(new[] { '\\', '/' }) + 1)..], spec.ExeName,
                    StringComparison.OrdinalIgnoreCase))
            {
                return true;
            }
        }
        return false;
    }

    private IDictionary<string, string> BuildEnv(ChildDaemonSpec spec, int servePort)
    {
        var env = DaemonManager.ScrubTokens(BaseEnv()) ?? new Dictionary<string, string>(StringComparer.OrdinalIgnoreCase);
        foreach (var (key, value) in spec.Env) env[key] = value;
        env.Remove(DashboardUrlEnv);
        if (servePort is > 0 and <= 65535 && !LiveDashboardPort.IsRevoked(servePort))
        {
            env[DashboardUrlEnv] = string.Create(CultureInfo.InvariantCulture, $"http://127.0.0.1:{servePort}");
        }
        return env;
    }

    private void End(string name, IChildProcess child)
    {
        try { child.Kill(); }
        catch { }
        lock (_lock)
        {
            if (_owned.TryGetValue(name, out var held) && ReferenceEquals(held, child)) _owned.Remove(name);
        }
    }

    internal void StopAll()
    {
        KeyValuePair<string, IChildProcess>[] owned;
        lock (_lock)
        {
            _stopped = true;
            owned = _owned.ToArray();
            _owned.Clear();
        }
        foreach (var (name, child) in owned)
        {
            try
            {
                child.Kill();
                Log($"child daemons: ended {name} PID={child.Id}");
            }
            catch (Exception e)
            {
                Log($"child daemons: could not end {name}: {e.Message}");
            }
        }
    }

    internal static string? BundledBinary(string baseDir, string exe)
    {
        var path = Path.Combine(baseDir, "binaries", exe);
        return File.Exists(path) ? path : null;
    }

    internal static bool IdentityMatches(ChildDaemonSpec spec, int status, string? serviceHeader, string body)
    {
        if (spec.Identity == ChildIdentityKind.ServiceHeader)
        {
            return (status == 200 || status == 503)
                && string.Equals(serviceHeader, spec.ServiceId, StringComparison.OrdinalIgnoreCase);
        }
        if (status != 200) return false;
        try
        {
            using var doc = JsonDocument.Parse(body);
            var root = doc.RootElement;
            return root.ValueKind == JsonValueKind.Object
                && root.TryGetProperty("service", out var service)
                && service.ValueKind == JsonValueKind.String
                && string.Equals(service.GetString(), spec.ServiceId, StringComparison.Ordinal)
                && root.TryGetProperty("ok", out var ok)
                && ok.ValueKind == JsonValueKind.True;
        }
        catch (JsonException)
        {
            return false;
        }
    }

    internal static async Task<ChildProbe> ProbeAsync(ChildDaemonSpec spec, int timeoutMs)
    {
        using var cts = new CancellationTokenSource(timeoutMs);
        try
        {
            using var request = new HttpRequestMessage(
                HttpMethod.Get,
                string.Create(CultureInfo.InvariantCulture, $"http://127.0.0.1:{spec.Port}/healthz"));
            request.Headers.Accept.ParseAdd("application/json");
            using var response = await Http.SendAsync(request, HttpCompletionOption.ResponseHeadersRead, cts.Token)
                .ConfigureAwait(false);
            string? header = null;
            if (response.Headers.TryGetValues("X-Sigmashake-Service", out var values))
            {
                header = values.FirstOrDefault();
            }
            var body = await ReadBoundedAsync(response, cts.Token).ConfigureAwait(false);
            return new ChildProbe(true, IdentityMatches(spec, (int)response.StatusCode, header, body));
        }
        catch
        {
            return new ChildProbe(false, false);
        }
    }

    private static async Task<string> ReadBoundedAsync(HttpResponseMessage response, CancellationToken ct)
    {
        const int max = 4096;
        await using var stream = await response.Content.ReadAsStreamAsync(ct).ConfigureAwait(false);
        var buffer = new byte[max];
        var total = 0;
        while (total < max)
        {
            var read = await stream.ReadAsync(buffer.AsMemory(total, max - total), ct).ConfigureAwait(false);
            if (read == 0) break;
            total += read;
        }
        return System.Text.Encoding.UTF8.GetString(buffer, 0, total);
    }

    internal static ChildLaunchResult DefaultLaunch(ChildLaunch launch)
    {
        var spawned = ProcessRunner.Spawn(launch.Exe, launch.Args, launch.Env, launch.Cwd, launch.Label);
        if (!spawned.Ok || spawned.Child is null)
        {
            return new ChildLaunchResult(null, spawned.Error?.Detail ?? "the process did not start");
        }
        DaemonManager.PipeChildOutput(spawned.Child, launch.Label);
        return new ChildLaunchResult(new ProcessChild(spawned.Child), null);
    }
}
