using System;
using System.Collections.Generic;
using System.Diagnostics;
using System.IO;
using System.Threading.Tasks;
using SigmaShake.Desktop.Core;
using Xunit;

namespace SigmaShake.Desktop.Tests;

public sealed class ProcessRunnerTests
{

    [Fact]
    public void Spawn_BenignExit0_ReturnsOkWithChild()
    {
        SpawnResult result = ProcessRunner.Spawn(
            RealCmdExePath(),
            new[] { "/c", "exit", "0" },
            env: null,
            cwd: null,
            label: "t");

        try
        {
            Assert.True(result.Ok);
            Assert.NotNull(result.Child);
            Assert.Null(result.Error);

            Assert.True(result.Child!.WaitForExit(5000), "child did not exit in time");
            Assert.Equal(0, result.Child.ExitCode);
        }
        finally
        {
            DisposeChild(result.Child);
        }
    }

    [Fact]
    public void Spawn_WithEnvOverlay_ReturnsOk()
    {
        var env = new Dictionary<string, string>(StringComparer.Ordinal)
        {
            ["SSD_TEST_FLAG"] = "1",
            ["SystemRoot"] = Environment.GetEnvironmentVariable("SystemRoot") ?? @"C:\Windows",
            ["PATH"] = Environment.GetEnvironmentVariable("PATH") ?? string.Empty,
        };

        SpawnResult result = ProcessRunner.Spawn(
            RealCmdExePath(),
            new[] { "/c", "exit", "0" },
            env,
            cwd: null,
            label: "t-env");

        try
        {
            Assert.True(result.Ok);
            Assert.NotNull(result.Child);
            Assert.True(result.Child!.WaitForExit(5000), "child did not exit in time");
        }
        finally
        {
            DisposeChild(result.Child);
        }
    }

    [Fact]
    public void Spawn_WithEmptyEnvOverlay_ReturnsOk()
    {
        var env = new Dictionary<string, string>(StringComparer.Ordinal);

        SpawnResult result = ProcessRunner.Spawn(
            RealCmdExePath(),
            new[] { "/c", "exit", "0" },
            env,
            cwd: null,
            label: "t-env-empty");

        try
        {
            Assert.True(result.Ok);
            Assert.NotNull(result.Child);
            Assert.True(result.Child!.WaitForExit(5000), "child did not exit in time");
        }
        finally
        {
            DisposeChild(result.Child);
        }
    }

    [Fact]
    public void Spawn_WithCwd_ReturnsOk()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("pr-cwd");
            string cwd = home.HomeDir;
            Assert.True(Directory.Exists(cwd));

            SpawnResult result = ProcessRunner.Spawn(
                RealCmdExePath(),
                new[] { "/c", "exit", "0" },
                env: null,
                cwd: cwd,
                label: "t-cwd");

            try
            {
                Assert.True(result.Ok);
                Assert.NotNull(result.Child);
                Assert.True(result.Child!.WaitForExit(5000), "child did not exit in time");
            }
            finally
            {
                DisposeChild(result.Child);
            }
        }
    }

    [Fact]
    public void Spawn_NoArgs_StillLaunches()
    {
        SpawnResult result = ProcessRunner.Spawn(
            RealCmdExePath(),
            Array.Empty<string>(),
            env: null,
            cwd: null,
            label: "t-noargs");

        try
        {
            Assert.True(result.Ok);
            Assert.NotNull(result.Child);

            KillTree(result.Child!);
        }
        finally
        {
            DisposeChild(result.Child);
        }
    }

    [Fact]
    public void Spawn_BogusExe_ReturnsNotOkWithError()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("pr-bogus");
            string bogus = Path.Combine(home.HomeDir, "does-not-exist-sigmashake.exe");
            Assert.False(File.Exists(bogus));

            SpawnResult result = ProcessRunner.Spawn(
                bogus,
                new[] { "/c", "exit", "0" },
                env: null,
                cwd: null,
                label: "t-bogus");

            try
            {
                Assert.False(result.Ok);
                Assert.Null(result.Child);
                Assert.NotNull(result.Error);

                Assert.False(string.IsNullOrWhiteSpace(result.Error!.Summary));
                Assert.Contains("t-bogus", result.Error.Summary);
                Assert.False(string.IsNullOrWhiteSpace(result.Error.Detail));
            }
            finally
            {
                DisposeChild(result.Child);
            }
        }
    }

    [Fact]
    public async Task CaptureAsync_Echo_CapturesStdout()
    {
        CaptureResult result = await ProcessRunner.CaptureAsync(
            RealCmdExePath(),
            new[] { "/c", "echo", "hello" },
            cwd: null,
            label: "t",
            timeoutMs: 5000);

        Assert.True(result.Ok);
        Assert.Equal(0, result.Code);
        Assert.Contains("hello", result.Out);
        Assert.Null(result.SpawnError);
    }

    [Fact]
    public async Task CaptureAsync_NonZeroExit_ReportsCode()
    {
        CaptureResult result = await ProcessRunner.CaptureAsync(
            RealCmdExePath(),
            new[] { "/c", "exit", "3" },
            cwd: null,
            label: "t-exit3",
            timeoutMs: 5000);

        Assert.True(result.Ok);
        Assert.Equal(3, result.Code);
        Assert.Null(result.SpawnError);
    }

    [Fact]
    public async Task CaptureAsync_NoTimeout_AwaitsToExit()
    {
        CaptureResult result = await ProcessRunner.CaptureAsync(
            RealCmdExePath(),
            new[] { "/c", "echo", "untimed" },
            cwd: null,
            label: "t-untimed");

        Assert.True(result.Ok);
        Assert.Equal(0, result.Code);
        Assert.Contains("untimed", result.Out);
        Assert.Null(result.SpawnError);
    }

    [Fact]
    public async Task CaptureAsync_WithCwd_RunsInDirectory()
    {
        await using (await TestEnv.AcquireEnvGateAsync())
        {
            using var home = new TempHomeScope("pr-cap-cwd");
            string cwd = home.HomeDir;

            CaptureResult result = await ProcessRunner.CaptureAsync(
                RealCmdExePath(),
                new[] { "/c", "cd" },
                cwd: cwd,
                label: "t-cap-cwd",
                timeoutMs: 5000);

            Assert.True(result.Ok);
            Assert.Equal(0, result.Code);
            Assert.Contains(
                Path.GetFileName(cwd.TrimEnd(Path.DirectorySeparatorChar)),
                result.Out,
                StringComparison.OrdinalIgnoreCase);
        }
    }

    [Fact]
    public async Task CaptureAsync_Timeout_KillsAndReportsTimedOut()
    {
        Task<CaptureResult> capture = ProcessRunner.CaptureAsync(
            RealCmdExePath(),
            new[] { "/c", "for /L %i in (0,0,1) do @rem" },
            cwd: null,
            label: "t-timeout",
            timeoutMs: 500);
        // test-std-allow: FT-2 watchdog deadline only. The case returns as soon as the kill works. Process start and kill can take seconds on a loaded host.
        Task finished = await Task.WhenAny(capture, Task.Delay(TimeSpan.FromSeconds(60)));
        Assert.True(ReferenceEquals(finished, capture),
            "capture did not return — the kill did not preempt the infinite loop");
        CaptureResult result = await capture;

        Assert.False(result.Ok);
        Assert.Null(result.Code);
        Assert.NotNull(result.SpawnError);
        Assert.Contains("timed out", result.SpawnError!);
        Assert.Contains("t-timeout", result.SpawnError);
    }

    [Fact]
    public async Task CaptureAsync_BogusExe_ReturnsSpawnError()
    {
        await using (await TestEnv.AcquireEnvGateAsync())
        {
            using var home = new TempHomeScope("pr-cap-bogus");
            string bogus = Path.Combine(home.HomeDir, "no-such-capture.exe");
            Assert.False(File.Exists(bogus));

            CaptureResult result = await ProcessRunner.CaptureAsync(
                bogus,
                new[] { "/c", "exit", "0" },
                cwd: null,
                label: "t-cap-bogus",
                timeoutMs: 5000);

            Assert.False(result.Ok);
            Assert.Null(result.Code);
            Assert.NotNull(result.SpawnError);
            Assert.False(string.IsNullOrWhiteSpace(result.SpawnError!));
            Assert.Contains("t-cap-bogus", result.SpawnError);
            Assert.Equal(string.Empty, result.Out);
        }
    }

    private static string RealCmdExePath()
    {
        string? comspec = Environment.GetEnvironmentVariable("ComSpec");
        if (!string.IsNullOrEmpty(comspec) && File.Exists(comspec))
        {
            return comspec;
        }

        string sys = Environment.GetFolderPath(Environment.SpecialFolder.System);
        string candidate = Path.Combine(sys, "cmd.exe");
        return File.Exists(candidate) ? candidate : "cmd.exe";
    }

    private static void KillTree(Process child)
    {
        try
        {
            if (!child.HasExited)
            {
                child.Kill(entireProcessTree: true);
                child.WaitForExit(5000);
            }
        }
        catch
        {
        }
    }

    private static void DisposeChild(Process? child)
    {
        if (child is null)
        {
            return;
        }
        try
        {
            child.Dispose();
        }
        catch
        {
        }
    }
}
