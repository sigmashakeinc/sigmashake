import AppKit
import WebKit

enum DesktopGlassMaterial {
    @MainActor
    static func install(in container: NSView) -> NSView {
        #if compiler(>=6.2)
            if #available(macOS 26, *) {
                let glass = NSGlassEffectView(frame: container.bounds)
                glass.autoresizingMask = [.width, .height]
                container.addSubview(glass)
                return glass
            }
        #endif
        let effect = NSVisualEffectView(frame: container.bounds)
        effect.material = .underWindowBackground
        effect.blendingMode = .behindWindow
        effect.state = .active
        effect.autoresizingMask = [.width, .height]
        container.addSubview(effect)
        return effect
    }
}

@MainActor
final class DesktopGlassController {
    private weak var window: NSWindow?
    private weak var webView: WKWebView?
    private let materialView: NSView

    private(set) var opacity: Double
    private(set) var translucent: Bool
    private(set) var reduceTransparency: Bool

    var hostInfo: SsfwHostInfo {
        .live(translucent: translucent, opacity: opacity, reduceTransparency: reduceTransparency)
    }

    init(
        window: NSWindow, webView: WKWebView, materialView: NSView,
        opacity: Double, translucent: Bool, reduceTransparency: Bool
    ) {
        self.window = window
        self.webView = webView
        self.materialView = materialView
        self.opacity = opacity
        self.translucent = translucent
        self.reduceTransparency = reduceTransparency
        apply()
    }

    func requestOpacity(_ raw: Double) {
        guard !reduceTransparency else { return }
        let clamped = Self.clampOpacity(raw)
        opacity = clamped
        translucent = clamped < 1.0
        apply()
        persistDesktopWindowOpacity(clamped)
    }

    func setReduceTransparency(_ enabled: Bool) {
        guard enabled != reduceTransparency else { return }
        reduceTransparency = enabled
        apply()
    }

    private func apply() {
        guard let window else { return }
        let effectiveTranslucent = translucent && !reduceTransparency
        window.isOpaque = !effectiveTranslucent
        window.backgroundColor = effectiveTranslucent ? .clear : .windowBackgroundColor
        materialView.isHidden = !effectiveTranslucent
        materialView.alphaValue = effectiveTranslucent ? CGFloat(opacity) : 1.0
        if let webView {
            if #available(macOS 12.0, *) {
                webView.underPageBackgroundColor = effectiveTranslucent ? .clear : .windowBackgroundColor
            }
            webView.setValue(!effectiveTranslucent, forKey: "drawsBackground")
        }
    }

    static func clampOpacity(_ v: Double) -> Double {
        if v.isNaN || v.isInfinite || v < 0 { return 0 }
        if v > 1 { return 1 }
        return v
    }
}
