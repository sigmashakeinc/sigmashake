import Darwin
import Foundation
import XCTest

@testable import SigmaShakeDesktop

@MainActor
final class DaemonFailoverTests: SSDTestCase {
    private var supervisors: [DaemonSupervisor] = []
    private var servers: [LocalHTTPServer] = []

    override func tearDown() {
        for sup in supervisors { sup.stop() }
        for srv in servers { srv.stop() }
        supervisors.removeAll()
        servers.removeAll()
        usleep(300_000)
        super.tearDown()
    }

    private func track(_ sup: DaemonSupervisor) -> DaemonSupervisor {
        supervisors.append(sup)
        return sup
    }
    private func track(_ srv: LocalHTTPServer) -> LocalHTTPServer {
        servers.append(srv)
        return srv
    }

    private func freeHighPort(preferred: Int) -> Int { kernelAssignedPort() }

    private func twoFreeHighPorts(preferred: Int) -> (p1: Int, p2: Int) {
        let p1 = freeHighPort(preferred: preferred)
        let p2 = freeHighPort(preferred: p1 + 1)
        return (p1, p2)
    }

    private func waitUntil(_ timeout: TimeInterval = 6, _ cond: @MainActor () -> Bool) async -> Bool {
        let deadline = Date().addingTimeInterval(timeout)
        while Date() < deadline {
            if cond() { return true }
            try? await Task.sleep(nanoseconds: 50_000_000)
        }
        return cond()
    }

    private func serveHandler(version: String)
        -> (_ method: String, _ path: String) -> (status: Int, body: String)
    {
        { _, path in
            if path.hasPrefix("/healthz") { return (401, "unauthorized") }
            if path.hasPrefix("/api/health") {
                return (200, "{\"version\":\"\(version)\",\"pid\":999000}")
            }
            return (200, "{}")
        }
    }

    func testFailoverAdoptsHealthySameVersionServe() async throws {
        FakeSsg.install(in: sandbox, version: "7.7.7")
        let p = freeHighPort(preferred: 51270)
        let server = try XCTUnwrap(
            LocalHTTPServer(port: p, handler: serveHandler(version: "7.7.7")),
            "stand-in same-version serve must bind \(p)"
        )
        _ = track(server)

        let sup = track(DaemonSupervisor(ports: [p]))
        let h = try sup.start()

        XCTAssertTrue(h.adopted, "a healthy same-version serve must be adopted, not respawned")
        XCTAssertEqual(h.dashboardPort, p, "adopt must reuse the live serve's port")
        XCTAssertNil(h.servePID, "adopt spawns nothing → no servePID")

        sup.stop()
        XCTAssertFalse(
            DaemonSupervisor.isPortBindable(p),
            "stop() must NOT kill an adopted (foreign) serve — its port stays held")
        server.stop()
        _ = await waitUntil { DaemonSupervisor.isPortBindable(p) }
    }

    func testFailoverToFreshCohortWhenRunningServeIsWrongVersion() async throws {
        FakeSsg.install(in: sandbox, version: "7.7.7")
        let (p1, p2) = twoFreeHighPorts(preferred: 51350)
        XCTAssertNotEqual(p1, p2)

        let stale = try XCTUnwrap(
            LocalHTTPServer(port: p1, handler: serveHandler(version: "0.0.9")),
            "stale mismatched serve must bind p1=\(p1)"
        )
        _ = track(stale)
        XCTAssertTrue(DaemonSupervisor.isPortBindable(p2), "p2 must be free for the fresh serve")

        let sup = track(DaemonSupervisor(ports: [p1, p2]))
        let h = try sup.start()

        XCTAssertFalse(h.adopted, "a version-mismatched serve must NOT be adopted")
        XCTAssertEqual(h.dashboardPort, p2, "failover must spawn fresh on p2 (p1 still held by the stale serve)")
        XCTAssertNotNil(h.servePID, "a failover spawn must have a serve PID")
        XCTAssertNotNil(h.daemonPID, "a fresh cohort spawns the eval daemon too")
        XCTAssertFalse(
            DaemonSupervisor.isPortBindable(p1),
            "the dead-pid SIGTERM is harmless — the stale serve still holds p1")

        sup.stop()
        stale.stop()
        _ = await waitUntil { DaemonSupervisor.isPortBindable(p1) && DaemonSupervisor.isPortBindable(p2) }
    }
}
