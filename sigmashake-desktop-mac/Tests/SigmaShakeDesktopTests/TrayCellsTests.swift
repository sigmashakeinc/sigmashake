import AppKit
import SsfwContract
import WebKit
import XCTest

@testable import SigmaShakeDesktop

@MainActor
final class TrayCellsTests: SSDTestCase {
    private var savedOpenURL: ((URL) -> Void)!
    private var savedOpacity: (() -> Double)!
    private var savedReduce: (() -> Bool)!
    private var opened: [URL] = []

    override func setUpWithError() throws {
        try super.setUpWithError()
        savedOpenURL = AppContext.openURL
        savedOpacity = MenuBarController.currentOpacityProvider
        savedReduce = desktopReduceTransparencyProvider
        opened = []
        AppContext.openURL = { [unowned self] url in self.opened.append(url) }
    }

    override func tearDown() {
        AppContext.openURL = savedOpenURL
        MenuBarController.currentOpacityProvider = savedOpacity
        desktopReduceTransparencyProvider = savedReduce
        AppContext.shared.pendingApprovalCount = nil
        AppContext.shared.protectionStatus = nil
        unsetenv("MAS_BUILD")
        super.tearDown()
    }

    private func flat(_ menu: NSMenu) -> [NSMenuItem] {
        menu.items.flatMap { [$0] + ($0.submenu.map(flat) ?? []) }
    }

    private func item(_ title: String, in menu: NSMenu) -> NSMenuItem? {
        flat(menu).first { $0.title == title }
    }

    private func action(_ title: String, in menu: NSMenu) -> AppAction? {
        item(title, in: menu)?.representedObject as? AppAction
    }

    private func menu(mas: Bool) -> NSMenu {
        if mas { setenv("MAS_BUILD", "1", 1) } else { unsetenv("MAS_BUILD") }
        return MenuBarController().buildMenu()
    }

    func testNoLicenseOrAccountRowExistsInAnyLane() {
        for mas in [false, true] {
            let m = menu(mas: mas)
            for retired in ["License & Subscription", "Manage Account…", "Manage Subscription…", "Delete Account…"] {
                XCTAssertNil(item(retired, in: m), "\(retired) is gone (mas=\(mas))")
            }
        }
    }

    func testDocsActionOpensTheSourceRepository() {
        AppContext.shared.dispatch(.docs)
        XCTAssertEqual(opened.map(\.absoluteString), ["https://github.com/sigmashakeinc/sigmashake"])
    }

    func testOpacityPresetsHaveTheLinuxValuesAndMarkTheActiveOne() throws {
        MenuBarController.currentOpacityProvider = { 0.65 }
        let parent = try XCTUnwrap(menu(mas: false).items.first { $0.title == "Window Opacity" })
        let rows = try XCTUnwrap(parent.submenu).items
        XCTAssertEqual(
            rows.map(\.title),
            [
                "Window opacity 100%", "Window opacity 80%", "Window opacity 65%", "Window opacity 50%",
                "Window opacity 35%",
            ])
        XCTAssertEqual(
            rows.compactMap { ($0.representedObject as? AppAction)?.windowOpacityValue }, [1.0, 0.8, 0.65, 0.5, 0.35])
        XCTAssertEqual(rows.map(\.state), [.off, .off, .on, .off, .off])
    }

    func testOpacityPresetsAreInTheMasLaneToo() {
        MenuBarController.currentOpacityProvider = { 1.0 }
        let m = menu(mas: true)
        for pct in [100, 80, 65, 50, 35] {
            XCTAssertNotNil(item("Window opacity \(pct)%", in: m), "\(pct)")
        }
        XCTAssertEqual(item("Window opacity 100%", in: m)?.state, .on)
    }

    func testEachPresetActionSetsItsOpacityAndRefreshesTheMenu() {
        let expected: [(AppAction, Double)] = [
            (.windowOpacity100, 1.0), (.windowOpacity80, 0.8), (.windowOpacity65, 0.65),
            (.windowOpacity50, 0.5), (.windowOpacity35, 0.35),
        ]
        let m = AppContextFixture.install()
        for (action, value) in expected {
            AppContext.shared.dispatch(action)
            XCTAssertEqual(m.windows.lastOpacity, value, "\(action)")
        }
        XCTAssertEqual(m.menuBar.log.calls.filter { $0 == "refresh" }.count, expected.count)
    }

    func testThePresetValueOfANonPresetActionIsNil() {
        XCTAssertNil(AppAction.open.windowOpacityValue)
        XCTAssertEqual(AppAction.windowOpacityPresets.count, 5)
    }

    func testWindowManagerSavesAPresetWhenNoDashboardIsOpen() {
        desktopReduceTransparencyProvider = { false }
        let windows = WindowManager()
        XCTAssertFalse(windows.hasMainWindow)
        windows.setMainWindowOpacity(0.8)
        XCTAssertEqual(persistedDesktopWindowOpacity(), "0.8")
        windows.setMainWindowOpacity(7)
        XCTAssertEqual(persistedDesktopWindowOpacity(), "1.0")
    }

    func testWindowManagerKeepsAnOpaqueWindowWhileReduceTransparencyIsOn() {
        desktopReduceTransparencyProvider = { true }
        let windows = WindowManager()
        windows.setMainWindowOpacity(0.35)
        XCTAssertNil(persistedDesktopWindowOpacity(), "accessibility wins: nothing is saved")
    }

    func testTheDefaultActiveOpacityFollowsTheSavedValue() {
        MenuBarController.currentOpacityProvider = savedOpacity
        persistDesktopWindowOpacity(0.5)
        XCTAssertEqual(MenuBarController.currentOpacityProvider(), 0.5)
    }

    func testNoPendingRowBeforeTheFirstPollOrAtZero() {
        AppContext.shared.pendingApprovalCount = nil
        XCTAssertNil(flat(menu(mas: false)).first { $0.title.contains("pending approval") })
        AppContext.shared.pendingApprovalCount = 0
        XCTAssertNil(flat(menu(mas: false)).first { $0.title.contains("pending approval") })
    }

    func testPendingRowShowsTheCountOfTheAttentionIcon() {
        AppContext.shared.pendingApprovalCount = 1
        XCTAssertEqual(action("1 pending approval — Open Dashboard", in: menu(mas: false)), .pendingApproval)
        AppContext.shared.pendingApprovalCount = 3
        XCTAssertEqual(action("3 pending approvals — Open Dashboard", in: menu(mas: true)), .pendingApproval)
    }

    func testPendingRowSitsAboveTheProtectionBadge() throws {
        AppContext.shared.pendingApprovalCount = 2
        AppContext.shared.protectionStatus = ProtectionStatus(
            present: true, enabled: true, status: "protected", protectedFileCount: 7, driftOpenCount: 0,
            driftCriticalOpen: 0, lastEventAt: 0)
        let titles = menu(mas: false).items.map(\.title)
        let pending = try XCTUnwrap(titles.firstIndex { $0.contains("pending approvals") })
        let guardRow = try XCTUnwrap(titles.firstIndex { $0.contains("Config Guard") })
        let open = try XCTUnwrap(titles.firstIndex { $0 == "Open Dashboard" })
        XCTAssertLessThan(pending, guardRow)
        XCTAssertLessThan(guardRow, open)
    }

    func testPendingActionOpensTheDashboard() {
        let m = AppContextFixture.install()
        AppContext.shared.dispatch(.pendingApproval)
        XCTAssertEqual(m.windows.lastShowMainPath, "")
    }

    func testTheGeneratedActionsOfTheCellsMapToTheShellActions() {
        let pairs: [(SSFWAction, AppAction)] = [
            (.pendingApproval, .pendingApproval), (.windowOpacity100, .windowOpacity100),
            (.windowOpacity80, .windowOpacity80), (.windowOpacity65, .windowOpacity65),
            (.windowOpacity50, .windowOpacity50), (.windowOpacity35, .windowOpacity35),
        ]
        for (generated, shell) in pairs {
            XCTAssertEqual(generated.appAction, shell)
            XCTAssertEqual(generated.rawValue, shell.rawValue, "the wire name and the shell name agree")
        }
        XCTAssertNil(SSFWAction.gpuAccelToggle.appAction, "GPU acceleration is a Linux setting")
    }

    func testTheRetiredAccountActionsAreNotInTheGeneratedContract() {
        for retired in ["delete-account", "account", "license"] {
            XCTAssertNil(SSFWAction(rawValue: retired), retired)
            XCTAssertFalse(SSFWAction.allCases.contains { $0.rawValue == retired }, retired)
            XCTAssertNil(AppAction(rawValue: retired), retired)
        }
    }

    func testEveryTrayRowRoundTripsThroughTheGeneratedAction() {
        AppContext.shared.pendingApprovalCount = 2
        AppContext.shared.protectionStatus = ProtectionStatus(
            present: true, enabled: true, status: "protected", protectedFileCount: 1, driftOpenCount: 0,
            driftCriticalOpen: 0, lastEventAt: 0)
        for mas in [false, true] {
            for row in flat(menu(mas: mas)) {
                guard let shell = row.representedObject as? AppAction,
                    let generated = SSFWAction(rawValue: shell.rawValue)
                else { continue }
                XCTAssertEqual(generated.appAction, shell, "\(row.title) mas=\(mas)")
            }
        }
    }

    func testDispatchGeneratedFollowsTheContractSupportOfTheCells() {
        for generated in [SSFWAction.pendingApproval, .windowOpacity50] {
            let m = AppContextFixture.install()
            unsetenv("MAS_BUILD")
            let ran = AppContext.shared.dispatchGenerated(generated, lane: .direct)
            XCTAssertEqual(ran, generated.unsupportedCode(lane: .direct) == nil, generated.rawValue)
            if ran, generated == .windowOpacity50 { XCTAssertEqual(m.windows.lastOpacity, 0.5) }
            if !ran { XCTAssertTrue(m.windows.log.calls.isEmpty, generated.rawValue) }
        }
    }

    private func menuItem(_ identifier: String?, _ title: String = "x") -> NSMenuItem {
        let item = NSMenuItem(title: title, action: nil, keyEquivalent: "")
        item.identifier = identifier.map { NSUserInterfaceItemIdentifier($0) }
        return item
    }

    private func titles(_ menu: NSMenu) -> [String] { menu.items.map { $0.isSeparatorItem ? "-" : $0.title } }

    func testThePolicyDropsInspectWhenTheInspectorIsNotAllowed() {
        XCTAssertFalse(ContextMenuPolicy.keeps(identifier: ContextMenuPolicy.inspectElement, inspectorAllowed: false))
        XCTAssertTrue(ContextMenuPolicy.keeps(identifier: ContextMenuPolicy.inspectElement, inspectorAllowed: true))
    }

    func testThePolicyDropsTheNewWindowRowsAndKeepsTheDefaultRows() {
        for id in ContextMenuPolicy.openInNewWindow {
            XCTAssertFalse(ContextMenuPolicy.keeps(identifier: id, inspectorAllowed: true), id)
        }
        for id in ["WKMenuItemIdentifierCopy", "WKMenuItemIdentifierPaste", "WKMenuItemIdentifierReload", nil] {
            XCTAssertTrue(ContextMenuPolicy.keeps(identifier: id, inspectorAllowed: false), id ?? "nil")
        }
    }

    func testFilterRemovesTheDroppedRowsAndTheSeparatorsThatRemain() {
        let menu = NSMenu()
        menu.addItem(menuItem("WKMenuItemIdentifierOpenLinkInNewWindow", "Open Link in New Window"))
        menu.addItem(.separator())
        menu.addItem(menuItem("WKMenuItemIdentifierCopy", "Copy"))
        menu.addItem(.separator())
        menu.addItem(menuItem(ContextMenuPolicy.inspectElement, "Inspect Element"))
        menu.addItem(.separator())
        menu.addItem(menuItem("WKMenuItemIdentifierReload", "Reload"))
        menu.addItem(.separator())
        menu.addItem(menuItem("WKMenuItemIdentifierOpenFrameInNewWindow", "Open Frame in New Window"))
        let removed = ContextMenuPolicy.filter(menu, inspectorAllowed: false)
        XCTAssertEqual(Set(removed).count, 3)
        XCTAssertEqual(titles(menu), ["Copy", "-", "Reload"])
    }

    func testFilterKeepsInspectWhenTheInspectorIsAllowedAndTouchesNothingElse() {
        let menu = NSMenu()
        menu.addItem(menuItem("WKMenuItemIdentifierCopy", "Copy"))
        menu.addItem(.separator())
        menu.addItem(menuItem(ContextMenuPolicy.inspectElement, "Inspect Element"))
        XCTAssertTrue(ContextMenuPolicy.filter(menu, inspectorAllowed: true).isEmpty)
        XCTAssertEqual(titles(menu), ["Copy", "-", "Inspect Element"])
    }

    func testFilterOfAMenuOfOnlyDroppedRowsLeavesAnEmptyMenu() {
        let menu = NSMenu()
        menu.addItem(menuItem("WKMenuItemIdentifierOpenImageInNewWindow"))
        menu.addItem(.separator())
        menu.addItem(menuItem("WKMenuItemIdentifierOpenMediaInNewWindow"))
        ContextMenuPolicy.filter(menu, inspectorAllowed: true)
        XCTAssertTrue(menu.items.isEmpty)
    }

    private func rightClick() throws -> NSEvent {
        try XCTUnwrap(
            NSEvent.mouseEvent(
                with: .rightMouseDown, location: .zero, modifierFlags: [], timestamp: 0, windowNumber: 0,
                context: nil, eventNumber: 0, clickCount: 1, pressure: 1))
    }

    func testTheShellWebViewFiltersTheMenuThatWebKitOpens() throws {
        let web = ShellWebView(frame: .zero, configuration: WKWebViewConfiguration())
        web.inspectorAllowed = false
        let menu = NSMenu()
        menu.addItem(menuItem("WKMenuItemIdentifierCopy", "Copy"))
        menu.addItem(menuItem(ContextMenuPolicy.inspectElement, "Inspect Element"))
        menu.addItem(menuItem("WKMenuItemIdentifierOpenLinkInNewWindow", "Open Link in New Window"))
        web.willOpenMenu(menu, with: try rightClick())
        XCTAssertEqual(titles(menu), ["Copy"])
    }

    func testTheShellWebViewKeepsInspectInTheDirectBuildOnly() throws {
        setenv(DevtoolsPolicy.envName, "1", 1)
        addTeardownBlock { unsetenv(DevtoolsPolicy.envName) }
        let web = ShellWebView(frame: .zero, configuration: WKWebViewConfiguration())
        #if MAS_BUILD
            XCTAssertFalse(web.inspectorAllowed)
        #else
            XCTAssertTrue(web.inspectorAllowed)
        #endif
        XCTAssertEqual(ShellWebView.defaultInspectorAllowed, web.inspectorAllowed)
    }

    func testEveryShellWindowHostsAShellWebView() {
        let controller = WebViewController(
            title: "t", configuration: WKWebViewConfiguration(), defaultSize: NSSize(width: 200, height: 200),
            stateKey: nil)
        XCTAssertTrue(controller.webView is ShellWebView)
    }
}
