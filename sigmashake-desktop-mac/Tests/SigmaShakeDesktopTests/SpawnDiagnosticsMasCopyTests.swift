import Foundation
import WebKit
import XCTest

@testable import SigmaShakeDesktop

final class SpawnDiagnosticsMasCopyTests: SSDTestCase {
    private static let sourcesDir = URL(fileURLWithPath: #filePath)
        .deletingLastPathComponent().deletingLastPathComponent().deletingLastPathComponent()
        .appendingPathComponent("Sources/SigmaShakeDesktop")

    private static let disableAdvice = [
        "xattr -d", "xattr -c", "spctl ", "csrutil", "disable Gatekeeper", "turn off Gatekeeper",
        "System Integrity Protection",
    ]

    static func unguardedAdviceLines(in text: String) -> [Int] {
        var bad: [Int] = []
        var directive: String?
        for (i, raw) in text.components(separatedBy: "\n").enumerated() {
            let line = raw.trimmingCharacters(in: .whitespaces)
            if line.hasPrefix("#if") || line.hasPrefix("#elseif") || line.hasPrefix("#else")
                || line.hasPrefix("#endif")
            {
                directive = line.hasPrefix("#endif") ? nil : line
                continue
            }
            if line.hasPrefix("//") { continue }
            if disableAdvice.contains(where: { line.contains($0) }), directive != "#if !MAS_BUILD" {
                bad.append(i + 1)
            }
        }
        return bad
    }

    func testSpawnDiagnosticsAdviceSitsUnderIfNotMasBuild() throws {
        let text = try String(
            contentsOf: Self.sourcesDir.appendingPathComponent("SpawnDiagnostics.swift"), encoding: .utf8)
        XCTAssertTrue(text.contains("xattr -dr com.apple.quarantine"), "the Developer ID advice must stay")
        XCTAssertEqual(Self.unguardedAdviceLines(in: text), [], "security-disable advice outside #if !MAS_BUILD")
    }

    func testNoSwiftSourceHoldsUnguardedSecurityDisableAdvice() throws {
        let files = try FileManager.default.contentsOfDirectory(atPath: Self.sourcesDir.path)
            .filter { $0.hasSuffix(".swift") }
        XCTAssertFalse(files.isEmpty)
        for f in files {
            let text = try String(contentsOf: Self.sourcesDir.appendingPathComponent(f), encoding: .utf8)
            XCTAssertEqual(Self.unguardedAdviceLines(in: text), [], "\(f): security-disable advice outside #if !MAS_BUILD")
        }
    }

    static func unguardedChmodLines(in text: String) -> [Int] {
        var bad: [Int] = []
        var directive: String?
        for (i, raw) in text.components(separatedBy: "\n").enumerated() {
            let line = raw.trimmingCharacters(in: .whitespaces)
            if line.hasPrefix("#if") || line.hasPrefix("#elseif") || line.hasPrefix("#else")
                || line.hasPrefix("#endif")
            {
                directive = line.hasPrefix("#endif") ? nil : line
                continue
            }
            if line.hasPrefix("//") { continue }
            if line.contains("chmod"), directive != "#if !MAS_BUILD" { bad.append(i + 1) }
        }
        return bad
    }

    func testChmodAdviceSitsUnderIfNotMasBuildAndStoreArmsAreSafe() throws {
        let text = try String(
            contentsOf: Self.sourcesDir.appendingPathComponent("SpawnDiagnostics.swift"), encoding: .utf8)
        XCTAssertEqual(
            text.components(separatedBy: "chmod +x").count - 1, 2, "both chmod spots must stay in the Developer ID arm")
        XCTAssertEqual(Self.unguardedChmodLines(in: text), [], "chmod advice outside #if !MAS_BUILD")
        let storeArms = text.components(separatedBy: "#else").dropFirst()
            .filter { $0.contains("Reinstall the app from the App Store") }
        XCTAssertGreaterThanOrEqual(storeArms.count, 3, "EPERM, EACCES and not-executable store arms")
        XCTAssertEqual(
            Self.unguardedChmodLines(in: "detail: \"Run `chmod +x p`\"\n"), [1], "the detector flags the old shape")
    }

    func testDetectorFlagsTheOldUnguardedShape() {
        let old = """
            } else if lower.contains("eperm") {
                hint = "Try: xattr -dr com.apple.quarantine \\"x\\""
            }
            """
        XCTAssertEqual(Self.unguardedAdviceLines(in: old), [2])
        let fixed = "#if !MAS_BUILD\nhint = \"xattr -dr x\"\n#else\nhint = \"Reinstall\"\n#endif\n"
        XCTAssertEqual(Self.unguardedAdviceLines(in: fixed), [])
        let wrongBranch = "#if MAS_BUILD\nhint = \"xattr -dr x\"\n#endif\n"
        XCTAssertEqual(Self.unguardedAdviceLines(in: wrongBranch), [2])
    }

    func testStoreHintTextNamesSupportAndNoSecurityAdvice() throws {
        let text = try String(
            contentsOf: Self.sourcesDir.appendingPathComponent("SpawnDiagnostics.swift"), encoding: .utf8)
        XCTAssertTrue(text.contains("Reinstall the app from the App Store"))
        XCTAssertEqual(SpawnDiagnostics.supportURL, "https://sigmashake.com/support")
    }

    func testSetupWindowHelpScriptIsDeveloperIdOnly() throws {
        let devId = try XCTUnwrap(SpawnDiagnostics.setupWindowHelpScript())
        XCTAssertTrue(devId.hasPrefix("window.__SSG_SPAWN_HELP__ = \""))
        XCTAssertTrue(devId.contains("xattr -dr com.apple.quarantine"))
        setenv("MAS_BUILD", "1", 1)
        defer { unsetenv("MAS_BUILD") }
        XCTAssertNil(SpawnDiagnostics.setupWindowHelpScript(), "the store build sends no help text")
    }

    func testRPCBridgeSendsHelpOnlyOutsideMas() {
        let bridge = RPCBridge()
        let plain = bridge.configuration(for: "setup").userContentController.userScripts
        XCTAssertTrue(plain.contains { $0.source.contains("__SSG_SPAWN_HELP__") })
        setenv("MAS_BUILD", "1", 1)
        defer { unsetenv("MAS_BUILD") }
        let mas = bridge.configuration(for: "setup").userContentController.userScripts
        XCTAssertFalse(mas.contains { $0.source.contains("__SSG_SPAWN_HELP__") })
        XCTAssertFalse(mas.contains { $0.source.contains("xattr") })
    }
}
