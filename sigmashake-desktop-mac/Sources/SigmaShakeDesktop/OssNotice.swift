import AppKit
import Foundation

@MainActor
enum OssNotice {
    nonisolated static let id = "oss-2026-12"
    static let url = "https://github.com/sigmashakeinc/sigmashake"
    static let text =
        "SigmaShake is now open source (Apache-2.0) and free. No license or subscription is needed. Source and releases: https://github.com/sigmashakeinc/sigmashake"

    static let seenFile = "oss_notice_seen.txt"

    nonisolated static func shouldShow(seenId: String?) -> Bool {
        seenId?.trimmingCharacters(in: .whitespacesAndNewlines) != id
    }

    static func seenPath() -> String {
        (Paths.sigmashakeHome() as NSString).appendingPathComponent(seenFile)
    }

    static func readSeenId() -> String? {
        try? String(contentsOfFile: seenPath(), encoding: .utf8)
    }

    static func markSeen() {
        let path = seenPath()
        let dir = (path as NSString).deletingLastPathComponent
        try? FileManager.default.createDirectory(atPath: dir, withIntermediateDirectories: true)
        try? id.write(toFile: path, atomically: true, encoding: .utf8)
    }

    static var present: (NSAlert) -> NSApplication.ModalResponse = { $0.runModal() }

    static func alert() -> NSAlert {
        let alert = NSAlert()
        alert.alertStyle = .informational
        alert.messageText = "SigmaShake is open source and free"
        alert.informativeText = text
        alert.addButton(withTitle: "OK")
        alert.addButton(withTitle: "Open Source and Releases")
        return alert
    }

    @discardableResult
    static func showIfNeeded() -> Bool {
        guard shouldShow(seenId: readSeenId()) else { return false }
        markSeen()
        AppActivator.activateApp()
        let response = present(alert())
        if response == .alertSecondButtonReturn {
            AppContext.shared.openExternal(url)
        }
        return true
    }
}
