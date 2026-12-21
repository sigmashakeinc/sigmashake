import AppKit
import XCTest

@testable import SigmaShakeDesktop

final class MenuBuildersTests: SSDTestCase {

    private func titles(of menu: NSMenu) -> [String] {
        menu.items.map { $0.title }
    }

    private func item(in menu: NSMenu, containing needle: String) -> NSMenuItem? {
        menu.items.first { $0.title.contains(needle) }
    }

    private func item(in menu: NSMenu, titled title: String) -> NSMenuItem? {
        menu.items.first { $0.title == title }
    }

    private func itemCarrying(_ action: AppAction) -> NSMenuItem {
        let it = NSMenuItem(title: "x", action: nil, keyEquivalent: "")
        it.representedObject = action
        return it
    }

    func testMenuBarBaseMenuContainsCoreItems() {
        let mb = MenuBarController()
        let menu = mb.buildMenu()

        XCTAssertNotNil(item(in: menu, titled: "Open Dashboard"))
        XCTAssertNotNil(item(in: menu, titled: "Open Workspace"))
        XCTAssertNotNil(item(in: menu, titled: "Open Plugins"))
        XCTAssertNotNil(item(in: menu, titled: "Reload Dashboard"))
        XCTAssertNotNil(item(in: menu, titled: "First-run Wizard"))
        XCTAssertNotNil(item(in: menu, titled: "View Logs"))
        XCTAssertNotNil(item(in: menu, titled: "About SigmaShake"))
        XCTAssertNotNil(item(in: menu, titled: "SigmaShake.com"))
        XCTAssertNotNil(item(in: menu, titled: "Docs"))
        XCTAssertNotNil(item(in: menu, titled: "Quit"))
    }

    func testMenuBarAutoenablesItemsDisabled() {
        let mb = MenuBarController()
        let menu = mb.buildMenu()
        XCTAssertFalse(menu.autoenablesItems)
    }

    func testMenuBarVersionHeaderIsFirstAndDisabled() {
        let mb = MenuBarController()
        let menu = mb.buildMenu()

        let expectedTitle = "SigmaShake Desktop v\(AppContext.shared.version)"
        let header = menu.items.first
        XCTAssertEqual(header?.title, expectedTitle)
        XCTAssertEqual(header?.isEnabled, false)
        XCTAssertNil(header?.representedObject)
    }

    func testMenuBarHeaderContainsVersionString() {
        let mb = MenuBarController()
        let menu = mb.buildMenu()
        let header = item(in: menu, containing: "SigmaShake Desktop v")
        XCTAssertNotNil(header)
        XCTAssertTrue(header?.title.contains(AppContext.shared.version) ?? false)
    }

    func testMenuBarSecondItemIsSeparator() {
        let mb = MenuBarController()
        let menu = mb.buildMenu()
        XCTAssertTrue(menu.items.count >= 2)
        XCTAssertTrue(menu.items[1].isSeparatorItem)
    }

    func testMenuBarActionItemsAreEnabledAndCarryActions() {
        let mb = MenuBarController()
        let menu = mb.buildMenu()

        let open = item(in: menu, titled: "Open Dashboard")
        XCTAssertEqual(open?.isEnabled, true)
        XCTAssertEqual(open?.representedObject as? AppAction, .open)
        XCTAssertTrue(open?.target === mb)

        XCTAssertEqual(item(in: menu, titled: "Open Workspace")?.representedObject as? AppAction, .workspace)
        XCTAssertEqual(item(in: menu, titled: "Open Plugins")?.representedObject as? AppAction, .plugins)
        XCTAssertEqual(item(in: menu, titled: "Reload Dashboard")?.representedObject as? AppAction, .reload)
        XCTAssertEqual(item(in: menu, titled: "First-run Wizard")?.representedObject as? AppAction, .wizard)
        XCTAssertEqual(item(in: menu, titled: "View Logs")?.representedObject as? AppAction, .logs)
        XCTAssertEqual(item(in: menu, titled: "About SigmaShake")?.representedObject as? AppAction, .about)
        XCTAssertEqual(item(in: menu, titled: "SigmaShake.com")?.representedObject as? AppAction, .site)
        XCTAssertEqual(item(in: menu, titled: "Docs")?.representedObject as? AppAction, .docs)
        XCTAssertEqual(item(in: menu, titled: "Quit")?.representedObject as? AppAction, .quit)
    }

    func testMenuBarOmitsStartAtLoginWhenLoginItemAbsent() {
        AppContext.shared.loginItem = nil
        let mb = MenuBarController()
        let menu = mb.buildMenu()
        XCTAssertNil(item(in: menu, titled: "Start at Login"))
    }

    func testMenuBarStartAtLoginStateOnWhenEnabled() {
        let login = MockLoginItemManaging()
        login.isEnabled = true
        AppContext.shared.loginItem = login

        let mb = MenuBarController()
        let menu = mb.buildMenu()

        let toggle = item(in: menu, titled: "Start at Login")
        XCTAssertNotNil(toggle)
        XCTAssertEqual(toggle?.state, .on)
        XCTAssertEqual(toggle?.representedObject as? AppAction, .autostartToggle)
    }

    func testMenuBarStartAtLoginStateOffWhenDisabled() {
        let login = MockLoginItemManaging()
        login.isEnabled = false
        AppContext.shared.loginItem = login

        let mb = MenuBarController()
        let menu = mb.buildMenu()

        let toggle = item(in: menu, titled: "Start at Login")
        XCTAssertNotNil(toggle)
        XCTAssertEqual(toggle?.state, .off)
    }

    func testMenuBarHasNoAccountEntryInAnyBuild() {
        for mas in [false, true] {
            if mas { setenv("MAS_BUILD", "1", 1) } else { unsetenv("MAS_BUILD") }
            let menu = MenuBarController().buildMenu()
            for retired in ["Manage Account…", "Manage Subscription…", "Delete Account…", "License & Subscription"] {
                XCTAssertNil(item(in: menu, titled: retired), "\(retired) must be absent (mas=\(mas))")
            }
        }
        unsetenv("MAS_BUILD")
    }

    func testMenuBarHasPrivacyPolicyEntry() {
        let mb = MenuBarController()
        let item = item(in: mb.buildMenu(), titled: "Privacy Policy")
        XCTAssertNotNil(item)
        XCTAssertEqual(item?.representedObject as? AppAction, .privacy)
    }

    func testMenuBarPrivacyPolicySurvivesMASBuild() {
        setenv("MAS_BUILD", "1", 1)
        defer { unsetenv("MAS_BUILD") }
        let mb = MenuBarController()
        XCTAssertNotNil(
            item(in: mb.buildMenu(), titled: "Privacy Policy"),
            "purchase-free privacy-policy link must remain in MAS builds")
    }

    func testMenuBarOmitsOpenPluginsInMASBuild() {
        setenv("MAS_BUILD", "1", 1)
        defer { unsetenv("MAS_BUILD") }
        XCTAssertTrue(SsgPath.isMAS, "MAS_BUILD=1 must make SsgPath.isMAS true")

        let mb = MenuBarController()
        let menu = mb.buildMenu()

        XCTAssertNil(
            item(in: menu, titled: "Open Plugins"),
            "MAS build must not expose the plugin-install entry point")
        XCTAssertNotNil(item(in: menu, titled: "Open Dashboard"))
        XCTAssertNotNil(item(in: menu, titled: "Open Workspace"))
        XCTAssertNotNil(item(in: menu, titled: "Reload Dashboard"))
    }

    func testMenuBarNoUpdateRowByDefault() {
        let mb = MenuBarController()
        let menu = mb.buildMenu()
        XCTAssertNil(item(in: menu, containing: "Restart to apply"))
    }

    func testMenuBarPendingUpdateAddsRowWithVersion() {
        let mb = MenuBarController()
        mb.setPendingUpdate(version: "1.2.3")
        let menu = mb.buildMenu()

        let row = item(in: menu, containing: "Update")
        XCTAssertNotNil(row)
        XCTAssertTrue(row?.title.contains("Update") ?? false)
        XCTAssertTrue(row?.title.contains("1.2.3") ?? false)
        XCTAssertTrue(row?.title.contains("Restart to apply") ?? false)
        XCTAssertEqual(row?.representedObject as? AppAction, .applyUpdate)
    }

    func testMenuBarPendingUpdateRowFloatsAboveOpenDashboard() {
        let mb = MenuBarController()
        mb.setPendingUpdate(version: "2.0.0")
        let menu = mb.buildMenu()
        let allTitles = titles(of: menu)

        let updateIdx = allTitles.firstIndex { $0.contains("Restart to apply") }
        let openIdx = allTitles.firstIndex { $0 == "Open Dashboard" }
        XCTAssertNotNil(updateIdx)
        XCTAssertNotNil(openIdx)
        if let u = updateIdx, let o = openIdx {
            XCTAssertLessThan(u, o, "Update row must float above Open Dashboard")
        }
    }

    func testMenuBarPendingUpdateEmptyVersionOmitsVTag() {
        let mb = MenuBarController()
        mb.setPendingUpdate(version: "")
        let menu = mb.buildMenu()
        let row = item(in: menu, containing: "Restart to apply")
        XCTAssertNotNil(row)
        XCTAssertEqual(row?.title, "Update ready — Restart to apply")
        XCTAssertFalse(row?.title.contains("v ") ?? true)
    }

    func testMenuBarSetPendingUpdateNilClearsRow() {
        let mb = MenuBarController()
        mb.setPendingUpdate(version: "3.3.3")
        XCTAssertNotNil(item(in: mb.buildMenu(), containing: "Restart to apply"))

        mb.setPendingUpdate(version: nil)
        XCTAssertNil(item(in: mb.buildMenu(), containing: "Restart to apply"))
    }

    func testMenuBarFireDispatchesOpenToShowMain() {
        let windows = MockWindowManaging()
        AppContext.shared.windows = windows

        let mb = MenuBarController()
        let it = itemCarrying(.open)
        mb.perform(NSSelectorFromString("fire:"), with: it)

        XCTAssertTrue(windows.log.contains("showMain"))
        XCTAssertEqual(windows.lastShowMainPath, "")
    }

    func testMenuBarFireDispatchesReloadToReloadMain() {
        let windows = MockWindowManaging()
        AppContext.shared.windows = windows

        let mb = MenuBarController()
        let it = itemCarrying(.reload)
        mb.perform(NSSelectorFromString("fire:"), with: it)

        XCTAssertTrue(windows.log.contains("reloadMain"))
    }

    func testMenuBarFireDispatchesWorkspacePath() {
        let windows = MockWindowManaging()
        AppContext.shared.windows = windows

        let mb = MenuBarController()
        mb.perform(NSSelectorFromString("fire:"), with: itemCarrying(.workspace))

        XCTAssertTrue(windows.log.contains("showMain"))
        XCTAssertEqual(windows.lastShowMainPath, "/plugins/workspace/")
    }

    func testMenuBarFireWithNilRepresentedObjectIsNoOp() {
        let windows = MockWindowManaging()
        AppContext.shared.windows = windows

        let mb = MenuBarController()
        let it = NSMenuItem(title: "orphan", action: nil, keyEquivalent: "")
        mb.perform(NSSelectorFromString("fire:"), with: it)

        XCTAssertEqual(windows.log.calls.count, 0)
    }

    func testMenuBarFireFromBuiltMenuItemRoutes() {
        let windows = MockWindowManaging()
        AppContext.shared.windows = windows

        let mb = MenuBarController()
        let menu = mb.buildMenu()
        let open = try? XCTUnwrap(item(in: menu, titled: "Open Dashboard"))
        if let open {
            mb.perform(NSSelectorFromString("fire:"), with: open)
        }
        XCTAssertTrue(windows.log.contains("showMain"))
    }

    func testAppMenuMainHasFiveSubmenus() {
        let am = AppMenuController()
        let built = am.buildMainMenu()
        XCTAssertEqual(built.main.items.count, 5)
        for container in built.main.items {
            XCTAssertNotNil(container.submenu, "every top-level bar item wraps a submenu")
        }
    }

    func testAppMenuWindowSubmenuHasMinimizeAndZoom() {
        let am = AppMenuController()
        let built = am.buildMainMenu()

        let titles = built.window.items.map { $0.title }
        XCTAssertTrue(titles.contains("Minimize"))
        XCTAssertTrue(titles.contains("Zoom"))
    }

    func testAppMenuReturnedWindowMatchesWindowSubmenu() {
        let am = AppMenuController()
        let built = am.buildMainMenu()
        let windowContainer = built.main.items.first { $0.title == "Window" }
        XCTAssertNotNil(windowContainer?.submenu)
        XCTAssertTrue(windowContainer?.submenu === built.window)
    }

    func testAppMenuEditSubmenuHasEditingCommands() {
        let am = AppMenuController()
        let built = am.buildMainMenu()
        let edit = built.main.items.first { $0.title == "Edit" }?.submenu
        XCTAssertNotNil(edit)
        let titles = edit?.items.map { $0.title } ?? []
        for expected in ["Undo", "Redo", "Cut", "Copy", "Paste", "Select All"] {
            XCTAssertTrue(titles.contains(expected), "Edit menu missing \(expected)")
        }
    }

    func testAppMenuEditCommandsTargetResponderChain() {
        let am = AppMenuController()
        let built = am.buildMainMenu()
        let edit = built.main.items.first { $0.title == "Edit" }?.submenu
        let copy = edit?.items.first { $0.title == "Copy" }
        XCTAssertNotNil(copy)
        XCTAssertNil(copy?.target)
        XCTAssertEqual(copy?.keyEquivalent, "c")
    }

    func testAppMenuRedoHasShiftModifier() {
        let am = AppMenuController()
        let built = am.buildMainMenu()
        let edit = built.main.items.first { $0.title == "Edit" }?.submenu
        let redo = edit?.items.first { $0.title == "Redo" }
        XCTAssertEqual(redo?.keyEquivalentModifierMask, [.command, .shift])
    }

    func testAppMenuHideOthersHasCommandOptionModifier() {
        let am = AppMenuController()
        let built = am.buildMainMenu()
        let appMenu = built.main.items.first?.submenu
        let hideOthers = appMenu?.items.first { $0.title == "Hide Others" }
        XCTAssertNotNil(hideOthers)
        XCTAssertEqual(hideOthers?.keyEquivalentModifierMask, [.command, .option])
    }

    func testAppMenuViewSubmenuHasReloadAndDevtools() {
        setenv(DevtoolsPolicy.envName, "1", 1)
        addTeardownBlock { unsetenv(DevtoolsPolicy.envName) }
        let am = AppMenuController()
        let built = am.buildMainMenu()
        let view = built.main.items.first { $0.title == "View" }?.submenu
        XCTAssertNotNil(view)
        let reload = view?.items.first { $0.title == "Reload Dashboard" }
        XCTAssertEqual(reload?.representedObject as? AppAction, .reload)
        XCTAssertEqual(reload?.keyEquivalent, "r")

        let dev = view?.items.first { $0.title == "Toggle Developer Tools" }
        #if MAS_BUILD
            XCTAssertNil(dev)
        #else
            XCTAssertEqual(dev?.representedObject as? AppAction, .toggleDevtools)
            XCTAssertEqual(dev?.keyEquivalentModifierMask, [.command, .option])
        #endif
    }

    func testAppMenuAppSubmenuHasAboutAndQuit() {
        let am = AppMenuController()
        let built = am.buildMainMenu()
        let appMenu = built.main.items.first?.submenu
        XCTAssertNotNil(appMenu)
        let about = appMenu?.items.first { $0.title == "About SigmaShake Desktop" }
        XCTAssertEqual(about?.representedObject as? AppAction, .about)
        let quit = appMenu?.items.first { $0.title == "Quit SigmaShake Desktop" }
        XCTAssertEqual(quit?.representedObject as? AppAction, .quit)
        XCTAssertEqual(quit?.keyEquivalent, "q")
    }

    func testAppMenuHelpSubmenuRoutesToDocs() {
        let am = AppMenuController()
        let built = am.buildMainMenu()
        let help = built.main.items.first { $0.title == "Help" }?.submenu
        let helpItem = help?.items.first { $0.title == "SigmaShake Help" }
        XCTAssertEqual(helpItem?.representedObject as? AppAction, .docs)
    }

    func testAppMenuHelpSubmenuHasPrivacyPolicy() {
        let am = AppMenuController()
        let built = am.buildMainMenu()
        let help = built.main.items.first { $0.title == "Help" }?.submenu
        let privacy = help?.items.first { $0.title == "Privacy Policy" }
        XCTAssertNotNil(privacy)
        XCTAssertEqual(privacy?.representedObject as? AppAction, .privacy)
    }

    func testAppMenuCustomItemsTargetController() {
        let am = AppMenuController()
        let built = am.buildMainMenu()
        let view = built.main.items.first { $0.title == "View" }?.submenu
        let reload = view?.items.first { $0.title == "Reload Dashboard" }
        XCTAssertTrue(reload?.target === am)
    }

    func testAppMenuFireDispatchesReloadToReloadMain() {
        let windows = MockWindowManaging()
        AppContext.shared.windows = windows

        let am = AppMenuController()
        let it = itemCarrying(.reload)
        am.perform(NSSelectorFromString("fire:"), with: it)

        XCTAssertTrue(windows.log.contains("reloadMain"))
    }

    func testAppMenuFireDispatchesOpenViaShowMain() {
        let windows = MockWindowManaging()
        AppContext.shared.windows = windows

        let am = AppMenuController()
        am.perform(NSSelectorFromString("fire:"), with: itemCarrying(.open))

        XCTAssertTrue(windows.log.contains("showMain"))
    }

    func testAppMenuFireWithNilRepresentedObjectIsNoOp() {
        let windows = MockWindowManaging()
        AppContext.shared.windows = windows

        let am = AppMenuController()
        let it = NSMenuItem(title: "orphan", action: nil, keyEquivalent: "")
        am.perform(NSSelectorFromString("fire:"), with: it)

        XCTAssertEqual(windows.log.calls.count, 0)
    }

    func testAppMenuFireFromBuiltReloadItemRoutes() {
        let windows = MockWindowManaging()
        AppContext.shared.windows = windows

        let am = AppMenuController()
        let built = am.buildMainMenu()
        let reload = built.main.items.first { $0.title == "View" }?.submenu?
            .items.first { $0.title == "Reload Dashboard" }
        if let reload {
            am.perform(NSSelectorFromString("fire:"), with: reload)
        }
        XCTAssertTrue(windows.log.contains("reloadMain"))
    }

    func testProtectionRowHiddenUntilFirstPoll() {
        AppContext.shared.protectionStatus = nil
        defer { AppContext.shared.protectionStatus = nil }
        let menu = MenuBarController().buildMenu()
        XCTAssertNil(item(in: menu, containing: "Config Guard"))
    }

    func testProtectionRowProtected() {
        AppContext.shared.protectionStatus = ProtectionStatus(
            present: true, enabled: true, status: "protected",
            protectedFileCount: 12, driftOpenCount: 0, driftCriticalOpen: 0, lastEventAt: 0)
        defer { AppContext.shared.protectionStatus = nil }
        let menu = MenuBarController().buildMenu()
        let row = item(in: menu, containing: "Config Guard")
        XCTAssertNotNil(row)
        XCTAssertTrue(row?.title.contains("protected") ?? false)
        XCTAssertEqual(row?.representedObject as? AppAction, .configGuard)
    }

    func testProtectionRowTamper() {
        AppContext.shared.protectionStatus = ProtectionStatus(
            present: true, enabled: true, status: "tamper",
            protectedFileCount: 12, driftOpenCount: 1, driftCriticalOpen: 1, lastEventAt: 1)
        defer { AppContext.shared.protectionStatus = nil }
        let menu = MenuBarController().buildMenu()
        XCTAssertTrue(item(in: menu, containing: "Config Guard")?.title.contains("tamper") ?? false)
    }

    func testProtectionStatusAbsentFieldIsNeverGreen() {
        let p = ProtectionStatus()
        XCTAssertFalse(p.present)
        XCTAssertFalse(p.enabled)
        XCTAssertFalse(p.isTamper)
        XCTAssertFalse(p.badgeLabel.contains("protected"))
        XCTAssertTrue(p.badgeLabel.contains("unknown"))
    }

    func testProtectionStatusDisabledIsNotGreen() {
        let p = ProtectionStatus(present: true, enabled: false, status: "disabled")
        XCTAssertFalse(p.isTamper)
        XCTAssertFalse(p.badgeLabel.contains("protected"))
        XCTAssertTrue(p.badgeLabel.contains("off"))
    }

    func testProtectionStatusTamperByCriticalDrift() {
        let p = ProtectionStatus(
            present: true, enabled: true, status: "attention", driftCriticalOpen: 1)
        XCTAssertTrue(p.isTamper)
    }

    func testProtectionStatusAttentionIsAmberNotTamper() {
        let p = ProtectionStatus(
            present: true, enabled: true, status: "attention",
            driftOpenCount: 1, driftCriticalOpen: 0)
        XCTAssertFalse(p.isTamper)
        XCTAssertTrue(p.badgeLabel.contains("review"))
    }

    func testProtectionTamperDedupGateFiresOnCriticalRiseOnly() {
        func snap(_ critical: Int, _ eventAt: Int) -> ProtectionStatus {
            ProtectionStatus(
                present: true, enabled: true, status: "tamper",
                driftOpenCount: critical, driftCriticalOpen: critical, lastEventAt: eventAt)
        }

        var prevCritical = -1
        var fired = 0
        for s in [snap(1, 100), snap(1, 200), snap(1, 300)] where s.present {
            let prev = prevCritical
            prevCritical = s.driftCriticalOpen
            if s.isTamper, s.driftCriticalOpen > prev { fired += 1 }
        }
        XCTAssertEqual(fired, 1, "steady tamper across polls (advancing lastEventAt) must notify exactly once")

        prevCritical = -1
        fired = 0
        for s in [snap(1, 100), snap(2, 110)] where s.present {
            let prev = prevCritical
            prevCritical = s.driftCriticalOpen
            if s.isTamper, s.driftCriticalOpen > prev { fired += 1 }
        }
        XCTAssertEqual(fired, 2, "entering tamper then a new critical path must notify twice")
    }

    func testPrivacyPolicyItemIsInTrayAndHelpMenuWithPrivacyAction() throws {
        for mas in ["1", nil] {
            if let mas { setenv("MAS_BUILD", mas, 1) } else { unsetenv("MAS_BUILD") }
            defer { unsetenv("MAS_BUILD") }
            let tray = MenuBarController().buildMenu()
            let trayItem = try XCTUnwrap(item(in: tray, titled: "Privacy Policy"), "tray, MAS=\(mas ?? "0")")
            XCTAssertEqual(trayItem.representedObject as? AppAction, .privacy)
            let main = AppMenuController().buildMainMenu().main
            let help = try XCTUnwrap(item(in: main, titled: "Help")?.submenu)
            let helpItem = try XCTUnwrap(item(in: help, titled: "Privacy Policy"), "help, MAS=\(mas ?? "0")")
            XCTAssertEqual(helpItem.representedObject as? AppAction, .privacy)
        }
    }
}
