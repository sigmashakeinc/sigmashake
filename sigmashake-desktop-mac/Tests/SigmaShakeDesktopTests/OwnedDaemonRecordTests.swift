import Foundation
import XCTest

@testable import SigmaShakeDesktop

final class OwnedDaemonRecordTests: SSDTestCase {
    func testTheDaemonRecordUsesItsOwnKeyAndTheSameRules() {
        let defaults = SecurityScopedBookmarks.defaults
        XCTAssertEqual(OwnedDaemonRecord.key, "ssg.ownedDaemon")
        XCTAssertNotEqual(OwnedDaemonRecord.key, OwnedServeRecord.key)
        XCTAssertNil(OwnedDaemonRecord.read(), "no record")
        for text in ["", "x", "5:", ":7", "1:7", "9:0", "9:7:7"] {
            defaults.set(text, forKey: OwnedDaemonRecord.key)
            XCTAssertNil(OwnedDaemonRecord.read(), "'\(text)' is not a record")
        }
        defaults.set("9:7", forKey: OwnedDaemonRecord.key)
        XCTAssertEqual(OwnedDaemonRecord.read(), ChildLifetime.Child(pid: 9, startSec: 7))
        XCTAssertNil(OwnedServeRecord.read(), "the serve record is a different key")
        XCTAssertNil(OwnedDaemonRecord.match(pid: 10, isSame: { _ in true }), "another pid")
        XCTAssertNil(OwnedDaemonRecord.match(pid: 9, isSame: { _ in false }), "another start time")
        XCTAssertNotNil(OwnedDaemonRecord.match(pid: 9, isSame: { _ in true }))
    }

    func testWriteStoresPidAndStartTimeAndIgnoresAMissingProcess() throws {
        OwnedDaemonRecord.write(pid: 1 << 30)
        XCTAssertNil(OwnedDaemonRecord.read())
        let me = getpid()
        OwnedDaemonRecord.write(pid: me)
        let start = try XCTUnwrap(ChildLifetime.startTime(of: me))
        XCTAssertEqual(OwnedDaemonRecord.read(), ChildLifetime.Child(pid: me, startSec: start))
        XCTAssertNotNil(OwnedDaemonRecord.match(pid: me))
    }
}
