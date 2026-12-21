#nullable enable

using System;
using System.Collections.Generic;
using System.IO;
using System.Linq;
using System.Text;
using System.Text.Json;
using System.Threading;
using System.Threading.Tasks;

using Microsoft.Win32;

using SigmaShake.Desktop.Core;
using SigmaShake.Desktop.Models;
using SigmaShake.Desktop.Rpc;

using Ssfw;

using Xunit;

using RegistryHive = SigmaShake.Desktop.Integration.RegistryHive;

namespace SigmaShake.Desktop.Tests;

public sealed class SsfwAdapterTests
{
    private const string SetupOrigin = "https://app.sigmashake.local/views/setup/index.html";
    private const string WizardOrigin = "https://app.sigmashake.local/views/wizard/index.html";
    private const string DashboardOrigin = "http://127.0.0.1:5599/";

    private const int LivePort = 5599;

    private sealed class Registrar : IRpcRegistrar
    {
        public readonly Dictionary<string, Func<JsonElement, Task<object?>>> Handlers = new(StringComparer.Ordinal);

        public void Register(string method, Func<JsonElement, Task<object?>> handler) => Handlers[method] = handler;

        public Func<JsonElement, Task<object?>>? Find(string name) => Handlers.GetValueOrDefault(name);
    }

    private sealed class SetupHost : ISetupHost
    {
        public SetupStatus? LastStatus { get; set; }
        public string Version { get; set; } = "9.9.9-ssfw";
        public string? OpenedUrl;

        public Task RetryStartupAsync() => Task.CompletedTask;
        public void OpenStartupLog() { }
        public void OpenExternalUrl(string url) => OpenedUrl = url;
    }

    private sealed class WizardHost : IWizardHost
    {
        public string DefaultDir = @"C:\fake\projects";
        public int ShowCalls;
        public string? ShownPath;
        public int? DashboardPort => null;
        public string DefaultProjectDir() => DefaultDir;
        public (bool ok, string? path, string? reason) PickDirectory(string startDir, string title) => (true, @"C:\picked", null);
        public void ShowMainWindow(string path)
        {
            ShowCalls++;
            ShownPath = path;
        }
        public void FlushPendingFileOpens() { }
        public void CloseWizard() { }
    }

    private static string Envelope(string method, string paramsJson = "{}", string id = "t1") =>
        $"{{\"v\":1,\"id\":\"{id}\",\"method\":\"{method}\",\"params\":{paramsJson}}}";

    private static JsonElement Parse(string json) => JsonDocument.Parse(json).RootElement.Clone();

    private static JsonElement OkResult(string reply)
    {
        var root = Parse(reply);
        Assert.True(
            root.TryGetProperty("ok", out var ok) && ok.ValueKind == JsonValueKind.True,
            "expected ok:true, got: " + reply);
        return root.GetProperty("result");
    }

    private static string ErrorCode(string reply)
    {
        var root = Parse(reply);
        Assert.True(
            root.TryGetProperty("ok", out var ok) && ok.ValueKind == JsonValueKind.False,
            "expected ok:false, got: " + reply);
        return root.GetProperty("error").GetProperty("code").GetString()!;
    }

    private static SsfwGateway Gateway(Registrar reg, SsfwLane lane = SsfwLane.Direct) =>
        new(new SsfwHost(reg.Find), lane, "test-1.0", () => LivePort);

    private static SsgCli.SplitCapture Ok(string stdout) => new(0, stdout, "", null);

    private const string PlanJson =
        "{\"cwd\":\"C:\\\\proj\"," +
        "\"files\":[{\"path\":\"C:\\\\proj\\\\.sigmashake\\\\a.rules\",\"kind\":\"modify\",\"summary\":\"s\",\"detail\":\"d\",\"revert\":\"r\"," +
        "\"contentSample\":\"x\",\"predictedDiff\":{\"path\":\"a\",\"kind\":\"modify\",\"added\":1,\"removed\":0,\"unchanged\":false," +
        "\"hunks\":[{\"kind\":\"add\",\"text\":\"x\",\"lineNumber\":1}]}}]," +
        "\"adapters\":[{\"name\":\"claude-code\",\"summary\":\"s\",\"touches\":[\"a\"],\"revert\":\"r\"," +
        "\"touchedPaths\":[{\"path\":\"a\",\"kind\":\"create\",\"existed\":false}]}]," +
        "\"smartDetection\":{\"enabled\":false,\"rulesets\":[\"react\"],\"summary\":\"x\"}," +
        "\"autostart\":{\"enabled\":true,\"platform\":\"win32\",\"revert\":\"r\"}," +
        "\"docs\":[{\"label\":\"Docs\",\"url\":\"https://sigmashake.com/docs\"}],\"rollbackCommand\":\"ssg uninstall\"}";

    private const string HubJson =
        "[{\"id\":\"react-safety\",\"title\":\"React\",\"author\":\"sigmashake\",\"technologies\":[\"react\"],\"rule_count\":3,\"download_count\":9}]";

    private static SsgCli.SplitCapture Respond(IReadOnlyList<string> a)
    {
        if (a.Count >= 2 && a[0] == "init" && a[1] == "--list") return Ok("claude-code [detected]\n");
        if (a.Count >= 1 && a[0] == "init" && a.Contains("--json")) return Ok(PlanJson);
        if (a.Count >= 1 && a[0] == "init") return Ok("init ok\n");
        if (a.Count >= 2 && a[0] == "hub" && a[1] == "search") return Ok(HubJson);
        if (a.Count >= 1 && a[0] == "hub") return Ok("pulled\n");
        if (a.Count >= 1 && a[0] == "auth" && a.Contains("--browser"))
            return Ok("paste this URL:\n  https://example.com/cli/auth?state=abc\nLogged in as dev@example.com\n");
        if (a.Count >= 1 && a[0] == "auth") return Ok("{\"ok\":true,\"email\":\"t@example.com\"}");
        return Ok("");
    }

    private static void WithWorld(Action<TempHomeScope> body, Func<IReadOnlyList<string>, SsgCli.SplitCapture>? respond = null)
    {
        using (TestEnv.EnterGate())
        {
            using var home = new TempHomeScope("ssfw");
            using var env = new EnvScope("SSG_BIN");
            var ssgBin = Path.Combine(home.HomeDir, "ssg.exe");
            File.WriteAllText(ssgBin, "stub");
            env.Set("SSG_BIN", ssgBin);

            var relPath = $@"Software\SigmaShakeDesktopTests\{Guid.NewGuid():N}";
            var baseKey = Registry.CurrentUser.CreateSubKey(relPath, writable: true);
            var savedHive = RegistryHive.CurrentUser;
            var savedHook = SsgCli.CaptureSplitHook;
            var responder = respond ?? Respond;
            try
            {
                RegistryHive.CurrentUser = () => baseKey;
                SsgCli.CaptureSplitHook = (ssg, args, cwd, label) => Task.FromResult(responder(args));
                body(home);
            }
            finally
            {
                SsgCli.CaptureSplitHook = savedHook;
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
    }

    private static T Wait<T>(Task<T> task) => task.GetAwaiter().GetResult();

    private static string Call(SsfwGateway gw, string window, string origin, string method, string paramsJson = "{}") =>
        Wait(gw.DispatchAsync(Envelope(method, paramsJson), window, origin));

    private static string CallMethod(SsfwGateway gw, string method, string? origin) =>
        Wait(gw.DispatchMethodAsync(method, "main", origin));

    [Fact]
    public void Setup_AllMethods_RealHandlerOutputPassesGeneratedValidator()
    {
        WithWorld(_ =>
        {
            var host = new SetupHost();
            var reg = new Registrar();
            new SetupRpcHandler(host).Register(reg);
            var gw = Gateway(reg);

            Assert.Equal("9.9.9-ssfw", OkResult(Call(gw, "setup", SetupOrigin, "getAppInfo")).GetProperty("version").GetString());

            Assert.False(OkResult(Call(gw, "setup", SetupOrigin, "getStartupStatus")).GetProperty("hasStatus").GetBoolean());
            host.LastStatus = new SetupStatus
            {
                Status = "error",
                Stage = "daemon-failed",
                Message = "the daemon failed",
                Percent = 40,
                Bytes = 10,
                Total = 20,
            };
            var status = OkResult(Call(gw, "setup", SetupOrigin, "getStartupStatus"));
            Assert.True(status.GetProperty("hasStatus").GetBoolean());
            Assert.Equal("daemon-failed", status.GetProperty("status").GetProperty("stage").GetString());
            Assert.False(status.GetProperty("status").TryGetProperty("subscribeUrl", out _));
            host.LastStatus = new SetupStatus { Status = "ready" };
            Assert.Equal("ready", OkResult(Call(gw, "setup", SetupOrigin, "getStartupStatus")).GetProperty("status").GetProperty("status").GetString());

            Assert.True(OkResult(Call(gw, "setup", SetupOrigin, "retryStartup")).GetProperty("ok").GetBoolean());
            Assert.True(OkResult(Call(gw, "setup", SetupOrigin, "openStartupLog")).GetProperty("ok").GetBoolean());
            Assert.Null(host.OpenedUrl);
        });
    }

    [Fact]
    public void Wizard_AllMethods_RealHandlerOutputPassesGeneratedValidator()
    {
        WithWorld(home =>
        {
            var host = new WizardHost { DefaultDir = home.HomeDir };
            var reg = new Registrar();
            new WizardRpcHandler(host).Register(reg);
            var gw = Gateway(reg);

            JsonElement Run(string method, string paramsJson = "{}") =>
                OkResult(Call(gw, "wizard", WizardOrigin, method, paramsJson));

            Assert.True(Run("setProfile", "{\"profile\":\"solo\"}").GetProperty("ok").GetBoolean());
            Assert.Equal("solo", Run("getWizardState").GetProperty("profile").GetString());

            reg.Register("listAgents", _ => Task.FromResult<object?>(new
            {
                ok = true,
                agents = AgentMeta.All.Select(m => new AgentMetaDto
                {
                    Id = m.Id,
                    DisplayName = m.DisplayName,
                    Vendor = m.Vendor,
                    Tagline = m.Tagline,
                    Accent = m.Accent,
                    Glyph = "g",
                    Recommended = m.Recommended,
                    Detected = m.Id == "claude-code",
                }).ToList(),
            }));
            var agents = Run("listAgents");
            Assert.True(agents.GetProperty("ok").GetBoolean());
            Assert.Equal(AgentMeta.All.Count, agents.GetProperty("agents").GetArrayLength());
            Assert.Contains(agents.GetProperty("agents").EnumerateArray(), a => a.GetProperty("detected").GetBoolean());

            Assert.True(Run("setAgent", "{\"agent\":\"claude-code\"}").GetProperty("ok").GetBoolean());
            Assert.False(Run("setAgent", "{\"agent\":\"no-such-agent\"}").GetProperty("ok").GetBoolean());
            Assert.True(Run("skipAgent").GetProperty("ok").GetBoolean());

            var toggles = Run("getAgentToggles", "{\"agentId\":\"claude-code\"}");
            Assert.True(toggles.GetProperty("ok").GetBoolean());
            Assert.False(toggles.GetProperty("fallbackUsed").GetBoolean());
            var hooks = toggles.GetProperty("resolved").GetProperty("hooks");
            Assert.Equal(JsonValueKind.Array, hooks.ValueKind);
            Assert.Equal(8, hooks.GetArrayLength());
            Assert.Equal("PostToolUse", hooks[0].GetProperty("id").GetString());
            Assert.True(hooks[0].GetProperty("enabled").GetBoolean());
            Assert.Equal(0, toggles.GetProperty("resolved").GetProperty("mcp").GetArrayLength());
            Assert.Equal(8, toggles.GetProperty("catalog").GetProperty("hooks").GetArrayLength());
            var cursor = Run("getAgentToggles", "{\"agentId\":\"cursor\"}").GetProperty("resolved");
            Assert.Equal(0, cursor.GetProperty("hooks").GetArrayLength());
            Assert.Equal("ssg-governance", cursor.GetProperty("mcp")[0].GetProperty("id").GetString());
            Assert.Equal("core", cursor.GetProperty("mcp")[0].GetProperty("toolGroups")[0].GetString());

            Assert.True(Run("setAgentToggles", "{\"agentId\":\"claude-code\",\"changes\":{\"hooks\":[{\"id\":\"Stop\",\"enabled\":false}]}}").GetProperty("ok").GetBoolean());
            var after = Run("getAgentToggles", "{\"agentId\":\"claude-code\"}").GetProperty("resolved").GetProperty("hooks");
            Assert.False(after.EnumerateArray().Single(h => h.GetProperty("id").GetString() == "Stop").GetProperty("enabled").GetBoolean());
            Assert.True(Run("setAgentToggles", "{\"agentId\":\"cursor\",\"changes\":{\"mcp\":[{\"id\":\"ssg-governance\",\"enabled\":false,\"toolGroups\":[\"core\",\"orch\"]}]}}").GetProperty("ok").GetBoolean());
            var server = Run("getAgentToggles", "{\"agentId\":\"cursor\"}").GetProperty("resolved").GetProperty("mcp")[0];
            Assert.False(server.GetProperty("enabled").GetBoolean());
            Assert.Equal(2, server.GetProperty("toolGroups").GetArrayLength());
            Assert.False(Run("setAgentToggles", "{\"agentId\":\"claude-code\",\"changes\":{\"hooks\":[{\"id\":\"claude-code-hook\",\"enabled\":false}]}}").GetProperty("ok").GetBoolean());

            Assert.Equal(host.DefaultDir, Run("getDefaultProjectDir").GetProperty("dir").GetString());
            Assert.Equal(@"C:\picked", Run("pickDirectory", "{\"startDir\":\"C:\\\\x\",\"title\":\"t\"}").GetProperty("path").GetString());

            var hub = Run("listHubRulesets", "{\"query\":\"react\"}");
            Assert.Equal("react-safety", hub.GetProperty("rulesets")[0].GetProperty("id").GetString());

            var plan = Run("getInitPlan", "{\"client\":\"claude-code\",\"selfProtection\":true}");
            Assert.True(plan.GetProperty("ok").GetBoolean());
            Assert.Equal("modify", plan.GetProperty("plan").GetProperty("files")[0].GetProperty("predictedDiff").GetProperty("kind").GetString());
            Assert.Contains("init", plan.GetProperty("equivalentCommand").GetString());

            Assert.True(Run("markComplete").GetProperty("ok").GetBoolean());

            var install = Run(
                "runInstall",
                "{\"projectDir\":" + JsonSerializer.Serialize(home.HomeDir) +
                ",\"client\":\"claude-code\",\"hubRulesets\":[\"react-safety\"],\"acceptTerms\":true}");
            Assert.True(install.GetProperty("ok").GetBoolean());
            Assert.Equal("react-safety", install.GetProperty("hubInstalled")[0].GetString());

            Assert.True(Run("finishWizard").GetProperty("ok").GetBoolean());
            Assert.Equal("", host.ShownPath);
            Assert.True(Run("finishWizardToPath", "{\"path\":\"/try\"}").GetProperty("ok").GetBoolean());
            Assert.Equal("/try", host.ShownPath);
        });
    }

    [Fact]
    public void Wizard_ListAgents_RealGlyphsPassTheContract()
    {
        WithWorld(home =>
        {
            var reg = new Registrar();
            new WizardRpcHandler(new WizardHost { DefaultDir = home.HomeDir }).Register(reg);
            var reply = Call(Gateway(reg), "wizard", WizardOrigin, "listAgents");

            Assert.True(AgentMeta.All.Max(m => m.Glyph.Length) > 64);
            Assert.True(JsonDocument.Parse(reply).RootElement.GetProperty("ok").GetBoolean());
            Assert.Equal(AgentMeta.All.Count, JsonDocument.Parse(reply).RootElement.GetProperty("result").GetProperty("agents").GetArrayLength());
        });
    }

    [Fact]
    public void Wizard_FailurePaths_StillPassTheGeneratedValidator()
    {
        WithWorld(
            home =>
            {
                var host = new WizardHost { DefaultDir = home.HomeDir };
                var reg = new Registrar();
                new WizardRpcHandler(host).Register(reg);
                var gw = Gateway(reg);

                JsonElement Run(string method, string paramsJson = "{}") =>
                    OkResult(Call(gw, "wizard", WizardOrigin, method, paramsJson));

                var hub = Run("listHubRulesets");
                Assert.False(hub.GetProperty("ok").GetBoolean());
                Assert.Equal("hub offline", hub.GetProperty("error").GetString());

                var plan = Run("getInitPlan");
                Assert.False(plan.GetProperty("ok").GetBoolean());
                Assert.False(Run("runInstall", "{\"projectDir\":" + JsonSerializer.Serialize(home.HomeDir) + ",\"acceptTerms\":true}").GetProperty("ok").GetBoolean());
            },
            _ => new SsgCli.SplitCapture(2, "", "hub offline", null));
    }

    private static string RealInitPlanFixture()
    {
        var dir = AppContext.BaseDirectory;
        for (int i = 0; i < 12 && dir is not null; i++)
        {
            var candidate = Path.Combine(dir, "test", "SigmaShake.Desktop.Tests", "Fixtures", "ssg-init-dry-run.json");
            if (File.Exists(candidate))
            {
                return File.ReadAllText(candidate);
            }
            dir = Path.GetDirectoryName(dir);
        }
        throw new InvalidOperationException($"could not locate the init-plan fixture from {AppContext.BaseDirectory}");
    }

    [Fact]
    public void Wizard_GetInitPlan_RealSsgDryRunOutputPassesTheGeneratedValidator()
    {
        var fixture = RealInitPlanFixture();
        WithWorld(
            home =>
            {
                var reg = new Registrar();
                new WizardRpcHandler(new WizardHost { DefaultDir = home.HomeDir }).Register(reg);

                var result = OkResult(Call(Gateway(reg), "wizard", WizardOrigin, "getInitPlan"));

                Assert.True(result.GetProperty("ok").GetBoolean());
                var plan = result.GetProperty("plan");
                Assert.Equal("/home/dev/project", plan.GetProperty("cwd").GetString());
                var files = plan.GetProperty("files");
                Assert.Equal(7, files.GetArrayLength());
                Assert.Equal(6, plan.GetProperty("adapters").GetArrayLength());

                var last = files[files.GetArrayLength() - 1];
                Assert.Equal("modify", last.GetProperty("kind").GetString());
                Assert.True(
                    !last.TryGetProperty("contentSample", out var sample) || sample.ValueKind == JsonValueKind.Null,
                    "the modify file must carry no contentSample");

                Assert.False(string.IsNullOrEmpty(plan.GetProperty("rollbackCommand").GetString()));
                Assert.Contains("--dry-run", result.GetProperty("equivalentCommand").GetString());

                var devkit = plan.GetProperty("devkit");
                Assert.Equal(12, devkit.GetProperty("tools").GetArrayLength());
            },
            a => a.Count >= 1 && a[0] == "init" && a.Contains("--json") ? Ok(fixture) : Ok(""));
    }

    [Fact]
    public void RealInitPlanFixture_HoldsNoUserPathAndNoSecret()
    {
        var text = RealInitPlanFixture();
        Assert.DoesNotContain("C:\\\\Users", text, StringComparison.OrdinalIgnoreCase);
        Assert.DoesNotContain("/Users/", text, StringComparison.Ordinal);
        Assert.DoesNotContain("eyJ", text, StringComparison.Ordinal);
        Assert.DoesNotContain("license=", text, StringComparison.OrdinalIgnoreCase);
        Assert.DoesNotContain("token=", text, StringComparison.OrdinalIgnoreCase);
    }

    [Fact]
    public void RemovedStoreSubscribeAndSignInMethods_AreUnknown_OnEveryLane_AndNoHandlerRuns()
    {
        var ran = new List<string>();
        var reg = new Registrar();
        var removed = new[]
        {
            "purchasePro", "restore", "getStoreState", "activateSubscription", "openSubscribeUrl",
            "signInAndRetry", "getInitialAuthState", "signInWithToken",
        };
        foreach (var method in removed)
        {
            reg.Register(method, _ => { ran.Add(method); return Task.FromResult<object?>(null); });
        }

        foreach (var lane in new[] { SsfwLane.Direct, SsfwLane.Msix })
        {
            var gw = Gateway(reg, lane: lane);
            foreach (var method in removed)
            {
                Assert.Equal(
                    SsfwWire.Name(SsfwErrorCode.UnknownMethod),
                    ErrorCode(CallMethod(gw, method, DashboardOrigin)));
                Assert.Equal(
                    SsfwWire.Name(SsfwErrorCode.UnknownMethod),
                    ErrorCode(Call(gw, "setup", SetupOrigin, method)));
            }
        }
        Assert.Empty(ran);
    }

    [Fact]
    public void Acl_WrongWindow_IsDenied_BeforeTheHandler()
    {
        var reg = new Registrar();
        reg.Register("getWizardState", _ => throw new InvalidOperationException("the handler must not run"));
        reg.Register("retryStartup", _ => throw new InvalidOperationException("the handler must not run"));
        var gw = Gateway(reg);
        var denied = SsfwWire.Name(SsfwErrorCode.Denied);

        Assert.Equal(denied, ErrorCode(Call(gw, "setup", SetupOrigin, "getWizardState")));
        Assert.Equal(denied, ErrorCode(Call(gw, "wizard", WizardOrigin, "retryStartup")));
        Assert.Equal(denied, ErrorCode(Call(gw, "dashboard", DashboardOrigin, "getWizardState")));
        Assert.Equal(denied, ErrorCode(Call(gw, "wizard", DashboardOrigin, "getWizardState")));
        Assert.Equal(denied, ErrorCode(Call(gw, "wizard", "https://evil.example/", "getWizardState")));
    }

    [Fact]
    public void Acl_MethodsOfTheFlippedCells_PassTheAclAndReachTheHandler()
    {
        var reg = new Registrar();
        var ran = new List<string>();
        reg.Register("getPendingNavigation", _ => { ran.Add("getPendingNavigation"); return Task.FromResult<object?>(new { url = "" }); });
        reg.Register("setTermsAccepted", _ => { ran.Add("setTermsAccepted"); return Task.FromResult<object?>(new { ok = true }); });
        var gw = Gateway(reg);
        Assert.Equal("", OkResult(Call(gw, "setup", SetupOrigin, "getPendingNavigation")).GetProperty("url").GetString());
        Assert.True(OkResult(Call(gw, "wizard", WizardOrigin, "setTermsAccepted", "{\"version\":\"1\"}")).GetProperty("ok").GetBoolean());
        Assert.Equal(new[] { "getPendingNavigation", "setTermsAccepted" }, ran);
    }

    [Fact]
    public void ListHubRulesets_NeedsNoLicense_AndTheHandlerRuns()
    {
        var ran = false;
        var reg = new Registrar();
        reg.Register("listHubRulesets", _ => { ran = true; return Task.FromResult<object?>(new { ok = true, rulesets = new object[0] }); });

        var open = Gateway(reg);
        Assert.True(OkResult(Call(open, "wizard", WizardOrigin, "listHubRulesets")).GetProperty("ok").GetBoolean());
        Assert.True(ran);
        Assert.DoesNotContain("LicenseRequired", Enum.GetNames<SsfwErrorCode>());
    }

    [Fact]
    public void Dispatcher_RejectsBadParams_BadEnvelopes_AndAMissingHandler()
    {
        var reg = new Registrar();
        reg.Register("setProfile", _ => Task.FromResult<object?>(new { ok = true }));
        var gw = Gateway(reg);

        Assert.Equal(SsfwWire.Name(SsfwErrorCode.InvalidParams), ErrorCode(Call(gw, "wizard", WizardOrigin, "setProfile", "{}")));
        Assert.Equal(SsfwWire.Name(SsfwErrorCode.InvalidParams), ErrorCode(Call(gw, "wizard", WizardOrigin, "setProfile", "{\"profile\":\"a\",\"extra\":1}")));
        Assert.Equal(SsfwWire.Name(SsfwErrorCode.UnknownMethod), ErrorCode(Call(gw, "wizard", WizardOrigin, "noSuchMethod")));
        foreach (var removed in new[] { "cliAuthBrowser", "cliAuthInstallToken", "skipAuth" })
            Assert.Equal(SsfwWire.Name(SsfwErrorCode.UnknownMethod), ErrorCode(Call(gw, "wizard", WizardOrigin, removed)));
        Assert.Equal(SsfwWire.Name(SsfwErrorCode.BadRequest), ErrorCode(Wait(gw.DispatchAsync("{ not json", "wizard", WizardOrigin))));

        Assert.Equal(SsfwWire.Name(SsfwErrorCode.Internal), ErrorCode(Call(gw, "wizard", WizardOrigin, "markComplete")));

        var bad = new Registrar();
        bad.Register("getAppInfo", _ => Task.FromResult<object?>(new { version = new string('x', 100) }));
        Assert.Equal(SsfwWire.Name(SsfwErrorCode.InvalidResult), ErrorCode(Call(Gateway(bad), "setup", SetupOrigin, "getAppInfo")));
    }

    [Fact]
    public void EveryMethodThatTheHandlersRegister_IsAllowedByTheAcl_ForItsWindow()
    {
        WithWorld(home =>
        {
            var setup = new Registrar();
            new SetupRpcHandler(new SetupHost()).Register(setup);
            foreach (var method in setup.Handlers.Keys)
            {
                var decision = SsfwAcl.Decide(new SsfwAclRequest("setup", SsfwOs.Win, SsfwLane.Direct, "https://app.sigmashake.local", method));
                Assert.True(decision.Allow, $"setup / {method}: {decision.Reason}");
            }

            var wizard = new Registrar();
            new WizardRpcHandler(new WizardHost()).Register(wizard);
            foreach (var method in wizard.Handlers.Keys)
            {
                var decision = SsfwAcl.Decide(new SsfwAclRequest("wizard", SsfwOs.Win, SsfwLane.Direct, "https://app.sigmashake.local", method));
                Assert.True(decision.Allow, $"wizard / {method}: {decision.Reason}");
            }
        });
    }

    [Fact]
    public void Wizard_SetProfile_SaveFailure_FillsTheContractError()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("setprofile");
            var blocker = home.Path("blocker");
            File.WriteAllText(blocker, "x");
            using var env = new EnvScope("SIGMASHAKE_HOME");
            env.Set("SIGMASHAKE_HOME", blocker);

            var reg = new Registrar();
            new WizardRpcHandler(new WizardHost()).Register(reg);
            var result = OkResult(Call(Gateway(reg), "wizard", WizardOrigin, "setProfile", "{\"profile\":\"solo\"}"));

            Assert.False(result.GetProperty("ok").GetBoolean());
            var error = result.GetProperty("error").GetString();
            Assert.False(string.IsNullOrWhiteSpace(error));
            Assert.True(error!.Length <= WizardRpcHandler.MaxErrorChars);
        }

        WithWorld(_ =>
        {
            var reg = new Registrar();
            new WizardRpcHandler(new WizardHost()).Register(reg);
            var ok = OkResult(Call(Gateway(reg), "wizard", WizardOrigin, "setProfile", "{\"profile\":\"solo\"}"));
            Assert.True(ok.GetProperty("ok").GetBoolean());
            Assert.False(ok.TryGetProperty("error", out var noError));
            Assert.Equal(JsonValueKind.Undefined, noError.ValueKind);
        });
    }

    [Fact]
    public void Wizard_ListAgents_NoCatalog_FillsTheContractError_WithAnEmptyList()
    {
        WithWorld(_ =>
        {
            var reg = new Registrar();
            new WizardRpcHandler(
                new WizardHost(),
                () => throw new InvalidOperationException(new string('c', 9000))).Register(reg);
            var result = OkResult(Call(Gateway(reg), "wizard", WizardOrigin, "listAgents"));

            Assert.False(result.GetProperty("ok").GetBoolean());
            Assert.Equal(0, result.GetProperty("agents").GetArrayLength());
            Assert.Equal(WizardRpcHandler.MaxErrorChars, result.GetProperty("error").GetString()!.Length);
        });
    }

    [Fact]
    public void Wizard_ListAgents_CustomCatalog_ListsItsCards_WithTheDetectionState()
    {
        WithWorld(_ =>
        {
            var one = new[] { AgentMeta.All[0] };
            var reg = new Registrar();
            new WizardRpcHandler(new WizardHost(), () => one).Register(reg);
            var result = OkResult(Call(Gateway(reg), "wizard", WizardOrigin, "listAgents"));

            Assert.True(result.GetProperty("ok").GetBoolean());
            Assert.False(result.TryGetProperty("error", out var noError));
            Assert.Equal(JsonValueKind.Undefined, noError.ValueKind);
            var agents = result.GetProperty("agents");
            Assert.Equal(1, agents.GetArrayLength());
            Assert.Equal(AgentMeta.All[0].Id, agents[0].GetProperty("id").GetString());
        });
    }

    [Fact]
    public void Wizard_GetInitPlan_RelaysThePlanDevkit()
    {
        const string withDevkit =
            "\"rollbackCommand\":\"ssg uninstall\",\"devkit\":{\"tools\":[" +
            "{\"action\":\"install\",\"id\":\"lint\",\"name\":\"Lint\",\"detail\":\"adds a linter\"}," +
            "{\"action\":\"skip\",\"id\":\"fmt\",\"name\":\"Format\"}]}";
        WithWorld(
            _ =>
            {
                var reg = new Registrar();
                new WizardRpcHandler(new WizardHost()).Register(reg);
                var plan = OkResult(Call(Gateway(reg), "wizard", WizardOrigin, "getInitPlan", "{\"client\":\"claude-code\"}"))
                    .GetProperty("plan");

                var devkit = plan.GetProperty("devkit");
                Assert.False(devkit.TryGetProperty("entitled", out var noEntitled));
                Assert.Equal(JsonValueKind.Undefined, noEntitled.ValueKind);
                Assert.False(devkit.TryGetProperty("skipped", out var noSkipped));
                Assert.Equal(JsonValueKind.Undefined, noSkipped.ValueKind);
                var tools = devkit.GetProperty("tools");
                Assert.Equal(2, tools.GetArrayLength());
                Assert.Equal("lint", tools[0].GetProperty("id").GetString());
                Assert.Equal("adds a linter", tools[0].GetProperty("detail").GetString());
                Assert.False(tools[1].TryGetProperty("detail", out var noDetail));
                Assert.Equal(JsonValueKind.Undefined, noDetail.ValueKind);
            },
            a => a.Count >= 1 && a[0] == "init" && a.Contains("--json")
                ? Ok(PlanJson.Replace("\"rollbackCommand\":\"ssg uninstall\"", withDevkit))
                : Respond(a));

        const string skipped =
            "\"rollbackCommand\":\"ssg uninstall\",\"devkit\":{\"tools\":[],\"skipped\":\"--no-devkit\"}";
        WithWorld(
            _ =>
            {
                var reg = new Registrar();
                new WizardRpcHandler(new WizardHost()).Register(reg);
                var devkit = OkResult(Call(Gateway(reg), "wizard", WizardOrigin, "getInitPlan"))
                    .GetProperty("plan").GetProperty("devkit");
                Assert.False(devkit.TryGetProperty("entitled", out var noEntitledSkipped));
                Assert.Equal(JsonValueKind.Undefined, noEntitledSkipped.ValueKind);
                Assert.Equal("--no-devkit", devkit.GetProperty("skipped").GetString());
                Assert.Equal(0, devkit.GetProperty("tools").GetArrayLength());
            },
            a => a.Count >= 1 && a[0] == "init" && a.Contains("--json")
                ? Ok(PlanJson.Replace("\"rollbackCommand\":\"ssg uninstall\"", skipped))
                : Respond(a));

        WithWorld(_ =>
        {
            var reg = new Registrar();
            new WizardRpcHandler(new WizardHost()).Register(reg);
            var plan = OkResult(Call(Gateway(reg), "wizard", WizardOrigin, "getInitPlan")).GetProperty("plan");
            Assert.False(plan.TryGetProperty("devkit", out var noDevkit));
            Assert.Equal(JsonValueKind.Undefined, noDevkit.ValueKind);
        });
    }

    [Theory]
    [InlineData("https://app.sigmashake.local/views/setup/index.html", "https://app.sigmashake.local")]
    [InlineData("http://127.0.0.1:5599/dashboard?token=x", "http://127.0.0.1:5599")]
    [InlineData("http://127.0.0.1/", "http://127.0.0.1")]
    [InlineData("not a url", "")]
    [InlineData("", "")]
    [InlineData(null, "")]
    public void OriginOf_IsSchemeHostAndExplicitPort(string? source, string expected)
    {
        Assert.Equal(expected, SsfwGateway.OriginOf(source));
    }

    [Fact]
    public void IsOk_ReadsTheEnvelope()
    {
        Assert.True(SsfwGateway.IsOk("{\"v\":1,\"id\":\"a\",\"ok\":true,\"result\":null}"));
        Assert.False(SsfwGateway.IsOk("{\"v\":1,\"id\":\"a\",\"ok\":false}"));
        Assert.False(SsfwGateway.IsOk("{}"));
        Assert.False(SsfwGateway.IsOk("not json"));
    }

    [Fact]
    public void CurrentLane_IsDirect_WhenNotPackaged()
    {
        Assert.Equal(AppPackage.IsPackaged ? SsfwLane.Msix : SsfwLane.Direct, SsfwGateway.CurrentLane());
    }

    [Fact]
    public void Reshape_StartupStatus_And_AgentToggles()
    {
        Assert.False(SsfwHost.WrapStartupStatus(Parse("null")).GetProperty("hasStatus").GetBoolean());
        var wrapped = SsfwHost.WrapStartupStatus(Parse("{\"status\":\"ready\"}"));
        Assert.True(wrapped.GetProperty("hasStatus").GetBoolean());
        Assert.Equal("ready", wrapped.GetProperty("status").GetProperty("status").GetString());

        var legacy = Parse(
            "{\"ok\":true,\"fallbackUsed\":true,\"catalog\":{\"hooks\":[],\"mcp\":[]," +
            "\"hookApplicability\":{\"b\":[\"h2\"],\"a\":[\"h1\"]},\"mcpApplicability\":{}}," +
            "\"resolved\":{\"hooks\":{\"z\":false,\"y\":true},\"mcp\":{\"m\":{\"enabled\":true,\"toolGroups\":[\"core\"]}}}}");
        var list = SsfwHost.ReshapeAgentToggles(legacy);
        var applic = list.GetProperty("catalog").GetProperty("hookApplicability");
        Assert.Equal("a", applic[0].GetProperty("agentId").GetString());
        Assert.Equal("h2", applic[1].GetProperty("ids")[0].GetString());
        Assert.Equal(0, list.GetProperty("catalog").GetProperty("mcpApplicability").GetArrayLength());
        var hooks = list.GetProperty("resolved").GetProperty("hooks");
        Assert.Equal("y", hooks[0].GetProperty("id").GetString());
        Assert.True(hooks[0].GetProperty("enabled").GetBoolean());
        Assert.Equal("m", list.GetProperty("resolved").GetProperty("mcp")[0].GetProperty("id").GetString());

        Assert.Equal("boom", SsfwHost.ReshapeAgentToggles(Parse("{\"ok\":false,\"error\":\"boom\"}")).GetProperty("error").GetString());
        Assert.Equal(JsonValueKind.Array, SsfwHost.ReshapeAgentToggles(Parse("[]")).ValueKind);
        var empty = SsfwHost.ReshapeAgentToggles(Parse("{\"ok\":true,\"catalog\":{},\"resolved\":{}}"));
        Assert.Equal(0, empty.GetProperty("resolved").GetProperty("hooks").GetArrayLength());
        Assert.Equal(0, empty.GetProperty("catalog").GetProperty("hookApplicability").GetArrayLength());
    }

    [Fact]
    public async Task Host_Cancellation_StopsTheWait()
    {
        var gate = new TaskCompletionSource<object?>();
        var reg = new Registrar();
        reg.Register("getAppInfo", _ => gate.Task);
        var host = new SsfwHost(reg.Find);
        using var cts = new CancellationTokenSource();
        var pending = host.GetAppInfoAsync(new GetAppInfoParams(), cts.Token);
        cts.Cancel();
        await Assert.ThrowsAnyAsync<OperationCanceledException>(() => pending);
        gate.SetResult(new { version = "1" });
    }

    [Fact]
    public void SelfCheck_PrintsOneOkLine_AndExitsZero()
    {
        var output = new StringWriter();
        var error = new StringWriter();

        var code = Program.RunSsfwSelfCheck(output, error);

        Assert.Equal(0, code);
        Assert.Equal("", error.ToString());
        var lines = output.ToString().Split('\n', StringSplitOptions.RemoveEmptyEntries);
        Assert.Single(lines);
        var line = Parse(lines[0]);
        Assert.True(line.GetProperty("ok").GetBoolean());
        Assert.Equal("win", line.GetProperty("os").GetString());
        Assert.Equal("csharp", line.GetProperty("lang").GetString());
        Assert.Equal(SsfwContract.Digest, line.GetProperty("contractDigest").GetString());
        Assert.Equal(AppInfo.Version, line.GetProperty("hostVersion").GetString());
        Assert.Equal(0, line.GetProperty("failures").GetArrayLength());
        Assert.Equal(0, line.GetProperty("vectors").GetProperty("failed").GetInt32());
    }

    [Fact]
    public void SelfCheck_AFailingWriter_ExitsOne_AndReportsOnStderr()
    {
        var error = new StringWriter();
        var code = Program.RunSsfwSelfCheck(new ThrowingWriter(), error);

        Assert.Equal(1, code);
        Assert.Contains("ssfw self check failed", error.ToString());
    }

    private sealed class ThrowingWriter : TextWriter
    {
        public override Encoding Encoding => Encoding.UTF8;
        public override void WriteLine(string? value) => throw new IOException("closed");
    }

    [Fact]
    public void SelfCheck_Flag_IsHandledHeadless_BeforeEveryOtherFlag()
    {
        lock (TestEnv.EnvGate)
        {
            var savedOut = Console.Out;
            var captured = new StringWriter();
            try
            {
                Console.SetOut(captured);
                var handled = Program.TryHandleHeadless(new[] { "--version", "--SSFW-SelfCheck" }, out var exitCode);

                Assert.True(handled);
                Assert.Equal(0, exitCode);
            }
            finally
            {
                Console.SetOut(savedOut);
            }

            var line = Parse(captured.ToString().Trim());
            Assert.Equal("csharp", line.GetProperty("lang").GetString());
            Assert.True(line.GetProperty("ok").GetBoolean());
        }
    }
}
