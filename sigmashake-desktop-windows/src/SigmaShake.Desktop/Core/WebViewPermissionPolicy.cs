using Microsoft.Web.WebView2.Core;

namespace SigmaShake.Desktop.Core;

internal static class WebViewPermissionPolicy
{
    public static CoreWebView2PermissionState Decide(
        CoreWebView2PermissionKind kind,
        Uri? requestUri,
        int dashboardPort,
        bool storeLane = false)
    {
        switch (kind)
        {
            case CoreWebView2PermissionKind.Notifications:
                return IsLocalDashboardOrigin(requestUri, dashboardPort)
                    ? CoreWebView2PermissionState.Allow
                    : CoreWebView2PermissionState.Default;

            case CoreWebView2PermissionKind.Microphone:
                return !storeLane && IsExactDashboardOrigin(requestUri, dashboardPort)
                    ? CoreWebView2PermissionState.Allow
                    : CoreWebView2PermissionState.Deny;

            case CoreWebView2PermissionKind.Camera:
                return CoreWebView2PermissionState.Deny;

            default:
                return CoreWebView2PermissionState.Default;
        }
    }

    internal static bool IsExactDashboardOrigin(Uri? uri, int dashboardPort) =>
        uri is not null
        && string.Equals(uri.Scheme, Uri.UriSchemeHttp, StringComparison.OrdinalIgnoreCase)
        && string.Equals(uri.Host, "127.0.0.1", StringComparison.OrdinalIgnoreCase)
        && uri.Port == dashboardPort;

    internal static bool IsLocalDashboardOrigin(Uri? uri, int dashboardPort)
    {
        if (uri is null)
        {
            return false;
        }

        if (!string.Equals(uri.Scheme, Uri.UriSchemeHttp, StringComparison.OrdinalIgnoreCase))
        {
            return false;
        }

        var host = uri.Host;
        if (!string.Equals(host, "127.0.0.1", StringComparison.OrdinalIgnoreCase)
            && !string.Equals(host, "localhost", StringComparison.OrdinalIgnoreCase))
        {
            return false;
        }

        return uri.Port == dashboardPort;
    }
}
