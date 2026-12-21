using System;
using System.Collections.Generic;
using System.Diagnostics;
using System.IO;
using System.Linq;
using System.Net;
using System.Net.Sockets;
using System.Text;
using System.Threading.Tasks;
using SigmaShake.Desktop.Core;
using SigmaShake.Desktop.Daemon;
using Xunit;

namespace SigmaShake.Desktop.Tests;

[Collection("DaemonPorts")]
public sealed class DaemonManagerAdoptTests
{

    private static int GetEphemeralLoopbackPort()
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

    private static (HttpListener listener, int port) StartCohortListenerOnEphemeralPort(string healthJson)
    {
        Exception? last = null;
        for (var attempt = 0; attempt < 5; attempt++)
        {
            var candidate = GetEphemeralLoopbackPort();
            var listener = new HttpListener();
            listener.Prefixes.Add($"http://127.0.0.1:{candidate}/");
            try
            {
                listener.Start();
                ServeCohortLoop(listener, healthJson);
                return (listener, candidate);
            }
            catch (Exception e)
            {
                last = e;
                try { listener.Close(); } catch { }
            }
        }
        throw new InvalidOperationException(
            "could not bind an ephemeral loopback HttpListener after 5 attempts", last);
    }

    private static void ServeCohortLoop(HttpListener listener, string healthJson)
    {
        _ = Task.Run(async () =>
        {
            while (listener.IsListening)
            {
                HttpListenerContext ctx;
                try
                {
                    ctx = await listener.GetContextAsync().ConfigureAwait(false);
                }
                catch
                {
                    return;
                }

                try
                {
                    var path = ctx.Request.Url?.AbsolutePath ?? "";
                    if (path.Equals("/api/health", StringComparison.OrdinalIgnoreCase))
                    {
                        var bytes = Encoding.UTF8.GetBytes(healthJson);
                        ctx.Response.StatusCode = 200;
                        ctx.Response.ContentType = "application/json";
                        ctx.Response.ContentLength64 = bytes.Length;
                        await ctx.Response.OutputStream.WriteAsync(bytes).ConfigureAwait(false);
                    }
                    else if (path.Equals("/healthz", StringComparison.OrdinalIgnoreCase))
                    {
                        ctx.Response.StatusCode = 200;
                        ctx.Response.ContentLength64 = 0;
                    }
                    else
                    {
                        ctx.Response.StatusCode = 404;
                        ctx.Response.ContentLength64 = 0;
                    }
                    ctx.Response.OutputStream.Close();
                    ctx.Response.Close();
                }
                catch
                {
                }
            }
        });
    }

    private static void StopListener(HttpListener? listener)
    {
        if (listener is null) return;
        try { listener.Stop(); } catch { }
        try { listener.Close(); } catch { }
    }

    private static Process StartBenignExitedChild(List<Process> tracked)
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

    private static EnvScope QuietReapEnv(TempHomeScope home)
    {
        var env = new EnvScope("SSG_DAEMON_PID", "SSG_DAEMON_SOCKET");
        env.Set("SSG_DAEMON_PID", Path.Combine(home.HomeDir, "evald.pid"));
        env.Set("SSG_DAEMON_SOCKET", Path.Combine(home.HomeDir, "evald.sock"));
        return env;
    }

    private static async Task<DaemonManager.ScanResult> ScanAnsweredAsync(
        string? bundledVersion, int[] ports, long bundledCommitUnix = 0, bool allowDowngrade = false)
    {
        var clock = Stopwatch.StartNew();
        while (true)
        {
            var r = await DaemonManager.ScanPortsAsync(bundledVersion, ports, bundledCommitUnix, allowDowngrade);
            if (r.AdoptPort is not null || r.StaleServePids.Any()) return r;
            if (clock.Elapsed > TimeSpan.FromSeconds(30)) return r;
            await Task.Delay(50);
        }
    }

    [Fact]
    public async Task StartAsync_SameVersionServe_Adopts_NoSpawn()
    {
        var tracked = new List<Process>();
        var (listener, port) = StartCohortListenerOnEphemeralPort("{\"version\":\"9.9.9\",\"pid\":4242}");
        try
        {
            DaemonHandles handles;
            await using (await TestEnv.AcquireEnvGateAsync())
            {
                using var home = new TempHomeScope("daemon-adopt");
                using var env = QuietReapEnv(home);

                var mgr = new DaemonManager
                {
                    BundledVersionProbe = _ => "9.9.9",
                    ScanPorts = bundledVersion => ScanAnsweredAsync(bundledVersion, new[] { port }),
                    SpawnProcess = (exe, args, e, cwd, label) =>
                        new SpawnResult(true, StartBenignExitedChild(tracked), null),
                };

                handles = await mgr.StartAsync("C:/fake/ssg.exe", new Dictionary<string, string>());
            }

            Assert.True(handles.Adopted);
            Assert.Equal(port, handles.DashboardPort);
            Assert.Null(handles.Daemon);
            Assert.Null(handles.Server);
            Assert.Empty(tracked);
        }
        finally
        {
            StopListener(listener);
            CleanUp(tracked);
        }

        await Task.CompletedTask;
    }

    [Fact]
    public async Task StartAsync_VersionMismatchServe_ReapsStaleCohort_ThenSpawns_NotAdopted()
    {
        var tracked = new List<Process>();
        var (listener, port) = StartCohortListenerOnEphemeralPort("{\"version\":\"0.0.1\",\"pid\":2147483646}");

        int freePort = GetEphemeralLoopbackPort();

        try
        {
            DaemonHandles handles;
            await using (await TestEnv.AcquireEnvGateAsync())
            {
                using var home = new TempHomeScope("daemon-adopt");
                using var env = QuietReapEnv(home);

                var mgr = new DaemonManager
                {
                    BundledVersionProbe = _ => "9.9.9",
                    ScanPorts = bundledVersion => ScanAnsweredAsync(bundledVersion, new[] { port }),
                    SpawnProcess = (exe, args, e, cwd, label) =>
                        new SpawnResult(true, StartBenignExitedChild(tracked), null),
                    SuperviseChild = _ => true,
                    FindFreePort = () => Task.FromResult<int?>(freePort),
                    WaitForPort = _ => Task.FromResult(true),
                };

                handles = await mgr.StartAsync("C:/fake/ssg.exe", new Dictionary<string, string>());
            }

            Assert.False(handles.Adopted);
            Assert.Equal(freePort, handles.DashboardPort);
            Assert.NotNull(handles.Daemon);
            Assert.NotNull(handles.Server);
        }
        finally
        {
            StopListener(listener);
            CleanUp(tracked);
        }

        await Task.CompletedTask;
    }

    private const long LiveUnix = 1_781_000_000;
    private const long OlderUnix = 1_780_990_000;
    private const long NewerUnix = 1_781_010_000;
    private static readonly string LiveJson =
        "{\"version\":\"1.1.9-dev.f4a18e5493\",\"pid\":2147483646,\"commitUnix\":" + LiveUnix + "}";

    [Fact]
    public async Task ScanPortsAsync_LiveNewerThanLaunched_AdoptsAndFlagsRefusal_NoStale()
    {
        var (listener, port) = StartCohortListenerOnEphemeralPort(LiveJson);
        try
        {
            var scan = await ScanAnsweredAsync("0.0.0-dev+884974595ea2", new[] { port }, OlderUnix, false);
            Assert.Equal(port, scan.AdoptPort);
            Assert.True(scan.DowngradeRefused);
            Assert.Empty(scan.StaleServePids);
        }
        finally { StopListener(listener); }
    }

    [Fact]
    public async Task ScanPortsAsync_LiveKnown_LaunchedUnknown_AdoptsAndFlagsRefusal()
    {
        var (listener, port) = StartCohortListenerOnEphemeralPort(LiveJson);
        try
        {
            var scan = await ScanAnsweredAsync("0.0.0-dev+884974595ea2", new[] { port }, 0, false);
            Assert.Equal(port, scan.AdoptPort);
            Assert.True(scan.DowngradeRefused);
        }
        finally { StopListener(listener); }
    }

    [Fact]
    public async Task ScanPortsAsync_LaunchedNewerThanLive_StaysStale()
    {
        var (listener, port) = StartCohortListenerOnEphemeralPort(LiveJson);
        try
        {
            var scan = await ScanAnsweredAsync("1.2.0", new[] { port }, NewerUnix, false);
            Assert.Null(scan.AdoptPort);
            Assert.False(scan.DowngradeRefused);
            Assert.Equal(2147483646, Assert.Single(scan.StaleServePids));
        }
        finally { StopListener(listener); }
    }

    [Fact]
    public async Task ScanPortsAsync_LiveWithoutCommitUnix_StaysStale()
    {
        var (listener, port) = StartCohortListenerOnEphemeralPort("{\"version\":\"0.0.1\",\"pid\":2147483646}");
        try
        {
            var scan = await ScanAnsweredAsync("9.9.9", new[] { port }, OlderUnix, false);
            Assert.Null(scan.AdoptPort);
            Assert.Equal(2147483646, Assert.Single(scan.StaleServePids));
        }
        finally { StopListener(listener); }
    }

    [Fact]
    public async Task ScanPortsAsync_AllowDowngrade_StaysStale()
    {
        var (listener, port) = StartCohortListenerOnEphemeralPort(LiveJson);
        try
        {
            var scan = await ScanAnsweredAsync("0.0.0-dev+884974595ea2", new[] { port }, OlderUnix, true);
            Assert.Null(scan.AdoptPort);
            Assert.False(scan.DowngradeRefused);
            Assert.Equal(2147483646, Assert.Single(scan.StaleServePids));
        }
        finally { StopListener(listener); }
    }

    [Theory]
    [InlineData(false)]
    [InlineData(true)]
    public async Task StartAsync_LiveNewerThanLaunched_AdoptsNewerServe_NoReap_NoSpawn(bool forceRespawn)
    {
        var tracked = new List<Process>();
        var (listener, port) = StartCohortListenerOnEphemeralPort(LiveJson);
        try
        {
            DaemonHandles handles;
            int spawnCalls = 0;
            await using (await TestEnv.AcquireEnvGateAsync())
            {
                using var home = new TempHomeScope("daemon-adopt-downgrade");
                using var env = QuietReapEnv(home);

                var mgr = new DaemonManager
                {
                    BundledVersionProbe = _ => "0.0.0-dev+884974595ea2",
                    ReconcileBuildInfoReader = _ => new SsgBuildInfo(null, null, OlderUnix),
                    ReconcileAllowDowngrade = () => false,
                    ScanPorts = v => ScanAnsweredAsync(v, new[] { port }, OlderUnix, false),
                    SpawnProcess = (exe, args, e, cwd, label) =>
                    {
                        spawnCalls++;
                        return new SpawnResult(true, StartBenignExitedChild(tracked), null);
                    },
                };

                handles = await mgr.StartAsync("C:/fake/ssg.exe", new Dictionary<string, string>(), forceRespawn);
            }

            Assert.True(handles.Adopted);
            Assert.Equal(port, handles.DashboardPort);
            Assert.Equal(0, spawnCalls);
            Assert.Empty(tracked);
        }
        finally
        {
            StopListener(listener);
            CleanUp(tracked);
        }

        await Task.CompletedTask;
    }
}
