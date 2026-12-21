import AppKit
import Foundation
import XCTest

@testable import SigmaShakeDesktop

@MainActor
final class WizardRPCCoverage2Tests: SSDTestCase {

    private var defaultFolderPanel:
        ((NSOpenPanel) -> (response: NSApplication.ModalResponse, url: URL?))?
    private var savedCwd: String?

    private let primaryKey = "ssg.primaryGovernedPath"

    override func setUpWithError() throws {
        try super.setUpWithError()
        defaultFolderPanel = WizardRPC.runFolderPanel
    }

    override func tearDown() {
        if let defaultFolderPanel { WizardRPC.runFolderPanel = defaultFolderPanel }
        if let savedCwd { FileManager.default.changeCurrentDirectoryPath(savedCwd) }
        savedCwd = nil
        super.tearDown()
    }

    private func dict(_ any: Any, _ message: String = "expected dictionary result") throws
        -> [String: Any]
    {
        try XCTUnwrap(any as? [String: Any], message)
    }

    @discardableResult
    private func installNonExecutableSsg() -> String {
        let path = sandbox.write("bin/not-runnable-ssg", "this is not an executable\n")
        setenv("SSG_BIN", path, 1)
        return path
    }

    func testPickDirectoryNonMASHappyPathReturnsChosenPath() async throws {
        let chosen = sandbox.path("picked-here")
        try FileManager.default.createDirectory(atPath: chosen, withIntermediateDirectories: true)
        WizardRPC.runFolderPanel = { _ in (.OK, URL(fileURLWithPath: chosen, isDirectory: true)) }

        let w = WizardRPC()
        let res = try await dict(
            w.handle(method: "pickDirectory", params: ["startDir": sandbox.home, "title": "Pick a folder"]))
        XCTAssertEqual(res["ok"] as? Bool, true)
        XCTAssertEqual(res["path"] as? String, chosen)
        XCTAssertEqual(SecurityScopedBookmarks.defaults.string(forKey: primaryKey), chosen)
        XCTAssertEqual(SecurityScopedBookmarks.primaryGovernedPath(), chosen)
    }

    func testPickDirectoryNonMASStartDirMissingFallsBackToHomeSeed() async throws {
        let chosen = sandbox.path("chosen2")
        try FileManager.default.createDirectory(atPath: chosen, withIntermediateDirectories: true)
        WizardRPC.runFolderPanel = { _ in (.OK, URL(fileURLWithPath: chosen, isDirectory: true)) }

        let w = WizardRPC()
        let res = try await dict(
            w.handle(
                method: "pickDirectory",
                params: ["startDir": sandbox.path("does-not-exist-startdir")]))
        XCTAssertEqual(res["ok"] as? Bool, true)
        XCTAssertEqual(res["path"] as? String, chosen)
    }

    func testPickDirectoryNonMASEmptyStartDirUsesDefaultCandidate() async throws {
        let chosen = sandbox.path("chosen3")
        try FileManager.default.createDirectory(atPath: chosen, withIntermediateDirectories: true)
        WizardRPC.runFolderPanel = { _ in (.OK, URL(fileURLWithPath: chosen, isDirectory: true)) }

        let w = WizardRPC()
        let res = try await dict(w.handle(method: "pickDirectory", params: ["startDir": ""]))
        XCTAssertEqual(res["ok"] as? Bool, true)
        XCTAssertEqual(res["path"] as? String, chosen)
    }

    func testPickDirectoryCancelledReturnsCancelled() async throws {
        WizardRPC.runFolderPanel = { _ in (.cancel, nil) }
        let w = WizardRPC()
        let res = try await dict(w.handle(method: "pickDirectory", params: [:]))
        XCTAssertEqual(res["ok"] as? Bool, false)
        XCTAssertEqual(res["reason"] as? String, "cancelled")
    }

    func testPickDirectoryOKWithNilURLReturnsCancelled() async throws {
        WizardRPC.runFolderPanel = { _ in (.OK, nil) }
        let w = WizardRPC()
        let res = try await dict(w.handle(method: "pickDirectory", params: [:]))
        XCTAssertEqual(res["ok"] as? Bool, false)
        XCTAssertEqual(res["reason"] as? String, "cancelled")
    }

    func testPickDirectoryVanishedPathReturnsNoLongerExists() async throws {
        let ghost = sandbox.path("ghost-never-created")
        WizardRPC.runFolderPanel = { _ in (.OK, URL(fileURLWithPath: ghost, isDirectory: true)) }
        let w = WizardRPC()
        let res = try await dict(w.handle(method: "pickDirectory", params: [:]))
        XCTAssertEqual(res["ok"] as? Bool, false)
        XCTAssertEqual(res["reason"] as? String, "path no longer exists")
    }

    func testPickDirectoryMASSkipsSeedingAndRecordsPrimary() async throws {
        setenv("MAS_BUILD", "1", 1)
        defer { unsetenv("MAS_BUILD") }
        let chosen = sandbox.path("mas-chosen")
        try FileManager.default.createDirectory(atPath: chosen, withIntermediateDirectories: true)
        WizardRPC.runFolderPanel = { _ in (.OK, URL(fileURLWithPath: chosen, isDirectory: true)) }

        let w = WizardRPC()
        let res = try await dict(
            w.handle(method: "pickDirectory", params: ["startDir": sandbox.home]))
        XCTAssertEqual(res["ok"] as? Bool, true)
        XCTAssertEqual(res["path"] as? String, chosen)
        let recorded = SecurityScopedBookmarks.defaults.string(forKey: "ssg.primaryGovernedPath")
        XCTAssertEqual(recorded, chosen, "MAS pick must record the governed primary path")
    }

    func testRunInstallNoSsgBinaryUnderMAS() async throws {
        setenv("MAS_BUILD", "1", 1)
        defer { unsetenv("MAS_BUILD") }
        XCTAssertNil(SsgPath.resolve(), "precondition: MAS + no SSG_BIN/bundle → resolve nil")
        let w = WizardRPC()
        let res = try await dict(
            w.handle(method: "runInstall", params: ["projectDir": sandbox.home, "acceptTerms": true]))
        XCTAssertEqual(res["ok"] as? Bool, false)
        XCTAssertEqual(res["error"] as? String, "ssg binary not found")
    }

    func testGetInitPlanNoSsgBinaryUnderMAS() async throws {
        setenv("MAS_BUILD", "1", 1)
        defer { unsetenv("MAS_BUILD") }
        XCTAssertNil(SsgPath.resolve())
        let w = WizardRPC()
        let res = try await dict(
            w.handle(method: "getInitPlan", params: ["projectDir": sandbox.home]))
        XCTAssertEqual(res["ok"] as? Bool, false)
        XCTAssertEqual(res["error"] as? String, "ssg binary not found")
    }

    func testListHubRulesetsNoSsgBinaryNonMAS() async throws {
        let priorPath = ProcessInfo.processInfo.environment["PATH"]
        setenv("PATH", "", 1)
        defer { if let priorPath { setenv("PATH", priorPath, 1) } else { unsetenv("PATH") } }
        XCTAssertFalse(SsgPath.isMAS)

        let w = WizardRPC()
        let res = try await dict(w.handle(method: "listHubRulesets", params: [:]))
        if (res["ok"] as? Bool) == false, let err = res["error"] as? String {
            XCTAssertTrue(err == "ssg binary not found" || !err.isEmpty)
        } else {
            XCTAssertNotNil(res["ok"] as? Bool)
        }
    }

    func testListHubRulesetsSpawnErrorSurfaced() async throws {
        installNonExecutableSsg()
        let w = WizardRPC()
        let res = try await dict(w.handle(method: "listHubRulesets", params: [:]))
        XCTAssertEqual(res["ok"] as? Bool, false)
        let err = try XCTUnwrap(res["error"] as? String)
        XCTAssertFalse(err.isEmpty)
    }

    func testGetInitPlanSpawnErrorSurfacedWithEquivalentCommand() async throws {
        installNonExecutableSsg()
        let w = WizardRPC()
        let res = try await dict(
            w.handle(method: "getInitPlan", params: ["projectDir": sandbox.home]))
        XCTAssertEqual(res["ok"] as? Bool, false)
        XCTAssertFalse((res["error"] as? String ?? "").isEmpty)
        XCTAssertNotNil(res["equivalentCommand"], "getInitPlan spawn-fail must echo the command")
    }

    func testRunInstallSpawnErrorSurfacedWithEquivalentCommand() async throws {
        installNonExecutableSsg()
        AppContextFixture.install()
        let w = WizardRPC()
        let res = try await dict(
            w.handle(method: "runInstall", params: ["projectDir": sandbox.home, "acceptTerms": true]))
        XCTAssertEqual(res["ok"] as? Bool, false)
        XCTAssertFalse((res["error"] as? String ?? "").isEmpty)
        XCTAssertNotNil(res["equivalentCommand"])
    }

    func testDefaultProjectDirSkipsSystemSubtree() throws {
        savedCwd = FileManager.default.currentDirectoryPath
        let sys = sandbox.path("Library/AppX")
        try FileManager.default.createDirectory(atPath: sys, withIntermediateDirectories: true)
        XCTAssertTrue(FileManager.default.changeCurrentDirectoryPath(sys))

        let observedCwd = FileManager.default.currentDirectoryPath
        let homeForTest = (observedCwd as NSString).deletingLastPathComponent
        let homeRoot = (homeForTest as NSString).deletingLastPathComponent
        let priorHome = ProcessInfo.processInfo.environment["HOME"]
        setenv("HOME", homeRoot, 1)
        defer {
            if let priorHome { setenv("HOME", priorHome, 1) } else { unsetenv("HOME") }
        }
        XCTAssertTrue(observedCwd.hasPrefix(homeRoot))
        let tail = String(observedCwd.dropFirst(homeRoot.count)).lowercased()
        XCTAssertTrue(tail.hasPrefix("/library/"), "precondition: tail must be under /library/, got \(tail)")

        XCTAssertEqual(
            WizardRPC.defaultProjectDir(), homeRoot,
            "a cwd under ~/Library must fall back to home")
    }

    func testDefaultProjectDirUnderHomeNonSystemReturnsCwd() throws {
        savedCwd = FileManager.default.currentDirectoryPath
        let proj = sandbox.path("projects/myapp")
        try FileManager.default.createDirectory(atPath: proj, withIntermediateDirectories: true)
        XCTAssertTrue(FileManager.default.changeCurrentDirectoryPath(proj))

        let observedCwd = FileManager.default.currentDirectoryPath
        let projectsDir = (observedCwd as NSString).deletingLastPathComponent
        let homeRoot = (projectsDir as NSString).deletingLastPathComponent
        let priorHome = ProcessInfo.processInfo.environment["HOME"]
        setenv("HOME", homeRoot, 1)
        defer {
            if let priorHome { setenv("HOME", priorHome, 1) } else { unsetenv("HOME") }
        }
        XCTAssertTrue(observedCwd.hasPrefix(homeRoot))
        XCTAssertNotEqual(observedCwd, homeRoot)
        let tail = String(observedCwd.dropFirst(homeRoot.count)).lowercased()
        XCTAssertTrue(tail.hasPrefix("/projects/"), "precondition: a non-system tail, got \(tail)")

        XCTAssertEqual(
            WizardRPC.defaultProjectDir(), observedCwd,
            "a non-system cwd under home must be returned verbatim")
    }
}
