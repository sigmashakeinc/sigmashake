import Foundation
import XCTest

@testable import SigmaShakeDesktop

final class LoggingAndUpdaterTests: SSDTestCase {

    @discardableResult
    private func waitUntil(
        timeout: TimeInterval = 2.0,
        _ predicate: () -> Bool
    ) -> Bool {
        let deadline = Date().addingTimeInterval(timeout)
        while Date() < deadline {
            if predicate() { return true }
            RunLoop.current.run(until: Date().addingTimeInterval(0.02))
        }
        return predicate()
    }

    private func readTodayLog() -> String {
        (try? String(contentsOfFile: Log.todayLogPath(), encoding: .utf8)) ?? ""
    }

    private func logContains(_ token: String) -> Bool {
        FileManager.default.fileExists(atPath: Log.todayLogPath())
            && readTodayLog().contains(token)
    }

    func testTodayLogPathShapeAndLocation() {
        let path = Log.todayLogPath()
        XCTAssertTrue(path.contains("desktop."), "path should contain desktop. prefix: \(path)")
        XCTAssertTrue(path.hasSuffix(".log"), "path should end in .log: \(path)")
        XCTAssertEqual((path as NSString).deletingLastPathComponent, sandbox.home)
        XCTAssertTrue(path.hasPrefix(sandbox.home), "path should be under sandbox home: \(path)")
    }

    func testTodayLogPathEmbedsTodaysDate() {
        let day = String(ISO8601DateFormatter().string(from: Date()).prefix(10))
        let path = Log.todayLogPath()
        XCTAssertTrue(
            path.contains("desktop.\(day).log"),
            "expected today's date \(day) in \(path)")
    }

    func testTodayLogPathIsStableAcrossCalls() {
        XCTAssertEqual(Log.todayLogPath(), Log.todayLogPath())
    }

    func testTodayLogPathFilenameComponent() {
        let name = (Log.todayLogPath() as NSString).lastPathComponent
        XCTAssertTrue(name.hasPrefix("desktop."))
        XCTAssertTrue(name.hasSuffix(".log"))
        XCTAssertEqual(name.count, "desktop.".count + 10 + ".log".count)
    }

    func testLineWritesTokenToTodayLog() {
        let token = "unique-token-\(UUID().uuidString)"
        Log.line("hello world \(token)")
        XCTAssertTrue(
            waitUntil { self.logContains(token) },
            "log file should exist and contain the token within timeout")
        XCTAssertTrue(FileManager.default.fileExists(atPath: Log.todayLogPath()))
    }

    func testLineCreatesHomeDirectoryIfMissing() throws {
        let nested = sandbox.path("logs-subdir/deeper")
        XCTAssertFalse(FileManager.default.fileExists(atPath: nested))
        setenv("SIGMASHAKE_HOME", nested, 1)
        defer { setenv("SIGMASHAKE_HOME", sandbox.home, 1) }

        let token = "mkdir-token-\(UUID().uuidString)"
        Log.line(token)
        XCTAssertTrue(
            waitUntil {
                FileManager.default.fileExists(atPath: Log.todayLogPath())
                    && self.readTodayLog().contains(token)
            })
        XCTAssertTrue(
            FileManager.default.fileExists(atPath: nested),
            "Log.line should have created the home directory")
    }

    func testLineWrapsMessageWithTimestampAndNewline() {
        let token = "wrapped-\(UUID().uuidString)"
        Log.line(token)
        XCTAssertTrue(waitUntil { self.logContains(token) })
        let contents = readTodayLog()
        XCTAssertTrue(
            contents.contains("[") && contents.contains("] \(token)"),
            "entry should be bracket-timestamped: \(contents)")
        XCTAssertTrue(contents.hasSuffix("\n"), "entry should end in a newline")
    }

    func testMultipleLinesAppendInOrder() {
        let a = "first-\(UUID().uuidString)"
        let b = "second-\(UUID().uuidString)"
        let c = "third-\(UUID().uuidString)"
        Log.line(a)
        Log.line(b)
        Log.line(c)
        XCTAssertTrue(
            waitUntil {
                let s = self.readTodayLog()
                return s.contains(a) && s.contains(b) && s.contains(c)
            }, "all three lines should be present")

        let contents = readTodayLog()
        guard let ia = contents.range(of: a),
            let ib = contents.range(of: b),
            let ic = contents.range(of: c)
        else {
            return XCTFail("missing lines in: \(contents)")
        }
        XCTAssertTrue(ia.lowerBound < ib.lowerBound)
        XCTAssertTrue(ib.lowerBound < ic.lowerBound)
        XCTAssertEqual(contents.filter { $0 == "\n" }.count, 3)
    }

    func testLineAppendsToExistingFileHandlePath() throws {
        let preamble = "preexisting-\(UUID().uuidString)\n"
        try preamble.write(toFile: Log.todayLogPath(), atomically: true, encoding: .utf8)

        let token = "appended-\(UUID().uuidString)"
        Log.line(token)
        XCTAssertTrue(waitUntil { self.readTodayLog().contains(token) })
        let contents = readTodayLog()
        XCTAssertTrue(
            contents.contains("preexisting-"),
            "pre-existing content must be preserved (append, not truncate)")
        XCTAssertTrue(contents.contains(token))
        XCTAssertTrue(
            contents.range(of: "preexisting-")!.lowerBound
                < contents.range(of: token)!.lowerBound)
    }

    func testLineHandlesEmptyMessage() {
        Log.line("")
        XCTAssertTrue(
            waitUntil {
                FileManager.default.fileExists(atPath: Log.todayLogPath())
                    && self.readTodayLog().contains("] \n")
            }, "empty message should still write a timestamped newline entry")
    }

    func testLineHandlesUnicodeMessage() {
        let token = "ユニコード-✓-\(UUID().uuidString)"
        Log.line(token)
        XCTAssertTrue(
            waitUntil { self.logContains(token) },
            "utf8-encodable unicode should round-trip into the log")
    }

    func testLineWritesUnderSandboxHome() {
        let token = "under-home-\(UUID().uuidString)"
        Log.line(token)
        XCTAssertTrue(waitUntil { self.logContains(token) })
        XCTAssertTrue(
            Log.todayLogPath().hasPrefix(sandbox.home),
            "the written file must be inside the sandbox, never the real ~/.sigmashake")
    }

    func testCanCheckIsTrueForNonMASBuild() {
        XCTAssertNil(
            ProcessInfo.processInfo.environment["MAS_BUILD"],
            "sandbox should have unset MAS_BUILD")
        XCTAssertTrue(
            UpdaterController().canCheck,
            "with Sparkle linked and not a MAS build, canCheck must be true")
    }

    func testCanCheckIsFalseForMASBuild() {
        setenv("MAS_BUILD", "1", 1)
        defer { unsetenv("MAS_BUILD") }
        XCTAssertFalse(
            UpdaterController().canCheck,
            "a MAS build must report canCheck == false")
    }

    func testStartActivatesArmedSparkleBranch() {
        let defaults = UserDefaults.standard
        let savedAuto = defaults.object(forKey: "SUEnableAutomaticChecks")
        let savedLaunched = defaults.object(forKey: "SUHasLaunchedBefore")
        defaults.set(false, forKey: "SUEnableAutomaticChecks")
        defaults.set(true, forKey: "SUHasLaunchedBefore")
        defer {
            if let savedAuto {
                defaults.set(savedAuto, forKey: "SUEnableAutomaticChecks")
            } else {
                defaults.removeObject(forKey: "SUEnableAutomaticChecks")
            }
            if let savedLaunched {
                defaults.set(savedLaunched, forKey: "SUHasLaunchedBefore")
            } else {
                defaults.removeObject(forKey: "SUHasLaunchedBefore")
            }
        }

        let updater = UpdaterController()
        XCTAssertTrue(updater.canCheck, "precondition: armed (non-MAS) build")
        updater.start()
        XCTAssertTrue(
            waitUntil {
                let s = self.readTodayLog()
                return s.contains("updater: Sparkle started")
                    || s.contains("updater: Sparkle start failed")
            }, "start() should log the armed Sparkle path (started or start-failed)")
        XCTAssertFalse(
            readTodayLog().contains("Sparkle not wired"),
            "the inert #else 'not wired' line must never appear now that Sparkle is linked")
    }

    func testStartIsDisabledNoOpForMASBuild() {
        setenv("MAS_BUILD", "1", 1)
        defer { unsetenv("MAS_BUILD") }
        let updater = UpdaterController()
        updater.start()
        XCTAssertTrue(
            waitUntil { self.readTodayLog().contains("updater: disabled (MAS build)") },
            "start() on a MAS build should log the disabled notice")
        XCTAssertFalse(
            readTodayLog().contains("updater: Sparkle started"),
            "a MAS build must not start Sparkle")
    }

    func testCheckForUpdatesBeforeStartIsIgnored() {
        let updater = UpdaterController()
        XCTAssertTrue(updater.canCheck, "precondition: armed (non-MAS) build")
        updater.checkForUpdates()
        XCTAssertTrue(
            waitUntil {
                self.readTodayLog().contains("updater: checkForUpdates before start() — ignoring")
            }, "checkForUpdates() before start() should log the ignore notice and not present UI")
    }

    func testCheckForUpdatesIsDisabledNoOpForMASBuild() {
        setenv("MAS_BUILD", "1", 1)
        defer { unsetenv("MAS_BUILD") }
        let updater = UpdaterController()
        updater.checkForUpdates()
        XCTAssertTrue(
            waitUntil {
                self.readTodayLog().contains("updater: checkForUpdates ignored (MAS build)")
            }, "checkForUpdates() on a MAS build should log the ignored notice")
    }

    func testUpdaterConformsToProtocolSlotAndReflectsGating() {
        let armed: UpdaterControlling = UpdaterController()
        XCTAssertTrue(armed.canCheck, "armed (non-MAS) slot should be enabled")
        AppContext.shared.updater = armed
        XCTAssertNotNil(AppContext.shared.updater)
        XCTAssertTrue(AppContext.shared.updater?.canCheck ?? false)

        setenv("MAS_BUILD", "1", 1)
        defer { unsetenv("MAS_BUILD") }
        let disabled: UpdaterControlling = UpdaterController()
        AppContext.shared.updater = disabled
        XCTAssertFalse(AppContext.shared.updater?.canCheck ?? true)
        AppContext.shared.updater?.start()
        AppContext.shared.updater?.checkForUpdates()
        XCTAssertTrue(
            waitUntil {
                let s = self.readTodayLog()
                return s.contains("updater: disabled (MAS build)")
                    && s.contains("updater: checkForUpdates ignored (MAS build)")
            }, "both disabled-arm log lines should appear through the protocol slot")
    }

    func testMultipleUpdaterInstancesReportConsistentCanCheck() {
        XCTAssertTrue(UpdaterController().canCheck)
        XCTAssertTrue(UpdaterController().canCheck)
        XCTAssertTrue(UpdaterController().canCheck)
        setenv("MAS_BUILD", "1", 1)
        defer { unsetenv("MAS_BUILD") }
        XCTAssertFalse(UpdaterController().canCheck)
        XCTAssertFalse(UpdaterController().canCheck)
    }
}
