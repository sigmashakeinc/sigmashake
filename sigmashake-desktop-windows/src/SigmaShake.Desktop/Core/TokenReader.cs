using System.Text.Json;

namespace SigmaShake.Desktop.Core;

public static class TokenReader
{
    private static readonly object Gate = new();
    private static string? _cachedToken;
    private static DateTime _cachedMtimeUtc;
    private static string? _cachedPath;

    public static string ReadToken()
    {
        string tokenPath = Path.Combine(Paths.SigmashakeHome(), "dashboard.token");

        lock (Gate)
        {
            DateTime mtimeUtc;
            try
            {
                mtimeUtc = File.GetLastWriteTimeUtc(tokenPath);
                if (!File.Exists(tokenPath))
                {
                    _cachedToken = null;
                    _cachedMtimeUtc = default;
                    _cachedPath = null;
                    return "";
                }
            }
            catch
            {
                _cachedToken = null;
                _cachedMtimeUtc = default;
                _cachedPath = null;
                return "";
            }

            if (_cachedToken is not null && mtimeUtc == _cachedMtimeUtc && _cachedPath == tokenPath)
            {
                return _cachedToken;
            }

            try
            {
                string raw = File.ReadAllText(tokenPath).Trim();
                _cachedToken = ParseToken(raw);
            }
            catch
            {
                _cachedToken = null;
                _cachedMtimeUtc = default;
                _cachedPath = null;
                return "";
            }

            _cachedMtimeUtc = mtimeUtc;
            _cachedPath = tokenPath;
            return _cachedToken;
        }
    }

    private static string ParseToken(string raw)
    {
        try
        {
            using JsonDocument doc = JsonDocument.Parse(raw);
            if (doc.RootElement.ValueKind == JsonValueKind.Object
                && doc.RootElement.TryGetProperty("token", out JsonElement tok)
                && tok.ValueKind == JsonValueKind.String)
            {
                return tok.GetString() ?? "";
            }

            if (doc.RootElement.ValueKind == JsonValueKind.Object)
            {
                return "";
            }

        }
        catch (JsonException)
        {
        }

        return raw;
    }
}
