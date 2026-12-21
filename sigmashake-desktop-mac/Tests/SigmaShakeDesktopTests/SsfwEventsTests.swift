import Foundation
import SsfwContract
import XCTest

@testable import SigmaShakeDesktop

final class SsfwEventsTests: XCTestCase {
    private let viewOrigin = "ssgview://app"
    private let mainOrigin = "http://127.0.0.1:5599"

    private func envelope(
        _ name: String, _ payload: [String: Any], window: String, origin: String,
        lane: SSFWLane = .direct
    ) throws -> [String: Any] {
        let text = try SsfwEvents.envelope(
            name, payload: payload, window: window, origin: origin, livePort: 5599, os: .mac, lane: lane)
        return try XCTUnwrap(JSON.parse(text) as? [String: Any])
    }

    func testEverySetupStatusOfTheShellBuildsAnEnvelope() throws {
        let statuses: [SetupStatus] = [
            .resolving, .startingDaemon, .downloadingSsg(percent: 10, bytes: 5, total: 50), .ready,
            .error(stage: .ssgNotFound, message: "a"), .error(stage: .daemonSpawnFailed, message: "b"),
            .error(stage: .daemonFailed, message: "c"), .error(stage: .windowFailed, message: "d"),
        ]
        for status in statuses {
            let got = try envelope("setupStatus", status.json, window: "setup", origin: viewOrigin)
            XCTAssertEqual(got["v"] as? Int, 1)
            XCTAssertEqual(got["event"] as? String, "setupStatus")
            XCTAssertEqual((got["payload"] as? [String: Any])?["status"] as? String, status.json["status"] as? String)
        }
    }

    func testTheOtherObjectEventsBuildAnEnvelopeForTheDashboardWindow() throws {
        let note: [String: Any] = ["body": "b", "id": "i", "route": "/r", "title": "t"]
        let cases: [(String, [String: Any])] = [
            ("configTamper", note.merging(["eventAt": 1]) { a, _ in a }),
            ("memoryTamper", note.merging(["eventAt": 2]) { a, _ in a }),
            ("sessionAttention", note),
            ("ssgUpdateAvailable", note.merging(["version": "1.2.3"]) { a, _ in a }),
        ]
        for (name, payload) in cases {
            let got = try envelope(name, payload, window: "main", origin: mainOrigin)
            XCTAssertEqual(got["event"] as? String, name)
            XCTAssertEqual((got["payload"] as? [String: Any])?["id"] as? String, "i")
        }
    }

    func testTheMasLaneAlsoGetsTheSetupStatus() throws {
        let got = try envelope(
            "setupStatus", SetupStatus.ready.json, window: "setup", origin: viewOrigin, lane: .mas)
        XCTAssertEqual(got["event"] as? String, "setupStatus")
    }

    func testAnUnknownEventNameIsRefused() {
        XCTAssertThrowsError(try SsfwEvents.envelope("ping", payload: [:], window: "setup", origin: viewOrigin)) {
            XCTAssertEqual($0 as? SsfwEvents.Failure, .unknownEvent("ping"))
        }
    }

    func testNavigateHasNoObjectPayload() {
        XCTAssertThrowsError(try SsfwEvents.envelope("navigate", payload: ["url": "x"], window: "setup", origin: viewOrigin)) {
            XCTAssertEqual($0 as? SsfwEvents.Failure, .notAnObject("navigate"))
        }
    }

    func testAPayloadThatFailsTheContractIsRefused() {
        let bads: [[String: Any]] = [
            ["status": "bogus"], [:], ["status": "ready", "percent": 500],
            ["status": "error", "stage": "nope"],
        ]
        for bad in bads {
            XCTAssertThrowsError(try SsfwEvents.envelope("setupStatus", payload: bad, window: "setup", origin: viewOrigin), "\(bad)")
        }
    }

    func testALongStatusMessageIsClippedAndNotDropped() throws {
        for length in [4001, 5000, 100_000] {
            let long = String(repeating: "x", count: length)
            let got = try envelope(
                "setupStatus", ["status": "error", "stage": "daemon-failed", "message": long], window: "setup",
                origin: viewOrigin)
            let message = try XCTUnwrap((got["payload"] as? [String: Any])?["message"] as? String)
            XCTAssertEqual(message.unicodeScalars.count, 4000, "length \(length)")
            XCTAssertTrue(long.hasPrefix(message), "the clip keeps the start of the text")
        }
    }

    func testAMessageAtTheLimitIsNotChanged() throws {
        let exact = String(repeating: "é", count: 4000)
        let got = try envelope(
            "setupStatus", ["status": "error", "stage": "daemon-failed", "message": exact], window: "setup",
            origin: viewOrigin)
        XCTAssertEqual((got["payload"] as? [String: Any])?["message"] as? String, exact)
    }

    func testTheClipCountsUnicodeScalarsAndNeverSplitsOne() {
        let family = "👨‍👩‍👧"
        XCTAssertEqual(family.unicodeScalars.count, 5)
        let cut = SsfwCodec.clip(String(repeating: family, count: 2), to: 7)
        XCTAssertEqual(cut.unicodeScalars.count, 7)
        XCTAssertEqual(SsfwCodec.clip("abc", to: 3), "abc")
        XCTAssertEqual(SsfwCodec.clip("abcd", to: 3), "abc")
        XCTAssertEqual(SsfwCodec.clip("", to: 0), "")
    }

    func testTheClipReadsOnlyTheKnownTextKeysAtTheTopLevel() {
        let long = String(repeating: "y", count: 300_000)
        let out = SsfwCodec.clipped([
            "error": long, "equivalentCommand": long, "message": long, "log": long, "reason": long, "title": long,
            "count": 3,
        ])
        XCTAssertEqual((out["error"] as? String)?.count, 4000)
        XCTAssertEqual((out["equivalentCommand"] as? String)?.count, 4000)
        XCTAssertEqual((out["message"] as? String)?.count, 4000)
        XCTAssertEqual((out["log"] as? String)?.count, 262_144)
        XCTAssertEqual((out["reason"] as? String)?.count, 1000)
        XCTAssertEqual((out["title"] as? String)?.count, 300_000, "an unknown key is not cut")
        XCTAssertEqual(out["count"] as? Int, 3)
    }

    func testAForeignOriginIsRefused() {
        for origin in ["https://evil.example", "", "ssgview://other", "http://127.0.0.1:5599"] {
            XCTAssertThrowsError(
                try SsfwEvents.envelope("setupStatus", payload: SetupStatus.ready.json, window: "setup", origin: origin),
                origin
            ) { XCTAssertEqual($0 as? SSFWEmitError, .notPermitted, origin) }
        }
    }

    func testAMainEventGoesOnlyToTheLivePort() {
        let attention: [String: Any] = ["body": "b", "id": "i", "route": "/", "title": "t"]
        XCTAssertNoThrow(
            try SsfwEvents.envelope(
                "sessionAttention", payload: attention, window: "main", origin: mainOrigin, livePort: 5599, os: .mac,
                lane: .direct))
        for livePort in [0, 5600, -1, 70000] {
            XCTAssertThrowsError(
                try SsfwEvents.envelope(
                    "sessionAttention", payload: attention, window: "main", origin: mainOrigin, livePort: livePort,
                    os: .mac, lane: .direct), "live port \(livePort)"
            ) { XCTAssertEqual($0 as? SSFWEmitError, .notPermitted, "live port \(livePort)") }
        }
        XCTAssertThrowsError(
            try SsfwEvents.envelope(
                "sessionAttention", payload: attention, window: "main", origin: mainOrigin, os: .mac, lane: .direct)
        ) { XCTAssertEqual($0 as? SSFWEmitError, .notPermitted) }
    }

    func testAnEventGoesOnlyToTheWindowsThatTheGrantsNameAndThatDeclareTheOrigin() {
        for window in ["wizard", "main", "unknown", ""] {
            XCTAssertThrowsError(
                try SsfwEvents.envelope("setupStatus", payload: SetupStatus.ready.json, window: window, origin: viewOrigin),
                window
            ) { XCTAssertEqual($0 as? SSFWEmitError, .notPermitted, window) }
        }
        XCTAssertThrowsError(
            try SsfwEvents.envelope(
                "ssgUpdateAvailable", payload: ["body": "b", "id": "i", "route": "/", "title": "t", "version": "1"],
                window: "setup", origin: viewOrigin)
        ) { XCTAssertEqual($0 as? SSFWEmitError, .notPermitted) }
    }

    func testNoEventNeedsALicense() throws {
        let attention: [String: Any] = ["body": "b", "id": "i", "route": "/", "title": "t"]
        XCTAssertNoThrow(
            try SsfwEvents.envelope(
                "sessionAttention", payload: attention, window: "main", origin: mainOrigin, livePort: 5599, os: .mac,
                lane: .direct))
        XCTAssertNoThrow(
            try SsfwEvents.envelope(
                "setupStatus", payload: SetupStatus.ready.json, window: "setup", origin: viewOrigin, os: .mac,
                lane: .direct))
    }

    func testTheStoreStateEventIsGone() {
        XCTAssertNil(SSFWEvent.ssfwNamed("storeStateChanged"))
        XCTAssertThrowsError(
            try SsfwEvents.envelope(
                "storeStateChanged", payload: ["entitled": false, "surface": false], window: "main",
                origin: mainOrigin, livePort: 5599, os: .mac, lane: .direct)
        ) { XCTAssertEqual($0 as? SsfwEvents.Failure, .unknownEvent("storeStateChanged")) }
    }

    func testTheDefaultLicenseGrantsEveryEventWithoutALicenseFile() throws {
        XCTAssertNoThrow(
            try SsfwEvents.envelope(
                "setupStatus", payload: SetupStatus.ready.json, window: "setup", origin: viewOrigin))
        let attention: [String: Any] = ["body": "b", "id": "i", "route": "/", "title": "t"]
        XCTAssertNoThrow(
            try SsfwEvents.envelope(
                "sessionAttention", payload: attention, window: "main", origin: mainOrigin, livePort: 5599, os: .mac,
                lane: .direct))
    }

    func testTheScriptCallsReceiveWhenThePageHasInstalledSsfw() {
        let js = SsfwEvents.script(envelope: #"{"v":1,"event":"setupStatus","payload":{"status":"ready"}}"#)
        XCTAssertTrue(js.hasPrefix("window.__ssfw && window.__ssfw.receive("))
        XCTAssertTrue(js.contains(#"\"event\""#) || js.contains("setupStatus"))
    }

    func testTheScriptEscapesAClosingScriptTagAndLineSeparators() {
        let js = SsfwEvents.script(envelope: "</script>\u{2028}x")
        XCTAssertFalse(js.contains("</script>"))
        XCTAssertFalse(js.contains("\u{2028}"))
    }

    func testTheOriginOfAWebViewUrl() {
        XCTAssertEqual(SsfwOrigin.string(of: URL(string: "ssgview://app/setup/index.html")), "ssgview://app")
        XCTAssertEqual(SsfwOrigin.string(of: URL(string: "http://127.0.0.1:5599/x")), "http://127.0.0.1:5599")
        XCTAssertEqual(SsfwOrigin.string(of: URL(string: "about:blank")), "")
        XCTAssertEqual(SsfwOrigin.string(of: nil), "")
    }
}
