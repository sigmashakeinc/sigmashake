namespace SigmaShake.Desktop.Core;

public static class UrlPolicy
{
    private static readonly string[] InternalHosts =
    {
        "127.0.0.1",
        "localhost",
        "app.sigmashake.local",
    };

    public static bool IsBlankPage(string? url) =>
        string.Equals(url, "about:blank", StringComparison.OrdinalIgnoreCase);

    public static bool IsInternal(string? url)
    {
        if (!Uri.TryCreate(url, UriKind.Absolute, out var uri))
        {
            return false;
        }

        foreach (var host in InternalHosts)
        {
            if (string.Equals(uri.Host, host, StringComparison.OrdinalIgnoreCase))
            {
                return true;
            }
        }

        return false;
    }

    public static bool ShouldOpenExternally(string? url)
    {
        if (!Uri.TryCreate(url, UriKind.Absolute, out var uri))
        {
            return false;
        }

        if (uri.Scheme != Uri.UriSchemeHttp && uri.Scheme != Uri.UriSchemeHttps)
        {
            return false;
        }

        return !IsInternal(url);
    }

    private const string TrustedRootDomain = "sigmashake.com";

    private static readonly string[] RetiredHosts =
    {
        "billing.sigmashake.com",
        "accounts.sigmashake.com",
        "hub.sigmashake.com",
    };

    private static bool IsRetiredHost(string host)
    {
        foreach (var retired in RetiredHosts)
        {
            if (string.Equals(host, retired, StringComparison.OrdinalIgnoreCase)
                || host.EndsWith("." + retired, StringComparison.OrdinalIgnoreCase))
            {
                return true;
            }
        }

        return false;
    }

    public static bool TryNormalizeTrustedBrowserTarget(string? url, out string normalized)
    {
        normalized = "";
        if (!TryHttpsTarget(url, out var uri) || !uri.IsDefaultPort)
        {
            return false;
        }

        var host = uri.Host;
        var trusted = string.Equals(host, TrustedRootDomain, StringComparison.OrdinalIgnoreCase)
            || host.EndsWith("." + TrustedRootDomain, StringComparison.OrdinalIgnoreCase);
        if (!trusted || IsRetiredHost(host))
        {
            return false;
        }

        normalized = uri.AbsoluteUri;
        return true;
    }

    public static bool IsTrustedBrowserTarget(string? url) =>
        TryNormalizeTrustedBrowserTarget(url, out _);

    public static bool IsHttpsWebTarget(string? url) => TryHttpsTarget(url, out _);

    public static bool TryNormalizeWebLink(string? url, out string normalized)
    {
        normalized = "";
        if (string.IsNullOrEmpty(url) || !ShouldOpenExternally(url))
        {
            return false;
        }

        foreach (var ch in url)
        {
            if (char.IsControl(ch) || char.IsWhiteSpace(ch))
            {
                return false;
            }
        }

        if (!Uri.TryCreate(url, UriKind.Absolute, out var uri)
            || !string.IsNullOrEmpty(uri.UserInfo)
            || uri.HostNameType != UriHostNameType.Dns)
        {
            return false;
        }

        normalized = uri.AbsoluteUri;
        return true;
    }

    private static bool TryHttpsTarget(string? url, out Uri uri)
    {
        uri = null!;
        if (string.IsNullOrEmpty(url))
        {
            return false;
        }

        foreach (var ch in url)
        {
            if (char.IsControl(ch) || char.IsWhiteSpace(ch))
            {
                return false;
            }
        }

        if (!Uri.TryCreate(url, UriKind.Absolute, out var parsed))
        {
            return false;
        }

        if (!string.Equals(parsed.Scheme, Uri.UriSchemeHttps, StringComparison.OrdinalIgnoreCase)
            || !string.IsNullOrEmpty(parsed.UserInfo)
            || parsed.HostNameType != UriHostNameType.Dns)
        {
            return false;
        }

        uri = parsed;
        return true;
    }
}
