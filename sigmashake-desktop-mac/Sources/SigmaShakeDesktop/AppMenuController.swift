import AppKit

@MainActor
final class AppMenuController: NSObject, AppMenuControlling {

    func install() {
        let built = buildMainMenu()
        NSApp.windowsMenu = built.window
        NSApp.mainMenu = built.main
    }

    func buildMainMenu() -> (main: NSMenu, window: NSMenu) {
        let appName = "SigmaShake Desktop"
        let mainMenu = NSMenu()

        let appMenu = NSMenu()
        appMenu.addItem(custom("About \(appName)", action: .about))
        appMenu.addItem(.separator())
        appMenu.addItem(
            standard(
                "Hide \(appName)",
                selector: #selector(NSApplication.hide(_:)),
                key: "h"))
        let hideOthers = standard(
            "Hide Others",
            selector: #selector(NSApplication.hideOtherApplications(_:)),
            key: "h")
        hideOthers.keyEquivalentModifierMask = [.command, .option]
        appMenu.addItem(hideOthers)
        appMenu.addItem(
            standard(
                "Show All",
                selector: #selector(NSApplication.unhideAllApplications(_:)),
                key: ""))
        appMenu.addItem(.separator())
        appMenu.addItem(custom("Quit \(appName)", action: .quit, key: "q"))
        if !SsgPath.isMAS {
            let quitAndStop = custom("Quit and Stop SSG", action: .quitAndStop, key: "q")
            quitAndStop.keyEquivalentModifierMask = [.command, .option]
            appMenu.addItem(quitAndStop)
        }
        attach(appMenu, titled: "", to: mainMenu)

        let editMenu = NSMenu(title: "Edit")
        editMenu.addItem(standard("Undo", selector: Selector(("undo:")), key: "z"))
        let redo = standard("Redo", selector: Selector(("redo:")), key: "z")
        redo.keyEquivalentModifierMask = [.command, .shift]
        editMenu.addItem(redo)
        editMenu.addItem(.separator())
        editMenu.addItem(standard("Cut", selector: #selector(NSText.cut(_:)), key: "x"))
        editMenu.addItem(standard("Copy", selector: #selector(NSText.copy(_:)), key: "c"))
        editMenu.addItem(standard("Paste", selector: #selector(NSText.paste(_:)), key: "v"))
        editMenu.addItem(
            standard(
                "Select All",
                selector: #selector(NSText.selectAll(_:)), key: "a"))
        attach(editMenu, titled: "Edit", to: mainMenu)

        let viewMenu = NSMenu(title: "View")
        viewMenu.addItem(custom("Reload Dashboard", action: .reload, key: "r"))
        viewMenu.addItem(.separator())
        let fullScreen = standard(
            "Enter Full Screen",
            selector: #selector(NSWindow.toggleFullScreen(_:)),
            key: "f")
        fullScreen.keyEquivalentModifierMask = [.control, .command]
        viewMenu.addItem(fullScreen)
        if DevtoolsPolicy.current {
            viewMenu.addItem(.separator())
            let devTools = custom("Toggle Developer Tools", action: .toggleDevtools, key: "i")
            devTools.keyEquivalentModifierMask = [.command, .option]
            viewMenu.addItem(devTools)
        }
        attach(viewMenu, titled: "View", to: mainMenu)

        let windowMenu = NSMenu(title: "Window")
        windowMenu.addItem(
            standard(
                "Minimize",
                selector: #selector(NSWindow.performMiniaturize(_:)),
                key: "m"))
        windowMenu.addItem(
            standard(
                "Zoom",
                selector: #selector(NSWindow.performZoom(_:)),
                key: ""))
        attach(windowMenu, titled: "Window", to: mainMenu)

        let helpMenu = NSMenu(title: "Help")
        helpMenu.addItem(custom("SigmaShake Help", action: .docs))
        helpMenu.addItem(custom("Privacy Policy", action: .privacy))
        attach(helpMenu, titled: "Help", to: mainMenu)

        return (mainMenu, windowMenu)
    }

    private func standard(_ title: String, selector: Selector, key: String) -> NSMenuItem {
        let item = NSMenuItem(title: title, action: selector, keyEquivalent: key)
        item.target = nil
        return item
    }

    private func custom(_ title: String, action: AppAction, key: String = "") -> NSMenuItem {
        let item = NSMenuItem(title: title, action: #selector(fire(_:)), keyEquivalent: key)
        item.target = self
        item.representedObject = action
        return item
    }

    private func attach(_ submenu: NSMenu, titled title: String, to mainMenu: NSMenu) {
        let container = NSMenuItem(title: title, action: nil, keyEquivalent: "")
        container.submenu = submenu
        mainMenu.addItem(container)
    }

    @objc private func fire(_ sender: NSMenuItem) {
        guard let action = sender.representedObject as? AppAction else {
            Log.line("app-menu: item '\(sender.title)' has no AppAction — ignored")
            return
        }
        AppContext.shared.dispatch(action)
    }
}
