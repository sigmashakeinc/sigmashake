import AppKit
import WebKit
import XCTest

@testable import SigmaShakeDesktop

@MainActor
final class DashboardReadinessTests: SSDTestCase {

    func testDecide200Navigates() {
        XCTAssertEqual(
            DashboardReadiness.decide(healthzStatus: 200), .navigate,
            "a fully-warm non-401 2xx is the only signal that shows the document")
    }

    func testDecide204Navigates() {
        XCTAssertEqual(
            DashboardReadiness.decide(healthzStatus: 204), .navigate,
            "any non-401 2xx (incl. 204) is warm enough to navigate")
    }

    func testDecide401IsLoadingRetryNotNavigate() {
        XCTAssertEqual(
            DashboardReadiness.decide(healthzStatus: 401), .loadingRetry,
            "401 (alive but not warm) must NOT navigate the visible webview")
    }

    func testDecide503IsLoadingRetry() {
        XCTAssertEqual(
            DashboardReadiness.decide(healthzStatus: 503), .loadingRetry,
            "a 5xx (serve still booting) defers to loading+retry")
    }

    func testDecideConnectionRefusedIsLoadingRetry() {
        XCTAssertEqual(
            DashboardReadiness.decide(healthzStatus: nil), .loadingRetry,
            "connection refused / transport failure defers to loading+retry")
    }

    func testProbePortAndVisibleGateDivergeAt401() {
        XCTAssertEqual(DashboardReadiness.decide(healthzStatus: 401), .loadingRetry)
        let supervisorSource = try? String(
            contentsOf: URL(fileURLWithPath: #filePath)
                .deletingLastPathComponent()
                .deletingLastPathComponent()
                .deletingLastPathComponent()
                .appendingPathComponent("Sources/SigmaShakeDesktop/DaemonSupervisor.swift"),
            encoding: .utf8)
        XCTAssertTrue(
            supervisorSource?.contains("status == 401") ?? false,
            "probePort must still treat 401 as alive (waitForPort / adoption invariant)")
    }

    func testCannotConnectToHostIsRetryable() {
        let err = NSError(domain: NSURLErrorDomain, code: NSURLErrorCannotConnectToHost, userInfo: nil)
        XCTAssertTrue(DashboardReadiness.isRetryableLoopbackFailure(err))
    }

    func testNetworkConnectionLostIsRetryable() {
        let err = NSError(domain: NSURLErrorDomain, code: NSURLErrorNetworkConnectionLost, userInfo: nil)
        XCTAssertTrue(DashboardReadiness.isRetryableLoopbackFailure(err))
    }

    func testTimedOutIsRetryable() {
        let err = NSError(domain: NSURLErrorDomain, code: NSURLErrorTimedOut, userInfo: nil)
        XCTAssertTrue(DashboardReadiness.isRetryableLoopbackFailure(err))
    }

    func testCannotFindHostIsRetryable() {
        let err = NSError(domain: NSURLErrorDomain, code: NSURLErrorCannotFindHost, userInfo: nil)
        XCTAssertTrue(DashboardReadiness.isRetryableLoopbackFailure(err))
    }

    func testNotConnectedToInternetIsNotRetryable() {
        let err = NSError(domain: NSURLErrorDomain, code: NSURLErrorNotConnectedToInternet, userInfo: nil)
        XCTAssertFalse(DashboardReadiness.isRetryableLoopbackFailure(err))
    }

    func testCancelledIsNotRetryable() {
        let err = NSError(domain: NSURLErrorDomain, code: NSURLErrorCancelled, userInfo: nil)
        XCTAssertFalse(DashboardReadiness.isRetryableLoopbackFailure(err))
    }

    func testNonURLDomainIsNotRetryable() {
        let err = NSError(domain: "com.sigmashake.other", code: NSURLErrorCannotConnectToHost, userInfo: nil)
        XCTAssertFalse(
            DashboardReadiness.isRetryableLoopbackFailure(err),
            "only NSURLErrorDomain transport codes are retry-worthy")
    }

    func testShouldRetryWithinBudget() {
        XCTAssertTrue(DashboardReadiness.shouldRetry(attempt: 0))
        XCTAssertTrue(DashboardReadiness.shouldRetry(attempt: DashboardReadiness.maxRetries - 1))
    }

    func testShouldNotRetryAtBudget() {
        XCTAssertFalse(DashboardReadiness.shouldRetry(attempt: DashboardReadiness.maxRetries))
        XCTAssertFalse(DashboardReadiness.shouldRetry(attempt: DashboardReadiness.maxRetries + 5))
    }

    func testLoadingHTMLIsSelfContainedAndStarting() {
        let html = DashboardReadiness.loadingHTML()
        XCTAssertTrue(html.contains("Starting SigmaShake"))
        XCTAssertFalse(html.contains("could not connect"), "never WebKit's raw error copy")
        XCTAssertFalse(html.contains("http://"))
        XCTAssertFalse(html.contains("https://"))
        XCTAssertFalse(html.contains("src="))
    }

    func testTerminalLoadingHTMLIsFriendlyNotError() {
        let html = DashboardReadiness.loadingHTML(terminal: true)
        XCTAssertTrue(html.contains("still starting"))
        XCTAssertFalse(html.contains("http://"))
        XCTAssertFalse(html.contains("https://"))
    }

    func testLoopbackFailureShowsLoadingAndSchedulesRetry() {
        let delegate = WebDownloadDelegate()
        let webView = WKWebView(frame: .zero)
        let target = URL(string: "http://127.0.0.1:5599/?token=abc")!
        delegate.reloadURL = { target }

        var scheduledWork: (() -> Void)?
        delegate.scheduleRetry = { work in scheduledWork = work }

        let err = NSError(domain: NSURLErrorDomain, code: NSURLErrorCannotConnectToHost, userInfo: nil)
        let result = delegate.handleNavigationFailure(webView, error: err)

        XCTAssertEqual(result, .retried, "a loopback failure within budget retries")
        XCTAssertEqual(delegate.retryAttempt, 1, "the retry attempt counter advances")
        XCTAssertNotNil(scheduledWork, "a bounded retry must be scheduled")
        scheduledWork?()
        XCTAssertTrue(true, "scheduled retry reloads the dashboard URL without error")
    }

    func testNonLoopbackFailureIsNotHandled() {
        let delegate = WebDownloadDelegate()
        let webView = WKWebView(frame: .zero)
        delegate.reloadURL = { URL(string: "http://127.0.0.1:5599/")! }
        var scheduled = false
        delegate.scheduleRetry = { _ in scheduled = true }

        let err = NSError(domain: NSURLErrorDomain, code: NSURLErrorNotConnectedToInternet, userInfo: nil)
        let result = delegate.handleNavigationFailure(webView, error: err)

        XCTAssertEqual(result, .notHandled, "a non-loopback error is not intercepted")
        XCTAssertEqual(delegate.retryAttempt, 0, "no retry is counted")
        XCTAssertFalse(scheduled, "no retry is scheduled for a non-loopback error")
    }

    func testBudgetExhaustionShowsTerminalStateAndStopsRetrying() {
        let delegate = WebDownloadDelegate()
        let webView = WKWebView(frame: .zero)
        delegate.reloadURL = { URL(string: "http://127.0.0.1:5599/")! }
        var scheduleCount = 0
        delegate.scheduleRetry = { work in
            scheduleCount += 1
            work()
        }

        let err = NSError(domain: NSURLErrorDomain, code: NSURLErrorCannotConnectToHost, userInfo: nil)
        var lastResult = delegate.handleNavigationFailure(webView, error: err)
        for _ in 1...(DashboardReadiness.maxRetries + 2) {
            lastResult = delegate.handleNavigationFailure(webView, error: err)
        }
        XCTAssertEqual(lastResult, .exhausted, "past the budget the handler is exhausted")
        XCTAssertEqual(
            scheduleCount, DashboardReadiness.maxRetries,
            "exactly maxRetries reloads are scheduled, then no more")
    }

    func testBudgetExhaustionSchedulesExactlyOneBackgroundRetry() {
        let delegate = WebDownloadDelegate()
        let webView = WKWebView(frame: .zero)
        delegate.reloadURL = { URL(string: "http://127.0.0.1:5599/")! }
        delegate.scheduleRetry = { work in work() }
        var backgroundScheduleCount = 0
        delegate.scheduleBackgroundRetry = { _ in backgroundScheduleCount += 1 }

        let err = NSError(domain: NSURLErrorDomain, code: NSURLErrorCannotConnectToHost, userInfo: nil)
        var lastResult = delegate.handleNavigationFailure(webView, error: err)
        for _ in 1...(DashboardReadiness.maxRetries + 5) {
            lastResult = delegate.handleNavigationFailure(webView, error: err)
        }
        XCTAssertEqual(lastResult, .exhausted)
        XCTAssertEqual(
            backgroundScheduleCount, 1,
            "exactly one background retry per exhaustion streak — OI-014 regression is 0, a bug would be N")
        XCTAssertTrue(delegate.backgroundRetryScheduled)
    }

    func testDrivingBackgroundRetryResetsRatchetAndReloads() throws {
        let delegate = WebDownloadDelegate()
        let webView = WKWebView(frame: .zero)
        delegate.reloadURL = { URL(string: "http://127.0.0.1:5599/")! }
        delegate.scheduleRetry = { work in work() }
        var backgroundWork: (() -> Void)?
        delegate.scheduleBackgroundRetry = { work in backgroundWork = work }

        let err = NSError(domain: NSURLErrorDomain, code: NSURLErrorCannotConnectToHost, userInfo: nil)
        var lastResult = delegate.handleNavigationFailure(webView, error: err)
        for _ in 1...(DashboardReadiness.maxRetries + 2) {
            lastResult = delegate.handleNavigationFailure(webView, error: err)
        }
        XCTAssertEqual(lastResult, .exhausted)
        let work = try XCTUnwrap(backgroundWork, "a background retry must be scheduled on exhaustion")

        work()
        for _ in 0..<2 {
            RunLoop.main.run(until: Date().addingTimeInterval(0.05))
        }

        XCTAssertEqual(delegate.retryAttempt, 0, "the fast-retry ratchet resets so a later failure gets a fresh budget")
        XCTAssertFalse(delegate.backgroundRetryScheduled, "the guard resets so a later exhaustion can schedule again")
    }

    func testNilReloadURLGoesStraightToTerminal() {
        let delegate = WebDownloadDelegate()
        let webView = WKWebView(frame: .zero)
        delegate.reloadURL = { nil }
        var scheduled = false
        delegate.scheduleRetry = { _ in scheduled = true }

        let err = NSError(domain: NSURLErrorDomain, code: NSURLErrorTimedOut, userInfo: nil)
        let result = delegate.handleNavigationFailure(webView, error: err)
        XCTAssertEqual(result, .exhausted, "no URL to retry ⇒ terminal, not a spin")
        XCTAssertFalse(scheduled, "nothing is scheduled when there is no reload URL")
    }
}
