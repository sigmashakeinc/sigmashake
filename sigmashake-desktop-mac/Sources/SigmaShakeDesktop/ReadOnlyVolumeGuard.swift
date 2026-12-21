import AppKit

enum ReadOnlyVolumeGuard {
    static let overrideEnvVar = "SSG_ALLOW_READONLY_VOLUME"

    static func isOnReadOnlyVolume(_ url: URL) -> Bool {
        guard let values = try? url.resourceValues(forKeys: [.volumeIsReadOnlyKey]) else {
            return false
        }
        return values.volumeIsReadOnly == true
    }

    static func enforce(bundleURL: URL = Bundle.main.bundleURL) {
        if Paths.env(overrideEnvVar) == "1" { return }
        guard isOnReadOnlyVolume(bundleURL) else { return }

        let alert = NSAlert()
        alert.alertStyle = .critical
        alert.messageText = "Move SigmaShake Desktop to Applications first"
        alert.informativeText = """
            SigmaShake Desktop is running from a disk image, which is read-only.

            Running from the image starts a second governance daemon that \
            conflicts with your installed copy — governance can stop working \
            machine-wide until the image is ejected.

            Drag SigmaShake Desktop into your Applications folder, eject the \
            disk image, then open it from Applications.
            """
        alert.addButton(withTitle: "Open Applications Folder")
        alert.addButton(withTitle: "Quit")

        if alert.runModal() == .alertFirstButtonReturn {
            NSWorkspace.shared.open(URL(fileURLWithPath: "/Applications"))
        }
        exit(1)
    }
}
