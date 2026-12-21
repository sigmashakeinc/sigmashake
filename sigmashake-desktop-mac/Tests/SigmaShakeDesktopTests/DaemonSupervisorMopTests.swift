import Darwin
import Foundation
import XCTest

@testable import SigmaShakeDesktop

@MainActor
final class DaemonSupervisorMopTests: SSDTestCase {
    private var supervisors: [DaemonSupervisor] = []
    private var servers: [LocalHTTPServer] = []

    override func tearDown() {
        for sup in supervisors { sup.stop() }
        for srv in servers { srv.stop() }
        supervisors.removeAll()
        servers.removeAll()
        usleep(250_000)
        super.tearDown()
    }

    @discardableResult
    private func track(_ sup: DaemonSupervisor) -> DaemonSupervisor {
        supervisors.append(sup)
        return sup
    }

    @discardableResult
    private func track(_ srv: LocalHTTPServer) -> LocalHTTPServer {
        servers.append(srv)
        return srv
    }

    private func freeHighPort(preferred: Int) -> Int { kernelAssignedPort() }

    func testStartSpawnFailsForEmptySsgStub() throws {
        let stub = sandbox.path("bin/ssg")
        try? FileManager.default.createDirectory(
            atPath: (stub as NSString).deletingLastPathComponent,
            withIntermediateDirectories: true)
        FileManager.default.createFile(atPath: stub, contents: Data())
        try? FileManager.default.setAttributes([.posixPermissions: 0o755], ofItemAtPath: stub)
        setenv("SSG_BIN", stub, 1)
        defer { unsetenv("SSG_BIN") }

        let sup = track(DaemonSupervisor(ports: [freeHighPort(preferred: 59710)]))
        XCTAssertThrowsError(try sup.start()) { error in
            guard let e = error as? SupervisorError else {
                return XCTFail("expected SupervisorError, got \(error)")
            }
            XCTAssertEqual(e.kind, .spawnFailed, "an empty ssg stub must fail the daemon spawn")
            XCTAssertEqual(e.stage, .daemonSpawnFailed)
            XCTAssertTrue(
                e.detail.contains(stub),
                "spawn-failed detail should name the offending path; got: \(e.detail)")
            XCTAssertFalse(e.detail.isEmpty)
        }
        XCTAssertNil(sup.handles, "a failed daemon spawn must leave handles unset")
    }

    func testStartSpawnFailsForNonExecutableSsg() throws {
        let stub = sandbox.path("bin/ssg")
        try? FileManager.default.createDirectory(
            atPath: (stub as NSString).deletingLastPathComponent,
            withIntermediateDirectories: true)
        try? "#!/bin/sh\nexit 0\n".write(toFile: stub, atomically: true, encoding: .utf8)
        try? FileManager.default.setAttributes([.posixPermissions: 0o644], ofItemAtPath: stub)
        setenv("SSG_BIN", stub, 1)
        defer { unsetenv("SSG_BIN") }
        XCTAssertFalse(
            FileManager.default.isExecutableFile(atPath: stub),
            "precondition: the stub must NOT be executable")

        let sup = track(DaemonSupervisor(ports: [freeHighPort(preferred: 59720)]))
        XCTAssertThrowsError(try sup.start()) { error in
            guard let e = error as? SupervisorError else {
                return XCTFail("expected SupervisorError, got \(error)")
            }
            XCTAssertEqual(e.kind, .spawnFailed)
            XCTAssertEqual(e.stage, .daemonSpawnFailed)
            XCTAssertFalse(e.detail.isEmpty)
        }
        XCTAssertNil(sup.handles)
    }

    func testStartSpawnFailsWhenSsgPathIsDirectory() throws {
        let dir = sandbox.path("bin/ssg")
        try? FileManager.default.createDirectory(atPath: dir, withIntermediateDirectories: true)
        var isDir: ObjCBool = false
        XCTAssertTrue(
            FileManager.default.fileExists(atPath: dir, isDirectory: &isDir) && isDir.boolValue,
            "precondition: ssg path must be a directory")
        setenv("SSG_BIN", dir, 1)
        defer { unsetenv("SSG_BIN") }

        let sup = track(DaemonSupervisor(ports: [freeHighPort(preferred: 59730)]))
        XCTAssertThrowsError(try sup.start()) { error in
            guard let e = error as? SupervisorError else {
                return XCTFail("expected SupervisorError, got \(error)")
            }
            XCTAssertEqual(e.kind, .spawnFailed)
            XCTAssertEqual(e.stage, .daemonSpawnFailed)
        }
        XCTAssertNil(sup.handles)
    }

    func testProbeConfigGuardHealthParsesFullObject() throws {
        let body = """
            {"version":"1.2.3","updateAvailable":true,"latestVersion":"1.3.0",
             "configGuard":{"protectionEnabled":true,"status":"protected",
             "protectedFileCount":7,"driftOpenCount":2,"driftCriticalOpen":1,
             "lastEventAt":1717000000000}}
            """
        let server = try XCTUnwrap(
            LocalHTTPServer { _, path in
                path.hasPrefix("/api/health") ? (200, body) : (200, "{}")
            })
        track(server)

        let sup = track(DaemonSupervisor(ports: [server.port]))
        let s = sup.probeConfigGuardHealth(port: server.port, timeoutMs: 3000)
        XCTAssertTrue(s.present, "a configGuard object must mark the snapshot present")
        XCTAssertTrue(s.enabled)
        XCTAssertEqual(s.status, "protected")
        XCTAssertEqual(s.protectedFileCount, 7)
        XCTAssertEqual(s.driftOpenCount, 2)
        XCTAssertEqual(s.driftCriticalOpen, 1)
        XCTAssertEqual(s.lastEventAt, 1_717_000_000_000)
        XCTAssertEqual(s.ssgVersion, "1.2.3")
        XCTAssertTrue(s.ssgUpdateAvailable)
        XCTAssertEqual(s.ssgLatestVersion, "1.3.0")
        XCTAssertTrue(s.isTamper, "enabled + driftCriticalOpen>0 must derive tamper")
    }

    func testProbeConfigGuardHealthOlderDaemonNoConfigGuardKeepsUpdateFields() throws {
        let body = """
            {"version":"0.29.200","updateAvailable":true,"latestVersion":"0.29.201"}
            """
        let server = try XCTUnwrap(
            LocalHTTPServer { _, path in
                path.hasPrefix("/api/health") ? (200, body) : (200, "{}")
            })
        track(server)

        let sup = track(DaemonSupervisor(ports: [server.port]))
        let s = sup.probeConfigGuardHealth(port: server.port, timeoutMs: 3000)
        XCTAssertFalse(s.present, "no configGuard object ⇒ present:false (unknown/grey)")
        XCTAssertFalse(s.enabled)
        XCTAssertEqual(s.status, "")
        XCTAssertEqual(s.ssgVersion, "0.29.200")
        XCTAssertTrue(s.ssgUpdateAvailable)
        XCTAssertEqual(s.ssgLatestVersion, "0.29.201")
        XCTAssertFalse(s.isTamper, "present:false can never be tamper")
    }

    func testProbeConfigGuardHealthNon2xxIsUnknown() throws {
        let server = try XCTUnwrap(LocalHTTPServer { _, _ in (500, "boom") })
        track(server)

        let sup = track(DaemonSupervisor(ports: [server.port]))
        let s = sup.probeConfigGuardHealth(port: server.port, timeoutMs: 1500)
        XCTAssertFalse(s.present)
        XCTAssertFalse(s.enabled)
        XCTAssertEqual(s.ssgVersion, "")
        XCTAssertFalse(s.ssgUpdateAvailable)
    }

    func testProbeConfigGuardHealthTransportFailureIsUnknown() {
        let port = freeHighPort(preferred: 59740)
        let sup = track(DaemonSupervisor(ports: [port]))
        let s = sup.probeConfigGuardHealth(port: port, timeoutMs: 400)
        XCTAssertFalse(s.present, "a dead port must read as unknown, not protected")
        XCTAssertFalse(s.enabled)
        XCTAssertEqual(s.status, "")
    }

    func testProbeSsgUpdateReportsAvailableUpdate() throws {
        let body = """
            {"version":"2.0.0","updateAvailable":true,"latestVersion":"2.1.0"}
            """
        let server = try XCTUnwrap(
            LocalHTTPServer { _, path in
                path.hasPrefix("/api/health") ? (200, body) : (200, "{}")
            })
        track(server)

        let sup = track(DaemonSupervisor(ports: [server.port]))
        let r = sup.probeSsgUpdate(port: server.port, timeoutMs: 3000)
        XCTAssertTrue(r.available, "updateAvailable:true must surface as available")
        XCTAssertEqual(r.latest, "2.1.0")
    }

    func testProbeSsgUpdateAbsentFieldsReadAsNoUpdate() throws {
        let server = try XCTUnwrap(
            LocalHTTPServer { _, path in
                path.hasPrefix("/api/health") ? (200, "{\"version\":\"2.0.0\"}") : (200, "{}")
            })
        track(server)

        let sup = track(DaemonSupervisor(ports: [server.port]))
        let r = sup.probeSsgUpdate(port: server.port, timeoutMs: 3000)
        XCTAssertFalse(r.available)
        XCTAssertEqual(r.latest, "")
    }

    func testProbeSsgUpdateTransportFailureReadsAsNoUpdate() {
        let port = freeHighPort(preferred: 59750)
        let sup = track(DaemonSupervisor(ports: [port]))
        let r = sup.probeSsgUpdate(port: port, timeoutMs: 400)
        XCTAssertFalse(r.available)
        XCTAssertEqual(r.latest, "")
    }

    func testProbeConfigGuardHealthDefaultsMissingConfigGuardFields() throws {
        let server = try XCTUnwrap(
            LocalHTTPServer { _, path in
                path.hasPrefix("/api/health") ? (200, "{\"configGuard\":{}}") : (200, "{}")
            })
        track(server)

        let sup = track(DaemonSupervisor(ports: [server.port]))
        let s = sup.probeConfigGuardHealth(port: server.port, timeoutMs: 3000)
        XCTAssertTrue(s.present, "an (empty) configGuard object still marks present:true")
        XCTAssertFalse(s.enabled, "absent protectionEnabled defaults to false")
        XCTAssertEqual(s.status, "", "absent status defaults to empty")
        XCTAssertEqual(s.protectedFileCount, 0)
        XCTAssertEqual(s.driftOpenCount, 0)
        XCTAssertEqual(s.driftCriticalOpen, 0)
        XCTAssertEqual(s.lastEventAt, 0)
        XCTAssertFalse(s.isTamper, "enabled:false ⇒ never tamper even when present")
    }

    func testProbeConfigGuardHealthTamperStatusStringDerivesTamper() throws {
        let body = """
            {"configGuard":{"protectionEnabled":true,"status":"tamper",
             "protectedFileCount":1,"driftOpenCount":0,"driftCriticalOpen":0,"lastEventAt":1}}
            """
        let server = try XCTUnwrap(
            LocalHTTPServer { _, path in
                path.hasPrefix("/api/health") ? (200, body) : (200, "{}")
            })
        track(server)

        let sup = track(DaemonSupervisor(ports: [server.port]))
        let s = sup.probeConfigGuardHealth(port: server.port, timeoutMs: 3000)
        XCTAssertTrue(s.present)
        XCTAssertTrue(s.enabled)
        XCTAssertEqual(s.status, "tamper")
        XCTAssertTrue(s.isTamper, "status==tamper derives the tamper state")
    }

    func testReapStaleServeEmptyFileTreatedAsAbsent() {
        sandbox.write("servd.pid", "")
        let sup = track(DaemonSupervisor(ports: [freeHighPort(preferred: 59780)]))
        let r = sup.reapStaleServe()
        XCTAssertEqual(r.status, .absent)
        XCTAssertNil(r.pid)
    }

    func testReapStaleServeNegativePidTreatedAsAbsent() {
        sandbox.write("servd.pid", "-5")
        let sup = track(DaemonSupervisor(ports: [freeHighPort(preferred: 59790)]))
        XCTAssertEqual(sup.reapStaleServe().status, .absent)
    }

    func testReapStaleServeTrimsWhitespacePaddedPidAndClassifiesLive() {
        let pid = getpid()
        let path = sandbox.write("servd.pid", "  \(pid)\n")
        let sup = track(DaemonSupervisor(ports: [freeHighPort(preferred: 59800)]))
        let r = sup.reapStaleServe()
        XCTAssertEqual(r.status, .live)
        XCTAssertEqual(r.pid, pid)
        XCTAssertTrue(
            FileManager.default.fileExists(atPath: path),
            ".live must NOT unlink the live pidfile")
    }

    func testAdoptDoesNotSpawnDaemonOrTouchRuntime() throws {
        FakeSsg.install(in: sandbox, version: "6.6.6")
        let server = try XCTUnwrap(
            LocalHTTPServer { _, path in
                if path.hasPrefix("/healthz") { return (401, "unauthorized") }
                if path.hasPrefix("/api/health") { return (200, "{\"version\":\"6.6.6\",\"pid\":999000}") }
                return (200, "{}")
            })
        track(server)

        let sup = track(DaemonSupervisor(ports: [server.port]))
        let h = try sup.start()
        XCTAssertTrue(h.adopted)
        XCTAssertNil(h.daemonPID)
        XCTAssertNil(h.servePID)
        XCTAssertEqual(h.dashboardPort, server.port)
        XCTAssertEqual(sup.handles?.dashboardPort, server.port)

        sup.stop()
        XCTAssertNil(sup.handles)
        XCTAssertFalse(
            DaemonSupervisor.isPortBindable(server.port),
            "adopted serve survives stop()")
    }

    func testTerminateDaemonNoOpForAlreadyDeadPid() {
        let sup = track(DaemonSupervisor(ports: [freeHighPort(preferred: 59810)]))
        sup.terminateDaemon(pid: 999_004, handle: nil)
        XCTAssertNotEqual(kill(999_004, 0), 0, "the dead pid stays dead")
    }

    func testReapResultBlockedShapeAndStatusEquality() {
        let blocked = DaemonSupervisor.ReapResult(status: .blocked, pid: 12345, detail: "x")
        XCTAssertEqual(blocked.status, .blocked)
        XCTAssertNotEqual(blocked.status, .live)
        XCTAssertEqual(blocked.pid, 12345)
        XCTAssertEqual(blocked.detail, "x")
        let all: [DaemonSupervisor.ReapStatus] = [.cleanedOrphan, .cleanedDead, .live, .blocked, .absent]
        for (i, a) in all.enumerated() {
            for (j, b) in all.enumerated() where i != j {
                XCTAssertNotEqual(a, b)
            }
        }
    }

    func testProbeConfigGuardHealthAttentionStatusIsPresentNotTamper() throws {
        let body = """
            {"configGuard":{"protectionEnabled":true,"status":"attention",
             "protectedFileCount":3,"driftOpenCount":4,"driftCriticalOpen":0,"lastEventAt":0}}
            """
        let server = try XCTUnwrap(
            LocalHTTPServer { _, path in
                path.hasPrefix("/api/health") ? (200, body) : (200, "{}")
            })
        track(server)

        let sup = track(DaemonSupervisor(ports: [server.port]))
        let s = sup.probeConfigGuardHealth(port: server.port, timeoutMs: 3000)
        XCTAssertTrue(s.present)
        XCTAssertTrue(s.enabled)
        XCTAssertEqual(s.status, "attention")
        XCTAssertEqual(s.driftOpenCount, 4)
        XCTAssertEqual(s.driftCriticalOpen, 0)
        XCTAssertFalse(s.isTamper, "attention with no critical drift is not tamper")
        XCTAssertEqual(s.ssgVersion, "")
        XCTAssertFalse(s.ssgUpdateAvailable)
    }
}
