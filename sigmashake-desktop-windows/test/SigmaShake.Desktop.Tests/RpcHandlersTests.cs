#nullable enable

using System;
using System.Collections.Generic;
using System.IO;
using System.Linq;
using System.Text.Json;
using System.Threading.Tasks;

using Microsoft.Win32;

using SigmaShake.Desktop.Core;
using SigmaShake.Desktop.Integration;
using SigmaShake.Desktop.Models;
using SigmaShake.Desktop.Rpc;

using Xunit;

using RegistryHive = SigmaShake.Desktop.Integration.RegistryHive;

namespace SigmaShake.Desktop.Tests;

public sealed class RpcHandlersTests
{

    private sealed class FakeRegistrar : IRpcRegistrar
    {
        public readonly Dictionary<string, Func<JsonElement, Task<object?>>> Handlers =
            new(StringComparer.Ordinal);

        public void Register(string method, Func<JsonElement, Task<object?>> handler) =>
            Handlers[method] = handler;

        public object? Call(string method, JsonElement p)
        {
            Assert.True(Handlers.ContainsKey(method), $"handler '{method}' was not registered");
            return Handlers[method](p).GetAwaiter().GetResult();
        }

        public object? Call(string method) => Call(method, EmptyParams);
    }

    private sealed class FakeSetupHost : ISetupHost
    {
        public SetupStatus? LastStatus { get; set; }
        public string Version { get; set; } = "9.9.9-test";

        public int RetryCalls;
        public int OpenLogCalls;
        public bool RetryShouldThrow;

        public Task RetryStartupAsync()
        {
            RetryCalls++;
            if (RetryShouldThrow)
                return Task.FromException(new InvalidOperationException("boom"));
            return Task.CompletedTask;
        }

        public void OpenStartupLog() => OpenLogCalls++;

        public string? LastOpenedExternalUrl;
        public void OpenExternalUrl(string url) => LastOpenedExternalUrl = url;
    }

    private sealed class FakeWizardHost : IWizardHost
    {
        public int? DashboardPortValue;
        public string DefaultDir = @"C:\fake\projects";
        public (bool ok, string? path, string? reason) PickResult = (true, @"C:\picked", null);

        public int? DashboardPort => DashboardPortValue;

        public string? LastShownPath;
        public int ShowMainWindowCalls;
        public int FlushCalls;
        public int CloseWizardCalls;
        public int DefaultProjectDirCalls;
        public (string startDir, string title)? LastPickArgs;

        public string DefaultProjectDir()
        {
            DefaultProjectDirCalls++;
            return DefaultDir;
        }

        public (bool ok, string? path, string? reason) PickDirectory(string startDir, string title)
        {
            LastPickArgs = (startDir, title);
            return PickResult;
        }

        public void ShowMainWindow(string path)
        {
            ShowMainWindowCalls++;
            LastShownPath = path;
        }

        public void FlushPendingFileOpens() => FlushCalls++;

        public void CloseWizard() => CloseWizardCalls++;
    }

    private static readonly JsonElement EmptyParams = JsonDocument.Parse("{}").RootElement;

    private static JsonElement Params(string json) => JsonDocument.Parse(json).RootElement;

    private static JsonElement Wire(object? result)
    {
        var json = JsonSerializer.Serialize(result, Json.Options);
        return JsonDocument.Parse(json).RootElement;
    }

    private static bool Bool(JsonElement el, string name) => el.GetProperty(name).GetBoolean();

    private static string? Str(JsonElement el, string name) =>
        el.TryGetProperty(name, out var v) && v.ValueKind == JsonValueKind.String ? v.GetString() : null;

    private static void WithSsgHook(
        TempHomeScope home,
        Func<IReadOnlyList<string>, SsgCli.SplitCapture> respond,
        List<IReadOnlyList<string>>? calls,
        Action body)
    {
        using var env = new EnvScope("SSG_BIN");
        var ssgBin = Path.Combine(home.HomeDir, "ssg.exe");
        File.WriteAllText(ssgBin, "stub");
        env.Set("SSG_BIN", ssgBin);

        var saved = SsgCli.CaptureSplitHook;
        SsgCli.CaptureSplitHook = (ssg, args, cwd, label) =>
        {
            calls?.Add(args);
            return Task.FromResult(respond(args));
        };
        try
        {
            body();
        }
        finally
        {
            SsgCli.CaptureSplitHook = saved;
        }
    }

    private static void WithIsolatedHive(Action body)
    {
        var relPath = $@"Software\SigmaShakeDesktopTests\{Guid.NewGuid():N}";
        var baseKey = Registry.CurrentUser.CreateSubKey(relPath, writable: true);
        var saved = RegistryHive.CurrentUser;
        try
        {
            RegistryHive.CurrentUser = () => baseKey;
            body();
        }
        finally
        {
            RegistryHive.CurrentUser = saved;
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

    private static SsgCli.SplitCapture Ok(string stdout) => new(0, stdout, "", null);

    [Fact]
    public void Setup_Register_WiresOnlyTheFiveKeptMethods()
    {
        var reg = new FakeRegistrar();
        new SetupRpcHandler(new FakeSetupHost()).Register(reg);

        Assert.Equal(
            new[]
            {
                "getAppInfo",
                "getPendingNavigation",
                "getStartupStatus",
                "openStartupLog",
                "retryStartup",
            },
            reg.Handlers.Keys.OrderBy(k => k, StringComparer.Ordinal).ToArray());
    }

    [Fact]
    public async Task Setup_RetryStartup_CallsHost_AndReturnsOk()
    {
        var host = new FakeSetupHost();
        var reg = new FakeRegistrar();
        new SetupRpcHandler(host).Register(reg);

        var result = await reg.Handlers["retryStartup"](EmptyParams);

        Assert.Equal(1, host.RetryCalls);
        Assert.True(Bool(Wire(result), "ok"));
    }

    [Fact]
    public async Task Setup_RetryStartup_SwallowsHostFaultStillReturnsOk()
    {
        var host = new FakeSetupHost { RetryShouldThrow = true };
        var reg = new FakeRegistrar();
        new SetupRpcHandler(host).Register(reg);

        var result = await reg.Handlers["retryStartup"](EmptyParams);

        Assert.Equal(1, host.RetryCalls);
        Assert.True(Bool(Wire(result), "ok"));
    }

    [Fact]
    public async Task Setup_OpenStartupLog_CallsHost_AndReturnsOk()
    {
        var host = new FakeSetupHost();
        var reg = new FakeRegistrar();
        new SetupRpcHandler(host).Register(reg);

        var result = await reg.Handlers["openStartupLog"](EmptyParams);

        Assert.Equal(1, host.OpenLogCalls);
        Assert.True(Bool(Wire(result), "ok"));
    }

    [Fact]
    public async Task Setup_GetStartupStatus_ReturnsHostLastStatus()
    {
        var host = new FakeSetupHost
        {
            LastStatus = new SetupStatus { Status = "downloading-ssg", Percent = 42 },
        };
        var reg = new FakeRegistrar();
        new SetupRpcHandler(host).Register(reg);

        var result = await reg.Handlers["getStartupStatus"](EmptyParams);

        var wire = Wire(result);
        Assert.Equal("downloading-ssg", wire.GetProperty("status").GetString());
        Assert.Equal(42, wire.GetProperty("percent").GetInt32());
    }

    [Fact]
    public async Task Setup_GetStartupStatus_NullBeforeFirstEmit()
    {
        var host = new FakeSetupHost { LastStatus = null };
        var reg = new FakeRegistrar();
        new SetupRpcHandler(host).Register(reg);

        var result = await reg.Handlers["getStartupStatus"](EmptyParams);

        Assert.Null(result);
    }

    [Fact]
    public async Task Setup_GetAppInfo_ReturnsHostVersion()
    {
        var host = new FakeSetupHost { Version = "1.2.3-rc" };
        var reg = new FakeRegistrar();
        new SetupRpcHandler(host).Register(reg);

        var result = await reg.Handlers["getAppInfo"](EmptyParams);

        Assert.Equal("1.2.3-rc", Str(Wire(result), "version"));
    }

    [Fact]
    public void Wizard_Register_WiresEveryExpectedMethod()
    {
        var reg = new FakeRegistrar();
        new WizardRpcHandler(new FakeWizardHost()).Register(reg);

        var expected = new[]
        {
            "finishWizard", "finishWizardToPath",
            "getAgentToggles", "getDefaultProjectDir", "getInitPlan", "getWizardState",
            "listAgents", "listHubRulesets", "markComplete", "pickDirectory", "runInstall",
            "setAgent", "setAgentToggles", "setProfile", "setTermsAccepted", "skipAgent",
        };
        foreach (var m in expected)
            Assert.True(reg.Handlers.ContainsKey(m), $"missing handler: {m}");
        foreach (var removed in new[] { "cliAuthBrowser", "cliAuthInstallToken", "skipAuth" })
            Assert.False(reg.Handlers.ContainsKey(removed), $"removed handler is registered: {removed}");
    }

    [Fact]
    public void Wizard_SetProfile_PersistsProfile_AndReturnsOk()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("rpc");
            var reg = new FakeRegistrar();
            new WizardRpcHandler(new FakeWizardHost()).Register(reg);

            var result = reg.Call("setProfile", Params("{\"profile\":\"developer\"}"));

            Assert.True(Bool(Wire(result), "ok"));
            Assert.Equal("developer", WizardState.Load().Profile);
        }
    }

    [Fact]
    public void Wizard_SetProfile_MissingKey_PersistsEmptyString()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("rpc");
            var reg = new FakeRegistrar();
            new WizardRpcHandler(new FakeWizardHost()).Register(reg);

            var result = reg.Call("setProfile");

            Assert.True(Bool(Wire(result), "ok"));
            Assert.Equal("", WizardState.Load().Profile);
        }
    }

    [Fact]
    public void Wizard_SetAgent_KnownId_PersistsAgent()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("rpc");
            var reg = new FakeRegistrar();
            new WizardRpcHandler(new FakeWizardHost()).Register(reg);

            var result = reg.Call("setAgent", Params("{\"agent\":\"claude-code\"}"));

            Assert.True(Bool(Wire(result), "ok"));
            Assert.Equal("claude-code", WizardState.Load().Agent);
        }
    }

    [Fact]
    public void Wizard_SetAgent_UnknownId_ReturnsNotOk_AndDoesNotPersist()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("rpc");
            var reg = new FakeRegistrar();
            new WizardRpcHandler(new FakeWizardHost()).Register(reg);

            var result = reg.Call("setAgent", Params("{\"agent\":\"not-a-real-agent\"}"));

            var wire = Wire(result);
            Assert.False(Bool(wire, "ok"));
            Assert.Contains("Unknown agent", Str(wire, "error"));
            Assert.Null(WizardState.Load().Agent);
        }
    }

    [Fact]
    public void Wizard_SkipAgent_ClearsAgent_AndReturnsOk()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("rpc");
            var reg = new FakeRegistrar();
            new WizardRpcHandler(new FakeWizardHost()).Register(reg);

            WizardState.Save(s => s.Agent = "cursor");
            var result = reg.Call("skipAgent");

            Assert.True(Bool(Wire(result), "ok"));
            Assert.Null(WizardState.Load().Agent);
        }
    }

    [Fact]
    public void Wizard_FinishWizard_SetsComplete_OpensRoot_FlushesAndCloses()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("rpc");
            var host = new FakeWizardHost();
            var reg = new FakeRegistrar();
            new WizardRpcHandler(host).Register(reg);

            var result = reg.Call("finishWizard");

            Assert.True(Bool(Wire(result), "ok"));
            Assert.True(WizardState.Load().SetupCompleted);
            Assert.Equal(1, host.ShowMainWindowCalls);
            Assert.Equal("", host.LastShownPath);
            Assert.Equal(1, host.FlushCalls);
            Assert.Equal(1, host.CloseWizardCalls);
        }
    }

    [Fact]
    public void Wizard_FinishWizardToPath_AbsolutePath_PassesThrough()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("rpc");
            var host = new FakeWizardHost();
            var reg = new FakeRegistrar();
            new WizardRpcHandler(host).Register(reg);

            var result = reg.Call("finishWizardToPath", Params("{\"path\":\"/dashboard/rules\"}"));

            Assert.True(Bool(Wire(result), "ok"));
            Assert.True(WizardState.Load().SetupCompleted);
            Assert.Equal("/dashboard/rules", host.LastShownPath);
            Assert.Equal(1, host.CloseWizardCalls);
        }
    }

    [Fact]
    public void Wizard_FinishWizardToPath_NonAbsolutePath_CollapsesToRoot()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("rpc");
            var host = new FakeWizardHost();
            var reg = new FakeRegistrar();
            new WizardRpcHandler(host).Register(reg);

            var result = reg.Call("finishWizardToPath", Params("{\"path\":\"relative/evil\"}"));

            Assert.True(Bool(Wire(result), "ok"));
            Assert.Equal("/", host.LastShownPath);
        }
    }

    [Fact]
    public void Wizard_FinishWizardToPath_MissingPath_DefaultsToRoot()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("rpc");
            var host = new FakeWizardHost();
            var reg = new FakeRegistrar();
            new WizardRpcHandler(host).Register(reg);

            var result = reg.Call("finishWizardToPath");

            Assert.True(Bool(Wire(result), "ok"));
            Assert.Equal("/", host.LastShownPath);
        }
    }

    [Fact]
    public void Wizard_MarkComplete_SetsSetupCompleted_WithoutTouchingHost()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("rpc");
            var host = new FakeWizardHost();
            var reg = new FakeRegistrar();
            new WizardRpcHandler(host).Register(reg);

            var result = reg.Call("markComplete");

            Assert.True(Bool(Wire(result), "ok"));
            Assert.True(WizardState.Load().SetupCompleted);
            Assert.Equal(0, host.ShowMainWindowCalls);
            Assert.Equal(0, host.CloseWizardCalls);
        }
    }

    [Fact]
    public void Wizard_GetWizardState_ReflectsPriorSaves()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("rpc");
            var reg = new FakeRegistrar();
            new WizardRpcHandler(new FakeWizardHost()).Register(reg);

            WizardState.Save(s =>
            {
                s.Profile = "operator";
                s.Agent = "codex";
                s.AuthCompleted = true;
                s.SetupCompleted = true;
            });

            var result = reg.Call("getWizardState");

            var dto = Assert.IsType<WizardStateDto>(result);
            Assert.Equal("operator", dto.Profile);
            Assert.Equal("codex", dto.Agent);
            Assert.True(dto.AuthCompleted);
            Assert.True(dto.SetupCompleted);
        }
    }

    [Fact]
    public void Wizard_GetWizardState_EmptyHome_ReturnsIncompleteState()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("rpc");
            var reg = new FakeRegistrar();
            new WizardRpcHandler(new FakeWizardHost()).Register(reg);

            var result = reg.Call("getWizardState");

            var dto = Assert.IsType<WizardStateDto>(result);
            Assert.Null(dto.Profile);
            Assert.Null(dto.Agent);
            Assert.Null(dto.AuthCompleted);
            Assert.False(dto.SetupCompleted);
        }
    }

    [Fact]
    public void Wizard_GetDefaultProjectDir_ReturnsHostDir_HomeAndCwd()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("rpc");
            var host = new FakeWizardHost { DefaultDir = @"C:\my\projects" };
            var reg = new FakeRegistrar();
            new WizardRpcHandler(host).Register(reg);

            var result = reg.Call("getDefaultProjectDir");

            var wire = Wire(result);
            Assert.Equal(@"C:\my\projects", Str(wire, "dir"));
            Assert.False(string.IsNullOrEmpty(Str(wire, "home")));
            Assert.False(string.IsNullOrEmpty(Str(wire, "cwd")));
        }
    }

    [Fact]
    public void Wizard_PickDirectory_RelaysHostResult_AndForwardsArgs()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("rpc");
            var host = new FakeWizardHost { PickResult = (true, @"C:\chosen\dir", null) };
            var reg = new FakeRegistrar();
            new WizardRpcHandler(host).Register(reg);

            var result = reg.Call("pickDirectory", Params("{\"startDir\":\"C:\\\\start\",\"title\":\"Pick\"}"));

            var wire = Wire(result);
            Assert.True(Bool(wire, "ok"));
            Assert.Equal(@"C:\chosen\dir", Str(wire, "path"));
            Assert.False(wire.TryGetProperty("reason", out _));
            Assert.Equal((@"C:\start", "Pick"), host.LastPickArgs);
        }
    }

    [Fact]
    public void Wizard_PickDirectory_Cancelled_OmitsPath_KeepsReason()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("rpc");
            var host = new FakeWizardHost { PickResult = (false, null, "cancelled") };
            var reg = new FakeRegistrar();
            new WizardRpcHandler(host).Register(reg);

            var result = reg.Call("pickDirectory");

            var wire = Wire(result);
            Assert.False(Bool(wire, "ok"));
            Assert.False(wire.TryGetProperty("path", out _));
            Assert.Equal("cancelled", Str(wire, "reason"));
            Assert.NotNull(host.LastPickArgs);
            Assert.Equal(host.DefaultDir, host.LastPickArgs!.Value.startDir);
            Assert.Equal("Choose where to set up SigmaShake", host.LastPickArgs!.Value.title);
        }
    }

    [Fact]
    public void Wizard_SetAgentToggles_WithNoChange_IsOkAndWritesAnEmptyEntry()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("rpc");
            var reg = new FakeRegistrar();
            new WizardRpcHandler(new FakeWizardHost()).Register(reg);

            var result = reg.Call("setAgentToggles", Params("{\"agentId\":\"cursor\"}"));

            Assert.True(Bool(Wire(result), "ok"));
        }
    }

    [Fact]
    public void Wizard_SetAgentToggles_PersistsTheChange_AndGetReadsItBack()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("rpc");
            var reg = new FakeRegistrar();
            new WizardRpcHandler(new FakeWizardHost()).Register(reg);

            var set = reg.Call("setAgentToggles", Params(
                "{\"agentId\":\"cursor\",\"changes\":{\"mcp\":{\"ssg-governance\":{\"enabled\":false,\"toolGroups\":[\"core\",\"fleet\"]}}}}"));
            Assert.True(Bool(Wire(set), "ok"));

            var resolved = Wire(reg.Call("getAgentToggles", Params("{\"agentId\":\"cursor\"}"))).GetProperty("resolved");
            var mcp = resolved.GetProperty("mcp").GetProperty("ssg-governance");
            Assert.False(mcp.GetProperty("enabled").GetBoolean());
            Assert.Equal(
                new[] { "core", "fleet" },
                mcp.GetProperty("toolGroups").EnumerateArray().Select(e => e.GetString()).ToArray());
        }
    }

    [Fact]
    public void Wizard_SetAgentToggles_RefusesAnUnknownHook_AndLeavesTheFile()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("rpc");
            var reg = new FakeRegistrar();
            new WizardRpcHandler(new FakeWizardHost()).Register(reg);

            var set = Wire(reg.Call("setAgentToggles", Params(
                "{\"agentId\":\"claude-code\",\"changes\":{\"hooks\":{\"claude-code-hook\":false}}}")));

            Assert.False(Bool(set, "ok"));
            Assert.Contains("unknown hook id", Str(set, "error"));
            Assert.False(File.Exists(home.Path("agent-toggles.json")));
        }
    }

    [Fact]
    public void Wizard_GetAgentToggles_HookCapableAgent_ResolvesEveryHookOn()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("rpc");
            var reg = new FakeRegistrar();
            new WizardRpcHandler(new FakeWizardHost()).Register(reg);

            var result = reg.Call("getAgentToggles", Params("{\"agentId\":\"claude-code\"}"));

            var wire = Wire(result);
            Assert.True(Bool(wire, "ok"));
            Assert.False(Bool(wire, "fallbackUsed"));
            var resolvedHooks = wire.GetProperty("resolved").GetProperty("hooks");
            Assert.Equal(8, resolvedHooks.EnumerateObject().Count());
            Assert.All(resolvedHooks.EnumerateObject(), h => Assert.True(h.Value.GetBoolean()));
            Assert.True(resolvedHooks.GetProperty("PreToolUse").GetBoolean());
            Assert.Equal(0, wire.GetProperty("resolved").GetProperty("mcp").EnumerateObject().Count());
        }
    }

    [Fact]
    public void Wizard_GetAgentToggles_McpCapableAgent_ResolvesMcpServerWithCoreGroup()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("rpc");
            var reg = new FakeRegistrar();
            new WizardRpcHandler(new FakeWizardHost()).Register(reg);

            var result = reg.Call("getAgentToggles", Params("{\"agentId\":\"cursor\"}"));

            var wire = Wire(result);
            var resolved = wire.GetProperty("resolved");
            Assert.Equal(0, resolved.GetProperty("hooks").EnumerateObject().Count());
            var mcp = resolved.GetProperty("mcp").GetProperty("ssg-governance");
            Assert.True(mcp.GetProperty("enabled").GetBoolean());
            var groups = mcp.GetProperty("toolGroups").EnumerateArray().Select(e => e.GetString()).ToArray();
            Assert.Equal(new[] { "core" }, groups);
            Assert.Equal(8, wire.GetProperty("catalog").GetProperty("hooks").GetArrayLength());
            Assert.Equal(1, wire.GetProperty("catalog").GetProperty("mcp").GetArrayLength());
        }
    }

    [Fact]
    public void Wizard_GetAgentToggles_UnknownAgent_ResolvesNothing()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("rpc");
            var reg = new FakeRegistrar();
            new WizardRpcHandler(new FakeWizardHost()).Register(reg);

            var result = reg.Call("getAgentToggles", Params("{\"agentId\":\"nonexistent\"}"));

            var wire = Wire(result);
            Assert.False(Bool(wire, "ok"));
            Assert.Contains("unknown agent id", Str(wire, "error"));
            Assert.False(wire.TryGetProperty("resolved", out _));
        }
    }

    [Fact]
    public void Wizard_ListAgents_HookDetection_MapsDetectedHealthyFlags()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("rpc");
            var reg = new FakeRegistrar();
            new WizardRpcHandler(new FakeWizardHost()).Register(reg);

            var listOutput = "claude-code [detected ✓]\ncursor [detected, unhealthy]\ncodex\n";
            WithSsgHook(home, _ => Ok(listOutput), null, () =>
            {
                var result = reg.Call("listAgents");
                var wire = Wire(result);
                Assert.True(Bool(wire, "ok"));

                var byId = wire.GetProperty("agents").EnumerateArray()
                    .ToDictionary(a => a.GetProperty("id").GetString()!, a => a);

                Assert.Equal(AgentMeta.All.Count, byId.Count);

                Assert.True(byId["claude-code"].GetProperty("detected").GetBoolean());
                Assert.True(byId["claude-code"].GetProperty("healthy").GetBoolean());

                Assert.True(byId["cursor"].GetProperty("detected").GetBoolean());
                Assert.False(byId["cursor"].GetProperty("healthy").GetBoolean());

                Assert.False(byId["codex"].GetProperty("detected").GetBoolean());
                Assert.False(byId["codex"].GetProperty("healthy").GetBoolean());

                Assert.True(byId["claude-code"].GetProperty("recommended").GetBoolean());
            });
        }
    }

    [Fact]
    public void Wizard_ListAgents_HookThrows_FallsBackToStaticCatalog()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("rpc");
            var reg = new FakeRegistrar();
            new WizardRpcHandler(new FakeWizardHost()).Register(reg);

            using var env = new EnvScope("SSG_BIN");
            var ssgBin = Path.Combine(home.HomeDir, "ssg.exe");
            File.WriteAllText(ssgBin, "stub");
            env.Set("SSG_BIN", ssgBin);

            var saved = SsgCli.CaptureSplitHook;
            SsgCli.CaptureSplitHook = (ssg, args, cwd, label) =>
                throw new InvalidOperationException("detection blew up");
            try
            {
                var result = reg.Call("listAgents");
                var wire = Wire(result);
                Assert.True(Bool(wire, "ok"));
                var agents = wire.GetProperty("agents").EnumerateArray().ToList();
                Assert.Equal(AgentMeta.All.Count, agents.Count);
                Assert.All(agents, a =>
                {
                    Assert.False(a.GetProperty("detected").GetBoolean());
                    Assert.False(a.GetProperty("healthy").GetBoolean());
                });
            }
            finally
            {
                SsgCli.CaptureSplitHook = saved;
            }
        }
    }

    [Fact]
    public void Wizard_ListHubRulesets_Success_MapsRegistryItems()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("rpc");
            var reg = new FakeRegistrar();
            new WizardRpcHandler(new FakeWizardHost()).Register(reg);

            var searchJson =
                "[{\"id\":\"react-safety\",\"title\":\"React Safety\",\"author\":\"sigma\"," +
                "\"technologies\":[\"react\",\"ts\"],\"rule_count\":12,\"download_count\":340}]";
            var calls = new List<IReadOnlyList<string>>();
            WithSsgHook(home, _ => Ok(searchJson), calls, () =>
            {
                var result = reg.Call("listHubRulesets", Params("{\"query\":\"react\"}"));
                var wire = Wire(result);
                Assert.True(Bool(wire, "ok"));
                var rs = wire.GetProperty("rulesets").EnumerateArray().Single();
                Assert.Equal("react-safety", rs.GetProperty("id").GetString());
                Assert.Equal("React Safety", rs.GetProperty("title").GetString());
                Assert.Equal(12, rs.GetProperty("ruleCount").GetInt32());
                Assert.Equal(340, rs.GetProperty("downloadCount").GetInt32());
            });

            Assert.Equal(new[] { "hub", "search", "react", "--json" }, calls[0].ToArray());
        }
    }

    [Fact]
    public void Wizard_ListHubRulesets_Failure_ReturnsError()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("rpc");
            var reg = new FakeRegistrar();
            new WizardRpcHandler(new FakeWizardHost()).Register(reg);

            WithSsgHook(home, _ => new SsgCli.SplitCapture(2, "", "hub offline", null), null, () =>
            {
                var result = reg.Call("listHubRulesets", Params("{}"));
                var wire = Wire(result);
                Assert.False(Bool(wire, "ok"));
                Assert.Equal("hub offline", Str(wire, "error"));
            });
        }
    }

    [Fact]
    public void Wizard_GetInitPlan_Success_ReturnsParsedPlan_AndEquivalentCommand()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("rpc");
            var host = new FakeWizardHost { DefaultDir = home.HomeDir };
            var reg = new FakeRegistrar();
            new WizardRpcHandler(host).Register(reg);

            var planJson =
                "{\"cwd\":\"C:\\\\proj\",\"files\":[],\"adapters\":[]," +
                "\"smartDetection\":{\"enabled\":true,\"rulesets\":[\"react\"],\"summary\":\"x\"}," +
                "\"autostart\":{\"enabled\":true,\"platform\":\"win32\",\"revert\":\"r\"}," +
                "\"docs\":[],\"rollbackCommand\":\"ssg uninstall\"}";
            var calls = new List<IReadOnlyList<string>>();
            WithSsgHook(home, _ => Ok(planJson), calls, () =>
            {
                var result = reg.Call("getInitPlan",
                    Params("{\"projectDir\":\"C:\\\\proj\",\"client\":\"claude-code\"}"));
                var wire = Wire(result);
                Assert.True(Bool(wire, "ok"));
                var plan = wire.GetProperty("plan");
                Assert.Equal("C:\\proj", plan.GetProperty("cwd").GetString());
                Assert.True(plan.GetProperty("smartDetection").GetProperty("enabled").GetBoolean());
                Assert.Equal("ssg uninstall", plan.GetProperty("rollbackCommand").GetString());
                Assert.Contains("init", Str(wire, "equivalentCommand"));
            });

            var args = calls[0].ToArray();
            Assert.Contains("--no-smart", args);
            Assert.Contains("--client=claude-code", args);
            Assert.DoesNotContain("--no-rules", args);
        }
    }

    [Fact]
    public void Wizard_GetInitPlan_NonZeroExit_ReturnsError_WithEquivalentCommand()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("rpc");
            var host = new FakeWizardHost { DefaultDir = home.HomeDir };
            var reg = new FakeRegistrar();
            new WizardRpcHandler(host).Register(reg);

            WithSsgHook(home, _ => new SsgCli.SplitCapture(1, "", "init exploded", null), null, () =>
            {
                var result = reg.Call("getInitPlan", Params("{}"));
                var wire = Wire(result);
                Assert.False(Bool(wire, "ok"));
                Assert.Equal("init exploded", Str(wire, "error"));
                Assert.Contains("init", Str(wire, "equivalentCommand"));
            });

            Assert.True(host.DefaultProjectDirCalls >= 1);
        }
    }

    [Fact]
    public void Wizard_GetInitPlan_FlagOverrides_NoSmartFalse_NoRulesTrue_SelfProtectionFalse()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("rpc");
            var host = new FakeWizardHost { DefaultDir = home.HomeDir };
            var reg = new FakeRegistrar();
            new WizardRpcHandler(host).Register(reg);

            var planJson =
                "{\"cwd\":\"x\",\"files\":[],\"adapters\":[]," +
                "\"smartDetection\":{\"enabled\":false,\"rulesets\":[],\"summary\":\"\"}," +
                "\"autostart\":{\"enabled\":false,\"platform\":\"win32\",\"revert\":\"\"}," +
                "\"docs\":[],\"rollbackCommand\":\"\"}";
            var calls = new List<IReadOnlyList<string>>();
            WithSsgHook(home, _ => Ok(planJson), calls, () =>
            {
                var result = reg.Call("getInitPlan",
                    Params("{\"noSmart\":false,\"noRules\":true,\"selfProtection\":false}"));
                Assert.True(Bool(Wire(result), "ok"));
            });

            var args = calls[0].ToArray();
            Assert.DoesNotContain("--no-smart", args);
            Assert.Contains("--no-rules", args);
            Assert.Contains("--no-self-protection", args);
        }
    }

    [Theory]
    [InlineData("{\"noDevkit\":true}", true)]
    [InlineData("{\"noDevkit\":false}", false)]
    [InlineData("{}", false)]
    public void Wizard_GetInitPlan_NoDevkit_PassesFlagOnlyWhenTrue(string paramsJson, bool expectFlag)
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("rpc");
            var host = new FakeWizardHost { DefaultDir = home.HomeDir };
            var reg = new FakeRegistrar();
            new WizardRpcHandler(host).Register(reg);

            var planJson =
                "{\"cwd\":\"x\",\"files\":[],\"adapters\":[]," +
                "\"smartDetection\":{\"enabled\":false,\"rulesets\":[],\"summary\":\"\"}," +
                "\"autostart\":{\"enabled\":false,\"platform\":\"win32\",\"revert\":\"\"}," +
                "\"docs\":[],\"rollbackCommand\":\"\"}";
            var calls = new List<IReadOnlyList<string>>();
            WithSsgHook(home, _ => Ok(planJson), calls, () =>
            {
                var wire = Wire(reg.Call("getInitPlan", Params(paramsJson)));
                Assert.True(Bool(wire, "ok"));
                Assert.Equal(expectFlag, Str(wire, "equivalentCommand").Contains("--no-devkit"));
            });

            Assert.Equal(expectFlag, calls[0].Contains("--no-devkit"));
        }
    }

    [Theory]
    [InlineData(",\"noDevkit\":true", true)]
    [InlineData(",\"noDevkit\":false", false)]
    [InlineData("", false)]
    public void Wizard_RunInstall_NoDevkit_PassesFlagOnlyWhenTrue(string extra, bool expectFlag)
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("rpc");
            var host = new FakeWizardHost { DashboardPortValue = null, DefaultDir = home.HomeDir };
            var reg = new FakeRegistrar();
            new WizardRpcHandler(host).Register(reg);

            WithIsolatedHive(() =>
            {
                var calls = new List<IReadOnlyList<string>>();
                WithSsgHook(home, _ => Ok("init ok\nok\n"), calls, () =>
                {
                    var wire = Wire(reg.Call("runInstall", Params(
                        "{\"projectDir\":" + JsonSerializer.Serialize(home.HomeDir) +
                        ",\"startAtLogin\":false,\"acceptTerms\":true" + extra + "}")));
                    Assert.True(Bool(wire, "ok"));
                    Assert.Equal(expectFlag, Str(wire, "equivalentCommand").Contains("--no-devkit"));
                });

                Assert.Equal("init", calls[0][0]);
                Assert.Equal(expectFlag, calls[0].Contains("--no-devkit"));
            });
        }
    }

    [Fact]
    public void Wizard_RunInstall_Success_PullsHub_TogglesAutostart_ReturnsLog()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("rpc");
            var host = new FakeWizardHost { DashboardPortValue = null, DefaultDir = home.HomeDir };
            var reg = new FakeRegistrar();
            new WizardRpcHandler(host).Register(reg);

            WithIsolatedHive(() =>
            {
                var calls = new List<IReadOnlyList<string>>();
                WithSsgHook(home, args =>
                {
                    if (args.Count > 0 && args[0] == "init")
                        return Ok("init: created .sigmashake/rules\nok\n");
                    return Ok("pulled\n");
                }, calls, () =>
                {
                    var result = reg.Call("runInstall", Params(
                        "{\"projectDir\":" + JsonSerializer.Serialize(home.HomeDir) +
                        ",\"client\":\"claude-code\",\"hubRulesets\":[\"react-safety\"]" +
                        ",\"startAtLogin\":true,\"acceptTerms\":true}"));

                    var wire = Wire(result);
                    Assert.True(Bool(wire, "ok"));
                    var log = Str(wire, "log");
                    Assert.Contains("hub pull react-safety", log);
                    Assert.Contains("autostart enable", log);
                    var hubInstalled = wire.GetProperty("hubInstalled").EnumerateArray()
                        .Select(e => e.GetString()).ToArray();
                    Assert.Equal(new[] { "react-safety" }, hubInstalled);
                });

                Assert.Equal("init", calls[0][0]);
                Assert.Equal(new[] { "hub", "pull", "react-safety" }, calls[1].Take(3).ToArray());
            });

            Assert.True(Autostart.Status().Preference);
        }
    }

    [Fact]
    public void Wizard_RunInstall_OmittedStartAtLogin_FailsClosed_NoConsentRecorded()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("rpc");
            var host = new FakeWizardHost { DashboardPortValue = null, DefaultDir = home.HomeDir };
            var reg = new FakeRegistrar();
            new WizardRpcHandler(host).Register(reg);

            WithIsolatedHive(() =>
            {
                WithSsgHook(home, args => Ok("init ok\nok\n"), null, () =>
                {
                    var result = reg.Call("runInstall", Params(
                        "{\"projectDir\":" + JsonSerializer.Serialize(home.HomeDir) + ",\"acceptTerms\":true}"));

                    var wire = Wire(result);
                    Assert.True(Bool(wire, "ok"));
                    var log = Str(wire, "log");
                    Assert.Contains("autostart disable", log);
                });
            });

            Assert.False(Autostart.Status().Preference);
        }
    }

    [Fact]
    public void Wizard_RunInstall_InitFailure_ReturnsError_AndLog()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("rpc");
            var host = new FakeWizardHost { DefaultDir = home.HomeDir };
            var reg = new FakeRegistrar();
            new WizardRpcHandler(host).Register(reg);

            WithIsolatedHive(() =>
            {
                WithSsgHook(home, _ => new SsgCli.SplitCapture(1, "init refused", "stderr detail", null), null, () =>
                {
                    var result = reg.Call("runInstall", Params(
                        "{\"projectDir\":" + JsonSerializer.Serialize(home.HomeDir) + ",\"acceptTerms\":true}"));
                    var wire = Wire(result);
                    Assert.False(Bool(wire, "ok"));
                    Assert.Contains("init refused", Str(wire, "error"));
                });
            });
        }
    }

    [Fact]
    public void Wizard_RunInstall_NonexistentProjectDir_ReturnsDirectoryError()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("rpc");
            var host = new FakeWizardHost { DefaultDir = home.HomeDir };
            var reg = new FakeRegistrar();
            new WizardRpcHandler(host).Register(reg);

            var missing = Path.Combine(home.HomeDir, "no-such-dir");
            WithSsgHook(home, _ => Ok("unused"), null, () =>
            {
                var result = reg.Call("runInstall", Params(
                    "{\"projectDir\":" + JsonSerializer.Serialize(missing) + ",\"acceptTerms\":true}"));
                var wire = Wire(result);
                Assert.False(Bool(wire, "ok"));
                Assert.Contains("Directory does not exist", Str(wire, "error"));
            });
        }
    }

    [Fact]
    public void Wizard_RunInstall_InvalidHubId_GoesToHubFailed_NotPulled()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("rpc");
            var host = new FakeWizardHost { DefaultDir = home.HomeDir };
            var reg = new FakeRegistrar();
            new WizardRpcHandler(host).Register(reg);

            WithIsolatedHive(() =>
            {
                var calls = new List<IReadOnlyList<string>>();
                WithSsgHook(home, args => Ok("init ok\nok\n"), calls, () =>
                {
                    var result = reg.Call("runInstall", Params(
                        "{\"projectDir\":" + JsonSerializer.Serialize(home.HomeDir) +
                        ",\"hubRulesets\":[\"../evil id\"],\"startAtLogin\":false,\"acceptTerms\":true}"));

                    var wire = Wire(result);
                    Assert.True(Bool(wire, "ok"));
                    var hubFailed = wire.GetProperty("hubFailed").EnumerateArray()
                        .Select(e => e.GetString()).ToArray();
                    Assert.Equal(new[] { "../evil id" }, hubFailed);
                    Assert.False(wire.TryGetProperty("hubInstalled", out var hi) && hi.GetArrayLength() > 0);
                });

                Assert.Single(calls);
                Assert.Equal("init", calls[0][0]);
            });

            Assert.False(Autostart.Status().Preference);
        }
    }

    [Fact]
    public void Wizard_RunInstall_SpawnError_ReturnsSpawnError()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("rpc");
            var host = new FakeWizardHost { DefaultDir = home.HomeDir };
            var reg = new FakeRegistrar();
            new WizardRpcHandler(host).Register(reg);

            WithIsolatedHive(() =>
            {
                WithSsgHook(home, _ => new SsgCli.SplitCapture(null, "", "", "executable does not exist"), null, () =>
                {
                    var result = reg.Call("runInstall", Params(
                        "{\"projectDir\":" + JsonSerializer.Serialize(home.HomeDir) + ",\"acceptTerms\":true}"));
                    var wire = Wire(result);
                    Assert.False(Bool(wire, "ok"));
                    Assert.Equal("executable does not exist", Str(wire, "error"));
                });
            });
        }
    }

    [Fact]
    public void Wizard_RunInstall_AcceptTermsTrue_PassesAcceptTermsFlagToSsgInit()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("rpc");
            var host = new FakeWizardHost { DefaultDir = home.HomeDir };
            var reg = new FakeRegistrar();
            new WizardRpcHandler(host).Register(reg);

            WithIsolatedHive(() =>
            {
                IReadOnlyList<string>? initArgs = null;
                WithSsgHook(home, args =>
                {
                    if (args.Count > 0 && args[0] == "init")
                        initArgs = args;
                    return new SsgCli.SplitCapture(0, "ok", "", null);
                }, null, () =>
                {
                    var result = reg.Call("runInstall", Params(
                        "{\"projectDir\":" + JsonSerializer.Serialize(home.HomeDir) +
                        ",\"acceptTerms\":true}"));
                    var wire = Wire(result);
                    Assert.True(Bool(wire, "ok"));
                });

                Assert.NotNull(initArgs);
                Assert.Contains("--accept-terms", initArgs!);
            });
        }
    }

    [Fact]
    public void Wizard_RunInstall_AcceptTermsAbsent_WithNoConsent_RefusesBeforeSsgRuns()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("rpc");
            var host = new FakeWizardHost { DefaultDir = home.HomeDir };
            var reg = new FakeRegistrar();
            new WizardRpcHandler(host, terms: new TermsSession()).Register(reg);

            WithIsolatedHive(() =>
            {
                IReadOnlyList<string>? initArgs = null;
                WithSsgHook(home, args =>
                {
                    if (args.Count > 0 && args[0] == "init")
                        initArgs = args;
                    return new SsgCli.SplitCapture(0, "ok", "", null);
                }, null, () =>
                {
                    var result = reg.Call("runInstall", Params(
                        "{\"projectDir\":" + JsonSerializer.Serialize(home.HomeDir) + "}"));
                    var wire = Wire(result);
                    Assert.False(Bool(wire, "ok"));
                    Assert.Equal(TermsSession.ErrNotAccepted, Str(wire, "error"));
                });

                Assert.Null(initArgs);
            });
        }
    }

    [Fact]
    public void Wizard_SsgHandlers_WhenSsgBinaryUnresolvable_ReturnNotFound()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("rpc");
            using var env = new EnvScope("SSG_BIN", "PATH");
            env.Set("SSG_BIN", null);
            env.Set("PATH", home.HomeDir);
            var host = new FakeWizardHost { DefaultDir = home.HomeDir };
            var reg = new FakeRegistrar();
            new WizardRpcHandler(host).Register(reg);

            var listHub = Wire(reg.Call("listHubRulesets", Params("{}")));
            Assert.False(Bool(listHub, "ok"));
            Assert.Equal("ssg binary not found", Str(listHub, "error"));

            var initPlan = Wire(reg.Call("getInitPlan", Params("{}")));
            Assert.False(Bool(initPlan, "ok"));
            Assert.Equal("ssg binary not found", Str(initPlan, "error"));
        }
    }
}
