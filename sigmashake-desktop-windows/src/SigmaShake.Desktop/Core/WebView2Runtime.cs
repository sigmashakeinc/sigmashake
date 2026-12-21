namespace SigmaShake.Desktop.Core;

public static class WebView2Runtime
{
    public const string BootstrapperUrl =
        "https://go.microsoft.com/fwlink/partnerlink/674723/bootstrapper";

    public static readonly string MissingRuntimeMessage = string.Join(
        "\n",
        "SigmaShake Desktop needs the Microsoft Edge WebView2 runtime, which is",
        "not installed on this PC. It is preinstalled on Windows 11, but some",
        "Windows 10 systems do not include it.",
        "",
        "Install the WebView2 Evergreen runtime from Microsoft, then start",
        "SigmaShake Desktop again:",
        "",
        BootstrapperUrl);

    public static bool IsRuntimeMissing(Exception? error)
    {
        var depth = 0;
        for (var current = error; current is not null && depth < 8; current = current.InnerException, depth++)
        {
            if (Matches(current))
            {
                return true;
            }

            if (current is AggregateException agg)
            {
                foreach (var inner in agg.InnerExceptions)
                {
                    if (IsRuntimeMissing(inner))
                    {
                        return true;
                    }
                }
            }
        }

        return false;
    }

    private static bool Matches(Exception e)
    {
        if (string.Equals(e.GetType().Name, "WebView2RuntimeNotFoundException", StringComparison.Ordinal))
        {
            return true;
        }

        if (e is FileNotFoundException fnf &&
            (fnf.Message.Contains("WebView2", StringComparison.OrdinalIgnoreCase) ||
             (fnf.FileName?.Contains("WebView2", StringComparison.OrdinalIgnoreCase) ?? false)))
        {
            return true;
        }

        if (e is DllNotFoundException dll &&
            dll.Message.Contains("WebView2Loader", StringComparison.OrdinalIgnoreCase))
        {
            return true;
        }

        return false;
    }
}
