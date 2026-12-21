import Foundation
import XCTest

@testable import SigmaShakeDesktop

final class TerminalExecSubscriberTests: SSDTestCase {

    func testParseFrameDecodesTerminalExecEvent() {
        let data = #"{"sessionId":"desktop-exec","command":"swift build","title":"Build"}"#
        let ev = TerminalExecSubscriber.parseFrame(event: "terminal-exec", data: data)
        XCTAssertNotNil(ev, "parseFrame must decode a valid terminal-exec payload")
        XCTAssertEqual(ev?.sessionId, "desktop-exec")
        XCTAssertEqual(ev?.command, "swift build")
        XCTAssertEqual(ev?.title, "Build")
    }

    func testParseFrameDecodesEmptyTitle() {
        let data = #"{"sessionId":"desktop-exec","command":"ls","title":""}"#
        let ev = TerminalExecSubscriber.parseFrame(event: "terminal-exec", data: data)
        XCTAssertNotNil(ev)
        XCTAssertEqual(ev?.title, "")
    }

    func testParseFrameReturnsNilForNonMatchingEvent() {
        let data = #"{"sessionId":"desktop-exec","command":"ls","title":""}"#
        let ev = TerminalExecSubscriber.parseFrame(event: "some-other-event", data: data)
        XCTAssertNil(ev, "parseFrame must return nil for events other than terminal-exec")
    }

    func testParseFrameReturnsNilForEmptyEventName() {
        let data = #"{"sessionId":"desktop-exec","command":"ls","title":""}"#
        let ev = TerminalExecSubscriber.parseFrame(event: "", data: data)
        XCTAssertNil(ev, "parseFrame must return nil when event name is empty")
    }

    func testParseFrameReturnsNilForEmptyData() {
        let ev = TerminalExecSubscriber.parseFrame(event: "terminal-exec", data: "")
        XCTAssertNil(ev, "parseFrame must return nil when data is empty")
    }

    func testParseFrameReturnsNilForMalformedJSON() {
        let ev = TerminalExecSubscriber.parseFrame(event: "terminal-exec", data: "not-json")
        XCTAssertNil(ev, "parseFrame must return nil when data is not valid JSON")
    }

    func testParseFrameReturnsNilForJSONMissingRequiredFields() {
        let ev = TerminalExecSubscriber.parseFrame(
            event: "terminal-exec",
            data: #"{"command":"ls"}"#)
        XCTAssertNil(ev, "parseFrame must return nil when required JSON fields are absent")
    }

    func testParseRawLinesDecodesTerminalExecFrame() {
        let lines = [
            "event: terminal-exec",
            #"data: {"sessionId":"desktop-exec","command":"cargo build","title":"Cargo"}"#,
            "",
        ]
        let ev = TerminalExecSubscriber.parseRawLines(lines)
        XCTAssertNotNil(ev, "parseRawLines must decode a complete terminal-exec SSE frame")
        XCTAssertEqual(ev?.sessionId, "desktop-exec")
        XCTAssertEqual(ev?.command, "cargo build")
        XCTAssertEqual(ev?.title, "Cargo")
    }

    func testParseRawLinesIgnoresNonTerminalExecEvent() {
        let lines = [
            "event: health-update",
            #"data: {"status":"ok"}"#,
            "",
        ]
        let ev = TerminalExecSubscriber.parseRawLines(lines)
        XCTAssertNil(ev, "parseRawLines must return nil for events other than terminal-exec")
    }

    func testParseRawLinesIgnoresLinesWithNoEventField() {
        let lines = [
            #"data: {"sessionId":"desktop-exec","command":"ls","title":""}"#,
            "",
        ]
        let ev = TerminalExecSubscriber.parseRawLines(lines)
        XCTAssertNil(ev, "parseRawLines must return nil when event: field is absent")
    }

    func testParseRawLinesTrimsWhitespaceAroundEventAndData() {
        let lines = [
            "event:terminal-exec",
            #"data:{"sessionId":"desktop-exec","command":"echo hi","title":"echo"}"#,
            "",
        ]
        let ev = TerminalExecSubscriber.parseRawLines(lines)
        XCTAssertNotNil(ev, "parseRawLines must handle SSE lines without space after colon")
        XCTAssertEqual(ev?.sessionId, "desktop-exec")
    }

    func testParseRawLinesIgnoresCommentLines() {
        let lines = [
            ": this is a comment",
            "event: terminal-exec",
            #"data: {"sessionId":"desktop-exec","command":"make","title":"Make"}"#,
            "",
        ]
        let ev = TerminalExecSubscriber.parseRawLines(lines)
        XCTAssertNotNil(ev)
        XCTAssertEqual(ev?.command, "make")
    }

    func testParseRawLinesIgnoresIdAndRetryFields() {
        let lines = [
            "id: 42",
            "retry: 3000",
            "event: terminal-exec",
            #"data: {"sessionId":"desktop-exec","command":"npm test","title":"Test"}"#,
            "",
        ]
        let ev = TerminalExecSubscriber.parseRawLines(lines)
        XCTAssertNotNil(ev)
        XCTAssertEqual(ev?.command, "npm test")
    }

    func testParseRawLinesDispatchesWithoutTrailingBlankLine() {
        let lines = [
            "event: terminal-exec",
            #"data: {"sessionId":"desktop-exec","command":"go test","title":"Go"}"#,
        ]
        let ev = TerminalExecSubscriber.parseRawLines(lines)
        XCTAssertNotNil(ev, "parseRawLines must dispatch even without a trailing blank line")
        XCTAssertEqual(ev?.sessionId, "desktop-exec")
    }

    func testStopIsIdempotent() {
        let sub = TerminalExecSubscriber { _ in }
        sub.stop()
        sub.stop()
    }

    func testStartAfterStopDoesNotDeliver() {
        let sub = TerminalExecSubscriber { _ in XCTFail("handler must not fire after stop") }
        sub.stop()
        sub.start(port: 9999, token: "tok")
        let exp = expectation(description: "serial queue drain")
        DispatchQueue.global().asyncAfter(deadline: .now() + 0.05) { exp.fulfill() }
        wait(for: [exp], timeout: 0.2)
    }

    func testNextBackoffDoublesFromBase() {
        XCTAssertEqual(
            TerminalExecSubscriber.nextBackoff(TerminalExecSubscriber.baseReconnectDelay),
            TerminalExecSubscriber.baseReconnectDelay * 2)
    }

    func testNextBackoffCapsAtMax() {
        let max = TerminalExecSubscriber.maxReconnectDelay
        XCTAssertEqual(TerminalExecSubscriber.nextBackoff(max), max)
        XCTAssertEqual(TerminalExecSubscriber.nextBackoff(max * 10), max)
    }

    func testNextBackoffMonotonicClimbFromBaseReachesCapAndStays() {
        var delay = TerminalExecSubscriber.baseReconnectDelay
        var previous = delay
        for _ in 0..<20 {
            delay = TerminalExecSubscriber.nextBackoff(delay)
            XCTAssertGreaterThanOrEqual(delay, previous)
            XCTAssertLessThanOrEqual(delay, TerminalExecSubscriber.maxReconnectDelay)
            previous = delay
        }
        XCTAssertEqual(delay, TerminalExecSubscriber.maxReconnectDelay)
    }

    func testBaseIsBelowMax() {
        XCTAssertLessThan(TerminalExecSubscriber.baseReconnectDelay, TerminalExecSubscriber.maxReconnectDelay)
    }

    func testStaleConnectionTimeoutExceedsWatchdogPollInterval() {
        XCTAssertLessThan(
            TerminalExecSubscriber.watchdogPollInterval, TerminalExecSubscriber.staleConnectionTimeout)
    }
}
