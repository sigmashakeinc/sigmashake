using System;
using System.Collections.Generic;
using System.Diagnostics;
using System.Text.Json;
using SigmaShake.Desktop.Core;
using SigmaShake.Desktop.Daemon;
using SigmaShake.Desktop.Rpc;
using Xunit;

namespace SigmaShake.Desktop.Tests;

public sealed class MiscTypesTests
{

    [Fact]
    public void Json_Options_AreCamelCase()
    {
        Assert.Same(JsonNamingPolicy.CamelCase, Json.Options.PropertyNamingPolicy);
    }

    [Fact]
    public void Json_Options_AreCaseInsensitive()
    {
        Assert.True(Json.Options.PropertyNameCaseInsensitive);
    }

    [Fact]
    public void Json_Options_OmitNullProperties()
    {
        Assert.Equal(
            System.Text.Json.Serialization.JsonIgnoreCondition.WhenWritingNull,
            Json.Options.DefaultIgnoreCondition);
    }

    [Fact]
    public void SetupStatus_Default_HasEmptyStatusAndNullOptionals()
    {
        var s = new SetupStatus();

        Assert.Equal("", s.Status);
        Assert.Null(s.Stage);
        Assert.Null(s.Message);
        Assert.Null(s.Percent);
        Assert.Null(s.Bytes);
        Assert.Null(s.Total);
    }

    [Fact]
    public void SetupStatus_Serialize_IsCamelCase()
    {
        var s = new SetupStatus
        {
            Status = "downloading-ssg",
            Stage = "ssg-not-found",
            Message = "fetching",
            Percent = 42,
            Bytes = 100L,
            Total = 200L,
        };

        var json = JsonSerializer.Serialize(s, Json.Options);
        using var doc = JsonDocument.Parse(json);
        var root = doc.RootElement;

        Assert.Equal("downloading-ssg", root.GetProperty("status").GetString());
        Assert.Equal("ssg-not-found", root.GetProperty("stage").GetString());
        Assert.Equal("fetching", root.GetProperty("message").GetString());
        Assert.Equal(42, root.GetProperty("percent").GetInt32());
        Assert.Equal(100L, root.GetProperty("bytes").GetInt64());
        Assert.Equal(200L, root.GetProperty("total").GetInt64());

        Assert.False(root.TryGetProperty("Status", out _));
    }

    [Fact]
    public void SetupStatus_Serialize_OmitsNullOptionals()
    {
        var s = new SetupStatus { Status = "ready" };

        var json = JsonSerializer.Serialize(s, Json.Options);
        using var doc = JsonDocument.Parse(json);
        var root = doc.RootElement;

        Assert.Equal("ready", root.GetProperty("status").GetString());
        Assert.False(root.TryGetProperty("stage", out _));
        Assert.False(root.TryGetProperty("message", out _));
        Assert.False(root.TryGetProperty("percent", out _));
        Assert.False(root.TryGetProperty("bytes", out _));
        Assert.False(root.TryGetProperty("total", out _));
    }

    [Fact]
    public void SetupStatus_RoundTrips()
    {
        var s = new SetupStatus
        {
            Status = "error",
            Stage = "daemon-spawn-failed",
            Message = "boom",
            Percent = 7,
            Bytes = 5L,
            Total = 9L,
        };

        var json = JsonSerializer.Serialize(s, Json.Options);
        var back = JsonSerializer.Deserialize<SetupStatus>(json, Json.Options);

        Assert.NotNull(back);
        Assert.Equal("error", back!.Status);
        Assert.Equal("daemon-spawn-failed", back.Stage);
        Assert.Equal("boom", back.Message);
        Assert.Equal(7, back.Percent);
        Assert.Equal(5L, back.Bytes);
        Assert.Equal(9L, back.Total);
    }

    [Fact]
    public void SetupStatus_CaseInsensitiveDeserialize_AcceptsPascalCase()
    {
        const string json = "{\"Status\":\"ready\",\"Percent\":99}";
        var back = JsonSerializer.Deserialize<SetupStatus>(json, Json.Options);

        Assert.NotNull(back);
        Assert.Equal("ready", back!.Status);
        Assert.Equal(99, back.Percent);
    }

    [Fact]
    public void WizardStateDto_Default_IsEmptyIncomplete()
    {
        var w = new WizardStateDto();

        Assert.Null(w.Profile);
        Assert.Null(w.Agent);
        Assert.Null(w.AuthCompleted);
        Assert.False(w.SetupCompleted);
    }

    [Fact]
    public void WizardStateDto_Serialize_IsCamelCase_AndOmitsNulls()
    {
        var w = new WizardStateDto
        {
            Profile = "developer",
            Agent = null,
            AuthCompleted = true,
            SetupCompleted = true,
        };

        var json = JsonSerializer.Serialize(w, Json.Options);
        using var doc = JsonDocument.Parse(json);
        var root = doc.RootElement;

        Assert.Equal("developer", root.GetProperty("profile").GetString());
        Assert.True(root.GetProperty("authCompleted").GetBoolean());
        Assert.True(root.GetProperty("setupCompleted").GetBoolean());
        Assert.False(root.TryGetProperty("agent", out _));
        Assert.False(root.TryGetProperty("Profile", out _));
    }

    [Fact]
    public void WizardStateDto_RoundTrips()
    {
        var w = new WizardStateDto
        {
            Profile = "operator",
            Agent = "cursor",
            AuthCompleted = false,
            SetupCompleted = true,
        };

        var json = JsonSerializer.Serialize(w, Json.Options);
        var back = JsonSerializer.Deserialize<WizardStateDto>(json, Json.Options);

        Assert.NotNull(back);
        Assert.Equal("operator", back!.Profile);
        Assert.Equal("cursor", back.Agent);
        Assert.False(back.AuthCompleted);
        Assert.True(back.SetupCompleted);
    }

    [Fact]
    public void AgentMetaDto_Default_HasEmptyStringsAndFalseFlags()
    {
        var a = new AgentMetaDto();

        Assert.Equal("", a.Id);
        Assert.Equal("", a.DisplayName);
        Assert.Equal("", a.Vendor);
        Assert.Equal("", a.Tagline);
        Assert.Equal("", a.Accent);
        Assert.Equal("", a.Glyph);
        Assert.Null(a.Recommended);
        Assert.False(a.Detected);
        Assert.False(a.Healthy);
    }

    [Fact]
    public void AgentMetaDto_Serialize_IsCamelCase_AndRoundTrips()
    {
        var a = new AgentMetaDto
        {
            Id = "claude-code",
            DisplayName = "Claude Code",
            Vendor = "Anthropic",
            Tagline = "agentic CLI",
            Accent = "#cc785c",
            Glyph = "CC",
            Recommended = true,
            Detected = true,
            Healthy = false,
        };

        var json = JsonSerializer.Serialize(a, Json.Options);
        using var doc = JsonDocument.Parse(json);
        var root = doc.RootElement;

        Assert.Equal("claude-code", root.GetProperty("id").GetString());
        Assert.Equal("Claude Code", root.GetProperty("displayName").GetString());
        Assert.Equal("Anthropic", root.GetProperty("vendor").GetString());
        Assert.Equal("agentic CLI", root.GetProperty("tagline").GetString());
        Assert.Equal("#cc785c", root.GetProperty("accent").GetString());
        Assert.Equal("CC", root.GetProperty("glyph").GetString());
        Assert.True(root.GetProperty("recommended").GetBoolean());
        Assert.True(root.GetProperty("detected").GetBoolean());
        Assert.False(root.GetProperty("healthy").GetBoolean());

        var back = JsonSerializer.Deserialize<AgentMetaDto>(json, Json.Options);
        Assert.NotNull(back);
        Assert.Equal("claude-code", back!.Id);
        Assert.Equal("Claude Code", back.DisplayName);
        Assert.True(back.Recommended);
        Assert.True(back.Detected);
        Assert.False(back.Healthy);
    }

    [Fact]
    public void AgentMetaDto_NullRecommended_IsOmittedOnSerialize()
    {
        var a = new AgentMetaDto { Id = "x", Recommended = null };

        var json = JsonSerializer.Serialize(a, Json.Options);
        using var doc = JsonDocument.Parse(json);

        Assert.False(doc.RootElement.TryGetProperty("recommended", out _));
    }

    [Fact]
    public void HubRulesetDto_Default_HasEmptyTechnologiesList()
    {
        var h = new HubRulesetDto();

        Assert.Equal("", h.Id);
        Assert.Equal("", h.Title);
        Assert.Equal("", h.Author);
        Assert.NotNull(h.Technologies);
        Assert.Empty(h.Technologies);
        Assert.Equal(0, h.RuleCount);
        Assert.Equal(0, h.DownloadCount);
    }

    [Fact]
    public void HubRulesetDto_Serialize_IsCamelCase_AndRoundTrips()
    {
        var h = new HubRulesetDto
        {
            Id = "react-strict",
            Title = "React Strict",
            Author = "sigma",
            Technologies = new List<string> { "react", "typescript" },
            RuleCount = 12,
            DownloadCount = 345,
        };

        var json = JsonSerializer.Serialize(h, Json.Options);
        using var doc = JsonDocument.Parse(json);
        var root = doc.RootElement;

        Assert.Equal("react-strict", root.GetProperty("id").GetString());
        Assert.Equal("React Strict", root.GetProperty("title").GetString());
        Assert.Equal("sigma", root.GetProperty("author").GetString());
        Assert.Equal(2, root.GetProperty("technologies").GetArrayLength());
        Assert.Equal(12, root.GetProperty("ruleCount").GetInt32());
        Assert.Equal(345, root.GetProperty("downloadCount").GetInt32());

        var back = JsonSerializer.Deserialize<HubRulesetDto>(json, Json.Options);
        Assert.NotNull(back);
        Assert.Equal("react-strict", back!.Id);
        Assert.Equal(new[] { "react", "typescript" }, back.Technologies);
        Assert.Equal(12, back.RuleCount);
        Assert.Equal(345, back.DownloadCount);
    }

    [Fact]
    public void WizardDiffLine_Serialize_IsCamelCase()
    {
        var d = new WizardDiffLine { Kind = "add", Text = "hello", LineNumber = 3 };

        var json = JsonSerializer.Serialize(d, Json.Options);
        using var doc = JsonDocument.Parse(json);
        var root = doc.RootElement;

        Assert.Equal("add", root.GetProperty("kind").GetString());
        Assert.Equal("hello", root.GetProperty("text").GetString());
        Assert.Equal(3, root.GetProperty("lineNumber").GetInt32());
    }

    [Fact]
    public void WizardFileDiff_Default_HasEmptyHunks()
    {
        var f = new WizardFileDiff();

        Assert.Equal("", f.Path);
        Assert.Equal("", f.Kind);
        Assert.Equal(0, f.Added);
        Assert.Equal(0, f.Removed);
        Assert.False(f.Unchanged);
        Assert.NotNull(f.Hunks);
        Assert.Empty(f.Hunks);
    }

    [Fact]
    public void WizardFileDiff_Serialize_IncludesHunks()
    {
        var f = new WizardFileDiff
        {
            Path = "CLAUDE.md",
            Kind = "modify",
            Added = 2,
            Removed = 1,
            Unchanged = false,
            Hunks = new List<WizardDiffLine>
            {
                new() { Kind = "add", Text = "x", LineNumber = 1 },
            },
        };

        var json = JsonSerializer.Serialize(f, Json.Options);
        using var doc = JsonDocument.Parse(json);
        var root = doc.RootElement;

        Assert.Equal("CLAUDE.md", root.GetProperty("path").GetString());
        Assert.Equal("modify", root.GetProperty("kind").GetString());
        Assert.Equal(2, root.GetProperty("added").GetInt32());
        Assert.Equal(1, root.GetProperty("removed").GetInt32());
        Assert.Equal(1, root.GetProperty("hunks").GetArrayLength());
    }

    [Fact]
    public void WizardPlanFileOp_Default_AndNullableOptionalsOmitted()
    {
        var op = new WizardPlanFileOp();

        Assert.Equal("", op.Path);
        Assert.Equal("", op.Kind);
        Assert.Equal("", op.Summary);
        Assert.Equal("", op.Detail);
        Assert.Equal("", op.Revert);
        Assert.Null(op.ContentSample);
        Assert.Null(op.PredictedDiff);

        var json = JsonSerializer.Serialize(op, Json.Options);
        using var doc = JsonDocument.Parse(json);
        var root = doc.RootElement;
        Assert.False(root.TryGetProperty("contentSample", out _));
        Assert.False(root.TryGetProperty("predictedDiff", out _));
    }

    [Fact]
    public void WizardPlanFileOp_WithNestedDiff_Serializes()
    {
        var op = new WizardPlanFileOp
        {
            Path = ".gitignore",
            Kind = "create",
            Summary = "create",
            Detail = "writes file",
            Revert = "rm",
            ContentSample = "node_modules/",
            PredictedDiff = new WizardFileDiff { Path = ".gitignore", Kind = "create" },
        };

        var json = JsonSerializer.Serialize(op, Json.Options);
        using var doc = JsonDocument.Parse(json);
        var root = doc.RootElement;

        Assert.Equal("node_modules/", root.GetProperty("contentSample").GetString());
        Assert.Equal(
            ".gitignore",
            root.GetProperty("predictedDiff").GetProperty("path").GetString());
    }

    [Fact]
    public void WizardPlanAdapterTouch_Serialize_IsCamelCase()
    {
        var t = new WizardPlanAdapterTouch { Path = "p", Kind = "modify", Existed = true };

        var json = JsonSerializer.Serialize(t, Json.Options);
        using var doc = JsonDocument.Parse(json);
        var root = doc.RootElement;

        Assert.Equal("p", root.GetProperty("path").GetString());
        Assert.Equal("modify", root.GetProperty("kind").GetString());
        Assert.True(root.GetProperty("existed").GetBoolean());
    }

    [Fact]
    public void WizardPlanAdapterOp_Default_AndWithTouchedPaths()
    {
        var op = new WizardPlanAdapterOp();
        Assert.Equal("", op.Name);
        Assert.Equal("", op.Summary);
        Assert.NotNull(op.Touches);
        Assert.Empty(op.Touches);
        Assert.Equal("", op.Revert);
        Assert.Null(op.TouchedPaths);

        op.Name = "claude";
        op.Touches = new List<string> { "a", "b" };
        op.TouchedPaths = new List<WizardPlanAdapterTouch>
        {
            new() { Path = "a", Kind = "create", Existed = false },
        };

        var json = JsonSerializer.Serialize(op, Json.Options);
        using var doc = JsonDocument.Parse(json);
        var root = doc.RootElement;

        Assert.Equal("claude", root.GetProperty("name").GetString());
        Assert.Equal(2, root.GetProperty("touches").GetArrayLength());
        Assert.Equal(1, root.GetProperty("touchedPaths").GetArrayLength());
    }

    [Fact]
    public void WizardSmartDetection_Default_AndSerialize()
    {
        var s = new WizardSmartDetection();
        Assert.False(s.Enabled);
        Assert.NotNull(s.Rulesets);
        Assert.Empty(s.Rulesets);
        Assert.Equal("", s.Summary);

        s.Enabled = true;
        s.Rulesets = new List<string> { "react" };
        s.Summary = "detected react";

        var json = JsonSerializer.Serialize(s, Json.Options);
        using var doc = JsonDocument.Parse(json);
        var root = doc.RootElement;
        Assert.True(root.GetProperty("enabled").GetBoolean());
        Assert.Equal(1, root.GetProperty("rulesets").GetArrayLength());
        Assert.Equal("detected react", root.GetProperty("summary").GetString());
    }

    [Fact]
    public void WizardAutostartPlan_Default_AndSerialize()
    {
        var a = new WizardAutostartPlan();
        Assert.False(a.Enabled);
        Assert.Equal("", a.Platform);
        Assert.Equal("", a.Revert);

        a.Enabled = true;
        a.Platform = "win32";
        a.Revert = "reg delete";

        var json = JsonSerializer.Serialize(a, Json.Options);
        using var doc = JsonDocument.Parse(json);
        var root = doc.RootElement;
        Assert.True(root.GetProperty("enabled").GetBoolean());
        Assert.Equal("win32", root.GetProperty("platform").GetString());
        Assert.Equal("reg delete", root.GetProperty("revert").GetString());
    }

    [Fact]
    public void WizardDoc_Serialize_IsCamelCase()
    {
        var d = new WizardDoc { Label = "Quickstart", Url = "https://docs.sigmashake.com" };

        var json = JsonSerializer.Serialize(d, Json.Options);
        using var doc = JsonDocument.Parse(json);
        var root = doc.RootElement;

        Assert.Equal("Quickstart", root.GetProperty("label").GetString());
        Assert.Equal("https://docs.sigmashake.com", root.GetProperty("url").GetString());
    }

    [Fact]
    public void WizardInitPlan_Default_AllCollectionsInitialized()
    {
        var p = new WizardInitPlan();

        Assert.Equal("", p.Cwd);
        Assert.NotNull(p.Files);
        Assert.Empty(p.Files);
        Assert.NotNull(p.Adapters);
        Assert.Empty(p.Adapters);
        Assert.NotNull(p.SmartDetection);
        Assert.NotNull(p.Autostart);
        Assert.NotNull(p.Docs);
        Assert.Empty(p.Docs);
        Assert.Equal("", p.RollbackCommand);
    }

    [Fact]
    public void WizardInitPlan_Populated_RoundTrips()
    {
        var p = new WizardInitPlan
        {
            Cwd = "C:/proj",
            Files = new List<WizardPlanFileOp>
            {
                new() { Path = "CLAUDE.md", Kind = "create" },
            },
            Adapters = new List<WizardPlanAdapterOp>
            {
                new() { Name = "claude" },
            },
            SmartDetection = new WizardSmartDetection { Enabled = true },
            Autostart = new WizardAutostartPlan { Enabled = true, Platform = "win32" },
            Docs = new List<WizardDoc> { new() { Label = "L", Url = "U" } },
            RollbackCommand = "ssg uninstall",
        };

        var json = JsonSerializer.Serialize(p, Json.Options);
        var back = JsonSerializer.Deserialize<WizardInitPlan>(json, Json.Options);

        Assert.NotNull(back);
        Assert.Equal("C:/proj", back!.Cwd);
        Assert.Single(back.Files);
        Assert.Equal("CLAUDE.md", back.Files[0].Path);
        Assert.Single(back.Adapters);
        Assert.Equal("claude", back.Adapters[0].Name);
        Assert.True(back.SmartDetection.Enabled);
        Assert.True(back.Autostart.Enabled);
        Assert.Equal("win32", back.Autostart.Platform);
        Assert.Single(back.Docs);
        Assert.Equal("ssg uninstall", back.RollbackCommand);

        using var doc = JsonDocument.Parse(json);
        Assert.True(doc.RootElement.TryGetProperty("cwd", out _));
        Assert.True(doc.RootElement.TryGetProperty("rollbackCommand", out _));
    }

    [Fact]
    public void WizardHookSpec_Default_AndNullableOptionalsOmitted()
    {
        var h = new WizardHookSpec();
        Assert.Equal("", h.Id);
        Assert.Equal("", h.Label);
        Assert.Equal("", h.Description);
        Assert.Null(h.WhyNeeded);
        Assert.Null(h.Impact);
        Assert.Null(h.Metric);

        var json = JsonSerializer.Serialize(h, Json.Options);
        using var doc = JsonDocument.Parse(json);
        var root = doc.RootElement;
        Assert.False(root.TryGetProperty("whyNeeded", out _));
        Assert.False(root.TryGetProperty("impact", out _));
        Assert.False(root.TryGetProperty("metric", out _));
    }

    [Fact]
    public void WizardHookSpec_WithOptionals_Serializes()
    {
        var h = new WizardHookSpec
        {
            Id = "pretooluse",
            Label = "Pre Tool Use",
            Description = "gate calls",
            WhyNeeded = "governance",
            Impact = "blocks bad calls",
            Metric = "99%",
        };

        var json = JsonSerializer.Serialize(h, Json.Options);
        using var doc = JsonDocument.Parse(json);
        var root = doc.RootElement;

        Assert.Equal("pretooluse", root.GetProperty("id").GetString());
        Assert.Equal("Pre Tool Use", root.GetProperty("label").GetString());
        Assert.Equal("governance", root.GetProperty("whyNeeded").GetString());
        Assert.Equal("blocks bad calls", root.GetProperty("impact").GetString());
        Assert.Equal("99%", root.GetProperty("metric").GetString());
    }

    [Fact]
    public void WizardMcpToolGroup_Serialize_IsCamelCase()
    {
        var g = new WizardMcpToolGroup { Id = "fs", Label = "Filesystem" };

        var json = JsonSerializer.Serialize(g, Json.Options);
        using var doc = JsonDocument.Parse(json);
        var root = doc.RootElement;

        Assert.Equal("fs", root.GetProperty("id").GetString());
        Assert.Equal("Filesystem", root.GetProperty("label").GetString());
    }

    [Fact]
    public void WizardMcpSpec_Default_AndPopulatedRoundTrip()
    {
        var m = new WizardMcpSpec();
        Assert.Equal("", m.Id);
        Assert.Equal("", m.Label);
        Assert.NotNull(m.ToolGroups);
        Assert.Empty(m.ToolGroups);
        Assert.Null(m.WhyNeeded);
        Assert.Null(m.Impact);
        Assert.Null(m.Metric);

        m.Id = "ssg";
        m.Label = "SSG";
        m.ToolGroups = new List<WizardMcpToolGroup>
        {
            new() { Id = "eval", Label = "Eval" },
        };
        m.WhyNeeded = "remote eval";

        var json = JsonSerializer.Serialize(m, Json.Options);
        var back = JsonSerializer.Deserialize<WizardMcpSpec>(json, Json.Options);

        Assert.NotNull(back);
        Assert.Equal("ssg", back!.Id);
        Assert.Single(back.ToolGroups);
        Assert.Equal("eval", back.ToolGroups[0].Id);
        Assert.Equal("remote eval", back.WhyNeeded);
    }

    [Fact]
    public void WizardAgentTogglesCatalog_Default_AllMapsInitialized()
    {
        var c = new WizardAgentTogglesCatalog();

        Assert.NotNull(c.Hooks);
        Assert.Empty(c.Hooks);
        Assert.NotNull(c.Mcp);
        Assert.Empty(c.Mcp);
        Assert.NotNull(c.HookApplicability);
        Assert.Empty(c.HookApplicability);
        Assert.NotNull(c.McpApplicability);
        Assert.Empty(c.McpApplicability);
    }

    [Fact]
    public void WizardAgentTogglesCatalog_Populated_RoundTrips()
    {
        var c = new WizardAgentTogglesCatalog
        {
            Hooks = new List<WizardHookSpec> { new() { Id = "h1", Label = "H1" } },
            Mcp = new List<WizardMcpSpec> { new() { Id = "m1", Label = "M1" } },
            HookApplicability = new Dictionary<string, List<string>>
            {
                ["h1"] = new() { "claude-code" },
            },
            McpApplicability = new Dictionary<string, List<string>>
            {
                ["m1"] = new() { "cursor", "claude-code" },
            },
        };

        var json = JsonSerializer.Serialize(c, Json.Options);
        var back = JsonSerializer.Deserialize<WizardAgentTogglesCatalog>(json, Json.Options);

        Assert.NotNull(back);
        Assert.Single(back!.Hooks);
        Assert.Equal("h1", back.Hooks[0].Id);
        Assert.Single(back.Mcp);
        Assert.Equal("m1", back.Mcp[0].Id);
        Assert.Equal(new[] { "claude-code" }, back.HookApplicability["h1"]);
        Assert.Equal(2, back.McpApplicability["m1"].Count);
    }

    [Fact]
    public void WizardMcpServerToggle_Default_AndSerialize()
    {
        var t = new WizardMcpServerToggle();
        Assert.False(t.Enabled);
        Assert.NotNull(t.ToolGroups);
        Assert.Empty(t.ToolGroups);

        t.Enabled = true;
        t.ToolGroups = new List<string> { "eval", "lint" };

        var json = JsonSerializer.Serialize(t, Json.Options);
        using var doc = JsonDocument.Parse(json);
        var root = doc.RootElement;
        Assert.True(root.GetProperty("enabled").GetBoolean());
        Assert.Equal(2, root.GetProperty("toolGroups").GetArrayLength());
    }

    [Fact]
    public void WizardResolvedAgentToggles_Default_AndRoundTrip()
    {
        var r = new WizardResolvedAgentToggles();
        Assert.NotNull(r.Hooks);
        Assert.Empty(r.Hooks);
        Assert.NotNull(r.Mcp);
        Assert.Empty(r.Mcp);

        r.Hooks = new Dictionary<string, bool> { ["pretooluse"] = true };
        r.Mcp = new Dictionary<string, WizardMcpServerToggle>
        {
            ["ssg"] = new() { Enabled = true, ToolGroups = new List<string> { "eval" } },
        };

        var json = JsonSerializer.Serialize(r, Json.Options);
        var back = JsonSerializer.Deserialize<WizardResolvedAgentToggles>(json, Json.Options);

        Assert.NotNull(back);
        Assert.True(back!.Hooks["pretooluse"]);
        Assert.True(back.Mcp["ssg"].Enabled);
        Assert.Equal(new[] { "eval" }, back.Mcp["ssg"].ToolGroups);
    }

    [Fact]
    public void DaemonHandles_HoldsAllMembers_WhenSpawnedFresh()
    {
        var handles = new DaemonHandles(Daemon: null, Server: null, DashboardPort: 5599, Adopted: false);

        Assert.Null(handles.Daemon);
        Assert.Null(handles.Server);
        Assert.Equal(5599, handles.DashboardPort);
        Assert.False(handles.Adopted);
    }

    [Fact]
    public void DaemonHandles_Adopted_FlagSet()
    {
        var handles = new DaemonHandles(null, null, 5601, true);

        Assert.Equal(5601, handles.DashboardPort);
        Assert.True(handles.Adopted);
    }

    [Fact]
    public void DaemonHandles_RecordEquality_ByValue()
    {
        var a = new DaemonHandles(null, null, 5599, false);
        var b = new DaemonHandles(null, null, 5599, false);
        var c = new DaemonHandles(null, null, 5600, false);

        Assert.Equal(a, b);
        Assert.True(a == b);
        Assert.NotEqual(a, c);
        Assert.True(a != c);
        Assert.Equal(a.GetHashCode(), b.GetHashCode());
    }

    [Fact]
    public void DaemonHandles_With_ProducesModifiedCopy()
    {
        var a = new DaemonHandles(null, null, 5599, false);
        var b = a with { DashboardPort = 5602, Adopted = true };

        Assert.Equal(5599, a.DashboardPort);
        Assert.Equal(5602, b.DashboardPort);
        Assert.True(b.Adopted);
        Assert.NotEqual(a, b);
    }

    [Fact]
    public void DaemonHandles_CarriesLiveProcessHandles()
    {
        using var daemon = NewBenignProcess();
        using var server = NewBenignProcess();

        var handles = new DaemonHandles(daemon, server, 5599, false);

        Assert.Same(daemon, handles.Daemon);
        Assert.Same(server, handles.Server);
    }

    [Fact]
    public void DaemonHandles_ToString_IncludesMemberValues()
    {
        var handles = new DaemonHandles(null, null, 5603, true);
        var text = handles.ToString();

        Assert.Contains("DashboardPort = 5603", text);
        Assert.Contains("Adopted = True", text);
    }

    [Fact]
    public void SpawnFailedException_MessageIsFormattedSummary()
    {
        var formatted = new FormattedSpawnError("daemon failed: boom", "line1\nline2");
        var ex = new SpawnFailedException("daemon", formatted);

        Assert.Equal("daemon failed: boom", ex.Message);
        Assert.Equal("daemon", ex.Which);
        Assert.Same(formatted, ex.Formatted);
        Assert.Equal("line1\nline2", ex.Formatted.Detail);
    }

    [Fact]
    public void SpawnFailedException_IsAnException_AndCanBeThrownAndCaught()
    {
        var formatted = new FormattedSpawnError("serve failed", "detail");

        var caught = Assert.Throws<SpawnFailedException>(
            (Action)(() => throw new SpawnFailedException("serve", formatted)));

        Assert.Equal("serve", caught.Which);
        Assert.Equal("serve failed", caught.Message);
        Assert.IsAssignableFrom<Exception>(caught);
    }

    [Fact]
    public void SpawnFailedException_FormattedFromDiagnostics_RoundTrips()
    {
        string missing = System.IO.Path.Combine(
            System.IO.Path.GetTempPath(), $"ssd-no-such-{Guid.NewGuid():N}.exe");
        var formatted = SpawnDiagnostics.Format("daemon", missing, new InvalidOperationException("nope"));

        var ex = new SpawnFailedException("daemon", formatted);

        Assert.Equal(formatted.Summary, ex.Message);
        Assert.Contains("missing", ex.Formatted.Summary);
        Assert.Contains("spawn-error", ex.Formatted.Detail);
    }

    [Fact]
    public void StaleUnreapableException_HoldsAllMembers()
    {
        var ex = new StaleUnreapableException("daemon", 4242, "Stop-Process -Id 4242");

        Assert.Equal("daemon", ex.Which);
        Assert.Equal(4242, ex.Pid);
        Assert.Equal("Stop-Process -Id 4242", ex.Diagnostic);
        Assert.Equal("Stop-Process -Id 4242", ex.Message);
    }

    [Fact]
    public void StaleUnreapableException_NullPid_IsAllowed()
    {
        var ex = new StaleUnreapableException("serve", null, "no pid known");

        Assert.Equal("serve", ex.Which);
        Assert.Null(ex.Pid);
        Assert.Equal("no pid known", ex.Diagnostic);
        Assert.Equal("no pid known", ex.Message);
    }

    [Fact]
    public void StaleUnreapableException_CanBeThrownAndCaught()
    {
        var caught = Assert.Throws<StaleUnreapableException>(
            (Action)(() => throw new StaleUnreapableException("daemon", 7, "hint")));

        Assert.Equal(7, caught.Pid);
        Assert.Equal("daemon", caught.Which);
        Assert.IsAssignableFrom<Exception>(caught);
    }

    private static Process NewBenignProcess()
    {
        return new Process
        {
            StartInfo = new ProcessStartInfo("cmd.exe", "/c exit 0")
            {
                UseShellExecute = false,
                CreateNoWindow = true,
            },
        };
    }
}
