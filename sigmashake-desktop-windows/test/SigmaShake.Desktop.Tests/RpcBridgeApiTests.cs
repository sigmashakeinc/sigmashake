using System;
using System.Collections.Generic;
using System.Linq;
using System.Text.Json;
using System.Threading.Tasks;
using SigmaShake.Desktop.Rpc;
using Ssfw;
using Xunit;

namespace SigmaShake.Desktop.Tests;

public sealed class RpcBridgeApiTests
{

    private sealed class RecordingRegistrar : IRpcRegistrar
    {
        public readonly List<string> Methods = new();
        public readonly Dictionary<string, Func<JsonElement, Task<object?>>> Handlers =
            new(StringComparer.Ordinal);

        public void Register(string method, Func<JsonElement, Task<object?>> handler)
        {
            Methods.Add(method);
            Handlers[method] = handler;
        }
    }

    private sealed class StubSetupHost : ISetupHost
    {
        public SetupStatus? LastStatus { get; set; }
        public string Version { get; set; } = "0.1.120-api";
        public Task RetryStartupAsync() => Task.CompletedTask;
        public void OpenStartupLog() { }
        public void OpenExternalUrl(string url) { }
    }

    private sealed class StubWizardHost : IWizardHost
    {
        public int? DashboardPort => null;
        public string DefaultProjectDir() => @"C:\fake\projects";
        public (bool ok, string? path, string? reason) PickDirectory(string startDir, string title)
            => (false, null, "stub");
        public void ShowMainWindow(string path) { }
        public void FlushPendingFileOpens() { }
        public void CloseWizard() { }
    }

    private static readonly JsonElement Empty = JsonDocument.Parse("{}").RootElement;

    private static JsonElement Parse(string json) => JsonDocument.Parse(json).RootElement.Clone();

    private static string Dispatch(SetupRpcHandler handler, string method)
    {
        var reg = new RecordingRegistrar();
        handler.Register(reg);
        var gateway = new SsfwGateway(new SsfwHost(name => reg.Handlers.TryGetValue(name, out var h) ? h : null), SsfwLane.Direct, "test");
        return gateway
            .DispatchAsync($"{{\"v\":1,\"id\":\"r1\",\"method\":\"{method}\",\"params\":{{}}}}", "setup", "https://app.sigmashake.local/views/setup/index.html")
            .GetAwaiter().GetResult();
    }

    [Fact]
    public void SetupApi_RegistersExactlyTheFiveKeptMethods()
    {
        var reg = new RecordingRegistrar();
        new SetupRpcHandler(new StubSetupHost()).Register(reg);

        Assert.Equal(
            new[]
            {
                "getAppInfo",
                "getPendingNavigation",
                "getStartupStatus",
                "openStartupLog",
                "retryStartup",
            },
            reg.Methods.OrderBy(m => m, StringComparer.Ordinal).ToArray());
        Assert.Equal(reg.Methods.Count, reg.Methods.Distinct().Count());
    }

    [Fact]
    public void WizardApi_RegistersTheFullMethodSet_NoDuplicates()
    {
        var reg = new RecordingRegistrar();
        new WizardRpcHandler(new StubWizardHost()).Register(reg);

        var expected = new[]
        {
            "finishWizard", "finishWizardToPath",
            "getAgentToggles", "getDefaultProjectDir", "getInitPlan", "getWizardState",
            "listAgents", "listHubRulesets", "markComplete", "pickDirectory", "runInstall",
            "setAgent", "setAgentToggles", "setProfile", "setTermsAccepted", "skipAgent",
        };
        Assert.Equal(expected.OrderBy(m => m, StringComparer.Ordinal).ToArray(),
            reg.Methods.OrderBy(m => m, StringComparer.Ordinal).ToArray());
        Assert.Equal(reg.Methods.Count, reg.Methods.Distinct().Count());
    }

    [Fact]
    public void SuccessEnvelope_HasVersionOk_AndEchoesId()
    {
        var env = Parse(Dispatch(new SetupRpcHandler(new StubSetupHost { Version = "1.2.3-rc" }), "getAppInfo"));

        Assert.Equal(1, env.GetProperty("v").GetInt32());
        Assert.Equal("r1", env.GetProperty("id").GetString());
        Assert.True(env.GetProperty("ok").GetBoolean());
        Assert.Equal("1.2.3-rc", env.GetProperty("result").GetProperty("version").GetString());
        Assert.False(env.TryGetProperty("error", out _));
        Assert.False(env.TryGetProperty("type", out _));
    }

    [Fact]
    public void ErrorEnvelope_HasOkFalse_AndCode_NoResult()
    {
        var env = Parse(Dispatch(new SetupRpcHandler(new StubSetupHost()), "bogus"));

        Assert.Equal("r1", env.GetProperty("id").GetString());
        Assert.False(env.GetProperty("ok").GetBoolean());
        Assert.Equal("unknown_method", env.GetProperty("error").GetProperty("code").GetString());
        Assert.False(env.TryGetProperty("result", out _));
    }

    [Fact]
    public void EventEnvelope_HasVersionEventPayload_CamelCase()
    {
        var json = new SsfwEvents(SsfwLane.Direct).SetupStatus(
            new SetupStatus { Status = "downloading-ssg", Percent = 42 },
            "setup",
            "https://app.sigmashake.local");
        var env = Parse(json!);

        Assert.Equal(1, env.GetProperty("v").GetInt32());
        Assert.Equal("setupStatus", env.GetProperty("event").GetString());
        var payload = env.GetProperty("payload");
        Assert.Equal("downloading-ssg", payload.GetProperty("status").GetString());
        Assert.Equal(42, payload.GetProperty("percent").GetInt32());
        Assert.False(env.TryGetProperty("id", out _));
        Assert.False(env.TryGetProperty("ok", out _));
    }

    [Fact]
    public async Task ResultPayload_OmitsNullFields_PerJsonOptions()
    {
        var reg = new RecordingRegistrar();
        new WizardRpcHandler(new SuccessfulPickHost()).Register(reg);

        var result = await reg.Handlers["pickDirectory"](Empty);
        var payload = Parse(JsonSerializer.Serialize(result, Json.Options));

        Assert.True(payload.GetProperty("ok").GetBoolean());
        Assert.Equal(@"C:\picked", payload.GetProperty("path").GetString());
        Assert.False(payload.TryGetProperty("reason", out _));
    }

    private sealed class SuccessfulPickHost : IWizardHost
    {
        public int? DashboardPort => null;
        public string DefaultProjectDir() => @"C:\fake";
        public (bool ok, string? path, string? reason) PickDirectory(string startDir, string title)
            => (true, @"C:\picked", null);
        public void ShowMainWindow(string path) { }
        public void FlushPendingFileOpens() { }
        public void CloseWizard() { }
    }
}
