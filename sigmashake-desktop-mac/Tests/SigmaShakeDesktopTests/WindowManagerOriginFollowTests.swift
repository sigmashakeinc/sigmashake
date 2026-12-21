import AppKit
import Foundation
import WebKit
import XCTest

@testable import SigmaShakeDesktop

@MainActor
final class WindowManagerOriginFollowTests: SSDTestCase {
    private func spin(_ seconds: TimeInterval = 8, until condition: () -> Bool) -> Bool {
        let end = Date().addingTimeInterval(seconds)
        while Date() < end {
            if condition() { return true }
            RunLoop.current.run(mode: .default, before: Date().addingTimeInterval(0.02))
        }
        return condition()
    }

    private func title(of web: WKWebView) -> String {
        var answer = ""
        var done = false
        web.evaluateJavaScript("document.title") { value, _ in
            answer = value as? String ?? ""
            done = true
        }
        _ = spin(3) { done }
        return answer
    }

    func testWithNoDashboardWindowTheOriginCallsOpenNothing() {
        let manager = WindowManager()
        manager.showReconnecting()
        manager.syncMainOrigin()
        XCTAssertFalse(manager.hasMainWindow, "the origin calls never open a window")
        XCTAssertNil(manager.mainWebView)
    }

    func testTheWindowLeavesARevokedPortAndFollowsTheNextLivePort() throws {
        let first = try XCTUnwrap(LocalHTTPServer { _, _ in (200, "{}") })
        let second = try XCTUnwrap(LocalHTTPServer { _, _ in (200, "{}") })
        defer {
            first.stop()
            second.stop()
        }
        let mocks = AppContextFixture.install()
        mocks.supervisor.handles = DaemonHandles(dashboardPort: first.port, adopted: false, daemonPID: 1, servePID: 2)
        sandbox.writeDashboardToken("follow-tok")
        let manager = WindowManager()
        manager.showMain(path: "")
        XCTAssertTrue(spin { first.requests.contains { $0.hasPrefix("GET /?token=follow-tok ") } }, "the first load")
        let web = try XCTUnwrap(manager.mainWebView)
        XCTAssertTrue(spin { web.url?.port == first.port && !web.isLoading })

        let before = first.requests.count
        manager.syncMainOrigin()
        RunLoop.main.run(until: Date().addingTimeInterval(0.3))
        XCTAssertEqual(first.requests.count, before, "the live port is the page port: no new load")

        mocks.supervisor.handles = nil
        manager.syncMainOrigin()
        XCTAssertTrue(
            spin { self.title(of: web) == "Reconnecting to ssg…" }, "a revoked port shows the reconnecting page")
        XCTAssertTrue(second.requests.isEmpty)

        mocks.supervisor.handles = DaemonHandles(dashboardPort: second.port, adopted: false, daemonPID: 1, servePID: 2)
        manager.syncMainOrigin()
        XCTAssertTrue(
            spin { second.requests.contains { $0.hasPrefix("GET /?token=follow-tok ") } },
            "the dashboard loads on the new live port: \(second.requests)")
        XCTAssertEqual(first.requests.count, before, "the old port gets no more request")
        withExtendedLifetime(manager) {}
    }

    func testAPortThatMovesWhileTheWindowShowsTheOldPortLoadsTheNewPort() throws {
        let first = try XCTUnwrap(LocalHTTPServer { _, _ in (200, "{}") })
        let second = try XCTUnwrap(LocalHTTPServer { _, _ in (200, "{}") })
        defer {
            first.stop()
            second.stop()
        }
        let mocks = AppContextFixture.install()
        mocks.supervisor.handles = DaemonHandles(dashboardPort: first.port, adopted: false, daemonPID: 1, servePID: 2)
        sandbox.writeDashboardToken("move-tok")
        let manager = WindowManager()
        manager.showMain(path: "")
        XCTAssertTrue(spin { first.requests.contains { $0.hasPrefix("GET /?token=move-tok ") } })
        mocks.supervisor.handles = DaemonHandles(dashboardPort: second.port, adopted: false, daemonPID: 1, servePID: 2)
        manager.syncMainOrigin()
        XCTAssertTrue(
            spin { second.requests.contains { $0.hasPrefix("GET /?token=move-tok ") } },
            "the window moves to the new live port")
        withExtendedLifetime(manager) {}
    }
}
