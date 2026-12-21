import Darwin
import Foundation
import XCTest

@testable import SigmaShakeDesktop

final class DaemonSupervisorFloorTests: SSDTestCase {
    private var child: Process?
    private var savedSock: String?
    private var savedPid: String?

    override func setUpWithError() throws {
        try super.setUpWithError()
        savedSock = getenv("SSG_DAEMON_SOCKET").map { String(cString: $0) }
        savedPid = getenv("SSG_DAEMON_PID").map { String(cString: $0) }
    }

    override func tearDown() {
        child?.terminate()
        child = nil
        if let s = savedSock { setenv("SSG_DAEMON_SOCKET", s, 1) } else { unsetenv("SSG_DAEMON_SOCKET") }
        if let s = savedPid { setenv("SSG_DAEMON_PID", s, 1) } else { unsetenv("SSG_DAEMON_PID") }
        super.tearDown()
    }

    func testAPidLabelShowsTheNumberOrAQuestionMark() {
        XCTAssertEqual(DaemonSupervisor.pidLabel(4242), "4242")
        XCTAssertEqual(DaemonSupervisor.pidLabel(nil), "?")
    }

    func testAMarkerWithNoStateGetsTheUnknownStateText() {
        let sup = DaemonSupervisor(ports: [59401])
        let result = DaemonSupervisor.LifecycleReadResult(
            state: nil, legacyNormal: false, failClosed: false, detail: "no state")
        let text = sup.lifecycleBlockedDetail(result)
        XCTAssertTrue(text.contains("state UNKNOWN"), text)
        XCTAssertTrue(text.contains("unexpected state"), text)
    }

    func testTheStrictProbeReturnsTheRawStatusOfHealthz() throws {
        let server = try XCTUnwrap(LocalHTTPServer { _, path in path == "/healthz" ? (200, "ok") : (404, "") })
        defer { server.stop() }
        let sup = DaemonSupervisor(ports: [server.port])
        XCTAssertEqual(sup.probeDashboardHealthz(port: server.port, timeoutMs: 2000), 200)
    }

    func testTheStrictProbeKeepsA401AsA401() throws {
        let server = try XCTUnwrap(LocalHTTPServer { _, _ in (401, "auth") })
        defer { server.stop() }
        let sup = DaemonSupervisor(ports: [server.port])
        XCTAssertEqual(sup.probeDashboardHealthz(port: server.port, timeoutMs: 2000), 401)
    }

    func testTheStrictProbeOfAClosedPortIsNil() throws {
        let server = try XCTUnwrap(LocalHTTPServer { _, _ in (200, "") })
        let port = server.port
        server.stop()
        let sup = DaemonSupervisor(ports: [port])
        XCTAssertNil(sup.probeDashboardHealthz(port: port, timeoutMs: 500))
    }

    func testTheDefaultProcessSeamsReadThisProcess() {
        let sup = DaemonSupervisor(ports: [59402])
        let me = getpid()
        XCTAssertNotNil(sup.processCmdlineOf(me))
        XCTAssertGreaterThan(sup.processStartMsOf(me) ?? 0, 0)
    }

    func testTheDefaultLaunchdReadMatchesTheStaticRead() {
        let sup = DaemonSupervisor(ports: [59403])
        XCTAssertEqual(sup.launchdJobState(), DaemonSupervisor.readLaunchdJob())
    }

    private func spawnFakeDaemon() throws -> Int32 {
        let script = sandbox.makeFakeExecutable("bin/ssg", body: "#!/bin/sh\nsleep 30\n")
        let p = Process()
        p.executableURL = URL(fileURLWithPath: script)
        p.arguments = ["daemon"]
        p.standardInput = FileHandle.nullDevice
        try p.run()
        child = p
        let pid = p.processIdentifier
        let deadline = Date().addingTimeInterval(3)
        while Date() < deadline {
            if let cmd = ProcQuery.processCmdline(pid), WorkspaceNS.isSsgDaemonCmdline(cmd) { return pid }
            usleep(20_000)
        }
        throw XCTSkip("the fake daemon command line never appeared")
    }

    private func pointTheDaemonFilesAtTheSandbox() -> (sock: String, pidFile: String) {
        let sock = sandbox.path("run/evald.sock")
        let pidFile = sandbox.path("run/evald.pid")
        try? FileManager.default.createDirectory(
            atPath: sandbox.path("run"), withIntermediateDirectories: true)
        setenv("SSG_DAEMON_SOCKET", sock, 1)
        setenv("SSG_DAEMON_PID", pidFile, 1)
        return (sock, pidFile)
    }

    func testAnAbsentSocketKeepsThePidFileOfALiveDaemonHolder() throws {
        let files = pointTheDaemonFilesAtTheSandbox()
        let pid = try spawnFakeDaemon()
        try "\(pid)\n".write(toFile: files.pidFile, atomically: true, encoding: .utf8)
        try FileManager.default.setAttributes(
            [.modificationDate: Date().addingTimeInterval(30)], ofItemAtPath: files.pidFile)
        let result = DaemonSupervisor(ports: [59404]).reapStaleDaemon()
        XCTAssertEqual(result.status, .absent)
        XCTAssertTrue(
            FileManager.default.fileExists(atPath: files.pidFile),
            "a daemon between the pid write and the bind is alive: its pid file stays")
    }

    func testAnAbsentSocketRemovesThePidFileOfAReusedPid() throws {
        let files = pointTheDaemonFilesAtTheSandbox()
        try "\(getpid())\n".write(toFile: files.pidFile, atomically: true, encoding: .utf8)
        try FileManager.default.setAttributes(
            [.modificationDate: Date().addingTimeInterval(30)], ofItemAtPath: files.pidFile)
        let result = DaemonSupervisor(ports: [59405]).reapStaleDaemon()
        XCTAssertEqual(result.status, .absent)
        XCTAssertFalse(FileManager.default.fileExists(atPath: files.pidFile))
    }
}
