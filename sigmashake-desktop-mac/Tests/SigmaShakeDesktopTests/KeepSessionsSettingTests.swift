import Foundation
import SsfwContract
import XCTest

@testable import SigmaShakeDesktop

@MainActor
final class KeepSessionsSettingTests: SSDTestCase {
    override func tearDown() {
        unsetenv("MAS_BUILD")
        super.tearDown()
    }

    private func requireDeveloperIdLane() throws {
        try XCTSkipIf(SsgPath.isMAS, "the Developer ID lane only: the store build has no keep setting")
    }

    private func row(_ menu: NSMenu) -> NSMenuItem? {
        menu.items.first { $0.title == "Keep terminal sessions after quit" }
    }

    func testTheLabelIsExact() {
        XCTAssertEqual(KeepSessionsSetting.label, "Keep terminal sessions after quit")
    }

    func testItIsOffByDefault() {
        XCTAssertFalse(KeepSessionsSetting.isOn)
    }

    func testItPersistsInTheRedirectedDefaultsNotTheStandardOnes() {
        KeepSessionsSetting.isOn = true
        XCTAssertTrue(SecurityScopedBookmarks.defaults.bool(forKey: KeepSessionsSetting.key))
        XCTAssertTrue(KeepSessionsSetting.isOn)
        XCTAssertFalse(
            UserDefaults.standard.bool(forKey: KeepSessionsSetting.key), "a test must not write the real defaults")
        KeepSessionsSetting.isOn = false
        XCTAssertFalse(KeepSessionsSetting.isOn)
    }

    func testTheActionRawValue() {
        XCTAssertEqual(AppAction(rawValue: "keep-sessions-toggle"), .keepSessionsToggle)
        XCTAssertEqual(AppAction.keepSessionsToggle.rawValue, "keep-sessions-toggle")
    }

    func testDispatchFlipsTheSettingRefreshesTheMenuAndTellsTheUser() throws {
        try requireDeveloperIdLane()
        let m = AppContextFixture.install()

        AppContext.shared.dispatch(.keepSessionsToggle)
        XCTAssertTrue(KeepSessionsSetting.isOn)
        XCTAssertTrue(m.menuBar.log.contains("refresh"))
        let on = try XCTUnwrap(m.notifications.notifications.last)
        XCTAssertEqual(on.id, "keep-sessions-toggle")
        XCTAssertEqual(on.title, "Terminal sessions are kept after quit")
        XCTAssertFalse(on.body.contains("Restart"), "both directions apply at once")
        XCTAssertTrue(on.body.contains("applies now"))

        AppContext.shared.dispatch(.keepSessionsToggle)
        XCTAssertFalse(KeepSessionsSetting.isOn)
        let off = try XCTUnwrap(m.notifications.notifications.last)
        XCTAssertEqual(off.title, "Terminal sessions end on quit")
        XCTAssertTrue(off.body.contains("applies now"))
        XCTAssertEqual(m.supervisor.log.count("applyKeepSessions"), 2, "each toggle tells the supervisor")
    }

    func testTurningKeepOnWhileAChildHasPipesSaysTheRunningSsgStopsAtQuit() throws {
        try requireDeveloperIdLane()
        let m = AppContextFixture.install()
        m.supervisor.pipeBoundChildrenRunning = true

        AppContext.shared.dispatch(.keepSessionsToggle)
        XCTAssertTrue(KeepSessionsSetting.isOn)
        let on = try XCTUnwrap(m.notifications.notifications.last)
        XCTAssertTrue(on.body.contains("stops when you quit"), on.body)
        XCTAssertTrue(on.body.contains("starts after you quit and open SigmaShake Desktop again"), on.body)
        XCTAssertFalse(on.body.contains("applies now"), on.body)
        XCTAssertFalse(on.body.contains("Restart SigmaShake Desktop to keep it"), "a restart does not keep it")

        AppContext.shared.dispatch(.keepSessionsToggle)
        let off = try XCTUnwrap(m.notifications.notifications.last)
        XCTAssertTrue(off.body.contains("applies now"), off.body)
    }

    func testTheMenuRowSaysAppliesAfterQuitAndReopenWhileAChildHasPipesAndTheSettingIsOn() throws {
        try requireDeveloperIdLane()
        let m = AppContextFixture.install()
        m.supervisor.pipeBoundChildrenRunning = true
        KeepSessionsSetting.isOn = true
        let pending = MenuBarController().buildMenu().items.first {
            $0.title == "Keep terminal sessions after quit (applies after quit and reopen)"
        }
        XCTAssertNotNil(pending)
        XCTAssertEqual(pending?.state, .on)
        XCTAssertEqual(pending?.representedObject as? AppAction, .keepSessionsToggle)

        KeepSessionsSetting.isOn = false
        XCTAssertNotNil(row(MenuBarController().buildMenu()))
    }

    func testDispatchDoesNothingOnMas() {
        setenv("MAS_BUILD", "1", 1)
        let m = AppContextFixture.install()
        AppContext.shared.dispatch(.keepSessionsToggle)
        XCTAssertFalse(KeepSessionsSetting.isOn, "a store build has no such setting")
        XCTAssertTrue(m.notifications.notifications.isEmpty)
    }

    func testTheGeneratedActionMapsToTheShellActionAndTheContractLanes() {
        XCTAssertEqual(SSFWAction.keepSessionsToggle.appAction, .keepSessionsToggle)
        XCTAssertEqual(SSFWAction.keepSessionsToggle.rawValue, AppAction.keepSessionsToggle.rawValue)
        XCTAssertEqual(SSFWAction.keepSessionsToggle.capability, "keep-sessions-setting")
        XCTAssertNil(SSFWAction.keepSessionsToggle.unsupportedCode(lane: .dev))
        XCTAssertNil(SSFWAction.keepSessionsToggle.unsupportedCode(lane: .direct))
        XCTAssertEqual(SSFWAction.keepSessionsToggle.unsupportedCode(lane: .mas), .unsupportedLane)
    }

    func testDispatchGeneratedRunsTheToggleOnTheDirectLane() throws {
        try requireDeveloperIdLane()
        let m = AppContextFixture.install()
        XCTAssertTrue(AppContext.shared.dispatchGenerated(.keepSessionsToggle, lane: .direct))
        XCTAssertTrue(KeepSessionsSetting.isOn)
        XCTAssertEqual(m.supervisor.log.count("applyKeepSessions"), 1)
        XCTAssertEqual(m.notifications.notifications.last?.id, "keep-sessions-toggle")
    }

    func testDispatchGeneratedRefusesTheToggleOnTheMasLane() {
        let m = AppContextFixture.install()
        XCTAssertFalse(AppContext.shared.dispatchGenerated(.keepSessionsToggle, lane: .mas))
        XCTAssertFalse(KeepSessionsSetting.isOn)
        XCTAssertEqual(m.supervisor.log.count("applyKeepSessions"), 0)
        XCTAssertTrue(m.notifications.notifications.isEmpty)
    }

    func testDispatchGeneratedOnAStoreBuildChangesNothing() {
        setenv("MAS_BUILD", "1", 1)
        let m = AppContextFixture.install()
        XCTAssertFalse(AppContext.shared.dispatchGenerated(.keepSessionsToggle), "the build lane is mas")
        XCTAssertFalse(KeepSessionsSetting.isOn)
        XCTAssertEqual(m.supervisor.log.count("applyKeepSessions"), 0)
        XCTAssertTrue(m.notifications.notifications.isEmpty)
    }

    func testTheMenuShowsAnUncheckedRowByDefaultAndACheckedRowWhenOn() throws {
        try requireDeveloperIdLane()
        let off = try XCTUnwrap(row(MenuBarController().buildMenu()))
        XCTAssertEqual(off.state, .off)
        XCTAssertEqual(off.representedObject as? AppAction, .keepSessionsToggle)

        KeepSessionsSetting.isOn = true
        let on = try XCTUnwrap(row(MenuBarController().buildMenu()))
        XCTAssertEqual(on.state, .on)
    }

    func testTheMenuRowShowsWithoutALoginItemToo() throws {
        try requireDeveloperIdLane()
        AppContext.shared.loginItem = nil
        XCTAssertNotNil(row(MenuBarController().buildMenu()))
    }

    func testTheMenuHidesTheRowOnMas() {
        setenv("MAS_BUILD", "1", 1)
        XCTAssertNil(row(MenuBarController().buildMenu()))
    }
}
