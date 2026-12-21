import AppKit
import SsfwContract
import WebKit

enum ShellClock {
    static func nowMs() -> Int { Int(clock_gettime_nsec_np(CLOCK_MONOTONIC) / 1_000_000) }
}

@MainActor
enum ShellErrorPage {
    private static let shellNavigations = NSHashTable<WKNavigation>.weakObjects()
    private static let errorNavigations = NSHashTable<WKNavigation>.weakObjects()
    private static let errorPageViews = NSHashTable<WKWebView>.weakObjects()

    static func loadHTML(_ webView: WKWebView, html: String, errorPage: Bool) {
        guard let navigation = webView.loadHTMLString(html, baseURL: nil) else { return }
        shellNavigations.add(navigation)
        if errorPage { errorNavigations.add(navigation) }
    }

    static var load: (WKWebView, String) -> Void = { webView, html in
        ShellErrorPage.loadHTML(webView, html: html, errorPage: true)
    }

    static func isShellNavigation(_ navigation: WKNavigation?) -> Bool {
        guard let navigation else { return false }
        return shellNavigations.contains(navigation)
    }

    static func isShowing(in webView: WKWebView) -> Bool {
        errorPageViews.contains(webView)
    }

    static func didCommit(_ webView: WKWebView, navigation: WKNavigation?) {
        if let navigation, errorNavigations.contains(navigation) { return }
        errorPageViews.remove(webView)
    }

    static func show(_ variant: String, in webView: WKWebView, livePort: Int) {
        let html = ssfwErrorPage(variant, livePort: livePort)
        guard !html.isEmpty else {
            Log.line("ShellErrorPage: no page for the variant \(variant)")
            return
        }
        errorPageViews.add(webView)
        load(webView, html)
    }

    static func reloadTarget(requested: URL?, current: URL?, livePort: Int?, shellPageShown: Bool) -> URL? {
        guard shellPageShown, let requested, let livePort else { return nil }
        guard current == nil || current?.absoluteString == "about:blank" else { return nil }
        let root = "http://127.0.0.1:\(livePort)/"
        guard requested.absoluteString == root else { return nil }
        let tokenized = DashboardToken.withToken(root)
        return tokenized == root ? nil : URL(string: tokenized)
    }
}

@MainActor
final class WebContentRecovery {
    enum Outcome: Equatable {
        case reload(afterMs: Int)
        case errorPage
    }

    var now: () -> Int = ShellClock.nowMs
    var livePort: () -> Int = { AppContext.shared.dashboardPort ?? 0 }
    var reloadURL: () -> URL?
    var schedule: (_ delayMs: Int, _ work: @escaping @MainActor () -> Void) -> Void = { delayMs, work in
        DispatchQueue.main.asyncAfter(deadline: .now() + .milliseconds(delayMs)) {
            MainActor.assumeIsolated { work() }
        }
    }

    private(set) var crashesMs: [Int] = []

    init(reloadURL: @escaping () -> URL? = { nil }) {
        self.reloadURL = reloadURL
    }

    @discardableResult
    func handleTermination(_ webView: WKWebView) -> Outcome {
        let time = now()
        crashesMs = crashesMs.filter { time &- $0 < ssfwRecoveryWindowMs }
        let decision = ssfwRecoveryDecision(earlierCrashesMs: crashesMs, nowMs: time)
        crashesMs.append(time)
        guard decision.action == "reload" else {
            Log.line("web content process stopped \(crashesMs.count) times: showing the error page")
            ShellErrorPage.show(ssfwRecoveryTerminalPage, in: webView, livePort: livePort())
            return .errorPage
        }
        Log.line("web content process stopped: reload in \(decision.reloadAfterMs) ms")
        schedule(decision.reloadAfterMs) { [weak self, weak webView] in
            guard let self, let webView else { return }
            if let url = self.reloadURL() {
                webView.load(URLRequest(url: url))
            } else {
                ShellErrorPage.show(ssfwPageServeDown, in: webView, livePort: self.livePort())
            }
        }
        return .reload(afterMs: decision.reloadAfterMs)
    }
}

@MainActor
final class WakeRefresh {
    enum Outcome: Equatable {
        case ignored
        case reloadedView
        case showedServeDown
    }

    var now: () -> Int = ShellClock.nowMs
    var livePort: () -> Int? = { AppContext.shared.dashboardPort }
    var checkHealth: (_ port: Int, _ timeoutMs: Int) async -> Bool = { port, timeoutMs in
        await WakeRefresh.probeHealth(port: port, timeoutMs: timeoutMs)
    }
    var reloadView: () -> Void = {
        guard AppContext.shared.windows?.hasMainWindow == true else { return }
        AppContext.shared.windows?.reloadMain()
    }
    var showServeDown: () -> Void = { AppContext.shared.windows?.showServeDown() }

    private var lastHandledMs = -1
    private var observer: NSObjectProtocol?

    func start(center: NotificationCenter = NSWorkspace.shared.notificationCenter) {
        guard observer == nil else { return }
        observer = center.addObserver(forName: NSWorkspace.didWakeNotification, object: nil, queue: .main) {
            [weak self] _ in
            Task { @MainActor in await self?.handleWake() }
        }
    }

    func stop(center: NotificationCenter = NSWorkspace.shared.notificationCenter) {
        if let observer { center.removeObserver(observer) }
        observer = nil
    }

    @discardableResult
    func handleWake() async -> Outcome {
        let time = now()
        if ssfwWakeDecision(lastHandledMs: lastHandledMs, nowMs: time, healthOk: true) == "ignore" {
            return .ignored
        }
        lastHandledMs = time
        var healthy = false
        if let port = livePort() {
            healthy = await checkHealth(port, ssfwWakeHealthTimeoutMs)
        }
        if ssfwWakeDecision(lastHandledMs: -1, nowMs: time, healthOk: healthy) == "reload-view" {
            Log.line("wake: the serve answers, reloading the view")
            reloadView()
            return .reloadedView
        }
        Log.line("wake: the serve does not answer, showing the serve-down page")
        showServeDown()
        return .showedServeDown
    }

    static func probeHealth(port: Int, timeoutMs: Int) async -> Bool {
        let supervisor = AppContext.shared.supervisor
        return await Task.detached {
            guard let status = supervisor?.probeDashboardHealthz(port: port, timeoutMs: timeoutMs) else {
                return false
            }
            return (200...299).contains(status) || status == 401
        }.value
    }
}

enum EngineFloor {
    static let os = "mac"

    static func versionString(_ version: OperatingSystemVersion) -> String {
        "\(version.majorVersion).\(version.minorVersion).\(version.patchVersion)"
    }

    static func record(
        osVersion: OperatingSystemVersion = ProcessInfo.processInfo.operatingSystemVersion
    ) -> SSFWEngineRecord {
        ssfwEngineRecord(os, versionString(osVersion))
    }

    @discardableResult
    static func checkAtLaunch(
        osVersion: OperatingSystemVersion = ProcessInfo.processInfo.operatingSystemVersion,
        warn: (_ title: String, _ body: String) -> Void
    ) -> SSFWEngineRecord {
        let version = versionString(osVersion)
        let result = ssfwEngineRecord(os, version)
        Log.line(
            "engine floor: engineFloor=\(result.floor) engineVersion=\(result.version) "
                + "engineStatus=\(result.status) engineOk=\(result.ok)")
        let text = ssfwEngineWarning(os, version)
        if !text.isEmpty { warn("The dashboard may not display correctly", text) }
        return result
    }
}

@MainActor
enum EngineProbe {
    private(set) static var verdict: String?
    private static var running = false

    static var warn: (_ title: String, _ body: String) -> Void = { title, body in
        AppContext.shared.notifications?.notify(
            identifier: "engine-probe", title: title, body: body, subtitle: nil, silent: true)
    }

    static func runOnce(in webView: WKWebView) {
        guard verdict == nil, !running, let url = webView.url, url.scheme == "http", url.host == "127.0.0.1",
            let port = url.port, port == AppContext.shared.dashboardPort
        else { return }
        running = true
        webView.evaluateJavaScript(ssfwEngineProbeScript, in: nil, in: .defaultClient) { outcome in
            var answer = ""
            if case .success(let value) = outcome { answer = value as? String ?? "" }
            Task { @MainActor in finish(answer: answer) }
        }
    }

    static func finish(answer: String) {
        running = false
        let result = ssfwEngineProbeVerdict(answer)
        verdict = result
        Log.line("engine probe: \(result)")
        if result != "ok" {
            warn(
                "The dashboard may not display correctly",
                "A feature check of the web engine failed (\(result)). SigmaShake keeps running.")
        }
    }

    static func reset() {
        verdict = nil
        running = false
    }
}
