using System.Runtime.InteropServices;
using System.Text;

namespace SigmaShake.Desktop.Core;

public static class AppPackage
{
    private const int ErrorSuccess = 0;
    private const int ErrorInsufficientBuffer = 122;
    private const int AppmodelErrorNoPackage = 15700;

    [DllImport("kernel32.dll", CharSet = CharSet.Unicode, SetLastError = false)]
    private static extern int GetCurrentPackageFullName(ref int packageFullNameLength, StringBuilder? packageFullName);

    private static readonly Lazy<bool> PackagedLazy = new(Detect);

    public static bool IsPackaged => PackagedLazy.Value;

    private static bool Detect()
    {
        try
        {
            int len = 0;
            int rc = GetCurrentPackageFullName(ref len, null);
            if (rc == AppmodelErrorNoPackage)
            {
                return false;
            }

            return rc == ErrorSuccess || rc == ErrorInsufficientBuffer;
        }
        catch (Exception ex)
        {
            Logging.Log($"AppPackage: GetCurrentPackageFullName threw, assuming unpackaged: {ex}");
            return false;
        }
    }
}
