using System.IO;
using SigmaShake.Desktop.Ui;
using Xunit;

namespace SigmaShake.Desktop.Tests;

public sealed class SetupViewAndMenuPolicyTests
{

    private static string SetupViewPath =>
        Path.Combine(AppContext.BaseDirectory, "views", "setup", "index.js");

    [Fact]
    public void SetupView_DoesNotContain_PnpmInstall()
    {
        var js = ReadSetupView();
        Assert.DoesNotContain("pnpm", js, System.StringComparison.OrdinalIgnoreCase);
    }

    [Fact]
    public void SetupView_DoesNotContain_NpmInstallGlobal()
    {
        var js = ReadSetupView();
        Assert.DoesNotContain("npm install -g", js, System.StringComparison.OrdinalIgnoreCase);
        Assert.DoesNotContain("npm i -g", js, System.StringComparison.OrdinalIgnoreCase);
    }

    [Fact]
    public void SetupView_DoesNotContain_OpenChannelPackageName()
    {
        var js = ReadSetupView();
        Assert.DoesNotContain("@sigmashake/ssg", js, System.StringComparison.OrdinalIgnoreCase);
    }

    [Fact]
    public void SetupView_DoesContain_ReinstallSentinel()
    {
        var js = ReadSetupView();
        Assert.Contains("Reinstall SigmaShake Desktop", js, System.StringComparison.OrdinalIgnoreCase);
    }

    private static string ReadSetupView()
    {
        Assert.True(File.Exists(SetupViewPath),
            $"Bundled setup view not found at {SetupViewPath}. " +
            "Run 'bun run bundle:views' from sigmashake-desktop-windows/ to regenerate.");
        return File.ReadAllText(SetupViewPath);
    }

    [Fact]
    public void ReleaseModeSettings_DevToolsDisabled()
    {
        var (devTools, _) = WebHost.ReleaseModeSettings();
        Assert.False(devTools,
            "DevTools must be disabled in release — Inspect/Console/Sources must not be exposed.");
    }

    [Fact]
    public void ReleaseModeSettings_ContextMenusEnabled()
    {
        var (_, contextMenus) = WebHost.ReleaseModeSettings();
        Assert.True(contextMenus,
            "Context menus must be enabled in release so users can right-click Copy " +
            "commands and diagnostics. WebView2 hides Inspect automatically when " +
            "devtools are disabled.");
    }

    [Fact]
    public void ReleaseModeSettings_BothValuesAreDeterministic()
    {
        var first = WebHost.ReleaseModeSettings();
        var second = WebHost.ReleaseModeSettings();
        Assert.Equal(first, second);
    }
}
