#nullable enable

using System;
using System.Collections.Generic;
using System.Linq;
using System.Text.Json;
using System.Threading;
using System.Threading.Tasks;

using Microsoft.Web.WebView2.WinForms;

using SigmaShake.Desktop.Rpc;
using SigmaShake.Desktop.Ui;

using Xunit;

namespace SigmaShake.Desktop.Tests;

public sealed class SsfwViewBridgeTests
{
    private const string SetupOrigin = "https://app.sigmashake.local/views/setup/index.html";
    private const string WizardOrigin = "https://app.sigmashake.local/views/wizard/index.html";

    private static void RunSta(Action body)
    {
        Exception? failure = null;
        var thread = new Thread(() =>
        {
            try { body(); }
            catch (Exception e) { failure = e; }
        });
        thread.SetApartmentState(ApartmentState.STA);
        thread.IsBackground = true;
        thread.Start();
        Assert.True(thread.Join(TimeSpan.FromSeconds(30)), "the STA body did not finish in time");
        if (failure is not null)
        {
            throw failure;
        }
    }

    private static void WithBridge(string window, Action<ViewBridge> body)
    {
        using (TestEnv.EnterGate())
        {
            using var home = new TempHomeScope("ssfwvb");
            RunSta(() =>
            {
                using var web = new WebView2();
                body(new ViewBridge(web, window));
            });
        }
    }

    private static JsonElement Parse(string? json)
    {
        Assert.NotNull(json);
        return JsonDocument.Parse(json!).RootElement.Clone();
    }

    [Fact]
    public void V1_StringEnvelope_GoesThroughTheDispatcher()
    {
        WithBridge("setup", bridge =>
        {
            bridge.Register("getAppInfo", _ => Task.FromResult<object?>(new { version = "4.5.6" }));
            const string request = "{\"v\":1,\"id\":\"a1\",\"method\":\"getAppInfo\",\"params\":{}}";

            var reply = Parse(bridge.HandleV1Async(request, SetupOrigin).GetAwaiter().GetResult());
            Assert.Equal(1, reply.GetProperty("v").GetInt32());
            Assert.Equal("a1", reply.GetProperty("id").GetString());
            Assert.True(reply.GetProperty("ok").GetBoolean());
            Assert.Equal("4.5.6", reply.GetProperty("result").GetProperty("version").GetString());

            const string wizardCall = "{\"v\":1,\"id\":\"a2\",\"method\":\"getWizardState\",\"params\":{}}";
            var denied = Parse(bridge.HandleV1Async(wizardCall, SetupOrigin).GetAwaiter().GetResult());
            Assert.Equal("denied", denied.GetProperty("error").GetProperty("code").GetString());

            var foreign = Parse(bridge.HandleV1Async(request, "https://evil.example/").GetAwaiter().GetResult());
            Assert.Equal("denied", foreign.GetProperty("error").GetProperty("code").GetString());

            var hello = Parse(bridge.HandleV1Async(
                "{\"v\":1,\"id\":\"h\",\"method\":\"ssfwHello\",\"params\":{\"pageBuildId\":\"b\",\"pageDigest\":\"" + new string('a', 64) + "\"}}",
                SetupOrigin).GetAwaiter().GetResult());
            Assert.True(hello.GetProperty("ok").GetBoolean());
            Assert.False(hello.GetProperty("result").GetProperty("accepted").GetBoolean());
        });
    }

    [Fact]
    public void V1_Oversized_And_RateLimited_AreDropped()
    {
        WithBridge("setup", bridge =>
        {
            Assert.Equal(256 * 1024, RpcLimits.MaxMessageChars);
            Assert.Null(bridge.HandleV1Async(new string('x', 256 * 1024 + 1), SetupOrigin).GetAwaiter().GetResult());
            Assert.Null(bridge.HandleV1Async(new string('x', RpcLimits.MaxSsfwMessageChars), SetupOrigin).GetAwaiter().GetResult());
            Assert.Equal("bad_request", ErrorCodeOf(bridge.HandleV1Async(new string('x', 256 * 1024), SetupOrigin).GetAwaiter().GetResult()!));

            const string request = "{\"v\":1,\"id\":\"a1\",\"method\":\"ssfwHello\",\"params\":{\"pageBuildId\":\"b\",\"pageDigest\":\"" +
                "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa\"}}";
            var replies = Enumerable.Range(0, 100)
                .Select(_ => bridge.HandleV1Async(request, SetupOrigin).GetAwaiter().GetResult())
                .ToList();

            Assert.NotNull(replies[0]);
            Assert.Contains(replies, r => r is null);
        });
    }

    private static string Call(ViewBridge bridge, string method, string paramsJson, string origin, string id = "c1") =>
        bridge.HandleV1Async(
            $"{{\"v\":1,\"id\":\"{id}\",\"method\":\"{method}\",\"params\":{paramsJson}}}",
            origin).GetAwaiter().GetResult()!;

    private static string ErrorCodeOf(string reply) =>
        Parse(reply).GetProperty("error").GetProperty("code").GetString()!;

    [Fact]
    public void V1_Refusals_AnswerBeforeTheHandler()
    {
        WithBridge("wizard", bridge =>
        {
            var ran = false;
            bridge.Register("setProfile", _ => { ran = true; return Task.FromResult<object?>(new { ok = true }); });

            Assert.Equal("invalid_params", ErrorCodeOf(Call(bridge, "setProfile", "{}", WizardOrigin)));
            Assert.Equal("unknown_method", ErrorCodeOf(Call(bridge, "noSuchMethod", "{}", WizardOrigin)));
            Assert.False(ran);
        });

        WithBridge("setup", bridge =>
        {
            Assert.Equal("internal", ErrorCodeOf(Call(bridge, "getPendingNavigation", "{}", SetupOrigin)));
        });
    }

    [Fact]
    public void V1_MissingHandler_And_ThrowingHandler_AnswerInternal()
    {
        WithBridge("wizard", bridge =>
        {
            bridge.Register("markComplete", _ => throw new InvalidOperationException("boom"));

            Assert.Equal("internal", ErrorCodeOf(Call(bridge, "markComplete", "{}", WizardOrigin)));
            Assert.Equal("internal", ErrorCodeOf(Call(bridge, "markComplete", "{}", WizardOrigin)));
        });
    }

    [Fact]
    public void V1_Malformed_AnswersBadRequest()
    {
        WithBridge("setup", bridge =>
        {
            Assert.Equal("bad_request", ErrorCodeOf(bridge.HandleV1Async("{ not json", SetupOrigin).GetAwaiter().GetResult()!));
        });
    }

    [Fact]
    public void HandleMessage_DropsForeignOrigin_AndNonStringMessages_AndAnswersTheRest()
    {
        WithBridge("setup", bridge =>
        {
            const string request = "{\"v\":1,\"id\":\"m1\",\"method\":\"ssfwHello\",\"params\":{\"pageBuildId\":\"b\",\"pageDigest\":\"" +
                "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa\"}}";

            Assert.Null(bridge.HandleMessageAsync("https://evil.example/", request).GetAwaiter().GetResult());
            Assert.Null(bridge.HandleMessageAsync(null, request).GetAwaiter().GetResult());
            Assert.Null(bridge.HandleMessageAsync(SetupOrigin, null).GetAwaiter().GetResult());

            var reply = Parse(bridge.HandleMessageAsync(SetupOrigin, request).GetAwaiter().GetResult());
            Assert.Equal("m1", reply.GetProperty("id").GetString());
            Assert.True(reply.GetProperty("ok").GetBoolean());
        });
    }

    [Fact]
    public void HandleMessage_ForeignOrigin_WritesAnRpcOriginRejectedEvent_WithTheOriginOnly()
    {
        WithBridge("setup", bridge =>
        {
            const string request = "{\"v\":1,\"id\":\"m1\",\"method\":\"ssfwHello\",\"params\":{}}";
            Assert.Null(bridge.HandleMessageAsync("https://evil.example:8443/path?token=SECRETVALUE789", request).GetAwaiter().GetResult());

            string text = TestEnv.ReadAllTextShared(SigmaShake.Desktop.Core.Logging.LogFilePathForToday());
            var line = Assert.Single(text.Split('\n'), l => l.Contains("SECEVENT ") && l.Contains("\"rpc_origin_rejected\""));
            var fields = JsonDocument.Parse(line.Substring(line.IndexOf("SECEVENT ", StringComparison.Ordinal) + "SECEVENT ".Length))
                .RootElement.GetProperty("fields");
            Assert.Equal("https://evil.example:8443", fields.GetProperty("origin").GetString());
            Assert.Equal("setup", fields.GetProperty("channel").GetString());
            Assert.DoesNotContain("SECRETVALUE789", line);
        });
    }

    [Fact]
    public void EventEnvelope_UsesTheWindowOfTheBridge_AndTheOriginOfTheDocument()
    {
        WithBridge("setup", bridge =>
        {
            var payload = new Ssfw.SetupStatusPayload(Ssfw.SetupStatusPayloadStatus.Ready);

            var sent = Parse(bridge.EventEnvelope(Ssfw.SsfwEvent.SetupStatus, payload, SetupOrigin));
            Assert.Equal("setupStatus", sent.GetProperty("event").GetString());

            Assert.Null(bridge.EventEnvelope(Ssfw.SsfwEvent.SetupStatus, payload, "https://evil.example/"));
            Assert.Null(bridge.EventEnvelope(Ssfw.SsfwEvent.SetupStatus, payload, null));
        });

        WithBridge("wizard", bridge =>
        {
            var payload = new Ssfw.SetupStatusPayload(Ssfw.SetupStatusPayloadStatus.Ready);
            Assert.Null(bridge.EventEnvelope(Ssfw.SsfwEvent.SetupStatus, payload, WizardOrigin));
        });
    }

    [Fact]
    public void SendEvent_WithNoCore_IsANoOp_ForEveryEvent()
    {
        WithBridge("setup", bridge =>
        {
            bridge.SendSetupStatus(new SetupStatus { Status = "ready" });
            bridge.SendEvent(Ssfw.SsfwEvent.SetupStatus, new Ssfw.SetupStatusPayload(Ssfw.SetupStatusPayloadStatus.Ready));
        });
    }
}
