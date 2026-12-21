import AppKit
import WebKit
import XCTest

@testable import SigmaShakeDesktop

@MainActor
final class WindowManagerMASCoverageTests: SSDTestCase {
    override func tearDown() {
        unsetenv("MAS_BUILD")
        super.tearDown()
    }

    func testMasDashboardConfigurationInjectsTheMasFlagAndNoStoreBridge() {
        setenv("MAS_BUILD", "1", 1)
        XCTAssertTrue(SsgPath.isMAS, "precondition: MAS_BUILD=1 → isMAS true in the #else arm")

        let config = WindowManager.dashboardConfiguration(gateway: SsfwGateway.main(opacity: { _ in }))
        let scripts = config.userContentController.userScripts
        let seed = scripts.first { $0.source.contains("window.__SSG_MAS__ = true") }
        XCTAssertNotNil(seed, "the MAS flag user-script must be injected at document start")
        XCTAssertEqual(seed?.injectionTime, .atDocumentStart)
        XCTAssertEqual(seed?.isForMainFrameOnly, true)
        XCTAssertEqual(seed?.source.contains("window.__SSG_MAS_PLATFORM__ = \"mac\""), true)
        XCTAssertEqual(scripts.count, 1, "no purchase bridge script: the app is free")
    }

    func testDirectDashboardConfigurationInjectsNoScript() {
        XCTAssertFalse(SsgPath.isMAS)
        let config = WindowManager.dashboardConfiguration(gateway: SsfwGateway.main(opacity: { _ in }))
        XCTAssertTrue(config.userContentController.userScripts.isEmpty)
    }

    func testShowMainOnMasOpensTheDashboardWindow() {
        setenv("MAS_BUILD", "1", 1)
        let sup = MockSupervisor()
        sup.handles = DaemonHandles(dashboardPort: 8765, adopted: false, daemonPID: 1, servePID: 2)
        AppContext.shared.supervisor = sup
        sandbox.writeDashboardToken("mas-tok")

        let wm = WindowManager()
        wm.showMain(path: "")
        XCTAssertTrue(wm.hasMainWindow)
    }
}
