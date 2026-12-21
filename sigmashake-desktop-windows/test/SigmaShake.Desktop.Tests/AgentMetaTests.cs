using System.Linq;
using SigmaShake.Desktop.Models;
using Xunit;

namespace SigmaShake.Desktop.Tests;

public sealed class AgentMetaTests
{

    [Fact]
    public void All_IsNonEmpty_AndHasTheExpectedCount()
    {
        Assert.NotNull(AgentMeta.All);
        Assert.Equal(12, AgentMeta.All.Count);
    }

    [Fact]
    public void All_EveryRecord_HasNonEmptyRequiredStringFields()
    {
        foreach (var m in AgentMeta.All)
        {
            Assert.False(string.IsNullOrWhiteSpace(m.Id), $"empty Id on a record");
            Assert.False(string.IsNullOrWhiteSpace(m.DisplayName), $"empty DisplayName for id '{m.Id}'");
            Assert.False(string.IsNullOrWhiteSpace(m.Vendor), $"empty Vendor for id '{m.Id}'");
            Assert.False(string.IsNullOrWhiteSpace(m.Tagline), $"empty Tagline for id '{m.Id}'");
            Assert.False(string.IsNullOrWhiteSpace(m.Accent), $"empty Accent for id '{m.Id}'");
            Assert.False(string.IsNullOrWhiteSpace(m.Glyph), $"empty Glyph for id '{m.Id}'");
        }
    }

    [Fact]
    public void All_EveryAccent_IsAHexColorToken()
    {
        foreach (var m in AgentMeta.All)
        {
            Assert.StartsWith("#", m.Accent);
            Assert.Equal(7, m.Accent.Length);
        }
    }

    [Fact]
    public void All_EveryGlyph_LooksLikeInnerSvgMarkup()
    {
        foreach (var m in AgentMeta.All)
        {
            Assert.Contains("<", m.Glyph);
            Assert.Contains("/>", m.Glyph);
        }
    }

    [Fact]
    public void All_Ids_AreUnique()
    {
        var ids = AgentMeta.All.Select(m => m.Id).ToList();
        Assert.Equal(ids.Count, ids.Distinct().Count());
    }

    [Fact]
    public void All_ContainsTheExpectedIds_InDisplayOrder()
    {
        var expected = new[]
        {
            "claude-code", "cursor", "grok", "grok-bot", "copilot", "codex",
            "antigravity", "pi", "aider", "opencode", "replit", "generic",
        };
        Assert.Equal(expected, AgentMeta.All.Select(m => m.Id).ToArray());
    }

    [Fact]
    public void All_ExactlyOneRecord_IsRecommended()
    {
        var recommended = AgentMeta.All.Where(m => m.Recommended == true).ToList();
        var single = Assert.Single(recommended);
        Assert.Equal("claude-code", single.Id);
    }

    [Fact]
    public void All_NonRecommendedRecords_LeaveRecommendedNull()
    {
        foreach (var m in AgentMeta.All.Where(m => m.Id != "claude-code"))
        {
            Assert.Null(m.Recommended);
        }
    }

    [Theory]
    [InlineData("claude-code", "Claude Code", "Anthropic")]
    [InlineData("cursor", "Cursor", "Anysphere")]
    [InlineData("grok", "Grok Build", "xAI")]
    [InlineData("grok-bot", "Grok Bot", "xAI / Cursor")]
    [InlineData("copilot", "GitHub Copilot", "GitHub")]
    [InlineData("codex", "ChatGPT (Codex)", "OpenAI")]
    [InlineData("antigravity", "Antigravity", "Google Labs")]
    [InlineData("pi", "Pi", "Inflection")]
    [InlineData("aider", "Aider", "paul-gauthier")]
    [InlineData("opencode", "OpenCode", "opencode-ai")]
    [InlineData("replit", "Replit", "Replit")]
    [InlineData("generic", "Other / Generic", "BYO agent")]
    public void Find_KnownId_ReturnsMatchingRecord(string id, string displayName, string vendor)
    {
        var record = AgentMeta.Find(id);

        Assert.NotNull(record);
        Assert.Equal(id, record!.Id);
        Assert.Equal(displayName, record.DisplayName);
        Assert.Equal(vendor, record.Vendor);
    }

    [Fact]
    public void Find_ReturnsTheSameInstanceThatIsInAll()
    {
        var fromAll = AgentMeta.All.First(m => m.Id == "codex");
        var found = AgentMeta.Find("codex");

        Assert.Same(fromAll, found);
    }

    [Theory]
    [InlineData("nope")]
    [InlineData("claude")]
    [InlineData("claude-code-x")]
    [InlineData("")]
    [InlineData("  ")]
    public void Find_UnknownId_ReturnsNull(string id)
    {
        Assert.Null(AgentMeta.Find(id));
    }

    [Theory]
    [InlineData("Claude-Code")]
    [InlineData("CLAUDE-CODE")]
    [InlineData("Cursor")]
    [InlineData("GENERIC")]
    public void Find_IsCaseSensitive_DifferentCaseReturnsNull(string id)
    {
        Assert.Null(AgentMeta.Find(id));
    }

    [Fact]
    public void AgentsWithHooks_IsExactlyClaudeCode()
    {
        Assert.NotNull(AgentMeta.AgentsWithHooks);
        var only = Assert.Single(AgentMeta.AgentsWithHooks);
        Assert.Equal("claude-code", only);
    }

    [Fact]
    public void AgentsWithHooks_EveryId_ResolvesInTheCatalog()
    {
        foreach (var id in AgentMeta.AgentsWithHooks)
        {
            Assert.NotNull(AgentMeta.Find(id));
        }
    }

    [Fact]
    public void AgentsWithMcp_ContainsTheExpectedSet()
    {
        var expected = new[]
        {
            "cursor", "copilot", "codex", "antigravity", "opencode", "replit", "pi",
            "grok", "grok-bot",
        };
        Assert.Equal(expected.OrderBy(a => a), AgentMeta.AgentsWithMcp.OrderBy(a => a));
    }

    [Fact]
    public void AgentsWithMcp_EveryId_ResolvesInTheCatalog()
    {
        foreach (var id in AgentMeta.AgentsWithMcp)
        {
            Assert.NotNull(AgentMeta.Find(id));
        }
    }

    [Fact]
    public void AgentsWithMcp_DoesNotInclude_ClaudeCodeOrGeneric()
    {
        Assert.DoesNotContain("claude-code", AgentMeta.AgentsWithMcp);
        Assert.DoesNotContain("generic", AgentMeta.AgentsWithMcp);
    }

    [Fact]
    public void AgentMetaRecord_Ctor_DefaultsRecommendedToNull()
    {
        var r = new AgentMetaRecord("x", "X", "V", "T", "#000000", "<path/>");
        Assert.Null(r.Recommended);
    }

    [Fact]
    public void AgentMetaRecord_StoresAllPositionalFields()
    {
        var r = new AgentMetaRecord("id1", "Name", "Vend", "Tag", "#abcdef", "<rect/>", Recommended: true);

        Assert.Equal("id1", r.Id);
        Assert.Equal("Name", r.DisplayName);
        Assert.Equal("Vend", r.Vendor);
        Assert.Equal("Tag", r.Tagline);
        Assert.Equal("#abcdef", r.Accent);
        Assert.Equal("<rect/>", r.Glyph);
        Assert.Equal(true, r.Recommended);
    }

    [Fact]
    public void AgentMetaRecord_ValueEquality_HoldsForIdenticalFields()
    {
        var a = new AgentMetaRecord("id", "N", "V", "T", "#111111", "<g/>", Recommended: false);
        var b = new AgentMetaRecord("id", "N", "V", "T", "#111111", "<g/>", Recommended: false);
        var c = a with { DisplayName = "Different" };

        Assert.Equal(a, b);
        Assert.Equal(a.GetHashCode(), b.GetHashCode());
        Assert.NotEqual(a, c);
    }
}
