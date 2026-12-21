import Foundation
import WebKit
import XCTest

@testable import SigmaShakeDesktop

@MainActor
final class ViewSchemeCSPTests: SSDTestCase {

    private final class FakeSchemeTask: NSObject, WKURLSchemeTask {
        let request: URLRequest
        private(set) var response: URLResponse?
        init(url: URL) { self.request = URLRequest(url: url) }
        func didReceive(_ response: URLResponse) { self.response = response }
        func didReceive(_ data: Data) {}
        func didFinish() {}
        func didFailWithError(_ error: Error) {}
        var httpResponse: HTTPURLResponse? { response as? HTTPURLResponse }
    }

    private final class LoadDelegate: NSObject, WKNavigationDelegate {
        let loaded: XCTestExpectation
        init(_ loaded: XCTestExpectation) { self.loaded = loaded }
        func webView(_ webView: WKWebView, didFinish navigation: WKNavigation!) { loaded.fulfill() }
    }

    private func installFixture(view: String) -> () -> Void {
        let root = sandbox.path("scheme-csp")
        let dir = "\(root)/views/\(view)"
        try? FileManager.default.createDirectory(atPath: dir, withIntermediateDirectories: true)
        let html = """
            <!doctype html><html lang="en"><head><meta charset="utf-8">
            <link rel="stylesheet" href="index.css"></head>
            <body><script type="module" src="index.js"></script></body></html>
            """
        let js = """
            window.__moduleRan = true;
            fetch('index.css').then(function (r) { window.__fetchOk = r.ok; });
            window.__evalBlocked = false;
            try { new Function('return 1')(); } catch (e) { window.__evalBlocked = true; }
            """
        try? html.write(toFile: "\(dir)/index.html", atomically: true, encoding: .utf8)
        try? js.write(toFile: "\(dir)/index.js", atomically: true, encoding: .utf8)
        try? "body{background:#000}".write(toFile: "\(dir)/index.css", atomically: true, encoding: .utf8)
        let saved = ProcessInfo.processInfo.environment["SSD_RESOURCES"]
        setenv("SSD_RESOURCES", root, 1)
        return { if let saved { setenv("SSD_RESOURCES", saved, 1) } else { unsetenv("SSD_RESOURCES") } }
    }

    private func evalString(_ web: WKWebView, _ js: String) async -> String? {
        await withCheckedContinuation { (cont: CheckedContinuation<String?, Never>) in
            web.evaluateJavaScript(js) { value, _ in cont.resume(returning: value as? String) }
        }
    }

    private func waitForTrue(_ web: WKWebView, _ expr: String, timeout: TimeInterval = 15) async -> Bool {
        let deadline = Date().addingTimeInterval(timeout)
        while Date() < deadline {
            if await evalString(web, "String((\(expr)) === true)") == "true" { return true }
            try? await Task.sleep(nanoseconds: 50_000_000)
        }
        return false
    }

    func testPolicyHasNoInlineEvalOrRemoteSource() {
        let csp = ViewSecurity.metaCSP
        XCTAssertTrue(csp.contains("default-src 'none'"))
        XCTAssertTrue(csp.contains("script-src 'self' \(ViewScheme.scheme)://\(ViewScheme.host)"))
        XCTAssertFalse(csp.contains("unsafe-inline"))
        XCTAssertFalse(csp.contains("unsafe-eval"))
        XCTAssertFalse(csp.contains("*"))
        XCTAssertFalse(csp.contains("http:"))
        XCTAssertFalse(csp.contains("https:"))
    }

    func testHeaderPolicyAddsFrameAncestors() {
        XCTAssertEqual(ViewSecurity.headerCSP, ViewSecurity.metaCSP + "; frame-ancestors 'none'")
    }

    func testLoadingPageCarriesRestrictiveCSPMeta() {
        let csp = DashboardReadiness.loadingCSP
        XCTAssertTrue(csp.contains("default-src 'none'"))
        XCTAssertTrue(csp.contains("style-src 'unsafe-inline'"))
        XCTAssertFalse(csp.contains("script-src"), "no script: default-src 'none' blocks it")
        XCTAssertFalse(csp.contains("http"))
        XCTAssertFalse(csp.contains("*"))
        for terminal in [false, true] {
            let html = DashboardReadiness.loadingHTML(terminal: terminal)
            let meta = "<meta http-equiv=\"Content-Security-Policy\" content=\"\(csp)\">"
            XCTAssertTrue(html.contains(meta), "terminal=\(terminal)")
            XCTAssertFalse(html.contains("<script"), "terminal=\(terminal)")
        }
    }

    func testHandlerSendsSecurityHeadersOnSuccessAnd404() {
        let restore = installFixture(view: "probe")
        defer { restore() }
        let handler = ViewSchemeHandler()
        let web = WKWebView(frame: .zero)
        for url in [ViewScheme.url("probe"), ViewScheme.url("probe", "missing.js")] {
            let task = FakeSchemeTask(url: url)
            handler.webView(web, start: task)
            let headers = task.httpResponse?.allHeaderFields as? [String: String] ?? [:]
            XCTAssertEqual(headers["Content-Security-Policy"], ViewSecurity.headerCSP, "\(url)")
            XCTAssertEqual(headers["X-Content-Type-Options"], "nosniff", "\(url)")
            XCTAssertEqual(headers["Referrer-Policy"], "no-referrer", "\(url)")
        }
    }

    func testModuleRunsAndSameOriginFetchWorksUnderCSP() async throws {
        let restore = installFixture(view: "probe")
        defer { restore() }
        let bridge = RPCBridge()
        let web = WKWebView(
            frame: NSRect(x: 0, y: 0, width: 400, height: 300),
            configuration: bridge.configuration(for: "probe"))
        let exp = expectation(description: "load")
        let delegate = LoadDelegate(exp)
        web.navigationDelegate = delegate
        web.load(URLRequest(url: ViewScheme.url("probe")))
        await fulfillment(of: [exp], timeout: 15)
        withExtendedLifetime(delegate) {}

        let ran = await waitForTrue(web, "window.__moduleRan")
        XCTAssertTrue(ran, "the module must run under the CSP")
        let fetched = await waitForTrue(web, "window.__fetchOk")
        XCTAssertTrue(fetched, "a same-origin fetch must work under connect-src 'self'")
        let evalBlocked = await waitForTrue(web, "window.__evalBlocked")
        XCTAssertTrue(evalBlocked, "the CSP must block eval (no unsafe-eval)")
    }
}
