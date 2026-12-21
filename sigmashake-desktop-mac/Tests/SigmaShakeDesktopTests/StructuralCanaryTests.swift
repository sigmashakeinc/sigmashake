import Foundation
import XCTest

final class StructuralCanaryTests: XCTestCase {

    private func packageRoot() -> URL {
        URL(fileURLWithPath: #filePath)
            .deletingLastPathComponent()
            .deletingLastPathComponent()
            .deletingLastPathComponent()
    }

    private func sourcesDir() -> URL {
        packageRoot().appendingPathComponent("Sources/SigmaShakeDesktop", isDirectory: true)
    }

    private func readSource(_ file: String) throws -> String {
        let url = sourcesDir().appendingPathComponent(file)
        XCTAssertTrue(
            FileManager.default.fileExists(atPath: url.path),
            "expected source file at \(url.path) — package layout changed?")
        return try String(contentsOf: url, encoding: .utf8)
    }

    func testUpdaterControllerCarriesRollbackVetoAndDesktopNotifySurface() throws {
        let src = try readSource("UpdaterController.swift")
        XCTAssertTrue(
            src.contains("shouldProceedWithUpdate"),
            "UpdaterController lost the Sparkle SPUUpdaterDelegate veto hook — the rollback-pin gate is gone")
        XCTAssertTrue(
            src.contains("notify-desktop-update"),
            "UpdaterController lost the /api/notify-desktop-update POST target")
        XCTAssertTrue(
            src.contains("notifyDesktopUpdate"),
            "UpdaterController lost the notifyDesktopUpdate() helper mirrored from index.ts")
        XCTAssertTrue(
            src.contains("Telemetry.shared.record"),
            "UpdaterController lost its OTel Telemetry hook (c6df07439)")
    }

    func testRollbackFeatureFilesExist() {
        let fm = FileManager.default
        for file in ["RollbackController.swift", "RollbackPin.swift", "SemVer.swift"] {
            let url = sourcesDir().appendingPathComponent(file)
            XCTAssertTrue(
                fm.fileExists(atPath: url.path),
                "\(file) is missing — the rollback feature (shipped af10de71a) was reverted")
        }
    }

    func testServeLaunchAgentStaysDeleted() {
        let url = sourcesDir().appendingPathComponent("ServeLaunchAgent.swift")
        XCTAssertFalse(
            FileManager.default.fileExists(atPath: url.path),
            "ServeLaunchAgent.swift is back — it was deliberately deleted by dd51f4cbb after an "
                + "App Review 2.4.5(iii)/2.4.5(i) unsanctioned-persistence FAIL; see "
                + "docs/store/apple-guidelines-ledger.md's store-background-activity-justified row")
    }
}
