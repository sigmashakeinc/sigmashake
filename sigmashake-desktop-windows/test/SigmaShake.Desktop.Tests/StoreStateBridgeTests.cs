#nullable enable

using System;
using System.Collections.Generic;
using System.IO;
using System.Linq;
using System.Text.Json;
using System.Threading;
using System.Threading.Tasks;

using SigmaShake.Desktop.Core;
using SigmaShake.Desktop.Rpc;

using Ssfw;

using Xunit;

namespace SigmaShake.Desktop.Tests;

public sealed class StoreStateBridgeTests
{
    private const int Live = 5599;
    private const string Origin = "http://127.0.0.1:5599/";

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

    private static T Wait<T>(Task<T> task) => task.GetAwaiter().GetResult();

    private static JsonElement Parse(string json) => JsonDocument.Parse(json).RootElement.Clone();

    private static string Request(string method, string id = "r1") =>
        "{\"v\":1,\"id\":\"" + id + "\",\"method\":\"" + method + "\",\"params\":{}}";

    private static DashboardBridge Bridge(SsfwLane lane, RpcRateLimiter? limiter = null) =>
        new(_ => true, limiter: limiter, lane: lane);

    private static JsonElement Call(DashboardBridge bridge, string method, string source = Origin) =>
        Parse(Wait(bridge.HandleAsync(source, Request(method)))!);

    [Theory]
    [InlineData(SsfwLane.Msix, "msix")]
    [InlineData(SsfwLane.Direct, "direct")]
    [InlineData(SsfwLane.Dev, "dev")]
    public void GetHostLane_AnswersWinAndTheLaneOfTheBridge(SsfwLane lane, string wire)
    {
        var host = new SsfwHost(Bridge(lane).Lookup);

        var result = Wait(host.GetHostLaneAsync(new GetHostLaneParams(), CancellationToken.None));

        Assert.Equal(GetHostLaneResultOs.Win, result.Os);
        Assert.Equal(SsfwWire.ParseGetHostLaneResultLane(wire), result.Lane);
    }

    [Theory]
    [InlineData(SsfwLane.Msix)]
    [InlineData(SsfwLane.Direct)]
    [InlineData(SsfwLane.Dev)]
    public void GetHostLane_EqualsTheLaneOfTheSelfCheck(SsfwLane lane)
    {
        WithLivePort(Live, () =>
        {
            var bridge = Bridge(lane);

            var reply = Call(bridge, "getHostLane");
            var self = Parse(Wait(bridge.Gateway.SelfCheckLineAsync()));

            Assert.True(reply.GetProperty("ok").GetBoolean(), reply.ToString());
            Assert.Equal(self.GetProperty("lane").GetString(), reply.GetProperty("result").GetProperty("lane").GetString());
            Assert.Equal(self.GetProperty("os").GetString(), reply.GetProperty("result").GetProperty("os").GetString());
        });
    }

    [Fact]
    public void GetHostLane_TakesNoParams_AndOtherWindowsAndOriginsAreRefused()
    {
        WithLivePort(Live, () =>
        {
            var bridge = Bridge(SsfwLane.Direct);
            var bad = Parse(Wait(bridge.HandleAsync(Origin, "{\"v\":1,\"id\":\"p\",\"method\":\"getHostLane\",\"params\":{\"x\":1}}"))!);
            Assert.False(bad.GetProperty("ok").GetBoolean());
            Assert.Equal("invalid_params", bad.GetProperty("error").GetProperty("code").GetString());

            var wizard = Parse(Wait(bridge.Gateway.DispatchMethodAsync("getHostLane", "wizard", "https://app.sigmashake.local/")));
            Assert.False(wizard.GetProperty("ok").GetBoolean());
            Assert.Equal("denied", wizard.GetProperty("error").GetProperty("code").GetString());
        });
    }

    [Theory]
    [InlineData(SsfwLane.Msix)]
    [InlineData(SsfwLane.Direct)]
    [InlineData(SsfwLane.Dev)]
    public void GetStoreState_IsAnUnknownMethod_InEveryLane(SsfwLane lane)
    {
        WithLivePort(Live, () =>
        {
            var reply = Call(Bridge(lane), "getStoreState");

            Assert.False(reply.GetProperty("ok").GetBoolean(), reply.ToString());
            Assert.Equal("unknown_method", reply.GetProperty("error").GetProperty("code").GetString());
        });
    }

    [Fact]
    public void GetStoreState_IsAnUnknownMethod_ForEveryWindow()
    {
        WithLivePort(Live, () =>
        {
            var bridge = Bridge(SsfwLane.Msix);

            foreach (var window in new[] { "main", "setup", "wizard", "other" })
            {
                var reply = Parse(Wait(bridge.Gateway.DispatchMethodAsync("getStoreState", window, Origin)));
                Assert.False(reply.GetProperty("ok").GetBoolean(), window);
                Assert.Equal("unknown_method", reply.GetProperty("error").GetProperty("code").GetString());
            }
        });
    }

    [Theory]
    [InlineData("purchasePro")]
    [InlineData("restore")]
    [InlineData("getStoreState")]
    public void PurchaseRestoreAndStoreState_HaveNoHandler_InAnyLane(string method)
    {
        foreach (var lane in new[] { SsfwLane.Msix, SsfwLane.Direct, SsfwLane.Dev })
        {
            Assert.Null(Bridge(lane).Lookup(method));
        }
    }

    private static IEnumerable<string> SourceFiles()
    {
        var dir = AppContext.BaseDirectory;
        for (var i = 0; i < 12 && dir is not null; i++)
        {
            if (File.Exists(Path.Combine(dir, "SigmaShakeDesktop.sln")))
            {
                return Directory.EnumerateFiles(Path.Combine(dir, "src", "SigmaShake.Desktop"), "*.cs", SearchOption.AllDirectories)
                    .Where(f => !f.Contains($"{Path.DirectorySeparatorChar}obj{Path.DirectorySeparatorChar}", StringComparison.Ordinal)
                                && !f.Contains($"{Path.DirectorySeparatorChar}bin{Path.DirectorySeparatorChar}", StringComparison.Ordinal))
                    .ToList();
            }

            dir = Path.GetDirectoryName(dir);
        }

        throw new FileNotFoundException("SigmaShakeDesktop.sln not found above " + AppContext.BaseDirectory);
    }

    private static string Code(string file) =>
        string.Join("\n", File.ReadAllLines(file).Where(l => !l.TrimStart().StartsWith("//", StringComparison.Ordinal)));

    [Fact]
    public void ProductSource_HasNoRemovedPageChannel_AndNoSeedGlobals()
    {
        foreach (var file in SourceFiles())
        {
            var code = Code(file);
            foreach (var removed in new[]
            {
                "__sigmashakeDesktop", "messageHandlers", "ssg-mas-pro-changed", "CustomEvent(",
                "TryParseMasMessage", "AdmitMasMessage", "StoreMessageOrigin", "MaxStoreMessageChars",
                "HandleLegacyAsync", "LegacyRequest", "BuildGlassContractScript", "PublishGlassGlobal",
            })
            {
                Assert.False(code.Contains(removed, StringComparison.Ordinal), $"{Path.GetFileName(file)} still has {removed}");
            }

            Assert.False(code.Contains("window.__SSG_MAS", StringComparison.Ordinal), $"{Path.GetFileName(file)} writes a seed global");
        }
    }

    [Fact]
    public void TheOnlyWebMessageHandlers_AreTheSsfwBridges()
    {
        var counts = SourceFiles()
            .Select(f => (File: Path.GetFileName(f), Count: MergeSecurityW3Tests.Count(Code(f), "WebMessageReceived +=")))
            .Where(x => x.Count > 0)
            .OrderBy(x => x.File, StringComparer.Ordinal)
            .ToList();

        Assert.Equal(new[] { "DesktopWindow.cs", "ViewBridge.cs" }, counts.Select(x => x.File).ToArray());
        Assert.All(counts, x => Assert.Equal(1, x.Count));
        Assert.DoesNotContain("WebMessageReceived", RpcAdmissionTests.ReadApp("Ui", "DashboardWindow.cs"));
    }

    [Fact]
    public void TheDashboardHandler_ReadsOnlyAStringMessage_AfterTheOriginGate()
    {
        var body = MergeSecurityW3Tests.MethodBody(
            RpcAdmissionTests.ReadApp("Ui", "DesktopWindow.cs"), "private async void OnGlassWebMessageReceived(");

        Assert.DoesNotMatch(@"(?<!Post)WebMessageAsJson", body);
        Assert.Equal(1, MergeSecurityW3Tests.Count(body, "e.TryGetWebMessageAsString()"));
        Assert.True(
            body.IndexOf("DashboardBridge.IsAllowedDashboardOrigin(e.Source)", StringComparison.Ordinal)
            < body.IndexOf("e.TryGetWebMessageAsString()", StringComparison.Ordinal));
    }

    [Fact]
    public void TheReadFormPattern_MatchesReads_AndNotTheReplyPost()
    {
        const string pattern = @"(?<!Post)WebMessageAsJson";

        Assert.Matches(pattern, "e.WebMessageAsJson");
        Assert.Matches(pattern, "e.TryGetWebMessageAsJson");
        Assert.Matches(pattern, "TryGetWebMessageAsJson");
        Assert.DoesNotMatch(pattern, "core.PostWebMessageAsJson(reply)");
    }

    [Fact]
    public void TheDashboardWindow_InjectsNoDocumentScript()
    {
        var window = Code(SourceFiles().Single(f => f.EndsWith(Path.Combine("Ui", "DesktopWindow.cs"), StringComparison.Ordinal)));

        Assert.DoesNotContain("AddScriptToExecuteOnDocumentCreatedAsync", window);
        Assert.DoesNotContain("RemoveScriptToExecuteOnDocumentCreated", window);
        Assert.DoesNotContain("ExecuteScriptAsync", window);
    }

    [Theory]
    [InlineData("{\"channel\":\"mas\",\"body\":{\"method\":\"purchasePro\"}}")]
    [InlineData("{\"channel\":\"mas\",\"body\":{\"method\":\"restore\"}}")]
    [InlineData("{\"method\":\"purchasePro\"}")]
    [InlineData("{\"method\":\"setWindowOpacity\",\"params\":{\"opacity\":0.5}}")]
    public void TheOldMasAndOpacityTexts_AreDropped_AndNothingIsStarted(string text)
    {
        WithLivePort(Live, () =>
        {
            var applied = new List<double>();
            var bridge = new DashboardBridge(v => { applied.Add(v); return true; }, lane: SsfwLane.Msix);

            Assert.Null(Wait(bridge.HandleAsync(Origin, text)));

            Assert.Empty(applied);
        });
    }

    [Fact]
    public void Opacity_GoesOnlyThroughTheContractMethod()
    {
        WithLivePort(Live, () =>
        {
            var applied = new List<double>();
            var bridge = new DashboardBridge(v => { applied.Add(v); return true; }, lane: SsfwLane.Msix);

            var reply = Parse(Wait(bridge.HandleAsync(
                Origin, "{\"v\":1,\"id\":\"o1\",\"method\":\"setWindowOpacity\",\"params\":{\"opacity\":0.5}}"))!);

            Assert.True(reply.GetProperty("ok").GetBoolean(), reply.ToString());
            Assert.Equal(new[] { 0.5 }, applied);
        });
    }
}
