using System.Text;

namespace SigmaShake.Desktop.Tests;

internal static class UpdateManifestSignatureFixtures
{
    public const string Version = "99.1.0";

    public const string PublicKeySpkiHex =
        "302a300506032b6570032100bdf8ee7b80c366f253166850fd50bcc93438cf44bf34e4c25a43786dbb90643c";

    public const string PublicKeyRaw =
        "bdf8ee7b80c366f253166850fd50bcc93438cf44bf34e4c25a43786dbb90643c";

    public const string OtherPublicKeySpkiHex =
        "302a300506032b657003210008c231fcf1cac9e5b5b79d59ae220facd9c6aa7fa1b38079e743ea03a5fddf19";

    public const string ManifestSha256 =
        "76959624640a4244a7887a54a17ba009d27d2eba53b65e98e0e9648d320a26f4";

    public const string SignatureHex =
        "32cd1d46e3e096e0e7d955c3383c51b8ebdd421336d8051d370eaff30fd79407b6b11a248847fa94ab870bc1766892296215a24a71af9a708cf3f34e0a715c0a";

    public const string InstallerUrl =
        "https://github.com/sigmashakeinc/sigmashake/releases/download/desktop-windows-v99.1.0/SigmaShakeDesktop-Setup-99.1.0.exe";

    public static byte[] ManifestBytes() => Encoding.UTF8.GetBytes(
        "{\"version\":\"99.1.0\",\"url\":\"" + InstallerUrl + "\"," +
        "\"sha256\":\"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa\"," +
        "\"notes\":\"test\"}");

    public static byte[] SignedMessage() => Encoding.UTF8.GetBytes(
        "[1,\"" + Version + "\",\"" + ManifestSha256 + "\",\"desktop-win32-x64\"]");

    public static byte[] SignatureDocument(
        string? version = null, string? sha256 = null, string? platform = null,
        string? signature = null, int schema = 1, int manifestSchema = 1) =>
        Encoding.UTF8.GetBytes(
            "{\"schema\":" + schema + ",\"kid\":\"desktop-update-test\"," +
            "\"manifest\":{\"schema\":" + manifestSchema +
            ",\"version\":\"" + (version ?? Version) + "\"," +
            "\"sha256\":\"" + (sha256 ?? ManifestSha256) + "\"," +
            "\"platform\":\"" + (platform ?? "desktop-win32-x64") + "\"}," +
            "\"signature\":\"" + (signature ?? SignatureHex) + "\"}");
}
