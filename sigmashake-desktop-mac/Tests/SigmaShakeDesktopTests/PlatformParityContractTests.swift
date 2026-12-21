import Foundation
import WebKit
import XCTest

@testable import SigmaShakeDesktop

@MainActor
final class PlatformParityContractTests: XCTestCase {

    private func sourcesDir() -> URL {
        URL(fileURLWithPath: #filePath)
            .deletingLastPathComponent()
            .deletingLastPathComponent()
            .deletingLastPathComponent()
            .appendingPathComponent("Sources/SigmaShakeDesktop", isDirectory: true)
    }

    private func readSource(_ file: String) throws -> String {
        let url = sourcesDir().appendingPathComponent(file)
        let exists = FileManager.default.fileExists(atPath: url.path)
        XCTAssertTrue(exists, "expected source file at \(url.path) — package layout changed?")
        return try String(contentsOf: url, encoding: .utf8)
    }

    func testDelegateSourceCarriesRequiredSelectorSignatures() throws {
        let src = try readSource("WebDialogUIDelegate.swift")

        XCTAssertTrue(
            src.contains("final class WebDialogUIDelegate"),
            "the WKUIDelegate class must be named exactly WebDialogUIDelegate"
        )
        XCTAssertTrue(src.contains("WKUIDelegate"), "must conform to WKUIDelegate")

        XCTAssertTrue(
            src.contains("runJavaScriptAlertPanelWithMessage"),
            "alert selector substring missing (in-webview-js-dialogs)"
        )
        XCTAssertTrue(
            src.contains("runJavaScriptConfirmPanelWithMessage"),
            "confirm selector substring missing — the KEY needle for in-webview-js-dialogs"
        )
        XCTAssertTrue(
            src.contains("runJavaScriptTextInputPanelWithPrompt"),
            "prompt selector substring missing (in-webview-js-dialogs)"
        )

        XCTAssertTrue(
            src.contains("runOpenPanelWith"),
            "open-panel selector substring missing (in-webview-file-input-open)"
        )

        XCTAssertTrue(
            src.contains("createWebViewWith"),
            "create-webview selector substring missing (external-link-new-window-open)"
        )
    }

    func testWebViewControllerWiresAndRetainsTheDelegate() throws {
        let src = try readSource("WebViewController.swift")
        XCTAssertTrue(
            src.contains(".uiDelegate ="),
            "WebViewController must assign webView.uiDelegate to surface dialogs"
        )
        XCTAssertTrue(
            src.contains("WebDialogUIDelegate()"),
            "WebViewController must hold a stored WebDialogUIDelegate (uiDelegate is weak)"
        )
    }

    func testDelegateIsAWKUIDelegate() {
        let delegate = WebDialogUIDelegate()
        XCTAssertNotNil(delegate)
        XCTAssertTrue(delegate.conforms(to: WKUIDelegate.self), "WebDialogUIDelegate must conform to WKUIDelegate")
    }
}
