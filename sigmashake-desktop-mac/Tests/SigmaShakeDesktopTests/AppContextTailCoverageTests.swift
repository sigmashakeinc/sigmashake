import AppKit
import Darwin
import WebKit
import XCTest

@testable import SigmaShakeDesktop

@MainActor
final class AppContextTailCoverageTests: SSDTestCase {

    func testShutdownCleanupTearsDownEverySubsystem() {
        let m = AppContextFixture.install()
        AppContext.shared.shutdownCleanup()
        XCTAssertTrue(m.dockBadge.log.contains("stop"))
        XCTAssertTrue(m.supervisor.log.contains("stop"))
        XCTAssertTrue(m.menuBar.log.contains("remove"))
        XCTAssertTrue(m.singleInstance.log.contains("release"))
    }

    func testDispatchWindowCommandsAreHeadlessNoOps() {
        AppContextFixture.install()
        XCTAssertNil(NSApp.keyWindow, "headless: no key window")
        AppContext.shared.dispatch(.closeWindow)
        AppContext.shared.dispatch(.minimize)
        AppContext.shared.dispatch(.zoom)
    }

    func testDispatchNewWindowShowsMain() {
        let m = AppContextFixture.install()
        AppContext.shared.dispatch(.newWindow)
        XCTAssertTrue(m.windows.log.contains("showMain"))
        XCTAssertEqual(m.windows.lastShowMainPath, "")
    }

    func testDispatchToggleDevtoolsPostsNotification() {
        AppContextFixture.install()
        var fired = false
        let obs = NotificationCenter.default.addObserver(
            forName: .ssgToggleDevtools, object: nil, queue: nil
        ) { _ in fired = true }
        defer { NotificationCenter.default.removeObserver(obs) }
        AppContext.shared.dispatch(.toggleDevtools)
        XCTAssertTrue(fired, "toggleDevtools must post .ssgToggleDevtools for the WebViewController")
    }

    func testDispatchAutostartToggleFlipsAndNotifies() {
        let m = AppContextFixture.install()
        m.loginItem.isEnabled = false
        AppContext.shared.dispatch(.autostartToggle)
        XCTAssertTrue(m.loginItem.isEnabled, "toggle from off must enable")
        XCTAssertTrue(m.loginItem.log.contains("setEnabled"))
        XCTAssertTrue(m.menuBar.log.contains("refresh"))
        let toast = m.notifications.notifications.first { $0.id == "autostart-toggle" }
        XCTAssertNotNil(toast)
        XCTAssertEqual(toast?.title, "Start at Login enabled")

        AppContext.shared.dispatch(.autostartToggle)
        XCTAssertFalse(m.loginItem.isEnabled)
        XCTAssertTrue(
            m.notifications.notifications.contains { $0.title == "Start at Login disabled" })
    }

    func testAboutAlertCarriesVersionAndBundle() {
        let alert = AppContext.shared.aboutAlert()
        XCTAssertEqual(alert.messageText, "About SigmaShake Desktop")
        XCTAssertTrue(alert.informativeText.contains("Version"))
        XCTAssertTrue(alert.informativeText.contains("sigmashake.com"))
        XCTAssertEqual(alert.buttons.first?.title, "OK")
    }

    func testRPCBridgeConfigurationInjectsNoMASSeedOnAnyLane() {
        let bridge = RPCBridge()
        let plain = bridge.configuration(for: "wizard")
        let plainSources = plain.userContentController.userScripts.map(\.source)

        setenv("MAS_BUILD", "1", 1)
        defer { unsetenv("MAS_BUILD") }
        let mas = bridge.configuration(for: "wizard")
        let masScripts = mas.userContentController.userScripts
        XCTAssertEqual(
            masScripts.count, plainSources.count,
            "the MAS build injects no extra document-start script into the wizard")
        XCTAssertFalse(
            masScripts.contains { $0.source.contains("__SSG_MAS") },
            "no MAS global in the wizard or setup view")
    }

    func testAcquireYieldsWhenLockHeldByAnother() {
        let lockPath = (Paths.sigmashakeHome() as NSString)
            .appendingPathComponent("desktop-mac.lock")
        try? FileManager.default.createDirectory(
            atPath: (lockPath as NSString).deletingLastPathComponent,
            withIntermediateDirectories: true)
        let held = open(lockPath, O_CREAT | O_RDWR, 0o644)
        XCTAssertGreaterThanOrEqual(held, 0, "could not open the lock file to hold it")
        XCTAssertEqual(flock(held, LOCK_EX | LOCK_NB), 0, "test must own the lock first")
        defer {
            flock(held, LOCK_UN)
            close(held)
        }

        let controller = SingleInstanceController()
        XCTAssertFalse(
            controller.acquire(),
            "a second instance must yield when the lock is already held")
    }
}
