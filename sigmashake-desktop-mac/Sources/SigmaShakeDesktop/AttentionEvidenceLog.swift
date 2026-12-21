import Foundation

enum AttentionEvidenceLog {
    static let prefix = "attention-evidence:"
    static let identifierPrefixes = ["session-attention-", "attention-count-"]
    static let maxIdLength = 64
    static var maxNotificationIdLength: Int {
        maxIdLength + (identifierPrefixes.map(\.count).max() ?? 0)
    }

    enum PulseState: String, Equatable {
        case on
        case steady
        case off
    }

    static func isAttentionIdentifier(_ id: String) -> Bool {
        identifierPrefixes.contains { id.hasPrefix($0) }
    }

    static func safeId(_ id: String, limit: Int = maxIdLength) -> String {
        let mapped = id.unicodeScalars.prefix(limit).map { scalar -> Character in
            let ok =
                (scalar.value >= 0x30 && scalar.value <= 0x39) || (scalar.value >= 0x41 && scalar.value <= 0x5A)
                || (scalar.value >= 0x61 && scalar.value <= 0x7A) || scalar == "." || scalar == "_"
                || scalar == ":" || scalar == "-"
            return ok ? Character(scalar) : "_"
        }
        return mapped.isEmpty ? "_" : String(mapped)
    }

    static func startLine(version: String, pid: Int32) -> String {
        "SigmaShake Desktop starting — version=\(version) pid=\(pid) (swift/macOS)"
    }

    static func attentionIdentifier(askId: String) -> String {
        "session-attention-\(askId)"
    }

    static func notifiedLine(askId: String) -> String {
        "\(prefix) notified ask=\(safeId(askId))"
    }

    static func deliveredLine(identifier: String, listed: [String]) -> String {
        let count = listed.filter(isAttentionIdentifier).count
        let isListed = listed.contains(identifier) ? 1 : 0
        return
            "\(prefix) delivered id=\(safeId(identifier, limit: maxNotificationIdLength)) listed=\(isListed) count=\(count)"
    }

    static func pulseLine(_ state: PulseState, pending: Int) -> String {
        "\(prefix) pulse=\(state.rawValue) pending=\(max(0, pending))"
    }

    static func pulseTransition(from: PulseState, to: PulseState, pending: Int) -> String? {
        from == to ? nil : pulseLine(to, pending: pending)
    }
}
