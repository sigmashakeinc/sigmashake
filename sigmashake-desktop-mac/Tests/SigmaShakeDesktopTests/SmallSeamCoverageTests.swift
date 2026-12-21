import AppKit
import Foundation
import ServiceManagement
import XCTest

@testable import SigmaShakeDesktop

@MainActor
final class SmallSeamCoverageTests: SSDTestCase {

    override func tearDown() {
        DuplicateInstallDetector.listAppBundles = DuplicateInstallDetector.listAppBundlesOnDisk
        DuplicateInstallDetector.readBundleInfo = DuplicateInstallDetector.readBundleInfoFromDisk
        super.tearDown()
    }

    private func makeBundle(_ name: String, in root: String, plist: [String: Any]?) throws -> String {
        let path = (root as NSString).appendingPathComponent(name)
        let contents = (path as NSString).appendingPathComponent("Contents")
        try FileManager.default.createDirectory(atPath: contents, withIntermediateDirectories: true)
        if let plist {
            let data = try PropertyListSerialization.data(fromPropertyList: plist, format: .xml, options: 0)
            try data.write(to: URL(fileURLWithPath: (contents as NSString).appendingPathComponent("Info.plist")))
        }
        return path
    }

    func testTheDiskListKeepsOnlyAppDirectories() throws {
        let root = sandbox.path("apps")
        _ = try makeBundle("One.app", in: root, plist: nil)
        sandbox.write("apps/notes.txt", "x")
        let listed = DuplicateInstallDetector.listAppBundlesOnDisk(root)
        XCTAssertEqual(listed, [(root as NSString).appendingPathComponent("One.app")])
    }

    func testTheDiskListOfAMissingFolderIsEmpty() {
        XCTAssertEqual(DuplicateInstallDetector.listAppBundlesOnDisk(sandbox.path("nope")), [])
    }

    func testTheDiskReaderGivesTheIdentifierAndTheVersion() throws {
        let root = sandbox.path("apps")
        let path = try makeBundle(
            "Two.app", in: root,
            plist: ["CFBundleIdentifier": "com.sigmashake.desktop", "CFBundleShortVersionString": "2.0.1"])
        let info = DuplicateInstallDetector.readBundleInfoFromDisk(path)
        XCTAssertEqual(info?.identifier, "com.sigmashake.desktop")
        XCTAssertEqual(info?.version, "2.0.1")
    }

    func testTheDiskReaderUsesAQuestionMarkWhenTheVersionIsMissing() throws {
        let path = try makeBundle(
            "Three.app", in: sandbox.path("apps"), plist: ["CFBundleIdentifier": "com.sigmashake.desktop"])
        XCTAssertEqual(DuplicateInstallDetector.readBundleInfoFromDisk(path)?.version, "?")
    }

    func testTheDiskReaderRejectsAFolderWithNoIdentifier() throws {
        let path = try makeBundle("Four.app", in: sandbox.path("apps"), plist: ["CFBundleName": "Four"])
        XCTAssertNil(DuplicateInstallDetector.readBundleInfoFromDisk(path))
        XCTAssertNil(DuplicateInstallDetector.readBundleInfoFromDisk(sandbox.path("missing.app")))
    }

    func testTheRunningInstallScanReadsTheDefaultRoots() {
        DuplicateInstallDetector.listAppBundles = { root in
            root == "/Applications" ? ["/Applications/Other SigmaShake.app"] : []
        }
        DuplicateInstallDetector.readBundleInfo = { _ in ("com.sigmashake.desktop", "9.9.9") }
        let found = DuplicateInstallDetector.scanRunningInstall()
        XCTAssertEqual(found.map(\.path), ["/Applications/Other SigmaShake.app"])
        XCTAssertEqual(found.first?.version, "9.9.9")
    }

    private final class BareSupervisor: Supervisor {
        var handles: DaemonHandles? = DaemonHandles(dashboardPort: 5599, adopted: false, daemonPID: 1, servePID: 2)
        var stops = 0
        func start() throws -> DaemonHandles { handles! }
        func stop() { stops += 1 }
        func probeConfigGuardHealth(port: Int, timeoutMs: Int) -> ProtectionStatus { ProtectionStatus() }
        func probeMemoryGuardHealth(port: Int, timeoutMs: Int) -> MemoryProtectionStatus {
            MemoryProtectionStatus()
        }
    }

    func testTheDefaultDetachStopsTheChildren() {
        let supervisor = BareSupervisor()
        supervisor.detach()
        XCTAssertEqual(supervisor.stops, 1)
    }

    func testTheOtherDefaultsKeepTheHandlesAndProbeNothing() {
        let supervisor = BareSupervisor()
        XCTAssertEqual(supervisor.restartForGovernedFolder()?.dashboardPort, 5599)
        XCTAssertNil(supervisor.probeDashboardHealthz(port: 5599, timeoutMs: 10))
        XCTAssertFalse(supervisor.reconcileVersion())
        XCTAssertFalse(supervisor.pipeBoundChildrenRunning, "a conformer without pipes keeps no child")
    }

    func testAThrottleResetOpensTheGateAgain() {
        var throttle = LogThrottle(interval: 60)
        let t0 = Date(timeIntervalSince1970: 1_000_000)
        XCTAssertTrue(throttle.shouldLog(now: t0))
        XCTAssertFalse(throttle.shouldLog(now: t0.addingTimeInterval(1)))
        throttle.reset()
        XCTAssertTrue(throttle.shouldLog(now: t0.addingTimeInterval(2)))
    }

    func testTheLossActionForEveryLiveStatus() {
        let running = "/Applications/SigmaShake Desktop.app"
        func action(_ prior: String?, _ live: SMAppService.Status, _ recorded: String?)
            -> LoginItemLiveStatus.LossAction
        {
            LoginItemLiveStatus.lossAction(
                priorStatus: prior, live: live, recordedPath: recorded, runningPath: running)
        }
        XCTAssertEqual(action("enabled", .enabled, running + "/"), .none)
        XCTAssertEqual(action("enabled", .enabled, "/Volumes/Build/SigmaShake Desktop.app"), .reregister)
        XCTAssertEqual(action("enabled", .enabled, nil), .reregister)
        XCTAssertEqual(action("enabled", .requiresApproval, running), .awaitApproval)
        XCTAssertEqual(action("enabled", .notRegistered, running), .userRemoved)
        XCTAssertEqual(action(nil, .notRegistered, nil), .register)
        XCTAssertEqual(action("notRegistered", .notRegistered, nil), .register)
        XCTAssertEqual(action("enabled", .notFound, running), .register)
    }

    func testTheUninstallModeLeavesAutostartOffWhenNoItemExists() throws {
        try XCTSkipIf(
            LoginItemUninstall.isRegistered(SMAppService.mainApp.status),
            "the test host owns a login item: this test must not remove it")
        DesktopPrefs.patch { $0.autostart = true }
        let code = LoginItemUninstall.run()
        XCTAssertEqual(code, LoginItemUninstall.exitAbsent)
        XCTAssertEqual(DesktopPrefs.load().autostart, false)
    }

    func testTheDefaultOutputSeamsWriteWithoutAFailure() {
        let line = RuntimeEvidenceResult(check: "seam", status: .pass, evidence: "ok").jsonLine
        RuntimeEvidence.output(line)
        RuntimeEvidence.errorOutput("runtime-evidence default seam check")
        XCTAssertNotNil(try? JSONSerialization.jsonObject(with: Data(line.utf8)))
    }
}
