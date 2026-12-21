using System;
using System.Security.Cryptography;
using System.Text;
using System.Text.Json;
using System.Threading.Tasks;

namespace SigmaShake.Desktop.Update;

public delegate Task<string?> ManifestGate(
    byte[] manifestBytes, string version, Func<string, Task<byte[]?>> fetchBytes);

internal static class UpdateManifestSignature
{
    public const int Schema = 1;
    public const string Platform = "desktop-win32-x64";

    private const string SignatureUrlPrefix = "https://github.com/sigmashakeinc/sigmashake/releases/download/updates/desktop-windows-latest-";
    private const string SignatureUrlSuffix = ".sig.json";

    private static readonly byte[] SpkiPrefix = Convert.FromHexString("302a300506032b6570032100");

    private const int MaxSignatureDocumentBytes = 16 * 1024;

    public static string SignatureUrl(string version) => SignatureUrlPrefix + version + SignatureUrlSuffix;

    public static ManifestGate CreateGate(string publicKeySpkiHex) => async (manifestBytes, version, fetchBytes) =>
    {
        if (!TryParsePublicKey(publicKeySpkiHex, out var publicKey, out var keyError))
            return keyError;

        if (!IsStrictSemver(version))
            return "latest.json version is not a strict x.y.z version";

        byte[]? signatureDocument;
        try
        {
            signatureDocument = await fetchBytes(SignatureUrl(version)).ConfigureAwait(false);
        }
        catch (Exception e)
        {
            return $"could not fetch the manifest signature: {e.Message}";
        }

        return Verify(manifestBytes, version, signatureDocument, publicKey);
    };

    internal static string? Verify(byte[] manifestBytes, string version, byte[]? signatureDocument, byte[] publicKey)
    {
        if (signatureDocument is null || signatureDocument.Length == 0)
            return "the manifest signature is missing";
        if (signatureDocument.Length > MaxSignatureDocumentBytes)
            return "the manifest signature document is too large";
        if (!IsStrictSemver(version))
            return "latest.json version is not a strict x.y.z version";

        JsonDocument document;
        try
        {
            document = JsonDocument.Parse(signatureDocument);
        }
        catch (JsonException)
        {
            return "the manifest signature document is not valid JSON";
        }

        using (document)
        {
            var root = document.RootElement;
            if (root.ValueKind != JsonValueKind.Object ||
                !root.TryGetProperty("manifest", out var manifest) ||
                manifest.ValueKind != JsonValueKind.Object)
                return "the manifest signature document has no manifest object";

            if (!TryGetSchema(root, out var docSchema) || docSchema != Schema ||
                !TryGetSchema(manifest, out var manifestSchema) || manifestSchema != Schema)
                return "the manifest signature schema is not supported";

            var signedVersion = GetString(manifest, "version");
            var signedSha = GetString(manifest, "sha256");
            var signedPlatform = GetString(manifest, "platform");
            var signatureHex = GetString(root, "signature");

            if (!string.Equals(signedVersion, version, StringComparison.Ordinal))
                return "the signed version does not match latest.json";
            if (!string.Equals(signedPlatform, Platform, StringComparison.Ordinal))
                return "the signed platform is not desktop-win32-x64";
            if (signedSha is null || !IsLowerHex(signedSha, 64))
                return "the signed sha256 is not 64 lowercase hex characters";
            if (signatureHex is null || signatureHex.Length != 128 || !IsHex(signatureHex))
                return "the signature is not 128 hex characters";

            var actualSha = Convert.ToHexString(SHA256.HashData(manifestBytes)).ToLowerInvariant();
            if (!string.Equals(actualSha, signedSha, StringComparison.Ordinal))
                return "latest.json does not match the signed hash (the manifest was changed after signing)";

            var message = Encoding.UTF8.GetBytes($"[{Schema},\"{version}\",\"{signedSha}\",\"{Platform}\"]");
            var signature = Convert.FromHexString(signatureHex);
            if (!Ed25519Verifier.Verify(publicKey, message, signature))
                return "the manifest signature is not valid for the embedded public key";
        }

        return null;
    }

    internal static bool TryParsePublicKey(string spkiHex, out byte[] publicKey, out string error)
    {
        publicKey = Array.Empty<byte>();
        var hex = (spkiHex ?? "").Trim();
        if (hex.Length == 0)
        {
            error = "no updater signing public key is embedded in this build";
            return false;
        }

        byte[] der;
        try
        {
            der = Convert.FromHexString(hex);
        }
        catch (FormatException)
        {
            error = "the embedded updater signing public key is not valid hex";
            return false;
        }

        if (der.Length != SpkiPrefix.Length + 32 ||
            !der.AsSpan(0, SpkiPrefix.Length).SequenceEqual(SpkiPrefix))
        {
            error = "the embedded updater signing public key is not an Ed25519 SPKI key";
            return false;
        }

        publicKey = der.AsSpan(SpkiPrefix.Length).ToArray();
        error = "";
        return true;
    }

    internal static bool IsStrictSemver(string? version)
    {
        if (string.IsNullOrEmpty(version)) return false;
        var parts = version.Split('.');
        if (parts.Length != 3) return false;
        foreach (var part in parts)
        {
            if (part.Length == 0 || part.Length > 9) return false;
            foreach (var c in part)
            {
                if (c < '0' || c > '9') return false;
            }
        }
        return true;
    }

    private static bool TryGetSchema(JsonElement element, out int schema)
    {
        schema = 0;
        return element.TryGetProperty("schema", out var value) &&
               value.ValueKind == JsonValueKind.Number &&
               value.TryGetInt32(out schema);
    }

    private static string? GetString(JsonElement element, string name) =>
        element.TryGetProperty(name, out var value) && value.ValueKind == JsonValueKind.String
            ? value.GetString()
            : null;

    private static bool IsHex(string value)
    {
        foreach (var c in value)
        {
            var ok = (c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F');
            if (!ok) return false;
        }
        return true;
    }

    private static bool IsLowerHex(string value, int length)
    {
        if (value.Length != length) return false;
        foreach (var c in value)
        {
            var ok = (c >= '0' && c <= '9') || (c >= 'a' && c <= 'f');
            if (!ok) return false;
        }
        return true;
    }
}
