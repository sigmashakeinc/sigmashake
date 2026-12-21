import XCTest

@testable import SigmaShakeDesktop

@MainActor
final class AttentionEvidenceLogTests: SSDTestCase {
    private var savedDelivered = NotificationController.deliveredIdentifiers
    private var savedSchedule = NotificationController.scheduleDeliveryCheck
    private var savedSink = NotificationController.evidenceLogLine

    override func setUp() {
        super.setUp()
        savedDelivered = NotificationController.deliveredIdentifiers
        savedSchedule = NotificationController.scheduleDeliveryCheck
        savedSink = NotificationController.evidenceLogLine
        NotificationController.resetDeliveryLog()
    }

    override func tearDown() {
        NotificationController.resetDeliveryLog()
        NotificationController.deliveredIdentifiers = savedDelivered
        NotificationController.scheduleDeliveryCheck = savedSchedule
        NotificationController.evidenceLogLine = savedSink
        super.tearDown()
    }

    func testNotifiedLineHoldsTheAskIdOnly() {
        XCTAssertEqual(
            AttentionEvidenceLog.notifiedLine(askId: "ask-42"), "attention-evidence: notified ask=ask-42")
    }

    func testSafeIdReplacesCharactersThatCouldSplitALine() {
        XCTAssertEqual(AttentionEvidenceLog.safeId("a b\nc=d&e"), "a_b_c_d_e")
        XCTAssertEqual(AttentionEvidenceLog.safeId(""), "_")
        XCTAssertEqual(AttentionEvidenceLog.safeId("ok._:-9Z"), "ok._:-9Z")
    }

    func testSafeIdCutsALongId() {
        let long = String(repeating: "a", count: 200)
        XCTAssertEqual(AttentionEvidenceLog.safeId(long).count, AttentionEvidenceLog.maxIdLength)
    }

    func testLongAskIdKeepsTheDeliveredIdEqualToThePrefixPlusTheCutAskId() {
        let ask = String(repeating: "x", count: 100)
        let cutAsk = AttentionEvidenceLog.safeId(ask)
        XCTAssertEqual(cutAsk.count, AttentionEvidenceLog.maxIdLength)
        let identifier = "session-attention-\(ask)"
        let line = AttentionEvidenceLog.deliveredLine(identifier: identifier, listed: [identifier])
        XCTAssertEqual(line, "attention-evidence: delivered id=session-attention-\(cutAsk) listed=1 count=1")
    }

    func testCountOnlyIdIsNotCut() {
        let line = AttentionEvidenceLog.deliveredLine(identifier: "attention-count-12", listed: ["attention-count-12"])
        XCTAssertEqual(line, "attention-evidence: delivered id=attention-count-12 listed=1 count=1")
    }

    func testDeliveredLineCountsAttentionNotificationsOnly() {
        let line = AttentionEvidenceLog.deliveredLine(
            identifier: "session-attention-a1",
            listed: ["session-attention-a1", "attention-count-2", "update-ready", "tamper-1"])
        XCTAssertEqual(line, "attention-evidence: delivered id=session-attention-a1 listed=1 count=2")
    }

    func testDeliveredLineReportsAMissingNotification() {
        let line = AttentionEvidenceLog.deliveredLine(identifier: "session-attention-a1", listed: [])
        XCTAssertEqual(line, "attention-evidence: delivered id=session-attention-a1 listed=0 count=0")
    }

    func testPulseLineStates() {
        XCTAssertEqual(AttentionEvidenceLog.pulseLine(.on, pending: 2), "attention-evidence: pulse=on pending=2")
        XCTAssertEqual(
            AttentionEvidenceLog.pulseLine(.steady, pending: 1), "attention-evidence: pulse=steady pending=1")
        XCTAssertEqual(AttentionEvidenceLog.pulseLine(.off, pending: 0), "attention-evidence: pulse=off pending=0")
        XCTAssertEqual(AttentionEvidenceLog.pulseLine(.off, pending: -3), "attention-evidence: pulse=off pending=0")
    }

    func testPulseTransitionWritesOnlyOnAChange() {
        XCTAssertNil(AttentionEvidenceLog.pulseTransition(from: .off, to: .off, pending: 0))
        XCTAssertNil(AttentionEvidenceLog.pulseTransition(from: .on, to: .on, pending: 1))
        XCTAssertEqual(
            AttentionEvidenceLog.pulseTransition(from: .off, to: .on, pending: 1),
            "attention-evidence: pulse=on pending=1")
        XCTAssertEqual(
            AttentionEvidenceLog.pulseTransition(from: .on, to: .off, pending: 0),
            "attention-evidence: pulse=off pending=0")
    }

    func testAttentionIdentifierPrefixesMatchTheNotificationIds() {
        XCTAssertTrue(AttentionEvidenceLog.isAttentionIdentifier("session-attention-x"))
        XCTAssertTrue(AttentionEvidenceLog.isAttentionIdentifier("attention-count-3"))
        XCTAssertFalse(AttentionEvidenceLog.isAttentionIdentifier("ssg-update"))
    }

    func testNoLineHoldsToolOrProjectText() {
        let all = [
            AttentionEvidenceLog.notifiedLine(askId: "ask-1"),
            AttentionEvidenceLog.deliveredLine(identifier: "session-attention-ask-1", listed: []),
            AttentionEvidenceLog.pulseLine(.on, pending: 1),
        ]
        for l in all { XCTAssertTrue(l.hasPrefix(AttentionEvidenceLog.prefix)) }
    }

    func testNoLineIsMaskedByLogRedaction() {
        for l in [
            AttentionEvidenceLog.notifiedLine(askId: "ask-1"),
            AttentionEvidenceLog.deliveredLine(
                identifier: "session-attention-ask-1", listed: ["session-attention-ask-1"]),
            AttentionEvidenceLog.pulseLine(.steady, pending: 4),
        ] {
            XCTAssertEqual(Log.redact(l), l, "the redactor must keep the evidence line whole")
        }
    }

    private func spinMain(_ seconds: TimeInterval = 0.1) {
        RunLoop.current.run(until: Date().addingTimeInterval(seconds))
    }

    func testObserveDeliveryLogsOnceWhenListed() {
        var lines: [String] = []
        NotificationController.evidenceLogLine = { lines.append($0) }
        NotificationController.deliveredIdentifiers = { done in done(["session-attention-a1"]) }
        NotificationController.observeDelivery(identifier: "session-attention-a1")
        spinMain()
        XCTAssertEqual(lines, ["attention-evidence: delivered id=session-attention-a1 listed=1 count=1"])
    }

    func testObserveDeliveryLogsTheSameLineOnceAcrossPolls() {
        var lines: [String] = []
        NotificationController.resetDeliveryLog()
        NotificationController.evidenceLogLine = { lines.append($0) }
        NotificationController.deliveredIdentifiers = { done in done(["attention-count-2"]) }
        for _ in 0..<3 {
            NotificationController.observeDelivery(identifier: "attention-count-2")
            spinMain()
        }
        XCTAssertEqual(lines, ["attention-evidence: delivered id=attention-count-2 listed=1 count=1"])
    }

    func testObserveDeliveryLogsAgainWhenTheAnswerChanges() {
        var lines: [String] = []
        var listedNow: [String] = []
        NotificationController.resetDeliveryLog()
        NotificationController.evidenceLogLine = { lines.append($0) }
        NotificationController.scheduleDeliveryCheck = { _, work in work() }
        NotificationController.deliveredIdentifiers = { done in done(listedNow) }
        NotificationController.observeDelivery(identifier: "attention-count-2")
        spinMain(1)
        listedNow = ["attention-count-2"]
        NotificationController.observeDelivery(identifier: "attention-count-2")
        spinMain()
        XCTAssertEqual(
            lines,
            [
                "attention-evidence: delivered id=attention-count-2 listed=0 count=0",
                "attention-evidence: delivered id=attention-count-2 listed=1 count=1",
            ])
    }

    func testObserveDeliveryLogsAgainAfterTheDeliveryLogIsReset() {
        var lines: [String] = []
        NotificationController.resetDeliveryLog()
        NotificationController.evidenceLogLine = { lines.append($0) }
        NotificationController.deliveredIdentifiers = { done in done(["attention-count-2"]) }
        NotificationController.observeDelivery(identifier: "attention-count-2")
        spinMain()
        NotificationController.resetDeliveryLog()
        NotificationController.observeDelivery(identifier: "attention-count-2")
        spinMain()
        XCTAssertEqual(lines.count, 2)
    }

    func testObserveDeliveryRetriesUntilListed() {
        var lines: [String] = []
        var calls = 0
        NotificationController.evidenceLogLine = { lines.append($0) }
        NotificationController.scheduleDeliveryCheck = { _, work in work() }
        NotificationController.deliveredIdentifiers = { done in
            calls += 1
            done(calls >= 3 ? ["attention-count-2"] : [])
        }
        NotificationController.observeDelivery(identifier: "attention-count-2")
        spinMain(0.5)
        XCTAssertEqual(calls, 3)
        XCTAssertEqual(lines, ["attention-evidence: delivered id=attention-count-2 listed=1 count=1"])
    }

    func testObserveDeliveryLogsAMissingNotificationAfterTheRetryLimit() {
        var lines: [String] = []
        var calls = 0
        NotificationController.evidenceLogLine = { lines.append($0) }
        NotificationController.scheduleDeliveryCheck = { _, work in work() }
        NotificationController.deliveredIdentifiers = { done in
            calls += 1
            done([])
        }
        NotificationController.observeDelivery(identifier: "session-attention-a1")
        spinMain(1)
        XCTAssertEqual(calls, NotificationController.deliveryCheckRetries + 1)
        XCTAssertEqual(lines, ["attention-evidence: delivered id=session-attention-a1 listed=0 count=0"])
    }

    func testObserveDeliveryIgnoresOtherNotifications() {
        var lines: [String] = []
        var calls = 0
        NotificationController.evidenceLogLine = { lines.append($0) }
        NotificationController.deliveredIdentifiers = { done in
            calls += 1
            done([])
        }
        NotificationController.observeDelivery(identifier: "ssg-update-available")
        spinMain()
        XCTAssertEqual(calls, 0)
        XCTAssertTrue(lines.isEmpty)
    }

    func testStartLineHoldsTheVersionAndThePid() {
        XCTAssertEqual(
            AttentionEvidenceLog.startLine(version: "1.0.15", pid: 4242),
            "SigmaShake Desktop starting — version=1.0.15 pid=4242 (swift/macOS)")
    }

    func testAppDelegateWritesTheStartLineAfterTheSingleInstanceGuard() throws {
        let url = URL(fileURLWithPath: #filePath)
            .deletingLastPathComponent()
            .deletingLastPathComponent()
            .deletingLastPathComponent()
            .appendingPathComponent("Sources/SigmaShakeDesktop/AppDelegate.swift")
        let src = try String(contentsOf: url, encoding: .utf8)
        let guardAt = try XCTUnwrap(src.range(of: "singleInstance?.acquire() == false"))
        let exitAt = try XCTUnwrap(src.range(of: "another instance is already running"))
        let startAt = try XCTUnwrap(src.range(of: "AttentionEvidenceLog.startLine("))
        XCTAssertLessThan(guardAt.lowerBound, startAt.lowerBound)
        XCTAssertLessThan(exitAt.lowerBound, startAt.lowerBound)
        XCTAssertNil(src.range(of: "SigmaShake Desktop starting"), "the start line must come from startLine()")
    }

    func testPruneDeliveryLogDropsTheIdsThatAreNoLongerPending() {
        var lines: [String] = []
        NotificationController.evidenceLogLine = { lines.append($0) }
        NotificationController.deliveredIdentifiers = { done in done(["session-attention-a1", "session-attention-a2"]) }
        NotificationController.observeDelivery(identifier: "session-attention-a1")
        spinMain()
        XCTAssertEqual(lines.count, 1)
        NotificationController.pruneDeliveryLog(keeping: [AttentionEvidenceLog.attentionIdentifier(askId: "a2")])
        NotificationController.observeDelivery(identifier: "session-attention-a1")
        spinMain()
        XCTAssertEqual(lines.count, 2)
    }

    func testPruneDeliveryLogKeepsTheIdsThatStayPending() {
        var lines: [String] = []
        NotificationController.evidenceLogLine = { lines.append($0) }
        NotificationController.deliveredIdentifiers = { done in done(["session-attention-a1"]) }
        NotificationController.observeDelivery(identifier: "session-attention-a1")
        spinMain()
        NotificationController.pruneDeliveryLog(keeping: ["session-attention-a1"])
        NotificationController.observeDelivery(identifier: "session-attention-a1")
        spinMain()
        XCTAssertEqual(lines.count, 1)
    }

    func testAttentionIdentifierMatchesTheNotificationIdOfTheAskRow() {
        XCTAssertEqual(AttentionEvidenceLog.attentionIdentifier(askId: "a1"), "session-attention-a1")
    }
}
