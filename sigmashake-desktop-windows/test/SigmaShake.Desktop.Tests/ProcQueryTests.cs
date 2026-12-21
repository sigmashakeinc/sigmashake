using System;
using System.Diagnostics;
using System.Globalization;
using System.IO;
using System.Security.Cryptography;
using System.Text;
using SigmaShake.Desktop.Daemon;
using Xunit;

namespace SigmaShake.Desktop.Tests;

public sealed class ProcQueryTests
{
    private static int SelfPid => Process.GetCurrentProcess().Id;

    private const int BogusPid = 0x6FFF_FFFF;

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

    [Fact]
    public void Liveness_Enum_HasAllExpectedMembers()
    {
        Assert.Equal(5, Enum.GetValues(typeof(ProcQuery.Liveness)).Length);
        Assert.True(Enum.IsDefined(typeof(ProcQuery.Liveness), ProcQuery.Liveness.Alive));
        Assert.True(Enum.IsDefined(typeof(ProcQuery.Liveness), ProcQuery.Liveness.Dead));
        Assert.True(Enum.IsDefined(typeof(ProcQuery.Liveness), ProcQuery.Liveness.Unsignalable));
        Assert.True(Enum.IsDefined(typeof(ProcQuery.Liveness), ProcQuery.Liveness.NoPid));
        Assert.True(Enum.IsDefined(typeof(ProcQuery.Liveness), ProcQuery.Liveness.NoSuch));
    }

    [Fact]
    public void ProcessSignalable_Self_IsAlive()
    {
        Assert.Equal(ProcQuery.Liveness.Alive, ProcQuery.ProcessSignalable(SelfPid));
    }

    [Fact]
    public void ProcessSignalable_BogusHighPid_IsDead()
    {
        Assert.Equal(ProcQuery.Liveness.Dead, ProcQuery.ProcessSignalable(BogusPid));
    }

    [Fact]
    public void ProcessSignalable_ExitedChildPid_IsDead()
    {
        Assert.Equal(ProcQuery.Liveness.Dead, ProcQuery.ProcessSignalable(DeadChildPid()));
    }

    [Theory]
    [InlineData(0)]
    [InlineData(-1)]
    [InlineData(-12345)]
    public void ProcessSignalable_NonPositivePid_IsNoSuch(int pid)
    {
        Assert.Equal(ProcQuery.Liveness.NoSuch, ProcQuery.ProcessSignalable(pid));
    }

    [Fact]
    public void CheckPidLiveness_MultiLineRecord_ReadsPidFromFirstLine()
    {
        var path = Path.Combine(Path.GetTempPath(), "pq-multiline-" + Guid.NewGuid().ToString("N") + ".pid");
        try
        {
            File.WriteAllText(path, $"{Environment.ProcessId}\n0.0.0-dev+x\nC:\\ssg-go.exe\nworkspace=3458f1bab7b6\n");
            var (liveness, pid) = ProcQuery.CheckPidLiveness(path);
            Assert.Equal(ProcQuery.Liveness.Alive, liveness);
            Assert.Equal(Environment.ProcessId, pid);
        }
        finally { File.Delete(path); }
    }

    [Fact]
    public void CheckPidLiveness_GarbageFirstLine_IsNoPid()
    {
        var path = Path.Combine(Path.GetTempPath(), "pq-garbage-" + Guid.NewGuid().ToString("N") + ".pid");
        try
        {
            File.WriteAllText(path, "not-a-pid\n1234\n");
            var (liveness, pid) = ProcQuery.CheckPidLiveness(path);
            Assert.Equal(ProcQuery.Liveness.NoPid, liveness);
            Assert.Null(pid);
        }
        finally { File.Delete(path); }
    }

    [Fact]
    public void DaemonPidPath_DefaultNamespace_FollowsSpawnCwd_NotProcessCwd()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("pq-ns-spawn-cwd");
            var runHome = TestEnv.NewTempDir("pq-ns-run-home");
            var elsewhere = TestEnv.NewTempDir("pq-ns-process-cwd");
            var savedCwd = Directory.GetCurrentDirectory();
            try
            {
                Directory.CreateDirectory(Path.Combine(home.HomeDir, ".claude"));
                using var env = new EnvScope("HOME", "SSG_WORKSPACE_NS", "SSG_PROJECT_CWD", "SSG_DAEMON_PID");
                env.Set("HOME", runHome);
                env.Set("SSG_WORKSPACE_NS", null);
                env.Set("SSG_PROJECT_CWD", null);
                env.Set("SSG_DAEMON_PID", null);
                Directory.SetCurrentDirectory(elsewhere);

                var expected = Path.Combine(
                    runHome, ".sigmashake", "run", ProcQuery.WorkspaceHashOf(home.HomeDir), "evald.pid");
                Assert.Equal(expected, ProcQuery.DaemonPidPath());
            }
            finally
            {
                Directory.SetCurrentDirectory(savedCwd);
                TestEnv.TryDeleteDir(runHome);
                TestEnv.TryDeleteDir(elsewhere);
            }
        }
    }

    [Fact]
    public void CheckPidLiveness_MissingFile_IsNoPid()
    {
        var dir = TestEnv.NewTempDir("pq-missing");
        try
        {
            var path = Path.Combine(dir, "evald.pid");
            var (liveness, pid) = ProcQuery.CheckPidLiveness(path);
            Assert.Equal(ProcQuery.Liveness.NoPid, liveness);
            Assert.Null(pid);
        }
        finally { TestEnv.TryDeleteDir(dir); }
    }

    [Fact]
    public void CheckPidLiveness_SelfPid_IsAlive()
    {
        var dir = TestEnv.NewTempDir("pq-self");
        try
        {
            var path = Path.Combine(dir, "evald.pid");
            File.WriteAllText(path, SelfPid.ToString(CultureInfo.InvariantCulture));
            var (liveness, pid) = ProcQuery.CheckPidLiveness(path);
            Assert.Equal(ProcQuery.Liveness.Alive, liveness);
            Assert.Equal(SelfPid, pid);
        }
        finally { TestEnv.TryDeleteDir(dir); }
    }

    [Fact]
    public void CheckPidLiveness_TrimsWhitespaceAroundPid()
    {
        var dir = TestEnv.NewTempDir("pq-trim");
        try
        {
            var path = Path.Combine(dir, "evald.pid");
            File.WriteAllText(path, $"  {SelfPid}\r\n");
            var (liveness, pid) = ProcQuery.CheckPidLiveness(path);
            Assert.Equal(ProcQuery.Liveness.Alive, liveness);
            Assert.Equal(SelfPid, pid);
        }
        finally { TestEnv.TryDeleteDir(dir); }
    }

    [Fact]
    public void CheckPidLiveness_DeadPid_IsDead()
    {
        var dir = TestEnv.NewTempDir("pq-dead");
        try
        {
            var path = Path.Combine(dir, "evald.pid");
            File.WriteAllText(path, BogusPid.ToString(CultureInfo.InvariantCulture));
            var (liveness, pid) = ProcQuery.CheckPidLiveness(path);
            Assert.Equal(ProcQuery.Liveness.Dead, liveness);
            Assert.Equal(BogusPid, pid);
        }
        finally { TestEnv.TryDeleteDir(dir); }
    }

    [Theory]
    [InlineData("not-a-number")]
    [InlineData("")]
    [InlineData("   ")]
    [InlineData("12.5")]
    [InlineData("0xFF")]
    public void CheckPidLiveness_MalformedContent_IsNoPid(string raw)
    {
        var dir = TestEnv.NewTempDir("pq-malformed");
        try
        {
            var path = Path.Combine(dir, "evald.pid");
            File.WriteAllText(path, raw);
            var (liveness, pid) = ProcQuery.CheckPidLiveness(path);
            Assert.Equal(ProcQuery.Liveness.NoPid, liveness);
            Assert.Null(pid);
        }
        finally { TestEnv.TryDeleteDir(dir); }
    }

    [Theory]
    [InlineData("0")]
    [InlineData("-1")]
    [InlineData("-9999")]
    public void CheckPidLiveness_NonPositivePid_IsNoPid(string raw)
    {
        var dir = TestEnv.NewTempDir("pq-nonpos");
        try
        {
            var path = Path.Combine(dir, "evald.pid");
            File.WriteAllText(path, raw);
            var (liveness, pid) = ProcQuery.CheckPidLiveness(path);
            Assert.Equal(ProcQuery.Liveness.NoPid, liveness);
            Assert.Null(pid);
        }
        finally { TestEnv.TryDeleteDir(dir); }
    }

    [Fact]
    public void ProcessCmdline_Self_IsNonEmpty_AndNamesTheHostExe()
    {
        var cmd = ProcQuery.ProcessCmdline(SelfPid);
        Assert.False(string.IsNullOrEmpty(cmd));
        var moduleName = Path.GetFileName(
            Process.GetCurrentProcess().MainModule!.FileName);
        Assert.Contains(
            Path.GetFileNameWithoutExtension(moduleName),
            cmd!,
            StringComparison.OrdinalIgnoreCase);
    }

    [Fact]
    public void ProcessCmdline_BogusPid_IsNull()
    {
        Assert.Null(ProcQuery.ProcessCmdline(BogusPid));
    }

    [Theory]
    [InlineData(0)]
    [InlineData(-1)]
    public void ProcessCmdline_NonPositivePid_IsNull(int pid)
    {
        Assert.Null(ProcQuery.ProcessCmdline(pid));
    }

    [Fact]
    public void ProcessCmdline_ExitedChildPid_IsNull()
    {
        Assert.Null(ProcQuery.ProcessCmdline(DeadChildPid()));
    }

    [Fact]
    public void ProcessStartTime_Self_IsASanePastTime()
    {
        var start = ProcQuery.ProcessStartTime(SelfPid);
        Assert.NotNull(start);
        var startUtc = start!.Value.ToUniversalTime();
        Assert.True(startUtc <= DateTime.UtcNow.AddMinutes(1),
            $"start {startUtc:o} should not be in the future");
        Assert.True(startUtc >= DateTime.UtcNow.AddDays(-365),
            $"start {startUtc:o} should be within the last year");
    }

    [Fact]
    public void ProcessStartTime_BogusPid_IsNull()
    {
        Assert.Null(ProcQuery.ProcessStartTime(BogusPid));
    }

    [Theory]
    [InlineData(0)]
    [InlineData(-5)]
    public void ProcessStartTime_NonPositivePid_IsNull(int pid)
    {
        Assert.Null(ProcQuery.ProcessStartTime(pid));
    }

    [Fact]
    public void PidFileHolderReused_SelfPid_WrittenNow_IsFalse()
    {
        var dir = TestEnv.NewTempDir("pq-reuse-self");
        try
        {
            var path = Path.Combine(dir, "evald.pid");
            File.WriteAllText(path, SelfPid.ToString(CultureInfo.InvariantCulture));
            Assert.False(ProcQuery.PidFileHolderReused(path, SelfPid));
        }
        finally { TestEnv.TryDeleteDir(dir); }
    }

    [Fact]
    public void PidFileHolderReused_SelfPid_AncientMtime_IsTrue()
    {
        var dir = TestEnv.NewTempDir("pq-reuse-old");
        try
        {
            var path = Path.Combine(dir, "evald.pid");
            File.WriteAllText(path, SelfPid.ToString(CultureInfo.InvariantCulture));
            File.SetLastWriteTimeUtc(path, new DateTime(2000, 1, 1, 0, 0, 0, DateTimeKind.Utc));
            Assert.True(ProcQuery.PidFileHolderReused(path, SelfPid));
        }
        finally { TestEnv.TryDeleteDir(dir); }
    }

    [Fact]
    public void PidFileHolderReused_WithinSkewBudget_IsFalse()
    {
        var dir = TestEnv.NewTempDir("pq-reuse-skew");
        try
        {
            var path = Path.Combine(dir, "evald.pid");
            File.WriteAllText(path, SelfPid.ToString(CultureInfo.InvariantCulture));
            File.SetLastWriteTimeUtc(path, DateTime.UtcNow);
            Assert.False(ProcQuery.PidFileHolderReused(path, SelfPid));
        }
        finally { TestEnv.TryDeleteDir(dir); }
    }

    [Fact]
    public void PidFileHolderReused_MissingFile_IsFalse()
    {
        var dir = TestEnv.NewTempDir("pq-reuse-missing");
        try
        {
            var path = Path.Combine(dir, "does-not-exist.pid");
            Assert.False(ProcQuery.PidFileHolderReused(path, SelfPid));
        }
        finally { TestEnv.TryDeleteDir(dir); }
    }

    [Fact]
    public void PidFileHolderReused_DeadPid_IsFalse()
    {
        var dir = TestEnv.NewTempDir("pq-reuse-dead");
        try
        {
            var path = Path.Combine(dir, "evald.pid");
            File.WriteAllText(path, BogusPid.ToString(CultureInfo.InvariantCulture));
            File.SetLastWriteTimeUtc(path, new DateTime(2000, 1, 1, 0, 0, 0, DateTimeKind.Utc));
            Assert.False(ProcQuery.PidFileHolderReused(path, BogusPid));
        }
        finally { TestEnv.TryDeleteDir(dir); }
    }

    [Theory]
    [InlineData(@"C:\Users\u\.sigmashake\bin\ssg.exe daemon --port 5599")]
    [InlineData(@"ssg.exe DAEMON")]
    [InlineData(@"C:\X\SSG-HOOKW.EXE daemon")]
    [InlineData(@"node C:\repo\src\CLI.TS daemon")]
    [InlineData(@"/usr/bin/ssg daemon start")]
    public void IsSsgDaemonCmdline_True_ForDaemonCommandLines(string cmdline)
    {
        Assert.True(ProcQuery.IsSsgDaemonCmdline(cmdline));
    }

    [Theory]
    [InlineData(@"ssg serve --port 5599")]
    [InlineData(@"C:\Windows\System32\svchost.exe daemon")]
    [InlineData(@"node C:\repo\src\cli.ts serve")]
    [InlineData(@"some-other-daemon --flag")]
    [InlineData("")]
    public void IsSsgDaemonCmdline_False_ForNonDaemonCommandLines(string cmdline)
    {
        Assert.False(ProcQuery.IsSsgDaemonCmdline(cmdline));
    }

    [Fact]
    public void IsSsgDaemonCmdline_Null_IsFalse()
    {
        Assert.False(ProcQuery.IsSsgDaemonCmdline(null));
    }

    [Fact]
    public void WorkspaceHashOf_Is12LowerHexChars()
    {
        var hash = ProcQuery.WorkspaceHashOf(@"C:\some\project");
        Assert.Equal(12, hash.Length);
        foreach (var c in hash)
        {
            bool hex = (c >= '0' && c <= '9') || (c >= 'a' && c <= 'f');
            Assert.True(hex, $"'{c}' is not lowercase hex");
        }
    }

    [Fact]
    public void WorkspaceHashOf_IsDeterministic()
    {
        var a = ProcQuery.WorkspaceHashOf(@"C:\repo\sigmashake-mono");
        var b = ProcQuery.WorkspaceHashOf(@"C:\repo\sigmashake-mono");
        Assert.Equal(a, b);
    }

    [Fact]
    public void WorkspaceHashOf_DifferentPaths_DifferHashes()
    {
        var a = ProcQuery.WorkspaceHashOf(@"C:\repo\one");
        var b = ProcQuery.WorkspaceHashOf(@"C:\repo\two");
        Assert.NotEqual(a, b);
    }

    [Fact]
    public void WorkspaceHashOf_MatchesRawUtf8Sha256Prefix()
    {
        const string dir = @"C:\repo\sigmashake-mono";
        byte[] bytes = SHA256.HashData(Encoding.UTF8.GetBytes(dir));
        var sb = new StringBuilder(64);
        foreach (var b in bytes) sb.Append(b.ToString("x2", CultureInfo.InvariantCulture));
        var expected = sb.ToString(0, 12);
        Assert.Equal(expected, ProcQuery.WorkspaceHashOf(dir));
    }

    [Fact]
    public void WorkspaceHashOf_EmptyString_IsStableHash()
    {
        var hash = ProcQuery.WorkspaceHashOf("");
        Assert.Equal(12, hash.Length);
        Assert.Equal(ProcQuery.WorkspaceHashOf(""), hash);
    }

    [Fact]
    public void FindProjectRootFast_PrefersOutermostGitAncestor()
    {
        var root = TestEnv.NewTempDir("pq-root-git");
        try
        {
            Directory.CreateDirectory(Path.Combine(root, ".git"));
            var sub = Path.Combine(root, "sub");
            Directory.CreateDirectory(Path.Combine(sub, ".git"));
            var leaf = Path.Combine(sub, "leaf");
            Directory.CreateDirectory(leaf);

            var found = ProcQuery.FindProjectRootFast(leaf);
            Assert.Equal(root, found);
        }
        finally { TestEnv.TryDeleteDir(root); }
    }

    [Fact]
    public void FindProjectRootFast_GitAsFile_IsNotARoot_MatchesGo()
    {
        var root = TestEnv.NewTempDir("pq-root-gitfile");
        try
        {
            File.WriteAllText(Path.Combine(root, ".git"), "gitdir: /elsewhere");
            var leaf = Path.Combine(root, "a", "b");
            Directory.CreateDirectory(leaf);
            var found = ProcQuery.FindProjectRootFast(leaf);
            Assert.NotEqual(root, found);
        }
        finally { TestEnv.TryDeleteDir(root); }
    }

    [Fact]
    public void FindProjectRootFast_GitFileInside_GitDirOutside_OutermostDirWins()
    {
        var outer = TestEnv.NewTempDir("pq-root-gitfile-outer");
        try
        {
            Directory.CreateDirectory(Path.Combine(outer, ".git"));
            var wt = Path.Combine(outer, "wt");
            Directory.CreateDirectory(wt);
            File.WriteAllText(Path.Combine(wt, ".git"), "gitdir: /elsewhere");
            var leaf = Path.Combine(wt, "src");
            Directory.CreateDirectory(leaf);
            Assert.Equal(outer, ProcQuery.FindProjectRootFast(leaf));
        }
        finally { TestEnv.TryDeleteDir(outer); }
    }

    [Fact]
    public void FindProjectRootFast_FallsBackToSigmashakeMarker_WhenNoGit()
    {
        var root = TestEnv.NewTempDir("pq-root-marker");
        try
        {
            Directory.CreateDirectory(Path.Combine(root, ".sigmashake"));
            var leaf = Path.Combine(root, "x", "y");
            Directory.CreateDirectory(leaf);
            Assert.Equal(root, ProcQuery.FindProjectRootFast(leaf));
        }
        finally { TestEnv.TryDeleteDir(root); }
    }

    [Fact]
    public void FindProjectRootFast_ClaudeMarkerAsFile_IsNotARoot_MatchesGo()
    {
        var root = TestEnv.NewTempDir("pq-root-claude");
        try
        {
            File.WriteAllText(Path.Combine(root, ".claude"), "marker");
            var leaf = Path.Combine(root, "deep");
            Directory.CreateDirectory(leaf);
            Assert.NotEqual(root, ProcQuery.FindProjectRootFast(leaf));
        }
        finally { TestEnv.TryDeleteDir(root); }
    }

    [Fact]
    public void FindProjectRootFast_LeafWithoutOwnMarker_NeverReturnsLeaf()
    {
        var root = TestEnv.NewTempDir("pq-root-none");
        try
        {
            var leaf = Path.Combine(root, "no", "markers", "here");
            Directory.CreateDirectory(leaf);
            var found = ProcQuery.FindProjectRootFast(leaf);
            Assert.NotEqual(leaf, found);
            if (found is not null) Assert.True(Directory.Exists(found));
        }
        finally { TestEnv.TryDeleteDir(root); }
    }

    [Fact]
    public void WorkspaceHash_UsesValidNsVerbatim()
    {
        lock (TestEnv.EnvGate)
        {
            using var env = new EnvScope("SSG_WORKSPACE_NS", "SSG_PROJECT_CWD");
            const string ns = "abcdef0123456789";
            env.Set("SSG_WORKSPACE_NS", ns);
            env.Set("SSG_PROJECT_CWD", null);
            Assert.Equal(ns, ProcQuery.WorkspaceHash());
        }
    }

    [Fact]
    public void WorkspaceHash_InvalidNs_FallsBackToProjectCwdHash()
    {
        lock (TestEnv.EnvGate)
        {
            var root = TestEnv.NewTempDir("pq-wh-cwd");
            try
            {
                Directory.CreateDirectory(Path.Combine(root, ".sigmashake"));
                using var env = new EnvScope("SSG_WORKSPACE_NS", "SSG_PROJECT_CWD");
                env.Set("SSG_WORKSPACE_NS", "NOT-A-HEX-NS!!");
                env.Set("SSG_PROJECT_CWD", root);
                Assert.Equal(ProcQuery.WorkspaceHashOf(root), ProcQuery.WorkspaceHash());
            }
            finally { TestEnv.TryDeleteDir(root); }
        }
    }

    [Fact]
    public void WorkspaceHash_TooShortNs_IsRejected()
    {
        lock (TestEnv.EnvGate)
        {
            var root = TestEnv.NewTempDir("pq-wh-short");
            try
            {
                Directory.CreateDirectory(Path.Combine(root, ".sigmashake"));
                using var env = new EnvScope("SSG_WORKSPACE_NS", "SSG_PROJECT_CWD");
                env.Set("SSG_WORKSPACE_NS", "abc123");
                env.Set("SSG_PROJECT_CWD", root);
                Assert.Equal(ProcQuery.WorkspaceHashOf(root), ProcQuery.WorkspaceHash());
            }
            finally { TestEnv.TryDeleteDir(root); }
        }
    }

    [Fact]
    public void WorkspaceHash_InvalidatesCache_OnNsChange()
    {
        lock (TestEnv.EnvGate)
        {
            using var env = new EnvScope("SSG_WORKSPACE_NS", "SSG_PROJECT_CWD");
            env.Set("SSG_PROJECT_CWD", null);

            const string ns1 = "1111111111111111";
            const string ns2 = "2222222222222222";
            env.Set("SSG_WORKSPACE_NS", ns1);
            var first = ProcQuery.WorkspaceHash();
            Assert.Equal(ns1, first);

            env.Set("SSG_WORKSPACE_NS", ns2);
            var second = ProcQuery.WorkspaceHash();
            Assert.Equal(ns2, second);
            Assert.NotEqual(first, second);
        }
    }

    [Fact]
    public void WorkspaceHash_EmptyNsAndCwd_FallBackToCurrentDirWalk()
    {
        lock (TestEnv.EnvGate)
        {
            using var env = new EnvScope("SSG_WORKSPACE_NS", "SSG_PROJECT_CWD");
            env.Set("SSG_WORKSPACE_NS", "");
            env.Set("SSG_PROJECT_CWD", "");
            var hash = ProcQuery.WorkspaceHash();
            Assert.Equal(12, hash.Length);
        }
    }

    [Fact]
    public void DaemonSocketPath_HonorsOverride()
    {
        lock (TestEnv.EnvGate)
        {
            using var env = new EnvScope("SSG_DAEMON_SOCKET");
            const string ov = @"C:\custom\evald.sock";
            env.Set("SSG_DAEMON_SOCKET", ov);
            Assert.Equal(ov, ProcQuery.DaemonSocketPath());
        }
    }

    [Fact]
    public void DaemonPidPath_HonorsOverride()
    {
        lock (TestEnv.EnvGate)
        {
            using var env = new EnvScope("SSG_DAEMON_PID");
            const string ov = @"C:\custom\evald.pid";
            env.Set("SSG_DAEMON_PID", ov);
            Assert.Equal(ov, ProcQuery.DaemonPidPath());
        }
    }

    [Fact]
    public void DaemonSocketPath_DerivesUnderHomeRunHash_WhenNoOverride()
    {
        lock (TestEnv.EnvGate)
        {
            var home = TestEnv.NewTempDir("pq-sockpath");
            try
            {
                using var env = new EnvScope(
                    "HOME", "USERPROFILE",
                    "SSG_DAEMON_SOCKET", "SSG_WORKSPACE_NS", "SSG_PROJECT_CWD");
                env.Set("HOME", home);
                env.Set("USERPROFILE", home);
                env.Set("SSG_DAEMON_SOCKET", null);
                env.Set("SSG_PROJECT_CWD", null);
                const string ns = "deadbeefcafe1234";
                env.Set("SSG_WORKSPACE_NS", ns);

                var expected = Path.Combine(home, ".sigmashake", "run", ns, "evald.sock");
                Assert.Equal(expected, ProcQuery.DaemonSocketPath());
            }
            finally { TestEnv.TryDeleteDir(home); }
        }
    }

    [Fact]
    public void DaemonPidPath_DerivesUnderHomeRunHash_WhenNoOverride()
    {
        lock (TestEnv.EnvGate)
        {
            var home = TestEnv.NewTempDir("pq-pidpath");
            try
            {
                using var env = new EnvScope(
                    "HOME", "USERPROFILE",
                    "SSG_DAEMON_PID", "SSG_WORKSPACE_NS", "SSG_PROJECT_CWD");
                env.Set("HOME", home);
                env.Set("USERPROFILE", home);
                env.Set("SSG_DAEMON_PID", null);
                env.Set("SSG_PROJECT_CWD", null);
                const string ns = "0123456789abcdef";
                env.Set("SSG_WORKSPACE_NS", ns);

                var expected = Path.Combine(home, ".sigmashake", "run", ns, "evald.pid");
                Assert.Equal(expected, ProcQuery.DaemonPidPath());
            }
            finally { TestEnv.TryDeleteDir(home); }
        }
    }

    [Fact]
    public void DaemonSocketPath_And_PidPath_ShareSameRunHashDir()
    {
        lock (TestEnv.EnvGate)
        {
            var home = TestEnv.NewTempDir("pq-pair");
            try
            {
                using var env = new EnvScope(
                    "HOME", "USERPROFILE",
                    "SSG_DAEMON_SOCKET", "SSG_DAEMON_PID",
                    "SSG_WORKSPACE_NS", "SSG_PROJECT_CWD");
                env.Set("HOME", home);
                env.Set("USERPROFILE", home);
                env.Set("SSG_DAEMON_SOCKET", null);
                env.Set("SSG_DAEMON_PID", null);
                env.Set("SSG_PROJECT_CWD", null);
                env.Set("SSG_WORKSPACE_NS", "abcabcabcabc12");

                var sockDir = Path.GetDirectoryName(ProcQuery.DaemonSocketPath());
                var pidDir = Path.GetDirectoryName(ProcQuery.DaemonPidPath());
                Assert.Equal(sockDir, pidDir);
                Assert.Equal("evald.sock", Path.GetFileName(ProcQuery.DaemonSocketPath()));
                Assert.Equal("evald.pid", Path.GetFileName(ProcQuery.DaemonPidPath()));
            }
            finally { TestEnv.TryDeleteDir(home); }
        }
    }

    [Fact]
    public void DaemonSocketLikelyExists_TrueWhenPidFilePresent_IgnoringSocket()
    {
        var dir = TestEnv.NewTempDir("pq-likely-true");
        try
        {
            var sock = Path.Combine(dir, "evald.sock");
            var pid = Path.Combine(dir, "evald.pid");
            File.WriteAllText(pid, SelfPid.ToString(CultureInfo.InvariantCulture));
            Assert.True(ProcQuery.DaemonSocketLikelyExists(sock, pid));
        }
        finally { TestEnv.TryDeleteDir(dir); }
    }

    [Fact]
    public void DaemonSocketLikelyExists_FalseWhenPidFileMissing_EvenIfSocketPresent()
    {
        var dir = TestEnv.NewTempDir("pq-likely-false");
        try
        {
            var sock = Path.Combine(dir, "evald.sock");
            File.WriteAllText(sock, "");
            var pid = Path.Combine(dir, "evald.pid");
            Assert.False(ProcQuery.DaemonSocketLikelyExists(sock, pid));
        }
        finally { TestEnv.TryDeleteDir(dir); }
    }
}
