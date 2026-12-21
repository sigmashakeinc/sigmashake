using System.Diagnostics;
using System.Diagnostics.CodeAnalysis;
using System.Drawing;
using System.Globalization;
using System.Text.Json;
using System.Text.Json.Nodes;
using Microsoft.Web.WebView2.Core;
using Microsoft.Win32;
using Microsoft.Web.WebView2.WinForms;
using SigmaShake.Desktop.Core;
using SigmaShake.Desktop.Integration;
using SigmaShake.Desktop.Rpc;
using RegistryHive = SigmaShake.Desktop.Integration.RegistryHive;

namespace SigmaShake.Desktop.Ui;

[ExcludeFromCodeCoverage]
public abstract class DesktopWindow : Form
{
    protected abstract string WindowId { get; }

    public WebView2 Web { get; private set; }
    public ViewBridge? Bridge { get; protected set; }

    private bool _initialized;

    private readonly InitOnce _init = new();
    private bool _mapAppRoot;
    private bool _withBridge;
    private bool _nativePageArmed;
    private bool _restoringFrame;
    private readonly bool _translucent;
    private readonly bool _backdropCapable;
    private bool _backdropActive;
    private double _opacity;
    private readonly bool _reduceTransparency;
    private DashboardBridge? _dashboardBridge;

    protected DesktopWindow(int defaultWidth, int defaultHeight)
    {
        Web = new WebView2
        {
            Dock = DockStyle.Fill,
        };

        StartPosition = FormStartPosition.Manual;
        ClientSize = new Size(defaultWidth, defaultHeight);
        Controls.Add(Web);

        TrySetIcon();
        ApplyPersistedFrame(defaultWidth, defaultHeight);

        _reduceTransparency = WindowOpacity.OsTransparencyDisabled();
        var (opacity, translucent) = WindowOpacity.ResolveDesktop(
            Environment.GetEnvironmentVariable,
            WindowOpacity.ReadPersisted(),
            _reduceTransparency);
        _opacity = opacity;
        _translucent = translucent;
        _backdropCapable = IsGlassBackdropCapable;
        if (translucent && !_backdropCapable)
        {
            Opacity = opacity;
        }
    }

    private static bool IsGlassBackdropCapable =>
        Environment.OSVersion.Platform == PlatformID.Win32NT
        && Environment.OSVersion.Version.Build >= 22621;

    protected override void OnHandleCreated(EventArgs e)
    {
        base.OnHandleCreated(e);

        if (!_translucent || !_backdropCapable)
        {
            return;
        }

        try
        {
            _backdropActive = DwmBackdrop.TryApplyAcrylic(Handle);
        }
        catch (Exception ex)
        {
            Logging.Log($"DesktopWindow[{WindowId}]: glass backdrop apply threw: {ex}");
            _backdropActive = false;
        }

        if (_backdropActive)
        {
            Invalidate();
        }
        else
        {
            Logging.Log($"DesktopWindow[{WindowId}]: glass backdrop unavailable, staying opaque");
        }
    }

    protected override void OnPaintBackground(PaintEventArgs e)
    {
        if (_backdropActive)
        {
            return;
        }

        base.OnPaintBackground(e);
    }

    private void TrySetIcon()
    {
        try
        {
            var icoPath = Path.Combine(AppContext.BaseDirectory, "assets", "icon.ico");
            if (File.Exists(icoPath))
            {
                Icon = new Icon(icoPath);
            }
        }
        catch (Exception ex)
        {
            Logging.Log($"DesktopWindow[{WindowId}]: set icon failed: {ex}");
        }
    }

    private void ApplyPersistedFrame(int defaultWidth, int defaultHeight)
    {
        _restoringFrame = true;
        try
        {
            var frame = Integration.WindowState.LoadWindowFrame(WindowId);
            if (frame is not null)
            {
                var bounds = new Rectangle(frame.X, frame.Y, frame.Width, frame.Height);
                if (IsOnAnyScreen(bounds))
                {
                    StartPosition = FormStartPosition.Manual;
                    Bounds = bounds;
                    return;
                }
            }

            StartPosition = FormStartPosition.CenterScreen;
            ClientSize = new Size(defaultWidth, defaultHeight);
        }
        finally
        {
            _restoringFrame = false;
        }
    }

    private static bool IsOnAnyScreen(Rectangle bounds)
    {
        try
        {
            foreach (var screen in Screen.AllScreens)
            {
                var intersect = Rectangle.Intersect(screen.WorkingArea, bounds);
                if (intersect.Width >= 80 && intersect.Height >= 60)
                {
                    return true;
                }
            }
        }
        catch
        {
        }

        return false;
    }

    public async Task InitializeAsync(string url, bool mapAppRoot, bool withBridge)
    {
        await _init.RunAsync(() => InitializeCoreAsync(mapAppRoot, withBridge)).ConfigureAwait(true);

        if (!string.IsNullOrEmpty(url))
        {
            Web.CoreWebView2.Navigate(url);
        }
    }

    private async Task InitializeCoreAsync(bool mapAppRoot, bool withBridge)
    {
        _mapAppRoot = mapAppRoot;
        _withBridge = withBridge;
        var env = await WebHost.EnsureEnvironmentAsync().ConfigureAwait(true);
        await Web.EnsureCoreWebView2Async(env).ConfigureAwait(true);

        if (_translucent)
        {
            Web.DefaultBackgroundColor = System.Drawing.Color.Transparent;
        }

        if (!mapAppRoot && !withBridge)
        {
            ConfigureDashboardBridge(Web.CoreWebView2);
        }

        Web.CoreWebView2.NewWindowRequested += OnNewWindowRequested;

        Web.CoreWebView2.NavigationStarting += OnNavigationStarting;

        if (mapAppRoot)
        {
            WebHost.MapAppRoot(Web.CoreWebView2);
        }

        WebHost.ApplyDevToolsPolicy(Web.CoreWebView2);
        WebHost.ApplyBrowserHardening(Web.CoreWebView2);

        if (withBridge)
        {
            Bridge = new ViewBridge(Web, WindowId);
            ConfigureBridge(Bridge);
            Bridge.Attach();
        }

        await OnCoreReadyAsync(Web.CoreWebView2).ConfigureAwait(true);

        _initialized = true;
    }

    protected void NavigateToNativePage(string html)
    {
        if (Web.CoreWebView2 is not { } core || html.Length == 0)
        {
            return;
        }

        _nativePageArmed = true;
        core.NavigateToString(html);
    }

    protected async Task RecreateWebAsync(string url)
    {
        var old = Web;
        var fresh = new WebView2 { Dock = DockStyle.Fill };
        SuspendLayout();
        Controls.Remove(old);
        Controls.Add(fresh);
        Controls.SetChildIndex(fresh, 0);
        Web = fresh;
        ResumeLayout(true);
        try
        {
            old.Dispose();
        }
        catch (Exception ex)
        {
            Logging.Log($"DesktopWindow[{WindowId}]: dispose of the old web view failed: {ex.Message}");
        }

        _initialized = false;
        _init.Reset();
        _dashboardBridge = null;
        Bridge = null;
        _nativePageArmed = false;
        await InitializeAsync(url, _mapAppRoot, _withBridge).ConfigureAwait(true);
    }

    protected virtual void ConfigureBridge(ViewBridge bridge)
    {
    }

    protected virtual Task OnCoreReadyAsync(CoreWebView2 core) => Task.CompletedTask;

    private void OnNewWindowRequested(object? sender, CoreWebView2NewWindowRequestedEventArgs e)
    {
        try
        {
            e.Handled = true;
            var url = e.Uri;
            if (UrlPolicy.ShouldOpenExternally(url))
            {
                Logging.Log($"DesktopWindow[{WindowId}]: new-window -> default browser: {url}");
                ExternalLauncher.TryOpenWebLink(url);
            }
            else if (UrlPolicy.IsInternal(url))
            {
                Web.CoreWebView2.Navigate(url);
            }
            else
            {
                Logging.Log($"DesktopWindow[{WindowId}]: new-window suppressed (non-http target): {url}");
            }
        }
        catch (Exception ex)
        {
            Logging.Log($"DesktopWindow[{WindowId}]: new-window handling failed: {ex}");
        }
    }

    private void OnNavigationStarting(object? sender, CoreWebView2NavigationStartingEventArgs e)
    {
        try
        {
            var (allowNativePage, armedAfter) = NativePage.LockDecision(_nativePageArmed, e.Uri);
            _nativePageArmed = armedAfter;

            if (UrlPolicy.IsInternal(e.Uri) || UrlPolicy.IsBlankPage(e.Uri))
            {
                return;
            }

            if (allowNativePage)
            {
                return;
            }

            if (UrlPolicy.ShouldOpenExternally(e.Uri))
            {
                e.Cancel = true;
                Logging.Log($"DesktopWindow[{WindowId}]: navigation -> default browser: {e.Uri}");
                ExternalLauncher.TryOpenWebLink(e.Uri);
                return;
            }

            e.Cancel = true;
            Logging.Log($"DesktopWindow[{WindowId}]: navigation cancelled (non-http foreign target): {e.Uri}");
        }
        catch (Exception ex)
        {
            Logging.Log($"DesktopWindow[{WindowId}]: NavigationStarting handler failed: {ex}");
        }
    }

    private void ConfigureDashboardBridge(CoreWebView2 core)
    {
        _dashboardBridge = new DashboardBridge(ApplyHostOpacity, hostInfo: HostInfo);
        core.WebMessageReceived += OnGlassWebMessageReceived;
    }

    private DesktopHostInfo HostInfo() => new("windows", _translucent, _reduceTransparency, _opacity);

    private async void OnGlassWebMessageReceived(object? sender, CoreWebView2WebMessageReceivedEventArgs e)
    {
        try
        {
            if (_dashboardBridge is null)
            {
                return;
            }

            if (!DashboardBridge.IsAllowedDashboardOrigin(e.Source))
            {
                Logging.Log($"DesktopWindow[{WindowId}]: dropped a dashboard web message from a disallowed origin: {e.Source}");
                SecurityEvents.Log("rpc_origin_rejected", "warn", ("channel", "dashboard"), ("origin", SsfwGateway.OriginOf(e.Source)));
                return;
            }

            string text;
            try
            {
                text = e.TryGetWebMessageAsString();
            }
            catch (Exception)
            {
                return;
            }

            var reply = await _dashboardBridge.HandleAsync(e.Source, text).ConfigureAwait(true);
            if (reply is not null && !IsDisposed && Web.CoreWebView2 is { } core)
            {
                core.PostWebMessageAsJson(reply);
            }
        }
        catch (Exception ex)
        {
            Logging.Log($"DesktopWindow[{WindowId}]: dashboard web message handling failed: {ex}");
        }
    }

    public bool OpacityLive => _translucent;

    public bool ApplyHostOpacity(double opacity)
    {
        if (!_translucent)
        {
            return TryPersistOpacity(opacity);
        }

        _opacity = opacity;

        if (!_backdropActive)
        {
            try
            {
                Opacity = opacity;
            }
            catch (Exception ex)
            {
                Logging.Log($"DesktopWindow[{WindowId}]: live Form.Opacity update failed: {ex}");
            }
        }

        return TryPersistOpacity(opacity);
    }

    private bool TryPersistOpacity(double opacity)
    {
        try
        {
            WindowOpacity.Persist(opacity);
            return true;
        }
        catch (Exception ex)
        {
            Logging.Log($"DesktopWindow[{WindowId}]: persisting live opacity failed: {ex}");
            return false;
        }
    }

    public bool ToggleDevTools()
    {
        if (!DevToolsPolicy.AllowedNow() || Web.CoreWebView2 is not { } core)
        {
            return false;
        }

        core.OpenDevToolsWindow();
        return true;
    }

    protected override void OnResizeEnd(EventArgs e)
    {
        base.OnResizeEnd(e);
        PersistFrame();
    }

    protected override void OnMove(EventArgs e)
    {
        base.OnMove(e);
        PersistFrame();
    }

    private void PersistFrame()
    {
        if (_restoringFrame || !_initialized)
        {
            return;
        }

        if (WindowState != FormWindowState.Normal)
        {
            return;
        }

        try
        {
            var b = Bounds;
            Integration.WindowState.SaveWindowFrame(
                WindowId,
                new WindowFrame(b.X, b.Y, b.Width, b.Height));
        }
        catch (Exception ex)
        {
            Logging.Log($"DesktopWindow[{WindowId}]: persist frame failed: {ex}");
        }
    }
}

public static class WindowOpacity
{
    public const double Default = 0.65;

    public static bool TryParse(string? raw, out double opacity)
    {
        opacity = 0;
        if (raw is null)
        {
            return false;
        }

        var s = raw.Trim();
        if (s.Length == 0)
        {
            return false;
        }

        if (!double.TryParse(s, NumberStyles.Float, CultureInfo.InvariantCulture, out var v))
        {
            return false;
        }

        if (double.IsNaN(v) || double.IsInfinity(v) || v < 0 || v > 1)
        {
            return false;
        }

        opacity = v;
        return true;
    }

    public static bool TransparencyEnabled(Func<string, string?> getenv)
    {
        var v = (getenv("SIGMASHAKE_DESKTOP_TRANSPARENT") ?? "").Trim();
        return v == "1" || string.Equals(v, "true", StringComparison.OrdinalIgnoreCase);
    }

    public static (double Opacity, bool Translucent) Resolve(
        Func<string, string?> getenv,
        string? persisted)
    {
        if (TryParse(getenv("SIGMASHAKE_DESKTOP_OPACITY"), out var fromEnv))
        {
            return (fromEnv, fromEnv < 1);
        }

        if (TryParse(persisted, out var fromPref))
        {
            return (fromPref, fromPref < 1);
        }

        if (TransparencyEnabled(getenv))
        {
            return (Default, true);
        }

        return (1.0, false);
    }

    public static string? ReadPersisted(string? prefsPath = null)
    {
        var path = prefsPath ?? Path.Combine(Paths.SigmashakeHome(), "desktop-prefs.json");
        if (!File.Exists(path))
        {
            return null;
        }

        try
        {
            using var doc = JsonDocument.Parse(File.ReadAllText(path));
            if (!doc.RootElement.TryGetProperty("windowOpacity", out var prop))
            {
                return null;
            }

            return prop.ValueKind switch
            {
                JsonValueKind.String => prop.GetString(),
                JsonValueKind.Number => prop.GetRawText(),
                _ => null,
            };
        }
        catch
        {
            return null;
        }
    }

    public static (double Opacity, bool Translucent) ResolveDesktop(
        Func<string, string?> getenv,
        string? persisted,
        bool osTransparencyDisabled)
    {
        var transparentRaw = (getenv("SIGMASHAKE_DESKTOP_TRANSPARENT") ?? "").Trim();
        var explicitlyDisabled = transparentRaw == "0"
            || string.Equals(transparentRaw, "false", StringComparison.OrdinalIgnoreCase);

        double opacity;
        if (TryParse(getenv("SIGMASHAKE_DESKTOP_OPACITY"), out var fromEnv))
        {
            opacity = fromEnv;
        }
        else if (TryParse(persisted, out var fromPref))
        {
            opacity = fromPref;
        }
        else
        {
            opacity = Default;
        }

        if (explicitlyDisabled || opacity >= 1.0 || osTransparencyDisabled)
        {
            return (1.0, false);
        }

        return (opacity, true);
    }

    public static bool OsTransparencyDisabled(Func<RegistryKey>? currentUser = null)
    {
        currentUser ??= RegistryHive.CurrentUser;
        try
        {
            using var key = currentUser().OpenSubKey(
                @"Software\Microsoft\Windows\CurrentVersion\Themes\Personalize", writable: false);
            if (key?.GetValue("EnableTransparency") is int v)
            {
                return v == 0;
            }
        }
        catch
        {
        }

        return false;
    }

    public static double Clamp(double v)
    {
        if (double.IsNaN(v) || double.IsInfinity(v) || v < 0)
        {
            return 0;
        }

        return v > 1 ? 1 : v;
    }

    public static void Persist(double opacity, string? prefsPath = null)
    {
        var path = prefsPath ?? Path.Combine(Paths.SigmashakeHome(), "desktop-prefs.json");
        var dir = Path.GetDirectoryName(path);
        if (!string.IsNullOrEmpty(dir))
        {
            Directory.CreateDirectory(dir);
        }

        JsonObject root;
        if (File.Exists(path))
        {
            try
            {
                root = JsonNode.Parse(File.ReadAllText(path)) as JsonObject ?? new JsonObject();
            }
            catch
            {
                root = new JsonObject();
            }
        }
        else
        {
            root = new JsonObject();
        }

        root["windowOpacity"] = Clamp(opacity);

        var data = root.ToJsonString(new JsonSerializerOptions { WriteIndented = true }) + "\n";
        var tmp = $"{path}.{Environment.ProcessId}.tmp";
        try
        {
            File.WriteAllText(tmp, data);
            if (File.Exists(path))
            {
                File.Replace(tmp, path, null);
            }
            else
            {
                File.Move(tmp, path);
            }
        }
        catch
        {
            try
            {
                File.WriteAllText(path, data);
            }
            catch
            {
            }

            try
            {
                if (File.Exists(tmp))
                {
                    File.Delete(tmp);
                }
            }
            catch
            {
            }
        }
    }
}
