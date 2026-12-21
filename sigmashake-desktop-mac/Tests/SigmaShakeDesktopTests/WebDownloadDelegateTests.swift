import AppKit
import WebKit
import XCTest

@testable import SigmaShakeDesktop

@MainActor
final class WebDownloadDelegateTests: SSDTestCase {
    func testDelegateConformsToNavigationAndDownloadDelegates() {
        let delegate = WebDownloadDelegate()
        XCTAssertTrue(
            delegate.conforms(to: WKNavigationDelegate.self),
            "WebDownloadDelegate must adopt WKNavigationDelegate")
        XCTAssertTrue(
            delegate.conforms(to: WKDownloadDelegate.self),
            "WebDownloadDelegate must adopt WKDownloadDelegate")
    }
}
