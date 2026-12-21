using System;

namespace SigmaShake.Desktop.Update;

internal static class UpdateSigningKey
{
    public const string PublicKeySpkiHex = "302a300506032b657003210020275a597884628a328cdb4efd49303ec1924baae2e4730b4ca993e95e7ecbfa";

    internal static string Fingerprint()
    {
        if (PublicKeySpkiHex.Length == 0) return "";
        var hash = System.Security.Cryptography.SHA256.HashData(
            System.Text.Encoding.ASCII.GetBytes(PublicKeySpkiHex));
        return Convert.ToHexString(hash).Substring(0, 16).ToLowerInvariant();
    }
}
