import AppKit
import Foundation
import SsfwContract
import WebKit
import XCTest

@testable import SigmaShakeDesktop

@MainActor
final class ShellPolicyTests: SSDTestCase {
    private var pages: [String] = []
    private var savedLoad: ((WKWebView, String) -> Void)!
    private var savedWarn: ((String, String) -> Void)!

    override func setUpWithError() throws {
        try super.setUpWithError()
        pages = []
        savedLoad = ShellErrorPage.load
        savedWarn = EngineProbe.warn
        ShellErrorPage.load = { [unowned self] _, html in self.pages.append(html) }
        EngineProbe.reset()
    }

    override func tearDown() {
        ShellErrorPage.load = savedLoad
        EngineProbe.warn = savedWarn
        EngineProbe.reset()
        super.tearDown()
    }

    private func eventually(_ timeout: TimeInterval = 10, _ condition: () -> Bool) -> Bool {
        let deadline = Date().addingTimeInterval(timeout)
        while Date() < deadline {
            if condition() { return true }
            RunLoop.main.run(until: Date().addingTimeInterval(0.02))
        }
        return condition()
    }

    private func installMocks(port: Int? = 5599) -> AppContextFixture.Mocks {
        let mocks = AppContextFixture.install()
        if let port {
            mocks.supervisor.handles = DaemonHandles(dashboardPort: port, adopted: false, daemonPID: 1, servePID: 2)
        }
        return mocks
    }

    private func assertServeUntouched(_ supervisor: MockSupervisor, file: StaticString = #filePath, line: UInt = #line) {
        for call in ["start", "stop", "detach"] {
            XCTAssertEqual(supervisor.log.count(call), 0, "the serve must not see \(call)", file: file, line: line)
        }
    }

    private func makeRecovery(clock: FakeClock, reloads: Reloads) -> WebContentRecovery {
        let recovery = WebContentRecovery(reloadURL: { URL(string: "http://127.0.0.1:5599/?token=t") })
        recovery.now = { clock.ms }
        recovery.livePort = { 5599 }
        recovery.schedule = { delayMs, work in
            reloads.delays.append(delayMs)
            work()
        }
        return recovery
    }

    private final class FakeClock { var ms = 1000 }
    private final class Reloads { var delays: [Int] = [] }

    func testAStoppedContentProcessReloadsWithTheGeneratedBackoffThenShowsTheErrorPage() {
        let clock = FakeClock()
        let reloads = Reloads()
        let recovery = makeRecovery(clock: clock, reloads: reloads)
        let webView = WKWebView(frame: .zero)
        var outcomes: [WebContentRecovery.Outcome] = []
        for _ in 0..<ssfwRecoveryMaxRetries {
            outcomes.append(recovery.handleTermination(webView))
            clock.ms += 1000
        }
        let expected = ssfwRecoveryBackoffMs.prefix(ssfwRecoveryMaxRetries).map { WebContentRecovery.Outcome.reload(afterMs: $0) }
        XCTAssertEqual(outcomes, Array(expected), "reload with the generated backoff")
        XCTAssertEqual(reloads.delays, ssfwRecoveryBackoffMs.prefix(ssfwRecoveryMaxRetries).map { $0 })
        XCTAssertTrue(pages.isEmpty, "no error page inside the cap")

        XCTAssertEqual(recovery.handleTermination(webView), .errorPage, "the next crash is past the cap")
        XCTAssertEqual(pages.count, 1)
        XCTAssertEqual(pages.first, ssfwErrorPage(ssfwRecoveryTerminalPage, livePort: 5599))
        XCTAssertTrue(pages[0].contains("http://127.0.0.1:5599/"), "Reload goes to the live port")
        XCTAssertEqual(reloads.delays.count, ssfwRecoveryMaxRetries, "no reload is scheduled after the cap")
    }

    func testCrashesOutsideTheWindowDoNotCount() {
        let clock = FakeClock()
        let reloads = Reloads()
        let recovery = makeRecovery(clock: clock, reloads: reloads)
        let webView = WKWebView(frame: .zero)
        for _ in 0..<ssfwRecoveryMaxRetries { recovery.handleTermination(webView) }
        clock.ms += ssfwRecoveryWindowMs + 1
        XCTAssertEqual(
            recovery.handleTermination(webView), .reload(afterMs: ssfwRecoveryBackoffMs[0]),
            "the old crashes left the window")
        XCTAssertEqual(recovery.crashesMs.count, 1, "the list drops the old crashes")
    }

    func testTheNavigationDelegateHooksTheRecoveryAndNeverTouchesTheServe() {
        let mocks = installMocks()
        let delegate = WebDownloadDelegate()
        let reloads = Reloads()
        delegate.recovery.schedule = { delayMs, _ in reloads.delays.append(delayMs) }
        delegate.webViewWebContentProcessDidTerminate(WKWebView(frame: .zero))
        XCTAssertEqual(reloads.delays, [ssfwRecoveryBackoffMs[0]])
        assertServeUntouched(mocks.supervisor)
    }

    func testTheRecoveryAsksForTheDashboardURLWhenTheDelayEnds() {
        let delegate = WebDownloadDelegate()
        var asked = 0
        delegate.reloadURL = {
            asked += 1
            return URL(string: "http://127.0.0.1:5599/?token=t")
        }
        var work: (@MainActor () -> Void)?
        delegate.recovery.schedule = { _, task in work = task }
        let webView = WKWebView(frame: .zero)
        delegate.webViewWebContentProcessDidTerminate(webView)
        XCTAssertEqual(asked, 0, "nothing happens before the delay ends")
        work?()
        XCTAssertEqual(asked, 1, "the reload takes the token-gated URL of the live port")
        withExtendedLifetime(webView) {}
    }

    private final class ReloadSpyWebView: WKWebView {
        var reloads = 0
        override func reload() -> WKNavigation? {
            reloads += 1
            return super.reload()
        }
    }

    func testTheRecoveryWithNoDashboardURLShowsTheServeDownPageAndNeverReloadsTheOldURL() {
        let recovery = WebContentRecovery(reloadURL: { nil })
        recovery.livePort = { 5599 }
        recovery.schedule = { _, work in work() }
        let web = ReloadSpyWebView(frame: .zero)
        XCTAssertEqual(recovery.handleTermination(web), .reload(afterMs: ssfwRecoveryBackoffMs[0]))
        XCTAssertEqual(web.reloads, 0, "the old URL is not loaded again")
        XCTAssertEqual(pages, [ssfwErrorPage(ssfwPageServeDown, livePort: 5599)])
        XCTAssertTrue(ShellErrorPage.isShowing(in: web), "the serve-down page is the page of the view")
    }

    func testTheDefaultSchedulerRunsTheReloadAfterTheBackoff() {
        var asked = 0
        let recovery = WebContentRecovery(reloadURL: {
            asked += 1
            return nil
        })
        let webView = WKWebView(frame: .zero)
        recovery.handleTermination(webView)
        XCTAssertEqual(asked, 0, "the reload waits for the delay")
        XCTAssertTrue(eventually { asked == 1 }, "the reload ran after \(ssfwRecoveryBackoffMs[0]) ms")
        withExtendedLifetime((recovery, webView)) {}
    }

    func testAnOsVersionBelowTheFloorWarnsAndTheAppKeepsRunning() {
        let mocks = installMocks()
        let below = OperatingSystemVersion(majorVersion: 12, minorVersion: 6, patchVersion: 0)
        AppDelegate().checkEngineFloor(osVersion: below)
        XCTAssertEqual(mocks.notifications.notifications.count, 1)
        XCTAssertEqual(mocks.notifications.notifications.first?.id, "engine-floor")
        XCTAssertEqual(mocks.notifications.notifications.first?.body, ssfwEngineWarning("mac", "12.6.0"))
        XCTAssertFalse(mocks.notifications.notifications[0].body.isEmpty)
        assertServeUntouched(mocks.supervisor)
    }

    func testAnOsVersionAtOrAboveTheFloorGivesNoWarning() {
        let mocks = installMocks()
        for version in [(13, 3, 0), (14, 2, 1), (27, 0, 1)] {
            AppDelegate().checkEngineFloor(
                osVersion: OperatingSystemVersion(majorVersion: version.0, minorVersion: version.1, patchVersion: version.2))
        }
        XCTAssertTrue(mocks.notifications.notifications.isEmpty)
    }

    func testTheEngineRecordHasTheFourFieldsOfTheContract() {
        let below = EngineFloor.record(osVersion: OperatingSystemVersion(majorVersion: 12, minorVersion: 6, patchVersion: 0))
        XCTAssertEqual(below.floor, ssfwEngineFloor("mac"))
        XCTAssertEqual(below.version, "12.6.0")
        XCTAssertEqual(below.status, "below")
        XCTAssertFalse(below.ok)
        let fine = EngineFloor.record(osVersion: OperatingSystemVersion(majorVersion: 14, minorVersion: 2, patchVersion: 1))
        XCTAssertEqual(fine.status, "ok")
        XCTAssertTrue(fine.ok)
    }

    func testTheRealOsOfThisRunIsAtOrAboveTheFloor() {
        XCTAssertTrue(EngineFloor.record().ok, "the package needs macOS 14, the floor is lower")
    }

    func testTheRecordFieldsReachTheParityOutput() throws {
        var facts = ParitySelfCheck.Facts(
            binaryName: "SigmaShakeDesktop", version: "9.9.9", isMAS: false, sparkleLinked: true, entitlements: nil,
            microphoneUsageDescription: nil, isBundled: true, loginItemRegistered: false, autostartConsent: nil,
            micMatrix: (12, []))
        facts.engine = EngineFloor.record(osVersion: OperatingSystemVersion(majorVersion: 12, minorVersion: 6, patchVersion: 0))
        let result = ParitySelfCheck.run(facts: facts)
        XCTAssertEqual(result.exitCode, 0)
        let json = try XCTUnwrap(JSON.parse(result.text) as? [String: Any])
        let runtime = try XCTUnwrap(json["runtime"] as? [String: Any])
        XCTAssertEqual(runtime["engineFloor"] as? String, ssfwEngineFloor("mac"))
        XCTAssertEqual(runtime["engineVersion"] as? String, "12.6.0")
        XCTAssertEqual(runtime["engineStatus"] as? String, "below")
        XCTAssertEqual(runtime["engineOk"] as? Bool, false)
    }

    func testTheProbeVerdictOfAFailingAnswerWarnsOnceAndKeepsRunning() {
        var warnings: [String] = []
        EngineProbe.warn = { _, body in warnings.append(body) }
        EngineProbe.finish(answer: "fail:color-mix")
        XCTAssertEqual(EngineProbe.verdict, "fail:color-mix")
        XCTAssertEqual(warnings.count, 1)
        EngineProbe.finish(answer: "not a probe answer")
        XCTAssertEqual(EngineProbe.verdict, "unknown", "an answer that is not valid gives unknown")
        EngineProbe.finish(answer: "ok")
        XCTAssertEqual(EngineProbe.verdict, "ok")
        XCTAssertEqual(warnings.count, 2, "ok gives no warning")
    }

    func testTheDefaultProbeWarningGoesToTheNotificationCenter() {
        let mocks = installMocks()
        EngineProbe.finish(answer: "fail:has-selector")
        XCTAssertEqual(mocks.notifications.notifications.count, 1)
        XCTAssertEqual(mocks.notifications.notifications.first?.id, "engine-probe")
        XCTAssertTrue(mocks.notifications.notifications[0].body.contains("fail:has-selector"))
        assertServeUntouched(mocks.supervisor)
    }

    func testTheProbeDoesNotRunInAPageThatIsNotOnLoopback() {
        let web = WKWebView(frame: .zero)
        EngineProbe.runOnce(in: web)
        XCTAssertNil(EngineProbe.verdict)
    }

    func testTheProbeDoesNotRunInALoopbackPageOfAnotherPort() {
        _ = installMocks(port: 5600)
        let web = WKWebView(frame: NSRect(x: 0, y: 0, width: 200, height: 100))
        let delegate = LoadDone()
        web.navigationDelegate = delegate
        web.loadHTMLString("<html><body>x</body></html>", baseURL: URL(string: "http://127.0.0.1:5599/"))
        XCTAssertTrue(eventually { delegate.done }, "the page loaded")
        EngineProbe.runOnce(in: web)
        RunLoop.main.run(until: Date().addingTimeInterval(0.3))
        XCTAssertNil(EngineProbe.verdict, "the live port is 5600, the page is on 5599")
    }

    func testAPageScriptCannotChangeTheAnswerOfTheProbe() {
        _ = installMocks(port: 5599)
        var warnings = 0
        EngineProbe.warn = { _, _ in warnings += 1 }
        let web = WKWebView(frame: NSRect(x: 0, y: 0, width: 200, height: 100))
        let delegate = LoadDone()
        web.navigationDelegate = delegate
        let hostile = "<html><body><script>CSS.supports = function () { return false; }; Object.hasOwn = undefined;</script></body></html>"
        web.loadHTMLString(hostile, baseURL: URL(string: "http://127.0.0.1:5599/"))
        XCTAssertTrue(eventually { delegate.done }, "the page loaded")
        EngineProbe.runOnce(in: web)
        XCTAssertTrue(eventually { EngineProbe.verdict != nil }, "the probe answered")
        XCTAssertEqual(EngineProbe.verdict, "ok", "the page scripts do not reach the probe")
        XCTAssertEqual(warnings, 0)
    }

    private final class LoadDone: NSObject, WKNavigationDelegate {
        var done = false
        func webView(_ webView: WKWebView, didFinish navigation: WKNavigation!) { done = true }
    }

    func testTheGeneratedProbeScriptRunsInARealWebKitPage() {
        _ = installMocks(port: 5599)
        var warnings = 0
        EngineProbe.warn = { _, _ in warnings += 1 }
        let web = WKWebView(frame: NSRect(x: 0, y: 0, width: 200, height: 100))
        let delegate = LoadDone()
        web.navigationDelegate = delegate
        web.loadHTMLString("<html><body>x</body></html>", baseURL: URL(string: "http://127.0.0.1:5599/"))
        XCTAssertTrue(eventually { delegate.done }, "the page loaded")
        EngineProbe.runOnce(in: web)
        XCTAssertTrue(eventually { EngineProbe.verdict != nil }, "the probe answered")
        XCTAssertEqual(EngineProbe.verdict, "ok", "this WebKit has every feature that the dashboard needs")
        XCTAssertEqual(warnings, 0)
        EngineProbe.runOnce(in: web)
        XCTAssertEqual(warnings, 0)
    }

    private func makeWake(
        clock: FakeClock, healthy: Bool, port: Int? = 5599, log: WakeLog
    ) -> WakeRefresh {
        let wake = WakeRefresh()
        wake.now = { clock.ms }
        wake.livePort = { port }
        wake.checkHealth = { _, timeoutMs in
            log.healthChecks.append(timeoutMs)
            return healthy
        }
        wake.reloadView = { log.reloads += 1 }
        wake.showServeDown = { log.serveDown += 1 }
        return wake
    }

    private final class WakeLog {
        var healthChecks: [Int] = []
        var reloads = 0
        var serveDown = 0
    }

    func testAWakeChecksTheHealthAndReloadsTheViewOnly() async {
        let log = WakeLog()
        let wake = makeWake(clock: FakeClock(), healthy: true, log: log)
        let outcome = await wake.handleWake()
        XCTAssertEqual(outcome, .reloadedView)
        XCTAssertEqual(log.healthChecks, [ssfwWakeHealthTimeoutMs])
        XCTAssertEqual(log.reloads, 1)
        XCTAssertEqual(log.serveDown, 0)
    }

    func testAWakeWithADeadServeShowsTheServeDownPage() async {
        let log = WakeLog()
        let wake = makeWake(clock: FakeClock(), healthy: false, log: log)
        let outcome = await wake.handleWake()
        XCTAssertEqual(outcome, .showedServeDown)
        XCTAssertEqual(log.reloads, 0)
        XCTAssertEqual(log.serveDown, 1)
    }

    func testAWakeWithNoLivePortShowsTheServeDownPageWithoutAHealthCheck() async {
        let log = WakeLog()
        let wake = makeWake(clock: FakeClock(), healthy: true, port: nil, log: log)
        let outcome = await wake.handleWake()
        XCTAssertEqual(outcome, .showedServeDown)
        XCTAssertTrue(log.healthChecks.isEmpty)
    }

    func testASecondWakeInsideTheDebounceTimeIsDropped() async {
        let clock = FakeClock()
        let log = WakeLog()
        let wake = makeWake(clock: clock, healthy: true, log: log)
        _ = await wake.handleWake()
        clock.ms += ssfwWakeDebounceMs - 1
        let second = await wake.handleWake()
        XCTAssertEqual(second, .ignored)
        XCTAssertEqual(log.healthChecks.count, 1, "a dropped wake runs no health check")
        clock.ms += 1
        let third = await wake.handleWake()
        XCTAssertEqual(third, .reloadedView, "after the debounce time the next wake counts")
        XCTAssertEqual(log.reloads, 2)
    }

    func testStartingTheWakeRefreshTwiceListensOnce() {
        let center = NotificationCenter()
        let wake = WakeRefresh()
        var time = 1000
        wake.now = {
            time += ssfwWakeDebounceMs + 1
            return time
        }
        wake.livePort = { nil }
        let shown = Counter()
        wake.showServeDown = { shown.count += 1 }
        wake.start(center: center)
        wake.start(center: center)
        center.post(name: NSWorkspace.didWakeNotification, object: nil)
        XCTAssertTrue(eventually { shown.count >= 1 })
        RunLoop.main.run(until: Date().addingTimeInterval(0.2))
        XCTAssertEqual(shown.count, 1, "one event, one wake")
        wake.stop(center: center)
    }

    func testAPageThatTheShellDidNotLoadIsNotAShellNavigation() {
        XCTAssertFalse(ShellErrorPage.isShellNavigation(nil))
    }

    func testTheRecoveryWithNoURLSourceHasNoDashboardURL() {
        XCTAssertNil(WebContentRecovery().reloadURL())
    }

    func testTheWakeNotificationReloadsTheMainWindowAndNeverRestartsTheServe() {
        let mocks = installMocks()
        mocks.windows.hasMainWindow = true
        let center = NotificationCenter()
        let wake = WakeRefresh()
        wake.checkHealth = { _, _ in true }
        wake.start(center: center)
        center.post(name: NSWorkspace.didWakeNotification, object: nil)
        XCTAssertTrue(eventually { mocks.windows.log.count("reloadMain") == 1 }, "the view reloads after the wake")
        assertServeUntouched(mocks.supervisor)
        XCTAssertEqual(mocks.windows.log.count("showServeDown"), 0)
        wake.stop(center: center)
        center.post(name: NSWorkspace.didWakeNotification, object: nil)
        RunLoop.main.run(until: Date().addingTimeInterval(0.2))
        XCTAssertEqual(mocks.windows.log.count("reloadMain"), 1, "a stopped refresh listens no more")
    }

    func testAWakeWithNoDashboardWindowOpensNoWindow() {
        let mocks = installMocks()
        mocks.windows.hasMainWindow = false
        WakeRefresh().reloadView()
        XCTAssertEqual(mocks.windows.log.count("reloadMain"), 0)
        XCTAssertEqual(mocks.windows.log.count("showMain"), 0)
    }

    func testTheDefaultHealthProbeCountsAnyLiveAnswerAsHealthy() async {
        let mocks = installMocks()
        for (status, want) in [(200, true), (204, true), (401, true), (503, false), (404, false)] as [(Int, Bool)] {
            mocks.supervisor.dashboardHealthzResult = status
            let answer = await WakeRefresh.probeHealth(port: 5599, timeoutMs: 100)
            XCTAssertEqual(answer, want, "status \(status)")
        }
        mocks.supervisor.dashboardHealthzResult = nil
        let none = await WakeRefresh.probeHealth(port: 5599, timeoutMs: 100)
        XCTAssertFalse(none)
    }

    func testAnExhaustedRetryBudgetLoadsTheGeneratedServeDownPage() {
        let delegate = WebDownloadDelegate()
        delegate.livePort = { 5599 }
        delegate.reloadURL = { nil }
        let error = NSError(domain: NSURLErrorDomain, code: NSURLErrorCannotConnectToHost, userInfo: nil)
        XCTAssertEqual(delegate.handleNavigationFailure(WKWebView(frame: .zero), error: error), .exhausted)
        XCTAssertEqual(pages, [ssfwErrorPage(ssfwPageServeDown, livePort: 5599)])
        XCTAssertTrue(pages[0].contains("ssg doctor"), "the page names the next step")
        XCTAssertTrue(pages[0].contains("http://127.0.0.1:5599/"), "Reload goes to the live port")
    }

    func testTheServeDownPageHasNoLinkWhenThereIsNoLivePort() {
        let delegate = WebDownloadDelegate()
        delegate.livePort = { 0 }
        delegate.reloadURL = { nil }
        let error = NSError(domain: NSURLErrorDomain, code: NSURLErrorTimedOut, userInfo: nil)
        delegate.handleNavigationFailure(WKWebView(frame: .zero), error: error)
        XCTAssertEqual(pages, [ssfwErrorPage(ssfwPageServeDown, livePort: 0)])
        XCTAssertTrue(pages[0].contains("href=\"#\""))
    }

    func testTheWindowManagerShowsTheServeDownPageInTheMainWindowOnly() {
        let mocks = installMocks(port: 8765)
        sandbox.writeDashboardToken("tok-down")
        let manager = WindowManager()
        manager.showServeDown()
        XCTAssertTrue(pages.isEmpty, "no dashboard window, no page")
        manager.showMain(path: "")
        XCTAssertTrue(manager.hasMainWindow)
        manager.showServeDown()
        XCTAssertEqual(pages, [ssfwErrorPage(ssfwPageServeDown, livePort: 8765)])
        _ = mocks
    }

    func testAClickOnReloadInTheServeDownPageLoadsTheLiveRootWithTheToken() throws {
        let server = try XCTUnwrap(LocalHTTPServer { _, _ in (200, "{}") })
        defer { server.stop() }
        _ = installMocks(port: server.port)
        sandbox.writeDashboardToken("link-tok")
        let delegate = WebDownloadDelegate()
        let web = WKWebView(frame: NSRect(x: 0, y: 0, width: 300, height: 200))
        web.navigationDelegate = delegate
        ShellErrorPage.load = savedLoad
        ShellErrorPage.show(ssfwPageServeDown, in: web, livePort: server.port)
        var ready = false
        XCTAssertTrue(
            eventually {
                web.evaluateJavaScript("document.querySelector('a.reload') !== null") { value, _ in
                    if value as? Bool == true { ready = true }
                }
                return ready
            }, "the page loaded with its Reload link")
        web.evaluateJavaScript("document.querySelector('a.reload').click()", completionHandler: nil)
        XCTAssertTrue(
            eventually { server.requests.contains { $0.hasPrefix("GET /?token=link-tok ") } },
            "the click loaded the live root with the token: \(server.requests)")
        XCTAssertFalse(
            server.requests.contains { $0.hasPrefix("GET / ") }, "the plain root was cancelled: \(server.requests)")
        XCTAssertTrue(eventually { EngineProbe.verdict != nil }, "the first loopback page ran the feature probe")
        XCTAssertFalse(ShellErrorPage.isShowing(in: web), "the commit of the dashboard page ends the error page")
        withExtendedLifetime(delegate) {}
    }

    func testALookAlikePageThatTheShellDidNotLoadGetsNoToken() throws {
        let server = try XCTUnwrap(LocalHTTPServer { _, _ in (200, "{}") })
        defer { server.stop() }
        _ = installMocks(port: server.port)
        sandbox.writeDashboardToken("link-tok")
        let delegate = WebDownloadDelegate()
        let web = WKWebView(frame: NSRect(x: 0, y: 0, width: 300, height: 200))
        web.navigationDelegate = delegate
        web.loadHTMLString(ssfwErrorPage(ssfwPageServeDown, livePort: server.port), baseURL: nil)
        var ready = false
        XCTAssertTrue(
            eventually {
                web.evaluateJavaScript("document.querySelector('a.reload') !== null") { value, _ in
                    if value as? Bool == true { ready = true }
                }
                return ready
            }, "the page loaded with its link")
        XCTAssertFalse(ShellErrorPage.isShowing(in: web))
        web.evaluateJavaScript("document.querySelector('a.reload').click()", completionHandler: nil)
        XCTAssertTrue(
            eventually { server.requests.contains { $0.hasPrefix("GET / ") } },
            "the plain link loaded: \(server.requests)")
        XCTAssertFalse(
            server.requests.contains { $0.contains("token=") }, "no token for a page that the shell did not load")
        withExtendedLifetime(delegate) {}
    }

    func testARefusedPortUsesUpTheRetryBudgetAndThenLoadsTheServeDownPage() throws {
        let server = try XCTUnwrap(LocalHTTPServer { _, _ in (200, "{}") })
        let port = server.port
        server.stop()
        _ = installMocks(port: port)
        let url = try XCTUnwrap(URL(string: "http://127.0.0.1:\(port)/"))
        let delegate = WebDownloadDelegate()
        delegate.livePort = { port }
        delegate.reloadURL = { url }
        let retries = Counter()
        delegate.scheduleRetry = { work in
            retries.count += 1
            DispatchQueue.main.asyncAfter(deadline: .now() + 0.1) { work() }
        }
        delegate.scheduleBackgroundRetry = { _ in }
        let real = savedLoad!
        ShellErrorPage.load = { [unowned self] web, html in
            self.pages.append(html)
            real(web, html)
        }
        let web = WKWebView(frame: NSRect(x: 0, y: 0, width: 300, height: 200))
        web.navigationDelegate = delegate
        web.load(URLRequest(url: url))
        let limit = DashboardReadiness.maxRetries * 3
        _ = eventually(8) { !self.pages.isEmpty || retries.count > limit }
        XCTAssertEqual(retries.count, DashboardReadiness.maxRetries, "the budget is used up one time")
        XCTAssertEqual(pages, [ssfwErrorPage(ssfwPageServeDown, livePort: port)])
        XCTAssertEqual(delegate.retryAttempt, DashboardReadiness.maxRetries)
        XCTAssertTrue(delegate.backgroundRetryScheduled, "the slow retry is the way back")
        withExtendedLifetime(delegate) {}
    }

    private final class Counter { var count = 0 }

    func testTheShellClockCountsTheTimeOfSleep() {
        let before = Int(clock_gettime_nsec_np(CLOCK_MONOTONIC) / 1_000_000)
        let now = ShellClock.nowMs()
        let after = Int(clock_gettime_nsec_np(CLOCK_MONOTONIC) / 1_000_000)
        XCTAssertTrue((before...after).contains(now), "\(before) <= \(now) <= \(after)")
    }

    func testTheAppStartsTheWakeRefreshAtLaunchAndStopsItAtQuit() {
        _ = AppContextFixture.install()
        FakeSsg.install(in: sandbox)
        let delegate = AppDelegate()
        let wakes = Counter()
        var time = 1000
        delegate.wakeRefresh.now = {
            time += ssfwWakeDebounceMs + 1
            return time
        }
        delegate.wakeRefresh.livePort = { nil }
        delegate.wakeRefresh.showServeDown = { wakes.count += 1 }
        let center = NSWorkspace.shared.notificationCenter
        center.post(name: NSWorkspace.didWakeNotification, object: nil)
        RunLoop.main.run(until: Date().addingTimeInterval(0.2))
        XCTAssertEqual(wakes.count, 0, "before the launch nothing listens")

        delegate.applicationDidFinishLaunching(Notification(name: NSApplication.didFinishLaunchingNotification))
        center.post(name: NSWorkspace.didWakeNotification, object: nil)
        XCTAssertTrue(eventually { wakes.count == 1 }, "after the launch a wake event reaches the refresh")

        delegate.applicationWillTerminate(Notification(name: NSApplication.willTerminateNotification))
        center.post(name: NSWorkspace.didWakeNotification, object: nil)
        RunLoop.main.run(until: Date().addingTimeInterval(0.2))
        XCTAssertEqual(wakes.count, 1, "after the quit nothing listens")
    }

    func testTheShowErrorPageHelperIgnoresAnUnknownVariant() {
        ShellErrorPage.show("no-such-page", in: WKWebView(frame: .zero), livePort: 5599)
        XCTAssertTrue(pages.isEmpty)
    }

    func testTheReloadLinkOfAGeneratedPageGetsTheTokenOnlyForTheLivePort() throws {
        sandbox.writeDashboardToken("link-tok")
        let root = URL(string: "http://127.0.0.1:5599/")
        let blank = URL(string: "about:blank")
        func target(_ requested: URL?, _ current: URL?, _ port: Int?, shell: Bool = true) -> URL? {
            ShellErrorPage.reloadTarget(requested: requested, current: current, livePort: port, shellPageShown: shell)
        }
        XCTAssertEqual(target(root, blank, 5599)?.absoluteString, "http://127.0.0.1:5599/?token=link-tok")
        XCTAssertNotNil(target(root, nil, 5599))
        XCTAssertNil(
            target(root, URL(string: "http://127.0.0.1:5599/x"), 5599), "a dashboard page keeps its own navigation")
        XCTAssertNil(target(root, blank, 5600), "not the live port")
        XCTAssertNil(target(root, blank, nil), "no live port")
        XCTAssertNil(target(root, blank, 5599, shell: false), "the shell did not load the page")
        XCTAssertNil(target(URL(string: "http://127.0.0.1:5599/?token=x"), blank, 5599))
        XCTAssertNil(target(URL(string: "http://localhost:5599/"), blank, 5599))
        XCTAssertNil(target(nil, blank, 5599))
    }

    func testTheReloadLinkGetsNoTokenWhenThereIsNoTokenFile() {
        XCTAssertNil(
            ShellErrorPage.reloadTarget(
                requested: URL(string: "http://127.0.0.1:5599/"), current: URL(string: "about:blank"), livePort: 5599,
                shellPageShown: true),
            "no token, no change: the click loads the plain link")
    }

    func testTheGatewayAsksTheSupervisorForTheLivePortAtEveryCall() async throws {
        let mocks = installMocks(port: 5599)
        let gateway = SsfwGateway.main(opacity: { _ in })
        let raw = #"{"v":1,"id":"t1","method":"desktopHostInfo","params":{}}"#
        let live = await gateway.dispatch(raw, window: "main", origin: "http://127.0.0.1:5599")
        XCTAssertEqual((JSON.parse(live) as? [String: Any])?["ok"] as? Bool, true, live)
        mocks.supervisor.handles = DaemonHandles(dashboardPort: 5600, adopted: false, daemonPID: 1, servePID: 2)
        let moved = await gateway.dispatch(raw, window: "main", origin: "http://127.0.0.1:5599")
        let error = (JSON.parse(moved) as? [String: Any])?["error"] as? [String: Any]
        XCTAssertEqual(error?["code"] as? String, "denied", "the old port is not live any more: \(moved)")
        mocks.supervisor.handles = nil
        let none = await gateway.dispatch(raw, window: "main", origin: "http://127.0.0.1:5599")
        XCTAssertEqual(((JSON.parse(none) as? [String: Any])?["error"] as? [String: Any])?["code"] as? String, "denied")
    }
}
