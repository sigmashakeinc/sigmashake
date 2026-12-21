using System;
using System.Collections.Generic;
using System.Diagnostics;
using System.Globalization;
using System.IO;
using System.Net;
using System.Net.Sockets;
using System.Text;
using System.Threading;
using System.Threading.Tasks;
using SigmaShake.Desktop.Core;
using SigmaShake.Desktop.Daemon;
using Xunit;

namespace SigmaShake.Desktop.Tests;

[Collection("DaemonPorts")]
public sealed class DaemonFailoverTests
{
    private static int SelfPid => Environment.ProcessId;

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
            try { if (!p.HasExited) p.Kill(entireProcessTree: true); } catch { }
            try { p.Dispose(); } catch { }
        }
        tracked.Clear();
    }

    private static Task<DaemonManager.ScanResult> NoAdoptNoStaleScan(string? bundledVersion) =>
        Task.FromResult(new DaemonManager.ScanResult(null, Array.Empty<int>()));

    private static int GetEphemeralLoopbackPort()
    {
        var l = new TcpListener(IPAddress.Loopback, 0);
        l.Start();
        try { return ((IPEndPoint)l.LocalEndpoint).Port; }
        finally { l.Stop(); }
    }

    private static (HttpListener listener, int port) StartServeOnEphemeralPort(string healthJson)
    {
        Exception? last = null;
        for (var attempt = 0; attempt < 5; attempt++)
        {
            var candidate = GetEphemeralLoopbackPort();
            var listener = new HttpListener();
            listener.Prefixes.Add($"http://127.0.0.1:{candidate}/");
            try { listener.Start(); }
            catch (Exception e) { last = e; try { listener.Close(); } catch { } continue; }
            _ = Task.Run(async () =>
            {
                while (listener.IsListening)
                {
                    HttpListenerContext ctx;
                    try { ctx = await listener.GetContextAsync().ConfigureAwait(false); }
                    catch { return; }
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
                        else { ctx.Response.StatusCode = 404; ctx.Response.ContentLength64 = 0; }
                        ctx.Response.OutputStream.Close();
                        ctx.Response.Close();
                    }
                    catch { }
                }
            });
            return (listener, candidate);
        }
        throw new InvalidOperationException(
            "could not bind an ephemeral loopback HttpListener after 5 attempts", last);
    }

    private static void StopListener(HttpListener? l)
    {
        if (l is null) return;
        try { l.Stop(); } catch { }
        try { l.Close(); } catch { }
    }

    [Fact]
    public void Failover_DeadDaemonPid_IsReapedCleanedDead_AndFilesRemoved()
    {
        lock (TestEnv.EnvGate)
        {
            var dir = TestEnv.NewTempDir("failover-deaddaemon");
            try
            {
                using var env = new EnvScope("SSG_DAEMON_PID", "SSG_DAEMON_SOCKET");
                var pidPath = Path.Combine(dir, "evald.pid");
                var sockPath = Path.Combine(dir, "evald.sock");
                env.Set("SSG_DAEMON_PID", pidPath);
                env.Set("SSG_DAEMON_SOCKET", sockPath);

                File.WriteAllText(pidPath, DeadChildPid().ToString(CultureInfo.InvariantCulture));
                File.WriteAllText(sockPath, "");

                var result = DaemonManager.ReapStaleDaemon();
                Assert.Equal(DaemonManager.ReapStatus.CleanedDead, result.Status);
                Assert.False(File.Exists(pidPath));
                Assert.False(File.Exists(sockPath));
            }
            finally { TestEnv.TryDeleteDir(dir); }
        }
    }

    [Fact]
    public void Failover_DeadServePid_IsReapedAndPidFileRemoved()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("failover-deadserve");
            var path = home.Path("servd.pid");
            File.WriteAllText(path, DeadChildPid().ToString(CultureInfo.InvariantCulture));

            var result = DaemonManager.ReapStaleServe();
            Assert.Equal(DaemonManager.ReapStatus.CleanedDead, result.Status);
            Assert.False(File.Exists(path));
        }
    }

    [Fact]
    public async Task Failover_AfterDeadCohort_StartAsyncRespawnsFreshCohort()
    {
        var tracked = new List<Process>();
        try
        {
            DaemonHandles handles;
            await using (await TestEnv.AcquireEnvGateAsync())
            {
                using var home = new TempHomeScope("failover-respawn");
                using var env = new EnvScope("SSG_DAEMON_PID", "SSG_DAEMON_SOCKET");
                var pidPath = Path.Combine(home.HomeDir, "evald.pid");
                var sockPath = Path.Combine(home.HomeDir, "evald.sock");
                env.Set("SSG_DAEMON_PID", pidPath);
                env.Set("SSG_DAEMON_SOCKET", sockPath);

                File.WriteAllText(pidPath, DeadChildPid().ToString(CultureInfo.InvariantCulture));
                File.WriteAllText(sockPath, "");
                File.WriteAllText(home.Path("servd.pid"),
                    DeadChildPid().ToString(CultureInfo.InvariantCulture));

                var respawnPort = GetEphemeralLoopbackPort();
                var mgr = new DaemonManager
                {
                    BundledVersionProbe = _ => "9.9.9",
                    SuperviseChild = _ => true,
                    ScanPorts = NoAdoptNoStaleScan,
                    FindFreePort = () => Task.FromResult<int?>(respawnPort),
                    WaitForPort = _ => Task.FromResult(true),
                    SpawnProcess = (exe, args, e, cwd, label) =>
                        new SpawnResult(true, StartBenignChild(tracked), null),
                };

                handles = await mgr.StartAsync("C:/fake/ssg.exe", new Dictionary<string, string>());

                Assert.False(File.Exists(pidPath));
                Assert.False(File.Exists(sockPath));

                Assert.False(handles.Adopted);
                Assert.Equal(respawnPort, handles.DashboardPort);
                Assert.NotNull(handles.Daemon);
                Assert.NotNull(handles.Server);
            }
        }
        finally { CleanUp(tracked); }

        await Task.CompletedTask;
    }

    [Fact]
    public async Task Failover_VersionMismatchSurvivor_ReapsStaleCohort_ThenRespawns()
    {
        var tracked = new List<Process>();
        var (listener, port) = StartServeOnEphemeralPort("{\"version\":\"0.0.1\",\"pid\":2147483646}");

        int freePort = GetEphemeralLoopbackPort();

        try
        {
            DaemonHandles handles;
            await using (await TestEnv.AcquireEnvGateAsync())
            {
                using var home = new TempHomeScope("failover-mismatch");
                using var env = new EnvScope("SSG_DAEMON_PID", "SSG_DAEMON_SOCKET");
                env.Set("SSG_DAEMON_PID", Path.Combine(home.HomeDir, "evald.pid"));
                env.Set("SSG_DAEMON_SOCKET", Path.Combine(home.HomeDir, "evald.sock"));

                var mgr = new DaemonManager
                {
                    BundledVersionProbe = _ => "9.9.9",
                    SuperviseChild = _ => true,
                    ScanPorts = bundledVersion => DaemonManager.ScanPortsAsync(bundledVersion, new[] { port }),
                    FindFreePort = () => Task.FromResult<int?>(freePort),
                    WaitForPort = _ => Task.FromResult(true),
                    SpawnProcess = (exe, args, e, cwd, label) =>
                        new SpawnResult(true, StartBenignChild(tracked), null),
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
    }
}
