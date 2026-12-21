import AppKit
import Foundation
import XCTest

@testable import SigmaShakeDesktop

@MainActor
final class DesktopWiringIntegrationTests: SSDTestCase {
    private var mocks: AppContextFixture.Mocks!

    override func setUpWithError() throws {
        try super.setUpWithError()
        mocks = AppContextFixture.install()
    }

    override func tearDown() {
        mocks = nil
        super.tearDown()
    }

    func testWorkspaceActionRoutesToWindowManagerWithPluginPath() {
        AppContext.shared.dispatch(.workspace)
        XCTAssertTrue(
            mocks.windows.log.contains("showMain"),
            "workspace intent must reach WindowManager.showMain")
        XCTAssertEqual(
            mocks.windows.lastShowMainPath, "/plugins/workspace/",
            "workspace must navigate the main window to the workspace plugin")
    }

    func testReloadAndWizardRouteToDistinctWindowManagerMethods() {
        AppContext.shared.dispatch(.reload)
        AppContext.shared.dispatch(.wizard)
        XCTAssertTrue(mocks.windows.log.contains("reloadMain"))
        XCTAssertTrue(mocks.windows.log.contains("showWizard"))
        XCTAssertFalse(
            mocks.windows.log.contains("showMain"),
            "reload/wizard must not navigate the dashboard")
    }

    func testApplyUpdateActionDrivesUpdater() {
        AppContext.shared.dispatch(.applyUpdate)
        XCTAssertTrue(
            mocks.updater.log.contains("checkForUpdates"),
            "applyUpdate must reach UpdaterControlling.checkForUpdates")
        XCTAssertFalse(mocks.windows.log.contains("reloadMain"))
    }

    func testAutostartToggleFlipsLoginItemRefreshesMenuAndNotifies() {
        XCTAssertFalse(mocks.loginItem.isEnabled, "precondition: login item starts off")
        AppContext.shared.dispatch(.autostartToggle)

        XCTAssertTrue(
            mocks.loginItem.isEnabled,
            "toggle must flip the login item on")
        XCTAssertTrue(
            mocks.menuBar.log.contains("refresh"),
            "toggle must refresh the menu-bar so the row reflects the new state")
        XCTAssertEqual(
            mocks.notifications.notifications.count, 1,
            "toggle must post exactly one confirming notification")
        XCTAssertEqual(
            mocks.notifications.notifications.first?.title,
            "Start at Login enabled")
    }

    func testShutdownCleanupTearsDownEveryExternalStateOwner() {
        AppContext.shared.shutdownCleanup()
        XCTAssertTrue(
            mocks.dockBadge.log.contains("stop"),
            "shutdown must stop the dock-badge poller")
        XCTAssertTrue(
            mocks.supervisor.log.contains("stop"),
            "a plain quit must stop the daemon supervisor (ssg serve ends by default)")
        XCTAssertFalse(
            mocks.supervisor.log.contains("detach"),
            "a plain quit must NOT detach unless the user keeps terminal sessions")
        XCTAssertTrue(
            mocks.menuBar.log.contains("remove"),
            "shutdown must remove the menu-bar item")
        XCTAssertTrue(
            mocks.singleInstance.log.contains("release"),
            "shutdown must release the single-instance lock")
    }
}
