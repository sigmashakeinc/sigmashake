import AppKit
import Foundation
import WebKit
import XCTest

@testable import SigmaShakeDesktop

@MainActor
final class ViewSchemeModuleTests: SSDTestCase {

    private final class LoadDelegate: NSObject, WKNavigationDelegate {
        let loaded: XCTestExpectation
        init(_ loaded: XCTestExpectation) { self.loaded = loaded }
        func webView(_ webView: WKWebView, didFinish navigation: WKNavigation!) {
            loaded.fulfill()
        }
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
        return await evalString(web, "String((\(expr)) === true)") == "true"
    }

    private func waitForNonEmpty(_ web: WKWebView, _ js: String, timeout: TimeInterval = 15) async -> String? {
        let deadline = Date().addingTimeInterval(timeout)
        while Date() < deadline {
            if let v = await evalString(web, js), !v.isEmpty { return v }
            try? await Task.sleep(nanoseconds: 50_000_000)
        }
        return await evalString(web, js)
    }

    private func newWebView(_ config: WKWebViewConfiguration) -> WKWebView {
        WKWebView(frame: NSRect(x: 0, y: 0, width: 400, height: 300), configuration: config)
    }

    @discardableResult
    private func installModuleFixture(view: String) -> () -> Void {
        let root = sandbox.path("scheme-fixture")
        let dir = "\(root)/views/\(view)"
        try? FileManager.default.createDirectory(atPath: dir, withIntermediateDirectories: true)
        let html = """
            <!doctype html><html lang="en"><head><meta charset="utf-8">
            <link rel="stylesheet" href="index.css"></head>
            <body data-step="install">
              <button class="card" data-choice="start">x</button>
              <script type="module" src="index.js"></script>
            </body></html>
            """
        let js = """
            window.__moduleRan = true;
            var card = document.querySelector('[data-choice]');
            if (card) { card.addEventListener('click', function () { window.__cardClicked = true; }); }
            """
        try? html.write(toFile: "\(dir)/index.html", atomically: true, encoding: .utf8)
        try? js.write(toFile: "\(dir)/index.js", atomically: true, encoding: .utf8)
        try? "body{background:#000}".write(toFile: "\(dir)/index.css", atomically: true, encoding: .utf8)

        let saved = ProcessInfo.processInfo.environment["SSD_RESOURCES"]
        setenv("SSD_RESOURCES", root, 1)
        return { if let saved { setenv("SSD_RESOURCES", saved, 1) } else { unsetenv("SSD_RESOURCES") } }
    }

    func testModuleRunsOverAppSchemeButNotOverFileURL() async throws {
        let restore = installModuleFixture(view: "probe")
        defer { restore() }
        let bridge = RPCBridge()

        let schemeWeb = newWebView(bridge.configuration(for: "probe"))
        let exp1 = expectation(description: "scheme-load")
        let d1 = LoadDelegate(exp1)
        schemeWeb.navigationDelegate = d1
        schemeWeb.load(URLRequest(url: ViewScheme.url("probe")))
        await fulfillment(of: [exp1], timeout: 15)
        withExtendedLifetime(d1) {}
        let ranOverScheme = await waitForTrue(schemeWeb, "window.__moduleRan")
        XCTAssertTrue(ranOverScheme, "ES module must execute when the view is served over \(ViewScheme.scheme)://")

        let dir = try XCTUnwrap(Resources.viewDir("probe"), "fixture viewDir should resolve via SSD_RESOURCES")
        let fileWeb = newWebView(bridge.configuration(for: "probe-file"))
        let exp2 = expectation(description: "file-load")
        let d2 = LoadDelegate(exp2)
        fileWeb.navigationDelegate = d2
        fileWeb.loadFileURL(dir.appendingPathComponent("index.html"), allowingReadAccessTo: dir)
        await fulfillment(of: [exp2], timeout: 15)
        withExtendedLifetime(d2) {}
        try? await Task.sleep(nanoseconds: 1_500_000_000)
        let ranOverFile = await evalString(fileWeb, "String(window.__moduleRan === true)") == "true"
        XCTAssertFalse(
            ranOverFile,
            "ES module must NOT execute over file:// — that is the 0.1.105 dead-button bug this fix avoids"
        )
    }

    func testSchemeHandlerServesJavaScriptMime() async throws {
        let restore = installModuleFixture(view: "probe")
        defer { restore() }
        let bridge = RPCBridge()

        let web = newWebView(bridge.configuration(for: "probe"))
        let exp = expectation(description: "load")
        let d = LoadDelegate(exp)
        web.navigationDelegate = d
        web.load(URLRequest(url: ViewScheme.url("probe")))
        await fulfillment(of: [exp], timeout: 15)
        withExtendedLifetime(d) {}

        _ = await evalString(
            web,
            """
            fetch('index.js').then(function (r) { window.__jsMime = r.headers.get('content-type') || 'none'; });
            """)
        let mime = await waitForNonEmpty(web, "window.__jsMime || ''")
        XCTAssertTrue(
            (mime ?? "").contains("javascript"),
            "index.js must be served with a JavaScript MIME so type=module loads; got \(mime ?? "nil")"
        )
    }

    func testShowWizardLoadsOverAppSchemeAndRunsModule() async throws {
        let restore = installModuleFixture(view: "wizard")
        defer { restore() }
        let bridge = RPCBridge()
        AppContext.shared.webBridge = bridge
        defer { AppContext.shared.webBridge = nil }

        let wm = WindowManager()
        wm.showWizard()

        let web = try XCTUnwrap(wm.wizardWebView, "showWizard must create a wizard webview")
        let ran = await waitForTrue(web, "window.__moduleRan")
        XCTAssertTrue(ran, "wizard module must execute — WindowManager must load over the app scheme, not file://")
        XCTAssertEqual(web.url?.scheme, ViewScheme.scheme, "wizard must load over \(ViewScheme.scheme)://, not file://")
    }

    func testShowSetupLoadsOverAppScheme() async throws {
        let restore = installModuleFixture(view: "setup")
        defer { restore() }
        let bridge = RPCBridge()
        AppContext.shared.webBridge = bridge
        defer { AppContext.shared.webBridge = nil }

        let wm = WindowManager()
        wm.showSetup()

        let web = try XCTUnwrap(wm.setupWebView, "showSetup must create a setup webview")
        let ran = await waitForTrue(web, "window.__moduleRan")
        XCTAssertTrue(ran, "setup module must execute — WindowManager must load over the app scheme, not file://")
        XCTAssertEqual(web.url?.scheme, ViewScheme.scheme, "setup must load over \(ViewScheme.scheme)://, not file://")
    }

    func testChoiceButtonClickHandlerFiresOverAppScheme() async throws {
        let restore = installModuleFixture(view: "probe")
        defer { restore() }
        let bridge = RPCBridge()

        let web = newWebView(bridge.configuration(for: "probe"))
        let exp = expectation(description: "load")
        let d = LoadDelegate(exp)
        web.navigationDelegate = d
        web.load(URLRequest(url: ViewScheme.url("probe")))
        await fulfillment(of: [exp], timeout: 15)
        withExtendedLifetime(d) {}

        let ranBeforeClick = await waitForTrue(web, "window.__moduleRan")
        XCTAssertTrue(ranBeforeClick, "module must run before clicking")
        _ = await evalString(web, "document.querySelector('[data-choice]').click();")
        let clicked = await waitForTrue(web, "window.__cardClicked")
        XCTAssertTrue(clicked, "clicking a choice button must run its bound handler (the App-Review 2.1(a) symptom)")
    }
}
