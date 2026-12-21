#nullable enable

using System;
using System.Collections.Generic;
using System.IO;
using System.Linq;
using System.Text.Json;
using System.Text.RegularExpressions;
using System.Threading.Tasks;

using SigmaShake.Desktop.Models;
using SigmaShake.Desktop.Rpc;

using Ssfw;

using Xunit;

namespace SigmaShake.Desktop.Tests;

public sealed class QaOnbOnboardingTests
{
    private const string SetupOrigin = "https://app.sigmashake.local/views/setup/index.html";
    private const string WizardOrigin = "https://app.sigmashake.local/views/wizard/index.html";

    private static readonly string[] ExpectedSections =
    {
        "install", "agents", "configure", "rules", "workspace", "done",
    };

    private static readonly string[] ExpectedFirstRun = { "install", "done" };

    private static readonly string[] ExpectedCustomize =
    {
        "agents", "configure", "rules", "workspace", "install", "done",
    };

    private sealed class Registrar : IRpcRegistrar
    {
        public readonly Dictionary<string, Func<JsonElement, Task<object?>>> Handlers = new(StringComparer.Ordinal);

        public void Register(string method, Func<JsonElement, Task<object?>> handler) => Handlers[method] = handler;

        public Func<JsonElement, Task<object?>>? Find(string name) => Handlers.GetValueOrDefault(name);
    }

    private sealed class SetupHost : ISetupHost
    {
        public SetupStatus? LastStatus { get; set; }
        public string Version { get; set; } = "9.9.9-onb";
        public string? OpenedUrl;

        public Task RetryStartupAsync() => Task.CompletedTask;
        public void OpenStartupLog() { }
        public void OpenExternalUrl(string url) => OpenedUrl = url;
    }

    private sealed class WizardHost : IWizardHost
    {
        public int? DashboardPort => null;
        public string DefaultProjectDir() => Path.GetTempPath();
        public (bool ok, string? path, string? reason) PickDirectory(string startDir, string title) => (true, @"C:\picked", null);
        public void ShowMainWindow(string path) { }
        public void FlushPendingFileOpens() { }
        public void CloseWizard() { }
    }

    private static string Envelope(string method, string paramsJson = "{}") =>
        $"{{\"v\":1,\"id\":\"onb\",\"method\":\"{method}\",\"params\":{paramsJson}}}";

    private static JsonElement Parse(string json) => JsonDocument.Parse(json).RootElement.Clone();

    private static SsfwGateway Gateway(Registrar reg) =>
        new(new SsfwHost(reg.Find), SsfwLane.Direct, "test-1.0");

    private static string Call(SsfwGateway gw, string window, string origin, string method, string paramsJson = "{}") =>
        gw.DispatchAsync(Envelope(method, paramsJson), window, origin).GetAwaiter().GetResult();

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

    private static string FindSharedViews()
    {
        var dir = new DirectoryInfo(AppContext.BaseDirectory);
        while (dir is not null)
        {
            var candidate = System.IO.Path.Combine(dir.FullName, "shared", "desktop-views", "wizard", "index.html");
            if (File.Exists(candidate)) return System.IO.Path.Combine(dir.FullName, "shared", "desktop-views");
            dir = dir.Parent;
        }
        throw new InvalidOperationException("shared/desktop-views was not found above " + AppContext.BaseDirectory);
    }

    private static string[] StepList(string script, string name)
    {
        var block = Regex.Match(script, @"const " + name + @": Step\[\] = \[([^\]]*)\]");
        Assert.True(block.Success, name + " was not found in the wizard script");
        return Regex.Matches(block.Groups[1].Value, "\"([a-z]+)\"").Select(m => m.Groups[1].Value).ToArray();
    }

    [Fact]
    public void Q1_TheWizardThatTheShellBundlesHasTwoFirstRunScreens_AndACustomizePath()
    {
        var views = FindSharedViews();
        var html = File.ReadAllText(System.IO.Path.Combine(views, "wizard", "index.html"));
        var sections = Regex.Matches(html, "id=\"step-([a-z]+)\"").Select(m => m.Groups[1].Value).ToArray();
        Assert.Equal(ExpectedSections, sections);

        var script = File.ReadAllText(System.IO.Path.Combine(views, "wizard", "index.ts"));
        Assert.Equal(ExpectedFirstRun, StepList(script, "STEP_ORDER"));
        Assert.Equal(ExpectedCustomize, StepList(script, "CUSTOMIZE_STEP_ORDER"));
    }

    [Fact]
    public void Q1_TheFirstRunPathHasNoProfileAndNoAuthStep_AndTheStartupWindowHasNoSignInCall()
    {
        var views = FindSharedViews();
        var html = File.ReadAllText(System.IO.Path.Combine(views, "wizard", "index.html"));
        Assert.DoesNotContain("id=\"step-profile\"", html);
        Assert.DoesNotContain("id=\"step-auth\"", html);

        var script = File.ReadAllText(System.IO.Path.Combine(views, "wizard", "index.ts"));
        foreach (var call in new[] { "cliAuthBrowser", "cliAuthInstallToken", "skipAuth" })
        {
            Assert.DoesNotContain(call, script);
        }

        var setup = File.ReadAllText(System.IO.Path.Combine(views, "setup", "index.ts"));
        foreach (var call in new[] { "signInAndRetry", "getInitialAuthState", "activateSubscription", "openSubscribeUrl" })
        {
            Assert.DoesNotContain(call, setup);
        }
    }

    [Fact]
    public void Q1_TheTermsBoxStaysOnTheGetStartedScreen_AndTheInstallCallCarriesTheConsent()
    {
        var views = FindSharedViews();
        var html = File.ReadAllText(System.IO.Path.Combine(views, "wizard", "index.html"));
        var install = Regex.Match(html, "id=\"step-install\"[\\s\\S]*?(?=id=\"step-agents\")").Value;
        Assert.False(string.IsNullOrEmpty(install), "the Get started screen was not found");
        Assert.Contains("type=\"checkbox\"", install);

        var script = File.ReadAllText(System.IO.Path.Combine(views, "wizard", "index.ts"));
        Assert.Contains("acceptTerms", script);
    }

    [Fact]
    public void Q2_RunInstallThroughTheDispatcher_RefusesAConsentThatIsNotTheBoolTrue_AndStartsNoSsg()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("qaonb-terms");
            var calls = new List<string>();
            var savedHook = SsgCli.CaptureSplitHook;
            try
            {
                SsgCli.CaptureSplitHook = (ssg, args, cwd, label) =>
                {
                    calls.Add(string.Join(" ", args));
                    return Task.FromResult(new SsgCli.SplitCapture(0, "ok\n", "", null));
                };
                var dir = JsonSerializer.Serialize(home.HomeDir);
                foreach (var consent in new[] { "false", "\"true\"", "1", "\"yes\"", "null", "[]" })
                {
                    var reg = new Registrar();
                    new WizardRpcHandler(new WizardHost(), terms: new TermsSession()).Register(reg);
                    var gw = Gateway(reg);
                    var reply = Parse(Call(gw, "wizard", WizardOrigin, "runInstall",
                        "{\"projectDir\":" + dir + ",\"acceptTerms\":" + consent + "}"));
                    if (reply.GetProperty("ok").GetBoolean())
                    {
                        var inner = reply.GetProperty("result");
                        Assert.False(inner.GetProperty("ok").GetBoolean(), "acceptTerms=" + consent);
                        Assert.Equal(TermsSession.ErrNotAccepted, inner.GetProperty("error").GetString());
                    }
                    else
                    {
                        Assert.Equal("invalid_params", reply.GetProperty("error").GetProperty("code").GetString());
                    }
                }

                Assert.Empty(calls);
                Assert.False(File.Exists(home.Path("wizard.json")), "no consent was saved");
            }
            finally
            {
                SsgCli.CaptureSplitHook = savedHook;
            }
        }
    }

    [Fact]
    public void Q3_AFirstRunGateway_ReachesTheKeptSetupHandlers_AndTheRemovedRecoveryMethodsAreUnknown()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("qaonb-signin");
            var host = new SetupHost();
            var reg = new Registrar();
            new SetupRpcHandler(host).Register(reg);
            var hubRan = false;
            reg.Register("listHubRulesets", _ =>
            {
                hubRan = true;
                return Task.FromResult<object?>(new { ok = true, rulesets = new object[0] });
            });
            var removed = new[] { "getInitialAuthState", "openSubscribeUrl", "signInAndRetry", "signInWithToken", "activateSubscription" };
            foreach (var method in removed)
            {
                reg.Register(method, _ => throw new InvalidOperationException("the handler must not run"));
            }
            var gw = Gateway(reg);

            Assert.True(OkResult(Call(gw, "wizard", WizardOrigin, "listHubRulesets")).GetProperty("ok").GetBoolean());
            Assert.True(hubRan, "the handler runs with no license");

            Assert.Equal("9.9.9-onb", OkResult(Call(gw, "setup", SetupOrigin, "getAppInfo")).GetProperty("version").GetString());

            foreach (var method in removed)
            {
                Assert.Equal(
                    SsfwWire.Name(SsfwErrorCode.UnknownMethod),
                    ErrorCode(Call(gw, "setup", SetupOrigin, method, "{\"token\":\"abc\"}")));
            }
            Assert.Null(host.OpenedUrl);
        }
    }
}
