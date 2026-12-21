import Foundation
import XCTest

@testable import SigmaShakeDesktop

#if !MAS_BUILD

import Sparkle

@available(macOS, deprecated, message: "the test builds appcast items with the dictionary initializer")
@MainActor
final class SparkleDelegateTests: SSDTestCase {

    private func makeUpdater() -> SPUUpdater {
        SPUStandardUpdaterController(startingUpdater: false, updaterDelegate: nil, userDriverDelegate: nil).updater
    }

    private func makeItem(version: String) throws -> SUAppcastItem {
        let enclosure: [String: Any] = [
            "url": "https://github.com/sigmashakeinc/sigmashake/releases/download/desktop-mac-v\(version)/test-\(version).zip",
            "sparkle:version": version,
            "sparkle:shortVersionString": version,
            "length": "10",
            "type": "application/octet-stream",
            "sparkle:edSignature": "c2lnbmF0dXJl",
        ]
        let dict: [String: Any] = [
            "title": "SigmaShake Desktop \(version)",
            "sparkle:version": version,
            "sparkle:shortVersionString": version,
            "enclosure": enclosure,
        ]
        return try XCTUnwrap(
            SUAppcastItem(dictionary: dict, relativeTo: nil, failureReason: nil),
            "Sparkle refused the appcast item dictionary")
    }

    private func pin(skip: String) {
        RollbackPinStore.save(RollbackPin(skipVersion: skip, rolledBackTo: "1.0.0", reason: "test", at: "2026-10-26T00:00:00Z"))
    }

    func testTheFeedUrlIsTheDeveloperIdAppcast() {
        let url = SparkleDelegate().feedURLString(for: makeUpdater())
        XCTAssertEqual(url, "https://github.com/sigmashakeinc/sigmashake/releases/download/updates/desktop-mac-appcast.xml")
    }

    func testAFoundUpdateRaisesTheTrayRowAndWritesTheUpdateState() throws {
        let mocks = AppContextFixture.install()
        let item = try makeItem(version: "7.8.9")
        SparkleDelegate().updater(makeUpdater(), didFindValidUpdate: item)
        XCTAssertEqual(mocks.menuBar.pendingUpdate, item.displayVersionString)
        let state = try String(contentsOfFile: sandbox.path("desktop-update-state.json"), encoding: .utf8)
        XCTAssertTrue(state.contains(item.versionString), state)
        XCTAssertTrue(state.contains("notifiedAt"), state)
    }

    func testARelaunchForAnUpdateRecordsTheSparkleInitiator() {
        SparkleDelegate().updaterWillRelaunchApplication(makeUpdater())
        XCTAssertEqual(AppContext.shared.shutdownInitiator, .sparkleRelaunch)
    }

    func testNoUpdateAndAnAbortOnlyWriteTheLog() {
        let delegate = SparkleDelegate()
        delegate.updaterDidNotFindUpdate(makeUpdater())
        delegate.updater(makeUpdater(), didAbortWithError: NSError(domain: "test", code: 7))
        let log = (try? String(contentsOfFile: Log.todayLogPath(), encoding: .utf8)) ?? ""
        let seen = expectation(description: "log lines")
        DispatchQueue.main.asyncAfter(deadline: .now() + 0.3) { seen.fulfill() }
        wait(for: [seen], timeout: 2)
        let after = (try? String(contentsOfFile: Log.todayLogPath(), encoding: .utf8)) ?? log
        XCTAssertTrue(after.contains("updater: no update available"), after)
        XCTAssertTrue(after.contains("updater: aborted:"), after)
    }

    func testARolledBackVersionIsVetoed() throws {
        pin(skip: "3.0.0")
        let item = try makeItem(version: "3.0.0")
        XCTAssertThrowsError(
            try SparkleDelegate().updater(makeUpdater(), shouldProceedWithUpdate: item, updateCheck: .updates)
        ) { error in
            XCTAssertEqual((error as NSError).domain, "com.sigmashake.desktop.rollback")
        }
        XCTAssertNotNil(RollbackPinStore.load(), "a veto keeps the pin")
    }

    func testANewerVersionPassesAndClearsTheStalePin() throws {
        pin(skip: "3.0.0")
        let item = try makeItem(version: "3.1.0")
        XCTAssertNoThrow(
            try SparkleDelegate().updater(makeUpdater(), shouldProceedWithUpdate: item, updateCheck: .updates))
        XCTAssertNil(RollbackPinStore.load(), "a newer release clears the pin")
    }

    func testAnOlderVersionPassesAndKeepsThePin() throws {
        pin(skip: "3.0.0")
        let item = try makeItem(version: "2.9.0")
        XCTAssertNoThrow(
            try SparkleDelegate().updater(makeUpdater(), shouldProceedWithUpdate: item, updateCheck: .updates))
        XCTAssertNotNil(RollbackPinStore.load())
    }

    func testNoPinMeansNoVeto() throws {
        let item = try makeItem(version: "3.0.0")
        XCTAssertNoThrow(
            try SparkleDelegate().updater(makeUpdater(), shouldProceedWithUpdate: item, updateCheck: .updates))
    }
}

#endif
