using SigmaShake.Desktop.Core;
using SigmaShake.Desktop.Daemon;
using SigmaShake.Desktop.Integration;
using SigmaShake.Desktop.Rpc;
using SigmaShake.Desktop.Ui;

namespace SigmaShake.Desktop;

public sealed class StartupController
{
    private readonly Func<string?> _resolveSsg;
    private readonly Func<IDictionary<string, string>> _ssgEnv;
    private readonly Func<string, IDictionary<string, string>, bool, Task<DaemonHandles>> _startDaemon;
    private readonly Action<DaemonHandles> _onDaemonStarted;
    private readonly Action<SetupStatus> _emitStatus;
    private readonly Func<bool> _wizardComplete;
    private readonly Action _refreshTray;
    private readonly Action _openWizard;
    private readonly Action _openMainAndFlush;
    private readonly Action _scheduleSplashClose;
    private readonly Action _runIntegrations;
    private readonly Action<string> _warnIfConsoleSsg;

    private readonly Action<DaemonHandles>? _startChildDaemons;

    public StartupController(
        Func<string?> resolveSsg,
        Func<IDictionary<string, string>> ssgEnv,
        Func<string, IDictionary<string, string>, Task<DaemonHandles>> startDaemon,
        Action<DaemonHandles> onDaemonStarted,
        Action<SetupStatus> emitStatus,
        Func<bool> wizardComplete,
        Action refreshTray,
        Action openWizard,
        Action openMainAndFlush,
        Action scheduleSplashClose,
        Action? runIntegrations = null,
        Action<string>? warnIfConsoleSsg = null,
        Action<DaemonHandles>? startChildDaemons = null)
        : this(
            resolveSsg,
            ssgEnv,
            (path, env, _) => startDaemon(path, env),
            onDaemonStarted,
            emitStatus,
            wizardComplete,
            refreshTray,
            openWizard,
            openMainAndFlush,
            scheduleSplashClose,
            runIntegrations,
            warnIfConsoleSsg,
            startChildDaemons)
    {
    }

    internal StartupController(
        Func<string?> resolveSsg,
        Func<IDictionary<string, string>> ssgEnv,
        Func<string, IDictionary<string, string>, bool, Task<DaemonHandles>> startDaemon,
        Action<DaemonHandles> onDaemonStarted,
        Action<SetupStatus> emitStatus,
        Func<bool> wizardComplete,
        Action refreshTray,
        Action openWizard,
        Action openMainAndFlush,
        Action scheduleSplashClose,
        Action? runIntegrations = null,
        Action<string>? warnIfConsoleSsg = null,
        Action<DaemonHandles>? startChildDaemons = null)
    {
        _startChildDaemons = startChildDaemons;
        _resolveSsg = resolveSsg;
        _ssgEnv = ssgEnv;
        _startDaemon = startDaemon;
        _onDaemonStarted = onDaemonStarted;
        _emitStatus = emitStatus;
        _wizardComplete = wizardComplete;
        _refreshTray = refreshTray;
        _openWizard = openWizard;
        _openMainAndFlush = openMainAndFlush;
        _scheduleSplashClose = scheduleSplashClose;
        _runIntegrations = runIntegrations ?? RunDefaultIntegrations;
        _warnIfConsoleSsg = warnIfConsoleSsg ?? (p => SsgPath.WarnIfConsoleSubsystem(p));
    }

    public Task RunAsync() => RunStartupAsync(forceRespawn: false);

    internal Task RunWithForceRespawnAsync() => RunStartupAsync(forceRespawn: true);

    private async Task RunStartupAsync(bool forceRespawn)
    {
        _emitStatus(new SetupStatus { Status = "resolving" });
        var ssgPath = _resolveSsg();
        if (ssgPath is null)
        {
            _emitStatus(new SetupStatus
            {
                Status = "error",
                Stage = "ssg-not-found",
                Message = "Bundled `ssg` binary is missing and none was found on PATH or in ~/.sigmashake/bin.",
            });
            return;
        }

        try { _warnIfConsoleSsg(ssgPath); }
        catch (Exception e) { Logging.Log($"ssg subsystem check failed: {e}"); }

        _emitStatus(new SetupStatus { Status = "starting-daemon" });
        DaemonHandles handles;
        try
        {
            handles = await _startDaemon(ssgPath, _ssgEnv(), forceRespawn).ConfigureAwait(false);
        }
        catch (SpawnFailedException e)
        {
            _emitStatus(new SetupStatus { Status = "error", Stage = "daemon-spawn-failed", Message = e.Formatted.Detail });
            return;
        }
        catch (StaleUnreapableException e)
        {
            _emitStatus(new SetupStatus { Status = "error", Stage = "daemon-failed", Message = e.Diagnostic });
            return;
        }
        catch (Exception e)
        {
            _emitStatus(new SetupStatus { Status = "error", Stage = "daemon-failed", Message = e.Message });
            return;
        }
        _onDaemonStarted(handles);

        try { _startChildDaemons?.Invoke(handles); }
        catch (Exception e) { Logging.Log($"child daemons: start failed: {e.Message}"); }

        try { _runIntegrations(); }
        catch (Exception e) { Logging.Log($"startup integrations failed: {e}"); }

        Logging.Log("startup-phase: emitting ready status");
        _emitStatus(new SetupStatus { Status = "ready" });
        Logging.Log("startup-phase: setting daemon port");
        _refreshTray();

        var wizardDone = _wizardComplete();
        Logging.Log($"startup-phase: opening {(wizardDone ? "main" : "wizard")} window");
        try
        {
            if (!wizardDone) _openWizard();
            else _openMainAndFlush();
            Logging.Log($"startup-phase: {(wizardDone ? "main" : "wizard")} window ctor returned");
        }
        catch (Exception e)
        {
            var msg = $"{e.Message}\n{e.StackTrace}";
            Logging.Log($"startup-phase: {(wizardDone ? "main" : "wizard")} window ctor threw: {msg}");
            _emitStatus(new SetupStatus
            {
                Status = "error",
                Stage = "window-failed",
                Message = $"Failed to open the {(wizardDone ? "dashboard" : "first-run")} window.\n\n{msg}",
            });
            return;
        }

        _scheduleSplashClose();
    }

    internal static string? PackagedAutostartSkipReason(bool isPackaged) =>
        isPackaged
            ? "autostart: EnsureFirstRun skipped - packaged (MSIX) build; " +
              "HKCU Run is virtualized and packaged autostart is deferred to " +
              "windows.startupTask per ADR-0004. Start-at-login stays opt-in via " +
              "the wizard/tray toggle."
            : null;

    private static void RunDefaultIntegrations()
    {
        var packagedSkip = PackagedAutostartSkipReason(AppPackage.IsPackaged);
        if (packagedSkip is not null)
        {
            Logging.Log(packagedSkip);
        }
        else
        {
            try
            {
                var r = Autostart.EnsureFirstRun();
                Logging.Log(
                    $"autostart: firstRun={r.FirstRun} enabled={r.Status.Enabled} " +
                    $"method={r.Status.Method} {r.Status.Message}");
                if (r.FirstRun && r.Status.Enabled && !Autostart.AlreadyNotified())
                {
                    try
                    {
                        Toasts.ShowNotification(
                            "SigmaShake will start at login",
                            "Toggle off any time from the tray menu (Disable Start at Login) or from Workspace settings.");
                        Autostart.MarkNotified();
                    }
                    catch (Exception e)
                    {
                        Logging.Log($"autostart first-run notification failed: {e}");
                    }
                }
            }
            catch (Exception e)
            {
                Logging.Log($"autostart ensureFirstRun failed: {e}");
            }
        }

        try
        {
            var r = DeepLink.EnsureRegistered();
            Logging.Log($"deep-link: registered={r.Registered} method={r.Method} {r.Message}");
        }
        catch (Exception e)
        {
            Logging.Log($"deep-link ensureRegistered failed: {e}");
        }

        try
        {
            var r = FileAssociation.EnsureRegistered();
            Logging.Log($"file-association: registered={r.Registered} method={r.Method} {r.Message}");
        }
        catch (Exception e)
        {
            Logging.Log($"file-association ensureRegistered failed: {e}");
        }
    }
}
