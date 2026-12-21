import AppKit
import WebKit

struct RuntimeEvidenceResult: Equatable {
    enum Status: String {
        case pass
        case partial
        case fail
    }

    let check: String
    let status: Status
    let evidence: String
    let blocker: String

    init(check: String, status: Status, evidence: String, blocker: String = "") {
        self.check = check
        self.status = status
        self.evidence = evidence
        self.blocker = blocker
    }

    var jsonLine: String {
        let parts = [
            ("check", check), ("status", status.rawValue),
            ("evidence", evidence), ("blocker", blocker),
        ]
        let body = parts.map { "\(Self.quoted($0.0)):\(Self.quoted($0.1))" }.joined(separator: ",")
        return "{\(body)}"
    }

    private static func quoted(_ text: String) -> String {
        let encoder = JSONEncoder()
        encoder.outputFormatting = [.withoutEscapingSlashes]
        guard let data = try? encoder.encode(text), let out = String(data: data, encoding: .utf8) else {
            return "\"\""
        }
        return out
    }
}

protocol RuntimeEvidenceProviding {
    static var names: [String] { get }
    @MainActor static func run(name: String, report: @escaping (RuntimeEvidenceResult) -> Void)
}

@MainActor
enum RuntimeEvidence {
    static let flagPrefix = "--runtime-evidence="

    static var providers: [RuntimeEvidenceProviding.Type] = [
        WindowEvidence.self, PanelEvidence.self, PrivacyEvidence.self, PositionEvidence.self,
        AttentionEvidence.self,
    ]

    static var providerTimeouts: [String: TimeInterval] = ["attention": 100]

    static var output: (String) -> Void = { line in
        print(line)
        fflush(stdout)
    }
    static var errorOutput: (String) -> Void = { text in
        FileHandle.standardError.write(Data((text + "\n").utf8))
    }
    static var exitProcess: (Int32) -> Void = { code in exit(code) }
    static var terminateApp: () -> Void = { NSApp.terminate(nil) }
    static var providerTimeout: TimeInterval = 30

    static func runIfRequested(arguments: [String], environment: [String: String]) -> Bool {
        if SsgPath.isMAS { return false }
        guard let names = requestedNames(arguments: arguments) else { return false }
        let home = environment["SIGMASHAKE_HOME"]?.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
        if home.isEmpty {
            errorOutput("runtime-evidence: SIGMASHAKE_HOME is not set; refusing to run")
            exitProcess(2)
            return true
        }
        Task { @MainActor in
            await execute(names: names)
            terminateApp()
        }
        return true
    }

    static func requestedNames(arguments: [String]) -> [String]? {
        guard let flag = arguments.first(where: { $0.hasPrefix(flagPrefix) }) else { return nil }
        return flag.dropFirst(flagPrefix.count)
            .split(separator: ",")
            .map { $0.trimmingCharacters(in: .whitespaces) }
            .filter { !$0.isEmpty }
    }

    static func execute(names: [String]) async {
        if names.isEmpty {
            output(
                RuntimeEvidenceResult(
                    check: "", status: .fail, evidence: "no check named in the flag",
                    blocker: "no check named"
                ).jsonLine)
            return
        }
        for name in names {
            output(await runOne(name: name).jsonLine)
        }
    }

    private static func runOne(name: String) async -> RuntimeEvidenceResult {
        guard let provider = providers.first(where: { $0.names.contains(name) }) else {
            return RuntimeEvidenceResult(
                check: name, status: .fail, evidence: "no provider has this check name",
                blocker: "unknown check")
        }
        let timeout = providerTimeouts[name] ?? providerTimeout
        return await withCheckedContinuation { (continuation: CheckedContinuation<RuntimeEvidenceResult, Never>) in
            let once = ReportOnce(continuation)
            DispatchQueue.main.asyncAfter(deadline: .now() + timeout) {
                once.send(
                    RuntimeEvidenceResult(
                        check: name, status: .fail,
                        evidence: "the check did not report in \(Int(timeout)) s",
                        blocker: "check timed out"))
            }
            provider.run(name: name) { once.send($0) }
        }
    }

    private final class ReportOnce {
        private var continuation: CheckedContinuation<RuntimeEvidenceResult, Never>?
        init(_ continuation: CheckedContinuation<RuntimeEvidenceResult, Never>) {
            self.continuation = continuation
        }
        func send(_ result: RuntimeEvidenceResult) {
            continuation?.resume(returning: result)
            continuation = nil
        }
    }
}

@MainActor
enum WindowEvidence: RuntimeEvidenceProviding {
    nonisolated static let names = ["window-controls", "tray", "badge", "fullscreen"]

    static var hasGUISession: () -> Bool = { !NSScreen.screens.isEmpty }
    static var badgeHoldSeconds: Double = 3
    static var stateTimeout: TimeInterval = 5

    static func run(name: String, report: @escaping (RuntimeEvidenceResult) -> Void) {
        Task { @MainActor in
            guard hasGUISession() else {
                report(
                    RuntimeEvidenceResult(
                        check: name, status: .partial,
                        evidence: "the check did not run: NSScreen.screens is empty",
                        blocker: "no GUI session"))
                return
            }
            switch name {
            case "window-controls": report(await windowControls())
            case "tray": report(tray())
            case "badge": report(await badge())
            case "fullscreen": report(await fullscreen())
            default:
                report(
                    RuntimeEvidenceResult(
                        check: name, status: .fail, evidence: "no provider has this check name",
                        blocker: "unknown check"))
            }
        }
    }

    static func makeDashboardController(stateKey: String? = nil) -> WebViewController {
        WebViewController(
            title: "SigmaShake Desktop",
            configuration: WKWebViewConfiguration(),
            defaultSize: NSSize(width: 1280, height: 800),
            stateKey: stateKey
        )
    }

    private static func maskNames(_ mask: NSWindow.StyleMask) -> [String] {
        var out: [String] = []
        if mask.contains(.titled) { out.append("titled") }
        if mask.contains(.closable) { out.append("closable") }
        if mask.contains(.miniaturizable) { out.append("miniaturizable") }
        if mask.contains(.resizable) { out.append("resizable") }
        return out
    }

    static func inspectChrome(_ window: NSWindow) -> RuntimeEvidenceResult? {
        let required: [(String, NSWindow.StyleMask)] = [
            ("titled", .titled), ("closable", .closable),
            ("miniaturizable", .miniaturizable), ("resizable", .resizable),
        ]
        let missingMasks = required.filter { !window.styleMask.contains($0.1) }.map { $0.0 }
        let buttons: [(String, NSWindow.ButtonType)] = [
            ("closeButton", .closeButton), ("miniaturizeButton", .miniaturizeButton),
            ("zoomButton", .zoomButton),
        ]
        var seen: [String] = []
        var missingButtons: [String] = []
        for (label, type) in buttons {
            if let button = window.standardWindowButton(type) {
                seen.append("\(label)=enabled:\(button.isEnabled)")
                if !button.isEnabled { missingButtons.append("\(label) disabled") }
            } else {
                seen.append("\(label)=nil")
                missingButtons.append("\(label) missing")
            }
        }
        let observed =
            "styleMask=[\(maskNames(window.styleMask).joined(separator: ","))] "
            + seen.joined(separator: " ")
        if missingMasks.isEmpty && missingButtons.isEmpty { return nil }
        var blockers: [String] = []
        if !missingMasks.isEmpty { blockers.append("missing style mask: \(missingMasks.joined(separator: ","))") }
        blockers.append(contentsOf: missingButtons)
        return RuntimeEvidenceResult(
            check: "window-controls", status: .fail, evidence: observed,
            blocker: blockers.joined(separator: "; "))
    }

    static func checkWindowControls(_ window: NSWindow) async -> RuntimeEvidenceResult {
        if let failed = inspectChrome(window) { return failed }
        let observed =
            "styleMask=[\(maskNames(window.styleMask).joined(separator: ","))] "
            + "closeButton=enabled miniaturizeButton=enabled zoomButton=enabled"
        window.makeKeyAndOrderFront(nil)
        window.performMiniaturize(nil)
        let minimized = await pollUntil(stateTimeout) { window.isMiniaturized }
        window.deminiaturize(nil)
        let restored = await pollUntil(stateTimeout) { !window.isMiniaturized }
        window.orderOut(nil)
        let motion = "performMiniaturize isMiniaturized=\(minimized) deminiaturize restored=\(restored)"
        if minimized && restored {
            return RuntimeEvidenceResult(
                check: "window-controls", status: .pass, evidence: "\(observed) \(motion)")
        }
        return RuntimeEvidenceResult(
            check: "window-controls", status: .fail, evidence: "\(observed) \(motion)",
            blocker: minimized ? "window did not restore after deminiaturize" : "window did not minimize")
    }

    private static func windowControls() async -> RuntimeEvidenceResult {
        let controller = makeDashboardController()
        guard let window = controller.window else {
            return RuntimeEvidenceResult(
                check: "window-controls", status: .fail,
                evidence: "WebViewController has no window", blocker: "no window")
        }
        let result = await checkWindowControls(window)
        controller.close()
        return result
    }

    static func statusItem(of controller: MenuBarController) -> NSStatusItem? {
        Mirror(reflecting: controller).children.first { $0.label == "statusItem" }?.value as? NSStatusItem
    }

    static func tray() -> RuntimeEvidenceResult {
        let controller = MenuBarController()
        controller.install()
        defer { controller.remove() }
        guard let item = statusItem(of: controller) else {
            return RuntimeEvidenceResult(
                check: "tray", status: .fail, evidence: "install() made no status item",
                blocker: "no status item")
        }
        let hasButton = item.button != nil
        let titles = item.menu?.items.map { $0.title } ?? []
        let hasOpen = titles.contains("Open Workspace")
        let hasQuit = titles.contains("Quit")
        let evidence =
            "statusItem=present button=\(hasButton) isVisible=\(item.isVisible) "
            + "menuItems=\(titles.filter { !$0.isEmpty }.joined(separator: "|"))"
        var blockers: [String] = []
        if !hasButton { blockers.append("status item has no button") }
        if !item.isVisible { blockers.append("status item is not visible") }
        if !hasOpen { blockers.append("menu has no 'Open Workspace' item") }
        if !hasQuit { blockers.append("menu has no 'Quit' item") }
        return RuntimeEvidenceResult(
            check: "tray", status: blockers.isEmpty ? .pass : .fail, evidence: evidence,
            blocker: blockers.joined(separator: "; "))
    }

    static func badge() async -> RuntimeEvidenceResult {
        AppActivator.setDockBadge("3")
        await settleOneTurn()
        let label = NSApp.dockTile.badgeLabel
        if badgeHoldSeconds > 0 {
            try? await Task.sleep(nanoseconds: UInt64(badgeHoldSeconds * 1_000_000_000))
        }
        AppActivator.setDockBadge(nil)
        let note =
            "The poll against /api/json/pending is covered by DockBadgeControllerTests and was not run here. The OS-level label was not read in-process."
        let ok = label == "3"
        return RuntimeEvidenceResult(
            check: "badge", status: ok ? .pass : .fail,
            evidence:
                "AppActivator.setDockBadge(\"3\") then NSApp.dockTile.badgeLabel=\(label.map { "\"\($0)\"" } ?? "nil"), held \(badgeHoldSeconds) s. \(note)",
            blocker: ok ? "" : "dockTile.badgeLabel is not \"3\"")
    }

    private static func fullscreen() async -> RuntimeEvidenceResult {
        let controller = makeDashboardController()
        guard let window = controller.window else {
            return RuntimeEvidenceResult(
                check: "fullscreen", status: .fail, evidence: "WebViewController has no window",
                blocker: "no window")
        }
        defer { controller.close() }
        let primary = window.collectionBehavior.contains(.fullScreenPrimary)
        window.makeKeyAndOrderFront(nil)
        let entered = await waitFor(NSWindow.didEnterFullScreenNotification, object: window) {
            window.toggleFullScreen(nil)
        }
        guard entered else {
            return RuntimeEvidenceResult(
                check: "fullscreen", status: .fail,
                evidence: "toggleFullScreen sent; collectionBehavior.fullScreenPrimary=\(primary)",
                blocker: "NSWindow.didEnterFullScreenNotification did not fire in \(Int(stateTimeout)) s")
        }
        let exited = await waitFor(NSWindow.didExitFullScreenNotification, object: window) {
            window.toggleFullScreen(nil)
        }
        window.orderOut(nil)
        guard exited else {
            return RuntimeEvidenceResult(
                check: "fullscreen", status: .fail,
                evidence: "didEnterFullScreen fired; collectionBehavior.fullScreenPrimary=\(primary)",
                blocker: "NSWindow.didExitFullScreenNotification did not fire in \(Int(stateTimeout)) s")
        }
        return RuntimeEvidenceResult(
            check: "fullscreen", status: .pass,
            evidence:
                "toggleFullScreen fired didEnterFullScreen and didExitFullScreen; collectionBehavior.fullScreenPrimary=\(primary)"
        )
    }

    private static func settleOneTurn() async {
        try? await Task.sleep(nanoseconds: 100_000_000)
    }

    static func pollUntil(_ seconds: TimeInterval, _ condition: () -> Bool) async -> Bool {
        let end = Date().addingTimeInterval(seconds)
        while Date() < end {
            if condition() { return true }
            try? await Task.sleep(nanoseconds: 50_000_000)
        }
        return condition()
    }

    private final class WaitState: @unchecked Sendable {
        var continuation: CheckedContinuation<Bool, Never>?
        var observer: NSObjectProtocol?
        func finish(_ value: Bool) {
            guard let continuation else { return }
            self.continuation = nil
            if let observer { NotificationCenter.default.removeObserver(observer) }
            continuation.resume(returning: value)
        }
    }

    private static func waitFor(
        _ name: Notification.Name, object: AnyObject, trigger: () -> Void
    ) async -> Bool {
        let seconds = stateTimeout
        return await withCheckedContinuation { (continuation: CheckedContinuation<Bool, Never>) in
            let state = WaitState()
            state.continuation = continuation
            state.observer = NotificationCenter.default.addObserver(
                forName: name, object: object, queue: .main
            ) { _ in state.finish(true) }
            DispatchQueue.main.asyncAfter(deadline: .now() + seconds) { state.finish(false) }
            trigger()
        }
    }
}
