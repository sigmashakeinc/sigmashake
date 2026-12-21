import AppKit
import WebKit
import XCTest

@testable import SigmaShakeDesktop

@MainActor
final class WebDialogUIDelegateCoverageTests: SSDTestCase {
    func testDefaultPresenterClosuresAreInstalled() {
        XCTAssertNotNil(WebDialogUIDelegate.presentAlert)
        XCTAssertNotNil(WebDialogUIDelegate.presentOpenPanel)
    }

    func testMakeAlertHasMessageAndSingleOKButton() {
        let alert = WebDialogUIDelegate.makeAlert(message: "heads up")
        XCTAssertEqual(alert.messageText, "heads up")
        XCTAssertEqual(alert.alertStyle, .informational)
        XCTAssertEqual(alert.buttons.count, 1)
        XCTAssertEqual(alert.buttons.first?.title, "OK")
    }

    func testMakeConfirmHasOKAndCancel() {
        let alert = WebDialogUIDelegate.makeConfirm(message: "sure?")
        XCTAssertEqual(alert.messageText, "sure?")
        XCTAssertEqual(alert.buttons.map(\.title), ["OK", "Cancel"])
    }

    func testMakePromptSeedsFieldAndButtons() {
        let (alert, field) = WebDialogUIDelegate.makePrompt(prompt: "name?", defaultText: "seed")
        XCTAssertEqual(alert.messageText, "name?")
        XCTAssertEqual(alert.buttons.map(\.title), ["OK", "Cancel"])
        XCTAssertEqual(field.stringValue, "seed", "the field is seeded with defaultText")
        XCTAssertTrue(alert.accessoryView === field, "the field is the alert's accessory view")
    }

    func testMakePromptNilDefaultTextSeedsEmpty() {
        let (_, field) = WebDialogUIDelegate.makePrompt(prompt: "p", defaultText: nil)
        XCTAssertEqual(field.stringValue, "", "nil defaultText → empty field")
    }

    func testConfirmResultOKIsTrueElseFalse() {
        XCTAssertTrue(WebDialogUIDelegate.confirmResult(.alertFirstButtonReturn))
        XCTAssertFalse(WebDialogUIDelegate.confirmResult(.alertSecondButtonReturn))
    }

    func testPromptResultOKReturnsFieldElseNil() {
        XCTAssertEqual(
            WebDialogUIDelegate.promptResult(.alertFirstButtonReturn, fieldValue: "typed"), "typed")
        XCTAssertNil(WebDialogUIDelegate.promptResult(.alertSecondButtonReturn, fieldValue: "typed"))
    }

    func testOpenPanelResultOKReturnsURLsElseNil() {
        let urls = [URL(fileURLWithPath: "/tmp/x")]
        XCTAssertEqual(WebDialogUIDelegate.openPanelResult(.OK, urls: urls), urls)
        XCTAssertNil(WebDialogUIDelegate.openPanelResult(.cancel, urls: urls))
        XCTAssertNil(
            WebDialogUIDelegate.openPanelResult(.cancel, urls: []),
            "an empty selection on Cancel is still nil (not [])")
    }

    func testExternalOpenTargetNilURLIsNil() {
        XCTAssertNil(WebDialogUIDelegate.externalOpenTarget(for: nil))
    }

    func testExternalOpenTargetAllowedHostReturnsURL() {
        let url = URL(string: "https://github.com/sigmashakeinc/sigmashake")!
        XCTAssertEqual(
            WebDialogUIDelegate.externalOpenTarget(for: url), url,
            "a first-party https host is handed to the browser")
    }

    func testExternalOpenTargetAllAllowedHostsReturnURL() {
        for host in ["github.com"] {
            let url = URL(string: "https://\(host)/x")!
            XCTAssertEqual(
                WebDialogUIDelegate.externalOpenTarget(for: url), url,
                "\(host) must be allowed to open externally")
        }
    }

    func testExternalOpenTargetRetiredDocsHostIsNil() {
        XCTAssertNil(WebDialogUIDelegate.externalOpenTarget(for: URL(string: "https://docs.sigmashake.com/start")!))
    }

    func testExternalOpenTargetSupportHostIsNil() {
        XCTAssertNil(WebDialogUIDelegate.externalOpenTarget(for: URL(string: "https://support.sigmashake.com/x")!))
    }

    func testExternalOpenTargetOffAllowlistHostIsNil() {
        XCTAssertNil(
            WebDialogUIDelegate.externalOpenTarget(for: URL(string: "https://evil.example.com")!),
            "an off-allowlist host is silently dropped")
    }

    func testExternalOpenTargetRetiredBillingAndAccountHostsAreDropped() {
        for mas in [false, true] {
            if mas { setenv("MAS_BUILD", "1", 1) } else { unsetenv("MAS_BUILD") }
            for retired in [
                "https://billing.sigmashake.com/start-checkout", "https://accounts.sigmashake.com/upgrade",
            ] {
                XCTAssertNil(
                    WebDialogUIDelegate.externalOpenTarget(for: URL(string: retired)!),
                    "SigmaShake is free: \(retired) opens nothing (mas=\(mas))")
            }
        }
        unsetenv("MAS_BUILD")
    }

    func testExternalOpenTargetGithubOverHTTPIsNil() {
        XCTAssertNil(
            WebDialogUIDelegate.externalOpenTarget(for: URL(string: "http://github.com/sigmashakeinc/sigmashake")!))
    }

    func testExternalOpenTargetGithubLookalikeHostIsNil() {
        for host in ["github.com.evil.example", "evilgithub.com", "sigmashake.com"] {
            XCTAssertNil(
                WebDialogUIDelegate.externalOpenTarget(for: URL(string: "https://\(host)/x")!), host)
        }
    }

    func testDroppedExternalOpenMessageNamesHostNotPathOrQuery() {
        let msg = WebDialogUIDelegate.droppedExternalOpenMessage(
            for: URL(string: "https://evil.example.com/path?token=secret")!)
        XCTAssertTrue(msg.contains("host=evil.example.com"))
        XCTAssertTrue(msg.contains("scheme=https"))
        XCTAssertFalse(msg.contains("secret"))
        XCTAssertFalse(msg.contains("path"))
    }

    func testExternalOpenTargetNonHTTPSIsNil() {
        XCTAssertNil(
            WebDialogUIDelegate.externalOpenTarget(for: URL(string: "http://github.com")!),
            "a non-https scheme (even on an allowed host) is dropped")
    }

    func testPresentAlertSeamIsReplaceableAndDeliversResponse() {
        var captured: NSApplication.ModalResponse?
        WebDialogUIDelegate.presentAlert = { _, _, done in done(.alertFirstButtonReturn) }
        WebDialogUIDelegate.presentAlert(WebDialogUIDelegate.makeConfirm(message: "x"), nil) {
            captured = $0
        }
        XCTAssertEqual(captured, .alertFirstButtonReturn)
        XCTAssertEqual(
            WebDialogUIDelegate.confirmResult(captured!), true,
            "the delivered response maps to confirm==true")
    }

    func testPresentOpenPanelSeamIsReplaceableAndDeliversResponse() {
        var captured: NSApplication.ModalResponse?
        WebDialogUIDelegate.presentOpenPanel = { _, _, done in done(.cancel) }
        WebDialogUIDelegate.presentOpenPanel(NSOpenPanel(), nil) { captured = $0 }
        XCTAssertEqual(captured, .cancel)
        XCTAssertNil(
            WebDialogUIDelegate.openPanelResult(captured!, urls: [URL(fileURLWithPath: "/tmp/a")]),
            "the delivered Cancel maps to a nil file selection")
    }

    override func tearDown() {
        WebDialogUIDelegate.presentAlert = { alert, window, done in
            if let window {
                alert.beginSheetModal(for: window) { done($0) }
            } else {
                done(alert.runModal())
            }
        }
        WebDialogUIDelegate.presentOpenPanel = { panel, window, done in
            if let window {
                panel.beginSheetModal(for: window, completionHandler: done)
            } else {
                done(panel.runModal())
            }
        }
        super.tearDown()
    }
}
