using System.Diagnostics;
using System.Text.RegularExpressions;

namespace SigmaShake.Desktop.Core;

public static class SsgPath
{
    public const string SsgBinName = "ssg.exe";

    public const string SsgHookwBinName = "ssg-hookw.exe";

    public static string? ResolveSsgBinary()
    {
        string? envOverride = Environment.GetEnvironmentVariable("SSG_BIN");
        if (!string.IsNullOrEmpty(envOverride) && File.Exists(envOverride))
        {
            return envOverride;
        }

        return ResolveBundledOrCacheOnly();
    }

    internal static string? ResolveBundledOrCacheOnly()
    {
        string binariesDir = Path.Combine(AppContext.BaseDirectory, "binaries");
        string bundledHookw = Path.Combine(binariesDir, SsgHookwBinName);
        if (File.Exists(bundledHookw))
        {
            return bundledHookw;
        }
        string bundled = Path.Combine(binariesDir, SsgBinName);
        if (File.Exists(bundled))
        {
            return bundled;
        }

        string userCache = Path.Combine(Paths.SigmashakeHome(), "bin", SsgBinName);
        if (File.Exists(userCache))
        {
            return userCache;
        }

        return WhereLookup();
    }

    public static PeSubsystemKind WarnIfConsoleSubsystem(string ssgPath)
    {
        PeSubsystemKind kind = PeSubsystem.Read(ssgPath);
        if (kind == PeSubsystemKind.Console)
        {
            Logging.Log(
                "WARNING: bundled ssg is console-subsystem; conhost windows may flash " +
                "and serve readiness may fail - stage GUI-subsystem ssg-hookw as " +
                $"binaries/ssg-hookw.exe and prefer it internally (resolved={ssgPath})");
        }
        else
        {
            Logging.Log($"ssg subsystem check: {kind} (resolved={ssgPath})");
        }
        return kind;
    }

    private static string? WhereLookup()
    {
        try
        {
            var psi = new ProcessStartInfo
            {
                FileName = "where",
                UseShellExecute = false,
                CreateNoWindow = true,
                RedirectStandardOutput = true,
                RedirectStandardError = true,
            };
            psi.ArgumentList.Add(SsgBinName);

            using Process? proc = Process.Start(psi);
            if (proc is null)
            {
                return null;
            }

            string stdout = proc.StandardOutput.ReadToEnd();
            proc.StandardError.ReadToEnd();
            proc.WaitForExit();

            if (proc.ExitCode != 0 || string.IsNullOrEmpty(stdout))
            {
                return null;
            }

            string first = stdout
                .Replace("\r\n", "\n")
                .Split('\n', StringSplitOptions.RemoveEmptyEntries)
                .FirstOrDefault()
                ?.Trim()
                ?? "";

            if (first.Length > 0 && File.Exists(first))
            {
                return first;
            }

            return null;
        }
        catch
        {
            return null;
        }
    }

    public static IDictionary<string, string> SsgEnv() => SsgEnv(AppPackage.IsPackaged);

    internal static IDictionary<string, string> SsgEnv(bool storeLane)
    {
        var env = new Dictionary<string, string>(StringComparer.OrdinalIgnoreCase);
        foreach (System.Collections.DictionaryEntry kv in Environment.GetEnvironmentVariables())
        {
            string key = kv.Key?.ToString() ?? "";
            if (key.Length == 0)
            {
                continue;
            }
            env[key] = kv.Value?.ToString() ?? "";
        }

        env["SSG_DESKTOP"] = "1";
        env["SSG_DESKTOP_VARIANT"] = "csharp-winforms";

        env["SSG_SUPERVISOR"] = "desktop-windows";

        if (storeLane)
        {
            env["SSG_MAS"] = "1";
        }
        return env;
    }

    private static readonly Regex VersionRegex = new(@"\d+\.\d+\.\d+\S*", RegexOptions.Compiled);

    internal const int VersionProbeTimeoutMs = 5000;

    public static string? BundledSsgVersion(string ssgPath)
    {
        try
        {
            var psi = new ProcessStartInfo
            {
                FileName = ssgPath,
                UseShellExecute = false,
                CreateNoWindow = true,
                RedirectStandardInput = true,
                RedirectStandardOutput = true,
                RedirectStandardError = true,
            };
            psi.ArgumentList.Add("--version");

            using Process? proc = Process.Start(psi);
            if (proc is null)
            {
                return null;
            }

            try
            {
                proc.StandardInput.Close();
            }
            catch
            {
            }

            System.Threading.Tasks.Task<string> stdoutTask = proc.StandardOutput.ReadToEndAsync();
            System.Threading.Tasks.Task<string> stderrTask = proc.StandardError.ReadToEndAsync();

            if (!proc.WaitForExit(VersionProbeTimeoutMs))
            {
                try
                {
                    proc.Kill(entireProcessTree: true);
                }
                catch
                {
                }
                return null;
            }

            if (!System.Threading.Tasks.Task.WaitAll(
                    new System.Threading.Tasks.Task[] { stdoutTask, stderrTask },
                    VersionProbeTimeoutMs))
            {
                return null;
            }

            string stdout = stdoutTask.Result;
            string stderr = stderrTask.Result;

            string combined = stdout + "\n" + stderr;
            Match m = VersionRegex.Match(combined);
            return m.Success ? m.Value : null;
        }
        catch
        {
            return null;
        }
    }
}
