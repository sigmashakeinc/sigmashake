import AppKit
import XCTest

@testable import SigmaShakeDesktop

final class MenuBarControllerMopTests: SSDTestCase {

    private func mopItem(in menu: NSMenu, containing needle: String) -> NSMenuItem? {
        menu.items.first { $0.title.contains(needle) }
    }

    private func mopItem(in menu: NSMenu, titled title: String) -> NSMenuItem? {
        menu.items.first { $0.title == title }
    }

    private func mopItemCarrying(_ action: AppAction) -> NSMenuItem {
        let it = NSMenuItem(title: "x", action: nil, keyEquivalent: "")
        it.representedObject = action
        return it
    }

    func testSetPendingSsgUpdateAddsRowWithVersion() {
        let mb = MenuBarController()
        mb.setPendingSsgUpdate(version: "0.29.150")
        let menu = mb.buildMenu()

        let row = mopItem(in: menu, containing: "SSG update available")
        XCTAssertNotNil(row, "an SSG self-update row must appear when set")
        XCTAssertEqual(row?.title, "SSG update available — v0.29.150")
        XCTAssertEqual(row?.representedObject as? AppAction, .updateSsg)
        XCTAssertEqual(row?.isEnabled, true)
    }

    func testSetPendingSsgUpdateEmptyVersionOmitsVTag() {
        let mb = MenuBarController()
        mb.setPendingSsgUpdate(version: "")
        let row = mopItem(in: mb.buildMenu(), containing: "SSG update available")
        XCTAssertNotNil(row)
        XCTAssertEqual(row?.title, "SSG update available")
        XCTAssertFalse(row?.title.contains("— v") ?? true)
    }

    func testSetPendingSsgUpdateNilClearsRow() {
        let mb = MenuBarController()
        mb.setPendingSsgUpdate(version: "0.29.151")
        XCTAssertNotNil(mopItem(in: mb.buildMenu(), containing: "SSG update available"))

        mb.setPendingSsgUpdate(version: nil)
        XCTAssertNil(
            mopItem(in: mb.buildMenu(), containing: "SSG update available"),
            "nil must clear the SSG self-update row")
    }

    func testNoSsgUpdateRowByDefault() {
        let mb = MenuBarController()
        XCTAssertNil(
            mopItem(in: mb.buildMenu(), containing: "SSG update available"),
            "no phantom SSG-update row before the daemon reports one")
    }

    func testSetPendingSsgUpdateSuppressedUnderMAS() {
        setenv("MAS_BUILD", "1", 1)
        defer { unsetenv("MAS_BUILD") }
        XCTAssertTrue(SsgPath.isMAS, "precondition: MAS gate is armed for this test")

        let mb = MenuBarController()
        mb.setPendingSsgUpdate(version: "0.29.150")
        XCTAssertNil(
            mopItem(in: mb.buildMenu(), containing: "SSG update available"),
            "no SSG self-update row may surface on a Mac App Store build (2.4.5(vii))")
    }

    func testBothUpdateRowsCoexistInOrder() {
        let mb = MenuBarController()
        mb.setPendingUpdate(version: "1.2.3")
        mb.setPendingSsgUpdate(version: "0.29.152")
        let titles = mb.buildMenu().items.map { $0.title }

        let shellIdx = titles.firstIndex { $0.contains("Restart to apply") }
        let engineIdx = titles.firstIndex { $0.contains("SSG update available") }
        let openIdx = titles.firstIndex { $0 == "Open Dashboard" }
        XCTAssertNotNil(shellIdx)
        XCTAssertNotNil(engineIdx)
        XCTAssertNotNil(openIdx)
        if let s = shellIdx, let e = engineIdx, let o = openIdx {
            XCTAssertLessThan(s, e, "Sparkle shell-update row precedes the SSG engine row")
            XCTAssertLessThan(e, o, "both update rows float above Open Dashboard")
        }
    }

    func testSsgUpdateRowSitsAboveConfigGuardRow() {
        AppContext.shared.protectionStatus = ProtectionStatus(
            present: true, enabled: true, status: "protected",
            protectedFileCount: 7, driftOpenCount: 0, driftCriticalOpen: 0, lastEventAt: 0)
        defer { AppContext.shared.protectionStatus = nil }

        let mb = MenuBarController()
        mb.setPendingSsgUpdate(version: "0.29.153")
        let titles = mb.buildMenu().items.map { $0.title }

        let engineIdx = titles.firstIndex { $0.contains("SSG update available") }
        let guardIdx = titles.firstIndex { $0.contains("Config Guard") }
        XCTAssertNotNil(engineIdx)
        XCTAssertNotNil(guardIdx)
        if let e = engineIdx, let g = guardIdx {
            XCTAssertLessThan(e, g, "SSG engine row precedes the Config Guard row")
        }
    }

    func testFireUpdateSsgRoutesToDashboardUpdateFlow() {
        let m = AppContextFixture.install()
        let mb = MenuBarController()
        mb.perform(NSSelectorFromString("fire:"), with: mopItemCarrying(.updateSsg))

        XCTAssertTrue(m.windows.log.contains("showMain"))
        XCTAssertEqual(m.windows.lastShowMainPath, "/?update=ssg")
    }

    func testFireConfigGuardRoutesToConfigGuardPage() {
        let m = AppContextFixture.install()
        let mb = MenuBarController()
        mb.perform(NSSelectorFromString("fire:"), with: mopItemCarrying(.configGuard))

        XCTAssertTrue(m.windows.log.contains("showMain"))
        XCTAssertEqual(m.windows.lastShowMainPath, "/config-guard")
    }

    func testFireFromBuiltSsgUpdateRowRoutes() {
        let m = AppContextFixture.install()
        let mb = MenuBarController()
        mb.setPendingSsgUpdate(version: "0.29.160")
        let row = mopItem(in: mb.buildMenu(), containing: "SSG update available")
        XCTAssertNotNil(row)
        if let row {
            mb.perform(NSSelectorFromString("fire:"), with: row)
        }
        XCTAssertEqual(m.windows.lastShowMainPath, "/?update=ssg")
    }

    func testFireFromBuiltConfigGuardRowRoutes() {
        let m = AppContextFixture.install()
        AppContext.shared.protectionStatus = ProtectionStatus(
            present: true, enabled: true, status: "protected", protectedFileCount: 3)
        defer { AppContext.shared.protectionStatus = nil }

        let mb = MenuBarController()
        let row = mopItem(in: mb.buildMenu(), containing: "Config Guard")
        XCTAssertNotNil(row)
        if let row {
            mb.perform(NSSelectorFromString("fire:"), with: row)
        }
        XCTAssertEqual(m.windows.lastShowMainPath, "/config-guard")
    }

    func testInstallWiresStatusItemMenuAndButton() {
        AppContext.shared.protectionStatus = nil
        let mb = MenuBarController()
        mb.install()
        defer { mb.remove() }

        guard let menu = currentMenu(of: mb) else {
            return
        }
        XCTAssertFalse(menu.autoenablesItems)
        XCTAssertNotNil(mopItem(in: menu, titled: "Open Dashboard"))
        XCTAssertNotNil(mopItem(in: menu, titled: "Quit"))

        if let button = statusButton(of: mb) {
            XCTAssertNotNil(button.image, "status button must carry an icon")
            XCTAssertEqual(button.toolTip, "SigmaShake Desktop")
        }
    }

    func testInstallIsSafeWithNoPendingState() {
        AppContextFixture.clear()
        AppContext.shared.protectionStatus = nil
        let mb = MenuBarController()
        mb.install()
        defer { mb.remove() }

        if let menu = currentMenu(of: mb) {
            XCTAssertNil(mopItem(in: menu, containing: "Restart to apply"))
            XCTAssertNil(mopItem(in: menu, containing: "SSG update available"))
            XCTAssertNil(mopItem(in: menu, containing: "Config Guard"))
            XCTAssertNotNil(mopItem(in: menu, titled: "Open Dashboard"))
        }
    }

    func testRefreshBeforeInstallIsNoOp() {
        let mb = MenuBarController()
        mb.refresh()
        XCTAssertNil(currentMenu(of: mb), "refresh before install leaves no status item")
    }

    func testRefreshRebuildsMenuAfterPendingUpdateSet() {
        let mb = MenuBarController()
        mb.install()
        defer { mb.remove() }
        if let menu = currentMenu(of: mb) {
            XCTAssertNil(mopItem(in: menu, containing: "Restart to apply"))
        }

        mb.setPendingUpdate(version: "4.5.6")
        if let menu = currentMenu(of: mb) {
            let row = mopItem(in: menu, containing: "Restart to apply")
            XCTAssertNotNil(row, "refresh() must rebuild the menu with the update row")
            XCTAssertTrue(row?.title.contains("4.5.6") ?? false)
        }
        if let button = statusButton(of: mb) {
            XCTAssertEqual(button.toolTip, "Update ready v4.5.6 — Restart to apply")
        }
    }

    func testRefreshClearsUpdateTooltipWhenPendingCleared() {
        let mb = MenuBarController()
        mb.install()
        defer { mb.remove() }

        mb.setPendingUpdate(version: "7.0.0")
        if let button = statusButton(of: mb) {
            XCTAssertEqual(button.toolTip, "Update ready v7.0.0 — Restart to apply")
        }
        mb.setPendingUpdate(version: nil)
        if let button = statusButton(of: mb) {
            XCTAssertEqual(button.toolTip, "SigmaShake Desktop")
        }
        if let menu = currentMenu(of: mb) {
            XCTAssertNil(mopItem(in: menu, containing: "Restart to apply"))
        }
    }

    func testRefreshProtectedSetsCalmTooltip() {
        AppContext.shared.protectionStatus = ProtectionStatus(
            present: true, enabled: true, status: "protected",
            protectedFileCount: 9, driftOpenCount: 0, driftCriticalOpen: 0, lastEventAt: 0)
        defer { AppContext.shared.protectionStatus = nil }

        let mb = MenuBarController()
        mb.install()
        defer { mb.remove() }
        mb.refresh()

        if let button = statusButton(of: mb) {
            XCTAssertEqual(button.toolTip, "Config Guard: protected")
            XCTAssertNil(button.contentTintColor)
        }
    }

    func testRefreshTamperSetsAlertTooltipAndRedTint() {
        AppContext.shared.protectionStatus = ProtectionStatus(
            present: true, enabled: true, status: "tamper",
            protectedFileCount: 9, driftOpenCount: 1, driftCriticalOpen: 1, lastEventAt: 99)
        defer { AppContext.shared.protectionStatus = nil }

        let mb = MenuBarController()
        mb.install()
        defer { mb.remove() }
        mb.refresh()

        if let button = statusButton(of: mb) {
            XCTAssertEqual(button.toolTip, "Config Guard: AI-agent config tamper detected")
            XCTAssertEqual(button.contentTintColor, NSColor.systemRed)
            XCTAssertNotNil(button.image)
        }
    }

    func testRefreshAttentionSetsReviewTooltip() {
        AppContext.shared.protectionStatus = ProtectionStatus(
            present: true, enabled: true, status: "attention",
            protectedFileCount: 5, driftOpenCount: 2, driftCriticalOpen: 0, lastEventAt: 7)
        defer { AppContext.shared.protectionStatus = nil }

        let mb = MenuBarController()
        mb.install()
        defer { mb.remove() }
        mb.refresh()

        if let button = statusButton(of: mb) {
            XCTAssertEqual(button.toolTip, "Config Guard: protected config changed - review")
            XCTAssertNil(button.contentTintColor)
        }
    }

    func testRefreshDisabledSetsOffTooltip() {
        AppContext.shared.protectionStatus = ProtectionStatus(
            present: true, enabled: false, status: "disabled")
        defer { AppContext.shared.protectionStatus = nil }

        let mb = MenuBarController()
        mb.install()
        defer { mb.remove() }
        mb.refresh()

        if let button = statusButton(of: mb) {
            XCTAssertEqual(button.toolTip, "Config Guard: off")
            XCTAssertNil(button.contentTintColor)
        }
    }

    func testUpdateTooltipWinsOverProtectionWhenBothPending() {
        AppContext.shared.protectionStatus = ProtectionStatus(
            present: true, enabled: true, status: "tamper",
            protectedFileCount: 9, driftOpenCount: 1, driftCriticalOpen: 1, lastEventAt: 5)
        defer { AppContext.shared.protectionStatus = nil }

        let mb = MenuBarController()
        mb.install()
        defer { mb.remove() }
        mb.setPendingUpdate(version: "8.8.8")

        if let button = statusButton(of: mb) {
            XCTAssertEqual(button.toolTip, "Update ready v8.8.8 — Restart to apply")
            XCTAssertEqual(button.contentTintColor, NSColor.systemRed)
        }
    }

    func testRemoveBeforeInstallIsNoOp() {
        let mb = MenuBarController()
        mb.remove()
        XCTAssertNil(currentMenu(of: mb))
    }

    func testRemoveClearsStatusItemAndIsIdempotent() {
        let mb = MenuBarController()
        mb.install()
        mb.remove()
        XCTAssertNil(currentMenu(of: mb), "remove() must nil the status item")
        mb.remove()
        XCTAssertNil(currentMenu(of: mb))
    }

    func testReinstallAfterRemoveRebuildsStatusItem() {
        let mb = MenuBarController()
        mb.install()
        mb.remove()
        XCTAssertNil(currentMenu(of: mb))
        mb.install()
        defer { mb.remove() }
        if let menu = currentMenu(of: mb) {
            XCTAssertNotNil(mopItem(in: menu, titled: "Open Dashboard"))
        }
    }

    private func currentStatusItem(of mb: MenuBarController) -> NSStatusItem? {
        Mirror(reflecting: mb).children.first { $0.label == "statusItem" }?
            .value as? NSStatusItem
    }

    private func currentMenu(of mb: MenuBarController) -> NSMenu? {
        currentStatusItem(of: mb)?.menu
    }

    private func statusButton(of mb: MenuBarController) -> NSStatusBarButton? {
        currentStatusItem(of: mb)?.button
    }
}
