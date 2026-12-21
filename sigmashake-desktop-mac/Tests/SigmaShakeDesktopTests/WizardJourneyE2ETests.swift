import AppKit
import Foundation
import XCTest

@testable import SigmaShakeDesktop

@MainActor
final class WizardJourneyE2ETests: SSDTestCase {

    private var closeWizardObserver: NSObjectProtocol?

    override func tearDown() {
        if let token = closeWizardObserver {
            NotificationCenter.default.removeObserver(token)
            closeWizardObserver = nil
        }
        super.tearDown()
    }

    private func dict(_ any: Any, _ message: String = "expected dictionary result") throws
        -> [String: Any]
    {
        try XCTUnwrap(any as? [String: Any], message)
    }

    private func waitUntil(_ timeout: TimeInterval = 15, _ cond: @MainActor () -> Bool) async
        -> Bool
    {
        let deadline = Date().addingTimeInterval(timeout)
        while Date() < deadline {
            if cond() { return true }
            try? await Task.sleep(nanoseconds: 50_000_000)
        }
        return cond()
    }

    func testFullFirstRunWizardJourney() async throws {
        FakeSsg.install(in: sandbox, version: "9.9.9")
        let mocks = AppContextFixture.install()
        let wizard = WizardRPC()

        let profileRes = try dict(
            await wizard.handle(method: "setProfile", params: ["profile": "newcomer"]),
            "setProfile must return a dict")
        XCTAssertEqual(profileRes["ok"] as? Bool, true, "setProfile should report ok")
        XCTAssertEqual(
            WizardStateStore.load().profile, "newcomer",
            "profile must persist to the sandboxed wizard.json")

        let agentsRes = try dict(
            await wizard.handle(method: "listAgents", params: [:]),
            "listAgents must return a dict")
        XCTAssertEqual(agentsRes["ok"] as? Bool, true, "listAgents should report ok")
        let agents = try XCTUnwrap(
            agentsRes["agents"] as? [Any], "listAgents must carry an agents array")
        XCTAssertEqual(
            agents.count, AgentMeta.all.count,
            "every static AgentMeta card must surface in the wizard")

        let setAgentRes = try dict(
            await wizard.handle(method: "setAgent", params: ["agent": "claude-code"]),
            "setAgent must return a dict")
        XCTAssertEqual(setAgentRes["ok"] as? Bool, true, "setAgent should accept a known agent")
        XCTAssertEqual(
            WizardStateStore.load().agent, "claude-code",
            "the chosen agent must persist across the journey")

        let planRes = try dict(
            await wizard.handle(
                method: "getInitPlan",
                params: ["projectDir": sandbox.home, "client": "claude-code"]),
            "getInitPlan must return a dict")
        XCTAssertEqual(planRes["ok"] as? Bool, true, "getInitPlan dry-run should succeed")
        XCTAssertNotNil(
            planRes["equivalentCommand"],
            "getInitPlan must surface the equivalent ssg command")

        let installRes = try dict(
            await wizard.handle(
                method: "runInstall",
                params: [
                    "projectDir": sandbox.home,
                    "client": "claude-code",
                    "hubRulesets": ["rules-ts"],
                    "startAtLogin": true,
                    "acceptTerms": true,
                ]),
            "runInstall must return a dict")
        XCTAssertEqual(installRes["ok"] as? Bool, true, "runInstall happy path should succeed")
        XCTAssertEqual(
            (installRes["hubInstalled"] as? [String])?.contains("rules-ts"), true,
            "the opted-in hub ruleset should land in hubInstalled (FakeSsg hub pull exits 0)")
        XCTAssertTrue(
            mocks.loginItem.log.contains("setEnabled"),
            "startAtLogin=true must route a setEnabled call to the login-item slot")
        XCTAssertTrue(
            mocks.loginItem.isEnabled,
            "the login-item slot should reflect the enabled state after install")

        var closeFired = false
        closeWizardObserver = NotificationCenter.default.addObserver(
            forName: .ssgCloseWizard, object: nil, queue: nil
        ) { _ in closeFired = true }

        let finishRes = try dict(
            await wizard.handle(method: "finishWizard", params: [:]),
            "finishWizard must return a dict")
        XCTAssertEqual(finishRes["ok"] as? Bool, true, "finishWizard should report ok")
        XCTAssertTrue(
            mocks.windows.log.contains("showMain"),
            "finishWizard must ask the windows slot to open the dashboard")
        XCTAssertEqual(
            mocks.windows.lastShowMainPath, "",
            "finishWizard (no path) should open the dashboard at the empty (root) path")
        XCTAssertTrue(
            mocks.deepLink.log.contains("flushPendingFileOpens"),
            "finishWizard must flush any pending file-opens through the deep-link slot")
        XCTAssertTrue(
            WizardStateStore.isComplete(),
            "after finishWizard the wizard must be marked complete on disk")

        let observed = await waitUntil { closeFired }
        XCTAssertTrue(
            observed, ".ssgCloseWizard must reach the windows-workstream observer")
    }

    func testFinishWizardToPathAbsoluteAndRelativeRouting() async throws {
        let absMocks = AppContextFixture.install()
        let wizard = WizardRPC()
        _ = try await wizard.handle(method: "finishWizardToPath", params: ["path": "/plugins"])
        XCTAssertEqual(
            absMocks.windows.lastShowMainPath, "/plugins",
            "an absolute in-app path must open verbatim")

        let relMocks = AppContextFixture.install()
        _ = try await wizard.handle(method: "finishWizardToPath", params: ["path": "x"])
        XCTAssertEqual(
            relMocks.windows.lastShowMainPath, "/",
            "a relative path must fall back to the dashboard root")
    }

    func testMarkCompleteSetsCompletionWithoutShowingMain() async throws {
        let mocks = AppContextFixture.install()
        let wizard = WizardRPC()

        XCTAssertFalse(
            WizardStateStore.isComplete(),
            "precondition: a fresh wizard must not be complete")
        let res = try dict(
            await wizard.handle(method: "markComplete", params: [:]),
            "markComplete must return a dict")
        XCTAssertEqual(res["ok"] as? Bool, true, "markComplete should report ok")
        XCTAssertTrue(
            WizardStateStore.isComplete(),
            "markComplete must persist setupCompleted=true")
        XCTAssertFalse(
            mocks.windows.log.contains("showMain"),
            "markComplete must NOT open the dashboard (no showMain)")
    }
}
