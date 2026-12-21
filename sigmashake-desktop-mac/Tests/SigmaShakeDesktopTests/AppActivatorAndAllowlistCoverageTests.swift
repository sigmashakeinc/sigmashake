import AppKit
import WebKit
import XCTest

@testable import SigmaShakeDesktop

@MainActor
final class AppActivatorAndAllowlistCoverageTests: SSDTestCase {

    func testAllowsInFrameSsgViewScheme() {
        XCTAssertTrue(NavigationAllowlist.allowsInFrame(URL(string: "ssgview://setup/index.html")!))
    }

    func testAllowsInFrameLoopbackHosts() {
        XCTAssertTrue(NavigationAllowlist.allowsInFrame(URL(string: "http://127.0.0.1:5599/")!))
        XCTAssertTrue(NavigationAllowlist.allowsInFrame(URL(string: "https://localhost/plugins")!))
    }

    func testAllowsInFrameAboutBlankAndSrcdoc() {
        XCTAssertTrue(NavigationAllowlist.allowsInFrame(URL(string: "about:blank")!))
        XCTAssertTrue(NavigationAllowlist.allowsInFrame(URL(string: "about:srcdoc")!))
        XCTAssertFalse(NavigationAllowlist.allowsInFrame(URL(string: "about:config")!))
    }

    func testAllowsInFrameRejectsRemoteHost() {
        XCTAssertFalse(NavigationAllowlist.allowsInFrame(URL(string: "https://evil.example.com")!))
    }

    func testAllowsInFrameRejectsNonHTTPScheme() {
        XCTAssertFalse(
            NavigationAllowlist.allowsInFrame(URL(string: "javascript:alert(1)")!),
            "a javascript: scheme is never in-frame-allowed")
    }

    func testAllowsInFrameRejectsSchemeless() {
        XCTAssertFalse(NavigationAllowlist.allowsInFrame(URL(string: "/relative/path")!))
    }

    func testAllowsInFrameHTTPHostlessIsRejected() {
        if let u = URL(string: "http:///just/path") {
            XCTAssertFalse(NavigationAllowlist.allowsInFrame(u))
        }
    }

    func testAllowsExternalOpenFirstPartyHosts() {
        XCTAssertTrue(
            NavigationAllowlist.allowsExternalOpen(URL(string: "https://github.com/sigmashakeinc/sigmashake")!))
        XCTAssertFalse(
            NavigationAllowlist.allowsExternalOpen(URL(string: "https://docs.sigmashake.com")!))
        XCTAssertFalse(
            NavigationAllowlist.allowsExternalOpen(URL(string: "https://support.sigmashake.com/t")!))
        XCTAssertFalse(
            NavigationAllowlist.allowsExternalOpen(URL(string: "https://accounts.sigmashake.com")!))
    }

    func testAllowsExternalOpenRejectsNonHTTPS() {
        XCTAssertFalse(
            NavigationAllowlist.allowsExternalOpen(URL(string: "http://github.com")!),
            "an http (non-TLS) URL is rejected even for an allowed host")
    }

    func testAllowsExternalOpenRejectsOtherHost() {
        XCTAssertFalse(
            NavigationAllowlist.allowsExternalOpen(URL(string: "https://sigmashake.com")!),
            "the bare apex is not in the external-open set")
    }

    func testAllowsExternalOpenRejectsSchemeless() {
        XCTAssertFalse(NavigationAllowlist.allowsExternalOpen(URL(string: "/relative")!))
    }
}
