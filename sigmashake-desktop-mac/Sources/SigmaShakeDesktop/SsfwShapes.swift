import Foundation
import SsfwContract

enum SsfwShapes {

    static func contractAgentToggles(fromLegacy legacy: [String: Any]) -> [String: Any] {
        var out: [String: Any] = ["ok": legacy["ok"] as? Bool ?? false]
        if let error = legacy["error"] as? String { out["error"] = error }
        if let used = legacy["fallbackUsed"] as? Bool { out["fallbackUsed"] = used }
        if let resolved = legacy["resolved"] as? [String: Any] {
            out["resolved"] = [
                "hooks": hookItems(resolved["hooks"] as? [String: Any] ?? [:]),
                "mcp": mcpItems(resolved["mcp"] as? [String: Any] ?? [:]),
            ]
        }
        return out
    }

    private static func hookItems(_ hooks: [String: Any]) -> [[String: Any]] {
        hooks.keys.sorted().compactMap { id in
            (hooks[id] as? Bool).map { ["id": id, "enabled": $0] }
        }
    }

    private static func mcpItems(_ mcp: [String: Any]) -> [[String: Any]] {
        mcp.keys.sorted().compactMap { id in
            guard let entry = mcp[id] as? [String: Any], let enabled = entry["enabled"] as? Bool else { return nil }
            let groups = (entry["toolGroups"] as? [Any])?.compactMap { $0 as? String } ?? []
            return ["id": id, "enabled": enabled, "toolGroups": groups]
        }
    }

    static func legacyChanges(fromContract changes: SetAgentTogglesParamsChanges) -> [String: Any] {
        var out: [String: Any] = [:]
        if let hooks = changes.hooks {
            var map: [String: Any] = [:]
            for item in hooks { map[item.id] = item.enabled }
            out["hooks"] = map
        }
        if let mcp = changes.mcp {
            var map: [String: Any] = [:]
            for item in mcp {
                var entry: [String: Any] = [:]
                if let enabled = item.enabled { entry["enabled"] = enabled }
                if let groups = item.toolGroups { entry["toolGroups"] = groups }
                map[item.id] = entry
            }
            out["mcp"] = map
        }
        return out
    }
}
