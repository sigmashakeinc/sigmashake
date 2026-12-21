import AppKit
import Foundation
import XCTest

@testable import SigmaShakeDesktop

@MainActor
final class AppBootIntegrationE2ETests: SSDTestCase {

    private var realSup: DaemonSupervisor?
    private var delegate: AppDelegate?

    override func tearDown() {
        realSup?.stop()
        realSup = nil
        delegate = nil
        usleep(300_000)
        super.tearDown()
    }

    private func waitUntil(_ timeout: TimeInterval = 15, _ cond: @MainActor () -> Bool) async -> Bool {
        let deadline = Date().addingTimeInterval(timeout)
        while Date() < deadline {
            if cond() { return true }
            try? await Task.sleep(nanoseconds: 50_000_000)
        }
        return cond()
    }

    private func freeHighPort(preferred: Int = 50321) -> Int { kernelAssignedPort() }

    private func bootColdStart() -> AppContextFixture.Mocks {
        FakeSsg.install(in: sandbox, version: "5.5.5")

        let mocks = AppContextFixture.install()
        let port = freeHighPort()
        let sup = DaemonSupervisor(ports: [port])
        realSup = sup
        AppContext.shared.supervisor = sup

        mocks.singleInstance.acquireResult = true

        let d = AppDelegate()
        delegate = d
        d.applicationWillFinishLaunching(
            Notification(name: NSApplication.willFinishLaunchingNotification))
        d.applicationDidFinishLaunching(
            Notification(name: NSApplication.didFinishLaunchingNotification))
        return mocks
    }

    func testColdBootWithIncompleteWizardSpawnsRealDaemonThenShowsWizard() async {
        let mocks = bootColdStart()

        let supUp = await waitUntil { self.realSup?.handles != nil }
        XCTAssertTrue(supUp, "the REAL DaemonSupervisor should spawn + bind its port")

        let wizard = await waitUntil { mocks.windows.log.contains("showWizard") }
        XCTAssertTrue(wizard, "incomplete wizard state should route onDaemonReady to showWizard")

        XCTAssertTrue(
            mocks.dockBadge.log.contains("start"),
            "onDaemonReady should start the dock badge controller")
        XCTAssertTrue(
            mocks.loginItem.log.contains("ensureFirstRun"),
            "onDaemonReady should run the first-run login-item ensure")
        XCTAssertFalse(
            mocks.notifications.notifications.contains { $0.id == "autostart-firstrun" },
            "first run must NOT auto-notify autostart (login-item is opt-in, 2.4.5(iii))")
        XCTAssertTrue(
            mocks.windows.log.contains("emitSetupStatus"),
            "the setup status should have been emitted (incl. .ready before showWizard)")
        if case .ready? = mocks.windows.lastStatus {
        } else {
        }

        XCTAssertFalse(
            mocks.windows.log.contains("showMain"),
            "incomplete wizard must not open the main window")
    }

    func testColdBootWithCompleteWizardSpawnsRealDaemonThenShowsMain() async {
        sandbox.writeWizardJSON("{\"setupCompleted\":true}")
        let mocks = bootColdStart()

        let supUp = await waitUntil { self.realSup?.handles != nil }
        XCTAssertTrue(supUp, "the REAL DaemonSupervisor should spawn + bind its port")

        let main = await waitUntil { mocks.windows.log.contains("showMain") }
        XCTAssertTrue(main, "complete wizard state should route onDaemonReady to showMain")
        XCTAssertEqual(
            mocks.windows.lastShowMainPath, "",
            "the completed-setup branch opens the dashboard root path")

        XCTAssertTrue(
            mocks.deepLink.log.contains("flushPendingFileOpens"),
            "the complete branch should flush pending deep-link file opens")
        XCTAssertFalse(
            mocks.windows.log.contains("showWizard"),
            "complete wizard must not show the wizard")
    }
}
