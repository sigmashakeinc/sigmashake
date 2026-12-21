import AppKit
import Foundation
import XCTest

@testable import SigmaShakeDesktop

@MainActor
final class DockBadgeControllerTests: SSDTestCase {

    private func wireSupervisor(port: Int) {
        let sup = MockSupervisor()
        sup.handles = DaemonHandles(
            dashboardPort: port, adopted: true, daemonPID: nil, servePID: nil)
        AppContext.shared.supervisor = sup
    }

    @discardableResult
    private func pump(until predicate: () -> Bool, timeout: TimeInterval) -> Bool {
        let deadline = Date().addingTimeInterval(timeout)
        while Date() < deadline {
            if predicate() { return true }
            RunLoop.main.run(until: Date().addingTimeInterval(0.02))
        }
        return predicate()
    }

    func testStartWithNoSupervisorDoesNotCrashOrBadge() {
        XCTAssertNil(AppContext.shared.dashboardPort)
        let c = DockBadgeController()
        c.start()
        XCTAssertNil(lastBadge)
        pump(until: { false }, timeout: 0.15)
        XCTAssertNil(lastBadge)
        c.stop()
    }

    func testStopWithoutStartClearsBadgeAndIsSafe() {
        lastBadge = "stale"
        let c = DockBadgeController()
        c.stop()
        XCTAssertNil(lastBadge, "stop() routes setDockBadge(nil) through the seam")
    }

    func testStopClearsAPreviouslySetBadge() {
        lastBadge = "7"
        let c = DockBadgeController()
        c.start()
        XCTAssertEqual(lastBadge, "7")
        c.stop()
        XCTAssertNil(lastBadge)
    }

    func testSecondStartIsIdempotent() {
        let c = DockBadgeController()
        c.start()
        c.start()
        c.start()
        c.stop()
        XCTAssertNil(lastBadge)
    }

    func testStartStopStartCycle() {
        let c = DockBadgeController()
        c.start()
        c.stop()
        c.start()
        c.stop()
        XCTAssertNil(lastBadge)
    }

    func testStartSetsBadgeToRowCount() throws {
        var hitPath: String?
        let server = try XCTUnwrap(
            LocalHTTPServer(port: 0) { _, path in
                hitPath = path
                return (200, "[{},{},{}]")
            },
            "could not bind local HTTP server")
        defer { server.stop() }

        wireSupervisor(port: server.port)
        sandbox.writeDashboardToken("tok-123")
        XCTAssertEqual(AppContext.shared.dashboardPort, server.port)

        let c = DockBadgeController()
        c.start()

        XCTAssertTrue(
            pump(until: { self.lastBadge == "3" }, timeout: 3.0),
            "badge should reflect the 3-row pending array; got \(String(describing: lastBadge))")
        XCTAssertEqual(lastBadge, "3")
        XCTAssertEqual(hitPath?.hasPrefix("/api/json/pending"), true)

        c.stop()
        XCTAssertNil(lastBadge, "stop() clears the badge")
    }

    func testStartWithEmptyArraySetsNilBadge() throws {
        let server = try XCTUnwrap(
            LocalHTTPServer(port: 0) { _, _ in (200, "[]") })
        defer { server.stop() }

        wireSupervisor(port: server.port)
        lastBadge = "9"

        let c = DockBadgeController()
        c.start()

        XCTAssertTrue(
            pump(until: { self.lastBadge == nil }, timeout: 3.0),
            "empty pending array should clear the badge to nil")
        XCTAssertNil(lastBadge)
        c.stop()
    }

    func testStartWithSingleRowSetsBadgeOne() throws {
        let server = try XCTUnwrap(
            LocalHTTPServer(port: 0) { _, _ in (200, "[{\"id\":1}]") })
        defer { server.stop() }

        wireSupervisor(port: server.port)
        let c = DockBadgeController()
        c.start()

        XCTAssertTrue(pump(until: { self.lastBadge == "1" }, timeout: 3.0))
        XCTAssertEqual(lastBadge, "1")
        c.stop()
    }

    func testNon200ResponseLeavesBadgeUnchanged() throws {
        let server = try XCTUnwrap(
            LocalHTTPServer(port: 0) { _, _ in (401, "unauthorized") })
        defer { server.stop() }

        wireSupervisor(port: server.port)
        lastBadge = "5"

        let c = DockBadgeController()
        c.start()

        pump(until: { false }, timeout: 0.6)
        XCTAssertEqual(lastBadge, "5", "a non-200 must not clobber a real count")
        c.stop()
        XCTAssertNil(lastBadge)
    }

    func testNonArrayJSONBodyLeavesBadgeUnchanged() throws {
        let server = try XCTUnwrap(
            LocalHTTPServer(port: 0) { _, _ in (200, "{\"pending\":0}") })
        defer { server.stop() }

        wireSupervisor(port: server.port)
        lastBadge = "4"

        let c = DockBadgeController()
        c.start()

        pump(until: { false }, timeout: 0.6)
        XCTAssertEqual(lastBadge, "4", "non-array JSON must not change the badge")
        c.stop()
    }

    func testNonJSONBodyLeavesBadgeUnchanged() throws {
        let server = try XCTUnwrap(
            LocalHTTPServer(port: 0) { _, _ in (200, "not json at all") })
        defer { server.stop() }

        wireSupervisor(port: server.port)
        lastBadge = "6"

        let c = DockBadgeController()
        c.start()

        pump(until: { false }, timeout: 0.6)
        XCTAssertEqual(lastBadge, "6")
        c.stop()
    }

    func testSuccessPathWithoutTokenStillBadges() throws {
        let server = try XCTUnwrap(
            LocalHTTPServer(port: 0) { _, _ in (200, "[{},{}]") })
        defer { server.stop() }

        wireSupervisor(port: server.port)
        XCTAssertEqual(DashboardToken.read(), "", "no token file in this sandbox")

        let c = DockBadgeController()
        c.start()

        XCTAssertTrue(pump(until: { self.lastBadge == "2" }, timeout: 3.0))
        XCTAssertEqual(lastBadge, "2")
        c.stop()
    }
}
