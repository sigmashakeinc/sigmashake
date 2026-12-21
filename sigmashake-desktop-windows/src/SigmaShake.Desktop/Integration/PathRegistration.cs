using System.Runtime.InteropServices;
using System.Text.Json;
using Microsoft.Win32;
using SigmaShake.Desktop.Core;

namespace SigmaShake.Desktop.Integration;

internal static class PathRegistration
{
    internal const string EnvironmentSubKey = "Environment";
    internal const string PathValue = "Path";
    internal const string SsgExe = "ssg.exe";

    internal const string InstallFolderName = "SigmaShakeDesktop";

    internal enum Status
    {
        Registered,

        AlreadyRegistered,

        Unregistered,

        NoConsent,

        NotRegistered,

        OptedOut,

        NoBundledSsg,

        ForeignSsg,

        PackageAliasPresent,

        PackageAliasMissing,

        Failed,
    }

    internal sealed record Result(Status Status, string Dir, bool Changed, string Detail);

    internal sealed record Env(
        string BinariesDir,
        bool Packaged,
        Func<string, string?> ProcessEnv,
        Func<string, bool> FileExists,
        Func<string, bool> DirExists,
        Action Broadcast,
        string StatePath,
        string WindowsAppsDir);

    internal static Env Defaults()
    {
        var local = Environment.GetEnvironmentVariable("LOCALAPPDATA") ?? "";
        return new Env(
            Path.Combine(AppContext.BaseDirectory, "binaries"),
            AppPackage.IsPackaged,
            Environment.GetEnvironmentVariable,
            File.Exists,
            Directory.Exists,
            BroadcastEnvironmentChange,
            Path.Combine(Paths.SigmashakeHome(), "path-registration.json"),
            Path.Combine(local, "Microsoft", "WindowsApps"));
    }

    internal static string Normalize(string entry, Func<string, string?>? env = null)
    {
        var trimmed = entry.Trim().Trim('"').TrimEnd('\\', '/');
        env ??= Environment.GetEnvironmentVariable;
        return System.Text.RegularExpressions.Regex.Replace(
            trimmed, "%([^%]+)%", m => env(m.Groups[1].Value) ?? m.Value).TrimEnd('\\', '/');
    }

    internal static bool SameEntry(string a, string b, Func<string, string?>? env = null) =>
        string.Equals(Normalize(a, env), Normalize(b, env), StringComparison.OrdinalIgnoreCase);

    internal static IReadOnlyList<string> Split(string? path) =>
        (path ?? "").Split(';').Where(p => p.Trim().Length > 0).ToList();

    internal static bool LooksLikeProductBinaries(string entry, Func<string, string?>? env = null)
    {
        var parts = Normalize(entry, env).Split('\\', StringSplitOptions.RemoveEmptyEntries);
        return parts.Length >= 2
            && string.Equals(parts[^1], "binaries", StringComparison.OrdinalIgnoreCase)
            && string.Equals(parts[^2], InstallFolderName, StringComparison.OrdinalIgnoreCase);
    }

    internal static string NextPath(string? current, string dir, Func<string, bool> dirExists, Func<string, string?>? env = null)
    {
        var parts = Split(current).ToList();
        var changed = false;
        for (var i = parts.Count - 1; i >= 0; i--)
        {
            var p = parts[i];
            if (!SameEntry(p, dir, env) && LooksLikeProductBinaries(p, env) && !dirExists(Normalize(p, env)))
            {
                parts.RemoveAt(i);
                changed = true;
            }
        }

        if (!parts.Any(p => SameEntry(p, dir, env)))
        {
            parts.Add(dir);
            changed = true;
        }

        return changed ? string.Join(';', parts) : current ?? "";
    }

    internal static string WithoutEntry(string? current, string dir, Func<string, string?>? env = null) =>
        string.Join(';', Split(current).Where(p => !SameEntry(p, dir, env)));

    internal static string? ForeignSsgBefore(string? processPath, string dir, Func<string, bool> fileExists, Func<string, string?>? env = null)
    {
        foreach (var entry in Split(processPath))
        {
            if (SameEntry(entry, dir, env))
            {
                return null;
            }

            var candidate = Path.Combine(Normalize(entry, env), SsgExe);
            if (fileExists(candidate))
            {
                return candidate;
            }
        }

        return null;
    }

    private static (string? Value, RegistryValueKind Kind) ReadUserPath()
    {
        using var env = RegistryHive.CurrentUser().OpenSubKey(EnvironmentSubKey);
        if (env is null || env.GetValue(PathValue, null, RegistryValueOptions.DoNotExpandEnvironmentNames) is not string value)
        {
            return (null, RegistryValueKind.ExpandString);
        }

        return (value, env.GetValueKind(PathValue));
    }

    private static void WriteUserPath(string value, RegistryValueKind kind)
    {
        using var env = RegistryHive.CurrentUser().CreateSubKey(EnvironmentSubKey, writable: true);
        env.SetValue(PathValue, value, kind == RegistryValueKind.String ? RegistryValueKind.String : RegistryValueKind.ExpandString);
    }

    private static bool? ReadConsent(string statePath)
    {
        try
        {
            if (!File.Exists(statePath))
            {
                return null;
            }

            using var doc = JsonDocument.Parse(File.ReadAllText(statePath));
            return doc.RootElement.TryGetProperty("enabled", out var e) && e.ValueKind is JsonValueKind.True or JsonValueKind.False
                ? e.GetBoolean()
                : null;
        }
        catch (Exception ex) when (ex is IOException or UnauthorizedAccessException or JsonException)
        {
            return null;
        }
    }

    private static void WriteConsent(string statePath, bool enabled)
    {
        try
        {
            Directory.CreateDirectory(Path.GetDirectoryName(statePath)!);
            var temp = statePath + ".tmp";
            File.WriteAllText(temp, JsonSerializer.Serialize(new { enabled }));
            File.Move(temp, statePath, overwrite: true);
        }
        catch (Exception ex) when (ex is IOException or UnauthorizedAccessException)
        {
            Logging.Log($"path-registration: the consent state could not be written: {ex.Message}");
        }
    }

    internal static Result Ensure(Env env, bool explicitRequest = false)
    {
        try
        {
            if (env.Packaged)
            {
                return PackageStatus(env);
            }

            var ssg = Path.Combine(env.BinariesDir, SsgExe);
            if (!env.FileExists(ssg))
            {
                return new Result(Status.NoBundledSsg, env.BinariesDir, false, "the bundle has no binaries\\ssg.exe next to the program");
            }

            var consent = ReadConsent(env.StatePath);
            if (!explicitRequest && consent == false)
            {
                return new Result(Status.OptedOut, env.BinariesDir, false, "the user ran --unregister-path");
            }

            var (current, kind) = ReadUserPath();
            var present = Split(current).Any(p => SameEntry(p, env.BinariesDir, env.ProcessEnv));
            if (!explicitRequest && consent != true && !present)
            {
                return new Result(Status.NoConsent, env.BinariesDir, false, "the command is not registered, and the user did not ask for it");
            }

            if (!present)
            {
                var foreign = ForeignSsgBefore(env.ProcessEnv("PATH"), env.BinariesDir, env.FileExists, env.ProcessEnv);
                if (foreign is not null)
                {
                    return new Result(Status.ForeignSsg, env.BinariesDir, false, $"another ssg.exe is on the PATH: {foreign}");
                }
            }

            var next = NextPath(current, env.BinariesDir, env.DirExists, env.ProcessEnv);
            var changed = !string.Equals(next, current ?? "", StringComparison.Ordinal);
            if (changed)
            {
                WriteUserPath(next, kind);
                env.Broadcast();
            }

            if (consent != true)
            {
                WriteConsent(env.StatePath, true);
            }

            return new Result(
                present ? Status.AlreadyRegistered : Status.Registered,
                env.BinariesDir,
                changed,
                changed ? "the User PATH changed" : "the User PATH has the entry");
        }
        catch (Exception e) when (e is System.Security.SecurityException or UnauthorizedAccessException or IOException or ArgumentException)
        {
            Logging.Log($"path-registration: failed: {e.Message}");
            return new Result(Status.Failed, env.BinariesDir, false, e.Message);
        }
    }

    internal static Result Unregister(Env env)
    {
        try
        {
            if (env.Packaged)
            {
                return PackageStatus(env);
            }

            var (current, kind) = ReadUserPath();
            var next = WithoutEntry(current, env.BinariesDir, env.ProcessEnv);
            var changed = current is not null && !string.Equals(next, current, StringComparison.Ordinal);
            if (changed)
            {
                WriteUserPath(next, kind);
                env.Broadcast();
            }

            WriteConsent(env.StatePath, false);
            return new Result(Status.Unregistered, env.BinariesDir, changed, changed ? "the entry is removed" : "the entry was not there");
        }
        catch (Exception e) when (e is System.Security.SecurityException or UnauthorizedAccessException or IOException or ArgumentException)
        {
            Logging.Log($"path-registration: unregister failed: {e.Message}");
            return new Result(Status.Failed, env.BinariesDir, false, e.Message);
        }
    }

    internal static Result GetStatus(Env env)
    {
        if (env.Packaged)
        {
            return PackageStatus(env);
        }

        try
        {
            var (current, _) = ReadUserPath();
            var present = Split(current).Any(p => SameEntry(p, env.BinariesDir, env.ProcessEnv));
            return new Result(
                present ? Status.AlreadyRegistered : Status.NotRegistered,
                env.BinariesDir,
                false,
                present ? "the User PATH has the entry" : "the User PATH has no entry");
        }
        catch (Exception e) when (e is System.Security.SecurityException or UnauthorizedAccessException or IOException)
        {
            return new Result(Status.Failed, env.BinariesDir, false, e.Message);
        }
    }

    private static Result PackageStatus(Env env)
    {
        var alias = Path.Combine(env.WindowsAppsDir, SsgExe);
        if (!env.FileExists(alias))
        {
            return new Result(Status.PackageAliasMissing, env.WindowsAppsDir, false, $"the execution alias {alias} does not exist. The system creates it when it installs the package.");
        }

        var onPath = Split(env.ProcessEnv("PATH")).Any(p => SameEntry(p, env.WindowsAppsDir, env.ProcessEnv));
        return new Result(
            Status.PackageAliasPresent,
            env.WindowsAppsDir,
            false,
            onPath
                ? "the execution alias exists and its folder is on the PATH"
                : "the execution alias exists. Its folder is not on the PATH of this process.");
    }

    internal const string RegisterFlag = "--register-path";
    internal const string UnregisterFlag = "--unregister-path";
    internal const string StatusFlag = "--path-status";

    internal static int? RunFlag(string[] args, TextWriter output, Env? env = null)
    {
        var flag = args.FirstOrDefault(a =>
            string.Equals(a, RegisterFlag, StringComparison.OrdinalIgnoreCase)
            || string.Equals(a, UnregisterFlag, StringComparison.OrdinalIgnoreCase)
            || string.Equals(a, StatusFlag, StringComparison.OrdinalIgnoreCase));
        if (flag is null)
        {
            return null;
        }

        env ??= Defaults();
        flag = flag.ToLowerInvariant();
        var result = flag switch
        {
            RegisterFlag => Ensure(env, explicitRequest: true),
            UnregisterFlag => Unregister(env),
            _ => GetStatus(env),
        };
        output.WriteLine(JsonSerializer.Serialize(
            new { command = flag.TrimStart('-'), status = result.Status.ToString(), dir = result.Dir, changed = result.Changed, detail = result.Detail },
            new JsonSerializerOptions { WriteIndented = true, Encoder = System.Text.Encodings.Web.JavaScriptEncoder.UnsafeRelaxedJsonEscaping }));
        return result.Status is Status.Failed or Status.NoBundledSsg or Status.ForeignSsg or Status.PackageAliasMissing ? 1 : 0;
    }

    private const uint WmSettingChange = 0x001A;
    private static readonly IntPtr HwndBroadcast = new(0xFFFF);
    private const uint SmtoAbortIfHung = 0x0002;

    [DllImport("user32.dll", CharSet = CharSet.Unicode, SetLastError = true)]
    private static extern IntPtr SendMessageTimeoutW(
        IntPtr hWnd, uint msg, UIntPtr wParam, string lParam, uint flags, uint timeout, out UIntPtr result);

    [System.Diagnostics.CodeAnalysis.ExcludeFromCodeCoverage]
    internal static void BroadcastEnvironmentChange()
    {
        try
        {
            SendMessageTimeoutW(HwndBroadcast, WmSettingChange, UIntPtr.Zero, "Environment", SmtoAbortIfHung, 2000, out _);
        }
        catch (Exception e) when (e is DllNotFoundException or EntryPointNotFoundException)
        {
            Logging.Log($"path-registration: the environment broadcast failed: {e.GetType().Name}");
        }
    }
}
