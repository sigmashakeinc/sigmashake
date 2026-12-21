using System;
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
public sealed class F293ServeProofTests
{
    private const string ServeCmdline = "\"C:\\Program Files\\SigmaShake\\ssg.exe\" serve --port 5599";
    private const long Start = 1_780_000_000_000;

    private sealed class Seams : IDisposable
    {
        private readonly Func<int, IReadOnlySet<int>> _l = ServeProof.ListenersOf;
        private readonly Func<int, string?> _c = ServeProof.CmdlineOf;
        private readonly Func<int, long?> _s = ServeProof.StartMsOf;

        public Seams(
            Func<int, IReadOnlySet<int>>? listeners = null,
            Func<int, string?>? cmdline = null,
            Func<int, long?>? startMs = null)
        {
            ServeProof.ListenersOf = listeners ?? (_ => new HashSet<int>());
            ServeProof.CmdlineOf = cmdline ?? (_ => ServeCmdline);
            ServeProof.StartMsOf = startMs ?? (_ => Start);
        }

        public void Dispose()
        {
            ServeProof.ListenersOf = _l;
            ServeProof.CmdlineOf = _c;
            ServeProof.StartMsOf = _s;
        }
    }

    private static Func<int, IReadOnlySet<int>> Owners(params int[] pids) =>
        _ => new HashSet<int>(pids);

    private static Process StartLiveChild(List<Process> tracked)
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

    private static void CleanUp(List<Process> tracked)
    {
        foreach (var p in tracked)
        {
            try { if (!p.HasExited) p.Kill(entireProcessTree: true); }
            catch { }
            try { p.Dispose(); } catch { }
        }
        tracked.Clear();
    }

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
        var clock = Stopwatch.StartNew();
        while (ProcQuery.ProcessSignalable(pid) != ProcQuery.Liveness.Dead && clock.ElapsedMilliseconds < 3_000)
            Task.Delay(20).Wait();
        return pid;
    }

    private static int GetEphemeralLoopbackPort()
    {
        var l = new TcpListener(IPAddress.Loopback, 0);
        l.Start();
        try { return ((IPEndPoint)l.LocalEndpoint).Port; }
        finally { l.Stop(); }
    }

    private static readonly IReadOnlyDictionary<int, DaemonManager.StaleServe> NoClaims =
        new Dictionary<int, DaemonManager.StaleServe>();

    private static (bool Alive, bool ServePidStays, bool DaemonAlive, bool DaemonPidStays) ReapRun(
        Func<Process, Seams> seams, Func<Process, IReadOnlyDictionary<int, DaemonManager.StaleServe>?> claims,
        bool expectKill = false, Func<Process, string>? servdContent = null)
    {
        var tracked = new List<Process>();
        try
        {
            using (TestEnv.EnterGate())
            {
                using var home = new TempHomeScope("f293-proof");
                using var env = new EnvScope("SSG_DAEMON_PID", "SSG_DAEMON_SOCKET");
                var daemonPid = Path.Combine(home.HomeDir, "evald.pid");
                var daemonSock = Path.Combine(home.HomeDir, "evald.sock");
                env.Set("SSG_DAEMON_PID", daemonPid);
                env.Set("SSG_DAEMON_SOCKET", daemonSock);
                var servePid = home.Path("servd.pid");
                var child = StartLiveChild(tracked);
                var daemon = StartLiveChild(tracked);
                File.WriteAllText(daemonPid, daemon.Id.ToString(CultureInfo.InvariantCulture));
                File.WriteAllText(daemonSock, "");
                File.WriteAllText(servePid, servdContent?.Invoke(child) ?? child.Id.ToString(CultureInfo.InvariantCulture));
                using (seams(child))
                {
                    DaemonManager.ReapStaleCohort(new[] { child.Id }, claims: claims(child));
                }
                var exited = child.WaitForExit(expectKill ? 4_000 : 300);
                return (!exited, File.Exists(servePid), !daemon.HasExited, File.Exists(daemonPid) && File.Exists(daemonSock));
            }
        }
        finally { CleanUp(tracked); }
    }

    private static IReadOnlyDictionary<int, DaemonManager.StaleServe> ClaimOf(Process child, long? startMs = Start) =>
        new Dictionary<int, DaemonManager.StaleServe> { [child.Id] = new DaemonManager.StaleServe(5599, startMs) };

    [Fact]
    public void F293_Proven_ListenerOwnsPort_ServeCmdline_StableStart_IsKilled()
    {
        var r = ReapRun(c => new Seams(listeners: Owners(c.Id)), c => ClaimOf(c), expectKill: true);
        Assert.False(r.Alive);
        Assert.False(r.ServePidStays);
    }

    [Fact]
    public void F293_Proven_ServdPidNamingTheReapedServe_Goes()
    {
        var r = ReapRun(
            c => new Seams(listeners: Owners(c.Id)), c => ClaimOf(c), expectKill: true,
            servdContent: c => c.Id.ToString(CultureInfo.InvariantCulture));
        Assert.False(r.Alive);
        Assert.False(r.ServePidStays);
    }

    [Fact]
    public void F293_Refused_UnprovenClaim_KeepsServdPid_AndTheEvalDaemon()
    {
        var r = ReapRun(
            c => new Seams(listeners: Owners(Environment.ProcessId)), c => ClaimOf(c));
        Assert.True(r.Alive);
        Assert.True(r.ServePidStays);
        Assert.True(r.DaemonAlive);
        Assert.True(r.DaemonPidStays);
    }

    [Fact]
    public void F293_Refused_NoClaim_KeepsServdPid_AndTheEvalDaemon()
    {
        var r = ReapRun(c => new Seams(listeners: Owners(c.Id)), _ => null);
        Assert.True(r.Alive);
        Assert.True(r.ServePidStays);
        Assert.True(r.DaemonAlive);
        Assert.True(r.DaemonPidStays);
    }

    [Fact]
    public void F293_ServdPidNamingAnotherLiveServe_NothingIsEnded()
    {
        var r = ReapRun(
            c => new Seams(listeners: Owners(c.Id)), c => ClaimOf(c),
            servdContent: _ => Environment.ProcessId.ToString(CultureInfo.InvariantCulture));
        Assert.True(r.Alive);
        Assert.True(r.ServePidStays);
        Assert.True(r.DaemonAlive);
        Assert.True(r.DaemonPidStays);
    }

    [Fact]
    public void F293_NoServdPid_ClaimIsNotTheServeOfThisInstall()
    {
        var r = ReapRun(
            c => new Seams(listeners: Owners(c.Id)), c => ClaimOf(c), servdContent: _ => "x");
        Assert.True(r.Alive);
        Assert.True(r.DaemonAlive);
    }

    [Fact]
    public void F293_Refused_PidDoesNotOwnTheListeningSocket()
    {
        var r = ReapRun(c => new Seams(listeners: Owners(Environment.ProcessId)), c => ClaimOf(c));
        Assert.True(r.Alive);
    }

    [Fact]
    public void F293_Refused_NoListenerOnThePort()
    {
        var r = ReapRun(c => new Seams(listeners: Owners()), c => ClaimOf(c));
        Assert.True(r.Alive);
    }

    [Fact]
    public void F293_Refused_ListenerTableUnreadable()
    {
        var r = ReapRun(
            c => new Seams(listeners: _ => throw new InvalidOperationException("table")), c => ClaimOf(c));
        Assert.True(r.Alive);
    }

    [Theory]
    [InlineData(null)]
    [InlineData("C:\\Windows\\System32\\cmd.exe /c ping -n 20 127.0.0.1")]
    [InlineData("C:\\tools\\ssg.exe daemon")]
    [InlineData("C:\\tools\\other.exe serve")]
    public void F293_Refused_CmdlineIsNotAnSsgServe(string? cmdline)
    {
        var r = ReapRun(c => new Seams(listeners: Owners(c.Id), cmdline: _ => cmdline), c => ClaimOf(c));
        Assert.True(r.Alive);
    }

    [Fact]
    public void F293_Refused_StartTimeNotReadable()
    {
        var r = ReapRun(c => new Seams(listeners: Owners(c.Id), startMs: _ => null), c => ClaimOf(c));
        Assert.True(r.Alive);
    }

    [Fact]
    public void F293_Refused_StartTimeDiffersFromTheScan()
    {
        var r = ReapRun(
            c => new Seams(listeners: Owners(c.Id)), c => ClaimOf(c, Start - 60_000));
        Assert.True(r.Alive);
    }

    [Fact]
    public void F293_Refused_StartTimeChangesDuringTheProof()
    {
        var calls = 0;
        var r = ReapRun(
            c => new Seams(
                listeners: Owners(c.Id),
                startMs: _ => ++calls == 1 ? Start : Start + 60_000),
            c => ClaimOf(c));
        Assert.True(r.Alive);
    }

    [Fact]
    public void F293_Refused_ScanReadNoStartTime()
    {
        var r = ReapRun(c => new Seams(listeners: Owners(c.Id)), c => ClaimOf(c, startMs: null));
        Assert.True(r.Alive);
    }

    [Fact]
    public void F293_Refused_NoClaimFromTheScan()
    {
        Assert.True(ReapRun(c => new Seams(listeners: Owners(c.Id)), _ => null).Alive);
        Assert.True(ReapRun(c => new Seams(listeners: Owners(c.Id)), _ => NoClaims).Alive);
    }

    [Theory]
    [InlineData(0)]
    [InlineData(1)]
    [InlineData(-5)]
    public void F293_Refusal_PidAtOrBelowOne(int pid)
    {
        using var _ = new Seams(listeners: Owners(pid));
        Assert.NotNull(ServeProof.Refusal(pid, 5599, null));
    }

    [Fact]
    public void F293_Refusal_OwnPid()
    {
        using var _ = new Seams(listeners: Owners(Environment.ProcessId));
        Assert.NotNull(ServeProof.Refusal(Environment.ProcessId, 5599, null));
    }

    [Fact]
    public void F293_Refusal_NoPort()
    {
        using var _ = new Seams(listeners: Owners(4242));
        Assert.NotNull(ServeProof.Refusal(4242, null, null));
    }

    [Fact]
    public void F293_Refusal_AllFactsHold_ReturnsNull()
    {
        using var _ = new Seams(listeners: Owners(4242));
        Assert.Null(ServeProof.Refusal(4242, 5599, Start));
        Assert.Null(ServeProof.Refusal(4242, 5599, Start + ServeProof.StartToleranceMs));
        Assert.Null(ServeProof.Refusal(4242, 5599, null));
    }

    [Fact]
    public void F293_Refusal_StartToleranceIsExclusiveAtTheEdge()
    {
        using var _ = new Seams(listeners: Owners(4242));
        Assert.NotNull(ServeProof.Refusal(4242, 5599, Start + ServeProof.StartToleranceMs + 1));
    }

    [Theory]
    [InlineData("\"C:\\a\\ssg.exe\" serve --port 5599", true)]
    [InlineData("C:\\a\\SSG-HOOKW.EXE SERVE", true)]
    [InlineData("bun run cli.ts serve", true)]
    [InlineData("C:\\a\\ssg.exe daemon", false)]
    [InlineData("C:\\a\\ssg.exe serverless", false)]
    [InlineData("C:\\a\\evil.exe serve", false)]
    [InlineData("C:\\Users\\user\\x.exe serve", false)]
    [InlineData("C:\\a\\myssg.exe serve", false)]
    [InlineData("C:\\a\\ssg-hookw.exe serve --port 5600", true)]
    [InlineData("C:\\a\\ssg serve", true)]
    [InlineData("\"C:\\Program Files\\SigmaShake\\binaries\\ssg.exe\" serve", true)]
    [InlineData("\"C:\\unterminated\\ssg.exe serve", false)]
    [InlineData("   ", false)]
    [InlineData("", false)]
    [InlineData(null, false)]
    public void F293_IsSsgServeCmdline_Table(string? cmdline, bool expected) =>
        Assert.Equal(expected, ServeProof.IsSsgServeCmdline(cmdline));

    [Fact]
    public void F293_ListeningPids_FindsThisProcessOnABoundLoopbackPort()
    {
        var l = new TcpListener(IPAddress.Loopback, 0);
        l.Start();
        try
        {
            var port = ((IPEndPoint)l.LocalEndpoint).Port;
            Assert.Contains(Environment.ProcessId, ServeProof.ListeningPids(port));
        }
        finally { l.Stop(); }
    }

    [Fact]
    public void F293_ListeningPids_FindsThisProcessOnTheIpv6AnyAddress()
    {
        TcpListener l;
        try
        {
            l = new TcpListener(IPAddress.IPv6Any, 0);
            l.Start();
        }
        catch (SocketException)
        {
            return;
        }
        try
        {
            var port = ((IPEndPoint)l.LocalEndpoint).Port;
            Assert.Contains(Environment.ProcessId, ServeProof.ListeningPids(port));
        }
        finally { l.Stop(); }
    }

    [Fact]
    public void F293_ListeningPids_DoesNotCountASocketOnIpv6Loopback()
    {
        TcpListener l;
        try
        {
            l = new TcpListener(IPAddress.IPv6Loopback, 0);
            l.Start();
        }
        catch (SocketException)
        {
            return;
        }
        try
        {
            var port = ((IPEndPoint)l.LocalEndpoint).Port;
            Assert.DoesNotContain(Environment.ProcessId, ServeProof.ListeningPids(port));
        }
        finally { l.Stop(); }
    }

    private static byte[] Ip(params byte[] bytes) => bytes;

    private static byte[] V6(params byte[] tail)
    {
        var a = new byte[16];
        Array.Copy(tail, 0, a, 16 - tail.Length, tail.Length);
        return a;
    }

    private static byte[] Table(bool ipv6, params (byte[] Addr, int Port, int Pid)[] rows)
    {
        var size = ipv6 ? 56 : 24;
        var addrOffset = ipv6 ? 0 : 4;
        var portOffset = ipv6 ? 20 : 8;
        var pidOffset = ipv6 ? 52 : 20;
        var buf = new byte[4 + rows.Length * size];
        System.Buffers.Binary.BinaryPrimitives.WriteInt32LittleEndian(buf, rows.Length);
        for (var i = 0; i < rows.Length; i++)
        {
            var o = 4 + i * size;
            Array.Copy(rows[i].Addr, 0, buf, o + addrOffset, rows[i].Addr.Length);
            var p = rows[i].Port;
            System.Buffers.Binary.BinaryPrimitives.WriteInt32LittleEndian(
                buf.AsSpan(o + portOffset), ((p & 0xFF) << 8) | (p >> 8));
            System.Buffers.Binary.BinaryPrimitives.WriteInt32LittleEndian(buf.AsSpan(o + pidOffset), rows[i].Pid);
        }
        return buf;
    }

    private static HashSet<int> Parse(byte[] table, bool ipv6, int port)
    {
        var pids = new HashSet<int>();
        ServeProof.ParseTable(table, ipv6, port, pids);
        return pids;
    }

    [Fact]
    public void F293_ParseTable_V4_OnlyLoopbackAndAnyRowsOfThePortCount()
    {
        var table = Table(
            false,
            (Ip(127, 0, 0, 1), 5601, 10),
            (Ip(100, 64, 0, 5), 5601, 20),
            (Ip(0, 0, 0, 0), 5601, 30),
            (Ip(127, 0, 0, 1), 5602, 40),
            (Ip(192, 168, 1, 7), 5601, 50),
            (Ip(127, 0, 0, 2), 5601, 60));
        Assert.Equal(new HashSet<int> { 10, 30 }, Parse(table, false, 5601));
    }

    [Fact]
    public void F293_ParseTable_V6_OnlyLoopbackAndAnyRowsOfThePortCount()
    {
        var table = Table(
            true,
            (V6(1), 5601, 1),
            (V6(), 5601, 2),
            (V6(0xff, 0xff, 127, 0, 0, 1), 5601, 3),
            (V6(0xfd, 0x7a, 0, 0, 0, 0, 0, 1), 5601, 4),
            (V6(0xff, 0xff, 100, 64, 0, 5), 5601, 5),
            (V6(0xff, 0xff, 0, 0, 0, 0), 5601, 6),
            (V6(1), 5602, 7));
        Assert.Equal(new HashSet<int> { 2, 3 }, Parse(table, true, 5601));
    }

    [Fact]
    public void F293_Refusal_ServeOnlyOnIpv6Loopback_DoesNotOwnThePortOfTheShell()
    {
        var v4 = Table(false, (Ip(127, 0, 0, 1), 5601, 10));
        var v6 = Table(true, (V6(1), 5601, 20));
        using var seams = new Seams(listeners: port =>
        {
            var pids = new HashSet<int>();
            ServeProof.ParseTable(v4, false, port, pids);
            ServeProof.ParseTable(v6, true, port, pids);
            return pids;
        });
        Assert.NotNull(ServeProof.Refusal(20, 5601, null));
        Assert.Null(ServeProof.Refusal(10, 5601, null));
    }

    [Fact]
    public void F293_ParseTable_TruncatedOrEmptyBuffer_ReadsOnlyWholeRows()
    {
        var full = Table(false, (Ip(127, 0, 0, 1), 5601, 10), (Ip(127, 0, 0, 1), 5601, 11));
        var cut = full.AsSpan(0, full.Length - 10).ToArray();
        Assert.Equal(new HashSet<int> { 10 }, Parse(cut, false, 5601));
        Assert.Empty(Parse(new byte[2], false, 5601));
        Assert.Empty(Parse(Array.Empty<byte>(), true, 5601));
    }

    [Fact]
    public void F293_IsLoopbackOrAnyAddress_RejectsOtherLengths()
    {
        Assert.False(ServeProof.IsLoopbackOrAnyAddress(new byte[5]));
        Assert.False(ServeProof.IsLoopbackOrAnyAddress(Array.Empty<byte>()));
        Assert.False(ServeProof.IsLoopbackOrAnyAddress(new byte[15]));
    }

    [Fact]
    public void F293_Refusal_ListenerOnANonLoopbackRowOnly_DoesNotOwnTheLoopbackPort()
    {
        var table = Table(false, (Ip(127, 0, 0, 1), 5601, 10), (Ip(100, 64, 0, 5), 5601, 20));
        using var seams = new Seams(listeners: port => Parse(table, false, port));
        Assert.NotNull(ServeProof.Refusal(20, 5601, null));
        Assert.Null(ServeProof.Refusal(10, 5601, null));
    }

    [Fact]
    public void F293_ListeningPids_EmptyForAPortWithoutListener()
    {
        Assert.Empty(ServeProof.ListeningPids(GetEphemeralLoopbackPort()));
    }

    [Fact]
    public void F293_StartMsFromWmi_ReadsALiveProcess_AndNullForADeadOne()
    {
        var ms = ServeProof.StartMsFromWmi(Environment.ProcessId);
        Assert.NotNull(ms);
        Assert.True(ms > 1_500_000_000_000);
        Assert.Null(ServeProof.StartMsFromWmi(DeadChildPid()));
    }

    [Fact]
    public void F293_KillServeIfProven_DeadPid_Throws()
    {
        var dead = DeadChildPid();
        Assert.ThrowsAny<Exception>(() => DaemonManager.KillServeIfProven(dead, 5599, null));
    }

    [Fact]
    public void F293_KillServeIfProven_Proven_KillsAndReturnsNull_RefusedReturnsReason()
    {
        var tracked = new List<Process>();
        try
        {
            using (TestEnv.EnterGate())
            {
                var child = StartLiveChild(tracked);
                using (new Seams(listeners: Owners(Environment.ProcessId)))
                {
                    Assert.NotNull(DaemonManager.KillServeIfProven(child.Id, 5599, null));
                    Assert.False(child.WaitForExit(300));
                }
                using (new Seams(listeners: Owners(child.Id)))
                {
                    Assert.Null(DaemonManager.KillServeIfProven(child.Id, 5599, null));
                    Assert.True(child.WaitForExit(4_000));
                }
            }
        }
        finally { CleanUp(tracked); }
    }

    [Fact]
    public void F293_KillServeIfProven_OpensAndPinsTheProcess_BeforeTheFirstProofRead()
    {
        var tracked = new List<Process>();
        var events = new List<string>();
        var savedOpen = DaemonManager.OpenForKill;
        try
        {
            using (TestEnv.EnterGate())
            {
                var child = StartLiveChild(tracked);
                DaemonManager.OpenForKill = pid =>
                {
                    events.Add("open");
                    return savedOpen(pid);
                };
                using (new Seams(
                    listeners: _ => { events.Add("listeners"); return new HashSet<int> { child.Id }; },
                    cmdline: _ => { events.Add("cmdline"); return ServeCmdline; },
                    startMs: _ => { events.Add("start"); return Start; }))
                {
                    Assert.Null(DaemonManager.KillServeIfProven(child.Id, 5599, null));
                }
                Assert.Equal("open", events[0]);
                Assert.Equal("start", events[1]);
                Assert.Contains("listeners", events);
                Assert.True(child.WaitForExit(4_000));
            }
        }
        finally
        {
            DaemonManager.OpenForKill = savedOpen;
            CleanUp(tracked);
        }
    }

    [Fact]
    public void F293_OpenForKill_Default_HoldsAnOsHandle_AndThrowsForADeadPid()
    {
        var tracked = new List<Process>();
        try
        {
            var child = StartLiveChild(tracked);
            using (var handle = DaemonManager.OpenForKill(child.Id))
            {
                Assert.Equal(child.Id, handle.Id);
                handle.Kill();
                Assert.True(child.WaitForExit(4_000));
                handle.Kill();
            }
            Assert.ThrowsAny<ArgumentException>(() => DaemonManager.OpenForKill(DeadChildPid()));
            Assert.ThrowsAny<ArgumentException>(() => KillHandle.Open(0));
        }
        finally { CleanUp(tracked); }
    }

    [Fact]
    public void F293_ReapStaleCohort_AccessDeniedOnTheOpen_LeavesTheServeAndTheDaemonAlone()
    {
        var savedOpen = DaemonManager.OpenForKill;
        try
        {
            DaemonManager.OpenForKill = _ => throw new System.ComponentModel.Win32Exception(5);
            var r = ReapRun(c => new Seams(listeners: Owners(c.Id)), c => ClaimOf(c));
            Assert.True(r.Alive);
            Assert.True(r.ServePidStays);
            Assert.True(r.DaemonAlive);
            Assert.True(r.DaemonPidStays);
        }
        finally { DaemonManager.OpenForKill = savedOpen; }
    }

    [Fact]
    public async Task F293_ProbeServeAsync_SendsNoAuthorizationHeader_EvenWithATokenOnDisk()
    {
        var auth = new List<string?>();
        var port = GetEphemeralLoopbackPort();
        using var listener = new HttpListener();
        listener.Prefixes.Add($"http://127.0.0.1:{port}/");
        listener.Start();
        var served = Task.Run(async () =>
        {
            var ctx = await listener.GetContextAsync();
            lock (auth) auth.Add(ctx.Request.Headers["Authorization"]);
            var bytes = Encoding.UTF8.GetBytes("{\"version\":\"1.2.3\",\"pid\":42}");
            ctx.Response.StatusCode = 200;
            ctx.Response.ContentLength64 = bytes.Length;
            await ctx.Response.OutputStream.WriteAsync(bytes);
            ctx.Response.Close();
        });
        await using (await TestEnv.AcquireEnvGateAsync())
        {
            using var home = new TempHomeScope("f293-probe-token");
            File.WriteAllText(home.Path("dashboard.token"), "{\"token\":\"abc123-f293\"}");
            var info = await DaemonManager.ProbeServeAsync(port);
            Assert.NotNull(info);
            Assert.Equal(42, info!.Value.Pid);
        }
        await served;
        lock (auth)
        {
            Assert.Single(auth);
            Assert.Null(auth[0]);
        }
    }

    [Fact]
    public async Task F293_ScanPortsAsync_RecordsPortAndStartOfTheClaimedPid()
    {
        var port = GetEphemeralLoopbackPort();
        using var listener = new HttpListener();
        listener.Prefixes.Add($"http://127.0.0.1:{port}/");
        listener.Start();
        using var stop = new System.Threading.CancellationTokenSource();
        var pump = Task.Run(async () =>
        {
            while (!stop.IsCancellationRequested)
            {
                HttpListenerContext ctx;
                try { ctx = await listener.GetContextAsync(); }
                catch { return; }
                var body = ctx.Request.Url!.AbsolutePath == "/api/health"
                    ? "{\"version\":\"0.0.1\",\"pid\":" + Environment.ProcessId.ToString(CultureInfo.InvariantCulture) + "}"
                    : "";
                var bytes = Encoding.UTF8.GetBytes(body);
                ctx.Response.StatusCode = 200;
                ctx.Response.ContentLength64 = bytes.Length;
                await ctx.Response.OutputStream.WriteAsync(bytes);
                ctx.Response.Close();
            }
        });
        try
        {
            await using (await TestEnv.AcquireEnvGateAsync())
            using (new Seams(startMs: _ => Start))
            {
                DaemonManager.ScanResult scan = default;
                var clock = Stopwatch.StartNew();
                do
                {
                    scan = await DaemonManager.ScanPortsAsync("9.9.9", new[] { port });
                    if (scan.StaleServePids.Count > 0) break;
                    await Task.Delay(50);
                } while (clock.Elapsed < TimeSpan.FromSeconds(3));

                Assert.Equal(Environment.ProcessId, Assert.Single(scan.StaleServePids));
                var claim = scan.StaleServes![Environment.ProcessId];
                Assert.Equal(port, claim.Port);
                Assert.Equal(Start, claim.StartMs);
            }
        }
        finally
        {
            stop.Cancel();
            try { listener.Stop(); } catch { }
            await pump;
        }
    }

    private static string StrayEntitlementJwt()
    {
        static string B64(string s) =>
            Convert.ToBase64String(Encoding.UTF8.GetBytes(s)).TrimEnd('=').Replace('+', '-').Replace('/', '_');
        return B64("{\"alg\":\"none\"}") + "." + B64("{\"tier\":\"pro\"}") + ".sig";
    }

    private static async Task<(DaemonHandles? Handles, Exception? Error, bool ChildAlive, bool ServePidStays)> StartRunAsync(
        bool forceRespawn, string scenario, bool strayLicenseFile = false)
    {
        var tracked = new List<Process>();
        try
        {
            var child = StartLiveChild(tracked);
            using var fake = new F293ServeOwnershipReproTests.FakeServe("{\"version\":\"9.9.9\",\"pid\":1}");
            var freePort = GetEphemeralLoopbackPort();
            DaemonHandles? handles = null;
            Exception? error = null;
            bool childAlive;
            bool servePidStays;
            await using (await TestEnv.AcquireEnvGateAsync())
            {
                using var home = new TempHomeScope("f293-reaprec");
                using var env = new EnvScope("SSG_DAEMON_PID", "SSG_DAEMON_SOCKET");
                env.Set("SSG_DAEMON_PID", Path.Combine(home.HomeDir, "evald.pid"));
                env.Set("SSG_DAEMON_SOCKET", Path.Combine(home.HomeDir, "evald.sock"));
                var servdPath = home.Path("servd.pid");
                File.WriteAllText(servdPath, child.Id.ToString(CultureInfo.InvariantCulture));
                if (strayLicenseFile) File.WriteAllText(home.Path("license.jwt"), StrayEntitlementJwt());

                var savedOpen = DaemonManager.OpenForKill;
                try
                {
                    if (scenario == "denied")
                        DaemonManager.OpenForKill = _ => throw new System.ComponentModel.Win32Exception(5);
                    var owners = scenario == "refused" ? Owners(Environment.ProcessId) : Owners(child.Id);
                    using (new Seams(listeners: owners))
                    {
                        var mgr = new DaemonManager
                        {
                            BundledVersionProbe = _ => "9.9.9",
                            ScanPorts = _ => Task.FromResult(new DaemonManager.ScanResult(fake.Port, Array.Empty<int>())),
                            SpawnProcess = (exe, args, e, cwd, label) =>
                                new SpawnResult(true, F293ServeOwnershipReproTests.StartExitedChild(tracked), null),
                            SuperviseChild = _ => true,
                            FindFreePort = () => Task.FromResult<int?>(freePort),
                            WaitForPort = _ => Task.FromResult(true),
                        };
                        try
                        {
                            handles = await mgr.StartAsync(
                                "C:/fake/ssg.exe", new Dictionary<string, string>(), forceRespawn: forceRespawn);
                        }
                        catch (Exception e) { error = e; }
                    }
                }
                finally { DaemonManager.OpenForKill = savedOpen; }
                childAlive = !child.WaitForExit(scenario == "proven" ? 4_000 : 300);
                servePidStays = File.Exists(servdPath);
            }
            return (handles, error, childAlive, servePidStays);
        }
        finally { CleanUp(tracked); }
    }

    [Fact]
    public async Task F293_ReapRecordedServe_Proven_EndsTheServe_AndServdPidGoes()
    {
        var r = await StartRunAsync(true, "proven");
        Assert.Null(r.Error);
        Assert.False(r.Handles!.Adopted);
        Assert.False(r.ChildAlive);
        Assert.False(r.ServePidStays);
    }

    [Fact]
    public async Task F293_ReapRecordedServe_Refused_LeavesTheProcessAlone_AndServdPidStays()
    {
        var r = await StartRunAsync(true, "refused");
        Assert.Null(r.Error);
        Assert.False(r.Handles!.Adopted);
        Assert.True(r.ChildAlive);
        Assert.True(r.ServePidStays);
    }

    [Fact]
    public async Task F293_ReapRecordedServe_AccessDenied_SurfacesTheRecoveryError_AndServdPidStays()
    {
        var r = await StartRunAsync(true, "denied");
        var ex = Assert.IsType<StaleUnreapableException>(r.Error);
        Assert.Equal("serve", ex.Which);
        Assert.False(string.IsNullOrWhiteSpace(ex.Diagnostic));
        Assert.True(r.ChildAlive);
        Assert.True(r.ServePidStays);
    }

    [Fact]
    public async Task F293_NormalStart_AdoptsTheRunningServe_EvenWithAStrayLicenseFile()
    {
        var r = await StartRunAsync(false, "proven", strayLicenseFile: true);
        Assert.Null(r.Error);
        Assert.True(r.Handles!.Adopted);
        Assert.True(r.ChildAlive);
        Assert.True(r.ServePidStays);
    }

    [Fact]
    public void F293_ReapRecordedServe_NoPid_MeansNothingToKeep()
    {
        Assert.True(DaemonManager.ReapRecordedServe(null, 5599, "test"));
    }

    [Fact]
    public void F293_ReapRecordedServe_DeadPid_ReturnsTrue_NotAnError()
    {
        Assert.True(DaemonManager.ReapRecordedServe(DeadChildPid(), 5599, "test"));
    }

    private sealed class OwnerProofScope : IDisposable
    {
        private readonly int _attempts = ServeProof.OwnerProofAttempts;
        private readonly int _delay = ServeProof.OwnerProofDelayMs;

        public OwnerProofScope(int attempts, int delayMs)
        {
            ServeProof.OwnerProofAttempts = attempts;
            ServeProof.OwnerProofDelayMs = delayMs;
        }

        public void Dispose()
        {
            ServeProof.OwnerProofAttempts = _attempts;
            ServeProof.OwnerProofDelayMs = _delay;
        }
    }

    [Fact]
    public async Task F293_SpawnedServeOwnsPort_Table()
    {
        await using var gate = await TestEnv.AcquireEnvGateAsync();
        using var fast = new OwnerProofScope(attempts: 4, delayMs: 1);
        using (new Seams(listeners: Owners(77)))
            Assert.True(await ServeProof.SpawnedServeOwnsPortAsync(77, 5601));
        using (new Seams(listeners: Owners(77, 88)))
            Assert.True(await ServeProof.SpawnedServeOwnsPortAsync(77, 5601));
        var reads = 0;
        using (new Seams(listeners: _ => { reads++; return new HashSet<int> { 88 }; }))
        {
            Assert.False(await ServeProof.SpawnedServeOwnsPortAsync(77, 5601));
            Assert.Equal(1, reads);
        }
        reads = 0;
        using (new Seams(listeners: _ => { reads++; return new HashSet<int>(); }))
        {
            Assert.False(await ServeProof.SpawnedServeOwnsPortAsync(77, 5601));
            Assert.Equal(4, reads);
        }
        using (new Seams(listeners: _ => throw new InvalidOperationException("table")))
            Assert.False(await ServeProof.SpawnedServeOwnsPortAsync(77, 5601));
        reads = 0;
        using (new Seams(listeners: _ => { reads++; return reads < 3 ? new HashSet<int>() : new HashSet<int> { 77 }; }))
        {
            Assert.True(await ServeProof.SpawnedServeOwnsPortAsync(77, 5601));
            Assert.Equal(3, reads);
        }
    }

    private static async Task<(Exception? Error, DaemonHandles? Handles, bool ServeEnded)> SpawnRunAsync(bool foreign)
    {
        var tracked = new List<Process>();
        var savedProof = ServeProof.SpawnOwnerProofOf;
        Process? serve = null;
        try
        {
            var freePort = GetEphemeralLoopbackPort();
            Exception? error = null;
            DaemonHandles? handles = null;
            await using (await TestEnv.AcquireEnvGateAsync())
            {
                using var home = new TempHomeScope("f293-spawnowner");
                using var env = new EnvScope("SSG_DAEMON_PID", "SSG_DAEMON_SOCKET");
                env.Set("SSG_DAEMON_PID", Path.Combine(home.HomeDir, "evald.pid"));
                env.Set("SSG_DAEMON_SOCKET", Path.Combine(home.HomeDir, "evald.sock"));
                ServeProof.SpawnOwnerProofOf = ServeProof.SpawnedServeOwnsPortAsync;
                using var fast = new OwnerProofScope(attempts: 3, delayMs: 1);
                using (new Seams(listeners: _ =>
                    foreign ? new HashSet<int> { Environment.ProcessId }
                    : serve is null ? new HashSet<int>() : new HashSet<int> { serve.Id }))
                {
                    var mgr = new DaemonManager
                    {
                        BundledVersionProbe = _ => "9.9.9",
                        ScanPorts = _ => Task.FromResult(new DaemonManager.ScanResult(null, Array.Empty<int>())),
                        SpawnProcess = (exe, args, e, cwd, label) =>
                        {
                            var p = StartLiveChild(tracked);
                            if (label == "ssg serve") serve = p;
                            return new SpawnResult(true, p, null);
                        },
                        SuperviseChild = _ => true,
                        FindFreePort = () => Task.FromResult<int?>(freePort),
                        WaitForPort = _ => Task.FromResult(true),
                    };
                    try { handles = await mgr.StartAsync("C:/fake/ssg.exe", new Dictionary<string, string>()); }
                    catch (Exception e) { error = e; }
                }
            }
            var ended = serve is not null && serve.WaitForExit(foreign ? 4_000 : 300);
            return (error, handles, ended);
        }
        finally
        {
            ServeProof.SpawnOwnerProofOf = savedProof;
            CleanUp(tracked);
        }
    }

    [Fact]
    public async Task F293_Start_SpawnedServeHoldsThePort_IsUsed()
    {
        var r = await SpawnRunAsync(foreign: false);
        Assert.Null(r.Error);
        Assert.False(r.Handles!.Adopted);
        Assert.False(r.ServeEnded);
    }

    [Fact]
    public async Task F293_Start_ForeignHolderOnThePort_FailsTheStart_AndEndsTheOwnServe()
    {
        var r = await SpawnRunAsync(foreign: true);
        var ex = Assert.IsType<InvalidOperationException>(r.Error);
        Assert.Contains("held by another process", ex.Message);
        Assert.Null(r.Handles);
        Assert.True(r.ServeEnded);
    }

    private static readonly DateTime T0 = new(2026, 1, 1, 0, 0, 0, DateTimeKind.Utc);

    private const int HandlesPort = 5601;

    private sealed record RespawnOutcome(
        bool Spawned, bool ChildAlive, bool Supervised, int? Port, int Attempts, int? Resolved, bool TryResolved,
        int[] Revoked);

    private static RespawnOutcome RespawnRun(string mode, PortRevokeReactor? reactor = null)
    {
        var tracked = new List<Process>();
        var savedProof = ServeProof.SpawnOwnerProofOf;
        var savedAdopt = ServeProof.AdoptRefusalOf;
        try
        {
            using (TestEnv.EnterGate())
            {
                using var home = new TempHomeScope("f293-respawn");
                using var env = new EnvScope("SSG_DAEMON_PID", "SSG_DAEMON_SOCKET");
                env.Set("SSG_DAEMON_PID", Path.Combine(home.HomeDir, "evald.pid"));
                env.Set("SSG_DAEMON_SOCKET", Path.Combine(home.HomeDir, "evald.sock"));
                File.WriteAllText(DaemonManager.ServePidPath(), DeadChildPid().ToString(CultureInfo.InvariantCulture));
                ServeProof.SpawnOwnerProofOf = ServeProof.SpawnedServeOwnsPortAsync;
                using var fast = new OwnerProofScope(attempts: 2, delayMs: 1);
                Process? spawned = null;
                DaemonManager? managerRef = null;
                if (mode == "foreignBefore") ServeProof.AdoptRefusalOf = (_, _, _) => "not our ssg serve";
                if (mode == "stopDuringAdoptProof")
                {
                    ServeProof.AdoptRefusalOf = (_, _, _) =>
                    {
                        managerRef!.StopHealthMonitor();
                        return "not our ssg serve";
                    };
                }
                if (mode == "stopDuringProof")
                {
                    ServeProof.SpawnOwnerProofOf = (_, _) =>
                    {
                        managerRef!.StopHealthMonitor();
                        return Task.FromResult(true);
                    };
                }
                using (new Seams(listeners: _ =>
                    mode == "foreign" && spawned is not null ? new HashSet<int> { Environment.ProcessId }
                    : (mode == "proven" || mode == "foreignBefore" || mode == "stopDuringAdoptProof") ? new HashSet<int> { 4242 }
                    : mode == "owned" && spawned is not null ? new HashSet<int> { spawned.Id }
                    : new HashSet<int>()))
                {
                    LiveDashboardPort.ClearRevoked();
                    var mgr = new DaemonManager
                    {
                        ResolveSsgForRespawn = () => null,
                        SpawnProcess = (exe, args, e, cwd, label) =>
                        {
                            spawned = StartLiveChild(tracked);
                            return new SpawnResult(true, spawned, null);
                        },
                        SuperviseChild = _ => true,
                        Clock = () => T0,
                        ActiveDashboardPort = HandlesPort,
                    };
                    managerRef = mgr;
                    var revoked = new List<int>();
                    mgr.PortRevoked += revoked.Add;
                    if (reactor is not null) mgr.PortRevoked += reactor.OnPortRevoked;
                    mgr.TickHealthMonitor("C:/fake/ssg.exe", new Dictionary<string, string>());
                    var killedExpected = mode == "foreign" || mode == "stopDuringProof";
                    var alive = spawned is not null && !spawned.WaitForExit(killedExpected ? 4_000 : 300);
                    return new RespawnOutcome(
                        spawned is not null,
                        alive,
                        mgr.SupervisedServer is not null,
                        mgr.ActiveDashboardPort,
                        mgr.ServeRespawnState.AttemptCount,
                        LiveDashboardPort.Resolve(HandlesPort),
                        LiveDashboardPort.TryResolve(HandlesPort, out _),
                        revoked.ToArray());
                }
            }
        }
        finally
        {
            ServeProof.SpawnOwnerProofOf = savedProof;
            ServeProof.AdoptRefusalOf = savedAdopt;
            LiveDashboardPort.ClearRevoked();
            LiveDashboardPort.Clear();
            CleanUp(tracked);
        }
    }

    [Fact]
    public void F293R_Respawn_NewServeHoldsThePort_IsSupervised_AndThePortStays()
    {
        var r = RespawnRun("owned");
        Assert.True(r.ChildAlive);
        Assert.True(r.Supervised);
        Assert.Equal(HandlesPort, r.Port);
        Assert.Equal(HandlesPort, r.Resolved);
        Assert.True(r.TryResolved);
    }

    [Fact]
    public void F293R_Respawn_ForeignHolderOnThePort_EndsOurChild_AndNoResolverGivesThePort()
    {
        var r = RespawnRun("foreign");
        Assert.False(r.ChildAlive);
        Assert.False(r.Supervised);
        Assert.Null(r.Port);
        Assert.Null(r.Resolved);
        Assert.False(r.TryResolved);
    }

    [Fact]
    public void F293R_Respawn_NobodyHoldsThePortYet_KeepsTheOldBehavior()
    {
        var r = RespawnRun("unknown");
        Assert.True(r.ChildAlive);
        Assert.True(r.Supervised);
        Assert.Equal(HandlesPort, r.Port);
        Assert.Equal(HandlesPort, r.Resolved);
    }

    [Fact]
    public void F293R2_Respawn_ProvenServeAlreadyHoldsThePort_NoSpawn_NoAttempt_PortStays()
    {
        var r = RespawnRun("proven");
        Assert.False(r.Spawned);
        Assert.Equal(0, r.Attempts);
        Assert.Equal(HandlesPort, r.Port);
        Assert.Equal(HandlesPort, r.Resolved);
        Assert.True(r.TryResolved);
    }

    [Fact]
    public void F293R2_Respawn_ForeignProcessHoldsThePortBeforeTheSpawn_NoSpawn_PortRevoked()
    {
        var r = RespawnRun("foreignBefore");
        Assert.False(r.Spawned);
        Assert.Null(r.Port);
        Assert.Null(r.Resolved);
        Assert.False(r.TryResolved);
        Assert.Equal(new[] { HandlesPort }, r.Revoked);
    }

    [Fact]
    public void F293R3_Respawn_ForeignAfterTheSpawn_RaisesPortRevoked()
    {
        var r = RespawnRun("foreign");
        Assert.Equal(new[] { HandlesPort }, r.Revoked);
    }

    [Fact]
    public void F293R4_Wiring_RevokeOfTheWindowsPort_ReachesTheReactor_LeaveAndRecover()
    {
        var leaves = 0;
        var recoveries = new List<string>();
        var reactor = new PortRevokeReactor(
            runOnUi: a => a(),
            windowSource: () => "http://127.0.0.1:" + HandlesPort.ToString(CultureInfo.InvariantCulture) + "/plugins",
            leaveOrigin: () => leaves++,
            recoverStartup: recoveries.Add);
        var r = RespawnRun("foreignBefore", reactor);
        Assert.Equal(new[] { HandlesPort }, r.Revoked);
        Assert.Equal(1, leaves);
        Assert.Equal(new[] { "port revoked" }, recoveries);
    }

    private const int AdoptedPid = 4242;

    private static (int[] Revoked, int? Port, int? Resolved) AdoptedTick(
        Func<int, long?>? startAfter = null, Func<int, IReadOnlySet<int>>? ownersAfter = null,
        int? pid = AdoptedPid, bool viaMonitor = false, PortRevokeReactor? reactor = null)
    {
        using (TestEnv.EnterGate())
        {
            using var home = new TempHomeScope("f293-adopted-tick");
            using var env = new EnvScope("SSG_DAEMON_PID", "SSG_DAEMON_SOCKET");
            env.Set("SSG_DAEMON_PID", Path.Combine(home.HomeDir, "evald.pid"));
            env.Set("SSG_DAEMON_SOCKET", Path.Combine(home.HomeDir, "evald.sock"));
            try
            {
                LiveDashboardPort.ClearRevoked();
                Func<int, long?> start = _ => Start;
                Func<int, IReadOnlySet<int>> owners = _ => new HashSet<int> { AdoptedPid };
                using (new Seams(listeners: p => owners(p), startMs: p => start(p)))
                {
                    var mgr = new DaemonManager { ActiveDashboardPort = HandlesPort, Clock = () => T0, ResolveSsgForRespawn = () => null };
                    var revoked = new List<int>();
                    mgr.PortRevoked += revoked.Add;
                    if (reactor is not null) mgr.PortRevoked += reactor.OnPortRevoked;
                    mgr.RecordAdopted(pid, HandlesPort);
                    if (startAfter is not null) start = startAfter;
                    if (ownersAfter is not null) owners = ownersAfter;
                    if (viaMonitor) mgr.TickHealthMonitor("C:/fake/ssg.exe", new Dictionary<string, string>());
                    else mgr.TickAdoptedServe();
                    return (revoked.ToArray(), mgr.ActiveDashboardPort, LiveDashboardPort.Resolve(HandlesPort));
                }
            }
            finally
            {
                LiveDashboardPort.ClearRevoked();
                LiveDashboardPort.Clear();
            }
        }
    }

    private static (int[] Revoked, int? Port, int? Resolved, bool Supervised) SupervisedTick(
        Func<int, IReadOnlySet<int>> owners, bool viaMonitor = false, bool childExited = false, PortRevokeReactor? reactor = null)
    {
        var tracked = new List<Process>();
        try
        {
            using (TestEnv.EnterGate())
            {
                using var home = new TempHomeScope("f293-supervised-tick");
                using var env = new EnvScope("SSG_DAEMON_PID", "SSG_DAEMON_SOCKET");
                env.Set("SSG_DAEMON_PID", Path.Combine(home.HomeDir, "evald.pid"));
                env.Set("SSG_DAEMON_SOCKET", Path.Combine(home.HomeDir, "evald.sock"));
                try
                {
                    LiveDashboardPort.ClearRevoked();
                    var child = childExited ? F293ServeOwnershipReproTests.StartExitedChild(tracked) : StartLiveChild(tracked);
                    if (childExited) Assert.True(child.WaitForExit(4_000));
                    using (new Seams(listeners: _ => owners(child.Id)))
                    {
                        var mgr = new DaemonManager
                        {
                            ActiveDashboardPort = HandlesPort,
                            SupervisedServer = child,
                            Clock = () => T0,
                            ResolveSsgForRespawn = () => null,
                        };
                        var revoked = new List<int>();
                        mgr.PortRevoked += revoked.Add;
                        if (reactor is not null) mgr.PortRevoked += reactor.OnPortRevoked;
                        if (viaMonitor) mgr.TickHealthMonitor("C:/fake/ssg.exe", new Dictionary<string, string>());
                        else mgr.TickSupervisedServe();
                        return (revoked.ToArray(), mgr.ActiveDashboardPort, LiveDashboardPort.Resolve(HandlesPort), mgr.SupervisedServer is not null);
                    }
                }
                finally
                {
                    LiveDashboardPort.ClearRevoked();
                    LiveDashboardPort.Clear();
                }
            }
        }
        finally { CleanUp(tracked); }
    }

    [Fact]
    public void F293S_SupervisedServe_StillOwnsThePort_KeepsIt()
    {
        var r = SupervisedTick(pid => new HashSet<int> { pid });
        Assert.Empty(r.Revoked);
        Assert.Equal(HandlesPort, r.Port);
        Assert.Equal(HandlesPort, r.Resolved);
    }

    [Fact]
    public void F293S_SupervisedServe_DrainedAndAForeignProcessHoldsThePort_RevokesIt()
    {
        var r = SupervisedTick(_ => new HashSet<int> { Environment.ProcessId });
        Assert.Equal(new[] { HandlesPort }, r.Revoked);
        Assert.Null(r.Port);
        Assert.Null(r.Resolved);
    }

    [Fact]
    public void F293S_SupervisedServe_NobodyHoldsThePort_IsNotEvidence()
    {
        var r = SupervisedTick(_ => new HashSet<int>());
        Assert.Empty(r.Revoked);
        Assert.Equal(HandlesPort, r.Port);
    }

    [Fact]
    public void F293S_SupervisedServe_ListenerTableUnreadable_IsNotEvidence()
    {
        var r = SupervisedTick(_ => throw new InvalidOperationException("table"));
        Assert.Empty(r.Revoked);
        Assert.Equal(HandlesPort, r.Port);
    }

    [Fact]
    public void F293S_SupervisedServe_ChildAlreadyExited_LeftToTheCrashPath()
    {
        var r = SupervisedTick(_ => new HashSet<int> { Environment.ProcessId }, childExited: true);
        Assert.Empty(r.Revoked);
        Assert.Equal(HandlesPort, r.Port);
    }

    [Fact]
    public void F293S_TheHealthMonitorTick_RunsTheSupervisedCheck_AndTheReactorLeavesAndRecovers()
    {
        var leaves = 0;
        var recoveries = new List<string>();
        var reactor = new PortRevokeReactor(
            runOnUi: a => a(),
            windowSource: () => "http://127.0.0.1:5601/x",
            leaveOrigin: () => leaves++,
            recoverStartup: recoveries.Add);
        var r = SupervisedTick(_ => new HashSet<int> { Environment.ProcessId }, viaMonitor: true, reactor: reactor);
        Assert.Equal(new[] { HandlesPort }, r.Revoked);
        Assert.Null(r.Resolved);
        Assert.Equal(1, leaves);
        Assert.Equal(new[] { "port revoked" }, recoveries);
    }

    [Fact]
    public void F293A_AdoptedServe_Healthy_KeepsThePort()
    {
        var r = AdoptedTick();
        Assert.Empty(r.Revoked);
        Assert.Equal(HandlesPort, r.Port);
        Assert.Equal(HandlesPort, r.Resolved);
    }

    [Fact]
    public void F293A_AdoptedServe_Gone_RevokesThePort_NoResolverGivesIt()
    {
        var r = AdoptedTick(startAfter: _ => null);
        Assert.Equal(new[] { HandlesPort }, r.Revoked);
        Assert.Null(r.Port);
        Assert.Null(r.Resolved);
    }

    [Fact]
    public void F293A_AdoptedServe_PidReused_RevokesThePort()
    {
        var r = AdoptedTick(startAfter: _ => Start + 60_000);
        Assert.Equal(new[] { HandlesPort }, r.Revoked);
        Assert.Null(r.Resolved);
    }

    [Fact]
    public void F293A_AdoptedServe_StartWithinTolerance_IsNotAReuse()
    {
        var r = AdoptedTick(startAfter: _ => Start + ServeProof.StartToleranceMs);
        Assert.Empty(r.Revoked);
    }

    [Fact]
    public void F293A_AdoptedServe_NoLongerHoldsThePort_ForeignHolder_RevokesThePort()
    {
        var r = AdoptedTick(ownersAfter: _ => new HashSet<int> { 7777 });
        Assert.Equal(new[] { HandlesPort }, r.Revoked);
        Assert.Null(r.Resolved);
    }

    [Fact]
    public void F293A_AdoptedServe_NobodyHoldsThePort_RevokesThePort()
    {
        var r = AdoptedTick(ownersAfter: _ => new HashSet<int>());
        Assert.Equal(new[] { HandlesPort }, r.Revoked);
    }

    [Fact]
    public void F293A_AdoptedServe_ListenerTableUnreadable_IsNotEvidence()
    {
        var r = AdoptedTick(ownersAfter: _ => throw new InvalidOperationException("table"));
        Assert.Empty(r.Revoked);
        Assert.Equal(HandlesPort, r.Port);
    }

    [Fact]
    public void F293A_AdoptedServe_UnknownPid_IsNotWatched()
    {
        var r = AdoptedTick(startAfter: _ => null, pid: null);
        Assert.Empty(r.Revoked);
        Assert.Equal(HandlesPort, r.Port);
    }

    [Fact]
    public void F293A_TheHealthMonitorTick_RunsTheAdoptedCheck_AndTheReactorLeavesAndRecovers()
    {
        var leaves = 0;
        var recoveries = new List<string>();
        var reactor = new PortRevokeReactor(
            runOnUi: a => a(),
            windowSource: () => "http://127.0.0.1:5601/x",
            leaveOrigin: () => leaves++,
            recoverStartup: recoveries.Add);
        var r = AdoptedTick(startAfter: _ => null, viaMonitor: true, reactor: reactor);
        Assert.Equal(new[] { HandlesPort }, r.Revoked);
        Assert.Null(r.Resolved);
        Assert.Equal(1, leaves);
        Assert.Equal(new[] { "port revoked" }, recoveries);
    }

    [Fact]
    public async Task F293A_StartAsync_AdoptRecordsThePid_SoTheTickWatchesIt()
    {
        using var fake = new F293ServeOwnershipReproTests.FakeServe("{\"version\":\"9.9.9\",\"pid\":" + AdoptedPid + "}");
        await using (await TestEnv.AcquireEnvGateAsync())
        {
            using var home = new TempHomeScope("f293-adopt-record");
            using var env = new EnvScope("SSG_DAEMON_PID", "SSG_DAEMON_SOCKET");
            env.Set("SSG_DAEMON_PID", Path.Combine(home.HomeDir, "evald.pid"));
            env.Set("SSG_DAEMON_SOCKET", Path.Combine(home.HomeDir, "evald.sock"));
            try
            {
                Func<int, long?> start = _ => Start;
                using (new Seams(listeners: Owners(AdoptedPid), startMs: p => start(p)))
                {
                    var mgr = new DaemonManager
                    {
                        BundledVersionProbe = _ => "9.9.9",
                        ScanPorts = _ => Task.FromResult(new DaemonManager.ScanResult(fake.Port, Array.Empty<int>(), AdoptPid: AdoptedPid)),
                    };
                    var revoked = new List<int>();
                    mgr.PortRevoked += revoked.Add;
                    var handles = await mgr.StartAsync("C:/fake/ssg.exe", new Dictionary<string, string>());
                    Assert.True(handles.Adopted);
                    mgr.TickAdoptedServe();
                    Assert.Empty(revoked);
                    start = _ => null;
                    mgr.TickAdoptedServe();
                    Assert.Equal(new[] { fake.Port }, revoked);
                    Assert.Null(mgr.ActiveDashboardPort);
                }
            }
            finally
            {
                LiveDashboardPort.ClearRevoked();
                LiveDashboardPort.Clear();
            }
        }
    }

    [Fact]
    public void F293R4_Wiring_NoRevoke_ReactorStaysQuiet()
    {
        var leaves = 0;
        var recoveries = new List<string>();
        var reactor = new PortRevokeReactor(
            runOnUi: a => a(), windowSource: () => "http://127.0.0.1:5601/", leaveOrigin: () => leaves++, recoverStartup: recoveries.Add);
        var r = RespawnRun("owned", reactor);
        Assert.Empty(r.Revoked);
        Assert.Equal(0, leaves);
        Assert.Empty(recoveries);
    }

    [Fact]
    public void F293R3_Respawn_NoRevokeEvent_WhenThePortIsFine()
    {
        Assert.Empty(RespawnRun("owned").Revoked);
        Assert.Empty(RespawnRun("proven").Revoked);
    }

    [Fact]
    public void F293R3_Respawn_StopDuringTheAdoptProofOfTheHolder_DoesNotRevokeTheNewSessionsPort()
    {
        var r = RespawnRun("stopDuringAdoptProof");
        Assert.False(r.Spawned);
        Assert.Empty(r.Revoked);
        Assert.Equal(HandlesPort, r.Port);
        Assert.Equal(HandlesPort, r.Resolved);
        Assert.True(r.TryResolved);
    }

    [Fact]
    public void F293R3_Respawn_StopDuringTheOwnerProof_EndsTheChild_AndWritesNoState()
    {
        var r = RespawnRun("stopDuringProof");
        Assert.True(r.Spawned);
        Assert.False(r.ChildAlive);
        Assert.False(r.Supervised);
        Assert.Equal(HandlesPort, r.Port);
    }

    [Fact]
    public void F293R_LiveDashboardPort_Revoke_Resolve_Table()
    {
        try
        {
            LiveDashboardPort.ClearRevoked();
            LiveDashboardPort.Set(5601);
            Assert.Equal(5601, LiveDashboardPort.Resolve(null));
            LiveDashboardPort.Revoke(5601);
            Assert.True(LiveDashboardPort.IsRevoked(5601));
            Assert.False(LiveDashboardPort.TryGet(out _));
            Assert.Null(LiveDashboardPort.Resolve(5601));
            Assert.False(LiveDashboardPort.TryResolve(5601, out var none));
            Assert.Equal(0, none);
            Assert.Equal(5602, LiveDashboardPort.Resolve(5602));
            Assert.True(LiveDashboardPort.TryResolve(5602, out var other));
            Assert.Equal(5602, other);
            LiveDashboardPort.Revoke(0);
            Assert.True(LiveDashboardPort.IsRevoked(5601));
            LiveDashboardPort.ClearRevoked();
            LiveDashboardPort.Clear();
            Assert.False(LiveDashboardPort.IsRevoked(5601));
            Assert.Equal(5601, LiveDashboardPort.Resolve(5601));
        }
        finally
        {
            LiveDashboardPort.ClearRevoked();
            LiveDashboardPort.Clear();
        }
    }

    [Fact]
    public void F293R_ActiveDashboardPort_Publish_LiftsTheRevoke()
    {
        try
        {
            LiveDashboardPort.Revoke(5601);
            var mgr = new DaemonManager { ActiveDashboardPort = 5601 };
            Assert.False(LiveDashboardPort.IsRevoked(5601));
            Assert.Equal(5601, LiveDashboardPort.Resolve(null));
            Assert.NotNull(mgr);
        }
        finally
        {
            LiveDashboardPort.ClearRevoked();
            LiveDashboardPort.Clear();
        }
    }

    [Fact]
    public void F293R_HasForeignHolder_Table()
    {
        using var seams = new Seams(listeners: Owners(77));
        Assert.False(ServeProof.HasForeignHolder(77, 5601));
        using (new Seams(listeners: Owners(88))) Assert.True(ServeProof.HasForeignHolder(77, 5601));
        using (new Seams(listeners: Owners(77, 88))) Assert.False(ServeProof.HasForeignHolder(77, 5601));
        using (new Seams(listeners: Owners())) Assert.False(ServeProof.HasForeignHolder(77, 5601));
        using (new Seams(listeners: _ => throw new InvalidOperationException("table")))
            Assert.False(ServeProof.HasForeignHolder(77, 5601));
    }

    private static async Task<(bool ChildAlive, bool Supervised, int? Port, string? SeenSpawnLabel, int? Resolved, bool TryResolved)>
        RecycleRunAsync(bool foreign, bool stopDuringProof = false)
    {
        var tracked = new List<Process>();
        var savedProof = ServeProof.SpawnOwnerProofOf;
        var port = GetEphemeralLoopbackPort();
        try
        {
            await using (await TestEnv.AcquireEnvGateAsync())
            {
                LiveDashboardPort.ClearRevoked();
                ServeProof.SpawnOwnerProofOf = ServeProof.SpawnedServeOwnsPortAsync;
                DaemonManager? managerRef = null;
                if (stopDuringProof)
                {
                    ServeProof.SpawnOwnerProofOf = (_, _) =>
                    {
                        managerRef!.StopHealthMonitor();
                        return Task.FromResult(true);
                    };
                }
                using var fast = new OwnerProofScope(attempts: 2, delayMs: 1);
                Process? spawned = null;
                using (new Seams(listeners: _ => foreign ? new HashSet<int> { Environment.ProcessId }
                    : spawned is null ? new HashSet<int>() : new HashSet<int> { spawned.Id }))
                {
                    var owned = F293ServeOwnershipReproTests.StartExitedChild(tracked);
                    string? label = null;
                    var probes = 0;
                    var mgr = new DaemonManager
                    {
                        ActiveDashboardPort = port,
                        SupervisedServer = owned,
                        DiscoverReconcileCandidates = () =>
                            new[] { new SsgBinaryResolver.Candidate(SsgBinaryResolver.KindBundled, "C:\\bundled\\ssg.exe") },
                        ReconcileVersionReader = _ => "1.1.8",
                        RequestGracefulShutdown = (_, _) => Task.FromResult(true),
                        WaitForPort = _ => Task.FromResult(true),
                        SpawnProcess = (exe, args, e, cwd, l) =>
                        {
                            label = l;
                            spawned = StartLiveChild(tracked);
                            return new SpawnResult(true, spawned, null);
                        },
                        SuperviseChild = _ => true,
                    };
                    mgr.ProbeServeForReconcile = _ =>
                        Task.FromResult<DaemonManager.ServeInfo?>(
                            new DaemonManager.ServeInfo(probes++ == 0 ? "1.1.6" : "1.1.8", owned.Id));
                    managerRef = mgr;
                    await mgr.TickVersionReconcileAsync(new Dictionary<string, string>());
                    Assert.NotNull(spawned);
                    var ended = spawned!.WaitForExit(foreign || stopDuringProof ? 4_000 : 300);
                    return (!ended, mgr.SupervisedServer is not null, mgr.ActiveDashboardPort, label,
                        LiveDashboardPort.Resolve(port), LiveDashboardPort.TryResolve(port, out _));
                }
            }
        }
        finally
        {
            ServeProof.SpawnOwnerProofOf = savedProof;
            LiveDashboardPort.ClearRevoked();
            LiveDashboardPort.Clear();
            CleanUp(tracked);
        }
    }

    [Fact]
    public async Task F293_Recycle_OwnerProofFails_EndsOurChild_AndNoResolverGivesThePort()
    {
        var r = await RecycleRunAsync(foreign: true);
        Assert.Equal("ssg serve (version-reconcile)", r.SeenSpawnLabel);
        Assert.False(r.ChildAlive);
        Assert.False(r.Supervised);
        Assert.Null(r.Port);
        Assert.Null(r.Resolved);
        Assert.False(r.TryResolved);
    }

    [Fact]
    public async Task F293R3_Recycle_StopDuringTheOwnerProof_EndsTheChild_AndWritesNoState()
    {
        var r = await RecycleRunAsync(foreign: false, stopDuringProof: true);
        Assert.False(r.ChildAlive);
        Assert.False(r.Supervised);
    }

    [Fact]
    public async Task F293_Recycle_OwnerProofPasses_KeepsTheChild_AndThePort()
    {
        var r = await RecycleRunAsync(foreign: false);
        Assert.True(r.ChildAlive);
        Assert.True(r.Supervised);
        Assert.NotNull(r.Port);
    }
}
