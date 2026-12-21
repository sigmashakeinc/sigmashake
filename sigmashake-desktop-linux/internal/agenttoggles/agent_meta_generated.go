package agenttoggles

type AgentMeta struct {
	ID          string
	DisplayName string
	Vendor      string
	Tagline     string
	Accent      string
	Glyph       string
	Recommended bool
}

var AgentMetaList = []AgentMeta{
	{ID: "claude-code", DisplayName: "Claude Code", Vendor: "Anthropic", Tagline: "Anthropic’s terminal-native coding agent. Hooks + permissions wire into ~/.claude/settings.json.", Accent: "#d97706", Glyph: "<path d=\"M12 3l1.5 4.2L18 8.5l-4.2 1.6L12 14l-1.8-3.9L6 8.5l4.5-1.3L12 3z\" />\n      <path d=\"M18.5 14.8l.8 2 2 .8-2 .8-.8 2-.8-2-2-.8 2-.8.8-2z\" />\n      <path d=\"M5.5 15.5l.5 1.4 1.4.6-1.4.5-.5 1.5-.6-1.5-1.4-.5 1.4-.6.6-1.4z\" />", Recommended: true},
	{ID: "cursor", DisplayName: "Cursor", Vendor: "Anysphere", Tagline: "AI-first IDE forked from VS Code. SSG enforces guardrails on Cursor’s agent actions and slash commands.", Accent: "#a3a3a3", Glyph: "<path d=\"M5 3l13 9-6.4 1.6L9 21 5 3z\" />", Recommended: false},
	{ID: "grok", DisplayName: "Grok Build", Vendor: "xAI", Tagline: "xAI’s Grok coding agent. SSG gates PreToolUse via `ssg hook grok` and the ssg-governance MCP server.", Accent: "#e7e5e4", Glyph: "<path d=\"M4 12h16\" />\n      <path d=\"M12 4v16\" />\n      <path d=\"M7 7l10 10\" />\n      <path d=\"M17 7L7 17\" />", Recommended: false},
	{ID: "grok-bot", DisplayName: "Grok Bot", Vendor: "xAI / Cursor", Tagline: "Cursor-hosted Grok Bot (unhooked). Shell / CopyFromBox never hit Claude PreToolUse — SSG gates via `ssg hook grok-bot`, Cursor hooks.json (failClosed), and MCP ssg-governance-grok-bot.", Accent: "#e7e5e4", Glyph: "<path d=\"M4 12h16\" />\n      <path d=\"M12 4v16\" />\n      <path d=\"M7 7l10 10\" />\n      <path d=\"M17 7L7 17\" />", Recommended: false},
	{ID: "copilot", DisplayName: "GitHub Copilot", Vendor: "GitHub", Tagline: "VS Code’s agent mode. SSG inspects tool calls before they hit the file system or terminal.", Accent: "#a78bfa", Glyph: "<path d=\"M4 14c0-2 1-5 3-6.5 1.5-1 3-1 5-1s3.5 0 5 1c2 1.5 3 4.5 3 6.5v3a3 3 0 0 1-3 3H7a3 3 0 0 1-3-3v-3z\" />\n      <circle cx=\"9\" cy=\"14\" r=\"1.2\" />\n      <circle cx=\"15\" cy=\"14\" r=\"1.2\" />\n      <path d=\"M12 4v3\" />", Recommended: false},
	{ID: "codex", DisplayName: "Codex CLI", Vendor: "OpenAI", Tagline: "OpenAI’s coding agent. SSG wires Codex lifecycle hooks plus the ssg-governance MCP server for complementary coverage.", Accent: "#10b981", Glyph: "<circle cx=\"12\" cy=\"12\" r=\"9\" />\n      <path d=\"M12 3a9 9 0 0 1 0 18M12 3a9 9 0 0 0 0 18\" />\n      <path d=\"M3 12h18\" />", Recommended: false},
	{ID: "antigravity", DisplayName: "Antigravity", Vendor: "Google Labs", Tagline: "Agentic IDE from Google Labs. SSG governs the agent tray’s tool calls and code-mutation queue.", Accent: "#fb7185", Glyph: "<path d=\"M12 3v14\" />\n      <path d=\"M6 9l6-6 6 6\" />\n      <path d=\"M4 21h16\" />", Recommended: false},
	{ID: "pi", DisplayName: "Pi", Vendor: "Inflection", Tagline: "Conversational coding harness. SSG governs Pi via shell + Node/Python hooks and the ssg-governance MCP server.", Accent: "#c084fc", Glyph: "<path d=\"M4 7h16\" />\n      <path d=\"M8 7v13\" />\n      <path d=\"M16 7v10c0 2 1 3 3 3\" />\n      <path d=\"M11 13c-.5 4-2 7-4 7\" />", Recommended: false},
	{ID: "aider", DisplayName: "Aider", Vendor: "paul-gauthier", Tagline: "Terminal pair-programming with git-aware edits. SSG wraps aider’s shell and runtime so every command and edit is governed.", Accent: "#f97316", Glyph: "<path d=\"M4 20l8-16 8 16\" />\n      <path d=\"M7.5 14h9\" />", Recommended: false},
	{ID: "opencode", DisplayName: "OpenCode", Vendor: "opencode-ai", Tagline: "Open-source coding TUI with first-class MCP. SSG registers the ssg-governance MCP server so opencode calls ssg_evaluate before every tool.", Accent: "#22d3ee", Glyph: "<rect x=\"3\" y=\"5\" width=\"18\" height=\"14\" rx=\"2\" />\n      <path d=\"M8 10l-2 2 2 2\" />\n      <path d=\"M16 10l2 2-2 2\" />\n      <path d=\"M14 9l-4 6\" />", Recommended: false},
	{ID: "replit", DisplayName: "Replit", Vendor: "Replit", Tagline: "Cloud IDE + Agent. SSG ships a one-click MCP install link so the Replit Agent calls ssg_evaluate before every tool.", Accent: "#f26207", Glyph: "<path d=\"M5 4h6v6H5z\" />\n      <path d=\"M11 10h6v6h-6z\" />\n      <path d=\"M5 16h6v4H5z\" />", Recommended: false},
	{ID: "generic", DisplayName: "Other / Generic", Vendor: "BYO agent", Tagline: "Any AI client that can pipe JSON to a subprocess. Wire stdin/stdout to `ssg hook eval`.", Accent: "#fbbf24", Glyph: "<rect x=\"3\" y=\"4\" width=\"18\" height=\"16\" rx=\"2.5\" />\n      <path d=\"M7 10l3 2-3 2\" />\n      <path d=\"M12 14h5\" />", Recommended: false},
}
