import Foundation
import SsfwContract
import XCTest

@testable import SigmaShakeDesktop

@MainActor
final class InitPlanFixtureTests: SSDTestCase {
    private let viewOrigin = "ssgview://app"

    private func fixture(_ name: String) throws -> Any {
        let url = URL(fileURLWithPath: #filePath)
            .deletingLastPathComponent().deletingLastPathComponent().deletingLastPathComponent()
            .appendingPathComponent("test/fixtures/\(name)")
        return try JSONSerialization.jsonObject(with: Data(contentsOf: url))
    }

    private func reply(for plan: Any) async throws -> [String: Any] {
        let gateway = SsfwGateway(
            host: SSFWDesktopHost(route: { method, _ in
                XCTAssertEqual(method, "getInitPlan")
                return ["ok": true, "plan": plan, "equivalentCommand": "ssg init --json --dry-run --no-autostart --no-smart"]
            }))
        let raw = #"{"v":1,"id":"f1","method":"getInitPlan","params":{"noSmart":true,"projectDir":"/tmp/p"}}"#
        let text = await gateway.dispatch(raw, window: "wizard", origin: viewOrigin)
        return try XCTUnwrap(JSON.parse(text) as? [String: Any])
    }

    func testThePlanWithoutRulesPassesTheDispatcherAndKeepsWhatTheWizardReads() async throws {
        let got = try await reply(for: try fixture("ssg-init-dry-run-no-rules.json"))
        XCTAssertEqual(got["ok"] as? Bool, true, "\(got)")
        let result = try XCTUnwrap(got["result"] as? [String: Any])
        XCTAssertEqual(result["ok"] as? Bool, true)
        XCTAssertNotNil(result["equivalentCommand"] as? String)
        let plan = try XCTUnwrap(result["plan"] as? [String: Any])
        let devkit = try XCTUnwrap(plan["devkit"] as? [String: Any], "the host relays plan.devkit to the page")
        XCTAssertNil(devkit["entitled"], "the plan carries no entitlement flag")
        XCTAssertFalse(try XCTUnwrap(devkit["tools"] as? [[String: Any]]).isEmpty)
        for key in ["cwd", "files", "adapters", "autostart", "smartDetection", "docs", "rollbackCommand"] {
            XCTAssertNotNil(plan[key], "the wizard reads plan.\(key)")
        }
        let files = try XCTUnwrap(plan["files"] as? [[String: Any]])
        XCTAssertFalse(files.isEmpty)
        for file in files {
            for key in ["path", "kind", "summary", "detail", "revert"] {
                XCTAssertNotNil(file[key], "the wizard reads plan.files[].\(key)")
            }
        }
        let autostart = try XCTUnwrap(plan["autostart"] as? [String: Any])
        for key in ["enabled", "platform", "revert"] { XCTAssertNotNil(autostart[key]) }
    }

    func testTheStarterRulesPlanPassesTheResultCheckWithTheLongContentSample() async throws {
        let got = try await reply(for: try fixture("ssg-init-dry-run-starter-rules.json"))
        XCTAssertEqual(got["ok"] as? Bool, true, "\(got)")
        let result = try XCTUnwrap(got["result"] as? [String: Any])
        let plan = try XCTUnwrap(result["plan"] as? [String: Any])
        let files = try XCTUnwrap(plan["files"] as? [[String: Any]])
        let longest = files.compactMap { ($0["contentSample"] as? String)?.unicodeScalars.count }.max() ?? 0
        XCTAssertGreaterThan(longest, 8000, "the starter rules file has a sample above the old limit")
    }
}
