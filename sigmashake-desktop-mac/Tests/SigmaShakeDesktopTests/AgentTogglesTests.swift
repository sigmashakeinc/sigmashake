import Foundation
import XCTest

@testable import SigmaShakeDesktop

final class AgentTogglesTests: SSDTestCase {

    private func togglePath() -> String {
        (sandbox.home as NSString).appendingPathComponent("agent-toggles.json")
    }

    private func readToggleFile() -> [String: Any]? {
        let p = togglePath()
        guard let data = FileManager.default.contents(atPath: p),
            let obj = try? JSONSerialization.jsonObject(with: data) as? [String: Any]
        else { return nil }
        return obj
    }

    func testHookCatalogHasStableIds() {
        let ids = AgentToggles.hookCatalog.map { $0.id }
        XCTAssertEqual(
            ids,
            [
                "PreToolUse", "PostToolUse", "UserPromptSubmit", "SessionStart",
                "PreCompact", "SessionEnd", "Stop", "SubagentStop",
            ])
        XCTAssertEqual(ids.count, 8)
        XCTAssertEqual(Set(ids).count, 8, "ids unique")
        let pre = AgentToggles.hookCatalog.first { $0.id == "PreToolUse" }
        XCTAssertNotNil(pre)
        XCTAssertEqual(pre?.label, "Pre-tool gate")
        XCTAssertEqual(pre?.impact, "required")
        XCTAssertFalse(pre?.description.isEmpty ?? true)
        XCTAssertFalse(pre?.whyNeeded.isEmpty ?? true)
        XCTAssertFalse(pre?.metric.isEmpty ?? true)
    }

    func testHookCatalogImpactValues() {
        let byId = Dictionary(uniqueKeysWithValues: AgentToggles.hookCatalog.map { ($0.id, $0) })
        XCTAssertEqual(byId["PreToolUse"]?.impact, "required")
        XCTAssertEqual(byId["PostToolUse"]?.impact, "recommended")
        XCTAssertEqual(byId["UserPromptSubmit"]?.impact, "recommended")
        XCTAssertEqual(byId["SessionStart"]?.impact, "recommended")
        XCTAssertEqual(byId["PreCompact"]?.impact, "optional")
        XCTAssertEqual(byId["SessionEnd"]?.impact, "optional")
        XCTAssertEqual(byId["Stop"]?.impact, "optional")
        XCTAssertEqual(byId["SubagentStop"]?.impact, "optional")
    }

    func testMcpToolGroups() {
        let ids = AgentToggles.mcpToolGroups.map { $0.id }
        XCTAssertEqual(ids, ["core", "fleet", "onboarding", "orch", "coder"])
        XCTAssertEqual(AgentToggles.mcpToolGroups.first { $0.id == "core" }?.label, "Core")
        XCTAssertEqual(AgentToggles.mcpToolGroups.first { $0.id == "coder" }?.label, "Coder Bridge")
    }

    func testMcpCatalog() {
        XCTAssertEqual(AgentToggles.mcpCatalog.count, 1)
        let gov = AgentToggles.mcpCatalog.first
        XCTAssertEqual(gov?.id, "ssg-governance")
        XCTAssertEqual(gov?.label, "SSG Governance MCP")
        XCTAssertEqual(gov?.impact, "required")
        XCTAssertEqual(gov?.toolGroups.count, 5)
        XCTAssertFalse(gov?.whyNeeded.isEmpty ?? true)
        XCTAssertFalse(gov?.metric.isEmpty ?? true)
    }

    func testHookApplicabilityClaudeCodeGetsAllHooks() {
        let claude = AgentToggles.hookApplicability["claude-code"]
        XCTAssertEqual(claude?.count, 8)
        XCTAssertEqual(claude, AgentToggles.hookCatalog.map { $0.id })
    }

    func testHookApplicabilityMatrixPerAgent() {
        let codex = AgentToggles.hookApplicability["codex"]
        XCTAssertEqual(
            codex,
            AgentToggles.hookCatalog.filter { $0.id != "SessionEnd" }.map { $0.id })
        XCTAssertFalse(codex?.contains("SessionEnd") ?? true)

        for agent in [
            "cursor", "copilot", "antigravity",
            "pi", "aider", "opencode", "replit", "generic",
        ] {
            XCTAssertEqual(AgentToggles.hookApplicability[agent], [], "\(agent) gets no hooks")
        }
    }

    func testMcpApplicability() {
        XCTAssertEqual(AgentToggles.mcpApplicability["claude-code"], [])
        XCTAssertEqual(AgentToggles.mcpApplicability["cursor"], ["ssg-governance"])
        XCTAssertEqual(AgentToggles.mcpApplicability["copilot"], ["ssg-governance"])
        XCTAssertEqual(AgentToggles.mcpApplicability["codex"], ["ssg-governance"])
        XCTAssertEqual(AgentToggles.mcpApplicability["antigravity"], ["ssg-governance"])
        XCTAssertEqual(AgentToggles.mcpApplicability["pi"], ["ssg-governance"])
        XCTAssertEqual(AgentToggles.mcpApplicability["opencode"], ["ssg-governance"])
        XCTAssertEqual(AgentToggles.mcpApplicability["replit"], ["ssg-governance"])
        XCTAssertEqual(AgentToggles.mcpApplicability["aider"], [])
        XCTAssertEqual(AgentToggles.mcpApplicability["generic"], [])
    }

    func testCatalogJSONShape() {
        let json = AgentToggles.catalogJSON()
        XCTAssertNotNil(json["hooks"])
        XCTAssertNotNil(json["mcp"])
        XCTAssertNotNil(json["hookApplicability"])
        XCTAssertNotNil(json["mcpApplicability"])

        let hooks = json["hooks"] as? [[String: Any]]
        XCTAssertEqual(hooks?.count, 8)
        let firstHook = hooks?.first
        XCTAssertEqual(firstHook?["id"] as? String, "PreToolUse")
        XCTAssertEqual(firstHook?["label"] as? String, "Pre-tool gate")
        XCTAssertEqual(firstHook?["impact"] as? String, "required")
        XCTAssertNotNil(firstHook?["description"])
        XCTAssertNotNil(firstHook?["whyNeeded"])
        XCTAssertNotNil(firstHook?["metric"])
    }

    func testCatalogJSONMcpEntryShape() {
        let json = AgentToggles.catalogJSON()
        let mcp = json["mcp"] as? [[String: Any]]
        XCTAssertEqual(mcp?.count, 1)
        let gov = mcp?.first
        XCTAssertEqual(gov?["id"] as? String, "ssg-governance")
        XCTAssertEqual(gov?["label"] as? String, "SSG Governance MCP")
        XCTAssertEqual(gov?["impact"] as? String, "required")
        let groups = gov?["toolGroups"] as? [[String: Any]]
        XCTAssertEqual(groups?.count, 5)
        XCTAssertEqual(groups?.first?["id"] as? String, "core")
        XCTAssertEqual(groups?.first?["label"] as? String, "Core")
    }

    func testCatalogJSONApplicabilityMaps() {
        let json = AgentToggles.catalogJSON()
        let hookApp = json["hookApplicability"] as? [String: [String]]
        XCTAssertEqual(hookApp?["claude-code"]?.count, 8)
        XCTAssertEqual(hookApp?["cursor"], [])

        let mcpApp = json["mcpApplicability"] as? [String: [String]]
        XCTAssertEqual(mcpApp?["cursor"], ["ssg-governance"])
        XCTAssertEqual(mcpApp?["claude-code"], [])
    }

    func testGetAgentTogglesNoFileClaudeCodeAllTrue() {
        XCTAssertFalse(FileManager.default.fileExists(atPath: togglePath()))
        let result = AgentToggles.getAgentToggles(agentId: "claude-code")
        XCTAssertEqual(result["ok"] as? Bool, true)
        XCTAssertNil(result["fallbackUsed"], "missing file is not corruption")
        XCTAssertNotNil(result["catalog"])

        let resolved = result["resolved"] as? [String: Any]
        let hooks = resolved?["hooks"] as? [String: Any]
        XCTAssertEqual(hooks?.count, 8)
        for (_, v) in hooks ?? [:] {
            XCTAssertEqual(v as? Bool, true, "every default hook is on")
        }
        let mcp = resolved?["mcp"] as? [String: Any]
        XCTAssertEqual(mcp?.count, 0)
    }

    func testGetAgentTogglesNoFileMcpAgentDefaults() {
        let result = AgentToggles.getAgentToggles(agentId: "cursor")
        XCTAssertEqual(result["ok"] as? Bool, true)
        XCTAssertNil(result["fallbackUsed"])
        let resolved = result["resolved"] as? [String: Any]
        let hooks = resolved?["hooks"] as? [String: Any]
        XCTAssertEqual(hooks?.count, 0)
        let mcp = resolved?["mcp"] as? [String: Any]
        let gov = mcp?["ssg-governance"] as? [String: Any]
        XCTAssertEqual(gov?["enabled"] as? Bool, true)
        XCTAssertEqual(gov?["toolGroups"] as? [String], ["core"])
    }

    func testGetAgentTogglesUnknownAgentEmptyResolved() {
        let result = AgentToggles.getAgentToggles(agentId: "does-not-exist")
        XCTAssertEqual(result["ok"] as? Bool, true)
        let resolved = result["resolved"] as? [String: Any]
        XCTAssertEqual((resolved?["hooks"] as? [String: Any])?.count, 0)
        XCTAssertEqual((resolved?["mcp"] as? [String: Any])?.count, 0)
    }

    func testGetAgentTogglesCorruptFileFallback() {
        sandbox.write("agent-toggles.json", "{bad")
        let result = AgentToggles.getAgentToggles(agentId: "claude-code")
        XCTAssertEqual(result["ok"] as? Bool, true)
        XCTAssertEqual(result["fallbackUsed"] as? Bool, true)
        XCTAssertNotNil(result["catalog"])
        let resolved = result["resolved"] as? [String: Any]
        let hooks = resolved?["hooks"] as? [String: Any]
        XCTAssertEqual(hooks?.count, 8)
        for (_, v) in hooks ?? [:] { XCTAssertEqual(v as? Bool, true) }
    }

    func testGetAgentTogglesValidJSONButWrongTypeFallback() {
        sandbox.write("agent-toggles.json", "[1,2,3]")
        let result = AgentToggles.getAgentToggles(agentId: "claude-code")
        XCTAssertEqual(result["fallbackUsed"] as? Bool, true)
    }

    func testGetAgentTogglesMissingAgentsKeyFallback() {
        sandbox.write("agent-toggles.json", "{\"version\":1}")
        let result = AgentToggles.getAgentToggles(agentId: "claude-code")
        XCTAssertEqual(result["fallbackUsed"] as? Bool, true)
    }

    func testGetAgentTogglesVersionMismatchFallback() {
        sandbox.write(
            "agent-toggles.json",
            "{\"version\":2,\"agents\":{\"claude-code\":{\"hooks\":{\"PreToolUse\":false}}}}")
        let result = AgentToggles.getAgentToggles(agentId: "claude-code")
        XCTAssertEqual(result["ok"] as? Bool, true)
        XCTAssertEqual(result["fallbackUsed"] as? Bool, true)
        let resolved = result["resolved"] as? [String: Any]
        let hooks = resolved?["hooks"] as? [String: Any]
        XCTAssertEqual(hooks?["PreToolUse"] as? Bool, true)
    }

    func testGetAgentTogglesPersistedHookFalseMerges() {
        sandbox.write(
            "agent-toggles.json",
            "{\"version\":1,\"agents\":{\"claude-code\":{\"hooks\":{\"PreToolUse\":false}}}}")
        let result = AgentToggles.getAgentToggles(agentId: "claude-code")
        XCTAssertEqual(result["ok"] as? Bool, true)
        XCTAssertNil(result["fallbackUsed"], "valid file is not a fallback")
        let resolved = result["resolved"] as? [String: Any]
        let hooks = resolved?["hooks"] as? [String: Any]
        XCTAssertEqual(hooks?.count, 8)
        XCTAssertEqual(hooks?["PreToolUse"] as? Bool, false)
        XCTAssertEqual(hooks?["PostToolUse"] as? Bool, true, "unset hooks stay default-on")
    }

    func testGetAgentTogglesNonBoolHookValueFallsBackToTrue() {
        sandbox.write(
            "agent-toggles.json",
            "{\"version\":1,\"agents\":{\"claude-code\":{\"hooks\":{\"PreToolUse\":\"nope\"}}}}")
        let result = AgentToggles.getAgentToggles(agentId: "claude-code")
        let resolved = result["resolved"] as? [String: Any]
        let hooks = resolved?["hooks"] as? [String: Any]
        XCTAssertEqual(hooks?["PreToolUse"] as? Bool, true)
    }

    func testGetAgentTogglesPersistedMcpDisabledWithGroups() {
        sandbox.write(
            "agent-toggles.json",
            """
            {"version":1,"agents":{"cursor":{"mcp":{"ssg-governance":\
            {"enabled":false,"toolGroups":["core","fleet"]}}}}}
            """)
        let result = AgentToggles.getAgentToggles(agentId: "cursor")
        XCTAssertNil(result["fallbackUsed"])
        let resolved = result["resolved"] as? [String: Any]
        let mcp = resolved?["mcp"] as? [String: Any]
        let gov = mcp?["ssg-governance"] as? [String: Any]
        XCTAssertEqual(gov?["enabled"] as? Bool, false)
        XCTAssertEqual(gov?["toolGroups"] as? [String], ["core", "fleet"])
    }

    func testGetAgentTogglesMcpMissingEntryUsesDefaults() {
        sandbox.write(
            "agent-toggles.json",
            "{\"version\":1,\"agents\":{\"cursor\":{\"hooks\":{}}}}")
        let result = AgentToggles.getAgentToggles(agentId: "cursor")
        let resolved = result["resolved"] as? [String: Any]
        let gov = (resolved?["mcp"] as? [String: Any])?["ssg-governance"] as? [String: Any]
        XCTAssertEqual(gov?["enabled"] as? Bool, true)
        XCTAssertEqual(gov?["toolGroups"] as? [String], ["core"])
    }

    func testGetAgentTogglesMcpNonStringGroupsFilteredOut() {
        sandbox.write(
            "agent-toggles.json",
            """
            {"version":1,"agents":{"cursor":{"mcp":{"ssg-governance":\
            {"enabled":true,"toolGroups":["core",7,"orch"]}}}}}
            """)
        let result = AgentToggles.getAgentToggles(agentId: "cursor")
        let gov =
            ((result["resolved"] as? [String: Any])?["mcp"]
            as? [String: Any])?["ssg-governance"] as? [String: Any]
        XCTAssertEqual(gov?["toolGroups"] as? [String], ["core", "orch"])
    }

    func testGetAgentTogglesVersionAsNumberFloatStillValid() {
        sandbox.write(
            "agent-toggles.json",
            "{\"version\":1,\"agents\":{\"claude-code\":{\"hooks\":{\"Stop\":false}}}}")
        let result = AgentToggles.getAgentToggles(agentId: "claude-code")
        XCTAssertNil(result["fallbackUsed"])
        let hooks = (result["resolved"] as? [String: Any])?["hooks"] as? [String: Any]
        XCTAssertEqual(hooks?["Stop"] as? Bool, false)
    }

    func testSetAgentTogglesHookOk() {
        let result = AgentToggles.setAgentToggles(
            agentId: "claude-code", changes: ["hooks": ["PreToolUse": false]])
        XCTAssertEqual(result["ok"] as? Bool, true)
        XCTAssertNil(result["error"])
        XCTAssertTrue(FileManager.default.fileExists(atPath: togglePath()))
    }

    func testSetThenGetHookFalsePersists() {
        _ = AgentToggles.setAgentToggles(
            agentId: "claude-code", changes: ["hooks": ["PreToolUse": false]])
        let result = AgentToggles.getAgentToggles(agentId: "claude-code")
        XCTAssertNil(result["fallbackUsed"])
        let hooks = (result["resolved"] as? [String: Any])?["hooks"] as? [String: Any]
        XCTAssertEqual(hooks?["PreToolUse"] as? Bool, false)
        XCTAssertEqual(hooks?["PostToolUse"] as? Bool, true)
    }

    func testSetWritesValidV1File() {
        _ = AgentToggles.setAgentToggles(
            agentId: "claude-code", changes: ["hooks": ["PreToolUse": false]])
        let file = readToggleFile()
        XCTAssertEqual((file?["version"] as? NSNumber)?.intValue, 1)
        let agents = file?["agents"] as? [String: Any]
        let claude = agents?["claude-code"] as? [String: Any]
        let hooks = claude?["hooks"] as? [String: Any]
        XCTAssertEqual(hooks?["PreToolUse"] as? Bool, false)
    }

    func testSetHookShallowMergePreservesOtherHooks() {
        _ = AgentToggles.setAgentToggles(
            agentId: "claude-code", changes: ["hooks": ["PreToolUse": false]])
        _ = AgentToggles.setAgentToggles(
            agentId: "claude-code", changes: ["hooks": ["PostToolUse": false]])
        let result = AgentToggles.getAgentToggles(agentId: "claude-code")
        let hooks = (result["resolved"] as? [String: Any])?["hooks"] as? [String: Any]
        XCTAssertEqual(hooks?["PreToolUse"] as? Bool, false)
        XCTAssertEqual(hooks?["PostToolUse"] as? Bool, false)
        XCTAssertEqual(hooks?["Stop"] as? Bool, true)
    }

    func testSetMultipleAgentsCoexist() {
        _ = AgentToggles.setAgentToggles(
            agentId: "claude-code", changes: ["hooks": ["PreToolUse": false]])
        _ = AgentToggles.setAgentToggles(
            agentId: "cursor",
            changes: ["mcp": ["ssg-governance": ["enabled": false]]])
        let agents = readToggleFile()?["agents"] as? [String: Any]
        XCTAssertNotNil(agents?["claude-code"])
        XCTAssertNotNil(agents?["cursor"])
        let claude = AgentToggles.getAgentToggles(agentId: "claude-code")
        let hooks = (claude["resolved"] as? [String: Any])?["hooks"] as? [String: Any]
        XCTAssertEqual(hooks?["PreToolUse"] as? Bool, false)
    }

    func testSetMcpRoundTrip() {
        let result = AgentToggles.setAgentToggles(
            agentId: "cursor",
            changes: [
                "mcp": [
                    "ssg-governance":
                        ["enabled": false, "toolGroups": ["core", "fleet"]]
                ]
            ])
        XCTAssertEqual(result["ok"] as? Bool, true)

        let got = AgentToggles.getAgentToggles(agentId: "cursor")
        XCTAssertNil(got["fallbackUsed"])
        let gov =
            ((got["resolved"] as? [String: Any])?["mcp"]
            as? [String: Any])?["ssg-governance"] as? [String: Any]
        XCTAssertEqual(gov?["enabled"] as? Bool, false)
        XCTAssertEqual(gov?["toolGroups"] as? [String], ["core", "fleet"])
    }

    func testSetMcpPatchMergeShallow() {
        _ = AgentToggles.setAgentToggles(
            agentId: "cursor",
            changes: [
                "mcp": [
                    "ssg-governance":
                        ["enabled": true, "toolGroups": ["core", "fleet", "orch"]]
                ]
            ])
        _ = AgentToggles.setAgentToggles(
            agentId: "cursor",
            changes: ["mcp": ["ssg-governance": ["enabled": false]]])
        let got = AgentToggles.getAgentToggles(agentId: "cursor")
        let gov =
            ((got["resolved"] as? [String: Any])?["mcp"]
            as? [String: Any])?["ssg-governance"] as? [String: Any]
        XCTAssertEqual(gov?["enabled"] as? Bool, false)
        XCTAssertEqual(gov?["toolGroups"] as? [String], ["core", "fleet", "orch"])
    }

    func testSetMcpNewServerSeedsFromDefaultThenPatches() {
        _ = AgentToggles.setAgentToggles(
            agentId: "cursor",
            changes: ["mcp": ["ssg-governance": ["toolGroups": ["fleet"]]]])
        let got = AgentToggles.getAgentToggles(agentId: "cursor")
        let gov =
            ((got["resolved"] as? [String: Any])?["mcp"]
            as? [String: Any])?["ssg-governance"] as? [String: Any]
        XCTAssertEqual(gov?["enabled"] as? Bool, true)
        XCTAssertEqual(gov?["toolGroups"] as? [String], ["fleet"])
    }

    func testSetMcpNonDictPatchIsSkipped() {
        let result = AgentToggles.setAgentToggles(
            agentId: "cursor",
            changes: ["mcp": ["ssg-governance": "not-a-dict"]])
        XCTAssertEqual(result["ok"] as? Bool, true)
        let got = AgentToggles.getAgentToggles(agentId: "cursor")
        let gov =
            ((got["resolved"] as? [String: Any])?["mcp"]
            as? [String: Any])?["ssg-governance"] as? [String: Any]
        XCTAssertEqual(gov?["enabled"] as? Bool, true)
        XCTAssertEqual(gov?["toolGroups"] as? [String], ["core"])
    }

    func testSetBothHooksAndMcpInOneCall() {
        let result = AgentToggles.setAgentToggles(
            agentId: "cursor",
            changes: [
                "hooks": ["SomethingCustom": true],
                "mcp": ["ssg-governance": ["enabled": false]],
            ])
        XCTAssertEqual(result["ok"] as? Bool, true)
        let agents = readToggleFile()?["agents"] as? [String: Any]
        let cursor = agents?["cursor"] as? [String: Any]
        XCTAssertNotNil(cursor?["hooks"])
        XCTAssertNotNil(cursor?["mcp"])
        let got = AgentToggles.getAgentToggles(agentId: "cursor")
        let gov =
            ((got["resolved"] as? [String: Any])?["mcp"]
            as? [String: Any])?["ssg-governance"] as? [String: Any]
        XCTAssertEqual(gov?["enabled"] as? Bool, false)
    }

    func testSetEmptyChangesIsOkAndSeedsAgentEntry() {
        let result = AgentToggles.setAgentToggles(agentId: "codex", changes: [:])
        XCTAssertEqual(result["ok"] as? Bool, true)
        let agents = readToggleFile()?["agents"] as? [String: Any]
        XCTAssertNotNil(agents?["codex"])
    }

    func testSetOverCorruptFileReseedsV1() {
        sandbox.write("agent-toggles.json", "{bad")
        let result = AgentToggles.setAgentToggles(
            agentId: "claude-code", changes: ["hooks": ["PreToolUse": false]])
        XCTAssertEqual(result["ok"] as? Bool, true)
        let file = readToggleFile()
        XCTAssertEqual((file?["version"] as? NSNumber)?.intValue, 1)
        let hooks =
            ((file?["agents"] as? [String: Any])?["claude-code"]
            as? [String: Any])?["hooks"] as? [String: Any]
        XCTAssertEqual(hooks?["PreToolUse"] as? Bool, false)
    }

    func testSetOverWrongVersionFileDiscardsOldAgents() {
        sandbox.write(
            "agent-toggles.json",
            "{\"version\":2,\"agents\":{\"cursor\":{\"hooks\":{\"X\":true}}}}")
        _ = AgentToggles.setAgentToggles(
            agentId: "claude-code", changes: ["hooks": ["PreToolUse": false]])
        let agents = readToggleFile()?["agents"] as? [String: Any]
        XCTAssertNotNil(agents?["claude-code"])
        XCTAssertNil(agents?["cursor"], "old v2 agents discarded on reseed")
        XCTAssertEqual((readToggleFile()?["version"] as? NSNumber)?.intValue, 1)
    }

    func testSetTwiceUsesAtomicReplacePath() {
        _ = AgentToggles.setAgentToggles(
            agentId: "claude-code", changes: ["hooks": ["PreToolUse": false]])
        XCTAssertTrue(FileManager.default.fileExists(atPath: togglePath()))
        _ = AgentToggles.setAgentToggles(
            agentId: "claude-code", changes: ["hooks": ["Stop": false]])
        XCTAssertFalse(
            FileManager.default.fileExists(atPath: togglePath() + ".tmp"),
            "temp file cleaned up after atomic replace")
        let result = AgentToggles.getAgentToggles(agentId: "claude-code")
        let hooks = (result["resolved"] as? [String: Any])?["hooks"] as? [String: Any]
        XCTAssertEqual(hooks?["PreToolUse"] as? Bool, false)
        XCTAssertEqual(hooks?["Stop"] as? Bool, false)
    }

    func testSetOverExistingValidFilePreservesV1AndMerges() {
        sandbox.write(
            "agent-toggles.json",
            "{\"version\":1,\"agents\":{\"codex\":{\"mcp\":{\"ssg-governance\":{\"enabled\":false}}}}}")
        _ = AgentToggles.setAgentToggles(
            agentId: "claude-code", changes: ["hooks": ["PreToolUse": false]])
        let agents = readToggleFile()?["agents"] as? [String: Any]
        XCTAssertNotNil(agents?["codex"], "pre-existing agent preserved")
        XCTAssertNotNil(agents?["claude-code"])
        let cdx = AgentToggles.getAgentToggles(agentId: "codex")
        let gov =
            ((cdx["resolved"] as? [String: Any])?["mcp"]
            as? [String: Any])?["ssg-governance"] as? [String: Any]
        XCTAssertEqual(gov?["enabled"] as? Bool, false)
    }
}
