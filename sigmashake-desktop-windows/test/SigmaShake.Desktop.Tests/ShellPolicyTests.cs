#nullable enable

using System;
using System.Collections.Generic;
using System.Linq;
using System.Text.Json;
using System.Threading.Tasks;

using Microsoft.Web.WebView2.Core;
using Microsoft.Win32;

using SigmaShake.Desktop.Core;
using SigmaShake.Desktop.Rpc;

using Ssfw;

using Xunit;

namespace SigmaShake.Desktop.Tests;

public sealed class ShellPolicyTests
{
    private const int Live = 5599;

    private static void WithLivePort(int? port, Action body)
    {
        using (TestEnv.EnterGate())
        {
            var previous = LiveDashboardPort.Current;
            try
            {
                if (port is { } p) LiveDashboardPort.Set(p); else LiveDashboardPort.Clear();
                body();
            }
            finally
            {
                if (previous is { } q) LiveDashboardPort.Set(q); else LiveDashboardPort.Clear();
            }
        }
    }

    private static SsfwGateway Gateway(Func<int> livePort) =>
        new(
            new SsfwHost(name => name == "desktopHostInfo"
                ? _ => Task.FromResult<object?>(new { platform = "windows", glass = false, reduceTransparency = false, opacity = 1.0 })
                : null),
            SsfwLane.Direct,
            "test",
            livePort);

    private static string CallMain(SsfwGateway gateway, string? source) =>
        gateway.DispatchMethodAsync("desktopHostInfo", "main", source).GetAwaiter().GetResult();

    [Fact]
    public void G10b_MainWindow_AcceptsOnlyTheExactLivePortOrigin()
    {
        var gateway = Gateway(() => Live);

        Assert.True(SsfwGateway.IsOk(CallMain(gateway,$"http://127.0.0.1:{Live}/")));
        Assert.True(SsfwGateway.IsOk(CallMain(gateway,$"http://127.0.0.1:{Live}/plugins?token=x")));

        foreach (var source in new[]
        {
            "http://127.0.0.1:5601/",
            "http://127.0.0.1/",
            $"http://localhost:{Live}/",
            $"https://127.0.0.1:{Live}/",
            $"http://127.0.0.1.evil.example:{Live}/",
            "http://app.sigmashake.local/",
            "",
            null,
        })
        {
            var reply = CallMain(gateway,source);
            Assert.False(SsfwGateway.IsOk(reply), $"{source} must be refused: {reply}");
            Assert.Contains("denied", reply, StringComparison.Ordinal);
        }
    }

    [Theory]
    [InlineData(0)]
    [InlineData(-1)]
    [InlineData(65536)]
    public void G10b_MainWindow_WithAnUnknownLivePort_RefusesEveryOrigin(int port)
    {
        var gateway = Gateway(() => port);
        foreach (var source in new[] { $"http://127.0.0.1:{Live}/", "http://127.0.0.1:0/", "http://127.0.0.1/" })
        {
            Assert.False(SsfwGateway.IsOk(CallMain(gateway,source)), source);
        }
    }

    [Fact]
    public void G10b_TheLivePort_IsReadAtEachCall_SoARemapMovesTheOrigin()
    {
        var port = 5599;
        var gateway = Gateway(() => port);

        Assert.True(SsfwGateway.IsOk(CallMain(gateway,"http://127.0.0.1:5599/")));
        port = 5600;
        Assert.False(SsfwGateway.IsOk(CallMain(gateway,"http://127.0.0.1:5599/")));
        Assert.True(SsfwGateway.IsOk(CallMain(gateway,"http://127.0.0.1:5600/")));
    }

    [Fact]
    public void G10b_TheDefaultGateway_ReadsTheLiveDashboardPort_AndRefusesWhenItIsUnknown()
    {
        var gateway = new SsfwGateway(
            new SsfwHost(name => name == "desktopHostInfo" ? _ => Task.FromResult<object?>(new { platform = "windows", glass = false, reduceTransparency = false, opacity = 1.0 }) : null),
            SsfwLane.Direct,
            "test");

        WithLivePort(Live, () =>
        {
            Assert.Equal(Live, SsfwGateway.LivePortOrZero());
            Assert.True(SsfwGateway.IsOk(CallMain(gateway,$"http://127.0.0.1:{Live}/")));
            Assert.False(SsfwGateway.IsOk(CallMain(gateway,"http://127.0.0.1:5601/")));
        });
        WithLivePort(null, () =>
        {
            Assert.Equal(0, SsfwGateway.LivePortOrZero());
            Assert.False(SsfwGateway.IsOk(CallMain(gateway,$"http://127.0.0.1:{Live}/")));
        });
    }

    [Fact]
    public void G10b_TheDashboardBridge_KeepsItsExactPortCheck_AndTheGeneratedAclAddsToIt()
    {
        WithLivePort(Live, () =>
        {
            Assert.True(DashboardBridge.IsAllowedDashboardOrigin($"http://127.0.0.1:{Live}/"));
            Assert.True(DashboardBridge.IsAllowedDashboardOrigin($"http://localhost:{Live}/"));
            Assert.False(DashboardBridge.IsAllowedDashboardOrigin("http://127.0.0.1:5601/"));
            Assert.False(DashboardBridge.IsAllowedDashboardOrigin("http://127.0.0.1/"));

            var ran = false;
            var bridge = new DashboardBridge(_ => { ran = true; return true; });
            var request = "{\"v\":1,\"id\":\"q1\",\"method\":\"setWindowOpacity\",\"params\":{\"opacity\":0.5}}";
            Assert.Null(bridge.HandleAsync("http://127.0.0.1:5601/", request).GetAwaiter().GetResult());
            Assert.False(ran);

            var viaName = bridge.HandleAsync($"http://localhost:{Live}/", request).GetAwaiter().GetResult();
            Assert.NotNull(viaName);
            Assert.False(SsfwGateway.IsOk(viaName!), viaName);
            Assert.False(ran);
        });
    }

    private static SessionAttentionPayload Attention() => new("b", "i", "/r", "t");

    [Fact]
    public void G10b_EventsToTheMainWindow_NeedTheLivePort()
    {
        using var home = new TempHomeScope("shellpolicy-events");
        string? Emit(int port, string origin) =>
            new SsfwEvents(SsfwLane.Direct, () => port)
                .Emit(SsfwEvent.SessionAttention, Attention(), "main", origin);

        Assert.NotNull(Emit(Live, $"http://127.0.0.1:{Live}"));
        Assert.Null(Emit(Live, "http://127.0.0.1:5601"));
        Assert.Null(Emit(0, $"http://127.0.0.1:{Live}"));
        Assert.Null(Emit(Live, ""));
    }

    private sealed class FakeRecoveryHost : IRecoveryHost
    {
        public readonly List<string> Calls = new();
        public string? LastPage;

        public void ReloadAfter(long delayMs) => Calls.Add($"reload:{delayMs}");

        public void RecreateAfter(long delayMs, string? pageHtml)
        {
            Calls.Add($"recreate:{delayMs}:{(pageHtml is null ? "dashboard" : "page")}");
            LastPage = pageHtml;
        }

        public void ShowPage(string html)
        {
            Calls.Add("page");
            LastPage = html;
        }

        public void ShowPageAfter(long delayMs, string html)
        {
            Calls.Add($"pageafter:{delayMs}");
            LastPage = html;
        }
    }

    private sealed class Clock
    {
        public long Now;
    }

    private static (ViewRecovery Recovery, FakeRecoveryHost Host, Clock Clock, List<string> Log) Recovery(int port = Live)
    {
        var host = new FakeRecoveryHost();
        var clock = new Clock();
        var log = new List<string>();
        return (new ViewRecovery(host, () => clock.Now, () => port, log.Add), host, clock, log);
    }

    [Fact]
    public void G1_ARenderProcessThatStops_IsReloadedWithTheBackoffOfTheContract_ThenTheErrorPageShows()
    {
        var (recovery, host, clock, _) = Recovery();

        foreach (var at in new long[] { 0, 1_000, 2_000 })
        {
            clock.Now = at;
            recovery.OnProcessFailed(CoreWebView2ProcessFailedKind.RenderProcessExited);
        }

        Assert.Equal(new[] { "reload:500", "reload:2000", "reload:8000" }, host.Calls);

        clock.Now = 3_000;
        recovery.OnProcessFailed(CoreWebView2ProcessFailedKind.RenderProcessExited);
        Assert.Equal("page", host.Calls[^1]);
        Assert.Equal(4, host.Calls.Count);
        Assert.Equal(SsfwShell.ErrorPage(SsfwShell.PageWebContentCrashed, Live), host.LastPage);
        Assert.Contains("The dashboard view stopped", host.LastPage);
        Assert.Contains($"http://127.0.0.1:{Live}/", host.LastPage);
    }

    [Fact]
    public void FIXNOW1_RenderCrashesPastTheCap_ShowTheErrorPageOnce_AndEveryLaterShowWaitsTheLargestBackoff()
    {
        var (recovery, host, clock, _) = Recovery();
        var largest = SsfwShell.RecoveryBackoffMs().Max();
        Assert.Equal(8000L, largest);

        for (var i = 0; i < 4; i++)
        {
            clock.Now = i * 10;
            recovery.OnProcessFailed(CoreWebView2ProcessFailedKind.RenderProcessExited);
        }

        for (var i = 0; i < 5; i++)
        {
            clock.Now = 100 + i * 10;
            recovery.OnProcessFailed(CoreWebView2ProcessFailedKind.RenderProcessExited);
        }

        Assert.Equal(1, host.Calls.Count(call => call == "page"));
        var later = host.Calls.Skip(4).ToList();
        Assert.Equal(5, later.Count);
        Assert.All(later, call =>
        {
            Assert.StartsWith("pageafter:", call, StringComparison.Ordinal);
            Assert.True(long.Parse(call.Split(':')[1]) >= largest, call);
        });
    }

    [Fact]
    public void FIXNOW1_TheErrorPageIsShownAtOnceAgain_OnceTheWindowHasPassedAndTheCapIsReachedAgain()
    {
        var (recovery, host, clock, _) = Recovery();
        for (var i = 0; i < 5; i++)
        {
            clock.Now = i;
            recovery.OnProcessFailed(CoreWebView2ProcessFailedKind.RenderProcessExited);
        }

        for (var i = 0; i < 4; i++)
        {
            clock.Now = SsfwShell.RecoveryWindowMs + 100 + i;
            recovery.OnProcessFailed(CoreWebView2ProcessFailedKind.RenderProcessExited);
        }

        Assert.Equal(2, host.Calls.Count(call => call == "page"));
    }

    [Fact]
    public void G1_TheBackoffValues_ComeFromTheContract()
    {
        var (recovery, host, clock, _) = Recovery();
        var expected = SsfwShell.RecoveryBackoffMs();

        for (var i = 0; i < SsfwShell.RecoveryMaxRetries; i++)
        {
            clock.Now = i * 10;
            recovery.OnProcessFailed(CoreWebView2ProcessFailedKind.RenderProcessExited);
        }

        Assert.Equal(
            expected.Take(SsfwShell.RecoveryMaxRetries).Select(ms => $"reload:{ms}"),
            host.Calls);
    }

    [Fact]
    public void G1_CrashesOutsideTheWindow_DoNotCount()
    {
        var (recovery, host, clock, _) = Recovery();

        for (var i = 0; i < 3; i++)
        {
            clock.Now = i;
            recovery.OnProcessFailed(CoreWebView2ProcessFailedKind.RenderProcessExited);
        }

        clock.Now = SsfwShell.RecoveryWindowMs + 10;
        recovery.OnProcessFailed(CoreWebView2ProcessFailedKind.RenderProcessExited);

        Assert.Equal("reload:500", host.Calls[^1]);
        Assert.Equal(1, recovery.CrashesInWindow);
    }

    [Theory]
    [InlineData(CoreWebView2ProcessFailedKind.RenderProcessExited)]
    [InlineData(CoreWebView2ProcessFailedKind.RenderProcessUnresponsive)]
    [InlineData(CoreWebView2ProcessFailedKind.FrameRenderProcessExited)]
    public void G1_TheRenderKinds_Reload(CoreWebView2ProcessFailedKind kind)
    {
        Assert.Equal(ViewFailureAction.Reload, ViewRecovery.Classify(kind));
        var (recovery, host, _, _) = Recovery();
        recovery.OnProcessFailed(kind);
        Assert.Equal(new[] { "reload:500" }, host.Calls);
    }

    [Fact]
    public void G1_ABrowserProcessThatStops_BuildsANewController_AndThenShowsThePageInIt()
    {
        var (recovery, host, clock, _) = Recovery();

        Assert.Equal(ViewFailureAction.Recreate, ViewRecovery.Classify(CoreWebView2ProcessFailedKind.BrowserProcessExited));
        foreach (var at in new long[] { 0, 10, 20 })
        {
            clock.Now = at;
            recovery.OnProcessFailed(CoreWebView2ProcessFailedKind.BrowserProcessExited);
        }

        Assert.Equal(new[] { "recreate:500:dashboard", "recreate:2000:dashboard", "recreate:8000:dashboard" }, host.Calls);

        clock.Now = 30;
        recovery.OnProcessFailed(CoreWebView2ProcessFailedKind.BrowserProcessExited);
        Assert.Equal("recreate:0:page", host.Calls[^1]);
        Assert.Contains("The dashboard view stopped", host.LastPage);
    }

    [Fact]
    public void F2_RepeatedBrowserProcessEventsOverTheCap_GiveExactlyOneTerminalRecreate()
    {
        var (recovery, host, clock, log) = Recovery();

        for (var i = 0; i < 3; i++)
        {
            clock.Now = i * 10;
            recovery.OnProcessFailed(CoreWebView2ProcessFailedKind.BrowserProcessExited);
        }

        for (var i = 0; i < 6; i++)
        {
            clock.Now = 30 + i * 10;
            recovery.OnProcessFailed(CoreWebView2ProcessFailedKind.BrowserProcessExited);
        }

        Assert.Equal(1, host.Calls.Count(call => call == "recreate:0:page"));
        Assert.Equal(4, host.Calls.Count);
        Assert.Contains(log, line => line.Contains("terminal recreate is already done", StringComparison.Ordinal));
    }

    [Fact]
    public void F2_AfterTheWindow_ANewTerminalRecreateIsAllowed()
    {
        var (recovery, host, clock, _) = Recovery();

        for (var i = 0; i < 4; i++)
        {
            clock.Now = i;
            recovery.OnProcessFailed(CoreWebView2ProcessFailedKind.BrowserProcessExited);
        }

        for (var i = 0; i < 4; i++)
        {
            clock.Now = SsfwShell.RecoveryWindowMs + 100 + i;
            recovery.OnProcessFailed(CoreWebView2ProcessFailedKind.BrowserProcessExited);
        }

        Assert.Equal(2, host.Calls.Count(call => call == "recreate:0:page"));
    }

    [Theory]
    [InlineData(CoreWebView2ProcessFailedKind.GpuProcessExited)]
    [InlineData(CoreWebView2ProcessFailedKind.UtilityProcessExited)]
    [InlineData(CoreWebView2ProcessFailedKind.SandboxHelperProcessExited)]
    [InlineData(CoreWebView2ProcessFailedKind.UnknownProcessExited)]
    public void G1_OtherKinds_AreOnlyLogged_BecauseTheRuntimeRestartsThem(CoreWebView2ProcessFailedKind kind)
    {
        Assert.Equal(ViewFailureAction.Ignore, ViewRecovery.Classify(kind));
        var (recovery, host, _, log) = Recovery();
        recovery.OnProcessFailed(kind);
        Assert.Empty(host.Calls);
        Assert.Equal(0, recovery.CrashesInWindow);
        Assert.Contains(log, line => line.Contains(kind.ToString(), StringComparison.Ordinal));
    }

    [Fact]
    public void G1_TheErrorPage_HasAnInertReloadLinkWhenTheLivePortIsUnknown()
    {
        var (recovery, host, clock, _) = Recovery(port: 0);
        for (var i = 0; i < 4; i++)
        {
            clock.Now = i;
            recovery.OnProcessFailed(CoreWebView2ProcessFailedKind.RenderProcessExited);
        }

        Assert.Contains("href=\"#\"", host.LastPage);
    }

    [Fact]
    public void G1_TheRecoveryHost_HasNoWayToRestartTheServer()
    {
        var members = typeof(IRecoveryHost).GetMethods().Select(m => m.Name).OrderBy(n => n, StringComparer.Ordinal);
        Assert.Equal(new[] { "RecreateAfter", "ReloadAfter", "ShowPage", "ShowPageAfter" }, members);
    }

    [Fact]
    public void FIXNOW2_APageWhileTheControllerIsDead_IsHandedToTheWaitingRebuild_AndNothingIsCancelled()
    {
        var plan = NativePage.PlanNativePage(recreatePending: true, "<html>serve-down</html>");

        Assert.False(plan.CancelPending);
        Assert.False(plan.ShowNow);
        Assert.Equal("<html>serve-down</html>", plan.HandedToRebuild);
    }

    [Fact]
    public void FIXNOW2_APageWhileTheControllerLives_CancelsTheWaitingReload_AndShowsAtOnce()
    {
        var plan = NativePage.PlanNativePage(recreatePending: false, "<html>serve-down</html>");

        Assert.True(plan.CancelPending);
        Assert.True(plan.ShowNow);
        Assert.Null(plan.HandedToRebuild);
    }

    [Theory]
    [InlineData(true, true)]
    [InlineData(false, false)]
    public void FIXNOW2_ReloadAndNavigate_FoldIntoTheRebuild_OnlyWhileTheControllerIsDead(bool recreatePending, bool folds)
    {
        Assert.Equal(folds, NativePage.FoldIntoRebuild(recreatePending));
    }

    private sealed class WebView2RuntimeNotFoundException : Exception
    {
        public WebView2RuntimeNotFoundException() : base("no runtime") { }
    }

    [Fact]
    public void G2_AVersionBelowTheFloor_GivesTheWarning_AndTheRecordKeepsTheFloorAndTheVersion()
    {
        var check = EngineFloor.Evaluate(() => "110.0.1587.57");

        Assert.Equal("111.0.0.0", check.Record.Floor);
        Assert.Equal("110.0.1587.57", check.Record.Version);
        Assert.Equal("below", check.Record.Status);
        Assert.False(check.Record.Ok);
        Assert.Contains("110.0.1587.57", check.Warning);
        Assert.Contains("111.0.0.0", check.Warning);
        Assert.Contains("keeps running", check.Warning);
        Assert.Contains("developer.microsoft.com/microsoft-edge/webview2", check.Warning);
        Assert.False(check.RuntimeMissing);
    }

    [Theory]
    [InlineData("111.0.0.0")]
    [InlineData("111.0.1661.41")]
    [InlineData("126.0.2592.87")]
    [InlineData("123.0.2420.0 canary")]
    public void G2_AVersionAtOrAboveTheFloor_GivesNoWarning(string version)
    {
        var check = EngineFloor.Evaluate(() => version);

        Assert.Equal("ok", check.Record.Status);
        Assert.True(check.Record.Ok);
        Assert.Equal("", check.Warning);
    }

    [Fact]
    public void G2_TheHealthFields_UseTheNamesOfTheContract()
    {
        var check = EngineFloor.Evaluate(() => "110.0.0.0");
        using var doc = JsonDocument.Parse(JsonSerializer.Serialize(check.Health));
        var root = doc.RootElement;

        Assert.Equal(SsfwShell.EngineFloor("win"), root.GetProperty("engineFloor").GetString());
        Assert.Equal("110.0.0.0", root.GetProperty("engineVersion").GetString());
        Assert.Equal("below", root.GetProperty("engineStatus").GetString());
        Assert.False(root.GetProperty("engineOk").GetBoolean());
    }

    [Fact]
    public void G2_TheParityDocument_CarriesTheEngineRecord()
    {
        var facts = new ParitySelfCheck.Facts(
            "SigmaShakeDesktop.exe",
            "9.9.9",
            false,
            null,
            false,
            null,
            null,
            Array.Empty<(string Kind, bool FromDashboard, string Decision)>(),
            EngineFloor.Evaluate(() => "110.0.0.0"));

        using var doc = JsonDocument.Parse(ParitySelfCheck.Document(facts));
        var engine = doc.RootElement.GetProperty("engine");
        Assert.Equal("111.0.0.0", engine.GetProperty("engineFloor").GetString());
        Assert.Equal("110.0.0.0", engine.GetProperty("engineVersion").GetString());
        Assert.Equal("below", engine.GetProperty("engineStatus").GetString());
        Assert.False(engine.GetProperty("engineOk").GetBoolean());
    }

    [Fact]
    public void G2_AVersionThatCannotBeRead_GivesUnknown_AndTheWarning()
    {
        var check = EngineFloor.Evaluate(() => "not-a-version");

        Assert.Equal("unknown", check.Record.Status);
        Assert.Equal("unknown", check.Record.Version);
        Assert.False(check.Record.Ok);
        Assert.Contains("cannot read the version", check.Warning);
    }

    [Fact]
    public void G2_AMissingRuntime_GivesNoSecondWarning_BecauseAnotherDialogCoversIt()
    {
        var log = new List<string>();
        var check = EngineFloor.Evaluate(() => throw new WebView2RuntimeNotFoundException(), log: log.Add);

        Assert.True(check.RuntimeMissing);
        Assert.Equal("", check.Warning);
        Assert.Equal("unknown", check.Record.Status);
        Assert.Single(log);
    }

    [Fact]
    public void G2_AnotherReadFailure_GivesTheWarning_AndDoesNotThrow()
    {
        var check = EngineFloor.Evaluate(() => throw new InvalidOperationException("boom"));

        Assert.False(check.RuntimeMissing);
        Assert.Equal("unknown", check.Record.Status);
        Assert.NotEqual("", check.Warning);
    }

    [Fact]
    public void G2_ANullVersion_IsUnknown()
    {
        Assert.Equal("unknown", EngineFloor.Evaluate(() => null).Record.Status);
        Assert.Equal("", EngineFloor.Normalize(null));
        Assert.Equal("", EngineFloor.Normalize("   "));
        Assert.Equal("120.0.1.2", EngineFloor.Normalize(" 120.0.1.2 beta "));
    }

    [Fact]
    public void G2_TheRuntimeComparer_IsASecondOpinion_ThatOnlyLogsADisagreement()
    {
        var log = new List<string>();

        EngineFloor.Evaluate(() => "110.0.0.0", (a, b) => -1, log.Add);
        EngineFloor.Evaluate(() => "120.0.0.0", (a, b) => 1, log.Add);
        Assert.Empty(log);

        var check = EngineFloor.Evaluate(() => "110.0.0.0", (a, b) => 1, log.Add);
        Assert.Equal("below", check.Record.Status);
        Assert.Single(log);
        Assert.Contains("runtime comparer says", log[0], StringComparison.Ordinal);

        log.Clear();
        var failed = EngineFloor.Evaluate(() => "110.0.0.0", (a, b) => throw new ArgumentException("bad"), log.Add);
        Assert.Equal("below", failed.Record.Status);
        Assert.Single(log);
    }

    [Fact]
    public void G2_TheComparerIsNotCalled_WhenThereIsNoVersion()
    {
        var calls = 0;
        EngineFloor.Evaluate(() => "", (a, b) => { calls++; return 0; });
        Assert.Equal(0, calls);
    }

    [Fact]
    public void G2_TheLiveCheck_NeverThrows_AndFillsTheRecord()
    {
        var check = EngineFloor.EvaluateLive();
        Assert.Equal("111.0.0.0", check.Record.Floor);
        Assert.Contains(check.Record.Status, new[] { "ok", "below", "unknown" });
        Assert.Equal(check.Record.Status == "ok", check.Record.Ok);
    }

    [Theory]
    [InlineData("\"ok\"", "ok")]
    [InlineData("\"fail:color-mix,has-selector\"", "fail:color-mix,has-selector")]
    [InlineData("\"fail:not-a-probe\"", "unknown")]
    [InlineData("\"something\"", "unknown")]
    [InlineData("null", "unknown")]
    [InlineData("{", "unknown")]
    [InlineData(null, "unknown")]
    public void G2_TheProbeAnswer_IsReadThroughTheGeneratedVerdict(string? raw, string expected)
    {
        Assert.Equal(expected, EngineFloor.ProbeVerdict(raw));
    }

    private sealed class WakeRig
    {
        public long Now = 10_000;
        public bool Healthy = true;
        public bool ThrowOnHealth;
        public readonly List<TimeSpan> HealthTimeouts = new();
        public int Reloads;
        public int ServeDowns;
        public readonly List<string> Log = new();
        public readonly WakeRefresh Wake;

        public WakeRig()
        {
            Wake = new WakeRefresh(
                () => Now,
                timeout =>
                {
                    HealthTimeouts.Add(timeout);
                    if (ThrowOnHealth) throw new InvalidOperationException("probe");
                    return Task.FromResult(Healthy);
                },
                () => Reloads++,
                () => ServeDowns++,
                Log.Add);
        }
    }

    [Fact]
    public void G7_AResume_ChecksTheHealth_AndReloadsOnlyTheView()
    {
        var rig = new WakeRig();

        var decision = rig.Wake.OnResumeAsync().GetAwaiter().GetResult();

        Assert.Equal("reload-view", decision);
        Assert.Equal(1, rig.Reloads);
        Assert.Equal(0, rig.ServeDowns);
        Assert.Equal(new[] { TimeSpan.FromMilliseconds(SsfwShell.WakeHealthTimeoutMs) }, rig.HealthTimeouts);
        Assert.Equal(rig.Now, rig.Wake.LastHandledMs);
    }

    [Fact]
    public void G7_AServerThatDoesNotAnswer_ShowsTheServeDownPage_AndDoesNotReload()
    {
        var rig = new WakeRig { Healthy = false };

        Assert.Equal("show-serve-down", rig.Wake.OnResumeAsync().GetAwaiter().GetResult());
        Assert.Equal(0, rig.Reloads);
        Assert.Equal(1, rig.ServeDowns);
    }

    [Fact]
    public void G7_AHealthCheckThatThrows_CountsAsAServerThatIsDown()
    {
        var rig = new WakeRig { ThrowOnHealth = true };

        Assert.Equal("show-serve-down", rig.Wake.OnResumeAsync().GetAwaiter().GetResult());
        Assert.Equal(1, rig.ServeDowns);
        Assert.Contains(rig.Log, line => line.Contains("health check failed", StringComparison.Ordinal));
    }

    [Fact]
    public void G7_ASecondResumeInsideTheDebounceTime_IsIgnored_WithoutAHealthCall()
    {
        var rig = new WakeRig();
        rig.Wake.OnResumeAsync().GetAwaiter().GetResult();

        rig.Now += SsfwShell.WakeDebounceMs - 1;
        Assert.Equal("ignore", rig.Wake.OnResumeAsync().GetAwaiter().GetResult());
        Assert.Equal(1, rig.Reloads);
        Assert.Single(rig.HealthTimeouts);

        rig.Now += 1;
        Assert.Equal("reload-view", rig.Wake.OnResumeAsync().GetAwaiter().GetResult());
        Assert.Equal(2, rig.Reloads);
        Assert.Equal(2, rig.HealthTimeouts.Count);
    }

    [Fact]
    public void G7_OnlyTheResumeMode_StartsTheRefresh()
    {
        Assert.True(WakeRefresh.IsResume(PowerModes.Resume));
        Assert.False(WakeRefresh.IsResume(PowerModes.Suspend));
        Assert.False(WakeRefresh.IsResume(PowerModes.StatusChange));
    }

    [Fact]
    public void G7_TheWakeRefresh_HasNoWayToRestartTheServer()
    {
        var parameters = typeof(WakeRefresh).GetConstructors().Single().GetParameters().Select(p => p.Name).ToArray();
        Assert.Equal(new[] { "nowMs", "checkHealth", "reloadView", "showServeDown", "log" }, parameters);
    }

    [Fact]
    public void G8_ANavigationThatFailsOnTheLiveOrigin_IsAServeDownFailure()
    {
        var live = $"http://127.0.0.1:{Live}/";

        WithLivePort(Live, () =>
        {
            Assert.True(NativePage.IsServeDownFailure(false, CoreWebView2WebErrorStatus.CannotConnect, live));
            Assert.True(NativePage.IsServeDownFailure(false, CoreWebView2WebErrorStatus.ConnectionAborted, live));
            Assert.True(NativePage.IsServeDownFailure(false, CoreWebView2WebErrorStatus.Timeout, $"http://localhost:{Live}/plugins"));

            Assert.False(NativePage.IsServeDownFailure(true, CoreWebView2WebErrorStatus.Unknown, live));
            Assert.False(NativePage.IsServeDownFailure(false, CoreWebView2WebErrorStatus.OperationCanceled, live));
            Assert.False(NativePage.IsServeDownFailure(false, CoreWebView2WebErrorStatus.CannotConnect, "https://example.com/"));
            Assert.False(NativePage.IsServeDownFailure(false, CoreWebView2WebErrorStatus.CannotConnect, null));
            Assert.False(NativePage.IsServeDownFailure(false, CoreWebView2WebErrorStatus.CannotConnect, "about:blank"));

            Assert.False(NativePage.IsServeDownFailure(false, CoreWebView2WebErrorStatus.CannotConnect, "http://127.0.0.1:5601/"));
        });

        WithLivePort(null, () =>
        {
            Assert.True(NativePage.IsServeDownFailure(false, CoreWebView2WebErrorStatus.CannotConnect, live));
            LiveDashboardPort.Revoke(Live);
            try
            {
                Assert.False(NativePage.IsServeDownFailure(false, CoreWebView2WebErrorStatus.CannotConnect, live));
            }
            finally
            {
                LiveDashboardPort.ClearRevoked();
            }
        });
    }

    [Fact]
    public void G8_AnHttpErrorAnswer_IsNotAServeDownFailure_OnlyAConnectionErrorIs()
    {
        var live = $"http://127.0.0.1:{Live}/";

        WithLivePort(Live, () =>
        {
            Assert.False(NativePage.IsServeDownFailure(false, CoreWebView2WebErrorStatus.Unknown, live));
            Assert.False(NativePage.IsServeDownFailure(false, CoreWebView2WebErrorStatus.CertificateCommonNameIsIncorrect, live));
            Assert.False(NativePage.IsServeDownFailure(false, CoreWebView2WebErrorStatus.RedirectFailed, live));

            foreach (var status in new[]
            {
                CoreWebView2WebErrorStatus.CannotConnect,
                CoreWebView2WebErrorStatus.ConnectionAborted,
                CoreWebView2WebErrorStatus.ConnectionReset,
                CoreWebView2WebErrorStatus.Disconnected,
                CoreWebView2WebErrorStatus.ServerUnreachable,
                CoreWebView2WebErrorStatus.Timeout,
                CoreWebView2WebErrorStatus.HostNameNotResolved,
            })
            {
                Assert.True(NativePage.IsConnectionFailure(status), status.ToString());
                Assert.True(NativePage.IsServeDownFailure(false, status, live), status.ToString());
            }
        });
    }

    [Fact]
    public void G8_TheServeDownPage_ShowsTheStatusTheNextStepAndAReloadLinkToTheLivePort()
    {
        WithLivePort(Live, () =>
        {
            var page = NativePage.ServeDownPage($"http://127.0.0.1:{Live}/");

            Assert.Equal(SsfwShell.ErrorPage(SsfwShell.PageServeDown, Live), page);
            Assert.Contains("cannot reach its local server", page);
            Assert.Contains("The local server does not answer.", page);
            Assert.Contains("ssg doctor", page);
            Assert.Contains($"href=\"http://127.0.0.1:{Live}/\"", page);
            Assert.DoesNotContain("<script", page, StringComparison.OrdinalIgnoreCase);
            Assert.DoesNotContain("https://", page, StringComparison.Ordinal);
        });
    }

    [Fact]
    public void G8_ThePortOfTheReloadLink_FollowsTheLivePortThenThePageThatFailed_AndNeverARevokedPort()
    {
        WithLivePort(5600, () => Assert.Equal(5600, NativePage.PortForPage("http://127.0.0.1:5599/")));

        WithLivePort(null, () =>
        {
            Assert.Equal(5599, NativePage.PortForPage("http://127.0.0.1:5599/x"));
            Assert.Equal(0, NativePage.PortForPage(null));
            Assert.Equal(0, NativePage.PortForPage("https://example.com/"));

            LiveDashboardPort.Revoke(5599);
            try
            {
                Assert.Equal(0, NativePage.PortForPage("http://127.0.0.1:5599/"));
            }
            finally
            {
                LiveDashboardPort.ClearRevoked();
            }
        });
    }

    [Fact]
    public void G8_TheReloadLinkOfAPage_IsAnUntokenedLoopbackUrl()
    {
        Assert.True(NativePage.IsReloadLink($"http://127.0.0.1:{Live}/"));
        Assert.True(NativePage.IsReloadLink("http://localhost:5600/plugins"));
        Assert.False(NativePage.IsReloadLink($"http://127.0.0.1:{Live}/?token=abc"));
        Assert.False(NativePage.IsReloadLink("https://example.com/"));
        Assert.False(NativePage.IsReloadLink("#"));
        Assert.False(NativePage.IsReloadLink(null));
    }

    [Fact]
    public void G8_ReloadLinkOnTheLivePort_IsCancelledAndNavigatedOnce_AndTheFlagEnds()
    {
        WithLivePort(Live, () =>
        {
            var url = $"http://127.0.0.1:{Live}/";
            var result = NativePage.ReloadLinkAction(true, url);

            Assert.True(result.Cancel);
            Assert.Equal(url, result.NavigateUrl);
            Assert.False(result.ShownAfter);
        });
    }

    [Fact]
    public void G8_ReloadLinkWithNoLivePort_IsCancelledWithNoNavigation_AndThePageStays()
    {
        WithLivePort(null, () =>
        {
            var result = NativePage.ReloadLinkAction(true, $"http://127.0.0.1:{Live}/");

            Assert.True(result.Cancel);
            Assert.Null(result.NavigateUrl);
            Assert.True(result.ShownAfter);
        });
    }

    [Fact]
    public void F1_ASecondTokenlessNavigation_IsNotCancelledAgain_SoThereIsNoLoopWithNoToken()
    {
        WithLivePort(Live, () =>
        {
            var url = $"http://127.0.0.1:{Live}/";
            var shown = true;

            var first = NativePage.ReloadLinkAction(shown, url);
            shown = first.ShownAfter;
            Assert.True(first.Cancel);
            Assert.NotNull(first.NavigateUrl);

            var second = NativePage.ReloadLinkAction(shown, first.NavigateUrl);
            Assert.False(second.Cancel);
            Assert.Null(second.NavigateUrl);
            Assert.False(second.ShownAfter);
        });
    }

    [Fact]
    public void G8_AnyOtherNavigation_EndsTheNativePage_AndTheDataUrlOfThePageDoesNot()
    {
        WithLivePort(Live, () =>
        {
            var other = NativePage.ReloadLinkAction(true, $"http://127.0.0.1:{Live}/?token=abc");
            Assert.False(other.Cancel);
            Assert.False(other.ShownAfter);

            var data = NativePage.ReloadLinkAction(true, "data:text/html;charset=utf-8;base64,PGh0bWw+");
            Assert.False(data.Cancel);
            Assert.True(data.ShownAfter);

            var none = NativePage.ReloadLinkAction(false, $"http://127.0.0.1:{Live}/");
            Assert.False(none.Cancel);
            Assert.False(none.ShownAfter);
        });
    }

    [Fact]
    public void G8_TheNativePageNavigation_IsRecognizedAsADataUrl()
    {
        Assert.True(NativePage.IsDataHtml("data:text/html;charset=utf-8;base64,PGh0bWw+"));
        Assert.True(NativePage.IsDataHtml("DATA:TEXT/HTML,x"));
        Assert.False(NativePage.IsDataHtml("data:text/plain,x"));
        Assert.False(NativePage.IsDataHtml("https://example.com/"));
        Assert.False(NativePage.IsDataHtml(null));
    }

    [Fact]
    public void F5_TheNavigationLock_LetsOneDataUrlPassPerArm_AndRefusesASecondOne()
    {
        const string data = "data:text/html;charset=utf-8;base64,PGh0bWw+";

        var first = NativePage.LockDecision(true, data);
        Assert.True(first.Allow);
        Assert.False(first.ArmedAfter);

        var second = NativePage.LockDecision(first.ArmedAfter, data);
        Assert.False(second.Allow);
        Assert.False(second.ArmedAfter);
    }

    [Fact]
    public void F5_TheNavigationLock_RefusesADataUrlThatWasNotArmed_AndAnArmedNonDataUrl()
    {
        const string data = "data:text/html,x";

        Assert.False(NativePage.LockDecision(false, data).Allow);
        Assert.False(NativePage.LockDecision(true, "https://example.com/").Allow);
        Assert.False(NativePage.LockDecision(true, null).Allow);

        Assert.False(NativePage.LockDecision(true, "https://example.com/").ArmedAfter);
    }

    [Fact]
    public void G8_BothPages_HaveNoScriptNoRemoteFile_AndTheSameNextStep()
    {
        foreach (var variant in new[] { SsfwShell.PageServeDown, SsfwShell.PageWebContentCrashed })
        {
            var page = SsfwShell.ErrorPage(variant, Live);
            Assert.DoesNotContain("<script", page, StringComparison.OrdinalIgnoreCase);
            Assert.DoesNotContain("src=", page, StringComparison.OrdinalIgnoreCase);
            Assert.Contains("ssg doctor", page);
            Assert.Contains(">Reload</a>", page);
        }
    }

    [Fact]
    public async Task F3_ASecondStartWhileTheFirstRuns_WaitsForIt_AndDoesNotRunTheSetupAgain()
    {
        var once = new InitOnce();
        var gate = new TaskCompletionSource();
        var runs = 0;

        Task Setup()
        {
            runs++;
            return gate.Task;
        }

        var first = once.RunAsync(Setup);
        var second = once.RunAsync(Setup);
        Assert.False(first.IsCompleted);
        Assert.False(second.IsCompleted);

        gate.SetResult();
        await Task.WhenAll(first, second);

        Assert.Equal(1, runs);
        Assert.True(once.Started);
    }

    [Fact]
    public async Task F3_AResetControllerRunsTheSetupAgain_AndAFailedSetupCanBeTriedAgain()
    {
        var once = new InitOnce();
        var runs = 0;

        await once.RunAsync(() => { runs++; return Task.CompletedTask; });
        await once.RunAsync(() => { runs++; return Task.CompletedTask; });
        Assert.Equal(1, runs);

        once.Reset();
        Assert.False(once.Started);
        await once.RunAsync(() => { runs++; return Task.CompletedTask; });
        Assert.Equal(2, runs);

        once.Reset();
        await Assert.ThrowsAsync<InvalidOperationException>(() => once.RunAsync(() => Task.FromException(new InvalidOperationException("no"))));
        Assert.False(once.Started);
        await once.RunAsync(() => { runs++; return Task.CompletedTask; });
        Assert.Equal(3, runs);
    }
}
