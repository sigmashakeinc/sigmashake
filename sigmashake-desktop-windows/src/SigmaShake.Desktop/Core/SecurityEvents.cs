using System.Text.Json;
using System.Text.Json.Serialization;
using System.Text.RegularExpressions;

namespace SigmaShake.Desktop.Core;

public static class SecurityEvents
{
    public const string Prefix = "SECEVENT ";
    public const int MaxValueChars = 300;

    private const string InvalidName = "invalid_event_name";
    private const string EncodeFailed = Prefix + "{\"event\":\"secevent_encode_failed\",\"severity\":\"warn\",\"fields\":{}}";

    private static readonly Regex NameRe = new(@"^[a-z][a-z0-9_]{0,63}$", RegexOptions.CultureInvariant);

    private sealed class Payload
    {
        [JsonPropertyName("event")] public string Event { get; init; } = "";
        [JsonPropertyName("severity")] public string Severity { get; init; } = "";
        [JsonPropertyName("fields")] public SortedDictionary<string, string> Fields { get; init; } = new(StringComparer.Ordinal);
    }

    public static void Log(string eventName, string severity, params (string Key, string Value)[] fields)
    {
        try
        {
            var map = new Dictionary<string, string>(StringComparer.Ordinal);
            foreach (var (k, v) in fields)
            {
                map[k] = v;
            }

            Logging.Log(Format(eventName, severity, map));
        }
        catch
        {
        }
    }

    internal static string Format(string eventName, string severity, IReadOnlyDictionary<string, string>? fields)
    {
        if (!NameRe.IsMatch(eventName ?? ""))
        {
            eventName = InvalidName;
        }

        if (severity is not ("info" or "warn" or "high"))
        {
            severity = "warn";
        }

        var clean = new SortedDictionary<string, string>(StringComparer.Ordinal);
        if (fields is not null)
        {
            foreach (var (k, v) in fields)
            {
                clean[Scrub(k)] = Scrub(v, k);
            }
        }

        try
        {
            return Prefix + JsonSerializer.Serialize(new Payload { Event = eventName!, Severity = severity, Fields = clean });
        }
        catch
        {
            return EncodeFailed;
        }
    }

    internal static string Scrub(string? s, string? key = null)
    {
        string v = s ?? "";
        string r;
        if (string.IsNullOrEmpty(key))
        {
            r = Logging.Redact(v);
        }
        else
        {
            string red = Logging.Redact(key + "=" + v);
            r = red.StartsWith(key + "=", StringComparison.Ordinal)
                ? red.Substring(key.Length + 1)
                : Logging.Redact(v);
        }

        if (r.Length > MaxValueChars)
        {
            int n = char.IsHighSurrogate(r[MaxValueChars - 1]) ? MaxValueChars - 1 : MaxValueChars;
            r = r.Substring(0, n);
        }

        return r;
    }
}
