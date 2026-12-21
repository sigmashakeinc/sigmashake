import Darwin
import Foundation
import XCTest

@testable import SigmaShakeDesktop

@MainActor
final class SupervisorCoverage2Tests: SSDTestCase {
    private var supervisors: [DaemonSupervisor] = []
    private var victims: [Process] = []

    override func tearDown() {
        for sup in supervisors { sup.stop() }
        for v in victims where v.isRunning {
            kill(v.processIdentifier, SIGKILL)
        }
        supervisors.removeAll()
        victims.removeAll()
        usleep(200_000)
        super.tearDown()
    }

    @discardableResult private func track(_ sup: DaemonSupervisor) -> DaemonSupervisor {
        supervisors.append(sup)
        return sup
    }

    private func freeHighPort(preferred: Int) -> Int { kernelAssignedPort() }

    private func waitUntil(_ timeout: TimeInterval = 4, _ cond: @MainActor () -> Bool) async -> Bool {
        let deadline = Date().addingTimeInterval(timeout)
        while Date() < deadline {
            if cond() { return true }
            try? await Task.sleep(nanoseconds: 50_000_000)
        }
        return cond()
    }

    @discardableResult
    private func liveVictim(_ seconds: String = "120") throws -> Process {
        let p = Process()
        p.executableURL = URL(fileURLWithPath: "/bin/sleep")
        p.arguments = [seconds]
        try p.run()
        victims.append(p)
        return p
    }

    @discardableResult
    private func sigtermIgnoringVictim() throws -> Process {
        let p = Process()
        p.executableURL = URL(fileURLWithPath: "/bin/sh")
        p.arguments = ["-c", "trap '' TERM; sleep 120"]
        try p.run()
        victims.append(p)
        return p
    }

    func testReapStaleServeUnreadablePidfileIsAbsent() throws {
        try XCTSkipIf(getuid() == 0, "root bypasses file permission bits — can't force a read failure")
        let pidPath = sandbox.write("servd.pid", "12345")
        try FileManager.default.setAttributes([.posixPermissions: 0o000], ofItemAtPath: pidPath)
        defer { try? FileManager.default.setAttributes([.posixPermissions: 0o644], ofItemAtPath: pidPath) }
        try XCTSkipIf(
            (try? String(contentsOfFile: pidPath, encoding: .utf8)) != nil,
            "could not make the pidfile unreadable on this box")

        let sup = track(DaemonSupervisor(ports: [freeHighPort(preferred: 57110)]))
        let r = sup.reapStaleServe()
        XCTAssertEqual(r.status, .absent, "an unreadable pidfile reads as .noSuch → .absent")
        XCTAssertNil(r.pid)
    }

    func testReapStaleDaemonAliveButReusedIsCleanedDead() throws {
        let sock = WorkspaceNS.daemonSocketPath()
        let pidPath = WorkspaceNS.daemonPidPath()
        try? FileManager.default.createDirectory(
            atPath: (sock as NSString).deletingLastPathComponent, withIntermediateDirectories: true)
        makeDaemonRunDirs(sock: sock, pid: pidPath)
        FileManager.default.createFile(atPath: sock, contents: Data())
        try String(getpid()).write(toFile: pidPath, atomically: true, encoding: .utf8)
        try FileManager.default.setAttributes(
            [.modificationDate: Date(timeIntervalSince1970: 0)], ofItemAtPath: pidPath)

        let sup = track(DaemonSupervisor(ports: [freeHighPort(preferred: 57120)]))
        let r = sup.reapStaleDaemon()
        XCTAssertEqual(r.status, .cleanedDead, "a reused-PID daemon must be reaped, not kept .live")
        XCTAssertEqual(r.pid, getpid())
        XCTAssertTrue(
            r.detail.contains("holder newer than pidfile"),
            "the reuse-by-start-time arm must name itself; got: \(r.detail)")
        XCTAssertFalse(FileManager.default.fileExists(atPath: sock), "reused → socket unlinked")
        XCTAssertFalse(FileManager.default.fileExists(atPath: pidPath), "reused → pidfile unlinked")
    }

    func testReapStaleServeAliveButReusedIsCleanedDead() throws {
        let pidPath = sandbox.write("servd.pid", String(getpid()))
        try FileManager.default.setAttributes(
            [.modificationDate: Date(timeIntervalSince1970: 0)], ofItemAtPath: pidPath)

        let sup = track(DaemonSupervisor(ports: [freeHighPort(preferred: 57130)]))
        let r = sup.reapStaleServe()
        XCTAssertEqual(r.status, .cleanedDead, "a reused-PID serve must be reaped, not kept .live")
        XCTAssertEqual(r.pid, getpid())
        XCTAssertTrue(r.detail.contains("holder newer than pidfile"))
        XCTAssertFalse(
            FileManager.default.fileExists(atPath: pidPath),
            "a reaped reused-PID serve must unlink the pidfile")
    }

    func testReapStaleCohortKillsLiveServeAndPairedLiveDaemon() async throws {
        let serveVictim = try liveVictim()
        let daemonVictim = try liveVictim()

        let daemonPid = WorkspaceNS.daemonPidPath()
        let sock = WorkspaceNS.daemonSocketPath()
        try? FileManager.default.createDirectory(
            atPath: (daemonPid as NSString).deletingLastPathComponent, withIntermediateDirectories: true)
        makeDaemonRunDirs(sock: sock, pid: daemonPid)
        FileManager.default.createFile(atPath: sock, contents: Data())
        try String(daemonVictim.processIdentifier).write(
            toFile: daemonPid, atomically: true, encoding: .utf8)
        let servd = sandbox.write("servd.pid", String(serveVictim.processIdentifier))

        let sup = track(DaemonSupervisor(ports: [freeHighPort(preferred: 57140)]))
        sup.reapStaleCohort([serveVictim.processIdentifier])

        let serveDead = await waitUntil(4) { !serveVictim.isRunning }
        XCTAssertTrue(serveDead, "reapStaleCohort must SIGTERM the live stale serve PID")
        let daemonDead = await waitUntil(4) { !daemonVictim.isRunning }
        XCTAssertTrue(daemonDead, "reapStaleCohort must SIGTERM the paired live eval daemon")
        XCTAssertFalse(FileManager.default.fileExists(atPath: servd))
        XCTAssertFalse(FileManager.default.fileExists(atPath: sock))
        XCTAssertFalse(FileManager.default.fileExists(atPath: daemonPid))
    }

    func testTerminateDaemonSigkillBackstopWhenSigtermIgnored() async throws {
        let victim = try sigtermIgnoringVictim()
        let pid = victim.processIdentifier
        XCTAssertTrue(victim.isRunning)

        let sup = track(DaemonSupervisor(ports: [freeHighPort(preferred: 57150)]))
        sup.terminateDaemon(pid: pid, handle: nil)

        let dead = await waitUntil(4) { !victim.isRunning }
        XCTAssertTrue(dead, "a SIGTERM-ignoring daemon must be SIGKILL'd by the backstop")
        XCTAssertNotEqual(kill(pid, 0), 0, "the victim is gone after the backstop")
    }

    func testTerminateServeSigkillBackstopWhenSigtermIgnored() async throws {
        let victim = try sigtermIgnoringVictim()
        let pid = victim.processIdentifier
        XCTAssertTrue(victim.isRunning)

        let sup = track(DaemonSupervisor(ports: [freeHighPort(preferred: 57160)]))
        sup.terminateServe(pid: pid, handle: nil)

        let dead = await waitUntil(4) { !victim.isRunning }
        XCTAssertTrue(dead, "a SIGTERM-ignoring serve must be SIGKILL'd by the backstop")
        XCTAssertNotEqual(kill(pid, 0), 0)
    }

    func testRestartForGovernedFolderReturnsNilWhenRerootStartThrows() async throws {
        setenv("MAS_BUILD", "1", 1)
        defer { unsetenv("MAS_BUILD") }
        XCTAssertTrue(SsgPath.isMAS)

        let ssgPath = FakeSsg.install(in: sandbox, version: "9.9.9")
        let port = freeHighPort(preferred: 57170)
        let sup = track(DaemonSupervisor(ports: [port]))
        let h1 = try sup.start()
        XCTAssertEqual(h1.dashboardPort, port)

        let folder = sandbox.path("governed")
        try FileManager.default.createDirectory(atPath: folder, withIntermediateDirectories: true)
        SecurityScopedBookmarks.store(URL(fileURLWithPath: folder, isDirectory: true))
        SecurityScopedBookmarks.recordPrimary(folder)
        XCTAssertEqual(SecurityScopedBookmarks.primaryGovernedPath(), folder)

        unsetenv("SSG_BIN")
        try? FileManager.default.removeItem(atPath: ssgPath)
        XCTAssertNil(SsgPath.resolve(), "precondition: ssg must be unresolvable for the re-root throw")

        let result = sup.restartForGovernedFolder()
        XCTAssertNil(result, "a re-root whose start() throws must return nil (logged, retries next launch)")
        XCTAssertNil(sup.handles)
        let freed = await waitUntil(6) { DaemonSupervisor.isPortBindable(port) }
        XCTAssertTrue(freed, "the failed re-root still stopped the prior cohort and freed its port")
    }

    private func stageBuildDaemon(unix: Int64?, filePid: Int32? = nil) throws -> (victim: Process, pidPath: String) {
        let victim = try liveVictim()
        let pidPath = WorkspaceNS.daemonPidPath()
        let sock = WorkspaceNS.daemonSocketPath()
        makeDaemonRunDirs(sock: sock, pid: pidPath)
        FileManager.default.createFile(atPath: sock, contents: Data())
        try String(victim.processIdentifier).write(toFile: pidPath, atomically: true, encoding: .utf8)
        if let unix {
            let pid = filePid ?? victim.processIdentifier
            try "{\"pid\":\(pid),\"version\":\"9.9.9\",\"commit_unix\":\(unix)}\n"
                .write(toFile: sock + ".build", atomically: true, encoding: .utf8)
        }
        return (victim, pidPath)
    }

    func testReapStaleCohortKeepsDaemonNewerThanShell() async throws {
        let d = try stageBuildDaemon(unix: 2000)
        let sup = track(DaemonSupervisor(ports: [freeHighPort(preferred: 57150)]))
        sup.reapStaleCohort([], shellCommitUnix: 1000)
        let died = await waitUntil(0.3) { !d.victim.isRunning }
        XCTAssertFalse(died, "a daemon with a newer build must not be terminated")
        XCTAssertTrue(FileManager.default.fileExists(atPath: d.pidPath), "the pid file of a kept daemon stays")
        XCTAssertTrue(FileManager.default.fileExists(atPath: WorkspaceNS.daemonSocketPath()))
    }

    func testReapStaleCohortKeepsDaemonWithEqualBuild() async throws {
        let d = try stageBuildDaemon(unix: 1000)
        let sup = track(DaemonSupervisor(ports: [freeHighPort(preferred: 57160)]))
        sup.reapStaleCohort([], shellCommitUnix: 1000)
        let died = await waitUntil(0.3) { !d.victim.isRunning }
        XCTAssertFalse(died, "a daemon with an equal build must not be terminated")
    }

    func testReapStaleCohortReapsDaemonOlderThanShell() async throws {
        let d = try stageBuildDaemon(unix: 500)
        let sup = track(DaemonSupervisor(ports: [freeHighPort(preferred: 57170)]))
        sup.reapStaleCohort([], shellCommitUnix: 1000)
        let died = await waitUntil(4) { !d.victim.isRunning }
        XCTAssertTrue(died, "a daemon with an older build is terminated")
        XCTAssertFalse(FileManager.default.fileExists(atPath: d.pidPath))
    }

    private struct HandoffStage {
        let sup: DaemonSupervisor
        let recorded: Process
        let successor: Process
        let ssg: String
    }

    private func stageHandoff(
        recordedAlive: Bool, exe: String? = nil, launchd: DaemonSupervisor.LaunchdJob = .noPid,
        cmdline: String = "/x/ssg daemon --ns=abc --handoff", spawnedStartMs: Double? = 1000,
        successorStartMs: Double = 2000, backdatePidFile: Bool = false
    ) throws -> HandoffStage {
        let ssg = FakeSsg.install(in: sandbox)
        let recorded = Process()
        recorded.executableURL = URL(fileURLWithPath: recordedAlive ? "/bin/sleep" : "/usr/bin/true")
        recorded.arguments = recordedAlive ? ["120"] : []
        try recorded.run()
        victims.append(recorded)
        if !recordedAlive { recorded.waitUntilExit() }
        let successor = try liveVictim()
        let pidPath = WorkspaceNS.daemonPidPath(WorkspaceNS.workspaceHash(anchor: sandbox.home))
        makeDaemonRunDirs(sock: WorkspaceNS.daemonSocketPath(), pid: pidPath)
        try String(successor.processIdentifier).write(toFile: pidPath, atomically: true, encoding: .utf8)
        let sup = track(DaemonSupervisor(ports: [freeHighPort(preferred: 57190)]))
        sup.processExecutablePath = { _ in exe ?? ssg }
        sup.launchdJobState = { launchd }
        sup.processCmdlineOf = { _ in cmdline }
        sup.processStartMsOf = { _ in successorStartMs }
        if backdatePidFile {
            try FileManager.default.setAttributes(
                [.modificationDate: Date(timeIntervalSince1970: 0)], ofItemAtPath: pidPath)
        }
        let h = DaemonHandles(
            dashboardPort: 1, adopted: false, daemonPID: recorded.processIdentifier, servePID: nil)
        sup.setHandles(h, daemon: recorded, serve: nil, governedRoot: sandbox.home)
        sup.spawnedDaemonSsgPath = ssg
        sup.spawnedDaemonStartMs = spawnedStartMs
        return HandoffStage(sup: sup, recorded: recorded, successor: successor, ssg: ssg)
    }

    func testStopTerminatesHandoffSuccessorWithOurBinary() throws {
        let s = try stageHandoff(recordedAlive: false)
        s.sup.stop()
        XCTAssertFalse(s.successor.isRunning, "the successor that runs our ssg must stop at quit")
    }

    func testStopKeepsPidFileDaemonWithAnotherBinary() throws {
        let s = try stageHandoff(recordedAlive: false, exe: "/bin/sleep")
        s.sup.stop()
        XCTAssertTrue(s.successor.isRunning, "a daemon with another binary path is not ours")
    }

    func testStopKeepsSuccessorThatIsTheLaunchdJob() throws {
        let s = try stageHandoff(recordedAlive: false)
        s.sup.launchdJobState = { .pid(s.successor.processIdentifier) }
        s.sup.stop()
        XCTAssertTrue(s.successor.isRunning, "the launchd job pid is never stopped")
    }

    func testStopKeepsSuccessorWhenLaunchdIsUnreadable() throws {
        let s = try stageHandoff(recordedAlive: false, launchd: .unreadable)
        s.sup.stop()
        XCTAssertTrue(s.successor.isRunning, "launchd that cannot be read means keep")
    }

    func testStopTerminatesSuccessorWhenLaunchdJobIsAnotherPid() throws {
        let s = try stageHandoff(recordedAlive: false, launchd: .pid(1))
        s.sup.stop()
        XCTAssertFalse(s.successor.isRunning, "a launchd job with another pid does not protect the successor")
    }

    func testStopKeepsSuccessorWhenPidFileIsOlderThanTheProcess() throws {
        let s = try stageHandoff(recordedAlive: false, backdatePidFile: true)
        s.sup.stop()
        XCTAssertTrue(s.successor.isRunning, "a reused pid must not be signalled")
    }

    func testStopKeepsProcessThatIsNotAHandoffDaemon() throws {
        for cmd in ["/x/ssg hook eval", "/x/ssg daemon --ns=abc", "/x/other --handoff daemon"] {
            let s = try stageHandoff(recordedAlive: false, cmdline: cmd)
            s.sup.stop()
            XCTAssertTrue(s.successor.isRunning, "not an ssg daemon started with --handoff: \(cmd)")
        }
    }

    func testStopKeepsDaemonThatStartedBeforeOurs() throws {
        let s = try stageHandoff(recordedAlive: false, successorStartMs: 500)
        s.sup.stop()
        XCTAssertTrue(s.successor.isRunning, "a daemon that is older than the one we spawned is not its successor")
    }

    func testStopKeepsSuccessorWhenSpawnRecordIsMissing() throws {
        let s = try stageHandoff(recordedAlive: false, spawnedStartMs: nil)
        s.sup.stop()
        XCTAssertTrue(s.successor.isRunning, "no spawn start time means no successor lookup")
    }

    func testStopDoesNotSignalTheGoneRecordedPid() throws {
        let s = try stageHandoff(recordedAlive: false)
        var signalled: [Int32] = []
        s.sup.terminateDaemonObserver = { signalled.append($0) }
        let gone = s.recorded.processIdentifier
        s.sup.stop()
        XCTAssertEqual(signalled, [s.successor.processIdentifier])
        XCTAssertFalse(signalled.contains(gone), "a gone pid can be reused: never signal it")
    }

    func testParseLaunchdPrint() {
        typealias S = DaemonSupervisor
        XCTAssertEqual(
            S.parseLaunchdPrint(
                status: 0, stdout: "gui/501/com.sigmashake.daemon = {\n\tstate = running\n\tpid = 9313\n}\n",
                stderr: "", spawnError: nil), .pid(9313))
        XCTAssertEqual(
            S.parseLaunchdPrint(
                status: 0, stdout: "x = {\n\tstate = waiting\n\tsub = {\n\t\tpid = 1\n\t}\n}\n", stderr: "",
                spawnError: nil), .noPid)
        XCTAssertEqual(
            S.parseLaunchdPrint(
                status: 113, stdout: "",
                stderr:
                    "Bad request.\nCould not find service \"com.sigmashake.daemon\" in domain for user gui: 501\n",
                spawnError: nil), .noPid)
        XCTAssertEqual(S.parseLaunchdPrint(status: -1, stdout: "", stderr: "", spawnError: "ENOENT"), .unreadable)
        XCTAssertEqual(S.parseLaunchdPrint(status: 1, stdout: "", stderr: "denied", spawnError: nil), .unreadable)
    }

    func testStopWithRecordedDaemonAliveKeepsTodaysPath() throws {
        let s = try stageHandoff(recordedAlive: true)
        s.sup.stop()
        XCTAssertFalse(s.recorded.isRunning, "the recorded daemon is stopped as before")
        XCTAssertTrue(s.successor.isRunning, "no successor lookup while the recorded pid is alive")
    }

    func testReapStaleCohortUnknownBuildKeepsOldBehavior() async throws {
        let cases: [(name: String, unix: Int64?, filePid: Int32?, shell: Int64)] = [
            ("shell unknown", 2000, nil, 0),
            ("no build file", nil, nil, 1000),
            ("pid mismatch", 2000, 1, 1000),
        ]
        for c in cases {
            let d = try stageBuildDaemon(unix: c.unix, filePid: c.filePid)
            let sup = track(DaemonSupervisor(ports: [freeHighPort(preferred: 57180)]))
            sup.reapStaleCohort([], shellCommitUnix: c.shell)
            let died = await waitUntil(4) { !d.victim.isRunning }
            XCTAssertTrue(died, "unknown build (\(c.name)) keeps the old rule: the daemon is terminated")
            try? FileManager.default.removeItem(atPath: WorkspaceNS.daemonSocketPath() + ".build")
        }
    }
}
