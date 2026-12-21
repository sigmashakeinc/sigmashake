#nullable enable

using System;
using System.Collections.Generic;
using System.Linq;
using System.Threading.Tasks;

using SigmaShake.Desktop;
using SigmaShake.Desktop.Core;
using SigmaShake.Desktop.Daemon;
using SigmaShake.Desktop.Rpc;

using Xunit;

namespace SigmaShake.Desktop.Tests;

public sealed class StartupControllerOnboardingTests
{
    private static readonly DaemonHandles Handles = new(null, null, 5599, false);
    private static readonly IDictionary<string, string> EmptyEnv = new Dictionary<string, string>();

    private static IDictionary<string, string> Env() => EmptyEnv;

    private static Func<string, IDictionary<string, string>, bool, Task<DaemonHandles>>
        StartOk3(List<(string ssg, bool forceRespawn)>? calls = null) =>
        (ssg, _, fr) =>
        {
            calls?.Add((ssg, fr));
            return Task.FromResult(Handles);
        };

    private static SetupStatus Last(List<SetupStatus> statuses)
    {
        Assert.NotEmpty(statuses);
        return statuses[^1];
    }

    [Fact]
    public async Task FirstRun_NoLicense_StartsTheDaemon_AndEmitsNoLicenseRequired()
    {
        var statuses = new List<SetupStatus>();
        var daemonStartCalled = false;
        var daemonStarted = false;

        var controller = new StartupController(
            resolveSsg: () => @"C:\real\ssg.exe",
            ssgEnv: Env,
            startDaemon: (path, env) =>
            {
                daemonStartCalled = true;
                return Task.FromResult(Handles);
            },
            onDaemonStarted: _ => daemonStarted = true,
            emitStatus: statuses.Add,
            wizardComplete: () => false,
            refreshTray: () => { },
            openWizard: () => { },
            openMainAndFlush: () => { },
            scheduleSplashClose: () => { },
            runIntegrations: () => { });

        await controller.RunAsync();

        Assert.True(daemonStartCalled, "startDaemon must run: no license gate exists");
        Assert.True(daemonStarted, "onDaemonStarted must fire: no license gate exists");
        Assert.DoesNotContain(statuses, s => s.Stage == "license-required");
        Assert.Equal("ready", Last(statuses).Status);
    }

    [Fact]
    public async Task WizardComplete_NoLicense_StartsTheDaemon_WithoutASubscribeUrl()
    {
        var statuses = new List<SetupStatus>();
        var daemonStartCalled = false;

        var controller = new StartupController(
            resolveSsg: () => @"C:\real\ssg.exe",
            ssgEnv: Env,
            startDaemon: (path, env) =>
            {
                daemonStartCalled = true;
                return Task.FromResult(Handles);
            },
            onDaemonStarted: _ => { },
            emitStatus: statuses.Add,
            wizardComplete: () => true,
            refreshTray: () => { },
            openWizard: () => { },
            openMainAndFlush: () => { },
            scheduleSplashClose: () => { },
            runIntegrations: () => { });

        await controller.RunAsync();

        Assert.True(daemonStartCalled, "startDaemon must run: no entitlement gate exists");
        Assert.DoesNotContain(statuses, s => s.Stage == "license-required");
        Assert.DoesNotContain(statuses, s => s.Stage == "welcome");
    }

    [Fact]
    public async Task ForceRespawn_PassedThroughToStartDaemon_OnRetryPath()
    {
        var statuses = new List<SetupStatus>();
        var startCalls = new List<(string ssg, bool forceRespawn)>();

        var controller = new StartupController(
            resolveSsg: () => @"C:\real\ssg.exe",
            ssgEnv: Env,
            startDaemon: StartOk3(startCalls),
            onDaemonStarted: _ => { },
            emitStatus: statuses.Add,
            wizardComplete: () => true,
            refreshTray: () => { },
            openWizard: () => { },
            openMainAndFlush: () => { },
            scheduleSplashClose: () => { },
            runIntegrations: () => { });

        await controller.RunAsync();
        Assert.Single(startCalls);
        Assert.False(startCalls[0].forceRespawn, "RunAsync must pass forceRespawn=false");

        startCalls.Clear();
        statuses.Clear();

        await controller.RunWithForceRespawnAsync();
        Assert.Single(startCalls);
        Assert.True(startCalls[0].forceRespawn, "RunWithForceRespawnAsync must pass forceRespawn=true");
    }

    [Fact]
    public async Task ForceRespawn_WithNoLicense_StartsTheDaemon_AndEmitsReady()
    {
        var statuses = new List<SetupStatus>();

        var controller = new StartupController(
            resolveSsg: () => @"C:\real\ssg.exe",
            ssgEnv: Env,
            startDaemon: StartOk3(),
            onDaemonStarted: _ => { },
            emitStatus: statuses.Add,
            wizardComplete: () => false,
            refreshTray: () => { },
            openWizard: () => { },
            openMainAndFlush: () => { },
            scheduleSplashClose: () => { },
            runIntegrations: () => { });

        await controller.RunWithForceRespawnAsync();

        Assert.Equal("ready", Last(statuses).Status);
        Assert.DoesNotContain(statuses, s => s.Stage == "license-required");
    }
}
