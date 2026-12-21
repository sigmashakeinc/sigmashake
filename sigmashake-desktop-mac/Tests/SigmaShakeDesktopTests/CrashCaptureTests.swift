import Darwin
import Foundation
import XCTest

@testable import SigmaShakeDesktop

final class CrashCaptureTests: SSDTestCase {
    override func tearDown() {
        CrashCapture.uninstall()
        signal(SIGUSR2, SIG_DFL)
        super.tearDown()
    }

    private func readLog(_ path: String) -> String {
        (try? String(contentsOfFile: path, encoding: .utf8)) ?? ""
    }

    func testTheExceptionRecordHasTheNameTheReasonAndTheStack() {
        let now = Date(timeIntervalSince1970: 1_800_000_000)
        let text = CrashCapture.exceptionRecord(
            name: "NSInvalidArgumentException", reason: "bad selector", stack: ["frame a", "frame b"], now: now)
        let stamp = ISO8601DateFormatter().string(from: now)
        XCTAssertEqual(
            text,
            """
            [\(stamp)] [crash] uncaught exception NSInvalidArgumentException: bad selector
            [\(stamp)] [crash]   0 frame a
            [\(stamp)] [crash]   1 frame b

            """)
    }

    func testTheReasonNeverHoldsACredential() {
        let text = CrashCapture.exceptionRecord(
            name: "E", reason: "request failed: https://127.0.0.1:5599/?token=SECRET-VALUE", stack: [])
        XCTAssertFalse(text.contains("SECRET-VALUE"), text)
        XCTAssertTrue(text.contains("token=[redacted]"), text)
    }

    func testAMissingReasonAndAHugeStackStayBounded() {
        let text = CrashCapture.exceptionRecord(name: "E", reason: nil, stack: (0..<500).map { "f\($0)" })
        XCTAssertTrue(text.contains("(no reason)"))
        XCTAssertEqual(text.split(separator: "\n").count, 1 + 64, "the stack is cut at 64 entries")
    }

    func testInstallArmsTheExceptionHandlerAndWritesRecordsToTheLog() throws {
        let path = sandbox.path("crash/desktop.log")
        let before = NSGetUncaughtExceptionHandler()
        XCTAssertTrue(CrashCapture.install(logPath: path, signals: [SIGUSR2], sendAgain: false))
        XCTAssertNotNil(NSGetUncaughtExceptionHandler())
        CrashCapture.recordException(NSException(name: .invalidArgumentException, reason: "boom", userInfo: nil))
        let text = readLog(path)
        XCTAssertTrue(text.contains("uncaught exception NSInvalidArgumentException: boom"), text)
        CrashCapture.uninstall()
        XCTAssertEqual(NSGetUncaughtExceptionHandler() == nil, before == nil, "the old handler is back")
    }

    func testInstallIsIdempotent() {
        let path = sandbox.path("desktop.log")
        XCTAssertTrue(CrashCapture.install(logPath: path, signals: [SIGUSR2], sendAgain: false))
        XCTAssertTrue(CrashCapture.install(logPath: sandbox.path("other.log"), signals: [SIGUSR2], sendAgain: false))
        CrashCapture.append("once\n")
        XCTAssertTrue(readLog(path).contains("once"), "the first install owns the descriptor")
        XCTAssertFalse(FileManager.default.fileExists(atPath: sandbox.path("other.log")))
    }

    func testInstallFailsQuietlyWhenTheLogCannotBeOpened() {
        XCTAssertFalse(CrashCapture.install(logPath: "/dev/null/nope/desktop.log", signals: [SIGUSR2], sendAgain: false))
        XCTAssertFalse(CrashCapture.append("x"), "nothing is armed")
    }

    func testTheDefaultLogIsTodaysDesktopLog() {
        XCTAssertTrue(CrashCapture.install(signals: [SIGUSR2], sendAgain: false))
        CrashCapture.append("default log line\n")
        XCTAssertTrue(readLog(Log.todayLogPath()).contains("default log line"))
    }

    func testTheFatalSignalListIsTheListOfBrokenProcesses() {
        XCTAssertEqual(
            Set(CrashCapture.fatalSignals), [SIGSEGV, SIGBUS, SIGILL, SIGABRT, SIGFPE, SIGTRAP])
    }

    func testUninstallWithNothingArmedDoesNothing() {
        CrashCapture.uninstall()
        CrashCapture.uninstall()
    }

    func testASignalWritesARecordWithThePidAndAStack() {
        let path = sandbox.path("signal.log")
        XCTAssertTrue(CrashCapture.install(logPath: path, signals: [SIGUSR2], sendAgain: false))
        raise(SIGUSR2)
        let text = readLog(path)
        XCTAssertTrue(text.contains("[crash] fatal signal \(SIGUSR2) pid=\(getpid()) epoch="), text)
        let epoch = text.components(separatedBy: "epoch=").dropFirst().first?
            .prefix(while: { $0.isNumber }).description ?? ""
        XCTAssertLessThanOrEqual(abs((Double(epoch) ?? 0) - Date().timeIntervalSince1970), 60, text)
        XCTAssertTrue(text.contains("CrashCapture"), "the stack names the handler: \(text)")
    }

    func testTheKnownSignalsAreNamed() {
        let path = sandbox.path("names.log")
        XCTAssertTrue(CrashCapture.install(logPath: path, signals: [SIGUSR2], sendAgain: false))
        for (number, name) in [
            (SIGSEGV, "SIGSEGV"), (SIGBUS, "SIGBUS"), (SIGILL, "SIGILL"), (SIGABRT, "SIGABRT"),
            (SIGFPE, "SIGFPE"), (SIGTRAP, "SIGTRAP"),
        ] {
            CrashCapture.writeSignalRecord(number)
            XCTAssertTrue(readLog(path).contains("fatal signal \(number) (\(name))"), name)
        }
    }

    func testTheHandlerPutsBackTheOldActionAndSendsTheSignalAgain() {
        signal(SIGUSR2, SIG_IGN)
        let path = sandbox.path("again.log")
        XCTAssertTrue(CrashCapture.install(logPath: path, signals: [SIGUSR2]))
        raise(SIGUSR2)
        XCTAssertEqual(readLog(path).components(separatedBy: "[crash] fatal signal").count - 1, 1)
        raise(SIGUSR2)
        XCTAssertEqual(readLog(path).components(separatedBy: "[crash] fatal signal").count - 1, 1)
    }

    func testWriteSignalRecordWithNothingArmedWritesNothing() {
        CrashCapture.writeSignalRecord(SIGSEGV)
    }
}
