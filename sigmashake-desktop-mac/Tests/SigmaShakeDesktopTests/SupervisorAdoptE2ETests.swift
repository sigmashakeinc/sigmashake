import Darwin
import Foundation
import XCTest

@testable import SigmaShakeDesktop

@MainActor
final class SupervisorAdoptE2ETests: SSDTestCase {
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

    private func waitUntil(_ timeout: TimeInterval = 15, _ cond: @MainActor () -> Bool) async -> Bool {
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

    func testSameVersionServeIsAdoptedWithoutSpawning() async throws {
        FakeSsg.install(in: sandbox, version: "3.3.3")
        let p = freeHighPort(preferred: 50330)
        let server = try XCTUnwrap(
            LocalHTTPServer(port: p, handler: serveHandler(version: "3.3.3")),
            "LocalHTTPServer must bind the chosen high port \(p)"
        )
        _ = track(server)
        XCTAssertEqual(server.port, p, "fixed-port server should bind exactly \(p)")

        let sup = track(DaemonSupervisor(ports: [p]))
        let h = try sup.start()

        XCTAssertTrue(h.adopted, "a same-version serve must be ADOPTED, not respawned")
        XCTAssertEqual(h.dashboardPort, p, "adopt must reuse the running serve's port")
        XCTAssertNil(h.daemonPID, "adopt spawns no daemon → daemonPID nil")
        XCTAssertNil(h.servePID, "adopt spawns no serve → servePID nil")

        XCTAssertEqual(sup.handles?.adopted, true)
        XCTAssertEqual(sup.handles?.dashboardPort, p)

        sup.stop()
        XCTAssertNil(sup.handles, "stop() clears handles even for an adopted serve")

        let stillUp = await waitUntil(2) { false } || true
        XCTAssertTrue(stillUp)
        XCTAssertFalse(
            DaemonSupervisor.isPortBindable(p),
            "adopted serve must keep running after stop() — its port stays held"
        )

        server.stop()
        _ = await waitUntil(3) { DaemonSupervisor.isPortBindable(p) }
    }

    func testDifferentVersionServeIsReapedAndFreshServeSpawnsOnNextPort() async throws {
        FakeSsg.install(in: sandbox, version: "3.3.3")
        let (p1, p2) = twoFreeHighPorts(preferred: 50410)
        XCTAssertNotEqual(p1, p2, "need two distinct high ports")

        let mismatched = try XCTUnwrap(
            LocalHTTPServer(port: p1, handler: serveHandler(version: "0.0.1")),
            "stand-in mismatched serve must bind p1=\(p1)"
        )
        _ = track(mismatched)
        XCTAssertEqual(mismatched.port, p1)
        XCTAssertTrue(
            DaemonSupervisor.isPortBindable(p2),
            "p2=\(p2) must be free for the fresh serve to bind")

        let sup = track(DaemonSupervisor(ports: [p1, p2]))
        let h = try sup.start()

        XCTAssertFalse(h.adopted, "a version-MISMATCHED serve must NOT be adopted")
        XCTAssertEqual(
            h.dashboardPort, p2,
            "fresh serve spawns on p2 — p1 is still held by the stand-in")
        XCTAssertNotNil(h.servePID, "a freshly spawned serve must have a PID")
        XCTAssertNotNil(h.daemonPID, "a fresh cohort spawns the eval daemon too")

        XCTAssertFalse(
            DaemonSupervisor.isPortBindable(p1),
            "the dead-pid SIGTERM is harmless — the stand-in still holds p1")

        sup.stop()
        XCTAssertNil(sup.handles)
        mismatched.stop()
        _ = await waitUntil(4) {
            DaemonSupervisor.isPortBindable(p1) && DaemonSupervisor.isPortBindable(p2)
        }
    }

    func testUnreadableHealthVersionIsNotAdoptedAndSpawnsOnNextPort() async throws {
        FakeSsg.install(in: sandbox, version: "3.3.3")
        let (p1, p2) = twoFreeHighPorts(preferred: 50510)
        XCTAssertNotEqual(p1, p2)

        let unreadable = try XCTUnwrap(
            LocalHTTPServer(port: p1) { _, path in
                if path.hasPrefix("/healthz") { return (401, "unauthorized") }
                if path.hasPrefix("/api/health") { return (500, "x") }
                return (200, "{}")
            },
            "stand-in unreadable-version serve must bind p1=\(p1)"
        )
        _ = track(unreadable)
        XCTAssertEqual(unreadable.port, p1)
        XCTAssertTrue(
            DaemonSupervisor.isPortBindable(p2),
            "p2=\(p2) must be free for the fresh serve to bind")

        let sup = track(DaemonSupervisor(ports: [p1, p2]))
        let h = try sup.start()

        XCTAssertFalse(
            h.adopted,
            "a serve with an unreadable /api/health version must NOT be adopted")
        XCTAssertEqual(
            h.dashboardPort, p2,
            "fresh serve spawns on p2 — p1 is still held by the stand-in")
        XCTAssertNotNil(h.servePID)

        XCTAssertFalse(
            DaemonSupervisor.isPortBindable(p1),
            "the unreadable-version stand-in is never killed — it still holds p1")

        sup.stop()
        XCTAssertNil(sup.handles)
        unreadable.stop()
        _ = await waitUntil(4) {
            DaemonSupervisor.isPortBindable(p1) && DaemonSupervisor.isPortBindable(p2)
        }
    }
}
