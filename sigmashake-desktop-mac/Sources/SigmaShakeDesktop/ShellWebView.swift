import AppKit
import WebKit

enum ContextMenuPolicy {
    static let inspectElement = "WKMenuItemIdentifierInspectElement"

    static let openInNewWindow: Set<String> = [
        "WKMenuItemIdentifierOpenLinkInNewWindow",
        "WKMenuItemIdentifierOpenFrameInNewWindow",
        "WKMenuItemIdentifierOpenImageInNewWindow",
        "WKMenuItemIdentifierOpenMediaInNewWindow",
    ]

    static func keeps(identifier: String?, inspectorAllowed: Bool) -> Bool {
        guard let identifier else { return true }
        if identifier == inspectElement { return inspectorAllowed }
        return !openInNewWindow.contains(identifier)
    }

    @discardableResult
    static func filter(_ menu: NSMenu, inspectorAllowed: Bool) -> [String] {
        var removed: [String] = []
        for item in menu.items.reversed()
        where !keeps(identifier: item.identifier?.rawValue, inspectorAllowed: inspectorAllowed) {
            removed.append(item.identifier?.rawValue ?? "")
            menu.removeItem(item)
        }
        guard !removed.isEmpty else { return removed }
        while let first = menu.items.first, first.isSeparatorItem { menu.removeItem(first) }
        while let last = menu.items.last, last.isSeparatorItem { menu.removeItem(last) }
        var index = menu.items.count - 1
        while index > 0 {
            if menu.items[index].isSeparatorItem && menu.items[index - 1].isSeparatorItem {
                menu.removeItem(at: index)
            }
            index -= 1
        }
        return removed
    }
}

final class ShellWebView: WKWebView {
    nonisolated static var defaultInspectorAllowed: Bool {
        #if MAS_BUILD
            return false
        #else
            return DevtoolsPolicy.current
        #endif
    }

    var inspectorAllowed: Bool = ShellWebView.defaultInspectorAllowed

    override func willOpenMenu(_ menu: NSMenu, with event: NSEvent) {
        super.willOpenMenu(menu, with: event)
        ContextMenuPolicy.filter(menu, inspectorAllowed: inspectorAllowed)
    }
}
