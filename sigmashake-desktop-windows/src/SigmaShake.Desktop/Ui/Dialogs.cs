using System.Diagnostics.CodeAnalysis;
using SigmaShake.Desktop.Core;

namespace SigmaShake.Desktop.Ui;

public static class SaveFileName
{
    public const int MaxChars = 255;
    public const string Fallback = "download";

    private static readonly HashSet<string> Reserved = new(StringComparer.OrdinalIgnoreCase)
    {
        "CON", "PRN", "AUX", "NUL",
        "COM1", "COM2", "COM3", "COM4", "COM5", "COM6", "COM7", "COM8", "COM9",
        "LPT1", "LPT2", "LPT3", "LPT4", "LPT5", "LPT6", "LPT7", "LPT8", "LPT9",
    };

    public static string Sanitize(string? suggested)
    {
        var name = suggested ?? "";
        var cut = name.LastIndexOfAny(new[] { '\\', '/' });
        if (cut >= 0)
        {
            name = name[(cut + 1)..];
        }

        var invalid = Path.GetInvalidFileNameChars();
        name = new string(name.Where(c => c >= ' ' && Array.IndexOf(invalid, c) < 0).ToArray())
            .TrimEnd('.', ' ')
            .TrimStart(' ');
        if (name.Length == 0)
        {
            return Fallback;
        }

        var stem = name.Contains('.') ? name[..name.IndexOf('.')] : name;
        if (Reserved.Contains(stem))
        {
            name = "_" + name;
        }

        return name.Length <= MaxChars ? name : name[..MaxChars];
    }
}

[ExcludeFromCodeCoverage]
public static class Dialogs
{
    public static (bool ok, string? path, string? reason) SaveFile(string suggestedName, string title, string? startDir = null)
    {
        (bool ok, string? path, string? reason) Run()
        {
            try
            {
                using var dialog = new SaveFileDialog
                {
                    Title = title,
                    FileName = SaveFileName.Sanitize(suggestedName),
                    OverwritePrompt = true,
                    CheckPathExists = true,
                    RestoreDirectory = true,
                };

                if (!string.IsNullOrEmpty(startDir) && Directory.Exists(startDir))
                {
                    dialog.InitialDirectory = startDir;
                }

                return dialog.ShowDialog() == DialogResult.OK && !string.IsNullOrEmpty(dialog.FileName)
                    ? (true, dialog.FileName, null)
                    : (false, null, "cancelled");
            }
            catch (Exception ex)
            {
                Logging.Log($"Dialogs.SaveFile failed: {ex}");
                return (false, null, ex.Message);
            }
        }

        if (Application.OpenForms.Count > 0 && Application.OpenForms[0] is { InvokeRequired: true } host)
        {
            return ((bool, string?, string?))host.Invoke(new Func<(bool, string?, string?)>(Run));
        }

        return Run();
    }

    public static void ShowWarning(string title, string text)
    {
        try
        {
            MessageBox.Show(text, title, MessageBoxButtons.OK, MessageBoxIcon.Warning);
        }
        catch (Exception ex)
        {
            Logging.Log($"Dialogs.ShowWarning failed: {ex}");
        }
    }

    public static void ShowAbout()
    {
        var arch = System.Runtime.InteropServices.RuntimeInformation.OSArchitecture
            .ToString()
            .ToLowerInvariant();

        var message = $"SigmaShake Desktop\nVersion {AppInfo.Version}";
        var detail = string.Join(
            "\n",
            $"Platform: Windows ({arch})",
            $"Bundle: {AppInfo.BundleId}",
            "",
            "AI agent governance dashboard.",
            "https://sigmashake.com",
            "Privacy: https://sigmashake.com/privacy");

        try
        {
            MessageBox.Show(
                $"{message}\n\n{detail}",
                "About SigmaShake Desktop",
                MessageBoxButtons.OK,
                MessageBoxIcon.Information);
        }
        catch (Exception ex)
        {
            Logging.Log($"Dialogs.ShowAbout failed: {ex}");
        }
    }

    public static (bool ok, string? path, string? reason) PickDirectory(string startDir, string title)
    {
        (bool ok, string? path, string? reason) Run()
        {
            try
            {
                using var dialog = new FolderBrowserDialog
                {
                    Description = title,
                    UseDescriptionForTitle = true,
                    ShowNewFolderButton = true,
                };

                if (!string.IsNullOrEmpty(startDir) && Directory.Exists(startDir))
                {
                    dialog.SelectedPath = startDir;
                    dialog.InitialDirectory = startDir;
                }

                var result = dialog.ShowDialog();
                if (result == DialogResult.OK && !string.IsNullOrEmpty(dialog.SelectedPath))
                {
                    return (true, dialog.SelectedPath, null);
                }

                return (false, null, "cancelled");
            }
            catch (Exception ex)
            {
                Logging.Log($"Dialogs.PickDirectory failed: {ex}");
                return (false, null, ex.Message);
            }
        }

        if (Application.OpenForms.Count > 0)
        {
            var host = Application.OpenForms[0]!;
            if (host.InvokeRequired)
            {
                return (ValueTuple<bool, string?, string?>)host.Invoke(
                    new Func<(bool, string?, string?)>(Run));
            }
        }

        return Run();
    }
}
