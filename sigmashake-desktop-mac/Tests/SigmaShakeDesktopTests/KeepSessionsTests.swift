import Darwin
import Foundation
import XCTest

@testable import SigmaShakeDesktop

@MainActor
final class KeepSessionsTests: SSDTestCase {
    private static let keepKey = "ssg.keepTerminalSessionsAfterQuit"

    private var savedLauncher: (([String]) -> SpawnedChild?)!
    private var launches: [[String]] = []
    private var spawned: [Process] = []
    private var pidsToReap: [Int32] = []

    override func setUp() {
        super.setUp()
        savedLauncher = ChildLifetime.launcher
        launches = []
        ChildLifetime.launcher = { [unowned self] arguments in
            launches.append(arguments)
            return nil
        }
        AppContext.shared.resetShutdownStateForTesting()
    }

    override func tearDown() {
        ChildLifetime.launcher = savedLauncher
        for process in spawned where process.isRunning { process.terminate() }
        spawned.removeAll()
        for pid in pidsToReap { kill(pid, SIGTERM) }
        for pid in pidsToReap { waitDead(pid) }
        pidsToReap.removeAll()
        AppContext.shared.supervisor = nil
        AppContext.shared.resetShutdownStateForTesting()
        unsetenv("MAS_BUILD")
        super.tearDown()
    }

    private func waitDead(_ pid: Int32, timeout: TimeInterval = 3) {
        let deadline = Date().addingTimeInterval(timeout)
        while Date() < deadline, kill(pid, 0) == 0 { usleep(20_000) }
    }

    private func isDead(_ pid: Int32) -> Bool {
        waitDead(pid)
        return kill(pid, 0) != 0
    }

    private func spawn(sleeping seconds: String) throws -> Process {
        let process = Process()
        process.executableURL = URL(fileURLWithPath: "/bin/sleep")
        process.arguments = [seconds]
        try process.run()
        spawned.append(process)
        return process
    }

    private func keepSessions(_ on: Bool) {
        SecurityScopedBookmarks.defaults.set(on, forKey: Self.keepKey)
    }

    private func startCohort() throws -> (sup: DaemonSupervisor, port: Int, serve: Int32, daemon: Int32) {
        try XCTSkipIf(SsgPath.isMAS, "the Developer ID lane only: the store build has no keep setting")
        FakeSsg.install(in: sandbox, version: "6.6.6")
        let port = kernelAssignedPort()
        let sup = DaemonSupervisor(ports: [port])
        let handles = try sup.start()
        let serve = try XCTUnwrap(handles.servePID)
        let daemon = try XCTUnwrap(handles.daemonPID)
        pidsToReap += [serve, daemon]
        return (sup, port, serve, daemon)
    }

    func testDefaultBindsTheSpawnedChildrenOnTheDeveloperIdLane() throws {
        let cohort = try startCohort()
        XCTAssertEqual(launches.count, 3, "start() arms three times when no watchdog runs")
        let arguments = try XCTUnwrap(launches.last)
        let parsed = try XCTUnwrap(ChildLifetime.parse(["/x/app"] + arguments))
        XCTAssertEqual(parsed.owner, getpid())
        XCTAssertEqual(Set(parsed.children.map(\.pid)), [cohort.serve, cohort.daemon])
        cohort.sup.stop()
    }

    func testDefaultQuitEndsTheChildren() throws {
        let cohort = try startCohort()
        AppContext.shared.supervisor = cohort.sup
        AppContext.shared.stopSupervisor(fallback: .menuQuit)
        XCTAssertTrue(isDead(cohort.serve), "a plain quit must end ssg serve by default")
        XCTAssertTrue(isDead(cohort.daemon), "a plain quit must end ssg daemon by default")
    }

    func testDefaultChildEndsWhenTheOwnerEndsAfterAForceQuit() throws {
        let standIn = try spawn(sleeping: "0.4")
        let child = try spawn(sleeping: "30")
        ChildLifetime.launcher = { arguments in
            guard let parsed = ChildLifetime.parse(["/x/app"] + arguments) else { return nil }
            Thread.detachNewThread {
                ChildLifetime.runWatchdog(owner: parsed.owner, children: parsed.children, grace: 1, timeout: 6)
            }
            return nil
        }
        ChildLifetime.bindIfRequired(isMAS: false, owner: standIn.processIdentifier, pids: [child.processIdentifier])
        let deadline = Date().addingTimeInterval(3)
        while Date() < deadline, child.isRunning { usleep(20_000) }
        XCTAssertFalse(child.isRunning, "the child must not outlive the owner on the Developer ID lane")
    }

    func testKeepOnArmsNoWatchdogAndAQuitLeavesTheChildren() throws {
        keepSessions(true)
        let cohort = try startCohort()
        XCTAssertTrue(launches.isEmpty, "no watchdog when the user keeps terminal sessions")
        AppContext.shared.supervisor = cohort.sup
        AppContext.shared.stopSupervisor(fallback: .menuQuit)
        XCTAssertNil(cohort.sup.handles, "detach() clears the handles")
        XCTAssertEqual(kill(cohort.serve, 0), 0, "ssg serve must survive the quit")
        XCTAssertEqual(kill(cohort.daemon, 0), 0, "ssg daemon must survive the quit")
        XCTAssertFalse(DaemonSupervisor.isPortBindable(cohort.port), "the kept serve still holds its port")
    }

    func testKeepOnQuitAndStopStillEndsTheChildren() throws {
        keepSessions(true)
        let cohort = try startCohort()
        AppContext.shared.supervisor = cohort.sup
        AppContext.shared.recordShutdownInitiator(.quitAndStop)
        AppContext.shared.stopSupervisor(fallback: .menuQuit)
        XCTAssertTrue(isDead(cohort.serve))
        XCTAssertTrue(isDead(cohort.daemon))
    }

    func testKeepOnTheNextLaunchAdoptsTheKeptServeAndLeavesItOnStop() throws {
        keepSessions(true)
        let first = try startCohort()
        first.sup.detach()
        XCTAssertEqual(kill(first.serve, 0), 0)

        let next = DaemonSupervisor(ports: [first.port])
        let handles = try next.start()
        XCTAssertTrue(handles.adopted, "the next launch must adopt the kept serve")
        XCTAssertEqual(handles.dashboardPort, first.port)
        XCTAssertNil(handles.servePID, "an adopted serve has no Desktop-owned pid")
        XCTAssertTrue(launches.isEmpty, "an adopted serve is never bound or signalled")

        next.stop()
        XCTAssertEqual(kill(first.serve, 0), 0, "stop() must not end an adopted serve")
    }

    func testMasAlwaysBindsAndTerminatesEvenWithTheSettingOn() throws {
        setenv("MAS_BUILD", "1", 1)
        keepSessions(true)
        let child = try spawn(sleeping: "30")
        ChildLifetime.bindIfRequired(pids: [child.processIdentifier])
        XCTAssertEqual(launches.count, 1, "MAS binds the children whatever the setting says")

        let m = AppContextFixture.install()
        AppContext.shared.stopSupervisor(fallback: .menuQuit)
        XCTAssertTrue(m.supervisor.log.contains("stop"))
        XCTAssertFalse(m.supervisor.log.contains("detach"))
    }
}
