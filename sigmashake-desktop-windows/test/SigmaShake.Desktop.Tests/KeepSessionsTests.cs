using System;
using System.Collections.Generic;
using System.Diagnostics;
using System.IO;
using System.Linq;
using System.Net;
using System.Net.Sockets;
using System.Threading.Tasks;
using SigmaShake.Desktop.Core;
using SigmaShake.Desktop.Daemon;
using SigmaShake.Desktop.Integration;
using SigmaShake.Desktop.Ui;
using Ssfw;
using Xunit;

namespace SigmaShake.Desktop.Tests;

[Collection("DaemonPorts")]
public sealed class KeepSessionsTests
{

    private static Process StartLongChild(List<Process> tracked)
    {
        var psi = new ProcessStartInfo("ping.exe", "-n 120 127.0.0.1")
        {
            UseShellExecute = false,
            CreateNoWindow = true,
            RedirectStandardOutput = true,
            RedirectStandardError = true,
        };
        var p = Process.Start(psi)!;
        tracked.Add(p);
        return p;
    }

    private static void CleanUp(List<Process> tracked)
    {
        foreach (var p in tracked)
        {
            try { if (!p.HasExited) p.Kill(entireProcessTree: true); } catch { }
            try { p.Dispose(); } catch { }
        }
        tracked.Clear();
    }

    private static bool Ended(Process p) => p.WaitForExit(3000);

    private static bool StillRuns(Process p) => !p.WaitForExit(300);

    private static Task<DaemonManager.ScanResult> NoAdoptNoStaleScan(string? bundledVersion) =>
        Task.FromResult(new DaemonManager.ScanResult(null, Array.Empty<int>()));

    private static TcpListener StartDropListener()
    {
        var listener = new TcpListener(IPAddress.Loopback, 0);
        listener.Start();
        _ = Task.Run(async () =>
        {
            try
            {
                while (true)
                {
                    using var client = await listener.AcceptTcpClientAsync();
                }
            }
            catch
            {
            }
        });
        return listener;
    }

    private static EnvScope QuietReapEnv(TempHomeScope home)
    {
        var env = new EnvScope("SSG_DAEMON_PID", "SSG_DAEMON_SOCKET");
        env.Set("SSG_DAEMON_PID", Path.Combine(home.HomeDir, "evald.pid"));
        env.Set("SSG_DAEMON_SOCKET", Path.Combine(home.HomeDir, "evald.sock"));
        return env;
    }

    private sealed class Rig : IDisposable
    {
        public readonly List<Process> Tracked = new();
        public readonly List<TcpListener> Listeners = new();

        public int DropPort()
        {
            var listener = StartDropListener();
            Listeners.Add(listener);
            return ((IPEndPoint)listener.LocalEndpoint).Port;
        }

        public void Dispose()
        {
            CleanUp(Tracked);
            foreach (var l in Listeners) l.Stop();
            Listeners.Clear();
        }

        public readonly List<int> Supervised = new();
        public readonly List<bool> KillOnClose = new();
        public readonly List<(string Kind, int Pid)> Recorded = new();
        public readonly List<IDictionary<string, string>?> SpawnEnvs = new();
        public bool Keep;
        public Func<string, int, bool> Proof = (_, _) => false;
        public bool SuperviseResult = true;
        public bool LimitResult = true;

        public DaemonManager Manager(Func<string?, Task<DaemonManager.ScanResult>>? scan = null) => new()
        {
            BundledVersionProbe = _ => "9.9.9",
            ScanPorts = scan ?? NoAdoptNoStaleScan,
            SuperviseChild = pid =>
            {
                Supervised.Add(pid!.Value);
                return SuperviseResult;
            },
            SetJobKillOnClose = kill =>
            {
                KillOnClose.Add(kill);
                return LimitResult;
            },
            KeepSessionsActive = () => Keep,
            RecordOwned = (kind, pid) =>
            {
                Recorded.Add((kind, pid));
                return true;
            },
            OwnedProof = (kind, pid) => Proof(kind, pid),
            FindFreePort = () => Task.FromResult<int?>(5599),
            WaitForPort = _ => Task.FromResult(true),
            SpawnProcess = (exe, args, env, cwd, label) =>
            {
                SpawnEnvs.Add(env);
                return new SpawnResult(true, StartLongChild(Tracked), null);
            },
        };
    }

    private static async Task<(DaemonManager Mgr, DaemonHandles Handles)> Spawn(Rig rig)
    {
        var mgr = rig.Manager();
        var handles = await mgr.StartAsync("C:/fake/ssg.exe", new Dictionary<string, string>());
        Assert.False(handles.Adopted);
        Assert.NotNull(handles.Server);
        Assert.NotNull(handles.Daemon);
        return (mgr, handles);
    }

    private static async Task<(DaemonManager Mgr, DaemonHandles Handles)> Adopt(
        Rig rig, TempHomeScope home, Process? serve, Process? daemon)
    {
        if (serve is not null) File.WriteAllText(home.Path("servd.pid"), serve.Id.ToString());
        if (daemon is not null) File.WriteAllText(home.Path("evald.pid"), daemon.Id.ToString());
        var port = rig.DropPort();
        var mgr = rig.Manager(_ => Task.FromResult(new DaemonManager.ScanResult(port, Array.Empty<int>())));
        var handles = await mgr.StartAsync("C:/fake/ssg.exe", new Dictionary<string, string>());
        Assert.True(handles.Adopted);
        return (mgr, handles);
    }

    [Fact]
    public async Task F266W_Default_BindsBothChildrenToTheJob_AndKeepsOnQuit_NoSetting()
    {
        var rig = new Rig();
        try
        {
            await using (await TestEnv.AcquireEnvGateAsync())
            {
                using var home = new TempHomeScope("keep-default");
                using var env = QuietReapEnv(home);
                var (_, handles) = await Spawn(rig);

                Assert.Equal(
                    new[] { handles.Daemon!.Id, handles.Server!.Id }.OrderBy(i => i),
                    rig.Supervised.OrderBy(i => i));
                Assert.Contains(("daemon", handles.Daemon.Id), rig.Recorded);
                Assert.Contains(("serve", handles.Server.Id), rig.Recorded);
                Assert.Empty(rig.KillOnClose);
            }
        }
        finally { rig.Dispose(); }
    }

    [Fact]
    public async Task F266W_Default_QuitEndsTheChildren()
    {
        var rig = new Rig();
        try
        {
            await using (await TestEnv.AcquireEnvGateAsync())
            {
                using var home = new TempHomeScope("keep-default");
                using var env = QuietReapEnv(home);
                var (mgr, handles) = await Spawn(rig);

                Assert.False(mgr.Shutdown(handles, "menu-quit"));

                Assert.True(Ended(handles.Server!));
                Assert.True(Ended(handles.Daemon!));
                Assert.Empty(rig.KillOnClose);
            }
        }
        finally { rig.Dispose(); }
    }

    [Fact]
    public async Task F266W_OptIn_ChildrenStartOutsideTheJob_AreStillRecorded()
    {
        var rig = new Rig { Keep = true };
        try
        {
            await using (await TestEnv.AcquireEnvGateAsync())
            {
                using var home = new TempHomeScope("keep-optin");
                using var env = QuietReapEnv(home);
                var (_, handles) = await Spawn(rig);

                Assert.Empty(rig.Supervised);
                Assert.Contains(("daemon", handles.Daemon!.Id), rig.Recorded);
                Assert.Contains(("serve", handles.Server!.Id), rig.Recorded);
            }
        }
        finally { rig.Dispose(); }
    }

    [Fact]
    public async Task F266W_OptIn_QuitDetaches_TheChildrenKeepRunning()
    {
        var rig = new Rig { Keep = true };
        try
        {
            await using (await TestEnv.AcquireEnvGateAsync())
            {
                using var home = new TempHomeScope("keep-optin");
                using var env = QuietReapEnv(home);
                var (mgr, handles) = await Spawn(rig);

                Assert.True(mgr.Shutdown(handles, "menu-quit"));

                Assert.True(StillRuns(handles.Server!));
                Assert.True(StillRuns(handles.Daemon!));
                Assert.Equal(new[] { false }, rig.KillOnClose);
                Assert.Null(mgr.SupervisedServer);
                Assert.Null(mgr.ActiveDashboardPort);
            }
        }
        finally { rig.Dispose(); }
    }

    [Fact]
    public async Task F266W_StoreLane_PrefSaysTrue_ChildrenAreStillBound_AndQuitEndsThem()
    {
        var rig = new Rig();
        try
        {
            await using (await TestEnv.AcquireEnvGateAsync())
            {
                using var home = new TempHomeScope("keep-msix");
                using var env = QuietReapEnv(home);
                KeepSessions.SetEnabled(true);
                var mgr = rig.Manager();
                mgr.KeepSessionsActive = () => KeepSessions.IsActive(packaged: true);
                var handles = await mgr.StartAsync("C:/fake/ssg.exe", new Dictionary<string, string>());

                Assert.Equal(2, rig.Supervised.Count);
                Assert.False(mgr.Shutdown(handles, "menu-quit"));
                Assert.True(Ended(handles.Server!));
                Assert.True(Ended(handles.Daemon!));
            }
        }
        finally { rig.Dispose(); }
    }

    [Theory]
    [InlineData("quit-and-stop")]
    [InlineData("rollback")]
    [InlineData("update")]
    public async Task F266W_OptIn_QuitAndStopRollbackUpdate_StillEndTheChildren(string initiator)
    {
        var rig = new Rig { Keep = true };
        try
        {
            await using (await TestEnv.AcquireEnvGateAsync())
            {
                using var home = new TempHomeScope("keep-optin");
                using var env = QuietReapEnv(home);
                var (mgr, handles) = await Spawn(rig);

                Assert.False(mgr.Shutdown(handles, initiator));

                Assert.True(Ended(handles.Server!));
                Assert.True(Ended(handles.Daemon!));
            }
        }
        finally { rig.Dispose(); }
    }

    [Fact]
    public async Task F266W_Toggle_OffToOn_ClearsTheLimit_AndAQuitLeavesTheBoundChildren()
    {
        var rig = new Rig { Keep = false };
        try
        {
            await using (await TestEnv.AcquireEnvGateAsync())
            {
                using var home = new TempHomeScope("keep-toggle");
                using var env = QuietReapEnv(home);
                var (mgr, handles) = await Spawn(rig);
                Assert.Equal(2, rig.Supervised.Count);

                rig.Keep = true;
                Assert.True(mgr.ApplyKeepSessions());
                Assert.Equal(new[] { false }, rig.KillOnClose);

                Assert.True(mgr.Shutdown(handles, "menu-quit"));
                Assert.True(StillRuns(handles.Server!));
                Assert.True(StillRuns(handles.Daemon!));
            }
        }
        finally { rig.Dispose(); }
    }

    [Fact]
    public async Task F266W_Toggle_OnToOff_BindsTheKeptChildren_AndAQuitEndsThem()
    {
        var rig = new Rig { Keep = true };
        try
        {
            await using (await TestEnv.AcquireEnvGateAsync())
            {
                using var home = new TempHomeScope("keep-toggle");
                using var env = QuietReapEnv(home);
                var (mgr, handles) = await Spawn(rig);
                Assert.Empty(rig.Supervised);

                rig.Keep = false;
                Assert.True(mgr.ApplyKeepSessions());

                Assert.Equal(
                    new[] { handles.Daemon!.Id, handles.Server!.Id }.OrderBy(i => i),
                    rig.Supervised.OrderBy(i => i));
                Assert.Equal(new[] { true }, rig.KillOnClose);

                Assert.False(mgr.Shutdown(handles, "menu-quit"));
                Assert.True(Ended(handles.Server));
                Assert.True(Ended(handles.Daemon));
            }
        }
        finally { rig.Dispose(); }
    }

    [Fact]
    public async Task F266W_Toggle_OnToOff_SkipsAChildThatAlreadyEnded()
    {
        var rig = new Rig { Keep = true };
        try
        {
            await using (await TestEnv.AcquireEnvGateAsync())
            {
                using var home = new TempHomeScope("keep-toggle");
                using var env = QuietReapEnv(home);
                var (mgr, handles) = await Spawn(rig);
                handles.Daemon!.Kill();
                Assert.True(Ended(handles.Daemon));

                rig.Keep = false;
                Assert.True(mgr.ApplyKeepSessions());

                Assert.Equal(new[] { handles.Server!.Id }, rig.Supervised);
            }
        }
        finally { rig.Dispose(); }
    }

    [Fact]
    public async Task F266W_Toggle_ReportsAChildThatCannotJoinTheJob()
    {
        var rig = new Rig { Keep = true };
        try
        {
            await using (await TestEnv.AcquireEnvGateAsync())
            {
                using var home = new TempHomeScope("keep-toggle");
                using var env = QuietReapEnv(home);
                var (mgr, _) = await Spawn(rig);

                rig.Keep = false;
                rig.SuperviseResult = false;
                Assert.False(mgr.ApplyKeepSessions());
            }
        }
        finally { rig.Dispose(); }
    }

    [Fact]
    public async Task F266W_Toggle_ReportsALimitThatCannotBeSet_InBothDirections()
    {
        var rig = new Rig { Keep = true, LimitResult = false };
        try
        {
            await using (await TestEnv.AcquireEnvGateAsync())
            {
                using var home = new TempHomeScope("keep-toggle");
                using var env = QuietReapEnv(home);
                var mgr = rig.Manager();

                Assert.False(mgr.ApplyKeepSessions());
                rig.Keep = false;
                Assert.False(mgr.ApplyKeepSessions());
                mgr.Detach();
                Assert.Equal(new[] { false, true, false }, rig.KillOnClose);
            }
        }
        finally { rig.Dispose(); }
    }

    [Fact]
    public async Task F266W_NextLaunch_OptOut_TakesOverAProvenServe_AndQuitEndsIt()
    {
        var rig = new Rig { Keep = false, Proof = (kind, _) => kind == "serve" };
        try
        {
            await using (await TestEnv.AcquireEnvGateAsync())
            {
                using var home = new TempHomeScope("keep-takeover");
                using var env = QuietReapEnv(home);
                var kept = StartLongChild(rig.Tracked);
                var (mgr, handles) = await Adopt(rig, home, kept, null);

                Assert.Equal(new[] { kept.Id }, rig.Supervised);
                Assert.False(mgr.Shutdown(handles, "menu-quit"));
                Assert.True(Ended(kept));
            }
        }
        finally { rig.Dispose(); }
    }

    [Fact]
    public async Task F266W_NextLaunch_OptOut_TakesOverAProvenDaemon_AndQuitEndsIt()
    {
        var rig = new Rig { Keep = false, Proof = (kind, _) => kind == "daemon" };
        try
        {
            await using (await TestEnv.AcquireEnvGateAsync())
            {
                using var home = new TempHomeScope("keep-takeover");
                using var env = QuietReapEnv(home);
                var servePid = StartLongChild(rig.Tracked);
                var keptDaemon = StartLongChild(rig.Tracked);
                var (mgr, handles) = await Adopt(rig, home, servePid, keptDaemon);

                Assert.Equal(new[] { keptDaemon.Id }, rig.Supervised);
                mgr.Stop(handles);
                Assert.True(Ended(keptDaemon));
                Assert.True(StillRuns(servePid));
            }
        }
        finally { rig.Dispose(); }
    }

    [Fact]
    public async Task F266W_NextLaunch_PidReuse_NoProof_NothingIsBoundOrSignalled()
    {
        var rig = new Rig { Keep = false, Proof = (_, _) => false };
        try
        {
            await using (await TestEnv.AcquireEnvGateAsync())
            {
                using var home = new TempHomeScope("keep-reuse");
                using var env = QuietReapEnv(home);
                var stranger = StartLongChild(rig.Tracked);
                var strangerDaemon = StartLongChild(rig.Tracked);
                var (mgr, handles) = await Adopt(rig, home, stranger, strangerDaemon);

                Assert.Empty(rig.Supervised);
                mgr.Stop(handles);
                Assert.True(StillRuns(stranger));
                Assert.True(StillRuns(strangerDaemon));
            }
        }
        finally { rig.Dispose(); }
    }

    [Fact]
    public async Task F266W_NextLaunch_ProofThatFailsAtQuit_LeavesTheChildAlone()
    {
        var calls = 0;
        var rig = new Rig { Keep = false, Proof = (kind, _) => kind == "serve" && ++calls == 1 };
        try
        {
            await using (await TestEnv.AcquireEnvGateAsync())
            {
                using var home = new TempHomeScope("keep-reuse");
                using var env = QuietReapEnv(home);
                var kept = StartLongChild(rig.Tracked);
                var (mgr, handles) = await Adopt(rig, home, kept, null);
                Assert.Equal(new[] { kept.Id }, rig.Supervised);

                mgr.Stop(handles);

                Assert.True(StillRuns(kept));
            }
        }
        finally { rig.Dispose(); }
    }

    [Fact]
    public async Task F266W_NextLaunch_OptIn_AdoptsWithoutTakeover_AndDetaches()
    {
        var rig = new Rig { Keep = true, Proof = (_, _) => true };
        try
        {
            await using (await TestEnv.AcquireEnvGateAsync())
            {
                using var home = new TempHomeScope("keep-adopt");
                using var env = QuietReapEnv(home);
                var kept = StartLongChild(rig.Tracked);
                var (mgr, handles) = await Adopt(rig, home, kept, null);

                Assert.Empty(rig.Supervised);
                Assert.True(mgr.Shutdown(handles, "menu-quit"));
                Assert.True(StillRuns(kept));
            }
        }
        finally { rig.Dispose(); }
    }

    [Fact]
    public async Task F266W_NextLaunch_OptIn_ThenToggleOff_TakesOverTheKeptServe()
    {
        var rig = new Rig { Keep = true, Proof = (kind, _) => kind == "serve" };
        try
        {
            await using (await TestEnv.AcquireEnvGateAsync())
            {
                using var home = new TempHomeScope("keep-adopt");
                using var env = QuietReapEnv(home);
                var kept = StartLongChild(rig.Tracked);
                var (mgr, handles) = await Adopt(rig, home, kept, null);
                Assert.Empty(rig.Supervised);

                rig.Keep = false;
                Assert.True(mgr.ApplyKeepSessions());

                Assert.Equal(new[] { kept.Id }, rig.Supervised);
                Assert.False(mgr.Shutdown(handles, "menu-quit"));
                Assert.True(Ended(kept));
            }
        }
        finally { rig.Dispose(); }
    }

    [Fact]
    public async Task F266W_QuitAndStop_EndsAProvenKeptServe_EvenWithKeepOn()
    {
        var rig = new Rig { Keep = true, Proof = (kind, _) => kind == "serve" };
        try
        {
            await using (await TestEnv.AcquireEnvGateAsync())
            {
                using var home = new TempHomeScope("keep-stop");
                using var env = QuietReapEnv(home);
                var kept = StartLongChild(rig.Tracked);
                var (mgr, handles) = await Adopt(rig, home, kept, null);

                Assert.False(await mgr.StopOwnedAsync(handles, TimeSpan.FromMilliseconds(100)));

                Assert.True(Ended(kept));
            }
        }
        finally { rig.Dispose(); }
    }

    [Fact]
    public async Task F266W_QuitAndStop_LeavesAnUnprovenServe()
    {
        var rig = new Rig { Keep = true, Proof = (_, _) => false };
        try
        {
            await using (await TestEnv.AcquireEnvGateAsync())
            {
                using var home = new TempHomeScope("keep-stop");
                using var env = QuietReapEnv(home);
                var stranger = StartLongChild(rig.Tracked);
                var (mgr, handles) = await Adopt(rig, home, stranger, null);

                Assert.False(await mgr.StopOwnedAsync(handles, TimeSpan.FromMilliseconds(100)));

                Assert.True(StillRuns(stranger));
            }
        }
        finally { rig.Dispose(); }
    }

    [Theory]
    [InlineData("rollback")]
    [InlineData("update")]
    public async Task F266W_OptIn_UpdateRollback_EndAProvenKeptServeAndDaemon_AfterAnAdopt(string initiator)
    {
        var rig = new Rig { Keep = true, Proof = (_, _) => true };
        try
        {
            await using (await TestEnv.AcquireEnvGateAsync())
            {
                using var home = new TempHomeScope("keep-update");
                using var env = QuietReapEnv(home);
                var keptServe = StartLongChild(rig.Tracked);
                var keptDaemon = StartLongChild(rig.Tracked);
                var (mgr, handles) = await Adopt(rig, home, keptServe, keptDaemon);
                Assert.Empty(rig.Supervised);

                Assert.False(mgr.Shutdown(handles, initiator));

                Assert.True(Ended(keptServe));
                Assert.True(Ended(keptDaemon));
            }
        }
        finally { rig.Dispose(); }
    }

    [Theory]
    [InlineData("rollback")]
    [InlineData("update")]
    public async Task F266W_OptIn_UpdateRollback_LeaveAnAdoptedServeWithNoProof(string initiator)
    {
        var rig = new Rig { Keep = true, Proof = (_, _) => false };
        try
        {
            await using (await TestEnv.AcquireEnvGateAsync())
            {
                using var home = new TempHomeScope("keep-update-noproof");
                using var env = QuietReapEnv(home);
                var stranger = StartLongChild(rig.Tracked);
                var strangerDaemon = StartLongChild(rig.Tracked);
                var (mgr, handles) = await Adopt(rig, home, stranger, strangerDaemon);

                Assert.False(mgr.Shutdown(handles, initiator));

                Assert.True(StillRuns(stranger));
                Assert.True(StillRuns(strangerDaemon));
            }
        }
        finally { rig.Dispose(); }
    }

    private static int DeadPid()
    {
        for (int pid = int.MaxValue - 3; pid > int.MaxValue - 4000; pid -= 4)
        {
            if (ProcQuery.ProcessSignalable(pid) == ProcQuery.Liveness.Dead)
            {
                return pid;
            }
        }

        throw new InvalidOperationException("no unused pid found");
    }

    private static string HolderName(int pid)
    {
        try
        {
            using var p = Process.GetProcessById(pid);
            return p.ProcessName;
        }
        catch (Exception)
        {
            return "none";
        }
    }

    private static string LogTail()
    {
        try
        {
            string text = TestEnv.ReadAllTextShared(Logging.LogFilePathForToday());
            return text.Length <= 700 ? text : text.Substring(text.Length - 700);
        }
        catch (Exception e)
        {
            return "no log: " + e.GetType().Name;
        }
    }

    [Theory]
    [InlineData("quit-and-stop")]
    [InlineData("rollback")]
    [InlineData("update")]
    public async Task F266W_OptIn_RespawnedDaemon_IsEndedByQuitAndStopRollbackUpdate(string initiator)
    {
        var rig = new Rig { Keep = true };
        try
        {
            await using (await TestEnv.AcquireEnvGateAsync())
            {
                using var home = new TempHomeScope("keep-respawn");
                using var env = QuietReapEnv(home);
                var (mgr, handles) = await Spawn(rig);
                mgr.ResolveSsgForRespawn = () => null;
                File.WriteAllText(home.Path("evald.pid"), DeadPid().ToString());
                File.WriteAllText(home.Path("evald.sock"), "");
                var before = rig.Tracked.Count;
                int deadPid = int.Parse(File.ReadAllText(home.Path("evald.pid")), System.Globalization.CultureInfo.InvariantCulture);
                var livenessBefore = ProcQuery.ProcessSignalable(deadPid);

                mgr.TickHealthMonitor("C:/fake/ssg.exe", new Dictionary<string, string>());

                Assert.True(
                    rig.Tracked.Count == before + 1,
                    $"no respawn: tracked {rig.Tracked.Count}, expected {before + 1}; dead pid {deadPid} liveness before the tick={livenessBefore}, "
                    + $"after={ProcQuery.ProcessSignalable(deadPid)}, holder={HolderName(deadPid)}; pidfile exists={File.Exists(home.Path("evald.pid"))}; "
                    + $"log tail=[{LogTail()}]");
                var respawned = rig.Tracked[^1];
                Assert.NotEqual(handles.Daemon!.Id, respawned.Id);
                Assert.Empty(rig.Supervised);
                Assert.True(StillRuns(respawned));

                Assert.False(mgr.Shutdown(handles, initiator));

                Assert.True(Ended(respawned));
                Assert.True(Ended(handles.Server!));
                Assert.True(Ended(handles.Daemon!));
            }
        }
        finally { rig.Dispose(); }
    }

    [Fact]
    public async Task F266W_OptIn_RespawnedDaemon_StaysAfterAPlainQuit()
    {
        var rig = new Rig { Keep = true };
        try
        {
            await using (await TestEnv.AcquireEnvGateAsync())
            {
                using var home = new TempHomeScope("keep-respawn-quit");
                using var env = QuietReapEnv(home);
                var (mgr, handles) = await Spawn(rig);
                mgr.ResolveSsgForRespawn = () => null;
                File.WriteAllText(home.Path("evald.pid"), DeadPid().ToString());
                File.WriteAllText(home.Path("evald.sock"), "");
                mgr.TickHealthMonitor("C:/fake/ssg.exe", new Dictionary<string, string>());
                var respawned = rig.Tracked[^1];

                Assert.True(mgr.Shutdown(handles, "menu-quit"));

                Assert.True(StillRuns(respawned));
            }
        }
        finally { rig.Dispose(); }
    }

    [Fact]
    public async Task F266W_TakeOver_OpensTheProcessBeforeItChecksTheProof()
    {
        var order = new List<string>();
        var rig = new Rig
        {
            Keep = false,
            Proof = (kind, _) =>
            {
                order.Add("proof-" + kind);
                return kind == "serve";
            },
        };
        try
        {
            await using (await TestEnv.AcquireEnvGateAsync())
            {
                using var home = new TempHomeScope("keep-pin");
                using var env = QuietReapEnv(home);
                var kept = StartLongChild(rig.Tracked);
                File.WriteAllText(home.Path("servd.pid"), kept.Id.ToString());
                var mgr = rig.Manager();
                var open = mgr.OpenProcessById;
                mgr.OpenProcessById = pid =>
                {
                    order.Add("open");
                    return open(pid);
                };

                mgr.TakeOverRecorded();

                Assert.Equal(new[] { "open", "proof-serve" }, order);
                Assert.Equal(new[] { kept.Id }, rig.Supervised);
            }
        }
        finally { rig.Dispose(); }
    }

    [Fact]
    public async Task F266W_NextLaunch_ProofThatThrowsAtQuit_LeavesTheChildAlone_AndDoesNotCrash()
    {
        var calls = 0;
        var rig = new Rig
        {
            Keep = false,
            Proof = (kind, _) => kind == "serve" && ++calls == 1 ? true : throw new InvalidOperationException("boom"),
        };
        try
        {
            await using (await TestEnv.AcquireEnvGateAsync())
            {
                using var home = new TempHomeScope("keep-throw");
                using var env = QuietReapEnv(home);
                var kept = StartLongChild(rig.Tracked);
                var (mgr, handles) = await Adopt(rig, home, kept, null);

                mgr.Stop(handles);

                Assert.True(StillRuns(kept));
            }
        }
        finally { rig.Dispose(); }
    }

    [Fact]
    public async Task F266W_OptIn_AChildThatCannotBeRecorded_IsStillSpawnedAndKept()
    {
        var rig = new Rig { Keep = true };
        try
        {
            await using (await TestEnv.AcquireEnvGateAsync())
            {
                using var home = new TempHomeScope("keep-norecord");
                using var env = QuietReapEnv(home);
                var mgr = rig.Manager();
                mgr.RecordOwned = (_, _) => false;

                var handles = await mgr.StartAsync("C:/fake/ssg.exe", new Dictionary<string, string>());

                Assert.False(handles.Adopted);
                Assert.Empty(rig.Supervised);
                Assert.True(mgr.Shutdown(handles, "menu-quit"));
                Assert.True(StillRuns(handles.Server!));
            }
        }
        finally { rig.Dispose(); }
    }

    [Fact]
    public async Task F266W_TakeOver_AChildOfThisSessionIsNotATakeover()
    {
        var rig = new Rig { Keep = false, Proof = (_, _) => true };
        try
        {
            await using (await TestEnv.AcquireEnvGateAsync())
            {
                using var home = new TempHomeScope("keep-own");
                using var env = QuietReapEnv(home);
                var (mgr, handles) = await Spawn(rig);
                File.WriteAllText(home.Path("servd.pid"), handles.Server!.Id.ToString());
                rig.Supervised.Clear();

                mgr.TakeOverRecorded();

                Assert.Empty(rig.Supervised);
            }
        }
        finally { rig.Dispose(); }
    }

    [Fact]
    public async Task F266W_TakeOver_AProcessThatIsGoneAfterTheProof_IsSkipped()
    {
        var rig = new Rig { Keep = false, Proof = (_, _) => true };
        try
        {
            await using (await TestEnv.AcquireEnvGateAsync())
            {
                using var home = new TempHomeScope("keep-gone");
                using var env = QuietReapEnv(home);
                var kept = StartLongChild(rig.Tracked);
                File.WriteAllText(home.Path("servd.pid"), kept.Id.ToString());
                var mgr = rig.Manager();
                mgr.OpenProcessById = _ => null;

                mgr.TakeOverRecorded();

                Assert.Empty(rig.Supervised);
            }
        }
        finally { rig.Dispose(); }
    }

    [Fact]
    public async Task F266W_TakeOver_ASecondCallForTheSameChildBindsOnce()
    {
        var rig = new Rig { Keep = false, Proof = (kind, _) => kind == "serve" };
        try
        {
            await using (await TestEnv.AcquireEnvGateAsync())
            {
                using var home = new TempHomeScope("keep-twice");
                using var env = QuietReapEnv(home);
                var kept = StartLongChild(rig.Tracked);
                File.WriteAllText(home.Path("servd.pid"), kept.Id.ToString());
                var mgr = rig.Manager();

                mgr.TakeOverRecorded();
                mgr.TakeOverRecorded();

                Assert.Equal(new[] { kept.Id }, rig.Supervised);
            }
        }
        finally { rig.Dispose(); }
    }

    [Fact]
    public async Task F266W_TakeOver_AChildThatCannotJoinTheJob_IsStillTaken()
    {
        var rig = new Rig { Keep = false, SuperviseResult = false, Proof = (kind, _) => kind == "serve" };
        try
        {
            await using (await TestEnv.AcquireEnvGateAsync())
            {
                using var home = new TempHomeScope("keep-stale-job");
                using var env = QuietReapEnv(home);
                var kept = StartLongChild(rig.Tracked);
                var (mgr, handles) = await Adopt(rig, home, kept, null);

                Assert.Equal(new[] { kept.Id }, rig.Supervised);
                mgr.Stop(handles);
                Assert.True(Ended(kept));
            }
        }
        finally { rig.Dispose(); }
    }

    [Fact]
    public async Task F266W_TwoSessions_RealRecord_SessionTwoTakesOverAndRefusesAForgedRecord()
    {
        var rig = new Rig();
        try
        {
            await using (await TestEnv.AcquireEnvGateAsync())
            {
                using var home = new TempHomeScope("keep-two");
                using var env = QuietReapEnv(home);

                var one = rig.Manager();
                one.KeepSessionsActive = () => true;
                one.RecordOwned = OwnedProcessRecord.Record;
                var handlesOne = await one.StartAsync("C:/fake/ssg.exe", new Dictionary<string, string>());
                Assert.True(one.Shutdown(handlesOne, "menu-quit"));
                var kept = handlesOne.Server!;
                Assert.True(StillRuns(kept));
                Assert.Empty(rig.Supervised);

                File.WriteAllText(home.Path("servd.pid"), kept.Id.ToString());
                var port = rig.DropPort();
                var two = rig.Manager(_ => Task.FromResult(new DaemonManager.ScanResult(port, Array.Empty<int>())));
                two.KeepSessionsActive = () => false;
                two.OwnedProof = OwnedProcessRecord.Matches;
                var handlesTwo = await two.StartAsync("C:/fake/ssg.exe", new Dictionary<string, string>());
                Assert.True(handlesTwo.Adopted);
                Assert.Equal(new[] { kept.Id }, rig.Supervised);
                two.Stop(handlesTwo);
                Assert.True(Ended(kept));

                var other = StartLongChild(rig.Tracked);
                Autostart.WriteOwnedPref(serve: true, $"{other.Id}:1");
                File.WriteAllText(home.Path("servd.pid"), other.Id.ToString());
                rig.Supervised.Clear();
                var three = rig.Manager(_ => Task.FromResult(new DaemonManager.ScanResult(port, Array.Empty<int>())));
                three.KeepSessionsActive = () => false;
                three.OwnedProof = OwnedProcessRecord.Matches;
                var handlesThree = await three.StartAsync("C:/fake/ssg.exe", new Dictionary<string, string>());
                Assert.True(handlesThree.Adopted);
                Assert.Empty(rig.Supervised);
                three.Stop(handlesThree);
                Assert.True(StillRuns(other));
            }
        }
        finally { rig.Dispose(); }
    }

    [Fact]
    public async Task F266W_Spawn_StripsTheTokenNames_FromTheChildEnvironment()
    {
        var rig = new Rig { Keep = true };
        try
        {
            await using (await TestEnv.AcquireEnvGateAsync())
            {
                using var home = new TempHomeScope("keep-env");
                using var env = QuietReapEnv(home);
                var mgr = rig.Manager();
                var input = new Dictionary<string, string>
                {
                    ["SSG_INSTALL_TOKEN"] = "a",
                    ["SSG_AUTH_TOKEN"] = "c",
                    ["SSG_DESKTOP"] = "1",
                };

                await mgr.StartAsync("C:/fake/ssg.exe", input);

                Assert.Equal(2, rig.SpawnEnvs.Count);
                foreach (var spawned in rig.SpawnEnvs)
                {
                    Assert.NotNull(spawned);
                    Assert.DoesNotContain("SSG_INSTALL_TOKEN", spawned!.Keys, StringComparer.OrdinalIgnoreCase);
                    Assert.DoesNotContain("SSG_AUTH_TOKEN", spawned.Keys, StringComparer.OrdinalIgnoreCase);
                    Assert.Equal("1", spawned["SSG_DESKTOP"]);
                }
                Assert.Equal(3, input.Count);
            }
        }
        finally { rig.Dispose(); }
    }

    [Fact]
    public void F266W_ScrubTokens_NullStaysNull()
    {
        Assert.Null(DaemonManager.ScrubTokens(null));
    }

    [Fact]
    public void F266W_CreateForShell_WiresTheRealSettingRecordAndProof()
    {
        var mgr = DaemonManager.CreateForShell();

        Assert.Equal((Func<string, int, bool>)OwnedProcessRecord.Record, mgr.RecordOwned);
        Assert.Equal((Func<string, int, bool>)OwnedProcessRecord.Matches, mgr.OwnedProof);
        using var gate = TestEnv.EnterGate();
        using var home = new TempHomeScope("keep-shell");
        Assert.False(mgr.KeepSessionsActive());
        KeepSessions.SetEnabled(true);
        Assert.True(mgr.KeepSessionsActive());
    }

    [Fact]
    public void F266W_DesktopApp_RoutesTheActionAndTheShutdownThroughTheManager()
    {
        var src = File.ReadAllText(Path.Combine(AppDir(), "DesktopApp.cs"));
        Assert.Contains("DaemonManager.CreateForShell()", src);
        Assert.Contains("case \"keep-sessions-toggle\":", src);
        Assert.Contains("_daemon.Shutdown(_daemonHandles, initiator)", src);
        Assert.Equal("keep-sessions-toggle", SsfwWire.Id(SsfwAction.KeepSessionsToggle));
    }

    private static string AppDir()
    {
        var dir = AppContext.BaseDirectory;
        while (dir is not null && !Directory.Exists(Path.Combine(dir, "src", "SigmaShake.Desktop")))
        {
            dir = Path.GetDirectoryName(dir);
        }
        return Path.Combine(dir!, "src", "SigmaShake.Desktop");
    }

    [Fact]
    public void F266W_Setting_DefaultsToOff_Persists_AndTurnsOffAgain()
    {
        using var gate = TestEnv.EnterGate();
        using var home = new TempHomeScope("keep-setting");

        Assert.False(KeepSessions.IsEnabled());
        Assert.False(KeepSessions.IsActive(packaged: false));

        KeepSessions.SetEnabled(true);
        Assert.True(KeepSessions.IsEnabled());
        Assert.True(KeepSessions.IsActive(packaged: false));
        Assert.Contains("keepTerminalSessionsAfterQuit", File.ReadAllText(home.Path("desktop-prefs.json")));

        KeepSessions.SetEnabled(false);
        Assert.False(KeepSessions.IsEnabled());
    }

    [Fact]
    public void F266W_Setting_AMalformedPrefsFile_IsOff()
    {
        using var gate = TestEnv.EnterGate();
        using var home = new TempHomeScope("keep-setting");
        File.WriteAllText(home.Path("desktop-prefs.json"), "{ not json");

        Assert.False(KeepSessions.IsEnabled());
    }

    [Fact]
    public void F266W_Setting_SavingItKeepsTheOtherPrefs_AndTheOtherWayRound()
    {
        using var gate = TestEnv.EnterGate();
        using var home = new TempHomeScope("keep-setting");
        Autostart.WriteGpuAccelPref("off");

        KeepSessions.SetEnabled(true);
        Autostart.WriteNotificationsPref(false);

        Assert.Equal("off", Autostart.ReadGpuAccelPref());
        Assert.True(KeepSessions.IsEnabled());
        Assert.False(NotificationPreference.IsEnabled());
    }

    [Fact]
    public void F266W_Setting_StoreLane_HasNoSetting_EvenWithTheFileSayingTrue()
    {
        using var gate = TestEnv.EnterGate();
        using var home = new TempHomeScope("keep-msix");
        KeepSessions.SetEnabled(true);

        Assert.False(KeepSessions.Available(packaged: true));
        Assert.True(KeepSessions.Available(packaged: false));
        Assert.False(KeepSessions.IsActive(packaged: true));
        Assert.Null(KeepSessions.TrayState(packaged: true));
        Assert.True(KeepSessions.TrayState(packaged: false));
    }

    [Fact]
    public void F266W_Toggle_StoreLane_ChangesNothing()
    {
        var wrote = false;
        var applied = false;

        var result = KeepSessions.Toggle(
            packaged: true, () => false, _ => wrote = true, () => applied = true);

        Assert.False(result.Changed);
        Assert.False(wrote);
        Assert.False(applied);
    }

    [Theory]
    [InlineData(false, true)]
    [InlineData(true, false)]
    public void F266W_Toggle_FlipsTheChoice_AndAppliesIt(bool before, bool after)
    {
        var stored = before;
        var applyCalls = 0;

        var result = KeepSessions.Toggle(
            packaged: false, () => stored, v => stored = v, () => { applyCalls++; return true; });

        Assert.True(result.Changed);
        Assert.Equal(after, result.Enabled);
        Assert.True(result.Applied);
        Assert.Equal(after, stored);
        Assert.Equal(1, applyCalls);
    }

    [Theory]
    [InlineData("menu-quit", true, true)]
    [InlineData("sigint", true, true)]
    [InlineData("menu-quit", false, false)]
    [InlineData("quit-and-stop", true, false)]
    [InlineData("rollback", true, false)]
    [InlineData("update", true, false)]
    public void F266W_KeepsOnShutdown_Table(string initiator, bool active, bool expected)
    {
        Assert.Equal(expected, KeepSessions.KeepsOnShutdown(initiator, active));
    }

    [Fact]
    public void F266W_ToastText_NamesTheState_AndNeverClaimsASuccessThatFailed()
    {
        var on = KeepSessions.ToastText(new KeepSessions.ToggleResult(true, true, true));
        var off = KeepSessions.ToastText(new KeepSessions.ToggleResult(true, false, true));
        var failed = KeepSessions.ToastText(new KeepSessions.ToggleResult(true, true, false));

        Assert.Contains("stay after quit", on.Title);
        Assert.Contains("keep running", on.Body);
        Assert.Contains("Quit ends", off.Title);
        Assert.Contains("end when you quit", off.Body);
        Assert.Contains("could not be fully applied", failed.Body);
        foreach (var text in new[] { on.Title, on.Body, off.Title, off.Body, failed.Title, failed.Body })
        {
            Assert.All(text, c => Assert.True(c < 128));
        }
    }

    private static List<TrayButton> Buttons(bool? keep, bool store = false) =>
        Menus.BuildTrayMenu(new TrayMenuState("1.0.0", null, null, StoreLane: store, KeepSessionsEnabled: keep))
            .OfType<TrayButton>().ToList();

    [Theory]
    [InlineData(false, "Keep Terminal Sessions After Quit")]
    [InlineData(true, "Do Not Keep Terminal Sessions After Quit")]
    public void F266W_Tray_RowNamesTheNextState_AndIsAscii(bool enabled, string label)
    {
        var row = Assert.Single(Buttons(enabled), b => b.Action == "keep-sessions-toggle");

        Assert.Equal(label, row.Label);
        Assert.True(row.Enabled);
        Assert.All(row.Label, c => Assert.True(c < 128));
        Assert.Contains("keep-sessions-toggle", Menus.KnownActions);
    }

    [Fact]
    public void F266W_Tray_NoRowWhenTheStateIsNull_AsInTheStoreLane()
    {
        Assert.DoesNotContain(Buttons(null, store: true), b => b.Action == "keep-sessions-toggle");
        Assert.DoesNotContain(Buttons(null), b => b.Action == "keep-sessions-toggle");
    }

    private static readonly DateTime Start = new(2026, 10, 27, 8, 0, 0, DateTimeKind.Utc);

    private static void WithStartTime(Func<int, DateTime?> startTimeOf, Action body)
    {
        var saved = OwnedProcessRecord.StartTimeOf;
        OwnedProcessRecord.StartTimeOf = startTimeOf;
        try { body(); }
        finally { OwnedProcessRecord.StartTimeOf = saved; }
    }

    [Fact]
    public void F266W_Record_RoundTrips_AndTheSameProcessMatches()
    {
        using var gate = TestEnv.EnterGate();
        using var home = new TempHomeScope("keep-record");
        WithStartTime(_ => Start, () =>
        {
            Assert.True(OwnedProcessRecord.Record("serve", 4242));
            Assert.True(OwnedProcessRecord.Matches("serve", 4242));
            Assert.Equal($"4242:{new DateTimeOffset(Start).ToUnixTimeMilliseconds()}", Autostart.ReadOwnedPref(serve: true));
        });
    }

    [Fact]
    public void F266W_Record_DaemonAndServeAreSeparate()
    {
        using var gate = TestEnv.EnterGate();
        using var home = new TempHomeScope("keep-record");
        WithStartTime(_ => Start, () =>
        {
            Assert.True(OwnedProcessRecord.Record("daemon", 7));
            Assert.True(OwnedProcessRecord.Matches("daemon", 7));
            Assert.False(OwnedProcessRecord.Matches("serve", 7));
            Assert.Null(Autostart.ReadOwnedPref(serve: true));
        });
    }

    [Fact]
    public void F266W_Record_ARecycledPid_AnotherStartTime_IsRefused()
    {
        using var gate = TestEnv.EnterGate();
        using var home = new TempHomeScope("keep-record");
        WithStartTime(_ => Start, () => Assert.True(OwnedProcessRecord.Record("serve", 4242)));

        WithStartTime(_ => Start.AddHours(3), () => Assert.False(OwnedProcessRecord.Matches("serve", 4242)));
        WithStartTime(_ => Start.AddMilliseconds(OwnedProcessRecord.ToleranceMs), () => Assert.True(OwnedProcessRecord.Matches("serve", 4242)));
        WithStartTime(_ => Start.AddMilliseconds(OwnedProcessRecord.ToleranceMs + 1), () => Assert.False(OwnedProcessRecord.Matches("serve", 4242)));
    }

    [Fact]
    public void F266W_Record_AnotherPid_NoRecord_UnreadableStart_AreAllRefused()
    {
        using var gate = TestEnv.EnterGate();
        using var home = new TempHomeScope("keep-record");
        WithStartTime(_ => Start, () =>
        {
            Assert.False(OwnedProcessRecord.Matches("serve", 4242));
            Assert.True(OwnedProcessRecord.Record("serve", 4242));
            Assert.False(OwnedProcessRecord.Matches("serve", 4243));
            Assert.False(OwnedProcessRecord.Matches("serve", 0));
        });
        WithStartTime(_ => null, () =>
        {
            Assert.False(OwnedProcessRecord.Matches("serve", 4242));
            Assert.False(OwnedProcessRecord.Record("daemon", 9));
            Assert.Null(Autostart.ReadOwnedPref(serve: false));
        });
        WithStartTime(_ => Start, () => Assert.False(OwnedProcessRecord.Record("serve", -1)));
    }

    [Theory]
    [InlineData("garbage")]
    [InlineData("4242")]
    [InlineData("4242:")]
    [InlineData("x:1")]
    [InlineData("4242:-5")]
    [InlineData("4242:1:2")]
    public void F266W_Record_AMalformedRecord_IsRefused(string raw)
    {
        using var gate = TestEnv.EnterGate();
        using var home = new TempHomeScope("keep-record");
        Autostart.WriteOwnedPref(serve: true, raw);

        WithStartTime(_ => Start, () => Assert.False(OwnedProcessRecord.Matches("serve", 4242)));
    }

    [Fact]
    public void F266W_Record_ARealProcess_MatchesItsOwnRecord()
    {
        using var gate = TestEnv.EnterGate();
        using var home = new TempHomeScope("keep-record");
        var tracked = new List<Process>();
        try
        {
            var child = StartLongChild(tracked);

            Assert.True(OwnedProcessRecord.Record("serve", child.Id));
            Assert.True(OwnedProcessRecord.Matches("serve", child.Id));
            Assert.False(OwnedProcessRecord.Matches("daemon", child.Id));
        }
        finally { CleanUp(tracked); }
    }

    [Fact]
    public void F266W_Record_AStartTimeReaderThatThrowsAtTheProof_IsARefusal()
    {
        using var gate = TestEnv.EnterGate();
        using var home = new TempHomeScope("keep-record");
        WithStartTime(_ => Start, () => Assert.True(OwnedProcessRecord.Record("serve", 4242)));

        WithStartTime(_ => throw new InvalidOperationException("boom"), () =>
            Assert.False(OwnedProcessRecord.Matches("serve", 4242)));
    }

    [Fact]
    public void F266W_Record_AWriteThatThrows_IsAFalse_NotACrash()
    {
        using var gate = TestEnv.EnterGate();
        using var home = new TempHomeScope("keep-record");
        WithStartTime(_ => throw new InvalidOperationException("boom"), () =>
        {
            Assert.False(OwnedProcessRecord.Record("serve", 4242));
            Assert.False(OwnedProcessRecord.Matches("serve", 4242));
        });
    }
}

public sealed class KeepSessionsJobObjectTests
{
    private static Process StartLongChild()
    {
        var psi = new ProcessStartInfo("ping.exe", "-n 120 127.0.0.1")
        {
            UseShellExecute = false,
            CreateNoWindow = true,
            RedirectStandardOutput = true,
            RedirectStandardError = true,
        };
        return Process.Start(psi)!;
    }

    private static void Kill(Process p)
    {
        try { if (!p.HasExited) p.Kill(entireProcessTree: true); } catch { }
        try { p.Dispose(); } catch { }
    }

    [Fact]
    public void F266W_Job_WithTheLimit_EndsTheChild_WhenTheJobCloses()
    {
        var job = JobObject.CreateJob(kill: true);
        Assert.NotEqual(IntPtr.Zero, job);
        var child = StartLongChild();
        try
        {
            Assert.True(JobObject.AssignPid(job, child.Id));
            JobObject.CloseJob(job);

            Assert.True(child.WaitForExit(3000));
        }
        finally { Kill(child); }
    }

    [Fact]
    public void F266W_Job_WithoutTheLimit_KeepsTheChild_WhenTheJobCloses()
    {
        var job = JobObject.CreateJob(kill: false);
        Assert.NotEqual(IntPtr.Zero, job);
        var child = StartLongChild();
        try
        {
            Assert.True(JobObject.AssignPid(job, child.Id));
            JobObject.CloseJob(job);

            Assert.False(child.WaitForExit(300));
        }
        finally { Kill(child); }
    }

    [Fact]
    public void F266W_Job_ClearingTheLimitLater_KeepsAChildThatIsAlreadyInTheJob()
    {
        var job = JobObject.CreateJob(kill: true);
        var child = StartLongChild();
        try
        {
            Assert.True(JobObject.AssignPid(job, child.Id));
            Assert.True(JobObject.SetLimit(job, kill: false));
            JobObject.CloseJob(job);

            Assert.False(child.WaitForExit(300));
        }
        finally { Kill(child); }
    }

    [Fact]
    public void F266W_Job_SettingTheLimitAgain_BindsTheChildAgain()
    {
        var job = JobObject.CreateJob(kill: false);
        var child = StartLongChild();
        try
        {
            Assert.True(JobObject.AssignPid(job, child.Id));
            Assert.True(JobObject.SetLimit(job, kill: true));
            JobObject.CloseJob(job);

            Assert.True(child.WaitForExit(3000));
        }
        finally { Kill(child); }
    }

    [Fact]
    public void F266W_Job_AChildOutsideAnyJob_CanJoinLater_AndThenEndsWithIt()
    {
        var job = JobObject.CreateJob(kill: true);
        var child = StartLongChild();
        try
        {
            Assert.False(child.WaitForExit(100));
            Assert.True(JobObject.AssignPid(job, child.Id));
            JobObject.CloseJob(job);

            Assert.True(child.WaitForExit(3000));
        }
        finally { Kill(child); }
    }

    [Fact]
    public void F266W_Job_AssignOfADeadPid_IsFalse()
    {
        var job = JobObject.CreateJob(kill: true);
        try
        {
            Assert.False(JobObject.AssignPid(job, int.MaxValue - 1));
        }
        finally { JobObject.CloseJob(job); }
    }

    [Fact]
    public void F266W_Job_TheProcessWideJob_CanBeClearedAndSetAgain()
    {
        try
        {
            Assert.True(JobObject.SetKillOnClose(false));
        }
        finally
        {
            Assert.True(JobObject.SetKillOnClose(true));
        }
    }
}
