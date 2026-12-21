using SigmaShake.Desktop.Core;
using SigmaShake.Desktop.Integration;

namespace SigmaShake.Desktop.Rpc;

internal sealed class TermsSession
{
    internal const string CurrentVersion = "2026-06-13";

    internal const int MaxVersionLength = 64;

    internal const string ErrNotAccepted = "Apache-2.0 terms not accepted. Tick the checkbox and try again.";

    internal const string ErrBadVersion = "The version of the Apache-2.0 terms is not valid.";
    internal const string ErrNotSaved = "The acceptance could not be saved.";

    private int _accepted;

    internal static TermsSession Shared { get; } = new();

    public bool Accepted => Volatile.Read(ref _accepted) == 1;

    public (bool Ok, string? Error) Record(string? version, DateTimeOffset? now = null)
    {
        var trimmed = (version ?? "").Trim();
        if (trimmed.Length == 0 || trimmed.Length > MaxVersionLength || trimmed.Any(char.IsControl))
        {
            return (false, ErrBadVersion);
        }

        var stamp = (now ?? DateTimeOffset.UtcNow).UtcDateTime.ToString("yyyy-MM-dd'T'HH:mm:ss'Z'", System.Globalization.CultureInfo.InvariantCulture);
        WizardState.Save(s =>
        {
            s.TermsAccepted = true;
            s.TermsVersion = trimmed;
            s.TermsAcceptedAt = stamp;
        });

        var saved = WizardState.Load();
        if (saved.TermsAccepted != true || saved.TermsVersion != trimmed)
        {
            Logging.Log("setTermsAccepted: the acceptance was not saved");
            return (false, ErrNotSaved);
        }

        Interlocked.Exchange(ref _accepted, 1);
        Logging.Log($"setTermsAccepted: version {trimmed}");
        return (true, null);
    }
}
