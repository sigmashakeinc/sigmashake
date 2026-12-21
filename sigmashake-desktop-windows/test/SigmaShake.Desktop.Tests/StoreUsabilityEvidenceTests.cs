using System;
using System.IO;
using System.Linq;
using System.Text.RegularExpressions;
using Xunit;

namespace SigmaShake.Desktop.Tests;

public sealed class StoreUsabilityEvidenceTests
{
    private static string ProjectRoot()
    {
        var dir = AppContext.BaseDirectory;
        for (int i = 0; i < 12 && dir is not null; i++)
        {
            if (File.Exists(Path.Combine(dir, "SigmaShakeDesktop.sln")))
                return dir;
            dir = Path.GetDirectoryName(dir);
        }
        throw new InvalidOperationException(
            $"could not locate project root (SigmaShakeDesktop.sln) from {AppContext.BaseDirectory}");
    }

    private static string AppDir() => Path.Combine(ProjectRoot(), "src", "SigmaShake.Desktop");

    private static string Read(params string[] parts) =>
        File.ReadAllText(Path.Combine(new[] { AppDir() }.Concat(parts).ToArray()));

    private static string[] AllSourceFiles() =>
        Directory.GetFiles(AppDir(), "*.cs", SearchOption.AllDirectories)
            .Where(f => !f.Contains($"{Path.DirectorySeparatorChar}obj{Path.DirectorySeparatorChar}")
                && !f.Contains($"{Path.DirectorySeparatorChar}bin{Path.DirectorySeparatorChar}"))
            .ToArray();

    [Fact]
    public void Program_ArmsCatchExceptionMode_AndBothSinks_BeforeTheMessageLoop()
    {
        var src = Read("Program.cs");
        var runMatch = Regex.Match(src, @"^\s*Application\.Run\(new DesktopApp\(", RegexOptions.Multiline);
        var run = runMatch.Success ? runMatch.Index : -1;
        var hardening = Regex.Match(src, @"^\s*InstallUiExceptionHardening\(\);", RegexOptions.Multiline);
        var sink = src.IndexOf(
            "AppDomain.CurrentDomain.UnhandledException += OnAppDomainUnhandledException;",
            StringComparison.Ordinal);

        Assert.True(run > 0, "Application.Run(new DesktopApp( not found in Program.cs");
        Assert.True(hardening.Success, "InstallUiExceptionHardening() call not found in Program.cs");
        Assert.True(hardening.Index < run, "UI exception hardening must run before the message loop");
        Assert.True(sink > 0 && sink < run, "AppDomain sink must be wired before the message loop");
        Assert.Contains("SetUnhandledExceptionMode(UnhandledExceptionMode.CatchException)", src);
        Assert.Contains("Application.ThreadException += OnUiThreadException;", src);
    }

    [Fact]
    public void Toasts_EnsureIcon_CatchesAndLogsIconFailures()
    {
        var src = Read("Ui", "Toasts.cs");
        var start = src.IndexOf("private static NotifyIcon? EnsureIcon()", StringComparison.Ordinal);
        var end = src.IndexOf("private static Icon LoadIcon()", StringComparison.Ordinal);

        Assert.True(start > 0 && end > start, "EnsureIcon / LoadIcon anchors not found in Toasts.cs");
        var body = src.Substring(start, end - start);
        Assert.Contains("catch (Exception ex)", body);
        Assert.Contains("Logging.Log(", body);
    }

    [Fact]
    public void DesktopApp_ShowsNativeMessageBox_WhenWebView2RuntimeIsMissing()
    {
        var src = Read("DesktopApp.cs");
        Assert.Contains("WebView2Runtime.IsRuntimeMissing(error)", src);
        Assert.Contains("WebView2Runtime.MissingRuntimeMessage", src);
        Assert.Contains("MessageBox.Show(", src);
    }

    [Fact]
    public void Balloons_UseToolTipIconNone_AndNoSecurityIcon()
    {
        foreach (var file in new[] { Path.Combine("Ui", "Toasts.cs"), Path.Combine("Ui", "TrayController.cs") })
        {
            var src = Read(file.Split(Path.DirectorySeparatorChar));
            var calls = Regex.Matches(src, @"ShowBalloonTip\(5000, title, body, (?<icon>[A-Za-z.]+)\)");
            Assert.True(calls.Count >= 1, $"no 4-argument ShowBalloonTip call found in {file}");
            foreach (Match call in calls)
            {
                Assert.Equal("ToolTipIcon.None", call.Groups["icon"].Value);
            }
        }
    }

    [Fact]
    public void BalloonCallSites_NeverPutATokenOrSecretInTitleOrBody()
    {
        var callSiteFiles = new[]
        {
            "DesktopApp.cs",
            "StartupController.cs",
            Path.Combine("Update", "Updater.cs"),
        };
        var checkedCalls = 0;
        foreach (var file in callSiteFiles)
        {
            var src = Read(file.Split(Path.DirectorySeparatorChar));
            foreach (Match call in Regex.Matches(src, @"(Toasts\.ShowNotification|_tray\.ShowBalloon)\((?!\s*title\b)[^;]*;"))
            {
                checkedCalls++;
                Assert.DoesNotMatch(new Regex("token|secret|password|bearer", RegexOptions.IgnoreCase), call.Value);
            }
        }

        Assert.True(checkedCalls >= 5, $"expected at least 5 balloon call sites, found {checkedCalls}");
    }

    [Fact]
    public void Manifest_DeclaresComCtl32V6_AndPerMonitorV2()
    {
        var manifest = Read("app.manifest");
        Assert.Contains("Microsoft.Windows.Common-Controls", manifest);
        Assert.Contains("version=\"6.0.0.0\"", manifest);
        Assert.Contains(">PerMonitorV2<", manifest);
        Assert.Contains("uiAccess=\"false\"", manifest);
    }

    [Fact]
    public void NativeSurfaces_HaveNoOwnerDrawnControls()
    {
        Assert.NotEmpty(AllSourceFiles());
        var offenders = AllSourceFiles()
            .Where(f => Regex.IsMatch(File.ReadAllText(f), @"\bOwnerDraw\w*|\bDrawItem\b|ControlStyles\.UserPaint"))
            .Select(Path.GetFileName)
            .ToArray();

        Assert.Empty(offenders);
    }

    [Fact]
    public void WebHost_DoesNotStripTheWebView2AccessibilityTree()
    {
        Assert.NotEmpty(AllSourceFiles());
        Assert.Contains("options: null", Read("Ui", "WebHost.cs"));
        var offenders = AllSourceFiles()
            .Where(f => Regex.IsMatch(
                File.ReadAllText(f),
                @"disable-renderer-accessibility|disable-accessibility",
                RegexOptions.IgnoreCase))
            .Select(Path.GetFileName)
            .ToArray();

        Assert.Empty(offenders);

        var argumentUsers = AllSourceFiles()
            .Where(f => File.ReadAllText(f).Contains("AdditionalBrowserArguments", StringComparison.Ordinal))
            .Select(Path.GetFileName)
            .ToArray();
        Assert.Equal(new[] { "WebHost.cs" }, argumentUsers);
        Assert.Equal("--disable-gpu", SigmaShake.Desktop.Core.GpuAccel.DisableArgument);
    }
}
