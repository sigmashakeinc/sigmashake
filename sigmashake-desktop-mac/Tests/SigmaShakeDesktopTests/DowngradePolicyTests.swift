import Darwin
import Foundation
import XCTest

@testable import SigmaShakeDesktop

final class DowngradePolicyTests: XCTestCase {
    func testDecideTable() {
        XCTAssertEqual(DowngradePolicy.decide(live: 200, target: 100), .refuse)
        XCTAssertEqual(DowngradePolicy.decide(live: 200, target: 200), .allow)
        XCTAssertEqual(DowngradePolicy.decide(live: 100, target: 200), .allow)
        XCTAssertEqual(DowngradePolicy.decide(live: 200, target: 0), .refuse)
        XCTAssertEqual(DowngradePolicy.decide(live: 0, target: 200), .allow)
        XCTAssertEqual(DowngradePolicy.decide(live: 0, target: 0), .allowBothUnknown)
    }

    func testParseBuildInfo() {
        let ok = DowngradePolicy.parseBuildInfo(
            "{\"version\":\"1.1.9-dev.x\",\"commit\":\"f4a18e5\",\"commitUnix\":1760000000}\n")
        XCTAssertEqual(ok, SsgBuildInfo(version: "1.1.9-dev.x", commit: "f4a18e5", commitUnix: 1_760_000_000))
        XCTAssertEqual(DowngradePolicy.parseBuildInfo("{\"version\":\"1\",\"commitUnix\":\"42\"}").commitUnix, 42)
        XCTAssertEqual(DowngradePolicy.parseBuildInfo("").commitUnix, 0)
        XCTAssertEqual(DowngradePolicy.parseBuildInfo("ssg 1.0.0\nUsage: ssg [command]").commitUnix, 0)
        XCTAssertEqual(DowngradePolicy.parseBuildInfo("{not json").commitUnix, 0)
        XCTAssertEqual(DowngradePolicy.parseBuildInfo("{\"commitUnix\":-5}").commitUnix, 0)
        XCTAssertEqual(DowngradePolicy.parseBuildInfo("{\"commitUnix\":true}").commitUnix, 0)
        XCTAssertEqual(DowngradePolicy.parseBuildInfo("{\"version\":\"1\"}").commitUnix, 0)
    }

    func testOverrideEnv() {
        XCTAssertTrue(DowngradePolicy.overrideEnabled(["SSG_ALLOW_DOWNGRADE": "1"]))
        XCTAssertFalse(DowngradePolicy.overrideEnabled(["SSG_ALLOW_DOWNGRADE": "0"]))
        XCTAssertFalse(DowngradePolicy.overrideEnabled([:]))
    }

    func testRefusalLineFormat() {
        XCTAssertEqual(
            DowngradePolicy.refusalLine(
                liveVersion: "1.1.9-dev.f4a", liveCommitUnix: 200, bundledVersion: "0.0.0-dev+884", bundledCommitUnix: 100),
            "reconcile: keeping live v1.1.9-dev.f4a (commit 200); bundled v0.0.0-dev+884 is older or has no build time (100) — downgrade refused"
        )
    }
}
