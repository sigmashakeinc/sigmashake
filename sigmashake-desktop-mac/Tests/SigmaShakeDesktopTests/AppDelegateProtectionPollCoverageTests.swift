import AppKit
import Foundation
import XCTest

@testable import SigmaShakeDesktop

@MainActor
final class AppDelegateProtectionPollCoverageTests: SSDTestCase {

    private func make() -> (AppDelegate, AppContextFixture.Mocks) {
        let m = AppContextFixture.install()
        return (AppDelegate(), m)
    }

    private func cfgIds(_ m: AppContextFixture.Mocks) -> [String] {
        m.notifications.notifications.map { $0.id }
    }

    func testConfigTamperRiseFiresOneNotification() {
        let (d, m) = make()
        d.applyProtectionStatus(
            ProtectionStatus(present: true, enabled: true, status: "tamper", driftCriticalOpen: 1))
        XCTAssertEqual(cfgIds(m).filter { $0 == "config-tamper" }.count, 1)
        XCTAssertTrue(m.menuBar.log.contains("refresh"))
        XCTAssertTrue(AppContext.shared.protectionStatus?.isTamper == true)
    }

    func testConfigTamperSteadyDoesNotReFire() {
        let (d, m) = make()
        let s = ProtectionStatus(present: true, enabled: true, status: "tamper", driftCriticalOpen: 1)
        d.applyProtectionStatus(s)
        d.applyProtectionStatus(s)
        XCTAssertEqual(cfgIds(m).filter { $0 == "config-tamper" }.count, 1)
    }

    func testConfigTamperNewCriticalPathReFires() {
        let (d, m) = make()
        d.applyProtectionStatus(
            ProtectionStatus(present: true, enabled: true, status: "tamper", driftCriticalOpen: 1))
        d.applyProtectionStatus(
            ProtectionStatus(present: true, enabled: true, status: "tamper", driftCriticalOpen: 2))
        XCTAssertEqual(cfgIds(m).filter { $0 == "config-tamper" }.count, 2)
    }

    func testConfigNotTamperFiresNothing() {
        let (d, m) = make()
        d.applyProtectionStatus(
            ProtectionStatus(present: true, enabled: true, status: "protected", protectedFileCount: 3))
        XCTAssertFalse(cfgIds(m).contains("config-tamper"))
        XCTAssertTrue(m.menuBar.log.contains("refresh"))
    }

    func testConfigAbsentProbeNeverAlertsAndDoesNotAdvanceBaseline() {
        let (d, m) = make()
        d.applyProtectionStatus(ProtectionStatus(present: false))
        d.applyProtectionStatus(
            ProtectionStatus(present: true, enabled: true, status: "tamper", driftCriticalOpen: 1))
        XCTAssertEqual(cfgIds(m).filter { $0 == "config-tamper" }.count, 1)
    }

    func testSsgUpdateOfferedSetsRowAndNotifiesOnce() {
        let (d, m) = make()
        var s = ProtectionStatus(present: true, enabled: true, status: "protected")
        s.ssgUpdateAvailable = true
        s.ssgLatestVersion = "9.9.9"
        d.applyProtectionStatus(s)
        XCTAssertEqual(m.menuBar.pendingSsgUpdate, "9.9.9")
        XCTAssertEqual(cfgIds(m).filter { $0 == "ssg-update-9.9.9" }.count, 1)
        d.applyProtectionStatus(s)
        XCTAssertEqual(cfgIds(m).filter { $0 == "ssg-update-9.9.9" }.count, 1)
    }

    func testSsgUpdateNewVersionNotifiesAgain() {
        let (d, m) = make()
        var s = ProtectionStatus(present: true, enabled: true, status: "protected")
        s.ssgUpdateAvailable = true
        s.ssgLatestVersion = "9.9.9"
        d.applyProtectionStatus(s)
        s.ssgLatestVersion = "9.9.10"
        d.applyProtectionStatus(s)
        XCTAssertTrue(cfgIds(m).contains("ssg-update-9.9.9"))
        XCTAssertTrue(cfgIds(m).contains("ssg-update-9.9.10"))
    }

    func testSsgUpdateSuppressedUnderMAS() {
        setenv("MAS_BUILD", "1", 1)
        defer { unsetenv("MAS_BUILD") }
        XCTAssertTrue(SsgPath.isMAS)
        let (d, m) = make()
        var s = ProtectionStatus(present: true, enabled: true, status: "protected")
        s.ssgUpdateAvailable = true
        s.ssgLatestVersion = "9.9.9"
        d.applyProtectionStatus(s)
        XCTAssertNil(m.menuBar.pendingSsgUpdate, "no tray row under MAS")
        XCTAssertNil(AppContext.shared.pendingSsgUpdate)
        XCTAssertFalse(cfgIds(m).contains { $0.hasPrefix("ssg-update-") }, "no notification under MAS")
    }

    func testSsgUpdateUnavailableClearsRow() {
        let (d, m) = make()
        d.applyProtectionStatus(ProtectionStatus(present: true, enabled: true, status: "protected"))
        XCTAssertNil(m.menuBar.pendingSsgUpdate)
        XCTAssertFalse(cfgIds(m).contains { $0.hasPrefix("ssg-update-") })
    }

    func testMemoryTamperRiseFiresOneNotification() {
        let (d, m) = make()
        d.applyMemoryProtectionStatus(
            MemoryProtectionStatus(present: true, enabled: true, status: "tamper", driftCriticalOpen: 1))
        XCTAssertEqual(cfgIds(m).filter { $0 == "memory-tamper" }.count, 1)
        XCTAssertTrue(m.menuBar.log.contains("refresh"))
    }

    func testMemoryTamperSteadyDoesNotReFire() {
        let (d, m) = make()
        let s = MemoryProtectionStatus(
            present: true, enabled: true, status: "tamper", driftCriticalOpen: 1)
        d.applyMemoryProtectionStatus(s)
        d.applyMemoryProtectionStatus(s)
        XCTAssertEqual(cfgIds(m).filter { $0 == "memory-tamper" }.count, 1)
    }

    func testMemoryAttentionIsNotTamper() {
        let (d, m) = make()
        d.applyMemoryProtectionStatus(
            MemoryProtectionStatus(
                present: true, enabled: true, status: "attention", driftOpenCount: 5))
        XCTAssertFalse(cfgIds(m).contains("memory-tamper"))
    }

    func testMemoryAbsentProbeNeverAlerts() {
        let (d, m) = make()
        d.applyMemoryProtectionStatus(MemoryProtectionStatus(present: false))
        XCTAssertFalse(cfgIds(m).contains("memory-tamper"))
    }

    func testConfigAndMemoryTamperUseSeparateDedupClocks() {
        let (d, m) = make()
        d.applyProtectionStatus(
            ProtectionStatus(present: true, enabled: true, status: "tamper", driftCriticalOpen: 1))
        d.applyMemoryProtectionStatus(
            MemoryProtectionStatus(present: true, enabled: true, status: "tamper", driftCriticalOpen: 1))
        XCTAssertTrue(cfgIds(m).contains("config-tamper"))
        XCTAssertTrue(cfgIds(m).contains("memory-tamper"))
    }
}
