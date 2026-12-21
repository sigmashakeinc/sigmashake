import Foundation
import XCTest

@testable import SigmaShakeDesktop

final class ModelsCoverageTests: SSDTestCase {

    func testConfigGuardAttentionWithOpenCountFormatsCount() {
        let p = ProtectionStatus(
            present: true, enabled: true, status: "attention", driftOpenCount: 3)
        XCTAssertEqual(p.badgeLabel, "Config Guard: 3 change(s) to review")
        XCTAssertFalse(p.isTamper)
    }

    func testConfigGuardAttentionWithZeroOpenCountUsesGenericReview() {
        let p = ProtectionStatus(
            present: true, enabled: true, status: "attention", driftOpenCount: 0)
        XCTAssertEqual(p.badgeLabel, "Config Guard: changes to review")
        XCTAssertFalse(p.isTamper)
    }

    func testConfigGuardStaleSaysRechecking() {
        let p = ProtectionStatus(present: true, enabled: true, status: "stale")
        XCTAssertEqual(p.badgeLabel, "Config Guard: re-checking...")
        XCTAssertFalse(p.isTamper)
    }

    func testConfigGuardProtectedFormatsWatchedCount() {
        let p = ProtectionStatus(
            present: true, enabled: true, status: "protected", protectedFileCount: 21)
        XCTAssertEqual(p.badgeLabel, "Config Guard: protected (21 watched)")
    }

    func testConfigGuardUnknownStatusFallsThroughToUnknown() {
        let p = ProtectionStatus(present: true, enabled: true, status: "bananas")
        XCTAssertEqual(p.badgeLabel, "Config Guard: status unknown")
        XCTAssertFalse(p.isTamper)
    }

    func testConfigGuardEmptyStatusFallsThroughToUnknown() {
        let p = ProtectionStatus(present: true, enabled: true, status: "")
        XCTAssertEqual(p.badgeLabel, "Config Guard: status unknown")
    }

    func testConfigGuardEnabledButTamperStatusSaysTamperDetected() {
        let p = ProtectionStatus(present: true, enabled: true, status: "tamper")
        XCTAssertEqual(p.badgeLabel, "Config Guard: tamper detected")
        XCTAssertTrue(p.isTamper)
    }

    func testConfigGuardCriticalDriftWithNonTamperStatusSaysTamperDetected() {
        let p = ProtectionStatus(
            present: true, enabled: true, status: "protected",
            protectedFileCount: 4, driftCriticalOpen: 2)
        XCTAssertEqual(p.badgeLabel, "Config Guard: tamper detected")
        XCTAssertTrue(p.isTamper)
    }

    func testConfigGuardPresentButNotEnabledSaysOff() {
        let p = ProtectionStatus(present: true, enabled: false, status: "protected")
        XCTAssertEqual(p.badgeLabel, "Config Guard: off")
        XCTAssertFalse(p.isTamper)
    }

    func testConfigGuardIsTamperFalseWhenAbsentEvenWithCriticalDrift() {
        let p = ProtectionStatus(
            present: false, enabled: true, status: "tamper", driftCriticalOpen: 9)
        XCTAssertFalse(p.isTamper)
    }

    func testConfigGuardIsTamperFalseWhenDisabledEvenWithCriticalDrift() {
        let p = ProtectionStatus(
            present: true, enabled: false, status: "tamper", driftCriticalOpen: 9)
        XCTAssertFalse(p.isTamper)
    }

    func testConfigGuardDefaultSsgFieldsAreEmptyAndFalse() {
        let p = ProtectionStatus()
        XCTAssertEqual(p.ssgVersion, "")
        XCTAssertFalse(p.ssgUpdateAvailable)
        XCTAssertEqual(p.ssgLatestVersion, "")
    }

    func testMemoryGuardUnknownWhenAbsent() {
        let m = MemoryProtectionStatus()
        XCTAssertEqual(m.badgeLabel, "Memory Guard: status unknown")
        XCTAssertFalse(m.isTamper)
    }

    func testMemoryGuardPresentButNotEnabledSaysOff() {
        let m = MemoryProtectionStatus(present: true, enabled: false, status: "protected")
        XCTAssertEqual(m.badgeLabel, "Memory Guard: off")
    }

    func testMemoryGuardDisabledStatusSaysOff() {
        let m = MemoryProtectionStatus(present: true, enabled: true, status: "disabled")
        XCTAssertEqual(m.badgeLabel, "Memory Guard: off")
        XCTAssertFalse(m.isTamper)
    }

    func testMemoryGuardTamperStatusSaysTamperDetected() {
        let m = MemoryProtectionStatus(present: true, enabled: true, status: "tamper")
        XCTAssertEqual(m.badgeLabel, "Memory Guard: tamper detected")
        XCTAssertTrue(m.isTamper)
    }

    func testMemoryGuardCriticalDriftWithNonTamperStatusSaysTamperDetected() {
        let m = MemoryProtectionStatus(
            present: true, enabled: true, status: "attention", driftCriticalOpen: 1)
        XCTAssertEqual(m.badgeLabel, "Memory Guard: tamper detected")
        XCTAssertTrue(m.isTamper)
    }

    func testMemoryGuardAttentionWithOpenCountFormatsCount() {
        let m = MemoryProtectionStatus(
            present: true, enabled: true, status: "attention", driftOpenCount: 5)
        XCTAssertEqual(m.badgeLabel, "Memory Guard: 5 change(s) to review")
        XCTAssertFalse(m.isTamper)
    }

    func testMemoryGuardAttentionWithZeroOpenCountUsesGenericReview() {
        let m = MemoryProtectionStatus(
            present: true, enabled: true, status: "attention", driftOpenCount: 0)
        XCTAssertEqual(m.badgeLabel, "Memory Guard: changes to review")
    }

    func testMemoryGuardStaleSaysRechecking() {
        let m = MemoryProtectionStatus(present: true, enabled: true, status: "stale")
        XCTAssertEqual(m.badgeLabel, "Memory Guard: re-checking...")
        XCTAssertFalse(m.isTamper)
    }

    func testMemoryGuardProtectedFormatsWatchedCount() {
        let m = MemoryProtectionStatus(
            present: true, enabled: true, status: "protected", protectedFileCount: 8)
        XCTAssertEqual(m.badgeLabel, "Memory Guard: protected (8 watched)")
        XCTAssertFalse(m.isTamper)
    }

    func testMemoryGuardUnknownStatusFallsThroughToUnknown() {
        let m = MemoryProtectionStatus(present: true, enabled: true, status: "weird")
        XCTAssertEqual(m.badgeLabel, "Memory Guard: status unknown")
    }

    func testMemoryGuardEmptyStatusFallsThroughToUnknown() {
        let m = MemoryProtectionStatus(present: true, enabled: true, status: "")
        XCTAssertEqual(m.badgeLabel, "Memory Guard: status unknown")
    }

    func testMemoryGuardIsTamperFalseWhenAbsentEvenWithCriticalDrift() {
        let m = MemoryProtectionStatus(
            present: false, enabled: true, status: "tamper", driftCriticalOpen: 4)
        XCTAssertFalse(m.isTamper)
    }

    func testMemoryGuardIsTamperFalseWhenDisabledEvenWithCriticalDrift() {
        let m = MemoryProtectionStatus(
            present: true, enabled: false, status: "tamper", driftCriticalOpen: 4)
        XCTAssertFalse(m.isTamper)
    }

    func testMemoryGuardDefaultsAreAllZeroAndUnknown() {
        let m = MemoryProtectionStatus()
        XCTAssertFalse(m.present)
        XCTAssertFalse(m.enabled)
        XCTAssertEqual(m.status, "")
        XCTAssertEqual(m.protectedFileCount, 0)
        XCTAssertEqual(m.driftOpenCount, 0)
        XCTAssertEqual(m.driftCriticalOpen, 0)
        XCTAssertEqual(m.lastEventAt, 0)
    }
}
