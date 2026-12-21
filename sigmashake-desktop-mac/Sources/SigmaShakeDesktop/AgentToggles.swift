import Foundation

enum AgentToggles {

    struct Hook {
        let id: String
        let label: String
        let description: String
        let whyNeeded: String
        let impact: String
        let metric: String
    }

    struct ToolGroup {
        let id: String
        let label: String
    }

    struct Mcp {
        let id: String
        let label: String
        let toolGroups: [ToolGroup]
        let whyNeeded: String
        let impact: String
        let metric: String
    }

    static let hookCatalog: [Hook] = [
        Hook(
            id: "PreToolUse", label: "Pre-tool gate",
            description: "Evaluates every tool call against governance rules before it runs.",
            whyNeeded:
                "This is how SSG actually blocks anything. Without it, rules are loaded but never consulted — a rule that says \"deny rm -rf /\" will not stop the call from running.",
            impact: "required", metric: "Median eval < 2ms · blocks 100% of denied calls"
        ),
        Hook(
            id: "PostToolUse", label: "Post-tool feed",
            description: "Sends tool results to the dashboard graph after each tool call.",
            whyNeeded:
                "Powers the session graph, blocked-commands view, and the dashboard timeline. Without it the dashboard stays empty and audit replay loses tool outputs.",
            impact: "recommended", metric: "Powers the session graph + audit replay"
        ),
        Hook(
            id: "UserPromptSubmit", label: "Health check",
            description: "Verifies the ssg daemon is running at the start of each user prompt.",
            whyNeeded:
                "If the daemon crashed, every later PreToolUse silently no-ops and the agent runs ungoverned. This hook surfaces \"daemon down\" before you give the agent a new task.",
            impact: "recommended", metric: "~1 check per prompt · fails open on daemon down"
        ),
        Hook(
            id: "SessionStart", label: "Session start",
            description: "Emits a session-open audit row and self-heals settings on session startup.",
            whyNeeded:
                "Anchors every later audit row to a session. Also re-applies the rules-active banner and repairs settings.json if Claude Code overwrote SSG's hook block.",
            impact: "recommended", metric: "Self-heals settings.json · banner shown on launch"
        ),
        Hook(
            id: "PreCompact", label: "Pre-compact",
            description: "Runs before context compaction so governance state is saved.",
            whyNeeded:
                "Snapshots pending approvals + active session id before Claude Code compacts the conversation, so post-compact tool calls stay attached to the right audit thread.",
            impact: "optional", metric: "Preserves audit continuity across compactions"
        ),
        Hook(
            id: "SessionEnd", label: "Session end",
            description: "Emits a session-close audit row when the session ends.",
            whyNeeded:
                "Closes the audit envelope cleanly so the dashboard knows the session ended (vs. crashed). Affects session-duration metrics and the \"active sessions\" counter.",
            impact: "optional", metric: "Marks sessions closed in the dashboard"
        ),
        Hook(
            id: "Stop", label: "Stop marker",
            description: "Records a completion marker when the agent finishes a task.",
            whyNeeded:
                "Used by the dashboard's session timeline to mark turn boundaries. Lets the analytics view group tool calls by turn instead of treating one long session as a single blob.",
            impact: "optional", metric: "Turn boundaries in the session timeline"
        ),
        Hook(
            id: "SubagentStop", label: "Subagent stop",
            description: "Records a completion marker when a spawned subagent finishes.",
            whyNeeded:
                "Same as Stop but for Task-spawned subagents. Without it, subagent activity is attributed to the parent and the dashboard's \"agents per session\" count is wrong.",
            impact: "optional", metric: "Attributes subagent work correctly"
        ),
    ]

    static let mcpToolGroups: [ToolGroup] = [
        ToolGroup(id: "core", label: "Core"),
        ToolGroup(id: "fleet", label: "Fleet"),
        ToolGroup(id: "onboarding", label: "Onboarding"),
        ToolGroup(id: "orch", label: "Orchestrator"),
        ToolGroup(id: "coder", label: "Coder Bridge"),
    ]

    static let mcpCatalog: [Mcp] = [
        Mcp(
            id: "ssg-governance", label: "SSG Governance MCP",
            toolGroups: mcpToolGroups,
            whyNeeded:
                "For agents without a PreToolUse hook (Cursor, Copilot, …) this MCP is the ONLY way SSG can be consulted — the agent has to call ssg_evaluate itself before running a tool. Disabling it leaves the agent ungoverned.",
            impact: "required", metric: "Exposes ssg_evaluate · the only gate for non-Claude agents"
        )
    ]

    static let hookApplicability: [String: [String]] = [
        "claude-code": hookCatalog.map { $0.id },
        "cursor": [], "copilot": [],
        "codex": hookCatalog.filter { $0.id != "SessionEnd" }.map { $0.id },
        "antigravity": [],
        "pi": [], "aider": [], "opencode": [], "replit": [], "generic": [],
    ]

    static let mcpApplicability: [String: [String]] = [
        "claude-code": [],
        "cursor": ["ssg-governance"], "copilot": ["ssg-governance"], "codex": ["ssg-governance"],
        "antigravity": ["ssg-governance"], "pi": ["ssg-governance"],
        "aider": [], "opencode": ["ssg-governance"], "replit": ["ssg-governance"], "generic": [],
    ]

    static func catalogJSON() -> [String: Any] {
        [
            "hooks": hookCatalog.map { h in
                [
                    "id": h.id, "label": h.label, "description": h.description,
                    "whyNeeded": h.whyNeeded, "impact": h.impact, "metric": h.metric,
                ]
            },
            "mcp": mcpCatalog.map { s in
                [
                    "id": s.id, "label": s.label,
                    "toolGroups": s.toolGroups.map { ["id": $0.id, "label": $0.label] },
                    "whyNeeded": s.whyNeeded, "impact": s.impact, "metric": s.metric,
                ] as [String: Any]
            },
            "hookApplicability": hookApplicability,
            "mcpApplicability": mcpApplicability,
        ]
    }

    static func getAgentToggles(agentId: String) -> [String: Any] {
        let catalog = catalogJSON()
        if let resolved = loadResolved(agentId: agentId) {
            return ["ok": true, "catalog": catalog, "resolved": resolved]
        }
        return [
            "ok": true, "catalog": catalog,
            "resolved": defaultResolved(agentId: agentId), "fallbackUsed": true,
        ]
    }

    static func setAgentToggles(agentId: String, changes: [String: Any]) -> [String: Any] {
        do {
            try save(agentId: agentId, changes: changes)
            return ["ok": true]
        } catch {
            return ["ok": false, "error": "\(error)"]
        }
    }

    private static var globalTogglePath: String {
        (Paths.sigmashakeHome() as NSString).appendingPathComponent("agent-toggles.json")
    }

    private static func loadResolved(agentId: String) -> [String: Any]? {
        let path = globalTogglePath
        guard FileManager.default.fileExists(atPath: path) else {
            return defaultResolved(agentId: agentId)
        }
        guard let data = FileManager.default.contents(atPath: path),
            let raw = try? JSONSerialization.jsonObject(with: data) as? [String: Any],
            (raw["version"] as? NSNumber)?.intValue == 1,
            let agents = raw["agents"] as? [String: Any]
        else {
            return nil
        }
        let agent = agents[agentId] as? [String: Any]
        let savedHooks = agent?["hooks"] as? [String: Any]
        let savedMcp = agent?["mcp"] as? [String: Any]

        var hooks: [String: Any] = [:]
        for id in hookApplicability[agentId] ?? [] {
            hooks[id] = (savedHooks?[id] as? Bool) ?? true
        }
        var mcp: [String: Any] = [:]
        for id in mcpApplicability[agentId] ?? [] {
            let entry = savedMcp?[id] as? [String: Any]
            let enabled = (entry?["enabled"] as? Bool) ?? true
            let groups = (entry?["toolGroups"] as? [Any])?.compactMap { $0 as? String } ?? ["core"]
            mcp[id] = ["enabled": enabled, "toolGroups": groups]
        }
        return ["hooks": hooks, "mcp": mcp]
    }

    private static func defaultResolved(agentId: String) -> [String: Any] {
        var hooks: [String: Any] = [:]
        for id in hookApplicability[agentId] ?? [] { hooks[id] = true }
        var mcp: [String: Any] = [:]
        for id in mcpApplicability[agentId] ?? [] {
            mcp[id] = ["enabled": true, "toolGroups": ["core"]]
        }
        return ["hooks": hooks, "mcp": mcp]
    }

    private static func save(agentId: String, changes: [String: Any]) throws {
        let path = globalTogglePath
        var file: [String: Any] = ["version": 1, "agents": [String: Any]()]
        if FileManager.default.fileExists(atPath: path),
            let data = FileManager.default.contents(atPath: path),
            let raw = try? JSONSerialization.jsonObject(with: data) as? [String: Any],
            (raw["version"] as? NSNumber)?.intValue == 1
        {
            file = raw
            if file["agents"] == nil { file["agents"] = [String: Any]() }
        }

        var agents = (file["agents"] as? [String: Any]) ?? [:]
        var agentEntry = (agents[agentId] as? [String: Any]) ?? [:]

        if let hookChanges = changes["hooks"] as? [String: Any] {
            var hooks = (agentEntry["hooks"] as? [String: Any]) ?? [:]
            for (k, v) in hookChanges { hooks[k] = v }
            agentEntry["hooks"] = hooks
        }

        if let mcpChanges = changes["mcp"] as? [String: Any] {
            var mcpEntry = (agentEntry["mcp"] as? [String: Any]) ?? [:]
            for (serverId, patchAny) in mcpChanges {
                guard let patch = patchAny as? [String: Any] else { continue }
                var current =
                    (mcpEntry[serverId] as? [String: Any])
                    ?? ["enabled": true, "toolGroups": ["core"]]
                for (k, v) in patch { current[k] = v }
                mcpEntry[serverId] = current
            }
            agentEntry["mcp"] = mcpEntry
        }

        agents[agentId] = agentEntry
        file["agents"] = agents

        let dir = (path as NSString).deletingLastPathComponent
        try FileManager.default.createDirectory(atPath: dir, withIntermediateDirectories: true)
        let out = try JSONSerialization.data(
            withJSONObject: file, options: [.prettyPrinted, .sortedKeys]
        )
        let tmp = "\(path).tmp"
        try out.write(to: URL(fileURLWithPath: tmp))
        if FileManager.default.fileExists(atPath: path) {
            _ = try FileManager.default.replaceItemAt(
                URL(fileURLWithPath: path), withItemAt: URL(fileURLWithPath: tmp)
            )
        } else {
            try FileManager.default.moveItem(atPath: tmp, toPath: path)
        }
    }
}
