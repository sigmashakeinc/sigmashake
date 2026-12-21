using System.Globalization;
using SigmaShake.Desktop.Integration;

namespace SigmaShake.Desktop.Daemon;

internal static class OwnedProcessRecord
{
    internal const string Serve = "serve";
    internal const string Daemon = "daemon";

    internal const long ToleranceMs = 2_000;

    internal static Func<int, DateTime?> StartTimeOf = ProcQuery.ProcessStartTime;

    internal static Func<bool, string?> ReadRaw = Autostart.ReadOwnedPref;

    private static bool IsServe(string kind) => kind == Serve;

    internal static bool Contradicts(string kind, int pid)
    {
        try
        {
            var parts = ReadRaw(IsServe(kind))?.Split(':');
            if (parts is null || parts.Length != 2
                || !int.TryParse(parts[0], NumberStyles.None, CultureInfo.InvariantCulture, out var recordedPid)
                || recordedPid != pid
                || !long.TryParse(parts[1], NumberStyles.None, CultureInfo.InvariantCulture, out _))
            {
                return false;
            }
            return !Matches(kind, pid);
        }
        catch
        {
            return false;
        }
    }

    private static long ToMs(DateTime start) =>
        new DateTimeOffset(start.ToUniversalTime(), TimeSpan.Zero).ToUnixTimeMilliseconds();

    internal static bool Record(string kind, int pid)
    {
        try
        {
            if (pid <= 0 || StartTimeOf(pid) is not { } start) return false;
            Autostart.WriteOwnedPref(
                IsServe(kind),
                string.Create(CultureInfo.InvariantCulture, $"{pid}:{ToMs(start)}"));
            return true;
        }
        catch
        {
            return false;
        }
    }

    internal static bool Matches(string kind, int pid)
    {
        try
        {
            if (pid <= 0) return false;
            var raw = ReadRaw(IsServe(kind));
            if (string.IsNullOrEmpty(raw)) return false;
            var parts = raw.Split(':');
            if (parts.Length != 2
                || !int.TryParse(parts[0], NumberStyles.None, CultureInfo.InvariantCulture, out var recordedPid)
                || !long.TryParse(parts[1], NumberStyles.None, CultureInfo.InvariantCulture, out var recordedMs)
                || recordedPid != pid)
            {
                return false;
            }
            if (StartTimeOf(pid) is not { } live) return false;
            return Math.Abs(ToMs(live) - recordedMs) <= ToleranceMs;
        }
        catch
        {
            return false;
        }
    }
}
