import AppKit
import Foundation
import XCTest

@testable import SigmaShakeDesktop

final class AppContextDispatchTests: SSDTestCase {

    func testDispatchOpenShowsMainWithEmptyPath() {
        let m = AppContextFixture.install()
        AppContext.shared.dispatch(.open)
        XCTAssertEqual(m.windows.log.count("showMain"), 1)
        XCTAssertEqual(m.windows.lastShowMainPath, "")
    }

    func testDispatchWorkspaceShowsWorkspacePath() {
        let m = AppContextFixture.install()
        AppContext.shared.dispatch(.workspace)
        XCTAssertTrue(m.windows.log.contains("showMain"))
        XCTAssertEqual(m.windows.lastShowMainPath, "/plugins/workspace/")
    }

    func testDispatchPluginsShowsPluginsPath() {
        let m = AppContextFixture.install()
        AppContext.shared.dispatch(.plugins)
        XCTAssertTrue(m.windows.log.contains("showMain"))
        XCTAssertEqual(m.windows.lastShowMainPath, "/plugins")
    }

    func testDispatchReloadCallsReloadMain() {
        let m = AppContextFixture.install()
        AppContext.shared.dispatch(.reload)
        XCTAssertTrue(m.windows.log.contains("reloadMain"))
        XCTAssertEqual(m.windows.log.count("reloadMain"), 1)
    }

    func testDispatchWizardShowsWizard() {
        let m = AppContextFixture.install()
        AppContext.shared.dispatch(.wizard)
        XCTAssertTrue(m.windows.log.contains("showWizard"))
        XCTAssertNil(m.windows.lastShowMainPath)
    }

    func testDispatchFeedbackShowsSupportPath() {
        let m = AppContextFixture.install()
        AppContext.shared.dispatch(.feedback)
        XCTAssertTrue(m.windows.log.contains("showMain"))
        XCTAssertEqual(m.windows.lastShowMainPath, "/support")
    }

    func testDispatchNewWindowShowsMainWithEmptyPath() {
        let m = AppContextFixture.install()
        AppContext.shared.dispatch(.newWindow)
        XCTAssertTrue(m.windows.log.contains("showMain"))
        XCTAssertEqual(m.windows.lastShowMainPath, "")
    }

    func testDispatchApplyUpdateChecksForUpdates() {
        let m = AppContextFixture.install()
        AppContext.shared.dispatch(.applyUpdate)
        XCTAssertTrue(m.updater.log.contains("checkForUpdates"))
        XCTAssertEqual(m.updater.log.count("checkForUpdates"), 1)
    }

    func testDispatchUpdateSsgOpensUpdateFlowOffMAS() {
        XCTAssertFalse(SsgPath.isMAS, "precondition: default sandbox is non-MAS")
        let m = AppContextFixture.install()
        AppContext.shared.dispatch(.updateSsg)
        XCTAssertTrue(m.windows.log.contains("showMain"))
        XCTAssertEqual(m.windows.lastShowMainPath, "/?update=ssg")
    }

    func testDispatchUpdateSsgLandsOnRootUnderMAS() {
        setenv("MAS_BUILD", "1", 1)
        defer { unsetenv("MAS_BUILD") }
        XCTAssertTrue(SsgPath.isMAS, "precondition: MAS gate is armed for this test")
        let m = AppContextFixture.install()
        AppContext.shared.dispatch(.updateSsg)
        XCTAssertTrue(m.windows.log.contains("showMain"))
        XCTAssertEqual(
            m.windows.lastShowMainPath, "/",
            "MAS build must not route to the /?update=ssg self-update flow (2.4.5(vii))")
    }

    func testDispatchAutostartToggleFromDisabledEnables() {
        let m = AppContextFixture.install()
        m.loginItem.isEnabled = false

        AppContext.shared.dispatch(.autostartToggle)

        XCTAssertTrue(m.loginItem.log.contains("setEnabled"))
        XCTAssertTrue(m.loginItem.isEnabled)
        XCTAssertTrue(m.menuBar.log.contains("refresh"))
        XCTAssertFalse(m.notifications.notifications.isEmpty)
        let note = m.notifications.notifications.last!
        XCTAssertEqual(note.id, "autostart-toggle")
        XCTAssertEqual(note.title, "Start at Login enabled")
        XCTAssertTrue(note.body.contains("will start automatically"))
    }

    func testDispatchAutostartToggleFromEnabledDisables() {
        let m = AppContextFixture.install()
        m.loginItem.isEnabled = true

        AppContext.shared.dispatch(.autostartToggle)

        XCTAssertTrue(m.loginItem.log.contains("setEnabled"))
        XCTAssertFalse(m.loginItem.isEnabled)
        XCTAssertTrue(m.menuBar.log.contains("refresh"))
        XCTAssertFalse(m.notifications.notifications.isEmpty)
        let note = m.notifications.notifications.last!
        XCTAssertEqual(note.id, "autostart-toggle")
        XCTAssertEqual(note.title, "Start at Login disabled")
        XCTAssertTrue(note.body.contains("will not start automatically"))
    }

    func testDispatchAutostartToggleWithNoLoginItemIsNoop() {
        let m = AppContextFixture.install()
        AppContext.shared.loginItem = nil

        AppContext.shared.dispatch(.autostartToggle)

        XCTAssertFalse(m.menuBar.log.contains("refresh"))
        XCTAssertTrue(m.notifications.notifications.isEmpty)
        XCTAssertEqual(m.notifications.log.count("notify"), 0)
    }

    func testDispatchToggleDevtoolsPostsNotification() {
        AppContextFixture.install()
        let exp = expectation(description: "ssg.toggleDevtools posted")
        let observer = NotificationCenter.default.addObserver(
            forName: .ssgToggleDevtools, object: nil, queue: nil
        ) { _ in
            exp.fulfill()
        }
        defer { NotificationCenter.default.removeObserver(observer) }

        AppContext.shared.dispatch(.toggleDevtools)

        wait(for: [exp], timeout: 2.0)
    }

    func testToggleDevtoolsNotificationNameIsStable() {
        XCTAssertEqual(Notification.Name.ssgToggleDevtools.rawValue, "ssg.toggleDevtools")
        XCTAssertEqual(Notification.Name.ssgRetryStartup.rawValue, "ssg.retryStartup")
    }

    func testDispatchSafeActionsWithAllSlotsNilDoNotCrash() {
        AppContextFixture.clear()
        AppContext.shared.dispatch(.open)
        AppContext.shared.dispatch(.workspace)
        AppContext.shared.dispatch(.plugins)
        AppContext.shared.dispatch(.reload)
        AppContext.shared.dispatch(.wizard)
        AppContext.shared.dispatch(.feedback)
        AppContext.shared.dispatch(.newWindow)
        AppContext.shared.dispatch(.applyUpdate)
        AppContext.shared.dispatch(.autostartToggle)
        AppContext.shared.dispatch(.toggleDevtools)
        XCTAssertNil(AppContext.shared.windows)
    }

    func testShutdownCleanupTearsDownSubsystemsInOrder() {
        let m = AppContextFixture.install()
        m.supervisor.handles = DaemonHandles(
            dashboardPort: 8765, adopted: false, daemonPID: 1, servePID: 2)

        AppContext.shared.shutdownCleanup()

        XCTAssertTrue(m.dockBadge.log.contains("stop"))
        XCTAssertTrue(m.supervisor.log.contains("stop"))
        XCTAssertFalse(m.supervisor.log.contains("detach"))
        XCTAssertTrue(m.menuBar.log.contains("remove"))
        XCTAssertTrue(m.singleInstance.log.contains("release"))

        XCTAssertNil(m.supervisor.handles)
    }

    func testShutdownCleanupWithNilSlotsIsNoop() {
        AppContextFixture.clear()
        AppContext.shared.shutdownCleanup()
        XCTAssertNil(AppContext.shared.supervisor)
        XCTAssertNil(AppContext.shared.dockBadge)
        XCTAssertNil(AppContext.shared.menuBar)
        XCTAssertNil(AppContext.shared.singleInstance)
    }

    func testAboutAlertContent() {
        AppContextFixture.install()
        let alert = AppContext.shared.aboutAlert()

        XCTAssertEqual(alert.alertStyle, .informational)
        XCTAssertEqual(alert.messageText, "About SigmaShake Desktop")

        let info = alert.informativeText
        XCTAssertTrue(info.contains("SigmaShake Desktop"))
        XCTAssertTrue(info.contains("Version \(AppContext.shared.version)"))
        XCTAssertTrue(info.contains("https://sigmashake.com"))
        XCTAssertTrue(info.contains("Bundle: \(AppVersion.bundleIdentifier)"))
        XCTAssertTrue(info.contains("AI agent governance dashboard."))

        XCTAssertEqual(alert.buttons.count, 1)
        XCTAssertEqual(alert.buttons.first?.title, "OK")
    }

    func testAboutAlertVersionMatchesAppVersionCurrent() {
        AppContextFixture.install()
        XCTAssertEqual(AppContext.shared.version, AppVersion.current)
        let alert = AppContext.shared.aboutAlert()
        XCTAssertTrue(alert.informativeText.contains(AppVersion.current))
    }

    func testDashboardPortReflectsSupervisorHandles() {
        let m = AppContextFixture.install()
        m.supervisor.handles = DaemonHandles(
            dashboardPort: 8765, adopted: false, daemonPID: 1, servePID: 2)
        XCTAssertEqual(AppContext.shared.dashboardPort, 8765)
    }

    func testDashboardPortReflectsCustomPort() {
        let m = AppContextFixture.install()
        m.supervisor.handles = DaemonHandles(
            dashboardPort: 59123, adopted: true, daemonPID: 10, servePID: 20)
        XCTAssertEqual(AppContext.shared.dashboardPort, 59123)
    }

    func testDashboardPortNilWhenNoHandles() {
        let m = AppContextFixture.install()
        m.supervisor.handles = nil
        XCTAssertNil(AppContext.shared.dashboardPort)
    }

    func testDashboardPortNilWhenNoSupervisor() {
        AppContextFixture.install()
        AppContext.shared.supervisor = nil
        XCTAssertNil(AppContext.shared.dashboardPort)
    }

    func testLastSetupStatusIsClearedByFixture() {
        AppContextFixture.install()
        AppContext.shared.lastSetupStatus = ["k": "v"]
        XCTAssertNotNil(AppContext.shared.lastSetupStatus)
        AppContextFixture.clear()
        XCTAssertNil(AppContext.shared.lastSetupStatus)
    }
}
