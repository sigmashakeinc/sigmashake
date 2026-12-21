import AppKit
import Foundation
import WebKit
import XCTest

@testable import SigmaShakeDesktop

@MainActor
final class FixedBugsRegressionTests: SSDTestCase {
    func testRegressionWizardViewsServedOverCustomSchemeNotFileURL() {
        let bridge = RPCBridge()
        for view in ["setup", "wizard"] {
            let config = bridge.configuration(for: view)
            XCTAssertNotNil(
                config.urlSchemeHandler(forURLScheme: ViewScheme.scheme),
                "\(view): the ssgview scheme handler MUST be registered (file:// modules are CORS-denied → 2.1(a))"
            )
        }
        XCTAssertFalse(["file", "http", "https", "about"].contains(ViewScheme.scheme))
    }

    func testRegressionJavaScriptServedWithModuleSafeMime() {
        XCTAssertEqual(ViewSchemeHandler.mime(for: "js"), "text/javascript; charset=utf-8")
        XCTAssertEqual(ViewSchemeHandler.mime(for: "mjs"), "text/javascript; charset=utf-8")
        XCTAssertEqual(ViewSchemeHandler.mime(for: "html"), "text/html; charset=utf-8")
        XCTAssertEqual(ViewSchemeHandler.mime(for: "css"), "text/css; charset=utf-8")
        XCTAssertNotEqual(ViewSchemeHandler.mime(for: "js"), "text/plain; charset=utf-8")
    }

    func testRegressionViewUrlsShareOneOriginForModuleImports() {
        let setup = ViewScheme.url("setup")
        let wizard = ViewScheme.url("wizard", "index.js")
        XCTAssertEqual(setup.scheme, "ssgview")
        XCTAssertEqual(setup.host, "app", "all views must share host 'app' for same-origin imports")
        XCTAssertEqual(wizard.host, "app")
        XCTAssertEqual(setup.path, "/setup/index.html")
        XCTAssertEqual(wizard.path, "/wizard/index.js")
    }

    func testRegressionUpdaterDisabledUnderMasGate() {
        setenv("MAS_BUILD", "1", 1)
        XCTAssertTrue(SsgPath.isMAS, "MAS_BUILD=1 must mark the MAS runtime config")
        let updater = UpdaterController()
        XCTAssertFalse(
            updater.canCheck,
            "a MAS build must NOT expose a working third-party updater (2.5.2/2.3.1)")
        updater.checkForUpdates()
    }

    func testRegressionConfigGuardAbsentReadsUnknownNotGreen() {
        let unknown = ProtectionStatus()
        XCTAssertFalse(unknown.present, "default snapshot must be 'not present' (probe not yet landed)")
        XCTAssertFalse(unknown.enabled, "absent guard must never read enabled")
        XCTAssertFalse(unknown.isTamper, "absent guard must never read tamper")
        XCTAssertEqual(unknown.badgeLabel, "Config Guard: status unknown")
        var protectedSnap = ProtectionStatus()
        protectedSnap.present = true
        protectedSnap.enabled = true
        protectedSnap.status = "protected"
        protectedSnap.protectedFileCount = 7
        XCTAssertTrue(protectedSnap.badgeLabel.contains("protected (7 watched)"))
    }

    func testRegressionMemoryGuardAbsentReadsUnknownNotGreen() {
        let unknown = MemoryProtectionStatus()
        XCTAssertFalse(unknown.present)
        XCTAssertFalse(unknown.isTamper)
        XCTAssertEqual(unknown.badgeLabel, "Memory Guard: status unknown")
    }
}
