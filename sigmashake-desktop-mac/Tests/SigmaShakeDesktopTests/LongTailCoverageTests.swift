import AppKit
import Foundation
import XCTest

@testable import SigmaShakeDesktop

@MainActor
final class LongTailCoverageTests: SSDTestCase {

    func testSsgEnvUnderMASCarriesMASMarkers() {
        setenv("MAS_BUILD", "1", 1)
        defer { unsetenv("MAS_BUILD") }
        XCTAssertTrue(SsgPath.isMAS)

        let e = SsgPath.env()
        XCTAssertEqual(e["SSG_DESKTOP"], "1")
        XCTAssertEqual(e["SSG_DESKTOP_VARIANT"], "swift")
        XCTAssertEqual(e["SSG_MAS"], "1")
        let pid = String(ProcessInfo.processInfo.processIdentifier)
        XCTAssertEqual(e["SSG_SERVE_PID"], pid)
    }

    func testSsgEnvOffMASOmitsMASMarkers() {
        XCTAssertFalse(SsgPath.isMAS)
        let e = SsgPath.env()
        XCTAssertNil(e["SSG_MAS"])
        XCTAssertNil(e["SSG_SERVE_PID"])
    }

    func testResolveFallsToWhichLookupWhenNoOverrideOrCache() {
        let savedBin = ProcessInfo.processInfo.environment["SSG_BIN"]
        unsetenv("SSG_BIN")
        defer { if let savedBin { setenv("SSG_BIN", savedBin, 1) } }
        XCTAssertFalse(SsgPath.isMAS)
        let cached = sandbox.path("bin/ssg")
        XCTAssertFalse(FileManager.default.fileExists(atPath: cached))

        let resolved = SsgPath.resolve()
        if let resolved {
            XCTAssertTrue(
                FileManager.default.fileExists(atPath: resolved),
                "whichLookup must only return a path that exists")
            XCTAssertTrue(resolved.hasPrefix("/"), "which() yields an absolute path")
        }
    }

    @discardableResult
    private func waitUntil(timeout: TimeInterval = 2.0, _ predicate: () -> Bool) -> Bool {
        let deadline = Date().addingTimeInterval(timeout)
        while Date() < deadline {
            if predicate() { return true }
            RunLoop.current.run(until: Date().addingTimeInterval(0.02))
        }
        return predicate()
    }

    private func readLog() -> String {
        (try? String(contentsOfFile: Log.todayLogPath(), encoding: .utf8)) ?? ""
    }

    func testLineReusesHandleAcrossManyWritesToSamePath() {
        let tokens = (0..<8).map { "reuse-\($0)-\(UUID().uuidString)" }
        for t in tokens { Log.line(t) }
        XCTAssertTrue(
            waitUntil {
                let s = self.readLog()
                return tokens.allSatisfy { s.contains($0) }
            }, "all writes to the same path should land via the reused handle")
        let contents = readLog()
        XCTAssertEqual(contents.filter { $0 == "\n" }.count, tokens.count)
    }

    func testLineReopensHandleWhenHomeChanges() throws {
        let firstToken = "home-a-\(UUID().uuidString)"
        Log.line(firstToken)
        XCTAssertTrue(waitUntil { self.readLog().contains(firstToken) })
        let firstPath = Log.todayLogPath()

        let altHome = sandbox.path("alt-home")
        try FileManager.default.createDirectory(atPath: altHome, withIntermediateDirectories: true)
        setenv("SIGMASHAKE_HOME", altHome, 1)
        defer { setenv("SIGMASHAKE_HOME", sandbox.home, 1) }

        let secondToken = "home-b-\(UUID().uuidString)"
        Log.line(secondToken)
        XCTAssertTrue(
            waitUntil { self.readLog().contains(secondToken) },
            "after a home change the reopened handle must write to the new path")
        let secondPath = Log.todayLogPath()
        XCTAssertNotEqual(firstPath, secondPath, "the log path changed with the home")
        XCTAssertFalse(readLog().contains(firstToken))
    }

    func testReadTokenPathIsDirectoryYieldsEmpty() throws {
        let path = sandbox.path("dashboard.token")
        try FileManager.default.createDirectory(atPath: path, withIntermediateDirectories: true)
        XCTAssertEqual(DashboardToken.read(), "")
    }

    func testSaveIntoUnwritablePathHitsErrorCleanup() {
        let asFile = sandbox.path("home-as-file")
        FileManager.default.createFile(atPath: asFile, contents: Data("x".utf8))
        setenv("SIGMASHAKE_HOME", asFile, 1)
        defer { setenv("SIGMASHAKE_HOME", sandbox.home, 1) }

        WindowState.save("main", frame: NSRect(x: 1, y: 2, width: 300, height: 250))
        RunLoop.current.run(until: Date().addingTimeInterval(0.9))
        XCTAssertNil(WindowState.load("main"), "a failed save leaves nothing loadable")
    }

    func testInstallSetsMainMenuAndWindowsMenu() {
        let savedMain = NSApp.mainMenu
        let savedWindows = NSApp.windowsMenu
        defer {
            NSApp.mainMenu = savedMain
            NSApp.windowsMenu = savedWindows
        }

        let controller = AppMenuController()
        controller.install()

        XCTAssertNotNil(NSApp.mainMenu)
        XCTAssertEqual(NSApp.mainMenu?.items.count, 5, "App / Edit / View / Window / Help")
        XCTAssertNotNil(NSApp.windowsMenu)
        let windowTitles = NSApp.windowsMenu?.items.map { $0.title } ?? []
        XCTAssertTrue(windowTitles.contains("Minimize"))
        XCTAssertTrue(windowTitles.contains("Zoom"))
    }

    func testInstallConformsToAppMenuControllingProtocolSlot() {
        let savedMain = NSApp.mainMenu
        let savedWindows = NSApp.windowsMenu
        defer {
            NSApp.mainMenu = savedMain
            NSApp.windowsMenu = savedWindows
        }
        let controller: AppMenuControlling = AppMenuController()
        controller.install()
        XCTAssertNotNil(NSApp.mainMenu)
    }

    func testJSONStringNonFiniteDoubleReturnsNull() {
        let out = JSON.string(["bad": Double.infinity])
        XCTAssertEqual(out, "null")
    }

    func testJSONStringNaNValueReturnsNull() {
        let out = JSON.string(["bad": Double.nan])
        XCTAssertEqual(out, "null")
    }
}
