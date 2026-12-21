using System.Text.Json;
using System.Text.Json.Serialization;

namespace SigmaShake.Desktop.Rpc;

public static class Json
{
    public static readonly JsonSerializerOptions Options = new()
    {
        PropertyNamingPolicy = JsonNamingPolicy.CamelCase,
        PropertyNameCaseInsensitive = true,
        DefaultIgnoreCondition = JsonIgnoreCondition.WhenWritingNull,
    };
}

public sealed class SetupStatus
{
    public string Status { get; set; } = "";
    public string? Stage { get; set; }
    public string? Message { get; set; }
    public int? Percent { get; set; }
    public long? Bytes { get; set; }
    public long? Total { get; set; }

}

public sealed class WizardStateDto
{
    public string? Profile { get; set; }
    public string? Agent { get; set; }
    public bool? AuthCompleted { get; set; }
    public bool SetupCompleted { get; set; }
}

public sealed class AgentMetaDto
{
    public string Id { get; set; } = "";
    public string DisplayName { get; set; } = "";
    public string Vendor { get; set; } = "";
    public string Tagline { get; set; } = "";
    public string Accent { get; set; } = "";
    public string Glyph { get; set; } = "";
    public bool? Recommended { get; set; }

    public bool Detected { get; set; }

    public bool Healthy { get; set; }
}

public sealed class HubRulesetDto
{
    public string Id { get; set; } = "";
    public string Title { get; set; } = "";
    public string Author { get; set; } = "";
    public List<string> Technologies { get; set; } = new();

    public long RuleCount { get; set; }

    public long DownloadCount { get; set; }

    public List<HubRulesetCategoryDto>? Categories { get; set; }
}

public sealed class HubRulesetCategoryDto
{
    public string Id { get; set; } = "";
    public long Count { get; set; }
}

public sealed class WizardDiffLine
{
    public string Kind { get; set; } = "";
    public string Text { get; set; } = "";
    public int LineNumber { get; set; }
}

public sealed class WizardFileDiff
{
    public string Path { get; set; } = "";
    public string Kind { get; set; } = "";
    public int Added { get; set; }
    public int Removed { get; set; }
    public bool Unchanged { get; set; }
    public List<WizardDiffLine> Hunks { get; set; } = new();
}

public sealed class WizardPlanFileOp
{
    public string Path { get; set; } = "";
    public string Kind { get; set; } = "";
    public string Summary { get; set; } = "";
    public string Detail { get; set; } = "";
    public string Revert { get; set; } = "";
    public string? ContentSample { get; set; }
    public WizardFileDiff? PredictedDiff { get; set; }
}

public sealed class WizardPlanAdapterTouch
{
    public string Path { get; set; } = "";
    public string Kind { get; set; } = "";
    public bool Existed { get; set; }
}

public sealed class WizardPlanAdapterOp
{
    public string Name { get; set; } = "";
    public string Summary { get; set; } = "";
    public List<string> Touches { get; set; } = new();
    public string Revert { get; set; } = "";
    public List<WizardPlanAdapterTouch>? TouchedPaths { get; set; }
}

public sealed class WizardSmartDetection
{
    public bool Enabled { get; set; }
    public List<string> Rulesets { get; set; } = new();
    public string Summary { get; set; } = "";
}

public sealed class WizardAutostartPlan
{
    public bool Enabled { get; set; }
    public string Platform { get; set; } = "";
    public string Revert { get; set; } = "";
}

public sealed class WizardDoc
{
    public string Label { get; set; } = "";
    public string Url { get; set; } = "";
}

public sealed class WizardDevkitTool
{
    public string Action { get; set; } = "";
    public string Id { get; set; } = "";
    public string Name { get; set; } = "";
    public string? Detail { get; set; }
}

public sealed class WizardDevkitPlan
{
    public List<WizardDevkitTool> Tools { get; set; } = new();
    public string? Skipped { get; set; }
}

public sealed class WizardInitPlan
{
    public string Cwd { get; set; } = "";
    public List<WizardPlanFileOp> Files { get; set; } = new();
    public List<WizardPlanAdapterOp> Adapters { get; set; } = new();
    public WizardSmartDetection SmartDetection { get; set; } = new();
    public WizardAutostartPlan Autostart { get; set; } = new();
    public List<WizardDoc> Docs { get; set; } = new();
    public string RollbackCommand { get; set; } = "";

    public WizardDevkitPlan? Devkit { get; set; }
}

public sealed class WizardHookSpec
{
    public string Id { get; set; } = "";
    public string Label { get; set; } = "";
    public string Description { get; set; } = "";
    public string? WhyNeeded { get; set; }
    public string? Impact { get; set; }
    public string? Metric { get; set; }
}

public sealed class WizardMcpToolGroup
{
    public string Id { get; set; } = "";
    public string Label { get; set; } = "";
}

public sealed class WizardMcpSpec
{
    public string Id { get; set; } = "";
    public string Label { get; set; } = "";
    public List<WizardMcpToolGroup> ToolGroups { get; set; } = new();
    public string? WhyNeeded { get; set; }
    public string? Impact { get; set; }
    public string? Metric { get; set; }
}

public sealed class WizardAgentTogglesCatalog
{
    public List<WizardHookSpec> Hooks { get; set; } = new();
    public List<WizardMcpSpec> Mcp { get; set; } = new();
    public Dictionary<string, List<string>> HookApplicability { get; set; } = new();
    public Dictionary<string, List<string>> McpApplicability { get; set; } = new();
}

public sealed class WizardMcpServerToggle
{
    public bool Enabled { get; set; }
    public List<string> ToolGroups { get; set; } = new();
}

public sealed class WizardResolvedAgentToggles
{
    public Dictionary<string, bool> Hooks { get; set; } = new();
    public Dictionary<string, WizardMcpServerToggle> Mcp { get; set; } = new();
}
