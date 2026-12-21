import AppKit
import Foundation
import XCTest

@testable import SigmaShakeDesktop

final class WindowStateTests: SSDTestCase {

    private static let storeFile = "desktop-window-state.json"

    private func storePath() -> String {
        sandbox.path(WindowStateTests.storeFile)
    }

    @discardableResult
    private func waitForLoad(_ id: String, timeout: TimeInterval = 1.2) -> NSRect? {
        let deadline = Date().addingTimeInterval(timeout)
        while Date() < deadline {
            if let r = WindowState.load(id) { return r }
            RunLoop.current.run(until: Date().addingTimeInterval(0.02))
        }
        return WindowState.load(id)
    }

    private func spin(_ seconds: TimeInterval) {
        RunLoop.current.run(until: Date().addingTimeInterval(seconds))
    }

    private func assertRectEqual(
        _ a: NSRect, _ b: NSRect,
        _ message: String = "",
        file: StaticString = #filePath, line: UInt = #line
    ) {
        let acc: CGFloat = 0.0001
        XCTAssertEqual(a.origin.x, b.origin.x, accuracy: acc, message, file: file, line: line)
        XCTAssertEqual(a.origin.y, b.origin.y, accuracy: acc, message, file: file, line: line)
        XCTAssertEqual(a.size.width, b.size.width, accuracy: acc, message, file: file, line: line)
        XCTAssertEqual(a.size.height, b.size.height, accuracy: acc, message, file: file, line: line)
    }

    func testLoadNoFileReturnsNil() {
        XCTAssertFalse(FileManager.default.fileExists(atPath: storePath()))
        XCTAssertNil(WindowState.load("main"))
        XCTAssertNil(WindowState.load("wizard"))
    }

    func testLoadMissingIdReturnsNil() {
        let json = """
            {"version":1,"windows":{"main":{"x":10,"y":20,"width":300,"height":250}}}
            """
        sandbox.write(WindowStateTests.storeFile, json)
        XCTAssertNotNil(WindowState.load("main"))
        XCTAssertNil(WindowState.load("does-not-exist"))
    }

    func testSaveThenLoadRoundTripAfterDebounce() {
        let frame = NSRect(x: 50, y: 60, width: 300, height: 250)
        XCTAssertNil(WindowState.load("main"))
        WindowState.save("main", frame: frame)
        XCTAssertNil(WindowState.load("main"))

        guard let loaded = waitForLoad("main") else {
            return XCTFail("debounced save never produced a loadable frame")
        }
        assertRectEqual(loaded, frame)
        XCTAssertTrue(FileManager.default.fileExists(atPath: storePath()))
    }

    func testSaveCoalescesLatestFrameWins() {
        WindowState.save("main", frame: NSRect(x: 1, y: 2, width: 400, height: 300))
        WindowState.save("main", frame: NSRect(x: 9, y: 8, width: 500, height: 360))
        guard let loaded = waitForLoad("main") else {
            return XCTFail("coalesced save never landed")
        }
        assertRectEqual(loaded, NSRect(x: 9, y: 8, width: 500, height: 360))
    }

    func testSaveWritesVersionedShape() {
        WindowState.save("main", frame: NSRect(x: 5, y: 6, width: 220, height: 160))
        guard waitForLoad("main") != nil else {
            return XCTFail("save never landed")
        }
        guard let raw = try? String(contentsOfFile: storePath(), encoding: .utf8),
            let data = raw.data(using: .utf8),
            let obj = try? JSONSerialization.jsonObject(with: data) as? [String: Any]
        else { return XCTFail("store file unreadable / not JSON") }
        XCTAssertEqual(obj["version"] as? Int, 1)
        let windows = obj["windows"] as? [String: Any]
        XCTAssertNotNil(windows)
        let main = windows?["main"] as? [String: Any]
        XCTAssertNotNil(main)
        XCTAssertEqual((main?["x"] as? NSNumber)?.doubleValue ?? -1, 5, accuracy: 0.0001)
        XCTAssertEqual((main?["y"] as? NSNumber)?.doubleValue ?? -1, 6, accuracy: 0.0001)
        XCTAssertEqual((main?["width"] as? NSNumber)?.doubleValue ?? -1, 220, accuracy: 0.0001)
        XCTAssertEqual((main?["height"] as? NSNumber)?.doubleValue ?? -1, 160, accuracy: 0.0001)
    }

    func testSaveInvalidWidthIsNoOp() {
        WindowState.save("main", frame: NSRect(x: 0, y: 0, width: 100, height: 400))
        spin(0.8)
        XCTAssertNil(WindowState.load("main"))
        XCTAssertFalse(FileManager.default.fileExists(atPath: storePath()))
    }

    func testSaveInvalidHeightIsNoOp() {
        WindowState.save("main", frame: NSRect(x: 0, y: 0, width: 400, height: 100))
        spin(0.8)
        XCTAssertNil(WindowState.load("main"))
    }

    func testSaveExactlyMinimumIsValid() {
        WindowState.save("edge", frame: NSRect(x: 12, y: 34, width: 200, height: 150))
        guard let loaded = waitForLoad("edge") else {
            return XCTFail("minimum-size frame should persist")
        }
        assertRectEqual(loaded, NSRect(x: 12, y: 34, width: 200, height: 150))
    }

    func testSaveNonFiniteIsNoOp() {
        WindowState.save(
            "nan",
            frame: NSRect(
                x: 0, y: 0,
                width: CGFloat.nan, height: 300))
        WindowState.save(
            "inf",
            frame: NSRect(
                x: CGFloat.infinity, y: 0,
                width: 300, height: 300))
        spin(0.8)
        XCTAssertNil(WindowState.load("nan"))
        XCTAssertNil(WindowState.load("inf"))
        XCTAssertFalse(FileManager.default.fileExists(atPath: storePath()))
    }

    func testCorruptStoreReturnsNil() {
        sandbox.write(WindowStateTests.storeFile, "{ this is not valid json ]")
        XCTAssertNil(WindowState.load("main"))
    }

    func testWrongVersionStoreReturnsNil() {
        let json = """
            {"version":2,"windows":{"main":{"x":1,"y":2,"width":300,"height":250}}}
            """
        sandbox.write(WindowStateTests.storeFile, json)
        XCTAssertNil(WindowState.load("main"))
    }

    func testMissingWindowsKeyReturnsNil() {
        sandbox.write(WindowStateTests.storeFile, "{\"version\":1}")
        XCTAssertNil(WindowState.load("main"))
    }

    func testWindowsNotObjectReturnsNil() {
        sandbox.write(WindowStateTests.storeFile, "{\"version\":1,\"windows\":[]}")
        XCTAssertNil(WindowState.load("main"))
    }

    func testEntryMissingFieldIsSkipped() {
        let json = """
            {"version":1,"windows":{"main":{"x":1,"y":2,"width":300}}}
            """
        sandbox.write(WindowStateTests.storeFile, json)
        XCTAssertNil(WindowState.load("main"))
    }

    func testEntryNotObjectIsSkipped() {
        let json = """
            {"version":1,"windows":{"main":"nope","other":{"x":1,"y":2,"width":300,"height":250}}}
            """
        sandbox.write(WindowStateTests.storeFile, json)
        XCTAssertNil(WindowState.load("main"))
        XCTAssertNotNil(WindowState.load("other"))
    }

    func testStoredInvalidFrameLoadsNil() {
        let json = """
            {"version":1,"windows":{"tiny":{"x":0,"y":0,"width":100,"height":80}}}
            """
        sandbox.write(WindowStateTests.storeFile, json)
        XCTAssertNil(WindowState.load("tiny"))
    }

    func testLoadHandWrittenIntegerJSON() {
        let json = """
            {"version":1,"windows":{"main":{"x":50,"y":60,"width":300,"height":250}}}
            """
        sandbox.write(WindowStateTests.storeFile, json)
        guard let loaded = WindowState.load("main") else {
            return XCTFail("valid hand-written JSON should load")
        }
        assertRectEqual(loaded, NSRect(x: 50, y: 60, width: 300, height: 250))
    }

    func testLoadHandWrittenFractionalJSON() {
        let json = """
            {"version":1,"windows":{"main":{"x":50.5,"y":60.25,"width":300.75,"height":250.125}}}
            """
        sandbox.write(WindowStateTests.storeFile, json)
        guard let loaded = WindowState.load("main") else {
            return XCTFail("fractional JSON should load")
        }
        assertRectEqual(loaded, NSRect(x: 50.5, y: 60.25, width: 300.75, height: 250.125))
    }

    func testLoadStringFieldIsRejected() {
        let json = """
            {"version":1,"windows":{"main":{"x":"50","y":60,"width":300,"height":250}}}
            """
        sandbox.write(WindowStateTests.storeFile, json)
        XCTAssertNil(WindowState.load("main"))
    }

    func testPersistTwoIdsAndReloadBoth() {
        let mainFrame = NSRect(x: 11, y: 22, width: 640, height: 480)
        let wizardFrame = NSRect(x: 33, y: 44, width: 420, height: 360)
        WindowState.save("main", frame: mainFrame)
        WindowState.save("wizard", frame: wizardFrame)

        guard waitForLoad("main") != nil, waitForLoad("wizard") != nil else {
            return XCTFail("both ids should land after debounce")
        }
        assertRectEqual(WindowState.load("main")!, mainFrame)
        assertRectEqual(WindowState.load("wizard")!, wizardFrame)
    }

    func testSecondSaveMergesWithExistingStore() {
        WindowState.save("main", frame: NSRect(x: 1, y: 1, width: 300, height: 300))
        XCTAssertNotNil(waitForLoad("main"))

        WindowState.save("wizard", frame: NSRect(x: 2, y: 2, width: 320, height: 320))
        XCTAssertNotNil(waitForLoad("wizard"))

        XCTAssertNotNil(WindowState.load("main"))
        assertRectEqual(WindowState.load("main")!, NSRect(x: 1, y: 1, width: 300, height: 300))
    }

    func testOverwriteExistingIdReplacesFile() {
        WindowState.save("main", frame: NSRect(x: 0, y: 0, width: 300, height: 300))
        XCTAssertNotNil(waitForLoad("main"))

        WindowState.save("main", frame: NSRect(x: 7, y: 7, width: 360, height: 340))
        let deadline = Date().addingTimeInterval(1.2)
        while Date() < deadline {
            if let r = WindowState.load("main"), abs(r.origin.x - 7) < 0.001 { break }
            RunLoop.current.run(until: Date().addingTimeInterval(0.02))
        }
        assertRectEqual(WindowState.load("main")!, NSRect(x: 7, y: 7, width: 360, height: 340))
    }

    func testSaveCreatesMissingHomeDirectory() {
        try? FileManager.default.removeItem(atPath: sandbox.home)
        XCTAssertFalse(FileManager.default.fileExists(atPath: sandbox.home))

        WindowState.save("main", frame: NSRect(x: 3, y: 3, width: 300, height: 300))
        guard let loaded = waitForLoad("main") else {
            return XCTFail("save should recreate the home dir and persist")
        }
        assertRectEqual(loaded, NSRect(x: 3, y: 3, width: 300, height: 300))
        XCTAssertTrue(FileManager.default.fileExists(atPath: storePath()))
    }
}
