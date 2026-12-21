using System.Diagnostics.CodeAnalysis;
using Microsoft.Web.WebView2.Core;
using SigmaShake.Desktop.Core;
using SigmaShake.Desktop.Integration;

namespace SigmaShake.Desktop.Ui;

[ExcludeFromCodeCoverage]
public static class WebHost
{
    public const string VirtualHost = "app.sigmashake.local";

    private static bool IsDev =>
        string.Equals(Environment.GetEnvironmentVariable("SSG_DESKTOP_DEV"), "1", StringComparison.Ordinal) ||
        string.Equals(Environment.GetEnvironmentVariable("NODE_ENV"), "development", StringComparison.OrdinalIgnoreCase);

    private static CoreWebView2Environment? _shared;
    private static readonly SemaphoreSlim _envLock = new(1, 1);

    public static async Task<CoreWebView2Environment> EnsureEnvironmentAsync()
    {
        if (_shared is not null)
        {
            return _shared;
        }

        await _envLock.WaitAsync().ConfigureAwait(true);
        try
        {
            if (_shared is not null)
            {
                return _shared;
            }

            var userDataFolder = Path.Combine(Paths.SigmashakeHome(), "webview2");
            try
            {
                Directory.CreateDirectory(userDataFolder);
            }
            catch (Exception ex)
            {
                Logging.Log($"WebHost: could not precreate user-data folder: {ex}");
            }

            _shared = await CreateEnvironmentAsync(
                userDataFolder,
                GpuAccel.BrowserArguments(Environment.GetEnvironmentVariable, Autostart.ReadGpuAccelPref()))
                .ConfigureAwait(true);
            return _shared;
        }
        finally
        {
            _envLock.Release();
        }
    }

    private static async Task<CoreWebView2Environment> CreateEnvironmentAsync(
        string userDataFolder, string? browserArguments)
    {
        if (browserArguments is not null)
        {
            try
            {
                var gpuOptions = new CoreWebView2EnvironmentOptions { AdditionalBrowserArguments = browserArguments };
                return await CoreWebView2Environment
                    .CreateAsync(browserExecutableFolder: null, userDataFolder: userDataFolder, options: gpuOptions)
                    .ConfigureAwait(true);
            }
            catch (Exception ex)
            {
                Logging.Log($"WebHost: environment with '{browserArguments}' failed, using none: {ex.Message}");
            }
        }

        return await CoreWebView2Environment
            .CreateAsync(browserExecutableFolder: null, userDataFolder: userDataFolder, options: null)
            .ConfigureAwait(true);
    }

    public static void ApplyDevToolsPolicy(CoreWebView2 core)
    {
        try
        {
            core.Settings.AreDevToolsEnabled = DevToolsPolicy.AllowedNow();
        }
        catch (Exception ex)
        {
            Logging.Log($"WebHost: devtools policy failed: {ex}");
        }
    }

    public static (bool devToolsEnabled, bool contextMenusEnabled) ReleaseModeSettings()
        => (devToolsEnabled: false, contextMenusEnabled: true);

    public static (bool generalAutofillEnabled, bool passwordAutosaveEnabled) BrowserHardeningSettings()
        => (generalAutofillEnabled: false, passwordAutosaveEnabled: false);

    public static void ApplyBrowserHardening(CoreWebView2 core)
    {
        try
        {
            var (autofill, passwordSave) = BrowserHardeningSettings();
            core.Settings.IsGeneralAutofillEnabled = autofill;
            core.Settings.IsPasswordAutosaveEnabled = passwordSave;
        }
        catch (Exception ex)
        {
            Logging.Log($"WebHost: browser hardening failed: {ex}");
        }
    }

    public static void MapAppRoot(CoreWebView2 core)
    {
        try
        {
            core.SetVirtualHostNameToFolderMapping(
                VirtualHost,
                AppContext.BaseDirectory,
                CoreWebView2HostResourceAccessKind.Allow);
        }
        catch (Exception ex)
        {
            Logging.Log($"WebHost: SetVirtualHostNameToFolderMapping failed: {ex}");
        }

        if (!IsDev)
        {
            try
            {
                var (devTools, contextMenus) = ReleaseModeSettings();
                core.Settings.AreDevToolsEnabled = devTools;
                core.Settings.AreDefaultContextMenusEnabled = contextMenus;
            }
            catch (Exception ex)
            {
                Logging.Log($"WebHost: hardening settings failed: {ex}");
            }
        }
    }
}
