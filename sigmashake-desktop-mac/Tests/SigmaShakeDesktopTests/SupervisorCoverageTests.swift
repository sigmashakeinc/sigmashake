import Darwin
import Foundation
import XCTest

@testable import SigmaShakeDesktop

@MainActor
final class SupervisorCoverageTests: SSDTestCase {
    private var supervisors: [DaemonSupervisor] = []
    private var servers: [LocalHTTPServer] = []
    private var victims: [Process] = []

    override func tearDown() {
        for sup in supervisors { sup.stop() }
        for srv in servers { srv.stop() }
        for v in victims where v.isRunning { v.terminate() }
        supervisors.removeAll()
        servers.removeAll()
        victims.removeAll()
        usleep(250_000)
        super.tearDown()
    }

    @discardableResult private func track(_ sup: DaemonSupervisor) -> DaemonSupervisor {
        supervisors.append(sup)
        return sup
    }
    @discardableResult private func track(_ srv: LocalHTTPServer) -> LocalHTTPServer {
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

    private func serveServer(port: Int = 0, apiHealthBody: String) throws -> LocalHTTPServer {
        try XCTUnwrap(
            LocalHTTPServer(port: port) { _, path in
                if path.hasPrefix("/healthz") { return (401, "unauthorized") }
                if path.hasPrefix("/api/health") { return (200, apiHealthBody) }
                return (200, "{}")
            })
    }

    func testProbeMemoryGuardHealthParsesFullObject() throws {
        let body = """
            {"version":"1.0.0",
             "memoryGuard":{"protectionEnabled":true,"status":"protected",
             "protectedFileCount":4,"driftOpenCount":3,"driftCriticalOpen":2,
             "lastEventAt":1717000000001}}
            """
        let server = track(try serveServer(apiHealthBody: body))
        let sup = track(DaemonSupervisor(ports: [server.port]))
        let s = sup.probeMemoryGuardHealth(port: server.port, timeoutMs: 3000)
        XCTAssertTrue(s.present, "a memoryGuard object must mark present")
        XCTAssertTrue(s.enabled)
        XCTAssertEqual(s.status, "protected")
        XCTAssertEqual(s.protectedFileCount, 4)
        XCTAssertEqual(s.driftOpenCount, 3)
        XCTAssertEqual(s.driftCriticalOpen, 2)
        XCTAssertEqual(s.lastEventAt, 1_717_000_000_001)
        XCTAssertTrue(s.isTamper)
    }

    func testProbeMemoryGuardHealthEmptyObjectDefaults() throws {
        let server = track(try serveServer(apiHealthBody: "{\"memoryGuard\":{}}"))
        let sup = track(DaemonSupervisor(ports: [server.port]))
        let s = sup.probeMemoryGuardHealth(port: server.port, timeoutMs: 3000)
        XCTAssertTrue(s.present, "an (empty) memoryGuard object still marks present:true")
        XCTAssertFalse(s.enabled)
        XCTAssertEqual(s.status, "")
        XCTAssertEqual(s.protectedFileCount, 0)
        XCTAssertEqual(s.driftOpenCount, 0)
        XCTAssertEqual(s.driftCriticalOpen, 0)
        XCTAssertEqual(s.lastEventAt, 0)
        XCTAssertFalse(s.isTamper, "present:true with enabled:false is never tamper")
    }

    func testProbeMemoryGuardHealthTamperStatusDerivesTamper() throws {
        let body = """
            {"memoryGuard":{"protectionEnabled":true,"status":"tamper",
             "protectedFileCount":1,"driftOpenCount":0,"driftCriticalOpen":0,"lastEventAt":1}}
            """
        let server = track(try serveServer(apiHealthBody: body))
        let sup = track(DaemonSupervisor(ports: [server.port]))
        let s = sup.probeMemoryGuardHealth(port: server.port, timeoutMs: 3000)
        XCTAssertTrue(s.present)
        XCTAssertTrue(s.enabled)
        XCTAssertEqual(s.status, "tamper")
        XCTAssertTrue(s.isTamper)
    }

    func testProbeMemoryGuardHealthOlderDaemonNoObjectIsUnknown() throws {
        let server = track(try serveServer(apiHealthBody: "{\"version\":\"0.29.250\"}"))
        let sup = track(DaemonSupervisor(ports: [server.port]))
        let s = sup.probeMemoryGuardHealth(port: server.port, timeoutMs: 3000)
        XCTAssertFalse(s.present, "no memoryGuard object ⇒ present:false")
        XCTAssertFalse(s.enabled)
        XCTAssertEqual(s.status, "")
        XCTAssertFalse(s.isTamper)
    }

    func testProbeMemoryGuardHealthNon2xxIsUnknown() throws {
        let server = track(try XCTUnwrap(LocalHTTPServer(port: 0) { _, _ in (503, "down") }))
        let sup = track(DaemonSupervisor(ports: [server.port]))
        let s = sup.probeMemoryGuardHealth(port: server.port, timeoutMs: 1500)
        XCTAssertFalse(s.present)
        XCTAssertFalse(s.enabled)
        XCTAssertEqual(s.status, "")
    }

    func testProbeMemoryGuardHealthTransportFailureIsUnknown() {
        let port = freeHighPort(preferred: 58110)
        let sup = track(DaemonSupervisor(ports: [port]))
        let s = sup.probeMemoryGuardHealth(port: port, timeoutMs: 400)
        XCTAssertFalse(s.present, "a dead port must read as unknown, not protected")
        XCTAssertFalse(s.enabled)
    }

    func testProbeServeReadsVersionAndPid() throws {
        let server = track(try serveServer(apiHealthBody: "{\"version\":\"4.5.6\",\"pid\":4242}"))
        let sup = track(DaemonSupervisor(ports: [server.port]))
        let info = sup.probeServe(server.port, timeoutMs: 2000)
        XCTAssertNotNil(info)
        XCTAssertEqual(info?.version, "4.5.6")
        XCTAssertEqual(info?.pid, 4242)
    }

    func testProbeServeVersionOnlyPidAbsent() throws {
        let server = track(try serveServer(apiHealthBody: "{\"version\":\"9.0.0\"}"))
        let sup = track(DaemonSupervisor(ports: [server.port]))
        let info = sup.probeServe(server.port, timeoutMs: 2000)
        XCTAssertNotNil(info, "a 2xx /api/health is a successful probe even with no pid")
        XCTAssertEqual(info?.version, "9.0.0")
        XCTAssertNil(info?.pid, "absent pid coerces to nil")
    }

    func testProbeServeNon2xxIsNil() throws {
        let server = track(try XCTUnwrap(LocalHTTPServer(port: 0) { _, _ in (500, "x") }))
        let sup = track(DaemonSupervisor(ports: [server.port]))
        XCTAssertNil(
            sup.probeServe(server.port, timeoutMs: 1500),
            "a non-2xx /api/health is not a usable serve probe")
    }

    func testProbeServeTransportFailureIsNil() {
        let port = freeHighPort(preferred: 58120)
        let sup = track(DaemonSupervisor(ports: [port]))
        XCTAssertNil(sup.probeServe(port, timeoutMs: 400))
    }

    func testBundledSsgVersionParsesPlainVersion() {
        let path = FakeSsg.install(in: sandbox, version: "12.34.56")
        let sup = track(DaemonSupervisor(ports: [freeHighPort(preferred: 58130)]))
        XCTAssertEqual(sup.bundledSsgVersion(path), "12.34.56")
    }

    func testBundledSsgVersionParsesSuffixedVersion() {
        let path = FakeSsg.install(in: sandbox, version: "1.2.3-canary.3")
        let sup = track(DaemonSupervisor(ports: [freeHighPort(preferred: 58140)]))
        XCTAssertEqual(sup.bundledSsgVersion(path), "1.2.3-canary.3")
    }

    func testBundledSsgVersionNilWhenNoVersionInOutput() {
        let path = sandbox.makeFakeExecutable(
            "bin/noversion", body: "#!/bin/sh\necho 'no semver here'\n")
        let sup = track(DaemonSupervisor(ports: [freeHighPort(preferred: 58150)]))
        XCTAssertNil(
            sup.bundledSsgVersion(path),
            "output with no x.y.z token must yield nil (start() then can't adopt)")
    }

    func testBundledSsgVersionNilWhenBinaryExitsNonZero() {
        let path = sandbox.makeFakeExecutable(
            "bin/failver", body: "#!/bin/sh\necho 'boom' 1>&2\nexit 3\n")
        let sup = track(DaemonSupervisor(ports: [freeHighPort(preferred: 58160)]))
        XCTAssertNil(sup.bundledSsgVersion(path), "a non-zero exit must yield nil")
    }

    func testBundledSsgVersionNilWhenStdoutEmpty() {
        let path = sandbox.makeFakeExecutable(
            "bin/emptyver", body: "#!/bin/sh\nexit 0\n")
        let sup = track(DaemonSupervisor(ports: [freeHighPort(preferred: 58170)]))
        XCTAssertNil(sup.bundledSsgVersion(path), "empty stdout must yield nil")
    }

    func testTerminateServeKillsByRawPidWhenNoHandle() throws {
        let victim = Process()
        victim.executableURL = URL(fileURLWithPath: "/bin/sleep")
        victim.arguments = ["60"]
        try victim.run()
        victims.append(victim)
        let pid = victim.processIdentifier
        XCTAssertTrue(victim.isRunning)

        let sup = track(DaemonSupervisor(ports: [freeHighPort(preferred: 58180)]))
        sup.terminateServe(pid: pid, handle: nil)

        victim.waitUntilExit()
        XCTAssertFalse(victim.isRunning)
        XCTAssertEqual(
            victim.terminationReason, .uncaughtSignal,
            "an adopted serve must be terminated by signal on quit")
    }

    func testTerminateServeUsesLiveHandleWhenWeSpawnedIt() throws {
        let victim = Process()
        victim.executableURL = URL(fileURLWithPath: "/bin/sleep")
        victim.arguments = ["60"]
        try victim.run()
        victims.append(victim)

        let sup = track(DaemonSupervisor(ports: [freeHighPort(preferred: 58190)]))
        sup.terminateServe(pid: victim.processIdentifier, handle: victim)

        victim.waitUntilExit()
        XCTAssertFalse(victim.isRunning)
    }

    func testTerminateServeNoOpForAlreadyDeadPid() {
        let sup = track(DaemonSupervisor(ports: [freeHighPort(preferred: 58200)]))
        sup.terminateServe(pid: 999_005, handle: nil)
        XCTAssertNotEqual(kill(999_005, 0), 0, "the dead pid stays dead")
    }

    func testStaleUnreapableDetailForDaemon() {
        let sup = track(DaemonSupervisor(ports: [freeHighPort(preferred: 58210)]))
        let detail = sup.staleUnreapableDetail(
            which: "daemon", pid: 4321, reapDetail: "PID=4321 is alive but not signalable")
        XCTAssertTrue(detail.contains("ssg daemon process running"))
        XCTAssertTrue(detail.contains("sudo kill -9 4321"))
        XCTAssertTrue(detail.contains("PID=4321 is alive but not signalable"))
        XCTAssertTrue(detail.contains("clears the stale socket itself"))
        XCTAssertFalse(detail.contains("rm -f ~/.sigmashake/servd.pid"))
        XCTAssertTrue(detail.contains("relaunch SigmaShake Desktop"))
    }

    func testStaleUnreapableDetailForServe() {
        let sup = track(DaemonSupervisor(ports: [freeHighPort(preferred: 58220)]))
        let detail = sup.staleUnreapableDetail(
            which: "serve", pid: 8765, reapDetail: "serve PID=8765 not signalable")
        XCTAssertTrue(detail.contains("ssg serve process running"))
        XCTAssertTrue(detail.contains("sudo kill -9 8765"))
        XCTAssertTrue(detail.contains("rm -f ~/.sigmashake/servd.pid"))
        XCTAssertFalse(detail.contains("clears the stale socket itself"))
    }

    func testStaleUnreapableDetailNilPidRendersPlaceholder() {
        let sup = track(DaemonSupervisor(ports: [freeHighPort(preferred: 58230)]))
        let detail = sup.staleUnreapableDetail(which: "daemon", pid: nil, reapDetail: "x")
        XCTAssertTrue(detail.contains("sudo kill -9 <pid>"))
    }

    func testReapStaleCohortDeadPidsTakeCouldNotReapBranchAndClearServdPid() {
        let servd = sandbox.write("servd.pid", "999000")
        XCTAssertTrue(FileManager.default.fileExists(atPath: servd))

        let sup = track(DaemonSupervisor(ports: [freeHighPort(preferred: 58240)]))
        sup.reapStaleCohort([999_000, 999_001])

        XCTAssertFalse(
            FileManager.default.fileExists(atPath: servd),
            "reapStaleCohort must unlink servd.pid even when every SIGTERM no-ops")
    }

    func testReapStaleCohortTearsDownPairedDeadDaemonPidAndSocket() {
        let sock = WorkspaceNS.daemonSocketPath()
        let pidPath = WorkspaceNS.daemonPidPath()
        let runDir = (sock as NSString).deletingLastPathComponent
        try? FileManager.default.createDirectory(atPath: runDir, withIntermediateDirectories: true)
        makeDaemonRunDirs(sock: sock, pid: pidPath)
        FileManager.default.createFile(atPath: sock, contents: Data())
        try? "999002".write(toFile: pidPath, atomically: true, encoding: .utf8)

        let sup = track(DaemonSupervisor(ports: [freeHighPort(preferred: 58250)]))
        sup.reapStaleCohort([999_000])

        XCTAssertFalse(
            FileManager.default.fileExists(atPath: sock),
            "the paired daemon socket must be unlinked")
        XCTAssertFalse(
            FileManager.default.fileExists(atPath: pidPath),
            "the paired daemon pidfile must be unlinked")
    }

    func testReapStaleCohortEmptyListStillClearsServdPid() {
        let servd = sandbox.write("servd.pid", "999003")
        let sup = track(DaemonSupervisor(ports: [freeHighPort(preferred: 58260)]))
        sup.reapStaleCohort([])
        XCTAssertFalse(FileManager.default.fileExists(atPath: servd))
    }

    func testOffMASAdoptDoesNotCaptureServePid() throws {
        XCTAssertFalse(SsgPath.isMAS, "sandbox leaves MAS_BUILD unset")
        FakeSsg.install(in: sandbox, version: "5.5.5")
        let port = freeHighPort(preferred: 58280)
        let server = track(
            try serveServer(port: port, apiHealthBody: "{\"version\":\"5.5.5\",\"pid\":999000}"))

        let sup = track(DaemonSupervisor(ports: [port]))
        let h = try sup.start()
        XCTAssertTrue(h.adopted)
        XCTAssertNil(h.servePID, "off-MAS adopt captures no serve PID")
        XCTAssertNil(h.daemonPID, "off-MAS adopt captures no daemon PID")

        sup.stop()
        XCTAssertFalse(
            DaemonSupervisor.isPortBindable(port),
            "off-MAS stop() must leave the adopted foreign serve running")
        server.stop()
    }
}
