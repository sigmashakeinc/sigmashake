namespace SigmaShake.Desktop.Core;

public static class SsgBinaryResolver
{
    public const string KindOverride = "override";

    public const string KindStandalone = "standalone";

    public const string KindBundled = "bundled";

    public readonly record struct Candidate(string Kind, string Path);

    public static string StandaloneInstallPath()
    {
        string dir = Environment.GetEnvironmentVariable("LOCALAPPDATA")
            ?? Environment.GetFolderPath(Environment.SpecialFolder.LocalApplicationData);
        return Path.Combine(dir, "Programs", "ssg", SsgPath.SsgBinName);
    }

    public static IReadOnlyList<Candidate> DiscoverCandidates()
    {
        var list = new List<Candidate>();

        string? overridePath = Environment.GetEnvironmentVariable("SSG_BIN");
        if (!string.IsNullOrEmpty(overridePath) && File.Exists(overridePath))
        {
            list.Add(new Candidate(KindOverride, overridePath));
        }

        string standalone = StandaloneInstallPath();
        if (File.Exists(standalone))
        {
            list.Add(new Candidate(KindStandalone, standalone));
        }

        string? bundled = SsgPath.ResolveBundledOrCacheOnly();
        if (bundled is not null)
        {
            list.Add(new Candidate(KindBundled, bundled));
        }

        return list;
    }

    public static Candidate? SelectHighestVersion(
        IReadOnlyList<Candidate> candidates,
        Func<Candidate, string?> versionOf)
    {
        Candidate? best = null;
        string? bestVersion = null;
        foreach (Candidate c in candidates)
        {
            string? v = versionOf(c);
            if (best is null)
            {
                best = c;
                bestVersion = v;
                continue;
            }

            int cmp = SsgVersion.Compare(v, bestVersion);
            bool tieBreaksToOverride =
                cmp == 0 && c.Kind == KindOverride && best.Value.Kind != KindOverride;
            if (cmp > 0 || tieBreaksToOverride)
            {
                best = c;
                bestVersion = v;
            }
        }
        return best;
    }

    private static readonly object CacheGate = new();
    private static readonly Dictionary<string, (DateTime MtimeUtc, string? Version)> VersionCache =
        new(StringComparer.OrdinalIgnoreCase);

    public static string? CachedVersion(string path, Func<string, string?> probe)
    {
        DateTime mtimeUtc;
        try
        {
            mtimeUtc = File.GetLastWriteTimeUtc(path);
            if (!File.Exists(path))
            {
                return probe(path);
            }
        }
        catch
        {
            return probe(path);
        }

        lock (CacheGate)
        {
            if (VersionCache.TryGetValue(path, out (DateTime MtimeUtc, string? Version) entry)
                && entry.MtimeUtc == mtimeUtc)
            {
                return entry.Version;
            }
        }

        string? version = probe(path);
        lock (CacheGate)
        {
            VersionCache[path] = (mtimeUtc, version);
        }
        return version;
    }

    internal static void ClearVersionCacheForTests()
    {
        lock (CacheGate)
        {
            VersionCache.Clear();
        }
    }
}
