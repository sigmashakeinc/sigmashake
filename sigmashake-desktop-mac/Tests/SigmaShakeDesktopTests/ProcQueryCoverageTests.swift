import Darwin
import Foundation
import XCTest

@testable import SigmaShakeDesktop

final class ProcQueryCoverageTests: SSDTestCase {
    func testPidFileHolderReusedTrueWhenHolderStartedAfterFile() throws {
        let pidFile = sandbox.write("servd.pid", String(getpid()))
        try FileManager.default.setAttributes(
            [.modificationDate: Date(timeIntervalSince1970: 0)], ofItemAtPath: pidFile)

        let startMs = try XCTUnwrap(ProcQuery.processStartTime(getpid()))
        XCTAssertGreaterThan(startMs, 0)

        XCTAssertTrue(
            ProcQuery.pidFileHolderReused(pidFile, getpid()),
            "a holder that started long after the pidfile was written is reuse → true")
    }

    func testPidFileHolderReusedFalseAtSkewBoundary() throws {
        let pidFile = sandbox.write("servd.pid", String(getpid()))
        try FileManager.default.setAttributes(
            [.modificationDate: Date()], ofItemAtPath: pidFile)
        XCTAssertFalse(
            ProcQuery.pidFileHolderReused(pidFile, getpid()),
            "a fresh mtime at/after our start time must NOT read as reuse")
    }
}
