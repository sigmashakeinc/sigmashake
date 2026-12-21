import XCTest

@testable import SigmaShakeDesktop

final class LoginItemPolicyTests: XCTestCase {
    private let home = "/Users/dev"
    private let bundleID = "com.sigmashake.desktop"
    private let buildCopy = "/Users/dev/mono/sigmashake-desktop-mac/build/SigmaShake Desktop.app"
    private let installed = "/Applications/SigmaShake Desktop.app"

    private func found(_ path: String, _ id: String? = nil) -> DuplicateInstallDetector.FoundBundle {
        .init(path: path, bundleIdentifier: id ?? bundleID, version: "1.0.0")
    }

    func testInstalledLocations() {
        XCTAssertTrue(LoginItemPolicy.isInstalledLocation(installed, home: home))
        XCTAssertTrue(LoginItemPolicy.isInstalledLocation("/Users/dev/Applications/X.app", home: home))
        XCTAssertFalse(LoginItemPolicy.isInstalledLocation(buildCopy, home: home))
        XCTAssertFalse(LoginItemPolicy.isInstalledLocation("/Applications", home: home))
        XCTAssertFalse(LoginItemPolicy.isInstalledLocation("/Applicationsx/X.app", home: home))
        XCTAssertFalse(LoginItemPolicy.isInstalledLocation("/Applications/../tmp/X.app", home: home))
    }

    func testPickIgnoresOtherBundleIdAndNonInstalledPaths() {
        let list = [
            found("/Applications/Other.app", "com.example.other"),
            found("/tmp/worktree/SigmaShake Desktop.app"),
            found(installed),
        ]
        XCTAssertEqual(LoginItemPolicy.pickInstalledCopy(from: list, bundleIdentifier: bundleID, home: home), installed)
    }

    func testPickKeepsScanOrder() {
        let user = "/Users/dev/Applications/SigmaShake Desktop.app"
        let list = [found(installed), found(user)]
        XCTAssertEqual(LoginItemPolicy.pickInstalledCopy(from: list, bundleIdentifier: bundleID, home: home), installed)
    }

    func testPickNilWhenNoMatch() {
        XCTAssertNil(LoginItemPolicy.pickInstalledCopy(from: [], bundleIdentifier: bundleID, home: home))
    }

    func testInstalledRunningCopyNeverScans() {
        var scanned = false
        let t = LoginItemPolicy.target(
            runningPath: installed, home: home, isMAS: false, bundleIdentifier: bundleID,
            scan: { scanned = true; return [] })
        XCTAssertEqual(t, .runningBundle)
        XCTAssertFalse(scanned)
    }

    func testBuildCopyDefersToInstalledCopy() {
        let t = LoginItemPolicy.target(
            runningPath: buildCopy, home: home, isMAS: false, bundleIdentifier: bundleID,
            scan: { [self] in [found(installed)] })
        XCTAssertEqual(t, .installedCopy(installed))
    }

    func testBuildCopyWithoutInstalledCopyOwnsItem() {
        let t = LoginItemPolicy.target(
            runningPath: buildCopy, home: home, isMAS: false, bundleIdentifier: bundleID, scan: { [] })
        XCTAssertEqual(t, .runningBundle)
    }

    func testMASAlwaysOwnsItemAndNeverScans() {
        var scanned = false
        let t = LoginItemPolicy.target(
            runningPath: buildCopy, home: home, isMAS: true, bundleIdentifier: bundleID,
            scan: { scanned = true; return [] })
        XCTAssertEqual(t, .runningBundle)
        XCTAssertFalse(scanned)
    }

    private func repair(
        pref: Bool?, registered: Bool, recorded: String? = nil, running: String? = nil,
        target: LoginItemPolicy.Target = .runningBundle, mas: Bool = false
    ) -> LoginItemPolicy.Repair {
        LoginItemPolicy.repair(
            autostartPref: pref, registered: registered, recordedPath: recorded,
            runningPath: running ?? installed, target: target, isMAS: mas)
    }

    func testNoPreferenceMeansNoRepair() {
        XCTAssertEqual(repair(pref: nil, registered: true), .none)
        XCTAssertEqual(repair(pref: nil, registered: false, target: .installedCopy(installed)), .none)
    }

    func testBuildCopyRemovesOwnRegistration() {
        XCTAssertEqual(
            repair(pref: true, registered: true, running: buildCopy, target: .installedCopy(installed)),
            .unregisterRunning)
        XCTAssertEqual(
            repair(pref: false, registered: true, running: buildCopy, target: .installedCopy(installed)),
            .unregisterRunning)
    }

    func testBuildCopyNeverRegisters() {
        XCTAssertEqual(
            repair(pref: true, registered: false, running: buildCopy, target: .installedCopy(installed)),
            .none)
    }

    func testInstalledCopyRegistersLostOptIn() {
        XCTAssertEqual(repair(pref: true, registered: false), .register)
    }

    func testInstalledCopyDoesNotRegisterWhenUserOptedOut() {
        XCTAssertEqual(repair(pref: false, registered: false), .none)
        XCTAssertEqual(repair(pref: false, registered: true), .none)
    }

    func testInstalledCopyReregistersWhenRecordedPathDiffers() {
        XCTAssertEqual(repair(pref: true, registered: true, recorded: buildCopy), .reregister)
        XCTAssertEqual(repair(pref: true, registered: true, recorded: nil), .reregister)
    }

    func testInstalledCopyKeepsMatchingRegistration() {
        XCTAssertEqual(repair(pref: true, registered: true, recorded: installed), .none)
        XCTAssertEqual(repair(pref: true, registered: true, recorded: installed + "/"), .none)
    }

    func testMASKeepsOldBehavior() {
        XCTAssertEqual(repair(pref: true, registered: false, mas: true), .register)
        XCTAssertEqual(repair(pref: true, registered: true, recorded: nil, mas: true), .none)
        XCTAssertEqual(repair(pref: false, registered: true, mas: true), .none)
        XCTAssertEqual(repair(pref: true, registered: true, target: .installedCopy(installed), mas: true), .none)
    }
}
