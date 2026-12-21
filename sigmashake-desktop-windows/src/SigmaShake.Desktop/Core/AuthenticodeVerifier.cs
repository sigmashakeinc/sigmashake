using System.Runtime.InteropServices;

namespace SigmaShake.Desktop.Core;

internal enum RevocationPolicy
{
    None,

    WholeChain,
}

internal sealed record AuthenticodeResult(bool Trusted, int Hresult, string Reason);

internal static class AuthenticodeVerifier
{
    internal const int TrustENoSignature = unchecked((int)0x800B0100);
    internal const int TrustESubjectNotTrusted = unchecked((int)0x800B0004);
    internal const int TrustEBadDigest = unchecked((int)0x80096010);
    internal const int CertERevoked = unchecked((int)0x800B010C);
    internal const int CertEExpired = unchecked((int)0x800B0101);
    internal const int CertEUntrustedRoot = unchecked((int)0x800B0109);
    internal const int CryptENoRevocationCheck = unchecked((int)0x80092012);
    internal const int CryptERevocationOffline = unchecked((int)0x80092013);
    internal const int FileNotFound = unchecked((int)0x80070002);

    internal static Func<string, RevocationPolicy, int> Native = NativeVerify;

    internal static AuthenticodeResult Verify(string path, RevocationPolicy revocation = RevocationPolicy.None)
    {
        if (string.IsNullOrWhiteSpace(path))
        {
            return new AuthenticodeResult(false, FileNotFound, "no file path");
        }

        if (!File.Exists(path))
        {
            return new AuthenticodeResult(false, FileNotFound, "the file does not exist");
        }

        int hr;
        try
        {
            hr = Native(path, revocation);
        }
        catch (Exception e) when (e is DllNotFoundException or EntryPointNotFoundException or MarshalDirectiveException or SEHException)
        {
            return new AuthenticodeResult(false, -1, $"WinVerifyTrust is not available: {e.GetType().Name}");
        }

        return hr == 0
            ? new AuthenticodeResult(true, 0, "the signature is valid and the chain is trusted")
            : new AuthenticodeResult(false, hr, Describe(hr));
    }

    internal static bool IsInstallerTrusted(string path) => IsInstallerTrusted(path, Log);

    internal static bool IsInstallerTrusted(string path, Action<string> log)
    {
        if (!PeSubsystem.HasCertificateTable(path))
        {
            log("authenticode: the installer has no certificate table");
            return false;
        }

        var result = Verify(path, RevocationPolicy.WholeChain);
        if (result.Trusted)
        {
            return true;
        }

        if (result.Hresult is CryptENoRevocationCheck or CryptERevocationOffline)
        {
            log($"authenticode: the revocation of the installer certificate could not be checked ({Describe(result.Hresult)}). The digest and the manifest signature are verified, so the update continues.");
            return true;
        }

        log($"authenticode: the installer is refused: {result.Reason}");
        return false;
    }

    internal static string? CheckBundledSsg(string? ssgPath, string baseDirectory, string? shellExe)
    {
        if (string.IsNullOrEmpty(ssgPath) || string.IsNullOrEmpty(shellExe))
        {
            return null;
        }

        var bundleDir = Path.GetFullPath(Path.Combine(baseDirectory, "binaries")).TrimEnd('\\') + "\\";
        var full = Path.GetFullPath(ssgPath);
        if (!full.StartsWith(bundleDir, StringComparison.OrdinalIgnoreCase))
        {
            return null;
        }

        if (!Verify(shellExe).Trusted)
        {
            return null;
        }

        var result = Verify(full);
        return result.Trusted ? null : $"the bundled ssg binary has no valid signature: {result.Reason}";
    }

    internal static string Describe(int hr) => hr switch
    {
        TrustENoSignature => "the file has no embedded signature",
        TrustESubjectNotTrusted => "the signature is not trusted",
        TrustEBadDigest => "the file changed after it was signed (bad digest)",
        CertERevoked => "the certificate is revoked",
        CertEExpired => "a certificate of the chain is expired",
        CertEUntrustedRoot => "the chain ends in a root that is not trusted",
        CryptENoRevocationCheck => "no revocation check was possible",
        CryptERevocationOffline => "the revocation server is offline",
        FileNotFound => "the file does not exist",
        _ => $"WinVerifyTrust returned 0x{hr:X8}",
    };

    private static void Log(string line) => Logging.Log(line);

    private const uint WtdUiNone = 2;
    private const uint WtdRevokeNone = 0;
    private const uint WtdRevokeWholeChain = 1;
    private const uint WtdChoiceFile = 1;
    private const uint WtdStateActionVerify = 1;
    private const uint WtdStateActionClose = 2;
    private const uint WtdRevocationCheckChain = 0x40;
    private const uint WtdCacheOnlyUrlRetrieval = 0x1000;

    private static Guid GenericVerifyV2 = new("00AAC56B-CD44-11d0-8CC2-00C04FC295EE");

    [StructLayout(LayoutKind.Sequential)]
    private struct WintrustFileInfo
    {
        public uint CbStruct;
        public IntPtr FilePath;
        public IntPtr FileHandle;
        public IntPtr KnownSubject;
    }

    [StructLayout(LayoutKind.Sequential)]
    private struct WintrustData
    {
        public uint CbStruct;
        public IntPtr PolicyCallbackData;
        public IntPtr SipClientData;
        public uint UiChoice;
        public uint RevocationChecks;
        public uint UnionChoice;
        public IntPtr File;
        public uint StateAction;
        public IntPtr StateData;
        public IntPtr UrlReference;
        public uint ProvFlags;
        public uint UiContext;
        public IntPtr SignatureSettings;
    }

    [DllImport("wintrust.dll", ExactSpelling = true, SetLastError = false)]
    private static extern int WinVerifyTrust(IntPtr hwnd, ref Guid action, ref WintrustData data);

    private static int NativeVerify(string path, RevocationPolicy revocation)
    {
        var pathPtr = Marshal.StringToHGlobalUni(path);
        var info = new WintrustFileInfo
        {
            CbStruct = (uint)Marshal.SizeOf<WintrustFileInfo>(),
            FilePath = pathPtr,
        };
        var infoPtr = Marshal.AllocHGlobal(Marshal.SizeOf<WintrustFileInfo>());
        try
        {
            Marshal.StructureToPtr(info, infoPtr, false);
            var data = new WintrustData
            {
                CbStruct = (uint)Marshal.SizeOf<WintrustData>(),
                UiChoice = WtdUiNone,
                RevocationChecks = revocation == RevocationPolicy.WholeChain ? WtdRevokeWholeChain : WtdRevokeNone,
                UnionChoice = WtdChoiceFile,
                File = infoPtr,
                StateAction = WtdStateActionVerify,
                ProvFlags = revocation == RevocationPolicy.WholeChain
                    ? WtdRevocationCheckChain
                    : WtdCacheOnlyUrlRetrieval,
            };
            var invalidHandle = new IntPtr(-1);
            var hr = WinVerifyTrust(invalidHandle, ref GenericVerifyV2, ref data);
            data.StateAction = WtdStateActionClose;
            WinVerifyTrust(invalidHandle, ref GenericVerifyV2, ref data);
            return hr;
        }
        finally
        {
            Marshal.FreeHGlobal(infoPtr);
            Marshal.FreeHGlobal(pathPtr);
        }
    }
}
