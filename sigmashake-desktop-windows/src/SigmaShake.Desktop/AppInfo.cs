using System.Diagnostics;
using System.Reflection;

namespace SigmaShake.Desktop;

public static class AppInfo
{
    public const string BundleId = "com.sigmashake.desktop";

    public const string Channel = "stable";

    public const string Arch = "x64";

    public const string DocsUrl = "https://github.com/sigmashakeinc/sigmashake";

    public static string Version { get; } = ResolveVersion();

    internal static string ResolveVersion()
    {
        try
        {
            Assembly? asm = Assembly.GetEntryAssembly() ?? Assembly.GetExecutingAssembly();
            if (asm is null)
            {
                return "0.0.0";
            }

            string? info = asm
                .GetCustomAttribute<AssemblyInformationalVersionAttribute>()
                ?.InformationalVersion;
            if (!string.IsNullOrWhiteSpace(info))
            {
                int plus = info.IndexOf('+');
                string trimmed = (plus >= 0 ? info[..plus] : info).Trim();
                if (trimmed.Length > 0)
                {
                    return trimmed;
                }
            }

            string? location = asm.Location;
            if (!string.IsNullOrEmpty(location))
            {
                string fileVersion = FileVersionInfo.GetVersionInfo(location).FileVersion ?? "";
                fileVersion = fileVersion.Trim();
                if (fileVersion.Length > 0)
                {
                    return fileVersion;
                }
            }

            Version? asmVersion = asm.GetName().Version;
            if (asmVersion is not null)
            {
                return asmVersion.ToString();
            }
        }
        catch
        {
        }

        return "0.0.0";
    }
}
