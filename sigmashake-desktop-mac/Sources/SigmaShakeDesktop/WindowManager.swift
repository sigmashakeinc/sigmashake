import AppKit
import SsfwContract
import WebKit

@MainActor
final class WindowManager: WindowManaging {
    private var setupWindow: WebViewController?
    private var mainWindow: WebViewController?
    private var wizardWindow: WebViewController?
    private var mainGlass: DesktopGlassController?
    private var reduceTransparencyObserver: NSObjectProtocol?

    init() {
        NotificationCenter.default.addObserver(
            forName: .ssgCloseWizard, object: nil, queue: .main
        ) { [weak self] _ in
            MainActor.assumeIsolated { self?.closeWizard() }
        }

        reduceTransparencyObserver = NSWorkspace.shared.notificationCenter.addObserver(
            forName: NSWorkspace.accessibilityDisplayOptionsDidChangeNotification, object: nil, queue: .main
        ) { [weak self] _ in
            MainActor.assumeIsolated {
                self?.mainGlass?.setReduceTransparency(desktopReduceTransparencyProvider())
            }
        }
    }

    deinit {
        if let reduceTransparencyObserver {
            NSWorkspace.shared.notificationCenter.removeObserver(reduceTransparencyObserver)
        }
    }

    func showSetup() {
        if let setupWindow {
            setupWindow.showAndFocus()
            return
        }

        let config = AppContext.shared.webBridge?.configuration(for: "setup") ?? WKWebViewConfiguration()
        ViewSchemeHandler.register(on: config)

        let vc = WebViewController(
            title: "Starting SigmaShake…",
            configuration: config,
            defaultSize: NSSize(width: 540, height: 480),
            stateKey: nil,
            resizable: false
        )
        vc.onClose = { [weak self] in self?.setupWindow = nil }
        setupWindow = vc

        guard Resources.viewDir("setup") != nil else {
            Log.line("showSetup: setup view assets not found under \(Resources.viewsRoot().path)")
            vc.showAndFocus()
            return
        }
        vc.webView.load(URLRequest(url: ViewScheme.url("setup")))
        AppContext.shared.webBridge?.attach(view: "setup", webView: vc.webView)
        vc.showAndFocus()
    }

    func emitSetupStatus(_ status: SetupStatus) {
        AppContext.shared.lastSetupStatus = status.json
        AppContext.shared.webBridge?.push(view: "setup", message: "setupStatus", payload: status.json)
    }

    func closeSetup() {
        guard let setupWindow else { return }
        self.setupWindow = nil
        setupWindow.onClose = nil
        setupWindow.window?.close()
    }

    func showWizard() {
        if let wizardWindow {
            wizardWindow.showAndFocus()
            return
        }

        let config = AppContext.shared.webBridge?.configuration(for: "wizard") ?? WKWebViewConfiguration()
        ViewSchemeHandler.register(on: config)

        let vc = WebViewController(
            title: "Welcome to SigmaShake",
            configuration: config,
            defaultSize: NSSize(width: 1040, height: 760),
            stateKey: "wizard"
        )
        vc.onClose = { [weak self] in self?.wizardWindow = nil }
        wizardWindow = vc

        guard Resources.viewDir("wizard") != nil else {
            Log.line("showWizard: wizard view assets not found under \(Resources.viewsRoot().path)")
            vc.showAndFocus()
            return
        }
        vc.webView.load(URLRequest(url: ViewScheme.url("wizard")))
        AppContext.shared.webBridge?.attach(view: "wizard", webView: vc.webView)
        vc.showAndFocus()
    }

    func closeWizard() {
        guard let wizardWindow else { return }
        self.wizardWindow = nil
        wizardWindow.onClose = nil
        wizardWindow.window?.close()
    }

    @MainActor
    static func dashboardConfiguration(gateway: SsfwGateway) -> WKWebViewConfiguration {
        let config = WKWebViewConfiguration()
        if SsgPath.isMAS {
            let mas = WKUserScript(
                source: "window.__SSG_MAS__ = true; window.__SSG_MAS_PLATFORM__ = \"mac\";",
                injectionTime: .atDocumentStart,
                forMainFrameOnly: true
            )
            config.userContentController.addUserScript(mas)
        }
        config.userContentController.add(
            SsfwMainHandler(gateway: gateway), name: SsfwMainHandler.channelName)
        return config
    }

    func showMain(path: String) {
        guard let port = AppContext.shared.dashboardPort else {
            Log.line("showMain: no dashboard port yet — kicking supervisor to (re)start")
            showSetup()
            let supervisor = AppContext.shared.supervisor
            Task.detached(priority: .userInitiated) {
                do {
                    let h = try supervisor?.start()
                    await MainActor.run {
                        guard let p = h?.dashboardPort else { return }
                        AppContext.shared.windows?.showMain(path: path)
                        _ = p
                    }
                } catch let e as SupervisorError {
                    await MainActor.run {
                        AppContext.shared.windows?.emitSetupStatus(
                            .error(stage: e.stage, message: e.detail))
                    }
                } catch {
                    await MainActor.run {
                        AppContext.shared.windows?.emitSetupStatus(
                            .error(stage: .daemonFailed, message: "\(error)"))
                    }
                }
            }
            return
        }
        let url = DashboardToken.withToken("http://127.0.0.1:\(port)\(path)")

        switch plan(hasWindow: mainWindow != nil, path: path) {
        case .focus:
            mainWindow?.showAndFocus()
            return
        case .navigate:
            if let req = URL(string: url) {
                mainWindow?.webView.load(URLRequest(url: req))
            }
            mainWindow?.showAndFocus()
            return
        case .create:
            break
        }

        let gateway = SsfwGateway.main(
            opacity: { [weak self] newOpacity in self?.mainGlass?.requestOpacity(newOpacity) },
            hostInfo: { [weak self] in self?.mainGlass?.hostInfo })
        let config = WindowManager.dashboardConfiguration(gateway: gateway)

        let reduceTransparency = desktopReduceTransparencyProvider()
        let (opacity, translucent) = resolveDesktopWindowOpacity(
            getenv: { Paths.env($0) },
            persisted: persistedDesktopWindowOpacity(),
            reduceTransparency: reduceTransparency)

        let vc = WebViewController(
            title: "SigmaShake Desktop",
            configuration: config,
            defaultSize: NSSize(width: 1280, height: 800),
            stateKey: "main"
        )
        vc.webView.navigationDelegate = vc.downloadDelegate
        vc.downloadDelegate.reloadURL = {
            guard let p = AppContext.shared.dashboardPort else { return nil }
            return URL(string: DashboardToken.withToken("http://127.0.0.1:\(p)\(path)"))
        }
        vc.onClose = { [weak self] in
            self?.mainWindow = nil
            self?.mainGlass = nil
        }
        mainWindow = vc

        if let win = vc.window {
            let container = NSView(frame: win.contentView?.bounds ?? .zero)
            container.autoresizingMask = [.width, .height]
            let webView = vc.webView
            let material = DesktopGlassMaterial.install(in: container)
            webView.frame = container.bounds
            webView.autoresizingMask = [.width, .height]
            container.addSubview(webView)
            win.contentView = container
            mainGlass = DesktopGlassController(
                window: win, webView: webView, materialView: material,
                opacity: opacity, translucent: translucent, reduceTransparency: reduceTransparency)
        }

        guard let req = URL(string: url) else {
            Log.line("showMain: could not form dashboard URL from \(url)")
            vc.showAndFocus()
            return
        }
        gateVisibleNavigation(controller: vc, dashboardURL: req, port: port)
        vc.showAndFocus()
    }

    private func gateVisibleNavigation(controller vc: WebViewController, dashboardURL req: URL, port: Int)
    {
        vc.webView.loadHTMLString(DashboardReadiness.loadingHTML(), baseURL: nil)
        let supervisor = AppContext.shared.supervisor
        let urlString = req.absoluteString
        Task.detached(priority: .userInitiated) {
            for _ in 0..<DashboardReadiness.maxRetries {
                let status = supervisor?.probeDashboardHealthz(port: port, timeoutMs: 1000)
                if DashboardReadiness.decide(healthzStatus: status) == .navigate {
                    await MainActor.run { [weak self] in
                        self?.loadDashboardIntoMainWindow(urlString)
                    }
                    return
                }
                try? await Task.sleep(nanoseconds: UInt64(DashboardReadiness.retryDelaySeconds * 1_000_000_000))
            }
            await MainActor.run { [weak self] in
                self?.loadDashboardIntoMainWindow(urlString)
            }
        }
    }

    private func loadDashboardIntoMainWindow(_ urlString: String) {
        guard let main = mainWindow, let req = URL(string: urlString) else { return }
        main.webView.load(URLRequest(url: req))
    }

    static func reloadURL(current: URL?, livePort: Int) -> String {
        let root = "http://127.0.0.1:\(livePort)/"
        guard let current, current.scheme == "http", current.host == "127.0.0.1", current.port == livePort
        else { return root }
        return current.absoluteString
    }

    func reloadMain() {
        guard let port = AppContext.shared.dashboardPort else {
            Log.line("reloadMain: no dashboard port yet — daemon not ready")
            return
        }
        guard let main = mainWindow else {
            showMain(path: "")
            return
        }
        let tokenized = DashboardToken.withToken(Self.reloadURL(current: main.webView.url, livePort: port))
        guard let req = URL(string: tokenized) else {
            Log.line("reloadMain: could not form reload URL from \(tokenized)")
            return
        }
        main.webView.load(URLRequest(url: req))
    }

    func showReconnecting() {
        guard let main = mainWindow else { return }
        Log.line("main window: leaving the dashboard origin — the port is revoked or the serve restarts")
        main.webView.loadHTMLString(DashboardReadiness.reconnectingHTML(), baseURL: nil)
    }

    func showServeDown() {
        guard let main = mainWindow else { return }
        ShellErrorPage.show(ssfwPageServeDown, in: main.webView, livePort: AppContext.shared.dashboardPort ?? 0)
    }

    func syncMainOrigin() {
        guard let main = mainWindow else { return }
        switch DashboardReadiness.originAction(
            currentURL: main.webView.url, liveProvenPort: AppContext.shared.dashboardPort)
        {
        case .keep:
            return
        case .showReconnecting:
            showReconnecting()
        case .loadDashboard(let port):
            let url = DashboardToken.withToken("http://127.0.0.1:\(port)/")
            if let req = URL(string: url) { main.webView.load(URLRequest(url: req)) }
        }
    }

    var hasMainWindow: Bool { mainWindow != nil }

    var mainWebViewForTesting: WKWebView? { mainWindow?.webView }

    func setMainWindowOpacity(_ opacity: Double) {
        if let mainGlass {
            mainGlass.requestOpacity(opacity)
        } else if !desktopReduceTransparencyProvider() {
            persistDesktopWindowOpacity(DesktopGlassController.clampOpacity(opacity))
        }
    }

    func navigateToTerminal(sessionId: String) {
        let encodedId = sessionId.addingPercentEncoding(withAllowedCharacters: .urlQueryValueAllowed) ?? ""
        let path = sessionId.isEmpty
            ? "/plugins/terminal"
            : "/plugins/terminal?id=\(encodedId)"
        showMain(path: path)
        AppActivator.activateApp()
    }

    var setupWebView: WKWebView? { setupWindow?.webView }
    var wizardWebView: WKWebView? { wizardWindow?.webView }
    var mainWebView: WKWebView? { mainWindow?.webView }

    private enum MainWindowPlan { case create, navigate, focus }

    private func plan(hasWindow: Bool, path: String) -> MainWindowPlan {
        if !hasWindow { return .create }
        return path.isEmpty ? .focus : .navigate
    }
}

let DefaultWindowOpacity: Double = 0.65

func parseDesktopWindowOpacity(_ raw: String?) -> Double? {
    guard let raw else { return nil }
    let s = raw.trimmingCharacters(in: .whitespacesAndNewlines)
    if s.isEmpty { return nil }
    guard let v = Double(s), v.isFinite, v >= 0, v <= 1 else { return nil }
    return v
}

func desktopTransparencyEnabled(_ raw: String?) -> Bool {
    guard let raw else { return false }
    let v = raw.trimmingCharacters(in: .whitespacesAndNewlines)
    return v == "1" || v.caseInsensitiveCompare("true") == .orderedSame
}

func desktopTransparencyDisabled(_ raw: String?) -> Bool {
    guard let raw else { return false }
    let v = raw.trimmingCharacters(in: .whitespacesAndNewlines)
    return v == "0" || v.caseInsensitiveCompare("false") == .orderedSame
}

var desktopReduceTransparencyProvider: () -> Bool = {
    NSWorkspace.shared.accessibilityDisplayShouldReduceTransparency
}

func resolveDesktopWindowOpacity(
    getenv: (String) -> String?,
    persisted: String?,
    reduceTransparency: Bool = false
) -> (opacity: Double, translucent: Bool) {
    if reduceTransparency {
        return (1.0, false)
    }
    if desktopTransparencyDisabled(getenv("SIGMASHAKE_DESKTOP_TRANSPARENT")) {
        return (1.0, false)
    }
    let resolved =
        parseDesktopWindowOpacity(getenv("SIGMASHAKE_DESKTOP_OPACITY"))
        ?? parseDesktopWindowOpacity(persisted)
        ?? DefaultWindowOpacity
    return resolved >= 1.0 ? (1.0, false) : (resolved, true)
}

func persistedDesktopWindowOpacity() -> String? {
    let path = (Paths.sigmashakeHome() as NSString)
        .appendingPathComponent("desktop-prefs.json")
    guard let data = FileManager.default.contents(atPath: path),
        let obj = try? JSONSerialization.jsonObject(with: data) as? [String: Any]
    else {
        return nil
    }
    if let s = obj["windowOpacity"] as? String {
        return s
    }
    if let n = obj["windowOpacity"] as? NSNumber {
        return n.stringValue
    }
    return nil
}

func persistDesktopWindowOpacity(_ opacity: Double) {
    let path = (Paths.sigmashakeHome() as NSString)
        .appendingPathComponent("desktop-prefs.json")
    var obj: [String: Any] = [:]
    if let data = FileManager.default.contents(atPath: path),
        let existing = try? JSONSerialization.jsonObject(with: data) as? [String: Any]
    {
        obj = existing
    }
    obj["windowOpacity"] = String(opacity)
    let dir = (path as NSString).deletingLastPathComponent
    try? FileManager.default.createDirectory(atPath: dir, withIntermediateDirectories: true)
    guard
        let data = try? JSONSerialization.data(
            withJSONObject: obj, options: [.prettyPrinted, .sortedKeys])
    else { return }
    try? data.write(to: URL(fileURLWithPath: path))
}
