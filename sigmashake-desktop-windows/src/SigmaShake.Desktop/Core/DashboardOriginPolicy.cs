namespace SigmaShake.Desktop.Core;

internal enum DashboardReloadAction
{
    ReloadPlain,

    Navigate,

    Leave,
}

internal readonly record struct DashboardReload(DashboardReloadAction Action, string? Url);

internal static class DashboardOriginPolicy
{
    internal const string BlankUrl = "about:blank";

    internal const string ReconnectingText = "Reconnecting to the SigmaShake engine...";

    internal static int? LoopbackPort(string? url)
    {
        if (!Uri.TryCreate(url, UriKind.Absolute, out var uri)) return null;
        if (!string.Equals(uri.Scheme, Uri.UriSchemeHttp, StringComparison.OrdinalIgnoreCase)) return null;
        if (!string.Equals(uri.Host, "127.0.0.1", StringComparison.OrdinalIgnoreCase)
            && !string.Equals(uri.Host, "localhost", StringComparison.OrdinalIgnoreCase)) return null;
        return uri.Port > 0 ? uri.Port : null;
    }

    internal static bool MayCarryToken(string? url) =>
        LoopbackPort(url) is { } port && LiveDashboardPort.TryGet(out var live) && live == port;

    internal static DashboardReload DecideReload(string? source)
    {
        if (string.IsNullOrEmpty(source) || LoopbackPort(source) is not { } sourcePort)
        {
            return new DashboardReload(DashboardReloadAction.ReloadPlain, null);
        }

        if (!LiveDashboardPort.TryGet(out var live))
        {
            return new DashboardReload(DashboardReloadAction.Leave, null);
        }

        return sourcePort == live
            ? new DashboardReload(DashboardReloadAction.Navigate, source)
            : new DashboardReload(DashboardReloadAction.Navigate, LiveDashboardPort.RemapSourceUrl(source, live));
    }

    internal static bool MustLeave(string? source, int revokedPort) =>
        revokedPort > 0 && LoopbackPort(source) == revokedPort;
}
