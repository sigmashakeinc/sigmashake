import AppKit
import WebKit
import XCTest

@testable import SigmaShakeDesktop

@MainActor
final class WebDownloadDelegateCoverageTests: SSDTestCase {

    func testActionPolicyTrueIsDownload() {
        XCTAssertEqual(
            WebDownloadDelegate.actionPolicy(shouldPerformDownload: true), .download,
            "a download-bound action must route to .download (2.4.5(i) save-panel hand-off)")
    }

    func testActionPolicyFalseIsAllow() {
        XCTAssertEqual(
            WebDownloadDelegate.actionPolicy(shouldPerformDownload: false), .allow,
            "a non-download action falls through to the allowlist (default .allow)")
    }

    func testResponsePolicyRenderableInlineIsAllow() {
        XCTAssertEqual(
            WebDownloadDelegate.responsePolicy(canShowMIMEType: true), .allow,
            "a renderable-inline MIME type loads normally")
    }

    func testResponsePolicyNonRenderableIsDownload() {
        XCTAssertEqual(
            WebDownloadDelegate.responsePolicy(canShowMIMEType: false), .download,
            "Content-Disposition: attachment (un-renderable) flips to .download")
    }

    func testNavigationDecisionNilURLAllowsWithoutSideEffect() {
        var opened: [String] = []
        let policy = WebDownloadDelegate.navigationDecision(
            url: nil, isMainFrame: true, openExternal: { opened.append($0) })
        XCTAssertEqual(policy, .allow, "a url-less action is left to WebKit's default .allow")
        XCTAssertTrue(opened.isEmpty, "no external open on the url-less branch")
    }

    func testNavigationDecisionSubFrameAllowsWithoutSideEffect() {
        var opened: [String] = []
        let policy = WebDownloadDelegate.navigationDecision(
            url: URL(string: "https://evil.example.com/x")!,
            isMainFrame: false,
            openExternal: { opened.append($0) })
        XCTAssertEqual(policy, .allow, "a sub-frame navigation is never cancelled")
        XCTAssertTrue(opened.isEmpty, "no external open on the sub-frame branch")
    }

    func testNavigationDecisionInFrameLoopbackAllows() {
        var opened: [String] = []
        let policy = WebDownloadDelegate.navigationDecision(
            url: URL(string: "http://127.0.0.1:5599/plugins")!,
            isMainFrame: true,
            openExternal: { opened.append($0) })
        XCTAssertEqual(policy, .allow, "the loopback dashboard is allowed in-frame")
        XCTAssertTrue(opened.isEmpty, "an allowed in-frame nav is not handed to the browser")
    }

    func testNavigationDecisionAboutBlankMainFrameAllowsWithoutSideEffect() {
        var opened: [String] = []
        let policy = WebDownloadDelegate.navigationDecision(
            url: URL(string: "about:blank")!,
            isMainFrame: true,
            openExternal: { opened.append($0) })
        XCTAssertEqual(policy, .allow, "the loading page (loadHTMLString, baseURL nil) loads in-frame")
        XCTAssertTrue(opened.isEmpty, "about:blank is never handed to NSWorkspace")
    }

    func testNavigationDecisionOffAllowlistMainFrameCancelsAndOpensExternally() {
        var opened: [String] = []
        let policy = WebDownloadDelegate.navigationDecision(
            url: URL(string: "https://phish.example.com/login")!,
            isMainFrame: true,
            openExternal: { opened.append($0) })
        XCTAssertEqual(
            policy, .cancel,
            "an off-allowlist main-frame nav must be cancelled in-frame")
        XCTAssertEqual(
            opened, ["https://phish.example.com/login"],
            "the cancelled URL is handed to the default browser exactly once")
    }

    func testMakeSavePanelSeedsNameAndConfig() throws {
        let dir = FileManager.default.temporaryDirectory
            .appendingPathComponent("ssd-savepanel-\(UUID().uuidString)", isDirectory: true)
        try FileManager.default.createDirectory(at: dir, withIntermediateDirectories: true)
        addTeardownBlock { try? FileManager.default.removeItem(at: dir) }
        let panel = WebDownloadDelegate.makeSavePanel(
            suggestedFilename: "ssg-config-bundle.json", directory: dir)
        XCTAssertEqual(
            panel.nameFieldStringValue, "ssg-config-bundle.json",
            "the panel seeds the suggested filename (the web layer's a.download value)")
        XCTAssertTrue(panel.canCreateDirectories)
        XCTAssertEqual(panel.message, "Choose where to save ssg-config-bundle.json")
        XCTAssertEqual(
            panel.directoryURL?.resolvingSymlinksInPath().standardizedFileURL,
            dir.resolvingSymlinksInPath().standardizedFileURL,
            "the injected directory is the landing dir")
    }

    func testDestinationOKReturnsPanelURL() {
        let chosen = URL(fileURLWithPath: "/tmp/export.json")
        XCTAssertEqual(
            WebDownloadDelegate.destination(for: .OK, panelURL: chosen), chosen,
            ".OK yields the user-chosen URL (sandbox now grants it)")
    }

    func testDestinationCancelReturnsNil() {
        let chosen = URL(fileURLWithPath: "/tmp/export.json")
        XCTAssertNil(
            WebDownloadDelegate.destination(for: .cancel, panelURL: chosen),
            "Cancel yields nil, which cancels the download")
    }

    func testDestinationOKWithNilPanelURLReturnsNil() {
        XCTAssertNil(
            WebDownloadDelegate.destination(for: .OK, panelURL: nil),
            "a nil panel.url (nothing typed) cancels even on .OK")
    }

    func testSelectedURLsOKReturnsURLs() {
        let urls = [URL(fileURLWithPath: "/tmp/a"), URL(fileURLWithPath: "/tmp/b")]
        XCTAssertEqual(WebDownloadDelegate.selectedURLs(for: .OK, urls: urls), urls)
    }

    func testSelectedURLsCancelReturnsNil() {
        XCTAssertNil(
            WebDownloadDelegate.selectedURLs(for: .cancel, urls: [URL(fileURLWithPath: "/tmp/a")]))
    }

    func testDelegateStillConformsToBothDelegates() {
        let delegate = WebDownloadDelegate()
        XCTAssertTrue(delegate.conforms(to: WKNavigationDelegate.self))
        XCTAssertTrue(delegate.conforms(to: WKDownloadDelegate.self))
    }
}
