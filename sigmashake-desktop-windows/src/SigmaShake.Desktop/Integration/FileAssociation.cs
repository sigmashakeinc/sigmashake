using Microsoft.Win32;
using SigmaShake.Desktop.Core;

namespace SigmaShake.Desktop.Integration;

public sealed record FileAssociationStatus(
    bool Registered,
    string Method,
    string Message);

public static class FileAssociation
{
    private const string Method = "hkcu-classes";
    private const string ProgId = "SigmaShake.Rules";
    private const string Ext = ".rules";

    private const string ExtSubKey = @"Software\Classes\" + Ext;
    private const string ProgSubKey = @"Software\Classes\" + ProgId;
    private const string ExtKeyDisplay = @"HKCU\Software\Classes\" + Ext;
    private const string ProgKeyDisplay = @"HKCU\Software\Classes\" + ProgId;

    private static string ExePath() =>
        Environment.ProcessPath ?? Environment.GetCommandLineArgs()[0];

    internal static FileAssociationStatus StatusWin32()
    {
        try
        {
            using var ext = RegistryHive.CurrentUser().OpenSubKey(ExtSubKey, writable: false);
            var extDefault = ext?.GetValue(null) as string ?? "";
            using var cmd = RegistryHive.CurrentUser().OpenSubKey(
                ProgSubKey + @"\shell\open\command", writable: false);
            var cmdDefault = cmd?.GetValue(null) as string;
            var registered = extDefault.Contains(ProgId) && cmdDefault is not null;
            return new FileAssociationStatus(
                Registered: registered,
                Method: Method,
                Message: registered
                    ? $@"{ExtKeyDisplay} maps to {ProgId}; shell\open\command set"
                    : $"{ExtKeyDisplay} not registered (or stale ProgID)");
        }
        catch (Exception e)
        {
            return new FileAssociationStatus(
                Registered: false,
                Method: Method,
                Message: $"status read failed: {e.Message}");
        }
    }

    internal static FileAssociationStatus RegisterWin32()
    {
        var exe = ExePath();
        try
        {
            using (var prog = RegistryHive.CurrentUser().CreateSubKey(ProgSubKey, writable: true))
            {
                prog!.SetValue(null, "SigmaShake Rule", RegistryValueKind.String);
                prog.SetValue("FriendlyTypeName", "SigmaShake Rule", RegistryValueKind.String);
            }
            using (var icon = RegistryHive.CurrentUser().CreateSubKey(
                ProgSubKey + @"\DefaultIcon", writable: true))
            {
                icon!.SetValue(null, $"{exe},0", RegistryValueKind.String);
            }
            using (var cmd = RegistryHive.CurrentUser().CreateSubKey(
                ProgSubKey + @"\shell\open\command", writable: true))
            {
                cmd!.SetValue(null, $"\"{exe}\" \"%1\"", RegistryValueKind.String);
            }
            using (var ext = RegistryHive.CurrentUser().CreateSubKey(ExtSubKey, writable: true))
            {
                ext!.SetValue(null, ProgId, RegistryValueKind.String);
            }
            return new FileAssociationStatus(
                Registered: true,
                Method: Method,
                Message: $"{ExtKeyDisplay} → {ProgId} → \"{exe}\" %1");
        }
        catch (Exception e)
        {
            return new FileAssociationStatus(
                Registered: false,
                Method: Method,
                Message: $"reg add failed: {e.Message}");
        }
    }

    public static FileAssociationStatus EnsureRegistered()
    {
        try
        {
            var current = StatusWin32();
            if (current.Registered)
                return current;
            return RegisterWin32();
        }
        catch (Exception e)
        {
            Logging.Log($"[file-association] ensureRegistered failed: {e.Message}");
            return new FileAssociationStatus(
                Registered: false,
                Method: Method,
                Message: $"file association registration failed: {e.Message}");
        }
    }
}
