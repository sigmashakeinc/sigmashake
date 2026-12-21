using System;
using System.Collections.Generic;
using System.Diagnostics;
using System.IO;
using System.Net;
using System.Net.Sockets;
using System.Text;
using System.Threading.Tasks;
using SigmaShake.Desktop.Core;
using SigmaShake.Desktop.Daemon;
using Xunit;

namespace SigmaShake.Desktop.Tests;

[Collection("DaemonPorts")]
public sealed class DaemonLifecycleE2ETests
{

    private static Task<DaemonManager.ScanResult> NoAdoptNoStaleScan(string? bundledVersion) =>
        Task.FromResult(new DaemonManager.ScanResult(null, Array.Empty<int>()));

    private static (HttpListener listener, int port)? StartServeOnFreePort(string healthJson, int status = 200)
    {
        for (int attempt = 0; attempt < 6; attempt++)
        {
            int port = FreeLoopbackPort();
            var listener = new HttpListener();
            listener.Prefixes.Add($"http://127.0.0.1:{port}/");
            try { listener.Start(); }
            catch { try { listener.Close(); } catch { } continue; }
            Serve(listener, healthJson, status);
            return (listener, port);
        }
        return null;
    }

    private static void Serve(HttpListener listener, string healthJson, int status)
    {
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
                        ctx.Response.StatusCode = status;
                        ctx.Response.ContentType = "application/json";
                        ctx.Response.ContentLength64 = bytes.Length;
                        await ctx.Response.OutputStream.WriteAsync(bytes).ConfigureAwait(false);
                    }
                    else if (path.Equals("/healthz", StringComparison.OrdinalIgnoreCase))
                    {
                        ctx.Response.StatusCode = status;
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
                catch { }
            }
        });
    }

    private static int FreeLoopbackPort()
    {
        var l = new TcpListener(IPAddress.Loopback, 0);
        l.Start();
        int port = ((IPEndPoint)l.LocalEndpoint).Port;
        l.Stop();
        return port;
    }

    private static void StopListener(HttpListener? l)
    {
        if (l is null) return;
        try { l.Stop(); } catch { }
        try { l.Close(); } catch { }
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

    private static EnvScope QuietReapEnv(TempHomeScope home)
    {
        var env = new EnvScope("SSG_DAEMON_PID", "SSG_DAEMON_SOCKET");
        env.Set("SSG_DAEMON_PID", Path.Combine(home.HomeDir, "evald.pid"));
        env.Set("SSG_DAEMON_SOCKET", Path.Combine(home.HomeDir, "evald.sock"));
        return env;
    }

    [Fact]
    public async Task EndToEnd_SpawnThenRealPortProbeUp_CompletesReady_NotAdopted()
    {
        var tracked = new List<Process>();
        var handle = StartServeOnFreePort("{\"version\":\"9.9.9\",\"pid\":1234}");
        if (handle is null) return;
        var (listener, port) = handle.Value;
        try
        {
            DaemonHandles handles;
            await using (await TestEnv.AcquireEnvGateAsync())
            {
                using var home = new TempHomeScope("e2e-spawn");
                using var env = QuietReapEnv(home);

                var mgr = new DaemonManager
                {
                    BundledVersionProbe = _ => "9.9.9",
                    SuperviseChild = _ => true,
                    ScanPorts = NoAdoptNoStaleScan,
                    FindFreePort = () => Task.FromResult<int?>(port),
                    SpawnProcess = (exe, args, e, cwd, label) =>
                        new SpawnResult(true, StartBenignChild(tracked), null),
                };

                handles = await mgr.StartAsync("C:/fake/ssg.exe", new Dictionary<string, string>());
            }

            Assert.False(handles.Adopted);
            Assert.Equal(port, handles.DashboardPort);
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

    [Fact]
    public async Task EndToEnd_LiveSameVersionServe_Adopts_NoSpawn()
    {
        var tracked = new List<Process>();
        var handle = StartServeOnFreePort("{\"version\":\"9.9.9\",\"pid\":4242}");
        if (handle is null) return;
        var (listener, port) = handle.Value;
        try
        {
            DaemonHandles handles;
            await using (await TestEnv.AcquireEnvGateAsync())
            {
                using var home = new TempHomeScope("e2e-adopt");
                using var env = QuietReapEnv(home);

                var mgr = new DaemonManager
                {
                    BundledVersionProbe = _ => "9.9.9",
                    ScanPorts = bundledVersion => DaemonManager.ScanPortsAsync(bundledVersion, new[] { port }),
                    SpawnProcess = (exe, args, e, cwd, label) =>
                        new SpawnResult(true, StartBenignChild(tracked), null),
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
    public async Task EndToEnd_TokenGatedServe_401HealthZ_StillProbesUp()
    {
        var tracked = new List<Process>();
        var handle = StartServeOnFreePort("{}", status: 401);
        if (handle is null) return;
        var (listener, port) = handle.Value;
        try
        {
            Assert.True(await PortProbe.ProbePortAsync(port));

            DaemonHandles handles;
            await using (await TestEnv.AcquireEnvGateAsync())
            {
                using var home = new TempHomeScope("e2e-401");
                using var env = QuietReapEnv(home);

                var mgr = new DaemonManager
                {
                    BundledVersionProbe = _ => "9.9.9",
                    SuperviseChild = _ => true,
                    ScanPorts = NoAdoptNoStaleScan,
                    FindFreePort = () => Task.FromResult<int?>(port),
                    SpawnProcess = (exe, args, e, cwd, label) =>
                        new SpawnResult(true, StartBenignChild(tracked), null),
                };

                handles = await mgr.StartAsync("C:/fake/ssg.exe", new Dictionary<string, string>());
            }

            Assert.False(handles.Adopted);
            Assert.Equal(port, handles.DashboardPort);
        }
        finally
        {
            StopListener(listener);
            CleanUp(tracked);
        }
    }
}
