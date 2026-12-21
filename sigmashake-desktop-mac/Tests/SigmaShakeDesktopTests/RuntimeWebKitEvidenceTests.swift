import AppKit
import WebKit
import XCTest

@testable import SigmaShakeDesktop

@MainActor
final class RuntimeWebKitEvidenceTests: SSDTestCase {
    private var uiDelegate: WebDialogUIDelegate!
    private var downloadDelegate: SigmaShakeDesktop.WebDownloadDelegate!
    private var web: WKWebView!

    override func setUpWithError() throws {
        try super.setUpWithError()
        uiDelegate = WebDialogUIDelegate()
        downloadDelegate = SigmaShakeDesktop.WebDownloadDelegate()
    }

    override func tearDown() {
        WebDialogUIDelegate.presentAlert = { alert, window, done in
            if let window { alert.beginSheetModal(for: window) { done($0) } } else { done(alert.runModal()) }
        }
        SigmaShakeDesktop.WebDownloadDelegate.presentSavePanel = nil
        AppContext.openURL = { NSWorkspace.shared.open($0) }
        web = nil
        super.tearDown()
    }

    private func makeWebView(html: String, base: String = "http://127.0.0.1/") async throws {
        let config = WKWebViewConfiguration()
        let view = WKWebView(frame: NSRect(x: 0, y: 0, width: 400, height: 300), configuration: config)
        view.uiDelegate = uiDelegate
        view.navigationDelegate = downloadDelegate
        web = view
        let loaded = expectation(description: "load")
        let probe = LoadProbe(loaded)
        let previous = view.navigationDelegate
        view.navigationDelegate = probe
        view.loadHTMLString(html, baseURL: URL(string: base))
        await fulfillment(of: [loaded], timeout: 15)
        view.navigationDelegate = previous
        withExtendedLifetime(probe) {}
    }

    private func js(_ source: String) async throws -> Any? {
        try await web.callAsyncJavaScript(source, arguments: [:], in: nil, contentWorld: .page)
    }

    private func record(_ feature: String, _ evidence: String) {
        guard (testRun?.failureCount ?? 0) == 0 else { return }
        guard let dir = ProcessInfo.processInfo.environment["SSD_RUNTIME_EVIDENCE_DIR"], !dir.isEmpty else { return }
        try? FileManager.default.createDirectory(atPath: dir, withIntermediateDirectories: true)
        let body: [String: Any] = [
            "featureId": feature,
            "os": "darwin",
            "level": "in-process-webkit",
            "status": "pass",
            "evidence": evidence,
            "checkedAt": Int(Date().timeIntervalSince1970 * 1000),
        ]
        if let data = try? JSONSerialization.data(withJSONObject: body, options: [.sortedKeys, .prettyPrinted]) {
            try? data.write(to: URL(fileURLWithPath: dir).appendingPathComponent("\(feature).json"))
        }
    }

    private final class LoadProbe: NSObject, WKNavigationDelegate {
        let done: XCTestExpectation
        init(_ done: XCTestExpectation) { self.done = done }
        func webView(_ webView: WKWebView, didFinish navigation: WKNavigation!) { done.fulfill() }
        func webView(_ webView: WKWebView, didFail navigation: WKNavigation!, withError error: Error) { done.fulfill() }
    }

    func testConfirmAlertPromptReturnToJavaScript() async throws {
        try await makeWebView(html: "<html><body>x</body></html>")
        var seen: [String] = []
        var answers: [NSApplication.ModalResponse] = [.alertFirstButtonReturn, .alertSecondButtonReturn]
        WebDialogUIDelegate.presentAlert = { alert, _, done in
            seen.append("\(alert.messageText)|\(alert.buttons.map(\.title).joined(separator: ","))")
            done(answers.isEmpty ? .alertFirstButtonReturn : answers.removeFirst())
        }
        let ok = try await js("return confirm('Remove guardrail?')") as? Bool
        let cancel = try await js("return confirm('Remove guardrail?')") as? Bool
        XCTAssertEqual(ok, true, "OK returns true to the page")
        XCTAssertEqual(cancel, false, "Cancel returns false to the page")
        _ = try await js("alert('Saved'); return 1")
        XCTAssertEqual(
            seen, ["Remove guardrail?|OK,Cancel", "Remove guardrail?|OK,Cancel", "Saved|OK"],
            "WebKit called the production delegate for confirm, confirm and alert")
        record(
            "in-webview-js-dialogs",
            "Real WKWebView + production WebDialogUIDelegate (in-process, panel seam answers): window.confirm returned true on OK and false on Cancel to the page, and window.alert was presented with one OK button. Native panel was NOT drawn on screen.")
    }

    func testWindowOpenRoutesFirstPartyUrlToBrowserAndDropsOthers() async throws {
        try await makeWebView(html: "<html><body>x</body></html>")
        var opened: [String] = []
        AppContext.openURL = { opened.append($0.absoluteString) }
        _ = try await js("window.open('https://github.com/sigmashakeinc/sigmashake', '_blank'); return 1")
        _ = try await js("window.open('https://evil.example/phish', '_blank'); return 1")
        _ = try await js("window.open('javascript:alert(1)', '_blank'); return 1")
        try await Task.sleep(nanoseconds: 500_000_000)
        XCTAssertEqual(opened, ["https://github.com/sigmashakeinc/sigmashake"], "only the first-party https URL reaches the browser seam")
        record(
            "external-link-new-window-open",
            "Real WKWebView + production WebDialogUIDelegate (in-process): window.open('https://github.com/sigmashakeinc/sigmashake') reached the default-browser hand-off seam; an off-allowlist https URL and a javascript: URL were dropped. The default browser was NOT opened (seam).")
    }

    func testFileInputClickPresentsOpenPanelAndFeedsChosen() async throws {
        try await makeWebView(html: "<html><body><input type=file id=f></body></html>")
        var panelOpened = false
        WebDialogUIDelegate.presentOpenPanel = { panel, _, done in
            panelOpened = true
            done(.cancel)
        }
        defer {
            WebDialogUIDelegate.presentOpenPanel = { panel, window, done in
                if let window { panel.beginSheetModal(for: window, completionHandler: done) } else { done(panel.runModal()) }
            }
        }
        _ = try await js("document.getElementById('f').click(); return 1")
        try await Task.sleep(nanoseconds: 800_000_000)
        XCTAssertTrue(panelOpened, "a click on <input type=file> reaches the production open-panel path")
        record(
            "in-webview-file-input-open",
            "Real WKWebView + production WebDialogUIDelegate (in-process): a click on <input type=file> made WebKit call runOpenPanelWith and the delegate presented its NSOpenPanel through the panel seam (answered Cancel). The native open panel was NOT drawn on screen and no file was chosen.")
    }

    func testBlobAnchorDownloadPresentsSavePanelWithSuggestedName() async throws {
        try await makeWebView(html: "<html><body>x</body></html>")
        var suggested: String?
        SigmaShakeDesktop.WebDownloadDelegate.presentSavePanel = { panel, done in
            suggested = panel.nameFieldStringValue
            done(.cancel)
        }
        _ = try await js(
            """
            const a = document.createElement('a');
            a.href = URL.createObjectURL(new Blob(['{"k":1}'], {type: 'application/json'}));
            a.download = 'ssg-config-bundle.json';
            document.body.appendChild(a);
            a.click();
            return 1
            """)
        try await Task.sleep(nanoseconds: 1_500_000_000)
        XCTAssertEqual(suggested, "ssg-config-bundle.json", "the save panel is seeded with the a.download name")
        record(
            "in-webview-file-save-download",
            "Real WKWebView + production SigmaShakeDesktop.WebDownloadDelegate (in-process): a blob <a download> click became a WKDownload and the delegate presented an NSSavePanel seeded with 'ssg-config-bundle.json' through the panel seam (answered Cancel). The native save panel was NOT drawn on screen and NO file landed at a chosen path.")
    }

    func testRealWizardViewRunsModuleScriptAndHandlesClick() async throws {
        let views = Resources.viewsRoot().appendingPathComponent("wizard/index.html").path
        try XCTSkipUnless(FileManager.default.fileExists(atPath: views), "run scripts/bundle-views.ts first")
        let bridge = RPCBridge()
        let view = WKWebView(frame: NSRect(x: 0, y: 0, width: 1040, height: 788), configuration: bridge.configuration(for: "wizard"))
        web = view
        bridge.attach(view: "wizard", webView: view)
        let loaded = expectation(description: "wizard-load")
        let probe = LoadProbe(loaded)
        view.navigationDelegate = probe
        view.load(URLRequest(url: ViewScheme.url("wizard")))
        await fulfillment(of: [loaded], timeout: 15)
        withExtendedLifetime(probe) {}
        let before = try await js("return document.body.dataset.step") as? String
        var after: String? = before
        for _ in 0..<100 {
            _ = try await js("document.getElementById('btn-customize')?.click(); return 1")
            try await Task.sleep(nanoseconds: 100_000_000)
            after = try await js("return document.body.dataset.step") as? String
            if after != before { break }
        }
        XCTAssertEqual(before, "install", "the first-run screen is Get started")
        XCTAssertEqual(after, "agents", "the module script ran: the Customize click opened the first per-step screen")
        record(
            "setup-wizard-webview-interactive",
            "Real WKWebView + real RPCBridge config + the real bundled wizard view over ssgview:// (in-process): the module script executed (a click on the Customize link moved body[data-step] from '\(before ?? "?")' to '\(after ?? "?")'). The wizard window was NOT shown on screen.")
    }
}
