namespace SigmaShake.Desktop.Rpc;

internal sealed class PendingNavigation
{
    internal const int MaxLength = 2048;

    private readonly object _gate = new();
    private string? _url;

    internal static bool IsAcceptable(string? url)
    {
        if (string.IsNullOrEmpty(url) || url.Length > MaxLength || url.Any(c => char.IsControl(c) || char.IsWhiteSpace(c)))
        {
            return false;
        }

        if (url[0] == '/')
        {
            return !url.StartsWith("//", StringComparison.Ordinal) && !url.StartsWith("/\\", StringComparison.Ordinal);
        }

        return Uri.TryCreate(url, UriKind.Absolute, out var uri)
            && uri.Scheme == Uri.UriSchemeHttp
            && uri.Host == "127.0.0.1"
            && !uri.IsDefaultPort
            && uri.UserInfo.Length == 0;
    }

    public bool Queue(string? url)
    {
        if (!IsAcceptable(url))
        {
            Core.Logging.Log($"pendingNavigation: refused a url (length={url?.Length ?? 0})");
            return false;
        }

        lock (_gate)
        {
            _url = url;
        }

        return true;
    }

    internal const string DashboardRoot = "/";

    internal string ResolveDashboardPath(string requested)
    {
        if (!string.IsNullOrEmpty(requested))
        {
            return requested;
        }

        var taken = Take();
        return taken.StartsWith('/') ? taken : "";
    }

    public string Take()
    {
        lock (_gate)
        {
            var taken = _url ?? "";
            _url = null;
            return taken;
        }
    }
}
