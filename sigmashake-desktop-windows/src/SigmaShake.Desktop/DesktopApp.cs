using System.Diagnostics;
using System.IO.Pipes;
using System.Text;
using System.Text.Json;
using Microsoft.Win32;
using SigmaShake.Desktop.Core;
using SigmaShake.Desktop.Daemon;
using SigmaShake.Desktop.Integration;
using SigmaShake.Desktop.Rpc;
using SigmaShake.Desktop.Ui;
using SigmaShake.Desktop.Update;
using System.Diagnostics.CodeAnalysis;

namespace SigmaShake.Desktop;

[ExcludeFromCodeCoverage]
public sealed class DesktopApp : ApplicationContext, ISetupHost, IWizardHost
{
    private const string PipeName = "sigmashake-desktop";

    private readonly SynchronizationContext _ui;
    private readonly int _uiThreadId;

    private SetupWindow? _setupWindow;
    private DashboardWindow? _mainWindow;
    private WizardWindow? _wizardWindow;

    private readonly TrayController _tray;
    private readonly DaemonManager _daemon = DaemonManager.CreateForShell();
    private DaemonHandles? _daemonHandles;
    private readonly ChildDaemonSupervisor _children = new();
    private readonly PortRevokeReactor _revokeReactor;
    private readonly Updater _updater;

    private SetupStatus? _lastSetupStatus;

    private bool _startupInFlight;
    private readonly object _startupGate = new();

    private readonly List<string> _pendingFileOpens = new();
    private readonly object _pendingGate = new();

    private CancellationTokenSource? _pipeCts;
    private bool _shuttingDown;

    private ShutdownSignals? _signals;

    private readonly PendingNavigation _pendingNavigation = new();

    private ProtectionStatus? _protectionStatus;
    private CancellationTokenSource? _protectionPollCts;
    private long _lastNotifiedTamperEventAt = -1;

    private MemoryProtectionStatus? _memoryProtectionStatus;
    private long _lastNotifiedMemoryTamperEventAt = -1;

    private SsgUpdateInfo? _ssgUpdate;
    private string? _lastNotifiedSsgUpdateVersion;

    private int _pendingCount;
    private CancellationTokenSource? _pendingPollCts;

    private CancellationTokenSource? _terminalExecCts;

    private readonly WakeRefresh _wake;

    public DesktopApp(string[] args)
    {
        _ui = SynchronizationContext.Current ?? new WindowsFormsSynchronizationContext();
        _uiThreadId = Environment.CurrentManagedThreadId;

        Logging.Log(
            $"SigmaShake Desktop starting — version={AppInfo.Version} platform=win32 arch={AppInfo.Arch}");
        Telemetry.Shared.Emit(TelemetryEvent.AppStart, daemonHealthy: false);

        _updater = new Updater(() => DashboardPort, RefreshTray);
        _updater.QuitRequested += OnUpdaterQuitRequested;
        _revokeReactor = CreateRevokeReactor();
        _daemon.PortRevoked += _revokeReactor.OnPortRevoked;

        TrayController tray;
        try
        {
            tray = new TrayController(HandleAppAction);
        }
        catch (Exception e)
        {
            Logging.Log($"fatal: setupTray threw: {e}");
            tray = new TrayController(HandleAppAction);
        }
        _tray = tray;
        RefreshTray();

        try
        {
            _signals = ShutdownSignals.Install(OnShutdownSignal);
        }
        catch (Exception e)
        {
            Logging.Log($"shutdown signals threw: {e}");
        }

        RunInstallChecks();

        try
        {
            StartPipeListener();
        }
        catch (Exception e)
        {
            Logging.Log($"startPipeListener threw: {e}");
        }

        try
        {
            ShowSetupWindow();
        }
        catch (Exception e)
        {
            Logging.Log($"showSetupWindow threw: {e}");
        }

        try
        {
            if (AppPackage.IsPackaged)
            {
                Logging.Log("startUpdater: skipped — packaged (MSIX / Microsoft Store) build; updates are delivered by the Store.");
            }
            else
            {
                _updater.Start();
            }
        }
        catch (Exception e)
        {
            Logging.Log($"startUpdater threw: {e}");
        }

        try
        {
            if (OssNotice.ShowBuiltInOnce())
            {
                Logging.Log($"notice: shown once (id={OssNotice.BuiltInId})");
            }
        }
        catch (Exception e)
        {
            Logging.Log($"notice threw: {e}");
        }

        _ = Task.Run(CheckEngineFloor);

        _wake = new WakeRefresh(
            static () => Environment.TickCount64,
            CheckServeHealthAsync,
            () => RunOnUi(ReloadViewAfterWake),
            () => RunOnUi(ShowServeDownAfterWake),
            Logging.Log);
        SystemEvents.PowerModeChanged += OnPowerModeChanged;

        _ = StartupSequenceAsync().ContinueWith(
            t =>
            {
                Logging.Log($"startup error: {t.Exception?.GetBaseException()}");
                EmitSetupStatus(new SetupStatus
                {
                    Status = "error",
                    Stage = "daemon-failed",
                    Message = t.Exception?.GetBaseException().Message,
                });
            },
            TaskContinuationOptions.OnlyOnFaulted);

        try
        {
            RouteArgv(args);
        }
        catch (Exception e)
        {
            Logging.Log($"route initial argv threw: {e}");
        }
    }

    private void CheckEngineFloor()
    {
        try
        {
            var check = EngineFloor.EvaluateLive(Logging.Log);
            Logging.Log(
                $"engine floor: version={check.Record.Version} floor={check.Record.Floor} status={check.Record.Status}");
            if (check.Warning.Length == 0)
            {
                return;
            }

            RunOnUi(() => Dialogs.ShowWarning("SigmaShake Desktop - WebView2 Runtime", check.Warning));
        }
        catch (Exception e)
        {
            Logging.Log($"engine floor check failed: {e}");
        }
    }

    private void OnPowerModeChanged(object? sender, PowerModeChangedEventArgs e)
    {
        if (!WakeRefresh.IsResume(e.Mode) || _shuttingDown)
        {
            return;
        }

        _ = _wake.OnResumeAsync().ContinueWith(
            t => Logging.Log($"wake refresh failed: {t.Exception?.GetBaseException()}"),
            TaskContinuationOptions.OnlyOnFaulted);
    }

    private static async Task<bool> CheckServeHealthAsync(TimeSpan timeout)
    {
        if (!LiveDashboardPort.TryGet(out var port))
        {
            return false;
        }

        return await PortProbe.ProbePortAsync(port, (int)timeout.TotalMilliseconds).ConfigureAwait(false);
    }

    private void ReloadViewAfterWake()
    {
        _mainWindow?.Reload();
    }

    private void ShowServeDownAfterWake()
    {
        _mainWindow?.ShowServeDown();
    }

    private void ShowSetupWindow()
    {
        var w = new SetupWindow(this, _pendingNavigation);
        _setupWindow = w;
        w.Show();
        _ = w.LoadAsync().ContinueWith(
            t => OnSetupWindowLoadFailed(t.Exception?.GetBaseException()),
            TaskContinuationOptions.OnlyOnFaulted);
    }

    private void OnSetupWindowLoadFailed(Exception? error)
    {
        Logging.Log($"setup window load failed: {error}");
        if (!WebView2Runtime.IsRuntimeMissing(error))
        {
            return;
        }

        RunOnUi(() =>
        {
            CloseSetupWindow();
            try
            {
                MessageBox.Show(
                    WebView2Runtime.MissingRuntimeMessage,
                    "SigmaShake Desktop - WebView2 runtime required",
                    MessageBoxButtons.OK,
                    MessageBoxIcon.Warning);
            }
            catch (Exception e)
            {
                Logging.Log($"webview2-missing dialog failed: {e}");
            }
        });
    }

    private void EmitSetupStatus(SetupStatus payload)
    {
        _lastSetupStatus = payload;
        try
        {
            _setupWindow?.EmitStatus(payload);
        }
        catch (Exception e)
        {
            Logging.Log($"emitSetupStatus failed: {e}");
        }
    }

    public async Task StartupSequenceAsync(bool forceRespawn = false)
    {
        lock (_startupGate)
        {
            if (_startupInFlight)
            {
                Logging.Log("startupSequence already in flight — ignoring duplicate trigger");
                return;
            }
            _startupInFlight = true;
        }
        try
        {
            await RunStartupSequenceAsync(forceRespawn).ConfigureAwait(false);
        }
        finally
        {
            lock (_startupGate)
            {
                _startupInFlight = false;
            }
        }
    }

    private static string? ResolveVerifiedSsg()
    {
        var path = SsgPath.ResolveSsgBinary();
        var refusal = AuthenticodeVerifier.CheckBundledSsg(path, AppContext.BaseDirectory, Environment.ProcessPath);
        if (refusal is null)
        {
            return path;
        }

        Logging.Log($"ssg: refused to start {path}: {refusal}");
        return null;
    }

    private static void RunInstallChecks()
    {
        _ = Task.Run(() => DuplicateInstallDetector.Check());
        _ = Task.Run(() =>
        {
            var result = PathRegistration.Ensure(PathRegistration.Defaults());
            Logging.Log($"path-registration: {result.Status} - {result.Detail}");
        });
    }

    private async Task RunStartupSequenceAsync(bool forceRespawn = false)
    {
        var controller = new StartupController(
            resolveSsg: ResolveVerifiedSsg,
            ssgEnv: SsgPath.SsgEnv,
            startDaemon: (path, env) => _daemon.StartAsync(path, env, forceRespawn),
            onDaemonStarted: h =>
            {
                _daemonHandles = h;
                if (h.DashboardPort > 0)
                {
                    LiveDashboardPort.Set(h.DashboardPort);
                }
                RunOnUi(RemapDashboardIfNeeded);
            },
            emitStatus: EmitSetupStatus,
            wizardComplete: WizardState.IsComplete,
            refreshTray: RefreshTray,
            openWizard: () => RunOnUiSync(ShowWizardWindowCore),
            openMainAndFlush: () => RunOnUiSync(() =>
            {
                ShowMainWindowCore("");
                FlushPendingFileOpens();
            }),
            scheduleSplashClose: () =>
            {
                _ = Task.Delay(400).ContinueWith(_ => RunOnUi(CloseSetupWindow));
            },
            startChildDaemons: handles => _ = Task.Run(async () =>
            {
                try { await _children.StartAllAsync(handles).ConfigureAwait(false); }
                catch (Exception e) { Logging.Log($"child daemons: start failed: {e.Message}"); }
            }));
        await controller.RunAsync().ConfigureAwait(false);

        if (_daemonHandles is not null)
        {
            StartProtectionHealthPoll();
            StartPendingAskPoll();
            StartTerminalExecPoll();
            StartDaemonHealthMonitor();
        }
    }

    private void StartDaemonHealthMonitor()
    {
        var ssgPath = SsgPath.ResolveSsgBinary();
        if (ssgPath is not null)
        {
            _daemon.StartHealthMonitor(ssgPath, SsgPath.SsgEnv());
        }
    }

    private const int ProtectionPollIntervalMs = 30_000;

    private void StartProtectionHealthPoll()
    {
        _protectionPollCts?.Cancel();
        var cts = new CancellationTokenSource();
        _protectionPollCts = cts;
        _ = ProtectionHealthLoopAsync(cts.Token);
    }

    private async Task ProtectionHealthLoopAsync(CancellationToken ct)
    {
        try
        {
            await PollProtectionHealthOnceAsync().ConfigureAwait(false);
            while (!ct.IsCancellationRequested)
            {
                await Task.Delay(ProtectionPollIntervalMs, ct).ConfigureAwait(false);
                await PollProtectionHealthOnceAsync().ConfigureAwait(false);
            }
        }
        catch (OperationCanceledException)
        {
        }
        catch (Exception e)
        {
            Logging.Log($"configguard: protection poll loop ended: {e}");
        }
    }

    private async Task PollProtectionHealthOnceAsync()
    {
        var port = DashboardPort;
        if (port is null) return;

        var status = await DaemonManager.ProbeConfigGuardHealthAsync(port.Value).ConfigureAwait(false);
        _protectionStatus = status;

        var memStatus = await DaemonManager.ProbeMemoryGuardHealthAsync(port.Value).ConfigureAwait(false);
        _memoryProtectionStatus = memStatus;

        var ssg = await DaemonManager.ProbeSsgUpdateAsync(port.Value).ConfigureAwait(false);
        _ssgUpdate = ssg is { Available: true, Latest: { Length: > 0 } latest }
            ? new SsgUpdateInfo(latest)
            : null;

        RefreshTray();

        if (status.IsTamper && status.LastEventAt > _lastNotifiedTamperEventAt)
        {
            _lastNotifiedTamperEventAt = status.LastEventAt;
            RunOnUi(() => _tray.ShowBalloon(
                "SigmaShake",
                "AI-agent config tamper detected - open the dashboard to review",
                clickAction: "config-guard",
                securityAlert: true));
            Logging.Log(
                $"configguard: tamper detected (eventAt={status.LastEventAt}, " +
                $"criticalOpen={status.DriftCriticalOpen}) - notified");
        }

        if (memStatus.IsTamper && memStatus.LastEventAt > _lastNotifiedMemoryTamperEventAt)
        {
            _lastNotifiedMemoryTamperEventAt = memStatus.LastEventAt;
            RunOnUi(() => _tray.ShowBalloon(
                "SigmaShake",
                "AI-agent memory tamper detected - open the dashboard to review",
                clickAction: "memory-guard",
                securityAlert: true));
            Logging.Log(
                $"memoryguard: tamper detected (eventAt={memStatus.LastEventAt}, " +
                $"criticalOpen={memStatus.DriftCriticalOpen}) - notified");
        }

        if (!AppPackage.IsPackaged
            && _ssgUpdate is { Version: { Length: > 0 } ssgVersion }
            && ssgVersion != _lastNotifiedSsgUpdateVersion
            && !UpdateState.AlreadySsgNotified(ssgVersion))
        {
            _lastNotifiedSsgUpdateVersion = ssgVersion;
            UpdateState.MarkSsgNotified(ssgVersion);
            RunOnUi(() => _tray.ShowBalloon(
                "SigmaShake",
                $"SSG update available - v{ssgVersion}. Open the dashboard to update.",
                clickAction: "update-ssg"));
            Logging.Log($"ssg-update: update available (v{ssgVersion}) - notified");
        }
    }

    private void StartPendingAskPoll()
    {
        _pendingPollCts?.Cancel();
        var poller = new PendingAskPoller(
            getPort: () => DashboardPort,
            showBalloon: (title, body, clickAction) =>
                RunOnUi(() => _tray.ShowBalloon(title, body, clickAction)),
            setPendingCount: count =>
            {
                _pendingCount = count;
                RefreshTray();
                RunOnUi(() => _tray.SetPulsing(TrayPulse.ShouldPulse(count)));
                RunOnUi(() => _mainWindow?.SetPendingBadge(count));
            });
        _pendingPollCts = poller.Start();
    }

    private void StartTerminalExecPoll()
    {
        _terminalExecCts?.Cancel();
        var poller = new TerminalExecPoller(
            getPort: () => DashboardPort,
            readToken: TokenReader.ReadToken,
            onEvent: ev =>
                RunOnUi(() => NavigateToTerminal(ev.SessionId)));
        _terminalExecCts = poller.Start();
    }

    private void NavigateToTerminal(string sessionId)
    {
        var path = "/plugins/terminal";
        if (!string.IsNullOrEmpty(sessionId))
        {
            path += "?id=" + Uri.EscapeDataString(sessionId);
        }

        if (_mainWindow is { } w)
        {
            if (!TryResolveDashboardPort(out var livePort))
            {
                Logging.Log("terminal-exec: no live dashboard port — skipping navigate");
                return;
            }
            var url = DashboardToken.WithDashboardToken(
                LiveDashboardPort.BuildLoopbackUrl(livePort, path));
            w.Navigate(url);
            FocusWindow(w);
        }
        else
        {
            ShowMainWindowCore(path);
        }

        Logging.Log($"terminal-exec: navigated to {path}");
    }

    private void CloseSetupWindow()
    {
        try
        {
            _setupWindow?.Close();
            _setupWindow?.Dispose();
        }
        catch (Exception e)
        {
            Logging.Log($"closeSetupWindow failed: {e}");
        }
        _setupWindow = null;
    }

    public void HandleAppAction(string? action)
    {
        RunOnUi(() =>
        {
            switch (action)
            {
                case "open":
                    ShowMainWindow();
                    break;
                case "workspace":
                    ShowMainWindow("/plugins/workspace/");
                    break;
                case "plugins":
                    ShowMainWindow("/plugins");
                    break;
                case "reload":
                    ReloadMainWindow();
                    break;
                case "wizard":
                    ShowWizardWindow();
                    break;
                case "feedback":
                    ShowMainWindow("/support");
                    break;
                case "logs":
                    OpenStartupLog();
                    break;
                case "site":
                    OpenExternal("https://sigmashake.com");
                    break;
                case "docs":
                    OpenExternal(AppInfo.DocsUrl);
                    break;
                case "privacy":
                    OpenExternal("https://sigmashake.com/privacy");
                    break;
                case "apply-update":
                    _ = _updater.ApplyPendingUpdateAsync().ContinueWith(
                        t => Logging.Log($"apply-update failed: {t.Exception?.GetBaseException()}"),
                        TaskContinuationOptions.OnlyOnFaulted);
                    break;
                case "update-ssg":
                    if (AppPackage.IsPackaged)
                    {
                        Logging.Log("update-ssg: ignored - packaged (MSIX / Microsoft Store) build; the Store owns updates.");
                        break;
                    }
                    ShowMainWindow("/?update=ssg");
                    break;
                case "config-guard":
                    ShowMainWindow("/config-guard");
                    break;
                case "memory-guard":
                    ShowMainWindow("/memory-guard");
                    break;
                case "pending-approval":
                    ShowMainWindow();
                    break;
                case "autostart-toggle":
                    HandleAutostartToggle();
                    break;
                case TrayController.NotificationsToggleAction:
                    HandleNotificationsToggle();
                    break;
                case "rollback":
                    RollbackFromTray();
                    break;
                case "change-governed-folder":
                    ChangeGovernedFolder();
                    break;
                case "gpu-accel-toggle":
                    HandleGpuAccelToggle();
                    break;
                case "keep-sessions-toggle":
                    HandleKeepSessionsToggle();
                    break;
                case "new-window":
                    ShowMainWindow();
                    break;
                case "close-window":
                    _mainWindow?.Close();
                    break;
                case "minimize":
                    if (_mainWindow is { } minimizing)
                    {
                        minimizing.WindowState = FormWindowState.Minimized;
                    }
                    break;
                case "zoom":
                    if (_mainWindow is { } zooming)
                    {
                        zooming.WindowState = AppMenu.Zoomed(zooming.WindowState);
                    }
                    break;
                case "toggle-devtools":
                    if (_mainWindow?.ToggleDevTools() != true)
                    {
                        Logging.Log("toggle-devtools: the inspector is off in this build (set SSG_DESKTOP_DEVTOOLS=1 to turn it on)");
                    }
                    break;
                case "about":
                    Dialogs.ShowAbout();
                    break;
                case "quit":
                    GracefulShutdown();
                    break;
                case "quit-and-stop":
                    if (AppPackage.IsPackaged)
                    {
                        Logging.Log("quit-and-stop: ignored - packaged (MSIX / Microsoft Store) build; use Quit.");
                        break;
                    }
                    _ = QuitAndStopAsync();
                    break;
                default:
                    if (Menus.OpacityForAction(action) is { } opacity)
                    {
                        HandleOpacityPreset(opacity);
                    }
                    break;
            }
        });
    }

    private void HandleNotificationsToggle()
    {
        try
        {
            var next = !NotificationPreference.IsEnabled();
            NotificationPreference.SetEnabled(next);
            Logging.Log($"notifications-toggle: now {(next ? "on" : "off")}");
            RefreshTray();
        }
        catch (Exception e)
        {
            Logging.Log($"notifications-toggle failed: {e}");
        }
    }

    private void HandleGpuAccelToggle()
    {
        try
        {
            var current = GpuAccel.Resolve(Environment.GetEnvironmentVariable, Autostart.ReadGpuAccelPref());
            var next = GpuAccel.Toggled(current);
            Autostart.WriteGpuAccelPref(next);
            Logging.Log($"gpu-accel-toggle: {(current.Length == 0 ? "default" : current)} -> {next} (applies after a restart)");
            RefreshTray();
            Toasts.ShowNotification(
                next == "off" ? "GPU acceleration off" : "GPU acceleration on",
                "The change applies the next time SigmaShake Desktop starts.");
        }
        catch (Exception e)
        {
            Logging.Log($"gpu-accel-toggle failed: {e}");
        }
    }

    private void HandleKeepSessionsToggle()
    {
        try
        {
            var result = KeepSessions.Toggle(
                AppPackage.IsPackaged, KeepSessions.IsEnabled, KeepSessions.SetEnabled, _daemon.ApplyKeepSessions);
            if (!result.Changed)
            {
                Logging.Log("keep-sessions-toggle: ignored - packaged (MSIX / Microsoft Store) build; a quit ends the ssg children.");
                return;
            }

            Logging.Log($"keep-sessions-toggle: now {(result.Enabled ? "on" : "off")}, applied={result.Applied}");
            RefreshTray();
            var (title, body) = KeepSessions.ToastText(result);
            Toasts.ShowNotification(title, body);
        }
        catch (Exception e)
        {
            Logging.Log($"keep-sessions-toggle failed: {e}");
        }
    }

    private void HandleOpacityPreset(double value)
    {
        try
        {
            if (_mainWindow is { } window)
            {
                window.ApplyHostOpacity(value);
            }
            else
            {
                WindowOpacity.Persist(value);
            }

            _opacityState = null;
            Logging.Log($"window-opacity: preset {value.ToString("0.##", System.Globalization.CultureInfo.InvariantCulture)}");
            RefreshTray();
        }
        catch (Exception e)
        {
            Logging.Log($"window-opacity preset failed: {e}");
        }
    }

    private (double Opacity, bool Translucent)? _opacityState;

    private (double Opacity, bool Translucent) OpacityState() =>
        _opacityState ??= WindowOpacity.ResolveDesktop(
            Environment.GetEnvironmentVariable,
            WindowOpacity.ReadPersisted(),
            WindowOpacity.OsTransparencyDisabled());

    private void HandleAutostartToggle()
    {
        if (AppPackage.IsPackaged)
        {
            Logging.Log("autostart-toggle: ignored - packaged (MSIX) build; HKCU Run is virtualized. Manage start-at-login from Windows Settings > Apps > Startup.");
            return;
        }

        try
        {
            var before = Autostart.Status();
            var result = Autostart.SetEnabled(!before.Enabled);
            Logging.Log(
                $"autostart-toggle: {before.Enabled} -> {result.Enabled} " +
                $"(method={result.Method}) {result.Message}");
            RefreshTray();
            try
            {
                Toasts.ShowNotification(
                    result.Enabled ? "Start at Login enabled" : "Start at Login disabled",
                    result.Enabled
                        ? "SigmaShake Desktop will start automatically next time you sign in. Toggle off any time from the tray menu."
                        : "SigmaShake Desktop will not start automatically. Re-enable any time from the tray menu.");
            }
            catch (Exception e)
            {
                Logging.Log($"autostart-toggle notification failed: {e}");
            }
        }
        catch (Exception e)
        {
            Logging.Log($"autostart-toggle failed: {e}");
        }
    }

    private static void OpenExternal(string url)
    {
        try
        {
            ExternalLauncher.TryOpenTrusted(url);
        }
        catch (Exception e)
        {
            Logging.Log($"openExternal failed for {url}: {e}");
        }
    }

    public void ShowMainWindow(string path = "")
    {
        RunOnUi(() => ShowMainWindowCore(path));
    }

    private void ShowMainWindowCore(string path)
    {
        if (_daemonHandles is null || !TryResolveDashboardPort(out var port))
        {
            Logging.Log("ShowMainWindow: daemon/live-port not ready — re-triggering startup sequence");
            _ = StartupSequenceAsync(forceRespawn: false).ContinueWith(
                t => Logging.Log($"ShowMainWindow recovery startup error: {t.Exception?.GetBaseException()}"),
                TaskContinuationOptions.OnlyOnFaulted);
            return;
        }
        path = _pendingNavigation.ResolveDashboardPath(path);
        var url = DashboardToken.WithDashboardToken(LiveDashboardPort.BuildLoopbackUrl(port, path));

        var plan = Menus.PlanMainWindow(_mainWindow is not null, path);
        if (plan != "create" && _mainWindow is { } existing)
        {
            if (plan == "navigate"
                || LiveDashboardPort.SourceNeedsRemap(existing.CurrentSource, port))
            {
                existing.Navigate(url);
            }
            FocusWindow(existing);
            return;
        }

        var w = new DashboardWindow(HandleAppAction);
        _mainWindow = w;
        w.FormClosed += (_, _) => _mainWindow = null;
        w.Show();
        w.SetPendingBadge(_pendingCount);
        _ = w.LoadAsync(url).ContinueWith(
            t => Logging.Log($"main window load failed: {t.Exception?.GetBaseException()}"),
            TaskContinuationOptions.OnlyOnFaulted);
    }

    private void RemapDashboardIfNeeded()
    {
        if (_mainWindow is not { } w) return;
        if (!TryResolveDashboardPort(out var port)) return;
        var source = w.CurrentSource;
        if (!LiveDashboardPort.SourceNeedsRemap(source, port)) return;
        var url = DashboardToken.WithDashboardToken(
            LiveDashboardPort.RemapSourceUrl(source, port));
        Logging.Log($"dashboard: remapping WebView onto live :{port} (was {source})");
        w.Navigate(url);
    }

    private bool TryResolveDashboardPort(out int port)
    {
        return LiveDashboardPort.TryResolve(_daemonHandles?.DashboardPort, out port);
    }

    private void ReloadMainWindow()
    {
        if (_daemonHandles is null) return;
        if (!TryResolveDashboardPort(out _))
        {
            Logging.Log("ReloadMainWindow: no live port (revoked or unknown) - not reloading, no token");
            _revokeReactor.OnNoLivePort("ReloadMainWindow");
            return;
        }
        if (_mainWindow is { } w)
        {
            w.Reload();
            return;
        }
        ShowMainWindow();
    }

    private PortRevokeReactor CreateRevokeReactor() => new(
        runOnUi: RunOnUi,
        windowSource: () => _mainWindow?.CurrentSource,
        leaveOrigin: () =>
        {
            if (_mainWindow is { } w)
            {
                Logging.Log("dashboard: the port of the window is held by another process - the window leaves that origin");
                w.LeaveOrigin();
            }
        },
        recoverStartup: RecoverStartup);

    private void RecoverStartup(string why)
    {
        Logging.Log($"{why}: re-triggering the startup sequence");
        _ = StartupSequenceAsync(forceRespawn: false).ContinueWith(
            t => Logging.Log($"{why} recovery startup error: {t.Exception?.GetBaseException()}"),
            TaskContinuationOptions.OnlyOnFaulted);
    }

    public void ShowWizardWindow()
    {
        RunOnUi(ShowWizardWindowCore);
    }

    private void ShowWizardWindowCore()
    {
        if (_wizardWindow is { } existing)
        {
            FocusWindow(existing);
            return;
        }
        var w = new WizardWindow(this);
        _wizardWindow = w;
        w.FormClosed += (_, _) => _wizardWindow = null;
        w.Show();
        _ = w.LoadAsync().ContinueWith(
            t => Logging.Log($"wizard window load failed: {t.Exception?.GetBaseException()}"),
            TaskContinuationOptions.OnlyOnFaulted);
    }

    private static void FocusWindow(Form w)
    {
        try
        {
            if (w.WindowState == FormWindowState.Minimized)
            {
                w.WindowState = FormWindowState.Normal;
            }
            w.Show();
            w.Activate();
            w.BringToFront();
        }
        catch (Exception e)
        {
            Logging.Log($"focusWindow failed: {e}");
        }
    }

    public void RefreshTray()
    {
        bool? autostartEnabled = null;
        if (!AppPackage.IsPackaged)
        {
            try
            {
                autostartEnabled = Autostart.Status().Enabled;
            }
            catch (Exception e)
            {
                Logging.Log($"autostart.status failed: {e}");
            }
        }

        UpdateInfo? update = !AppPackage.IsPackaged && _updater.UpdateReadyToApply
            ? new UpdateInfo(_updater.PendingVersion)
            : null;

        SsgUpdateInfo? ssgUpdate = AppPackage.IsPackaged ? null : _ssgUpdate;

        bool? gpuAccelEnabled = null;
        double? windowOpacity = null;
        var opacityLive = true;
        try
        {
            gpuAccelEnabled = GpuAccel.IsEnabled(
                GpuAccel.Resolve(Environment.GetEnvironmentVariable, Autostart.ReadGpuAccelPref()));
            var (opacity, translucent) = OpacityState();
            windowOpacity = opacity;
            opacityLive = _mainWindow?.OpacityLive ?? translucent;
        }
        catch (Exception e)
        {
            Logging.Log($"tray display choices failed: {e.Message}");
        }

        var state = new TrayMenuState(
            AppInfo.Version, update, autostartEnabled, _protectionStatus, ssgUpdate,
            _memoryProtectionStatus, _pendingCount,
            GpuAccelEnabled: gpuAccelEnabled,
            WindowOpacity: windowOpacity,
            OpacityLive: opacityLive,
            StoreLane: AppPackage.IsPackaged,
            KeepSessionsEnabled: KeepSessions.TrayState(AppPackage.IsPackaged));

        RunOnUi(() =>
        {
            try
            {
                _tray.Refresh(state);
            }
            catch (Exception e)
            {
                Logging.Log($"refreshTrayMenu failed: {e}");
            }
        });
    }

    public SetupStatus? LastStatus => _lastSetupStatus;

    string ISetupHost.Version => AppInfo.Version;

    public Task RetryStartupAsync() => StartupSequenceAsync(forceRespawn: false);

    public void OpenStartupLog()
    {
        try
        {
            var path = Logging.LogFilePathForToday();
            Process.Start(new ProcessStartInfo { FileName = path, UseShellExecute = true });
        }
        catch (Exception e)
        {
            Logging.Log($"openStartupLog failed: {e}");
        }
    }

    public void OpenExternalUrl(string url) => OpenExternal(url);

    public int? DashboardPort => LiveDashboardPort.Resolve(_daemonHandles?.DashboardPort);

    public string DefaultProjectDir() => GovernedFolders.PrimaryGovernedPath() ?? Core.ProjectDir.Resolve();

    public (bool ok, string? path, string? reason) PickDirectory(string startDir, string title)
    {
        var picked = Dialogs.PickDirectory(startDir, title);
        if (picked.ok && !string.IsNullOrEmpty(picked.path))
        {
            RecordGovernedFolder(picked.path);
        }

        return picked;
    }

    private static void RecordGovernedFolder(string path)
    {
        if (GovernedFolders.Store(path) && GovernedFolders.RecordPrimary(path))
        {
            Logging.Log("governed-folder: recorded the folder that the user chose");
        }
    }

    private void ChangeGovernedFolder()
    {
        var current = GovernedFolders.PrimaryGovernedPath() ?? Core.ProjectDir.Resolve();
        var (ok, path, _) = Dialogs.PickDirectory(current, "Choose the governed folder for SigmaShake");
        if (ok && !string.IsNullOrEmpty(path))
        {
            RecordGovernedFolder(path);
        }
    }

    public void FlushPendingFileOpens()
    {
        if (_daemonHandles is null) return;
        if (!WizardState.IsComplete()) return;

        List<string> drained;
        lock (_pendingGate)
        {
            if (_pendingFileOpens.Count == 0) return;
            drained = new List<string>(_pendingFileOpens);
            _pendingFileOpens.Clear();
        }

        foreach (var p in drained)
        {
            if (string.IsNullOrEmpty(p)) continue;
            var target = $"/plugins/workspace/?openFile={Uri.EscapeDataString(p)}";
            Logging.Log($"open-url routing to {target}");
            ShowMainWindow(target);
        }
    }

    public void CloseWizard()
    {
        RunOnUi(() =>
        {
            try
            {
                _wizardWindow?.Close();
                _wizardWindow?.Dispose();
            }
            catch (Exception e)
            {
                Logging.Log($"closeWizard failed: {e}");
            }
            _wizardWindow = null;
        });
    }

    private void RouteArgv(string[] args)
    {
        foreach (var intent in ArgvRouter.Classify(args))
        {
            if (intent.Kind == ArgIntentKind.RaiseDashboard)
            {
                Logging.Log("open-url received (sigmashake:// deep link)");
                if (_daemonHandles is not null && WizardState.IsComplete())
                {
                    ShowMainWindow();
                }
                else
                {
                    Logging.Log("open-url: setup is active, the link is queued for the dashboard");
                    HandOffNavigationToSetup(PendingNavigation.DashboardRoot);
                }
            }
            else
            {
                Logging.Log($"open-file received: {intent.Path}");
                lock (_pendingGate)
                {
                    _pendingFileOpens.Add(intent.Path!);
                }
                FlushPendingFileOpens();
            }
        }
    }

    private void StartPipeListener()
    {
        _pipeCts = new CancellationTokenSource();
        var token = _pipeCts.Token;
        _ = Task.Run(() => PipeListenLoopAsync(token), token);
    }

    private async Task PipeListenLoopAsync(CancellationToken token)
    {
        while (!token.IsCancellationRequested)
        {
            try
            {
                using var server = ArgvPipe.CreateServer(PipeName);

                var forwarded = await ArgvPipe.ReceiveOneAsync(server, token).ConfigureAwait(false);

                if (forwarded is { Length: > 0 })
                {
                    Logging.Log($"[single-instance] received forwarded argv ({forwarded.Length} item(s))");
                    RunOnUi(() => RouteArgv(forwarded));
                }
            }
            catch (OperationCanceledException)
            {
                return;
            }
            catch (Exception e)
            {
                Logging.Log($"[single-instance] pipe listener error: {e.Message}");
                try { await Task.Delay(250, token).ConfigureAwait(false); }
                catch (OperationCanceledException) { return; }
            }
        }
    }

    private void OnUpdaterQuitRequested()
    {
        RunOnUi(() => GracefulShutdown("update"));
    }

    private void OnShutdownSignal(string source)
    {
        using var done = new ManualResetEventSlim(false);
        RunOnUi(() =>
        {
            try
            {
                GracefulShutdown(source);
            }
            finally
            {
                done.Set();
            }
        });
        if (!done.Wait(TimeSpan.FromSeconds(4)))
        {
            Logging.Log($"shutdown: the graceful path for {source} did not finish in 4 s");
        }
    }

    private static readonly TimeSpan StopServeWait = TimeSpan.FromSeconds(3);

    private async Task QuitAndStopAsync()
    {
        try
        {
            var stopped = await _daemon.StopOwnedAsync(_daemonHandles, StopServeWait).ConfigureAwait(false);
            Logging.Log(stopped
                ? "quit-and-stop: stopped the ssg processes that this shell started"
                : "quit-and-stop: no ssg process of this shell to stop (none started, or adopted)");
        }
        catch (Exception e)
        {
            Logging.Log($"quit-and-stop: stop failed: {e}");
        }

        RunOnUi(() => GracefulShutdown("quit-and-stop"));
    }

    private void RollbackFromTray()
    {
        try
        {
            var restored = RollbackFlow.Run(
                AppPackage.IsPackaged,
                AppInfo.Version,
                () => Rollback.Check(AppInfo.Version, AppPackage.IsPackaged),
                () => Rollback.Perform(Environment.ProcessPath ?? "", AppInfo.Version, AppPackage.IsPackaged),
                (title, text) => MessageBox.Show(
                    text, title, MessageBoxButtons.YesNo, MessageBoxIcon.Question, MessageBoxDefaultButton.Button2)
                    == DialogResult.Yes,
                (text, warning) => MessageBox.Show(
                    text, RollbackFlow.Title, MessageBoxButtons.OK,
                    warning ? MessageBoxIcon.Warning : MessageBoxIcon.Information));
            if (restored)
            {
                GracefulShutdown("rollback");
            }
        }
        catch (Exception e)
        {
            Logging.Log($"rollback from the tray failed: {e}");
        }
    }

    internal bool HandOffNavigationToSetup(string url)
    {
        if (!_pendingNavigation.Queue(url))
        {
            return false;
        }

        RunOnUi(() => _setupWindow?.SendNavigate(url));
        return true;
    }

    public void GracefulShutdown(string initiator = "menu-quit")
    {
        if (_shuttingDown) return;
        _shuttingDown = true;
        Logging.Log($"shutdown: initiator={initiator}");
        SystemEvents.PowerModeChanged -= OnPowerModeChanged;
        try { _signals?.Dispose(); } catch (Exception e) { Logging.Log($"shutdown signals dispose failed: {e}"); }

        Telemetry.Shared.Emit(TelemetryEvent.AppStop, daemonHealthy: _daemonHandles is not null);
        Telemetry.Shared.Shutdown();

        try { _children.StopAll(); } catch (Exception e) { Logging.Log($"child daemons: stop failed: {e}"); }

        try { _daemon.Shutdown(_daemonHandles, initiator); } catch (Exception e) { Logging.Log($"daemon.stop failed: {e}"); }
        try { _updater.Stop(); } catch (Exception e) { Logging.Log($"updater.stop failed: {e}"); }
        try { _protectionPollCts?.Cancel(); } catch { }
        try { _pendingPollCts?.Cancel(); } catch { }
        try { _terminalExecCts?.Cancel(); } catch { }
        try { _pipeCts?.Cancel(); } catch { }
        try { _tray.Dispose(); } catch (Exception e) { Logging.Log($"tray.dispose failed: {e}"); }
        try { SingleInstance.Release(); } catch (Exception e) { Logging.Log($"releaseSingleInstanceLock failed: {e}"); }

        RunOnUi(() =>
        {
            try
            {
                _mainWindow?.Close();
                _wizardWindow?.Close();
                _setupWindow?.Close();
            }
            catch (Exception e)
            {
                Logging.Log($"window close on shutdown failed: {e}");
            }
            ExitThread();
            Application.Exit();
        });
    }

    private void RunOnUi(Action action)
    {
        try
        {
            if (Environment.CurrentManagedThreadId == _uiThreadId)
            {
                action();
            }
            else
            {
                _ui.Post(_ => action(), null);
            }
        }
        catch (Exception e)
        {
            Logging.Log($"RunOnUi dispatch failed: {e}");
        }
    }

    private void RunOnUiSync(Action action)
    {
        if (Environment.CurrentManagedThreadId == _uiThreadId)
        {
            action();
            return;
        }

        Exception? captured = null;
        _ui.Send(_ =>
        {
            try
            {
                action();
            }
            catch (Exception e)
            {
                captured = e;
            }
        }, null);
        if (captured is not null)
        {
            throw captured;
        }
    }

    protected override void Dispose(bool disposing)
    {
        if (disposing)
        {
            SystemEvents.PowerModeChanged -= OnPowerModeChanged;
            try { _pipeCts?.Dispose(); } catch { }
            try { _pendingPollCts?.Dispose(); } catch { }
            try { _terminalExecCts?.Dispose(); } catch { }
        }
        base.Dispose(disposing);
    }
}
