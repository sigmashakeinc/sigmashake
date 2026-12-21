using System.Diagnostics;

namespace SigmaShake.Desktop.Core;

internal static class ExternalLauncher
{
    public static bool TryOpenTrusted(string? url, Action<string>? launcher = null)
    {
        if (!UrlPolicy.TryNormalizeTrustedBrowserTarget(url, out var normalized))
        {
            Logging.Log("external-open refused: target is not an allowlisted https sigmashake.com URL");
            return false;
        }

        var launch = launcher ?? new Action<string>(ShellOpen);
        launch(normalized);
        return true;
    }

    public static bool TryOpenWebLink(string? url, Action<string>? launcher = null)
    {
        if (!UrlPolicy.TryNormalizeWebLink(url, out var normalized))
        {
            Logging.Log("external-open refused: renderer link is not a plain http(s) web target");
            return false;
        }

        var launch = launcher ?? new Action<string>(ShellOpen);
        launch(normalized);
        return true;
    }

    private static void ShellOpen(string normalized)
    {
        Process.Start(new ProcessStartInfo { FileName = normalized, UseShellExecute = true });
    }
}
