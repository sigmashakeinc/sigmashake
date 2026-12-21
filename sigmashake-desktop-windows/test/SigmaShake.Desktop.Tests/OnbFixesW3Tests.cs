#nullable enable

using System;
using System.Collections.Generic;
using System.Diagnostics;
using System.IO;
using System.Linq;
using System.Text.Json;
using System.Threading;
using System.Threading.Tasks;

using SigmaShake.Desktop.Core;
using SigmaShake.Desktop.Daemon;
using SigmaShake.Desktop.Rpc;

using Ssfw;

using Xunit;

namespace SigmaShake.Desktop.Tests;

public sealed class OnbFixesW3Tests
{
    private const string ContractLicenseStage = "license-required";
    private const string SecretInstall = "0123456789abcdef0123456789abcdef";

    private static readonly DaemonHandles Handles = new(null, null, 5599, false);

    private static async Task<(List<SetupStatus> Statuses, bool DaemonStarted)> RunGate(bool wizardComplete)
    {
        var statuses = new List<SetupStatus>();
        var daemonStarted = false;
        var controller = new StartupController(
            resolveSsg: () => @"C:\real\ssg.exe",
            ssgEnv: () => new Dictionary<string, string>(),
            startDaemon: (_, _) =>
            {
                daemonStarted = true;
                return Task.FromResult(Handles);
            },
            onDaemonStarted: _ => daemonStarted = true,
            emitStatus: statuses.Add,
            wizardComplete: () => wizardComplete,
            refreshTray: () => { },
            openWizard: () => { },
            openMainAndFlush: () => { },
            scheduleSplashClose: () => { },
            runIntegrations: () => { });
        await controller.RunAsync();
        return (statuses, daemonStarted);
    }

    [Fact]
    public async Task F160_NoLicenseFirstRun_StartsTheDaemon_AndEmitsNoLicenseStage()
    {
        var (statuses, daemonStarted) = await RunGate(wizardComplete: false);

        Assert.True(daemonStarted, "the daemon starts: SigmaShake is free and needs no license");
        Assert.DoesNotContain(statuses, s => s.Stage == ContractLicenseStage);
        Assert.DoesNotContain(statuses, s => s.Stage == "welcome");
        Assert.Equal("ready", statuses[^1].Status);
    }

    [Fact]
    public void F160_TheContractNoLongerListsTheStage()
    {
        Assert.DoesNotContain("LicenseRequired", Enum.GetNames<SetupStatusPayloadStage>());
        Assert.Throws<ArgumentOutOfRangeException>(() => SsfwWire.ParseSetupStatusPayloadStage(ContractLicenseStage));
    }

    [Fact]
    public async Task F160_AReturningUserWithoutALicense_StartsTheDaemon_AndEmitsNoLicenseStage()
    {
        var (statuses, daemonStarted) = await RunGate(wizardComplete: true);

        Assert.True(daemonStarted);
        Assert.DoesNotContain(statuses, s => s.Stage == ContractLicenseStage);
    }

    [Fact]
    public void F164_TheEnvironmentOfTheChild_LosesInheritedTokenNames_WhenThereIsAnOverlay()
    {
        var baseEnv = new Dictionary<string, string>(StringComparer.OrdinalIgnoreCase)
        {
            ["PATH"] = @"C:\Windows\System32",
            ["SSG_DESKTOP"] = "1",
            ["ssg_install_token"] = "stale-install",
            ["SSG_AUTH_TOKEN"] = "stale-auth",
        };

        var child = SsgCli.BuildChildEnvironment(baseEnv, new Dictionary<string, string> { ["SSG_INSTALL_TOKEN"] = SecretInstall });

        Assert.Equal(SecretInstall, child["SSG_INSTALL_TOKEN"]);
        Assert.False(child.ContainsKey("SSG_AUTH_TOKEN"));
        Assert.DoesNotContain(child.Values, v => v.StartsWith("stale-", StringComparison.Ordinal));
        Assert.Equal("1", child["SSG_DESKTOP"]);
        Assert.Equal(@"C:\Windows\System32", child["PATH"]);
        Assert.Equal("stale-auth", baseEnv["SSG_AUTH_TOKEN"]);
    }

    [Fact]
    public void F164_TheEnvironmentOfTheChild_IsUnchanged_WhenThereIsNoOverlay()
    {
        var baseEnv = new Dictionary<string, string>(StringComparer.OrdinalIgnoreCase)
        {
            ["SSG_INSTALL_TOKEN"] = "kept",
            ["SSG_DESKTOP"] = "1",
        };

        var child = SsgCli.BuildChildEnvironment(baseEnv, null);

        Assert.Equal("kept", child["SSG_INSTALL_TOKEN"]);
        Assert.Equal(2, child.Count);
    }

    [Fact]
    public async Task F164_TheRealChild_ReadsTheOverlayFromItsEnvironment_AndNotTheInheritedOne()
    {
        await using var gate = await TestEnv.AcquireEnvGateAsync();
        using var ssgBin = new EnvScope("SSG_AUTH_TOKEN", "SSG_INSTALL_TOKEN");
        using var home = new TempHomeScope("onbw3-child");
        var script = home.Path("fake-ssg.cmd");
        File.WriteAllText(script,
            "@echo off\r\nif defined SSG_AUTH_TOKEN exit /b 7\r\nexit /b %SSG_INSTALL_TOKEN%\r\n");
        ssgBin.Set("SSG_AUTH_TOKEN", "stale-auth");
        ssgBin.Set("SSG_INSTALL_TOKEN", "99");

        var ok = await SsgCli.RunSsgCaptureSplitAsync(
            script, new[] { "--version" }, null, "ssg probe",
            new Dictionary<string, string> { ["SSG_INSTALL_TOKEN"] = "0" });
        Assert.Equal(0, ok.Code);
        Assert.Null(ok.SpawnError);

        var failed = await SsgCli.RunSsgCaptureSplitAsync(
            script, new[] { "--version" }, null, "ssg probe",
            new Dictionary<string, string> { ["SSG_INSTALL_TOKEN"] = "42" });
        Assert.Equal(42, failed.Code);
    }

    [Fact]
    public async Task F164_TheRealChild_ThatDoesNotEnd_IsKilledAtTheLimit()
    {
        await using var gate = await TestEnv.AcquireEnvGateAsync();
        using var home = new TempHomeScope("onbw3-hang");
        var script = home.Path("hang-ssg.cmd");
        File.WriteAllText(script, "@echo off\r\nping -n 20 127.0.0.1 >nul\r\nexit /b 0\r\n");

        var clock = Stopwatch.StartNew();
        var result = await SsgCli.RunSsgCaptureSplitAsync(
            script, new[] { "--version" }, null, "ssg probe", null, TimeSpan.FromMilliseconds(400));

        Assert.True(result.DidTimeOut);
        Assert.Contains("timed out", result.SpawnError);
        Assert.True(clock.ElapsedMilliseconds < 4000, "the child must not run to its own end");
    }

    [Fact]
    public async Task EnvGateHelpers_InsideAnAsyncLease_DoNotDeadlock()
    {
        await using var gate = await TestEnv.AcquireEnvGateAsync();
        var entered = await Task.Run(() =>
        {
            using (TestEnv.EnterGate())
            {
                return true;
            }
        }).WaitAsync(TimeSpan.FromSeconds(5));
        Assert.True(entered);
        using (TestEnv.EnterGate())
        using (TestEnv.EnterGate())
        {
            Assert.True(TestEnv.FlowHoldsGate);
        }
    }

    [Fact]
    public void EnterGate_OutsideALease_HoldsTheMonitor_AndIsReentrant()
    {
        using (TestEnv.EnterGate())
        {
            Assert.True(Monitor.IsEntered(TestEnv.EnvGate));
            using (TestEnv.EnterGate())
            {
                Assert.True(Monitor.IsEntered(TestEnv.EnvGate));
            }
            Assert.True(Monitor.IsEntered(TestEnv.EnvGate));
        }
        Assert.False(Monitor.IsEntered(TestEnv.EnvGate));
    }

    [Fact]
    public async Task EnvGateLease_ADisposedLease_ReleasesTheGate_AndNeverReusesTheEvent()
    {
        var ownGate = new object();
        await using var lease = await new EnvGateLease(owns: true, ownGate).AcquireAsync();
        Assert.True(lease.Held);
        await lease.DisposeAsync();
        Assert.False(lease.Held);
        await using var again = await new EnvGateLease(owns: true, ownGate).AcquireAsync(TimeSpan.FromSeconds(5));
        Assert.True(again.Held);
        Assert.NotSame(lease, again);
    }

    [Fact]
    public async Task F208_AChildWithAnEmptyOverlay_DoesNotInheritTheTokenNames()
    {
        await using var gate = await TestEnv.AcquireEnvGateAsync();
        using var ssgBin = new EnvScope("SSG_INSTALL_TOKEN", "SSG_AUTH_TOKEN");
        using var home = new TempHomeScope("onbw3-empty-overlay-env");
        var script = home.Path("overlay-ssg.cmd");
        File.WriteAllText(script,
            "@echo off\r\nif defined SSG_INSTALL_TOKEN exit /b 8\r\nif defined SSG_AUTH_TOKEN exit /b 9\r\nexit /b 0\r\n");
        ssgBin.Set("SSG_INSTALL_TOKEN", "stale-install");
        ssgBin.Set("SSG_AUTH_TOKEN", "stale-auth");

        var result = await SsgCli.RunSsgCaptureSplitAsync(
            script, new[] { "--version" }, null, "ssg probe", new Dictionary<string, string>());

        Assert.Equal(0, result.Code);
        Assert.Null(result.SpawnError);
    }

    [Fact]
    public void F208_AnEmptyOverlay_RemovesTheTokenNames_AndKeepsTheRest()
    {
        var baseEnv = new Dictionary<string, string>(StringComparer.OrdinalIgnoreCase)
        {
            ["SSG_INSTALL_TOKEN"] = "stale-install",
            ["ssg_auth_token"] = "stale-auth",
            ["SSG_DESKTOP"] = "1",
        };

        var child = SsgCli.BuildChildEnvironment(baseEnv, new Dictionary<string, string>());

        Assert.Equal(new[] { "SSG_DESKTOP" }, child.Keys.ToArray());
    }

    [Fact]
    public void F222_AnOverlayValueForTheAuthTokenName_StillReachesTheChild()
    {
        var baseEnv = new Dictionary<string, string>(StringComparer.OrdinalIgnoreCase)
        {
            ["SSG_AUTH_TOKEN"] = "stale-auth",
        };
        var overlay = new Dictionary<string, string> { ["SSG_AUTH_TOKEN"] = "explicit-auth" };

        var child = SsgCli.BuildChildEnvironment(baseEnv, overlay);

        Assert.Equal("explicit-auth", child["SSG_AUTH_TOKEN"]);
        Assert.Equal("stale-auth", baseEnv["SSG_AUTH_TOKEN"]);
    }

    [Fact]
    public void F222_WithoutAnOverlay_TheAuthTokenNameIsKept()
    {
        var baseEnv = new Dictionary<string, string>(StringComparer.OrdinalIgnoreCase)
        {
            ["SSG_AUTH_TOKEN"] = "kept",
        };

        var child = SsgCli.BuildChildEnvironment(baseEnv, null);

        Assert.Equal("kept", child["SSG_AUTH_TOKEN"]);
    }

    private const string GrandchildHoldsPipesScript =
        "@echo off\r\nstart /b \"\" ping -n 15 127.0.0.1\r\nexit /b 0\r\n";

    [Fact]
    public async Task F233_ASsgThatExitsZero_WhileAGrandchildHoldsThePipes_ReturnsAndFailsClosed()
    {
        await using var gate = await TestEnv.AcquireEnvGateAsync();
        using var home = new TempHomeScope("onbw3-grandchild");
        var script = home.Path("grandchild-ssg.cmd");
        File.WriteAllText(script, GrandchildHoldsPipesScript);
        var savedDrain = SsgCli.DrainLimit;
        SsgCli.DrainLimit = TimeSpan.FromMilliseconds(500);
        try
        {
            var result = await SsgCli.RunSsgCaptureSplitAsync(script, new[] { "--version" }, null, "ssg probe")
                .WaitAsync(TimeSpan.FromSeconds(8));

            Assert.True(result.DidTimeOut);
            Assert.Contains("timed out", result.SpawnError);
        }
        finally
        {
            SsgCli.DrainLimit = savedDrain;
        }
    }

    [Fact]
    public async Task F233_TheGrandchildThatHoldsThePipes_IsKilledAtTheDrainLimit()
    {
        await using var gate = await TestEnv.AcquireEnvGateAsync();
        using var home = new TempHomeScope("onbw3-grandchild-kill");
        var script = home.Path("marker-ssg.cmd");
        var marker = home.Path("marker.txt");
        File.WriteAllText(script,
            "@echo off\r\nset M=" + marker + "\r\n"
            + "start /b \"\" cmd /c \"ping -n 3 127.0.0.1 > NUL & echo x > %M%\"\r\nexit /b 0\r\n");
        var savedDrain = SsgCli.DrainLimit;
        SsgCli.DrainLimit = TimeSpan.FromMilliseconds(300);
        try
        {
            var result = await SsgCli.RunSsgCaptureSplitAsync(script, new[] { "--version" }, null, "ssg probe")
                .WaitAsync(TimeSpan.FromSeconds(4));
            Assert.NotNull(result.SpawnError);
        }
        finally
        {
            SsgCli.DrainLimit = savedDrain;
        }

        var deadline = DateTime.UtcNow.AddSeconds(2.5);
        while (DateTime.UtcNow < deadline && !File.Exists(marker))
        {
            await Task.Delay(100);
        }
        Assert.False(File.Exists(marker));
    }

    [Fact]
    public async Task F233_ASsgThatExitsZero_WithNoGrandchild_StillSucceeds()
    {
        await using var gate = await TestEnv.AcquireEnvGateAsync();
        using var home = new TempHomeScope("onbw3-drain-control");
        var script = home.Path("plain-ssg.cmd");
        File.WriteAllText(script, "@echo off\r\necho ssg 1.2.3\r\nexit /b 0\r\n");

        var result = await SsgCli.RunSsgCaptureSplitAsync(script, new[] { "--version" }, null, "ssg probe")
            .WaitAsync(TimeSpan.FromSeconds(5));

        Assert.Equal(0, result.Code);
        Assert.Null(result.SpawnError);
        Assert.Contains("ssg 1.2.3", result.Stdout);
    }

    [Fact]
    public async Task F239_ABackgroundBodyInsideALease_IsDone_WhenTheDisposeReturns()
    {
        var lease = await TestEnv.AcquireEnvGateAsync();
        var entered = new ManualResetEventSlim(false);
        var proceed = new ManualResetEventSlim(false);
        var finished = new int[1];
        Task work;
        try
        {
            work = Task.Run(() => TestEnv.WithGate(() =>
            {
                entered.Set();
                proceed.Wait(TimeSpan.FromSeconds(4));
                Volatile.Write(ref finished[0], 1);
            }));
            Assert.True(entered.Wait(TimeSpan.FromSeconds(4)));
            _ = Task.Run(async () =>
            {
                await Task.Delay(300);
                proceed.Set();
            });
        }
        finally
        {
            await lease.DisposeAsync();
        }

        Assert.Equal(1, Volatile.Read(ref finished[0]));
        await work.WaitAsync(TimeSpan.FromSeconds(5));
    }

    [Fact]
    public async Task F239_AFlowOfADisposedLease_TakesTheRealGate()
    {
        var lease = await TestEnv.AcquireEnvGateAsync();
        await lease.DisposeAsync();

        Assert.False(TestEnv.FlowHoldsGate);
        var held = false;
        TestEnv.WithGate(() => held = Monitor.IsEntered(TestEnv.EnvGate));
        Assert.True(held);
        using (TestEnv.EnterGate())
        {
            Assert.True(Monitor.IsEntered(TestEnv.EnvGate));
        }
    }

    [Fact]
    public async Task F238_TwoDisposesAtTheSameTime_ReleaseTheGateOnce()
    {
        var ownGate = new object();
        for (var i = 0; i < 1000; i++)
        {
            var lease = await new EnvGateLease(owns: true, ownGate).AcquireAsync();
            using var barrier = new Barrier(2);
            var a = Task.Run(async () =>
            {
                barrier.SignalAndWait(TimeSpan.FromSeconds(4));
                await lease.DisposeAsync();
            });
            var b = Task.Run(async () =>
            {
                barrier.SignalAndWait(TimeSpan.FromSeconds(4));
                await lease.DisposeAsync();
            });
            await Task.WhenAll(a, b).WaitAsync(TimeSpan.FromSeconds(5));

            Assert.Equal(1, lease.Releases);
            Assert.False(lease.Held);
        }
    }

    [Fact]
    public async Task F243_AUseThatOutlivesTheDisposeWait_MakesTheDisposeThrow_AndStillReleasesTheGate()
    {
        var ownGate = new object();
        var lease = await new EnvGateLease(owns: true, ownGate, TimeSpan.FromMilliseconds(50)).AcquireAsync();
        Assert.True(lease.TryEnter());
        try
        {
            var ex = await Assert.ThrowsAsync<InvalidOperationException>(async () => await lease.DisposeAsync());
            Assert.Contains("still running", ex.Message);
            Assert.Equal(1, lease.Releases);
            Assert.False(lease.Held);
        }
        finally
        {
            lease.Exit();
        }
    }

    [Fact]
    public async Task F261_AnAcquireThatTimesOut_NeverHoldsTheGateAfterTheCallerGaveUp()
    {
        var ownGate = new object();
        using var holding = new ManualResetEventSlim(false);
        using var letGo = new ManualResetEventSlim(false);
        var holder = new Thread(() =>
        {
            lock (ownGate)
            {
                holding.Set();
                letGo.Wait();
            }
        }) { IsBackground = true, Name = "F261-holder" };
        holder.Start();
        Assert.True(holding.Wait(TimeSpan.FromSeconds(4)));

        var abandoned = new EnvGateLease(owns: true, ownGate);
        await Assert.ThrowsAsync<TimeoutException>(async () => await abandoned.AcquireAsync(TimeSpan.FromMilliseconds(200)));
        Assert.False(abandoned.Held);

        letGo.Set();
        Assert.True(holder.Join(TimeSpan.FromSeconds(4)));

        await using var next = await new EnvGateLease(owns: true, ownGate).AcquireAsync(TimeSpan.FromSeconds(4));
        Assert.True(next.Held);
        Assert.False(abandoned.Held);
    }
}
