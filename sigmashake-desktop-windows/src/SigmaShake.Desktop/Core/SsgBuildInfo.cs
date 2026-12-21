using System;
using System.Collections.Generic;
using System.Diagnostics;
using System.IO;
using System.Text.Json;

namespace SigmaShake.Desktop.Core;

public readonly record struct SsgBuildInfo(string? Version, string? Commit, long CommitUnix)
{
    public static readonly SsgBuildInfo Unknown = new(null, null, 0);

    public const string AllowDowngradeEnv = "SSG_ALLOW_DOWNGRADE";

    public static SsgBuildInfo Parse(string? output)
    {
        if (string.IsNullOrWhiteSpace(output)) return Unknown;
        foreach (string raw in output.Split('\n'))
        {
            string line = raw.Trim();
            if (line.Length == 0 || line[0] != '{') continue;
            try
            {
                using JsonDocument doc = JsonDocument.Parse(line);
                JsonElement root = doc.RootElement;
                if (root.ValueKind != JsonValueKind.Object) continue;
                string? version = StringProp(root, "version");
                string? commit = StringProp(root, "commit");
                long unix = 0;
                if (root.TryGetProperty("commitUnix", out JsonElement u))
                {
                    if (u.ValueKind == JsonValueKind.Number && u.TryGetInt64(out long n)) unix = n;
                    else if (u.ValueKind == JsonValueKind.String && long.TryParse(u.GetString(), out long s)) unix = s;
                }
                return new SsgBuildInfo(version, commit, unix > 0 ? unix : 0);
            }
            catch (JsonException)
            {
            }
        }
        return Unknown;
    }

    private static string? StringProp(JsonElement root, string name) =>
        root.TryGetProperty(name, out JsonElement e) && e.ValueKind == JsonValueKind.String ? e.GetString() : null;

    public static bool RefusesDowngrade(long liveCommitUnix, long targetCommitUnix)
    {
        if (liveCommitUnix <= 0) return false;
        if (targetCommitUnix <= 0) return true;
        return targetCommitUnix < liveCommitUnix;
    }

    public static SsgBuildInfo Probe(string ssgPath)
    {
        try
        {
            var psi = new ProcessStartInfo
            {
                FileName = ssgPath,
                UseShellExecute = false,
                CreateNoWindow = true,
                RedirectStandardOutput = true,
                RedirectStandardError = true,
            };
            psi.ArgumentList.Add("--build-info");

            using Process? proc = Process.Start(psi);
            if (proc is null) return Unknown;

            var stderrTask = proc.StandardError.ReadToEndAsync();
            string stdout = proc.StandardOutput.ReadToEnd();
            if (!proc.WaitForExit(5000))
            {
                try { proc.Kill(entireProcessTree: true); } catch { }
                return Unknown;
            }
            _ = stderrTask;
            return proc.ExitCode == 0 ? Parse(stdout) : Unknown;
        }
        catch
        {
            return Unknown;
        }
    }

    private static readonly object CacheGate = new();
    private static readonly Dictionary<string, (DateTime MtimeUtc, long Length, SsgBuildInfo Info)> Cache =
        new(StringComparer.OrdinalIgnoreCase);

    public static SsgBuildInfo Cached(string path, Func<string, SsgBuildInfo> probe)
    {
        DateTime mtimeUtc;
        long length;
        try
        {
            var fi = new FileInfo(path);
            if (!fi.Exists) return probe(path);
            mtimeUtc = fi.LastWriteTimeUtc;
            length = fi.Length;
        }
        catch
        {
            return probe(path);
        }

        lock (CacheGate)
        {
            if (Cache.TryGetValue(path, out var e) && e.MtimeUtc == mtimeUtc && e.Length == length)
            {
                return e.Info;
            }
        }

        SsgBuildInfo info = probe(path);
        lock (CacheGate)
        {
            Cache[path] = (mtimeUtc, length, info);
        }
        return info;
    }

    internal static void ClearCacheForTests()
    {
        lock (CacheGate) { Cache.Clear(); }
    }
}
