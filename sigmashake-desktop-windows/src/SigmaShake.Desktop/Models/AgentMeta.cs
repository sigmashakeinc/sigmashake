namespace SigmaShake.Desktop.Models;

public sealed record AgentMetaRecord(
    string Id,
    string DisplayName,
    string Vendor,
    string Tagline,
    string Accent,
    string Glyph,
    bool? Recommended = null);

public static class AgentMeta
{
    public static readonly IReadOnlyList<AgentMetaRecord> All = new List<AgentMetaRecord>
    {
        new(
            "claude-code",
            "Claude Code",
            "Anthropic",
            "Anthropic’s terminal-native coding agent. Hooks + permissions wire into ~/.claude/settings.json.",
            "#d97706",
            """

      <path d="M12 3l1.5 4.2L18 8.5l-4.2 1.6L12 14l-1.8-3.9L6 8.5l4.5-1.3L12 3z" />
      <path d="M18.5 14.8l.8 2 2 .8-2 .8-.8 2-.8-2-2-.8 2-.8.8-2z" />
      <path d="M5.5 15.5l.5 1.4 1.4.6-1.4.5-.5 1.5-.6-1.5-1.4-.5 1.4-.6.6-1.4z" />

""",
            Recommended: true),
        new(
            "cursor",
            "Cursor",
            "Anysphere",
            "AI-first IDE forked from VS Code. SSG enforces guardrails on Cursor’s agent actions and slash commands.",
            "#a3a3a3",
            """

      <path d="M5 3l13 9-6.4 1.6L9 21 5 3z" />

"""),
        new(
            "grok",
            "Grok Build",
            "xAI",
            "xAI’s Grok coding agent. SSG gates PreToolUse via `ssg hook grok` and the ssg-governance MCP server.",
            "#e7e5e4",
            """

      <path d="M4 12h16" />
      <path d="M12 4v16" />
      <path d="M7 7l10 10" />
      <path d="M17 7L7 17" />

"""),
        new(
            "grok-bot",
            "Grok Bot",
            "xAI / Cursor",
            "Cursor-hosted Grok Bot (unhooked). Shell / CopyFromBox never hit Claude PreToolUse — SSG gates via `ssg hook grok-bot`, Cursor hooks.json (failClosed), and MCP ssg-governance-grok-bot.",
            "#e7e5e4",
            """

      <path d="M4 12h16" />
      <path d="M12 4v16" />
      <path d="M7 7l10 10" />
      <path d="M17 7L7 17" />

"""),
        new(
            "copilot",
            "GitHub Copilot",
            "GitHub",
            "VS Code’s agent mode. SSG inspects tool calls before they hit the file system or terminal.",
            "#a78bfa",
            """

      <path d="M4 14c0-2 1-5 3-6.5 1.5-1 3-1 5-1s3.5 0 5 1c2 1.5 3 4.5 3 6.5v3a3 3 0 0 1-3 3H7a3 3 0 0 1-3-3v-3z" />
      <circle cx="9" cy="14" r="1.2" />
      <circle cx="15" cy="14" r="1.2" />
      <path d="M12 4v3" />

"""),
        new(
            "codex",
            "ChatGPT (Codex)",
            "OpenAI",
            "OpenAI’s coding agent. SSG gates Codex’s shell, file-patch, and web-search tool calls through the ssg-governance MCP server.",
            "#10b981",
            """

      <circle cx="12" cy="12" r="9" />
      <path d="M12 3a9 9 0 0 1 0 18M12 3a9 9 0 0 0 0 18" />
      <path d="M3 12h18" />

"""),
        new(
            "antigravity",
            "Antigravity",
            "Google Labs",
            "Agentic IDE from Google Labs. SSG governs the agent tray’s tool calls and code-mutation queue.",
            "#fb7185",
            """

      <path d="M12 3v14" />
      <path d="M6 9l6-6 6 6" />
      <path d="M4 21h16" />

"""),
        new(
            "pi",
            "Pi",
            "Inflection",
            "Conversational coding harness. SSG governs Pi via shell + Node/Python hooks and the ssg-governance MCP server.",
            "#c084fc",
            """

      <path d="M4 7h16" />
      <path d="M8 7v13" />
      <path d="M16 7v10c0 2 1 3 3 3" />
      <path d="M11 13c-.5 4-2 7-4 7" />

"""),
        new(
            "aider",
            "Aider",
            "paul-gauthier",
            "Terminal pair-programming with git-aware edits. SSG wraps aider’s shell and runtime so every command and edit is governed.",
            "#f97316",
            """

      <path d="M4 20l8-16 8 16" />
      <path d="M7.5 14h9" />

"""),
        new(
            "opencode",
            "OpenCode",
            "opencode-ai",
            "Open-source coding TUI with first-class MCP. SSG registers the ssg-governance MCP server so opencode calls ssg_evaluate before every tool.",
            "#22d3ee",
            """

      <rect x="3" y="5" width="18" height="14" rx="2" />
      <path d="M8 10l-2 2 2 2" />
      <path d="M16 10l2 2-2 2" />
      <path d="M14 9l-4 6" />

"""),
        new(
            "replit",
            "Replit",
            "Replit",
            "Cloud IDE + Agent. SSG ships a one-click MCP install link so the Replit Agent calls ssg_evaluate before every tool.",
            "#f26207",
            """

      <path d="M5 4h6v6H5z" />
      <path d="M11 10h6v6h-6z" />
      <path d="M5 16h6v4H5z" />

"""),
        new(
            "generic",
            "Other / Generic",
            "BYO agent",
            "Any AI client that can pipe JSON to a subprocess. Wire stdin/stdout to `ssg hook eval`.",
            "#fbbf24",
            """

      <rect x="3" y="4" width="18" height="16" rx="2.5" />
      <path d="M7 10l3 2-3 2" />
      <path d="M12 14h5" />

"""),
    };

    public static AgentMetaRecord? Find(string id) =>
        All.FirstOrDefault(m => m.Id == id);

    public static readonly IReadOnlyList<string> AgentsWithHooks = new[] { "claude-code" };

    public static readonly IReadOnlyList<string> AgentsWithMcp = new[]
    {
        "cursor", "copilot", "codex", "antigravity", "opencode", "replit", "pi",
        "grok", "grok-bot",
    };
}
