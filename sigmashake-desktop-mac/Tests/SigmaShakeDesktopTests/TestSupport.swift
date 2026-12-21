import Foundation
import WebKit
import XCTest

@testable import SigmaShakeDesktop

enum HermeticProcessEnv {
    static let realHome: String = {
        if let pw = getpwuid(getuid()), let dir = pw.pointee.pw_dir {
            return String(cString: dir)
        }
        return NSHomeDirectory()
    }()

    static let home: String = {
        let base = (NSTemporaryDirectory() as NSString)
            .appendingPathComponent("ssd-hermetic-\(ProcessInfo.processInfo.globallyUniqueString)")
        try? FileManager.default.createDirectory(atPath: base, withIntermediateDirectories: true)
        _ = realHome
        setenv("HOME", base, 1)
        setenv("USERPROFILE", base, 1)
        setenv("SIGMASHAKE_HOME", base, 1)
        for k in ["SIGMASHAKE_DIR", "SSG_BIN", "MAS_BUILD"] { unsetenv(k) }
        setenv("PATH", scrubbedPath(ProcessInfo.processInfo.environment["PATH"] ?? ""), 1)
        baselineDirForExit = strdup(base)
        atexit {
            if let p = HermeticProcessEnv.baselineDirForExit {
                try? FileManager.default.removeItem(atPath: String(cString: p))
            }
        }
        return base
    }()

    nonisolated(unsafe) private static var baselineDirForExit: UnsafeMutablePointer<CChar>?

    static func install() { _ = home }

    static func scrubbedPath(_ path: String) -> String {
        let fm = FileManager.default
        return path.split(separator: ":", omittingEmptySubsequences: true)
            .map(String.init)
            .filter { !fm.isExecutableFile(atPath: ($0 as NSString).appendingPathComponent("ssg")) }
            .joined(separator: ":")
    }
}

final class Sandbox {
    let home: String
    private let saved: [String: String?]
    private static let touchedKeys = [
        "SIGMASHAKE_HOME", "SIGMASHAKE_DIR", "SSG_BIN", "MAS_BUILD",
        "HOME", "USERPROFILE",
    ]

    init(file: StaticString = #file, line: UInt = #line) throws {
        let base = (NSTemporaryDirectory() as NSString)
            .appendingPathComponent("ssd-sandbox-\(ProcessInfo.processInfo.globallyUniqueString)")
        try FileManager.default.createDirectory(
            atPath: base, withIntermediateDirectories: true)
        home = base
        HermeticProcessEnv.install()
        var snap: [String: String?] = [:]
        for k in Sandbox.touchedKeys {
            snap[k] = ProcessInfo.processInfo.environment[k]
        }
        saved = snap
        setenv("SIGMASHAKE_HOME", base, 1)
        setenv("HOME", base, 1)
        setenv("USERPROFILE", base, 1)
        unsetenv("SIGMASHAKE_DIR")
        unsetenv("SSG_BIN")
        unsetenv("MAS_BUILD")
    }

    func tearDown() {
        for (k, v) in saved {
            if let v { setenv(k, v, 1) } else { unsetenv(k) }
        }
        try? FileManager.default.removeItem(atPath: home)
    }

    func path(_ component: String) -> String {
        (home as NSString).appendingPathComponent(component)
    }

    @discardableResult
    func write(_ component: String, _ contents: String) -> String {
        let p = path(component)
        try? FileManager.default.createDirectory(
            atPath: (p as NSString).deletingLastPathComponent,
            withIntermediateDirectories: true)
        try? contents.write(toFile: p, atomically: true, encoding: .utf8)
        return p
    }

    @discardableResult
    func writeDashboardToken(_ token: String, legacyPlain: Bool = false) -> String {
        write("dashboard.token", legacyPlain ? token : "{\"token\":\"\(token)\"}")
    }

    @discardableResult
    func writeWizardJSON(_ json: String) -> String {
        write("wizard.json", json)
    }

    @discardableResult
    func makeFakeExecutable(_ component: String, body: String = "#!/bin/sh\nexit 0\n") -> String {
        let p = write(component, body)
        try? FileManager.default.setAttributes(
            [.posixPermissions: 0o755], ofItemAtPath: p)
        return p
    }
}

final class CallLog: @unchecked Sendable {
    private let lock = NSLock()
    private var storage: [String] = []
    var calls: [String] { locked { storage } }
    func record(_ s: String) { locked { storage.append(s) } }
    func count(_ s: String) -> Int { locked { storage.filter { $0 == s }.count } }
    var last: String? { locked { storage.last } }
    func contains(_ s: String) -> Bool { locked { storage.contains(s) } }
    func reset() { locked { storage.removeAll() } }

    private func locked<T>(_ body: () -> T) -> T {
        lock.lock()
        defer { lock.unlock() }
        return body()
    }
}

final class MockSupervisor: Supervisor {
    let log = CallLog()
    var pipeBoundChildrenRunning = false

    private let lock = NSLock()
    private var _handles: DaemonHandles?
    private var _startResult: Result<DaemonHandles, Error> =
        .success(DaemonHandles(dashboardPort: 8765, adopted: false, daemonPID: 1, servePID: 2))
    private var _protectionStatusResult = ProtectionStatus()
    private var _memoryProtectionStatusResult = MemoryProtectionStatus()
    private var _dashboardHealthzResult: Int? = 200

    var handles: DaemonHandles? {
        get { locked { _handles } }
        set { locked { _handles = newValue } }
    }

    var startResult: Result<DaemonHandles, Error> {
        get { locked { _startResult } }
        set { locked { _startResult = newValue } }
    }

    private func locked<T>(_ body: () -> T) -> T {
        lock.lock()
        defer { lock.unlock() }
        return body()
    }

    var protectionStatusResult: ProtectionStatus {
        get { locked { _protectionStatusResult } }
        set { locked { _protectionStatusResult = newValue } }
    }

    var memoryProtectionStatusResult: MemoryProtectionStatus {
        get { locked { _memoryProtectionStatusResult } }
        set { locked { _memoryProtectionStatusResult = newValue } }
    }

    var dashboardHealthzResult: Int? {
        get { locked { _dashboardHealthzResult } }
        set { locked { _dashboardHealthzResult = newValue } }
    }

    func start() throws -> DaemonHandles {
        log.record("start")
        switch startResult {
        case .success(let h):
            handles = h
            return h
        case .failure(let e): throw e
        }
    }

    func stop() {
        log.record("stop")
        handles = nil
    }

    func detach() {
        log.record("detach")
        handles = nil
    }

    func applyKeepSessions() {
        log.record("applyKeepSessions")
    }

    func probeConfigGuardHealth(port: Int, timeoutMs: Int) -> ProtectionStatus {
        log.record("probeConfigGuardHealth")
        return protectionStatusResult
    }

    func probeMemoryGuardHealth(port: Int, timeoutMs: Int) -> MemoryProtectionStatus {
        log.record("probeMemoryGuardHealth")
        return memoryProtectionStatusResult
    }

    func probeDashboardHealthz(port: Int, timeoutMs: Int) -> Int? {
        log.record("probeDashboardHealthz")
        return dashboardHealthzResult
    }
}

@MainActor
final class MockWindowManaging: WindowManaging {
    let log = CallLog()
    var lastShowMainPath: String?
    var lastStatus: SetupStatus?
    var hasMainWindow = false

    func showSetup() { log.record("showSetup") }
    func emitSetupStatus(_ status: SetupStatus) {
        log.record("emitSetupStatus")
        lastStatus = status
    }
    func closeSetup() { log.record("closeSetup") }
    func showWizard() { log.record("showWizard") }
    func showMain(path: String) {
        log.record("showMain")
        lastShowMainPath = path
    }
    func reloadMain() { log.record("reloadMain") }
    func showServeDown() { log.record("showServeDown") }
    var lastOpacity: Double?
    func setMainWindowOpacity(_ opacity: Double) {
        log.record("setMainWindowOpacity")
        lastOpacity = opacity
    }
    func navigateToTerminal(sessionId: String) {
        log.record("navigateToTerminal")
        lastShowMainPath = sessionId.isEmpty
            ? "/plugins/terminal"
            : "/plugins/terminal?id=\(sessionId)"
    }
}

@MainActor
final class MockMenuBarControlling: MenuBarControlling {
    let log = CallLog()
    var pendingUpdate: String?
    var pendingSsgUpdate: String?
    func install() { log.record("install") }
    func refresh() { log.record("refresh") }
    func remove() { log.record("remove") }
    func setPendingUpdate(version: String?) {
        log.record("setPendingUpdate")
        pendingUpdate = version
    }
    func setPendingSsgUpdate(version: String?) {
        log.record("setPendingSsgUpdate")
        pendingSsgUpdate = version
    }
}

@MainActor
final class MockAppMenuControlling: AppMenuControlling {
    let log = CallLog()
    func install() { log.record("install") }
}

@MainActor
final class MockNotificationControlling: NotificationControlling {
    let log = CallLog()
    var notifications: [(id: String, title: String, body: String)] = []
    var onActivate: ((String) -> Void)?
    func installHandler(onActivate: @escaping (String) -> Void) {
        log.record("installHandler")
        self.onActivate = onActivate
    }
    func notify(identifier: String, title: String, body: String, subtitle: String?, silent: Bool) {
        log.record("notify")
        notifications.append((identifier, title, body))
    }
}

@MainActor
final class MockDockBadging: DockBadging {
    let log = CallLog()
    func start() { log.record("start") }
    func stop() { log.record("stop") }
}

@MainActor
final class MockDeepLinkHandling: DeepLinkHandling {
    let log = CallLog()
    var handledURLs: [URL] = []
    func handle(url: URL) {
        log.record("handle")
        handledURLs.append(url)
    }
    func flushPendingFileOpens() { log.record("flushPendingFileOpens") }
}

@MainActor
final class MockLoginItemManaging: LoginItemManaging {
    let log = CallLog()
    var isEnabled = false
    var ensureFirstRunResult = true
    func ensureFirstRun() -> Bool {
        log.record("ensureFirstRun")
        return ensureFirstRunResult
    }
    @discardableResult func setEnabled(_ enabled: Bool) -> Bool {
        log.record("setEnabled")
        isEnabled = enabled
        return true
    }
}

@MainActor
final class MockUpdaterControlling: UpdaterControlling {
    let log = CallLog()
    var canCheck = true
    func start() { log.record("start") }
    func checkForUpdates() { log.record("checkForUpdates") }
}

@MainActor
final class MockWebBridge: WebBridge {
    let log = CallLog()
    var pushes: [(view: String, message: String, payload: [String: Any])] = []
    func configuration(for view: String) -> WKWebViewConfiguration {
        log.record("configuration")
        return WKWebViewConfiguration()
    }
    func attach(view: String, webView: WKWebView) { log.record("attach") }
    func push(view: String, message: String, payload: [String: Any]) {
        log.record("push")
        pushes.append((view, message, payload))
    }
}

final class MockSingleInstanceGuarding: SingleInstanceGuarding {
    let log = CallLog()
    var acquireResult = true
    func acquire() -> Bool {
        log.record("acquire")
        return acquireResult
    }
    func release() { log.record("release") }
}

@MainActor
final class MockAttentionPolling: AttentionPolling {
    let log = CallLog()
    func start() { log.record("start") }
    func stop() { log.record("stop") }
}

@MainActor
enum AppContextFixture {
    @MainActor
    struct Mocks {
        let supervisor = MockSupervisor()
        let windows = MockWindowManaging()
        let menuBar = MockMenuBarControlling()
        let appMenu = MockAppMenuControlling()
        let notifications = MockNotificationControlling()
        let dockBadge = MockDockBadging()
        let deepLink = MockDeepLinkHandling()
        let loginItem = MockLoginItemManaging()
        let updater = MockUpdaterControlling()
        let singleInstance = MockSingleInstanceGuarding()
        let webBridge = MockWebBridge()
    }

    @discardableResult
    static func install() -> Mocks {
        let m = Mocks()
        let c = AppContext.shared
        c.supervisor = m.supervisor
        c.windows = m.windows
        c.menuBar = m.menuBar
        c.appMenu = m.appMenu
        c.notifications = m.notifications
        c.dockBadge = m.dockBadge
        c.deepLink = m.deepLink
        c.loginItem = m.loginItem
        c.updater = m.updater
        c.singleInstance = m.singleInstance
        c.webBridge = m.webBridge
        return m
    }

    static func clear() {
        let c = AppContext.shared
        c.supervisor = nil
        c.windows = nil
        c.menuBar = nil
        c.appMenu = nil
        c.notifications = nil
        c.dockBadge = nil
        c.deepLink = nil
        c.loginItem = nil
        c.updater = nil
        c.singleInstance = nil
        c.webBridge = nil
        c.pluginDaemons = nil
        c.lastSetupStatus = nil
        c.protectionStatus = nil
        c.memoryProtectionStatus = nil
        c.pendingSsgUpdate = nil
        c.pendingApprovalCount = nil
        c.attentionPoller = nil
        c.terminalExecSubscriber = nil
        c.resetShutdownStateForTesting()
    }
}
