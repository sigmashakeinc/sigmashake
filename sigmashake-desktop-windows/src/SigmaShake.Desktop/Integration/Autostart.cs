using System.Text.Json;
using System.Text.Json.Serialization;
using Microsoft.Win32;
using SigmaShake.Desktop.Core;

namespace SigmaShake.Desktop.Integration;

public enum AutostartResultKind
{
    HkcuRun,
    Unsupported,
}

public sealed record AutostartStatus(
    bool Enabled,
    bool? Preference,
    string Method,
    string? Artifact,
    string Message);

public static class Autostart
{
    private const string Method = "hkcu-run";
    private const string RunSubKey = @"Software\Microsoft\Windows\CurrentVersion\Run";
    private const string RunKeyDisplay = @"HKCU\Software\Microsoft\Windows\CurrentVersion\Run";
    private const string RunValue = "SigmaShakeDesktop";

    private static string Artifact => $@"{RunKeyDisplay}\{RunValue}";

    private sealed class DesktopPrefs
    {
        [JsonPropertyName("autostart")]
        public bool? Autostart { get; set; }

        [JsonPropertyName("autostartNotified")]
        public bool? AutostartNotified { get; set; }

        [JsonPropertyName("notifications")]
        public bool? Notifications { get; set; }

        [JsonPropertyName("gpuAccel")]
        public string? GpuAccel { get; set; }

        [JsonPropertyName("keepTerminalSessionsAfterQuit")]
        public bool? KeepTerminalSessionsAfterQuit { get; set; }

        [JsonPropertyName("ownedServe")]
        public string? OwnedServe { get; set; }

        [JsonPropertyName("ownedDaemon")]
        public string? OwnedDaemon { get; set; }

        [JsonExtensionData]
        public Dictionary<string, JsonElement>? Extra { get; set; }
    }

    private static readonly JsonSerializerOptions JsonOpts = new()
    {
        WriteIndented = true,
        DefaultIgnoreCondition = JsonIgnoreCondition.WhenWritingNull,
    };

    private static string PrefsPath() => Path.Combine(Paths.SigmashakeHome(), "desktop-prefs.json");

    private static DesktopPrefs LoadPrefs()
    {
        var p = PrefsPath();
        if (!File.Exists(p))
            return new DesktopPrefs();
        try
        {
            var parsed = JsonSerializer.Deserialize<DesktopPrefs>(File.ReadAllText(p), JsonOpts);
            return parsed ?? new DesktopPrefs();
        }
        catch
        {
            return new DesktopPrefs();
        }
    }

    private static void SavePrefs(DesktopPrefs next)
    {
        var p = PrefsPath();
        Directory.CreateDirectory(Path.GetDirectoryName(p)!);
        var data = JsonSerializer.Serialize(next, JsonOpts) + "\n";
        var tmp = $"{p}.{Environment.ProcessId}.tmp";
        try
        {
            File.WriteAllText(tmp, data);
            if (File.Exists(p))
                File.Replace(tmp, p, null);
            else
                File.Move(tmp, p);
        }
        catch
        {
            try
            {
                File.WriteAllText(p, data);
            }
            catch
            {
            }
            try
            {
                if (File.Exists(tmp))
                    File.Delete(tmp);
            }
            catch
            {
            }
        }
    }

    private static readonly object PrefsLock = new();

    private static DesktopPrefs PatchPrefs(Action<DesktopPrefs> patch)
    {
        lock (PrefsLock)
        {
            var merged = LoadPrefs();
            patch(merged);
            SavePrefs(merged);
            return merged;
        }
    }

    private static string QuotedExe()
    {
        var exe = Environment.ProcessPath ?? Environment.GetCommandLineArgs()[0];
        return $"\"{exe}\"";
    }

    private static bool TryReadRunValue(out string value)
    {
        value = "";
        try
        {
            using var key = RegistryHive.CurrentUser().OpenSubKey(RunSubKey, writable: false);
            if (key?.GetValue(RunValue) is string v)
            {
                value = v;
                return true;
            }
        }
        catch
        {
        }
        return false;
    }

    public static AutostartStatus Status()
    {
        var prefs = LoadPrefs();
        var enabled = TryReadRunValue(out _);
        return new AutostartStatus(
            Enabled: enabled,
            Preference: prefs.Autostart,
            Method: Method,
            Artifact: enabled ? Artifact : null,
            Message: enabled ? "HKCU Run value present" : "HKCU Run value absent");
    }

    public static AutostartStatus SetEnabled(bool enabled)
    {
        AutostartStatus result = enabled ? EnableWin32() : DisableWin32();
        PatchPrefs(p => p.Autostart = enabled);
        return result;
    }

    private static AutostartStatus EnableWin32()
    {
        var exec = QuotedExe();
        try
        {
            using var key = RegistryHive.CurrentUser().CreateSubKey(RunSubKey, writable: true);
            key!.SetValue(RunValue, exec, RegistryValueKind.String);
            return new AutostartStatus(
                Enabled: true,
                Preference: true,
                Method: Method,
                Artifact: Artifact,
                Message: $"reg add → SigmaShakeDesktop={exec}");
        }
        catch (Exception e)
        {
            return new AutostartStatus(
                Enabled: false,
                Preference: true,
                Method: Method,
                Artifact: null,
                Message: $"reg add failed: {e.Message}");
        }
    }

    private static AutostartStatus DisableWin32()
    {
        try
        {
            using var key = RegistryHive.CurrentUser().OpenSubKey(RunSubKey, writable: true);
            key?.DeleteValue(RunValue, throwOnMissingValue: false);
            return new AutostartStatus(
                Enabled: false,
                Preference: false,
                Method: Method,
                Artifact: Artifact,
                Message: "reg delete OK");
        }
        catch (Exception e)
        {
            return new AutostartStatus(
                Enabled: false,
                Preference: false,
                Method: Method,
                Artifact: Artifact,
                Message: $"reg delete: {e.Message}");
        }
    }

    public static (bool FirstRun, AutostartStatus Status) EnsureFirstRun()
    {
        var prefs = LoadPrefs();
        if (prefs.Autostart.HasValue)
        {
            if (prefs.Autostart.Value && !Status().Enabled)
                return (false, SetEnabled(true));
            return (false, Status());
        }
        return (true, Status());
    }

    public static void MarkNotified() => PatchPrefs(p => p.AutostartNotified = true);

    public static bool AlreadyNotified() => LoadPrefs().AutostartNotified == true;

    internal static bool? ReadNotificationsPref() => LoadPrefs().Notifications;

    internal static void WriteNotificationsPref(bool enabled) =>
        PatchPrefs(p => p.Notifications = enabled);

    internal static string? ReadGpuAccelPref() => LoadPrefs().GpuAccel;

    internal static void WriteGpuAccelPref(string value) =>
        PatchPrefs(p => p.GpuAccel = value);

    internal static bool? ReadKeepSessionsPref() => LoadPrefs().KeepTerminalSessionsAfterQuit;

    internal static void WriteKeepSessionsPref(bool keep) =>
        PatchPrefs(p => p.KeepTerminalSessionsAfterQuit = keep);

    internal static string? ReadOwnedPref(bool serve) =>
        serve ? LoadPrefs().OwnedServe : LoadPrefs().OwnedDaemon;

    internal static void WriteOwnedPref(bool serve, string? value) =>
        PatchPrefs(p =>
        {
            if (serve) p.OwnedServe = value;
            else p.OwnedDaemon = value;
        });
}
