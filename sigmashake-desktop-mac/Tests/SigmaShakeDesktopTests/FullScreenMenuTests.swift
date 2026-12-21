import AppKit
import WebKit
import XCTest

@testable import SigmaShakeDesktop

final class FullScreenMenuTests: SSDTestCase {

    private func item(in menu: NSMenu?, titled title: String) -> NSMenuItem? {
        menu?.items.first { $0.title == title }
    }

    private func item(in menu: NSMenu?, action selector: Selector) -> NSMenuItem? {
        menu?.items.first { $0.action == selector }
    }

    private func viewMenu() -> NSMenu? {
        AppMenuController().buildMainMenu().main.items.first { $0.title == "View" }?.submenu
    }

    func testViewMenuHasEnterFullScreenItemWithToggleAction() {
        let enter = item(
            in: viewMenu(),
            action: #selector(NSWindow.toggleFullScreen(_:)))
        XCTAssertNotNil(enter, "View menu must carry an item with action toggleFullScreen:")
        XCTAssertEqual(enter?.title, "Enter Full Screen")
    }

    func testEnterFullScreenItemUsesControlCommandF() {
        let enter = item(
            in: viewMenu(),
            action: #selector(NSWindow.toggleFullScreen(_:)))
        XCTAssertEqual(enter?.keyEquivalent, "f")
        XCTAssertEqual(enter?.keyEquivalentModifierMask, [.control, .command])
    }

    func testEnterFullScreenItemTargetsKeyWindow() {
        let enter = item(
            in: viewMenu(),
            action: #selector(NSWindow.toggleFullScreen(_:)))
        XCTAssertNil(enter?.target)
    }

    func testViewMenuKeepsReloadAndTheDevtoolsItemOnlyWhenThePolicyAllowsIt() {
        XCTAssertNotNil(item(in: viewMenu(), titled: "Reload Dashboard"))
        XCTAssertNil(item(in: viewMenu(), titled: "Toggle Developer Tools"))
        #if !MAS_BUILD
            setenv(DevtoolsPolicy.envName, "1", 1)
            addTeardownBlock { unsetenv(DevtoolsPolicy.envName) }
            XCTAssertNotNil(item(in: viewMenu(), titled: "Toggle Developer Tools"))
        #endif
    }

    func testWindowMenuStillHasOnlyMinimizeAndZoom() {
        let window = AppMenuController().buildMainMenu().window
        XCTAssertEqual(window.items.map { $0.title }, ["Minimize", "Zoom"])
    }

    func testWindowMenuSelectorsUnchanged() {
        let window = AppMenuController().buildMainMenu().window
        XCTAssertEqual(
            item(in: window, titled: "Minimize")?.action,
            #selector(NSWindow.performMiniaturize(_:)))
        XCTAssertEqual(
            item(in: window, titled: "Zoom")?.action,
            #selector(NSWindow.performZoom(_:)))
    }

    func testResizableWindowHasFullScreenPrimary() {
        let vc = WebViewController(
            title: "dash",
            configuration: WKWebViewConfiguration(),
            defaultSize: NSSize(width: 400, height: 300),
            stateKey: nil,
            resizable: true)
        XCTAssertTrue(vc.window?.collectionBehavior.contains(.fullScreenPrimary) ?? false)
    }

    func testNonResizableSplashLacksFullScreenPrimary() {
        let vc = WebViewController(
            title: "splash",
            configuration: WKWebViewConfiguration(),
            defaultSize: NSSize(width: 540, height: 480),
            stateKey: nil,
            resizable: false)
        XCTAssertFalse(vc.window?.collectionBehavior.contains(.fullScreenPrimary) ?? true)
    }
}
