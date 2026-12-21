import AppKit
import Foundation
import XCTest

@testable import SigmaShakeDesktop

@MainActor
final class PersistedConfigurationTests: SSDTestCase {

    func testWizardStateDefaultsWhenNoFileExists() {
        let state = WizardStateStore.load()
        XCTAssertFalse(state.setupCompleted, "first-run setup must be incomplete")
        XCTAssertNil(state.profile)
        XCTAssertFalse(WizardStateStore.isComplete())
    }

    func testWizardStateSavePersistsAcrossReload() {
        WizardStateStore.save {
            $0.profile = "strict"
            $0.agent = "cursor"
        }
        let reloaded = WizardStateStore.load()
        XCTAssertEqual(reloaded.profile, "strict")
        XCTAssertEqual(reloaded.agent, "cursor")
        WizardStateStore.save { $0.setupCompleted = true }
        let after = WizardStateStore.load()
        XCTAssertEqual(after.profile, "strict", "later save must preserve earlier config")
        XCTAssertTrue(after.setupCompleted)
        XCTAssertTrue(WizardStateStore.isComplete())
    }

    func testWizardStateMalformedFileFallsBackToEmpty() {
        sandbox.writeWizardJSON("{ this is not valid json ")
        let state = WizardStateStore.load()
        XCTAssertFalse(state.setupCompleted, "malformed config must read as empty default")
        XCTAssertNil(state.agent)
    }

    func testWindowStateLoadsVersion1SchemaPerWindowId() {
        let json = """
            {"version":1,"windows":{"main":{"x":120,"y":80,"width":1024,"height":700}}}
            """
        sandbox.write("desktop-window-state.json", json)
        let main = WindowState.load("main")
        XCTAssertNotNil(main, "a valid version:1 entry must load")
        XCTAssertEqual(main?.origin.x, 120)
        XCTAssertEqual(main?.size.width, 1024)
        XCTAssertEqual(main?.size.height, 700)
        XCTAssertNil(
            WindowState.load("wizard"),
            "an id with no stored frame must read nil (use the default)")
    }

    func testWindowStateRejectsBelowMinimumFrame() {
        let json = """
            {"version":1,"windows":{"main":{"x":0,"y":0,"width":50,"height":40}}}
            """
        sandbox.write("desktop-window-state.json", json)
        XCTAssertNil(
            WindowState.load("main"),
            "a sub-minimum frame must be rejected so the window uses its default")
    }

    func testWindowStateIgnoresUnknownSchemaVersion() {
        sandbox.write(
            "desktop-window-state.json",
            "{\"version\":99,\"windows\":{\"main\":{\"x\":1,\"y\":1,\"width\":900,\"height\":600}}}")
        XCTAssertNil(
            WindowState.load("main"),
            "a non-1 schema version must be treated as no config")
    }

    func testSsgPathHonorsSsgBinOverride() {
        let fake = sandbox.makeFakeExecutable("custom/ssg")
        setenv("SSG_BIN", fake, 1)
        XCTAssertEqual(
            SsgPath.resolve(), fake,
            "an existing SSG_BIN must take precedence over every other source")
    }

    func testSsgPathMasConfigDoesNotEscapeSandbox() {
        unsetenv("SSG_BIN")
        sandbox.makeFakeExecutable("bin/ssg")
        setenv("MAS_BUILD", "1", 1)
        XCTAssertTrue(SsgPath.isMAS, "MAS_BUILD=1 must report the MAS config (non-DMAS_BUILD test arm)")
        XCTAssertNil(
            SsgPath.resolve(),
            "under MAS, resolve must not fall through to the home cache or PATH")
        XCTAssertEqual(SsgPath.env()["SSG_MAS"], "1")
        XCTAssertEqual(SsgPath.env()["SSG_DESKTOP_VARIANT"], "swift")
    }
}
