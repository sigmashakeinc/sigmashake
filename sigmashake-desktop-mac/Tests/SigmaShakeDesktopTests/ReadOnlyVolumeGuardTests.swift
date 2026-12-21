import Foundation
import XCTest

@testable import SigmaShakeDesktop

final class ReadOnlyVolumeGuardTests: SSDTestCase {
    func testApplicationsFolderIsNotFlaggedReadOnly() {
        XCTAssertFalse(
            ReadOnlyVolumeGuard.isOnReadOnlyVolume(URL(fileURLWithPath: "/Applications")),
            "/Applications must not be treated as read-only — flagging it blocks every normal launch")
    }

    func testHomeAndRootAreNotFlaggedReadOnly() {
        XCTAssertFalse(ReadOnlyVolumeGuard.isOnReadOnlyVolume(URL(fileURLWithPath: NSHomeDirectory())))
        XCTAssertFalse(ReadOnlyVolumeGuard.isOnReadOnlyVolume(URL(fileURLWithPath: "/")))
    }

    func testNonexistentPathFailsOpen() {
        let missing = URL(fileURLWithPath: "/nonexistent-\(UUID().uuidString)/App.app")
        XCTAssertFalse(
            ReadOnlyVolumeGuard.isOnReadOnlyVolume(missing),
            "an unreadable volume flag must fail open, never block launch")
    }

    func testOverrideEnvVarIsStable() {
        XCTAssertEqual(ReadOnlyVolumeGuard.overrideEnvVar, "SSG_ALLOW_READONLY_VOLUME")
    }
}
