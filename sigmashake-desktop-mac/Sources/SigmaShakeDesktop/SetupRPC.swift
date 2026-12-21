import AppKit

@MainActor
final class SetupRPC {
    static let methods: Set<String> = [
        "retryStartup",
        "openStartupLog",
        "getStartupStatus",
        "getAppInfo",
    ]

    func handle(method: String, params: [String: Any]) async throws -> Any {
        switch method {
        case "retryStartup":
            Log.line("retryStartup requested")
            NotificationCenter.default.post(name: .ssgRetryStartup, object: nil)
            return ["ok": true]

        case "openStartupLog":
            Log.openTodayLog()
            return ["ok": true]

        case "getStartupStatus":
            return AppContext.shared.lastSetupStatus ?? NSNull()

        case "getAppInfo":
            return ["version": AppContext.shared.version]

        default:
            throw RPCError("SetupRPC: unhandled method \(method)")
        }
    }
}
