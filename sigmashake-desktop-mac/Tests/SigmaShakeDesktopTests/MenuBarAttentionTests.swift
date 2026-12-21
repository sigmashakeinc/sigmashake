import XCTest

@testable import SigmaShakeDesktop

final class MenuBarAttentionTests: XCTestCase {

    private func protection(
        present: Bool = true, enabled: Bool = true, status: String = "protected",
        driftOpenCount: Int = 0, driftCriticalOpen: Int = 0
    ) -> ProtectionStatus {
        ProtectionStatus(
            present: present, enabled: enabled, status: status,
            protectedFileCount: 5, driftOpenCount: driftOpenCount,
            driftCriticalOpen: driftCriticalOpen, lastEventAt: 0)
    }

    private func memory(
        present: Bool = true, enabled: Bool = true, status: String = "protected",
        driftCriticalOpen: Int = 0
    ) -> MemoryProtectionStatus {
        MemoryProtectionStatus(
            present: present, enabled: enabled, status: status,
            protectedFileCount: 5, driftOpenCount: 0,
            driftCriticalOpen: driftCriticalOpen, lastEventAt: 0)
    }

    private func input(
        update: String? = nil, pending: Int? = nil,
        protection: ProtectionStatus? = nil, memory: MemoryProtectionStatus? = nil,
        reduceMotion: Bool = false
    ) -> MenuBarAttentionInput {
        MenuBarAttentionInput(
            pendingUpdateVersion: update, pendingApprovalCount: pending,
            protection: protection, memoryProtection: memory, reduceMotion: reduceMotion)
    }

    func testDefaultCalmWhenNothingPending() {
        let d = MenuBarAttention.decide(input())
        XCTAssertEqual(d.icon, .calmShield)
        XCTAssertFalse(d.animate)
        XCTAssertEqual(d.tooltip, "SigmaShake Desktop")
    }

    func testCalmProtectedKeepsCalmShieldAndQuietTooltip() {
        let d = MenuBarAttention.decide(input(protection: protection(status: "protected")))
        XCTAssertEqual(d.icon, .calmShield)
        XCTAssertFalse(d.animate)
        XCTAssertEqual(d.tooltip, "Config Guard: protected")
    }

    func testPendingOnlyPulsesRedBubble() {
        let d = MenuBarAttention.decide(input(pending: 2))
        XCTAssertEqual(d.icon, .pendingAttention(pulsing: true))
        XCTAssertTrue(d.animate, "pending ASK + motion allowed → pulse")
        XCTAssertEqual(d.tooltip, "SigmaShake Desktop — 2 session(s) awaiting approval")
    }

    func testPendingZeroIsCalm() {
        let d = MenuBarAttention.decide(input(pending: 0))
        XCTAssertEqual(d.icon, .calmShield)
        XCTAssertFalse(d.animate)
        XCTAssertEqual(d.tooltip, "SigmaShake Desktop")
    }

    func testPendingNilIsCalm() {
        let d = MenuBarAttention.decide(input(pending: nil))
        XCTAssertEqual(d.icon, .calmShield)
        XCTAssertFalse(d.animate)
    }

    func testPendingWithReducedMotionIsSteadyRedNotPulsing() {
        let d = MenuBarAttention.decide(input(pending: 3, reduceMotion: true))
        XCTAssertEqual(d.icon, .pendingAttention(pulsing: false),
            "reduced-motion → steady red attention glyph")
        XCTAssertFalse(d.animate, "reduced motion must NOT animate")
        XCTAssertEqual(d.tooltip, "SigmaShake Desktop — 3 session(s) awaiting approval")
    }

    func testConfigTamperOnlyShowsRedShield() {
        let d = MenuBarAttention.decide(
            input(protection: protection(status: "tamper", driftCriticalOpen: 1)))
        XCTAssertEqual(d.icon, .tamperShield)
        XCTAssertFalse(d.animate, "tamper is a static red shield, not a pulse")
        XCTAssertEqual(d.tooltip, "Config Guard: AI-agent config tamper detected")
    }

    func testMemoryTamperOnlyShowsRedShieldWithMemoryTooltip() {
        let d = MenuBarAttention.decide(
            input(memory: memory(status: "tamper", driftCriticalOpen: 1)))
        XCTAssertEqual(d.icon, .tamperShield)
        XCTAssertFalse(d.animate)
        XCTAssertEqual(d.tooltip, "Memory Guard: AI-agent memory tamper detected")
    }

    func testCriticalDriftCountAloneIsTamper() {
        let d = MenuBarAttention.decide(
            input(protection: protection(status: "attention", driftCriticalOpen: 2)))
        XCTAssertEqual(d.icon, .tamperShield)
        XCTAssertEqual(d.tooltip, "Config Guard: AI-agent config tamper detected")
    }

    func testPendingBeatsCalmConfigGuardForBothIconAndTooltip() {
        let d = MenuBarAttention.decide(
            input(pending: 1, protection: protection(status: "protected")))
        XCTAssertEqual(d.icon, .pendingAttention(pulsing: true),
            "pending ASK must win the icon over a calm Config Guard")
        XCTAssertTrue(d.animate)
        XCTAssertEqual(d.tooltip, "SigmaShake Desktop — 1 session(s) awaiting approval",
            "pending ASK tooltip must NOT be clobbered by a calm Config Guard")
    }

    func testPendingBeatsCalmAttentionProtection() {
        let d = MenuBarAttention.decide(
            input(pending: 2, protection: protection(status: "attention", driftOpenCount: 3)))
        XCTAssertEqual(d.icon, .pendingAttention(pulsing: true))
        XCTAssertEqual(d.tooltip, "SigmaShake Desktop — 2 session(s) awaiting approval")
    }

    func testTamperBeatsPendingForIcon() {
        let d = MenuBarAttention.decide(
            input(pending: 4, protection: protection(status: "tamper", driftCriticalOpen: 1)))
        XCTAssertEqual(d.icon, .tamperShield, "tamper outranks pending for the icon")
        XCTAssertFalse(d.animate, "tamper is static, not a pulse")
        XCTAssertEqual(d.tooltip, "Config Guard: AI-agent config tamper detected")
    }

    func testMemoryTamperBeatsPending() {
        let d = MenuBarAttention.decide(
            input(pending: 4, memory: memory(status: "tamper", driftCriticalOpen: 1)))
        XCTAssertEqual(d.icon, .tamperShield)
        XCTAssertEqual(d.tooltip, "Memory Guard: AI-agent memory tamper detected")
    }

    func testShellUpdateWinsTooltipOverPendingButIconStillPulses() {
        let d = MenuBarAttention.decide(input(update: "1.2.3", pending: 2))
        XCTAssertEqual(d.tooltip, "Update ready v1.2.3 — Restart to apply")
        XCTAssertEqual(d.icon, .pendingAttention(pulsing: true),
            "shell update is tooltip-only; the pending pulse still drives the icon")
        XCTAssertTrue(d.animate)
    }

    func testShellUpdateTooltipWinsButTamperStillDrivesIcon() {
        let d = MenuBarAttention.decide(
            input(update: "8.8.8", protection: protection(status: "tamper", driftCriticalOpen: 1)))
        XCTAssertEqual(d.tooltip, "Update ready v8.8.8 — Restart to apply")
        XCTAssertEqual(d.icon, .tamperShield)
    }

    func testShellUpdateEmptyVersionOmitsVTag() {
        let d = MenuBarAttention.decide(input(update: ""))
        XCTAssertEqual(d.tooltip, "Update ready — Restart to apply")
    }

    func testCalmAttentionTooltip() {
        let d = MenuBarAttention.decide(input(protection: protection(status: "attention")))
        XCTAssertEqual(d.icon, .calmShield)
        XCTAssertEqual(d.tooltip, "Config Guard: protected config changed - review")
    }

    func testCalmDisabledTooltip() {
        let d = MenuBarAttention.decide(
            input(protection: protection(enabled: false, status: "disabled")))
        XCTAssertEqual(d.icon, .calmShield)
        XCTAssertEqual(d.tooltip, "Config Guard: off")
    }

    func testAbsentProtectionStaysQuiet() {
        let d = MenuBarAttention.decide(input(protection: protection(present: false)))
        XCTAssertEqual(d.icon, .calmShield)
        XCTAssertEqual(d.tooltip, "SigmaShake Desktop")
    }

    func testStaleProtectionStaysQuietDefault() {
        let d = MenuBarAttention.decide(input(protection: protection(status: "stale")))
        XCTAssertEqual(d.icon, .calmShield)
        XCTAssertEqual(d.tooltip, "SigmaShake Desktop")
    }

    func testIsTamperAcrossBothGuards() {
        XCTAssertFalse(MenuBarAttention.isTamper(input()))
        XCTAssertTrue(MenuBarAttention.isTamper(
            input(protection: protection(status: "tamper", driftCriticalOpen: 1))))
        XCTAssertTrue(MenuBarAttention.isTamper(
            input(memory: memory(status: "tamper", driftCriticalOpen: 1))))
    }

    func testHasPending() {
        XCTAssertFalse(MenuBarAttention.hasPending(input(pending: nil)))
        XCTAssertFalse(MenuBarAttention.hasPending(input(pending: 0)))
        XCTAssertTrue(MenuBarAttention.hasPending(input(pending: 1)))
    }
}
