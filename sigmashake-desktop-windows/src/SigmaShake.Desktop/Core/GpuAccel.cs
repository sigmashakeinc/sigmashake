namespace SigmaShake.Desktop.Core;

public static class GpuAccel
{
    public const string EnvVar = "SIGMASHAKE_DESKTOP_GPU_ACCEL";

    public const string DisableArgument = "--disable-gpu";

    public static string Normalize(string? raw)
    {
        var value = (raw ?? "").Trim();
        if (string.Equals(value, "on", StringComparison.OrdinalIgnoreCase))
        {
            return "on";
        }

        return string.Equals(value, "off", StringComparison.OrdinalIgnoreCase) ? "off" : "";
    }

    public static string Resolve(Func<string, string?> getenv, string? persisted)
    {
        var fromEnv = Normalize(getenv(EnvVar));
        return fromEnv.Length > 0 ? fromEnv : Normalize(persisted);
    }

    public static bool IsEnabled(string policy) => policy != "off";

    public static string Toggled(string policy) => IsEnabled(policy) ? "off" : "on";

    public static string? BrowserArguments(Func<string, string?> getenv, string? persisted) =>
        Resolve(getenv, persisted) == "off" ? DisableArgument : null;
}
