import AppKit
import XCTest

@preconcurrency import UserNotifications

@testable import SigmaShakeDesktop

@MainActor
final class RuntimeEvidenceDisplayTests: SSDTestCase {
    private var savedHasGUI: (() -> Bool)?
    private var savedPositionGUI: (() -> Bool)?
    private var savedScreens: (() -> [NSScreen])?
    private var savedAuth: (() async -> UNAuthorizationStatus)?

    override func setUpWithError() throws {
        try super.setUpWithError()
        savedHasGUI = AttentionEvidence.hasGUISession
        savedPositionGUI = PositionEvidence.hasGUISession
        savedScreens = PositionEvidence.screens
        savedAuth = AttentionEvidence.authorizationStatus
    }

    override func tearDown() {
        if let savedHasGUI { AttentionEvidence.hasGUISession = savedHasGUI }
        if let savedPositionGUI { PositionEvidence.hasGUISession = savedPositionGUI }
        if let savedScreens { PositionEvidence.screens = savedScreens }
        if let savedAuth { AttentionEvidence.authorizationStatus = savedAuth }
        super.tearDown()
    }

    private func data(_ r: RuntimeEvidenceResult) throws -> [String: Any] {
        let range = try XCTUnwrap(r.evidence.range(of: " data=", options: .backwards))
        let text = String(r.evidence[range.upperBound...])
        let obj = try JSONSerialization.jsonObject(with: Data(text.utf8))
        return try XCTUnwrap(obj as? [String: Any])
    }

    func testNoSecondDisplayIsPartialWithMissingText() async throws {
        PositionEvidence.hasGUISession = { true }
        PositionEvidence.screens = { [] }
        let r = await PositionEvidence.place()
        XCTAssertEqual(r.status, .partial)
        XCTAssertTrue(r.blocker.contains("MISSING"), r.blocker)
        XCTAssertTrue(r.blocker.contains("second extended display"), r.blocker)
        XCTAssertEqual(try data(r)["displayCount"] as? Int, 0)
    }

    func testNoGUISessionPositionIsPartial() async throws {
        PositionEvidence.hasGUISession = { false }
        var lines: [RuntimeEvidenceResult] = []
        let exp = expectation(description: "report")
        PositionEvidence.run(name: "position-observe") {
            lines.append($0)
            exp.fulfill()
        }
        await fulfillment(of: [exp], timeout: 5)
        XCTAssertEqual(lines.first?.status, .partial)
        XCTAssertTrue(lines.first?.blocker.contains("MISSING") ?? false)
    }

    func testPlacementStaysInsideTheVisibleFrame() {
        let visible = NSRect(x: 1512, y: 0, width: 1000, height: 700)
        let f = PositionEvidence.placement(size: NSSize(width: 1280, height: 800), in: visible)
        XCTAssertTrue(visible.contains(f), "\(f)")
        XCTAssertEqual(f.width, 880)
        XCTAssertEqual(f.height, 580)
    }

    func testEvidenceDataFramesAndNull() throws {
        let text = EvidenceData.json(["a": EvidenceData.frame(NSRect(x: 1, y: 2, width: 3, height: 4)), "b": EvidenceData.frame(nil)])
        XCTAssertEqual(text, "{\"a\":{\"h\":4,\"w\":3,\"x\":1,\"y\":2},\"b\":null}")
    }

    private func full(source: String = "live") -> AttentionObservation {
        var o = AttentionObservation(source: source)
        o.pendingSeen = true
        o.delivered = true
        o.deliveredAfterMs = 900
        o.deliveredId = "session-attention-a1"
        o.redSeen = true
        o.phases = ["pendingFull", "pendingDim", "calm"]
        o.drained = true
        o.calmReturned = true
        return o
    }

    func testLiveObservationOfEverythingPasses() throws {
        let r = AttentionEvidence.verdict(full())
        XCTAssertEqual(r.status, .pass, r.blocker)
        XCTAssertEqual(try data(r)["source"] as? String, "live")
    }

    func testStubSourceNeverPasses() {
        let r = AttentionEvidence.verdict(full(source: "stub"))
        XCTAssertEqual(r.status, .partial)
        XCTAssertEqual(r.blocker, AttentionEvidence.stubBlocker)
    }

    func testMissingPermissionIsPartial() {
        var o = AttentionObservation(source: "live")
        o.gate = "Notifications for SigmaShake Desktop (denied)"
        let r = AttentionEvidence.verdict(o)
        XCTAssertEqual(r.status, .partial)
        XCTAssertTrue(r.blocker.hasPrefix("MISSING:"), r.blocker)
    }

    func testNoPendingAskIsPartial() {
        let r = AttentionEvidence.verdict(AttentionObservation(source: "live"))
        XCTAssertEqual(r.status, .partial)
        XCTAssertTrue(r.blocker.contains("pending ask"), r.blocker)
    }

    func testPendingWithoutNotificationIsFail() {
        var o = full()
        o.delivered = false
        o.deliveredAfterMs = nil
        XCTAssertEqual(AttentionEvidence.verdict(o).status, .fail)
    }

    func testSlowNotificationIsFail() {
        var o = full()
        o.deliveredAfterMs = AttentionEvidence.deliveryLimitMs + 1
        XCTAssertEqual(AttentionEvidence.verdict(o).status, .fail)
    }

    func testNoRedIconIsFail() {
        var o = full()
        o.redSeen = false
        XCTAssertEqual(AttentionEvidence.verdict(o).status, .fail)
    }

    func testUnresolvedAskIsPartialNotPass() {
        var o = full()
        o.drained = false
        o.drainTimedOut = true
        o.calmReturned = false
        let r = AttentionEvidence.verdict(o)
        XCTAssertEqual(r.status, .partial)
        XCTAssertTrue(r.blocker.contains("MISSING"), r.blocker)
    }

    func testCalmIconThatDoesNotReturnIsFail() {
        var o = full()
        o.calmReturned = false
        XCTAssertEqual(AttentionEvidence.verdict(o).status, .fail)
    }

    func testGateBeforeTheCheckRuns() async throws {
        AttentionEvidence.hasGUISession = { true }
        AttentionEvidence.authorizationStatus = { .denied }
        let r = await AttentionEvidence.attention()
        XCTAssertEqual(r.status, .partial)
        XCTAssertTrue(r.blocker.contains("MISSING"), r.blocker)
        XCTAssertFalse(r.blocker.isEmpty)
        XCTAssertNil(AttentionPoller.portOverride)
    }

    func testNoGUIAttentionIsPartial() async {
        AttentionEvidence.hasGUISession = { false }
        let r = await AttentionEvidence.attention()
        XCTAssertEqual(r.status, .partial)
        XCTAssertTrue(r.blocker.contains("GUI session"), r.blocker)
    }

    func testTintClassification() {
        let calm = AttentionEvidence.classifyTint(tint: nil, isTemplate: true, imageDescription: "SigmaShake Desktop")
        XCTAssertEqual(calm, .calm)
        let full = AttentionEvidence.classifyTint(
            tint: NSColor.systemRed, isTemplate: false, imageDescription: "Sessions awaiting approval")
        XCTAssertEqual(full, .pendingFull)
        let dim = AttentionEvidence.classifyTint(
            tint: NSColor.systemRed.withAlphaComponent(0.35), isTemplate: false,
            imageDescription: "Sessions awaiting approval")
        XCTAssertEqual(dim, .pendingDim)
        let tamper = AttentionEvidence.classifyTint(
            tint: NSColor.systemRed, isTemplate: false, imageDescription: "Config Guard: tamper detected")
        XCTAssertEqual(tamper, .other)
        let blue = AttentionEvidence.classifyTint(
            tint: NSColor.systemBlue, isTemplate: false, imageDescription: "Sessions awaiting approval")
        XCTAssertEqual(blue, .other)
        XCTAssertEqual(
            AttentionEvidence.classifyTint(tint: nil, isTemplate: false, imageDescription: nil), .other)
    }

    func testAttentionIdentifiers() {
        XCTAssertTrue(AttentionEvidence.isAttentionIdentifier("session-attention-abc"))
        XCTAssertTrue(AttentionEvidence.isAttentionIdentifier("attention-count-3"))
        XCTAssertFalse(AttentionEvidence.isAttentionIdentifier("ssd-evidence-toast-1"))
    }

    func testTheRealPollerAndMenuBarGiveTheTintsTheCheckReads() throws {
        try XCTSkipIf(NSScreen.screens.isEmpty, "no WindowServer session")
        let menu = MenuBarController()
        menu.install()
        defer { menu.remove() }
        let button = try XCTUnwrap(WindowEvidence.statusItem(of: menu)?.button)
        func tint() -> StatusTint {
            AttentionEvidence.classifyTint(
                tint: button.contentTintColor, isTemplate: button.image?.isTemplate ?? false,
                imageDescription: button.image?.accessibilityDescription)
        }
        XCTAssertEqual(tint(), .calm)
        AppContext.shared.menuBar = menu
        AppContext.shared.pendingApprovalCount = 2
        menu.refresh()
        XCTAssertTrue([.pendingFull, .pendingDim].contains(tint()), "\(tint())")
        AppContext.shared.pendingApprovalCount = nil
        menu.refresh()
        XCTAssertEqual(tint(), .calm)
        AppContext.shared.menuBar = nil
    }
}
