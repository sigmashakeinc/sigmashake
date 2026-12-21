using System.Text.RegularExpressions;

namespace SigmaShake.Desktop.Core;

public static class SsgVersion
{
    private static readonly Regex Pattern = new(
        @"^(\d+)\.(\d+)\.(\d+)(?:-([0-9A-Za-z.-]+))?(?:\+([0-9A-Za-z.-]+))?$",
        RegexOptions.Compiled);

    private readonly record struct Parsed(int Major, int Minor, int Patch, string? Prerelease);

    private static Parsed? TryParse(string? raw)
    {
        if (string.IsNullOrWhiteSpace(raw))
        {
            return null;
        }

        Match m = Pattern.Match(raw.Trim());
        if (!m.Success)
        {
            return null;
        }
        if (!int.TryParse(m.Groups[1].Value, out int major)
            || !int.TryParse(m.Groups[2].Value, out int minor)
            || !int.TryParse(m.Groups[3].Value, out int patch))
        {
            return null;
        }

        string? prerelease = m.Groups[4].Success ? m.Groups[4].Value : null;
        return new Parsed(major, minor, patch, prerelease);
    }

    public static bool IsParseable(string? raw) => TryParse(raw) is not null;

    public static int Compare(string? a, string? b)
    {
        if (string.Equals(a, b, StringComparison.Ordinal))
        {
            return 0;
        }

        Parsed? pa = TryParse(a);
        Parsed? pb = TryParse(b);
        if (pa is null && pb is null)
        {
            return 0;
        }
        if (pa is null)
        {
            return -1;
        }
        if (pb is null)
        {
            return 1;
        }

        Parsed va = pa.Value;
        Parsed vb = pb.Value;

        int c = va.Major.CompareTo(vb.Major);
        if (c != 0) return c;
        c = va.Minor.CompareTo(vb.Minor);
        if (c != 0) return c;
        c = va.Patch.CompareTo(vb.Patch);
        if (c != 0) return c;

        if (va.Prerelease is null && vb.Prerelease is null) return 0;
        if (va.Prerelease is null) return 1;
        if (vb.Prerelease is null) return -1;
        return string.CompareOrdinal(va.Prerelease, vb.Prerelease);
    }
}
