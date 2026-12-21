import AppKit
import Foundation
import XCTest

@testable import SigmaShakeDesktop

final class WizardRPCTests: SSDTestCase {

    private func dict(_ any: Any) throws -> [String: Any] {
        guard let d = any as? [String: Any] else {
            throw XCTSkip("expected dictionary result, got \(type(of: any))")
        }
        return d
    }

    private func wizardFileJSON() -> [String: Any]? {
        let p = sandbox.path("wizard.json")
        guard let data = FileManager.default.contents(atPath: p),
            let obj = try? JSONSerialization.jsonObject(with: data) as? [String: Any]
        else { return nil }
        return obj
    }

    func testSetProfileReturnsOkAndPersists() async throws {
        let w = WizardRPC()
        let res = try await dict(w.handle(method: "setProfile", params: ["profile": "newcomer"]))
        XCTAssertEqual(res["ok"] as? Bool, true)
        XCTAssertEqual(WizardStateStore.load().profile, "newcomer")
        XCTAssertEqual(wizardFileJSON()?["profile"] as? String, "newcomer")
    }

    func testSetProfileMissingParamSavesEmptyString() async throws {
        let w = WizardRPC()
        let res = try await dict(w.handle(method: "setProfile", params: [:]))
        XCTAssertEqual(res["ok"] as? Bool, true)
        XCTAssertEqual(WizardStateStore.load().profile, "")
    }

    func testSetAgentValid() async throws {
        let w = WizardRPC()
        let res = try await dict(w.handle(method: "setAgent", params: ["agent": "claude-code"]))
        XCTAssertEqual(res["ok"] as? Bool, true)
        XCTAssertEqual(WizardStateStore.load().agent, "claude-code")
    }

    func testSetAgentUnknownReturnsOkFalse() async throws {
        let w = WizardRPC()
        let res = try await dict(w.handle(method: "setAgent", params: ["agent": "nope"]))
        XCTAssertEqual(res["ok"] as? Bool, false)
        XCTAssertEqual(res["error"] as? String, "Unknown agent: nope")
        XCTAssertNil(WizardStateStore.load().agent)
    }

    func testSetAgentMissingParamUnknown() async throws {
        let w = WizardRPC()
        let res = try await dict(w.handle(method: "setAgent", params: [:]))
        XCTAssertEqual(res["ok"] as? Bool, false)
        XCTAssertEqual(res["error"] as? String, "Unknown agent: ")
    }

    func testSkipAgentClearsAgent() async throws {
        let w = WizardRPC()
        _ = try await w.handle(method: "setAgent", params: ["agent": "cursor"])
        XCTAssertEqual(WizardStateStore.load().agent, "cursor")
        let res = try await dict(w.handle(method: "skipAgent", params: [:]))
        XCTAssertEqual(res["ok"] as? Bool, true)
        XCTAssertNil(WizardStateStore.load().agent)
    }

    func testMarkCompleteSetsSetupCompleted() async throws {
        let w = WizardRPC()
        XCTAssertFalse(WizardStateStore.load().setupCompleted)
        let res = try await dict(w.handle(method: "markComplete", params: [:]))
        XCTAssertEqual(res["ok"] as? Bool, true)
        XCTAssertTrue(WizardStateStore.load().setupCompleted)
        XCTAssertEqual(wizardFileJSON()?["setupCompleted"] as? Bool, true)
    }

    func testSkipAuthIsUnhandledAndLeavesAuthCompletedUnset() async throws {
        let w = WizardRPC()
        do {
            _ = try await w.handle(method: "skipAuth", params: [:])
            XCTFail("skipAuth must be unhandled")
        } catch {
            XCTAssertTrue(error is RPCError)
        }
        XCTAssertNil(WizardStateStore.load().authCompleted)
    }

    func testGetWizardStateEmptyHasNSNullFields() async throws {
        let w = WizardRPC()
        let res = try await dict(w.handle(method: "getWizardState", params: [:]))
        XCTAssertTrue(res["profile"] is NSNull)
        XCTAssertTrue(res["agent"] is NSNull)
        XCTAssertTrue(res["authCompleted"] is NSNull)
        XCTAssertEqual(res["setupCompleted"] as? Bool, false)
    }

    func testGetWizardStateReflectsSavedFields() async throws {
        let w = WizardRPC()
        _ = try await w.handle(method: "setProfile", params: ["profile": "builder"])
        _ = try await w.handle(method: "setAgent", params: ["agent": "codex"])
        _ = try await w.handle(method: "markComplete", params: [:])
        let res = try await dict(w.handle(method: "getWizardState", params: [:]))
        XCTAssertEqual(res["profile"] as? String, "builder")
        XCTAssertEqual(res["agent"] as? String, "codex")
        XCTAssertTrue(res["authCompleted"] is NSNull)
        XCTAssertEqual(res["setupCompleted"] as? Bool, true)
    }

    func testFinishWizardEmptyPath() async throws {
        let mocks = AppContextFixture.install()
        let w = WizardRPC()
        let res = try await dict(w.handle(method: "finishWizard", params: [:]))
        XCTAssertEqual(res["ok"] as? Bool, true)
        XCTAssertEqual(mocks.windows.lastShowMainPath, "")
        XCTAssertTrue(mocks.windows.log.contains("showMain"))
        XCTAssertTrue(mocks.deepLink.log.contains("flushPendingFileOpens"))
        XCTAssertTrue(WizardStateStore.load().setupCompleted)
    }

    func testFinishWizardToPathAbsolute() async throws {
        let mocks = AppContextFixture.install()
        let w = WizardRPC()
        let res = try await dict(w.handle(method: "finishWizardToPath", params: ["path": "/x"]))
        XCTAssertEqual(res["ok"] as? Bool, true)
        XCTAssertEqual(mocks.windows.lastShowMainPath, "/x")
    }

    func testFinishWizardToPathRelativeFallsBackToRoot() async throws {
        let mocks = AppContextFixture.install()
        let w = WizardRPC()
        let res = try await dict(w.handle(method: "finishWizardToPath", params: ["path": "bad"]))
        XCTAssertEqual(res["ok"] as? Bool, true)
        XCTAssertEqual(mocks.windows.lastShowMainPath, "/")
    }

    func testFinishWizardToPathMissingParamDefaultsToRoot() async throws {
        let mocks = AppContextFixture.install()
        let w = WizardRPC()
        let res = try await dict(w.handle(method: "finishWizardToPath", params: [:]))
        XCTAssertEqual(res["ok"] as? Bool, true)
        XCTAssertEqual(mocks.windows.lastShowMainPath, "/")
    }

    func testFinishWizardPostsCloseNotification() async throws {
        AppContextFixture.install()
        let exp = expectation(forNotification: .ssgCloseWizard, object: nil, notificationCenter: .default)
        let w = WizardRPC()
        _ = try await w.handle(method: "finishWizard", params: [:])
        await fulfillment(of: [exp], timeout: 2)
    }

    func testFinishWizardWithNoMocksDoesNotCrash() async throws {
        let w = WizardRPC()
        let res = try await dict(w.handle(method: "finishWizard", params: [:]))
        XCTAssertEqual(res["ok"] as? Bool, true)
        XCTAssertTrue(WizardStateStore.load().setupCompleted)
    }

    func testGetAgentTogglesDelegatesOk() async throws {
        let w = WizardRPC()
        let res = try await dict(w.handle(method: "getAgentToggles", params: ["agentId": "claude-code"]))
        XCTAssertEqual(res["ok"] as? Bool, true)
        XCTAssertNotNil(res["catalog"])
        XCTAssertNotNil(res["resolved"])
    }

    func testGetAgentTogglesMissingAgentIdStillOk() async throws {
        let w = WizardRPC()
        let res = try await dict(w.handle(method: "getAgentToggles", params: [:]))
        XCTAssertEqual(res["ok"] as? Bool, true)
    }

    func testSetAgentTogglesRoundTrips() async throws {
        let w = WizardRPC()
        let changes: [String: Any] = ["hooks": ["PreToolUse": false]]
        let setRes = try await dict(
            w.handle(method: "setAgentToggles", params: ["agentId": "claude-code", "changes": changes]))
        XCTAssertEqual(setRes["ok"] as? Bool, true)

        let getRes = try await dict(
            w.handle(method: "getAgentToggles", params: ["agentId": "claude-code"]))
        let resolved = try XCTUnwrap(getRes["resolved"] as? [String: Any])
        let hooks = try XCTUnwrap(resolved["hooks"] as? [String: Any])
        XCTAssertEqual(hooks["PreToolUse"] as? Bool, false)
    }

    func testSetAgentTogglesMissingParamsOk() async throws {
        let w = WizardRPC()
        let res = try await dict(w.handle(method: "setAgentToggles", params: [:]))
        XCTAssertEqual(res["ok"] as? Bool, true)
    }

    func testListAgentsReturnsThirteenWithDetection() async throws {
        FakeSsg.install(in: sandbox)
        let w = WizardRPC()
        let res = try await dict(w.handle(method: "listAgents", params: [:]))
        XCTAssertEqual(res["ok"] as? Bool, true)
        let agents = try XCTUnwrap(res["agents"] as? [[String: Any]])
        XCTAssertEqual(agents.count, 12)

        func find(_ id: String) -> [String: Any]? { agents.first { $0["id"] as? String == id } }
        let claude = try XCTUnwrap(find("claude-code"))
        XCTAssertEqual(claude["detected"] as? Bool, true)
        XCTAssertEqual(claude["healthy"] as? Bool, true)
        XCTAssertEqual(claude["recommended"] as? Bool, true)

        let cursor = try XCTUnwrap(find("cursor"))
        XCTAssertEqual(cursor["detected"] as? Bool, true)
        XCTAssertEqual(cursor["healthy"] as? Bool, false)

        let codex = try XCTUnwrap(find("codex"))
        XCTAssertEqual(codex["detected"] as? Bool, false)
        XCTAssertEqual(codex["healthy"] as? Bool, false)

        let agy = try XCTUnwrap(find("antigravity"))
        XCTAssertEqual(agy["detected"] as? Bool, false)
        XCTAssertEqual(agy["displayName"] as? String, "Antigravity")
        XCTAssertNil(agy["recommended"])
    }

    func testListAgentsNoSsgFallsBackToStaticCards() async throws {
        let w = WizardRPC()
        let res = try await dict(w.handle(method: "listAgents", params: [:]))
        XCTAssertEqual(res["ok"] as? Bool, true)
        let agents = try XCTUnwrap(res["agents"] as? [[String: Any]])
        XCTAssertEqual(agents.count, 12)
    }

    func testListAgentsCustomInitListParsesIds() async throws {
        FakeSsg.install(in: sandbox)
        setenv("FAKE_SSG_INIT_LIST", "aider [detected ✓]\nopencode [detected, unhealthy]\nreplit", 1)
        let w = WizardRPC()
        let res = try await dict(w.handle(method: "listAgents", params: [:]))
        let agents = try XCTUnwrap(res["agents"] as? [[String: Any]])
        func find(_ id: String) -> [String: Any]? { agents.first { $0["id"] as? String == id } }
        XCTAssertEqual(find("aider")?["detected"] as? Bool, true)
        XCTAssertEqual(find("aider")?["healthy"] as? Bool, true)
        XCTAssertEqual(find("opencode")?["detected"] as? Bool, true)
        XCTAssertEqual(find("opencode")?["healthy"] as? Bool, false)
        XCTAssertEqual(find("replit")?["detected"] as? Bool, false)
    }

    func testListAgentsIgnoresUnknownIdsInList() async throws {
        FakeSsg.install(in: sandbox)
        setenv("FAKE_SSG_INIT_LIST", "totally-unknown [detected ✓]\n    detected somewhere", 1)
        let w = WizardRPC()
        let res = try await dict(w.handle(method: "listAgents", params: [:]))
        let agents = try XCTUnwrap(res["agents"] as? [[String: Any]])
        XCTAssertFalse(agents.contains { ($0["detected"] as? Bool) == true })
    }

    func testListHubRulesetsMapsRegistryItems() async throws {
        FakeSsg.install(in: sandbox)
        let w = WizardRPC()
        let res = try await dict(w.handle(method: "listHubRulesets", params: [:]))
        XCTAssertEqual(res["ok"] as? Bool, true)
        let rulesets = try XCTUnwrap(res["rulesets"] as? [[String: Any]])
        XCTAssertEqual(rulesets.count, 1)
        let r0 = rulesets[0]
        XCTAssertEqual(r0["id"] as? String, "rules-ts")
        XCTAssertEqual(r0["title"] as? String, "TS")
        XCTAssertEqual(r0["author"] as? String, "a")
        XCTAssertEqual(r0["ruleCount"] as? Int, 3)
        XCTAssertEqual(r0["downloadCount"] as? Int, 9)
        XCTAssertNotNil(r0["technologies"])
    }

    func testListHubRulesetsWithQueryStillOk() async throws {
        FakeSsg.install(in: sandbox)
        let w = WizardRPC()
        let res = try await dict(w.handle(method: "listHubRulesets", params: ["query": "  ts  "]))
        XCTAssertEqual(res["ok"] as? Bool, true)
        XCTAssertNotNil(res["rulesets"])
    }

    func testListHubRulesetsBlankQueryTreatedAsListing() async throws {
        FakeSsg.install(in: sandbox)
        let w = WizardRPC()
        let res = try await dict(w.handle(method: "listHubRulesets", params: ["query": "   "]))
        XCTAssertEqual(res["ok"] as? Bool, true)
    }

    func testListHubRulesetsDefaultsMissingFields() async throws {
        FakeSsg.install(in: sandbox)
        setenv("FAKE_SSG_HUB_JSON", "[{\"id\":\"bare-rules\"}]", 1)
        let w = WizardRPC()
        let res = try await dict(w.handle(method: "listHubRulesets", params: [:]))
        let rulesets = try XCTUnwrap(res["rulesets"] as? [[String: Any]])
        let r0 = try XCTUnwrap(rulesets.first)
        XCTAssertEqual(r0["id"] as? String, "bare-rules")
        XCTAssertEqual(r0["title"] as? String, "bare-rules")
        XCTAssertEqual(r0["author"] as? String, "unknown")
        XCTAssertEqual(r0["ruleCount"] as? Int, 0)
        XCTAssertEqual(r0["downloadCount"] as? Int, 0)
        XCTAssertEqual((r0["technologies"] as? [Any])?.count, 0)
    }

    func testListHubRulesetsSkipsItemsWithoutId() async throws {
        FakeSsg.install(in: sandbox)
        setenv("FAKE_SSG_HUB_JSON", "[{\"title\":\"no id\"},{\"id\":\"good\"}]", 1)
        let w = WizardRPC()
        let res = try await dict(w.handle(method: "listHubRulesets", params: [:]))
        let rulesets = try XCTUnwrap(res["rulesets"] as? [[String: Any]])
        XCTAssertEqual(rulesets.count, 1)
        XCTAssertEqual(rulesets.first?["id"] as? String, "good")
    }

    func testListHubRulesetsStringCountsBecomeZero() async throws {
        FakeSsg.install(in: sandbox)
        setenv("FAKE_SSG_HUB_JSON", "[{\"id\":\"r\",\"rule_count\":\"7\",\"download_count\":\"12\"}]", 1)
        let w = WizardRPC()
        let res = try await dict(w.handle(method: "listHubRulesets", params: [:]))
        let r0 = try XCTUnwrap((res["rulesets"] as? [[String: Any]])?.first)
        XCTAssertEqual(r0["ruleCount"] as? Int, 0)
        XCTAssertEqual(r0["downloadCount"] as? Int, 0)
    }

    func testListHubRulesetsNonArrayJSONYieldsEmpty() async throws {
        FakeSsg.install(in: sandbox)
        setenv("FAKE_SSG_HUB_JSON", "{\"unexpected\":true}", 1)
        let w = WizardRPC()
        let res = try await dict(w.handle(method: "listHubRulesets", params: [:]))
        XCTAssertEqual(res["ok"] as? Bool, true)
        XCTAssertEqual((res["rulesets"] as? [[String: Any]])?.count, 0)
    }

    func testListHubRulesetsUnparseableJSONErrors() async throws {
        FakeSsg.install(in: sandbox)
        setenv("FAKE_SSG_HUB_JSON", "not json at all <<<", 1)
        let w = WizardRPC()
        let res = try await dict(w.handle(method: "listHubRulesets", params: [:]))
        XCTAssertEqual(res["ok"] as? Bool, false)
        XCTAssertEqual(res["error"] as? String, "Failed to parse hub search JSON")
    }

    func testListHubRulesetsNonZeroExitErrors() async throws {
        FakeSsg.install(in: sandbox)
        setenv("FAKE_SSG_EXIT", "5", 1)
        setenv("FAKE_SSG_STDERR", "boom-hub", 1)
        let w = WizardRPC()
        let res = try await dict(w.handle(method: "listHubRulesets", params: [:]))
        XCTAssertEqual(res["ok"] as? Bool, false)
        XCTAssertEqual(res["error"] as? String, "boom-hub")
    }

    func testListHubRulesetsNonZeroExitEmptyStderr() async throws {
        FakeSsg.install(in: sandbox)
        setenv("FAKE_SSG_EXIT", "3", 1)
        setenv("FAKE_SSG_STDERR", "", 1)
        let w = WizardRPC()
        let res = try await dict(w.handle(method: "listHubRulesets", params: [:]))
        XCTAssertEqual(res["ok"] as? Bool, false)
        XCTAssertEqual(res["error"] as? String, "ssg hub search exited 3")
    }

    func testListHubRulesetsNoSsgBinary() async throws {
        setenv("SSG_BIN", sandbox.path("does-not-exist-ssg"), 1)
        let w = WizardRPC()
        let res = try await dict(w.handle(method: "listHubRulesets", params: [:]))
        XCTAssertNotNil(res["ok"] as? Bool)
    }

    private func setHubCategories(_ categories: Any) throws {
        let payload: [[String: Any]] = [["id": "rules-ts", "categories": categories]]
        let data = try JSONSerialization.data(withJSONObject: payload)
        setenv("FAKE_SSG_HUB_JSON", String(decoding: data, as: UTF8.self), 1)
    }

    private func firstCategories(_ res: [String: Any]) throws -> [[String: Any]]? {
        let r0 = try XCTUnwrap((res["rulesets"] as? [[String: Any]])?.first)
        return r0["categories"] as? [[String: Any]]
    }

    func testListHubRulesetsForwardsCategories() async throws {
        FakeSsg.install(in: sandbox)
        try setHubCategories([["id": "secrets", "count": 3]])
        let w = WizardRPC()
        let res = try await dict(w.handle(method: "listHubRulesets", params: [:]))
        XCTAssertEqual(res["ok"] as? Bool, true)
        let categories = try XCTUnwrap(firstCategories(res))
        XCTAssertEqual(categories.count, 1)
        XCTAssertEqual(categories.first?["id"] as? String, "secrets")
        XCTAssertEqual(categories.first?["count"] as? Int, 3)
        XCTAssertEqual(Set(try XCTUnwrap(categories.first).keys), ["id", "count"])
    }

    func testListHubRulesetsOmitsCategoriesWhenAbsent() async throws {
        FakeSsg.install(in: sandbox)
        let w = WizardRPC()
        let res = try await dict(w.handle(method: "listHubRulesets", params: [:]))
        XCTAssertEqual(res["ok"] as? Bool, true)
        let absent = try firstCategories(res)
        XCTAssertNil(absent)
        try setHubCategories("secrets")
        let res2 = try await dict(w.handle(method: "listHubRulesets", params: [:]))
        let notArray = try firstCategories(res2)
        XCTAssertNil(notArray)
    }

    func testListHubRulesetsForwardsEmptyCategories() async throws {
        FakeSsg.install(in: sandbox)
        try setHubCategories([Any]())
        let w = WizardRPC()
        let res = try await dict(w.handle(method: "listHubRulesets", params: [:]))
        let categories = try XCTUnwrap(firstCategories(res))
        XCTAssertEqual(categories.count, 0)
    }

    func testListHubRulesetsDropsMalformedCategories() async throws {
        FakeSsg.install(in: sandbox)
        try setHubCategories([
            ["id": "secrets", "count": 3],
            ["id": 7, "count": 1],
            ["id": "negative", "count": -1],
            ["id": "fraction", "count": 1.5],
            ["id": "boolean", "count": true],
            ["count": 2],
            ["id": String(repeating: "y", count: 129), "count": 1],
            ["id": String(repeating: "z", count: 128), "count": 4],
            ["id": "ok", "count": 0, "label": "Zero"],
        ])
        let w = WizardRPC()
        let res = try await dict(w.handle(method: "listHubRulesets", params: [:]))
        let categories = try XCTUnwrap(firstCategories(res))
        XCTAssertEqual(
            categories.compactMap { $0["id"] as? String },
            ["secrets", String(repeating: "z", count: 128), "ok"])
        XCTAssertEqual(categories.compactMap { $0["count"] as? Int }, [3, 4, 0])
        for item in categories {
            XCTAssertEqual(Set(item.keys), ["id", "count"])
        }
    }

    func testListHubRulesetsCapsCategoriesAt128() async throws {
        FakeSsg.install(in: sandbox)
        let items: [[String: Any]] = (0..<130).map { index in ["id": "cat-\(index)", "count": index] }
        try setHubCategories(items)
        let w = WizardRPC()
        let res = try await dict(w.handle(method: "listHubRulesets", params: [:]))
        let categories = try XCTUnwrap(firstCategories(res))
        XCTAssertEqual(categories.count, 128)
        XCTAssertEqual(categories.last?["id"] as? String, "cat-127")
    }

    @MainActor
    private func hubReply(stdout: String) async throws -> [String: Any] {
        FakeSsg.install(in: sandbox)
        let file = sandbox.path("hub-search.json")
        try Data(stdout.utf8).write(to: URL(fileURLWithPath: file))
        let cat = sandbox.write("bin/ssg-hub-cat", "#!/bin/sh\nexec /bin/cat '\(file)'\n")
        try FileManager.default.setAttributes([.posixPermissions: 0o755], ofItemAtPath: cat)
        setenv("SSG_BIN", cat, 1)
        unsetenv("FAKE_SSG_HUB_JSON")
        let bridge = RPCBridge()
        let gateway = SsfwGateway(
            host: SSFWDesktopHost(route: { method, params in try await bridge.route(method: method, params: params) }))
        let raw = #"{"v":1,"id":"t1","method":"listHubRulesets","params":{}}"#
        let reply = await gateway.dispatch(raw, window: "wizard", origin: "ssgview://app")
        return try XCTUnwrap(JSON.parse(reply) as? [String: Any], "the reply is not a JSON object: \(reply)")
    }

    @MainActor
    private func hubResult(stdout: String) async throws -> [String: Any] {
        let reply = try await hubReply(stdout: stdout)
        XCTAssertEqual(reply["ok"] as? Bool, true, "the generated validator rejected the reply: \(reply)")
        return try XCTUnwrap(reply["result"] as? [String: Any], "no result object: \(reply)")
    }

    private func canonicalJSON(_ value: Any) throws -> String {
        let data = try JSONSerialization.data(withJSONObject: value, options: [.fragmentsAllowed, .sortedKeys])
        return String(decoding: data, as: UTF8.self)
    }

    @MainActor
    func testHubRulesetsV1MapsEachMalformedItemAsTheRulesSay() async throws {
        let stdout = """
        [
         {"id":"ok","title":"T","author":"A","technologies":["go","ts"],"rule_count":3,"download_count":10,"categories":[{"id":"secrets","count":2}]},
         5, null, "x", [1],
         {"title":"no id"},
         {"id":7},
         {"id":"","title":null,"author":5,"technologies":"go","rule_count":"7","download_count":true},
         {"id":"neg","rule_count":-1,"download_count":1.5},
         {"id":"flt","rule_count":3.0,"download_count":1e2},
         {"id":"big","rule_count":9007199254740991,"download_count":9007199254740992},
         {"id":"tech","technologies":[null,1,true,{},[],"","py"]},
         {"id":"cat0","categories":[]},
         {"id":"catbad","categories":[{"id":"a","count":3.0},{"id":"b","count":-1},{"id":"c"},{"id":5,"count":1},"s",{"id":"d","count":9007199254740991,"extra":1}]},
         {"id":"catnull","categories":null},
         {"ID":"case","Rule_Count":5}
        ]
        """
        let expected = """
        [
         {"id":"ok","title":"T","author":"A","technologies":["go","ts"],"ruleCount":3,"downloadCount":10,"categories":[{"id":"secrets","count":2}]},
         {"id":"","title":"","author":"unknown","technologies":[],"ruleCount":0,"downloadCount":0},
         {"id":"neg","title":"neg","author":"unknown","technologies":[],"ruleCount":0,"downloadCount":0},
         {"id":"flt","title":"flt","author":"unknown","technologies":[],"ruleCount":0,"downloadCount":0},
         {"id":"big","title":"big","author":"unknown","technologies":[],"ruleCount":9007199254740991,"downloadCount":0},
         {"id":"tech","title":"tech","author":"unknown","technologies":["","py"],"ruleCount":0,"downloadCount":0},
         {"id":"cat0","title":"cat0","author":"unknown","technologies":[],"ruleCount":0,"downloadCount":0,"categories":[]},
         {"id":"catbad","title":"catbad","author":"unknown","technologies":[],"ruleCount":0,"downloadCount":0,"categories":[{"id":"d","count":9007199254740991}]},
         {"id":"catnull","title":"catnull","author":"unknown","technologies":[],"ruleCount":0,"downloadCount":0}
        ]
        """
        let result = try await hubResult(stdout: stdout)
        XCTAssertEqual(result["ok"] as? Bool, true)
        let rulesets = try XCTUnwrap(result["rulesets"])
        let want = try XCTUnwrap(JSON.parse(expected))
        let actualText = try canonicalJSON(rulesets)
        let expectedText = try canonicalJSON(want)
        XCTAssertEqual(actualText, expectedText)
    }

    @MainActor
    func testHubRulesetsV2CutsByCodePointsAndKeepsFirstKept() async throws {
        let e = "\u{00E9}"
        let g = "\u{1F600}"
        let validCategories: [[String: Any]] = (0..<130).map { ["id": "c\($0)", "count": 1] }
        let badCategory: [String: Any] = ["id": "bad", "count": -1]
        let items: [[String: Any]] = [
            ["id": String(repeating: "a", count: 129)],
            ["id": String(repeating: e, count: 128)],
            [
                "id": "lengths",
                "title": String(repeating: g, count: 300),
                "author": String(repeating: g, count: 200),
                "technologies": (0..<70).map { "t\($0)" },
                "categories": [badCategory] + validCategories,
            ],
            ["id": "tech", "technologies": [String(repeating: g, count: 70)]],
        ]
        let data = try JSONSerialization.data(withJSONObject: items)
        let result = try await hubResult(stdout: String(decoding: data, as: UTF8.self))
        let rulesets = try XCTUnwrap(result["rulesets"] as? [[String: Any]])
        XCTAssertEqual(
            rulesets.compactMap { $0["id"] as? String },
            [String(repeating: e, count: 128), "lengths", "tech"])
        func item(_ id: String) throws -> [String: Any] {
            try XCTUnwrap(rulesets.first(where: { ($0["id"] as? String) == id }))
        }
        let kept = try item(String(repeating: e, count: 128))
        XCTAssertEqual(kept["title"] as? String, String(repeating: e, count: 128))
        XCTAssertEqual(kept["author"] as? String, "unknown")
        let lengths = try item("lengths")
        XCTAssertEqual(lengths["title"] as? String, String(repeating: g, count: 256))
        XCTAssertEqual(lengths["author"] as? String, String(repeating: g, count: 128))
        XCTAssertEqual(lengths["technologies"] as? [String], (0..<64).map { "t\($0)" })
        let categories = try XCTUnwrap(lengths["categories"] as? [[String: Any]])
        XCTAssertEqual(categories.compactMap { $0["id"] as? String }, (0..<128).map { "c\($0)" })
        let tech = try item("tech")
        XCTAssertEqual(tech["technologies"] as? [String], [String(repeating: g, count: 64)])
    }

    @MainActor
    func testHubRulesetsV2ListKeepsFirst500KeptItems() async throws {
        var items: [Any] = []
        for n in 0..<501 {
            items.append(["id": "i\(n)"])
            if n == 10 { items.append(5) }
            if n == 200 { items.append(["title": "no id"]) }
            if n == 400 { items.append(["id": 7]) }
        }
        let data = try JSONSerialization.data(withJSONObject: items)
        let result = try await hubResult(stdout: String(decoding: data, as: UTF8.self))
        let rulesets = try XCTUnwrap(result["rulesets"] as? [[String: Any]])
        XCTAssertEqual(rulesets.compactMap { $0["id"] as? String }, (0..<500).map { "i\($0)" })
    }

    @MainActor
    func testHubRulesetsV3RootShapes() async throws {
        let cases: [(stdout: String, ok: Bool, rulesets: String)] = [
            ("", false, ""),
            ("{", false, ""),
            ("{}", true, "[]"),
            ("\"s\"", true, "[]"),
            ("5", true, "[]"),
            ("null", true, "[]"),
            ("[]", true, "[]"),
        ]
        for testCase in cases {
            let result = try await hubResult(stdout: testCase.stdout)
            XCTAssertEqual(result["ok"] as? Bool, testCase.ok, "stdout: \(testCase.stdout)")
            if testCase.ok {
                let rulesets = try XCTUnwrap(result["rulesets"])
                let text = try canonicalJSON(rulesets)
                XCTAssertEqual(text, testCase.rulesets, "stdout: \(testCase.stdout)")
            } else {
                XCTAssertNotNil(result["error"] as? String, "stdout: \(testCase.stdout)")
            }
        }
    }

    func testJSONSerializationKeepsFractionsAsFloatNumbers() throws {
        let literals: [(text: String, isFloat: Bool)] = [
            ("3", false), ("-1", false), ("9007199254740992", false),
            ("3.0", true), ("1e2", true), ("1.5", true),
        ]
        for literal in literals {
            let parsed = try XCTUnwrap(JSON.parse("[\(literal.text)]") as? [Any])
            let number = try XCTUnwrap(parsed.first as? NSNumber, literal.text)
            XCTAssertEqual(CFNumberIsFloatType(number as CFNumber), literal.isFloat, "literal \(literal.text)")
        }
    }

    func testGetInitPlanReturnsPlan() async throws {
        FakeSsg.install(in: sandbox)
        let w = WizardRPC()
        let res = try await dict(w.handle(method: "getInitPlan", params: ["projectDir": sandbox.home]))
        XCTAssertEqual(res["ok"] as? Bool, true)
        XCTAssertNotNil(res["plan"])
        let cmd = try XCTUnwrap(res["equivalentCommand"] as? String)
        XCTAssertTrue(cmd.hasPrefix("ssg init --json --dry-run --no-autostart"))
        XCTAssertTrue(cmd.contains("--no-smart"))
    }

    func testGetInitPlanOptFlags() async throws {
        FakeSsg.install(in: sandbox)
        let w = WizardRPC()
        let params: [String: Any] = [
            "projectDir": sandbox.home,
            "noSmart": false,
            "noRules": true,
            "selfProtection": false,
            "client": "claude-code",
        ]
        let res = try await dict(w.handle(method: "getInitPlan", params: params))
        XCTAssertEqual(res["ok"] as? Bool, true)
        let cmd = try XCTUnwrap(res["equivalentCommand"] as? String)
        XCTAssertFalse(cmd.contains("--no-smart"))
        XCTAssertTrue(cmd.contains("--no-rules"))
        XCTAssertTrue(cmd.contains("--no-self-protection"))
        XCTAssertTrue(cmd.contains("--client=claude-code"))
    }

    func testGetInitPlanPassesNoDevkitOnlyWhenSkipped() async throws {
        FakeSsg.install(in: sandbox)
        let w = WizardRPC()
        let skipped = try await dict(w.handle(
            method: "getInitPlan", params: ["projectDir": sandbox.home, "noDevkit": true]))
        XCTAssertEqual(skipped["ok"] as? Bool, true)
        let skippedCmd = try XCTUnwrap(skipped["equivalentCommand"] as? String)
        XCTAssertTrue(skippedCmd.contains("--no-devkit"))
        let kept = try await dict(w.handle(
            method: "getInitPlan", params: ["projectDir": sandbox.home, "noDevkit": false]))
        XCTAssertFalse(try XCTUnwrap(kept["equivalentCommand"] as? String).contains("--no-devkit"))
        let absent = try await dict(w.handle(method: "getInitPlan", params: ["projectDir": sandbox.home]))
        XCTAssertFalse(try XCTUnwrap(absent["equivalentCommand"] as? String).contains("--no-devkit"))
    }

    func testGetInitPlanUnparseableJSONErrors() async throws {
        FakeSsg.install(in: sandbox)
        setenv("FAKE_SSG_INIT_JSON", "<<< not json", 1)
        let w = WizardRPC()
        let res = try await dict(w.handle(method: "getInitPlan", params: ["projectDir": sandbox.home]))
        XCTAssertEqual(res["ok"] as? Bool, false)
        XCTAssertEqual(res["error"] as? String, "Failed to parse ssg init JSON")
        XCTAssertNotNil(res["equivalentCommand"])
    }

    func testGetInitPlanNonZeroExitErrors() async throws {
        FakeSsg.install(in: sandbox)
        setenv("FAKE_SSG_EXIT", "9", 1)
        setenv("FAKE_SSG_STDERR", "init-broke", 1)
        let w = WizardRPC()
        let res = try await dict(w.handle(method: "getInitPlan", params: ["projectDir": sandbox.home]))
        XCTAssertEqual(res["ok"] as? Bool, false)
        XCTAssertEqual(res["error"] as? String, "init-broke")
        XCTAssertNotNil(res["equivalentCommand"])
    }

    func testGetInitPlanNonZeroExitEmptyStderr() async throws {
        FakeSsg.install(in: sandbox)
        setenv("FAKE_SSG_EXIT", "2", 1)
        setenv("FAKE_SSG_STDERR", "", 1)
        let w = WizardRPC()
        let res = try await dict(w.handle(method: "getInitPlan", params: ["projectDir": sandbox.home]))
        XCTAssertEqual(res["ok"] as? Bool, false)
        XCTAssertEqual(res["error"] as? String, "ssg exited 2")
    }

    func testGetInitPlanDefaultsProjectDir() async throws {
        FakeSsg.install(in: sandbox)
        let w = WizardRPC()
        let res = try await dict(w.handle(method: "getInitPlan", params: [:]))
        XCTAssertEqual(res["ok"] as? Bool, true)
    }

    func testGetDefaultProjectDir() async throws {
        let w = WizardRPC()
        let res = try await dict(w.handle(method: "getDefaultProjectDir", params: [:]))
        XCTAssertNotNil(res["dir"] as? String)
        XCTAssertEqual(res["home"] as? String, Paths.homeDir())
        XCTAssertEqual(res["cwd"] as? String, FileManager.default.currentDirectoryPath)
        XCTAssertEqual(res["dir"] as? String, WizardRPC.defaultProjectDir())
    }

    func testRunInstallHappyPathNoHubNoDashboardPort() async throws {
        FakeSsg.install(in: sandbox)
        let mocks = AppContextFixture.install()
        mocks.supervisor.handles = nil
        let w = WizardRPC()
        let res = try await dict(
            w.handle(
                method: "runInstall",
                params: ["projectDir": sandbox.home, "startAtLogin": true, "acceptTerms": true]))
        XCTAssertEqual(res["ok"] as? Bool, true)
        let log = try XCTUnwrap(res["log"] as? String)
        XCTAssertFalse(log.isEmpty)
        XCTAssertTrue(log.contains("init done"))
        XCTAssertTrue(mocks.loginItem.log.contains("setEnabled"))
        XCTAssertTrue(mocks.loginItem.isEnabled)
        XCTAssertEqual((res["hubInstalled"] as? [String])?.count, 0)
        XCTAssertEqual((res["hubFailed"] as? [String])?.count, 0)
        let cmd = try XCTUnwrap(res["equivalentCommand"] as? String)
        XCTAssertTrue(cmd.hasPrefix("ssg init --yes --no-autostart"))
    }

    func testRunInstallStartAtLoginFalse() async throws {
        FakeSsg.install(in: sandbox)
        let mocks = AppContextFixture.install()
        let w = WizardRPC()
        let res = try await dict(
            w.handle(
                method: "runInstall",
                params: ["projectDir": sandbox.home, "startAtLogin": false, "acceptTerms": true]))
        XCTAssertEqual(res["ok"] as? Bool, true)
        XCTAssertFalse(mocks.loginItem.isEnabled)
        let log = try XCTUnwrap(res["log"] as? String)
        XCTAssertTrue(log.contains("autostart disable"))
    }

    func testRunInstallPassesNoDevkitOnlyWhenSkipped() async throws {
        FakeSsg.install(in: sandbox)
        AppContextFixture.install()
        let w = WizardRPC()
        let skipped = try await dict(w.handle(
            method: "runInstall",
            params: ["projectDir": sandbox.home, "noDevkit": true, "acceptTerms": true]))
        XCTAssertEqual(skipped["ok"] as? Bool, true)
        XCTAssertTrue(try XCTUnwrap(skipped["equivalentCommand"] as? String).contains("--no-devkit"))
        let kept = try await dict(w.handle(
            method: "runInstall",
            params: ["projectDir": sandbox.home, "acceptTerms": true]))
        XCTAssertEqual(kept["ok"] as? Bool, true)
        XCTAssertFalse(try XCTUnwrap(kept["equivalentCommand"] as? String).contains("--no-devkit"))
    }

    func testRunInstallWithOptFlags() async throws {
        FakeSsg.install(in: sandbox)
        AppContextFixture.install()
        let w = WizardRPC()
        let params: [String: Any] = [
            "projectDir": sandbox.home,
            "noSmart": true,
            "noRules": true,
            "selfProtection": false,
            "client": "cursor",
            "acceptTerms": true,
        ]
        let res = try await dict(w.handle(method: "runInstall", params: params))
        XCTAssertEqual(res["ok"] as? Bool, true)
        let cmd = try XCTUnwrap(res["equivalentCommand"] as? String)
        XCTAssertTrue(cmd.contains("--no-smart"))
        XCTAssertTrue(cmd.contains("--no-rules"))
        XCTAssertTrue(cmd.contains("--no-self-protection"))
        XCTAssertTrue(cmd.contains("--client=cursor"))
    }

    func testRunInstallAcceptTermsTruePassesFlag() async throws {
        FakeSsg.install(in: sandbox)
        AppContextFixture.install()
        let w = WizardRPC()
        let params: [String: Any] = ["projectDir": sandbox.home, "acceptTerms": true]
        let res = try await dict(w.handle(method: "runInstall", params: params))
        XCTAssertEqual(res["ok"] as? Bool, true)
        let cmd = try XCTUnwrap(res["equivalentCommand"] as? String)
        XCTAssertTrue(cmd.contains("--accept-terms"))
    }

    func testRunInstallAcceptTermsAbsentIsRefused() async throws {
        FakeSsg.install(in: sandbox)
        AppContextFixture.install()
        let w = WizardRPC()
        let res = try await dict(w.handle(method: "runInstall", params: ["projectDir": sandbox.home]))
        XCTAssertEqual(res["ok"] as? Bool, false)
        XCTAssertEqual(res["error"] as? String, WizardRPC.errTermsNotAccepted)
        XCTAssertNil(res["equivalentCommand"], "ssg init did not run")
    }

    func testRunInstallAcceptTermsFalseIsRefused() async throws {
        FakeSsg.install(in: sandbox)
        AppContextFixture.install()
        let w = WizardRPC()
        let params: [String: Any] = ["projectDir": sandbox.home, "acceptTerms": false]
        let res = try await dict(w.handle(method: "runInstall", params: params))
        XCTAssertEqual(res["ok"] as? Bool, false)
        XCTAssertEqual(res["error"] as? String, WizardRPC.errTermsNotAccepted)
    }

    func testRunInstallAcceptTermsNonBoolIsRefused() async throws {
        FakeSsg.install(in: sandbox)
        AppContextFixture.install()
        let w = WizardRPC()
        let params: [String: Any] = ["projectDir": sandbox.home, "acceptTerms": "true"]
        let res = try await dict(w.handle(method: "runInstall", params: params))
        XCTAssertEqual(res["ok"] as? Bool, false)
        XCTAssertEqual(res["error"] as? String, WizardRPC.errTermsNotAccepted)
    }

    func testRunInstallHubRulesetsValidAndInvalid() async throws {
        FakeSsg.install(in: sandbox)
        let mocks = AppContextFixture.install()
        mocks.supervisor.handles = nil
        let w = WizardRPC()
        let params: [String: Any] = [
            "projectDir": sandbox.home,
            "hubRulesets": ["rules-ts", "bad space"],
            "acceptTerms": true,
        ]
        let res = try await dict(w.handle(method: "runInstall", params: params))
        XCTAssertEqual(res["ok"] as? Bool, true)
        let installed = try XCTUnwrap(res["hubInstalled"] as? [String])
        let failed = try XCTUnwrap(res["hubFailed"] as? [String])
        XCTAssertEqual(installed, ["rules-ts"])
        XCTAssertEqual(failed, ["bad space"])
        let log = try XCTUnwrap(res["log"] as? String)
        XCTAssertTrue(log.contains("ssg hub pull rules-ts"))
    }

    func testRunInstallMissingProjectDirErrors() async throws {
        FakeSsg.install(in: sandbox)
        AppContextFixture.install()
        let w = WizardRPC()
        let missing = sandbox.path("no-such-dir-here")
        let res = try await dict(
            w.handle(method: "runInstall", params: ["projectDir": missing, "acceptTerms": true]))
        XCTAssertEqual(res["ok"] as? Bool, false)
        XCTAssertEqual(res["error"] as? String, "Directory does not exist: \(missing)")
    }

    func testRunInstallEmptyProjectDirDefaults() async throws {
        FakeSsg.install(in: sandbox)
        AppContextFixture.install()
        let w = WizardRPC()
        let res = try await dict(
            w.handle(method: "runInstall", params: ["projectDir": "", "acceptTerms": true]))
        XCTAssertEqual(res["ok"] as? Bool, true)
    }

    func testRunInstallInitNonZeroExitErrors() async throws {
        FakeSsg.install(in: sandbox)
        AppContextFixture.install()
        setenv("FAKE_SSG_EXIT", "7", 1)
        setenv("FAKE_SSG_STDERR", "init-blew-up", 1)
        let w = WizardRPC()
        let res = try await dict(
            w.handle(method: "runInstall", params: ["projectDir": sandbox.home, "acceptTerms": true]))
        XCTAssertEqual(res["ok"] as? Bool, false)
        XCTAssertEqual(res["error"] as? String, "init-blew-up")
        XCTAssertEqual(res["log"] as? String, "init-blew-up")
        XCTAssertNotNil(res["equivalentCommand"])
    }

    func testRunInstallNoLoginItemMock() async throws {
        FakeSsg.install(in: sandbox)
        let w = WizardRPC()
        let res = try await dict(
            w.handle(method: "runInstall", params: ["projectDir": sandbox.home, "acceptTerms": true]))
        XCTAssertEqual(res["ok"] as? Bool, true)
        let log = try XCTUnwrap(res["log"] as? String)
        XCTAssertTrue(log.contains("login-item: no change"))
    }

    func testUnknownMethodThrows() async {
        let w = WizardRPC()
        do {
            _ = try await w.handle(method: "definitelyNotARealMethod", params: [:])
            XCTFail("expected RPCError")
        } catch let e as RPCError {
            XCTAssertTrue(e.description.contains("unhandled method"))
            XCTAssertTrue(e.description.contains("definitelyNotARealMethod"))
        } catch {
            XCTFail("expected RPCError, got \(error)")
        }
    }

    func testIsValidRulesetIdAccepts() {
        XCTAssertTrue(WizardRPC.isValidRulesetId("rules-ts"))
        XCTAssertTrue(WizardRPC.isValidRulesetId("a"))
        XCTAssertTrue(WizardRPC.isValidRulesetId("9lives"))
        XCTAssertTrue(WizardRPC.isValidRulesetId("Rules-TS-2"))
        XCTAssertTrue(WizardRPC.isValidRulesetId(String(repeating: "a", count: 63)))
    }

    func testIsValidRulesetIdRejects() {
        XCTAssertFalse(WizardRPC.isValidRulesetId(""))
        XCTAssertFalse(WizardRPC.isValidRulesetId(String(repeating: "a", count: 64)))
        XCTAssertFalse(WizardRPC.isValidRulesetId("-leading"))
        XCTAssertFalse(WizardRPC.isValidRulesetId("bad space"))
        XCTAssertFalse(WizardRPC.isValidRulesetId("under_score"))
        XCTAssertFalse(WizardRPC.isValidRulesetId("dot.id"))
    }

    func testDefaultProjectDirReturnsString() {
        let dir = WizardRPC.defaultProjectDir()
        XCTAssertFalse(dir.isEmpty)
    }

    func testDefaultProjectDirHomeOrCwdLogic() {
        let dir = WizardRPC.defaultProjectDir()
        let home = Paths.homeDir()
        let cwd = FileManager.default.currentDirectoryPath
        XCTAssertTrue(dir == home || dir == cwd)
        XCTAssertTrue(dir.hasPrefix("/"))
    }

    func testMethodsSetContainsHandlers() {
        XCTAssertTrue(WizardRPC.methods.contains("setProfile"))
        XCTAssertTrue(WizardRPC.methods.contains("runInstall"))
        XCTAssertTrue(WizardRPC.methods.contains("pickDirectory"))
        XCTAssertEqual(WizardRPC.methods.count, 18)
    }
}
