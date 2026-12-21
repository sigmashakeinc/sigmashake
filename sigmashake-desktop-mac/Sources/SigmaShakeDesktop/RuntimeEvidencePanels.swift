import AppKit
import ServiceManagement
@preconcurrency import UserNotifications
import WebKit

struct PanelDriver {
    var isVisible: () -> Bool
    var begin: (@escaping (NSApplication.ModalResponse) -> Void) -> Void
    var cancel: () -> Void

    static func real(_ panel: NSSavePanel) -> PanelDriver {
        PanelDriver(
            isVisible: { panel.isVisible },
            begin: { handler in panel.begin(completionHandler: handler) },
            cancel: { panel.cancel(nil) })
    }
}

struct PanelOutcome: Equatable {
    var appeared: Bool
    var response: NSApplication.ModalResponse?
}

@MainActor
enum PanelEvidence: @preconcurrency RuntimeEvidenceProviding {
    static let names = ["folder-picker", "save-panel", "toast", "click", "loginitem", "offline", "deep-link"]

    private static let guiNames: Set<String> = ["folder-picker", "save-panel", "click", "offline"]

    static let toggleEnv = "SSD_EVIDENCE_ALLOW_LOGIN_TOGGLE"

    static let notificationBlocker = "grant Notifications to SigmaShake Desktop in System Settings once"
    static let clickBlocker = "banner click needs Accessibility for the runner or a person"

    static var hasGUISession: () -> Bool = { !NSScreen.screens.isEmpty }
    static var makeDriver: (NSSavePanel) -> PanelDriver = { PanelDriver.real($0) }
    static var panelAppearTimeout: TimeInterval = 3
    static var panelCancelTimeout: TimeInterval = 3
    static var deliveryTimeout: TimeInterval = 5
    static var clickTimeout: TimeInterval = 25
    static var pageTimeout: TimeInterval = 10

    static var authorizationStatus: () async -> UNAuthorizationStatus = {
        await UNUserNotificationCenter.current().notificationSettings().authorizationStatus
    }
    static var deliveredIdentifiers: () async -> [String] = {
        await UNUserNotificationCenter.current().deliveredNotifications().map { $0.request.identifier }
    }
    static var removeDelivered: ([String]) -> Void = { identifiers in
        UNUserNotificationCenter.current().removeDeliveredNotifications(withIdentifiers: identifiers)
    }
    static var removePending: ([String]) -> Void = { identifiers in
        UNUserNotificationCenter.current().removePendingNotificationRequests(withIdentifiers: identifiers)
    }

    static func run(name: String, report: @escaping (RuntimeEvidenceResult) -> Void) {
        Task { @MainActor in
            if guiNames.contains(name), !hasGUISession() {
                report(
                    RuntimeEvidenceResult(
                        check: name, status: .partial,
                        evidence: "the check did not run: NSScreen.screens is empty",
                        blocker: "no GUI session"))
                return
            }
            switch name {
            case "folder-picker": report(folderPicker())
            case "save-panel": report(savePanel())
            case "toast": report(await toast())
            case "click": report(await click())
            case "loginitem":
                report(loginItem(environment: Paths.gatedEnvironment()))
            case "offline": report(await offline())
            case "deep-link": report(deepLink())
            default:
                report(
                    RuntimeEvidenceResult(
                        check: name, status: .fail, evidence: "no provider has this check name",
                        blocker: "unknown check"))
            }
        }
    }

    static func spin(_ seconds: TimeInterval, until condition: () -> Bool) -> Bool {
        let end = Date().addingTimeInterval(seconds)
        while Date() < end {
            if condition() { return true }
            RunLoop.current.run(mode: .default, before: Date().addingTimeInterval(0.05))
        }
        return condition()
    }

    static func drive(_ driver: PanelDriver, appearTimeout: TimeInterval, cancelTimeout: TimeInterval) -> PanelOutcome {
        final class Box { var response: NSApplication.ModalResponse? }
        let box = Box()
        driver.begin { box.response = $0 }
        let appeared = spin(appearTimeout) { driver.isVisible() }
        driver.cancel()
        _ = spin(cancelTimeout) { box.response != nil }
        return PanelOutcome(appeared: appeared, response: box.response)
    }

    static func panelVerdict(check: String, configProblems: [String], outcome: PanelOutcome) -> RuntimeEvidenceResult {
        if !configProblems.isEmpty {
            return RuntimeEvidenceResult(
                check: check, status: .fail,
                evidence: "the panel has the wrong settings",
                blocker: configProblems.joined(separator: "; "))
        }
        if !outcome.appeared {
            return RuntimeEvidenceResult(
                check: check, status: .fail,
                evidence: "begin() was called and isVisible stayed false",
                blocker: "panel did not appear")
        }
        guard let response = outcome.response else {
            return RuntimeEvidenceResult(
                check: check, status: .fail,
                evidence: "the panel was visible, and cancel() was called",
                blocker: "panel did not report a response after cancel")
        }
        if response == .cancel {
            return RuntimeEvidenceResult(
                check: check, status: .pass,
                evidence: "the panel turned visible, cancel() ended it, and the response is .cancel")
        }
        return RuntimeEvidenceResult(
            check: check, status: .fail,
            evidence: "the panel was visible, and cancel() was called",
            blocker: "the response is \(response.rawValue), not .cancel")
    }

    static func folderPicker() -> RuntimeEvidenceResult {
        var problems: [String] = []
        var outcome = PanelOutcome(appeared: false, response: nil)
        var reached = false
        let original = WizardRPC.runFolderPanel
        defer { WizardRPC.runFolderPanel = original }
        WizardRPC.runFolderPanel = { panel in
            reached = true
            if !panel.canChooseDirectories { problems.append("canChooseDirectories is false") }
            if panel.canChooseFiles { problems.append("canChooseFiles is true") }
            outcome = drive(
                makeDriver(panel), appearTimeout: panelAppearTimeout, cancelTimeout: panelCancelTimeout)
            return (outcome.response ?? .abort, nil)
        }
        let chosen = WizardRPC.promptForFolder(startDir: nil, title: "SigmaShake runtime evidence")
        guard reached else {
            return RuntimeEvidenceResult(
                check: "folder-picker", status: .fail,
                evidence: "WizardRPC.promptForFolder did not reach the panel step",
                blocker: "no panel built")
        }
        if chosen != nil { problems.append("promptForFolder returned a URL after Cancel") }
        return panelVerdict(check: "folder-picker", configProblems: problems, outcome: outcome)
    }

    static func savePanel() -> RuntimeEvidenceResult {
        let name = "ssg-runtime-evidence.json"
        let panel = SigmaShakeDesktop.WebDownloadDelegate.makeSavePanel(suggestedFilename: name)
        var problems: [String] = []
        if panel.nameFieldStringValue != name { problems.append("the name field is not the suggested name") }
        if !panel.canCreateDirectories { problems.append("canCreateDirectories is false") }
        AppActivator.activateApp()
        let outcome = drive(
            makeDriver(panel), appearTimeout: panelAppearTimeout, cancelTimeout: panelCancelTimeout)
        return panelVerdict(check: "save-panel", configProblems: problems, outcome: outcome)
    }

    private static var sharedNotifier: NotificationController?

    private static func notifier(onActivate: @escaping (String) -> Void) -> NotificationController {
        let controller = sharedNotifier ?? NotificationController()
        sharedNotifier = controller
        controller.installHandler(onActivate: onActivate)
        return controller
    }

    static func notificationGate(check: String, status: UNAuthorizationStatus) -> RuntimeEvidenceResult? {
        switch status {
        case .authorized, .provisional:
            return nil
        case .notDetermined, .denied:
            return RuntimeEvidenceResult(
                check: check, status: .partial,
                evidence: "notification authorization is \(statusName(status)); no banner was posted",
                blocker: notificationBlocker)
        default:
            return RuntimeEvidenceResult(
                check: check, status: .partial,
                evidence: "notification authorization is in an unsupported state (\(status.rawValue))",
                blocker: notificationBlocker)
        }
    }

    static func statusName(_ status: UNAuthorizationStatus) -> String {
        switch status {
        case .notDetermined: return "notDetermined"
        case .denied: return "denied"
        case .authorized: return "authorized"
        case .provisional: return "provisional"
        default: return "other(\(status.rawValue))"
        }
    }

    static func toastVerdict(check: String, status: UNAuthorizationStatus, delivered: Bool) -> RuntimeEvidenceResult {
        if let gate = notificationGate(check: check, status: status) { return gate }
        if delivered {
            return RuntimeEvidenceResult(
                check: check, status: .pass,
                evidence:
                    "authorization is \(statusName(status)); NotificationController.notify posted a request, and getDeliveredNotifications listed it"
            )
        }
        return RuntimeEvidenceResult(
            check: check, status: .fail,
            evidence: "authorization is \(statusName(status)); NotificationController.notify posted a request",
            blocker: "getDeliveredNotifications did not list the identifier in \(Int(deliveryTimeout)) s")
    }

    private static func postAndAwaitDelivery(id: String, notifier: NotificationController) async -> Bool {
        notifier.notify(
            identifier: id, title: "SigmaShake Desktop",
            body: "Runtime evidence check. You can ignore this banner.", subtitle: nil, silent: true)
        let end = Date().addingTimeInterval(deliveryTimeout)
        while Date() < end {
            if await deliveredIdentifiers().contains(id) { return true }
            try? await Task.sleep(nanoseconds: 200_000_000)
        }
        return await deliveredIdentifiers().contains(id)
    }

    static func toast() async -> RuntimeEvidenceResult {
        let status = await authorizationStatus()
        if let gate = notificationGate(check: "toast", status: status) { return gate }
        let id = "ssd-evidence-toast-\(ProcessInfo.processInfo.processIdentifier)"
        let delivered = await postAndAwaitDelivery(id: id, notifier: notifier(onActivate: { _ in }))
        removeDelivered([id])
        if !delivered { removePending([id]) }
        return toastVerdict(check: "toast", status: status, delivered: delivered)
    }

    static func clickVerdict(routed: Bool, appActive: Bool, keyWindowVisible: Bool) -> RuntimeEvidenceResult {
        guard routed else {
            return RuntimeEvidenceResult(
                check: "click", status: .partial,
                evidence:
                    "SSDNotifyDelegate.routeActivation did not fire in \(Int(clickTimeout)) s after READY",
                blocker: clickBlocker)
        }
        if appActive && keyWindowVisible {
            return RuntimeEvidenceResult(
                check: "click", status: .pass,
                evidence:
                    "the banner click reached SSDNotifyDelegate.routeActivation after READY; NSApp.isActive is true and a key window is visible"
            )
        }
        return RuntimeEvidenceResult(
            check: "click", status: .fail,
            evidence:
                "routeActivation fired; NSApp.isActive=\(appActive) keyWindowVisible=\(keyWindowVisible)",
            blocker: "the click did not bring the app to the front")
    }

    private final class ClickState {
        var armed = false
        var routed = false
        var controller: WebViewController?
    }

    static func click() async -> RuntimeEvidenceResult {
        let status = await authorizationStatus()
        if let gate = notificationGate(check: "click", status: status) { return gate }
        let id = "ssd-evidence-click-\(ProcessInfo.processInfo.processIdentifier)"
        let state = ClickState()
        let handler = notifier { identifier in
            guard state.armed, identifier == id else { return }
            state.routed = true
            let controller = WindowEvidence.makeDashboardController()
            state.controller = controller
            if let window = controller.window { AppActivator.activate(window) }
        }
        defer {
            removeDelivered([id])
            state.controller?.close()
        }
        guard await postAndAwaitDelivery(id: id, notifier: handler) else {
            return RuntimeEvidenceResult(
                check: "click", status: .fail,
                evidence: "NotificationController.notify posted a request",
                blocker: "the toast was not delivered, so there is no banner to click")
        }
        NSApp.hide(nil)
        _ = await WindowEvidence.pollUntil(2) { NSApp.isHidden }
        state.armed = true
        RuntimeEvidence.output(
            RuntimeEvidenceResult(
                check: "click", status: .partial, evidence: "READY", blocker: "waiting for banner click"
            ).jsonLine)
        let routed = await WindowEvidence.pollUntil(clickTimeout) { state.routed }
        var active = false
        var keyVisible = false
        if routed {
            _ = await WindowEvidence.pollUntil(5) {
                active = NSApp.isActive
                keyVisible = (state.controller?.window?.isVisible ?? false) && (state.controller?.window?.isKeyWindow ?? false)
                return active && keyVisible
            }
        }
        return clickVerdict(routed: routed, appActive: active, keyWindowVisible: keyVisible)
    }

    enum LoginBaseline: Equatable {
        case pass
        case alreadyOptedIn
        case fail(String)
    }

    enum LoginToggle: Equatable {
        case notRequested
        case skipped(String)
        case ran(onStatus: String, offStatus: String)
    }

    static func toggleRequested(environment: [String: String]) -> Bool {
        environment[toggleEnv] == "1"
    }

    static func loginBaseline(prefs: DesktopPrefs, live: SMAppService.Status, prior: SMAppService.Status)
        -> LoginBaseline
    {
        if live == .enabled {
            if prior == .enabled { return .alreadyOptedIn }
            return .fail("first run registered the login item without consent")
        }
        var problems: [String] = []
        if prefs.autostart != false {
            problems.append("autostart is \(prefs.autostart.map { String($0) } ?? "missing"), not false")
        }
        if prefs.autostartFirstRunDone != true {
            problems.append("autostartFirstRunDone is not true")
        }
        if prefs.autostartStatus != LoginItemLiveStatus.name(.notRegistered) {
            problems.append("autostartStatus is \(prefs.autostartStatus ?? "missing"), not notRegistered")
        }
        return problems.isEmpty ? .pass : .fail(problems.joined(separator: "; "))
    }

    static func loginVerdict(baseline: LoginBaseline, toggle: LoginToggle) -> RuntimeEvidenceResult {
        let first =
            "first run: autostart=false, autostartFirstRunDone=true, autostartStatus=notRegistered, SMAppService status is not enabled"
        switch baseline {
        case .alreadyOptedIn:
            return RuntimeEvidenceResult(
                check: "loginitem", status: .partial,
                evidence: "SMAppService.mainApp.status is enabled",
                blocker: "this account already opted in; run on a clean account")
        case .fail(let reason):
            return RuntimeEvidenceResult(
                check: "loginitem", status: .fail,
                evidence: "ensureFirstRun did not leave the default-off state",
                blocker: reason)
        case .pass:
            switch toggle {
            case .notRequested:
                return RuntimeEvidenceResult(
                    check: "loginitem", status: .partial, evidence: first,
                    blocker: "toggle half not run: set \(toggleEnv)=1 to run it")
            case .skipped(let reason):
                return RuntimeEvidenceResult(
                    check: "loginitem", status: .partial, evidence: first,
                    blocker: "toggle half not run: \(reason)")
            case .ran(let on, let off):
                let seen = "\(first); setEnabled(true) gave status \(on); setEnabled(false) gave status \(off)"
                if on == LoginItemLiveStatus.name(.enabled) && off == LoginItemLiveStatus.name(.notRegistered) {
                    return RuntimeEvidenceResult(check: "loginitem", status: .pass, evidence: seen)
                }
                return RuntimeEvidenceResult(
                    check: "loginitem", status: .fail, evidence: seen,
                    blocker: "the toggle did not give enabled and then notRegistered")
            }
        }
    }

    private static func runToggle(_ controller: LoginItemController) -> LoginToggle {
        defer { try? SMAppService.mainApp.unregister() }
        controller.setEnabled(true)
        let on = LoginItemLiveStatus.name(SMAppService.mainApp.status)
        controller.setEnabled(false)
        let off = LoginItemLiveStatus.name(SMAppService.mainApp.status)
        return .ran(onStatus: on, offStatus: off)
    }

    static func loginItem(environment: [String: String]) -> RuntimeEvidenceResult {
        let prior = SMAppService.mainApp.status
        if prior == .enabled { return loginVerdict(baseline: .alreadyOptedIn, toggle: .notRequested) }
        let controller = LoginItemController()
        controller.targetProvider = { .runningBundle }
        controller.ensureFirstRun()
        let live = SMAppService.mainApp.status
        let baseline = loginBaseline(prefs: DesktopPrefs.load(), live: live, prior: prior)
        if live == .enabled && prior != .enabled { try? SMAppService.mainApp.unregister() }
        guard baseline == .pass else { return loginVerdict(baseline: baseline, toggle: .notRequested) }
        guard toggleRequested(environment: environment) else {
            return loginVerdict(baseline: baseline, toggle: .notRequested)
        }
        guard prior == .notRegistered else {
            return loginVerdict(
                baseline: baseline,
                toggle: .skipped("the status before the check was \(LoginItemLiveStatus.name(prior)), not notRegistered"))
        }
        return loginVerdict(baseline: baseline, toggle: runToggle(controller))
    }

    static func offlineVerdict(href: String, readyState: String, firstTag: String, width: Double, height: Double)
        -> RuntimeEvidenceResult
    {
        let seen = "href=\(href) readyState=\(readyState) firstElement=\(firstTag) size=\(Int(width))x\(Int(height))"
        let onSetup = href.hasPrefix("\(ViewScheme.scheme)://\(ViewScheme.host)/setup/")
        if onSetup && readyState == "complete" && !firstTag.isEmpty && width > 0 && height > 0 {
            return RuntimeEvidenceResult(check: "offline", status: .pass, evidence: seen)
        }
        return RuntimeEvidenceResult(
            check: "offline", status: .fail, evidence: seen,
            blocker: "the bundled setup view did not render")
    }

    static func offline() async -> RuntimeEvidenceResult {
        guard Resources.viewDir("setup") != nil else {
            return RuntimeEvidenceResult(
                check: "offline", status: .fail,
                evidence: "no setup view under \(Resources.viewsRoot().path)",
                blocker: "setup view assets not found")
        }
        let config = WKWebViewConfiguration()
        ViewSchemeHandler.register(on: config)
        let web = WKWebView(frame: NSRect(x: 0, y: 0, width: 540, height: 480), configuration: config)
        web.load(URLRequest(url: ViewScheme.url("setup")))
        let script = """
            const first = document.body
              ? Array.from(document.body.children).find(e => !['SCRIPT', 'STYLE', 'LINK'].includes(e.tagName))
              : null;
            const rect = first ? first.getBoundingClientRect() : null;
            return JSON.stringify({
              href: location.href, ready: document.readyState, tag: first ? first.tagName : '',
              w: rect ? rect.width : 0, h: rect ? rect.height : 0 });
            """
        var last = offlineVerdict(href: "", readyState: "", firstTag: "", width: 0, height: 0)
        let end = Date().addingTimeInterval(pageTimeout)
        while Date() < end {
            if let text = try? await web.callAsyncJavaScript(script, arguments: [:], in: nil, contentWorld: .page) as? String,
                let data = text.data(using: .utf8),
                let object = try? JSONSerialization.jsonObject(with: data) as? [String: Any]
            {
                last = offlineVerdict(
                    href: object["href"] as? String ?? "", readyState: object["ready"] as? String ?? "",
                    firstTag: object["tag"] as? String ?? "", width: (object["w"] as? Double) ?? 0,
                    height: (object["h"] as? Double) ?? 0)
                if last.status == .pass { return last }
            }
            try? await Task.sleep(nanoseconds: 100_000_000)
        }
        return last
    }

    static func deepLinkVerdict(openPaths: [String], linkPaths: [String]) -> RuntimeEvidenceResult {
        guard !openPaths.isEmpty else {
            return RuntimeEvidenceResult(
                check: "deep-link", status: .fail,
                evidence: "AppContext.dispatch(.open) made no showMain call",
                blocker: "the open action was not observed")
        }
        if linkPaths == openPaths {
            return RuntimeEvidenceResult(
                check: "deep-link", status: .pass,
                evidence:
                    "DeepLinkController.handle(sigmashake://open) made the same WindowManaging.showMain call as AppContext.dispatch(.open): \(openPaths)"
            )
        }
        return RuntimeEvidenceResult(
            check: "deep-link", status: .fail,
            evidence: "dispatch(.open) gave \(openPaths); the deep link gave \(linkPaths)",
            blocker: "the deep link did not produce the open action")
    }

    @MainActor
    private final class RecordingWindows: WindowManaging {
        var paths: [String] = []
        func showSetup() {}
        func emitSetupStatus(_ status: SetupStatus) {}
        func closeSetup() {}
        func showWizard() {}
        func showMain(path: String) { paths.append(path) }
        func reloadMain() {}
        var hasMainWindow: Bool { false }
        func setMainWindowOpacity(_ opacity: Double) {}
        func navigateToTerminal(sessionId: String) {}
    }

    private final class RunningSupervisor: Supervisor {
        var handles: DaemonHandles? { DaemonHandles(dashboardPort: 1, adopted: true, daemonPID: nil, servePID: nil) }
        func start() throws -> DaemonHandles { handles! }
        func stop() {}
        func probeConfigGuardHealth(port: Int, timeoutMs: Int) -> ProtectionStatus { ProtectionStatus() }
        func probeMemoryGuardHealth(port: Int, timeoutMs: Int) -> MemoryProtectionStatus {
            MemoryProtectionStatus()
        }
    }

    static func deepLink() -> RuntimeEvidenceResult {
        let context = AppContext.shared
        let savedWindows = context.windows
        let savedSupervisor = context.supervisor
        let savedLink = context.deepLink
        let savedWizard = WizardStateStore.load()
        defer {
            context.windows = savedWindows
            context.supervisor = savedSupervisor
            context.deepLink = savedLink
            WizardStateStore.save { $0 = savedWizard }
        }
        let windows = RecordingWindows()
        context.windows = windows
        context.supervisor = RunningSupervisor()
        WizardStateStore.save { $0.setupCompleted = true }
        context.dispatch(.open)
        let openPaths = windows.paths
        windows.paths = []
        let controller = DeepLinkController()
        context.deepLink = controller
        if let url = URL(string: "sigmashake://open") { context.deepLink?.handle(url: url) }
        return deepLinkVerdict(openPaths: openPaths, linkPaths: windows.paths)
    }
}

struct PrivacyMenuObservation: Equatable {
    let path: String
    let titles: [String]
    let itemTitle: String?
    let action: String?
    let urls: [String]
}

@MainActor
enum PrivacyEvidence: @preconcurrency RuntimeEvidenceProviding {
    static let names = ["privacy"]

    static let itemTitle = "Privacy Policy"
    static let trayPath = "tray menu"
    static let helpPath = "main menu > Help"
    static let canonicalURL = "https://sigmashake.com/privacy"

    static let scopeNote =
        "The App Store Connect privacy URL is NOT observed (operator step). No App Review verdict is claimed."

    static var makeTrayMenu: () -> (menu: NSMenu, owner: AnyObject?) = {
        let controller = MenuBarController()
        return (controller.buildMenu(), controller)
    }
    static var makeMainMenu: () -> (menu: NSMenu, owner: AnyObject?) = {
        let controller = AppMenuController()
        return (controller.buildMainMenu().main, controller)
    }

    static func run(name: String, report: @escaping (RuntimeEvidenceResult) -> Void) {
        guard name == "privacy" else {
            report(
                RuntimeEvidenceResult(
                    check: name, status: .fail, evidence: "no provider has this check name",
                    blocker: "unknown check"))
            return
        }
        report(check())
    }

    static func check() -> RuntimeEvidenceResult {
        let tray = makeTrayMenu()
        let main = makeMainMenu()
        let helpMenu = main.menu.items.first { $0.title == "Help" }?.submenu
        let trayObservation = observe(path: trayPath, menu: tray.menu)
        let helpObservation = observe(path: helpPath, menu: helpMenu)
        withExtendedLifetime((tray.owner, main.owner)) {}
        return verdict(tray: trayObservation, help: helpObservation, isMAS: SsgPath.isMAS)
    }

    static func observe(path: String, menu: NSMenu?) -> PrivacyMenuObservation {
        let titles = menu?.items.map { $0.title }.filter { !$0.isEmpty } ?? []
        guard let item = menu?.items.first(where: { $0.title == itemTitle }) else {
            return PrivacyMenuObservation(path: path, titles: titles, itemTitle: nil, action: nil, urls: [])
        }
        let action = (item.representedObject as? AppAction)?.rawValue
        var urls: [String] = []
        let savedOpenURL = AppContext.openURL
        AppContext.openURL = { urls.append($0.absoluteString) }
        defer { AppContext.openURL = savedOpenURL }
        if let target = item.target as? NSObject, let selector = item.action {
            _ = target.perform(selector, with: item)
        }
        return PrivacyMenuObservation(
            path: path, titles: titles, itemTitle: item.title, action: action, urls: urls)
    }

    static func verdict(
        tray: PrivacyMenuObservation, help: PrivacyMenuObservation, isMAS: Bool
    ) -> RuntimeEvidenceResult {
        let accepted: Set<String> = [canonicalURL]
        var problems: [String] = []
        for observation in [tray, help] {
            if observation.itemTitle == nil {
                problems.append("\(observation.path) has no '\(itemTitle)' item")
                continue
            }
            if observation.action != AppAction.privacy.rawValue {
                problems.append(
                    "\(observation.path) item action is \(observation.action ?? "nil"), not \(AppAction.privacy.rawValue)")
            }
            if observation.urls.count != 1 || !accepted.contains(observation.urls[0]) {
                problems.append(
                    "\(observation.path) click opened \(observation.urls.isEmpty ? "no url" : observation.urls.joined(separator: ",")), not \(canonicalURL)"
                )
            }
        }
        let observed = [tray, help].map { observation in
            "[\(observation.path)] item=\(observation.itemTitle.map { "'\($0)'" } ?? "none") "
                + "action=\(observation.action ?? "nil") url=\(observation.urls.joined(separator: ",")) "
                + "titles=\(observation.titles.joined(separator: "|"))"
        }.joined(separator: "; ")
        let evidence =
            "SsgPath.isMAS=\(isMAS). The item was clicked through its target and selector, with AppContext.openURL replaced (no browser opened). "
            + observed + ". " + scopeNote
        return RuntimeEvidenceResult(
            check: "privacy", status: problems.isEmpty ? .pass : .fail, evidence: evidence,
            blocker: problems.joined(separator: "; "))
    }
}
