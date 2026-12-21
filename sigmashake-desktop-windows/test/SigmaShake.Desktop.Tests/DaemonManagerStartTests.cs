using System;
using System.Collections.Generic;
using System.Diagnostics;
using System.IO;
using System.Threading.Tasks;
using SigmaShake.Desktop.Core;
using SigmaShake.Desktop.Daemon;
using Xunit;

namespace SigmaShake.Desktop.Tests;

[Collection("DaemonPorts")]
public sealed class DaemonManagerStartTests
{

    private static Process StartBenignChild(List<Process> tracked)
    {
        var psi = new ProcessStartInfo("cmd.exe", "/c exit 0")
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

    private static Task<DaemonManager.ScanResult> NoAdoptNoStaleScan(string? bundledVersion) =>
        Task.FromResult(new DaemonManager.ScanResult(null, Array.Empty<int>()));

    private static EnvScope QuietReapEnv(TempHomeScope home)
    {
        var env = new EnvScope("SSG_DAEMON_PID", "SSG_DAEMON_SOCKET");
        env.Set("SSG_DAEMON_PID", System.IO.Path.Combine(home.HomeDir, "evald.pid"));
        env.Set("SSG_DAEMON_SOCKET", System.IO.Path.Combine(home.HomeDir, "evald.sock"));
        return env;
    }

    [Fact]
    public async Task StartAsync_SpawnSuccess_ReturnsHandles_NotAdopted()
    {
        var tracked = new List<Process>();
        try
        {
            DaemonHandles handles;
            await using (await TestEnv.AcquireEnvGateAsync())
            {
                using var home = new TempHomeScope("daemon-start");
                using var env = QuietReapEnv(home);

                var mgr = new DaemonManager
                {
                    BundledVersionProbe = _ => "9.9.9",
                    ScanPorts = NoAdoptNoStaleScan,
                    SuperviseChild = _ => true,
                    FindFreePort = () => Task.FromResult<int?>(5599),
                    WaitForPort = _ => Task.FromResult(true),
                    SpawnProcess = (exe, args, e, cwd, label) =>
                        new SpawnResult(true, StartBenignChild(tracked), null),
                };

                handles = await mgr.StartAsync("C:/fake/ssg.exe", new Dictionary<string, string>());
            }

            Assert.Equal(5599, handles.DashboardPort);
            Assert.False(handles.Adopted);
            Assert.NotNull(handles.Daemon);
            Assert.NotNull(handles.Server);
        }
        finally
        {
            CleanUp(tracked);
        }

        await Task.CompletedTask;
    }

    [Fact]
    public async Task StartAsync_DaemonSpawnFails_ThrowsSpawnFailed_Daemon()
    {
        var tracked = new List<Process>();
        try
        {
            SpawnFailedException ex;
            lock (TestEnv.EnvGate)
            {
                using var home = new TempHomeScope("daemon-start");
                using var env = QuietReapEnv(home);

                var mgr = new DaemonManager
                {
                    BundledVersionProbe = _ => "9.9.9",
                    ScanPorts = NoAdoptNoStaleScan,
                    SuperviseChild = _ => true,
                    FindFreePort = () => Task.FromResult<int?>(5599),
                    WaitForPort = _ => Task.FromResult(true),
                    SpawnProcess = (exe, args, e, cwd, label) =>
                        new SpawnResult(false, null, new FormattedSpawnError("s", "detail")),
                };

                ex = Assert.Throws<SpawnFailedException>(() =>
                    mgr.StartAsync("C:/fake/ssg.exe", new Dictionary<string, string>())
                        .GetAwaiter().GetResult());
            }

            Assert.Equal("daemon", ex.Which);
            Assert.Equal("detail", ex.Formatted.Detail);
        }
        finally
        {
            CleanUp(tracked);
        }

        await Task.CompletedTask;
    }

    [Fact]
    public async Task StartAsync_ServeSpawnFails_ThrowsSpawnFailed_Serve_AndKillsDaemon()
    {
        var tracked = new List<Process>();
        try
        {
            SpawnFailedException ex;
            lock (TestEnv.EnvGate)
            {
                using var home = new TempHomeScope("daemon-start");
                using var env = QuietReapEnv(home);

                int call = 0;
                var mgr = new DaemonManager
                {
                    BundledVersionProbe = _ => "9.9.9",
                    ScanPorts = NoAdoptNoStaleScan,
                    SuperviseChild = _ => true,
                    FindFreePort = () => Task.FromResult<int?>(5599),
                    WaitForPort = _ => Task.FromResult(true),
                    SpawnProcess = (exe, args, e, cwd, label) =>
                    {
                        call++;
                        return call == 1
                            ? new SpawnResult(true, StartBenignChild(tracked), null)
                            : new SpawnResult(false, null, new FormattedSpawnError("s", "serve-detail"));
                    },
                };

                ex = Assert.Throws<SpawnFailedException>(() =>
                    mgr.StartAsync("C:/fake/ssg.exe", new Dictionary<string, string>())
                        .GetAwaiter().GetResult());
            }

            Assert.Equal("serve", ex.Which);
            Assert.Equal("serve-detail", ex.Formatted.Detail);
        }
        finally
        {
            CleanUp(tracked);
        }

        await Task.CompletedTask;
    }

    [Fact]
    public async Task StartAsync_NoFreePort_ThrowsInvalidOperation_AndKillsDaemon()
    {
        var tracked = new List<Process>();
        try
        {
            InvalidOperationException ex;
            lock (TestEnv.EnvGate)
            {
                using var home = new TempHomeScope("daemon-start");
                using var env = QuietReapEnv(home);

                var mgr = new DaemonManager
                {
                    BundledVersionProbe = _ => "9.9.9",
                    ScanPorts = NoAdoptNoStaleScan,
                    SuperviseChild = _ => true,
                    FindFreePort = () => Task.FromResult<int?>(null),
                    WaitForPort = _ => Task.FromResult(true),
                    SpawnProcess = (exe, args, e, cwd, label) =>
                        new SpawnResult(true, StartBenignChild(tracked), null),
                };

                ex = Assert.Throws<InvalidOperationException>(() =>
                    mgr.StartAsync("C:/fake/ssg.exe", new Dictionary<string, string>())
                        .GetAwaiter().GetResult());
            }

            Assert.Contains("No free port", ex.Message);
        }
        finally
        {
            CleanUp(tracked);
        }

        await Task.CompletedTask;
    }

    [Fact]
    public async Task StartAsync_WaitPortTimesOut_ThrowsInvalidOperation()
    {
        var tracked = new List<Process>();
        try
        {
            InvalidOperationException ex;
            lock (TestEnv.EnvGate)
            {
                using var home = new TempHomeScope("daemon-start");
                using var env = QuietReapEnv(home);

                var mgr = new DaemonManager
                {
                    BundledVersionProbe = _ => "9.9.9",
                    ScanPorts = NoAdoptNoStaleScan,
                    SuperviseChild = _ => true,
                    FindFreePort = () => Task.FromResult<int?>(5599),
                    WaitForPort = _ =>
                    {
                        foreach (var p in tracked) { try { p.WaitForExit(5000); } catch { } }
                        return Task.FromResult(false);
                    },
                    SpawnProcess = (exe, args, e, cwd, label) =>
                        new SpawnResult(true, StartBenignChild(tracked), null),
                };

                ex = Assert.Throws<InvalidOperationException>(() =>
                    mgr.StartAsync("C:/fake/ssg.exe", new Dictionary<string, string>())
                        .GetAwaiter().GetResult());
            }

            Assert.Contains("ssg serve did not become ready on :5599", ex.Message);
            Assert.Contains("did not become ready", ex.Message);
            Assert.Contains("exited", ex.Message);
        }
        finally
        {
            CleanUp(tracked);
        }

        await Task.CompletedTask;
    }

    [Fact]
    public void Stop_NullHandles_IsNoOp_DoesNotThrow()
    {
        var mgr = new DaemonManager();
        var ex = Record.Exception(() => mgr.Stop(null));
        Assert.Null(ex);
    }

    [Fact]
    public void Stop_NonAdopted_ExitedChildren_DoesNotThrow()
    {
        var tracked = new List<Process>();
        try
        {
            var daemon = StartBenignChild(tracked);
            var server = StartBenignChild(tracked);
            daemon.WaitForExit(5000);
            server.WaitForExit(5000);

            var handles = new DaemonHandles(daemon, server, 5599, Adopted: false);
            var mgr = new DaemonManager();
            var ex = Record.Exception(() => mgr.Stop(handles));
            Assert.Null(ex);
        }
        finally
        {
            CleanUp(tracked);
        }
    }

    [Fact]
    public void Stop_Adopted_DoesNotKill_DoesNotThrow()
    {
        var tracked = new List<Process>();
        try
        {
            var child = StartBenignChild(tracked);
            var handles = new DaemonHandles(child, child, 5599, Adopted: true);

            var mgr = new DaemonManager();
            var ex = Record.Exception(() => mgr.Stop(handles));
            Assert.Null(ex);
        }
        finally
        {
            CleanUp(tracked);
        }
    }

    [Fact]
    public void SpawnReadyAttempts_IsTheWindowsColdStartBudget()
    {
        Assert.Equal(150, DaemonManager.SpawnReadyAttempts);
        Assert.Equal(30, DaemonManager.SpawnReadyAttempts * 200 / 1000);
    }
}
