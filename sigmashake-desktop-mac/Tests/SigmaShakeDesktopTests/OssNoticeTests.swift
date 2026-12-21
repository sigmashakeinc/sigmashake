import AppKit
import Foundation
import XCTest

@testable import SigmaShakeDesktop

@MainActor
final class OssNoticeTests: SSDTestCase {
    private var savedPresent: ((NSAlert) -> NSApplication.ModalResponse)!
    private var savedOpenURL: ((URL) -> Void)!
    private var presented: [NSAlert] = []
    private var opened: [URL] = []
    private var response: NSApplication.ModalResponse = .alertFirstButtonReturn

    override func setUpWithError() throws {
        try super.setUpWithError()
        presented = []
        opened = []
        response = .alertFirstButtonReturn
        savedPresent = OssNotice.present
        savedOpenURL = AppContext.openURL
        OssNotice.present = { [unowned self] alert in
            self.presented.append(alert)
            return self.response
        }
        AppContext.openURL = { [unowned self] url in self.opened.append(url) }
    }

    override func tearDown() {
        OssNotice.present = savedPresent
        AppContext.openURL = savedOpenURL
        super.tearDown()
    }

    func testTheNoticeTextAndIdMatchTheContract() {
        XCTAssertEqual(OssNotice.id, "oss-2026-12")
        XCTAssertEqual(OssNotice.url, "https://github.com/sigmashakeinc/sigmashake")
        XCTAssertEqual(
            OssNotice.text,
            "SigmaShake is now open source (Apache-2.0) and free. No license or subscription is needed. Source and releases: https://github.com/sigmashakeinc/sigmashake"
        )
    }

    func testShouldShowIsTrueOnlyForAnIdThatWasNotSeen() {
        XCTAssertTrue(OssNotice.shouldShow(seenId: nil))
        XCTAssertTrue(OssNotice.shouldShow(seenId: ""))
        XCTAssertTrue(OssNotice.shouldShow(seenId: "oss-2026-11"))
        XCTAssertFalse(OssNotice.shouldShow(seenId: "oss-2026-12"))
        XCTAssertFalse(OssNotice.shouldShow(seenId: " oss-2026-12\n"))
    }

    func testTheNoticeShowsOnceAndNotOnTheNextRun() {
        XCTAssertTrue(OssNotice.showIfNeeded())
        XCTAssertEqual(presented.count, 1)
        XCTAssertEqual(presented.first?.informativeText, OssNotice.text)
        XCTAssertEqual(OssNotice.readSeenId(), OssNotice.id)
        XCTAssertFalse(OssNotice.showIfNeeded(), "the second run stays quiet")
        XCTAssertEqual(presented.count, 1)
    }

    func testANewNoticeIdShowsAgain() throws {
        XCTAssertTrue(OssNotice.showIfNeeded())
        try "oss-2026-01".write(toFile: OssNotice.seenPath(), atomically: true, encoding: .utf8)
        XCTAssertTrue(OssNotice.showIfNeeded(), "an old id does not hide the current notice")
        XCTAssertEqual(presented.count, 2)
    }

    func testTheNoticeIsMarkedSeenBeforeItIsPresented() {
        var seenWhilePresented: String?
        OssNotice.present = { _ in
            seenWhilePresented = OssNotice.readSeenId()
            return .alertFirstButtonReturn
        }
        XCTAssertTrue(OssNotice.showIfNeeded())
        XCTAssertEqual(seenWhilePresented, OssNotice.id, "a crash in the alert does not repeat the notice")
    }

    func testTheOkButtonOpensNothing() {
        response = .alertFirstButtonReturn
        _ = OssNotice.showIfNeeded()
        XCTAssertTrue(opened.isEmpty)
    }

    func testTheSourceButtonOpensTheSourceRepository() {
        response = .alertSecondButtonReturn
        _ = OssNotice.showIfNeeded()
        XCTAssertEqual(opened.map(\.absoluteString), [OssNotice.url])
    }

    func testTheAlertHasTwoButtonsAndNoPurchaseWords() {
        let alert = OssNotice.alert()
        XCTAssertEqual(alert.buttons.map(\.title), ["OK", "Open Source and Releases"])
        let words = (alert.messageText + " " + alert.informativeText).lowercased()
        for banned in ["subscribe", "upgrade", "buy", "price", "checkout"] {
            XCTAssertFalse(words.contains(banned), banned)
        }
    }
}
