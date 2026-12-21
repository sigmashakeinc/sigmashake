namespace SigmaShake.Desktop.Core;

public static class DevToolsPolicy
{
    public const string EnvVar = "SSG_DESKTOP_DEVTOOLS";

    public static bool Allowed(Func<string, string?> getenv, string version, bool packaged)
    {
        if (packaged)
        {
            return false;
        }

        return getenv(EnvVar) == "1" || version.Contains("-dev", StringComparison.Ordinal);
    }

    public static bool AllowedNow() =>
        Allowed(Environment.GetEnvironmentVariable, AppInfo.Version, AppPackage.IsPackaged);
}
