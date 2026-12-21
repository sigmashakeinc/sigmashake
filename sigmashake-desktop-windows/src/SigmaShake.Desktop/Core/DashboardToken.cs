using System.Text.RegularExpressions;

namespace SigmaShake.Desktop.Core;

public static class DashboardToken
{
    private static readonly Regex HasToken = new(@"[?&]token=", RegexOptions.Compiled);

    public static string WithDashboardToken(string url, string? token = null)
    {
        token ??= TokenReader.ReadToken();

        if (string.IsNullOrEmpty(token))
        {
            return url;
        }

        if (HasToken.IsMatch(url))
        {
            return url;
        }

        string sep = url.Contains('?') ? "&" : "?";
        return $"{url}{sep}token={Uri.EscapeDataString(token)}";
    }
}
