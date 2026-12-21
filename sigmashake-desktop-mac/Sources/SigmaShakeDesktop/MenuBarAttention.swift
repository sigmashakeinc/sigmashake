import Foundation

enum MenuBarIcon: Equatable {
    case calmShield
    case tamperShield
    case pendingAttention(pulsing: Bool)
}

struct MenuBarAttentionDecision: Equatable {
    var icon: MenuBarIcon
    var animate: Bool
    var tooltip: String
}

struct MenuBarAttentionInput {
    var pendingUpdateVersion: String?
    var pendingApprovalCount: Int?
    var protection: ProtectionStatus?
    var memoryProtection: MemoryProtectionStatus?
    var reduceMotion: Bool
}

enum MenuBarAttention {

    static let baseTooltip = "SigmaShake Desktop"

    static func isTamper(_ input: MenuBarAttentionInput) -> Bool {
        (input.protection?.isTamper ?? false) || (input.memoryProtection?.isTamper ?? false)
    }

    static func hasPending(_ input: MenuBarAttentionInput) -> Bool {
        (input.pendingApprovalCount ?? 0) > 0
    }

    static func icon(for input: MenuBarAttentionInput) -> MenuBarIcon {
        if isTamper(input) { return .tamperShield }
        if hasPending(input) { return .pendingAttention(pulsing: !input.reduceMotion) }
        return .calmShield
    }

    static func tooltip(for input: MenuBarAttentionInput) -> String {
        if let version = input.pendingUpdateVersion {
            let tag = version.isEmpty ? "" : " v\(version)"
            return "Update ready\(tag) — Restart to apply"
        }

        if input.protection?.isTamper == true {
            return "Config Guard: AI-agent config tamper detected"
        }
        if input.memoryProtection?.isTamper == true {
            return "Memory Guard: AI-agent memory tamper detected"
        }

        if let count = input.pendingApprovalCount, count > 0 {
            return "\(baseTooltip) — \(count) session(s) awaiting approval"
        }

        if let p = input.protection, p.present {
            if p.status == "attention" {
                return "Config Guard: protected config changed - review"
            } else if !p.enabled || p.status == "disabled" {
                return "Config Guard: off"
            } else if p.status == "protected" {
                return "Config Guard: protected"
            }
        }

        return baseTooltip
    }

    static func decide(_ input: MenuBarAttentionInput) -> MenuBarAttentionDecision {
        let ico = icon(for: input)
        let animate: Bool
        if case .pendingAttention(let pulsing) = ico {
            animate = pulsing
        } else {
            animate = false
        }
        return MenuBarAttentionDecision(
            icon: ico, animate: animate, tooltip: tooltip(for: input))
    }
}
