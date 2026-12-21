using Microsoft.Win32;

namespace SigmaShake.Desktop.Integration;

public sealed record DeepLinkStatus(
    bool Registered,
    string Method,
    string? Artifact,
    string Message);

public static class DeepLink
{
    private const string Method = "hkcu-classes";
    private const string UrlScheme = "sigmashake";

    private const string SchemeSubKey = @"Software\Classes\" + UrlScheme;
    private const string SchemeKeyDisplay = @"HKCU\Software\Classes\" + UrlScheme;

    private static string ExePath() =>
        Environment.ProcessPath ?? Environment.GetCommandLineArgs()[0];

    public static DeepLinkStatus Status()
    {
        try
        {
            using var root = RegistryHive.CurrentUser().OpenSubKey(SchemeSubKey, writable: false);
            var rootDefault = root?.GetValue(null) as string ?? "";
            using var cmd = RegistryHive.CurrentUser().OpenSubKey(
                SchemeSubKey + @"\shell\open\command", writable: false);
            var cmdDefault = cmd?.GetValue(null) as string;
            var registered = rootDefault.Contains("URL:") && cmdDefault is not null;
            return new DeepLinkStatus(
                Registered: registered,
                Method: Method,
                Artifact: registered ? SchemeKeyDisplay : null,
                Message: registered
                    ? $@"{SchemeKeyDisplay} declares URL: + shell\open\command"
                    : $"{SchemeKeyDisplay} missing (or incomplete)");
        }
        catch (Exception e)
        {
            return new DeepLinkStatus(
                Registered: false,
                Method: Method,
                Artifact: null,
                Message: $"status read failed: {e.Message}");
        }
    }

    public static DeepLinkStatus Register()
    {
        var exe = ExePath();
        try
        {
            using (var root = RegistryHive.CurrentUser().CreateSubKey(SchemeSubKey, writable: true))
            {
                root!.SetValue(null, "URL:SigmaShake Protocol", RegistryValueKind.String);
                root.SetValue("URL Protocol", "", RegistryValueKind.String);
            }
            using (var icon = RegistryHive.CurrentUser().CreateSubKey(
                SchemeSubKey + @"\DefaultIcon", writable: true))
            {
                icon!.SetValue(null, $"{exe},0", RegistryValueKind.String);
            }
            using (var cmd = RegistryHive.CurrentUser().CreateSubKey(
                SchemeSubKey + @"\shell\open\command", writable: true))
            {
                cmd!.SetValue(null, $"\"{exe}\" \"%1\"", RegistryValueKind.String);
            }
            return new DeepLinkStatus(
                Registered: true,
                Method: Method,
                Artifact: SchemeKeyDisplay,
                Message: $"wrote {SchemeKeyDisplay} (handler={exe})");
        }
        catch (Exception e)
        {
            return new DeepLinkStatus(
                Registered: false,
                Method: Method,
                Artifact: SchemeKeyDisplay,
                Message: $"reg add failed: {e.Message}");
        }
    }

    public static DeepLinkStatus Unregister()
    {
        try
        {
            RegistryHive.CurrentUser().DeleteSubKeyTree(SchemeSubKey, throwOnMissingSubKey: false);
            return new DeepLinkStatus(
                Registered: false,
                Method: Method,
                Artifact: SchemeKeyDisplay,
                Message: $"removed {SchemeKeyDisplay}");
        }
        catch (Exception e)
        {
            return new DeepLinkStatus(
                Registered: false,
                Method: Method,
                Artifact: SchemeKeyDisplay,
                Message: $"reg delete: {e.Message}");
        }
    }

    public static DeepLinkStatus EnsureRegistered()
    {
        var current = Status();
        if (current.Registered)
            return current;
        return Register();
    }
}
