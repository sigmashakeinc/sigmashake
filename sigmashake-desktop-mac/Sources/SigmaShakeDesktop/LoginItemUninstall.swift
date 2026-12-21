import Foundation
import ServiceManagement

enum LoginItemUninstall {
    static let argument = "--unregister-login-item"
    static let exitRemoved: Int32 = 0
    static let exitFailed: Int32 = 1
    static let exitAbsent: Int32 = 2

    static func requested(_ arguments: [String]) -> Bool {
        arguments.dropFirst().contains(argument)
    }

    static func isRegistered(_ status: SMAppService.Status) -> Bool {
        status == .enabled || status == .requiresApproval
    }

    static func exitCode(before: SMAppService.Status, after: SMAppService.Status) -> Int32 {
        guard isRegistered(before) else { return exitAbsent }
        return isRegistered(after) ? exitFailed : exitRemoved
    }

    static func run() -> Int32 {
        let service = SMAppService.mainApp
        let before = service.status
        if isRegistered(before) {
            do {
                try service.unregister()
            } catch {
                Log.line("login-item: uninstall unregister failed: \(error)")
            }
        }
        let code = exitCode(before: before, after: service.status)
        if code != exitFailed {
            DesktopPrefs.patch { $0.autostart = false }
        }
        Log.line("login-item: uninstall unregister exit=\(code)")
        return code
    }
}
