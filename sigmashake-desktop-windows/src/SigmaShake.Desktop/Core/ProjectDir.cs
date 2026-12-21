namespace SigmaShake.Desktop.Core;

public static class ProjectDir
{
    public static string Resolve()
    {
        var home =
            Environment.GetEnvironmentVariable("HOME")
            ?? Environment.GetEnvironmentVariable("USERPROFILE")
            ?? Environment.GetFolderPath(Environment.SpecialFolder.UserProfile);
        try
        {
            var cwd = Directory.GetCurrentDirectory();
            if (string.IsNullOrEmpty(cwd) || cwd == "/" || cwd == home) return home;
            if (!cwd.StartsWith(home, StringComparison.OrdinalIgnoreCase)) return home;
            var tail = cwd[home.Length..].Replace('\\', '/').ToLowerInvariant();
            string[] systemPrefixes =
                { "/appdata/", "/library/", "/.cache/", "/.local/", "/onedrive/" };
            if (systemPrefixes.Any(p => tail.StartsWith(p, StringComparison.Ordinal))) return home;
            return cwd;
        }
        catch
        {
        }
        return home;
    }
}
