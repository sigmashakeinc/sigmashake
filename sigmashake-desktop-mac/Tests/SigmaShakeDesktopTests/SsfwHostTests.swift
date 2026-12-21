import AppKit
import Foundation
import SsfwContract
import WebKit
import XCTest

@testable import SigmaShakeDesktop

@MainActor
final class SsfwHostTests: SSDTestCase {
    private let viewOrigin = "ssgview://app"
    private let mainOrigin = "http://127.0.0.1:5599"
    private var bridge: RPCBridge!
    private var routed: [String] = []
    private var openedURLs: [URL] = []
    private var savedOpenURL: ((URL) -> Void)!
    private var savedFolderPanel: ((NSOpenPanel) -> (response: NSApplication.ModalResponse, url: URL?))!

    override func setUpWithError() throws {
        try super.setUpWithError()
        bridge = RPCBridge()
        routed = []
        openedURLs = []
        savedOpenURL = AppContext.openURL
        savedFolderPanel = WizardRPC.runFolderPanel
        AppContext.openURL = { [unowned self] url in self.openedURLs.append(url) }
    }

    override func tearDown() {
        AppContext.openURL = savedOpenURL
        WizardRPC.runFolderPanel = savedFolderPanel
        unsetenv("MAS_BUILD")
        super.tearDown()
    }

    private func makeGateway(lane: SSFWLane = SsfwBuild.lane) -> SsfwGateway {
        SsfwGateway(
            host: SSFWDesktopHost(route: { [unowned self] method, params in
                self.routed.append(method)
                switch method {
                case "openStartupLog": return ["ok": true]
                default: return try await self.bridge.route(method: method, params: params)
                }
            }),
            lane: lane, livePort: { 5599 })
    }

    private func origin(for window: String) -> String { window == "main" ? mainOrigin : viewOrigin }

    private func call(
        _ gateway: SsfwGateway, window: String, _ method: String, _ params: String = "{}", origin: String? = nil
    ) async throws -> [String: Any] {
        let raw = #"{"v":1,"id":"t1","method":"\#(method)","params":\#(params)}"#
        let reply = await gateway.dispatch(raw, window: window, origin: origin ?? self.origin(for: window))
        return try XCTUnwrap(JSON.parse(reply) as? [String: Any], "the reply is not a JSON object: \(reply)")
    }

    private func ok(
        _ gateway: SsfwGateway, window: String, _ method: String, _ params: String = "{}"
    ) async throws -> [String: Any] {
        let reply = try await call(gateway, window: window, method, params)
        XCTAssertEqual(reply["ok"] as? Bool, true, "\(method) from \(window) failed: \(reply)")
        return try XCTUnwrap(reply["result"] as? [String: Any], "\(method) has no result object: \(reply)")
    }

    private func succeeded(
        _ gateway: SsfwGateway, window: String, _ method: String, _ params: String = "{}"
    ) async throws -> Bool {
        let result = try await ok(gateway, window: window, method, params)
        return result["ok"] as? Bool == true
    }

    private func errorCode(_ reply: [String: Any]) -> String? {
        (reply["error"] as? [String: Any])?["code"] as? String
    }

    private func validInitPlanJSON() throws -> String {
        let root = URL(fileURLWithPath: #filePath)
            .deletingLastPathComponent().deletingLastPathComponent().deletingLastPathComponent()
            .deletingLastPathComponent()
            .appendingPathComponent("sigmashake-framework/generated/vectors.json")
        let data = try Data(contentsOf: root)
        let top = try XCTUnwrap(JSONSerialization.jsonObject(with: data) as? [String: Any])
        let vectors = try XCTUnwrap(top["vectors"] as? [[String: Any]])
        let hit = vectors.first {
            $0["subject"] as? String == "getInitPlan" && $0["target"] as? String == "result"
                && $0["kind"] as? String == "valid" && ($0["value"] as? [String: Any])?["plan"] != nil
        }
        let value = try XCTUnwrap(hit?["value"] as? [String: Any])
        let plan = try XCTUnwrap(value["plan"])
        return JSON.string(plan)
    }

    func testSetupGetAppInfoReturnsTheVersion() async throws {
        let result = try await ok(makeGateway(), window: "setup", "getAppInfo")
        XCTAssertEqual(result["version"] as? String, AppContext.shared.version)
    }

    func testSetupGetStartupStatusHasNoStatusBeforeTheFirstStatus() async throws {
        let result = try await ok(makeGateway(), window: "setup", "getStartupStatus")
        XCTAssertEqual(result["hasStatus"] as? Bool, false)
        XCTAssertNil(result["status"])
    }

    func testSetupGetStartupStatusReturnsTheLastStatus() async throws {
        AppContext.shared.lastSetupStatus = SetupStatus.startingDaemon.json
        let result = try await ok(makeGateway(), window: "setup", "getStartupStatus")
        XCTAssertEqual(result["hasStatus"] as? Bool, true)
        XCTAssertEqual((result["status"] as? [String: Any])?["status"] as? String, "starting-daemon")
    }

    func testSetupGetStartupStatusKeepsAnErrorStage() async throws {
        AppContext.shared.lastSetupStatus = SetupStatus.error(stage: .daemonFailed, message: "no daemon").json
        let result = try await ok(makeGateway(), window: "setup", "getStartupStatus")
        let status = try XCTUnwrap(result["status"] as? [String: Any])
        XCTAssertEqual(status["stage"] as? String, "daemon-failed")
        XCTAssertEqual(status["message"] as? String, "no daemon")
    }

    func testSetupGetStartupStatusRejectsAnUnknownShape() async throws {
        AppContext.shared.lastSetupStatus = ["phase": "ready"]
        let reply = try await call(makeGateway(), window: "setup", "getStartupStatus")
        XCTAssertEqual(reply["ok"] as? Bool, false, "a status that the contract does not know must not pass")
    }

    func testSetupRetryStartupPostsTheNotification() async throws {
        let exp = expectation(forNotification: .ssgRetryStartup, object: nil, handler: nil)
        let result = try await ok(makeGateway(), window: "setup", "retryStartup")
        XCTAssertEqual(result["ok"] as? Bool, true)
        await fulfillment(of: [exp], timeout: 2.0)
    }

    func testTheRemovedSetupRecoveryMethodsAreUnknownAndOpenNothing() async throws {
        for method in ["openSubscribeUrl", "signInAndRetry", "getInitialAuthState", "activateSubscription"] {
            let reply = try await call(makeGateway(), window: "setup", method, #"{"url":"https://example.invalid/x"}"#)
            XCTAssertEqual(reply["ok"] as? Bool, false, method)
            XCTAssertEqual(errorCode(reply), "unknown_method", method)
        }
        XCTAssertTrue(openedURLs.isEmpty, "no page opens")
        XCTAssertTrue(routed.isEmpty, "no handler runs")
    }

    func testTheStoreStateAndPurchaseMethodsAreUnknownOnEveryLane() async throws {
        for lane in [SSFWLane.direct, SSFWLane.mas] {
            let gateway = makeGateway(lane: lane)
            for method in ["getStoreState", "purchasePro", "restore", "signInWithToken"] {
                let reply = try await call(gateway, window: "main", method)
                XCTAssertEqual(reply["ok"] as? Bool, false, "\(lane) \(method)")
                XCTAssertEqual(errorCode(reply), "unknown_method", "\(lane) \(method)")
            }
        }
        XCTAssertTrue(routed.isEmpty)
    }

    func testSetupMethodsWithEffectsOutsideTheTestAnswerOk() async throws {
        let gateway = makeGateway()
        for method in ["openStartupLog"] {
            let result = try await ok(gateway, window: "setup", method)
            XCTAssertEqual(result["ok"] as? Bool, true, method)
        }
        XCTAssertEqual(routed, ["openStartupLog"])
    }

    func testWizardStateMethods() async throws {
        let gateway = makeGateway()
        var flags: [Bool] = []
        flags.append(try await succeeded(gateway, window: "wizard", "setProfile", #"{"profile":"balanced"}"#))
        flags.append(try await succeeded(gateway, window: "wizard", "setAgent", #"{"agent":"claude-code"}"#))
        var state = try await ok(gateway, window: "wizard", "getWizardState")
        XCTAssertEqual(state["profile"] as? String, "balanced")
        XCTAssertEqual(state["agent"] as? String, "claude-code")
        XCTAssertEqual(state["setupCompleted"] as? Bool, false)
        flags.append(try await succeeded(gateway, window: "wizard", "skipAgent"))
        flags.append(try await succeeded(gateway, window: "wizard", "markComplete"))
        XCTAssertEqual(flags, [true, true, true, true])
        state = try await ok(gateway, window: "wizard", "getWizardState")
        XCTAssertNil(state["agent"], "a host omits an unset agent and never sends null")
        XCTAssertNil(state["authCompleted"], "a host omits an unset authCompleted and never sends null")
        XCTAssertEqual(state["setupCompleted"] as? Bool, true)
    }

    func testWizardSetAgentWithAnUnknownAgentAnswersTheError() async throws {
        let result = try await ok(makeGateway(), window: "wizard", "setAgent", #"{"agent":"no-such-agent"}"#)
        XCTAssertEqual(result["ok"] as? Bool, false)
        XCTAssertEqual(result["error"] as? String, "Unknown agent: no-such-agent")
    }

    func testWizardFinishWizardAndFinishToPath() async throws {
        let gateway = makeGateway()
        let first = try await succeeded(gateway, window: "wizard", "finishWizard")
        let second = try await succeeded(gateway, window: "wizard", "finishWizardToPath", #"{"path":"/plugins"}"#)
        let third = try await succeeded(gateway, window: "wizard", "finishWizardToPath")
        XCTAssertEqual([first, second, third], [true, true, true])
    }

    func testWizardListAgentsWithTheRealCatalog() async throws {
        FakeSsg.install(in: sandbox)
        let reply = try await call(makeGateway(), window: "wizard", "listAgents")
        XCTAssertEqual(reply["ok"] as? Bool, true, "\(reply)")
        let result = try XCTUnwrap(reply["result"] as? [String: Any])
        let agents = try XCTUnwrap(result["agents"] as? [[String: Any]])
        XCTAssertEqual(agents.count, AgentMeta.all.count)
        let claude = try XCTUnwrap(agents.first { $0["id"] as? String == "claude-code" })
        XCTAssertEqual(claude["detected"] as? Bool, true)
    }

    func testWizardListAgentsAdapterPassesAContractSizedCatalog() async throws {
        let agent: [String: Any] = [
            "id": "claude-code", "displayName": "Claude Code", "vendor": "Anthropic", "tagline": "t",
            "accent": "#d97706", "glyph": "<path d=\"M1 1\"/>", "recommended": true, "detected": true, "healthy": false,
            "extra": "dropped by the typed conversion",
        ]
        let gateway = SsfwGateway(host: SSFWDesktopHost(route: { _, _ in ["ok": true, "agents": [agent]] }))
        let result = try await ok(gateway, window: "wizard", "listAgents")
        let agents = try XCTUnwrap(result["agents"] as? [[String: Any]])
        XCTAssertEqual(agents.count, 1)
        XCTAssertNil(agents.first?["extra"])
        XCTAssertEqual(agents.first?["recommended"] as? Bool, true)
        XCTAssertEqual(agents.first?["healthy"] as? Bool, false)
    }

    func testWizardListHubRulesets() async throws {
        FakeSsg.install(in: sandbox)
        let result = try await ok(makeGateway(), window: "wizard", "listHubRulesets", #"{"query":"ts"}"#)
        XCTAssertEqual(result["ok"] as? Bool, true)
        XCTAssertEqual((result["rulesets"] as? [[String: Any]])?.first?["id"] as? String, "rules-ts")
    }

    func testWizardGetInitPlanPassesTheGeneratedPlanShape() async throws {
        FakeSsg.install(in: sandbox)
        setenv("FAKE_SSG_INIT_JSON", try validInitPlanJSON(), 1)
        let result = try await ok(makeGateway(), window: "wizard", "getInitPlan", #"{"noSmart":true}"#)
        XCTAssertEqual(result["ok"] as? Bool, true)
        XCTAssertNotNil(result["plan"] as? [String: Any])
        XCTAssertNotNil(result["equivalentCommand"] as? String)
    }

    func testWizardGetInitPlanRejectsAPlanOfAnotherShape() async throws {
        FakeSsg.install(in: sandbox)
        let reply = try await call(makeGateway(), window: "wizard", "getInitPlan")
        XCTAssertEqual(reply["ok"] as? Bool, false)
        XCTAssertNotNil(errorCode(reply))
    }

    func testWizardRunInstall() async throws {
        FakeSsg.install(in: sandbox)
        let dir = sandbox.path("project")
        try FileManager.default.createDirectory(atPath: dir, withIntermediateDirectories: true)
        let params = #"{"projectDir":"\#(dir)","client":"claude-code","noSmart":true,"hubRulesets":[],"acceptTerms":true}"#
        let result = try await ok(makeGateway(), window: "wizard", "runInstall", params)
        XCTAssertEqual(result["ok"] as? Bool, true)
        XCTAssertEqual(result["hubInstalled"] as? [String], [])
        XCTAssertTrue((result["equivalentCommand"] as? String ?? "").contains("--accept-terms"))
    }

    func testWizardGetDefaultProjectDir() async throws {
        let result = try await ok(makeGateway(), window: "wizard", "getDefaultProjectDir")
        XCTAssertNotNil(result["dir"] as? String)
        XCTAssertNotNil(result["home"] as? String)
        XCTAssertNotNil(result["cwd"] as? String)
    }

    func testWizardPickDirectoryAnswersTheChosenPathAndTheCancel() async throws {
        let gateway = makeGateway()
        let chosen = sandbox.path("chosen")
        try FileManager.default.createDirectory(atPath: chosen, withIntermediateDirectories: true)
        WizardRPC.runFolderPanel = { _ in (.OK, URL(fileURLWithPath: chosen)) }
        let picked = try await ok(gateway, window: "wizard", "pickDirectory", #"{"title":"Pick"}"#)
        XCTAssertEqual(picked["ok"] as? Bool, true)
        XCTAssertEqual(picked["path"] as? String, URL(fileURLWithPath: chosen).path)
        WizardRPC.runFolderPanel = { _ in (.cancel, nil) }
        let cancelled = try await ok(gateway, window: "wizard", "pickDirectory")
        XCTAssertEqual(cancelled["ok"] as? Bool, false)
        XCTAssertEqual(cancelled["reason"] as? String, "cancelled")
    }

    func testWizardAgentTogglesUseSortedArraysAndNoCatalog() async throws {
        let gateway = makeGateway()
        let got = try await ok(gateway, window: "wizard", "getAgentToggles", #"{"agentId":"codex"}"#)
        XCTAssertEqual(got["ok"] as? Bool, true)
        XCTAssertNil(got["catalog"], "the contract answer has no catalog")
        let resolved = try XCTUnwrap(got["resolved"] as? [String: Any])
        let hooks = try XCTUnwrap(resolved["hooks"] as? [[String: Any]])
        XCTAssertFalse(hooks.isEmpty)
        XCTAssertEqual(hooks.compactMap { $0["id"] as? String }, hooks.compactMap { $0["id"] as? String }.sorted())
        XCTAssertTrue(hooks.allSatisfy { $0["enabled"] as? Bool == true }, "default is all on")
        let mcp = try XCTUnwrap(resolved["mcp"] as? [[String: Any]])
        XCTAssertFalse(mcp.isEmpty)
        XCTAssertEqual(mcp.first?["toolGroups"] as? [String], ["core"])
    }

    func testWizardSetAgentTogglesRoundTripsThroughTheSavedFile() async throws {
        let gateway = makeGateway()
        let before = try await ok(gateway, window: "wizard", "getAgentToggles", #"{"agentId":"codex"}"#)
        let hooks = try XCTUnwrap((before["resolved"] as? [String: Any])?["hooks"] as? [[String: Any]])
        let mcp = try XCTUnwrap((before["resolved"] as? [String: Any])?["mcp"] as? [[String: Any]])
        let hookId = try XCTUnwrap(hooks.last?["id"] as? String)
        let mcpId = try XCTUnwrap(mcp.first?["id"] as? String)
        let changes =
            #"{"agentId":"codex","changes":{"hooks":[{"id":"\#(hookId)","enabled":false}],"mcp":[{"id":"\#(mcpId)","enabled":false,"toolGroups":["core","extra"]}]}}"#
        let set = try await ok(gateway, window: "wizard", "setAgentToggles", changes)
        XCTAssertEqual(set["ok"] as? Bool, true)
        let after = try await ok(gateway, window: "wizard", "getAgentToggles", #"{"agentId":"codex"}"#)
        let resolved = try XCTUnwrap(after["resolved"] as? [String: Any])
        let hook = try XCTUnwrap((resolved["hooks"] as? [[String: Any]])?.first { $0["id"] as? String == hookId })
        XCTAssertEqual(hook["enabled"] as? Bool, false)
        let server = try XCTUnwrap((resolved["mcp"] as? [[String: Any]])?.first { $0["id"] as? String == mcpId })
        XCTAssertEqual(server["enabled"] as? Bool, false)
        XCTAssertEqual(server["toolGroups"] as? [String], ["core", "extra"])
    }

    func testWizardSetAgentTogglesWithAnEmptyChangeSetIsOk() async throws {
        let result = try await ok(
            makeGateway(), window: "wizard", "setAgentToggles", #"{"agentId":"codex","changes":{}}"#)
        XCTAssertEqual(result["ok"] as? Bool, true)
    }

    func testShapesDropEntriesOfAnotherType() {
        let contract = SsfwShapes.contractAgentToggles(fromLegacy: [
            "ok": true, "fallbackUsed": true, "error": "e",
            "resolved": ["hooks": ["a": true, "b": "yes"], "mcp": ["m": ["enabled": true], "n": 5, "o": ["toolGroups": ["x"]]]],
        ])
        XCTAssertEqual(contract["fallbackUsed"] as? Bool, true)
        XCTAssertEqual(contract["error"] as? String, "e")
        let resolved = contract["resolved"] as? [String: Any]
        XCTAssertEqual((resolved?["hooks"] as? [[String: Any]])?.count, 1)
        XCTAssertEqual((resolved?["mcp"] as? [[String: Any]])?.count, 1)
        XCTAssertEqual(SsfwShapes.contractAgentToggles(fromLegacy: [:])["ok"] as? Bool, false)
        XCTAssertNil(SsfwShapes.contractAgentToggles(fromLegacy: ["ok": true])["resolved"])
        let typed = SetAgentTogglesParamsChanges(hooks: nil, mcp: nil)
        XCTAssertTrue(SsfwShapes.legacyChanges(fromContract: typed).isEmpty)
    }

    func testHostRejectsATogglesResultThatIsNotAnObject() async throws {
        let host = SSFWDesktopHost(route: { _, _ in "text" })
        do {
            _ = try await host.getAgentToggles(GetAgentTogglesParams(agentId: "codex"))
            XCTFail("a non-object result must throw")
        } catch {
            XCTAssertTrue("\(error)".contains("not an object"))
        }
    }

    func testTheRemovedCliSignInMethodsAreUnknownOnEveryLaneAndWindow() async throws {
        FakeSsg.install(in: sandbox)
        for lane in [SSFWLane.direct, SSFWLane.mas] {
            let gateway = makeGateway(lane: lane)
            for window in ["setup", "wizard", "main"] {
                for method in ["cliAuthBrowser", "cliAuthInstallToken", "skipAuth"] {
                    let reply = try await call(gateway, window: window, method, #"{"token":"abc123"}"#)
                    XCTAssertEqual(reply["ok"] as? Bool, false, "\(lane) \(window) \(method)")
                    XCTAssertEqual(errorCode(reply), "unknown_method", "\(lane) \(window) \(method)")
                }
            }
        }
        XCTAssertTrue(routed.isEmpty, "no handler runs")
    }

    func testMainSetWindowOpacityClampsAndApplies() async throws {
        var applied: [Double] = []
        let gateway = SsfwGateway.main(opacity: { applied.append($0) }, livePort: { 5599 })
        let result = try await ok(gateway, window: "main", "setWindowOpacity", #"{"opacity":0.4}"#)
        XCTAssertEqual(result["ok"] as? Bool, true)
        XCTAssertEqual(result["opacity"] as? Double, 0.4)
        XCTAssertEqual(applied, [0.4])
    }

    func testHostClampsAnOpacityOutsideTheUnitInterval() async throws {
        var applied: [Double] = []
        let host = SSFWDesktopHost(opacity: { applied.append($0) })
        let high = try await host.setWindowOpacity(SetWindowOpacityParams(opacity: 7))
        let low = try await host.setWindowOpacity(SetWindowOpacityParams(opacity: -3))
        let nan = try await host.setWindowOpacity(SetWindowOpacityParams(opacity: .nan))
        XCTAssertEqual([high.opacity, low.opacity, nan.opacity], [1, 0, 0])
        XCTAssertEqual(applied, [1, 0, 0])
    }

    func testSetWindowOpacityAboveOneIsAnInvalidParamForTheDispatcher() async throws {
        let gateway = SsfwGateway.main(opacity: { _ in XCTFail("an invalid call must not reach the host") }, livePort: { 5599 })
        let reply = try await call(gateway, window: "main", "setWindowOpacity", #"{"opacity":2}"#)
        XCTAssertEqual(errorCode(reply), "invalid_params")
    }

    func testHostWithoutAHandlerThrows() async throws {
        let host = SSFWDesktopHost()
        do {
            _ = try await host.getAppInfo(GetAppInfoParams())
            XCTFail("a host with no route must throw")
        } catch {
            XCTAssertTrue("\(error)".contains("no handler"))
        }
        do {
            _ = try await host.getStartupStatus(GetStartupStatusParams())
            XCTFail("a host with no route must throw")
        } catch {
            XCTAssertTrue("\(error)".contains("no handler"))
        }
        do {
            _ = try await host.setWindowOpacity(SetWindowOpacityParams(opacity: 0.5))
            XCTFail("a host with no opacity handler must throw")
        } catch {
            XCTAssertTrue("\(error)".contains("no handler"))
        }
    }

    func testTheCodecRefusesParamsThatAreNotAnObject() {
        XCTAssertThrowsError(try SsfwCodec.dictionary(from: [1, 2])) { error in
            XCTAssertTrue("\(error)".contains("not a JSON object"))
        }
        XCTAssertEqual(try SsfwCodec.dictionary(from: SetWindowOpacityParams(opacity: 0.5))["opacity"] as? Double, 0.5)
    }

    func testShapesHandleAnAnswerWithEmptyResolvedMaps() {
        let contract = SsfwShapes.contractAgentToggles(fromLegacy: ["ok": true, "resolved": [String: Any]()])
        let resolved = contract["resolved"] as? [String: Any]
        XCTAssertEqual((resolved?["hooks"] as? [Any])?.count, 0)
        XCTAssertEqual((resolved?["mcp"] as? [Any])?.count, 0)
        let typed = SetAgentTogglesParamsChanges(
            hooks: [SetAgentTogglesParamsChangesHooksItem(enabled: false, id: "h")],
            mcp: [SetAgentTogglesParamsChangesMcpItem(enabled: nil, id: "m", toolGroups: ["core"])])
        let changes = SsfwShapes.legacyChanges(fromContract: typed)
        XCTAssertEqual(changes["hooks"] as? [String: Bool], ["h": false])
        let mcp = changes["mcp"] as? [String: [String: Any]]
        XCTAssertNil(mcp?["m"]?["enabled"])
        XCTAssertEqual(mcp?["m"]?["toolGroups"] as? [String], ["core"])
    }

    func testAWizardMethodFromTheSetupWindowIsDenied() async throws {
        let gateway = makeGateway()
        let reply = try await call(gateway, window: "setup", "getWizardState")
        XCTAssertEqual(reply["ok"] as? Bool, false)
        XCTAssertEqual(errorCode(reply), "denied")
        XCTAssertTrue(routed.isEmpty, "a denied call must not reach a handler")
    }

    func testASetupMethodFromTheWizardWindowIsDenied() async throws {
        let reply = try await call(makeGateway(), window: "wizard", "retryStartup")
        XCTAssertEqual(errorCode(reply), "denied")
    }

    func testTheDashboardWindowCannotCallASetupOrWizardMethod() async throws {
        let gateway = makeGateway()
        for method in ["listAgents", "getAppInfo", "runInstall", "retryStartup"] {
            let reply = try await call(gateway, window: "main", method)
            XCTAssertEqual(errorCode(reply), "denied", method)
        }
        XCTAssertTrue(routed.isEmpty)
    }

    func testTheSetupWindowCannotSetTheWindowOpacity() async throws {
        let reply = try await call(makeGateway(), window: "setup", "setWindowOpacity", #"{"opacity":0.5}"#)
        XCTAssertEqual(errorCode(reply), "denied")
    }

    func testAnUndeclaredWindowIsDenied() async throws {
        let reply = try await call(makeGateway(), window: "evil", "getAppInfo", origin: viewOrigin)
        XCTAssertEqual(errorCode(reply), "denied")
        let empty = try await call(makeGateway(), window: "", "getAppInfo", origin: viewOrigin)
        XCTAssertEqual(errorCode(empty), "denied")
    }

    func testAMainCallFromANonLivePortIsRefused() async throws {
        var applied: [Double] = []
        let gateway = SsfwGateway.main(opacity: { applied.append($0) }, livePort: { 5599 })
        for origin in ["http://127.0.0.1:5600", "http://127.0.0.1:1", "http://127.0.0.1:55990", "http://127.0.0.1:5599/"] {
            let reply = try await call(gateway, window: "main", "setWindowOpacity", #"{"opacity":0.5}"#, origin: origin)
            XCTAssertEqual(errorCode(reply), "denied", "origin \(origin)")
        }
        let live = try await call(gateway, window: "main", "setWindowOpacity", #"{"opacity":0.5}"#)
        XCTAssertEqual(live["ok"] as? Bool, true, "the live port is allowed")
        XCTAssertEqual(applied, [0.5])
        for port in [0, -1, 65536] {
            let none = SsfwGateway.main(opacity: { _ in XCTFail("no live port, no call") }, livePort: { port })
            let reply = try await call(none, window: "main", "setWindowOpacity", #"{"opacity":0.5}"#)
            XCTAssertEqual(errorCode(reply), "denied", "live port \(port)")
        }
    }

    func testAForeignOriginIsDenied() async throws {
        let gateway = makeGateway()
        for origin in ["https://evil.example", "ssgview://other", "ssgview://app:80", "", "://"] {
            let reply = try await call(gateway, window: "setup", "getAppInfo", origin: origin)
            XCTAssertEqual(errorCode(reply), "denied", "origin \(origin)")
        }
        let noPort = try await call(gateway, window: "main", "setWindowOpacity", #"{"opacity":1}"#, origin: "http://127.0.0.1")
        XCTAssertEqual(errorCode(noPort), "denied", "the dashboard needs an explicit loopback port")
        let wrongHost = try await call(gateway, window: "main", "setWindowOpacity", #"{"opacity":1}"#, origin: "http://localhost:5599")
        XCTAssertEqual(errorCode(wrongHost), "denied")
        XCTAssertTrue(routed.isEmpty)
    }

    func testTheFourMacCellsRunThroughTheGeneratedHostMethods() async throws {
        let cells = SsfwCells(hostInfo: { SsfwHostInfo.live(translucent: true, opacity: 0.5, reduceTransparency: false) })
        cells.blob.chooseDestination = { _ in nil }
        XCTAssertTrue(cells.pending.queue("/plugins"))
        let gateway = SsfwGateway(host: SSFWDesktopHost(route: { _, _ in ["ok": true] }, cells: cells), livePort: { 5599 })

        let info = try await ok(gateway, window: "main", "desktopHostInfo")
        XCTAssertEqual(info["platform"] as? String, "mac")
        XCTAssertEqual(info["glass"] as? Bool, true)
        XCTAssertEqual(info["opacity"] as? Double, 0.5)

        let blob = try await ok(gateway, window: "main", "saveBlobDownload", #"{"contentB64":"aGk=","filename":"a.txt"}"#)
        XCTAssertEqual(blob["path"] as? String, "", "a cancelled panel gives an empty path")

        let pending = try await ok(gateway, window: "setup", "getPendingNavigation")
        XCTAssertEqual(pending["url"] as? String, "/plugins")
        let again = try await ok(gateway, window: "setup", "getPendingNavigation")
        XCTAssertEqual(again["url"] as? String, "", "the queued url is taken once")

        let terms = try await ok(gateway, window: "wizard", "setTermsAccepted", #"{"version":"2026-06-13"}"#)
        XCTAssertEqual(terms["ok"] as? Bool, true)
        XCTAssertEqual(WizardStateStore.load().termsVersion, "2026-06-13")
    }

    func testAnUnknownMethodAndABadEnvelope() async throws {
        let gateway = makeGateway()
        let unknown = try await call(gateway, window: "setup", "noSuchMethod")
        XCTAssertEqual(errorCode(unknown), "unknown_method")
        let bad = await gateway.dispatch("not json", window: "setup", origin: viewOrigin)
        XCTAssertEqual(errorCode(try XCTUnwrap(JSON.parse(bad) as? [String: Any])), "bad_request")
    }

    func testInvalidParamsNeverReachTheHandler() async throws {
        let gateway = makeGateway()
        let reply = try await call(gateway, window: "wizard", "setProfile", #"{"profile":1}"#)
        XCTAssertEqual(errorCode(reply), "invalid_params")
        let extra = try await call(gateway, window: "wizard", "setProfile", #"{"profile":"a","extra":true}"#)
        XCTAssertEqual(errorCode(extra), "invalid_params")
        XCTAssertTrue(routed.isEmpty)
    }

    func testAFormerlyLicensedMethodRunsWithoutALicense() async throws {
        FakeSsg.install(in: sandbox)
        XCTAssertFalse(
            FileManager.default.fileExists(atPath: (Paths.sigmashakeHome() as NSString).appendingPathComponent("license.jwt")),
            "precondition: the sandbox has no license")
        let result = try await ok(makeGateway(), window: "wizard", "listHubRulesets")
        XCTAssertEqual(result["ok"] as? Bool, true)
        XCTAssertEqual(routed, ["listHubRulesets"], "the handler runs with no license")
    }

    func testLegacyCallReturnsTheLegacyShape() async throws {
        let result = try await makeGateway().legacyCall(
            window: "setup", origin: viewOrigin, id: "1", method: "getAppInfo", params: [:])
        XCTAssertEqual((result as? [String: Any])?["version"] as? String, AppContext.shared.version)
    }

    func testLegacyCallReturnsTheContractShapeOfTheStartupStatus() async throws {
        let gateway = makeGateway()
        let none = try await gateway.legacyCall(
            window: "setup", origin: viewOrigin, id: "2", method: "getStartupStatus", params: [:])
        XCTAssertEqual((none as? [String: Any])?["hasStatus"] as? Bool, false)
        AppContext.shared.lastSetupStatus = SetupStatus.startingDaemon.json
        let some = try await gateway.legacyCall(
            window: "setup", origin: viewOrigin, id: "3", method: "getStartupStatus", params: [:])
        XCTAssertEqual((some as? [String: Any])?["hasStatus"] as? Bool, true)
        XCTAssertEqual(((some as? [String: Any])?["status"] as? [String: Any])?["status"] as? String, "starting-daemon")
    }

    func testANullParamIsRefusedByTheContract() async throws {
        let gateway = makeGateway()
        let raw = #"{"v":1,"id":"4","method":"setProfile","params":{"profile":null}}"#
        let reply = await gateway.dispatch(raw, window: "wizard", origin: viewOrigin)
        let parsed = try XCTUnwrap(JSON.parse(reply) as? [String: Any])
        XCTAssertEqual(parsed["ok"] as? Bool, false, "\(parsed)")
        XCTAssertEqual((parsed["error"] as? [String: Any])?["code"] as? String, "invalid_params")
        XCTAssertTrue(routed.isEmpty)
    }

    func testLegacyCallThrowsTheMessageOfAnAclDenial() async throws {
        let gateway = makeGateway()
        do {
            _ = try await gateway.legacyCall(
                window: "setup", origin: viewOrigin, id: "5", method: "listAgents", params: [:])
            XCTFail("a wrong window must be denied")
        } catch {
            XCTAssertEqual("\(error)", "no grant allows the permission")
        }
        do {
            _ = try await gateway.legacyCall(
                window: "", origin: viewOrigin, id: "6", method: "getAppInfo", params: [:])
            XCTFail("an unattached webview must be denied")
        } catch {
            XCTAssertEqual("\(error)", "window is not declared")
        }
        XCTAssertTrue(routed.isEmpty)
    }

    func testLegacyCallThrowsForAnUnknownMethodAndForInvalidParams() async throws {
        let gateway = makeGateway()
        do {
            _ = try await gateway.legacyCall(
                window: "setup", origin: viewOrigin, id: "7", method: "no-such-api", params: [:])
            XCTFail("an unknown method must throw")
        } catch {
            XCTAssertEqual("\(error)", "method is not in the contract")
        }
        do {
            _ = try await gateway.legacyCall(
                window: "wizard", origin: viewOrigin, id: "8", method: "setProfile", params: ["profile": 5])
            XCTFail("invalid params must throw")
        } catch {
            XCTAssertTrue("\(error)".contains("type"), "\(error)")
        }
    }

    func testLegacyCallDoesNotRequireALicense() async throws {
        let result = try await makeGateway().legacyCall(
            window: "wizard", origin: viewOrigin, id: "9", method: "listHubRulesets", params: [:])
        XCTAssertNotNil(result)
        XCTAssertEqual(routed, ["listHubRulesets"])
    }

    func testTheCodecRefusesAValueThatIsNotJSON() {
        XCTAssertThrowsError(try SsfwCodec.decode(GetAppInfoResult.self, from: Date(), method: "getAppInfo"))
        XCTAssertThrowsError(try SsfwCodec.decode(GetAppInfoResult.self, from: ["version": 1], method: "getAppInfo"))
    }

    func testTheOriginTextOmitsAZeroPort() {
        XCTAssertEqual(SsfwOrigin.string(scheme: "ssgview", host: "app", port: 0), "ssgview://app")
        XCTAssertEqual(SsfwOrigin.string(scheme: "http", host: "127.0.0.1", port: 5599), "http://127.0.0.1:5599")
    }

    func testTheOpacityBridgeRunsThroughTheDispatcherOnTheMainWindow() async throws {
        var applied: [Double] = []
        let gateway = SsfwGateway.main(opacity: { applied.append($0) }, livePort: { 5599 })
        let result = try await gateway.legacyCall(
            window: SsfwMainHandler.window, origin: mainOrigin, id: "legacy-opacity",
            method: "setWindowOpacity", params: ["opacity": 0.8])
        XCTAssertEqual((result as? [String: Any])?["opacity"] as? Double, 0.8)
        XCTAssertEqual(applied, [0.8])
    }

    func testTheOpacityBridgeFromAForeignOriginNeverApplies() async throws {
        var applied: [Double] = []
        let gateway = SsfwGateway.main(opacity: { applied.append($0) }, livePort: { 5599 })
        do {
            _ = try await gateway.legacyCall(
                window: "main", origin: "http://evil.example:5599", id: "x", method: "setWindowOpacity",
                params: ["opacity": 0.8])
            XCTFail("a foreign origin must be denied")
        } catch {
            XCTAssertEqual("\(error)", "origin is not allowed")
        }
        XCTAssertTrue(applied.isEmpty)
    }

    func testEveryGeneratedActionHasAnExplicitMacOutcome() {
        let unmapped = SSFWAction.allCases.filter { $0.appAction == nil }
        XCTAssertEqual(unmapped, [.gpuAccelToggle])
        for preset in [
            SSFWAction.windowOpacity35, .windowOpacity50, .windowOpacity65, .windowOpacity80, .windowOpacity100,
        ] {
            XCTAssertNotNil(preset.appAction)
        }
    }

    func testTheContractMarksTheUnmappedActionsUnsupportedOnMac() {
        for action in SSFWAction.allCases where action.appAction == nil {
            XCTAssertEqual(action.unsupportedCode(lane: .direct), .unsupportedOs, action.rawValue)
        }
    }

    func testActionNamesMatchTheShellRawValuesWhereTheyAgree() {
        XCTAssertEqual(SSFWAction.applyUpdate.appAction?.rawValue, SSFWAction.applyUpdate.rawValue)
        XCTAssertEqual(SSFWAction.quitAndStop.appAction?.rawValue, SSFWAction.quitAndStop.rawValue)
        XCTAssertEqual(SSFWAction.changeGovernedFolder.appAction, .changeGovernedFolder)
        XCTAssertEqual(SSFWAction.privacy.capability, "tray-privacy-link")
    }

    func testDispatchGeneratedRunsTheExistingHandler() {
        let windows = MockWindowManaging()
        AppContext.shared.windows = windows
        XCTAssertTrue(AppContext.shared.dispatchGenerated(.open, lane: .direct))
        XCTAssertTrue(windows.log.contains("showMain"), "calls: \(windows.log.calls)")
    }

    func testDispatchGeneratedRefusesAnUnsupportedAction() {
        let windows = MockWindowManaging()
        AppContext.shared.windows = windows
        XCTAssertFalse(AppContext.shared.dispatchGenerated(.gpuAccelToggle, lane: .direct))
        XCTAssertTrue(windows.log.calls.isEmpty)
    }

    func testDispatchGeneratedRefusesAnActionOfAnotherLane() {
        XCTAssertEqual(SSFWAction.applyUpdate.unsupportedCode(lane: .mas), .unsupportedLane)
        XCTAssertFalse(AppContext.shared.dispatchGenerated(.applyUpdate, lane: .mas))
        XCTAssertNil(SSFWAction.applyUpdate.unsupportedCode(lane: .direct))
    }

    private final class LoadDelegate: NSObject, WKNavigationDelegate {
        let loaded: XCTestExpectation
        init(_ loaded: XCTestExpectation) { self.loaded = loaded }
        func webView(_ webView: WKWebView, didFinish navigation: WKNavigation!) { loaded.fulfill() }
    }

    private func loadPage(
        bridge: RPCBridge, view: String, base: String, attach: Bool = true
    ) async throws -> (web: WKWebView, delegate: LoadDelegate) {
        let web = WKWebView(frame: NSRect(x: 0, y: 0, width: 300, height: 200), configuration: bridge.configuration(for: view))
        if attach { bridge.attach(view: view, webView: web) }
        let exp = expectation(description: "loaded-\(view)-\(base)")
        let delegate = LoadDelegate(exp)
        web.navigationDelegate = delegate
        let html = "<html><body><script>window.__ssfw = { receive: function (d) { window.__reply = d; } };</script></body></html>"
        web.loadHTMLString(html, baseURL: URL(string: base))
        await fulfillment(of: [exp], timeout: 15)
        return (web, delegate)
    }

    private func evalString(_ web: WKWebView, _ js: String) async -> String? {
        await withCheckedContinuation { (cont: CheckedContinuation<String?, Never>) in
            web.evaluateJavaScript(js) { value, _ in cont.resume(returning: value as? String) }
        }
    }

    private func waitForReply(_ web: WKWebView) async -> [String: Any]? {
        let deadline = Date().addingTimeInterval(15)
        while Date() < deadline {
            if let text = await evalString(web, "window.__reply || ''"), !text.isEmpty {
                return JSON.parse(text) as? [String: Any]
            }
            await Task.yield()
        }
        return nil
    }

    private func nextReply(_ web: WKWebView, _ message: String = "no reply over the ssfw channel") async throws -> [String: Any] {
        let reply = await waitForReply(web)
        return try XCTUnwrap(reply, message)
    }

    private func postEnvelope(_ web: WKWebView, _ envelope: String) async {
        let literal = JSON.jsLiteral(envelope)
        _ = await evalString(web, "window.webkit.messageHandlers.ssfw.postMessage(\(literal)); ''")
    }

    func testTheSsfwChannelAnswersAnEnvelopeFromTheSetupView() async throws {
        let (web, delegate) = try await loadPage(bridge: bridge, view: "setup", base: "ssgview://app/setup/")
        defer { withExtendedLifetime(delegate) {} }
        await postEnvelope(web, #"{"v":1,"id":"p1","method":"getAppInfo","params":{}}"#)
        let reply = try await nextReply(web)
        XCTAssertEqual(reply["ok"] as? Bool, true, "\(reply)")
        XCTAssertEqual((reply["result"] as? [String: Any])?["version"] as? String, AppContext.shared.version)
        XCTAssertEqual(bridge.viewName(for: web), "setup")
    }

    func testTheSsfwChannelTakesTheWindowFromTheWebViewNotFromTheMessage() async throws {
        let (web, delegate) = try await loadPage(bridge: bridge, view: "setup", base: "ssgview://app/setup/")
        defer { withExtendedLifetime(delegate) {} }
        await postEnvelope(web, #"{"v":1,"id":"p2","method":"getWizardState","params":{}}"#)
        let reply = try await nextReply(web)
        XCTAssertEqual(errorCode(reply), "denied")
        XCTAssertEqual(reply["id"] as? String, "p2")
    }

    func testTheSsfwChannelDeniesAPageOfAForeignOrigin() async throws {
        let (web, delegate) = try await loadPage(bridge: bridge, view: "setup", base: "https://evil.example/")
        defer { withExtendedLifetime(delegate) {} }
        await postEnvelope(web, #"{"v":1,"id":"p3","method":"getAppInfo","params":{}}"#)
        let reply = try await nextReply(web)
        XCTAssertEqual(errorCode(reply), "denied")
    }

    func testTheSsfwChannelDeniesAWebViewThatTheBridgeDidNotAttach() async throws {
        let (web, delegate) = try await loadPage(
            bridge: bridge, view: "setup", base: "ssgview://app/setup/", attach: false)
        defer { withExtendedLifetime(delegate) {} }
        XCTAssertNil(bridge.viewName(for: web))
        XCTAssertNil(bridge.viewName(for: nil))
        await postEnvelope(web, #"{"v":1,"id":"p4","method":"getAppInfo","params":{}}"#)
        let reply = try await nextReply(web)
        XCTAssertEqual(errorCode(reply), "denied")
    }

    func testTheSsfwChannelIgnoresABodyThatIsNotAString() async throws {
        let (web, delegate) = try await loadPage(bridge: bridge, view: "setup", base: "ssgview://app/setup/")
        defer { withExtendedLifetime(delegate) {} }
        _ = await evalString(web, #"window.webkit.messageHandlers.ssfw.postMessage({v:1}); ''"#)
        await postEnvelope(web, #"{"v":1,"id":"p5","method":"getAppInfo","params":{}}"#)
        let reply = try await nextReply(web)
        XCTAssertEqual(reply["id"] as? String, "p5")
    }

    func testTheSetupAndWizardWindowsHaveNoLegacyChannel() async throws {
        for view in ["setup", "wizard"] {
            let (web, delegate) = try await loadPage(bridge: bridge, view: view, base: "ssgview://app/\(view)/")
            defer { withExtendedLifetime(delegate) {} }
            let handlers = await evalString(
                web,
                """
                ['ssfw', 'ssfwReady', 'ssgrpc'].map(function (n) { return n + ':' + typeof window.webkit.messageHandlers[n]; }).join(',')
                """)
            XCTAssertEqual(
                handlers, "ssfw:object,ssfwReady:object,ssgrpc:undefined",
                "\(view) has the contract channels and no ssgrpc")
        }
    }

    func testTheConfigurationAddsTheSsfwHandler() {
        let config = bridge.configuration(for: "wizard")
        XCTAssertEqual(RPCBridge.ssfwChannelName, "ssfw")
        XCTAssertNotNil(config.userContentController)
    }

}

extension SsfwGateway {
    func legacyCall(window: String, origin: String, id: String, method: String, params: [String: Any]) async throws -> Any {
        let request: [String: Any] = ["v": ssfwProtocolVersion, "id": id, "method": method, "params": params]
        guard JSONSerialization.isValidJSONObject(request) else { throw RPCError("the request is not JSON") }
        let reply = await dispatch(JSON.string(request), window: window, origin: origin)
        guard let envelope = JSON.parse(reply) as? [String: Any] else { throw RPCError("the bridge reply is not JSON") }
        if envelope["ok"] as? Bool == true { return envelope["result"] ?? NSNull() }
        let error = envelope["error"] as? [String: Any]
        throw RPCError((error?["message"] as? String) ?? "the call failed")
    }
}
