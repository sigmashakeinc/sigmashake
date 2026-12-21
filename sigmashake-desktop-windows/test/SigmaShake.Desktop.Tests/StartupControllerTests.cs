#nullable enable

using System;
using System.Collections.Generic;
using System.Diagnostics;
using System.Linq;
using System.Threading.Tasks;

using Microsoft.Win32;

using SigmaShake.Desktop;
using SigmaShake.Desktop.Core;
using SigmaShake.Desktop.Daemon;
using SigmaShake.Desktop.Rpc;

using Xunit;

using RegistryHive = SigmaShake.Desktop.Integration.RegistryHive;

namespace SigmaShake.Desktop.Tests;

public sealed class StartupControllerTests
{

    private static readonly DaemonHandles Handles = new(null, null, 5599, false);

    private static readonly IDictionary<string, string> EmptyEnv =
        new Dictionary<string, string>();

    private static IDictionary<string, string> Env() => EmptyEnv;

    private static FormattedSpawnError Fmt(string summary, string detail) =>
        new(summary, detail);

    private static Func<string, IDictionary<string, string>, Task<DaemonHandles>>
        StartOk(List<(string ssg, IDictionary<string, string> env)>? calls = null) =>
        (ssg, env) =>
        {
            calls?.Add((ssg, env));
            return Task.FromResult(Handles);
        };

    private static Func<string, IDictionary<string, string>, Task<DaemonHandles>>
        StartThrows(Exception ex) =>
        (_, __) => Task.FromException<DaemonHandles>(ex);

    private static SetupStatus Last(List<SetupStatus> statuses)
    {
        Assert.NotEmpty(statuses);
        return statuses[^1];
    }

    [Fact]
    public async Task ResolveSsgNull_EmitsSsgNotFound_AndDoesNotStartDaemon()
    {
        var statuses = new List<SetupStatus>();
        var daemonStarted = false;
        var startCalled = false;

        var controller = new StartupController(
            resolveSsg: () => null,
            ssgEnv: Env,
            startDaemon: (_, __) => { startCalled = true; return Task.FromResult(Handles); },
            onDaemonStarted: _ => daemonStarted = true,
            emitStatus: statuses.Add,
            wizardComplete: () => false,
            refreshTray: () => { },
            openWizard: () => { },
            openMainAndFlush: () => { },
            scheduleSplashClose: () => { },
            runIntegrations: () => { });

        await controller.RunAsync();

        Assert.Equal(new[] { "resolving", "error" }, statuses.Select(s => s.Status).ToArray());
        Assert.Equal("ssg-not-found", Last(statuses).Stage);
        Assert.Contains("Bundled `ssg` binary is missing", Last(statuses).Message);
        Assert.False(startCalled);
        Assert.False(daemonStarted);
    }

    [Fact]
    public async Task WarnIfConsoleSsg_IsCalledWithResolvedPath_AfterResolve_BeforeStartingDaemon()
    {
        var statuses = new List<SetupStatus>();
        string? warned = null;
        int warnedAtStatusCount = -1;

        var controller = new StartupController(
            resolveSsg: () => @"C:\real\ssg.exe",
            ssgEnv: Env,
            startDaemon: StartOk(),
            onDaemonStarted: _ => { },
            emitStatus: statuses.Add,
            wizardComplete: () => true,
            refreshTray: () => { },
            openWizard: () => { },
            openMainAndFlush: () => { },
            scheduleSplashClose: () => { },
            runIntegrations: () => { },
            warnIfConsoleSsg: p => { warned = p; warnedAtStatusCount = statuses.Count; });

        await controller.RunAsync();

        Assert.Equal(@"C:\real\ssg.exe", warned);
        Assert.Equal(1, warnedAtStatusCount);
        Assert.Equal("resolving", statuses[0].Status);
    }

    [Fact]
    public async Task WarnIfConsoleSsg_NotCalled_WhenSsgNotFound()
    {
        var statuses = new List<SetupStatus>();
        var warnCalled = false;

        var controller = new StartupController(
            resolveSsg: () => null,
            ssgEnv: Env,
            startDaemon: StartOk(),
            onDaemonStarted: _ => { },
            emitStatus: statuses.Add,
            wizardComplete: () => false,
            refreshTray: () => { },
            openWizard: () => { },
            openMainAndFlush: () => { },
            scheduleSplashClose: () => { },
            runIntegrations: () => { },
            warnIfConsoleSsg: _ => warnCalled = true);

        await controller.RunAsync();

        Assert.False(warnCalled);
        Assert.Equal("ssg-not-found", Last(statuses).Stage);
    }

    [Fact]
    public async Task WarnIfConsoleSsg_Throwing_IsFenced_StartupStillReachesReady()
    {
        var statuses = new List<SetupStatus>();

        var controller = new StartupController(
            resolveSsg: () => @"C:\real\ssg.exe",
            ssgEnv: Env,
            startDaemon: StartOk(),
            onDaemonStarted: _ => { },
            emitStatus: statuses.Add,
            wizardComplete: () => true,
            refreshTray: () => { },
            openWizard: () => { },
            openMainAndFlush: () => { },
            scheduleSplashClose: () => { },
            runIntegrations: () => { },
            warnIfConsoleSsg: _ => throw new InvalidOperationException("boom"));

        await controller.RunAsync();

        Assert.Equal("ready", Last(statuses).Status);
        Assert.DoesNotContain(statuses, s => s.Status == "error");
    }

    [Fact]
    public async Task StartDaemon_SpawnFailed_EmitsDaemonSpawnFailed_WithFormattedDetail()
    {
        var statuses = new List<SetupStatus>();
        var daemonStarted = false;
        var formatted = Fmt("spawn summary", "AV quarantined ssg.exe");

        var controller = new StartupController(
            resolveSsg: () => @"C:\fake\ssg.exe",
            ssgEnv: Env,
            startDaemon: StartThrows(new SpawnFailedException("daemon", formatted)),
            onDaemonStarted: _ => daemonStarted = true,
            emitStatus: statuses.Add,
            wizardComplete: () => false,
            refreshTray: () => { },
            openWizard: () => { },
            openMainAndFlush: () => { },
            scheduleSplashClose: () => { },
            runIntegrations: () => { });

        await controller.RunAsync();

        Assert.Equal(
            new[] { "resolving", "starting-daemon", "error" },
            statuses.Select(s => s.Status).ToArray());
        var last = Last(statuses);
        Assert.Equal("daemon-spawn-failed", last.Stage);
        Assert.Equal(formatted.Detail, last.Message);
        Assert.False(daemonStarted);
    }

    [Fact]
    public async Task StartDaemon_StaleUnreapable_EmitsDaemonFailed_WithDiagnostic()
    {
        var statuses = new List<SetupStatus>();
        var daemonStarted = false;

        var controller = new StartupController(
            resolveSsg: () => @"C:\fake\ssg.exe",
            ssgEnv: Env,
            startDaemon: StartThrows(
                new StaleUnreapableException("daemon", 1234, "run elevated PowerShell to kill PID 1234")),
            onDaemonStarted: _ => daemonStarted = true,
            emitStatus: statuses.Add,
            wizardComplete: () => false,
            refreshTray: () => { },
            openWizard: () => { },
            openMainAndFlush: () => { },
            scheduleSplashClose: () => { },
            runIntegrations: () => { });

        await controller.RunAsync();

        var last = Last(statuses);
        Assert.Equal("error", last.Status);
        Assert.Equal("daemon-failed", last.Stage);
        Assert.Equal("run elevated PowerShell to kill PID 1234", last.Message);
        Assert.False(daemonStarted);
    }

    [Fact]
    public async Task StartDaemon_GenericException_EmitsDaemonFailed_WithExceptionMessage()
    {
        var statuses = new List<SetupStatus>();
        var daemonStarted = false;

        var controller = new StartupController(
            resolveSsg: () => @"C:\fake\ssg.exe",
            ssgEnv: Env,
            startDaemon: StartThrows(new InvalidOperationException("port never bound")),
            onDaemonStarted: _ => daemonStarted = true,
            emitStatus: statuses.Add,
            wizardComplete: () => false,
            refreshTray: () => { },
            openWizard: () => { },
            openMainAndFlush: () => { },
            scheduleSplashClose: () => { },
            runIntegrations: () => { });

        await controller.RunAsync();

        var last = Last(statuses);
        Assert.Equal("error", last.Status);
        Assert.Equal("daemon-failed", last.Stage);
        Assert.Equal("port never bound", last.Message);
        Assert.False(daemonStarted);
    }

    [Fact]
    public async Task NoLicenseGate_TheDaemonStartsEvenWhenNoLicenseFileExists()
    {
        var statuses = new List<SetupStatus>();
        var daemonStarted = false;

        var controller = new StartupController(
            resolveSsg: () => @"C:\fake\ssg.exe",
            ssgEnv: Env,
            startDaemon: (_, _) => Task.FromResult(new DaemonHandles(null, null, 5599, false)),
            onDaemonStarted: _ => daemonStarted = true,
            emitStatus: statuses.Add,
            wizardComplete: () => false,
            refreshTray: () => { },
            openWizard: () => { },
            openMainAndFlush: () => { },
            scheduleSplashClose: () => { },
            runIntegrations: () => { });

        await controller.RunAsync();

        Assert.True(daemonStarted);
        Assert.DoesNotContain(statuses, s => s.Stage == "license-required");
    }

    [Fact]
    public async Task HappyPath_WizardIncomplete_OpensWizard_FullSequence_AndPassesHandles()
    {
        var statuses = new List<SetupStatus>();
        var startCalls = new List<(string ssg, IDictionary<string, string> env)>();
        DaemonHandles? received = null;
        var integrationsRan = false;
        var refreshed = false;
        var wizardOpened = false;
        var mainOpened = false;
        var splashClosed = false;

        var controller = new StartupController(
            resolveSsg: () => @"C:\real\ssg.exe",
            ssgEnv: Env,
            startDaemon: StartOk(startCalls),
            onDaemonStarted: h => received = h,
            emitStatus: statuses.Add,
            wizardComplete: () => false,
            refreshTray: () => refreshed = true,
            openWizard: () => wizardOpened = true,
            openMainAndFlush: () => mainOpened = true,
            scheduleSplashClose: () => splashClosed = true,
            runIntegrations: () => integrationsRan = true);

        await controller.RunAsync();

        Assert.Equal(
            new[] { "resolving", "starting-daemon", "ready" },
            statuses.Select(s => s.Status).ToArray());
        Assert.DoesNotContain(statuses, s => s.Status == "error");

        Assert.Single(startCalls);
        Assert.Equal(@"C:\real\ssg.exe", startCalls[0].ssg);
        Assert.Same(EmptyEnv, startCalls[0].env);

        Assert.Same(Handles, received);

        Assert.True(integrationsRan);
        Assert.True(refreshed);
        Assert.True(wizardOpened);
        Assert.False(mainOpened);
        Assert.True(splashClosed);
    }

    [Fact]
    public async Task HappyPath_WizardComplete_OpensMainAndFlush_NotWizard()
    {
        var statuses = new List<SetupStatus>();
        var wizardOpened = false;
        var mainOpened = false;
        var splashClosed = false;

        var controller = new StartupController(
            resolveSsg: () => @"C:\real\ssg.exe",
            ssgEnv: Env,
            startDaemon: StartOk(),
            onDaemonStarted: _ => { },
            emitStatus: statuses.Add,
            wizardComplete: () => true,
            refreshTray: () => { },
            openWizard: () => wizardOpened = true,
            openMainAndFlush: () => mainOpened = true,
            scheduleSplashClose: () => splashClosed = true,
            runIntegrations: () => { });

        await controller.RunAsync();

        Assert.Equal("ready", Last(statuses).Status);
        Assert.True(mainOpened);
        Assert.False(wizardOpened);
        Assert.True(splashClosed);
    }

    [Fact]
    public async Task OpenWizardThrows_EmitsWindowFailed_FirstRun_AndSkipsSplashClose()
    {
        var statuses = new List<SetupStatus>();
        var splashClosed = false;

        var controller = new StartupController(
            resolveSsg: () => @"C:\real\ssg.exe",
            ssgEnv: Env,
            startDaemon: StartOk(),
            onDaemonStarted: _ => { },
            emitStatus: statuses.Add,
            wizardComplete: () => false,
            refreshTray: () => { },
            openWizard: () => throw new InvalidOperationException("wizard window ctor blew up"),
            openMainAndFlush: () => { },
            scheduleSplashClose: () => splashClosed = true,
            runIntegrations: () => { });

        await controller.RunAsync();

        var last = Last(statuses);
        Assert.Equal("error", last.Status);
        Assert.Equal("window-failed", last.Stage);
        Assert.Contains("first-run", last.Message);
        Assert.Contains("wizard window ctor blew up", last.Message);
        Assert.False(splashClosed);
    }

    [Fact]
    public async Task OpenMainThrows_WizardComplete_EmitsWindowFailed_Dashboard_AndSkipsSplashClose()
    {
        var statuses = new List<SetupStatus>();
        var splashClosed = false;

        var controller = new StartupController(
            resolveSsg: () => @"C:\real\ssg.exe",
            ssgEnv: Env,
            startDaemon: StartOk(),
            onDaemonStarted: _ => { },
            emitStatus: statuses.Add,
            wizardComplete: () => true,
            refreshTray: () => { },
            openWizard: () => { },
            openMainAndFlush: () => throw new InvalidOperationException("dashboard window ctor blew up"),
            scheduleSplashClose: () => splashClosed = true,
            runIntegrations: () => { });

        await controller.RunAsync();

        var last = Last(statuses);
        Assert.Equal("error", last.Status);
        Assert.Equal("window-failed", last.Stage);
        Assert.Contains("dashboard", last.Message);
        Assert.Contains("dashboard window ctor blew up", last.Message);
        Assert.False(splashClosed);
    }

    [Fact]
    public async Task HappyPath_DefaultIntegrations_RunsAgainstIsolatedHive_ReachesReady()
    {
        List<SetupStatus> statuses;
        bool integrationsThrew = false;
        bool wizardOpened = false;
        bool splashClosed = false;

        await using (await TestEnv.AcquireEnvGateAsync())
        {
            using var home = new TempHomeScope("startup-integrations");

            var relPath = $@"Software\SigmaShakeDesktopTests\{Guid.NewGuid():N}";
            var baseKey = Registry.CurrentUser.CreateSubKey(relPath, writable: true);
            var savedHive = RegistryHive.CurrentUser;
            try
            {
                RegistryHive.CurrentUser = () => baseKey;

                statuses = new List<SetupStatus>();
                var controller = new StartupController(
                    resolveSsg: () => @"C:\real\ssg.exe",
                    ssgEnv: Env,
                    startDaemon: StartOk(),
                    onDaemonStarted: _ => { },
                    emitStatus: statuses.Add,
                    wizardComplete: () => false,
                    refreshTray: () => { },
                    openWizard: () => wizardOpened = true,
                    openMainAndFlush: () => { },
                    scheduleSplashClose: () => splashClosed = true);

                try
                {
                    await controller.RunAsync();
                }
                catch
                {
                    integrationsThrew = true;
                }
            }
            finally
            {
                RegistryHive.CurrentUser = savedHive;
                baseKey.Dispose();
                try
                {
                    Registry.CurrentUser.DeleteSubKeyTree(relPath, throwOnMissingSubKey: false);
                }
                catch
                {
                }
            }
        }

        Assert.False(integrationsThrew);
        Assert.Equal("ready", Last(statuses).Status);
        Assert.DoesNotContain(statuses, s => s.Status == "error");
        Assert.True(wizardOpened);
        Assert.True(splashClosed);
    }

    [Fact]
    public void PackagedAutostartSkipReason_Packaged_ReturnsSkipLine()
    {
        var reason = StartupController.PackagedAutostartSkipReason(isPackaged: true);
        Assert.NotNull(reason);
        Assert.StartsWith("autostart:", reason);
        Assert.Contains("MSIX", reason);
        Assert.Contains("ADR-0004", reason);
        Assert.Contains("opt-in", reason);
        Assert.All(reason!, c => Assert.True(c < 128, $"non-ASCII char in skip reason: {(int)c}"));
    }

    [Fact]
    public void PackagedAutostartSkipReason_Unpackaged_ReturnsNull()
    {
        Assert.Null(StartupController.PackagedAutostartSkipReason(isPackaged: false));
    }
}
