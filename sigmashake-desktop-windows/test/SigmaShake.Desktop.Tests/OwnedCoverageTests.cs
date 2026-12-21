using System;
using System.Collections.Generic;
using System.Diagnostics;
using System.Globalization;
using System.IO;
using System.Threading;
using SigmaShake.Desktop.Daemon;
using SigmaShake.Desktop.Integration;
using Xunit;

namespace SigmaShake.Desktop.Tests;

[Collection("DaemonPorts")]
public sealed class OwnedCoverageTests
{
    private static int SelfPid => Environment.ProcessId;

    private static Process StartLiveChild(List<Process> tracked)
    {
        var psi = new ProcessStartInfo
        {
            FileName = "cmd.exe",
            Arguments = "/c ping -n 6 127.0.0.1 >NUL",
            UseShellExecute = false,
            CreateNoWindow = true,
            RedirectStandardOutput = true,
            RedirectStandardError = true,
        };
        var p = Process.Start(psi)!;
        tracked.Add(p);
        return p;
    }

    private static int DeadChildPid()
    {
        var psi = new ProcessStartInfo("cmd.exe", "/c exit 0")
        {
            UseShellExecute = false,
            CreateNoWindow = true,
            RedirectStandardOutput = true,
            RedirectStandardError = true,
        };
        int pid;
        using (var p = Process.Start(psi)!)
        {
            pid = p.Id;
            p.WaitForExit(5_000);
        }
        for (int i = 0; i < 100 && ProcQuery.ProcessSignalable(pid) != ProcQuery.Liveness.Dead; i++)
            Thread.Sleep(20);
        return pid;
    }

    private static void CleanUp(List<Process> tracked)
    {
        foreach (var p in tracked)
        {
            try { if (!p.HasExited) p.Kill(entireProcessTree: true); }
            catch { }
            try { p.Dispose(); } catch { }
        }
        tracked.Clear();
    }

    [Fact]
    public void KillPid_LiveChild_TerminatesIt()
    {
        var tracked = new List<Process>();
        try
        {
            var child = StartLiveChild(tracked);
            Assert.False(child.HasExited);

            DaemonManager.KillPid(child.Id);

            Assert.True(child.WaitForExit(5_000));
            Assert.True(child.HasExited);
        }
        finally { CleanUp(tracked); }
    }

    [Fact]
    public void KillPid_DeadPid_Throws()
    {
        int dead = DeadChildPid();
        Assert.ThrowsAny<Exception>(() => DaemonManager.KillPid(dead));
    }

    [Fact]
    public void ReapStaleCohort_KillsLiveStaleServe_AndUnlinksServePid()
    {
        var tracked = new List<Process>();
        try
        {
            lock (TestEnv.EnvGate)
            {
                using var home = new TempHomeScope("oc-cohort-live");
                using var env = new EnvScope("SSG_DAEMON_PID", "SSG_DAEMON_SOCKET");
                var daemonPid = Path.Combine(home.HomeDir, "evald.pid");
                var daemonSock = Path.Combine(home.HomeDir, "evald.sock");
                File.WriteAllText(daemonPid, DeadChildPid().ToString(CultureInfo.InvariantCulture));
                File.WriteAllText(daemonSock, "");
                env.Set("SSG_DAEMON_PID", daemonPid);
                env.Set("SSG_DAEMON_SOCKET", daemonSock);

                var servePid = Path.Combine(home.HomeDir, "servd.pid");
                File.WriteAllText(servePid, "x");

                var victim = StartLiveChild(tracked);
                File.WriteAllText(servePid, victim.Id.ToString(CultureInfo.InvariantCulture));
                var (l, c, s) = (ServeProof.ListenersOf, ServeProof.CmdlineOf, ServeProof.StartMsOf);
                try
                {
                    ServeProof.ListenersOf = _ => new HashSet<int> { victim.Id };
                    ServeProof.CmdlineOf = _ => "ssg.exe serve --port 5599";
                    ServeProof.StartMsOf = _ => 1_780_000_000_000;
                    DaemonManager.ReapStaleCohort(
                        new[] { victim.Id },
                        claims: new Dictionary<int, DaemonManager.StaleServe>
                        {
                            [victim.Id] = new DaemonManager.StaleServe(5599, 1_780_000_000_000),
                        });
                }
                finally
                {
                    (ServeProof.ListenersOf, ServeProof.CmdlineOf, ServeProof.StartMsOf) = (l, c, s);
                }

                Assert.True(victim.WaitForExit(5_000));
                Assert.False(File.Exists(servePid));
                Assert.False(File.Exists(daemonPid));
                Assert.False(File.Exists(daemonSock));
            }
        }
        finally { CleanUp(tracked); }
    }

    [Fact]
    public void ReapStaleCohort_BogusStalePid_SwallowsKillError()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("oc-cohort-bogus");
            using var env = new EnvScope("SSG_DAEMON_PID", "SSG_DAEMON_SOCKET");
            var daemonPid = Path.Combine(home.HomeDir, "evald.pid");
            var daemonSock = Path.Combine(home.HomeDir, "evald.sock");
            env.Set("SSG_DAEMON_PID", daemonPid);
            env.Set("SSG_DAEMON_SOCKET", daemonSock);

            int dead = DeadChildPid();
            var ex = Record.Exception(() => DaemonManager.ReapStaleCohort(new[] { dead }));
            Assert.Null(ex);
        }
    }

    [Fact]
    public void ReapStaleCohort_KillsPairedLiveDaemon_WhenDaemonPidAlive()
    {
        var tracked = new List<Process>();
        try
        {
            lock (TestEnv.EnvGate)
            {
                using var home = new TempHomeScope("oc-cohort-daemon");
                using var env = new EnvScope("SSG_DAEMON_PID", "SSG_DAEMON_SOCKET");
                var daemonPid = Path.Combine(home.HomeDir, "evald.pid");
                var daemonSock = Path.Combine(home.HomeDir, "evald.sock");
                env.Set("SSG_DAEMON_PID", daemonPid);
                env.Set("SSG_DAEMON_SOCKET", daemonSock);

                var daemonVictim = StartLiveChild(tracked);
                File.WriteAllText(daemonPid, daemonVictim.Id.ToString(CultureInfo.InvariantCulture));
                File.WriteAllText(daemonSock, "");

                DaemonManager.ReapStaleCohort(Array.Empty<int>());

                Assert.True(daemonVictim.WaitForExit(5_000));
                Assert.False(File.Exists(daemonPid));
                Assert.False(File.Exists(daemonSock));
            }
        }
        finally { CleanUp(tracked); }
    }

    private static (bool Killed, bool FilesStayed) CohortRun(long shellUnix, long daemonUnix, bool expectReaped)
    {
        var tracked = new List<Process>();
        try
        {
            using (TestEnv.EnterGate())
            {
                using var home = new TempHomeScope("oc-cohort-keep");
                using var env = new EnvScope("SSG_DAEMON_PID", "SSG_DAEMON_SOCKET");
                var daemonPid = Path.Combine(home.HomeDir, "evald.pid");
                var daemonSock = Path.Combine(home.HomeDir, "evald.sock");
                env.Set("SSG_DAEMON_PID", daemonPid);
                env.Set("SSG_DAEMON_SOCKET", daemonSock);

                var daemon = StartLiveChild(tracked);
                File.WriteAllText(daemonPid, daemon.Id.ToString(CultureInfo.InvariantCulture));
                File.WriteAllText(daemonSock, "");

                DaemonManager.ReapStaleCohort(Array.Empty<int>(), shellUnix, () => daemonUnix);

                bool killed = daemon.WaitForExit(expectReaped ? 5_000 : 300);
                bool filesStayed = File.Exists(daemonPid) && File.Exists(daemonSock);
                return (killed, filesStayed);
            }
        }
        finally { CleanUp(tracked); }
    }

    private static void AssertKept((bool Killed, bool FilesStayed) r)
    {
        Assert.False(r.Killed);
        Assert.True(r.FilesStayed);
    }

    private static void AssertReaped((bool Killed, bool FilesStayed) r)
    {
        Assert.True(r.Killed);
        Assert.False(r.FilesStayed);
    }

    [Fact]
    public void ReapStaleCohort_DaemonNewerThanShell_IsKept() =>
        AssertKept(CohortRun(shellUnix: 1000, daemonUnix: 2000, expectReaped: false));

    [Fact]
    public void ReapStaleCohort_DaemonEqualToShell_IsKept() =>
        AssertKept(CohortRun(shellUnix: 1000, daemonUnix: 1000, expectReaped: false));

    [Fact]
    public void ReapStaleCohort_DaemonOlderThanShell_IsReaped() =>
        AssertReaped(CohortRun(shellUnix: 2000, daemonUnix: 1000, expectReaped: true));

    [Fact]
    public void ReapStaleCohort_UnknownDaemonBuild_KeepsOldBehaviorReaps() =>
        AssertReaped(CohortRun(shellUnix: 1000, daemonUnix: 0, expectReaped: true));

    [Fact]
    public void ReapStaleCohort_UnknownShellBuild_KeepsOldBehaviorReaps() =>
        AssertReaped(CohortRun(shellUnix: 0, daemonUnix: 2000, expectReaped: true));

    [Theory]
    [InlineData(2000L, 1000L, true)]
    [InlineData(1000L, 1000L, true)]
    [InlineData(1000L, 2000L, false)]
    [InlineData(0L, 1000L, false)]
    [InlineData(1000L, 0L, false)]
    [InlineData(0L, 0L, false)]
    public void KeepsDaemon_Table(long daemonUnix, long shellUnix, bool expected) =>
        Assert.Equal(expected, DaemonManager.KeepsDaemon(daemonUnix, shellUnix));

    [Fact]
    public void ReadDaemonCommitUnix_SidecarMatchingPidFile_ReturnsCommitUnix()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("oc-sidecar-ok");
            using var env = new EnvScope("SSG_DAEMON_PID", "SSG_DAEMON_SOCKET");
            var pidPath = Path.Combine(home.HomeDir, "evald.pid");
            var sockPath = Path.Combine(home.HomeDir, "evald.sock");
            env.Set("SSG_DAEMON_PID", pidPath);
            env.Set("SSG_DAEMON_SOCKET", sockPath);
            File.WriteAllText(pidPath, "4242\nv\nC:\\ssg.exe\n");
            File.WriteAllText(sockPath + ".build", "{\"pid\":4242,\"version\":\"1.2.3\",\"commit_unix\":1777}\n");

            Assert.Equal(1777L, DaemonManager.ReadDaemonCommitUnix());
        }
    }

    [Fact]
    public void ReadDaemonCommitUnix_SidecarOfOtherPid_OrMissing_OrBroken_ReturnsZero()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("oc-sidecar-bad");
            using var env = new EnvScope("SSG_DAEMON_PID", "SSG_DAEMON_SOCKET");
            var pidPath = Path.Combine(home.HomeDir, "evald.pid");
            var sockPath = Path.Combine(home.HomeDir, "evald.sock");
            env.Set("SSG_DAEMON_PID", pidPath);
            env.Set("SSG_DAEMON_SOCKET", sockPath);
            File.WriteAllText(pidPath, "4242");

            Assert.Equal(0L, DaemonManager.ReadDaemonCommitUnix());
            File.WriteAllText(sockPath + ".build", "{\"pid\":1,\"commit_unix\":1777}");
            Assert.Equal(0L, DaemonManager.ReadDaemonCommitUnix());
            File.WriteAllText(sockPath + ".build", "not json");
            Assert.Equal(0L, DaemonManager.ReadDaemonCommitUnix());
        }
    }

    [Fact]
    public void PidFileHolderReused_HolderStartedBeforePidWritten_IsFalse()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("oc-reuse-before");
            var path = home.Path("hold.pid");
            File.WriteAllText(path, SelfPid.ToString(CultureInfo.InvariantCulture));
            File.SetLastWriteTimeUtc(path, DateTime.UtcNow.AddHours(1));

            Assert.False(ProcQuery.PidFileHolderReused(path, SelfPid));
        }
    }

    [Fact]
    public void PidFileHolderReused_BogusPidNoStartTime_IsFalse()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("oc-reuse-nostart");
            var path = home.Path("hold.pid");
            File.WriteAllText(path, "x");
            File.SetLastWriteTimeUtc(path, new DateTime(2000, 1, 1, 0, 0, 0, DateTimeKind.Utc));

            Assert.False(ProcQuery.PidFileHolderReused(path, 0x6FFF_FFFF));
        }
    }

    [Fact]
    public void FindProjectRootFast_SigmashakeMarkerAsFile_IsSkipped()
    {
        var root = TestEnv.NewTempDir("oc-marker-file");
        try
        {
            var leaf = Path.Combine(root, "x", "y");
            Directory.CreateDirectory(leaf);
            var markerDir = Path.Combine(root, "x");
            File.WriteAllText(Path.Combine(markerDir, ".sigmashake"), "");
            Directory.CreateDirectory(Path.Combine(root, ".sigmashake"));
            Assert.Equal(root, ProcQuery.FindProjectRootFast(leaf));
        }
        finally { TestEnv.TryDeleteDir(root); }
    }

    [Fact]
    public void UpdateState_MarkSsgNotified_ThenAlreadySsgNotified_SameVersion_IsTrue()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("oc-ssgnotify");
            Assert.False(UpdateState.AlreadySsgNotified("0.29.200"));

            UpdateState.MarkSsgNotified("0.29.200");
            Assert.True(UpdateState.AlreadySsgNotified("0.29.200"));
            Assert.False(UpdateState.AlreadySsgNotified("0.29.201"));
        }
    }

    [Fact]
    public void UpdateState_AlreadySsgNotified_EmptyVersion_IsFalse()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("oc-ssgnotify-empty");
            UpdateState.MarkSsgNotified("0.29.5");
            Assert.False(UpdateState.AlreadySsgNotified(""));
        }
    }

    [Fact]
    public void UpdateState_Ssg_And_Shell_DedupKeys_DoNotCollide()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("oc-ssgnotify-iso");
            UpdateState.MarkNotified("hash-A", "0.1.50");
            Assert.True(UpdateState.AlreadyNotified("hash-A"));
            Assert.False(UpdateState.AlreadySsgNotified("0.1.50"));

            UpdateState.MarkSsgNotified("0.29.9");
            Assert.True(UpdateState.AlreadySsgNotified("0.29.9"));
            Assert.True(UpdateState.AlreadyNotified("hash-A"));
        }
    }

    [Fact]
    public void UpdateState_MarkNotified_DestAndTmpLocked_DegradesWithoutThrow()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("oc-upd-locked");
            var path = home.Path("desktop-update-state.json");
            var tmp = $"{path}.{Environment.ProcessId}.tmp";
            File.WriteAllText(path, "{}");
            File.WriteAllText(tmp, "stale");
            using var holdPath = new FileStream(path, FileMode.Open, FileAccess.ReadWrite, FileShare.None);
            using var holdTmp = new FileStream(tmp, FileMode.Open, FileAccess.ReadWrite, FileShare.None);

            var ex = Record.Exception(() => UpdateState.MarkNotified("h", "0.1.9"));
            Assert.Null(ex);
        }
    }

    [Fact]
    public void WizardState_Save_DestAndTmpLocked_DegradesWithoutThrow()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("oc-wiz-locked");
            var path = home.Path("wizard.json");
            var tmp = $"{path}.{Environment.ProcessId}.tmp";
            File.WriteAllText(path, "{}");
            File.WriteAllText(tmp, "stale");
            using var holdPath = new FileStream(path, FileMode.Open, FileAccess.ReadWrite, FileShare.None);
            using var holdTmp = new FileStream(tmp, FileMode.Open, FileAccess.ReadWrite, FileShare.None);

            WizardStateData? merged = null;
            var ex = Record.Exception(() =>
                merged = WizardState.Save(s => s.SetupCompleted = true));
            Assert.Null(ex);
            Assert.NotNull(merged);
            Assert.True(merged!.SetupCompleted);
        }
    }

    [Fact]
    public void WindowState_SaveWindowFrame_DestLocked_DebouncedFlush_DoesNotCrash()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("oc-win-locked");
            var path = home.Path("desktop-window-state.json");
            File.WriteAllText(path, "{\"version\":1,\"windows\":{}}");
            string winId = "oc-locked-" + Guid.NewGuid().ToString("N");
            using (var hold = new FileStream(path, FileMode.Open, FileAccess.ReadWrite, FileShare.None))
            {
                var ex = Record.Exception(() =>
                    WindowState.SaveWindowFrame(winId, new WindowFrame(10, 20, 800, 600)));
                Assert.Null(ex);
                var flushDeadline = DateTime.UtcNow.AddSeconds(4);
                while (WindowState.IsFlushPending(winId) && DateTime.UtcNow < flushDeadline)
                    Thread.Sleep(20);
                Assert.False(WindowState.IsFlushPending(winId), "debounced flush did not run");
            }
            Assert.True(File.Exists(path));
        }
    }

    [Fact]
    public void Acquire_WhenHomeDirUncreatable_FailsOpen_ReturnsTrue()
    {
        lock (TestEnv.EnvGate)
        {
            var root = TestEnv.NewTempDir("oc-acquire-failopen");
            try
            {
                var fileAsParent = Path.Combine(root, "not-a-dir");
                File.WriteAllText(fileAsParent, "x");
                var bogusHome = Path.Combine(fileAsParent, "sub", ".sigmashake");

                using var env = new EnvScope("SIGMASHAKE_HOME", "SIGMASHAKE_DIR");
                env.Set("SIGMASHAKE_HOME", bogusHome);
                env.Set("SIGMASHAKE_DIR", null);

                Assert.True(SingleInstance.Acquire());
                Assert.False(File.Exists(Path.Combine(bogusHome, "desktop.lock")));
            }
            finally { TestEnv.TryDeleteDir(root); }
        }
    }

    [Fact]
    public void ForwardArgsToPrimary_UniquePipeNoListener_SwallowsError()
    {
        string pipe = "sigmashake-desktop-test-" + Guid.NewGuid().ToString("N");
        var ex = Record.Exception(() =>
            SingleInstance.ForwardArgsToPrimary(new[] { "sigmashake://x" }, pipe));
        Assert.Null(ex);
    }
}
