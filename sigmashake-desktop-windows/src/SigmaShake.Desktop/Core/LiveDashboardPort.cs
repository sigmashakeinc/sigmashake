namespace SigmaShake.Desktop.Core;

internal static class LiveDashboardPort
{
    private static int _port;

    public static void Set(int port) =>
        Volatile.Write(ref _port, port > 0 ? port : 0);

    public static void Clear() => Volatile.Write(ref _port, 0);

    public static bool TryGet(out int port)
    {
        var p = Volatile.Read(ref _port);
        if (p <= 0 || p == Volatile.Read(ref _revoked))
        {
            port = 0;
            return false;
        }

        port = p;
        return true;
    }

    public static int? Current => TryGet(out var p) ? p : null;

    private static int _revoked;

    public static void Revoke(int port)
    {
        if (port <= 0) return;
        Volatile.Write(ref _revoked, port);
        if (Volatile.Read(ref _port) == port) Clear();
    }

    public static void ClearRevoked() => Volatile.Write(ref _revoked, 0);

    public static bool IsRevoked(int port) => port > 0 && Volatile.Read(ref _revoked) == port;

    public static bool TryResolve(int? handlesPort, out int port)
    {
        if (TryGet(out port) && !IsRevoked(port)) return true;
        if (handlesPort is > 0 and var h && !IsRevoked(h))
        {
            Set(h);
            port = h;
            return true;
        }

        port = 0;
        return false;
    }

    public static int? Resolve(int? handlesPort)
    {
        if (TryGet(out var live) && !IsRevoked(live)) return live;
        return handlesPort is > 0 and var h && !IsRevoked(h) ? h : null;
    }

    public static bool TryBuildLoopbackUrl(string? path, out string url)
    {
        if (!TryGet(out var port))
        {
            url = "";
            return false;
        }

        url = BuildLoopbackUrl(port, path);
        return true;
    }

    public static string BuildLoopbackUrl(int port, string? path)
    {
        if (string.IsNullOrEmpty(path))
        {
            path = "/";
        }
        else if (path[0] != '/')
        {
            path = "/" + path;
        }

        return string.Concat("http://127.0.0.1:", port.ToString(System.Globalization.CultureInfo.InvariantCulture), path);
    }

    public static bool SourceNeedsRemap(string? currentSource, int livePort)
    {
        if (livePort <= 0)
        {
            return false;
        }

        if (string.IsNullOrEmpty(currentSource))
        {
            return false;
        }

        if (!Uri.TryCreate(currentSource, UriKind.Absolute, out var uri))
        {
            return true;
        }

        if (!string.Equals(uri.Scheme, Uri.UriSchemeHttp, StringComparison.OrdinalIgnoreCase))
        {
            return true;
        }

        var host = uri.Host;
        if (!string.Equals(host, "127.0.0.1", StringComparison.OrdinalIgnoreCase)
            && !string.Equals(host, "localhost", StringComparison.OrdinalIgnoreCase))
        {
            return true;
        }

        return uri.Port != livePort;
    }

    public static string RemapSourceUrl(string? currentSource, int livePort)
    {
        var path = "/";
        if (!string.IsNullOrEmpty(currentSource)
            && Uri.TryCreate(currentSource, UriKind.Absolute, out var uri))
        {
            var host = uri.Host;
            if (string.Equals(host, "127.0.0.1", StringComparison.OrdinalIgnoreCase)
                || string.Equals(host, "localhost", StringComparison.OrdinalIgnoreCase))
            {
                var pq = uri.PathAndQuery;
                if (!string.IsNullOrEmpty(pq))
                {
                    path = pq;
                }
            }
        }

        return BuildLoopbackUrl(livePort, path);
    }
}
