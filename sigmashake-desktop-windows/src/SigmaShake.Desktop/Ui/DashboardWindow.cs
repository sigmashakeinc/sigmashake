using System.Diagnostics.CodeAnalysis;
using Microsoft.Web.WebView2.Core;
using SigmaShake.Desktop.Core;
using SigmaShake.Desktop.Daemon;
using SigmaShake.Desktop.Rpc;
using Ssfw;

namespace SigmaShake.Desktop.Ui;

[ExcludeFromCodeCoverage]
public sealed class DashboardWindow : DesktopWindow
{
    protected override string WindowId => "dashboard";

    private readonly ViewRecovery _recovery;

    private bool _nativePageShown;

    private long _lastNavigationId = -1;
    private string? _lastNavigationUri;
    private string? _lastDashboardSource;

    private bool _probed;

    private CancellationTokenSource? _pending;

    private bool _recreatePending;
    private string? _recreatePageHtml;

    private int _badgeCount;
    private bool _badgeShown;

    private static readonly uint TaskbarButtonCreated = RegisterWindowMessage("TaskbarButtonCreated");

    [System.Runtime.InteropServices.DllImport("user32.dll", CharSet = System.Runtime.InteropServices.CharSet.Unicode)]
    private static extern uint RegisterWindowMessage(string message);

    public DashboardWindow(Action<string?>? onAction = null)
        : base(1280, 800)
    {
        Text = "SigmaShake Desktop";
        _recovery = new ViewRecovery(
            new RecoveryHost(this),
            static () => Environment.TickCount64,
            SsfwGateway.LivePortOrZero,
            Logging.Log);

        if (onAction is not null)
        {
            var menu = AppMenu.Create(AppMenu.Build(DevToolsPolicy.AllowedNow()), onAction);
            Controls.Add(menu);
            MainMenuStrip = menu;
        }
    }

    public void SetPendingBadge(int count)
    {
        _badgeCount = Math.Max(count, 0);
        ApplyBadge();
    }

    private void ApplyBadge()
    {
        if (!IsHandleCreated || !Visible || (_badgeCount == 0 && !_badgeShown))
        {
            return;
        }

        if (TaskbarBadge.Apply(Handle, _badgeCount))
        {
            _badgeShown = _badgeCount > 0;
        }
    }

    protected override void OnShown(EventArgs e)
    {
        base.OnShown(e);
        ApplyBadge();
    }

    protected override void WndProc(ref Message m)
    {
        base.WndProc(ref m);
        if (TaskbarButtonCreated != 0 && m.Msg == TaskbarButtonCreated)
        {
            ApplyBadge();
        }
    }

    public string? CurrentSource
    {
        get
        {
            try
            {
                return Web.CoreWebView2?.Source;
            }
            catch
            {
                return null;
            }
        }
    }

    protected override Task OnCoreReadyAsync(CoreWebView2 core)
    {
        core.PermissionRequested += OnPermissionRequested;

        foreach (var port in PortProbe.DefaultPorts)
        {
            core.AddWebResourceRequestedFilter(
                $"http://127.0.0.1:{port}/api/json/pick-dir", CoreWebView2WebResourceContext.All);
            core.AddWebResourceRequestedFilter(
                $"http://127.0.0.1:{port}/api/json/pick-file", CoreWebView2WebResourceContext.All);
        }
        core.WebResourceRequested += OnPickerDialogRequested;

        core.ProcessFailed += OnProcessFailed;
        core.NavigationStarting += OnNavigationStartingForNativePage;
        core.NavigationCompleted += OnDashboardNavigationCompleted;

        return Task.CompletedTask;
    }

    private static void OnPickerDialogRequested(object? sender, CoreWebView2WebResourceRequestedEventArgs e)
    {
        try
        {
            if (DaemonManager.CurrentServePid() is { } pid)
            {
                NativeMethods.AllowSetForegroundWindow((uint)pid);
            }
        }
        catch (Exception ex)
        {
            Logging.Log($"DashboardWindow: AllowSetForegroundWindow grant failed: {ex}");
        }
    }

    private static class NativeMethods
    {
        [System.Runtime.InteropServices.DllImport("user32.dll", SetLastError = true)]
        [return: System.Runtime.InteropServices.MarshalAs(
            System.Runtime.InteropServices.UnmanagedType.Bool)]
        public static extern bool AllowSetForegroundWindow(uint dwProcessId);
    }

    private void OnPermissionRequested(object? sender, CoreWebView2PermissionRequestedEventArgs e)
    {
        try
        {
            if (!LiveDashboardPort.TryGet(out var port))
            {
                e.State = WebViewPermissionPolicy.Decide(e.PermissionKind, null, 0, AppPackage.IsPackaged);
                return;
            }

            Uri.TryCreate(e.Uri, UriKind.Absolute, out var requestUri);
            e.State = WebViewPermissionPolicy.Decide(e.PermissionKind, requestUri, port, AppPackage.IsPackaged);
        }
        catch (Exception ex)
        {
            Logging.Log($"DashboardWindow: PermissionRequested handler failed: {ex}");
            try { e.State = WebViewPermissionPolicy.Decide(e.PermissionKind, null, 0, AppPackage.IsPackaged); }
            catch (Exception) { }
        }
    }

    public Task LoadAsync(string url)
    {
        return InitializeAsync(WithToken(url), mapAppRoot: false, withBridge: false);
    }

    public void Navigate(string url)
    {
        if (NativePage.FoldIntoRebuild(_recreatePending))
        {
            Logging.Log("DashboardWindow: navigate folded into the waiting web view rebuild");
            return;
        }

        var target = WithToken(url);
        if (Web.CoreWebView2 is { } core)
        {
            core.Navigate(target);
        }
        else
        {
            _ = InitializeAsync(target, mapAppRoot: false, withBridge: false);
        }
    }

    public void Reload()
    {
        if (Web.CoreWebView2 is not { } core)
        {
            return;
        }

        if (NativePage.FoldIntoRebuild(_recreatePending))
        {
            Logging.Log("DashboardWindow: reload folded into the waiting web view rebuild");
            return;
        }

        if (_nativePageShown)
        {
            if (LiveDashboardPort.TryBuildLoopbackUrl("/", out var live))
            {
                Navigate(live);
            }
            else
            {
                ShowServeDown();
            }

            return;
        }

        var decision = DashboardOriginPolicy.DecideReload(core.Source);
        switch (decision.Action)
        {
            case DashboardReloadAction.Navigate:
                core.Navigate(WithToken(decision.Url!));
                return;
            case DashboardReloadAction.Leave:
                LeaveOrigin();
                return;
            default:
                core.Reload();
                return;
        }
    }

    public void LeaveOrigin()
    {
        if (Web.CoreWebView2 is not { } core)
        {
            return;
        }

        try
        {
            void Fill(object? sender, CoreWebView2NavigationCompletedEventArgs args)
            {
                if (!UrlPolicy.IsBlankPage(core.Source))
                {
                    if (args.IsSuccess)
                    {
                        core.NavigationCompleted -= Fill;
                    }
                    return;
                }

                core.NavigationCompleted -= Fill;
                if (!args.IsSuccess)
                {
                    return;
                }

                try
                {
                    var text = System.Text.Json.JsonSerializer.Serialize(DashboardOriginPolicy.ReconnectingText);
                    _ = core.ExecuteScriptAsync(
                        "document.body.style.cssText='font:16px Segoe UI,sans-serif;padding:2em;color:#ccc;background:#111';" +
                        "document.body.textContent=" + text + ";");
                }
                catch (Exception ex)
                {
                    Logging.Log($"DashboardWindow: reconnecting text failed: {ex.Message}");
                }
            }

            core.NavigationCompleted += Fill;
            core.Navigate(DashboardOriginPolicy.BlankUrl);
        }
        catch (Exception ex)
        {
            Logging.Log($"DashboardWindow: leaving the revoked origin failed: {ex}");
        }
    }

    public void ShowServeDown() => ShowServeDown(CurrentSource);

    private void ShowServeDown(string? failedSource) => ShowNativePage(NativePage.ServeDownPage(failedSource));

    private void ShowNativePage(string html)
    {
        var plan = NativePage.PlanNativePage(_recreatePending, html);
        if (!plan.ShowNow)
        {
            _recreatePageHtml = plan.HandedToRebuild;
            return;
        }

        if (plan.CancelPending)
        {
            CancelPending();
        }

        _nativePageShown = true;
        NavigateToNativePage(html);
    }

    private void ShowNativePageAfter(long delayMs, string html)
    {
        var plan = NativePage.PlanNativePage(_recreatePending, html);
        if (!plan.ShowNow)
        {
            _recreatePageHtml = plan.HandedToRebuild;
            return;
        }

        RunAfter(delayMs, () => ShowNativePage(html));
    }

    private void ScheduleRecreate(long delayMs, string? pageHtml)
    {
        _recreatePending = true;
        _recreatePageHtml = pageHtml;
        RunAfter(delayMs, () => _ = RecreateAsync());
    }

    private void CancelPending()
    {
        var cts = Interlocked.Exchange(ref _pending, null);
        if (cts is null)
        {
            return;
        }

        cts.Cancel();
        cts.Dispose();
    }

    private void RunAfter(long delayMs, Action action)
    {
        CancelPending();
        var cts = new CancellationTokenSource();
        _pending = cts;
        _ = Task.Delay(TimeSpan.FromMilliseconds(delayMs), cts.Token).ContinueWith(
            t =>
            {
                if (t.IsCanceled || IsDisposed)
                {
                    return;
                }

                try
                {
                    BeginInvoke(() =>
                    {
                        if (!cts.IsCancellationRequested)
                        {
                            action();
                        }
                    });
                }
                catch (Exception ex)
                {
                    Logging.Log($"DashboardWindow: recovery action could not run: {ex.Message}");
                }
            },
            TaskScheduler.Default);
    }

    private async Task RecreateAsync()
    {
        var pageHtml = _recreatePageHtml;
        try
        {
            string? url = null;
            if (pageHtml is null)
            {
                var decision = DashboardOriginPolicy.DecideReload(_lastDashboardSource);
                if (decision.Action == DashboardReloadAction.Navigate)
                {
                    url = WithToken(decision.Url!);
                }
                else if (LiveDashboardPort.TryBuildLoopbackUrl("/", out var live))
                {
                    url = WithToken(live);
                }
            }

            _nativePageShown = false;
            await RecreateWebAsync(url ?? "").ConfigureAwait(true);

            pageHtml = _recreatePageHtml ?? pageHtml;
            _recreatePending = false;
            _recreatePageHtml = null;
            if (pageHtml is not null)
            {
                ShowNativePage(pageHtml);
            }
            else if (url is null)
            {
                ShowServeDown(_lastDashboardSource);
            }
        }
        catch (Exception ex)
        {
            Logging.Log($"DashboardWindow: new web view after the browser process ended failed: {ex}");
            _recreatePending = false;
            _recreatePageHtml = null;
        }
    }

    private sealed class RecoveryHost : IRecoveryHost
    {
        private readonly DashboardWindow _window;

        public RecoveryHost(DashboardWindow window) => _window = window;

        public void ReloadAfter(long delayMs)
        {
            if (NativePage.FoldIntoRebuild(_window._recreatePending))
            {
                return;
            }

            _window.RunAfter(delayMs, _window.Reload);
        }

        public void RecreateAfter(long delayMs, string? pageHtml) => _window.ScheduleRecreate(delayMs, pageHtml);

        public void ShowPage(string html) => _window.ShowNativePage(html);

        public void ShowPageAfter(long delayMs, string html) => _window.ShowNativePageAfter(delayMs, html);
    }

    private void OnProcessFailed(object? sender, CoreWebView2ProcessFailedEventArgs e)
    {
        try
        {
            Logging.Log($"DashboardWindow: web view process failed: kind={e.ProcessFailedKind} reason={e.Reason} exit={e.ExitCode}");
            _recovery.OnProcessFailed(e.ProcessFailedKind);
        }
        catch (Exception ex)
        {
            Logging.Log($"DashboardWindow: ProcessFailed handler failed: {ex}");
        }
    }

    private void OnNavigationStartingForNativePage(object? sender, CoreWebView2NavigationStartingEventArgs e)
    {
        try
        {
            _lastNavigationId = (long)e.NavigationId;
            _lastNavigationUri = e.Uri;
            if (e.Cancel)
            {
                return;
            }

            var action = NativePage.ReloadLinkAction(_nativePageShown, e.Uri);
            _nativePageShown = action.ShownAfter;
            if (!action.Cancel)
            {
                return;
            }

            e.Cancel = true;
            if (action.NavigateUrl is { } target)
            {
                BeginInvoke(() => Navigate(target));
            }
        }
        catch (Exception ex)
        {
            Logging.Log($"DashboardWindow: NavigationStarting handler failed: {ex}");
        }
    }

    private void OnDashboardNavigationCompleted(object? sender, CoreWebView2NavigationCompletedEventArgs e)
    {
        try
        {
            if (Web.CoreWebView2 is not { } core)
            {
                return;
            }

            var source = (long)e.NavigationId == _lastNavigationId ? _lastNavigationUri : core.Source;
            if (NativePage.IsDataHtml(source) || NativePage.IsDataHtml(core.Source))
            {
                return;
            }

            if (NativePage.IsServeDownFailure(e.IsSuccess, e.WebErrorStatus, source))
            {
                Logging.Log($"DashboardWindow: navigation failed ({e.WebErrorStatus}), showing the serve-down page");
                ShowServeDown(source);
                return;
            }

            if (e.IsSuccess && DashboardOriginPolicy.LoopbackPort(source) is not null)
            {
                _lastDashboardSource = source;
                if (!_probed)
                {
                    _probed = true;
                    _ = RunEngineProbeAsync(core);
                }
            }
        }
        catch (Exception ex)
        {
            Logging.Log($"DashboardWindow: NavigationCompleted handler failed: {ex}");
        }
    }

    private static async Task RunEngineProbeAsync(CoreWebView2 core)
    {
        try
        {
            var raw = await core.ExecuteScriptAsync(SsfwShell.EngineProbeScript).ConfigureAwait(true);
            var verdict = EngineFloor.ProbeVerdict(raw);
            Logging.Log($"DashboardWindow: engine feature probe: {verdict}");
        }
        catch (Exception ex)
        {
            Logging.Log($"DashboardWindow: engine feature probe failed: {ex.Message}");
        }
    }

    protected override void Dispose(bool disposing)
    {
        if (disposing)
        {
            CancelPending();
        }

        base.Dispose(disposing);
    }

    private static string WithToken(string url)
    {
        if (!DashboardOriginPolicy.MayCarryToken(url))
        {
            Logging.Log("DashboardWindow: no token for a URL that is not on the live serve port");
            return url;
        }

        try
        {
            return DashboardToken.WithDashboardToken(url);
        }
        catch (Exception ex)
        {
            Logging.Log($"DashboardWindow: token append failed: {ex}");
            return url;
        }
    }
}
