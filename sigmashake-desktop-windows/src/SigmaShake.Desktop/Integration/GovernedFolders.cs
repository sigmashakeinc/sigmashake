using System.Diagnostics.CodeAnalysis;
using System.Security.Cryptography;
using System.Text;
using System.Text.Json;
using SigmaShake.Desktop.Core;

namespace SigmaShake.Desktop.Integration;

internal interface IFolderAccessList
{
    void AddOrReplace(string token, string path);

    string? Resolve(string token);
}

internal static class GovernedFolders
{
    private const string TokenPrefix = "ssg-folder-";

    internal static Func<bool> Packaged = () => AppPackage.IsPackaged;

    internal static Func<IFolderAccessList> AccessList = () => new WinRtFolderAccessList();

    internal static string StatePath() => Path.Combine(Paths.SigmashakeHome(), "governed-folder.json");

    internal static string TokenFor(string path)
    {
        var full = Path.GetFullPath(path).TrimEnd('\\', '/').ToLowerInvariant();
        return TokenPrefix + Convert.ToHexString(SHA256.HashData(Encoding.UTF8.GetBytes(full)))[..16].ToLowerInvariant();
    }

    internal static bool Store(string path)
    {
        if (string.IsNullOrWhiteSpace(path) || !Directory.Exists(path))
        {
            return false;
        }

        if (!Packaged())
        {
            return true;
        }

        try
        {
            AccessList().AddOrReplace(TokenFor(path), Path.GetFullPath(path));
            return true;
        }
        catch (Exception e)
        {
            Logging.Log($"governed folder: the access grant failed: {e.GetType().Name}");
            return false;
        }
    }

    internal static bool RecordPrimary(string path)
    {
        if (string.IsNullOrWhiteSpace(path))
        {
            return false;
        }

        try
        {
            var file = StatePath();
            Directory.CreateDirectory(Path.GetDirectoryName(file)!);
            var temp = file + ".tmp";
            File.WriteAllText(temp, JsonSerializer.Serialize(new { primary = Path.GetFullPath(path) }));
            File.Move(temp, file, overwrite: true);
            return true;
        }
        catch (Exception e) when (e is IOException or UnauthorizedAccessException)
        {
            Logging.Log($"governed folder: the primary folder could not be written: {e.Message}");
            return false;
        }
    }

    internal static string? PrimaryGovernedPath()
    {
        string? path;
        try
        {
            var file = StatePath();
            if (!File.Exists(file))
            {
                return null;
            }

            using var doc = JsonDocument.Parse(File.ReadAllText(file));
            path = doc.RootElement.TryGetProperty("primary", out var p) ? p.GetString() : null;
        }
        catch (Exception e) when (e is IOException or UnauthorizedAccessException or JsonException)
        {
            return null;
        }

        if (string.IsNullOrEmpty(path))
        {
            return null;
        }

        return BeginAccess(path) is not null || (!Packaged() && Directory.Exists(path)) ? path : null;
    }

    internal static string? BeginAccess(string path)
    {
        if (string.IsNullOrWhiteSpace(path))
        {
            return null;
        }

        if (!Packaged())
        {
            return Directory.Exists(path) ? Path.GetFullPath(path) : null;
        }

        try
        {
            return AccessList().Resolve(TokenFor(path));
        }
        catch (Exception e)
        {
            Logging.Log($"governed folder: the access list could not be read: {e.GetType().Name}");
            return null;
        }
    }

    internal static string FolderLabel(string? path, string home)
    {
        if (string.IsNullOrEmpty(path))
        {
            return "Folder: ~ (default)";
        }

        var p = path.TrimEnd('\\', '/');
        var h = home.TrimEnd('\\', '/');
        if (string.Equals(p, h, StringComparison.OrdinalIgnoreCase))
        {
            return "Folder: ~";
        }

        if (h.Length > 0 && p.StartsWith(h + "\\", StringComparison.OrdinalIgnoreCase))
        {
            return "Folder: ~" + p[h.Length..];
        }

        return "Folder: " + p;
    }
}

[ExcludeFromCodeCoverage]
internal sealed class WinRtFolderAccessList : IFolderAccessList
{
    public void AddOrReplace(string token, string path)
    {
        Task.Run(async () =>
        {
            var folder = await Windows.Storage.StorageFolder.GetFolderFromPathAsync(path);
            Windows.Storage.AccessCache.StorageApplicationPermissions.FutureAccessList.AddOrReplace(token, folder, path);
        }).GetAwaiter().GetResult();
    }

    public string? Resolve(string token)
    {
        return Task.Run<string?>(async () =>
        {
            var list = Windows.Storage.AccessCache.StorageApplicationPermissions.FutureAccessList;
            if (!list.ContainsItem(token))
            {
                return null;
            }

            var folder = await list.GetFolderAsync(token);
            return folder.Path;
        }).GetAwaiter().GetResult();
    }
}
