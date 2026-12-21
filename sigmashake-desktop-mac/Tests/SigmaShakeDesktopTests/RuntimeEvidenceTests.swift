import AppKit
import XCTest

@testable import SigmaShakeDesktop

@MainActor
final class RuntimeEvidenceTests: SSDTestCase {
    private var lines: [String] = []
    private var exitCodes: [Int32] = []
    private var terminated = 0
    private var savedOutput: ((String) -> Void)?
    private var savedErrorOutput: ((String) -> Void)?
    private var savedExitProcess: ((Int32) -> Void)?
    private var savedTerminateApp: (() -> Void)?
    private var savedProviderTimeout: TimeInterval = 30
    private var savedProviders: [RuntimeEvidenceProviding.Type] = []
    private var savedHasGUISession: (() -> Bool)?
    private var savedBadgeHoldSeconds: Double = 3

    override func setUpWithError() throws {
        try super.setUpWithError()
        savedOutput = RuntimeEvidence.output
        savedErrorOutput = RuntimeEvidence.errorOutput
        savedExitProcess = RuntimeEvidence.exitProcess
        savedTerminateApp = RuntimeEvidence.terminateApp
        savedProviderTimeout = RuntimeEvidence.providerTimeout
        savedProviders = RuntimeEvidence.providers
        savedHasGUISession = WindowEvidence.hasGUISession
        savedBadgeHoldSeconds = WindowEvidence.badgeHoldSeconds
        lines = []
        exitCodes = []
        terminated = 0
        RuntimeEvidence.output = { [weak self] in self?.lines.append($0) }
        RuntimeEvidence.errorOutput = { _ in }
        RuntimeEvidence.exitProcess = { [weak self] in self?.exitCodes.append($0) }
        RuntimeEvidence.terminateApp = { [weak self] in self?.terminated += 1 }
    }

    override func tearDown() {
        if let savedOutput { RuntimeEvidence.output = savedOutput }
        if let savedErrorOutput { RuntimeEvidence.errorOutput = savedErrorOutput }
        if let savedExitProcess { RuntimeEvidence.exitProcess = savedExitProcess }
        if let savedTerminateApp { RuntimeEvidence.terminateApp = savedTerminateApp }
        RuntimeEvidence.providerTimeout = savedProviderTimeout
        RuntimeEvidence.providers = savedProviders
        if let savedHasGUISession { WindowEvidence.hasGUISession = savedHasGUISession }
        WindowEvidence.badgeHoldSeconds = savedBadgeHoldSeconds
        super.tearDown()
    }

    private let home = ["SIGMASHAKE_HOME": "/tmp/scratch-home"]

    private func json(_ line: String) throws -> [String: String] {
        let obj = try JSONSerialization.jsonObject(with: Data(line.utf8))
        return try XCTUnwrap(obj as? [String: String])
    }

    func testFlagAbsentReturnsFalseWithNoSideEffect() {
        let started = RuntimeEvidence.runIfRequested(arguments: ["app", "--other"], environment: home)
        XCTAssertFalse(started)
        XCTAssertTrue(lines.isEmpty)
        XCTAssertTrue(exitCodes.isEmpty)
        XCTAssertEqual(terminated, 0)
    }

    func testFlagAbsentWithoutHomeStillReturnsFalse() {
        XCTAssertFalse(RuntimeEvidence.runIfRequested(arguments: ["app"], environment: [:]))
        XCTAssertTrue(exitCodes.isEmpty)
    }

    func testNamesAreParsedInOrder() {
        XCTAssertEqual(
            RuntimeEvidence.requestedNames(arguments: ["app", "--runtime-evidence=tray,badge"]),
            ["tray", "badge"])
        XCTAssertEqual(
            RuntimeEvidence.requestedNames(arguments: ["--runtime-evidence= tray ,,badge,"]),
            ["tray", "badge"])
        XCTAssertNil(RuntimeEvidence.requestedNames(arguments: ["app"]))
    }

    func testPrivacyNameIsParsedAndRunsOneLineThroughTheRegisteredProvider() async throws {
        XCTAssertEqual(
            RuntimeEvidence.requestedNames(arguments: ["app", "--runtime-evidence=privacy"]), ["privacy"])
        let savedOpen = AppContext.openURL
        defer { AppContext.openURL = savedOpen }
        await RuntimeEvidence.execute(names: ["privacy"])
        XCTAssertEqual(lines.count, 1)
        let obj = try json(lines[0])
        XCTAssertEqual(obj["check"], "privacy")
        XCTAssertEqual(obj["status"], "pass", lines[0])
        XCTAssertEqual(obj["blocker"], "")
        let evidence = obj["evidence"] ?? ""
        XCTAssertTrue(evidence.contains("[tray menu]"), evidence)
        XCTAssertTrue(evidence.contains("[main menu > Help]"), evidence)
        XCTAssertTrue(evidence.contains("https://sigmashake.com/privacy"), evidence)
        XCTAssertTrue(evidence.contains("NOT observed"), evidence)
    }

    func testPrivacyFlagRunsThePrivacyCheckThenTerminates() async throws {
        let savedOpen = AppContext.openURL
        defer { AppContext.openURL = savedOpen }
        let done = expectation(description: "terminated")
        RuntimeEvidence.terminateApp = { [weak self] in
            self?.terminated += 1
            done.fulfill()
        }
        let started = RuntimeEvidence.runIfRequested(
            arguments: ["app", "--runtime-evidence=privacy"], environment: home)
        XCTAssertTrue(started)
        await fulfillment(of: [done], timeout: 10)
        XCTAssertEqual(lines.count, 1)
        XCTAssertEqual(try json(lines[0])["check"], "privacy")
        XCTAssertEqual(try json(lines[0])["status"], "pass", lines[0])
        XCTAssertTrue(exitCodes.isEmpty)
    }

    func testUnknownNameYieldsOneFailLine() async throws {
        await RuntimeEvidence.execute(names: ["no-such-check"])
        XCTAssertEqual(lines.count, 1)
        let obj = try json(lines[0])
        XCTAssertEqual(obj["check"], "no-such-check")
        XCTAssertEqual(obj["status"], "fail")
        XCTAssertEqual(obj["blocker"], "unknown check")
    }

    func testEmptyNameListYieldsOneFailLine() async throws {
        await RuntimeEvidence.execute(names: [])
        XCTAssertEqual(lines.count, 1)
        XCTAssertEqual(try json(lines[0])["status"], "fail")
    }

    func testMASBuildIsOff() {
        setenv("MAS_BUILD", "1", 1)
        defer { unsetenv("MAS_BUILD") }
        let started = RuntimeEvidence.runIfRequested(
            arguments: ["app", "--runtime-evidence=tray"], environment: home)
        XCTAssertFalse(started)
        XCTAssertTrue(exitCodes.isEmpty)
        XCTAssertTrue(lines.isEmpty)
    }

    func testMissingHomeRefusesWithExit2() {
        let started = RuntimeEvidence.runIfRequested(
            arguments: ["app", "--runtime-evidence=tray"], environment: [:])
        XCTAssertTrue(started)
        XCTAssertEqual(exitCodes, [2])
        XCTAssertTrue(lines.isEmpty)
        XCTAssertEqual(terminated, 0)
    }

    func testBlankHomeRefusesWithExit2() {
        _ = RuntimeEvidence.runIfRequested(
            arguments: ["app", "--runtime-evidence=tray"], environment: ["SIGMASHAKE_HOME": "  "])
        XCTAssertEqual(exitCodes, [2])
    }

    func testRequestedRunPrintsThenTerminates() async throws {
        let done = expectation(description: "terminated")
        RuntimeEvidence.terminateApp = { [weak self] in
            self?.terminated += 1
            done.fulfill()
        }
        let started = RuntimeEvidence.runIfRequested(
            arguments: ["app", "--runtime-evidence=bogus"], environment: home)
        XCTAssertTrue(started)
        await fulfillment(of: [done], timeout: 5)
        XCTAssertEqual(lines.count, 1)
        XCTAssertEqual(terminated, 1)
        XCTAssertTrue(exitCodes.isEmpty)
    }

    func testJSONLineHasExactKeysInOrderAndEscapes() throws {
        let r = RuntimeEvidenceResult(
            check: "tray", status: .partial, evidence: "say \"hi\"\nline/2", blocker: "no GUI session")
        XCTAssertTrue(r.jsonLine.hasPrefix("{\"check\":\"tray\",\"status\":\"partial\",\"evidence\":"))
        XCTAssertTrue(r.jsonLine.hasSuffix(",\"blocker\":\"no GUI session\"}"))
        XCTAssertTrue(r.jsonLine.contains("\\\"hi\\\""))
        XCTAssertFalse(r.jsonLine.contains("\n"))
        let obj = try json(r.jsonLine)
        XCTAssertEqual(Set(obj.keys), ["check", "status", "evidence", "blocker"])
        XCTAssertEqual(obj["evidence"], "say \"hi\"\nline/2")
    }

    func testPassLineHasEmptyBlocker() throws {
        let r = RuntimeEvidenceResult(check: "badge", status: .pass, evidence: "ok")
        XCTAssertEqual(try json(r.jsonLine)["blocker"], "")
    }

    func testNoGUISessionGivesPartialNotPass() async throws {
        WindowEvidence.hasGUISession = { false }
        await RuntimeEvidence.execute(names: ["window-controls", "tray", "badge", "fullscreen"])
        XCTAssertEqual(lines.count, 4)
        for line in lines {
            let obj = try json(line)
            XCTAssertEqual(obj["status"], "partial")
            XCTAssertEqual(obj["blocker"], "no GUI session")
        }
    }

    func testProviderThatNeverReportsTimesOut() async throws {
        enum Silent: RuntimeEvidenceProviding {
            static let names = ["silent"]
            static func run(name: String, report: @escaping (RuntimeEvidenceResult) -> Void) {}
        }
        RuntimeEvidence.providers = [Silent.self]
        RuntimeEvidence.providerTimeout = 0.2
        await RuntimeEvidence.execute(names: ["silent"])
        let obj = try json(try XCTUnwrap(lines.first))
        XCTAssertEqual(obj["status"], "fail")
        XCTAssertEqual(obj["blocker"], "check timed out")
    }

    private func requireGUI() throws {
        try XCTSkipIf(NSScreen.screens.isEmpty, "no WindowServer session")
    }

    func testBrokenWindowFailsNamingMissingMask() throws {
        try requireGUI()
        let window = NSWindow(
            contentRect: NSRect(x: 0, y: 0, width: 300, height: 200),
            styleMask: [.titled, .closable, .resizable], backing: .buffered, defer: false)
        window.isReleasedWhenClosed = false
        let failed = try XCTUnwrap(WindowEvidence.inspectChrome(window))
        XCTAssertEqual(failed.status, .fail)
        XCTAssertTrue(failed.blocker.contains("miniaturizable"), failed.blocker)
    }

    func testBrokenWindowFullCheckFailsWithoutMinimizing() async throws {
        try requireGUI()
        let window = NSWindow(
            contentRect: NSRect(x: 0, y: 0, width: 300, height: 200),
            styleMask: [.titled, .closable, .resizable], backing: .buffered, defer: false)
        window.isReleasedWhenClosed = false
        let result = await WindowEvidence.checkWindowControls(window)
        XCTAssertEqual(result.status, .fail)
        XCTAssertTrue(result.blocker.contains("miniaturizable"), result.blocker)
        XCTAssertFalse(window.isMiniaturized)
    }

    func testDashboardWindowControlsPass() async throws {
        try requireGUI()
        await RuntimeEvidence.execute(names: ["window-controls"])
        let obj = try json(try XCTUnwrap(lines.first))
        XCTAssertEqual(obj["status"], "pass", obj["evidence"] ?? "")
        XCTAssertTrue((obj["evidence"] ?? "").contains("styleMask=[titled,closable,miniaturizable,resizable]"))
    }

    func testTrayPasses() async throws {
        try requireGUI()
        await RuntimeEvidence.execute(names: ["tray"])
        let obj = try json(try XCTUnwrap(lines.first))
        XCTAssertEqual(obj["status"], "pass", "\(obj["evidence"] ?? "") \(obj["blocker"] ?? "")")
    }

    func testBadgeSetsDockTileLabel() async throws {
        try requireGUI()
        AppActivator.setDockBadge = { NSApp.dockTile.badgeLabel = $0 }
        WindowEvidence.badgeHoldSeconds = 0
        await RuntimeEvidence.execute(names: ["badge"])
        let obj = try json(try XCTUnwrap(lines.first))
        XCTAssertEqual(obj["status"], "pass", "\(obj["evidence"] ?? "") \(obj["blocker"] ?? "")")
        XCTAssertTrue((obj["evidence"] ?? "").contains("/api/json/pending"))
        XCTAssertNil(NSApp.dockTile.badgeLabel)
    }
}
