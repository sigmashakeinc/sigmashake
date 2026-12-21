import Darwin
import Foundation
import XCTest

@testable import SigmaShakeDesktop

@MainActor
final class ServeLifecyclePolicyTests: SSDTestCase {
    typealias I = AppContext.ShutdownInitiator

    func testEveryPlainQuitInitiatorTerminatesByDefault() {
        let all: [I?] = [
            .menuQuit, .terminate, .sigterm, .sigint, .sparkleRelaunch, .rollback, .wizard, .unknown, nil,
        ]
        for initiator in all {
            XCTAssertEqual(
                ServeLifecyclePolicy.shutdownDisposition(initiator: initiator, isMAS: false, keepSessions: false),
                .terminate, "\(String(describing: initiator)) must end ssg serve by default")
        }
    }

    func testEveryPlainQuitInitiatorDetachesWhenTheUserKeepsSessions() {
        let all: [I?] = [
            .menuQuit, .terminate, .sigterm, .sigint, .sparkleRelaunch, .rollback, .wizard, .unknown, nil,
        ]
        for initiator in all {
            XCTAssertEqual(
                ServeLifecyclePolicy.shutdownDisposition(initiator: initiator, isMAS: false, keepSessions: true),
                .detach, "\(String(describing: initiator)) must leave ssg serve running with the setting on")
        }
    }

    func testQuitAndStopTerminatesOffMasWhateverTheSetting() {
        for keep in [false, true] {
            XCTAssertEqual(
                ServeLifecyclePolicy.shutdownDisposition(initiator: .quitAndStop, isMAS: false, keepSessions: keep),
                .terminate)
        }
    }

    func testMasAlwaysTerminatesForEveryInitiator() {
        let all: [I?] = [
            .menuQuit, .terminate, .sigterm, .sigint, .sparkleRelaunch, .rollback, .wizard, .unknown,
            .quitAndStop, nil,
        ]
        for initiator in all {
            for keep in [false, true] {
                XCTAssertEqual(
                    ServeLifecyclePolicy.shutdownDisposition(initiator: initiator, isMAS: true, keepSessions: keep),
                    .terminate, "MAS must never leave a helper running (App Review 2.4.5(iii))")
            }
        }
    }

    func testBindsChildrenUnlessTheDeveloperIdUserKeepsSessions() {
        XCTAssertTrue(ServeLifecyclePolicy.bindsChildren(isMAS: false, keepSessions: false))
        XCTAssertFalse(ServeLifecyclePolicy.bindsChildren(isMAS: false, keepSessions: true))
        XCTAssertTrue(ServeLifecyclePolicy.bindsChildren(isMAS: true, keepSessions: false))
        XCTAssertTrue(ServeLifecyclePolicy.bindsChildren(isMAS: true, keepSessions: true))
    }

    func testQuitAndStopActionAndInitiatorRawValues() {
        XCTAssertEqual(AppAction(rawValue: "quit-and-stop"), .quitAndStop)
        XCTAssertEqual(I.quitAndStop.rawValue, "quit-and-stop")
    }

    func testShutdownCleanupQuitAndStopTerminatesSupervisor() {
        let m = AppContextFixture.install()
        AppContext.shared.shutdownCleanup(.quitAndStop)
        XCTAssertTrue(m.supervisor.log.contains("stop"))
        XCTAssertFalse(m.supervisor.log.contains("detach"))
    }

    func testShutdownCleanupMenuQuitTerminatesSupervisorByDefault() {
        let m = AppContextFixture.install()
        AppContext.shared.shutdownCleanup(.menuQuit)
        XCTAssertTrue(m.supervisor.log.contains("stop"))
        XCTAssertFalse(m.supervisor.log.contains("detach"))
    }

    func testShutdownCleanupMenuQuitDetachesSupervisorWhenTheUserKeepsSessions() throws {
        try XCTSkipIf(SsgPath.isMAS, "the store build always ends the children")
        let m = AppContextFixture.install()
        KeepSessionsSetting.isOn = true
        AppContext.shared.shutdownCleanup(.menuQuit)
        XCTAssertTrue(m.supervisor.log.contains("detach"))
        XCTAssertFalse(m.supervisor.log.contains("stop"))
    }

    func testRecordedQuitAndStopWinsOverLaterFallback() {
        let m = AppContextFixture.install()
        AppContext.shared.recordShutdownInitiator(.quitAndStop)
        AppContext.shared.stopSupervisor(fallback: .terminate)
        XCTAssertTrue(m.supervisor.log.contains("stop"))
    }

    private func decide(
        bundled: String? = "2.0.0", live: String?, cwd: Bool?, owned: Bool, mas: Bool = false
    ) -> ServeAdoptDecision {
        ServeLifecyclePolicy.classifyServe(
            bundledVersion: bundled, liveVersion: live, cwdMatches: cwd, isOwnedByThisInstall: owned,
            isMAS: mas)
    }

    func testSameVersionCorrectlyRootedIsAdopted() {
        XCTAssertEqual(decide(live: "2.0.0", cwd: true, owned: true), .adopt)
        XCTAssertEqual(decide(live: "2.0.0", cwd: nil, owned: false), .adopt, "unprovable cwd never reaps")
    }

    func testSameVersionMisRootedIsReapedRegardlessOfOwnership() {
        XCTAssertEqual(decide(live: "2.0.0", cwd: false, owned: true), .reap)
        XCTAssertEqual(decide(live: "2.0.0", cwd: false, owned: false), .reap)
    }

    func testOlderOwnedServeIsUpgradedInPlaceNotKilledOffMas() {
        XCTAssertEqual(decide(live: "1.9.0", cwd: true, owned: true), .adoptForUpgrade)
        XCTAssertEqual(decide(live: "1.9.0", cwd: nil, owned: true), .adoptForUpgrade)
    }

    func testMisRootedMismatchedOwnedServeIsReaped() {
        XCTAssertEqual(decide(live: "1.9.0", cwd: false, owned: true), .reap)
    }

    func testUnreadableVersionOwnedServeIsReaped() {
        XCTAssertEqual(decide(live: nil, cwd: true, owned: true), .reap)
        XCTAssertEqual(decide(live: "", cwd: true, owned: true), .reap)
        XCTAssertEqual(decide(bundled: nil, live: "1.9.0", cwd: true, owned: true), .reap)
    }

    func testForeignServeIsNeverTouched() {
        XCTAssertEqual(decide(live: "1.9.0", cwd: true, owned: false), .leaveAlone)
        XCTAssertEqual(decide(live: nil, cwd: nil, owned: false), .leaveAlone)
    }

    func testMasReapsAMismatchedOwnedServe() {
        XCTAssertEqual(decide(live: "1.9.0", cwd: true, owned: true, mas: true), .reap)
    }

    private func waitDead(_ pid: Int32) {
        for _ in 0..<50 {
            if kill(pid, 0) != 0 { return }
            usleep(100_000)
        }
    }

    func testDetachLeavesAKeptServeAndDaemonRunningAndWritesNoRawFile() throws {
        try XCTSkipIf(SsgPath.isMAS, "detach() is stop() on the store lane")
        KeepSessionsSetting.isOn = true
        defer { KeepSessionsSetting.isOn = false }
        FakeSsg.install(in: sandbox, version: "6.6.6")
        let port = kernelAssignedPort()

        let sup = DaemonSupervisor(ports: [port])
        let h = try sup.start()
        let servePID = try XCTUnwrap(h.servePID)
        let daemonPID = try XCTUnwrap(h.daemonPID)
        defer {
            kill(servePID, SIGTERM)
            kill(daemonPID, SIGTERM)
            waitDead(servePID)
            waitDead(daemonPID)
        }

        sup.detach()

        XCTAssertNil(sup.handles, "detach() clears the supervisor's handles")
        XCTAssertEqual(kill(servePID, 0), 0, "ssg serve must survive detach()")
        XCTAssertEqual(kill(daemonPID, 0), 0, "ssg daemon must survive detach()")
        XCTAssertFalse(DaemonSupervisor.isPortBindable(port), "the detached serve still holds its port")

        XCTAssertFalse(sup.pipeBoundChildrenRunning)
        for path in DaemonSupervisor.legacyChildLogPaths() {
            XCTAssertFalse(FileManager.default.fileExists(atPath: path), "no raw child output file: \(path)")
        }
    }

    func testStopStillTerminatesTheCohort() throws {
        FakeSsg.install(in: sandbox, version: "6.6.7")
        let port = kernelAssignedPort()
        let sup = DaemonSupervisor(ports: [port])
        let h = try sup.start()
        let servePID = try XCTUnwrap(h.servePID)
        let daemonPID = try XCTUnwrap(h.daemonPID)
        sup.stop()
        waitDead(servePID)
        waitDead(daemonPID)
        XCTAssertNotEqual(kill(servePID, 0), 0, "stop() must terminate ssg serve")
        XCTAssertNotEqual(kill(daemonPID, 0), 0, "stop() must terminate ssg daemon")
    }
}
