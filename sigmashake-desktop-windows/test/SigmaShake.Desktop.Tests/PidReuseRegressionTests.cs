using System;
using System.Diagnostics;
using System.Globalization;
using System.IO;
using System.Threading;
using SigmaShake.Desktop.Daemon;
using SigmaShake.Desktop.Integration;
using Xunit;

namespace SigmaShake.Desktop.Tests;

[Collection("DaemonPorts")]
public sealed class PidReuseRegressionTests
{
    private static int SelfPid => Environment.ProcessId;
    private static string SelfPidStr => SelfPid.ToString(CultureInfo.InvariantCulture);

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
    public void Regression_RecycledPid_AncientPidfileMtime_IsFlaggedReused()
    {
        var dir = TestEnv.NewTempDir("reuse-ancient");
        try
        {
            var pidPath = Path.Combine(dir, "servd.pid");
            File.WriteAllText(pidPath, SelfPidStr);
            File.SetLastWriteTimeUtc(pidPath, new DateTime(2000, 1, 1, 0, 0, 0, DateTimeKind.Utc));

            Assert.True(ProcQuery.PidFileHolderReused(pidPath, SelfPid));
        }
        finally { TestEnv.TryDeleteDir(dir); }
    }

    [Fact]
    public void Regression_LiveOwner_FreshPidfileMtime_IsNotReused()
    {
        var dir = TestEnv.NewTempDir("reuse-fresh");
        try
        {
            var pidPath = Path.Combine(dir, "servd.pid");
            File.WriteAllText(pidPath, SelfPidStr);
            File.SetLastWriteTimeUtc(pidPath, DateTime.UtcNow);

            Assert.False(ProcQuery.PidFileHolderReused(pidPath, SelfPid));
        }
        finally { TestEnv.TryDeleteDir(dir); }
    }

    [Fact]
    public void Regression_MissingPidfile_CannotProveReuse_ReturnsFalse()
    {
        var dir = TestEnv.NewTempDir("reuse-nopidfile");
        try
        {
            var pidPath = Path.Combine(dir, "servd.pid");
            Assert.False(ProcQuery.PidFileHolderReused(pidPath, SelfPid));
        }
        finally { TestEnv.TryDeleteDir(dir); }
    }

    [Fact]
    public void Regression_DeadPid_ReadsAsDead_NotAlive()
    {
        int dead = DeadChildPid();
        Assert.Equal(ProcQuery.Liveness.Dead, ProcQuery.ProcessSignalable(dead));
    }

    [Fact]
    public void Regression_CurrentPid_ReadsAsAlive()
    {
        Assert.Equal(ProcQuery.Liveness.Alive, ProcQuery.ProcessSignalable(SelfPid));
    }

    [Fact]
    public void Regression_SingleInstance_StaleLockWithDeadPid_IsReclaimed_NotBlocked()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("reuse-si-deadlock");
            var lockPath = home.Path("desktop.lock");
            File.WriteAllText(lockPath, DeadChildPid().ToString(CultureInfo.InvariantCulture));
            try
            {
                Assert.True(SingleInstance.Acquire());
                Assert.Equal(SelfPidStr, File.ReadAllText(lockPath).Trim());
            }
            finally
            {
                SingleInstance.Release();
            }
        }
    }

    [Theory]
    [InlineData(@"C:\Users\u\AppData\Local\Programs\claude\claude.exe")]
    [InlineData("ssg serve --port 5599 --host 127.0.0.1")]
    [InlineData("sigmashake-electrobun")]
    [InlineData(@"C:\Windows\System32\svchost.exe -k netsvcs")]
    public void Regression_IdentityGuard_RejectsRecycledNonDesktopCmdline(string cmdline)
    {
        Assert.False(SingleInstance.IsSigmaShakeDesktopCmdline(cmdline));
    }

    [Theory]
    [InlineData(@"C:\Program Files\SigmaShakeDesktop\SigmaShakeDesktop.exe")]
    [InlineData("com.sigmashake.desktop")]
    public void Regression_IdentityGuard_AcceptsGenuineDesktopCmdline(string cmdline)
    {
        Assert.True(SingleInstance.IsSigmaShakeDesktopCmdline(cmdline));
    }
}
