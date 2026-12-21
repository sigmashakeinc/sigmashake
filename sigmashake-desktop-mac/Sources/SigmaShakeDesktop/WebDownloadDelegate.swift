import AppKit
import SsfwContract
import WebKit

@MainActor
final class WebDownloadDelegate: NSObject, WKNavigationDelegate, WKDownloadDelegate {
    static var presentSavePanel:
        ((_ panel: NSSavePanel, _ done: @escaping (NSApplication.ModalResponse) -> Void) -> Void)?

    var reloadURL: (() -> URL?)?

    var livePort: () -> Int = { AppContext.shared.dashboardPort ?? 0 }

    private(set) lazy var recovery = WebContentRecovery(
        reloadURL: { [weak self] in self?.reloadURL?() })

    private(set) var retryAttempt = 0

    var scheduleRetry: (@escaping () -> Void) -> Void = { work in
        DispatchQueue.main.asyncAfter(deadline: .now() + DashboardReadiness.retryDelaySeconds) {
            work()
        }
    }

    private(set) var backgroundRetryScheduled = false

    var scheduleBackgroundRetry: (@escaping () -> Void) -> Void = { work in
        DispatchQueue.main.asyncAfter(deadline: .now() + DashboardReadiness.backgroundRetryDelaySeconds) {
            work()
        }
    }

    enum FailureHandling: Equatable { case notHandled, retried, exhausted }

    @discardableResult
    func handleNavigationFailure(_ webView: WKWebView, error: NSError) -> FailureHandling {
        guard DashboardReadiness.isRetryableLoopbackFailure(error) else {
            return .notHandled
        }

        guard DashboardReadiness.shouldRetry(attempt: retryAttempt), let next = reloadURL?() else {
            ShellErrorPage.show(ssfwPageServeDown, in: webView, livePort: livePort())
            Log.line("dashboard nav failure: retry budget exhausted (\(retryAttempt) attempts)")

            if !backgroundRetryScheduled, reloadURL != nil {
                backgroundRetryScheduled = true
                Log.line(
                    "dashboard nav failure: scheduling slow background retry in \(Int(DashboardReadiness.backgroundRetryDelaySeconds))s"
                )
                scheduleBackgroundRetry { [weak self, weak webView] in
                    Task { @MainActor in
                        guard let self else { return }
                        self.backgroundRetryScheduled = false
                        self.retryAttempt = 0
                        guard let webView, let next = self.reloadURL?() else { return }
                        webView.load(URLRequest(url: next))
                    }
                }
            }
            return .exhausted
        }

        ShellErrorPage.loadHTML(webView, html: DashboardReadiness.loadingHTML(), errorPage: false)
        retryAttempt += 1
        Log.line("dashboard nav failure: scheduling retry \(retryAttempt)/\(DashboardReadiness.maxRetries)")
        scheduleRetry { [weak webView] in
            webView?.load(URLRequest(url: next))
        }
        return .retried
    }

    static func actionPolicy(shouldPerformDownload: Bool) -> WKNavigationActionPolicy {
        shouldPerformDownload ? .download : .allow
    }

    static func responsePolicy(canShowMIMEType: Bool) -> WKNavigationResponsePolicy {
        canShowMIMEType ? .allow : .download
    }

    static func navigationDecision(
        url: URL?,
        isMainFrame: Bool,
        isMAS: Bool = SsgPath.isMAS,
        openExternal: (String) -> Void
    ) -> WKNavigationActionPolicy {
        guard let url, isMainFrame, !NavigationAllowlist.allowsInFrame(url) else {
            return .allow
        }
        if isMAS && !NavigationAllowlist.allowsExternalOpen(url, isMAS: true) {
            return .cancel
        }
        openExternal(url.absoluteString)
        return .cancel
    }

    private static let bidiControlScalars: Set<Unicode.Scalar> = [
        "\u{061C}", "\u{200E}", "\u{200F}",
        "\u{202A}", "\u{202B}", "\u{202C}", "\u{202D}", "\u{202E}",
        "\u{2066}", "\u{2067}", "\u{2068}", "\u{2069}",
    ]

    private static let invisibleScalars: Set<Unicode.Scalar> = Set(
        [UInt32(0x200B), 0x2060, 0xFEFF].compactMap { Unicode.Scalar($0) })

    private static let maxFilenameLength = 200

    private static let maxExtensionLength = 32

    static func capFilename(_ name: String) -> String {
        guard name.count > maxFilenameLength else { return name }
        if let dot = name.lastIndex(of: "."), dot != name.startIndex {
            let ending = name[dot...]
            if ending.count <= maxExtensionLength {
                let stem = String(name[..<dot].prefix(maxFilenameLength - ending.count))
                    .trimmingCharacters(in: .whitespaces)
                return (stem.isEmpty ? "download" : stem) + ending
            }
        }
        return String(name.prefix(maxFilenameLength)).trimmingCharacters(in: .whitespaces)
    }

    static func sanitizedFilename(_ suggested: String) -> String {
        let separators: Set<Character> = ["/", "\\", ":"]
        let lastPart = suggested.split(whereSeparator: { separators.contains($0) }).last.map(String.init) ?? ""
        var scalars = String.UnicodeScalarView()
        for scalar in lastPart.unicodeScalars
        where scalar.properties.generalCategory != .control
            && !bidiControlScalars.contains(scalar)
            && !invisibleScalars.contains(scalar)
        {
            scalars.append(scalar)
        }
        var name = String(scalars).trimmingCharacters(in: .whitespaces)
        while let c = name.first, c == "." || c.isWhitespace { name.removeFirst() }
        name = capFilename(name)
        while let c = name.first, c == "." || c.isWhitespace { name.removeFirst() }
        return name.isEmpty ? "download" : name
    }

    static func makeSavePanel(
        suggestedFilename: String,
        directory: URL? = FileManager.default.urls(for: .downloadsDirectory, in: .userDomainMask).first
    ) -> NSSavePanel {
        let panel = NSSavePanel()
        let name = sanitizedFilename(suggestedFilename)
        panel.nameFieldStringValue = name
        panel.canCreateDirectories = true
        panel.message = "Choose where to save \(name)"
        if let directory {
            panel.directoryURL = directory
        }
        return panel
    }

    static func destination(for modalResponse: NSApplication.ModalResponse, panelURL: URL?) -> URL? {
        modalResponse == .OK ? panelURL : nil
    }

    static func selectedURLs(for modalResponse: NSApplication.ModalResponse, urls: [URL]) -> [URL]? {
        modalResponse == .OK ? urls : nil
    }

    func webView(
        _ webView: WKWebView,
        decidePolicyFor navigationAction: WKNavigationAction,
        preferences: WKWebpagePreferences,
        decisionHandler: @escaping (WKNavigationActionPolicy, WKWebpagePreferences) -> Void
    ) {
        if WebDownloadDelegate.actionPolicy(
            shouldPerformDownload: navigationAction.shouldPerformDownload) == .download
        {
            decisionHandler(.download, preferences)
            return
        }
        if navigationAction.targetFrame?.isMainFrame == true,
            let target = ShellErrorPage.reloadTarget(
                requested: navigationAction.request.url, current: webView.url,
                livePort: AppContext.shared.dashboardPort,
                shellPageShown: ShellErrorPage.isShowing(in: webView))
        {
            decisionHandler(.cancel, preferences)
            webView.load(URLRequest(url: target))
            return
        }
        let policy = WebDownloadDelegate.navigationDecision(
            url: navigationAction.request.url,
            isMainFrame: navigationAction.targetFrame?.isMainFrame == true,
            openExternal: { AppContext.shared.openExternal($0) }
        )
        decisionHandler(policy, preferences)
    }

    func webView(
        _ webView: WKWebView,
        decidePolicyFor navigationResponse: WKNavigationResponse,
        decisionHandler: @escaping (WKNavigationResponsePolicy) -> Void
    ) {
        decisionHandler(
            WebDownloadDelegate.responsePolicy(canShowMIMEType: navigationResponse.canShowMIMEType))
    }

    func webView(
        _ webView: WKWebView,
        navigationAction: WKNavigationAction,
        didBecome download: WKDownload
    ) {
        download.delegate = self
    }

    func webView(
        _ webView: WKWebView,
        navigationResponse: WKNavigationResponse,
        didBecome download: WKDownload
    ) {
        download.delegate = self
    }

    func webView(_ webView: WKWebView, didCommit navigation: WKNavigation!) {
        ShellErrorPage.didCommit(webView, navigation: navigation)
        if ShellErrorPage.isShellNavigation(navigation) { return }
        retryAttempt = 0
        backgroundRetryScheduled = false
    }

    func webView(_ webView: WKWebView, didFinish navigation: WKNavigation!) {
        EngineProbe.runOnce(in: webView)
    }

    func webViewWebContentProcessDidTerminate(_ webView: WKWebView) {
        recovery.handleTermination(webView)
    }

    func webView(
        _ webView: WKWebView,
        didFailProvisionalNavigation navigation: WKNavigation!,
        withError error: Error
    ) {
        handleNavigationFailure(webView, error: error as NSError)
    }

    func webView(
        _ webView: WKWebView,
        didFail navigation: WKNavigation!,
        withError error: Error
    ) {
        handleNavigationFailure(webView, error: error as NSError)
    }

    func download(
        _ download: WKDownload,
        decideDestinationUsing response: URLResponse,
        suggestedFilename: String,
        completionHandler: @escaping (URL?) -> Void
    ) {
        let panel = WebDownloadDelegate.makeSavePanel(suggestedFilename: suggestedFilename)

        AppActivator.activateApp()

        let finish: (NSApplication.ModalResponse) -> Void = { modalResponse in
            completionHandler(WebDownloadDelegate.destination(for: modalResponse, panelURL: panel.url))
        }

        if let present = WebDownloadDelegate.presentSavePanel {
            present(panel, finish)
            return
        }

        if let window = download.webView?.window {
            panel.beginSheetModal(for: window, completionHandler: finish)
        } else {
            finish(panel.runModal())
        }
    }

    func downloadDidFinish(_ download: WKDownload) {
        Log.line("download finished")
    }

    func download(
        _ download: WKDownload,
        didFailWithError error: Error,
        resumeData: Data?
    ) {
        Log.line("download failed: \(error.localizedDescription)")
    }
}

enum NavigationAllowlist {
    static func allowsInFrame(_ url: URL) -> Bool {
        guard let scheme = url.scheme?.lowercased() else { return false }
        if scheme == "ssgview" { return true }
        if scheme == "about" {
            let page = url.absoluteString.lowercased()
            return page == "about:blank" || page == "about:srcdoc"
        }
        guard scheme == "http" || scheme == "https" else { return false }
        guard let host = url.host?.lowercased() else { return false }
        return host == "127.0.0.1" || host == "localhost"
    }

    static let externalOpenHosts: Set<String> = [
        "github.com",
    ]

    static func allowsExternalOpen(_ url: URL, isMAS: Bool = SsgPath.isMAS) -> Bool {
        guard url.scheme?.lowercased() == "https" else { return false }
        guard let host = url.host?.lowercased() else { return false }
        return externalOpenHosts.contains(host)
    }
}
