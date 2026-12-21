import Darwin
import Foundation
import XCTest

@testable import SigmaShakeDesktop

final class ServeLivenessProbeTests: SSDTestCase {
    private func refusedPort() throws -> Int {
        let server = try XCTUnwrap(LocalHTTPServer { _, _ in (200, "{}") })
        let port = server.port
        server.stop()
        return port
    }

    private func deadPID() throws -> Int32 {
        let child = Process()
        child.executableURL = URL(fileURLWithPath: "/usr/bin/true")
        try child.run()
        child.waitUntilExit()
        return child.processIdentifier
    }

    func testAListeningPortIsAccepting() throws {
        let server = try XCTUnwrap(LocalHTTPServer { _, _ in (200, "{}") })
        defer { server.stop() }
        XCTAssertEqual(ServeLivenessProbe.tcpConnect(port: server.port, timeoutMs: 500), .portAccepting)
        XCTAssertEqual(ServeLivenessProbe.probe(port: server.port, servePID: nil), .portAccepting)
        XCTAssertFalse(ServeLivenessProbe.probe(port: server.port, servePID: nil).provesGone)
    }

    func testAClosedPortIsRefusedAndProvesTheServeGone() throws {
        let port = try refusedPort()
        XCTAssertEqual(ServeLivenessProbe.tcpConnect(port: port, timeoutMs: 500), .portRefused)
        XCTAssertTrue(ServeLivenessProbe.probe(port: port, servePID: getpid()).provesGone, "a live pid does not hide a refused port")
    }

    func testAPortOutsideTheRangeIsUndetermined() {
        XCTAssertEqual(ServeLivenessProbe.tcpConnect(port: 0, timeoutMs: 100), .undetermined)
        XCTAssertEqual(ServeLivenessProbe.tcpConnect(port: 65536, timeoutMs: 100), .undetermined)
        XCTAssertEqual(ServeLivenessProbe.tcpConnect(port: -1, timeoutMs: 100), .undetermined)
        XCTAssertFalse(ServeLivenessProbe.tcpConnect(port: 0, timeoutMs: 100).provesGone)
    }

    func testADeadPidIsProvenGoneBeforeAnyConnect() throws {
        let pid = try deadPID()
        XCTAssertFalse(ServeLivenessProbe.pidIsAlive(pid))
        let server = try XCTUnwrap(LocalHTTPServer { _, _ in (200, "{}") })
        defer { server.stop() }
        XCTAssertEqual(
            ServeLivenessProbe.probe(port: server.port, servePID: pid), .pidDead,
            "the dead pid answers first, also when the port accepts")
        XCTAssertTrue(server.requests.isEmpty)
    }

    func testAPidThatTheProcessCannotSignalStillExists() {
        XCTAssertTrue(ServeLivenessProbe.pidIsAlive(getpid()))
        XCTAssertTrue(ServeLivenessProbe.pidIsAlive(1), "launchd exists: EPERM is not ESRCH")
    }

    func testAnUnknownOrInvalidPidFallsBackToTheConnect() throws {
        let port = try refusedPort()
        XCTAssertEqual(ServeLivenessProbe.probe(port: port, servePID: nil), .portRefused)
        XCTAssertEqual(ServeLivenessProbe.probe(port: port, servePID: 0), .portRefused)
        XCTAssertEqual(ServeLivenessProbe.probe(port: port, servePID: -5), .portRefused)
    }
}
