import AppKit

enum AppActivator {
    @MainActor static var activate: (NSWindow) -> Void = { window in
        NSApp.activate()
        window.makeKeyAndOrderFront(nil)
    }

    @MainActor static var activateApp: () -> Void = {
        NSApp.activate()
    }

    @MainActor static var setDockBadge: (String?) -> Void = { label in
        NSApp.dockTile.badgeLabel = label
    }
}
