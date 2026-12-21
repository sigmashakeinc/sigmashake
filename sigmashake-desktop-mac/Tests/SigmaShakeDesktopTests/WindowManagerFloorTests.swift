import AppKit
import Foundation
import WebKit
import XCTest

@testable import SigmaShakeDesktop

@MainActor
final class WindowManagerFloorTests: SSDTestCase {
    private var savedProvider: (() -> Bool)!
    private var savedActivateApp: (() -> Void)!

    override func setUpWithError() throws {
        try super.setUpWithError()
        savedProvider = desktopReduceTransparencyProvider
        savedActivateApp = AppActivator.activateApp
        desktopReduceTransparencyProvider = { false }
        windowsBefore = Set(NSApp.windows.map { ObjectIdentifier($0) })
    }

    override func tearDown() {
        desktopReduceTransparencyProvider = savedProvider
        AppActivator.activateApp = savedActivateApp
        super.tearDown()
    }

    private var windowsBefore: Set<ObjectIdentifier> = []

    private func dashboardWindow() -> NSWindow? {
        NSApp.windows.first { $0.title == "SigmaShake Desktop" && !windowsBefore.contains(ObjectIdentifier($0)) }
    }

    private func spin(_ seconds: TimeInterval = 3, until condition: () -> Bool) -> Bool {
        let end = Date().addingTimeInterval(seconds)
        while Date() < end {
            if condition() { return true }
            RunLoop.current.run(mode: .default, before: Date().addingTimeInterval(0.02))
        }
        return condition()
    }

    private func supervisorWithPort() -> MockSupervisor {
        let sup = MockSupervisor()
        sup.handles = DaemonHandles(dashboardPort: 8765, adopted: false, daemonPID: 1, servePID: 2)
        AppContext.shared.supervisor = sup
        return sup
    }

    func testNoDaemonKicksTheSupervisorAndReopensTheDashboard() {
        let mocks = AppContextFixture.install()
        mocks.supervisor.handles = nil
        let wm = WindowManager()
        wm.showMain(path: "/plugins")
        XCTAssertTrue(
            spin { mocks.windows.lastShowMainPath == "/plugins" },
            "after the supervisor started, the dashboard must open at the asked path")
        XCTAssertEqual(mocks.supervisor.log.count("start"), 1)
    }

    func testAFailedKickShowsTheSupervisorError() {
        let mocks = AppContextFixture.install()
        mocks.supervisor.handles = nil
        mocks.supervisor.startResult = .failure(
            SupervisorError(kind: .spawnFailed, stage: .daemonSpawnFailed, detail: "the daemon did not spawn"))
        let wm = WindowManager()
        wm.showMain(path: "")
        XCTAssertTrue(spin { mocks.windows.lastStatus != nil })
        guard case .error(let stage, let message)? = mocks.windows.lastStatus else {
            return XCTFail("expected an error status, got \(String(describing: mocks.windows.lastStatus))")
        }
        XCTAssertEqual(stage, .daemonSpawnFailed)
        XCTAssertEqual(message, "the daemon did not spawn")
    }

    func testAnUnexpectedKickErrorShowsADaemonFailure() {
        struct Boom: Error, CustomStringConvertible { var description: String { "boom" } }
        let mocks = AppContextFixture.install()
        mocks.supervisor.handles = nil
        mocks.supervisor.startResult = .failure(Boom())
        let wm = WindowManager()
        wm.showMain(path: "")
        XCTAssertTrue(spin { mocks.windows.lastStatus != nil })
        guard case .error(let stage, let message)? = mocks.windows.lastStatus else {
            return XCTFail("expected an error status")
        }
        XCTAssertEqual(stage, .daemonFailed)
        XCTAssertEqual(message, "boom")
    }

    func testReduceTransparencyTurnsTheOpenDashboardOpaque() throws {
        _ = supervisorWithPort()
        let wm = WindowManager()
        wm.showMain(path: "")
        let window = try XCTUnwrap(dashboardWindow())
        XCTAssertFalse(window.isOpaque, "the glass default makes the dashboard translucent")
        desktopReduceTransparencyProvider = { true }
        NSWorkspace.shared.notificationCenter.post(
            name: NSWorkspace.accessibilityDisplayOptionsDidChangeNotification, object: nil)
        XCTAssertTrue(spin { window.isOpaque }, "the accessibility setting must win at once")
        wm.closeWizard()
    }

    func testAnOpacityPresetReachesTheOpenWindowAndTheSavedChoice() throws {
        _ = supervisorWithPort()
        let wm = WindowManager()
        wm.showMain(path: "")
        let window = try XCTUnwrap(dashboardWindow())
        wm.setMainWindowOpacity(0.5)
        XCTAssertEqual(persistedDesktopWindowOpacity(), "0.5")
        XCTAssertFalse(window.isOpaque)
        wm.setMainWindowOpacity(1.0)
        XCTAssertEqual(persistedDesktopWindowOpacity(), "1.0")
        XCTAssertTrue(window.isOpaque, "a preset of 1.0 turns the glass off")
    }

    func testAPresetWithNoWindowIsSavedUnlessAccessibilityWins() {
        let wm = WindowManager()
        wm.setMainWindowOpacity(0.35)
        XCTAssertEqual(persistedDesktopWindowOpacity(), "0.35")
        desktopReduceTransparencyProvider = { true }
        wm.setMainWindowOpacity(0.8)
        XCTAssertEqual(persistedDesktopWindowOpacity(), "0.35", "reduce transparency keeps the saved value")
    }

    func testTheTerminalNavigationOpensTheDashboardAndRaisesTheApp() {
        _ = supervisorWithPort()
        var raised = 0
        AppActivator.activateApp = { raised += 1 }
        let wm = WindowManager()
        wm.navigateToTerminal(sessionId: "")
        XCTAssertTrue(wm.hasMainWindow)
        wm.navigateToTerminal(sessionId: "desktop-exec")
        XCTAssertEqual(raised, 2, "each navigation raises the app")
        XCTAssertTrue(wm.hasMainWindow)
    }

    func testClosingTheDashboardWindowDropsIt() throws {
        _ = supervisorWithPort()
        let wm = WindowManager()
        wm.showMain(path: "")
        let window = try XCTUnwrap(dashboardWindow())
        window.close()
        XCTAssertFalse(wm.hasMainWindow)
    }

    func testTheDashboardRebuildsItsUrlFromTheLivePort() throws {
        let sup = supervisorWithPort()
        sandbox.writeDashboardToken("reload-token")
        let wm = WindowManager()
        wm.showMain(path: "/plugins")
        let window = try XCTUnwrap(dashboardWindow())
        let controller = try XCTUnwrap(window.delegate as? WebViewController)
        let url = try XCTUnwrap(controller.downloadDelegate.reloadURL?())
        XCTAssertEqual(url.host, "127.0.0.1")
        XCTAssertEqual(url.port, 8765)
        XCTAssertEqual(url.path, "/plugins")
        XCTAssertTrue(url.absoluteString.contains("token=reload-token"), url.absoluteString)
        sup.handles = nil
        XCTAssertNil(controller.downloadDelegate.reloadURL?(), "with no serve there is no URL to reload")
    }
}
