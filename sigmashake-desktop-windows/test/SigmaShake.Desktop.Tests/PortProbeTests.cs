using System;
using System.IO;
using System.Net;
using System.Net.Sockets;
using System.Threading;
using System.Threading.Tasks;
using SigmaShake.Desktop.Daemon;
using Xunit;

namespace SigmaShake.Desktop.Tests;

public sealed class PortProbeTests
{

    private static int GetFreeLoopbackPort()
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

    private static HttpListener StartHttpListener(int port, int statusCode)
    {
        var listener = new HttpListener();
        listener.Prefixes.Add($"http://127.0.0.1:{port}/");
        listener.Start();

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
                    ctx.Response.StatusCode = statusCode;
                    ctx.Response.ContentLength64 = 0;
                    ctx.Response.OutputStream.Close();
                }
                catch
                {
                }
            }
        });

        return listener;
    }

    private static void StopHttpListener(HttpListener? listener)
    {
        if (listener is null) return;
        try { listener.Stop(); } catch { }
        try { listener.Close(); } catch { }
    }

    [Fact]
    public void DefaultPorts_IsTheExpectedPreferenceRange()
    {
        Assert.Equal(new[] { 5599, 5600, 5601, 5602, 5603 }, PortProbe.DefaultPorts);
    }

    [Fact]
    public void NoTestFile_UsesTheSharedDefaultPortRange()
    {
        var root = AppContext.BaseDirectory;
        while (root is not null && !File.Exists(Path.Combine(root, "SigmaShakeDesktop.sln")))
        {
            root = Path.GetDirectoryName(root);
        }
        Assert.NotNull(root);

        var forbidden = new[]
        {
            "ScanDefault" + "PortsAsync(",
            "FindFreePort" + "Async()",
            "PortProbe.Default" + "Ports[",
        };
        var testDir = Path.Combine(root!, "test", "SigmaShake.Desktop.Tests");
        var offenders = new System.Collections.Generic.List<string>();
        foreach (var file in Directory.EnumerateFiles(testDir, "*.cs", SearchOption.AllDirectories))
        {
            if (file.Contains(Path.DirectorySeparatorChar + "obj" + Path.DirectorySeparatorChar)
                || file.Contains(Path.DirectorySeparatorChar + "bin" + Path.DirectorySeparatorChar))
            {
                continue;
            }
            var text = File.ReadAllText(file);
            foreach (var call in forbidden)
            {
                if (text.Contains(call, StringComparison.Ordinal))
                {
                    offenders.Add(Path.GetFileName(file) + ": " + call);
                }
            }
        }

        Assert.Empty(offenders);
    }

    [Fact]
    public async Task IsPortBindableAsync_True_ForAFreePort()
    {
        int port = GetFreeLoopbackPort();
        Assert.True(await PortProbe.IsPortBindableAsync(port));
    }

    [Fact]
    public async Task IsPortBindableAsync_False_WhenPortIsHeld()
    {
        int port = GetFreeLoopbackPort();
        var holder = new TcpListener(IPAddress.Loopback, port);
        holder.Start();
        try
        {
            Assert.False(await PortProbe.IsPortBindableAsync(port));
        }
        finally
        {
            holder.Stop();
        }

        Assert.True(await PortProbe.IsPortBindableAsync(port));
    }

    [Fact]
    public async Task IsPortBindableAsync_False_ForOutOfRangePort()
    {
        Assert.False(await PortProbe.IsPortBindableAsync(70000));
    }

    [Fact]
    public async Task FindFreePortAsync_ReturnsTheFirstBindableCandidate()
    {
        int first = GetFreeLoopbackPort();
        int second = GetFreeLoopbackPort();

        int? found = await PortProbe.FindFreePortAsync(new[] { first, second });

        Assert.Equal(first, found);
        Assert.True(await PortProbe.IsPortBindableAsync(found!.Value));
    }

    [Fact]
    public async Task FindFreePortAsync_SkipsHeldPorts_AndReturnsTheNextFree()
    {
        int first = GetFreeLoopbackPort();
        int second = GetFreeLoopbackPort();

        var holder = new TcpListener(IPAddress.Loopback, first);
        holder.Start();
        try
        {
            int? found = await PortProbe.FindFreePortAsync(new[] { first, second });
            Assert.Equal(second, found);
        }
        finally
        {
            holder.Stop();
        }
    }

    [Fact]
    public async Task FindFreePortAsync_AllHeld_ReturnsNull()
    {
        int only = GetFreeLoopbackPort();

        var holder = new TcpListener(IPAddress.Loopback, only);
        holder.Start();
        try
        {
            Assert.Null(await PortProbe.FindFreePortAsync(new[] { only }));
        }
        finally
        {
            holder.Stop();
        }
    }

    [Fact]
    public async Task ProbePortAsync_Down_ForUnboundPort_Fast()
    {
        int port = GetFreeLoopbackPort();

        var sw = System.Diagnostics.Stopwatch.StartNew();
        bool up = await PortProbe.ProbePortAsync(port, timeoutMs: 250);
        sw.Stop();

        Assert.False(up);
        Assert.True(sw.ElapsedMilliseconds < 5000,
            $"probe took {sw.ElapsedMilliseconds}ms");
    }

    [Fact]
    public async Task ProbePortAsync_Up_OnHttp200()
    {
        int port = GetFreeLoopbackPort();
        HttpListener? listener = null;
        try
        {
            listener = StartHttpListener(port, 200);
            Assert.True(await PortProbe.ProbePortAsync(port, timeoutMs: 1000));
        }
        finally
        {
            StopHttpListener(listener);
        }
    }

    [Fact]
    public async Task ProbePortAsync_Up_OnHttp401()
    {
        int port = GetFreeLoopbackPort();
        HttpListener? listener = null;
        try
        {
            listener = StartHttpListener(port, 401);
            Assert.True(await PortProbe.ProbePortAsync(port, timeoutMs: 1000));
        }
        finally
        {
            StopHttpListener(listener);
        }
    }

    [Fact]
    public async Task ProbePortAsync_Down_OnHttp500()
    {
        int port = GetFreeLoopbackPort();
        HttpListener? listener = null;
        try
        {
            listener = StartHttpListener(port, 500);
            Assert.False(await PortProbe.ProbePortAsync(port, timeoutMs: 1000));
        }
        finally
        {
            StopHttpListener(listener);
        }
    }

    [Fact]
    public async Task ProbePortAsync_Down_OnTimeout()
    {
        int port = GetFreeLoopbackPort();
        Assert.False(await PortProbe.ProbePortAsync(port, timeoutMs: 1));
    }

    [Fact]
    public async Task WaitForPortAsync_False_Fast_WhenNeverUp()
    {
        int port = GetFreeLoopbackPort();

        var sw = System.Diagnostics.Stopwatch.StartNew();
        bool up = await PortProbe.WaitForPortAsync(port, attempts: 2);
        sw.Stop();

        Assert.False(up);
        Assert.True(sw.ElapsedMilliseconds < 4000,
            $"wait took {sw.ElapsedMilliseconds}ms");
    }

    [Fact]
    public async Task WaitForPortAsync_ZeroAttempts_ReturnsFalseImmediately()
    {
        int port = GetFreeLoopbackPort();

        var sw = System.Diagnostics.Stopwatch.StartNew();
        bool up = await PortProbe.WaitForPortAsync(port, attempts: 0);
        sw.Stop();

        Assert.False(up);
        Assert.True(sw.ElapsedMilliseconds < 1000,
            $"wait took {sw.ElapsedMilliseconds}ms");
    }

    [Fact]
    public async Task WaitForPortAsync_True_WhenPortIsAlreadyUp()
    {
        int port = GetFreeLoopbackPort();
        HttpListener? listener = null;
        try
        {
            listener = StartHttpListener(port, 200);
            Assert.True(await PortProbe.WaitForPortAsync(port, attempts: 5));
        }
        finally
        {
            StopHttpListener(listener);
        }
    }

    [Fact]
    public async Task WaitForPortAsync_IntervalZero_RunsAllAttempts_NoRealSleeping()
    {
        int port = GetFreeLoopbackPort();

        var sw = System.Diagnostics.Stopwatch.StartNew();
        bool up = await PortProbe.WaitForPortAsync(
            port, attempts: 90, intervalMs: 0, probeTimeoutMs: 1);
        sw.Stop();

        Assert.False(up);
        Assert.True(sw.ElapsedMilliseconds < 8000,
            $"wait took {sw.ElapsedMilliseconds}ms - intervalMs:0 should skip all delays");
    }
}
