import Foundation
import XCTest

@testable import SigmaShakeDesktop

final class CallLogTests: XCTestCase {

    func testManyThreadsRecordWithoutLosingOrCorruptingACall() {
        let log = CallLog()
        let threads = 8
        let perThread = 4000
        DispatchQueue.concurrentPerform(iterations: threads) { t in
            for i in 0..<perThread {
                log.record("t\(t)")
                if i % 500 == 0 { _ = log.count("t\(t)") }
            }
        }
        XCTAssertEqual(log.calls.count, threads * perThread)
        for t in 0..<threads { XCTAssertEqual(log.count("t\(t)"), perThread) }
    }

    func testReadsAndResetsRunWhileAnotherThreadRecords() {
        let log = CallLog()
        let writer = expectation(description: "writer done")
        DispatchQueue.global().async {
            for _ in 0..<20_000 { log.record("w") }
            writer.fulfill()
        }
        for _ in 0..<200 {
            _ = log.last
            _ = log.contains("w")
            _ = log.calls.count
            log.reset()
        }
        wait(for: [writer], timeout: 4.0)
        log.reset()
        XCTAssertTrue(log.calls.isEmpty)
        XCTAssertNil(log.last)
    }

    func testTheOrderOfOneThreadIsKept() {
        let log = CallLog()
        log.record("a")
        log.record("b")
        XCTAssertEqual(log.calls, ["a", "b"])
        XCTAssertEqual(log.last, "b")
        XCTAssertTrue(log.contains("a"))
        XCTAssertFalse(log.contains("c"))
    }
}
