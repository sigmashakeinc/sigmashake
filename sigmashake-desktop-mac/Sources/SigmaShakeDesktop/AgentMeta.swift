import Foundation

struct AgentMeta {
    let id: String
    let displayName: String
    let vendor: String
    let tagline: String
    let accent: String
    let glyph: String
    let recommended: Bool

    init(
        _ id: String, _ displayName: String, _ vendor: String, _ tagline: String,
        accent: String, glyph: String, recommended: Bool = false
    ) {
        self.id = id
        self.displayName = displayName
        self.vendor = vendor
        self.tagline = tagline
        self.accent = accent
        self.glyph = glyph
        self.recommended = recommended
    }

    func dto(detected: Bool, healthy: Bool) -> [String: Any] {
        var o: [String: Any] = [
            "id": id,
            "displayName": displayName,
            "vendor": vendor,
            "tagline": tagline,
            "accent": accent,
            "glyph": glyph,
            "detected": detected,
            "healthy": healthy,
        ]
        if recommended { o["recommended"] = true }
        return o
    }

    static func find(_ id: String) -> AgentMeta? { all.first { $0.id == id } }

    static let all: [AgentMeta] = [
        AgentMeta(
            "claude-code", "Claude Code", "Anthropic",
            "Anthropic’s terminal-native coding agent. Hooks + permissions wire into ~/.claude/settings.json.",
            accent: "#d97706",
            glyph: """
                  <path d="M12 3l1.5 4.2L18 8.5l-4.2 1.6L12 14l-1.8-3.9L6 8.5l4.5-1.3L12 3z" />
                  <path d="M18.5 14.8l.8 2 2 .8-2 .8-.8 2-.8-2-2-.8 2-.8.8-2z" />
                  <path d="M5.5 15.5l.5 1.4 1.4.6-1.4.5-.5 1.5-.6-1.5-1.4-.5 1.4-.6.6-1.4z" />
                """,
            recommended: true
        ),
        AgentMeta(
            "cursor", "Cursor", "Anysphere",
            "AI-first IDE forked from VS Code. SSG enforces guardrails on Cursor’s agent actions and slash commands.",
            accent: "#a3a3a3",
            glyph: """
                  <path d="M5 3l13 9-6.4 1.6L9 21 5 3z" />
                """
        ),
        AgentMeta(
            "copilot", "GitHub Copilot", "GitHub",
            "VS Code’s agent mode. SSG inspects tool calls before they hit the file system or terminal.",
            accent: "#a78bfa",
            glyph: """
                  <path d="M4 14c0-2 1-5 3-6.5 1.5-1 3-1 5-1s3.5 0 5 1c2 1.5 3 4.5 3 6.5v3a3 3 0 0 1-3 3H7a3 3 0 0 1-3-3v-3z" />
                  <circle cx="9" cy="14" r="1.2" />
                  <circle cx="15" cy="14" r="1.2" />
                  <path d="M12 4v3" />
                """
        ),
        AgentMeta(
            "codex", "ChatGPT (Codex)", "OpenAI",
            "OpenAI’s coding agent. SSG watches what happens when the agent runs, and can add extra tools.",
            accent: "#10b981",
            glyph: """
                  <circle cx="12" cy="12" r="9" />
                  <path d="M12 3a9 9 0 0 1 0 18M12 3a9 9 0 0 0 0 18" />
                  <path d="M3 12h18" />
                """
        ),
        AgentMeta(
            "grok", "Grok Build", "xAI",
            "xAI’s coding agent. SSG watches what happens when the agent runs.",
            accent: "#38bdf8",
            glyph: """
                  <path d="M12 2l1.2 6.2L20 12l-6.8 3.8L12 22l-1.2-6.2L4 12l6.8-3.8L12 2z" />
                """
        ),
        AgentMeta(
            "grok-bot", "Grok Bot", "xAI",
            "Grok inside Cursor. SSG watches what happens when the agent runs.",
            accent: "#a3e635",
            glyph: """
                  <rect x="4" y="5" width="16" height="14" rx="3" />
                  <circle cx="9" cy="12" r="1.2" />
                  <circle cx="15" cy="12" r="1.2" />
                """
        ),
        AgentMeta(
            "antigravity", "Antigravity", "Google Labs",
            "Agentic IDE from Google Labs. SSG governs the agent tray’s tool calls and code-mutation queue.",
            accent: "#fb7185",
            glyph: """
                  <path d="M12 3v14" />
                  <path d="M6 9l6-6 6 6" />
                  <path d="M4 21h16" />
                """
        ),
        AgentMeta(
            "pi", "Pi", "Inflection",
            "Conversational coding harness. SSG governs Pi via shell + Node/Python hooks and the ssg-governance MCP server.",
            accent: "#c084fc",
            glyph: """
                  <path d="M4 7h16" />
                  <path d="M8 7v13" />
                  <path d="M16 7v10c0 2 1 3 3 3" />
                  <path d="M11 13c-.5 4-2 7-4 7" />
                """
        ),
        AgentMeta(
            "aider", "Aider", "paul-gauthier",
            "Terminal pair-programming with git-aware edits. SSG wraps aider’s shell and runtime so every command and edit is governed.",
            accent: "#f97316",
            glyph: """
                  <path d="M4 20l8-16 8 16" />
                  <path d="M7.5 14h9" />
                """
        ),
        AgentMeta(
            "opencode", "OpenCode", "opencode-ai",
            "Open-source coding TUI with first-class MCP. SSG registers the ssg-governance MCP server so opencode calls ssg_evaluate before every tool.",
            accent: "#22d3ee",
            glyph: """
                  <rect x="3" y="5" width="18" height="14" rx="2" />
                  <path d="M8 10l-2 2 2 2" />
                  <path d="M16 10l2 2-2 2" />
                  <path d="M14 9l-4 6" />
                """
        ),
        AgentMeta(
            "replit", "Replit", "Replit",
            "Cloud IDE + Agent. SSG ships a one-click MCP install link so the Replit Agent calls ssg_evaluate before every tool.",
            accent: "#f26207",
            glyph: """
                  <path d="M5 4h6v6H5z" />
                  <path d="M11 10h6v6h-6z" />
                  <path d="M5 16h6v4H5z" />
                """
        ),
        AgentMeta(
            "generic", "Other / Generic", "BYO agent",
            "Any AI client that can pipe JSON to a subprocess. Wire stdin/stdout to `ssg hook eval`.",
            accent: "#fbbf24",
            glyph: """
                  <rect x="3" y="4" width="18" height="16" rx="2.5" />
                  <path d="M7 10l3 2-3 2" />
                  <path d="M12 14h5" />
                """
        ),
    ]
}
