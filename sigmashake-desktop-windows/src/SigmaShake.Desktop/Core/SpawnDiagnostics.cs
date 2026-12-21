using System.ComponentModel;
using System.Runtime.InteropServices;
using System.Text;

namespace SigmaShake.Desktop.Core;

public sealed record FormattedSpawnError(string Summary, string Detail);

public static class SpawnDiagnostics
{
    private const int ERROR_FILE_NOT_FOUND = 2;
    private const int ERROR_PATH_NOT_FOUND = 3;
    private const int ERROR_ACCESS_DENIED = 5;

    public static FormattedSpawnError Format(string label, string exe, Exception ex)
    {
        int? win32Code = ExtractWin32Code(ex);
        string message = (ex.Message ?? ex.ToString()).Trim();

        (string? preflightReason, string? preflightDetail) = Preflight(exe);

        string? hint = null;
        if (preflightReason is not null)
        {
            hint = preflightDetail;
        }
        else if (win32Code == ERROR_FILE_NOT_FOUND || win32Code == ERROR_PATH_NOT_FOUND)
        {
            hint =
                $"ERROR_FILE_NOT_FOUND: {exe} was not on disk when spawn ran. "
                + "On Windows this is overwhelmingly antivirus (Windows Defender / corporate AV) "
                + "quarantine of the unsigned binary between install and first launch. "
                + "Add the install directory to Defender exclusions or reinstall.";
        }
        else if (win32Code == ERROR_ACCESS_DENIED)
        {
            hint =
                $"ERROR_ACCESS_DENIED: the OS refused to spawn {exe}. This is usually AppLocker / WDAC "
                + "blocking unsigned code, a corporate execution policy, or missing execute permission. "
                + "Ask IT to allow the install path, or reinstall under your user profile.";
        }
        else
        {
            hint =
                $"The OS could not launch {exe}. On Windows the dominant cause is antivirus "
                + "quarantine of the unsigned binary — add the install directory to Defender "
                + "exclusions or reinstall.";
        }

        var lines = new StringBuilder();
        lines.Append("spawn-error label=").Append(label).Append('\n');
        lines.Append("  path=").Append(exe).Append('\n');
        lines.Append("  code=").Append(win32Code?.ToString() ?? "<none>")
             .Append(" exception=").Append(ex.GetType().Name).Append('\n');
        lines.Append("  message=").Append(message).Append('\n');
        if (preflightReason is not null)
        {
            lines.Append("  preflight=fail reason=").Append(preflightReason)
                 .Append(" detail=").Append(preflightDetail).Append('\n');
        }
        else
        {
            lines.Append("  preflight=ok").Append('\n');
        }
        lines.Append("  hint=").Append(hint);

        string summary = preflightReason is not null
            ? $"{label} failed: {preflightReason} ({exe})"
            : win32Code is int c
                ? $"{label} failed: Win32 error {c} ({exe})"
                : $"{label} failed: {ex.GetType().Name} ({exe})";

        return new FormattedSpawnError(summary, lines.ToString());
    }

    private static int? ExtractWin32Code(Exception? ex)
    {
        for (Exception? cur = ex; cur is not null; cur = cur.InnerException)
        {
            if (cur is Win32Exception w32)
            {
                return w32.NativeErrorCode;
            }

            if (cur is ExternalException ee && ee.ErrorCode != 0)
            {
                return ee.ErrorCode;
            }
        }
        return null;
    }

    private static (string? reason, string? detail) Preflight(string path)
    {
        try
        {
            if (!File.Exists(path))
            {
                if (Directory.Exists(path))
                {
                    return ("is-directory", $"{path} is a directory, not an executable.");
                }
                return (
                    "missing",
                    $"executable does not exist at {path} — most often this means antivirus "
                        + "(Windows Defender / corporate AV) quarantined or removed the file after install.");
            }

            var info = new FileInfo(path);
            if (info.Length == 0)
            {
                return (
                    "empty",
                    $"{path} is 0 bytes — antivirus may have replaced the binary with an empty stub.");
            }

            byte[] head = new byte[2];
            int read;
            using (FileStream fs = File.OpenRead(path))
            {
                read = fs.Read(head, 0, 2);
            }

            if (read == 2 && !(head[0] == 0x4d && head[1] == 0x5a))
            {
                string hex = Convert.ToHexString(head).ToLowerInvariant();
                return (
                    "not-pe-on-windows",
                    $"{path} is not a valid PE executable (first bytes {hex} != 4d5a \"MZ\"). "
                        + "Likely corrupted by an antivirus partial-quarantine or a truncated download.");
            }

            return (null, null);
        }
        catch (Exception e)
        {
            return (
                "head-read-failed",
                $"reading {path} failed: {e.Message} — usually a concurrent antivirus scan or file lock.");
        }
    }
}
