import AppKit

enum WindowFrameClamp {
    static let titleStripHeight: CGFloat = 30
    static let minVisibleWidth: CGFloat = 100

    static func isReachable(_ frame: NSRect, visibleFrames: [NSRect]) -> Bool {
        let strip = NSRect(
            x: frame.minX, y: frame.maxY - titleStripHeight,
            width: frame.width, height: titleStripHeight)
        return visibleFrames.contains { screen in
            let hit = strip.intersection(screen)
            return !hit.isNull && hit.width >= minVisibleWidth && hit.height >= titleStripHeight / 2
        }
    }

    static func clamp(_ saved: NSRect, visibleFrames: [NSRect], mainVisible: NSRect?) -> NSRect {
        guard !visibleFrames.isEmpty else { return saved }
        if isReachable(saved, visibleFrames: visibleFrames) { return saved }
        let target = mainVisible ?? visibleFrames[0]
        let width = min(saved.width, target.width)
        let height = min(saved.height, target.height)
        return NSRect(
            x: (target.midX - width / 2).rounded(),
            y: (target.midY - height / 2).rounded(),
            width: width, height: height)
    }

    @MainActor
    static func restoredFrame(_ saved: NSRect) -> NSRect {
        let frames = NSScreen.screens.map(\.visibleFrame)
        let main = (NSScreen.main ?? NSScreen.screens.first)?.visibleFrame
        let out = clamp(saved, visibleFrames: frames, mainVisible: main)
        if out != saved {
            Log.line("window-state: saved frame is on no connected screen — centered on the main screen")
        }
        return out
    }
}
