import AppKit
import Foundation
import ServiceManagement

@MainActor
final class LoginItemController: LoginItemManaging {
    var targetProvider: () -> LoginItemPolicy.Target = LoginItemController.productionTarget

    private var cachedTarget: LoginItemPolicy.Target?

    private var target: LoginItemPolicy.Target {
        if let cachedTarget { return cachedTarget }
        let resolved = targetProvider()
        cachedTarget = resolved
        if case .installedCopy(let path) = resolved {
            Log.line(
                "login-item: running bundle \(runningPath) is not an installed copy; "
                    + "the installed copy at \(path) owns the login item")
        }
        return resolved
    }

    private var runningPath: String { (Bundle.main.bundlePath as NSString).standardizingPath }

    var serviceStatus: () -> SMAppService.Status = LoginItemController.liveServiceStatus
    var registerService: () throws -> Void = { try SMAppService.mainApp.register() }
    var unregisterService: () throws -> Void = LoginItemController.liveUnregister

    static func liveServiceStatus() -> SMAppService.Status { SMAppService.mainApp.status }

    static func liveUnregister() throws { try SMAppService.mainApp.unregister() }

    private var isRegistered: Bool { serviceStatus() == .enabled }

    private var activationObserver: NSObjectProtocol?

    private func recordLiveStatus() {
        guard case .runningBundle = target else { return }
        let status = serviceStatus()
        let prefs = DesktopPrefs.load()
        if prefs.autostart == true,
            LoginItemLiveStatus.lossAction(
                priorStatus: prefs.autostartStatus, live: status,
                recordedPath: prefs.autostartRegisteredPath, runningPath: runningPath) == .userRemoved
        {
            recordUserRemoval(live: status)
            return
        }
        let now = LoginItemLiveStatus.nowMs()
        DesktopPrefs.patch { LoginItemLiveStatus.stamp(&$0, status: status, nowMs: now) }
    }

    private func recordUserRemoval(live: SMAppService.Status) {
        Log.line("login-item: the user removed the login item outside the app; autostart is now off")
        let now = LoginItemLiveStatus.nowMs()
        DesktopPrefs.patch {
            $0.autostart = false
            LoginItemLiveStatus.stamp(&$0, status: live, nowMs: now)
        }
    }

    private func observeActivation() {
        guard activationObserver == nil else { return }
        activationObserver = NotificationCenter.default.addObserver(
            forName: NSApplication.didBecomeActiveNotification, object: nil, queue: .main
        ) { [weak self] _ in
            MainActor.assumeIsolated { self?.recordLiveStatus() }
        }
    }

    var isEnabled: Bool {
        if case .installedCopy = target { return DesktopPrefs.load().autostart == true }
        return isRegistered
    }

    @discardableResult
    func setEnabled(_ enabled: Bool) -> Bool {
        var changed = false
        var ownsItem = true
        if enabled, case .installedCopy = target {
            ownsItem = false
        } else {
            changed = applyState(enabled)
        }
        let record = enabled && ownsItem && isRegistered && !SsgPath.isMAS
        let path = runningPath
        let status = serviceStatus()
        let now = LoginItemLiveStatus.nowMs()
        DesktopPrefs.patch {
            $0.autostart = enabled
            if record { $0.autostartRegisteredPath = path }
            if ownsItem { LoginItemLiveStatus.stamp(&$0, status: status, nowMs: now) }
        }
        return changed
    }

    @discardableResult
    func ensureFirstRun() -> Bool {
        observeActivation()
        var prefs = DesktopPrefs.load()
        if prefs.autostart != nil {
            repairRegistration(prefs)
            recordLiveStatus()
            return false
        }
        prefs.autostart = false
        prefs.autostartFirstRunDone = true
        if case .runningBundle = target {
            LoginItemLiveStatus.stamp(&prefs, status: serviceStatus(), nowMs: LoginItemLiveStatus.nowMs())
        }
        DesktopPrefs.save(prefs)
        return false
    }

    private func repairRegistration(_ prefs: DesktopPrefs) {
        let live = serviceStatus()
        let action = LoginItemPolicy.repair(
            autostartPref: prefs.autostart,
            registered: live == .enabled,
            recordedPath: prefs.autostartRegisteredPath,
            runningPath: runningPath,
            target: target,
            isMAS: SsgPath.isMAS)
        switch action {
        case .none:
            return
        case .unregisterRunning:
            Log.line("login-item: repair — remove the login item of the build copy at \(runningPath)")
            _ = applyState(false)
            return
        case .register, .reregister:
            switch LoginItemLiveStatus.lossAction(
                priorStatus: prefs.autostartStatus, live: live,
                recordedPath: prefs.autostartRegisteredPath, runningPath: runningPath)
            {
            case .none:
                return
            case .userRemoved:
                recordUserRemoval(live: live)
                return
            case .awaitApproval:
                Log.line("login-item: the user must approve the login item in System Settings; no repair")
                return
            case .register:
                _ = applyState(true)
            case .reregister:
                Log.line(
                    "login-item: repair — register again for \(runningPath) "
                        + "(recorded path: \(prefs.autostartRegisteredPath ?? "none"))")
                _ = applyState(false)
                _ = applyState(true)
            }
        }
        if isRegistered, !SsgPath.isMAS {
            let path = runningPath
            DesktopPrefs.patch { $0.autostartRegisteredPath = path }
        }
    }

    static func productionTarget() -> LoginItemPolicy.Target {
        guard !Paths.isRunningUnitTests else { return .runningBundle }
        let running = Bundle.main.bundlePath
        return LoginItemPolicy.target(
            runningPath: running,
            home: Paths.homeDir(),
            isMAS: SsgPath.isMAS,
            bundleIdentifier: Bundle.main.bundleIdentifier ?? "",
            scan: {
                DuplicateInstallDetector.scan(
                    roots: DuplicateInstallDetector.defaultScanRoots(), excludingPath: running)
            })
    }

    private func applyState(_ enabled: Bool) -> Bool {
        let was = isRegistered
        do {
            if enabled {
                try registerService()
            } else {
                try unregisterService()
            }
        } catch {
            Log.line("login-item: SMAppService.\(enabled ? "register" : "unregister") failed: \(error)")
            return false
        }
        let now = isRegistered
        Log.line("login-item: \(enabled ? "register" : "unregister") → status=\(now ? "enabled" : "not-enabled")")
        return was != now
    }
}

struct DesktopPrefs: Codable {
    var autostart: Bool?
    var autostartFirstRunDone: Bool?
    var autostartNotified: Bool?
    var autostartRegisteredPath: String?
    var autostartStatus: String?
    var autostartCheckedAt: Int64?

    private static var path: String {
        (Paths.sigmashakeHome() as NSString).appendingPathComponent("desktop-prefs.json")
    }

    static func load() -> DesktopPrefs {
        guard let data = FileManager.default.contents(atPath: path),
            let prefs = try? JSONDecoder().decode(DesktopPrefs.self, from: data)
        else {
            return DesktopPrefs()
        }
        return prefs
    }

    static func save(_ prefs: DesktopPrefs) {
        let dir = (path as NSString).deletingLastPathComponent
        try? FileManager.default.createDirectory(atPath: dir, withIntermediateDirectories: true)
        let encoder = JSONEncoder()
        encoder.outputFormatting = [.prettyPrinted, .sortedKeys]
        guard let data = try? encoder.encode(prefs) else { return }
        try? data.write(to: URL(fileURLWithPath: path))
    }

    static func patch(_ mutate: (inout DesktopPrefs) -> Void) {
        var prefs = load()
        mutate(&prefs)
        save(prefs)
    }
}

enum LoginItemLiveStatus {
    static func name(_ status: SMAppService.Status) -> String {
        switch status {
        case .enabled: return "enabled"
        case .notRegistered: return "notRegistered"
        case .requiresApproval: return "requiresApproval"
        case .notFound: return "notFound"
        @unknown default: return "notFound"
        }
    }

    static func stamp(_ prefs: inout DesktopPrefs, status: SMAppService.Status, nowMs: Int64) {
        prefs.autostartStatus = name(status)
        prefs.autostartCheckedAt = nowMs
        if status != .enabled { prefs.autostartRegisteredPath = nil }
    }

    enum LossAction: Equatable {
        case none
        case userRemoved
        case awaitApproval
        case register
        case reregister
    }

    static func lossAction(
        priorStatus: String?,
        live: SMAppService.Status,
        recordedPath: String?,
        runningPath: String
    ) -> LossAction {
        switch live {
        case .enabled:
            let running = (runningPath as NSString).standardizingPath
            return recordedPath.map { ($0 as NSString).standardizingPath } == running ? .none : .reregister
        case .requiresApproval:
            return .awaitApproval
        case .notRegistered:
            return priorStatus == name(.enabled) ? .userRemoved : .register
        case .notFound:
            return .register
        @unknown default:
            return .register
        }
    }

    static func nowMs() -> Int64 { Int64((Date().timeIntervalSince1970 * 1000).rounded()) }
}
