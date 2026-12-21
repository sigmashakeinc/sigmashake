using System;
using System.Collections.Generic;
using System.Diagnostics;
using System.Globalization;
using System.IO;
using System.Linq;
using System.Net;
using System.Net.Sockets;
using System.Text;
using System.Text.Json;
using System.Threading;
using System.Threading.Tasks;
using SigmaShake.Desktop.Core;
using SigmaShake.Desktop.Daemon;
using SigmaShake.Desktop.Integration;
using Xunit;

namespace SigmaShake.Desktop.Tests;

[Collection("DaemonPorts")]
public sealed class DaemonChaosTests
{

    private sealed class FaultListener : IDisposable
    {
        private readonly TcpListener _listener;
        private readonly CancellationTokenSource _cts = new();
        private readonly List<TcpClient> _clients = new();

        public int Port { get; }

        public FaultListener(int port, Func<TcpClient, CancellationToken, Task> onClient)
        {
            _listener = new TcpListener(IPAddress.Loopback, port);
            _listener.Start();
            Port = ((IPEndPoint)_listener.LocalEndpoint).Port;
            _ = Task.Run(async () =>
            {
                while (!_cts.IsCancellationRequested)
                {
                    TcpClient client;
                    try { client = await _listener.AcceptTcpClientAsync(_cts.Token).ConfigureAwait(false); }
                    catch { return; }
                    lock (_clients) _clients.Add(client);
                    _ = Task.Run(async () =>
                    {
                        try { await onClient(client, _cts.Token).ConfigureAwait(false); }
                        catch { }
                    });
                }
            });
        }

        public void Dispose()
        {
            try { _cts.Cancel(); } catch { }
            try { _listener.Stop(); } catch { }
            lock (_clients)
            {
                foreach (var c in _clients)
                {
                    try { c.Dispose(); } catch { }
                }
                _clients.Clear();
            }
        }
    }

    private static async Task Hang(TcpClient client, CancellationToken ct) =>
        await Task.Delay(Timeout.Infinite, ct).ConfigureAwait(false);

    private static Task Reset(TcpClient client, CancellationToken ct)
    {
        client.Client.LingerState = new LingerOption(true, 0);
        client.Close();
        return Task.CompletedTask;
    }

    private static async Task NotHttp(TcpClient client, CancellationToken ct)
    {
        var stream = client.GetStream();
        var junk = new byte[] { 0x00, 0xFF, 0x13, 0x37, 0x80, 0x81, 0x0D, 0x0A, 0x0D, 0x0A };
        await stream.WriteAsync(junk, ct).ConfigureAwait(false);
        client.Close();
    }

    private static Func<TcpClient, CancellationToken, Task> Status(int code) => async (client, ct) =>
    {
        var stream = client.GetStream();
        var buffer = new byte[4096];
        await stream.ReadAsync(buffer, ct).ConfigureAwait(false);
        var head = $"HTTP/1.1 {code} X\r\nContent-Length: 0\r\nConnection: close\r\n\r\n";
        await stream.WriteAsync(Encoding.ASCII.GetBytes(head), ct).ConfigureAwait(false);
        await stream.FlushAsync(ct).ConfigureAwait(false);
        client.Close();
    };

    private static int GetEphemeralLoopbackPort()
    {
        var l = new TcpListener(IPAddress.Loopback, 0);
        l.Start();
        try { return ((IPEndPoint)l.LocalEndpoint).Port; }
        finally { l.Stop(); }
    }

    private static FaultListener ListenOn(int port, Func<TcpClient, CancellationToken, Task> onClient)
    {
        SocketException? last = null;
        for (var attempt = 0; attempt < 40; attempt++)
        {
            try { return new FaultListener(port, onClient); }
            catch (SocketException e)
            {
                last = e;
                Thread.Sleep(50);
            }
        }
        throw new InvalidOperationException($"could not bind 127.0.0.1:{port} after 40 attempts", last);
    }

    [Fact]
    public async Task Chaos_HungServe_ProbeEndsInsideItsBudget_AndReportsDown()
    {
        using var serve = ListenOn(0, Hang);

        var sw = Stopwatch.StartNew();
        var up = await PortProbe.ProbePortAsync(serve.Port, timeoutMs: 250);
        sw.Stop();

        Assert.False(up);
        Assert.True(sw.Elapsed < TimeSpan.FromSeconds(10),
            $"the probe took {sw.Elapsed.TotalMilliseconds:F0} ms; the budget is 250 ms");
    }

    [Fact]
    public async Task Chaos_ResetConnection_ProbeReportsDown_NoThrow()
    {
        using var serve = ListenOn(0, Reset);

        var ex = await Record.ExceptionAsync(async () =>
        {
            Assert.False(await PortProbe.ProbePortAsync(serve.Port, timeoutMs: 1000));
        });

        Assert.Null(ex);
    }

    [Fact]
    public async Task Chaos_NonHttpReply_ProbeReportsDown_NoThrow()
    {
        using var serve = ListenOn(0, NotHttp);

        var ex = await Record.ExceptionAsync(async () =>
        {
            Assert.False(await PortProbe.ProbePortAsync(serve.Port, timeoutMs: 1000));
        });

        Assert.Null(ex);
    }

    [Theory]
    [InlineData(500, false)]
    [InlineData(503, false)]
    [InlineData(404, false)]
    [InlineData(401, true)]
    [InlineData(200, true)]
    public async Task Chaos_ServeStatusCodes_OnlyLiveAnswersCountAsUp(int status, bool expectedUp)
    {
        using var serve = ListenOn(0, Status(status));

        Assert.Equal(expectedUp, await PortProbe.ProbePortAsync(serve.Port, timeoutMs: 2000));
    }

    [Fact]
    public async Task Chaos_ServeNeverComesUp_WaitForPortEndsAfterBoundedAttempts()
    {
        var port = GetEphemeralLoopbackPort();

        var sw = Stopwatch.StartNew();
        var up = await PortProbe.WaitForPortAsync(port, attempts: 5, intervalMs: 10, probeTimeoutMs: 100);
        sw.Stop();

        Assert.False(up);
        Assert.True(sw.Elapsed < TimeSpan.FromSeconds(30),
            $"the wait took {sw.Elapsed.TotalSeconds:F1} s for 5 attempts");
    }

    [Fact]
    public async Task Chaos_ServeComesUpLate_WaitForPortRecovers()
    {
        var port = GetEphemeralLoopbackPort();

        var wait = PortProbe.WaitForPortAsync(port, attempts: 200, intervalMs: 50, probeTimeoutMs: 250);
        await Task.Delay(400);
        using var serve = ListenOn(port, Status(200));

        Assert.True(await wait);
    }

    [Fact]
    public async Task Chaos_ServeDiesAndReturns_ProbeFollowsTheState()
    {
        var port = GetEphemeralLoopbackPort();

        var first = ListenOn(port, Status(200));
        try { Assert.True(await PortProbe.ProbePortAsync(port, timeoutMs: 2000)); }
        finally { first.Dispose(); }

        Assert.False(await PortProbe.ProbePortAsync(port, timeoutMs: 250));

        using var second = ListenOn(port, Status(200));
        Assert.True(await PortProbe.ProbePortAsync(port, timeoutMs: 2000));
    }

    [Theory]
    [InlineData("")]
    [InlineData("{not json")]
    [InlineData("{\"profile\":\"dev\",\"agent\":")]
    [InlineData("null")]
    [InlineData("[1,2,3]")]
    [InlineData("\0\0\0\0")]
    public void Chaos_CorruptWizardFile_LoadsAsFreshState_ThenSaveRecovers(string content)
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("chaos-wizard-corrupt");
            File.WriteAllText(home.Path("wizard.json"), content);

            WizardStateData loaded = null!;
            var ex = Record.Exception(() => loaded = WizardState.Load());
            Assert.Null(ex);
            Assert.False(loaded.SetupCompleted);
            Assert.False(WizardState.IsComplete());

            WizardState.Save(s =>
            {
                s.Profile = "developer";
                s.SetupCompleted = true;
            });

            using var doc = JsonDocument.Parse(File.ReadAllText(home.Path("wizard.json")));
            Assert.Equal(JsonValueKind.Object, doc.RootElement.ValueKind);
            Assert.True(WizardState.IsComplete());
            Assert.Equal("developer", WizardState.Load().Profile);
        }
    }

    [Fact]
    public void Chaos_CrashLeftTruncatedTempFile_SaveStillLandsValidState()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("chaos-wizard-tmp");
            File.WriteAllText(home.Path("wizard.json"), "{\"profile\":\"old\",\"setupCompleted\":false}");
            var tmp = home.Path($"wizard.json.{Environment.ProcessId.ToString(CultureInfo.InvariantCulture)}.tmp");
            File.WriteAllText(tmp, "{\"profile\":\"half-writ");

            WizardState.Save(s => { s.Profile = "new"; s.SetupCompleted = true; });

            Assert.False(File.Exists(tmp));
            Assert.Equal("new", WizardState.Load().Profile);
            Assert.True(WizardState.IsComplete());
        }
    }

    [Fact]
    public void Chaos_WizardFileHeldOpen_SaveDoesNotThrow_AndLandsAfterRelease()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("chaos-wizard-locked");
            var path = home.Path("wizard.json");
            File.WriteAllText(path, "{\"profile\":\"old\",\"setupCompleted\":false}");

            WizardStateData inMemory = null!;
            using (new FileStream(path, FileMode.Open, FileAccess.ReadWrite, FileShare.None))
            {
                var ex = Record.Exception(() => inMemory = WizardState.Save(s =>
                {
                    s.Profile = "while-locked";
                    s.SetupCompleted = true;
                }));
                Assert.Null(ex);
                Assert.Equal("while-locked", inMemory.Profile);
                Assert.Empty(Directory.GetFiles(home.HomeDir, "wizard.json.*.tmp"));
            }

            WizardState.Save(s => { s.Profile = "after-release"; s.SetupCompleted = true; });

            Assert.Equal("after-release", WizardState.Load().Profile);
            Assert.True(WizardState.IsComplete());
        }
    }

    [Fact]
    public void Chaos_TokenFileHeldOpen_ReadReturnsEmpty_NoThrow_ThenRecovers()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("chaos-token-locked");
            var path = home.Path("dashboard.token");
            File.WriteAllText(path, "{\"token\":\"tok-chaos-1\"}");

            using (new FileStream(path, FileMode.Open, FileAccess.ReadWrite, FileShare.None))
            {
                string during = "unset";
                var ex = Record.Exception(() => during = TokenReader.ReadToken());
                Assert.Null(ex);
                Assert.Equal("", during);
            }

            Assert.Equal("tok-chaos-1", TokenReader.ReadToken());
        }
    }

    [Fact]
    public void Chaos_TokenFileGarbage_ReadDoesNotThrow_AndANewTokenReplacesIt()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("chaos-token-garbage");
            var path = home.Path("dashboard.token");
            File.WriteAllBytes(path, new byte[] { 0x00, 0xFF, 0xFE, 0x01, 0x7B, 0x22, 0x74 });

            var ex = Record.Exception(() => TokenReader.ReadToken());
            Assert.Null(ex);

            File.WriteAllText(path, "{\"token\":\"tok-chaos-2\"}");
            File.SetLastWriteTimeUtc(path, DateTime.UtcNow.AddMinutes(1));

            Assert.Equal("tok-chaos-2", TokenReader.ReadToken());
        }
    }

    private static Process StartLongLivedChild(List<Process> tracked)
    {
        var psi = new ProcessStartInfo("ping.exe", "-n 60 127.0.0.1")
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

    [Fact]
    public async Task Chaos_ServeSpawnFails_DaemonChildDies_AndTheNextStartRecovers()
    {
        var tracked = new List<Process>();
        try
        {
            Process? firstDaemon = null;
            await using (await TestEnv.AcquireEnvGateAsync())
            {
                using var home = new TempHomeScope("chaos-spawn-fail");
                using var env = new EnvScope("SSG_DAEMON_PID", "SSG_DAEMON_SOCKET");
                env.Set("SSG_DAEMON_PID", Path.Combine(home.HomeDir, "evald.pid"));
                env.Set("SSG_DAEMON_SOCKET", Path.Combine(home.HomeDir, "evald.sock"));

                var serveBroken = true;
                var port = GetEphemeralLoopbackPort();
                var mgr = new DaemonManager
                {
                    BundledVersionProbe = _ => "9.9.9",
                    SuperviseChild = _ => true,
                    ScanPorts = NoAdoptNoStaleScan,
                    FindFreePort = () => Task.FromResult<int?>(port),
                    WaitForPort = _ => Task.FromResult(true),
                    SpawnProcess = (exe, args, e, cwd, label) =>
                    {
                        var isServe = args.FirstOrDefault() == "serve";
                        if (isServe && serveBroken)
                            return new SpawnResult(false, null, new FormattedSpawnError("serve", "chaos: serve binary is gone"));
                        var child = StartLongLivedChild(tracked);
                        if (!isServe && firstDaemon is null) firstDaemon = child;
                        return new SpawnResult(true, child, null);
                    },
                };

                var ex = Assert.Throws<SpawnFailedException>(() =>
                    mgr.StartAsync("C:/fake/ssg.exe", new Dictionary<string, string>())
                        .GetAwaiter().GetResult());
                Assert.Equal("serve", ex.Which);

                Assert.NotNull(firstDaemon);
                Assert.True(firstDaemon!.WaitForExit(10_000), "the daemon child was left running after the failed start");

                serveBroken = false;
                var recovered = await mgr.StartAsync("C:/fake/ssg.exe", new Dictionary<string, string>());
                Assert.False(recovered.Adopted);
                Assert.Equal(port, recovered.DashboardPort);
                Assert.NotNull(recovered.Daemon);
                Assert.NotNull(recovered.Server);
                Assert.False(recovered.Daemon!.HasExited);
                Assert.False(recovered.Server!.HasExited);

                mgr.Stop(recovered);
                Assert.True(recovered.Server!.WaitForExit(10_000), "Stop left the serve child running");
                Assert.True(recovered.Daemon!.WaitForExit(10_000), "Stop left the daemon child running");
            }
        }
        finally { CleanUp(tracked); }

        await Task.CompletedTask;
    }

    [Fact]
    public async Task Chaos_ServeNeverBinds_BothChildrenDie_AndTheNextStartRecovers()
    {
        var tracked = new List<Process>();
        try
        {
            await using (await TestEnv.AcquireEnvGateAsync())
            {
                using var home = new TempHomeScope("chaos-never-binds");
                using var env = new EnvScope("SSG_DAEMON_PID", "SSG_DAEMON_SOCKET");
                env.Set("SSG_DAEMON_PID", Path.Combine(home.HomeDir, "evald.pid"));
                env.Set("SSG_DAEMON_SOCKET", Path.Combine(home.HomeDir, "evald.sock"));

                var neverBinds = true;
                var port = GetEphemeralLoopbackPort();
                var mgr = new DaemonManager
                {
                    BundledVersionProbe = _ => "9.9.9",
                    SuperviseChild = _ => true,
                    ScanPorts = NoAdoptNoStaleScan,
                    FindFreePort = () => Task.FromResult<int?>(port),
                    WaitForPort = _ => Task.FromResult(!neverBinds),
                    SpawnProcess = (exe, args, e, cwd, label) =>
                        new SpawnResult(true, StartLongLivedChild(tracked), null),
                };

                var ex = Assert.Throws<InvalidOperationException>(() =>
                    mgr.StartAsync("C:/fake/ssg.exe", new Dictionary<string, string>())
                        .GetAwaiter().GetResult());
                Assert.Contains("did not become ready", ex.Message);

                Assert.Equal(2, tracked.Count);
                foreach (var child in tracked)
                    Assert.True(child.WaitForExit(10_000), "a child of the failed start is still running");

                neverBinds = false;
                var recovered = await mgr.StartAsync("C:/fake/ssg.exe", new Dictionary<string, string>());
                Assert.False(recovered.Adopted);
                Assert.Equal(port, recovered.DashboardPort);
                Assert.False(recovered.Server!.HasExited);

                mgr.Stop(recovered);
            }
        }
        finally { CleanUp(tracked); }

        await Task.CompletedTask;
    }

    [Fact]
    public async Task Chaos_GarbagePidFiles_DoNotBlockStart_AndAFreshCohortSpawns()
    {
        var tracked = new List<Process>();
        try
        {
            await using (await TestEnv.AcquireEnvGateAsync())
            {
                using var home = new TempHomeScope("chaos-garbage-pid");
                using var env = new EnvScope("SSG_DAEMON_PID", "SSG_DAEMON_SOCKET");
                var daemonPid = Path.Combine(home.HomeDir, "evald.pid");
                var daemonSock = Path.Combine(home.HomeDir, "evald.sock");
                env.Set("SSG_DAEMON_PID", daemonPid);
                env.Set("SSG_DAEMON_SOCKET", daemonSock);
                File.WriteAllText(daemonPid, "not-a-pid\n\0\0\0");
                File.WriteAllText(daemonSock, "");
                File.WriteAllText(home.Path("servd.pid"), "\u00FF\u00FE junk\nmore junk");

                var serveReap = Record.Exception(() => DaemonManager.ReapStaleServe());
                Assert.Null(serveReap);

                var port = GetEphemeralLoopbackPort();
                var mgr = new DaemonManager
                {
                    BundledVersionProbe = _ => "9.9.9",
                    SuperviseChild = _ => true,
                    ScanPorts = NoAdoptNoStaleScan,
                    FindFreePort = () => Task.FromResult<int?>(port),
                    WaitForPort = _ => Task.FromResult(true),
                    SpawnProcess = (exe, args, e, cwd, label) =>
                        new SpawnResult(true, StartLongLivedChild(tracked), null),
                };

                var handles = await mgr.StartAsync("C:/fake/ssg.exe", new Dictionary<string, string>());

                Assert.False(handles.Adopted);
                Assert.Equal(port, handles.DashboardPort);
                Assert.NotNull(handles.Daemon);
                Assert.NotNull(handles.Server);

                mgr.Stop(handles);
            }
        }
        finally { CleanUp(tracked); }

        await Task.CompletedTask;
    }
}
