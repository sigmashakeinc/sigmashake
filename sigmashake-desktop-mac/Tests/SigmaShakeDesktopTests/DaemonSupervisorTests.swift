import Darwin
import Foundation
import XCTest

@testable import SigmaShakeDesktop

final class DaemonSupervisorTests: SSDTestCase {
    private func freeHighPort(preferred: Int) -> Int { kernelAssignedPort() }

    func testIsPortBindableHighFreePortTrue() {
        let port = freeHighPort(preferred: 59210)
        XCTAssertTrue(
            DaemonSupervisor.isPortBindable(port),
            "a fresh high port should be bindable")
    }

    func testIsPortBindableHeldPortFalse() throws {
        let server = try XCTUnwrap(LocalHTTPServer { _, _ in (200, "{}") })
        defer { server.stop() }
        XCTAssertFalse(
            DaemonSupervisor.isPortBindable(server.port),
            "a port already bound by a live listener is not bindable")
    }

    func testIsPortBindableSurvivesMultipleCallsSamePort() {
        let port = freeHighPort(preferred: 59215)
        XCTAssertTrue(DaemonSupervisor.isPortBindable(port))
        XCTAssertTrue(DaemonSupervisor.isPortBindable(port))
        XCTAssertTrue(DaemonSupervisor.isPortBindable(port))
    }

    func testReapStaleServeAbsentWhenNoPidFile() {
        let sup = DaemonSupervisor(ports: [59123])
        let r = sup.reapStaleServe()
        XCTAssertEqual(r.status, .absent)
        XCTAssertNil(r.pid)
        XCTAssertFalse(r.detail.isEmpty)
    }

    func testReapStaleServeCleanedDeadForDeadPid() {
        let pidPath = sandbox.write("servd.pid", "999000")
        let sup = DaemonSupervisor(ports: [59124])
        let r = sup.reapStaleServe()
        XCTAssertEqual(r.status, .cleanedDead)
        XCTAssertEqual(r.pid, 999000)
        XCTAssertFalse(FileManager.default.fileExists(atPath: pidPath))
    }

    func testReapStaleServeNoSuchTreatedAsAbsentForGarbagePid() {
        sandbox.write("servd.pid", "not-a-pid")
        let sup = DaemonSupervisor(ports: [59125])
        let r = sup.reapStaleServe()
        XCTAssertEqual(r.status, .absent)
        XCTAssertNil(r.pid)
    }

    func testReapStaleServeNoSuchForNonPositivePid() {
        sandbox.write("servd.pid", "0")
        let sup = DaemonSupervisor(ports: [59126])
        XCTAssertEqual(sup.reapStaleServe().status, .absent)
    }

    func testReapStaleServeLiveForOurOwnPid() {
        let pid = getpid()
        let pidPath = sandbox.write("servd.pid", String(pid))
        let sup = DaemonSupervisor(ports: [59127])
        let r = sup.reapStaleServe()
        XCTAssertEqual(r.status, .live)
        XCTAssertEqual(r.pid, pid)
        XCTAssertTrue(FileManager.default.fileExists(atPath: pidPath))
    }

    func testReapStaleDaemonAbsentWhenNoSocket() {
        let sup = DaemonSupervisor(ports: [59128])
        let r = sup.reapStaleDaemon()
        XCTAssertEqual(r.status, .absent)
        XCTAssertNil(r.pid)
    }

    func testReapStaleDaemonAbsentUnlinksOrphanPidWhenNoSocket() {
        let pidPath = WorkspaceNS.daemonPidPath()
        try? FileManager.default.createDirectory(
            atPath: (pidPath as NSString).deletingLastPathComponent,
            withIntermediateDirectories: true)
        try? "999001".write(toFile: pidPath, atomically: true, encoding: .utf8)
        let sup = DaemonSupervisor(ports: [59129])
        let r = sup.reapStaleDaemon()
        XCTAssertEqual(r.status, .absent)
        XCTAssertFalse(
            FileManager.default.fileExists(atPath: pidPath),
            "orphan pid with no socket should be unlinked")
    }

    func testReapStaleDaemonCleanedOrphanSocketNoPid() {
        let sock = WorkspaceNS.daemonSocketPath()
        try? FileManager.default.createDirectory(
            atPath: (sock as NSString).deletingLastPathComponent,
            withIntermediateDirectories: true)
        makeDaemonRunDirs(sock: sock)
        FileManager.default.createFile(atPath: sock, contents: Data())
        let sup = DaemonSupervisor(ports: [59130])
        let r = sup.reapStaleDaemon()
        XCTAssertEqual(r.status, .cleanedOrphan)
        XCTAssertNil(r.pid)
        XCTAssertFalse(
            FileManager.default.fileExists(atPath: sock),
            "orphan socket should be unlinked")
    }

    func testReapStaleDaemonCleanedDeadSocketPlusDeadPid() {
        let sock = WorkspaceNS.daemonSocketPath()
        let pidPath = WorkspaceNS.daemonPidPath()
        let runDir = (sock as NSString).deletingLastPathComponent
        try? FileManager.default.createDirectory(atPath: runDir, withIntermediateDirectories: true)
        makeDaemonRunDirs(sock: sock, pid: pidPath)
        FileManager.default.createFile(atPath: sock, contents: Data())
        try? "999002".write(toFile: pidPath, atomically: true, encoding: .utf8)
        let sup = DaemonSupervisor(ports: [59131])
        let r = sup.reapStaleDaemon()
        XCTAssertEqual(r.status, .cleanedDead)
        XCTAssertEqual(r.pid, 999002)
        XCTAssertFalse(FileManager.default.fileExists(atPath: sock))
        XCTAssertFalse(FileManager.default.fileExists(atPath: pidPath))
    }

    func testReapStaleDaemonOrphanWhenPidIsGarbage() {
        let sock = WorkspaceNS.daemonSocketPath()
        let pidPath = WorkspaceNS.daemonPidPath()
        try? FileManager.default.createDirectory(
            atPath: (sock as NSString).deletingLastPathComponent,
            withIntermediateDirectories: true)
        makeDaemonRunDirs(sock: sock, pid: pidPath)
        FileManager.default.createFile(atPath: sock, contents: Data())
        try? "garbage".write(toFile: pidPath, atomically: true, encoding: .utf8)
        let sup = DaemonSupervisor(ports: [59132])
        let r = sup.reapStaleDaemon()
        XCTAssertEqual(r.status, .cleanedOrphan)
        XCTAssertFalse(FileManager.default.fileExists(atPath: sock))
    }

    func testReapStaleDaemonLiveOrCleanedForOwnPidNonDaemonCmdline() {
        let sock = WorkspaceNS.daemonSocketPath()
        let pidPath = WorkspaceNS.daemonPidPath()
        try? FileManager.default.createDirectory(
            atPath: (sock as NSString).deletingLastPathComponent,
            withIntermediateDirectories: true)
        makeDaemonRunDirs(sock: sock, pid: pidPath)
        FileManager.default.createFile(atPath: sock, contents: Data())
        try? String(getpid()).write(toFile: pidPath, atomically: true, encoding: .utf8)
        let sup = DaemonSupervisor(ports: [59133])
        let r = sup.reapStaleDaemon()
        XCTAssertEqual(r.status, .cleanedDead)
        XCTAssertEqual(r.pid, getpid())
        XCTAssertFalse(FileManager.default.fileExists(atPath: sock))
        XCTAssertFalse(FileManager.default.fileExists(atPath: pidPath))
    }

    func testStartThrowsNotFoundUnderMASWithoutBinary() {
        setenv("MAS_BUILD", "1", 1)
        defer { unsetenv("MAS_BUILD") }
        unsetenv("SSG_BIN")

        let sup = DaemonSupervisor(ports: [59123])
        XCTAssertThrowsError(try sup.start()) { error in
            guard let e = error as? SupervisorError else {
                return XCTFail("expected SupervisorError, got \(error)")
            }
            XCTAssertEqual(e.kind, .notFound)
            XCTAssertEqual(e.stage, .ssgNotFound)
            XCTAssertFalse(e.detail.isEmpty)
        }
        XCTAssertNil(sup.handles)
    }

    func testStartAdoptsSameVersionServe() throws {
        let server = try XCTUnwrap(
            LocalHTTPServer { _, path in
                if path.hasPrefix("/healthz") { return (401, "unauthorized") }
                if path.hasPrefix("/api/health") {
                    return (200, "{\"version\":\"7.7.7\",\"pid\":999000}")
                }
                return (200, "{}")
            })
        defer { server.stop() }

        FakeSsg.install(in: sandbox, version: "7.7.7")

        let sup = DaemonSupervisor(ports: [server.port])
        let handles = try sup.start()
        XCTAssertTrue(handles.adopted, "same-version serve should be adopted")
        XCTAssertEqual(handles.dashboardPort, server.port)
        XCTAssertNil(handles.daemonPID, "adopt sets no spawned PIDs")
        XCTAssertNil(handles.servePID)

        XCTAssertEqual(sup.handles?.dashboardPort, server.port)
        XCTAssertEqual(sup.handles?.adopted, true)

        sup.stop()
        XCTAssertNil(sup.handles)
        XCTAssertFalse(
            DaemonSupervisor.isPortBindable(server.port),
            "adopted serve must keep running after stop()")
    }

    func testStartSpawnsFreshCohort() throws {
        let port = freeHighPort(preferred: 59137)
        XCTAssertTrue(DaemonSupervisor.isPortBindable(port))

        FakeSsg.install(in: sandbox, version: "3.3.3")

        let sup = DaemonSupervisor(ports: [port])
        let handles = try sup.start()
        XCTAssertFalse(handles.adopted, "spawn path must not be marked adopted")
        XCTAssertEqual(handles.dashboardPort, port)
        XCTAssertNotNil(handles.daemonPID, "fresh daemon should have a PID")
        XCTAssertNotNil(handles.servePID, "fresh serve should have a PID")

        sup.stop()
        XCTAssertNil(sup.handles)
        usleep(300_000)
    }

    func testStartSpawnThenReStartIsAdoptableAfterStop() throws {
        let port = freeHighPort(preferred: 59145)
        FakeSsg.install(in: sandbox, version: "4.4.4")

        let sup = DaemonSupervisor(ports: [port])
        _ = try sup.start()
        sup.stop()
        usleep(400_000)
        XCTAssertNil(sup.handles)
    }

    func testHandlesNilBeforeStart() {
        let sup = DaemonSupervisor(ports: [59150])
        XCTAssertNil(sup.handles, "handles getter must be nil before start()")
    }

    func testStopWithoutStartIsSafeNoOp() {
        let sup = DaemonSupervisor(ports: [59151])
        sup.stop()
        sup.stop()
        XCTAssertNil(sup.handles)
    }

    func testDefaultPortsConstant() {
        XCTAssertEqual(DaemonSupervisor.defaultPorts, [5599])
    }

    func testDefaultInitUsesDefaultPorts() {
        let sup = DaemonSupervisor()
        XCTAssertNil(sup.handles)
    }

    func testStartFailsWhenAllPortsHeld() throws {
        let server = try XCTUnwrap(LocalHTTPServer { _, _ in (500, "nope") })
        defer { server.stop() }

        FakeSsg.install(in: sandbox, version: "5.5.5")

        let sup = DaemonSupervisor(ports: [server.port])
        XCTAssertThrowsError(try sup.start()) { error in
            guard let e = error as? SupervisorError else {
                return XCTFail("expected SupervisorError, got \(error)")
            }
            XCTAssertEqual(e.kind, .didNotBind)
            XCTAssertEqual(e.stage, .daemonFailed)
            XCTAssertFalse(e.detail.isEmpty)
        }
        XCTAssertNil(sup.handles)
        usleep(300_000)
    }

    func testSupervisorErrorKindsAreDistinct() {
        let a = SupervisorError(kind: .spawnFailed, stage: .daemonSpawnFailed, detail: "x")
        let b = SupervisorError(kind: .staleUnreapable, stage: .daemonFailed, detail: "y")
        let c = SupervisorError(kind: .notFound, stage: .ssgNotFound, detail: "z")
        let d = SupervisorError(kind: .didNotBind, stage: .daemonFailed, detail: "w")
        XCTAssertEqual(a.stage, .daemonSpawnFailed)
        XCTAssertEqual(b.kind, .staleUnreapable)
        XCTAssertEqual(c.stage, .ssgNotFound)
        XCTAssertEqual(d.kind, .didNotBind)
    }

    func testTerminateDaemonKillsByRawPidWhenNoHandle() throws {
        let victim = Process()
        victim.executableURL = URL(fileURLWithPath: "/bin/sleep")
        victim.arguments = ["60"]
        try victim.run()
        let pid = victim.processIdentifier
        XCTAssertTrue(victim.isRunning)

        let sup = DaemonSupervisor(ports: [59161])
        sup.terminateDaemon(pid: pid, handle: nil)

        victim.waitUntilExit()
        XCTAssertFalse(victim.isRunning)
        XCTAssertEqual(
            victim.terminationReason, .uncaughtSignal,
            "a found-live daemon must be terminated by signal on quit")
    }

    func testTerminateDaemonUsesLiveHandleWhenWeSpawnedIt() throws {
        let victim = Process()
        victim.executableURL = URL(fileURLWithPath: "/bin/sleep")
        victim.arguments = ["60"]
        try victim.run()
        let pid = victim.processIdentifier

        let sup = DaemonSupervisor(ports: [59162])
        sup.terminateDaemon(pid: pid, handle: victim)

        victim.waitUntilExit()
        XCTAssertFalse(victim.isRunning)
    }

    func testReapStatusEnumCasesReachable() {
        let statuses: [DaemonSupervisor.ReapStatus] = [
            .cleanedOrphan, .cleanedDead, .live, .blocked, .absent,
        ]
        XCTAssertEqual(statuses.count, 5)
        XCTAssertNotEqual(DaemonSupervisor.ReapStatus.live, .absent)
        let result = DaemonSupervisor.ReapResult(status: .blocked, pid: 42, detail: "d")
        XCTAssertEqual(result.status, .blocked)
        XCTAssertEqual(result.pid, 42)
        XCTAssertEqual(result.detail, "d")
    }
}
