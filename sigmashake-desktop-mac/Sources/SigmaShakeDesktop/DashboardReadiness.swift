import Foundation

enum DashboardReadiness {
    enum Decision: Equatable {
        case navigate
        case loadingRetry
    }

    static func decide(healthzStatus status: Int?) -> Decision {
        guard let status else { return .loadingRetry }
        if status == 401 { return .loadingRetry }
        if (200...299).contains(status) { return .navigate }
        return .loadingRetry
    }

    static func isRetryableLoopbackFailure(_ error: NSError) -> Bool {
        guard error.domain == NSURLErrorDomain else { return false }
        switch error.code {
        case NSURLErrorCannotConnectToHost,
            NSURLErrorNetworkConnectionLost,
            NSURLErrorTimedOut,
            NSURLErrorCannotFindHost:
            return true
        default:
            return false
        }
    }

    static let maxRetries = 10

    static let retryDelaySeconds: Double = 1.0

    static let backgroundRetryDelaySeconds: Double = 10.0

    static func shouldRetry(attempt: Int) -> Bool {
        attempt < maxRetries
    }

    static let loadingCSP =
        "default-src 'none'; style-src 'unsafe-inline'; base-uri 'none'; form-action 'none'; object-src 'none'"

    static func loadingHTML(terminal: Bool = false) -> String {
        let heading = terminal ? "SigmaShake is still starting" : "Starting SigmaShake…"
        let body =
            terminal
            ? "The local SigmaShake service is taking longer than expected to come up. "
                + "It will keep trying in the background — you can wait, or quit and reopen "
                + "SigmaShake Desktop from the menu bar."
            : "Connecting to the local SigmaShake service. This only takes a moment on first launch."
        return page(heading: heading, body: body, showSpinner: !terminal)
    }

    static func reconnectingHTML() -> String {
        page(
            heading: "Reconnecting to ssg…",
            body: "The local SigmaShake service is restarting. The dashboard opens again when it is ready.",
            showSpinner: true)
    }

    enum OriginAction: Equatable {
        case keep
        case showReconnecting
        case loadDashboard(port: Int)
    }

    static func originAction(currentURL: URL?, liveProvenPort: Int?) -> OriginAction {
        let onLoopbackOrigin = currentURL?.scheme == "http" && currentURL?.host == "127.0.0.1"
        guard let live = liveProvenPort else {
            return onLoopbackOrigin ? .showReconnecting : .keep
        }
        if onLoopbackOrigin, currentURL?.port == live { return .keep }
        return .loadDashboard(port: live)
    }

    private static func page(heading: String, body: String, showSpinner: Bool) -> String {
        return """
            <!doctype html>
            <html lang="en">
            <head>
            <meta charset="utf-8">
            <meta http-equiv="Content-Security-Policy" content="\(loadingCSP)">
            <meta name="viewport" content="width=device-width, initial-scale=1">
            <title>\(heading)</title>
            <style>
              :root { color-scheme: light dark; }
              html, body { height: 100%; margin: 0; }
              body {
                display: flex; align-items: center; justify-content: center;
                font: 15px/1.5 -apple-system, BlinkMacSystemFont, "SF Pro Text", sans-serif;
                background: #f5f5f7; color: #1d1d1f;
              }
              @media (prefers-color-scheme: dark) {
                body { background: #1d1d1f; color: #f5f5f7; }
              }
              .card { max-width: 420px; padding: 32px 36px; text-align: center; }
              h1 { font-size: 19px; font-weight: 600; margin: 0 0 10px; }
              p { margin: 0; opacity: 0.75; }
              .spinner {
                width: 28px; height: 28px; margin: 0 auto 22px;
                border: 3px solid rgba(127,127,127,0.25);
                border-top-color: #0a84ff; border-radius: 50%;
                animation: spin 0.9s linear infinite;
              }
              @keyframes spin { to { transform: rotate(360deg); } }
            </style>
            </head>
            <body>
              <div class="card">
                <div class="spinner"\(showSpinner ? "" : " style=\"display:none\"")></div>
                <h1>\(heading)</h1>
                <p>\(body)</p>
              </div>
            </body>
            </html>
            """
    }
}
