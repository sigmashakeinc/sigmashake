using System;
using System.Collections.Generic;
using System.Diagnostics;
using System.Linq;
using System.Net;
using System.Net.Sockets;
using System.Threading.Tasks;
using SigmaShake.Desktop.Core;
using SigmaShake.Desktop.Daemon;
using Xunit;

namespace SigmaShake.Desktop.Tests;

[Collection("DaemonPorts")]
public sealed class DaemonVersionReconcileTests
{
    private static readonly DateTime T0 = new(2026, 1, 1, 0, 0, 0, DateTimeKind.Utc);
    private static readonly TimeSpan Cooldown = TimeSpan.FromSeconds(30);

    [Fact]
    public void DecideReconcile_VersionsMatch_None_EvenWithNoPriorAction()
    {
        var d = DaemonManager.DecideReconcile("1.1.8", "1.1.8", ownPid: true, lastActionAt: null, now: T0, cooldown: Cooldown);
        Assert.Equal(DaemonManager.ReconcileAction.None, d.Action);
    }

    [Fact]
    public void DecideReconcile_VersionsMatch_None_NeverRateLimited_RegardlessOfRecentAction()
    {
        var d = DaemonManager.DecideReconcile(
            "1.1.8", "1.1.8", ownPid: true, lastActionAt: T0, now: T0.AddSeconds(1), cooldown: Cooldown);
        Assert.Equal(DaemonManager.ReconcileAction.None, d.Action);
    }

    [Fact]
    public void DecideReconcile_Differs_OwnPid_NoPriorAction_Recycle()
    {
        var d = DaemonManager.DecideReconcile("1.1.6", "1.1.8", ownPid: true, lastActionAt: null, now: T0, cooldown: Cooldown);
        Assert.Equal(DaemonManager.ReconcileAction.Recycle, d.Action);
    }

    [Fact]
    public void DecideReconcile_Differs_ForeignPid_NoPriorAction_ReportForeign()
    {
        var d = DaemonManager.DecideReconcile("1.1.6", "1.1.8", ownPid: false, lastActionAt: null, now: T0, cooldown: Cooldown);
        Assert.Equal(DaemonManager.ReconcileAction.ReportForeign, d.Action);
    }

    [Fact]
    public void DecideReconcile_Differs_OwnPid_WithinCooldown_RateLimited_NotRecycle()
    {
        var d = DaemonManager.DecideReconcile(
            "1.1.6", "1.1.8", ownPid: true, lastActionAt: T0, now: T0.AddSeconds(5), cooldown: Cooldown);
        Assert.Equal(DaemonManager.ReconcileAction.RateLimited, d.Action);
    }

    [Fact]
    public void DecideReconcile_Differs_ForeignPid_WithinCooldown_RateLimited_NotReportForeign()
    {
        var d = DaemonManager.DecideReconcile(
            "1.1.6", "1.1.8", ownPid: false, lastActionAt: T0, now: T0.AddSeconds(5), cooldown: Cooldown);
        Assert.Equal(DaemonManager.ReconcileAction.RateLimited, d.Action);
    }

    [Fact]
    public void DecideReconcile_Differs_OwnPid_CooldownElapsed_RecycleAgain()
    {
        var d = DaemonManager.DecideReconcile(
            "1.1.6", "1.1.8", ownPid: true, lastActionAt: T0, now: T0.Add(Cooldown), cooldown: Cooldown);
        Assert.Equal(DaemonManager.ReconcileAction.Recycle, d.Action);
    }

    [Fact]
    public void DecideReconcile_Differs_CooldownBoundary_ExactlyAtCooldown_IsNotRateLimited()
    {
        var d = DaemonManager.DecideReconcile(
            "1.1.6", "1.1.8", ownPid: false, lastActionAt: T0, now: T0.Add(Cooldown), cooldown: Cooldown);
        Assert.Equal(DaemonManager.ReconcileAction.ReportForeign, d.Action);
    }

    [Fact]
    public void DecideReconcile_UnknownLiveVersion_NeverEqualsAKnownOnDiskVersion_Recycles()
    {
        var d = DaemonManager.DecideReconcile(null, "1.1.8", ownPid: true, lastActionAt: null, now: T0, cooldown: Cooldown);
        Assert.Equal(DaemonManager.ReconcileAction.Recycle, d.Action);
    }

    private const string LiveVer = "1.1.9-dev.f4a18e5493";
    private const string DiskVer = "0.0.0-dev+884974595ea2";
    private const long Newer = 1_781_000_000;
    private const long Older = 1_780_990_000;

    [Fact]
    public void DecideReconcile_LiveCommitNewerThanOnDisk_RefusesDowngrade()
    {
        var d = DaemonManager.DecideReconcile(LiveVer, DiskVer, ownPid: true, lastActionAt: null, now: T0, cooldown: Cooldown,
            liveCommitUnix: Newer, onDiskCommitUnix: Older);
        Assert.Equal(DaemonManager.ReconcileAction.RefuseDowngrade, d.Action);
    }

    [Fact]
    public void DecideReconcile_LiveKnown_OnDiskUnknown_RefusesDowngrade()
    {
        var d = DaemonManager.DecideReconcile(LiveVer, DiskVer, ownPid: true, lastActionAt: null, now: T0, cooldown: Cooldown,
            liveCommitUnix: Newer, onDiskCommitUnix: 0);
        Assert.Equal(DaemonManager.ReconcileAction.RefuseDowngrade, d.Action);
    }

    [Fact]
    public void DecideReconcile_OnDiskCommitNewer_Recycles()
    {
        var d = DaemonManager.DecideReconcile(DiskVer, LiveVer, ownPid: true, lastActionAt: null, now: T0, cooldown: Cooldown,
            liveCommitUnix: Older, onDiskCommitUnix: Newer);
        Assert.Equal(DaemonManager.ReconcileAction.Recycle, d.Action);
    }

    [Fact]
    public void DecideReconcile_LiveUnknown_AllowsRecycle()
    {
        var d = DaemonManager.DecideReconcile(LiveVer, DiskVer, ownPid: true, lastActionAt: null, now: T0, cooldown: Cooldown,
            liveCommitUnix: 0, onDiskCommitUnix: Older);
        Assert.Equal(DaemonManager.ReconcileAction.Recycle, d.Action);
    }

    [Fact]
    public void DecideReconcile_AllowDowngrade_OverridesRefusal()
    {
        var d = DaemonManager.DecideReconcile(LiveVer, DiskVer, ownPid: true, lastActionAt: null, now: T0, cooldown: Cooldown,
            liveCommitUnix: Newer, onDiskCommitUnix: Older, allowDowngrade: true);
        Assert.Equal(DaemonManager.ReconcileAction.Recycle, d.Action);
    }

    [Fact]
    public void DecideReconcile_Refusal_IsNotRateLimited_AndForeignPidIsAlsoRefused()
    {
        var d = DaemonManager.DecideReconcile(LiveVer, DiskVer, ownPid: false, lastActionAt: T0, now: T0.AddSeconds(1), cooldown: Cooldown,
            liveCommitUnix: Newer, onDiskCommitUnix: Older);
        Assert.Equal(DaemonManager.ReconcileAction.RefuseDowngrade, d.Action);
    }

    [Fact]
    public void DecideReconcile_EqualVersions_StillNone_EvenIfCommitTimesDiffer()
    {
        var d = DaemonManager.DecideReconcile("1.1.8", "1.1.8", ownPid: true, lastActionAt: null, now: T0, cooldown: Cooldown,
            liveCommitUnix: Newer, onDiskCommitUnix: Older);
        Assert.Equal(DaemonManager.ReconcileAction.None, d.Action);
    }

    private static int GetFreeLoopbackPort()
    {
        var l = new TcpListener(IPAddress.Loopback, 0);
        l.Start();
        try
        {
            return ((IPEndPoint)l.LocalEndpoint).Port;
        }
        finally
        {
            l.Stop();
        }
    }

    private static Process StartBenignChild()
    {
        var psi = new ProcessStartInfo("cmd.exe", "/c exit 0")
        {
            UseShellExecute = false,
            CreateNoWindow = true,
            RedirectStandardOutput = true,
            RedirectStandardError = true,
        };
        return Process.Start(psi)!;
    }

    private static DaemonManager NewManagerWithNoActionSeams(int port)
    {
        return new DaemonManager
        {
            ActiveDashboardPort = port,
            DiscoverReconcileCandidates = () =>
                new[] { new SsgBinaryResolver.Candidate(SsgBinaryResolver.KindBundled, "C:\\bundled\\ssg.exe") },
            ReconcileVersionReader = _ => "1.1.8",
        };
    }

    [Fact]
    public async Task TickVersionReconcileAsync_VersionsMatch_TakesNoAction()
    {
        var port = GetFreeLoopbackPort();
        var mgr = NewManagerWithNoActionSeams(port);
        mgr.ProbeServeForReconcile = _ => Task.FromResult<DaemonManager.ServeInfo?>(new DaemonManager.ServeInfo("1.1.8", 12345));

        int shutdownCalls = 0;
        mgr.RequestGracefulShutdown = (_, _) => { shutdownCalls++; return Task.FromResult(true); };
        int spawnCalls = 0;
        mgr.SpawnProcess = (exe, args, env, cwd, label) =>
        {
            spawnCalls++;
            return new SpawnResult(false, null, new FormattedSpawnError("stub", "unused"));
        };

        await mgr.TickVersionReconcileAsync(new Dictionary<string, string>());

        Assert.Equal(0, shutdownCalls);
        Assert.Equal(0, spawnCalls);
        Assert.Null(mgr.ForeignDashboardVersionWarning);
    }

    [Fact]
    public async Task TickVersionReconcileAsync_NoActiveDashboardPort_NoOps()
    {
        var mgr = new DaemonManager
        {
            DiscoverReconcileCandidates = () =>
                new[] { new SsgBinaryResolver.Candidate(SsgBinaryResolver.KindBundled, "C:\\bundled\\ssg.exe") },
            ReconcileVersionReader = _ => "1.1.8",
        };
        int probeCalls = 0;
        mgr.ProbeServeForReconcile = _ => { probeCalls++; return Task.FromResult<DaemonManager.ServeInfo?>(null); };

        await mgr.TickVersionReconcileAsync(new Dictionary<string, string>());

        Assert.Equal(0, probeCalls);
    }

    [Fact]
    public async Task TickVersionReconcileAsync_DiffersForeignPid_ReportsOnly_NeverSignals()
    {
        var port = GetFreeLoopbackPort();
        var mgr = NewManagerWithNoActionSeams(port);
        mgr.ProbeServeForReconcile = _ => Task.FromResult<DaemonManager.ServeInfo?>(new DaemonManager.ServeInfo("1.1.6", 999999));

        int shutdownCalls = 0;
        mgr.RequestGracefulShutdown = (_, _) => { shutdownCalls++; return Task.FromResult(true); };
        int spawnCalls = 0;
        mgr.SpawnProcess = (exe, args, env, cwd, label) =>
        {
            spawnCalls++;
            return new SpawnResult(false, null, new FormattedSpawnError("stub", "unused"));
        };

        await mgr.TickVersionReconcileAsync(new Dictionary<string, string>());

        Assert.Equal(0, shutdownCalls);
        Assert.Equal(0, spawnCalls);
        Assert.NotNull(mgr.ForeignDashboardVersionWarning);
        Assert.Contains("not owned by Desktop", mgr.ForeignDashboardVersionWarning);
        Assert.Contains("999999", mgr.ForeignDashboardVersionWarning);
    }

    [Fact]
    public async Task TickVersionReconcileAsync_DiffersOwnPid_RecyclesOnSamePort_WithSupervisorEnv_NeverAltPort()
    {
        var port = GetFreeLoopbackPort();
        var mgr = NewManagerWithNoActionSeams(port);

        using var owned = StartBenignChild();
        mgr.SupervisedServer = owned;
        mgr.ProbeServeForReconcile = _ => Task.FromResult<DaemonManager.ServeInfo?>(new DaemonManager.ServeInfo("1.1.6", owned.Id));

        int shutdownCalls = 0;
        mgr.RequestGracefulShutdown = (p, opId) =>
        {
            shutdownCalls++;
            Assert.Equal(port, p);
            Assert.False(string.IsNullOrEmpty(opId));
            return Task.FromResult(true);
        };

        IReadOnlyList<string>? capturedArgs = null;
        IDictionary<string, string>? capturedEnv = null;
        mgr.SpawnProcess = (exe, args, env, cwd, label) =>
        {
            capturedArgs = args.ToList();
            capturedEnv = env;
            return new SpawnResult(false, null, new FormattedSpawnError("stub", "unused"));
        };

        IDictionary<string, string> env;
        lock (TestEnv.EnvGate)
        {
            env = SsgPath.SsgEnv();
        }
        await mgr.TickVersionReconcileAsync(env);

        Assert.Equal(1, shutdownCalls);
        Assert.NotNull(capturedArgs);
        Assert.Equal(new[] { "serve", "--port", port.ToString(System.Globalization.CultureInfo.InvariantCulture) }, capturedArgs);
        Assert.DoesNotContain("5600", capturedArgs!);
        Assert.NotNull(capturedEnv);
        Assert.True(capturedEnv!.ContainsKey("SSG_SUPERVISOR"));
        Assert.Equal("desktop-windows", capturedEnv["SSG_SUPERVISOR"]);
    }

    [Fact]
    public async Task TickVersionReconcileAsync_NoResolvableCandidate_NoOps()
    {
        var port = GetFreeLoopbackPort();
        var mgr = new DaemonManager
        {
            ActiveDashboardPort = port,
            DiscoverReconcileCandidates = () => Array.Empty<SsgBinaryResolver.Candidate>(),
        };
        int probeCalls = 0;
        mgr.ProbeServeForReconcile = _ => { probeCalls++; return Task.FromResult<DaemonManager.ServeInfo?>(null); };

        await mgr.TickVersionReconcileAsync(new Dictionary<string, string>());

        Assert.Equal(0, probeCalls);
    }

    [Fact]
    public async Task TickVersionReconcileAsync_ProbeUnreachable_DoesNotTreatAsDrift()
    {
        var port = GetFreeLoopbackPort();
        var mgr = NewManagerWithNoActionSeams(port);
        mgr.ProbeServeForReconcile = _ => Task.FromResult<DaemonManager.ServeInfo?>(null);

        int shutdownCalls = 0;
        mgr.RequestGracefulShutdown = (_, _) => { shutdownCalls++; return Task.FromResult(true); };

        await mgr.TickVersionReconcileAsync(new Dictionary<string, string>());

        Assert.Equal(0, shutdownCalls);
        Assert.Null(mgr.ForeignDashboardVersionWarning);
    }

    private static DaemonManager NewDowngradeManager(int port, Process owned, long liveUnix, long diskUnix, bool allow)
    {
        var mgr = new DaemonManager
        {
            ActiveDashboardPort = port,
            DiscoverReconcileCandidates = () =>
                new[] { new SsgBinaryResolver.Candidate(SsgBinaryResolver.KindBundled, "C:\\bundled\\ssg.exe") },
            ReconcileVersionReader = _ => "0.0.0-dev+884974595ea2",
            ReconcileBuildInfoReader = _ => new SsgBuildInfo("0.0.0-dev+884974595ea2", "884974595ea2", diskUnix),
            ReconcileAllowDowngrade = () => allow,
            SupervisedServer = owned,
        };
        mgr.ProbeServeForReconcile = _ => Task.FromResult<DaemonManager.ServeInfo?>(
            new DaemonManager.ServeInfo("1.1.9-dev.f4a18e5493", owned.Id, liveUnix));
        return mgr;
    }

    [Fact]
    public async Task TickVersionReconcileAsync_OnDiskOlder_RefusesDowngrade_NoShutdownNoSpawn()
    {
        var port = GetFreeLoopbackPort();
        using var owned = StartBenignChild();
        var mgr = NewDowngradeManager(port, owned, liveUnix: Newer, diskUnix: Older, allow: false);

        int shutdownCalls = 0;
        mgr.RequestGracefulShutdown = (_, _) => { shutdownCalls++; return Task.FromResult(true); };
        int spawnCalls = 0;
        mgr.SpawnProcess = (exe, args, env, cwd, label) =>
        {
            spawnCalls++;
            return new SpawnResult(false, null, new FormattedSpawnError("stub", "unused"));
        };

        await mgr.TickVersionReconcileAsync(new Dictionary<string, string>());
        await mgr.TickVersionReconcileAsync(new Dictionary<string, string>());

        Assert.Equal(0, shutdownCalls);
        Assert.Equal(0, spawnCalls);
        Assert.Null(mgr.ForeignDashboardVersionWarning);
    }

    [Fact]
    public async Task TickVersionReconcileAsync_OnDiskOlder_AllowDowngradeEnv_Recycles()
    {
        var port = GetFreeLoopbackPort();
        using var owned = StartBenignChild();
        var mgr = NewDowngradeManager(port, owned, liveUnix: Newer, diskUnix: Older, allow: true);

        int shutdownCalls = 0;
        mgr.RequestGracefulShutdown = (_, _) => { shutdownCalls++; return Task.FromResult(true); };
        mgr.SpawnProcess = (exe, args, env, cwd, label) =>
            new SpawnResult(false, null, new FormattedSpawnError("stub", "unused"));

        await mgr.TickVersionReconcileAsync(new Dictionary<string, string>());

        Assert.Equal(1, shutdownCalls);
    }
}
