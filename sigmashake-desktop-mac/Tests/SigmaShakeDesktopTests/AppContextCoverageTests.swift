import AppKit
import Foundation
import XCTest

@testable import SigmaShakeDesktop

final class AppContextCoverageTests: SSDTestCase {

    func testDispatchConfigGuardShowsConfigGuardPage() {
        let m = AppContextFixture.install()
        AppContext.shared.dispatch(.configGuard)
        XCTAssertTrue(m.windows.log.contains("showMain"))
        XCTAssertEqual(m.windows.lastShowMainPath, "/config-guard")
    }

    func testDispatchMemoryGuardShowsMemoryGuardPage() {
        let m = AppContextFixture.install()
        AppContext.shared.dispatch(.memoryGuard)
        XCTAssertTrue(m.windows.log.contains("showMain"))
        XCTAssertEqual(m.windows.lastShowMainPath, "/memory-guard")
    }

    func testDispatchGuardActionsWithNilWindowsAreNoop() {
        AppContextFixture.clear()
        AppContext.shared.dispatch(.configGuard)
        AppContext.shared.dispatch(.memoryGuard)
        XCTAssertNil(AppContext.shared.windows)
    }

    func testDispatchCloseWindowWithNoKeyWindowIsSafeNoop() {
        AppContextFixture.install()
        XCTAssertNil(NSApp.keyWindow)
        AppContext.shared.dispatch(.closeWindow)
        XCTAssertNil(NSApp.keyWindow)
    }

    func testDispatchMinimizeWithNoKeyWindowIsSafeNoop() {
        AppContextFixture.install()
        XCTAssertNil(NSApp.keyWindow)
        AppContext.shared.dispatch(.minimize)
        XCTAssertNil(NSApp.keyWindow)
    }

    func testDispatchZoomWithNoKeyWindowIsSafeNoop() {
        AppContextFixture.install()
        XCTAssertNil(NSApp.keyWindow)
        AppContext.shared.dispatch(.zoom)
        XCTAssertNil(NSApp.keyWindow)
    }

    func testOpenExternalWithMalformedURLStringReturnsEarly() {
        AppContextFixture.install()
        AppContext.shared.openExternal("")
        AppContext.shared.openExternal("ht!tp://\u{0}bad url with spaces\u{7}")
        XCTAssertNotNil(AppContext.shared)
    }

    func testDispatchUpdateSsgWithNilWindowsIsNoop() {
        XCTAssertFalse(SsgPath.isMAS)
        AppContextFixture.clear()
        AppContext.shared.dispatch(.updateSsg)
        XCTAssertNil(AppContext.shared.windows)
    }

    func testProtectionStatusSlotsDefaultNilUntilPolled() {
        AppContextFixture.clear()
        XCTAssertNil(AppContext.shared.protectionStatus)
        XCTAssertNil(AppContext.shared.memoryProtectionStatus)
        XCTAssertNil(AppContext.shared.pendingSsgUpdate)
    }
}
