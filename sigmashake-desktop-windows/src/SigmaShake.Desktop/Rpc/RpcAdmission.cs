namespace SigmaShake.Desktop.Rpc;

internal enum RpcAdmitKind
{
    Admitted,

    Oversized,

    RateLimited,
}

internal static class RpcAdmission
{
    internal static bool IsAllowedOrigin(string? source, string virtualHost)
    {
        if (!Uri.TryCreate(source, UriKind.Absolute, out var uri))
        {
            return false;
        }

        return string.Equals(uri.Host, virtualHost, StringComparison.OrdinalIgnoreCase)
            && string.Equals(uri.Scheme, Uri.UriSchemeHttps, StringComparison.OrdinalIgnoreCase);
    }

    internal static RpcAdmitKind AdmitText(string text, int maxChars, RpcRateLimiter limiter)
    {
        if (text.Length > maxChars)
        {
            return RpcAdmitKind.Oversized;
        }

        return limiter.TryAcquire() ? RpcAdmitKind.Admitted : RpcAdmitKind.RateLimited;
    }
}
