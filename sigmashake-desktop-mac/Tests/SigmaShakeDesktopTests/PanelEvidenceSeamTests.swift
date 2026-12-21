import AppKit
import ServiceManagement
import XCTest

@preconcurrency import UserNotifications

@testable import SigmaShakeDesktop

@MainActor
final class PanelEvidenceSeamTests: SSDTestCase {

    private final class Center {
        var requests: [UNNotificationRequest] = []
        var removed: [[String]] = []
        var pendingRemoved: [[String]] = []
        var delegate: SSDNotifyDelegate?
        var deliver = true
    }

    private var center = Center()
    private var savedGUI: (() -> Bool)!
    private var savedAuth: (() async -> UNAuthorizationStatus)!
    private var savedDelivered: (() async -> [String])!
    private var savedRemoveDelivered: (([String]) -> Void)!
    private var savedRemovePending: (([String]) -> Void)!
    private var savedMakeDriver: ((NSSavePanel) -> PanelDriver)!
    private var savedDeliveryTimeout: TimeInterval = 0
    private var savedClickTimeout: TimeInterval = 0
    private var savedPageTimeout: TimeInterval = 0
    private var savedPanelAppear: TimeInterval = 0
    private var savedPanelCancel: TimeInterval = 0
    private var savedCurrentDelegate: (() -> UNUserNotificationCenterDelegate?)!
    private var savedSetDelegate: ((UNUserNotificationCenterDelegate) -> Void)!
    private var savedRequestAuth: (() -> Void)!
    private var savedAddRequest: ((UNNotificationRequest) -> Void)!
    private var savedOutput: ((String) -> Void)!
    private var savedPositionGUI: (() -> Bool)!
    private var savedPositionScreens: (() -> [NSScreen])!
    private var savedPositionPrimary: (() -> Int)!
    private var savedSaveTimeout: TimeInterval = 0
    private var savedSettle: TimeInterval = 0
    private var savedWindowGUI: (() -> Bool)!
    private var savedAttentionGUI: (() -> Bool)!
    private var savedAttentionAuth: (() async -> UNAuthorizationStatus)!

    override func setUpWithError() throws {
        try super.setUpWithError()
        center = Center()
        savedGUI = PanelEvidence.hasGUISession
        savedAuth = PanelEvidence.authorizationStatus
        savedDelivered = PanelEvidence.deliveredIdentifiers
        savedRemoveDelivered = PanelEvidence.removeDelivered
        savedRemovePending = PanelEvidence.removePending
        savedMakeDriver = PanelEvidence.makeDriver
        savedDeliveryTimeout = PanelEvidence.deliveryTimeout
        savedClickTimeout = PanelEvidence.clickTimeout
        savedPageTimeout = PanelEvidence.pageTimeout
        savedPanelAppear = PanelEvidence.panelAppearTimeout
        savedPanelCancel = PanelEvidence.panelCancelTimeout
        savedCurrentDelegate = NotificationController.currentDelegate
        savedSetDelegate = NotificationController.setDelegate
        savedRequestAuth = NotificationController.requestAuth
        savedAddRequest = NotificationController.addRequest
        savedOutput = RuntimeEvidence.output
        savedPositionGUI = PositionEvidence.hasGUISession
        savedPositionScreens = PositionEvidence.screens
        savedPositionPrimary = PositionEvidence.primaryDisplayID
        savedSaveTimeout = PositionEvidence.saveTimeout
        savedSettle = PositionEvidence.settleSeconds
        savedWindowGUI = WindowEvidence.hasGUISession
        savedAttentionGUI = AttentionEvidence.hasGUISession
        savedAttentionAuth = AttentionEvidence.authorizationStatus
    }

    override func tearDown() {
        PanelEvidence.hasGUISession = savedGUI
        PanelEvidence.authorizationStatus = savedAuth
        PanelEvidence.deliveredIdentifiers = savedDelivered
        PanelEvidence.removeDelivered = savedRemoveDelivered
        PanelEvidence.removePending = savedRemovePending
        PanelEvidence.makeDriver = savedMakeDriver
        PanelEvidence.deliveryTimeout = savedDeliveryTimeout
        PanelEvidence.clickTimeout = savedClickTimeout
        PanelEvidence.pageTimeout = savedPageTimeout
        PanelEvidence.panelAppearTimeout = savedPanelAppear
        PanelEvidence.panelCancelTimeout = savedPanelCancel
        NotificationController.currentDelegate = savedCurrentDelegate
        NotificationController.setDelegate = savedSetDelegate
        NotificationController.requestAuth = savedRequestAuth
        NotificationController.addRequest = savedAddRequest
        RuntimeEvidence.output = savedOutput
        PositionEvidence.hasGUISession = savedPositionGUI
        PositionEvidence.screens = savedPositionScreens
        PositionEvidence.primaryDisplayID = savedPositionPrimary
        PositionEvidence.saveTimeout = savedSaveTimeout
        PositionEvidence.settleSeconds = savedSettle
        WindowEvidence.hasGUISession = savedWindowGUI
        AttentionEvidence.hasGUISession = savedAttentionGUI
        AttentionEvidence.authorizationStatus = savedAttentionAuth
        super.tearDown()
    }

    private func installFakeCenter(status: UNAuthorizationStatus, deliver: Bool = true) {
        let center = self.center
        center.deliver = deliver
        NotificationController.currentDelegate = { nil }
        NotificationController.setDelegate = { center.delegate = $0 as? SSDNotifyDelegate }
        NotificationController.requestAuth = {}
        NotificationController.addRequest = { center.requests.append($0) }
        PanelEvidence.authorizationStatus = { status }
        PanelEvidence.deliveredIdentifiers = { center.deliver ? center.requests.map(\.identifier) : [] }
        PanelEvidence.removeDelivered = { center.removed.append($0) }
        PanelEvidence.removePending = { center.pendingRemoved.append($0) }
        PanelEvidence.deliveryTimeout = 0.3
    }

    private func fakeDriver(visible: Bool, answers: NSApplication.ModalResponse?) -> PanelDriver {
        final class Held { var handler: ((NSApplication.ModalResponse) -> Void)? }
        let held = Held()
        return PanelDriver(
            isVisible: { visible },
            begin: { held.handler = $0 },
            cancel: { if let answers { held.handler?(answers) } })
    }

    private func reportOf(
        _ run: (@escaping (RuntimeEvidenceResult) -> Void) -> Void, timeout: TimeInterval = 4
    ) async -> RuntimeEvidenceResult? {
        var out: RuntimeEvidenceResult?
        let done = expectation(description: "report")
        done.assertForOverFulfill = false
        run {
            out = $0
            done.fulfill()
        }
        await fulfillment(of: [done], timeout: timeout)
        return out
    }

    private func panelReport(_ name: String) async -> RuntimeEvidenceResult? {
        await reportOf { PanelEvidence.run(name: name, report: $0) }
    }

    func testAGuiCheckWithoutAGuiSessionIsPartial() async {
        PanelEvidence.hasGUISession = { false }
        for name in ["folder-picker", "save-panel", "click", "offline"] {
            let result = await panelReport(name)
            XCTAssertEqual(result?.status, .partial, name)
            XCTAssertEqual(result?.blocker, "no GUI session", name)
        }
    }

    func testAnUnknownCheckNameFails() async {
        PanelEvidence.hasGUISession = { true }
        let result = await panelReport("no-such-check")
        XCTAssertEqual(result?.status, .fail)
        XCTAssertEqual(result?.blocker, "unknown check")
    }

    func testTheProviderRunsTheFolderAndSavePanelChecks() async {
        PanelEvidence.hasGUISession = { true }
        PanelEvidence.panelAppearTimeout = 0.2
        PanelEvidence.panelCancelTimeout = 0.2
        PanelEvidence.makeDriver = { _ in self.fakeDriver(visible: true, answers: .cancel) }
        let folder = await panelReport("folder-picker")
        XCTAssertEqual(folder?.check, "folder-picker")
        XCTAssertEqual(folder?.status, .pass, folder?.blocker ?? "")
        let save = await panelReport("save-panel")
        XCTAssertEqual(save?.check, "save-panel")
        XCTAssertEqual(save?.status, .pass, save?.blocker ?? "")
    }

    func testAPanelThatEndsWithAnotherResponseFails() {
        let outcome = PanelOutcome(appeared: true, response: .OK)
        let result = PanelEvidence.panelVerdict(check: "save-panel", configProblems: [], outcome: outcome)
        XCTAssertEqual(result.status, .fail)
        XCTAssertEqual(result.blocker, "the response is \(NSApplication.ModalResponse.OK.rawValue), not .cancel")
    }

    func testTheProviderRunsTheDeepLinkCheck() async {
        PanelEvidence.hasGUISession = { true }
        let result = await panelReport("deep-link")
        XCTAssertEqual(result?.check, "deep-link")
        XCTAssertEqual(result?.status, .pass, result?.blocker ?? "")
    }

    func testTheDefaultSeamsReadTheRealMachine() {
        XCTAssertEqual(PanelEvidence.hasGUISession(), !NSScreen.screens.isEmpty)
        XCTAssertEqual(WindowEvidence.hasGUISession(), !NSScreen.screens.isEmpty)
        XCTAssertEqual(PositionEvidence.screens().count, NSScreen.screens.count)
        XCTAssertEqual(PositionEvidence.primaryDisplayID(), Int(CGMainDisplayID()))
    }

    func testTheRealPanelDriverReadsAPanelThatIsNotShown() {
        let panel = NSSavePanel()
        let driver = PanelDriver.real(panel)
        XCTAssertFalse(driver.isVisible())
        driver.cancel()
        XCTAssertFalse(driver.isVisible())
    }

    func testTheToastIsPartialWhenBannersAreBlocked() async {
        installFakeCenter(status: .denied)
        let result = await PanelEvidence.toast()
        XCTAssertEqual(result.status, .partial)
        XCTAssertTrue(center.requests.isEmpty, "a blocked center must get no request")
    }

    func testTheToastPostsOneRequestAndRemovesIt() async {
        installFakeCenter(status: .authorized)
        let result = await PanelEvidence.toast()
        XCTAssertEqual(result.status, .pass, result.blocker)
        let id = "ssd-evidence-toast-\(ProcessInfo.processInfo.processIdentifier)"
        XCTAssertEqual(center.requests.map(\.identifier), [id])
        XCTAssertEqual(center.removed, [[id]])
        XCTAssertTrue(center.pendingRemoved.isEmpty, "a delivered toast leaves nothing pending")
    }

    func testAToastThatIsNeverListedFailsAndClearsThePendingRequest() async {
        installFakeCenter(status: .authorized, deliver: false)
        let result = await PanelEvidence.toast()
        XCTAssertEqual(result.status, .fail)
        let id = "ssd-evidence-toast-\(ProcessInfo.processInfo.processIdentifier)"
        XCTAssertEqual(center.pendingRemoved, [[id]])
    }

    func testTheProviderRunsTheToastCheck() async {
        installFakeCenter(status: .provisional)
        PanelEvidence.hasGUISession = { true }
        let result = await panelReport("toast")
        XCTAssertEqual(result?.check, "toast")
        XCTAssertEqual(result?.status, .pass, result?.blocker ?? "")
    }

    func testAnUnsupportedAuthorizationStateIsPartial() throws {
        let unknown = try XCTUnwrap(UNAuthorizationStatus(rawValue: 99))
        let gate = PanelEvidence.notificationGate(check: "toast", status: unknown)
        XCTAssertEqual(gate?.status, .partial)
        XCTAssertTrue(gate?.evidence.contains("unsupported state") ?? false, gate?.evidence ?? "")
    }

    func testTheClickIsPartialWhenBannersAreBlocked() async {
        installFakeCenter(status: .notDetermined)
        let result = await PanelEvidence.click()
        XCTAssertEqual(result.status, .partial)
        XCTAssertEqual(result.check, "click")
    }

    func testAClickWithNoDeliveredBannerFails() async {
        installFakeCenter(status: .authorized, deliver: false)
        let result = await PanelEvidence.click()
        XCTAssertEqual(result.status, .fail)
        XCTAssertEqual(result.blocker, "the toast was not delivered, so there is no banner to click")
        let id = "ssd-evidence-click-\(ProcessInfo.processInfo.processIdentifier)"
        XCTAssertEqual(center.removed, [[id]])
    }

    func testAClickThatNobodyMakesStaysPartialAfterTheReadyLine() async {
        installFakeCenter(status: .authorized)
        PanelEvidence.clickTimeout = 0.2
        var lines: [String] = []
        RuntimeEvidence.output = { lines.append($0) }
        let result = await PanelEvidence.click()
        XCTAssertEqual(result.status, .partial)
        XCTAssertTrue(lines.contains { $0.contains("READY") }, "the runner waits for the READY line")
    }

    func testTheProviderRunsTheClickCheck() async {
        installFakeCenter(status: .denied)
        PanelEvidence.hasGUISession = { true }
        let result = await panelReport("click")
        XCTAssertEqual(result?.check, "click")
        XCTAssertEqual(result?.status, .partial)
    }

    func testTheLoginItemCheckNeverPassesWithoutTheToggle() throws {
        try XCTSkipIf(
            SMAppService.mainApp.status == .enabled, "the test host owns a login item")
        let result = PanelEvidence.loginItem(environment: [:])
        XCTAssertEqual(result.check, "loginitem")
        XCTAssertNotEqual(result.status, .pass, "the toggle half did not run")
        XCTAssertEqual(DesktopPrefs.load().autostartFirstRunDone, true, "the first run wrote its marker")
        XCTAssertEqual(DesktopPrefs.load().autostart, false)
    }

    func testTheProviderRunsTheLoginItemCheck() async throws {
        try XCTSkipIf(
            SMAppService.mainApp.status == .enabled, "the test host owns a login item")
        PanelEvidence.hasGUISession = { true }
        let result = await panelReport("loginitem")
        XCTAssertEqual(result?.check, "loginitem")
        XCTAssertNotEqual(result?.status, .pass)
    }

    func testTheOfflineCheckRendersTheBundledSetupView() async throws {
        try XCTSkipIf(Resources.viewDir("setup") == nil, "no bundled setup view in this run")
        PanelEvidence.pageTimeout = 4
        let result = await PanelEvidence.offline()
        XCTAssertEqual(result.check, "offline")
        XCTAssertEqual(result.status, .pass, result.evidence)
    }

    func testTheProviderRunsTheOfflineCheck() async throws {
        try XCTSkipIf(Resources.viewDir("setup") == nil, "no bundled setup view in this run")
        PanelEvidence.hasGUISession = { true }
        PanelEvidence.pageTimeout = 4
        let result = await reportOf({ PanelEvidence.run(name: "offline", report: $0) }, timeout: 8)
        XCTAssertEqual(result?.check, "offline")
        XCTAssertEqual(result?.status, .pass, result?.evidence ?? "")
    }

    func testTheWindowProviderReportsAnUnknownName() async {
        WindowEvidence.hasGUISession = { true }
        let result = await reportOf { WindowEvidence.run(name: "no-such-check", report: $0) }
        XCTAssertEqual(result?.status, .fail)
        XCTAssertEqual(result?.blocker, "unknown check")
    }

    func testTheWindowProviderWithoutAGuiSessionIsPartial() async {
        WindowEvidence.hasGUISession = { false }
        let result = await reportOf { WindowEvidence.run(name: "tray", report: $0) }
        XCTAssertEqual(result?.status, .partial)
        XCTAssertEqual(result?.blocker, "no GUI session")
    }

    func testThePositionProviderReportsAnUnknownName() async {
        PositionEvidence.hasGUISession = { true }
        let result = await reportOf { PositionEvidence.run(name: "position-bogus", report: $0) }
        XCTAssertEqual(result?.status, .fail)
        XCTAssertEqual(result?.blocker, "unknown check")
    }

    func testTheObserveCheckReadsTheNewWindow() async {
        PositionEvidence.hasGUISession = { true }
        PositionEvidence.settleSeconds = 0.1
        let result = await reportOf { PositionEvidence.run(name: "position-observe", report: $0) }
        XCTAssertEqual(result?.check, "position-observe")
        XCTAssertEqual(result?.status, .partial, "the verdict needs both runs")
        XCTAssertTrue(result?.evidence.contains("new launch: the window opened on display id") ?? false)
        XCTAssertEqual(result?.blocker, PositionEvidence.partialBlocker)
    }

    func testThePlaceCheckMovesTheWindowToAnotherDisplay() async throws {
        let screen = try XCTUnwrap(NSScreen.screens.first, "no screen in this run")
        PositionEvidence.hasGUISession = { true }
        PositionEvidence.screens = { [screen] }
        PositionEvidence.primaryDisplayID = { -1 }
        PositionEvidence.saveTimeout = 1.5
        let result = await reportOf({ PositionEvidence.run(name: "position-place", report: $0) }, timeout: 6)
        XCTAssertEqual(result?.check, "position-place")
        XCTAssertEqual(result?.status, .partial)
        XCTAssertTrue(result?.evidence.contains("moved the window to display") ?? false, result?.evidence ?? "")
        let id = EvidenceData.displayID(screen)
        XCTAssertNotNil(id)
    }

    func testTheDisplayIdOfNoScreenIsNil() {
        XCTAssertNil(EvidenceData.displayID(nil))
    }

    func testTheAttentionProviderStopsAtTheNotificationGate() async {
        AttentionEvidence.hasGUISession = { true }
        AttentionEvidence.authorizationStatus = { .denied }
        let result = await reportOf { AttentionEvidence.run(name: "attention", report: $0) }
        XCTAssertEqual(result?.status, .partial)
        XCTAssertTrue(result?.blocker.hasPrefix("MISSING:") ?? false, result?.blocker ?? "")
    }
}
