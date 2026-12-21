using Microsoft.Web.WebView2.Core;
using Ssfw;

namespace SigmaShake.Desktop.Core;

internal static class NativePage
{
    internal static bool IsConnectionFailure(CoreWebView2WebErrorStatus status) => status is
        CoreWebView2WebErrorStatus.CannotConnect
        or CoreWebView2WebErrorStatus.ConnectionAborted
        or CoreWebView2WebErrorStatus.ConnectionReset
        or CoreWebView2WebErrorStatus.Disconnected
        or CoreWebView2WebErrorStatus.ServerUnreachable
        or CoreWebView2WebErrorStatus.Timeout
        or CoreWebView2WebErrorStatus.HostNameNotResolved;

    internal static bool IsServeDownFailure(bool isSuccess, CoreWebView2WebErrorStatus status, string? source)
    {
        if (isSuccess || !IsConnectionFailure(status))
        {
            return false;
        }

        if (DashboardOriginPolicy.LoopbackPort(source) is not { } port || LiveDashboardPort.IsRevoked(port))
        {
            return false;
        }

        return !LiveDashboardPort.TryGet(out var live) || live == port;
    }

    internal static int PortForPage(string? failedSource)
    {
        if (LiveDashboardPort.TryGet(out var live))
        {
            return live;
        }

        var port = DashboardOriginPolicy.LoopbackPort(failedSource) ?? 0;
        return LiveDashboardPort.IsRevoked(port) ? 0 : port;
    }

    internal static string ServeDownPage(string? failedSource) =>
        SsfwShell.ErrorPage(SsfwShell.PageServeDown, PortForPage(failedSource));

    internal static bool IsDataHtml(string? url) =>
        url is not null && url.StartsWith("data:text/html", StringComparison.OrdinalIgnoreCase);

    internal static bool IsReloadLink(string? url)
    {
        if (DashboardOriginPolicy.LoopbackPort(url) is null)
        {
            return false;
        }

        return !(Uri.TryCreate(url, UriKind.Absolute, out var uri)
            && uri.Query.Contains("token=", StringComparison.Ordinal));
    }

    internal readonly record struct NativePagePlan(bool CancelPending, bool ShowNow, string? HandedToRebuild);

    internal static NativePagePlan PlanNativePage(bool recreatePending, string html) =>
        recreatePending ? new NativePagePlan(false, false, html) : new NativePagePlan(true, true, null);

    internal static bool FoldIntoRebuild(bool recreatePending) => recreatePending;

    internal static (bool Allow, bool ArmedAfter) LockDecision(bool armed, string? uri) =>
        (armed && IsDataHtml(uri), false);

    internal readonly record struct ReloadLinkResult(bool Cancel, string? NavigateUrl, bool ShownAfter);

    internal static ReloadLinkResult ReloadLinkAction(bool shown, string? uri)
    {
        if (!shown || IsDataHtml(uri))
        {
            return new ReloadLinkResult(false, null, shown);
        }

        if (!IsReloadLink(uri))
        {
            return new ReloadLinkResult(false, null, false);
        }

        var decision = DashboardOriginPolicy.DecideReload(uri);
        return decision.Action == DashboardReloadAction.Navigate
            ? new ReloadLinkResult(true, decision.Url, false)
            : new ReloadLinkResult(true, null, shown);
    }
}
