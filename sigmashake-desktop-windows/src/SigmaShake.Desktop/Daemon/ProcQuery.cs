using System.Globalization;
using System.Management;
using System.Runtime.InteropServices;
using System.Security.Cryptography;
using System.Text;
using SigmaShake.Desktop.Core;

namespace SigmaShake.Desktop.Daemon;

public static class ProcQuery
{
    public enum Liveness
    {
        Alive,
        Dead,
        Unsignalable,
        NoPid,
        NoSuch,
    }

    private const uint PROCESS_QUERY_LIMITED_INFORMATION = 0x1000;
    private const uint PROCESS_TERMINATE = 0x0001;

    private const int ERROR_INVALID_PARAMETER = 87;
    private const int ERROR_ACCESS_DENIED = 5;

    [DllImport("kernel32.dll", SetLastError = true)]
    private static extern IntPtr OpenProcess(uint dwDesiredAccess, bool bInheritHandle, uint dwProcessId);

    [DllImport("kernel32.dll", SetLastError = true)]
    [return: MarshalAs(UnmanagedType.Bool)]
    private static extern bool CloseHandle(IntPtr hObject);

    public static (Liveness liveness, int? pid) CheckPidLiveness(string pidPath)
    {
        if (!File.Exists(pidPath)) return (Liveness.NoPid, null);
        int pid;
        try
        {
            var firstLine = File.ReadAllText(pidPath).Split('\n', 2)[0].Trim();
            if (!int.TryParse(firstLine, NumberStyles.Integer, CultureInfo.InvariantCulture, out pid))
                return (Liveness.NoPid, null);
        }
        catch
        {
            return (Liveness.NoPid, null);
        }
        if (pid <= 0) return (Liveness.NoPid, null);
        return (ProcessSignalable(pid), pid);
    }

    public static Liveness ProcessSignalable(int pid)
    {
        if (pid <= 0) return Liveness.NoSuch;

        IntPtr hExist = OpenProcess(PROCESS_QUERY_LIMITED_INFORMATION, false, (uint)pid);
        if (hExist == IntPtr.Zero)
        {
            int err = Marshal.GetLastWin32Error();
            if (err == ERROR_INVALID_PARAMETER) return Liveness.Dead;
            if (err != ERROR_ACCESS_DENIED) return Liveness.Dead;
        }
        else
        {
            CloseHandle(hExist);
        }

        IntPtr hTerm = OpenProcess(PROCESS_TERMINATE, false, (uint)pid);
        if (hTerm != IntPtr.Zero)
        {
            CloseHandle(hTerm);
            return Liveness.Alive;
        }
        int termErr = Marshal.GetLastWin32Error();
        if (termErr == ERROR_ACCESS_DENIED) return Liveness.Unsignalable;
        if (termErr == ERROR_INVALID_PARAMETER) return Liveness.Dead;
        return Liveness.Unsignalable;
    }

    public static string? ProcessCmdline(int pid)
    {
        if (pid <= 0) return null;
        try
        {
            using var searcher = new ManagementObjectSearcher(
                $"SELECT CommandLine FROM Win32_Process WHERE ProcessId={pid}");
            foreach (ManagementBaseObject mo in searcher.Get())
            {
                using (mo)
                {
                    var value = mo["CommandLine"] as string;
                    if (!string.IsNullOrEmpty(value)) return value;
                }
            }
        }
        catch
        {
            return null;
        }
        return null;
    }

    private const long PidReuseSkewMs = 5_000;

    public static DateTime? ProcessStartTime(int pid)
    {
        if (pid <= 0) return null;
        try
        {
            using var searcher = new ManagementObjectSearcher(
                $"SELECT CreationDate FROM Win32_Process WHERE ProcessId={pid}");
            foreach (ManagementBaseObject mo in searcher.Get())
            {
                using (mo)
                {
                    var raw = mo["CreationDate"] as string;
                    if (!string.IsNullOrEmpty(raw))
                    {
                        return ManagementDateTimeConverter.ToDateTime(raw);
                    }
                }
            }
        }
        catch
        {
        }

        try
        {
            using var proc = System.Diagnostics.Process.GetProcessById(pid);
            return proc.StartTime;
        }
        catch
        {
            return null;
        }
    }

    public static bool PidFileHolderReused(string pidPath, int pid)
    {
        if (!File.Exists(pidPath)) return false;
        long mtimeMs;
        try
        {
            var mtimeUtc = File.GetLastWriteTimeUtc(pidPath);
            mtimeMs = new DateTimeOffset(mtimeUtc, TimeSpan.Zero).ToUnixTimeMilliseconds();
        }
        catch
        {
            return false;
        }
        var start = ProcessStartTime(pid);
        if (start is null) return false;
        long startMs = new DateTimeOffset(start.Value.ToUniversalTime(), TimeSpan.Zero)
            .ToUnixTimeMilliseconds();
        return startMs > mtimeMs + PidReuseSkewMs;
    }

    public static bool IsSsgDaemonCmdline(string? cmdline)
    {
        if (string.IsNullOrEmpty(cmdline)) return false;
        var lower = cmdline.ToLowerInvariant();
        bool hasDaemon = lower.Contains("daemon");
        bool hasSsgId = lower.Contains("ssg") || lower.Contains("cli.ts");
        return hasDaemon && hasSsgId;
    }

    private static readonly string[] FallbackMarkers = { ".sigmashake", ".claude" };

    private static string HomeDir()
    {
        var home = Environment.GetEnvironmentVariable("HOME");
        if (!string.IsNullOrWhiteSpace(home)) return home;
        var userprofile = Environment.GetEnvironmentVariable("USERPROFILE");
        if (!string.IsNullOrWhiteSpace(userprofile)) return userprofile;
        return Environment.GetFolderPath(Environment.SpecialFolder.UserProfile);
    }

    private static string SsgDir() => Path.Combine(HomeDir(), ".sigmashake");
    private static string RunDir() => Path.Combine(SsgDir(), "run");

    public static string WorkspaceHashOf(string dir)
    {
        byte[] bytes = SHA256.HashData(Encoding.UTF8.GetBytes(dir));
        var sb = new StringBuilder(64);
        foreach (var b in bytes) sb.Append(b.ToString("x2", CultureInfo.InvariantCulture));
        return sb.ToString(0, 12);
    }

    public static string? FindProjectRootFast(string startDir)
    {
        string? dir = startDir;
        string? outermostGit = null;
        for (int depth = 0; depth < 50 && dir is not null; depth++)
        {
            try
            {
                if (Directory.Exists(Path.Combine(dir, ".git")))
                {
                    outermostGit = dir;
                }
            }
            catch
            {
            }
            var parent = Path.GetDirectoryName(dir);
            if (parent is null || parent == dir) break;
            dir = parent;
        }
        if (outermostGit is not null) return outermostGit;

        dir = startDir;
        for (int depth = 0; depth < 50 && dir is not null; depth++)
        {
            foreach (var marker in FallbackMarkers)
            {
                try
                {
                    if (Directory.Exists(Path.Combine(dir, marker)))
                    {
                        return dir;
                    }
                }
                catch
                {
                }
            }
            var parent = Path.GetDirectoryName(dir);
            if (parent is null || parent == dir) return null;
            dir = parent;
        }
        return null;
    }

    private static string? _cachedHash;
    private static (string? ns, string startDir) _cachedInputs;
    private static readonly object _hashLock = new();

    public static string WorkspaceHash()
    {
        var ns = Environment.GetEnvironmentVariable("SSG_WORKSPACE_NS");
        var cwd = Environment.GetEnvironmentVariable("SSG_PROJECT_CWD");
        if (ns is not null && ns.Length == 0) ns = null;
        if (cwd is not null && cwd.Length == 0) cwd = null;
        var startDir = cwd ?? Paths.SigmashakeHome();

        lock (_hashLock)
        {
            if (_cachedHash is not null &&
                _cachedInputs.ns == ns &&
                _cachedInputs.startDir == startDir)
            {
                return _cachedHash;
            }

            if (ns is not null && IsNsHash(ns))
            {
                _cachedHash = ns;
                _cachedInputs = (ns, startDir);
                return _cachedHash;
            }

            var projectRoot = FindProjectRootFast(startDir) ?? startDir;
            _cachedHash = WorkspaceHashOf(projectRoot);
            _cachedInputs = (ns, startDir);
            return _cachedHash;
        }
    }

    private static bool IsNsHash(string ns)
    {
        if (ns.Length < 8 || ns.Length > 64) return false;
        foreach (var c in ns)
        {
            bool hex = (c >= '0' && c <= '9') || (c >= 'a' && c <= 'f');
            if (!hex) return false;
        }
        return true;
    }

    public static string DaemonSocketPath()
    {
        var ov = Environment.GetEnvironmentVariable("SSG_DAEMON_SOCKET");
        if (!string.IsNullOrEmpty(ov)) return ov;
        return Path.Combine(RunDir(), WorkspaceHash(), "evald.sock");
    }

    public static string DaemonPidPath()
    {
        var ov = Environment.GetEnvironmentVariable("SSG_DAEMON_PID");
        if (!string.IsNullOrEmpty(ov)) return ov;
        return Path.Combine(RunDir(), WorkspaceHash(), "evald.pid");
    }

    public static bool DaemonSocketLikelyExists(string socketPath, string pidPath)
    {
        return File.Exists(pidPath);
    }
}
