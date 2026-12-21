using System.Security.Cryptography;
using System.Text;
using System.Text.Json;
using Microsoft.Win32;
using SigmaShake.Desktop.Core;

namespace SigmaShake.Desktop.Integration;

internal static class DuplicateInstallDetector
{
    internal const string ShellExeName = "SigmaShakeDesktop.exe";
    internal const string DisplayName = "SigmaShake Desktop";
    internal const string UninstallSubKey = @"Software\Microsoft\Windows\CurrentVersion\Uninstall";
    internal const string UninstallSubKeyWow = @"Software\WOW6432Node\Microsoft\Windows\CurrentVersion\Uninstall";

    internal const string NoticeId = "duplicate-install";

    internal enum Kind
    {
        InstallerPerUser,
        InstallerPerMachine,
        Package,
        Folder,
        SsgCli,
    }

    internal sealed record Found(string Path, Kind Kind, string Version);

    internal sealed record ArpEntry(bool PerMachine, string InstallLocation, string Version);

    internal sealed record PackageEntry(string Name, string InstallPath, string Version);

    internal sealed record Env(
        string RunningExe,
        IReadOnlyList<ArpEntry> Arp,
        IReadOnlyList<string> KnownFolders,
        IReadOnlyList<PackageEntry> Packages,
        IReadOnlyList<string> PathDirs,
        IReadOnlyList<string> OwnSsgDirs,
        Func<string, bool> FileExists,
        Func<string, string> VersionOf);

    internal static Env DefaultEnv()
    {
        var exe = Environment.ProcessPath ?? "";
        var home = Paths.SigmashakeHome();
        var local = Environment.GetEnvironmentVariable("LOCALAPPDATA") ?? "";
        var ownSsgDirs = new List<string>
        {
            System.IO.Path.Combine(AppContext.BaseDirectory, "binaries"),
            System.IO.Path.Combine(home, "bin"),
        };
        if (local.Length > 0)
        {
            ownSsgDirs.Add(System.IO.Path.Combine(local, "Microsoft", "WindowsApps"));
        }

        var folders = new List<string>();
        if (local.Length > 0)
        {
            folders.Add(System.IO.Path.Combine(local, "Programs", "SigmaShakeDesktop"));
        }

        foreach (var pf in new[]
        {
            Environment.GetEnvironmentVariable("ProgramFiles"),
            Environment.GetEnvironmentVariable("ProgramFiles(x86)"),
        })
        {
            if (!string.IsNullOrEmpty(pf))
            {
                folders.Add(System.IO.Path.Combine(pf, "SigmaShakeDesktop"));
                folders.Add(System.IO.Path.Combine(pf, "SigmaShake", "Desktop"));
            }
        }

        var arp = new List<ArpEntry>();
        arp.AddRange(ReadArp(RegistryHive.CurrentUser(), UninstallSubKey, perMachine: false));
        arp.AddRange(ReadArp(Registry.LocalMachine, UninstallSubKey, perMachine: true));
        arp.AddRange(ReadArp(Registry.LocalMachine, UninstallSubKeyWow, perMachine: true));

        return new Env(
            exe,
            arp,
            folders,
            ReadPackages(),
            (Environment.GetEnvironmentVariable("PATH") ?? "").Split(';', StringSplitOptions.RemoveEmptyEntries),
            ownSsgDirs,
            File.Exists,
            ProductVersionOf);
    }

    internal static IReadOnlyList<ArpEntry> ReadArp(RegistryKey root, string subKey, bool perMachine)
    {
        var result = new List<ArpEntry>();
        try
        {
            using var uninstall = root.OpenSubKey(subKey);
            if (uninstall is null)
            {
                return result;
            }

            foreach (var name in uninstall.GetSubKeyNames())
            {
                try
                {
                    using var entry = uninstall.OpenSubKey(name);
                    if (entry?.GetValue("DisplayName") as string != DisplayName)
                    {
                        continue;
                    }

                    var location = (entry.GetValue("InstallLocation") as string ?? "").Trim().Trim('"');
                    if (location.Length > 0)
                    {
                        result.Add(new ArpEntry(perMachine, location, entry.GetValue("DisplayVersion") as string ?? "?"));
                    }
                }
                catch (Exception e) when (e is System.Security.SecurityException or UnauthorizedAccessException or IOException)
                {
                }
            }
        }
        catch (Exception e) when (e is System.Security.SecurityException or UnauthorizedAccessException or IOException)
        {
            Logging.Log($"duplicate-install: the uninstall key could not be read: {e.Message}");
        }

        return result;
    }

    [System.Diagnostics.CodeAnalysis.ExcludeFromCodeCoverage]
    private static IReadOnlyList<PackageEntry> ReadPackages()
    {
        try
        {
            var manager = new Windows.Management.Deployment.PackageManager();
            return manager.FindPackagesForUser("")
                .Where(p => IsProductPackageName(p.Id.Name))
                .Select(p => new PackageEntry(
                    p.Id.Name,
                    SafeInstalledPath(p),
                    $"{p.Id.Version.Major}.{p.Id.Version.Minor}.{p.Id.Version.Build}"))
                .ToList();
        }
        catch (Exception e)
        {
            Logging.Log($"duplicate-install: the package list could not be read: {e.GetType().Name}");
            return Array.Empty<PackageEntry>();
        }
    }

    [System.Diagnostics.CodeAnalysis.ExcludeFromCodeCoverage]
    private static string SafeInstalledPath(Windows.ApplicationModel.Package package)
    {
        try
        {
            return package.InstalledLocation.Path;
        }
        catch (Exception)
        {
            return "";
        }
    }

    internal static bool IsProductPackageName(string? name) =>
        name is not null
        && name.Contains("SigmaShake", StringComparison.OrdinalIgnoreCase)
        && name.Contains("Desktop", StringComparison.OrdinalIgnoreCase);

    private static string ProductVersionOf(string exe)
    {
        try
        {
            var v = System.Diagnostics.FileVersionInfo.GetVersionInfo(exe).ProductVersion;
            return string.IsNullOrWhiteSpace(v) ? "?" : v.Split('+')[0];
        }
        catch (Exception)
        {
            return "?";
        }
    }

    private static string Normal(string path)
    {
        try
        {
            return System.IO.Path.GetFullPath(path).TrimEnd('\\', '/');
        }
        catch (Exception)
        {
            return path.TrimEnd('\\', '/');
        }
    }

    private static bool Inside(string path, string dir)
    {
        var d = Normal(dir) + "\\";
        return Normal(path).StartsWith(d, StringComparison.OrdinalIgnoreCase);
    }

    internal static IReadOnlyList<Found> Scan(Env env)
    {
        var runningDir = env.RunningExe.Length > 0 ? Normal(System.IO.Path.GetDirectoryName(env.RunningExe) ?? "") : "";
        var seen = new HashSet<string>(StringComparer.OrdinalIgnoreCase);
        var found = new List<Found>();

        void Add(string exe, Kind kind, string version)
        {
            var full = Normal(exe);
            var dir = Normal(System.IO.Path.GetDirectoryName(full) ?? "");
            if (string.Equals(full, Normal(env.RunningExe), StringComparison.OrdinalIgnoreCase)
                || string.Equals(dir, runningDir, StringComparison.OrdinalIgnoreCase)
                || (kind == Kind.Package && env.RunningExe.Length > 0 && Inside(env.RunningExe, dir)))
            {
                return;
            }

            if (seen.Add(full))
            {
                found.Add(new Found(full, kind, version));
            }
        }

        foreach (var entry in env.Arp)
        {
            var exe = System.IO.Path.Combine(entry.InstallLocation, ShellExeName);
            if (env.FileExists(exe))
            {
                Add(exe, entry.PerMachine ? Kind.InstallerPerMachine : Kind.InstallerPerUser, entry.Version);
            }
        }

        foreach (var package in env.Packages)
        {
            if (package.InstallPath.Length == 0)
            {
                continue;
            }

            var exe = System.IO.Path.Combine(package.InstallPath, ShellExeName);
            Add(exe, Kind.Package, package.Version);
        }

        foreach (var folder in env.KnownFolders)
        {
            var exe = System.IO.Path.Combine(folder, ShellExeName);
            if (env.FileExists(exe))
            {
                Add(exe, Kind.Folder, env.VersionOf(exe));
            }
        }

        foreach (var dir in env.PathDirs)
        {
            var clean = dir.Trim().Trim('"');
            if (clean.Length == 0 || env.OwnSsgDirs.Any(own => string.Equals(Normal(own), Normal(clean), StringComparison.OrdinalIgnoreCase)))
            {
                continue;
            }

            var ssg = System.IO.Path.Combine(clean, "ssg.exe");
            if (env.FileExists(ssg))
            {
                Add(ssg, Kind.SsgCli, env.VersionOf(ssg));
            }
        }

        return found.OrderBy(f => f.Kind).ThenBy(f => f.Path, StringComparer.OrdinalIgnoreCase).ToList();
    }

    internal static IReadOnlyList<Found> ScanRunningInstall() => Scan(DefaultEnv());

    private static string KindText(Kind kind) => kind switch
    {
        Kind.InstallerPerUser => "per-user installer",
        Kind.InstallerPerMachine => "per-machine installer",
        Kind.Package => "Store package",
        Kind.Folder => "program folder",
        _ => "separate ssg command",
    };

    internal static string NoticeBody(IReadOnlyList<Found> duplicates)
    {
        var listed = string.Join("; ", duplicates.Select(d => $"v{d.Version} ({KindText(d.Kind)}) at {d.Path}"));
        var plural = duplicates.Count == 1 ? "install" : "installs";
        return $"Found {duplicates.Count} other SigmaShake {plural}: {listed}. "
            + "Running more than one copy at a time can conflict. Remove the extras in Settings, Apps, and keep one.";
    }

    private static string StatePath() => System.IO.Path.Combine(Paths.SigmashakeHome(), "duplicate-install.json");

    internal static string Signature(IReadOnlyList<Found> found)
    {
        var text = string.Join("\n", found.Select(f => $"{f.Kind}|{Normal(f.Path).ToLowerInvariant()}").OrderBy(s => s, StringComparer.Ordinal));
        return Convert.ToHexString(SHA256.HashData(Encoding.UTF8.GetBytes(text)))[..16].ToLowerInvariant();
    }

    internal static bool ShouldNotify(IReadOnlyList<Found> found)
    {
        if (found.Count == 0)
        {
            return false;
        }

        var signature = Signature(found);
        var path = StatePath();
        try
        {
            if (File.Exists(path))
            {
                using var doc = JsonDocument.Parse(File.ReadAllText(path));
                if (doc.RootElement.TryGetProperty("signature", out var s) && s.GetString() == signature)
                {
                    return false;
                }
            }

            Directory.CreateDirectory(System.IO.Path.GetDirectoryName(path)!);
            var temp = path + ".tmp";
            File.WriteAllText(temp, JsonSerializer.Serialize(new { signature }));
            File.Move(temp, path, overwrite: true);
        }
        catch (Exception e) when (e is IOException or UnauthorizedAccessException or JsonException)
        {
            Logging.Log($"duplicate-install: the dedup state failed: {e.Message}");
        }

        return true;
    }

    internal static void Check(
        Func<IReadOnlyList<Found>>? scan = null,
        Action<string>? notify = null,
        Action<string>? log = null)
    {
        log ??= Logging.Log;
        try
        {
            var found = (scan ?? ScanRunningInstall)();
            if (found.Count == 0)
            {
                return;
            }

            var body = NoticeBody(found);
            log("duplicate-install: " + body);
            if (ShouldNotify(found))
            {
                (notify ?? (b => Ui.Toasts.ShowNotification("SigmaShake Desktop", b)))(body);
            }
        }
        catch (Exception e)
        {
            log($"duplicate-install: the check failed: {e.Message}");
        }
    }
}
