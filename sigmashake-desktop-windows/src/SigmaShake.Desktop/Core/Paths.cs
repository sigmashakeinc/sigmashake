namespace SigmaShake.Desktop.Core;

public static class Paths
{
    public static string SigmashakeHome()
    {
        string? fromEnv =
            PickEnv(Environment.GetEnvironmentVariable("SIGMASHAKE_HOME"))
            ?? PickEnv(Environment.GetEnvironmentVariable("SIGMASHAKE_DIR"));
        if (fromEnv is not null)
        {
            return fromEnv;
        }

        return Path.Combine(ResolveHomeDir(), ".sigmashake");
    }

    private static string ResolveHomeDir()
    {
        return PickEnv(Environment.GetEnvironmentVariable("HOME"))
            ?? PickEnv(Environment.GetEnvironmentVariable("USERPROFILE"))
            ?? Environment.GetFolderPath(Environment.SpecialFolder.UserProfile);
    }

    private static string? PickEnv(string? value)
    {
        if (value is null)
        {
            return null;
        }

        string trimmed = value.Trim();
        return trimmed.Length > 0 ? trimmed : null;
    }
}
