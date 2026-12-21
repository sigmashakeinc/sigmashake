import AppKit
import Foundation
import WebKit
import XCTest

@testable import SigmaShakeDesktop

final class WindowManagerAndWebViewTests: SSDTestCase {

    private func overrideResources(_ value: String?) -> () -> Void {
        let saved = ProcessInfo.processInfo.environment["SSD_RESOURCES"]
        if let value { setenv("SSD_RESOURCES", value, 1) } else { unsetenv("SSD_RESOURCES") }
        return {
            if let saved { setenv("SSD_RESOURCES", saved, 1) } else { unsetenv("SSD_RESOURCES") }
        }
    }

    private func pointResourcesAtEmptyDir() -> () -> Void {
        let dir = sandbox.path("empty-resources")
        try? FileManager.default.createDirectory(atPath: dir, withIntermediateDirectories: true)
        return overrideResources(dir)
    }

    private func packageResourcesDir() -> String? {
        let here = URL(fileURLWithPath: #filePath)
        let pkg =
            here
            .deletingLastPathComponent()
            .deletingLastPathComponent()
            .deletingLastPathComponent()
            .appendingPathComponent("Resources", isDirectory: true)
        let views = pkg.appendingPathComponent("views/setup/index.html")
        return FileManager.default.fileExists(atPath: views.path) ? pkg.path : nil
    }

    func testInitInstallsCloseWizardObserverWithoutCrash() {
        let wm = WindowManager()
        _ = wm
        NotificationCenter.default.post(name: .ssgCloseWizard, object: nil)
        let exp = expectation(description: "drain")
        DispatchQueue.main.async { exp.fulfill() }
        wait(for: [exp], timeout: 2.0)
        XCTAssertFalse(wm.hasMainWindow)
    }

    func testShowSetupAssetsNotFoundDoesNotCrash() {
        let restore = pointResourcesAtEmptyDir()
        defer { restore() }
        let mocks = AppContextFixture.install()

        let wm = WindowManager()
        wm.showSetup()

        XCTAssertEqual(mocks.webBridge.log.count("attach"), 0)
        XCTAssertTrue(mocks.webBridge.log.contains("configuration"))
    }

    func testShowSetupIdempotentRaisesExistingWindow() {
        let restore = pointResourcesAtEmptyDir()
        defer { restore() }
        AppContextFixture.install()

        let wm = WindowManager()
        wm.showSetup()
        wm.showSetup()
        XCTAssertFalse(wm.hasMainWindow)
    }

    func testShowSetupWithoutWebBridgeUsesBareConfiguration() {
        let restore = pointResourcesAtEmptyDir()
        defer { restore() }
        AppContext.shared.webBridge = nil
        let wm = WindowManager()
        wm.showSetup()
        XCTAssertFalse(wm.hasMainWindow)
    }

    func testShowSetupAssetsFoundLoadsAndAttaches() throws {
        let pkg = try XCTUnwrap(packageResourcesDir(), "package Resources/views not present")
        let restore = overrideResources(pkg)
        defer { restore() }
        let mocks = AppContextFixture.install()

        let wm = WindowManager()
        wm.showSetup()

        XCTAssertTrue(mocks.webBridge.log.contains("attach"))
        XCTAssertTrue(mocks.webBridge.log.contains("configuration"))
    }

    func testEmitSetupStatusCachesAndPushes() {
        let mocks = AppContextFixture.install()
        let wm = WindowManager()

        wm.emitSetupStatus(.ready)

        let cached = AppContext.shared.lastSetupStatus
        XCTAssertEqual(cached?["status"] as? String, "ready")
        XCTAssertTrue(mocks.webBridge.log.contains("push"))
        let push = mocks.webBridge.pushes.last
        XCTAssertEqual(push?.view, "setup")
        XCTAssertEqual(push?.message, "setupStatus")
        XCTAssertEqual(push?.payload["status"] as? String, "ready")
    }

    func testEmitSetupStatusErrorVariantSerializes() {
        let mocks = AppContextFixture.install()
        let wm = WindowManager()

        wm.emitSetupStatus(.error(stage: .daemonFailed, message: "boom"))

        XCTAssertEqual(AppContext.shared.lastSetupStatus?["status"] as? String, "error")
        XCTAssertEqual(AppContext.shared.lastSetupStatus?["message"] as? String, "boom")
        let push = mocks.webBridge.pushes.last
        XCTAssertEqual(push?.payload["stage"] as? String, "daemon-failed")
    }

    func testEmitSetupStatusWithoutBridgeStillCaches() {
        AppContext.shared.webBridge = nil
        let wm = WindowManager()
        wm.emitSetupStatus(.startingDaemon)
        XCTAssertEqual(AppContext.shared.lastSetupStatus?["status"] as? String, "starting-daemon")
    }

    func testCloseSetupWithNoWindowEarlyReturns() {
        let wm = WindowManager()
        wm.closeSetup()
        XCTAssertFalse(wm.hasMainWindow)
    }

    func testCloseSetupClosesOpenWindow() {
        let restore = pointResourcesAtEmptyDir()
        defer { restore() }
        AppContextFixture.install()
        let wm = WindowManager()
        wm.showSetup()
        wm.closeSetup()
        wm.closeSetup()
        XCTAssertFalse(wm.hasMainWindow)
    }

    func testShowWizardAssetsNotFoundDoesNotCrash() {
        let restore = pointResourcesAtEmptyDir()
        defer { restore() }
        let mocks = AppContextFixture.install()
        let wm = WindowManager()
        wm.showWizard()
        XCTAssertEqual(mocks.webBridge.log.count("attach"), 0)
        XCTAssertTrue(mocks.webBridge.log.contains("configuration"))
    }

    func testShowWizardAssetsFoundLoadsAndAttaches() throws {
        let pkg = try XCTUnwrap(packageResourcesDir())
        let restore = overrideResources(pkg)
        defer { restore() }
        let mocks = AppContextFixture.install()
        let wm = WindowManager()
        wm.showWizard()
        XCTAssertTrue(mocks.webBridge.log.contains("attach"))
    }

    func testShowWizardIdempotentRaisesExisting() {
        let restore = pointResourcesAtEmptyDir()
        defer { restore() }
        AppContextFixture.install()
        let wm = WindowManager()
        wm.showWizard()
        wm.showWizard()
        XCTAssertFalse(wm.hasMainWindow)
    }

    func testCloseWizardWithNoWindowEarlyReturns() {
        let wm = WindowManager()
        wm.closeWizard()
        XCTAssertFalse(wm.hasMainWindow)
    }

    func testCloseWizardClosesOpenWindow() {
        let restore = pointResourcesAtEmptyDir()
        defer { restore() }
        AppContextFixture.install()
        let wm = WindowManager()
        wm.showWizard()
        wm.closeWizard()
        wm.closeWizard()
        XCTAssertFalse(wm.hasMainWindow)
    }

    func testCloseWizardNotificationClosesWindow() {
        let restore = pointResourcesAtEmptyDir()
        defer { restore() }
        AppContextFixture.install()
        let wm = WindowManager()
        wm.showWizard()

        NotificationCenter.default.post(name: .ssgCloseWizard, object: nil)
        let exp = expectation(description: "deliver")
        DispatchQueue.main.async { exp.fulfill() }
        wait(for: [exp], timeout: 2.0)

        wm.showWizard()
        XCTAssertFalse(wm.hasMainWindow)
    }

    func testShowMainNoPortEarlyReturns() {
        AppContext.shared.supervisor = nil
        let wm = WindowManager()
        wm.showMain(path: "")
        XCTAssertFalse(wm.hasMainWindow)
    }

    func testReloadMainNoPortEarlyReturns() {
        AppContext.shared.supervisor = nil
        let wm = WindowManager()
        wm.reloadMain()
        XCTAssertFalse(wm.hasMainWindow)
    }

    func testShowMainCreatesWindowWhenPortPresent() {
        let sup = MockSupervisor()
        sup.handles = DaemonHandles(dashboardPort: 8765, adopted: false, daemonPID: 1, servePID: 2)
        AppContext.shared.supervisor = sup
        sandbox.writeDashboardToken("tok-123")

        let wm = WindowManager()
        XCTAssertFalse(wm.hasMainWindow)
        wm.showMain(path: "")
        XCTAssertTrue(wm.hasMainWindow)
    }

    func testShowMainFocusOnEmptyPathSecondCall() {
        let sup = MockSupervisor()
        sup.handles = DaemonHandles(dashboardPort: 8765, adopted: false, daemonPID: 1, servePID: 2)
        AppContext.shared.supervisor = sup
        sandbox.writeDashboardToken("tok-abc")

        let wm = WindowManager()
        wm.showMain(path: "")
        wm.showMain(path: "")
        XCTAssertTrue(wm.hasMainWindow)
    }

    func testShowMainNavigateOnNonEmptyPath() {
        let sup = MockSupervisor()
        sup.handles = DaemonHandles(dashboardPort: 8765, adopted: false, daemonPID: 9, servePID: 10)
        AppContext.shared.supervisor = sup
        sandbox.writeDashboardToken("nav-tok")

        let wm = WindowManager()
        wm.showMain(path: "")
        XCTAssertTrue(wm.hasMainWindow)
        wm.showMain(path: "/plugins")
        XCTAssertTrue(wm.hasMainWindow)
    }

    func testShowMainCreateWithNonEmptyPathTokenizesURL() {
        let sup = MockSupervisor()
        sup.handles = DaemonHandles(dashboardPort: 8765, adopted: false, daemonPID: nil, servePID: nil)
        AppContext.shared.supervisor = sup
        sandbox.writeDashboardToken("create-tok")

        let wm = WindowManager()
        wm.showMain(path: "/support")
        XCTAssertTrue(wm.hasMainWindow)
    }

    func testShowMainCreateWithoutTokenFile() {
        let sup = MockSupervisor()
        sup.handles = DaemonHandles(dashboardPort: 8765, adopted: false, daemonPID: 1, servePID: 2)
        AppContext.shared.supervisor = sup

        let wm = WindowManager()
        wm.showMain(path: "")
        XCTAssertTrue(wm.hasMainWindow)
    }

    func testShowMainLegacyPlainTokenFile() {
        let sup = MockSupervisor()
        sup.handles = DaemonHandles(dashboardPort: 8765, adopted: false, daemonPID: 1, servePID: 2)
        AppContext.shared.supervisor = sup
        sandbox.writeDashboardToken("plain-uuid-token", legacyPlain: true)

        let wm = WindowManager()
        wm.showMain(path: "")
        XCTAssertTrue(wm.hasMainWindow)
    }

    func testReloadMainOpensFreshWhenNoWindow() {
        let sup = MockSupervisor()
        sup.handles = DaemonHandles(dashboardPort: 8765, adopted: false, daemonPID: 1, servePID: 2)
        AppContext.shared.supervisor = sup
        sandbox.writeDashboardToken("reload-tok")

        let wm = WindowManager()
        XCTAssertFalse(wm.hasMainWindow)
        wm.reloadMain()
        XCTAssertTrue(wm.hasMainWindow)
    }

    func testReloadMainReloadsExistingWindow() {
        let sup = MockSupervisor()
        sup.handles = DaemonHandles(dashboardPort: 8765, adopted: false, daemonPID: 1, servePID: 2)
        AppContext.shared.supervisor = sup
        sandbox.writeDashboardToken("reload-existing")

        let wm = WindowManager()
        wm.showMain(path: "")
        XCTAssertTrue(wm.hasMainWindow)
        wm.reloadMain()
        XCTAssertTrue(wm.hasMainWindow)
    }

    func testWebViewControllerConstructsWithWindow() {
        let vc = WebViewController(
            title: "t",
            configuration: WKWebViewConfiguration(),
            defaultSize: NSSize(width: 400, height: 300),
            stateKey: nil,
            resizable: true
        )
        XCTAssertNotNil(vc.window)
        XCTAssertEqual(vc.window?.title, "t")
        XCTAssertTrue(vc.window?.styleMask.contains(.resizable) ?? false)
        XCTAssertNotNil(vc.webView)
    }

    func testWebViewControllerNonResizableOmitsResizableMask() {
        let vc = WebViewController(
            title: "splash",
            configuration: WKWebViewConfiguration(),
            defaultSize: NSSize(width: 540, height: 480),
            stateKey: nil,
            resizable: false
        )
        XCTAssertFalse(vc.window?.styleMask.contains(.resizable) ?? true)
        XCTAssertNotNil(vc.window)
    }

    func testWebViewControllerShowAndFocusIsSeamedNoOp() {
        let vc = WebViewController(
            title: "t",
            configuration: WKWebViewConfiguration(),
            defaultSize: NSSize(width: 400, height: 300),
            stateKey: nil,
            resizable: true
        )
        vc.showAndFocus()
        XCTAssertNotNil(vc.window)
    }

    func testWebViewControllerRestoresPersistedFrame() throws {
        let target = NSRect(x: 120, y: 140, width: 820, height: 620)
        WindowState.save("main", frame: target)
        waitForWindowState(key: "main", expected: target)

        let vc = WebViewController(
            title: "dash",
            configuration: WKWebViewConfiguration(),
            defaultSize: NSSize(width: 1280, height: 800),
            stateKey: "main",
            resizable: true
        )
        let frame = try XCTUnwrap(vc.window).frame
        XCTAssertEqual(frame.origin.x, target.origin.x, accuracy: 1.0)
        XCTAssertEqual(frame.origin.y, target.origin.y, accuracy: 1.0)
        XCTAssertEqual(frame.size.width, target.size.width, accuracy: 1.0)
        XCTAssertEqual(frame.size.height, target.size.height, accuracy: 1.0)
    }

    func testWebViewControllerNoStoredFrameCentersInstead() {
        let vc = WebViewController(
            title: "fresh",
            configuration: WKWebViewConfiguration(),
            defaultSize: NSSize(width: 600, height: 500),
            stateKey: "fresh-unique-key",
            resizable: true
        )
        let frame = vc.window!.frame
        XCTAssertEqual(frame.size.width, 600, accuracy: 1.0)
        XCTAssertGreaterThanOrEqual(frame.size.height, 500)
        XCTAssertLessThan(frame.size.height, 545)
    }

    func testWindowDidResizePersistsFrame() {
        let key = "resize-key-\(UUID().uuidString.prefix(6))"
        let vc = WebViewController(
            title: "r",
            configuration: WKWebViewConfiguration(),
            defaultSize: NSSize(width: 700, height: 600),
            stateKey: String(key),
            resizable: true
        )
        let newFrame = NSRect(x: 50, y: 60, width: 760, height: 640)
        vc.window?.setFrame(newFrame, display: false)
        vc.windowDidResize(Notification(name: NSWindow.didResizeNotification))
        waitForWindowState(key: String(key), expected: newFrame)
    }

    func testWindowDidMovePersistsFrame() {
        let key = "move-key-\(UUID().uuidString.prefix(6))"
        let vc = WebViewController(
            title: "m",
            configuration: WKWebViewConfiguration(),
            defaultSize: NSSize(width: 700, height: 600),
            stateKey: String(key),
            resizable: true
        )
        let moved = NSRect(x: 200, y: 220, width: 700, height: 600)
        vc.window?.setFrame(moved, display: false)
        vc.windowDidMove(Notification(name: NSWindow.didMoveNotification))
        waitForWindowState(key: String(key), expected: moved)
    }

    func testWindowDidEndLiveResizePersistsFrame() {
        let key = "endresize-key-\(UUID().uuidString.prefix(6))"
        let vc = WebViewController(
            title: "e",
            configuration: WKWebViewConfiguration(),
            defaultSize: NSSize(width: 700, height: 600),
            stateKey: String(key),
            resizable: true
        )
        let f = NSRect(x: 10, y: 12, width: 780, height: 660)
        vc.window?.setFrame(f, display: false)
        vc.windowDidEndLiveResize(Notification(name: NSWindow.didEndLiveResizeNotification))
        waitForWindowState(key: String(key), expected: f)
    }

    func testPersistFrameNoStateKeyIsNoOp() {
        let vc = WebViewController(
            title: "nokey",
            configuration: WKWebViewConfiguration(),
            defaultSize: NSSize(width: 400, height: 300),
            stateKey: nil,
            resizable: true
        )
        vc.window?.setFrame(NSRect(x: 5, y: 5, width: 450, height: 350), display: false)
        vc.windowDidResize(Notification(name: NSWindow.didResizeNotification))
        XCTAssertNotNil(vc.window)
    }

    func testWindowWillCloseFiresOnCloseAndPersists() {
        let key = "close-key-\(UUID().uuidString.prefix(6))"
        let vc = WebViewController(
            title: "c",
            configuration: WKWebViewConfiguration(),
            defaultSize: NSSize(width: 700, height: 600),
            stateKey: String(key),
            resizable: true
        )
        let closeFrame = NSRect(x: 33, y: 44, width: 720, height: 610)
        vc.window?.setFrame(closeFrame, display: false)

        var onCloseRan = false
        vc.onClose = { onCloseRan = true }
        vc.windowWillClose(Notification(name: NSWindow.willCloseNotification))

        XCTAssertTrue(onCloseRan, "windowWillClose must invoke onClose")
        waitForWindowState(key: String(key), expected: closeFrame)
    }

    func testWindowWillCloseWithNilOnCloseDoesNotCrash() {
        let vc = WebViewController(
            title: "c2",
            configuration: WKWebViewConfiguration(),
            defaultSize: NSSize(width: 400, height: 300),
            stateKey: nil,
            resizable: true
        )
        vc.onClose = nil
        vc.windowWillClose(Notification(name: NSWindow.willCloseNotification))
        XCTAssertNotNil(vc.window)
    }

    func testToggleDevtoolsNotificationDoesNotCrash() {
        let vc = WebViewController(
            title: "dt",
            configuration: WKWebViewConfiguration(),
            defaultSize: NSSize(width: 400, height: 300),
            stateKey: nil,
            resizable: true
        )
        _ = vc
        NotificationCenter.default.post(name: .ssgToggleDevtools, object: nil)
        let exp = expectation(description: "devtools")
        DispatchQueue.main.async { exp.fulfill() }
        wait(for: [exp], timeout: 2.0)
        XCTAssertNotNil(vc.window)
    }

    func testDeveloperExtrasPreferenceFlippedOnConfiguration() {
        setenv(DevtoolsPolicy.envName, "1", 1)
        addTeardownBlock { unsetenv(DevtoolsPolicy.envName) }
        let config = WKWebViewConfiguration()
        let vc = WebViewController(
            title: "x",
            configuration: config,
            defaultSize: NSSize(width: 400, height: 300),
            stateKey: nil,
            resizable: true
        )
        _ = vc
        let flag = config.preferences.value(forKey: "developerExtrasEnabled") as? Bool
        XCTAssertEqual(flag, true)
    }

    func testDefaultWindowOpacityIs065() {
        XCTAssertEqual(DefaultWindowOpacity, 0.65, accuracy: 0.000_001)
    }

    func testParseDesktopWindowOpacityAcceptsFiniteUnitInterval() {
        XCTAssertEqual(parseDesktopWindowOpacity("0"), 0.0)
        XCTAssertEqual(parseDesktopWindowOpacity("1"), 1.0)
        XCTAssertEqual(parseDesktopWindowOpacity("0.5"), 0.5)
        XCTAssertEqual(parseDesktopWindowOpacity(" 0.8 "), 0.8)
        XCTAssertEqual(parseDesktopWindowOpacity("0.65"), 0.65)
    }

    func testParseDesktopWindowOpacityRejectsInvalid() {
        XCTAssertNil(parseDesktopWindowOpacity(nil))
        XCTAssertNil(parseDesktopWindowOpacity(""))
        XCTAssertNil(parseDesktopWindowOpacity("   "))
        XCTAssertNil(parseDesktopWindowOpacity("nope"))
        XCTAssertNil(parseDesktopWindowOpacity("1.5"))
        XCTAssertNil(parseDesktopWindowOpacity("-0.1"))
        XCTAssertNil(parseDesktopWindowOpacity("NaN"))
        XCTAssertNil(parseDesktopWindowOpacity("Inf"))
        XCTAssertNil(parseDesktopWindowOpacity("-Inf"))
    }

    func testDesktopTransparencyEnabledMatchesLinux() {
        XCTAssertTrue(desktopTransparencyEnabled("1"))
        XCTAssertTrue(desktopTransparencyEnabled("true"))
        XCTAssertTrue(desktopTransparencyEnabled("TRUE"))
        XCTAssertTrue(desktopTransparencyEnabled(" True "))
        XCTAssertFalse(desktopTransparencyEnabled(nil))
        XCTAssertFalse(desktopTransparencyEnabled(""))
        XCTAssertFalse(desktopTransparencyEnabled("0"))
        XCTAssertFalse(desktopTransparencyEnabled("yes"))
        XCTAssertFalse(desktopTransparencyEnabled("false"))
    }

    func testDesktopTransparencyDisabledIsExplicitOptOut() {
        XCTAssertTrue(desktopTransparencyDisabled("0"))
        XCTAssertTrue(desktopTransparencyDisabled("false"))
        XCTAssertTrue(desktopTransparencyDisabled("FALSE"))
        XCTAssertTrue(desktopTransparencyDisabled(" False "))
        XCTAssertFalse(desktopTransparencyDisabled(nil))
        XCTAssertFalse(desktopTransparencyDisabled(""))
        XCTAssertFalse(desktopTransparencyDisabled("1"))
        XCTAssertFalse(desktopTransparencyDisabled("true"))
        XCTAssertFalse(desktopTransparencyDisabled("no"))
    }

    func testResolveDesktopWindowOpacityDefaultIsTranslucentGlassOn() {
        let got = resolveDesktopWindowOpacity(getenv: { _ in nil }, persisted: nil)
        XCTAssertEqual(got.opacity, DefaultWindowOpacity, accuracy: 0.000_001)
        XCTAssertTrue(got.translucent)
    }

    func testResolveDesktopWindowOpacityExplicitTransparentZeroForcesOpaque() {
        let got = resolveDesktopWindowOpacity(
            getenv: { $0 == "SIGMASHAKE_DESKTOP_TRANSPARENT" ? "0" : nil },
            persisted: nil)
        XCTAssertEqual(got.opacity, 1.0, accuracy: 0.000_001)
        XCTAssertFalse(got.translucent)
    }

    func testResolveDesktopWindowOpacityReduceTransparencyForcesOpaque() {
        let got = resolveDesktopWindowOpacity(
            getenv: { $0 == "SIGMASHAKE_DESKTOP_OPACITY" ? "0.3" : nil },
            persisted: nil,
            reduceTransparency: true)
        XCTAssertEqual(got.opacity, 1.0, accuracy: 0.000_001)
        XCTAssertFalse(got.translucent)
    }

    func testResolveDesktopWindowOpacityPrefOneForcesOpaque() {
        let got = resolveDesktopWindowOpacity(getenv: { _ in nil }, persisted: "1")
        XCTAssertEqual(got.opacity, 1.0, accuracy: 0.000_001)
        XCTAssertFalse(got.translucent)
    }

    func testResolveDesktopWindowOpacityEnvOverrideRespected() {
        let got = resolveDesktopWindowOpacity(
            getenv: { $0 == "SIGMASHAKE_DESKTOP_OPACITY" ? "0.3" : nil },
            persisted: "0.8")
        XCTAssertEqual(got.opacity, 0.3, accuracy: 0.000_001)
        XCTAssertTrue(got.translucent)
    }

    func testResolveDesktopWindowOpacityPrecedence() {
        func env(_ opacity: String, _ transparent: String) -> (String) -> String? {
            { key in
                switch key {
                case "SIGMASHAKE_DESKTOP_OPACITY": return opacity.isEmpty ? nil : opacity
                case "SIGMASHAKE_DESKTOP_TRANSPARENT": return transparent.isEmpty ? nil : transparent
                default: return nil
                }
            }
        }

        let cases: [(String, String, String, String?, Bool, Double, Bool)] = [
            ("reduce_transparency_wins_over_everything", "0.5", "1", "0.2", true, 1.0, false),
            ("explicit_transparent_zero_forces_opaque", "", "0", nil, false, 1.0, false),
            ("explicit_transparent_false_forces_opaque", "", "false", nil, false, 1.0, false),
            ("default_is_translucent_065", "", "", nil, false, DefaultWindowOpacity, true),
            ("env_opacity_override_respected", "0.3", "", nil, false, 0.3, true),
            ("env_opacity_one_is_opaque", "1", "", nil, false, 1.0, false),
            ("env_opacity_zero_is_translucent", "0", "", nil, false, 0.0, true),
            ("env_whitespace_trimmed", " 0.8 ", "", nil, false, 0.8, true),
            ("pref_used_when_no_env", "", "", "0.4", false, 0.4, true),
            ("pref_one_forces_opaque", "", "", "1", false, 1.0, false),
            ("invalid_env_falls_to_pref", "nope", "", "0.35", false, 0.35, true),
            ("out_of_range_env_falls_to_pref", "1.5", "", "0.5", false, 0.5, true),
            ("invalid_pref_falls_to_default_glass", "", "", "abc", false, DefaultWindowOpacity, true),
            ("nan_env_falls_to_default", "NaN", "", nil, false, DefaultWindowOpacity, true),
            ("transparent_one_is_noop_default_still_glass", "", "1", nil, false, DefaultWindowOpacity, true),
        ]

        for c in cases {
            let (name, opacityEnv, transparent, persisted, reduceTransparency, wantOp, wantTrans) = c
            let got = resolveDesktopWindowOpacity(
                getenv: env(opacityEnv, transparent),
                persisted: persisted,
                reduceTransparency: reduceTransparency)
            XCTAssertEqual(
                got.opacity, wantOp, accuracy: 0.000_001,
                "\(name): opacity")
            XCTAssertEqual(got.translucent, wantTrans, "\(name): translucent")
        }
    }

    func testPersistedDesktopWindowOpacityReadsPrefsJSON() {
        sandbox.write("desktop-prefs.json", #"{"autostart":false,"windowOpacity":"0.35"}"#)
        XCTAssertEqual(persistedDesktopWindowOpacity(), "0.35")

        sandbox.write("desktop-prefs.json", #"{"autostart":true}"#)
        XCTAssertNil(persistedDesktopWindowOpacity())

        sandbox.write("desktop-prefs.json", "not-json")
        XCTAssertNil(persistedDesktopWindowOpacity())
    }

    func testPersistDesktopWindowOpacityWritesAndPreservesOtherKeys() {
        sandbox.write("desktop-prefs.json", #"{"autostart":true}"#)
        persistDesktopWindowOpacity(0.42)
        XCTAssertEqual(persistedDesktopWindowOpacity(), "0.42")

        let data = try! Data(contentsOf: URL(fileURLWithPath: sandbox.path("desktop-prefs.json")))
        let obj = try! JSONSerialization.jsonObject(with: data) as! [String: Any]
        XCTAssertEqual(obj["autostart"] as? Bool, true)
        XCTAssertEqual(obj["windowOpacity"] as? String, "0.42")
    }

    func testPersistDesktopWindowOpacityCreatesFileWhenMissing() {
        persistDesktopWindowOpacity(1.0)
        XCTAssertEqual(persistedDesktopWindowOpacity(), "1.0")
    }

    func testDesktopGlassControllerClampOpacityMatchesLinuxWinopts() {
        XCTAssertEqual(DesktopGlassController.clampOpacity(0.5), 0.5, accuracy: 0.000_001)
        XCTAssertEqual(DesktopGlassController.clampOpacity(0), 0, accuracy: 0.000_001)
        XCTAssertEqual(DesktopGlassController.clampOpacity(1), 1, accuracy: 0.000_001)
        XCTAssertEqual(DesktopGlassController.clampOpacity(-0.3), 0, accuracy: 0.000_001)
        XCTAssertEqual(DesktopGlassController.clampOpacity(1.7), 1, accuracy: 0.000_001)
        XCTAssertEqual(DesktopGlassController.clampOpacity(.nan), 0, accuracy: 0.000_001)
        XCTAssertEqual(DesktopGlassController.clampOpacity(.infinity), 0, accuracy: 0.000_001)
        XCTAssertEqual(DesktopGlassController.clampOpacity(-.infinity), 0, accuracy: 0.000_001)
    }

    func testSetReduceTransparencyUpdatesHostInfoWithoutScriptReinjection() throws {
        let vc = WebViewController(
            title: "glass-reduce-transparency",
            configuration: WKWebViewConfiguration(),
            defaultSize: NSSize(width: 400, height: 300),
            stateKey: nil,
            resizable: true
        )
        let window = try XCTUnwrap(vc.window)
        let materialView = NSView(frame: .zero)
        let controller = DesktopGlassController(
            window: window, webView: vc.webView, materialView: materialView,
            opacity: 0.65, translucent: true, reduceTransparency: false)

        let before = vc.webView.configuration.userContentController.userScripts.count
        controller.setReduceTransparency(true)

        XCTAssertEqual(
            vc.webView.configuration.userContentController.userScripts.count, before,
            "the page reads the host state over the ssfw channel (desktopHostInfo): no script is injected or replaced"
        )
        XCTAssertTrue(controller.hostInfo.reduceTransparency)
    }

    func testSetReduceTransparencyIsIdempotentWhenUnchanged() throws {
        let vc = WebViewController(
            title: "glass-reduce-transparency-noop",
            configuration: WKWebViewConfiguration(),
            defaultSize: NSSize(width: 400, height: 300),
            stateKey: nil,
            resizable: true
        )
        let window = try XCTUnwrap(vc.window)
        let materialView = NSView(frame: .zero)
        let controller = DesktopGlassController(
            window: window, webView: vc.webView, materialView: materialView,
            opacity: 0.65, translucent: true, reduceTransparency: false)

        let before = vc.webView.configuration.userContentController.userScripts.count
        controller.setReduceTransparency(false)
        XCTAssertEqual(vc.webView.configuration.userContentController.userScripts.count, before)
    }

    private func waitForWindowState(key: String, expected: NSRect, timeout: TimeInterval = 4.0) {
        let exp = expectation(description: "windowstate-\(key)")
        let deadline = Date().addingTimeInterval(timeout)
        func poll() {
            if let f = WindowState.load(key),
                abs(f.origin.x - expected.origin.x) < 1.0,
                abs(f.origin.y - expected.origin.y) < 1.0,
                abs(f.size.width - expected.size.width) < 1.0,
                abs(f.size.height - expected.size.height) < 1.0
            {
                exp.fulfill()
                return
            }
            if Date() > deadline {
                XCTFail("WindowState[\(key)] never reached \(expected)")
                exp.fulfill()
                return
            }
            DispatchQueue.main.asyncAfter(deadline: .now() + 0.1) { poll() }
        }
        poll()
        wait(for: [exp], timeout: timeout + 1.0)
    }
}
