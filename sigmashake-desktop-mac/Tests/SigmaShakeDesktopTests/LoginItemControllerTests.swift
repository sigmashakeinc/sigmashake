import Foundation
import ServiceManagement
import XCTest

@testable import SigmaShakeDesktop

@MainActor
final class LoginItemControllerTests: SSDTestCase {
    private func prefsPath() -> String {
        sandbox.path("desktop-prefs.json")
    }

    private func prefsFileExists() -> Bool {
        FileManager.default.fileExists(atPath: prefsPath())
    }

    func testLoadMissingReturnsEmptyPrefs() {
        XCTAssertFalse(prefsFileExists())
        let prefs = DesktopPrefs.load()
        XCTAssertNil(prefs.autostart)
        XCTAssertNil(prefs.autostartFirstRunDone)
        XCTAssertNil(prefs.autostartNotified)
    }

    func testSaveThenLoadRoundTripsAutostartTrue() {
        var prefs = DesktopPrefs()
        prefs.autostart = true
        DesktopPrefs.save(prefs)

        XCTAssertTrue(prefsFileExists())
        let loaded = DesktopPrefs.load()
        XCTAssertEqual(loaded.autostart, true)
        XCTAssertNil(loaded.autostartFirstRunDone)
        XCTAssertNil(loaded.autostartNotified)
    }

    func testSaveRoundTripsAllFields() {
        var prefs = DesktopPrefs()
        prefs.autostart = false
        prefs.autostartFirstRunDone = true
        prefs.autostartNotified = true
        DesktopPrefs.save(prefs)

        let loaded = DesktopPrefs.load()
        XCTAssertEqual(loaded.autostart, false)
        XCTAssertEqual(loaded.autostartFirstRunDone, true)
        XCTAssertEqual(loaded.autostartNotified, true)
    }

    func testSaveCreatesPrettySortedJSON() throws {
        var prefs = DesktopPrefs()
        prefs.autostart = true
        prefs.autostartNotified = false
        DesktopPrefs.save(prefs)

        let data = try XCTUnwrap(FileManager.default.contents(atPath: prefsPath()))
        let text = String(decoding: data, as: UTF8.self)
        XCTAssertTrue(text.contains("\n"))
        let firstIdx = try XCTUnwrap(text.range(of: "\"autostart\""))
        let notifiedIdx = try XCTUnwrap(text.range(of: "\"autostartNotified\""))
        XCTAssertLessThan(firstIdx.lowerBound, notifiedIdx.lowerBound)
    }

    func testSaveCreatesParentDirectoryWhenMissing() {
        try? FileManager.default.removeItem(atPath: sandbox.home)
        XCTAssertFalse(FileManager.default.fileExists(atPath: sandbox.home))

        var prefs = DesktopPrefs()
        prefs.autostart = true
        DesktopPrefs.save(prefs)

        XCTAssertTrue(prefsFileExists())
        XCTAssertEqual(DesktopPrefs.load().autostart, true)
    }

    func testPatchOnEmptyDiskPersistsMutation() {
        XCTAssertFalse(prefsFileExists())
        DesktopPrefs.patch { $0.autostart = false }

        XCTAssertTrue(prefsFileExists())
        XCTAssertEqual(DesktopPrefs.load().autostart, false)
    }

    func testPatchMergesOntoExistingPrefs() {
        var seed = DesktopPrefs()
        seed.autostart = true
        seed.autostartNotified = true
        DesktopPrefs.save(seed)

        DesktopPrefs.patch { $0.autostart = false }

        let loaded = DesktopPrefs.load()
        XCTAssertEqual(loaded.autostart, false)
        XCTAssertEqual(loaded.autostartNotified, true)
    }

    func testPatchClosureSeesCurrentDiskState() {
        var seed = DesktopPrefs()
        seed.autostart = true
        DesktopPrefs.save(seed)

        var observed: Bool??
        DesktopPrefs.patch { current in
            observed = current.autostart
            current.autostartFirstRunDone = true
        }
        XCTAssertEqual(observed, .some(.some(true)))
        let loaded = DesktopPrefs.load()
        XCTAssertEqual(loaded.autostart, true)
        XCTAssertEqual(loaded.autostartFirstRunDone, true)
    }

    func testCorruptJSONLoadsAsEmpty() {
        sandbox.write("desktop-prefs.json", "{ this is not valid json ::: ")
        XCTAssertTrue(prefsFileExists())

        let prefs = DesktopPrefs.load()
        XCTAssertNil(prefs.autostart)
        XCTAssertNil(prefs.autostartFirstRunDone)
        XCTAssertNil(prefs.autostartNotified)
    }

    func testEmptyFileLoadsAsEmpty() {
        sandbox.write("desktop-prefs.json", "")
        let prefs = DesktopPrefs.load()
        XCTAssertNil(prefs.autostart)
    }

    func testCorruptThenPatchOverwritesWithValidPrefs() {
        sandbox.write("desktop-prefs.json", "not-json")
        DesktopPrefs.patch { $0.autostart = false }
        XCTAssertEqual(DesktopPrefs.load().autostart, false)
    }

    func testIsEnabledReturnsBool() {
        let controller = LoginItemController()
        let enabled: Bool = controller.isEnabled
        XCTAssertFalse(enabled)
    }

    func testIsEnabledIsStableAcrossReads() {
        let controller = LoginItemController()
        XCTAssertEqual(controller.isEnabled, controller.isEnabled)
        XCTAssertFalse(controller.isEnabled)
    }

    func testEnsureFirstRunFreshInstallDefaultsOffWithoutRegistering() {
        XCTAssertFalse(prefsFileExists())

        let controller = LoginItemController()
        let firstRun = controller.ensureFirstRun()

        XCTAssertFalse(firstRun)
        XCTAssertFalse(controller.isEnabled)
        let loaded = DesktopPrefs.load()
        XCTAssertEqual(loaded.autostart, false)
        XCTAssertEqual(loaded.autostartFirstRunDone, true)
    }

    func testEnsureFirstRunFreshInstallIsIdempotent() {
        XCTAssertFalse(prefsFileExists())
        let controller = LoginItemController()
        XCTAssertFalse(controller.ensureFirstRun())
        XCTAssertFalse(controller.ensureFirstRun())
        XCTAssertFalse(controller.isEnabled)
        XCTAssertEqual(DesktopPrefs.load().autostart, false)
    }

    func testEnsureFirstRunHonorsPinnedFalseWithoutRegistering() {
        sandbox.write("desktop-prefs.json", "{\"autostart\":false}")

        let controller = LoginItemController()
        let firstRun = controller.ensureFirstRun()

        XCTAssertFalse(firstRun)
        XCTAssertEqual(DesktopPrefs.load().autostart, false)
    }

    func testEnsureFirstRunWithPinnedFalseLeavesFirstRunDoneNil() {
        sandbox.write("desktop-prefs.json", "{\"autostart\":false}")
        let controller = LoginItemController()
        _ = controller.ensureFirstRun()
        XCTAssertNil(DesktopPrefs.load().autostartFirstRunDone)
    }

    func testEnsureFirstRunPinnedFalseIsIdempotent() {
        sandbox.write("desktop-prefs.json", "{\"autostart\":false}")
        let controller = LoginItemController()
        XCTAssertFalse(controller.ensureFirstRun())
        XCTAssertFalse(controller.ensureFirstRun())
        XCTAssertEqual(DesktopPrefs.load().autostart, false)
    }

    func testEnsureFirstRunHonorsPinnedFalseAlongsideOtherFields() {
        sandbox.write(
            "desktop-prefs.json",
            "{\"autostart\":false,\"autostartNotified\":true,\"autostartFirstRunDone\":true}")
        let controller = LoginItemController()

        XCTAssertFalse(controller.ensureFirstRun())

        let loaded = DesktopPrefs.load()
        XCTAssertEqual(loaded.autostart, false)
        XCTAssertEqual(loaded.autostartNotified, true)
        XCTAssertEqual(loaded.autostartFirstRunDone, true)
    }

    func testSetEnabledFalsePersistsAutostartFalse() {
        let controller = LoginItemController()
        let changed: Bool = controller.setEnabled(false)
        _ = changed
        XCTAssertEqual(DesktopPrefs.load().autostart, false)
    }

    func testSetEnabledFalseMergesOntoExistingPrefs() {
        var seed = DesktopPrefs()
        seed.autostartNotified = true
        DesktopPrefs.save(seed)

        let controller = LoginItemController()
        _ = controller.setEnabled(false)

        let loaded = DesktopPrefs.load()
        XCTAssertEqual(loaded.autostart, false)
        XCTAssertEqual(loaded.autostartNotified, true)
    }

    func testSetEnabledFalseOverwritesPriorTruePref() {
        sandbox.write("desktop-prefs.json", "{\"autostart\":true}")
        let controller = LoginItemController()
        _ = controller.setEnabled(false)
        XCTAssertEqual(DesktopPrefs.load().autostart, false)
    }

    func testSetEnabledFalseReturnsBool() {
        let controller = LoginItemController()
        let result: Bool = controller.setEnabled(false)
        XCTAssertFalse(result)
    }

    func testSetEnabledFalseIsIdempotent() {
        let controller = LoginItemController()
        _ = controller.setEnabled(false)
        _ = controller.setEnabled(false)
        XCTAssertEqual(DesktopPrefs.load().autostart, false)
        XCTAssertTrue(prefsFileExists())
    }

    func testSetEnabledFalseAfterCorruptPrefsWritesValid() {
        sandbox.write("desktop-prefs.json", "garbage{")
        let controller = LoginItemController()
        _ = controller.setEnabled(false)
        XCTAssertEqual(DesktopPrefs.load().autostart, false)
    }

    func testControllerUsableThroughProtocol() {
        let managing: LoginItemManaging = LoginItemController()
        XCTAssertFalse(managing.isEnabled)
        let result = managing.setEnabled(false)
        XCTAssertFalse(result)
        XCTAssertEqual(DesktopPrefs.load().autostart, false)
    }
}
