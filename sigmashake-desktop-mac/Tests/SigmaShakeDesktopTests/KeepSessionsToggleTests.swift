import Darwin
import Foundation
import XCTest

@testable import SigmaShakeDesktop

@MainActor
final class KeepSessionsToggleTests: SSDTestCase {
    private static let keepKey = "ssg.keepTerminalSessionsAfterQuit"
    private static let ownedKey = "ssg.ownedServe"

    private var savedLauncher: (([String]) -> SpawnedChild?)!
    private var launches: [[String]] = []
    private var standIns: [Process] = []
    private var spawned: [Process] = []
    private var pidsToReap: [Int32] = []

    override func setUp() {
        super.setUp()
        savedLauncher = ChildLifetime.launcher
        launches = []
        ChildLifetime.launcher = { [unowned self] arguments in
            launches.append(arguments)
            let standIn = Process()
            standIn.executableURL = URL(fileURLWithPath: "/bin/sleep")
            standIn.arguments = ["120"]
            try? standIn.run()
            standIns.append(standIn)
            return standIn
        }
        AppContext.shared.resetShutdownStateForTesting()
    }

    override func tearDown() {
        ChildLifetime.launcher = savedLauncher
        for process in standIns + spawned where process.isRunning { process.terminate() }
        standIns.removeAll()
        spawned.removeAll()
        for pid in pidsToReap { kill(pid, SIGTERM) }
        for pid in pidsToReap { waitDead(pid) }
        pidsToReap.removeAll()
        AppContext.shared.supervisor = nil
        AppContext.shared.resetShutdownStateForTesting()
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

    private func watched(_ arguments: [String]) throws -> Set<Int32> {
        let parsed = try XCTUnwrap(ChildLifetime.parse(["/x/app"] + arguments))
        return Set(parsed.children.map(\.pid))
    }

    private func launch(_ index: Int) throws -> [String] {
        try XCTUnwrap(launches.indices.contains(index) ? launches[index] : nil, "no watchdog start #\(index)")
    }

    private func standIn(_ index: Int) throws -> Process {
        try XCTUnwrap(standIns.indices.contains(index) ? standIns[index] : nil, "no watchdog process #\(index)")
    }

    private func startCohort(port: Int? = nil) throws -> (sup: DaemonSupervisor, port: Int, serve: Int32, daemon: Int32) {
        try XCTSkipIf(SsgPath.isMAS, "the Developer ID lane only: the store build has no keep setting")
        FakeSsg.install(in: sandbox, version: "6.6.6")
        let port = port ?? kernelAssignedPort()
        let sup = DaemonSupervisor(ports: [port])
        let handles = try sup.start()
        let serve = try XCTUnwrap(handles.servePID)
        let daemon = try XCTUnwrap(handles.daemonPID)
        pidsToReap += [serve, daemon]
        return (sup, port, serve, daemon)
    }

    func testToggleOffArmsAWatchdogForChildrenThatStartedUnbound() throws {
        keepSessions(true)
        let cohort = try startCohort()
        XCTAssertTrue(launches.isEmpty, "no watchdog while the user keeps sessions")

        keepSessions(false)
        cohort.sup.applyKeepSessions()
        XCTAssertEqual(launches.count, 1, "the toggle must arm one watchdog")
        XCTAssertEqual(try watched(try launch(0)), [cohort.serve, cohort.daemon])
        cohort.sup.stop()
    }

    func testToggleOffThenAForceQuitEndsTheChildren() throws {
        let appStandIn = try spawn(sleeping: "30")
        ChildLifetime.launcher = { arguments in
            guard let parsed = ChildLifetime.parse(["/x/app"] + arguments) else { return nil }
            Thread.detachNewThread {
                ChildLifetime.runWatchdog(
                    owner: appStandIn.processIdentifier, children: parsed.children, grace: 1, timeout: 10)
            }
            return nil
        }
        keepSessions(true)
        let cohort = try startCohort()
        keepSessions(false)
        cohort.sup.applyKeepSessions()

        kill(appStandIn.processIdentifier, SIGKILL)
        XCTAssertTrue(isDead(cohort.serve), "a force quit after the toggle must end ssg serve")
        XCTAssertTrue(isDead(cohort.daemon), "a force quit after the toggle must end ssg daemon")
    }

    func testToggleOnReplacesTheWatchdogAndAQuitEndsTheChildrenThatHavePipes() throws {
        keepSessions(false)
        let cohort = try startCohort()
        XCTAssertEqual(launches.count, 2)
        let watchdog = try XCTUnwrap(standIns.last)
        XCTAssertTrue(watchdog.isRunning)
        XCTAssertTrue(cohort.sup.pipeBoundChildrenRunning, "the children have pipes")

        keepSessions(true)
        cohort.sup.applyKeepSessions()
        XCTAssertTrue(isDead(watchdog.processIdentifier), "the old watchdog is replaced")
        XCTAssertEqual(launches.count, 3, "a new watchdog guards the children that have pipes")
        XCTAssertEqual(try watched(try launch(2)), [cohort.serve, cohort.daemon])
        XCTAssertTrue(cohort.sup.pipeBoundChildrenRunning, "the toggle does not change the pipes of a live child")

        AppContext.shared.supervisor = cohort.sup
        AppContext.shared.stopSupervisor(fallback: .menuQuit)
        XCTAssertTrue(isDead(cohort.serve), "ssg serve has a pipe: the quit ends it, it does not die later")
        XCTAssertTrue(isDead(cohort.daemon), "ssg daemon has a pipe: the quit ends it")
        XCTAssertFalse(cohort.sup.pipeBoundChildrenRunning)
    }

    func testChildrenSpawnedWithTheSettingOnHaveNoPipeAndSurviveTheQuit() throws {
        keepSessions(true)
        let cohort = try startCohort()
        XCTAssertFalse(cohort.sup.pipeBoundChildrenRunning, "a kept child has /dev/null, no pipe")
        AppContext.shared.supervisor = cohort.sup
        AppContext.shared.stopSupervisor(fallback: .menuQuit)
        XCTAssertEqual(kill(cohort.serve, 0), 0, "ssg serve must survive the quit")
        XCTAssertEqual(kill(cohort.daemon, 0), 0, "ssg daemon must survive the quit")
    }

    func testApplyWithNoChildrenStartsNothing() {
        keepSessions(false)
        DaemonSupervisor(ports: [kernelAssignedPort()]).applyKeepSessions()
        XCTAssertTrue(launches.isEmpty)
    }

    func testEachApplyReplacesThePreviousWatchdog() throws {
        keepSessions(false)
        let cohort = try startCohort()
        let first = try XCTUnwrap(standIns.last)
        cohort.sup.applyKeepSessions()
        XCTAssertEqual(launches.count, 3)
        XCTAssertTrue(isDead(first.processIdentifier), "the old watchdog must end")
        XCTAssertTrue(try XCTUnwrap(standIns.last).isRunning)
        cohort.sup.stop()
    }

    func testTheSpawnedServeIsRecordedWithPidAndStartTime() throws {
        keepSessions(true)
        let cohort = try startCohort()
        let start = try XCTUnwrap(ChildLifetime.startTime(of: cohort.serve))
        XCTAssertEqual(SecurityScopedBookmarks.defaults.string(forKey: Self.ownedKey), "\(cohort.serve):\(start)")
        cohort.sup.detach()
    }

    func testARecordedKeptServeIsTakenOverWhenTheSettingIsOff() throws {
        keepSessions(true)
        let first = try startCohort()
        first.sup.detach()
        keepSessions(false)

        let next = DaemonSupervisor(ports: [first.port])
        let handles = try next.start()
        XCTAssertTrue(handles.adopted, "the serve is adopted, and the shell takes it over")
        XCTAssertEqual(launches.count, 1, "the watchdog must guard the recorded serve")
        XCTAssertEqual(try watched(try launch(0)), [first.serve])

        next.stop()
        XCTAssertTrue(isDead(first.serve), "stop() must end a serve that this app recorded")
    }

    func testAServeWithoutARecordIsNeverBoundAndNeverSignalled() throws {
        keepSessions(true)
        let first = try startCohort()
        first.sup.detach()
        SecurityScopedBookmarks.defaults.removeObject(forKey: Self.ownedKey)
        keepSessions(false)

        let next = DaemonSupervisor(ports: [first.port])
        XCTAssertTrue(try next.start().adopted)
        XCTAssertTrue(launches.isEmpty, "a CLI serve is not guarded")
        next.stop()
        XCTAssertEqual(kill(first.serve, 0), 0, "stop() must not signal a serve without a record")
    }

    func testARecordWithAnotherStartTimeIsNotTakenOver() throws {
        keepSessions(true)
        let first = try startCohort()
        first.sup.detach()
        SecurityScopedBookmarks.defaults.set("\(first.serve):1", forKey: Self.ownedKey)
        keepSessions(false)

        let next = DaemonSupervisor(ports: [first.port])
        XCTAssertTrue(try next.start().adopted)
        XCTAssertTrue(launches.isEmpty, "a reused pid is not ours")
        next.stop()
        XCTAssertEqual(kill(first.serve, 0), 0)
    }

    func testARecordForAnotherPidIsNotTakenOver() throws {
        keepSessions(true)
        let first = try startCohort()
        first.sup.detach()
        let start = try XCTUnwrap(ChildLifetime.startTime(of: first.serve))
        SecurityScopedBookmarks.defaults.set("\(first.serve + 1):\(start)", forKey: Self.ownedKey)
        keepSessions(false)

        let next = DaemonSupervisor(ports: [first.port])
        XCTAssertTrue(try next.start().adopted)
        XCTAssertTrue(launches.isEmpty)
        next.stop()
        XCTAssertEqual(kill(first.serve, 0), 0)
    }

    func testTurningTheSettingOffTakesOverARecordedAdoptedServe() throws {
        keepSessions(true)
        let first = try startCohort()
        first.sup.detach()

        let next = DaemonSupervisor(ports: [first.port])
        XCTAssertTrue(try next.start().adopted)
        XCTAssertTrue(launches.isEmpty, "the setting is on: nothing is guarded")

        keepSessions(false)
        next.applyKeepSessions()
        XCTAssertEqual(launches.count, 1)
        XCTAssertEqual(try watched(try launch(0)), [first.serve])

        keepSessions(true)
        next.applyKeepSessions()
        XCTAssertTrue(isDead(try standIn(0).processIdentifier), "keep on ends the watchdog again")
        next.stop()
        XCTAssertEqual(kill(first.serve, 0), 0, "the setting is on again: stop() leaves the kept serve")
    }

    func testMalformedRecordsReadAsNone() {
        let defaults = SecurityScopedBookmarks.defaults
        XCTAssertNil(OwnedServeRecord.read(), "no record")
        for text in ["", "x", "5", "5:", ":7", "1:7", "9:0", "9:7:7", "a:b"] {
            defaults.set(text, forKey: Self.ownedKey)
            XCTAssertNil(OwnedServeRecord.read(), "'\(text)' is not a record")
        }
        defaults.set("9:7", forKey: Self.ownedKey)
        XCTAssertEqual(OwnedServeRecord.read(), ChildLifetime.Child(pid: 9, startSec: 7))
        XCTAssertNil(OwnedServeRecord.match(pid: 10, isSame: { _ in true }), "another pid")
        XCTAssertNil(OwnedServeRecord.match(pid: 9, isSame: { _ in false }), "another start time")
        XCTAssertNotNil(OwnedServeRecord.match(pid: 9, isSame: { _ in true }))
    }

    func testDetachEndsAWatchdogThatTheToggleMissed() throws {
        keepSessions(false)
        let cohort = try startCohort()
        let watchdog = try XCTUnwrap(standIns.last)
        keepSessions(true)
        cohort.sup.detach()
        XCTAssertTrue(isDead(watchdog.processIdentifier), "detach must not leave a watchdog that ends the children")
        XCTAssertTrue(isDead(cohort.serve))
        XCTAssertTrue(isDead(cohort.daemon))
    }

    func testAWatchdogThatFailsToLaunchLeavesTheOldOneRunning() throws {
        keepSessions(false)
        let cohort = try startCohort()
        let old = try XCTUnwrap(standIns.last)
        ChildLifetime.launcher = { _ in nil }
        cohort.sup.applyKeepSessions()
        waitDead(old.processIdentifier, timeout: 0.3)
        XCTAssertTrue(old.isRunning, "children are alive: the old watchdog must keep guarding them")
        cohort.sup.stop()
    }

    func testAWatchdogThatFailsToLaunchEndsTheOldOneWhenNoChildIsAlive() throws {
        keepSessions(false)
        let cohort = try startCohort()
        let old = try XCTUnwrap(standIns.last)
        kill(cohort.serve, SIGKILL)
        kill(cohort.daemon, SIGKILL)
        let deadline = Date().addingTimeInterval(3)
        while Date() < deadline,
            ChildLifetime.startTime(of: cohort.serve) != nil || ChildLifetime.startTime(of: cohort.daemon) != nil
        {
            usleep(20_000)
        }
        ChildLifetime.launcher = { _ in nil }
        cohort.sup.applyKeepSessions()
        XCTAssertTrue(isDead(old.processIdentifier), "no child is left: the old watchdog has nothing to guard")
    }

    func testTurningKeepOnKeepsTheOldWatchdogWhenTheLauncherFailsAndPipedChildrenRun() throws {
        keepSessions(false)
        let cohort = try startCohort()
        let old = try XCTUnwrap(standIns.last)
        ChildLifetime.launcher = { _ in nil }
        keepSessions(true)
        cohort.sup.applyKeepSessions()
        waitDead(old.processIdentifier, timeout: 0.3)
        XCTAssertTrue(old.isRunning, "piped children are alive: the old watchdog stays")
        cohort.sup.detach()
        XCTAssertTrue(isDead(old.processIdentifier), "detach() ends the watchdog")
    }

    func testTurningKeepOnEndsTheOldWatchdogWhenNoChildHasPipes() throws {
        keepSessions(true)
        let cohort = try startCohort()
        keepSessions(false)
        cohort.sup.applyKeepSessions()
        let old = try standIn(0)
        ChildLifetime.launcher = { _ in nil }
        keepSessions(true)
        cohort.sup.applyKeepSessions()
        XCTAssertTrue(isDead(old.processIdentifier), "keep on and no pipe: no watchdog may run")
        cohort.sup.detach()
    }

    func testDetachWaitsForARearmInFlightAndEndsItsWatchdog() throws {
        keepSessions(false)
        let cohort = try startCohort()
        let entered = DispatchSemaphore(value: 0)
        let release = DispatchSemaphore(value: 0)
        let created = Locked<Process?>(nil)
        ChildLifetime.launcher = { _ in
            let standIn = Process()
            standIn.executableURL = URL(fileURLWithPath: "/bin/sleep")
            standIn.arguments = ["120"]
            try? standIn.run()
            created.mutate { $0 = standIn }
            entered.signal()
            _ = release.wait(timeout: .now() + 5)
            return standIn
        }
        struct Box: @unchecked Sendable { let sup: DaemonSupervisor }
        let box = Box(sup: cohort.sup)
        let group = DispatchGroup()
        group.enter()
        Thread.detachNewThread {
            box.sup.applyKeepSessions()
            group.leave()
        }
        XCTAssertEqual(entered.wait(timeout: .now() + 3), .success, "the rearm reached the launcher")
        group.enter()
        Thread.detachNewThread {
            box.sup.detach()
            group.leave()
        }
        usleep(200_000)
        release.signal()
        XCTAssertEqual(group.wait(timeout: .now() + 4), .success)
        let late = try XCTUnwrap(created.value)
        spawned.append(late)
        XCTAssertTrue(isDead(late.processIdentifier), "detach() must end the watchdog that the rearm stored")
    }

    private static let ownedDaemonKey = "ssg.ownedDaemon"

    private func writeDaemonPidFile(_ pid: Int32) throws {
        let pidPath = WorkspaceNS.daemonPidPath(WorkspaceNS.workspaceHash(anchor: sandbox.home))
        try FileManager.default.createDirectory(
            atPath: (pidPath as NSString).deletingLastPathComponent, withIntermediateDirectories: true)
        try "\(pid)\n".write(toFile: pidPath, atomically: true, encoding: .utf8)
    }

    func testTheSpawnedDaemonIsRecordedWithPidAndStartTime() throws {
        keepSessions(true)
        let cohort = try startCohort()
        let start = try XCTUnwrap(ChildLifetime.startTime(of: cohort.daemon))
        XCTAssertEqual(SecurityScopedBookmarks.defaults.string(forKey: Self.ownedDaemonKey), "\(cohort.daemon):\(start)")
        cohort.sup.detach()
    }

    func testTheKeptDaemonOfATakenOverServeIsTakenOverToo() throws {
        keepSessions(true)
        let first = try startCohort()
        try writeDaemonPidFile(first.daemon)
        first.sup.detach()
        keepSessions(false)

        let next = DaemonSupervisor(ports: [first.port])
        XCTAssertTrue(try next.start().adopted)
        XCTAssertEqual(launches.count, 1)
        XCTAssertEqual(try watched(try launch(0)), [first.serve, first.daemon], "the watchdog guards both")

        next.stop()
        XCTAssertTrue(isDead(first.serve), "stop() must end the recorded serve")
        XCTAssertTrue(isDead(first.daemon), "stop() must end the recorded daemon")
    }

    func testADaemonWithoutARecordIsNeverBoundAndNeverSignalled() throws {
        keepSessions(true)
        let first = try startCohort()
        try writeDaemonPidFile(first.daemon)
        first.sup.detach()
        SecurityScopedBookmarks.defaults.removeObject(forKey: Self.ownedDaemonKey)
        keepSessions(false)

        let next = DaemonSupervisor(ports: [first.port])
        XCTAssertTrue(try next.start().adopted)
        XCTAssertEqual(try watched(try launch(0)), [first.serve], "only the recorded serve is guarded")
        next.stop()
        XCTAssertTrue(isDead(first.serve))
        XCTAssertEqual(kill(first.daemon, 0), 0, "an unrecorded daemon is never signalled")
    }

    func testADaemonRecordWithAnotherStartTimeIsNotTakenOver() throws {
        keepSessions(true)
        let first = try startCohort()
        try writeDaemonPidFile(first.daemon)
        first.sup.detach()
        SecurityScopedBookmarks.defaults.set("\(first.daemon):1", forKey: Self.ownedDaemonKey)
        keepSessions(false)

        let next = DaemonSupervisor(ports: [first.port])
        XCTAssertTrue(try next.start().adopted)
        XCTAssertEqual(try watched(try launch(0)), [first.serve])
        next.stop()
        XCTAssertEqual(kill(first.daemon, 0), 0, "a reused pid is not ours")
    }

    func testKeepOnLeavesTheRecordedDaemonRunningAtStop() throws {
        keepSessions(true)
        let first = try startCohort()
        try writeDaemonPidFile(first.daemon)
        first.sup.detach()

        let next = DaemonSupervisor(ports: [first.port])
        XCTAssertTrue(try next.start().adopted)
        XCTAssertTrue(launches.isEmpty, "the setting is on: nothing is guarded")
        next.stop()
        XCTAssertEqual(kill(first.serve, 0), 0)
        XCTAssertEqual(kill(first.daemon, 0), 0, "the setting is on: stop() leaves the kept daemon")
    }

    private func stageHandoff(keepOn: Bool = false) throws -> (sup: DaemonSupervisor, recorded: Process, successor: Process) {
        try XCTSkipIf(SsgPath.isMAS, "the Developer ID lane only: the store build has no keep setting")
        keepSessions(keepOn)
        let ssg = FakeSsg.install(in: sandbox)
        let recorded = try spawn(sleeping: "120")
        let successor = try spawn(sleeping: "120")
        let pidPath = WorkspaceNS.daemonPidPath(WorkspaceNS.workspaceHash(anchor: sandbox.home))
        makeDaemonRunDirs(sock: WorkspaceNS.daemonSocketPath(), pid: pidPath)
        try String(successor.processIdentifier).write(toFile: pidPath, atomically: true, encoding: .utf8)
        let sup = DaemonSupervisor(ports: [kernelAssignedPort()])
        sup.processExecutablePath = { _ in ssg }
        sup.launchdJobState = { .noPid }
        sup.processCmdlineOf = { _ in "/x/ssg daemon --ns=abc --handoff" }
        sup.processStartMsOf = { _ in 2000 }
        let handles = DaemonHandles(
            dashboardPort: 1, adopted: false, daemonPID: recorded.processIdentifier, servePID: nil)
        sup.setHandles(handles, daemon: recorded, serve: nil, governedRoot: sandbox.home)
        sup.spawnedDaemonSsgPath = ssg
        sup.spawnedDaemonStartMs = 1000
        return (sup, recorded, successor)
    }

    private func endRecordedDaemon(_ recorded: Process) {
        recorded.terminate()
        recorded.waitUntilExit()
    }

    func testAHandoffSuccessorIsBoundToTheApp() throws {
        let s = try stageHandoff()
        XCTAssertEqual(launches.count, 1)
        endRecordedDaemon(s.recorded)

        s.sup.rebindHandoffSuccessor()
        XCTAssertEqual(launches.count, 2, "the successor needs a watchdog")
        XCTAssertTrue(try watched(try launch(1)).contains(s.successor.processIdentifier))
        XCTAssertTrue(isDead(try standIn(0).processIdentifier), "the old watchdog ends")
    }

    func testTheReconcileTickRebindsTheSuccessor() throws {
        let s = try stageHandoff()
        endRecordedDaemon(s.recorded)
        s.sup.reconcileVersion()
        XCTAssertEqual(launches.count, 2)
        XCTAssertTrue(try watched(try launch(1)).contains(s.successor.processIdentifier))
    }

    func testNothingIsReboundWhileTheSpawnedDaemonRuns() throws {
        let s = try stageHandoff()
        s.sup.rebindHandoffSuccessor()
        XCTAssertEqual(launches.count, 1)
    }

    func testTheSameSuccessorIsBoundOnce() throws {
        let s = try stageHandoff()
        endRecordedDaemon(s.recorded)
        s.sup.rebindHandoffSuccessor()
        s.sup.rebindHandoffSuccessor()
        XCTAssertEqual(launches.count, 2)
    }

    func testNothingIsReboundWhenTheUserKeepsSessions() throws {
        let s = try stageHandoff(keepOn: true)
        XCTAssertTrue(launches.isEmpty)
        endRecordedDaemon(s.recorded)
        s.sup.rebindHandoffSuccessor()
        XCTAssertTrue(launches.isEmpty)
    }

    func testNoSuccessorMeansNoRebind() throws {
        let s = try stageHandoff()
        endRecordedDaemon(s.recorded)
        s.sup.processCmdlineOf = { _ in "/x/ssg daemon --ns=abc" }
        s.sup.rebindHandoffSuccessor()
        XCTAssertEqual(launches.count, 1, "a daemon without --handoff is not a successor")
    }

    func testAHandoffSuccessorIsRecordedForALaterSession() throws {
        let s = try stageHandoff()
        XCTAssertNil(SecurityScopedBookmarks.defaults.string(forKey: Self.ownedDaemonKey))
        endRecordedDaemon(s.recorded)
        s.sup.rebindHandoffSuccessor()
        let pid = s.successor.processIdentifier
        let start = try XCTUnwrap(ChildLifetime.startTime(of: pid))
        XCTAssertEqual(SecurityScopedBookmarks.defaults.string(forKey: Self.ownedDaemonKey), "\(pid):\(start)")
    }

    func testAHandoffSuccessorIsRecordedButNotBoundWhenTheUserKeepsSessions() throws {
        let s = try stageHandoff(keepOn: true)
        endRecordedDaemon(s.recorded)
        s.sup.rebindHandoffSuccessor()
        let pid = s.successor.processIdentifier
        let start = try XCTUnwrap(ChildLifetime.startTime(of: pid))
        XCTAssertEqual(SecurityScopedBookmarks.defaults.string(forKey: Self.ownedDaemonKey), "\(pid):\(start)")
        XCTAssertTrue(launches.isEmpty, "the setting is on: nothing is guarded")
    }

    func testAnUnprovenSuccessorIsNotRecorded() throws {
        let s = try stageHandoff()
        endRecordedDaemon(s.recorded)
        s.sup.processCmdlineOf = { _ in "/x/ssg daemon --ns=abc" }
        s.sup.rebindHandoffSuccessor()
        XCTAssertNil(SecurityScopedBookmarks.defaults.string(forKey: Self.ownedDaemonKey))
    }

    private func stageTakenOverHandoff(
        cmdline: String = "/x/ssg daemon --ns=abc --handoff",
        successorStartMs: Double = Double.greatestFiniteMagnitude,
        exeKnownAtTakeover: Bool = true
    ) throws -> (next: DaemonSupervisor, first: (serve: Int32, daemon: Int32), successor: Process) {
        try XCTSkipIf(SsgPath.isMAS, "the Developer ID lane only: the store build has no keep setting")
        keepSessions(true)
        let ssg = FakeSsg.install(in: sandbox, version: "6.6.6")
        let first = try startCohort()
        try writeDaemonPidFile(first.daemon)
        first.sup.detach()
        keepSessions(false)
        let successor = try spawn(sleeping: "120")
        let successorPid = successor.processIdentifier

        let next = DaemonSupervisor(ports: [first.port])
        let keptPid = first.daemon
        next.processExecutablePath = { pid in !exeKnownAtTakeover && pid == keptPid ? nil : ssg }
        next.launchdJobState = { .noPid }
        next.processCmdlineOf = { pid in pid == successorPid ? cmdline : ProcQuery.processCmdline(pid) }
        next.processStartMsOf = { pid in pid == successorPid ? successorStartMs : ProcQuery.processStartTime(pid) }
        XCTAssertTrue(try next.start().adopted)
        XCTAssertEqual(launches.count, 1)

        kill(first.daemon, SIGKILL)
        waitDead(first.daemon)
        try writeDaemonPidFile(successorPid)
        return (next, (first.serve, first.daemon), successor)
    }

    func testTheHandoffOfATakenOverDaemonIsFollowed() throws {
        let s = try stageTakenOverHandoff()
        s.next.rebindHandoffSuccessor()
        XCTAssertEqual(launches.count, 2, "the successor needs a watchdog")
        XCTAssertTrue(try watched(try launch(1)).contains(s.successor.processIdentifier))
        let pid = s.successor.processIdentifier
        let start = try XCTUnwrap(ChildLifetime.startTime(of: pid))
        XCTAssertEqual(SecurityScopedBookmarks.defaults.string(forKey: Self.ownedDaemonKey), "\(pid):\(start)")
    }

    func testStopEndsTheSuccessorOfATakenOverDaemon() throws {
        let s = try stageTakenOverHandoff()
        s.next.rebindHandoffSuccessor()
        s.next.stop()
        XCTAssertTrue(isDead(s.successor.processIdentifier), "stop() must end the proven successor")
        XCTAssertTrue(isDead(s.first.serve), "stop() must end the recorded serve")
    }

    func testStopEndsTheSuccessorOfATakenOverDaemonThatWasNeverRebound() throws {
        let s = try stageTakenOverHandoff()
        s.next.stop()
        XCTAssertTrue(isDead(s.successor.processIdentifier), "stop() finds the proven successor itself")
    }

    func testAnUnprovenSuccessorOfATakenOverDaemonIsNeverSignalled() throws {
        let s = try stageTakenOverHandoff(cmdline: "/x/ssg daemon --ns=abc")
        s.next.rebindHandoffSuccessor()
        XCTAssertEqual(launches.count, 1, "a daemon without --handoff is not a successor")
        s.next.stop()
        XCTAssertEqual(kill(s.successor.processIdentifier, 0), 0, "an unproven pid is never signalled")
    }

    func testASuccessorThatStartedBeforeTheKeptDaemonIsNeverRecordedOrSignalled() throws {
        let s = try stageTakenOverHandoff(successorStartMs: 0)
        s.next.rebindHandoffSuccessor()
        XCTAssertEqual(launches.count, 1, "no rebind")
        XCTAssertNil(SecurityScopedBookmarks.defaults.string(forKey: Self.ownedDaemonKey).flatMap { $0.hasPrefix("\(s.successor.processIdentifier):") ? $0 : nil })
        s.next.stop()
        XCTAssertEqual(kill(s.successor.processIdentifier, 0), 0, "an older process is never signalled")
    }

    func testAnUnreadableExecutableAtTakeoverMeansNoRebindAndNoSignal() throws {
        let s = try stageTakenOverHandoff(exeKnownAtTakeover: false)
        s.next.rebindHandoffSuccessor()
        XCTAssertEqual(launches.count, 1, "no rebind")
        s.next.stop()
        XCTAssertEqual(kill(s.successor.processIdentifier, 0), 0, "no proof means no signal")
    }

    private func takeoverIsSet(_ sup: DaemonSupervisor) -> [String: Bool] {
        var out: [String: Bool] = [:]
        for child in Mirror(reflecting: sup).children {
            guard let label = child.label, label.hasPrefix("takenOverDaemon") else { continue }
            out[label] = Mirror(reflecting: child.value).children.isEmpty == false
        }
        return out
    }

    func testTurningKeepOnClearsAllThreeTakeoverVarsTogether() throws {
        let s = try stageTakenOverHandoff()
        let before = takeoverIsSet(s.next)
        XCTAssertEqual(before.count, 3)
        XCTAssertTrue(before.values.allSatisfy { $0 }, "the takeover sets all three: \(before)")
        keepSessions(true)
        s.next.applyKeepSessions()
        let after = takeoverIsSet(s.next)
        XCTAssertEqual(after.count, 3)
        XCTAssertTrue(after.values.allSatisfy { !$0 }, "all three clear together: \(after)")
    }
}
