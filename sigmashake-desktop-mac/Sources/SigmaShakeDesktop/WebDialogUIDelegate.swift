import AppKit
import WebKit

@MainActor
final class WebDialogUIDelegate: NSObject, WKUIDelegate {

    @MainActor static var presentAlert:
        (_ alert: NSAlert, _ window: NSWindow?, _ done: @escaping (NSApplication.ModalResponse) -> Void)
            -> Void = { alert, window, done in
                if let window {
                    alert.beginSheetModal(for: window) { done($0) }
                } else {
                    done(alert.runModal())
                }
            }

    @MainActor static var presentOpenPanel:
        (_ panel: NSOpenPanel, _ window: NSWindow?, _ done: @escaping (NSApplication.ModalResponse) -> Void)
            -> Void = { panel, window, done in
                if let window {
                    panel.beginSheetModal(for: window, completionHandler: done)
                } else {
                    done(panel.runModal())
                }
            }

    static func makeAlert(message: String) -> NSAlert {
        let alert = NSAlert()
        alert.alertStyle = .informational
        alert.messageText = message
        alert.addButton(withTitle: "OK")
        return alert
    }

    static func makeConfirm(message: String) -> NSAlert {
        let alert = NSAlert()
        alert.alertStyle = .informational
        alert.messageText = message
        alert.addButton(withTitle: "OK")
        alert.addButton(withTitle: "Cancel")
        return alert
    }

    static func makePrompt(prompt: String, defaultText: String?) -> (alert: NSAlert, field: NSTextField) {
        let alert = NSAlert()
        alert.alertStyle = .informational
        alert.messageText = prompt
        alert.addButton(withTitle: "OK")
        alert.addButton(withTitle: "Cancel")

        let field = NSTextField(frame: NSRect(x: 0, y: 0, width: 260, height: 24))
        field.stringValue = defaultText ?? ""
        alert.accessoryView = field
        return (alert, field)
    }

    static func confirmResult(_ response: NSApplication.ModalResponse) -> Bool {
        response == .alertFirstButtonReturn
    }

    static func promptResult(_ response: NSApplication.ModalResponse, fieldValue: String) -> String? {
        response == .alertFirstButtonReturn ? fieldValue : nil
    }

    static func openPanelResult(_ response: NSApplication.ModalResponse, urls: [URL]) -> [URL]? {
        response == .OK ? urls : nil
    }

    static func externalOpenTarget(for url: URL?) -> URL? {
        guard let url, NavigationAllowlist.allowsExternalOpen(url) else { return nil }
        return url
    }

    static func droppedExternalOpenMessage(for url: URL) -> String {
        let scheme = url.scheme?.lowercased() ?? "none"
        let host = url.host?.lowercased() ?? "none"
        return "dropped new-window link: scheme=\(scheme) host=\(host)"
    }

    func webView(
        _ webView: WKWebView,
        runJavaScriptAlertPanelWithMessage message: String,
        initiatedByFrame frame: WKFrameInfo,
        completionHandler: @escaping () -> Void
    ) {
        let alert = WebDialogUIDelegate.makeAlert(message: message)
        WebDialogUIDelegate.presentAlert(alert, webView.window) { _ in completionHandler() }
    }

    func webView(
        _ webView: WKWebView,
        runJavaScriptConfirmPanelWithMessage message: String,
        initiatedByFrame frame: WKFrameInfo,
        completionHandler: @escaping (Bool) -> Void
    ) {
        let alert = WebDialogUIDelegate.makeConfirm(message: message)
        WebDialogUIDelegate.presentAlert(alert, webView.window) { response in
            completionHandler(WebDialogUIDelegate.confirmResult(response))
        }
    }

    func webView(
        _ webView: WKWebView,
        runJavaScriptTextInputPanelWithPrompt prompt: String,
        defaultText: String?,
        initiatedByFrame frame: WKFrameInfo,
        completionHandler: @escaping (String?) -> Void
    ) {
        let (alert, field) = WebDialogUIDelegate.makePrompt(prompt: prompt, defaultText: defaultText)
        alert.window.initialFirstResponder = field

        WebDialogUIDelegate.presentAlert(alert, webView.window) { response in
            completionHandler(WebDialogUIDelegate.promptResult(response, fieldValue: field.stringValue))
        }
    }

    func webView(
        _ webView: WKWebView,
        runOpenPanelWith parameters: WKOpenPanelParameters,
        initiatedByFrame frame: WKFrameInfo,
        completionHandler: @escaping ([URL]?) -> Void
    ) {
        let panel = NSOpenPanel()
        panel.canChooseFiles = true
        panel.canChooseDirectories = false
        panel.allowsMultipleSelection = parameters.allowsMultipleSelection

        WebDialogUIDelegate.presentOpenPanel(panel, webView.window) { response in
            completionHandler(WebDialogUIDelegate.openPanelResult(response, urls: panel.urls))
        }
    }

    func webView(
        _ webView: WKWebView,
        createWebViewWith configuration: WKWebViewConfiguration,
        for navigationAction: WKNavigationAction,
        windowFeatures: WKWindowFeatures
    ) -> WKWebView? {
        let requested = navigationAction.request.url
        if let target = WebDialogUIDelegate.externalOpenTarget(for: requested) {
            AppContext.shared.openExternal(target.absoluteString)
        } else if let requested {
            Log.line(WebDialogUIDelegate.droppedExternalOpenMessage(for: requested))
        }
        return nil
    }
}
