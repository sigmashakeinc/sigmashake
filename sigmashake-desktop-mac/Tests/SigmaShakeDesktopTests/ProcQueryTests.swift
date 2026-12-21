import Darwin
import Foundation
import XCTest

@testable import SigmaShakeDesktop

final class ProcQueryTests: SSDTestCase {
    private let deadPID: Int32 = 990_123

    func testSignalableZeroIsNoSuch() {
        XCTAssertEqual(ProcQuery.signalable(0), .noSuch)
    }

    func testSignalableNegativeIsNoSuch() {
        XCTAssertEqual(ProcQuery.signalable(-1), .noSuch)
        XCTAssertEqual(ProcQuery.signalable(-99_999), .noSuch)
    }

    func testSignalableSelfIsAlive() {
        XCTAssertEqual(ProcQuery.signalable(getpid()), .alive)
    }

    func testSignalableUnusedLargePIDIsDead() {
        XCTAssertEqual(ProcQuery.signalable(deadPID), .dead)
    }

    func testSignalableNeverReturnsUnsignalableForOwnAndUnused() {
        XCTAssertNotEqual(ProcQuery.signalable(getpid()), .unsignalable)
        XCTAssertNotEqual(ProcQuery.signalable(deadPID), .unsignalable)
    }

    func testLivenessCasesAreDistinct() {
        let all: [ProcQuery.Liveness] = [.alive, .dead, .unsignalable, .noSuch]
        for (i, a) in all.enumerated() {
            for (j, b) in all.enumerated() {
                if i == j {
                    XCTAssertEqual(a, b)
                } else {
                    XCTAssertNotEqual(a, b)
                }
            }
        }
    }

    func testProcessCmdlineZeroIsNil() {
        XCTAssertNil(ProcQuery.processCmdline(0))
    }

    func testProcessCmdlineNegativeIsNil() {
        XCTAssertNil(ProcQuery.processCmdline(-1))
        XCTAssertNil(ProcQuery.processCmdline(-12_345))
    }

    func testProcessCmdlineSelfIsNonEmpty() {
        let cmd = ProcQuery.processCmdline(getpid())
        XCTAssertNotNil(cmd)
        let unwrapped = try? XCTUnwrap(cmd)
        XCTAssertFalse((unwrapped ?? "").isEmpty)
    }

    func testProcessCmdlineSelfContainsExecutablePath() throws {
        let cmd = try XCTUnwrap(ProcQuery.processCmdline(getpid()))
        let exePath = ProcessInfo.processInfo.arguments.first ?? ""
        let exeName = (exePath as NSString).lastPathComponent
        if !exeName.isEmpty {
            XCTAssertTrue(
                cmd.contains(exeName) || cmd.contains(exePath),
                "cmdline \(cmd) should reference \(exeName) / \(exePath)")
        }
    }

    func testProcessCmdlineSelfIsTrimmed() throws {
        let cmd = try XCTUnwrap(ProcQuery.processCmdline(getpid()))
        XCTAssertEqual(cmd, cmd.trimmingCharacters(in: .whitespacesAndNewlines))
    }

    func testProcessCmdlineUnusedLargePIDIsNil() {
        XCTAssertNil(ProcQuery.processCmdline(deadPID))
    }

    func testProcessCwdZeroIsNil() {
        XCTAssertNil(ProcQuery.processCwd(0))
    }

    func testProcessCwdNegativeIsNil() {
        XCTAssertNil(ProcQuery.processCwd(-1))
        XCTAssertNil(ProcQuery.processCwd(-12_345))
    }

    func testProcessCwdSelfMatchesFileManager() throws {
        let cwd = try XCTUnwrap(ProcQuery.processCwd(getpid()))
        XCTAssertEqual(
            (cwd as NSString).standardizingPath,
            (FileManager.default.currentDirectoryPath as NSString).standardizingPath)
    }

    func testProcessCwdUnusedLargePIDIsNil() {
        XCTAssertNil(ProcQuery.processCwd(deadPID))
    }

    func testProcessStartTimeZeroIsNil() {
        XCTAssertNil(ProcQuery.processStartTime(0))
    }

    func testProcessStartTimeNegativeIsNil() {
        XCTAssertNil(ProcQuery.processStartTime(-1))
        XCTAssertNil(ProcQuery.processStartTime(-777))
    }

    func testProcessStartTimeSelfIsPositive() throws {
        let start = try XCTUnwrap(ProcQuery.processStartTime(getpid()))
        XCTAssertGreaterThan(start, 0)
    }

    func testProcessStartTimeSelfIsBeforeNowAndAfterEpoch() throws {
        let start = try XCTUnwrap(ProcQuery.processStartTime(getpid()))
        let nowMs = Date().timeIntervalSince1970 * 1000
        XCTAssertLessThanOrEqual(start, nowMs + 5_000)
        XCTAssertGreaterThan(start, 1_500_000_000_000)
    }

    func testProcessStartTimeUnusedLargePIDIsNil() {
        XCTAssertNil(ProcQuery.processStartTime(deadPID))
    }

    func testPidFileHolderReusedNonexistentPathIsFalse() {
        let missing = sandbox.path("does-not-exist/servd.pid")
        XCTAssertFalse(ProcQuery.pidFileHolderReused(missing, getpid()))
    }

    func testPidFileHolderReusedNonexistentPathWithDeadPIDIsFalse() {
        let missing = sandbox.path("nope.pid")
        XCTAssertFalse(ProcQuery.pidFileHolderReused(missing, deadPID))
    }

    func testPidFileHolderReusedFreshFileSelfPIDIsFalse() {
        let pidFile = sandbox.write("servd.pid", String(getpid()))
        XCTAssertFalse(ProcQuery.pidFileHolderReused(pidFile, getpid()))
    }

    func testPidFileHolderReusedExistingFileButUnreadableStartTimeIsFalse() {
        let pidFile = sandbox.write("evald.pid", String(deadPID))
        XCTAssertFalse(ProcQuery.pidFileHolderReused(pidFile, deadPID))
    }

    func testPidFileHolderReusedOldFileSelfPIDStillFalse() throws {
        let pidFile = sandbox.write("servd.pid", String(getpid()))
        try FileManager.default.setAttributes(
            [.modificationDate: Date()], ofItemAtPath: pidFile)
        XCTAssertFalse(ProcQuery.pidFileHolderReused(pidFile, getpid()))
    }

    func testPidFileHolderReusedFutureMtimeSelfPIDIsFalse() throws {
        let pidFile = sandbox.write("servd.pid", String(getpid()))
        try FileManager.default.setAttributes(
            [.modificationDate: Date().addingTimeInterval(86_400)],
            ofItemAtPath: pidFile)
        XCTAssertFalse(ProcQuery.pidFileHolderReused(pidFile, getpid()))
    }

    func testPidFileHolderReusedNonPositivePIDIsFalse() {
        let pidFile = sandbox.write("servd.pid", "0")
        XCTAssertFalse(ProcQuery.pidFileHolderReused(pidFile, 0))
        XCTAssertFalse(ProcQuery.pidFileHolderReused(pidFile, -5))
    }
}
