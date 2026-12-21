import Foundation
import WebKit
import XCTest

@testable import SigmaShakeDesktop

@MainActor
final class NavigationAllowlistMasTests: XCTestCase {
    private let accounts = URL(string: "https://accounts.sigmashake.com/billing")!
    private let docs = URL(string: "https://docs.sigmashake.com/x")!
    private let source = URL(string: "https://github.com/sigmashakeinc/sigmashake")!

    override func tearDown() {
        unsetenv("MAS_BUILD")
        super.tearDown()
    }

    func testTheAccountsAndBillingHostsAreRetiredInEveryLane() {
        let billing = URL(string: "https://billing.sigmashake.com/start-checkout")!
        for isMAS in [false, true] {
            XCTAssertFalse(NavigationAllowlist.allowsExternalOpen(accounts, isMAS: isMAS), "mas=\(isMAS)")
            XCTAssertFalse(NavigationAllowlist.allowsExternalOpen(billing, isMAS: isMAS), "mas=\(isMAS)")
        }
        XCTAssertFalse(NavigationAllowlist.externalOpenHosts.contains("billing.sigmashake.com"))
        XCTAssertFalse(NavigationAllowlist.externalOpenHosts.contains("accounts.sigmashake.com"))
    }

    func testTheSourceHostOpensInEveryLaneAndDocsAndSupportHostsAreRetired() {
        XCTAssertFalse(NavigationAllowlist.externalOpenHosts.contains("support.sigmashake.com"))
        XCTAssertFalse(NavigationAllowlist.externalOpenHosts.contains("docs.sigmashake.com"))
        for isMAS in [false, true] {
            XCTAssertFalse(NavigationAllowlist.allowsExternalOpen(docs, isMAS: isMAS), "mas=\(isMAS)")
            XCTAssertFalse(
                NavigationAllowlist.allowsExternalOpen(URL(string: "https://support.sigmashake.com")!, isMAS: isMAS))
            XCTAssertTrue(NavigationAllowlist.allowsExternalOpen(source, isMAS: isMAS), "mas=\(isMAS)")
        }
    }

    func testOnlyHttpsHostsOnTheListOpen() {
        XCTAssertFalse(NavigationAllowlist.allowsExternalOpen(URL(string: "http://github.com/x")!, isMAS: false))
        XCTAssertFalse(NavigationAllowlist.allowsExternalOpen(URL(string: "https://github.com.evil.test/x")!, isMAS: false))
        XCTAssertFalse(NavigationAllowlist.allowsExternalOpen(URL(string: "https://example.com/")!, isMAS: false))
    }

    func testMasDefaultReadsTheLane() {
        setenv("MAS_BUILD", "1", 1)
        XCTAssertTrue(SsgPath.isMAS)
        XCTAssertFalse(NavigationAllowlist.allowsExternalOpen(accounts))
        XCTAssertTrue(NavigationAllowlist.allowsExternalOpen(source))
    }

    private func decide(_ url: String, isMAS: Bool) -> (policy: WKNavigationActionPolicy, opened: [String]) {
        var opened: [String] = []
        let policy = WebDownloadDelegate.navigationDecision(
            url: URL(string: url)!, isMainFrame: true, isMAS: isMAS, openExternal: { opened.append($0) })
        return (policy, opened)
    }

    func testMasMainFrameNeverOpensTheRetiredPurchaseOrAccountHosts() {
        for url in [
            "https://billing.sigmashake.com/start-checkout", "https://accounts.sigmashake.com/",
            "https://example.com/pay", "http://billing.sigmashake.com/x",
        ] {
            let r = decide(url, isMAS: true)
            XCTAssertEqual(r.policy, .cancel, url)
            XCTAssertTrue(r.opened.isEmpty, "MAS must not open \(url), got \(r.opened)")
        }
    }

    func testMainFrameOpensTheSourceHostAndNeverTheRetiredDocsHostInTheMasLane() {
        let docsMas = decide("https://docs.sigmashake.com/guide", isMAS: true)
        XCTAssertEqual(docsMas.policy, .cancel)
        XCTAssertTrue(docsMas.opened.isEmpty, "MAS must not open the retired docs host, got \(docsMas.opened)")
        for isMAS in [false, true] {
            let sourceResult = decide("https://github.com/sigmashakeinc/sigmashake", isMAS: isMAS)
            XCTAssertEqual(sourceResult.policy, .cancel)
            XCTAssertEqual(sourceResult.opened, ["https://github.com/sigmashakeinc/sigmashake"])
        }
    }
}
