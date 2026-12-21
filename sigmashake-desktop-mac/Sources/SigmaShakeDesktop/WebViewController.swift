import AppKit
import WebKit

enum WebHistoryAction: Equatable {
    case back
    case forward
    case none
}

enum MouseNavPolicy {
    static func action(buttonNumber: Int, canGoBack: Bool, canGoForward: Bool) -> WebHistoryAction {
        switch buttonNumber {
        case 3: return canGoBack ? .back : .none
        case 4: return canGoForward ? .forward : .none
        default: return .none
        }
    }
}

@MainActor
final class WebViewController: NSWindowController, NSWindowDelegate {
    let webView: WKWebView
    let dialogDelegate = WebDialogUIDelegate()
    let downloadDelegate = WebDownloadDelegate()
    private let stateKey: String?
    var onClose: (() -> Void)?

    private var devtoolsObserver: NSObjectProtocol?
    private var mouseNavMonitor: Any?

    init(
        title: String,
        configuration: WKWebViewConfiguration,
        defaultSize: NSSize,
        stateKey: String?,
        resizable: Bool = true
    ) {
        self.stateKey = stateKey

        #if !MAS_BUILD
            if DevtoolsPolicy.current {
                configuration.preferences.setValue(true, forKey: "developerExtrasEnabled")
            }
        #endif

        self.webView = ShellWebView(frame: .zero, configuration: configuration)
        self.webView.uiDelegate = dialogDelegate
        self.webView.autoresizingMask = [.width, .height]
        self.webView.translatesAutoresizingMaskIntoConstraints = true
        self.webView.allowsBackForwardNavigationGestures = true

        var style: NSWindow.StyleMask = [.titled, .closable, .miniaturizable]
        if resizable { style.insert(.resizable) }

        let window = NSWindow(
            contentRect: NSRect(origin: .zero, size: defaultSize),
            styleMask: style,
            backing: .buffered,
            defer: false
        )
        window.title = title
        window.isReleasedWhenClosed = false
        window.tabbingMode = .disallowed
        window.contentView = webView
        if resizable { window.collectionBehavior.insert(.fullScreenPrimary) }

        super.init(window: window)

        window.delegate = self
        if let restored = stateKey.flatMap({ WindowState.load($0) }) {
            window.setFrame(WindowFrameClamp.restoredFrame(restored), display: false)
        } else {
            window.center()
        }

        devtoolsObserver = NotificationCenter.default.addObserver(
            forName: .ssgToggleDevtools, object: nil, queue: .main
        ) { [weak self] _ in
            MainActor.assumeIsolated { self?.toggleDevtools() }
        }

        installMouseNavMonitor()
    }

    @available(*, unavailable)
    required init?(coder: NSCoder) { nil }

    deinit {
        if let devtoolsObserver {
            NotificationCenter.default.removeObserver(devtoolsObserver)
        }
        if let mouseNavMonitor {
            NSEvent.removeMonitor(mouseNavMonitor)
        }
    }

    private func installMouseNavMonitor() {
        guard mouseNavMonitor == nil else { return }
        mouseNavMonitor = NSEvent.addLocalMonitorForEvents(matching: .otherMouseDown) {
            [weak self] event in
            let button = event.buttonNumber
            let eventWindow = event.window
            let handled = MainActor.assumeIsolated {
                self?.handleMouseNav(buttonNumber: button, eventWindow: eventWindow) ?? false
            }
            return handled ? nil : event
        }
    }

    private func handleMouseNav(buttonNumber: Int, eventWindow: NSWindow?) -> Bool {
        guard let window, eventWindow === window, window.isKeyWindow else { return false }
        switch MouseNavPolicy.action(
            buttonNumber: buttonNumber,
            canGoBack: webView.canGoBack,
            canGoForward: webView.canGoForward)
        {
        case .back:
            webView.goBack()
            return true
        case .forward:
            webView.goForward()
            return true
        case .none:
            return false
        }
    }

    private func removeMouseNavMonitor() {
        if let mouseNavMonitor {
            NSEvent.removeMonitor(mouseNavMonitor)
            self.mouseNavMonitor = nil
        }
    }

    func showAndFocus() {
        guard let window else { return }
        AppActivator.activate(window)
    }

    private func toggleDevtools() {
        #if MAS_BUILD
            Log.line("toggle-devtools: unavailable in the App Store build")
        #else
            guard DevtoolsPolicy.current else {
                Log.line("toggle-devtools: off (needs a dev build or SSG_DESKTOP_DEVTOOLS=1)")
                return
            }
            webView.isInspectable = true
            let showSel = NSSelectorFromString("show")
            let inspectorSel = NSSelectorFromString("_inspector")
            guard webView.responds(to: inspectorSel) else {
                Log.line("toggle-devtools: inspector unavailable on this WebKit")
                return
            }
            guard let inspector = webView.value(forKey: "_inspector") as? NSObject,
                inspector.responds(to: showSel)
            else { return }
            inspector.perform(showSel)
        #endif
    }

    func windowDidMove(_ notification: Notification) { persistFrame() }
    func windowDidResize(_ notification: Notification) { persistFrame() }
    func windowDidEndLiveResize(_ notification: Notification) { persistFrame() }

    private func persistFrame() {
        guard let stateKey, let window else { return }
        WindowState.save(stateKey, frame: window.frame)
    }

    func windowWillClose(_ notification: Notification) {
        persistFrame()
        removeMouseNavMonitor()
        onClose?()
    }
}
