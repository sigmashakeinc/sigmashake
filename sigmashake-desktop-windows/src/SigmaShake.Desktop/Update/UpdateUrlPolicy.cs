namespace SigmaShake.Desktop.Update;

internal static class UpdateUrlPolicy
{
    internal const string ReleasesHost = "github.com";

    internal const string ReleasesPathPrefix = "/sigmashakeinc/sigmashake/releases/download/desktop-windows-v";

    internal const string ManifestPathPrefix = "/sigmashakeinc/sigmashake/releases/download/updates/";

    internal const string ContentHostSuffix = ".githubusercontent.com";

    internal static bool IsAllowedInstallerUrl(string? url)
    {
        if (!TryParseSafeHttps(url, out var uri))
        {
            return false;
        }

        var path = uri.AbsolutePath;
        if (path.Contains("%2f", StringComparison.OrdinalIgnoreCase)
            || path.Contains("%5c", StringComparison.OrdinalIgnoreCase))
        {
            return false;
        }

        if (string.Equals(uri.Host, ReleasesHost, StringComparison.OrdinalIgnoreCase))
        {
            return path.StartsWith(ReleasesPathPrefix, StringComparison.Ordinal)
                && path.Length > ReleasesPathPrefix.Length;
        }

        return false;
    }

    internal static bool IsAllowedManifestUrl(string? url)
    {
        if (!TryParseSafeHttps(url, out var uri))
        {
            return false;
        }

        var path = uri.AbsolutePath;
        return string.Equals(uri.Host, ReleasesHost, StringComparison.OrdinalIgnoreCase)
            && path.StartsWith(ManifestPathPrefix, StringComparison.Ordinal)
            && path.Length > ManifestPathPrefix.Length
            && !path.Contains("%2f", StringComparison.OrdinalIgnoreCase)
            && !path.Contains("%5c", StringComparison.OrdinalIgnoreCase);
    }

    internal static bool IsAllowedRedirectTarget(Uri? target)
    {
        if (target is null || !target.IsAbsoluteUri)
        {
            return false;
        }

        if (!TryParseSafeHttps(target.OriginalString, out var uri))
        {
            return false;
        }

        var host = uri.Host;
        return string.Equals(host, ReleasesHost, StringComparison.OrdinalIgnoreCase)
            || (host.Length > ContentHostSuffix.Length
                && host.EndsWith(ContentHostSuffix, StringComparison.OrdinalIgnoreCase));
    }

    private static bool TryParseSafeHttps(string? url, out Uri uri)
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
            || !parsed.IsDefaultPort)
        {
            return false;
        }

        uri = parsed;
        return true;
    }
}
