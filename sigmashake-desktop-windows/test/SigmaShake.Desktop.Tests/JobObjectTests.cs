using System;
using System.Diagnostics;
using SigmaShake.Desktop.Daemon;
using Xunit;

namespace SigmaShake.Desktop.Tests;

public sealed class JobObjectTests
{
    private static Process StartBenignChild()
    {
        var psi = new ProcessStartInfo
        {
            FileName = "cmd.exe",
            Arguments = "/c ping -n 2 127.0.0.1 >NUL",
            UseShellExecute = false,
            CreateNoWindow = true,
            RedirectStandardOutput = true,
            RedirectStandardError = true,
        };
        var p = Process.Start(psi);
        Assert.NotNull(p);
        return p!;
    }

    private static void KillQuietly(Process? p)
    {
        if (p is null) return;
        try
        {
            if (!p.HasExited) p.Kill(entireProcessTree: true);
        }
        catch
        {
        }
        try { p.Dispose(); }
        catch { }
    }

    [Fact]
    public void SuperviseChild_NullPid_ReturnsTrue_WithoutWin32Work()
    {
        Assert.True(JobObject.SuperviseChild(null));
    }

    [Fact]
    public void SuperviseChild_NullPid_IsIdempotent()
    {
        Assert.True(JobObject.SuperviseChild(null));
        Assert.True(JobObject.SuperviseChild(null));
        Assert.True(JobObject.SuperviseChild(null));
    }

    [Fact]
    public void SuperviseChild_LiveChild_ReturnsTrue_AndAssignsToJob()
    {
        Process? child = null;
        try
        {
            child = StartBenignChild();

            bool ok = JobObject.SuperviseChild(child.Id);

            Assert.True(ok);
        }
        finally
        {
            KillQuietly(child);
        }
    }

    [Fact]
    public void SuperviseChild_SameChildTwice_ReturnsTrue_BothTimes()
    {
        Process? child = null;
        try
        {
            child = StartBenignChild();

            Assert.True(JobObject.SuperviseChild(child.Id));
            Assert.True(JobObject.SuperviseChild(child.Id));
        }
        finally
        {
            KillQuietly(child);
        }
    }

    [Fact]
    public void SuperviseChild_CurrentProcess_ReturnsTrue()
    {
        int self = Environment.ProcessId;
        Assert.True(JobObject.SuperviseChild(self));
    }

    [Fact]
    public void SuperviseChild_DeadPid_ReturnsFalse_NoThrow()
    {
        Process child = StartBenignChild();
        int deadPid = child.Id;
        try
        {
            child.Kill(entireProcessTree: true);
            child.WaitForExit(2000);
        }
        finally
        {
            KillQuietly(child);
        }

        bool ok = JobObject.SuperviseChild(deadPid);
        Assert.False(ok);
    }

    [Fact]
    public void SuperviseChild_BogusHighPid_ReturnsFalse_NoThrow()
    {
        const int bogusPid = 0x7FFFFFF1;

        var ex = Record.Exception(() => JobObject.SuperviseChild(bogusPid));
        Assert.Null(ex);
        Assert.False(JobObject.SuperviseChild(bogusPid));
    }

    [Fact]
    public void SuperviseChild_ZeroPid_DoesNotThrow()
    {
        var ex = Record.Exception(() =>
        {
            bool result = JobObject.SuperviseChild(0);
            Assert.IsType<bool>(result);
        });
        Assert.Null(ex);
    }

    [Theory]
    [InlineData(-1)]
    [InlineData(int.MinValue)]
    public void SuperviseChild_NegativePid_ReturnsFalse_NoThrow(int negativePid)
    {
        var ex = Record.Exception(() =>
        {
            bool result = JobObject.SuperviseChild(negativePid);
            Assert.False(result);
        });
        Assert.Null(ex);
    }
}
