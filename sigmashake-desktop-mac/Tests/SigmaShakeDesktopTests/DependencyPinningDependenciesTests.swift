import Foundation
import XCTest

@testable import SigmaShakeDesktop

final class DependencyPinningDependenciesTests: XCTestCase {
    private func projectRoot(file: StaticString = #filePath) -> URL {
        URL(fileURLWithPath: "\(file)")
            .deletingLastPathComponent()
            .deletingLastPathComponent()
            .deletingLastPathComponent()
    }

    private func readJSON(_ url: URL) throws -> [String: Any] {
        let data = try Data(contentsOf: url)
        let obj = try JSONSerialization.jsonObject(with: data)
        return try XCTUnwrap(obj as? [String: Any], "\(url.lastPathComponent) must be a JSON object")
    }

    func testPackageResolvedExistsAndHasPins() throws {
        let resolved = projectRoot().appendingPathComponent("Package.resolved")
        XCTAssertTrue(
            FileManager.default.fileExists(atPath: resolved.path),
            "Package.resolved (the SwiftPM lockfile) must be committed")
        let json = try readJSON(resolved)
        let pins = try XCTUnwrap(json["pins"] as? [[String: Any]], "Package.resolved must carry a pins array")
        XCTAssertFalse(pins.isEmpty, "the lockfile must pin every resolved dependency")
    }

    func testEveryPinLocksAnExactCommitRevision() throws {
        let json = try readJSON(projectRoot().appendingPathComponent("Package.resolved"))
        let pins = try XCTUnwrap(json["pins"] as? [[String: Any]])
        let hex40 = try NSRegularExpression(pattern: "^[0-9a-f]{40}$")
        for pin in pins {
            let identity = (pin["identity"] as? String) ?? "?"
            let state = try XCTUnwrap(
                pin["state"] as? [String: Any],
                "pin \(identity) must carry a resolved state")
            let revision = try XCTUnwrap(
                state["revision"] as? String,
                "pin \(identity) must lock a commit revision")
            let range = NSRange(revision.startIndex..., in: revision)
            XCTAssertNotNil(
                hex40.firstMatch(in: revision, range: range),
                "pin \(identity) revision must be an exact 40-hex commit, got \(revision)")
            if (pin["kind"] as? String) == "remoteSourceControl" {
                let version = state["version"] as? String
                XCTAssertNotNil(version, "pin \(identity) (remote SCM) must record a resolved version, not a branch")
            }
        }
    }

    func testSparklePinnedToExactEmbeddedVersion() throws {
        let json = try readJSON(projectRoot().appendingPathComponent("Package.resolved"))
        let pins = try XCTUnwrap(json["pins"] as? [[String: Any]])
        let sparkle = pins.first { ($0["identity"] as? String)?.lowercased() == "sparkle" }
        let pin = try XCTUnwrap(sparkle, "Sparkle must be a pinned dependency (the Dev-ID updater)")
        let state = try XCTUnwrap(pin["state"] as? [String: Any])
        XCTAssertEqual(
            state["version"] as? String, "2.9.2",
            "Sparkle must be pinned to the exact 2.9.2 the bundle embeds + signs")

        let manifest = projectRoot().appendingPathComponent("Package.swift")
        let text = try String(contentsOf: manifest, encoding: .utf8)
        XCTAssertTrue(
            text.contains("exact: \"2.9.2\""),
            "Package.swift must constrain Sparkle with exact: \"2.9.2\" (no floating range)")
        XCTAssertTrue(
            text.contains("sparkle-project/Sparkle"),
            "Package.swift must reference the canonical Sparkle source")
    }
}
