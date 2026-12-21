import Foundation
import WebKit

enum SetupStatus {
    case resolving
    case startingDaemon
    case downloadingSsg(percent: Int, bytes: Int?, total: Int?)
    case ready
    case error(stage: SetupErrorStage, message: String)

    var json: [String: Any] {
        switch self {
        case .resolving:
            return ["status": "resolving"]
        case .startingDaemon:
            return ["status": "starting-daemon"]
        case .downloadingSsg(let percent, let bytes, let total):
            var o: [String: Any] = ["status": "downloading-ssg", "percent": percent]
            if let bytes { o["bytes"] = bytes }
            if let total { o["total"] = total }
            return o
        case .ready:
            return ["status": "ready"]
        case .error(let stage, let message):
            return ["status": "error", "stage": stage.rawValue, "message": message]
        }
    }
}

enum SetupErrorStage: String {
    case ssgNotFound = "ssg-not-found"
    case daemonSpawnFailed = "daemon-spawn-failed"
    case daemonFailed = "daemon-failed"
    case windowFailed = "window-failed"
}

struct WizardState: Codable {
    var profile: String?
    var agent: String?
    var authCompleted: Bool?
    var setupCompleted: Bool
    var termsAccepted: Bool?
    var termsVersion: String?
    var termsAcceptedAt: String?

    static let empty = WizardState(profile: nil, agent: nil, authCompleted: nil, setupCompleted: false)
}

struct DaemonHandles {
    let dashboardPort: Int
    let adopted: Bool
    var daemonPID: Int32?
    var servePID: Int32?
}

struct SupervisorError: Error {
    enum Kind {
        case spawnFailed, staleUnreapable, notFound, didNotBind
        case lifecycleBlocked
    }
    let kind: Kind
    let stage: SetupErrorStage
    let detail: String
}

struct ProtectionStatus {
    var present: Bool = false
    var enabled: Bool = false
    var status: String = ""
    var protectedFileCount: Int = 0
    var driftOpenCount: Int = 0
    var driftCriticalOpen: Int = 0
    var lastEventAt: Int = 0

    var ssgVersion: String = ""
    var ssgUpdateAvailable: Bool = false
    var ssgLatestVersion: String = ""

    var isTamper: Bool {
        guard present, enabled else { return false }
        return status == "tamper" || driftCriticalOpen > 0
    }

    var badgeLabel: String {
        if !present { return "Config Guard: status unknown" }
        if !enabled || status == "disabled" { return "Config Guard: off" }
        if status == "tamper" || driftCriticalOpen > 0 { return "Config Guard: tamper detected" }
        if status == "attention" {
            return driftOpenCount > 0
                ? "Config Guard: \(driftOpenCount) change(s) to review"
                : "Config Guard: changes to review"
        }
        if status == "stale" { return "Config Guard: re-checking..." }
        if status == "protected" { return "Config Guard: protected (\(protectedFileCount) watched)" }
        return "Config Guard: status unknown"
    }
}

struct MemoryProtectionStatus {
    var present: Bool = false
    var enabled: Bool = false
    var status: String = ""
    var protectedFileCount: Int = 0
    var driftOpenCount: Int = 0
    var driftCriticalOpen: Int = 0
    var lastEventAt: Int = 0

    var isTamper: Bool {
        guard present, enabled else { return false }
        return status == "tamper" || driftCriticalOpen > 0
    }

    var badgeLabel: String {
        if !present { return "Memory Guard: status unknown" }
        if !enabled || status == "disabled" { return "Memory Guard: off" }
        if status == "tamper" || driftCriticalOpen > 0 { return "Memory Guard: tamper detected" }
        if status == "attention" {
            return driftOpenCount > 0
                ? "Memory Guard: \(driftOpenCount) change(s) to review"
                : "Memory Guard: changes to review"
        }
        if status == "stale" { return "Memory Guard: re-checking..." }
        if status == "protected" { return "Memory Guard: protected (\(protectedFileCount) watched)" }
        return "Memory Guard: status unknown"
    }
}

enum AppAction: String {
    case open
    case workspace
    case plugins
    case reload
    case wizard
    case changeGovernedFolder
    case feedback
    case logs
    case site
    case docs
    case privacy
    case newWindow = "new-window"
    case closeWindow = "close-window"
    case minimize
    case zoom
    case toggleDevtools = "toggle-devtools"
    case applyUpdate = "apply-update"
    case updateSsg = "update-ssg"
    case configGuard = "config-guard"
    case memoryGuard = "memory-guard"
    case autostartToggle = "autostart-toggle"
    case keepSessionsToggle = "keep-sessions-toggle"
    case rollback
    case about
    case quit
    case quitAndStop = "quit-and-stop"
    case pendingApproval = "pending-approval"
    case windowOpacity100 = "window-opacity-100"
    case windowOpacity80 = "window-opacity-80"
    case windowOpacity65 = "window-opacity-65"
    case windowOpacity50 = "window-opacity-50"
    case windowOpacity35 = "window-opacity-35"

    var windowOpacityValue: Double? {
        switch self {
        case .windowOpacity100: return 1.0
        case .windowOpacity80: return 0.8
        case .windowOpacity65: return 0.65
        case .windowOpacity50: return 0.5
        case .windowOpacity35: return 0.35
        default: return nil
        }
    }

    static let windowOpacityPresets: [AppAction] = [
        .windowOpacity100, .windowOpacity80, .windowOpacity65, .windowOpacity50, .windowOpacity35,
    ]
}

protocol Supervisor: AnyObject {
    var handles: DaemonHandles? { get }
    func start() throws -> DaemonHandles
    func stop()
    func detach()
    func restartForGovernedFolder() -> DaemonHandles?
    func probeConfigGuardHealth(port: Int, timeoutMs: Int) -> ProtectionStatus
    func probeMemoryGuardHealth(port: Int, timeoutMs: Int) -> MemoryProtectionStatus
    func probeDashboardHealthz(port: Int, timeoutMs: Int) -> Int?
    @discardableResult
    func reconcileVersion() -> Bool
    func applyKeepSessions()
    var pipeBoundChildrenRunning: Bool { get }
}

extension Supervisor {
    func applyKeepSessions() {}

    var pipeBoundChildrenRunning: Bool { false }

    func detach() { stop() }

    func restartForGovernedFolder() -> DaemonHandles? { handles }

    func probeDashboardHealthz(port: Int, timeoutMs: Int) -> Int? { nil }

    @discardableResult
    func reconcileVersion() -> Bool { false }
}

@MainActor
protocol WindowManaging: AnyObject {
    func showSetup()
    func emitSetupStatus(_ status: SetupStatus)
    func closeSetup()
    func showWizard()
    func showMain(path: String)
    func reloadMain()
    var hasMainWindow: Bool { get }
    func setMainWindowOpacity(_ opacity: Double)
    func navigateToTerminal(sessionId: String)
    func showReconnecting()
    func syncMainOrigin()
    func showServeDown()
}

extension WindowManaging {
    func showReconnecting() {}
    func syncMainOrigin() {}
    func showServeDown() {}
}

@MainActor
protocol MenuBarControlling: AnyObject {
    func install()
    func refresh()
    func remove()
    func setPendingUpdate(version: String?)
    func setPendingSsgUpdate(version: String?)
}

@MainActor
protocol AppMenuControlling: AnyObject {
    func install()
}

@MainActor
protocol NotificationControlling: AnyObject {
    func installHandler(onActivate: @escaping (String) -> Void)
    func notify(identifier: String, title: String, body: String, subtitle: String?, silent: Bool)
    func notifyAttention(sessionId: String, tool: String, project: String)
}

extension NotificationControlling {
    func notifyAttention(sessionId: String, tool: String, project: String) {
        let projectLabel = project.isEmpty ? "unknown project"
            : ((project as NSString).lastPathComponent.isEmpty
                ? project
                : (project as NSString).lastPathComponent)
        notify(
            identifier: "session-attention-\(sessionId)",
            title: "Session needs your approval",
            body: "\(tool) in \(projectLabel) is waiting",
            subtitle: nil,
            silent: false
        )
    }
}

@MainActor
protocol DockBadging: AnyObject {
    func start()
    func stop()
}

@MainActor
protocol DeepLinkHandling: AnyObject {
    func handle(url: URL)
    func flushPendingFileOpens()
}

@MainActor
protocol LoginItemManaging: AnyObject {
    var isEnabled: Bool { get }
    @discardableResult func ensureFirstRun() -> Bool
    @discardableResult func setEnabled(_ enabled: Bool) -> Bool
}

@MainActor
protocol UpdaterControlling: AnyObject {
    func start()
    func checkForUpdates()
    var canCheck: Bool { get }
}

@MainActor
protocol WebBridge: AnyObject {
    func configuration(for view: String) -> WKWebViewConfiguration
    func attach(view: String, webView: WKWebView)
    func push(view: String, message: String, payload: [String: Any])
}

protocol SingleInstanceGuarding: AnyObject {
    func acquire() -> Bool
    func release()
}

@MainActor
protocol AttentionPolling: AnyObject {
    func start()
    func stop()
}
