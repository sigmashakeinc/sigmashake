import Darwin
import Foundation
import XCTest

@testable import SigmaShakeDesktop

@MainActor
final class DaemonChaosTests: SSDTestCase {
    private var supervisors: [DaemonSupervisor] = []

    override func tearDown() {
        for sup in supervisors { sup.stop() }
        supervisors.removeAll()
        usleep(400_000)
        super.tearDown()
    }

    private func track(_ sup: DaemonSupervisor) -> DaemonSupervisor {
        supervisors.append(sup)
        return sup
    }

    private func freeHighPort(preferred: Int) -> Int { kernelAssignedPort() }

    private func waitUntil(_ timeout: TimeInterval = 6, _ cond: @MainActor () -> Bool) async -> Bool {
        let deadline = Date().addingTimeInterval(timeout)
        while Date() < deadline {
            if cond() { return true }
            try? await Task.sleep(nanoseconds: 50_000_000)
        }
        return cond()
    }

    func testStopBeforeStartIsHarmlessNoOp() {
        let sup = track(DaemonSupervisor(ports: [freeHighPort(preferred: 52110)]))
        XCTAssertNil(sup.handles)
        sup.stop()
        sup.stop()
        XCTAssertNil(sup.handles, "stop() on a never-started supervisor must leave handles nil")
    }

    func testRepeatedSpawnStopCyclesNeverLeakThePort() async throws {
        FakeSsg.install(in: sandbox, version: "4.2.0")
        let port = freeHighPort(preferred: 52210)

        for cycle in 1...3 {
            let free = await waitUntil(4) { DaemonSupervisor.isPortBindable(port) }
            XCTAssertTrue(free, "cycle \(cycle): port \(port) must be free before spawn")

            let sup = track(DaemonSupervisor(ports: [port]))
            let h = try sup.start()
            XCTAssertFalse(h.adopted, "cycle \(cycle): nothing is up → must spawn fresh, not adopt")
            XCTAssertEqual(h.dashboardPort, port, "cycle \(cycle): fresh serve must bind \(port)")
            XCTAssertNotNil(h.servePID, "cycle \(cycle): a spawned cohort must have a serve PID")

            XCTAssertFalse(
                DaemonSupervisor.isPortBindable(port),
                "cycle \(cycle): a live spawned serve must hold the port")

            sup.stop()
            XCTAssertNil(sup.handles, "cycle \(cycle): stop() must clear handles")
            let released = await waitUntil(5) { DaemonSupervisor.isPortBindable(port) }
            XCTAssertTrue(released, "cycle \(cycle): stop() must release the port (no leak)")
        }
    }

    func testReSpawnAfterStopRecoversCleanly() async throws {
        FakeSsg.install(in: sandbox, version: "4.2.0")
        let port = freeHighPort(preferred: 52310)

        let sup = track(DaemonSupervisor(ports: [port]))
        let first = try sup.start()
        XCTAssertNotNil(first.servePID)
        sup.stop()
        _ = await waitUntil(5) { DaemonSupervisor.isPortBindable(port) }

        let second = try sup.start()
        XCTAssertEqual(second.dashboardPort, port, "re-start must rebind the now-free port")
        XCTAssertNotNil(second.servePID, "re-start must spawn a fresh serve PID")
        XCTAssertFalse(second.adopted, "nothing else is up → re-start spawns, not adopts")
        sup.stop()
        _ = await waitUntil(5) { DaemonSupervisor.isPortBindable(port) }
    }
}
