import AppKit
import Foundation
import ServiceManagement
import XCTest

@testable import SigmaShakeDesktop

@MainActor
final class LoginItemSeamTests: SSDTestCase {

    private final class FakeService {
        var status: SMAppService.Status
        var calls: [String] = []
        var failRegister = false
        init(status: SMAppService.Status) { self.status = status }
    }

    private var runningPath: String { (Bundle.main.bundlePath as NSString).standardizingPath }

    private func makeController(
        status: SMAppService.Status, target: LoginItemPolicy.Target = .runningBundle
    ) -> (LoginItemController, FakeService) {
        let fake = FakeService(status: status)
        let controller = LoginItemController()
        controller.targetProvider = { target }
        controller.serviceStatus = { fake.status }
        controller.registerService = {
            fake.calls.append("register")
            if fake.failRegister { throw NSError(domain: "test", code: 1) }
            fake.status = .enabled
        }
        controller.unregisterService = {
            fake.calls.append("unregister")
            fake.status = .notRegistered
        }
        return (controller, fake)
    }

    private func savePrefs(
        autostart: Bool?, status: String? = nil, registeredPath: String? = nil
    ) {
        var prefs = DesktopPrefs()
        prefs.autostart = autostart
        prefs.autostartStatus = status
        prefs.autostartRegisteredPath = registeredPath
        DesktopPrefs.save(prefs)
    }

    func testTheLiveServiceDefaultsReadTheRealItem() {
        XCTAssertEqual(LoginItemController.liveServiceStatus(), SMAppService.mainApp.status)
    }

    func testTheUnregisterDefaultOfAnItemThatNeverExistedThrowsOrSucceedsWithoutRegistering() throws {
        try XCTSkipIf(
            LoginItemUninstall.isRegistered(SMAppService.mainApp.status),
            "the test host owns a login item: this test must not remove it")
        _ = try? LoginItemController.liveUnregister()
        XCTAssertFalse(LoginItemUninstall.isRegistered(SMAppService.mainApp.status))
    }

    func testAnItemThatTheUserRemovedKeepsAutostartOff() {
        savePrefs(autostart: true, status: "enabled", registeredPath: runningPath)
        let (controller, fake) = makeController(status: .notRegistered)
        controller.ensureFirstRun()
        XCTAssertEqual(DesktopPrefs.load().autostart, false, "the removal of the user is kept")
        XCTAssertEqual(DesktopPrefs.load().autostartStatus, "notRegistered")
        XCTAssertTrue(fake.calls.isEmpty, "a removed item is never registered again")
    }

    func testAnItemThatWaitsForApprovalIsLeftAlone() {
        savePrefs(autostart: true, status: "requiresApproval")
        let (controller, fake) = makeController(status: .requiresApproval)
        controller.ensureFirstRun()
        XCTAssertTrue(fake.calls.isEmpty)
        XCTAssertEqual(DesktopPrefs.load().autostart, true)
    }

    func testALostItemIsRegisteredAgainAndItsPathIsRecorded() {
        savePrefs(autostart: true, status: "notFound")
        let (controller, fake) = makeController(status: .notFound)
        controller.ensureFirstRun()
        XCTAssertEqual(fake.calls, ["register"])
        XCTAssertEqual(DesktopPrefs.load().autostartRegisteredPath, runningPath)
    }

    func testAnItemOfAnotherPathIsRegisteredAgain() {
        savePrefs(autostart: true, status: "enabled", registeredPath: "/Volumes/Build/SigmaShake Desktop.app")
        let (controller, fake) = makeController(status: .enabled)
        controller.ensureFirstRun()
        XCTAssertEqual(fake.calls, ["unregister", "register"])
        XCTAssertEqual(DesktopPrefs.load().autostartRegisteredPath, runningPath)
    }

    func testAnItemWithTheRightPathNeedsNoRepair() {
        savePrefs(autostart: true, status: "enabled", registeredPath: runningPath)
        let (controller, fake) = makeController(status: .enabled)
        controller.ensureFirstRun()
        XCTAssertTrue(fake.calls.isEmpty)
    }

    func testABuildCopyRemovesItsOwnItemWhenAnInstalledCopyOwnsIt() {
        savePrefs(autostart: true, status: "enabled")
        let (controller, fake) = makeController(
            status: .enabled, target: .installedCopy("/Applications/SigmaShake Desktop.app"))
        controller.ensureFirstRun()
        XCTAssertEqual(fake.calls, ["unregister"])
    }

    func testTheFirstRunWritesTheOffDefaultWithTheLiveStatus() {
        let (controller, fake) = makeController(status: .notRegistered)
        controller.ensureFirstRun()
        XCTAssertTrue(fake.calls.isEmpty, "the first run never registers without consent")
        XCTAssertEqual(DesktopPrefs.load().autostart, false)
        XCTAssertEqual(DesktopPrefs.load().autostartFirstRunDone, true)
        XCTAssertEqual(DesktopPrefs.load().autostartStatus, "notRegistered")
    }

    func testTurningTheItemOnRegistersItAndRecordsThePath() {
        let (controller, fake) = makeController(status: .notRegistered)
        XCTAssertTrue(controller.setEnabled(true))
        XCTAssertEqual(fake.calls, ["register"])
        XCTAssertTrue(controller.isEnabled)
        XCTAssertEqual(DesktopPrefs.load().autostart, true)
        XCTAssertEqual(DesktopPrefs.load().autostartRegisteredPath, runningPath)
    }

    func testTurningTheItemOffUnregistersIt() {
        let (controller, fake) = makeController(status: .enabled)
        XCTAssertTrue(controller.setEnabled(false))
        XCTAssertEqual(fake.calls, ["unregister"])
        XCTAssertFalse(controller.isEnabled)
        XCTAssertEqual(DesktopPrefs.load().autostart, false)
    }

    func testAFailedRegistrationChangesNothingButTheChoice() {
        let (controller, fake) = makeController(status: .notRegistered)
        fake.failRegister = true
        XCTAssertFalse(controller.setEnabled(true))
        XCTAssertEqual(DesktopPrefs.load().autostart, true, "the choice of the user is saved")
        XCTAssertNil(DesktopPrefs.load().autostartRegisteredPath)
    }

    func testABuildCopySavesTheChoiceAndShowsIt() {
        let (controller, fake) = makeController(
            status: .notRegistered, target: .installedCopy("/Applications/SigmaShake Desktop.app"))
        XCTAssertFalse(controller.setEnabled(true))
        XCTAssertTrue(fake.calls.isEmpty, "a build copy cannot register another bundle")
        XCTAssertTrue(controller.isEnabled, "the saved choice is what the menu shows")
        XCTAssertNil(DesktopPrefs.load().autostartStatus, "a build copy cannot read the live status")
    }

    private func drainMain() {
        let done = expectation(description: "main queue")
        DispatchQueue.main.async { done.fulfill() }
        wait(for: [done], timeout: 2)
    }

    func testBecomingActiveRecordsTheLiveStatus() {
        let (controller, fake) = makeController(status: .notRegistered)
        controller.ensureFirstRun()
        fake.status = .enabled
        NotificationCenter.default.post(name: NSApplication.didBecomeActiveNotification, object: nil)
        drainMain()
        XCTAssertEqual(DesktopPrefs.load().autostartStatus, "enabled")
    }

    func testBecomingActiveAfterTheUserRemovedTheItemTurnsAutostartOff() {
        savePrefs(autostart: true, status: "enabled", registeredPath: runningPath)
        let (controller, fake) = makeController(status: .enabled)
        controller.ensureFirstRun()
        fake.status = .notRegistered
        NotificationCenter.default.post(name: NSApplication.didBecomeActiveNotification, object: nil)
        drainMain()
        XCTAssertEqual(DesktopPrefs.load().autostart, false)
        XCTAssertTrue(fake.calls.isEmpty)
    }
}
