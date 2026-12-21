using System;
using System.Collections.Concurrent;
using System.Collections.Generic;
using System.Diagnostics;
using System.Globalization;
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
public sealed class F293ServeOwnershipReproTests
{
    internal static int GetEphemeralLoopbackPort()
    {
        var l = new TcpListener(IPAddress.Loopback, 0);
        l.Start();
        try { return ((IPEndPoint)l.LocalEndpoint).Port; }
        finally { l.Stop(); }
    }

    internal sealed class FakeServe : IDisposable
    {
        private readonly HttpListener _listener;
        public int Port { get; }
        public ConcurrentQueue<string?> AuthHeaders { get; } = new();

        public int HealthHits;

        public FakeServe(string healthJson)
        {
            Exception? last = null;
            for (var attempt = 0; attempt < 5; attempt++)
            {
                var candidate = GetEphemeralLoopbackPort();
                var l = new HttpListener();
                l.Prefixes.Add($"http://127.0.0.1:{candidate}/");
                try
                {
                    l.Start();
                    _listener = l;
                    Port = candidate;
                    _ = Task.Run(() => Loop(healthJson));
                    return;
                }
                catch (Exception e)
                {
                    last = e;
                    try { l.Close(); } catch { }
                }
            }
            throw new InvalidOperationException("could not bind a loopback HttpListener", last);
        }

        private async Task Loop(string healthJson)
        {
            while (_listener.IsListening)
            {
                HttpListenerContext ctx;
                try { ctx = await _listener.GetContextAsync().ConfigureAwait(false); }
                catch { return; }
                try
                {
                    AuthHeaders.Enqueue(ctx.Request.Headers["Authorization"]);
                    var path = ctx.Request.Url?.AbsolutePath ?? "";
                    if (path.Equals("/api/health", StringComparison.OrdinalIgnoreCase))
                    {
                        System.Threading.Interlocked.Increment(ref HealthHits);
                        var bytes = Encoding.UTF8.GetBytes(healthJson);
                        ctx.Response.StatusCode = 200;
                        ctx.Response.ContentType = "application/json";
                        ctx.Response.ContentLength64 = bytes.Length;
                        await ctx.Response.OutputStream.WriteAsync(bytes).ConfigureAwait(false);
                    }
                    else
                    {
                        ctx.Response.StatusCode = path.Equals("/healthz", StringComparison.OrdinalIgnoreCase) ? 200 : 404;
                        ctx.Response.ContentLength64 = 0;
                    }
                    ctx.Response.OutputStream.Close();
                    ctx.Response.Close();
                }
                catch
                {
                }
            }
        }

        public void Dispose()
        {
            try { _listener.Stop(); } catch { }
            try { _listener.Close(); } catch { }
        }
    }

    internal static Process StartLiveChild(List<Process> tracked)
    {
        var psi = new ProcessStartInfo
        {
            FileName = "cmd.exe",
            Arguments = "/c ping -n 20 127.0.0.1 >NUL",
            UseShellExecute = false,
            CreateNoWindow = true,
            RedirectStandardOutput = true,
            RedirectStandardError = true,
        };
        var p = Process.Start(psi)!;
        tracked.Add(p);
        return p;
    }

    internal static Process StartExitedChild(List<Process> tracked)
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

    internal static void CleanUp(List<Process> tracked)
    {
        foreach (var p in tracked)
        {
            try { if (!p.HasExited) p.Kill(entireProcessTree: true); }
            catch { }
            try { p.Dispose(); } catch { }
        }
        tracked.Clear();
    }

    private static async Task<DaemonManager.ScanResult> ScanAnsweredAsync(string? bundledVersion, int port)
    {
        var clock = Stopwatch.StartNew();
        while (true)
        {
            var r = await DaemonManager.ScanPortsAsync(bundledVersion, new[] { port });
            if (r.AdoptPort is not null || r.StaleServePids.Count > 0) return r;
            if (clock.Elapsed > TimeSpan.FromSeconds(4)) return r;
            await Task.Delay(50);
        }
    }

    [Fact]
    public async Task F293_FakeListenerClaimsUnrelatedPid_ChildIsNotKilled_FakeSeesNoToken()
    {
        var tracked = new List<Process>();
        var child = StartLiveChild(tracked);
        using var fake = new FakeServe(
            "{\"version\":\"0.0.1\",\"pid\":" + child.Id.ToString(CultureInfo.InvariantCulture) + "}");
        int freePort = GetEphemeralLoopbackPort();
        try
        {
            await using (await TestEnv.AcquireEnvGateAsync())
            {
                using var home = new TempHomeScope("f293-repro");
                File.WriteAllText(home.Path("dashboard.token"), "{\"token\":\"abc123-f293\"}");
                using var env = new EnvScope("SSG_DAEMON_PID", "SSG_DAEMON_SOCKET");
                env.Set("SSG_DAEMON_PID", Path.Combine(home.HomeDir, "evald.pid"));
                env.Set("SSG_DAEMON_SOCKET", Path.Combine(home.HomeDir, "evald.sock"));

                var mgr = new DaemonManager
                {
                    BundledVersionProbe = _ => "9.9.9",
                    ScanPorts = v => ScanAnsweredAsync(v, fake.Port),
                    SpawnProcess = (exe, args, e, cwd, label) => new SpawnResult(true, StartExitedChild(tracked), null),
                    SuperviseChild = _ => true,
                    FindFreePort = () => Task.FromResult<int?>(freePort),
                    WaitForPort = _ => Task.FromResult(true),
                };

                var handles = await mgr.StartAsync("C:/fake/ssg.exe", new Dictionary<string, string>());
                Assert.False(handles.Adopted);
            }

            Assert.False(child.WaitForExit(300), "the unrelated child was killed on the claim of a fake listener");
            Assert.NotEmpty(fake.AuthHeaders);
            Assert.DoesNotContain(fake.AuthHeaders, h => h is not null);
        }
        finally
        {
            CleanUp(tracked);
        }
    }
}
