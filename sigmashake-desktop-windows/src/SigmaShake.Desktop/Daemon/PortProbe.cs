using System.Net;
using System.Net.Http;
using System.Net.Sockets;

namespace SigmaShake.Desktop.Daemon;

public static class PortProbe
{
    public static readonly int[] DefaultPorts = { 5599, 5600, 5601, 5602, 5603 };

    private static readonly HttpClient Http = new(new SocketsHttpHandler
    {
        AllowAutoRedirect = false,
        PooledConnectionLifetime = TimeSpan.FromSeconds(2),
    })
    {
        Timeout = Timeout.InfiniteTimeSpan,
    };

    public static async Task<bool> ProbePortAsync(int port, int timeoutMs = 250)
    {
        using var cts = new CancellationTokenSource(timeoutMs);
        try
        {
            using var res = await Http.GetAsync(
                $"http://127.0.0.1:{port}/healthz",
                HttpCompletionOption.ResponseHeadersRead,
                cts.Token).ConfigureAwait(false);
            return res.IsSuccessStatusCode || (int)res.StatusCode == 401;
        }
        catch
        {
            return false;
        }
    }

    public static async Task<bool> WaitForPortAsync(
        int port, int attempts = 60, int intervalMs = 200, int probeTimeoutMs = 250)
    {
        for (int i = 0; i < attempts; i++)
        {
            if (await ProbePortAsync(port, probeTimeoutMs).ConfigureAwait(false)) return true;
            if (intervalMs > 0) await Task.Delay(intervalMs).ConfigureAwait(false);
        }
        return false;
    }

    public static Task<bool> IsPortBindableAsync(int port)
    {
        TcpListener? listener = null;
        try
        {
            listener = new TcpListener(IPAddress.Loopback, port);
            listener.Start();
            return Task.FromResult(true);
        }
        catch
        {
            return Task.FromResult(false);
        }
        finally
        {
            try { listener?.Stop(); } catch { }
        }
    }

    public static Task<int?> FindFreePortAsync() => FindFreePortAsync(DefaultPorts);

    internal static async Task<int?> FindFreePortAsync(IEnumerable<int> candidates)
    {
        foreach (var p in candidates)
        {
            if (await IsPortBindableAsync(p).ConfigureAwait(false)) return p;
        }
        return null;
    }
}
