import Foundation
import XCTest

@testable import SigmaShakeDesktop

final class TerminalExecSubscriberStreamTests: SSDTestCase {
    private func eventually(_ timeout: TimeInterval = 8, _ condition: () -> Bool) -> Bool {
        let end = Date().addingTimeInterval(timeout)
        while Date() < end {
            if condition() { return true }
            RunLoop.current.run(mode: .default, before: Date().addingTimeInterval(0.02))
        }
        return condition()
    }

    private final class Box: @unchecked Sendable {
        private let lock = NSLock()
        private var items: [TerminalExecEvent] = []
        func add(_ event: TerminalExecEvent) { lock.lock(); items.append(event); lock.unlock() }
        var all: [TerminalExecEvent] { lock.lock(); defer { lock.unlock() }; return items }
    }

    private final class Reads: @unchecked Sendable {
        private let lock = NSLock()
        private var count = 0
        func bump() { lock.lock(); count += 1; lock.unlock() }
        var value: Int { lock.lock(); defer { lock.unlock() }; return count }
    }

    func testTheStreamRequestAsksForEventsWithTheTokenOfTheCall() throws {
        let server = try XCTUnwrap(LocalHTTPServer { _, _ in (200, "") })
        defer { server.stop() }
        let subscriber = TerminalExecSubscriber { _ in }
        subscriber.reconnectDelayOverride = 0.05
        subscriber.start(port: { server.port }, token: { "stream-tok" })
        XCTAssertTrue(eventually { !server.requests.isEmpty }, "the subscriber connected")
        subscriber.stop()
        let request = try XCTUnwrap(server.requests.first)
        XCTAssertTrue(request.hasPrefix("GET /api/events "), request)
        XCTAssertTrue(request.contains("Authorization: Bearer stream-tok"), request)
        XCTAssertTrue(request.contains("Accept: text/event-stream"), request)
    }

    func testAFrameThatIsNotTerminalExecIsNotDelivered() throws {
        let frame = "event: other\ndata: {\"sessionId\":\"a\",\"command\":\"b\",\"title\":\"c\"}\n\n: comment\n\n"
        let server = try XCTUnwrap(LocalHTTPServer { _, _ in (200, frame) })
        defer { server.stop() }
        let box = Box()
        let subscriber = TerminalExecSubscriber { box.add($0) }
        subscriber.reconnectDelayOverride = 0.05
        subscriber.start(port: { server.port }, token: { "" })
        XCTAssertTrue(eventually { server.requests.count >= 2 }, "the stream ended and the subscriber came back")
        subscriber.stop()
        XCTAssertTrue(box.all.isEmpty)
        let first = try XCTUnwrap(server.requests.first)
        XCTAssertFalse(first.contains("Authorization"), "no token, no header")
    }

    func testAFailedStatusMakesTheSubscriberReconnect() throws {
        let server = try XCTUnwrap(LocalHTTPServer { _, _ in (503, "down") })
        defer { server.stop() }
        let box = Box()
        let subscriber = TerminalExecSubscriber { box.add($0) }
        subscriber.reconnectDelayOverride = 0.05
        subscriber.start(port: { server.port }, token: { "t" })
        XCTAssertTrue(eventually { server.requests.count >= 2 }, "a 503 gives a reconnect")
        subscriber.stop()
        XCTAssertTrue(box.all.isEmpty)
    }

    func testNoLivePortMakesNoConnectionAndSendsNoToken() throws {
        let server = try XCTUnwrap(LocalHTTPServer { _, _ in (200, "") })
        defer { server.stop() }
        let tokenReads = Reads()
        let subscriber = TerminalExecSubscriber { _ in }
        subscriber.reconnectDelayOverride = 0.05
        subscriber.start(port: { nil }, token: { tokenReads.bump(); return "t" })
        RunLoop.main.run(until: Date().addingTimeInterval(0.4))
        subscriber.stop()
        XCTAssertTrue(server.requests.isEmpty)
        XCTAssertEqual(tokenReads.value, 0, "the token is not even read without a live port")
    }
}
