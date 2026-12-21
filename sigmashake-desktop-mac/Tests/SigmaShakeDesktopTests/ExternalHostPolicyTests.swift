import AppKit
import Foundation
import XCTest

@testable import SigmaShakeDesktop

final class ExternalHostPolicyTests: SSDTestCase {
    private var savedOpen: ((URL) -> Void)!
    private var savedConfirm: ((String) -> Bool)!
    private var opened: [String] = []
    private var asked: [String] = []

    override func setUpWithError() throws {
        try super.setUpWithError()
        savedOpen = AppContext.openURL
        savedConfirm = AppContext.confirmForeignHost
        opened = []
        asked = []
        AppContext.openURL = { [unowned self] in self.opened.append($0.absoluteString) }
    }

    override func tearDown() {
        AppContext.openURL = savedOpen
        AppContext.confirmForeignHost = savedConfirm
        super.tearDown()
    }

    func testFirstPartyHostTable() {
        let first = [
            "https://sigmashake.com/privacy", "https://github.com/x",
            "https://GitHub.com/sigmashakeinc/sigmashake",
        ]
        let foreign = [
            "https://example.com/", "https://sigmashake.com.evil.test/", "https://evilsigmashake.com/",
            "https://sigmashake.com.evil.test/sigmashake.com", "https://xn--sigmashake-9ya.com/",
            "https://notsigmashake.com/", "https://github.com.evil.test/",
            "https://docs.sigmashake.com/x", "https://accounts.sigmashake.com/", "https://billing.sigmashake.com/start-checkout",
            "https://hub.sigmashake.com/", "https://support.sigmashake.com/t", "https://other.sigmashake.com/", "https://apps.apple.com/account/subscriptions",
        ]
        for s in first { XCTAssertTrue(AppContext.isFirstPartyExternalHost(URL(string: s)!), s) }
        for s in foreign { XCTAssertFalse(AppContext.isFirstPartyExternalHost(URL(string: s)!), s) }
    }

    func testFirstPartyHostOpensWithNoQuestion() {
        AppContext.confirmForeignHost = { [unowned self] host in
            self.asked.append(host)
            return false
        }
        AppContext.shared.openExternal("https://github.com/sigmashakeinc/sigmashake")
        XCTAssertEqual(opened, ["https://github.com/sigmashakeinc/sigmashake"])
        XCTAssertTrue(asked.isEmpty)
    }

    func testForeignHostNeedsConfirmationAndDeclineDropsIt() {
        AppContext.confirmForeignHost = { [unowned self] host in
            self.asked.append(host)
            return false
        }
        AppContext.shared.openExternal("https://example.com/page")
        XCTAssertEqual(asked, ["example.com"])
        XCTAssertTrue(opened.isEmpty, "a declined host must not open, got \(opened)")
    }

    func testForeignHostOpensAfterConfirmation() {
        AppContext.confirmForeignHost = { _ in true }
        AppContext.shared.openExternal("https://example.com/page")
        XCTAssertEqual(opened, ["https://example.com/page"])
    }

    func testLookAlikeHostIsAskedAbout() {
        AppContext.confirmForeignHost = { [unowned self] host in
            self.asked.append(host)
            return false
        }
        AppContext.shared.openExternal("https://sigmashake.com.evil.test/login")
        XCTAssertEqual(asked, ["sigmashake.com.evil.test"])
        XCTAssertTrue(opened.isEmpty)
    }

    func testUnsafeURLsNeverReachTheQuestionOrTheBrowser() {
        AppContext.confirmForeignHost = { [unowned self] host in
            self.asked.append(host)
            return true
        }
        for s in [
            "javascript:alert(1)", "file:///etc/passwd", "https://good.example@example.com/",
            "https://user:pw@example.com/", "ssh://evil.example/x",
        ] {
            AppContext.shared.openExternal(s)
        }
        XCTAssertTrue(opened.isEmpty, "got \(opened)")
        XCTAssertTrue(asked.isEmpty, "got \(asked)")
    }

    func testTheDialogDefaultButtonIsCancel() throws {
        let source = try String(
            contentsOfFile: URL(fileURLWithPath: #filePath)
                .deletingLastPathComponent().deletingLastPathComponent().deletingLastPathComponent()
                .appendingPathComponent("Sources/SigmaShakeDesktop/AppContext.swift").path,
            encoding: .utf8)
        let cancel = try XCTUnwrap(source.range(of: "addButton(withTitle: \"Cancel\")"))
        let open = try XCTUnwrap(source.range(of: "addButton(withTitle: \"Open \\(host)\")"))
        XCTAssertLessThan(cancel.lowerBound, open.lowerBound, "Cancel must be the first (default) button")
    }
}
