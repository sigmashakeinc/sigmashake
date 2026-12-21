import Darwin
import Foundation
import XCTest

@testable import SigmaShakeDesktop

@MainActor
final class SupervisorCoverage3Tests: SSDTestCase {
    private var supervisors: [DaemonSupervisor] = []
    private var victims: [Process] = []

    override func tearDown() {
        for sup in supervisors { sup.stop() }
        for v in victims where v.isRunning { v.terminate() }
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

    private func stageDaemonSocket(anchor: String? = nil) -> (sock: String, pid: String) {
        let hash = WorkspaceNS.workspaceHash(anchor: anchor)
        let sock = WorkspaceNS.daemonSocketPath(hash)
        let pidPath = WorkspaceNS.daemonPidPath(hash)
        try? FileManager.default.createDirectory(
            atPath: (sock as NSString).deletingLastPathComponent, withIntermediateDirectories: true)
        makeDaemonRunDirs(sock: sock, pid: pidPath)
        FileManager.default.createFile(atPath: sock, contents: Data())
        return (sock, pidPath)
    }

    func testStartSpawnFailsWhenInterpreterMissingRunThrows() throws {
        let stub = sandbox.path("bin/ssg")
        try? FileManager.default.createDirectory(
            atPath: (stub as NSString).deletingLastPathComponent, withIntermediateDirectories: true)
        let badInterp = sandbox.path("no/such/interp")
        try "#!\(badInterp)\necho unreachable\n".write(toFile: stub, atomically: true, encoding: .utf8)
        try FileManager.default.setAttributes([.posixPermissions: 0o755], ofItemAtPath: stub)
        setenv("SSG_BIN", stub, 1)
        defer { unsetenv("SSG_BIN") }

        let pre = SpawnDiagnostics.preflight(stub)
        XCTAssertTrue(pre.ok, "the shebang stub must pass preflight so run() is what fails")
        XCTAssertEqual(pre.looksExecutable, true)
        XCTAssertFalse(
            FileManager.default.fileExists(atPath: badInterp),
            "precondition: the interpreter must be absent so execve fails")

        let sup = track(DaemonSupervisor(ports: [freeHighPort(preferred: 56110)]))
        XCTAssertThrowsError(try sup.start()) { error in
            guard let e = error as? SupervisorError else {
                return XCTFail("expected SupervisorError, got \(error)")
            }
            XCTAssertEqual(e.kind, .spawnFailed, "a run()-throw must surface as .spawnFailed")
            XCTAssertEqual(e.stage, .daemonSpawnFailed)
            XCTAssertFalse(e.detail.isEmpty, "the formatted run-error detail must be non-empty")
        }
        XCTAssertNil(sup.handles, "a failed daemon spawn leaves handles unset")
    }

    func testReapStaleDaemonUnsignalablePidIsBlocked() throws {
        try XCTSkipIf(getuid() == 0, "root can signal pid 1 — kill(1,0) would not return EPERM")
        XCTAssertEqual(ProcQuery.signalable(1), .unsignalable, "pid 1 must be EPERM for a non-root runner")

        let staged = stageDaemonSocket()
        try "1".write(toFile: staged.pid, atomically: true, encoding: .utf8)

        let sup = track(DaemonSupervisor(ports: [freeHighPort(preferred: 56120)]))
        let r = sup.reapStaleDaemon()
        XCTAssertEqual(r.status, .blocked, "an unsignalable, not-reused daemon PID must be .blocked")
        XCTAssertEqual(r.pid, 1)
        XCTAssertTrue(r.detail.contains("not signalable"))
        XCTAssertTrue(
            FileManager.default.fileExists(atPath: staged.sock),
            ".blocked must leave the socket in place (process presumed live)")
    }

    func testReapStaleDaemonUnsignalableButReusedIsCleanedDead() throws {
        try XCTSkipIf(getuid() == 0, "root can signal pid 1")
        XCTAssertEqual(ProcQuery.signalable(1), .unsignalable)

        let staged = stageDaemonSocket()
        try "1".write(toFile: staged.pid, atomically: true, encoding: .utf8)
        try FileManager.default.setAttributes(
            [.modificationDate: Date(timeIntervalSince1970: 0)], ofItemAtPath: staged.pid)

        let sup = track(DaemonSupervisor(ports: [freeHighPort(preferred: 56130)]))
        let r = sup.reapStaleDaemon()
        XCTAssertEqual(r.status, .cleanedDead, "an unsignalable but REUSED pidfile must be reaped")
        XCTAssertEqual(r.pid, 1)
        XCTAssertTrue(r.detail.contains("unsignalable holder newer than pidfile"))
        XCTAssertFalse(FileManager.default.fileExists(atPath: staged.sock), "reused → socket unlinked")
        XCTAssertFalse(FileManager.default.fileExists(atPath: staged.pid), "reused → pidfile unlinked")
    }

    func testReapStaleServeUnsignalablePidIsBlocked() throws {
        try XCTSkipIf(getuid() == 0, "root can signal pid 1")
        XCTAssertEqual(ProcQuery.signalable(1), .unsignalable)
        sandbox.write("servd.pid", "1")

        let sup = track(DaemonSupervisor(ports: [freeHighPort(preferred: 56140)]))
        let r = sup.reapStaleServe()
        XCTAssertEqual(r.status, .blocked, "an unsignalable, not-reused serve PID must be .blocked")
        XCTAssertEqual(r.pid, 1)
        XCTAssertTrue(r.detail.contains("not signalable"))
    }

    func testReapStaleServeUnsignalableButReusedIsCleanedDead() throws {
        try XCTSkipIf(getuid() == 0, "root can signal pid 1")
        XCTAssertEqual(ProcQuery.signalable(1), .unsignalable)
        let pidPath = sandbox.write("servd.pid", "1")
        try FileManager.default.setAttributes(
            [.modificationDate: Date(timeIntervalSince1970: 0)], ofItemAtPath: pidPath)

        let sup = track(DaemonSupervisor(ports: [freeHighPort(preferred: 56150)]))
        let r = sup.reapStaleServe()
        XCTAssertEqual(r.status, .cleanedDead, "an unsignalable but REUSED servd.pid must be reaped")
        XCTAssertEqual(r.pid, 1)
        XCTAssertTrue(r.detail.contains("unsignalable holder newer than pidfile"))
        XCTAssertFalse(
            FileManager.default.fileExists(atPath: pidPath), "reused → servd.pid unlinked")
    }

    func testStartThrowsStaleUnreapableForBlockedDaemon() throws {
        try XCTSkipIf(getuid() == 0, "root can signal pid 1")
        XCTAssertEqual(ProcQuery.signalable(1), .unsignalable)
        FakeSsg.install(in: sandbox, version: "7.7.7")
        let staged = stageDaemonSocket(anchor: Paths.homeDir())
        try "1".write(toFile: staged.pid, atomically: true, encoding: .utf8)

        let sup = track(DaemonSupervisor(ports: [freeHighPort(preferred: 56160)]))
        XCTAssertThrowsError(try sup.start()) { error in
            guard let e = error as? SupervisorError else {
                return XCTFail("expected SupervisorError, got \(error)")
            }
            XCTAssertEqual(e.kind, .staleUnreapable, "a .blocked daemon reap must throw .staleUnreapable")
            XCTAssertEqual(e.stage, .daemonFailed)
            XCTAssertTrue(e.detail.contains("ssg daemon process running"))
            XCTAssertTrue(e.detail.contains("sudo kill -9 1"))
        }
        XCTAssertNil(sup.handles)
    }

    func testStartThrowsStaleUnreapableForBlockedServe() throws {
        try XCTSkipIf(getuid() == 0, "root can signal pid 1")
        XCTAssertEqual(ProcQuery.signalable(1), .unsignalable)
        FakeSsg.install(in: sandbox, version: "8.8.8")
        sandbox.write("servd.pid", "1")

        let sup = track(DaemonSupervisor(ports: [freeHighPort(preferred: 56170)]))
        XCTAssertThrowsError(try sup.start()) { error in
            guard let e = error as? SupervisorError else {
                return XCTFail("expected SupervisorError, got \(error)")
            }
            XCTAssertEqual(e.kind, .staleUnreapable, "a .blocked serve reap must throw .staleUnreapable")
            XCTAssertEqual(e.stage, .daemonFailed)
            XCTAssertTrue(e.detail.contains("ssg serve process running"))
            XCTAssertTrue(e.detail.contains("rm -f ~/.sigmashake/servd.pid"))
        }
        XCTAssertNil(sup.handles)
    }

    func testTerminateDaemonWithExitedHandleSignalsNothing() throws {
        let p = Process()
        p.executableURL = URL(fileURLWithPath: "/bin/echo")
        p.arguments = ["done"]
        try p.run()
        victims.append(p)
        p.waitUntilExit()
        XCTAssertFalse(p.isRunning)
        let pid = p.processIdentifier

        let sup = track(DaemonSupervisor(ports: [freeHighPort(preferred: 56180)]))
        sup.terminateDaemon(pid: pid, handle: p)
        XCTAssertNotEqual(kill(pid, 0), 0, "the reaped echo pid stays dead")
    }

    func testTerminateServeWithExitedHandleSignalsNothing() throws {
        let p = Process()
        p.executableURL = URL(fileURLWithPath: "/bin/echo")
        p.arguments = ["done"]
        try p.run()
        victims.append(p)
        p.waitUntilExit()
        XCTAssertFalse(p.isRunning)
        let pid = p.processIdentifier

        let sup = track(DaemonSupervisor(ports: [freeHighPort(preferred: 56190)]))
        sup.terminateServe(pid: pid, handle: p)
        XCTAssertNotEqual(kill(pid, 0), 0)
    }

    func testTerminateDaemonReapedRealPidEarlyReturnGone() throws {
        let p = Process()
        p.executableURL = URL(fileURLWithPath: "/bin/echo")
        p.arguments = ["x"]
        try p.run()
        victims.append(p)
        p.waitUntilExit()
        let pid = p.processIdentifier
        XCTAssertNotEqual(kill(pid, 0), 0, "precondition: the echo pid is already dead")

        let sup = track(DaemonSupervisor(ports: [freeHighPort(preferred: 56200)]))
        sup.terminateDaemon(pid: pid, handle: nil)
        XCTAssertNotEqual(kill(pid, 0), 0)
    }
}
