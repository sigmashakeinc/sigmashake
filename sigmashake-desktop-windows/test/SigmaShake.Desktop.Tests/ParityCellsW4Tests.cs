#nullable enable

using System;
using System.Collections.Generic;
using System.Diagnostics;
using System.IO;
using System.Linq;
using System.Runtime.InteropServices;
using System.Text;
using System.Text.Json;
using System.Text.Json.Nodes;
using System.Threading;
using System.Threading.Tasks;

using Microsoft.Win32;

using SigmaShake.Desktop.Core;
using SigmaShake.Desktop.Daemon;
using SigmaShake.Desktop.Integration;
using SigmaShake.Desktop.Rpc;
using SigmaShake.Desktop.Ui;
using SigmaShake.Desktop.Update;

using Ssfw;

using Xunit;

using RegistryHive = SigmaShake.Desktop.Integration.RegistryHive;

namespace SigmaShake.Desktop.Tests;

public sealed class ParityCellsW4Tests
{

    private sealed class Reg : IRpcRegistrar
    {
        public readonly Dictionary<string, Func<JsonElement, Task<object?>>> Handlers = new(StringComparer.Ordinal);

        public void Register(string method, Func<JsonElement, Task<object?>> handler) => Handlers[method] = handler;

        public Func<JsonElement, Task<object?>>? Find(string name) => Handlers.GetValueOrDefault(name);

        public JsonElement Call(string method, string json = "{}")
        {
            using var doc = JsonDocument.Parse(json);
            var raw = Handlers[method](doc.RootElement.Clone()).GetAwaiter().GetResult();
            return JsonSerializer.SerializeToElement(raw, typeof(object), Json.Options);
        }
    }

    private sealed class WizardHost : IWizardHost
    {
        public int? DashboardPort => null;
        public string DefaultProjectDir() => Path.GetTempPath();
        public (bool ok, string? path, string? reason) PickDirectory(string startDir, string title) => (true, startDir, null);
        public void ShowMainWindow(string path) { }
        public void FlushPendingFileOpens() { }
        public void CloseWizard() { }
    }

    private sealed class SetupHost : ISetupHost
    {
        public SetupStatus? LastStatus => null;
        public string Version => "1.0.0";
        public Task RetryStartupAsync() => Task.CompletedTask;
        public void OpenStartupLog() { }
        public void OpenExternalUrl(string url) { }
    }

    private static T Wait<T>(Task<T> task) => task.GetAwaiter().GetResult();

    private static JsonElement El(object value) => JsonSerializer.SerializeToElement(value, typeof(object), Json.Options);

    private static JsonElement Parse(string json) => JsonDocument.Parse(json).RootElement.Clone();

    private static string Home(TempHomeScope home) => home.Path("agent-toggles.json");

    private static void WithWorld(Action<TempHomeScope> body)
    {
        using (TestEnv.EnterGate())
        {
            using var home = new TempHomeScope("w4");
            var relPath = $@"Software\SigmaShakeDesktopTests\{Guid.NewGuid():N}";
            var baseKey = Registry.CurrentUser.CreateSubKey(relPath, writable: true);
            var savedHive = RegistryHive.CurrentUser;
            try
            {
                RegistryHive.CurrentUser = () => baseKey;
                body(home);
            }
            finally
            {
                RegistryHive.CurrentUser = savedHive;
                baseKey.Dispose();
                try { Registry.CurrentUser.DeleteSubKeyTree(relPath, throwOnMissingSubKey: false); } catch { }
            }
        }
    }

    [Fact]
    public void Terms_Record_SavesTheConsentAndSetsTheFlag()
    {
        WithWorld(home =>
        {
            var terms = new TermsSession();
            Assert.False(terms.Accepted);

            var (ok, error) = terms.Record(" 2026-06-13 ", new DateTimeOffset(2026, 10, 26, 1, 2, 3, TimeSpan.Zero));

            Assert.True(ok);
            Assert.Null(error);
            Assert.True(terms.Accepted);
            var saved = WizardState.Load();
            Assert.True(saved.TermsAccepted);
            Assert.Equal("2026-06-13", saved.TermsVersion);
            Assert.Equal("2026-10-26T01:02:03Z", saved.TermsAcceptedAt);
            var root = Parse(File.ReadAllText(home.Path("wizard.json")));
            Assert.True(root.GetProperty("termsAccepted").GetBoolean());
            Assert.Equal("2026-06-13", root.GetProperty("termsVersion").GetString());
            Assert.Equal("2026-10-26T01:02:03Z", root.GetProperty("termsAcceptedAt").GetString());
        });
    }

    [Theory]
    [InlineData(null)]
    [InlineData("")]
    [InlineData("   ")]
    [InlineData("2026\n06")]
    public void Terms_Record_RefusesABadVersion_AndKeepsTheFlagOff(string? version)
    {
        WithWorld(home =>
        {
            var terms = new TermsSession();
            var (ok, error) = terms.Record(version);

            Assert.False(ok);
            Assert.Equal(TermsSession.ErrBadVersion, error);
            Assert.False(terms.Accepted);
            Assert.False(File.Exists(home.Path("wizard.json")));
        });
    }

    [Fact]
    public void Terms_Record_RefusesAVersionOverTheContractLimit()
    {
        WithWorld(_ =>
        {
            var terms = new TermsSession();
            Assert.True(terms.Record(new string('v', TermsSession.MaxVersionLength)).Ok);
            var over = new TermsSession();
            Assert.False(over.Record(new string('v', TermsSession.MaxVersionLength + 1)).Ok);
            Assert.False(over.Accepted);
        });
    }

    [Fact]
    public void Terms_Record_FailsClosed_WhenTheFileCannotBeWritten()
    {
        WithWorld(home =>
        {
            Directory.CreateDirectory(home.Path("wizard.json"));
            var terms = new TermsSession();

            var (ok, error) = terms.Record("2026-06-13");

            Assert.False(ok);
            Assert.Equal(TermsSession.ErrNotSaved, error);
            Assert.False(terms.Accepted);
        });
    }

    [Fact]
    public void Terms_WizardState_KeepsTheConsentKeysAcrossLaterSaves_AndOmitsThemWhenUnset()
    {
        WithWorld(home =>
        {
            WizardState.Save(s => s.Profile = "developer");
            var before = Parse(File.ReadAllText(home.Path("wizard.json")));
            Assert.False(before.TryGetProperty("termsAccepted", out _));

            new TermsSession().Record("2026-06-13");
            WizardState.Save(s => s.Agent = "codex");
            var after = WizardState.Load();
            Assert.True(after.TermsAccepted);
            Assert.Equal("developer", after.Profile);
            Assert.Equal("codex", after.Agent);
        });
    }

    [Fact]
    public void SetTermsAccepted_Handler_SavesAndReportsTheCause()
    {
        WithWorld(home =>
        {
            var terms = new TermsSession();
            var reg = new Reg();
            new WizardRpcHandler(new WizardHost(), terms: terms).Register(reg);

            var ok = reg.Call("setTermsAccepted", "{\"version\":\"2026-06-13\"}");
            Assert.True(ok.GetProperty("ok").GetBoolean());
            Assert.False(ok.TryGetProperty("error", out _));
            Assert.True(terms.Accepted);

            var bad = new TermsSession();
            var badReg = new Reg();
            new WizardRpcHandler(new WizardHost(), terms: bad).Register(badReg);
            var refused = badReg.Call("setTermsAccepted", "{}");
            Assert.False(refused.GetProperty("ok").GetBoolean());
            Assert.Equal(TermsSession.ErrBadVersion, refused.GetProperty("error").GetString());
            Assert.False(bad.Accepted);
        });
    }

    [Fact]
    public void SsfwHost_SetTermsAccepted_CallsTheHandlerAndParsesTheContractResult()
    {
        WithWorld(_ =>
        {
            var reg = new Reg();
            new WizardRpcHandler(new WizardHost(), terms: new TermsSession()).Register(reg);
            var host = new SsfwHost(reg.Find);

            var ok = Wait(host.SetTermsAcceptedAsync(new SetTermsAcceptedParams("2026-06-13"), CancellationToken.None));
            Assert.True(ok.Ok);
            Assert.Null(ok.Error);

            var refused = Wait(host.SetTermsAcceptedAsync(new SetTermsAcceptedParams(" "), CancellationToken.None));
            Assert.False(refused.Ok);
            Assert.Equal(TermsSession.ErrBadVersion, refused.Error);
        });
    }

    [Fact]
    public void F42_RunInstall_WithoutAcceptTerms_RefusesNatively_AndStartsNoSsgProcess()
    {
        WithWorld(home =>
        {
            var calls = new List<string>();
            var savedHook = SsgCli.CaptureSplitHook;
            try
            {
                SsgCli.CaptureSplitHook = (ssg, args, cwd, label) =>
                {
                    calls.Add(string.Join(" ", args));
                    return Task.FromResult(new SsgCli.SplitCapture(0, "ok\n", "", null));
                };
                var reg = new Reg();
                new WizardRpcHandler(new WizardHost(), terms: new TermsSession()).Register(reg);
                var dir = JsonSerializer.Serialize(home.HomeDir);

                foreach (var body in new[]
                         {
                             "{\"projectDir\":" + dir + "}",
                             "{\"projectDir\":" + dir + ",\"acceptTerms\":false}",
                             "{\"projectDir\":" + dir + ",\"acceptTerms\":\"yes\"}",
                         })
                {
                    var result = reg.Call("runInstall", body);
                    Assert.False(result.GetProperty("ok").GetBoolean());
                    Assert.Equal("Apache-2.0 terms not accepted. Tick the checkbox and try again.", result.GetProperty("error").GetString());
                }

                Assert.Empty(calls);
                Assert.False(File.Exists(home.Path("wizard.json")));
            }
            finally
            {
                SsgCli.CaptureSplitHook = savedHook;
            }
        });
    }

    [Fact]
    public void F42_RunInstall_TheErrorTextIsTheTextOfTheLinuxShell()
    {
        Assert.Equal("Apache-2.0 terms not accepted. Tick the checkbox and try again.", TermsSession.ErrNotAccepted);
        Assert.Contains("apache-2.0 terms not accepted", TermsSession.ErrNotAccepted.ToLowerInvariant());
    }

    [Fact]
    public void F42_RunInstall_WithAcceptTerms_SavesTheConsentAndRunsSsgWithTheFlag_AndALaterCallNeedsNoFlag()
    {
        WithWorld(home =>
        {
            var calls = new List<string>();
            using var env = new EnvScope("SSG_BIN");
            var ssgBin = Path.Combine(home.HomeDir, "ssg.exe");
            File.WriteAllText(ssgBin, "stub");
            env.Set("SSG_BIN", ssgBin);
            var savedHook = SsgCli.CaptureSplitHook;
            try
            {
                SsgCli.CaptureSplitHook = (ssg, args, cwd, label) =>
                {
                    calls.Add(string.Join(" ", args));
                    return Task.FromResult(new SsgCli.SplitCapture(0, "ok\n", "", null));
                };
                var terms = new TermsSession();
                var reg = new Reg();
                new WizardRpcHandler(new WizardHost(), terms: terms).Register(reg);
                var dir = JsonSerializer.Serialize(home.HomeDir);

                var first = reg.Call("runInstall", "{\"projectDir\":" + dir + ",\"acceptTerms\":true}");
                Assert.True(first.GetProperty("ok").GetBoolean());
                Assert.True(terms.Accepted);
                Assert.True(WizardState.Load().TermsAccepted);
                Assert.Contains(calls, c => c.StartsWith("init", StringComparison.Ordinal) && c.Contains("--accept-terms"));

                calls.Clear();
                var second = reg.Call("runInstall", "{\"projectDir\":" + dir + "}");
                Assert.True(second.GetProperty("ok").GetBoolean());
                Assert.Contains(calls, c => c.Contains("--accept-terms"));
            }
            finally
            {
                SsgCli.CaptureSplitHook = savedHook;
            }
        });
    }

    [Fact]
    public void F42_RunInstall_WhenTheConsentCannotBeSaved_RefusesAndRunsNoSsg()
    {
        WithWorld(home =>
        {
            Directory.CreateDirectory(home.Path("wizard.json"));
            var calls = 0;
            var savedHook = SsgCli.CaptureSplitHook;
            try
            {
                SsgCli.CaptureSplitHook = (ssg, args, cwd, label) =>
                {
                    calls++;
                    return Task.FromResult(new SsgCli.SplitCapture(0, "ok\n", "", null));
                };
                var reg = new Reg();
                new WizardRpcHandler(new WizardHost(), terms: new TermsSession()).Register(reg);

                var result = reg.Call("runInstall", "{\"projectDir\":" + JsonSerializer.Serialize(home.HomeDir) + ",\"acceptTerms\":true}");

                Assert.False(result.GetProperty("ok").GetBoolean());
                Assert.Equal(TermsSession.ErrNotSaved, result.GetProperty("error").GetString());
                Assert.Equal(0, calls);
            }
            finally
            {
                SsgCli.CaptureSplitHook = savedHook;
            }
        });
    }

    [Fact]
    public void TermsSession_Shared_IsOneObjectPerRun()
    {
        Assert.Same(TermsSession.Shared, TermsSession.Shared);
    }

    [Fact]
    public void F33_ListHubRulesets_WithNoLicenseFile_RunsTheHandler_BecauseNoLicenseIsNeeded()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("f33");
            var ran = false;
            var reg = new Reg();
            reg.Register("listHubRulesets", _ => { ran = true; return Task.FromResult<object?>(new { ok = true, rulesets = Array.Empty<object>() }); });
            var gateway = new SsfwGateway(new SsfwHost(reg.Find), lane: SsfwLane.Direct, version: "t");

            var reply = Wait(gateway.DispatchAsync(
                "{\"v\":1,\"id\":\"r1\",\"method\":\"listHubRulesets\",\"params\":{}}",
                "wizard",
                "https://app.sigmashake.local/views/wizard/index.html"));

            var root = Parse(reply);
            Assert.True(root.GetProperty("ok").GetBoolean(), reply);
            Assert.True(ran);
        }
    }

    private static readonly AgentToggles.LockTiming FastLock =
        new(TimeSpan.FromMilliseconds(5), TimeSpan.FromMilliseconds(150), TimeSpan.FromHours(1));

    private static JsonElement Result(object value) => El(value);

    private static string TempToggles(out string dir)
    {
        dir = TestEnv.NewTempDir("toggles");
        return Path.Combine(dir, "agent-toggles.json");
    }

    [Fact]
    public void AgentToggles_Catalog_IsTheCatalogOfGov()
    {
        Assert.Equal(
            new[] { "PreToolUse", "PostToolUse", "UserPromptSubmit", "SessionStart", "PreCompact", "SessionEnd", "Stop", "SubagentStop" },
            AgentToggles.Hooks.Select(h => h.Id).ToArray());
        Assert.Equal("ssg-governance", Assert.Single(AgentToggles.Mcp).Id);
        Assert.Equal(
            new[] { "core", "fleet", "onboarding", "orch", "coder" },
            AgentToggles.Mcp[0].ToolGroups.Select(g => g.Id).ToArray());
        var roster = Roster().Select(m => m.Id).OrderBy(x => x).ToArray();
        Assert.Equal(roster, AgentToggles.HookApplicability.Keys.OrderBy(x => x).ToArray());
        Assert.Equal(roster, AgentToggles.McpApplicability.Keys.OrderBy(x => x).ToArray());
        Assert.DoesNotContain("SessionEnd", AgentToggles.HookApplicability["codex"]);
        Assert.Equal(new[] { "PreToolUse", "PostToolUse" }, AgentToggles.HookApplicability["grok"]);
        Assert.Equal(AgentToggles.Hooks.Select(h => h.Id).ToArray(), AgentToggles.HookApplicability["claude-code"]);
        var catalog = AgentToggles.Catalog();
        Assert.Equal(8, catalog.Hooks.Count);
        Assert.Equal(roster.Length, catalog.HookApplicability.Count);
    }

    private static IReadOnlyList<SigmaShake.Desktop.Models.AgentMetaRecord> Roster() => SigmaShake.Desktop.Models.AgentMeta.All;

    [Fact]
    public void AgentToggles_Get_NoFile_ResolvesTheDefaults()
    {
        var path = TempToggles(out var dir);
        try
        {
            var codex = Result(AgentToggles.Get("codex", path));
            Assert.True(codex.GetProperty("ok").GetBoolean());
            Assert.False(codex.GetProperty("fallbackUsed").GetBoolean());
            var hooks = codex.GetProperty("resolved").GetProperty("hooks");
            Assert.Equal(7, hooks.EnumerateObject().Count());
            Assert.False(hooks.TryGetProperty("SessionEnd", out _));
            var mcp = codex.GetProperty("resolved").GetProperty("mcp").GetProperty("ssg-governance");
            Assert.True(mcp.GetProperty("enabled").GetBoolean());
            Assert.Equal(new[] { "core" }, mcp.GetProperty("toolGroups").EnumerateArray().Select(x => x.GetString()).ToArray());
            Assert.Equal(1, codex.GetProperty("catalog").GetProperty("mcp").GetArrayLength());
            Assert.False(File.Exists(path));
        }
        finally { TestEnv.TryDeleteDir(dir); }
    }

    [Fact]
    public void AgentToggles_Get_UsesTheSavedValues_AndIgnoresAnIdThatIsNotApplicable()
    {
        var path = TempToggles(out var dir);
        try
        {
            File.WriteAllText(path, "{\"version\":1,\"agents\":{\"cursor\":{\"hooks\":{\"Stop\":false},\"mcp\":{\"ssg-governance\":{\"enabled\":false,\"toolGroups\":[\"core\",\"coder\"]}}}}}");

            var cursor = Result(AgentToggles.Get("cursor", path)).GetProperty("resolved");

            Assert.Empty(cursor.GetProperty("hooks").EnumerateObject());
            var mcp = cursor.GetProperty("mcp").GetProperty("ssg-governance");
            Assert.False(mcp.GetProperty("enabled").GetBoolean());
            Assert.Equal(new[] { "core", "coder" }, mcp.GetProperty("toolGroups").EnumerateArray().Select(x => x.GetString()).ToArray());
        }
        finally { TestEnv.TryDeleteDir(dir); }
    }

    [Fact]
    public void AgentToggles_Get_UnknownAgent_IsARefusal()
    {
        var result = Result(AgentToggles.Get("not-an-agent", "unused"));
        Assert.False(result.GetProperty("ok").GetBoolean());
        Assert.Contains("unknown agent id", result.GetProperty("error").GetString());
        Assert.False(Result(AgentToggles.Get(null!, "unused")).GetProperty("ok").GetBoolean());
    }

    [Theory]
    [InlineData("{ not json")]
    [InlineData("[1,2]")]
    [InlineData("{\"version\":2,\"agents\":{}}")]
    [InlineData("{\"agents\":{}}")]
    [InlineData("{\"version\":1,\"agents\":[]}")]
    public void AgentToggles_AFileThatCannotBeUsed_FallsBackOnRead_AndIsNeverOverwrittenOnWrite(string content)
    {
        var path = TempToggles(out var dir);
        try
        {
            File.WriteAllText(path, content);

            var get = Result(AgentToggles.Get("cursor", path));
            Assert.True(get.GetProperty("ok").GetBoolean());
            Assert.True(get.GetProperty("fallbackUsed").GetBoolean());
            Assert.True(get.GetProperty("resolved").GetProperty("mcp").GetProperty("ssg-governance").GetProperty("enabled").GetBoolean());

            var set = Result(AgentToggles.Set("cursor", Parse("{\"mcp\":{\"ssg-governance\":{\"enabled\":false}}}"), path, FastLock));
            Assert.False(set.GetProperty("ok").GetBoolean());
            Assert.NotEmpty(set.GetProperty("error").GetString()!);
            Assert.Equal(content, File.ReadAllText(path));
            Assert.False(File.Exists(path + ".lock"));
        }
        finally { TestEnv.TryDeleteDir(dir); }
    }

    [Fact]
    public void AgentToggles_Set_MergesKeyByKey_KeepsUnknownFields_AndOtherAgents()
    {
        var path = TempToggles(out var dir);
        try
        {
            File.WriteAllText(
                path,
                "{\"version\":1,\"futureKey\":{\"a\":1},\"agents\":{" +
                "\"cursor\":{\"note\":\"x\",\"mcp\":{\"ssg-governance\":{\"enabled\":true,\"extra\":5}}}," +
                "\"codex\":{\"hooks\":{\"Stop\":false}}}}");

            var result = Result(AgentToggles.Set(
                "cursor", Parse("{\"mcp\":{\"ssg-governance\":{\"toolGroups\":[\"core\",\"fleet\"]}}}"), path, FastLock));

            Assert.True(result.GetProperty("ok").GetBoolean());
            var saved = Parse(File.ReadAllText(path));
            Assert.Equal(1, saved.GetProperty("version").GetInt32());
            Assert.Equal(1, saved.GetProperty("futureKey").GetProperty("a").GetInt32());
            var cursor = saved.GetProperty("agents").GetProperty("cursor");
            Assert.Equal("x", cursor.GetProperty("note").GetString());
            var server = cursor.GetProperty("mcp").GetProperty("ssg-governance");
            Assert.True(server.GetProperty("enabled").GetBoolean());
            Assert.Equal(5, server.GetProperty("extra").GetInt32());
            Assert.Equal(new[] { "core", "fleet" }, server.GetProperty("toolGroups").EnumerateArray().Select(x => x.GetString()).ToArray());
            Assert.False(saved.GetProperty("agents").GetProperty("codex").GetProperty("hooks").GetProperty("Stop").GetBoolean());
            Assert.Equal(new[] { path }, Directory.GetFiles(dir));
        }
        finally { TestEnv.TryDeleteDir(dir); }
    }

    [Fact]
    public void AgentToggles_Set_HooksOverwriteOneKey_AndANewAgentGetsAnEntry()
    {
        var path = TempToggles(out var dir);
        try
        {
            Assert.True(Result(AgentToggles.Set("claude-code", Parse("{\"hooks\":{\"Stop\":false,\"PreToolUse\":true}}"), path, FastLock)).GetProperty("ok").GetBoolean());
            Assert.True(Result(AgentToggles.Set("claude-code", Parse("{\"hooks\":{\"Stop\":true}}"), path, FastLock)).GetProperty("ok").GetBoolean());

            var hooks = Parse(File.ReadAllText(path)).GetProperty("agents").GetProperty("claude-code").GetProperty("hooks");
            Assert.True(hooks.GetProperty("Stop").GetBoolean());
            Assert.True(hooks.GetProperty("PreToolUse").GetBoolean());
        }
        finally { TestEnv.TryDeleteDir(dir); }
    }

    [Theory]
    [InlineData("claude-code", "{\"hooks\":{\"NoSuchHook\":true}}", "unknown hook id")]
    [InlineData("cursor", "{\"hooks\":{\"Stop\":true}}", "is not applicable to agent")]
    [InlineData("codex", "{\"hooks\":{\"SessionEnd\":true}}", "is not applicable to agent")]
    [InlineData("cursor", "{\"mcp\":{\"nope\":{\"enabled\":true}}}", "unknown MCP server id")]
    [InlineData("claude-code", "{\"mcp\":{\"ssg-governance\":{\"enabled\":true}}}", "is not applicable to agent")]
    [InlineData("cursor", "{\"mcp\":{\"ssg-governance\":{\"toolGroups\":[\"core\",\"bogus\"]}}}", "unknown tool group")]
    [InlineData("cursor", "{\"mcp\":{\"ssg-governance\":{\"toolGroups\":[]}}}", "must keep at least one tool group")]
    [InlineData("cursor", "{\"mcp\":{\"ssg-governance\":{\"enabled\":true,\"toolGroups\":[]}}}", "must keep at least one tool group")]
    public void AgentToggles_Set_RefusesAChangeThatTheCatalogDoesNotAllow(string agent, string change, string fragment)
    {
        var path = TempToggles(out var dir);
        try
        {
            var result = Result(AgentToggles.Set(agent, Parse(change), path, FastLock));

            Assert.False(result.GetProperty("ok").GetBoolean());
            Assert.Contains(fragment, result.GetProperty("error").GetString());
            Assert.False(File.Exists(path));
        }
        finally { TestEnv.TryDeleteDir(dir); }
    }

    [Fact]
    public void AgentToggles_Set_ADisabledServerMayHaveNoToolGroups()
    {
        var path = TempToggles(out var dir);
        try
        {
            var result = Result(AgentToggles.Set(
                "cursor", Parse("{\"mcp\":{\"ssg-governance\":{\"enabled\":false,\"toolGroups\":[]}}}"), path, FastLock));
            Assert.True(result.GetProperty("ok").GetBoolean());
        }
        finally { TestEnv.TryDeleteDir(dir); }
    }

    [Fact]
    public void AgentToggles_Set_UnknownAgent_IsRefusedBeforeAnyFileWork()
    {
        var path = TempToggles(out var dir);
        try
        {
            var result = Result(AgentToggles.Set("ghost", Parse("{}"), path, FastLock));
            Assert.False(result.GetProperty("ok").GetBoolean());
            Assert.Contains("unknown agent id", result.GetProperty("error").GetString());
            Assert.False(File.Exists(path));
            Assert.False(File.Exists(path + ".lock"));
        }
        finally { TestEnv.TryDeleteDir(dir); }
    }

    [Fact]
    public void AgentToggles_Set_ValidatesTheMergedState_SoAHandEditedBadEntryFailsClosed()
    {
        var path = TempToggles(out var dir);
        try
        {
            var seed = "{\"version\":1,\"agents\":{\"cursor\":{\"mcp\":{\"ssg-governance\":{\"toolGroups\":[\"bogus\"]}}}}}";
            File.WriteAllText(path, seed);

            var result = Result(AgentToggles.Set("cursor", Parse("{\"mcp\":{\"ssg-governance\":{\"enabled\":true}}}"), path, FastLock));

            Assert.False(result.GetProperty("ok").GetBoolean());
            Assert.Contains("unknown tool group", result.GetProperty("error").GetString());
            Assert.Equal(seed, File.ReadAllText(path));
            Assert.False(File.Exists(path + ".lock"));
        }
        finally { TestEnv.TryDeleteDir(dir); }
    }

    [Theory]
    [InlineData("[]", "\"changes\" is not an object")]
    [InlineData("{\"hooks\":[]}", "\"hooks\" is not an object")]
    [InlineData("{\"hooks\":{\"Stop\":\"yes\"}}", "is not a boolean")]
    [InlineData("{\"mcp\":[]}", "\"mcp\" is not an object")]
    [InlineData("{\"mcp\":{\"ssg-governance\":1}}", "is not an object")]
    [InlineData("{\"mcp\":{\"ssg-governance\":{\"enabled\":\"x\"}}}", "\"enabled\" of")]
    [InlineData("{\"mcp\":{\"ssg-governance\":{\"toolGroups\":\"core\"}}}", "is not a list of text")]
    [InlineData("{\"mcp\":{\"ssg-governance\":{\"toolGroups\":[1]}}}", "is not a list of text")]
    public void AgentToggles_ParseChange_RefusesAWrongShapeWithTheCause(string json, string fragment)
    {
        var (change, error) = AgentToggles.ParseChange(Parse(json));
        Assert.Null(change);
        Assert.Contains(fragment, error);
    }

    [Fact]
    public void AgentToggles_ParseChange_AbsentOrNullChanges_AreAnEmptyChange()
    {
        Assert.Empty(AgentToggles.ParseChange(default).Change!);
        Assert.Empty(AgentToggles.ParseChange(Parse("null")).Change!);
        var (change, _) = AgentToggles.ParseChange(Parse("{\"hooks\":null,\"mcp\":null,\"other\":1}"));
        Assert.Empty(change!);
    }

    [Fact]
    public void AgentToggles_Lock_ABusyLockFailsInTimeWithTheCause_AndIsNotRemoved()
    {
        var path = TempToggles(out var dir);
        try
        {
            File.WriteAllText(path + ".lock", "pid:1 at:now\n");

            var result = Result(AgentToggles.Set("claude-code", Parse("{\"hooks\":{\"Stop\":false}}"), path, FastLock));

            Assert.False(result.GetProperty("ok").GetBoolean());
            Assert.Contains("could not take the lock", result.GetProperty("error").GetString());
            Assert.True(File.Exists(path + ".lock"));
            Assert.False(File.Exists(path));
        }
        finally { TestEnv.TryDeleteDir(dir); }
    }

    [Fact]
    public void AgentToggles_Lock_AStaleLockIsTakenOver_AndTheLockIsRemovedAfterTheWrite()
    {
        var path = TempToggles(out var dir);
        try
        {
            File.WriteAllText(path + ".lock", "pid:1 at:long ago\n");
            File.SetLastWriteTimeUtc(path + ".lock", DateTime.UtcNow.AddMinutes(-5));
            var timing = new AgentToggles.LockTiming(TimeSpan.FromMilliseconds(5), TimeSpan.FromMilliseconds(150), TimeSpan.FromSeconds(10));

            var result = Result(AgentToggles.Set("claude-code", Parse("{\"hooks\":{\"Stop\":false}}"), path, timing));

            Assert.True(result.GetProperty("ok").GetBoolean());
            Assert.False(File.Exists(path + ".lock"));
            Assert.True(File.Exists(path));
        }
        finally { TestEnv.TryDeleteDir(dir); }
    }

    [Fact]
    public void AgentToggles_Lock_AReleaseHappensWhenTheWorkThrows_AndTheLockFileHasTheProcessId()
    {
        var path = TempToggles(out var dir);
        try
        {
            string? content = null;
            Assert.Throws<InvalidOperationException>(() => AgentToggles.WithLock(path, FastLock, () =>
            {
                content = File.ReadAllText(path + ".lock");
                throw new InvalidOperationException("boom");
            }));

            Assert.StartsWith($"pid:{Environment.ProcessId} at:", content);
            Assert.False(File.Exists(path + ".lock"));
        }
        finally { TestEnv.TryDeleteDir(dir); }
    }

    [Fact]
    public void AgentToggles_Lock_TwoWritersNeverLoseAnUpdate()
    {
        var path = TempToggles(out var dir);
        try
        {
            var timing = new AgentToggles.LockTiming(TimeSpan.FromMilliseconds(2), TimeSpan.FromSeconds(4), TimeSpan.FromHours(1));
            var hooks = new[] { "PreToolUse", "PostToolUse", "UserPromptSubmit", "SessionStart", "PreCompact", "SessionEnd", "Stop", "SubagentStop" };
            Parallel.ForEach(hooks, hook =>
            {
                var result = Result(AgentToggles.Set("claude-code", Parse("{\"hooks\":{\"" + hook + "\":false}}"), path, timing));
                Assert.True(result.GetProperty("ok").GetBoolean(), result.ToString());
            });

            var saved = Parse(File.ReadAllText(path)).GetProperty("agents").GetProperty("claude-code").GetProperty("hooks");
            Assert.Equal(hooks.Length, saved.EnumerateObject().Count());
            Assert.All(saved.EnumerateObject(), h => Assert.False(h.Value.GetBoolean()));
        }
        finally { TestEnv.TryDeleteDir(dir); }
    }

    [Fact]
    public void AgentToggles_Lock_AFileThatIsGone_IsNeverStale_SoNoWriterDeletesTheLockOfAnother()
    {
        var dir = TestEnv.NewTempDir("toggles-stale");
        try
        {
            var lockPath = Path.Combine(dir, "agent-toggles.json.lock");
            Assert.False(AgentToggles.IsStale(lockPath, TimeSpan.FromHours(1)));
            File.WriteAllText(lockPath, "pid:1\n");
            Assert.False(AgentToggles.IsStale(lockPath, TimeSpan.FromHours(1)));
            File.SetLastWriteTimeUtc(lockPath, DateTime.UtcNow - TimeSpan.FromHours(2));
            Assert.True(AgentToggles.IsStale(lockPath, TimeSpan.FromHours(1)));
        }
        finally { TestEnv.TryDeleteDir(dir); }
    }

    [Fact]
    public void AgentToggles_Load_AFileThatCannotBeRead_IsReportedWithThePath()
    {
        var dir = TestEnv.NewTempDir("toggles-read");
        try
        {
            var path = Path.Combine(dir, "agent-toggles.json");
            Directory.CreateDirectory(path);
            var ex = Assert.Throws<AgentTogglesFileException>(() => AgentToggles.Load(path));
            Assert.Contains(path, ex.Message);
        }
        finally { TestEnv.TryDeleteDir(dir); }
    }

    [Fact]
    public void AgentToggles_FilePath_IsInTheSigmashakeHome()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("toggles-home");
            Assert.Equal(Home(home), AgentToggles.FilePath());
        }
    }

    [Fact]
    public void AgentToggles_Handlers_RunThroughTheRegistrar_AndTheContractParamsReshapeToMaps()
    {
        WithWorld(home =>
        {
            var reg = new Reg();
            new WizardRpcHandler(new WizardHost(), terms: new TermsSession()).Register(reg);
            var host = new SsfwHost(reg.Find);

            var set = Wait(host.SetAgentTogglesAsync(
                new SetAgentTogglesParams(
                    "claude-code",
                    new SetAgentTogglesParamsChanges(Hooks: new[] { new SetAgentTogglesParamsChangesHooksItem(false, "Stop") })),
                CancellationToken.None));
            Assert.True(set.Ok);

            var get = Wait(host.GetAgentTogglesAsync(new GetAgentTogglesParams("claude-code"), CancellationToken.None));
            Assert.True(get.Ok);
            Assert.False(get.FallbackUsed);
            Assert.Equal(8, get.Catalog!.Hooks.Count);
            Assert.False(get.Resolved!.Hooks.Single(h => h.Id == "Stop").Enabled);

            var server = Wait(host.SetAgentTogglesAsync(
                new SetAgentTogglesParams(
                    "cursor",
                    new SetAgentTogglesParamsChanges(Mcp: new[] { new SetAgentTogglesParamsChangesMcpItem("ssg-governance", false, new[] { "core", "orch" }) })),
                CancellationToken.None));
            Assert.True(server.Ok);
            var cursor = Wait(host.GetAgentTogglesAsync(new GetAgentTogglesParams("cursor"), CancellationToken.None));
            var mcp = Assert.Single(cursor.Resolved!.Mcp);
            Assert.False(mcp.Enabled);
            Assert.Equal(new[] { "core", "orch" }, mcp.ToolGroups);

            var refused = Wait(host.SetAgentTogglesAsync(
                new SetAgentTogglesParams(
                    "claude-code",
                    new SetAgentTogglesParamsChanges(Hooks: new[] { new SetAgentTogglesParamsChangesHooksItem(true, "claude-code-hook") })),
                CancellationToken.None));
            Assert.False(refused.Ok);
            Assert.Contains("unknown hook id", refused.Error);
        });
    }

    [Fact]
    public void AgentToggles_ReshapeParams_ListsBecomeMaps_AndOtherShapesPassThrough()
    {
        var reshaped = SsfwHost.ReshapeAgentTogglesParams(Parse(
            "{\"agentId\":\"cursor\",\"changes\":{\"hooks\":[{\"id\":\"Stop\",\"enabled\":false},{\"enabled\":true}],\"mcp\":[{\"id\":\"ssg-governance\",\"enabled\":false,\"toolGroups\":[\"core\"]},5]}}"));

        Assert.False(reshaped.GetProperty("changes").GetProperty("hooks").GetProperty("Stop").GetBoolean());
        Assert.Single(reshaped.GetProperty("changes").GetProperty("hooks").EnumerateObject());
        var server = reshaped.GetProperty("changes").GetProperty("mcp").GetProperty("ssg-governance");
        Assert.False(server.GetProperty("enabled").GetBoolean());
        Assert.False(server.TryGetProperty("id", out _));

        var plain = Parse("{\"agentId\":\"cursor\"}");
        Assert.Equal(plain.GetRawText(), SsfwHost.ReshapeAgentTogglesParams(plain).GetRawText());
        Assert.Equal(Parse("[1]").GetRawText(), SsfwHost.ReshapeAgentTogglesParams(Parse("[1]")).GetRawText());
        var maps = Parse("{\"agentId\":\"c\",\"changes\":{\"hooks\":{\"Stop\":true}}}");
        Assert.True(SsfwHost.ReshapeAgentTogglesParams(maps).GetProperty("changes").GetProperty("hooks").GetProperty("Stop").GetBoolean());
    }

    [Theory]
    [InlineData("/", true)]
    [InlineData("/plugins/workspace/", true)]
    [InlineData("http://127.0.0.1:5599/", true)]
    [InlineData("http://127.0.0.1:5600/rules?x=1", true)]
    [InlineData("", false)]
    [InlineData(null, false)]
    [InlineData("//evil.example/x", false)]
    [InlineData("/\\evil.example", false)]
    [InlineData("/a b", false)]
    [InlineData("/a\tb", false)]
    [InlineData("/a\nb", false)]
    [InlineData("http://127.0.0.1/", false)]
    [InlineData("https://127.0.0.1:5599/", false)]
    [InlineData("http://localhost:5599/", false)]
    [InlineData("http://user@127.0.0.1:5599/", false)]
    [InlineData("javascript:alert(1)", false)]
    [InlineData("ftp://127.0.0.1:21/", false)]
    [InlineData("plugins", false)]
    public void PendingNavigation_IsAcceptable_OnlyAnInAppPathOrALoopbackDashboardUrl(string? url, bool want)
    {
        Assert.Equal(want, PendingNavigation.IsAcceptable(url));
    }

    [Fact]
    public void PendingNavigation_TheLimitIsTheContractLimit()
    {
        Assert.True(PendingNavigation.IsAcceptable("/" + new string('a', PendingNavigation.MaxLength - 1)));
        Assert.False(PendingNavigation.IsAcceptable("/" + new string('a', PendingNavigation.MaxLength)));
    }

    [Fact]
    public void PendingNavigation_QueueTakeOnce_ReplacesAnEarlierUrl_AndKeepsItOnARefusal()
    {
        var queue = new PendingNavigation();
        Assert.Equal("", queue.Take());

        Assert.True(queue.Queue("/a"));
        Assert.True(queue.Queue("/b"));
        Assert.False(queue.Queue("//evil.example"));
        Assert.Equal("/b", queue.Take());
        Assert.Equal("", queue.Take());
    }

    [Fact]
    public void PendingNavigation_Handler_ReturnsTheUrlOnce_ThroughTheHostAdapter()
    {
        var queue = new PendingNavigation();
        var reg = new Reg();
        new SetupRpcHandler(new SetupHost(), queue).Register(reg);
        var host = new SsfwHost(reg.Find);

        Assert.Equal("", Wait(host.GetPendingNavigationAsync(new GetPendingNavigationParams(), CancellationToken.None)).Url);

        queue.Queue("http://127.0.0.1:5599/");
        Assert.Equal("http://127.0.0.1:5599/", Wait(host.GetPendingNavigationAsync(new GetPendingNavigationParams(), CancellationToken.None)).Url);
        Assert.Equal("", Wait(host.GetPendingNavigationAsync(new GetPendingNavigationParams(), CancellationToken.None)).Url);
    }

    [Fact]
    public void PendingNavigation_TheDefaultHandlerHasItsOwnEmptyQueue()
    {
        var reg = new Reg();
        new SetupRpcHandler(new SetupHost()).Register(reg);
        Assert.Equal("", reg.Call("getPendingNavigation").GetProperty("url").GetString());
    }

    [Theory]
    [InlineData("QUJD", "ABC")]
    [InlineData("QQ==", "A")]
    [InlineData("", "")]
    public void Blob_Decode_AcceptsStrictBase64(string text, string want)
    {
        Assert.Equal(want, Encoding.UTF8.GetString(BlobDownload.Decode(text)!));
    }

    [Theory]
    [InlineData("QQ")]
    [InlineData("Q Q==")]
    [InlineData("QUJD\n")]
    [InlineData("@@@@")]
    [InlineData("QUJ")]
    [InlineData("QUJD=")]
    public void Blob_Decode_RefusesWhatIsNotStrictBase64(string text)
    {
        Assert.Null(BlobDownload.Decode(text));
    }

    [Fact]
    public void Blob_Save_AsksForThePath_WithACleanName_ThenWritesTheBytesThere()
    {
        var dir = TestEnv.NewTempDir("blob");
        try
        {
            string? asked = null;
            var target = Path.Combine(dir, "out.bin");
            File.WriteAllText(target, "old content");
            var blob = new BlobDownload(name => { asked = name; return (true, target, null); });

            var path = blob.Save("..\\..\\evil:name.txt", Convert.ToBase64String(new byte[] { 1, 2, 3, 250 }));

            Assert.Equal(target, path);
            Assert.Equal("evilname.txt", asked);
            Assert.Equal(new byte[] { 1, 2, 3, 250 }, File.ReadAllBytes(target));
            Assert.Equal(new[] { target }, Directory.GetFiles(dir));
        }
        finally { TestEnv.TryDeleteDir(dir); }
    }

    [Fact]
    public void Blob_Save_ACancelIsAnEmptyPath_NotAnError_AndWritesNothing()
    {
        var wrote = false;
        var blob = new BlobDownload(_ => (false, null, "cancelled"), (_, _) => wrote = true);

        Assert.Equal("", blob.Save("a.txt", "QUJD"));
        Assert.False(wrote);

        Assert.Equal("", new BlobDownload(_ => (true, null, null), (_, _) => wrote = true).Save("a.txt", "QUJD"));
        Assert.False(wrote);
    }

    [Fact]
    public void Blob_Save_RefusesTooLargeAndBadContent_BeforeTheDialog()
    {
        var asked = false;
        var blob = new BlobDownload(_ => { asked = true; return (true, "x", null); }, (_, _) => { });

        var big = Assert.Throws<InvalidOperationException>(() => blob.Save("a", new string('A', BlobDownload.MaxBase64Length + 1)));
        Assert.Contains("too large", big.Message);
        var bad = Assert.Throws<InvalidOperationException>(() => blob.Save("a", "not base64!"));
        Assert.Contains("not valid base64", bad.Message);
        Assert.False(asked);

        Assert.Equal("x", blob.Save("a", new string('A', BlobDownload.MaxBase64Length)));
    }

    [Fact]
    public void Blob_Save_ADialogFailureAndAWriteFailureThrow_WithoutALeakOfThePath()
    {
        var failedDialog = new BlobDownload(_ => (false, null, "COM error 0x80004005"), (_, _) => { });
        var dialogEx = Assert.Throws<InvalidOperationException>(() => failedDialog.Save("a", "QUJD"));
        Assert.DoesNotContain("0x80004005", dialogEx.Message);

        var dir = TestEnv.NewTempDir("blob-fail");
        try
        {
            var missing = Path.Combine(dir, "no-such-folder", "out.bin");
            var failedWrite = new BlobDownload(_ => (true, missing, null));
            var writeEx = Assert.Throws<InvalidOperationException>(() => failedWrite.Save("a", "QUJD"));
            Assert.Equal("saveBlobDownload: the file could not be written", writeEx.Message);
            Assert.DoesNotContain(dir, writeEx.Message);
        }
        finally { TestEnv.TryDeleteDir(dir); }
    }

    [Fact]
    public void Blob_DashboardBridge_ServesTheMethodThroughTheHostAdapter()
    {
        var dir = TestEnv.NewTempDir("blob-bridge");
        try
        {
            var target = Path.Combine(dir, "report.csv");
            var bridge = new DashboardBridge(_ => true, blob: new BlobDownload(_ => (true, target, null)));
            var host = new SsfwHost(bridge.Lookup);

            var result = Wait(host.SaveBlobDownloadAsync(
                new SaveBlobDownloadParams(Convert.ToBase64String(Encoding.UTF8.GetBytes("a,b\n1,2\n")), "report.csv"),
                CancellationToken.None));

            Assert.Equal(target, result.Path);
            Assert.Equal("a,b\n1,2\n", File.ReadAllText(target));

            var cancel = new DashboardBridge(_ => true, blob: new BlobDownload(_ => (false, null, "cancelled")));
            Assert.Equal(
                "",
                Wait(new SsfwHost(cancel.Lookup).SaveBlobDownloadAsync(new SaveBlobDownloadParams("QUJD", "a"), CancellationToken.None)).Path);
        }
        finally { TestEnv.TryDeleteDir(dir); }
    }

    [Fact]
    public void HostInfo_ReturnsTheLiveGlassState_WithTheFieldsOfTheInjectedGlobal()
    {
        var bridge = new DashboardBridge(_ => true, hostInfo: () => new DesktopHostInfo("windows", true, false, 0.65));
        var host = new SsfwHost(bridge.Lookup);

        var info = Wait(host.DesktopHostInfoAsync(new DesktopHostInfoParams(), CancellationToken.None));

        Assert.Equal("windows", info.Platform);
        Assert.True(info.Glass);
        Assert.False(info.ReduceTransparency);
        Assert.Equal(0.65, info.Opacity);
    }

    [Fact]
    public void HostInfo_ClampsAnOpacityOutOfRange_AndTheDefaultIsAnOpaqueWindow()
    {
        var wild = new DashboardBridge(_ => true, hostInfo: () => new DesktopHostInfo("windows", true, true, 7.0));
        Assert.Equal(1.0, Wait(new SsfwHost(wild.Lookup).DesktopHostInfoAsync(new DesktopHostInfoParams(), CancellationToken.None)).Opacity);

        var plain = new DashboardBridge(_ => true);
        var info = Wait(new SsfwHost(plain.Lookup).DesktopHostInfoAsync(new DesktopHostInfoParams(), CancellationToken.None));
        Assert.Equal("windows", info.Platform);
        Assert.False(info.Glass);
        Assert.Equal(1.0, info.Opacity);
    }

    [Fact]
    public void HostInfo_TheBridgeServesOnlyTheMethodsOfTheMainWindow()
    {
        var bridge = new DashboardBridge(_ => true);
        Assert.NotNull(bridge.Lookup("desktopHostInfo"));
        Assert.NotNull(bridge.Lookup("saveBlobDownload"));
        Assert.NotNull(bridge.Lookup("setWindowOpacity"));
        Assert.Null(bridge.Lookup("runInstall"));
        Assert.Null(bridge.Lookup("setTermsAccepted"));
        Assert.Null(bridge.Lookup("getPendingNavigation"));
    }

    private static List<TrayButton> Buttons(bool storeLane) =>
        Menus.BuildTrayMenu(new TrayMenuState("1.0.0", null, true, StoreLane: storeLane, GpuAccelEnabled: true, WindowOpacity: 1.0))
            .OfType<TrayButton>().ToList();

    [Fact]
    public void Tray_DirectLane_HasTheRollbackRowAfterViewLogs_AndQuitAndStopAfterQuit()
    {
        var rows = Buttons(storeLane: false);

        var rollback = Assert.Single(rows, b => b.Action == "rollback");
        Assert.Equal("Roll Back to Previous Version...", rollback.Label);
        Assert.Equal(rows.FindIndex(b => b.Action == "logs") + 1, rows.IndexOf(rollback));

        var quit = rows.FindIndex(b => b.Action == "quit");
        var stop = Assert.Single(rows, b => b.Action == "quit-and-stop");
        Assert.Equal("Quit and Stop SSG", stop.Label);
        Assert.Equal(quit + 1, rows.IndexOf(stop));
        Assert.Equal(rows.Count - 1, rows.IndexOf(stop));
        Assert.All(new[] { rollback, stop }, b => Assert.True(b.Enabled));
        Assert.All(new[] { rollback.Label, stop.Label }, label => Assert.All(label, c => Assert.True(c < 128)));
    }

    [Fact]
    public void Tray_StoreLane_HasNoRollbackAndNoQuitAndStop_AndNoSubscriptionAccountOrDeleteRows()
    {
        var rows = Buttons(storeLane: true);

        Assert.DoesNotContain(rows, b => b.Action == "rollback");
        Assert.DoesNotContain(rows, b => b.Action == "quit-and-stop");
        Assert.DoesNotContain(rows, b => b.Action == "account");
        Assert.DoesNotContain(rows, b => b.Action == "delete-account");
        Assert.DoesNotContain(rows, b => b.Action == "license");
    }

    [Fact]
    public void Tray_EveryRowActionOfBothLanes_IsAKnownAction()
    {
        foreach (var lane in new[] { false, true })
        {
            foreach (var row in Buttons(lane).Where(b => b.Action is not null))
            {
                Assert.Contains(row.Action!, Menus.KnownActions);
            }
        }
    }

    private static RollbackResult Result(RollbackOutcome outcome, string message = "m", string previous = "1.0.0") =>
        new(outcome, message, new RollbackState(previous, @"C:\x\SigmaShakeDesktop.prev", "now"));

    private sealed class FlowProbe
    {
        public int Checks, Performs, Confirms;
        public readonly List<(string Text, bool Warning)> Shown = new();
        public RollbackResult CheckResult = Result(RollbackOutcome.WouldRestore);
        public RollbackResult PerformResult = Result(RollbackOutcome.Restored);
        public bool Answer = true;

        public bool Run(bool packaged) => RollbackFlow.Run(
            packaged,
            "1.0.9",
            () => { Checks++; return CheckResult; },
            () => { Performs++; return PerformResult; },
            (title, text) => { Confirms++; Assert.Equal(RollbackFlow.Title, title); Assert.Contains("1.0.9", text); return Answer; },
            (text, warning) => Shown.Add((text, warning)));
    }

    [Fact]
    public void RollbackFlow_StoreLane_ShowsTheStoreTextAndTouchesNothing()
    {
        var probe = new FlowProbe();
        Assert.False(probe.Run(packaged: true));
        Assert.Equal(0, probe.Checks);
        Assert.Equal(0, probe.Performs);
        var shown = Assert.Single(probe.Shown);
        Assert.Equal(RollbackFlow.StoreText, shown.Text);
        Assert.False(shown.Warning);
    }

    [Theory]
    [InlineData(RollbackOutcome.NoRollbackPoint)]
    [InlineData(RollbackOutcome.PrevBinaryMissing)]
    [InlineData(RollbackOutcome.StoreManaged)]
    [InlineData(RollbackOutcome.Failed)]
    public void RollbackFlow_ARefusedCheck_ShowsOneWarning_AsksNothing_AndChangesNothing(RollbackOutcome outcome)
    {
        var probe = new FlowProbe { CheckResult = Result(outcome, "no rollback point") };
        Assert.False(probe.Run(packaged: false));
        Assert.Equal(0, probe.Confirms);
        Assert.Equal(0, probe.Performs);
        var shown = Assert.Single(probe.Shown);
        Assert.True(shown.Warning);
        Assert.StartsWith(RollbackFlow.FailedPrefix, shown.Text);
        Assert.Contains("no rollback point", shown.Text);
    }

    [Fact]
    public void RollbackFlow_ACancelChangesNothing()
    {
        var probe = new FlowProbe { Answer = false };
        Assert.False(probe.Run(packaged: false));
        Assert.Equal(1, probe.Confirms);
        Assert.Equal(0, probe.Performs);
        Assert.Empty(probe.Shown);
    }

    [Fact]
    public void RollbackFlow_AFailedRestore_ShowsTheCause_AndDoesNotQuit()
    {
        var probe = new FlowProbe { PerformResult = Result(RollbackOutcome.Failed, "rollback failed: access denied") };
        Assert.False(probe.Run(packaged: false));
        Assert.Equal(1, probe.Performs);
        var shown = Assert.Single(probe.Shown);
        Assert.True(shown.Warning);
        Assert.Contains("access denied", shown.Text);
    }

    [Fact]
    public void RollbackFlow_ARestore_AsksOnce_ShowsTheDoneText_AndReturnsTrueSoTheAppQuits()
    {
        var probe = new FlowProbe { CheckResult = Result(RollbackOutcome.WouldRestore, previous: "1.0.8"), PerformResult = Result(RollbackOutcome.Restored, previous: "1.0.8") };
        Assert.True(probe.Run(packaged: false));
        Assert.Equal(1, probe.Checks);
        Assert.Equal(1, probe.Confirms);
        Assert.Equal(1, probe.Performs);
        var shown = Assert.Single(probe.Shown);
        Assert.False(shown.Warning);
        Assert.Equal(RollbackFlow.DoneText("1.0.8"), shown.Text);
        Assert.Contains("1.0.8", RollbackFlow.ConfirmText("1.0.8", "1.0.9"));
    }

    [Fact]
    public void RollbackFlow_TheRealUpdaterPath_RefusesAnInstallWithNoRollbackPoint()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("rollback-flow");
            var shown = new List<string>();
            var restored = RollbackFlow.Run(
                packaged: false,
                "1.0.9",
                () => Rollback.Check("1.0.9", false),
                () => Rollback.Perform("C:\\nowhere\\x.exe", "1.0.9", false),
                (_, _) => throw new InvalidOperationException("must not ask"),
                (text, _) => shown.Add(text));

            Assert.False(restored);
            Assert.Single(shown);
            Assert.Contains("nothing to roll back to", shown[0]);
        }
    }

    private static Process StartLongChild()
    {
        var psi = new ProcessStartInfo
        {
            FileName = "cmd.exe",
            Arguments = "/c ping -n 60 127.0.0.1 >NUL",
            UseShellExecute = false,
            CreateNoWindow = true,
        };
        return Process.Start(psi)!;
    }

    private static void KillQuietly(Process? p)
    {
        try { if (p is { HasExited: false }) p.Kill(entireProcessTree: true); } catch { }
        try { p?.Dispose(); } catch { }
    }

    [Fact]
    public void StopOwned_NullAndAdoptedHandles_DoNothing_AndReportFalse()
    {
        var manager = new DaemonManager();
        var asked = false;
        manager.RequestGracefulShutdown = (_, _) => { asked = true; return Task.FromResult(true); };

        Assert.False(Wait(manager.StopOwnedAsync(null, TimeSpan.FromMilliseconds(10))));
        Assert.False(Wait(manager.StopOwnedAsync(new DaemonHandles(null, null, 5599, true), TimeSpan.FromMilliseconds(10))));
        Assert.False(asked);
    }

    [Fact]
    public void StopOwned_AcceptedRequest_WaitsForTheServe_ThenEndsTheDaemonToo()
    {
        var serve = StartLongChild();
        var daemon = StartLongChild();
        try
        {
            var manager = new DaemonManager();
            var ports = new List<int>();
            string? operation = null;
            manager.RequestGracefulShutdown = (port, id) =>
            {
                ports.Add(port);
                operation = id;
                serve.Kill();
                return Task.FromResult(true);
            };
            var waited = new List<TimeSpan>();
            manager.WaitForExit = (p, wait) => { waited.Add(wait); return p.WaitForExit(5000); };

            var stopped = Wait(manager.StopOwnedAsync(new DaemonHandles(daemon, serve, 5601, false), TimeSpan.FromSeconds(3)));

            Assert.True(stopped);
            Assert.Equal(new[] { 5601 }, ports);
            Assert.StartsWith("desktop-windows-quit-and-stop-", operation);
            Assert.Equal(new[] { TimeSpan.FromSeconds(3) }, waited);
            Assert.True(serve.WaitForExit(5000));
            Assert.True(daemon.WaitForExit(5000));
        }
        finally
        {
            KillQuietly(serve);
            KillQuietly(daemon);
        }
    }

    [Fact]
    public void StopOwned_ARejectedRequest_KillsTheServeDirectly_WithoutAWait()
    {
        var serve = StartLongChild();
        try
        {
            var manager = new DaemonManager();
            manager.RequestGracefulShutdown = (_, _) => Task.FromResult(false);
            manager.WaitForExit = (_, _) => throw new InvalidOperationException("must not wait for a serve that refused");

            var stopped = Wait(manager.StopOwnedAsync(new DaemonHandles(null, serve, 5599, false), TimeSpan.FromSeconds(3)));

            Assert.True(stopped);
            Assert.True(serve.WaitForExit(5000));
        }
        finally { KillQuietly(serve); }
    }

    [Fact]
    public void StopOwned_AServeThatDidNotExit_IsKilledAfterTheWait()
    {
        var serve = StartLongChild();
        try
        {
            var manager = new DaemonManager();
            manager.RequestGracefulShutdown = (_, _) => Task.FromResult(true);
            manager.WaitForExit = (_, _) => false;

            Assert.True(Wait(manager.StopOwnedAsync(new DaemonHandles(null, serve, 5599, false), TimeSpan.FromMilliseconds(10))));
            Assert.True(serve.WaitForExit(5000));
        }
        finally { KillQuietly(serve); }
    }

    [Fact]
    public void StopOwned_AServeThatHasExitedAlready_IsNotAsked()
    {
        var serve = StartLongChild();
        try
        {
            serve.Kill();
            Assert.True(serve.WaitForExit(5000));
            var manager = new DaemonManager();
            manager.RequestGracefulShutdown = (_, _) => throw new InvalidOperationException("must not ask");

            Assert.True(Wait(manager.StopOwnedAsync(new DaemonHandles(null, serve, 5599, false), TimeSpan.FromMilliseconds(10))));
        }
        finally { KillQuietly(serve); }
    }

    [Fact]
    public void StopOwned_TheDefaultWait_ReturnsTrueWhenTheProcessIsGone()
    {
        var gone = StartLongChild();
        try
        {
            gone.Kill();
            Assert.True(gone.WaitForExit(5000));
            Assert.True(new DaemonManager().WaitForExit(gone, TimeSpan.FromMilliseconds(10)));

            var alive = StartLongChild();
            try
            {
                Assert.False(new DaemonManager().WaitForExit(alive, TimeSpan.FromMilliseconds(30)));
            }
            finally { KillQuietly(alive); }

            using var never = new Process();
            Assert.True(new DaemonManager().WaitForExit(never, TimeSpan.FromMilliseconds(10)));
        }
        finally { KillQuietly(gone); }
    }

    [Fact]
    public void ShutdownSignals_TheFirstSourceRunsTheCallbackOnce_ALaterSourceDoesNothing()
    {
        var seen = new List<string>();
        var signals = new ShutdownSignals(seen.Add);

        Assert.True(signals.Handle("sigint"));
        Assert.False(signals.Handle("session-end"));
        Assert.False(signals.Handle("sigterm"));

        Assert.Equal(new[] { "sigint" }, seen);
    }

    [Fact]
    public void ShutdownSignals_ASignalCancelsTheDefaultKill_SoTheGracefulPathRunsFirst()
    {
        var seen = new List<string>();
        var signals = new ShutdownSignals(seen.Add);
        var context = new PosixSignalContext(PosixSignal.SIGTERM);
        Assert.False(context.Cancel);

        signals.OnSignal(context, ShutdownSignals.SourceTerminate);

        Assert.True(context.Cancel);
        Assert.Equal(new[] { "sigterm" }, seen);
    }

    [Fact]
    public void ShutdownSignals_TheSessionEndEventRunsTheSameCallback()
    {
        var seen = new List<string>();
        var signals = new ShutdownSignals(seen.Add);

        signals.OnSessionEnded(null, new SessionEndedEventArgs(SessionEndReasons.SystemShutdown));

        Assert.Equal(new[] { "session-end" }, seen);
    }

    [Fact]
    public void ShutdownSignals_ACallbackThatThrows_DoesNotEscape_AndStillCountsAsFired()
    {
        var calls = 0;
        var signals = new ShutdownSignals(_ => { calls++; throw new InvalidOperationException("boom"); });

        Assert.True(signals.Handle("sigint"));
        Assert.False(signals.Handle("sigint"));
        Assert.Equal(1, calls);
    }

    [Fact]
    public void ShutdownSignals_Install_RegistersTheStopSignals_AndDisposeIsSafeTwice()
    {
        var signals = ShutdownSignals.Install(_ => { });
        signals.Dispose();
        signals.Dispose();

        Assert.Contains(ShutdownSignals.Signals, s => s.Signal == PosixSignal.SIGINT && s.Source == ShutdownSignals.SourceInterrupt);
        Assert.Contains(ShutdownSignals.Signals, s => s.Signal == PosixSignal.SIGTERM && s.Source == ShutdownSignals.SourceTerminate);
        Assert.Equal(ShutdownSignals.Signals.Length, ShutdownSignals.Signals.Select(s => s.Source).Distinct().Count());
    }

    private sealed class FakeRegistration : IDisposable
    {
        public bool Disposed;
        public void Dispose() => Disposed = true;
    }

    [Fact]
    public void ShutdownSignals_Install_EverySignalCallbackRunsTheShutdownOnce_AndDisposeUndoesTheWiring()
    {
        var seen = new List<string>();
        var callbacks = new Dictionary<PosixSignal, Action<PosixSignalContext>>();
        var registrations = new List<FakeRegistration>();
        SessionEndedEventHandler? subscribed = null;
        SessionEndedEventHandler? unsubscribed = null;

        var signals = ShutdownSignals.Install(
            seen.Add,
            (signal, callback) =>
            {
                callbacks[signal] = callback;
                var registration = new FakeRegistration();
                registrations.Add(registration);
                return registration;
            },
            handler => subscribed = handler,
            handler => unsubscribed = handler);

        Assert.Equal(ShutdownSignals.Signals.Select(s => s.Signal).OrderBy(s => s), callbacks.Keys.OrderBy(s => s));
        Assert.NotNull(subscribed);

        var context = new PosixSignalContext(PosixSignal.SIGHUP);
        callbacks[PosixSignal.SIGHUP](context);
        callbacks[PosixSignal.SIGINT](new PosixSignalContext(PosixSignal.SIGINT));
        subscribed!(null, new SessionEndedEventArgs(SessionEndReasons.Logoff));

        Assert.True(context.Cancel);
        Assert.Equal(new[] { "sighup" }, seen);

        signals.Dispose();
        Assert.All(registrations, r => Assert.True(r.Disposed));
        Assert.Equal(subscribed, unsubscribed);
    }

    [Fact]
    public void ShutdownSignals_Install_ASignalThatTheRuntimeRefuses_IsSkipped_AndTheOthersStay()
    {
        var registered = new List<PosixSignal>();
        var signals = ShutdownSignals.Install(
            _ => { },
            (signal, _) =>
            {
                if (signal == PosixSignal.SIGHUP) throw new PlatformNotSupportedException("no SIGHUP");
                if (signal == PosixSignal.SIGQUIT) throw new ArgumentException("no SIGQUIT");
                registered.Add(signal);
                return new FakeRegistration();
            },
            _ => { },
            _ => { });

        Assert.Equal(
            new[] { PosixSignal.SIGINT, PosixSignal.SIGTERM }.ToHashSet(),
            registered.ToHashSet());
        signals.Dispose();
    }

    [Fact]
    public void ShutdownSignals_Install_ASessionEventThatCannotBeHooked_IsLogged_AndDisposeDoesNotUnhook()
    {
        var unhooked = false;
        var signals = ShutdownSignals.Install(
            _ => { },
            (_, _) => new FakeRegistration(),
            _ => throw new InvalidOperationException("no session events"),
            _ => unhooked = true);

        signals.Dispose();

        Assert.False(unhooked);
    }

    private static readonly (string Kind, bool FromDashboard, string Decision)[] SafeMatrix =
    {
        ("Notifications", true, "Allow"), ("Notifications", false, "Default"),
        ("Microphone", true, "Default"), ("Microphone", false, "Default"),
        ("Camera", true, "Default"), ("Camera", false, "Default"),
        ("Geolocation", true, "Default"), ("Geolocation", false, "Default"),
        ("ClipboardRead", true, "Default"), ("ClipboardRead", false, "Default"),
    };

    private static ParitySelfCheck.Facts Facts(
        bool packaged = false,
        string? manifest = null,
        bool entry = false,
        bool? consent = null,
        string? error = null,
        (string Kind, bool FromDashboard, string Decision)[]? matrix = null) =>
        new("SigmaShakeDesktop.exe", "9.9.9", packaged, manifest, entry, consent, error, matrix ?? SafeMatrix);

    private static string Manifest(params string[] capabilities) =>
        "<Package xmlns=\"http://schemas.microsoft.com/appx/manifest/foundation/windows10\" " +
        "xmlns:rescap=\"http://schemas.microsoft.com/appx/manifest/foundation/windows10/restrictedcapabilities\">" +
        "<Capabilities>" +
        string.Concat(capabilities.Select(c => c == "runFullTrust" || c.StartsWith("broad", StringComparison.Ordinal) || c.StartsWith("allow", StringComparison.Ordinal)
            ? $"<rescap:Capability Name=\"{c}\" />"
            : $"<Capability Name=\"{c}\" />")) +
        "</Capabilities></Package>";

    [Fact]
    public void ParitySelfCheck_Document_HasTheShapeOfTheLinuxAndMacShells()
    {
        var doc = Parse(ParitySelfCheck.Document(Facts()));

        Assert.Equal("1", doc.GetProperty("schemaVersion").GetString());
        Assert.Equal("SigmaShakeDesktop.exe", doc.GetProperty("binary").GetProperty("name").GetString());
        Assert.Equal("9.9.9", doc.GetProperty("binary").GetProperty("version").GetString());
        Assert.Equal("windows", doc.GetProperty("binary").GetProperty("os").GetString());
        Assert.False(doc.GetProperty("runtime").GetProperty("packaged").GetBoolean());
        Assert.Equal("direct", doc.GetProperty("runtime").GetProperty("lane").GetString());
        Assert.Equal(
            ParitySelfCheck.RowIds.OrderBy(x => x).ToArray(),
            doc.GetProperty("rows").EnumerateObject().Select(r => r.Name).OrderBy(x => x).ToArray());
        Assert.Equal(
            new[]
            {
                "store-account-deletion-path", "store-autolaunch-consent", "store-privacy-permissions-purpose",
                "store-sandbox-minimal-entitlements", "store-self-contained-no-remote-code",
            },
            ParitySelfCheck.RowIds.OrderBy(x => x).ToArray());
        Assert.DoesNotContain("store-purchase-compliance", ParitySelfCheck.RowIds);
        Assert.DoesNotContain("store-iap-upgrade-discoverable", ParitySelfCheck.RowIds);
        Assert.False(doc.GetProperty("rows").TryGetProperty("store-purchase-compliance", out _));
        Assert.False(doc.GetProperty("rows").TryGetProperty("store-iap-upgrade-discoverable", out _));
        foreach (var row in doc.GetProperty("rows").EnumerateObject())
        {
            Assert.Contains(row.Value.GetProperty("status").GetString(), new[] { "pass", "partial", "fail", "unknown" });
            Assert.NotEmpty(row.Value.GetProperty("evidence").GetString()!);
        }

        Assert.Contains("store-pro-entitlement-unlimited-evals is not in this payload", doc.GetProperty("note").GetString());
        Assert.True(Parse(ParitySelfCheck.Document(Facts(packaged: true))).GetProperty("runtime").GetProperty("packaged").GetBoolean());
        Assert.Equal("msix", Parse(ParitySelfCheck.Document(Facts(packaged: true))).GetProperty("runtime").GetProperty("lane").GetString());
    }

    [Fact]
    public void ParitySelfCheck_TheHonestRows_ReportWhatTheCodeObserves()
    {
        var rows = ParitySelfCheck.Rows(Facts());

        Assert.Equal("pass", rows["store-self-contained-no-remote-code"].Status);
        Assert.Contains("127.0.0.1", rows["store-self-contained-no-remote-code"].Evidence);
        Assert.Equal("unknown", rows["store-sandbox-minimal-entitlements"].Status);
        Assert.Equal("pass", rows["store-autolaunch-consent"].Status);
        Assert.Equal("partial", rows["store-privacy-permissions-purpose"].Status);
        Assert.Equal("pass", rows["store-account-deletion-path"].Status);
    }

    [Fact]
    public void ParitySelfCheck_SelfContained_NamesTheLaneOfTheUpdater()
    {
        Assert.Contains("Ed25519", ParitySelfCheck.RowSelfContained(Facts(packaged: false)).Evidence);
        Assert.Contains("the updater does not run", ParitySelfCheck.RowSelfContained(Facts(packaged: true)).Evidence);
    }

    [Fact]
    public void ParitySelfCheck_Sandbox_ReadsTheManifestOfAPackage()
    {
        Assert.Equal("unknown", ParitySelfCheck.RowSandbox(Facts(packaged: false, manifest: Manifest("runFullTrust"))).Status);
        Assert.Equal("unknown", ParitySelfCheck.RowSandbox(Facts(packaged: true, manifest: null)).Status);
        Assert.Equal("unknown", ParitySelfCheck.RowSandbox(Facts(packaged: true, manifest: "  ")).Status);
        Assert.Equal("unknown", ParitySelfCheck.RowSandbox(Facts(packaged: true, manifest: "<Package><Capabilities>")).Status);
        var forbidden = ParitySelfCheck.RowSandbox(Facts(packaged: true, manifest: Manifest("runFullTrust", "broadFileSystemAccess")));
        Assert.Equal("fail", forbidden.Status);
        Assert.Contains("broadFileSystemAccess", forbidden.Evidence);
        var full = ParitySelfCheck.RowSandbox(Facts(packaged: true, manifest: Manifest("runFullTrust", "internetClient")));
        Assert.Equal("partial", full.Status);
        Assert.Contains("runFullTrust", full.Evidence);
        Assert.Contains("not an AppContainer sandbox", full.Evidence);
        Assert.Equal("pass", ParitySelfCheck.RowSandbox(Facts(packaged: true, manifest: Manifest("internetClient"))).Status);
        Assert.Contains("none", ParitySelfCheck.RowSandbox(Facts(packaged: true, manifest: Manifest())).Evidence);
    }

    [Fact]
    public void ParitySelfCheck_Autolaunch_NeverPassesWithAnEntryThatHasNoConsent()
    {
        Assert.Equal("pass", ParitySelfCheck.RowAutolaunch(Facts(entry: false, consent: null)).Status);
        Assert.Equal("pass", ParitySelfCheck.RowAutolaunch(Facts(entry: true, consent: true)).Status);
        Assert.Equal("pass", ParitySelfCheck.RowAutolaunch(Facts(entry: false, consent: false)).Status);
        var fail = ParitySelfCheck.RowAutolaunch(Facts(entry: true, consent: null));
        Assert.Equal("fail", fail.Status);
        Assert.Contains("no recorded consent", fail.Evidence);
        Assert.Equal("fail", ParitySelfCheck.RowAutolaunch(Facts(entry: true, consent: false)).Status);
        Assert.Equal("unknown", ParitySelfCheck.RowAutolaunch(Facts(error: "registry locked")).Status);
    }

    [Fact]
    public void ParitySelfCheck_Privacy_FailsOnAnUnsafeAllow_AndNamesTheObservedDecisions()
    {
        var unsafeCamera = SafeMatrix.Select(m => m.Kind == "Camera" && m.FromDashboard ? (m.Kind, m.FromDashboard, "Allow") : m).ToArray();
        var camera = ParitySelfCheck.RowPrivacy(Facts(matrix: unsafeCamera));
        Assert.Equal("fail", camera.Status);
        Assert.Contains("Camera from the dashboard", camera.Evidence);

        var unsafeForeign = SafeMatrix.Select(m => m.Kind == "Notifications" && !m.FromDashboard ? (m.Kind, m.FromDashboard, "Allow") : m).ToArray();
        var foreign = ParitySelfCheck.RowPrivacy(Facts(matrix: unsafeForeign));
        Assert.Equal("fail", foreign.Status);
        Assert.Contains("a foreign origin", foreign.Evidence);

        var ok = ParitySelfCheck.RowPrivacy(Facts());
        Assert.Equal("partial", ok.Status);
        Assert.Contains("Notifications=Allow", ok.Evidence);
        Assert.Contains("NOT observed", ok.Evidence);

        var mic = SafeMatrix.Select(m => m.Kind == "Microphone" && m.FromDashboard ? (m.Kind, m.FromDashboard, "Allow") : m).ToArray();
        Assert.Equal("partial", ParitySelfCheck.RowPrivacy(Facts(matrix: mic)).Status);
    }

    [Fact]
    public void ParitySelfCheck_LiveFacts_ComeFromTheRealPolicy_AndThePolicyIsSafe()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("selfcheck-live");
            var facts = ParitySelfCheck.Live(
                "C:\\x\\Tool.exe",
                autostart: () => new AutostartStatus(false, null, "test", null, "hermetic"));

            Assert.Equal("Tool.exe", facts.BinaryName);
            Assert.Equal(AppInfo.Version, facts.Version);
            Assert.False(facts.Packaged);
            Assert.Null(facts.ManifestXml);
            Assert.Equal(10, facts.PermissionMatrix.Count);
            Assert.Contains(facts.PermissionMatrix, m => m.Kind == "Notifications" && m.FromDashboard && m.Decision == "Allow");
            Assert.DoesNotContain(facts.PermissionMatrix, m => !m.FromDashboard && m.Decision == "Allow");
            var rows = ParitySelfCheck.Rows(facts);
            Assert.DoesNotContain(rows, r => r.Value.Status == "fail");
        }
    }

    [Fact]
    public void ParitySelfCheck_LiveFacts_InAPackage_ReadTheManifestFile_AndAMissingFileGivesNone()
    {
        var dir = TestEnv.NewTempDir("selfcheck-manifest");
        try
        {
            var path = Path.Combine(dir, "AppxManifest.xml");
            File.WriteAllText(path, Manifest("runFullTrust"));
            var enabled = new AutostartStatus(true, true, "hkcu-run", null, "present");

            var facts = ParitySelfCheck.Live("C:\\x\\Tool.exe", packaged: true, manifestPath: path, autostart: () => enabled);

            Assert.True(facts.Packaged);
            Assert.Equal(Manifest("runFullTrust"), facts.ManifestXml);
            Assert.True(facts.AutostartEntry);
            Assert.True(facts.AutostartConsent);
            Assert.Null(facts.AutostartError);
            Assert.Equal("partial", ParitySelfCheck.Rows(facts)["store-sandbox-minimal-entitlements"].Status);

            var missing = ParitySelfCheck.Live("C:\\x\\Tool.exe", packaged: true, manifestPath: Path.Combine(dir, "none.xml"), autostart: () => enabled);
            Assert.Null(missing.ManifestXml);
            Assert.Equal("unknown", ParitySelfCheck.Rows(missing)["store-sandbox-minimal-entitlements"].Status);

            Assert.Null(ParitySelfCheck.Live("C:\\x\\Tool.exe", packaged: false, manifestPath: path, autostart: () => enabled).ManifestXml);
        }
        finally { TestEnv.TryDeleteDir(dir); }
    }

    [Fact]
    public void ParitySelfCheck_LiveFacts_AnAutostartReadThatThrows_IsKeptAsTheCause()
    {
        var facts = ParitySelfCheck.Live("C:\\x\\Tool.exe", packaged: false, autostart: () => throw new IOException("registry locked"));

        Assert.Equal("registry locked", facts.AutostartError);
        Assert.False(facts.AutostartEntry);
        Assert.Equal("unknown", ParitySelfCheck.Rows(facts)["store-autolaunch-consent"].Status);
    }

    [Fact]
    public void ParitySelfCheck_Run_WritesOneJsonDocument_AndExitsZero()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("selfcheck-run");
            var output = new StringWriter();
            var error = new StringWriter();

            var code = ParitySelfCheck.Run(output, error, argv0: "C:\\x\\SigmaShakeDesktop.exe");

            Assert.Equal(0, code);
            Assert.Equal("", error.ToString());
            var doc = Parse(output.ToString());
            Assert.Equal("1", doc.GetProperty("schemaVersion").GetString());
            Assert.Equal("SigmaShakeDesktop.exe", doc.GetProperty("binary").GetProperty("name").GetString());
            Assert.Equal(7, doc.GetProperty("rows").EnumerateObject().Count());
        }
    }

    [Fact]
    public void ParitySelfCheck_Run_WhenTheFactsFail_WritesAnAllUnknownDocument_AndExitsOne()
    {
        var output = new StringWriter();
        var error = new StringWriter();

        var code = ParitySelfCheck.Run(output, error, _ => throw new InvalidOperationException("no registry"), "C:\\x\\Tool.exe");

        Assert.Equal(1, code);
        Assert.Contains("parity self check failed: no registry", error.ToString());
        var doc = Parse(output.ToString());
        Assert.Equal("Tool.exe", doc.GetProperty("binary").GetProperty("name").GetString());
        Assert.All(doc.GetProperty("rows").EnumerateObject(), r => Assert.Equal("unknown", r.Value.GetProperty("status").GetString()));
        Assert.Contains("InvalidOperationException", doc.GetProperty("rows").GetProperty("store-autolaunch-consent").GetProperty("evidence").GetString());
    }

    [Fact]
    public void ParitySelfCheck_Run_AWriterThatThrowsOnTheFirstWrite_StillWritesTheFallback()
    {
        var output = new FailOnceWriter();
        var error = new StringWriter();

        var code = ParitySelfCheck.Run(output, error, _ => Facts(), "C:\\x\\Tool.exe");

        Assert.Equal(1, code);
        Assert.Contains("closed", error.ToString());
        Assert.Contains("\"unknown\"", output.Written.ToString());
    }

    private sealed class FailOnceWriter : TextWriter
    {
        private bool _failed;
        public readonly StringBuilder Written = new();
        public override Encoding Encoding => Encoding.UTF8;

        public override void WriteLine(string? value)
        {
            if (!_failed)
            {
                _failed = true;
                throw new IOException("closed");
            }

            Written.AppendLine(value);
        }
    }

    [Fact]
    public void ParitySelfCheck_TheFlag_IsHandledHeadless_AndTheJsonSwitchIsAccepted()
    {
        lock (TestEnv.EnvGate)
        {
            using var home = new TempHomeScope("selfcheck-flag");
            var savedOut = Console.Out;
            var captured = new StringWriter();
            try
            {
                Console.SetOut(captured);
                var handled = Program.TryHandleHeadless(new[] { "--version", "--PARITY-selfcheck", "--json" }, out var exitCode);

                Assert.True(handled);
                Assert.Equal(0, exitCode);
                var doc = Parse(captured.ToString());
                Assert.Equal("1", doc.GetProperty("schemaVersion").GetString());
                Assert.False(captured.ToString().Contains("\"command\"", StringComparison.Ordinal));
            }
            finally
            {
                Console.SetOut(savedOut);
            }
        }
    }

    [Fact]
    public void ParitySelfCheck_TheFlagLiteral_IsTheLiteralThatGovLooksFor()
    {
        Assert.Equal("--parity-selfcheck", ParitySelfCheck.Flag);
    }

    [Fact]
    public void WizardState_AnOldFile_RoundTripsWithoutAddingConsentKeys()
    {
        WithWorld(home =>
        {
            File.WriteAllText(home.Path("wizard.json"), "{\"profile\":\"operator\",\"agent\":\"codex\",\"authCompleted\":true,\"setupCompleted\":true}");

            WizardState.Save(s => s.Agent = "cursor");

            var root = Parse(File.ReadAllText(home.Path("wizard.json")));
            Assert.Equal(
                new[] { "agent", "authCompleted", "profile", "setupCompleted" },
                root.EnumerateObject().Select(p => p.Name).OrderBy(n => n, StringComparer.Ordinal).ToArray());
        });
    }

    [Fact]
    public void WizardState_ConsentWrittenByAnotherShell_IsReadAndKept()
    {
        WithWorld(home =>
        {
            File.WriteAllText(
                home.Path("wizard.json"),
                "{\"profile\":null,\"setupCompleted\":false,\"termsAccepted\":true,\"termsVersion\":\"2026-06-13\",\"termsAcceptedAt\":\"2026-10-01T00:00:00Z\"}");

            var loaded = WizardState.Load();
            Assert.True(loaded.TermsAccepted);
            Assert.Equal("2026-06-13", loaded.TermsVersion);
            Assert.Equal("2026-10-01T00:00:00Z", loaded.TermsAcceptedAt);

            WizardState.Save(s => s.Profile = "solo");
            Assert.Equal("2026-10-01T00:00:00Z", WizardState.Load().TermsAcceptedAt);
        });
    }
}
