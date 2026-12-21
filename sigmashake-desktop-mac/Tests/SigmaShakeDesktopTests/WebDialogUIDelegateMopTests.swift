import AppKit
import WebKit
import XCTest

@testable import SigmaShakeDesktop

private final class FakeUIDialogNavAction: WKNavigationAction {
    private let _request: URLRequest
    init(request: URLRequest) {
        self._request = request
        super.init()
    }
    override var request: URLRequest { _request }
}

@MainActor
final class WebDialogUIDelegateMopTests: SSDTestCase {

    func testCreateWebViewWithNilURLReturnsNilAndNoSideEffect() {
        let m = AppContextFixture.install()

        let delegate = WebDialogUIDelegate()
        let webView = WKWebView(frame: .zero)
        var request = URLRequest(url: URL(string: "https://placeholder.invalid")!)
        request.url = nil
        XCTAssertNil(request.url, "test precondition: the fake action carries a url-less request")
        let action = FakeUIDialogNavAction(request: request)

        let result = delegate.webView(
            webView,
            createWebViewWith: WKWebViewConfiguration(),
            for: action,
            windowFeatures: WKWindowFeatures()
        )

        XCTAssertNil(
            result,
            "createWebViewWith must return nil — the macOS shell never hosts a second in-app webview")
        XCTAssertTrue(
            m.windows.log.calls.isEmpty,
            "the nil-url branch must not route any window action")
        XCTAssertTrue(
            m.webBridge.log.calls.isEmpty,
            "the nil-url branch must not push to the web bridge")
        XCTAssertTrue(
            m.menuBar.log.calls.isEmpty,
            "the nil-url branch must not touch the menu bar")
    }

    func testCreateWebViewWithNilURLIsIdempotentlyNil() {
        AppContextFixture.install()
        let delegate = WebDialogUIDelegate()
        let webView = WKWebView(frame: .zero)
        var request = URLRequest(url: URL(string: "https://placeholder.invalid")!)
        request.url = nil
        let action = FakeUIDialogNavAction(request: request)

        let first = delegate.webView(
            webView, createWebViewWith: WKWebViewConfiguration(),
            for: action, windowFeatures: WKWindowFeatures())
        let second = delegate.webView(
            webView, createWebViewWith: WKWebViewConfiguration(),
            for: action, windowFeatures: WKWindowFeatures())

        XCTAssertNil(first)
        XCTAssertNil(second)
    }

    func testDelegateConformsToWKUIDelegate() {
        let delegate = WebDialogUIDelegate()
        XCTAssertTrue(
            delegate.conforms(to: WKUIDelegate.self),
            "WebDialogUIDelegate must adopt WKUIDelegate")
    }

    func testDelegateIsNSObject() {
        let delegate = WebDialogUIDelegate()
        XCTAssertTrue(
            delegate.isKind(of: NSObject.self),
            "WebDialogUIDelegate must subclass NSObject for the ObjC uiDelegate seam")
    }
}
