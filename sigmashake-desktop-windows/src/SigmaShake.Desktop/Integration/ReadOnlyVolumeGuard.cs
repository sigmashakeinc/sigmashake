using System.Runtime.InteropServices;
using SigmaShake.Desktop.Core;

namespace SigmaShake.Desktop.Integration;

internal static class ReadOnlyVolumeGuard
{
    internal const string OverrideEnvVar = "SSG_ALLOW_READONLY_VOLUME";

    internal const string Title = "Move SigmaShake Desktop to your computer first";

    internal const string Message =
        "SigmaShake Desktop runs from a read-only volume, such as a disc image or a write-protected drive.\n\n"
        + "Running from there starts a second governance daemon that conflicts with your installed copy. "
        + "Governance can stop on the whole machine until you eject the volume.\n\n"
        + "Install SigmaShake Desktop with the installer, eject the volume, then open it from the Start menu.\n\n"
        + "Select OK to open the folder for programs. Select Cancel to quit.";

    private const uint FileReadOnlyVolume = 0x00080000;

    [DllImport("kernel32.dll", CharSet = CharSet.Unicode, SetLastError = true)]
    [return: MarshalAs(UnmanagedType.Bool)]
    private static extern bool GetVolumeInformationW(
        string rootPathName,
        IntPtr volumeNameBuffer,
        uint volumeNameSize,
        IntPtr volumeSerialNumber,
        IntPtr maximumComponentLength,
        out uint fileSystemFlags,
        IntPtr fileSystemNameBuffer,
        uint fileSystemNameSize);

    internal static string? VolumeRoot(string path)
    {
        try
        {
            var root = Path.GetPathRoot(Path.GetFullPath(path));
            return string.IsNullOrEmpty(root) ? null : root;
        }
        catch (Exception e) when (e is ArgumentException or NotSupportedException or PathTooLongException)
        {
            return null;
        }
    }

    internal static bool IsOnReadOnlyVolume(string path)
    {
        var root = VolumeRoot(path);
        if (root is null)
        {
            return false;
        }

        try
        {
            return GetVolumeInformationW(root, IntPtr.Zero, 0, IntPtr.Zero, IntPtr.Zero, out var flags, IntPtr.Zero, 0)
                && (flags & FileReadOnlyVolume) != 0;
        }
        catch (Exception e) when (e is DllNotFoundException or EntryPointNotFoundException)
        {
            return false;
        }
    }

    internal static bool IsDirectoryWritable(string directory)
    {
        try
        {
            var probe = Path.Combine(directory, $".ssg-write-probe-{Environment.ProcessId}-{Guid.NewGuid():N}");
            using (new FileStream(probe, FileMode.CreateNew, FileAccess.Write, FileShare.None, 1, FileOptions.DeleteOnClose))
            {
            }

            return true;
        }
        catch (Exception e) when (e is UnauthorizedAccessException or IOException or NotSupportedException)
        {
            return false;
        }
    }

    internal enum Verdict
    {
        Allow,

        AllowOverride,

        Block,
    }

    internal static Verdict Decide(string exePath, bool packaged, Func<string, string?> env, Func<string, bool> isReadOnly)
    {
        if (packaged)
        {
            return Verdict.Allow;
        }

        if (env(OverrideEnvVar) == "1")
        {
            return Verdict.AllowOverride;
        }

        return isReadOnly(exePath) ? Verdict.Block : Verdict.Allow;
    }

    internal static int? Enforce(
        string exePath,
        bool packaged,
        Func<string, string?>? env = null,
        Func<string, bool>? isReadOnly = null,
        Func<bool>? askUser = null,
        Action<string>? openFolder = null,
        Func<string, bool>? directoryWritable = null,
        Action<string>? log = null)
    {
        log ??= Logging.Log;
        env ??= Environment.GetEnvironmentVariable;
        switch (Decide(exePath, packaged, env, isReadOnly ?? IsOnReadOnlyVolume))
        {
            case Verdict.AllowOverride:
                log($"read-only volume guard: skipped, {OverrideEnvVar}=1");
                return null;
            case Verdict.Allow:
                if (!packaged && exePath.Length > 0)
                {
                    var dir = Path.GetDirectoryName(exePath);
                    if (!string.IsNullOrEmpty(dir) && !(directoryWritable ?? IsDirectoryWritable)(dir))
                    {
                        log($"read-only volume guard: the install folder {dir} cannot be written by this user. The app starts. A self-update or a rollback into that folder can fail.");
                    }
                }

                return null;
            default:
                log($"read-only volume guard: refused to start from the read-only volume of {exePath}");
                if ((askUser ?? ShowDialog)())
                {
                    (openFolder ?? OpenProgramsFolder)(ProgramsFolder());
                }

                return 1;
        }
    }

    internal static string ProgramsFolder() =>
        Path.Combine(Environment.GetEnvironmentVariable("LOCALAPPDATA") ?? Path.GetTempPath(), "Programs");

    [System.Diagnostics.CodeAnalysis.ExcludeFromCodeCoverage]
    private static bool ShowDialog() =>
        MessageBox.Show(Message, Title, MessageBoxButtons.OKCancel, MessageBoxIcon.Stop) == DialogResult.OK;

    [System.Diagnostics.CodeAnalysis.ExcludeFromCodeCoverage]
    private static void OpenProgramsFolder(string folder)
    {
        try
        {
            Directory.CreateDirectory(folder);
            System.Diagnostics.Process.Start(new System.Diagnostics.ProcessStartInfo("explorer.exe", $"\"{folder}\"") { UseShellExecute = false });
        }
        catch (Exception e)
        {
            Logging.Log($"read-only volume guard: could not open {folder}: {e.Message}");
        }
    }
}
