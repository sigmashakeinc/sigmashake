import WebKit

@MainActor
final class RPCBridge: NSObject, WebBridge {
    private let setup = SetupRPC()
    private let wizard = WizardRPC()

    lazy var gateway: SsfwGateway = SsfwGateway(
        desktopHost: SSFWDesktopHost(
            route: { [weak self] method, params in
                guard let self else { throw RPCError("the RPC bridge is gone") }
                return try await self.route(method: method, params: params)
            },
            cells: cells))

    private(set) lazy var cells = SsfwCells(terms: wizard.terms)

    private var webViews: [String: Weak<WKWebView>] = [:]

    private(set) var readyViews: Set<String> = []
    private(set) var pendingPushes: [String: [(message: String, payload: [String: Any])]] = [:]

    func configuration(for view: String) -> WKWebViewConfiguration {
        let config = WKWebViewConfiguration()
        let controller = WKUserContentController()

        controller.add(self, name: Self.ssfwChannelName)
        controller.add(self, name: Self.readyChannelName)

        let bootstrap = WKUserScript(
            source: Self.bootstrapJS()
                + (SpawnDiagnostics.setupWindowHelpScript().map { "\n" + $0 } ?? ""),
            injectionTime: .atDocumentStart,
            forMainFrameOnly: true
        )
        controller.addUserScript(bootstrap)

        config.userContentController = controller

        ViewSchemeHandler.register(on: config)
        return config
    }

    func attach(view: String, webView: WKWebView) {
        webViews[view] = Weak(webView)
        readyViews.remove(view)
        pendingPushes[view] = nil
        Log.line("RPCBridge.attach \(view)")
    }

    func markReady(view: String) {
        readyViews.insert(view)
        let queued = pendingPushes.removeValue(forKey: view) ?? []
        Log.line("RPCBridge.markReady \(view) — page ready, flushing \(queued.count) queued event(s)")
        for item in queued { evalPush(view: view, message: item.message, payload: item.payload) }
    }

    func push(view: String, message: String, payload: [String: Any]) {
        guard readyViews.contains(view) else {
            pendingPushes[view, default: []].append((message, payload))
            Log.line("RPCBridge.push \(view).\(message) — page not ready yet, queued")
            return
        }
        evalPush(view: view, message: message, payload: payload)
    }

    @discardableResult
    func handOffNavigation(view: String, url: String) -> Bool {
        guard cells.pending.queue(url) else { return false }
        guard readyViews.contains(view), let webView = webViews[view]?.value else { return true }
        do {
            let envelope = try SsfwEvents.navigateEnvelope(
                url: url, window: view, origin: SsfwOrigin.string(of: webView.url),
                livePort: AppContext.shared.dashboardPort ?? 0)
            webView.evaluateJavaScript(SsfwEvents.script(envelope: envelope)) { _, error in
                if let error { Log.line("RPCBridge.handOffNavigation \(view) eval failed: \(error)") }
            }
        } catch {
            Log.line("RPCBridge.handOffNavigation \(view) — event not sent: \(error)")
        }
        return true
    }

    private func evalPush(view: String, message: String, payload: [String: Any]) {
        guard let webView = webViews[view]?.value else {
            Log.line("RPCBridge.push \(view).\(message) — no live webview, dropped")
            return
        }
        let envelope: String
        do {
            envelope = try SsfwEvents.envelope(
                message, payload: payload, window: view, origin: SsfwOrigin.string(of: webView.url),
                livePort: AppContext.shared.dashboardPort ?? 0)
        } catch {
            Log.line("RPCBridge.push \(view).\(message) — not sent: \(error)")
            return
        }
        webView.evaluateJavaScript(SsfwEvents.script(envelope: envelope)) { _, error in
            if let error { Log.line("RPCBridge.push \(view).\(message) eval failed: \(error)") }
        }
    }

    nonisolated static let ssfwChannelName = SsfwMainHandler.channelName

    nonisolated static let readyChannelName = "ssfwReady"

    private static func bootstrapJS() -> String {
        """
        (function () {
          if (window.__ssfwBootstrapped) return;
          window.__ssfwBootstrapped = true;
          var installed;
          Object.defineProperty(window, "__ssfw", {
            configurable: true,
            enumerable: true,
            get: function () { return installed; },
            set: function (value) {
              installed = value;
              try { window.webkit.messageHandlers.\(Self.readyChannelName).postMessage("ready"); }
              catch (e) { }
            }
          });
        })();
        """
    }

}

extension RPCBridge: WKScriptMessageHandler {
    nonisolated func userContentController(
        _ userContentController: WKUserContentController,
        didReceive message: WKScriptMessage
    ) {
        let incoming = MainActor.assumeIsolated { SsfwIncoming(message) }
        switch incoming.name {
        case Self.ssfwChannelName:
            Task { @MainActor [weak self] in await self?.handleSsfw(incoming) }
        case Self.readyChannelName:
            Task { @MainActor [weak self] in self?.handleReady(incoming) }
        default:
            Log.line("RPCBridge: message on an unknown channel, ignoring")
        }
    }

    func viewName(for webView: WKWebView?) -> String? {
        guard let webView else { return nil }
        return webViews.first(where: { $0.value.value === webView })?.key
    }

    func route(method: String, params: [String: Any]) async throws -> Any {
        if SetupRPC.methods.contains(method) {
            return try await setup.handle(method: method, params: params)
        }
        if WizardRPC.methods.contains(method) {
            return try await wizard.handle(method: method, params: params)
        }
        throw RPCError("unknown RPC method: \(method)")
    }

    @MainActor
    func handleSsfw(_ incoming: SsfwIncoming) async {
        await gateway.handle(incoming, window: viewName(for: incoming.webView) ?? "")
    }

    @MainActor
    func handleReady(_ incoming: SsfwIncoming) {
        guard let view = viewName(for: incoming.webView) else {
            Log.line("RPCBridge: ready ping from a webview that is not attached, ignoring")
            return
        }
        markReady(view: view)
    }
}

struct RPCError: Error, CustomStringConvertible {
    let description: String
    init(_ message: String) { description = message }
}

final class Weak<T: AnyObject> {
    weak var value: T?
    init(_ value: T) { self.value = value }
}
