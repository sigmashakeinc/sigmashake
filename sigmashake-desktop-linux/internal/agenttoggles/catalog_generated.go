package agenttoggles

var AgentIDs = []string{"claude-code", "cursor", "grok", "grok-bot", "copilot", "codex", "antigravity", "pi", "aider", "opencode", "replit", "generic"}

var HookIDs = []string{"PreToolUse", "PostToolUse", "UserPromptSubmit", "SessionStart", "PreCompact", "SessionEnd", "Stop", "SubagentStop"}

var McpIDs = []string{"ssg-governance"}

var HookApplicability = map[string][]string{
	"aider":       {},
	"antigravity": {},
	"claude-code": {"PreToolUse", "PostToolUse", "UserPromptSubmit", "SessionStart", "PreCompact", "SessionEnd", "Stop", "SubagentStop"},
	"codex":       {"PreToolUse", "PostToolUse", "UserPromptSubmit", "SessionStart", "PreCompact", "Stop", "SubagentStop"},
	"copilot":     {},
	"cursor":      {},
	"generic":     {},
	"grok":        {"PreToolUse", "PostToolUse"},
	"grok-bot":    {},
	"opencode":    {},
	"pi":          {},
	"replit":      {},
}

var McpApplicability = map[string][]string{
	"aider":       {},
	"antigravity": {"ssg-governance"},
	"claude-code": {},
	"codex":       {"ssg-governance"},
	"copilot":     {"ssg-governance"},
	"cursor":      {"ssg-governance"},
	"generic":     {},
	"grok":        {"ssg-governance"},
	"grok-bot":    {"ssg-governance"},
	"opencode":    {"ssg-governance"},
	"pi":          {"ssg-governance"},
	"replit":      {"ssg-governance"},
}

var McpToolGroupIDs = map[string][]string{
	"ssg-governance": {"core", "fleet", "onboarding", "orch", "coder"},
}
