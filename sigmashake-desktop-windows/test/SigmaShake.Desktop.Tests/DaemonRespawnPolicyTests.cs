using System;
using System.Collections.Generic;
using System.Globalization;
using System.IO;
using SigmaShake.Desktop.Core;
using SigmaShake.Desktop.Daemon;
using Xunit;

namespace SigmaShake.Desktop.Tests;

[Collection("DaemonPorts")]
public sealed class DaemonRespawnPolicyTests
{
    private static readonly DateTime T0 = new(2026, 1, 1, 0, 0, 0, DateTimeKind.Utc);

    [Theory]
    [InlineData(true)]
    [InlineData(false)]
    public void Evaluate_CleanStopRequested_AlwaysSuppressed_StateUnchanged(bool crashDetected)
    {
        var state = new RespawnState(3, T0, null, false);

        var decision = DaemonRespawnPolicy.Evaluate(state, crashDetected, cleanStopRequested: true, now: T0);

        Assert.Equal(RespawnAction.Suppressed, decision.Action);
        Assert.Equal(state, decision.NextState);
    }

    [Fact]
    public void Evaluate_HealthyTick_FromInitial_NoAction_AttemptCountStaysZero()
    {
        var decision = DaemonRespawnPolicy.Evaluate(RespawnState.Initial, crashDetected: false, cleanStopRequested: false, now: T0);

        Assert.Equal(RespawnAction.NoAction, decision.Action);
        Assert.Equal(0, decision.NextState.AttemptCount);
        Assert.Equal(T0, decision.NextState.LastHealthyAt);
    }

    [Fact]
    public void Evaluate_FirstCrashTick_RespawnsImmediately_NoBackoffWait()
    {
        var decision = DaemonRespawnPolicy.Evaluate(RespawnState.Initial, crashDetected: true, cleanStopRequested: false, now: T0);

        Assert.Equal(RespawnAction.RespawnNow, decision.Action);
        Assert.Equal(1, decision.NextState.AttemptCount);
        Assert.Equal(T0, decision.NextState.LastAttemptAt);
        Assert.Null(decision.NextState.LastHealthyAt);
        Assert.False(decision.NextState.MaxAttemptsSurfaced);
    }

    [Fact]
    public void Evaluate_CrashTick_WithinBackoffWindow_WaitsAndDoesNotAdvanceAttemptCount()
    {
        var afterFirst = DaemonRespawnPolicy.Evaluate(RespawnState.Initial, true, false, T0).NextState;
        Assert.Equal(1, afterFirst.AttemptCount);

        var stillCrashed = DaemonRespawnPolicy.Evaluate(afterFirst, true, false, T0.AddMilliseconds(500));

        Assert.Equal(RespawnAction.WaitBackoff, stillCrashed.Action);
        Assert.Equal(afterFirst, stillCrashed.NextState);
    }

    [Fact]
    public void Evaluate_CrashTick_AfterBackoffElapses_RespawnsAgain_AttemptIncrements()
    {
        var afterFirst = DaemonRespawnPolicy.Evaluate(RespawnState.Initial, true, false, T0).NextState;

        var second = DaemonRespawnPolicy.Evaluate(afterFirst, true, false, T0.AddSeconds(2.5));

        Assert.Equal(RespawnAction.RespawnNow, second.Action);
        Assert.Equal(2, second.NextState.AttemptCount);
        Assert.Equal(T0.AddSeconds(2.5), second.NextState.LastAttemptAt);
    }

    [Theory]
    [InlineData(1, 0)]
    [InlineData(2, 2_000)]
    [InlineData(3, 4_000)]
    [InlineData(4, 8_000)]
    [InlineData(5, 16_000)]
    [InlineData(6, 32_000)]
    [InlineData(7, 60_000)]
    [InlineData(8, 60_000)]
    public void BackoffFor_DoublesFromBase_CappedAtMax(int attemptNumber, int expectedMs)
    {
        var backoff = DaemonRespawnPolicy.BackoffFor(attemptNumber);
        Assert.Equal(expectedMs, backoff.TotalMilliseconds);
    }

    [Fact]
    public void Evaluate_MaxAttemptsExhausted_SurfacesFailure_NeverRespawnsAgain()
    {
        var state = RespawnState.Initial;
        var now = T0;

        for (int i = 0; i < DaemonRespawnPolicy.MaxAttempts; i++)
        {
            var decision = DaemonRespawnPolicy.Evaluate(state, true, false, now);
            Assert.Equal(RespawnAction.RespawnNow, decision.Action);
            state = decision.NextState;
            now = now.Add(DaemonRespawnPolicy.MaxBackoff);
        }
        Assert.Equal(DaemonRespawnPolicy.MaxAttempts, state.AttemptCount);

        var exhausted = DaemonRespawnPolicy.Evaluate(state, true, false, now);
        Assert.Equal(RespawnAction.MaxAttemptsExceeded, exhausted.Action);
        Assert.True(exhausted.NextState.MaxAttemptsSurfaced);
        Assert.Equal(DaemonRespawnPolicy.MaxAttempts, exhausted.NextState.AttemptCount);

        var stillExhausted = DaemonRespawnPolicy.Evaluate(exhausted.NextState, true, false, now.AddHours(1));
        Assert.Equal(RespawnAction.MaxAttemptsExceeded, stillExhausted.Action);
    }

    [Fact]
    public void Evaluate_SustainedHealthyPeriod_ResetsAttemptCounter()
    {
        var afterFirstCrash = DaemonRespawnPolicy.Evaluate(RespawnState.Initial, true, false, T0).NextState;
        Assert.Equal(1, afterFirstCrash.AttemptCount);

        var healthyStart = DaemonRespawnPolicy.Evaluate(afterFirstCrash, false, false, T0.AddSeconds(3)).NextState;
        Assert.Equal(1, healthyStart.AttemptCount);
        Assert.Equal(T0.AddSeconds(3), healthyStart.LastHealthyAt);

        var stillNotSustained = DaemonRespawnPolicy.Evaluate(healthyStart, false, false, T0.AddSeconds(60)).NextState;
        Assert.Equal(1, stillNotSustained.AttemptCount);

        var reset = DaemonRespawnPolicy.Evaluate(
            stillNotSustained, false, false, T0.AddSeconds(3) + DaemonRespawnPolicy.SustainedHealthyReset + TimeSpan.FromSeconds(1));
        Assert.Equal(0, reset.NextState.AttemptCount);
        Assert.Null(reset.NextState.LastAttemptAt);
        Assert.False(reset.NextState.MaxAttemptsSurfaced);

        var freshCrash = DaemonRespawnPolicy.Evaluate(reset.NextState, true, false, reset.NextState.LastHealthyAt!.Value.AddMinutes(5));
        Assert.Equal(RespawnAction.RespawnNow, freshCrash.Action);
        Assert.Equal(1, freshCrash.NextState.AttemptCount);
    }

    [Fact]
    public void Evaluate_CrashDuringInProgressHealthyStreak_BreaksStreak_NoPrematureReset()
    {
        var afterFirstCrash = DaemonRespawnPolicy.Evaluate(RespawnState.Initial, true, false, T0).NextState;
        var partiallyHealthy = DaemonRespawnPolicy.Evaluate(afterFirstCrash, false, false, T0.AddSeconds(1)).NextState;
        Assert.NotNull(partiallyHealthy.LastHealthyAt);

        var crashedAgain = DaemonRespawnPolicy.Evaluate(partiallyHealthy, true, false, T0.AddSeconds(1.5));
        Assert.Null(crashedAgain.NextState.LastHealthyAt);
        Assert.Equal(RespawnAction.WaitBackoff, crashedAgain.Action);
    }

    private static int SelfPid => Environment.ProcessId;

    private static EnvScope DaemonPidSocketEnv(string dir, out string pidPath, out string sockPath)
    {
        var env = new EnvScope("SSG_DAEMON_PID", "SSG_DAEMON_SOCKET");
        pidPath = Path.Combine(dir, "evald.pid");
        sockPath = Path.Combine(dir, "evald.sock");
        env.Set("SSG_DAEMON_PID", pidPath);
        env.Set("SSG_DAEMON_SOCKET", sockPath);
        return env;
    }

    [Fact]
    public void TickHealthMonitor_NoStaleArtifacts_NoAction_DoesNotSpawn()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("respawn-absent");
            var dir = TestEnv.NewTempDir("respawn-absent-daemon");
            try
            {
                using var env = DaemonPidSocketEnv(dir, out _, out _);

                bool spawnCalled = false;
                var mgr = new DaemonManager
                {
                    ResolveSsgForRespawn = () => null,
                    SpawnProcess = (exe, args, e, cwd, label) => { spawnCalled = true; return new SpawnResult(true, null, null); },
                    SuperviseChild = _ => true,
                    Clock = () => T0,
                };

                mgr.TickHealthMonitor("C:/fake/ssg.exe", new Dictionary<string, string>());

                Assert.False(spawnCalled);
                Assert.Equal(0, mgr.RespawnState.AttemptCount);
            }
            finally { TestEnv.TryDeleteDir(dir); }
        }
    }

    [Fact]
    public void TickHealthMonitor_DeadPidStaleSocket_CrashDetected_RespawnsEvalDaemon()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("respawn-crash");
            var dir = TestEnv.NewTempDir("respawn-crash-daemon");
            var tracked = new List<System.Diagnostics.Process>();
            try
            {
                using var env = DaemonPidSocketEnv(dir, out var pidPath, out var sockPath);

                File.WriteAllText(pidPath, DeadChildPid().ToString(CultureInfo.InvariantCulture));
                File.WriteAllText(sockPath, "");

                bool spawnCalled = false;
                string[]? capturedArgs = null;
                var mgr = new DaemonManager
                {
                    ResolveSsgForRespawn = () => null,
                    SpawnProcess = (exe, args, e, cwd, label) =>
                    {
                        spawnCalled = true;
                        capturedArgs = new List<string>(args).ToArray();
                        var p = StartBenignChild(tracked);
                        return new SpawnResult(true, p, null);
                    },
                    SuperviseChild = _ => true,
                    Clock = () => T0,
                };

                mgr.TickHealthMonitor("C:/fake/ssg.exe", new Dictionary<string, string>());

                Assert.True(spawnCalled);
                Assert.NotNull(capturedArgs);
                Assert.Contains("daemon", capturedArgs);
                Assert.Equal(1, mgr.RespawnState.AttemptCount);
                Assert.Equal(T0, mgr.RespawnState.LastAttemptAt);
            }
            finally
            {
                CleanUp(tracked);
                TestEnv.TryDeleteDir(dir);
            }
        }
    }

    private static string? RespawnExeFor(
        Func<string?> resolver, string capturedPath = "C:/old/ssg.exe", Func<string, SsgBuildInfo>? buildInfo = null)
    {
        string? spawnedExe = null;
        using (TestEnv.EnterGate())
        {
            using var home = new TempHomeScope("respawn-reresolve");
            var dir = TestEnv.NewTempDir("respawn-reresolve-daemon");
            var tracked = new List<System.Diagnostics.Process>();
            try
            {
                using var env = DaemonPidSocketEnv(dir, out var pidPath, out var sockPath);
                File.WriteAllText(pidPath, DeadChildPid().ToString(CultureInfo.InvariantCulture));
                File.WriteAllText(sockPath, "");
                var mgr = new DaemonManager
                {
                    SpawnProcess = (exe, args, e, cwd, label) =>
                    {
                        spawnedExe = exe;
                        return new SpawnResult(true, StartBenignChild(tracked), null);
                    },
                    SuperviseChild = _ => true,
                    Clock = () => T0,
                    ResolveSsgForRespawn = resolver,
                };
                if (buildInfo is not null) mgr.ReconcileBuildInfoReader = buildInfo;
                mgr.TickHealthMonitor(capturedPath, new Dictionary<string, string>());
            }
            finally
            {
                CleanUp(tracked);
                TestEnv.TryDeleteDir(dir);
            }
        }
        return spawnedExe;
    }

    [Fact]
    public void TickHealthMonitor_EvalRespawn_UsesReResolvedSsgPath() =>
        Assert.Equal("C:/new/ssg.exe", RespawnExeFor(() => "C:/new/ssg.exe"));

    [Fact]
    public void TickHealthMonitor_EvalRespawn_ResolverNullOrThrows_FallsBackToStartupPath()
    {
        Assert.Equal("C:/old/ssg.exe", RespawnExeFor(() => null));
        Assert.Equal("C:/old/ssg.exe", RespawnExeFor(() => throw new InvalidOperationException("boom")));
    }

    private static SsgBuildInfo Info(long unix) => new("1.0.0", "abc", unix);

    private static string? RespawnWithExistingCaptured(
        string tag, Func<string?> resolver, Func<string, string, SsgBuildInfo> infoFor, out string captured)
    {
        var dir = TestEnv.NewTempDir(tag);
        var cap = Path.Combine(dir, "ssg.exe");
        captured = cap;
        File.WriteAllText(cap, "x");
        try { return RespawnExeFor(resolver, cap, p => infoFor(p, cap)); }
        finally { TestEnv.TryDeleteDir(dir); }
    }

    [Fact]
    public void TickHealthMonitor_EvalRespawn_ResolverReturnsOlderBuild_SpawnsCapturedPath()
    {
        var exe = RespawnWithExistingCaptured(
            "respawn-older", () => "C:/older/ssg.exe",
            (p, cap) => p == cap ? Info(2000) : Info(1000), out var captured);
        Assert.Equal(captured, exe);
    }

    [Fact]
    public void TickHealthMonitor_EvalRespawn_ResolvedBuildUnknown_SpawnsCapturedPath()
    {
        var exe = RespawnWithExistingCaptured(
            "respawn-unknown", () => "C:/unknown/ssg.exe",
            (p, cap) => p == cap ? Info(2000) : SsgBuildInfo.Unknown, out var captured);
        Assert.Equal(captured, exe);
    }

    [Fact]
    public void TickHealthMonitor_EvalRespawn_ResolverReturnsNewerBuild_SpawnsResolvedPath()
    {
        var exe = RespawnWithExistingCaptured(
            "respawn-newer", () => "C:/newer/ssg.exe",
            (p, cap) => p == cap ? Info(1000) : Info(2000), out _);
        Assert.Equal("C:/newer/ssg.exe", exe);
    }

    [Fact]
    public void PickInstalledSsg_InjectedCandidates_PicksHighestVersion()
    {
        var mgr = new DaemonManager
        {
            DiscoverReconcileCandidates = () => new[]
            {
                new SsgBinaryResolver.Candidate(SsgBinaryResolver.KindBundled, "C:/bundled/ssg.exe"),
                new SsgBinaryResolver.Candidate(SsgBinaryResolver.KindStandalone, "C:/standalone/ssg.exe"),
            },
            ReconcileVersionReader = p => p == "C:/standalone/ssg.exe" ? "1.2.0" : "1.0.0",
        };
        Assert.Equal("C:/standalone/ssg.exe", mgr.PickInstalledSsg());
    }

    [Fact]
    public void TickHealthMonitor_EvalRespawn_CapturedPathMissing_SpawnsResolvedPath() =>
        Assert.Equal(
            "C:/resolved/ssg.exe",
            RespawnExeFor(() => "C:/resolved/ssg.exe", "C:/gone/ssg.exe", _ => SsgBuildInfo.Unknown));

    private static string DaemonPidRecord(int pid) =>
        pid.ToString(CultureInfo.InvariantCulture) +
        "\n0.0.0-dev+test\nC:\\Users\\user\\.sigmashake\\bin\\ssg-go.exe\n" +
        "workspace=3458f1bab7b6\nbirth=01dd5b79b237970d\nnonce=abc\ncwd=C:\\WINDOWS\\system32\n";

    [Fact]
    public void TickHealthMonitor_LiveDaemonWithMultiLinePidRecord_NoCrash_NoUnlink_NoRespawn()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("respawn-multiline-live");
            var dir = TestEnv.NewTempDir("respawn-multiline-live-daemon");
            var tracked = new List<System.Diagnostics.Process>();
            try
            {
                using var env = DaemonPidSocketEnv(dir, out var pidPath, out var sockPath);
                var live = StartIdleDaemonLikeChild(tracked);
                File.WriteAllText(pidPath, DaemonPidRecord(live.Id));
                File.WriteAllText(sockPath, "");

                bool spawnCalled = false;
                var mgr = new DaemonManager
                {
                    ResolveSsgForRespawn = () => null,
                    SpawnProcess = (exe, args, e, cwd, label) => { spawnCalled = true; return new SpawnResult(true, null, null); },
                    SuperviseChild = _ => true,
                    Clock = () => T0,
                };

                mgr.TickHealthMonitor("C:/fake/ssg.exe", new Dictionary<string, string>());

                Assert.False(spawnCalled);
                Assert.Equal(0, mgr.RespawnState.AttemptCount);
                Assert.True(File.Exists(pidPath));
                Assert.True(File.Exists(sockPath));
            }
            finally
            {
                CleanUp(tracked);
                TestEnv.TryDeleteDir(dir);
            }
        }
    }

    [Fact]
    public void TickHealthMonitor_DeadDaemonWithMultiLinePidRecord_StillRespawns()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("respawn-multiline-dead");
            var dir = TestEnv.NewTempDir("respawn-multiline-dead-daemon");
            var tracked = new List<System.Diagnostics.Process>();
            try
            {
                using var env = DaemonPidSocketEnv(dir, out var pidPath, out var sockPath);
                File.WriteAllText(pidPath, DaemonPidRecord(DeadChildPid()));
                File.WriteAllText(sockPath, "");

                bool spawnCalled = false;
                var mgr = new DaemonManager
                {
                    ResolveSsgForRespawn = () => null,
                    SpawnProcess = (exe, args, e, cwd, label) =>
                    {
                        spawnCalled = true;
                        return new SpawnResult(true, StartBenignChild(tracked), null);
                    },
                    SuperviseChild = _ => true,
                    Clock = () => T0,
                };

                mgr.TickHealthMonitor("C:/fake/ssg.exe", new Dictionary<string, string>());

                Assert.True(spawnCalled);
                Assert.Equal(1, mgr.RespawnState.AttemptCount);
            }
            finally
            {
                CleanUp(tracked);
                TestEnv.TryDeleteDir(dir);
            }
        }
    }

    [Fact]
    public void TickHealthMonitor_DeadDaemonInSpawnCwdNamespace_Respawns_EvenWhenProcessCwdDiffers()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("respawn-ns-spawn-cwd");
            var runHome = TestEnv.NewTempDir("respawn-ns-run-home");
            var elsewhere = TestEnv.NewTempDir("respawn-ns-process-cwd");
            var tracked = new List<System.Diagnostics.Process>();
            var savedCwd = Directory.GetCurrentDirectory();
            try
            {
                Directory.CreateDirectory(Path.Combine(home.HomeDir, ".claude"));
                using var env = new EnvScope(
                    "HOME", "SSG_WORKSPACE_NS", "SSG_PROJECT_CWD", "SSG_DAEMON_PID", "SSG_DAEMON_SOCKET");
                env.Set("HOME", runHome);
                env.Set("SSG_WORKSPACE_NS", null);
                env.Set("SSG_PROJECT_CWD", null);
                env.Set("SSG_DAEMON_PID", null);
                env.Set("SSG_DAEMON_SOCKET", null);
                Directory.SetCurrentDirectory(elsewhere);

                var runDir = Path.Combine(
                    runHome, ".sigmashake", "run", ProcQuery.WorkspaceHashOf(home.HomeDir));
                Directory.CreateDirectory(runDir);
                File.WriteAllText(
                    Path.Combine(runDir, "evald.pid"),
                    DaemonPidRecord(DeadChildPid()));

                bool spawnCalled = false;
                var mgr = new DaemonManager
                {
                    ResolveSsgForRespawn = () => null,
                    SpawnProcess = (exe, args, e, cwd, label) =>
                    {
                        spawnCalled = true;
                        return new SpawnResult(true, StartBenignChild(tracked), null);
                    },
                    SuperviseChild = _ => true,
                    Clock = () => T0,
                };

                mgr.TickHealthMonitor("C:/fake/ssg.exe", new Dictionary<string, string>());

                Assert.True(spawnCalled);
            }
            finally
            {
                Directory.SetCurrentDirectory(savedCwd);
                CleanUp(tracked);
                TestEnv.TryDeleteDir(runHome);
                TestEnv.TryDeleteDir(elsewhere);
            }
        }
    }

    [Fact]
    public void TickHealthMonitor_AfterBenignOwnedListenerExit_BacksOff_ThenRespawnsAgain()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("respawn-benign-backoff");
            var dir = TestEnv.NewTempDir("respawn-benign-backoff-evald");
            var tracked = new List<System.Diagnostics.Process>();
            try
            {
                using var env = DaemonPidSocketEnv(dir, out var pidPath, out var sockPath);
                void PlantDeadDaemon()
                {
                    File.WriteAllText(pidPath, DeadChildPid().ToString(CultureInfo.InvariantCulture));
                    File.WriteAllText(sockPath, "");
                }

                int spawnCount = 0;
                var now = T0;
                var mgr = new DaemonManager
                {
                    ResolveSsgForRespawn = () => null,
                    SpawnProcess = (exe, args, e, cwd, label) =>
                    {
                        spawnCount++;
                        return new SpawnResult(
                            true,
                            StartMarkerChild(tracked, DaemonManager.OwnedDaemonAlreadyListeningMarker),
                            null);
                    },
                    SuperviseChild = _ => true,
                    Clock = () => now,
                };

                PlantDeadDaemon();
                mgr.TickHealthMonitor("C:/fake/ssg.exe", new Dictionary<string, string>());
                Assert.Equal(1, spawnCount);
                Assert.True(
                    SpinWait.SpinUntil(() => mgr.RespawnState.AttemptCount == 0, TimeSpan.FromSeconds(10)),
                    "expected the benign exit to roll back the attempt");

                for (int i = 0; i < 5; i++)
                {
                    now = now.AddSeconds(10);
                    PlantDeadDaemon();
                    mgr.TickHealthMonitor("C:/fake/ssg.exe", new Dictionary<string, string>());
                }
                Assert.Equal(1, spawnCount);

                now = now.Add(DaemonRespawnPolicy.MaxBackoff);
                PlantDeadDaemon();
                mgr.TickHealthMonitor("C:/fake/ssg.exe", new Dictionary<string, string>());
                Assert.Equal(2, spawnCount);
            }
            finally
            {
                CleanUp(tracked);
                TestEnv.TryDeleteDir(dir);
            }
        }
    }

    [Fact]
    public void TickHealthMonitor_AfterOperatorStop_NeverRespawns_EvenOnCrash()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("respawn-stopped");
            var dir = TestEnv.NewTempDir("respawn-stopped-daemon");
            try
            {
                using var env = DaemonPidSocketEnv(dir, out var pidPath, out var sockPath);
                File.WriteAllText(pidPath, DeadChildPid().ToString(CultureInfo.InvariantCulture));
                File.WriteAllText(sockPath, "");

                bool spawnCalled = false;
                var mgr = new DaemonManager
                {
                    ResolveSsgForRespawn = () => null,
                    SpawnProcess = (exe, args, e, cwd, label) => { spawnCalled = true; return new SpawnResult(true, null, null); },
                    SuperviseChild = _ => true,
                    Clock = () => T0,
                };

                mgr.Stop(null);

                mgr.TickHealthMonitor("C:/fake/ssg.exe", new Dictionary<string, string>());

                Assert.False(spawnCalled);
                Assert.Equal(0, mgr.RespawnState.AttemptCount);
            }
            finally { TestEnv.TryDeleteDir(dir); }
        }
    }

    [Fact]
    public void TickHealthMonitor_ServeNoStaleArtifacts_NoAction_DoesNotSpawnServe()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("respawn-serve-absent");
            var dir = TestEnv.NewTempDir("respawn-serve-absent-evald");
            try
            {
                using var env = DaemonPidSocketEnv(dir, out _, out _);

                bool spawnCalled = false;
                var mgr = new DaemonManager
                {
                    ResolveSsgForRespawn = () => null,
                    SpawnProcess = (exe, args, e, cwd, label) => { spawnCalled = true; return new SpawnResult(true, null, null); },
                    SuperviseChild = _ => true,
                    Clock = () => T0,
                    ActiveDashboardPort = 5599,
                };

                mgr.TickHealthMonitor("C:/fake/ssg.exe", new Dictionary<string, string>());

                Assert.False(spawnCalled);
                Assert.Equal(0, mgr.ServeRespawnState.AttemptCount);
            }
            finally { TestEnv.TryDeleteDir(dir); }
        }
    }

    [Fact]
    public void TickHealthMonitor_ServeDeadPid_CrashDetected_RespawnsServe_OnActivePort()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("respawn-serve-crash");
            var dir = TestEnv.NewTempDir("respawn-serve-crash-evald");
            var tracked = new List<System.Diagnostics.Process>();
            try
            {
                using var env = DaemonPidSocketEnv(dir, out _, out _);
                File.WriteAllText(DaemonManager.ServePidPath(), DeadChildPid().ToString(CultureInfo.InvariantCulture));

                bool spawnCalled = false;
                string[]? capturedArgs = null;
                var mgr = new DaemonManager
                {
                    ResolveSsgForRespawn = () => null,
                    SpawnProcess = (exe, args, e, cwd, label) =>
                    {
                        spawnCalled = true;
                        capturedArgs = new List<string>(args).ToArray();
                        var p = StartBenignChild(tracked);
                        return new SpawnResult(true, p, null);
                    },
                    SuperviseChild = _ => true,
                    Clock = () => T0,
                    ActiveDashboardPort = 5601,
                };

                mgr.TickHealthMonitor("C:/fake/ssg.exe", new Dictionary<string, string>());

                Assert.True(spawnCalled);
                Assert.NotNull(capturedArgs);
                Assert.Contains("serve", capturedArgs);
                Assert.Contains("--port", capturedArgs);
                Assert.Contains("5601", capturedArgs);
                Assert.Equal(1, mgr.ServeRespawnState.AttemptCount);
                Assert.Equal(0, mgr.RespawnState.AttemptCount);
            }
            finally
            {
                CleanUp(tracked);
                TestEnv.TryDeleteDir(dir);
            }
        }
    }

    [Fact]
    public void TickHealthMonitor_ServeDeadPid_NoActivePortRecorded_DoesNotGuessAPort()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("respawn-serve-noport");
            var dir = TestEnv.NewTempDir("respawn-serve-noport-evald");
            try
            {
                using var env = DaemonPidSocketEnv(dir, out _, out _);
                File.WriteAllText(DaemonManager.ServePidPath(), DeadChildPid().ToString(CultureInfo.InvariantCulture));

                bool spawnCalled = false;
                var mgr = new DaemonManager
                {
                    ResolveSsgForRespawn = () => null,
                    SpawnProcess = (exe, args, e, cwd, label) => { spawnCalled = true; return new SpawnResult(true, null, null); },
                    SuperviseChild = _ => true,
                    Clock = () => T0,
                };

                mgr.TickHealthMonitor("C:/fake/ssg.exe", new Dictionary<string, string>());

                Assert.False(spawnCalled);
            }
            finally { TestEnv.TryDeleteDir(dir); }
        }
    }

    [Fact]
    public void TickHealthMonitor_ServeHandleExited_PidfileStillReportsLive_RespawnsImmediately()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("respawn-serve-handle-crash");
            var dir = TestEnv.NewTempDir("respawn-serve-handle-crash-evald");
            var tracked = new List<System.Diagnostics.Process>();
            try
            {
                using var env = DaemonPidSocketEnv(dir, out _, out _);

                File.WriteAllText(DaemonManager.ServePidPath(), SelfPid.ToString(CultureInfo.InvariantCulture));

                var deadServe = StartBenignChild(tracked);
                deadServe.WaitForExit();

                bool spawnCalled = false;
                string[]? capturedArgs = null;
                var mgr = new DaemonManager
                {
                    ResolveSsgForRespawn = () => null,
                    SpawnProcess = (exe, args, e, cwd, label) =>
                    {
                        spawnCalled = true;
                        capturedArgs = new List<string>(args).ToArray();
                        var p = StartBenignChild(tracked);
                        return new SpawnResult(true, p, null);
                    },
                    SuperviseChild = _ => true,
                    Clock = () => T0,
                    ActiveDashboardPort = 5602,
                    SupervisedServer = deadServe,
                };

                mgr.TickHealthMonitor("C:/fake/ssg.exe", new Dictionary<string, string>());

                Assert.True(spawnCalled);
                Assert.NotNull(capturedArgs);
                Assert.Contains("serve", capturedArgs);
                Assert.Contains("--port", capturedArgs);
                Assert.Contains("5602", capturedArgs);
                Assert.Equal(1, mgr.ServeRespawnState.AttemptCount);
                Assert.NotSame(deadServe, mgr.SupervisedServer);
            }
            finally
            {
                CleanUp(tracked);
                TestEnv.TryDeleteDir(dir);
            }
        }
    }

    [Fact]
    public void TickHealthMonitor_ServeAfterOperatorStop_NeverRespawns_EvenOnCrash()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("respawn-serve-stopped");
            var dir = TestEnv.NewTempDir("respawn-serve-stopped-evald");
            try
            {
                using var env = DaemonPidSocketEnv(dir, out _, out _);
                File.WriteAllText(DaemonManager.ServePidPath(), DeadChildPid().ToString(CultureInfo.InvariantCulture));

                bool spawnCalled = false;
                var mgr = new DaemonManager
                {
                    ResolveSsgForRespawn = () => null,
                    SpawnProcess = (exe, args, e, cwd, label) => { spawnCalled = true; return new SpawnResult(true, null, null); },
                    SuperviseChild = _ => true,
                    Clock = () => T0,
                    ActiveDashboardPort = 5599,
                };

                mgr.Stop(null);

                mgr.TickHealthMonitor("C:/fake/ssg.exe", new Dictionary<string, string>());

                Assert.False(spawnCalled);
                Assert.Equal(0, mgr.ServeRespawnState.AttemptCount);
            }
            finally { TestEnv.TryDeleteDir(dir); }
        }
    }

    [Fact]
    public void TickHealthMonitor_ServeAndDaemonBothCrash_BothRespawn_IndependentCounters()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("respawn-serve-and-daemon");
            var dir = TestEnv.NewTempDir("respawn-serve-and-daemon-evald");
            var tracked = new List<System.Diagnostics.Process>();
            try
            {
                using var env = DaemonPidSocketEnv(dir, out var pidPath, out var sockPath);
                File.WriteAllText(pidPath, DeadChildPid().ToString(CultureInfo.InvariantCulture));
                File.WriteAllText(sockPath, "");
                File.WriteAllText(DaemonManager.ServePidPath(), DeadChildPid().ToString(CultureInfo.InvariantCulture));

                var spawnedLabels = new List<string>();
                var mgr = new DaemonManager
                {
                    ResolveSsgForRespawn = () => null,
                    SpawnProcess = (exe, args, e, cwd, label) =>
                    {
                        spawnedLabels.Add(label);
                        var p = StartBenignChild(tracked);
                        return new SpawnResult(true, p, null);
                    },
                    SuperviseChild = _ => true,
                    Clock = () => T0,
                    ActiveDashboardPort = 5602,
                };

                mgr.TickHealthMonitor("C:/fake/ssg.exe", new Dictionary<string, string>());

                Assert.Equal(1, mgr.RespawnState.AttemptCount);
                Assert.Equal(1, mgr.ServeRespawnState.AttemptCount);
                Assert.Contains(spawnedLabels, l => l.Contains("daemon"));
                Assert.Contains(spawnedLabels, l => l.Contains("serve"));
            }
            finally
            {
                CleanUp(tracked);
                TestEnv.TryDeleteDir(dir);
            }
        }
    }

    [Fact]
    public void TickHealthMonitor_EvalTickThrows_DoesNotPropagate_AndServeTickStillRuns()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("respawn-eval-throws");
            var dir = TestEnv.NewTempDir("respawn-eval-throws-evald");
            var tracked = new List<System.Diagnostics.Process>();
            try
            {
                using var env = DaemonPidSocketEnv(dir, out var pidPath, out var sockPath);
                File.WriteAllText(pidPath, DeadChildPid().ToString(CultureInfo.InvariantCulture));
                File.WriteAllText(sockPath, "");
                File.WriteAllText(DaemonManager.ServePidPath(), DeadChildPid().ToString(CultureInfo.InvariantCulture));

                bool serveSpawnCalled = false;
                var mgr = new DaemonManager
                {
                    ResolveSsgForRespawn = () => null,
                    SpawnProcess = (exe, args, e, cwd, label) =>
                    {
                        if (label.Contains("daemon"))
                            throw new InvalidOperationException("simulated eval-daemon tick failure");
                        serveSpawnCalled = true;
                        var p = StartBenignChild(tracked);
                        return new SpawnResult(true, p, null);
                    },
                    SuperviseChild = _ => true,
                    Clock = () => T0,
                    ActiveDashboardPort = 5603,
                };

                var ex = Record.Exception(() =>
                    mgr.TickHealthMonitor("C:/fake/ssg.exe", new Dictionary<string, string>()));

                Assert.Null(ex);
                Assert.True(serveSpawnCalled);
                Assert.Equal(1, mgr.ServeRespawnState.AttemptCount);
                Assert.Equal(1, mgr.RespawnState.AttemptCount);
            }
            finally
            {
                CleanUp(tracked);
                TestEnv.TryDeleteDir(dir);
            }
        }
    }

    [Fact]
    public void TickHealthMonitor_EvalTickThrows_LoopStillTicksAgainNextCall()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("respawn-eval-throws-recover");
            var dir = TestEnv.NewTempDir("respawn-eval-throws-recover-evald");
            var tracked = new List<System.Diagnostics.Process>();
            try
            {
                using var env = DaemonPidSocketEnv(dir, out var pidPath, out var sockPath);
                File.WriteAllText(pidPath, DeadChildPid().ToString(CultureInfo.InvariantCulture));
                File.WriteAllText(sockPath, "");

                bool shouldThrow = true;
                int spawnCalls = 0;
                var mgr = new DaemonManager
                {
                    ResolveSsgForRespawn = () => null,
                    SpawnProcess = (exe, args, e, cwd, label) =>
                    {
                        spawnCalls++;
                        if (shouldThrow) throw new InvalidOperationException("simulated tick failure #1");
                        var p = StartBenignChild(tracked);
                        return new SpawnResult(true, p, null);
                    },
                    SuperviseChild = _ => true,
                    Clock = () => T0,
                };

                var ex1 = Record.Exception(() =>
                    mgr.TickHealthMonitor("C:/fake/ssg.exe", new Dictionary<string, string>()));
                Assert.Null(ex1);
                Assert.Equal(1, spawnCalls);

                File.WriteAllText(pidPath, DeadChildPid().ToString(CultureInfo.InvariantCulture));
                File.WriteAllText(sockPath, "");

                shouldThrow = false;
                mgr.Clock = () => T0.AddSeconds(5);
                var ex2 = Record.Exception(() =>
                    mgr.TickHealthMonitor("C:/fake/ssg.exe", new Dictionary<string, string>()));
                Assert.Null(ex2);
                Assert.Equal(2, spawnCalls);
            }
            finally
            {
                CleanUp(tracked);
                TestEnv.TryDeleteDir(dir);
            }
        }
    }

    private static System.Diagnostics.Process StartMarkerChild(List<System.Diagnostics.Process> tracked, string stderrLine)
    {
        var psi = new System.Diagnostics.ProcessStartInfo(
            "cmd.exe", $"/c echo {stderrLine} 1>&2 & exit 1")
        {
            UseShellExecute = false,
            CreateNoWindow = true,
            RedirectStandardOutput = true,
            RedirectStandardError = true,
        };
        var p = System.Diagnostics.Process.Start(psi)!;
        tracked.Add(p);
        return p;
    }

    [Fact]
    public void RespawnEvalDaemon_ExitsWithOwnedListenerMarker_RollsBackAttempt_NotCountedAsCrash()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("respawn-benign-marker");
            var dir = TestEnv.NewTempDir("respawn-benign-marker-evald");
            var tracked = new List<System.Diagnostics.Process>();
            try
            {
                using var env = DaemonPidSocketEnv(dir, out var pidPath, out var sockPath);
                File.WriteAllText(pidPath, DeadChildPid().ToString(CultureInfo.InvariantCulture));
                File.WriteAllText(sockPath, "");

                var mgr = new DaemonManager
                {
                    ResolveSsgForRespawn = () => null,
                    SpawnProcess = (exe, args, e, cwd, label) =>
                    {
                        var p = StartMarkerChild(tracked, DaemonManager.OwnedDaemonAlreadyListeningMarker);
                        return new SpawnResult(true, p, null);
                    },
                    SuperviseChild = _ => true,
                    Clock = () => T0,
                };

                mgr.TickHealthMonitor("C:/fake/ssg.exe", new Dictionary<string, string>());

                Assert.Equal(1, mgr.RespawnState.AttemptCount);

                var rolledBack = SpinWait.SpinUntil(
                    () => mgr.RespawnState.AttemptCount == 0, TimeSpan.FromSeconds(10));
                Assert.True(rolledBack, "expected the benign-marker exit to roll back the attempt count");
                Assert.Equal(RespawnState.Initial, mgr.RespawnState);
            }
            finally
            {
                CleanUp(tracked);
                TestEnv.TryDeleteDir(dir);
            }
        }
    }

    [Fact]
    public void RespawnEvalDaemon_ExitsWithoutMarker_AttemptStaysCounted_DoesNotRollBack()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("respawn-nonbenign-exit");
            var dir = TestEnv.NewTempDir("respawn-nonbenign-exit-evald");
            var tracked = new List<System.Diagnostics.Process>();
            try
            {
                using var env = DaemonPidSocketEnv(dir, out var pidPath, out var sockPath);
                File.WriteAllText(pidPath, DeadChildPid().ToString(CultureInfo.InvariantCulture));
                File.WriteAllText(sockPath, "");

                var mgr = new DaemonManager
                {
                    ResolveSsgForRespawn = () => null,
                    SpawnProcess = (exe, args, e, cwd, label) =>
                    {
                        var p = StartMarkerChild(tracked, "panic: segmentation fault");
                        return new SpawnResult(true, p, null);
                    },
                    SuperviseChild = _ => true,
                    Clock = () => T0,
                };

                mgr.TickHealthMonitor("C:/fake/ssg.exe", new Dictionary<string, string>());
                Assert.Equal(1, mgr.RespawnState.AttemptCount);

                System.Threading.Thread.Sleep(500);
                Assert.Equal(1, mgr.RespawnState.AttemptCount);
                Assert.False(mgr.RespawnState.MaxAttemptsSurfaced);
            }
            finally
            {
                CleanUp(tracked);
                TestEnv.TryDeleteDir(dir);
            }
        }
    }

    [Fact]
    public void RespawnEvalDaemon_BenignMarker_DoesNotReachMaxAttemptsGiveUp()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("respawn-benign-noexhaust");
            var dir = TestEnv.NewTempDir("respawn-benign-noexhaust-evald");
            var tracked = new List<System.Diagnostics.Process>();
            try
            {
                using var env = DaemonPidSocketEnv(dir, out var pidPath, out var sockPath);

                int spawnCount = 0;
                var now = T0;
                var mgr = new DaemonManager
                {
                    ResolveSsgForRespawn = () => null,
                    SpawnProcess = (exe, args, e, cwd, label) =>
                    {
                        spawnCount++;
                        var p = StartMarkerChild(tracked, DaemonManager.OwnedDaemonAlreadyListeningMarker);
                        return new SpawnResult(true, p, null);
                    },
                    SuperviseChild = _ => true,
                    Clock = () => now,
                };

                for (int i = 0; i < DaemonRespawnPolicy.MaxAttempts + 2; i++)
                {
                    File.WriteAllText(pidPath, DeadChildPid().ToString(CultureInfo.InvariantCulture));
                    File.WriteAllText(sockPath, "");

                    mgr.TickHealthMonitor("C:/fake/ssg.exe", new Dictionary<string, string>());
                    var rolledBack = SpinWait.SpinUntil(
                        () => mgr.RespawnState.AttemptCount == 0, TimeSpan.FromSeconds(10));
                    Assert.True(rolledBack, $"iteration {i}: expected benign rollback to 0");
                    now = now.Add(DaemonRespawnPolicy.MaxBackoff);
                }

                Assert.Equal(DaemonRespawnPolicy.MaxAttempts + 2, spawnCount);
                Assert.False(mgr.RespawnState.MaxAttemptsSurfaced);
            }
            finally
            {
                CleanUp(tracked);
                TestEnv.TryDeleteDir(dir);
            }
        }
    }

    [Fact]
    public void TickHealthMonitor_DeadPid_SpawnFails_LogsAndDoesNotThrow_AttemptStillCounted()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("respawn-daemon-spawnfail");
            var dir = TestEnv.NewTempDir("respawn-daemon-spawnfail-evald");
            try
            {
                using var env = DaemonPidSocketEnv(dir, out var pidPath, out var sockPath);
                File.WriteAllText(pidPath, DeadChildPid().ToString(CultureInfo.InvariantCulture));
                File.WriteAllText(sockPath, "");

                var mgr = new DaemonManager
                {
                    ResolveSsgForRespawn = () => null,
                    SpawnProcess = (exe, args, e, cwd, label) =>
                        new SpawnResult(false, null, new FormattedSpawnError("spawn failed", "detail")),
                    SuperviseChild = _ => true,
                    Clock = () => T0,
                };

                var ex = Record.Exception(() => mgr.TickHealthMonitor("C:/fake/ssg.exe", new Dictionary<string, string>()));

                Assert.Null(ex);
                Assert.Equal(1, mgr.RespawnState.AttemptCount);
            }
            finally { TestEnv.TryDeleteDir(dir); }
        }
    }

    [Fact]
    public void TickHealthMonitor_DeadPid_SpawnSucceeds_SuperviseChildFails_LogsWarning_DoesNotThrow()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("respawn-daemon-supervisefail");
            var dir = TestEnv.NewTempDir("respawn-daemon-supervisefail-evald");
            var tracked = new List<System.Diagnostics.Process>();
            try
            {
                using var env = DaemonPidSocketEnv(dir, out var pidPath, out var sockPath);
                File.WriteAllText(pidPath, DeadChildPid().ToString(CultureInfo.InvariantCulture));
                File.WriteAllText(sockPath, "");

                var mgr = new DaemonManager
                {
                    ResolveSsgForRespawn = () => null,
                    SpawnProcess = (exe, args, e, cwd, label) => new SpawnResult(true, StartBenignChild(tracked), null),
                    SuperviseChild = _ => false,
                    Clock = () => T0,
                };

                var ex = Record.Exception(() => mgr.TickHealthMonitor("C:/fake/ssg.exe", new Dictionary<string, string>()));

                Assert.Null(ex);
                Assert.Equal(1, mgr.RespawnState.AttemptCount);
            }
            finally
            {
                CleanUp(tracked);
                TestEnv.TryDeleteDir(dir);
            }
        }
    }

    [Fact]
    public void TickHealthMonitor_ServeDeadPid_SpawnFails_LogsAndDoesNotThrow_AttemptStillCounted()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("respawn-serve-spawnfail");
            var dir = TestEnv.NewTempDir("respawn-serve-spawnfail-evald");
            try
            {
                using var env = DaemonPidSocketEnv(dir, out _, out _);
                File.WriteAllText(DaemonManager.ServePidPath(), DeadChildPid().ToString(CultureInfo.InvariantCulture));

                var mgr = new DaemonManager
                {
                    ResolveSsgForRespawn = () => null,
                    SpawnProcess = (exe, args, e, cwd, label) =>
                        new SpawnResult(false, null, new FormattedSpawnError("spawn failed", "detail")),
                    SuperviseChild = _ => true,
                    Clock = () => T0,
                    ActiveDashboardPort = 5599,
                };

                var ex = Record.Exception(() => mgr.TickHealthMonitor("C:/fake/ssg.exe", new Dictionary<string, string>()));

                Assert.Null(ex);
                Assert.Equal(1, mgr.ServeRespawnState.AttemptCount);
            }
            finally { TestEnv.TryDeleteDir(dir); }
        }
    }

    [Fact]
    public void TickHealthMonitor_ServeDeadPid_SpawnSucceeds_SuperviseChildFails_LogsWarning_DoesNotThrow()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("respawn-serve-supervisefail");
            var dir = TestEnv.NewTempDir("respawn-serve-supervisefail-evald");
            var tracked = new List<System.Diagnostics.Process>();
            try
            {
                using var env = DaemonPidSocketEnv(dir, out _, out _);
                File.WriteAllText(DaemonManager.ServePidPath(), DeadChildPid().ToString(CultureInfo.InvariantCulture));

                var mgr = new DaemonManager
                {
                    ResolveSsgForRespawn = () => null,
                    SpawnProcess = (exe, args, e, cwd, label) => new SpawnResult(true, StartBenignChild(tracked), null),
                    SuperviseChild = _ => false,
                    Clock = () => T0,
                    ActiveDashboardPort = 5599,
                };

                var ex = Record.Exception(() => mgr.TickHealthMonitor("C:/fake/ssg.exe", new Dictionary<string, string>()));

                Assert.Null(ex);
                Assert.Equal(1, mgr.ServeRespawnState.AttemptCount);
            }
            finally
            {
                CleanUp(tracked);
                TestEnv.TryDeleteDir(dir);
            }
        }
    }

    [Fact]
    public void CurrentServePid_NoServePidFile_IsNull()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("current-serve-pid-absent");
            Assert.Null(DaemonManager.CurrentServePid());
        }
    }

    [Fact]
    public void CurrentServePid_MirrorsReadServePidIfAlive_WhenServeIsAlive()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("current-serve-pid-alive");
            File.WriteAllText(DaemonManager.ServePidPath(), SelfPid.ToString(CultureInfo.InvariantCulture));

            Assert.Equal(DaemonManager.ReadServePidIfAlive(), DaemonManager.CurrentServePid());
            Assert.Equal(SelfPid, DaemonManager.CurrentServePid());
        }
    }

    private static System.Diagnostics.Process StartBenignChild(List<System.Diagnostics.Process> tracked)
    {
        var psi = new System.Diagnostics.ProcessStartInfo("cmd.exe", "/c exit 0")
        {
            UseShellExecute = false,
            CreateNoWindow = true,
            RedirectStandardOutput = true,
            RedirectStandardError = true,
        };
        var p = System.Diagnostics.Process.Start(psi)!;
        tracked.Add(p);
        return p;
    }

    private static System.Diagnostics.Process StartIdleDaemonLikeChild(List<System.Diagnostics.Process> tracked)
    {
        var psi = new System.Diagnostics.ProcessStartInfo("cmd.exe")
        {
            UseShellExecute = false,
            CreateNoWindow = true,
            RedirectStandardInput = true,
            RedirectStandardOutput = true,
            RedirectStandardError = true,
        };
        psi.ArgumentList.Add("/k");
        psi.ArgumentList.Add("rem");
        psi.ArgumentList.Add("ssg");
        psi.ArgumentList.Add("daemon");
        var p = System.Diagnostics.Process.Start(psi)!;
        tracked.Add(p);
        for (int i = 0; i < 100 && ProcQuery.ProcessSignalable(p.Id) != ProcQuery.Liveness.Alive; i++)
            System.Threading.Thread.Sleep(10);
        return p;
    }

    private static void CleanUp(List<System.Diagnostics.Process> tracked)
    {
        foreach (var p in tracked)
        {
            try
            {
                if (!p.HasExited) p.Kill(entireProcessTree: true);
            }
            catch
            {
            }
            try { p.Dispose(); } catch { }
        }
        tracked.Clear();
    }

    private static int DeadChildPid()
    {
        var psi = new System.Diagnostics.ProcessStartInfo("cmd.exe", "/c exit 0")
        {
            UseShellExecute = false,
            CreateNoWindow = true,
            RedirectStandardOutput = true,
            RedirectStandardError = true,
        };
        int pid;
        using (var p = System.Diagnostics.Process.Start(psi)!)
        {
            pid = p.Id;
            p.WaitForExit(5_000);
        }
        for (int i = 0; i < 100 && ProcQuery.ProcessSignalable(pid) != ProcQuery.Liveness.Dead; i++)
            System.Threading.Thread.Sleep(20);
        return pid;
    }
}
