#nullable enable

using System;
using System.Collections.Generic;
using System.Threading.Tasks;

using SigmaShake.Desktop;
using SigmaShake.Desktop.Core;
using SigmaShake.Desktop.Daemon;
using SigmaShake.Desktop.Rpc;

using Xunit;

namespace SigmaShake.Desktop.Tests;

public sealed class ChildDaemonGateTests
{
    private static readonly DaemonHandles Handles = new(null, null, 5599, false);

    private sealed class Probe
    {
        public readonly List<string> Order = new();
        public readonly List<SetupStatus> Statuses = new();
        public int ServeStarts;
        public int ChildStarts;
        public DaemonHandles? ChildHandles;
        public bool WizardOpened;
        public bool MainOpened;
        public Func<Task<DaemonHandles>>? Serve;
        public Action<DaemonHandles>? Children;
        public bool WizardDone;

        public StartupController Build(bool withChildren = true) => new(
            resolveSsg: () => @"C:\app\binaries\ssg-hookw.exe",
            ssgEnv: () => new Dictionary<string, string>(),
            startDaemon: (_, _) =>
            {
                ServeStarts++;
                Order.Add("serve");
                return (Serve ?? (() => Task.FromResult(Handles)))();
            },
            onDaemonStarted: _ => Order.Add("serve-started"),
            emitStatus: Statuses.Add,
            wizardComplete: () => WizardDone,
            refreshTray: () => { },
            openWizard: () =>
            {
                WizardOpened = true;
                Order.Add("wizard");
            },
            openMainAndFlush: () =>
            {
                MainOpened = true;
                Order.Add("main");
            },
            scheduleSplashClose: () => { },
            runIntegrations: () => { },
            warnIfConsoleSsg: _ => { },
            startChildDaemons: withChildren
                ? h =>
                {
                    ChildStarts++;
                    ChildHandles = h;
                    Order.Add("children");
                    Children?.Invoke(h);
                }
                : null);
    }

    [Theory]
    [InlineData(false)]
    [InlineData(true)]
    public async Task NoLicenseIsNeeded_TheServeStartsAndNoLicenseStageIsEmitted(bool wizardDone)
    {
        var p = new Probe { WizardDone = wizardDone };
        await p.Build().RunAsync();

        Assert.Equal(1, p.ServeStarts);
        Assert.Equal(1, p.ChildStarts);
        Assert.DoesNotContain(p.Statuses, st => st.Stage == "license-required");
        Assert.Equal("ready", p.Statuses[^1].Status);
    }

    [Fact]
    public async Task StartsTheChildren_AfterTheServe_AndBeforeTheWindow_WithTheServeHandles()
    {
        var p = new Probe();
        await p.Build().RunAsync();

        Assert.Equal(1, p.ChildStarts);
        Assert.Same(Handles, p.ChildHandles);
        Assert.Equal(new[] { "serve", "serve-started", "children", "wizard" }, p.Order);
    }

    [Fact]
    public async Task ReturningUser_StartsTheChildren_AndOpensTheMainWindow()
    {
        var p = new Probe { WizardDone = true };
        await p.Build().RunAsync();
        Assert.Equal(new[] { "serve", "serve-started", "children", "main" }, p.Order);
    }

    [Fact]
    public async Task AServeStartFailure_StartsNoChildren()
    {
        var p = new Probe { Serve = () => throw new InvalidOperationException("serve did not become ready") };
        await p.Build().RunAsync();
        Assert.Equal(0, p.ChildStarts);
        Assert.False(p.WizardOpened);
        Assert.Equal("daemon-failed", p.Statuses[^1].Stage);
    }

    [Fact]
    public async Task AThrowingChildStart_NeverBlocksTheWindow()
    {
        var p = new Probe { Children = _ => throw new InvalidOperationException("children failed") };
        await p.Build().RunAsync();
        Assert.True(p.WizardOpened);
        Assert.Equal("ready", p.Statuses[^1].Status);
    }

    [Fact]
    public async Task WithoutAChildCallback_TheStartupIsUnchanged()
    {
        var p = new Probe();
        await p.Build(withChildren: false).RunAsync();
        Assert.Equal(new[] { "serve", "serve-started", "wizard" }, p.Order);
    }

    [Fact]
    public async Task TheRetryAfterSignIn_StartsTheChildren_OnlyAfterTheServeStarts()
    {
        var p = new Probe();
        await p.Build().RunWithForceRespawnAsync();
        Assert.Equal(new[] { "serve", "serve-started", "children", "wizard" }, p.Order);
    }
}
