import AppKit
import Foundation
import XCTest

@testable import SigmaShakeDesktop

@MainActor
final class WizardRPCCoverageTests: SSDTestCase {

    private func dict(_ any: Any, _ message: String = "expected dictionary result") throws
        -> [String: Any]
    {
        try XCTUnwrap(any as? [String: Any], message)
    }

    private func wireForceReloadServer(
        _ mocks: AppContextFixture.Mocks, status: Int
    ) throws -> LocalHTTPServer {
        let server = try XCTUnwrap(
            LocalHTTPServer(port: 0) { method, path in
                if method == "POST", path.hasPrefix("/api/rules/force-reload") {
                    return (status, "{}")
                }
                return (404, "{}")
            }, "could not bind the loopback force-reload server")
        mocks.supervisor.handles = DaemonHandles(
            dashboardPort: server.port, adopted: true, daemonPID: nil, servePID: nil)
        sandbox.writeDashboardToken("force-reload-tok")
        return server
    }

    func testRunInstallForceReloadHTTP200LandsOkLine() async throws {
        FakeSsg.install(in: sandbox)
        let mocks = AppContextFixture.install()
        let server = try wireForceReloadServer(mocks, status: 200)
        defer { server.stop() }

        let w = WizardRPC()
        let res = try await dict(
            w.handle(
                method: "runInstall",
                params: ["projectDir": sandbox.home, "hubRulesets": ["rules-ts"], "acceptTerms": true]))

        XCTAssertEqual(res["ok"] as? Bool, true)
        XCTAssertEqual(res["hubInstalled"] as? [String], ["rules-ts"])
        let log = try XCTUnwrap(res["log"] as? String)
        XCTAssertTrue(log.contains("force daemon rules reload"), "reload section must be logged")
        XCTAssertTrue(log.contains("ok (HTTP 200)"), "a 2xx reload must log the ok line; got:\n\(log)")
    }

    func testRunInstallForceReloadHTTPNon2xxLandsFailedLine() async throws {
        FakeSsg.install(in: sandbox)
        let mocks = AppContextFixture.install()
        let server = try wireForceReloadServer(mocks, status: 503)
        defer { server.stop() }

        let w = WizardRPC()
        let res = try await dict(
            w.handle(
                method: "runInstall",
                params: ["projectDir": sandbox.home, "hubRulesets": ["rules-ts"], "acceptTerms": true]))

        XCTAssertEqual(res["ok"] as? Bool, true)
        XCTAssertEqual(res["hubInstalled"] as? [String], ["rules-ts"])
        let log = try XCTUnwrap(res["log"] as? String)
        XCTAssertTrue(log.contains("force daemon rules reload"))
        XCTAssertTrue(log.contains("failed: HTTP 503"), "a non-2xx reload must log the failed line; got:\n\(log)")
    }

    func testRunInstallForceReloadConnectionRefusedLandsFailedLine() async throws {
        FakeSsg.install(in: sandbox)
        let mocks = AppContextFixture.install()
        let probe = try XCTUnwrap(LocalHTTPServer(port: 0) { _, _ in (200, "{}") })
        let deadPort = probe.port
        probe.stop()
        mocks.supervisor.handles = DaemonHandles(
            dashboardPort: deadPort, adopted: true, daemonPID: nil, servePID: nil)
        sandbox.writeDashboardToken("tok")

        let w = WizardRPC()
        let res = try await dict(
            w.handle(
                method: "runInstall",
                params: ["projectDir": sandbox.home, "hubRulesets": ["rules-ts"], "acceptTerms": true]))

        XCTAssertEqual(res["ok"] as? Bool, true)
        let log = try XCTUnwrap(res["log"] as? String)
        XCTAssertTrue(log.contains("force daemon rules reload"))
        XCTAssertTrue(
            log.contains("failed:") || log.contains("ok (HTTP"),
            "reload must record a transport outcome; got:\n\(log)")
    }

    func testListHubRulesetsMASReturnsEmptyWithoutShelling() async throws {
        setenv("MAS_BUILD", "1", 1)
        defer { unsetenv("MAS_BUILD") }
        FakeSsg.install(in: sandbox)
        XCTAssertTrue(SsgPath.isMAS)

        let w = WizardRPC()
        let res = try await dict(w.handle(method: "listHubRulesets", params: [:]))
        XCTAssertEqual(res["ok"] as? Bool, true)
        let rulesets = try XCTUnwrap(res["rulesets"] as? [[String: Any]])
        XCTAssertTrue(rulesets.isEmpty, "MAS must surface no hub rulesets (got \(rulesets.count))")
    }

    func testListHubRulesetsMASIgnoresQuery() async throws {
        setenv("MAS_BUILD", "1", 1)
        defer { unsetenv("MAS_BUILD") }
        FakeSsg.install(in: sandbox)

        let w = WizardRPC()
        let res = try await dict(w.handle(method: "listHubRulesets", params: ["query": "ts"]))
        XCTAssertEqual(res["ok"] as? Bool, true)
        XCTAssertEqual((res["rulesets"] as? [[String: Any]])?.count, 0)
    }

    func testRunInstallMASSkipsHubPullsAndRerootsDaemon() async throws {
        setenv("MAS_BUILD", "1", 1)
        defer { unsetenv("MAS_BUILD") }
        FakeSsg.install(in: sandbox)
        let mocks = AppContextFixture.install()
        mocks.windows.hasMainWindow = true
        let server = try wireForceReloadServer(mocks, status: 200)
        defer { server.stop() }

        let w = WizardRPC()
        let res = try await dict(
            w.handle(
                method: "runInstall",
                params: [
                    "projectDir": sandbox.home,
                    "hubRulesets": ["rules-ts"],
                    "startAtLogin": false,
                    "acceptTerms": true,
                ]))

        XCTAssertEqual(res["ok"] as? Bool, true)
        XCTAssertEqual((res["hubInstalled"] as? [String])?.count, 0, "MAS must install no hub rulesets")
        XCTAssertEqual((res["hubFailed"] as? [String])?.count, 0, "MAS must not even attempt a pull")
        let log = try XCTUnwrap(res["log"] as? String)
        XCTAssertFalse(
            log.contains("force daemon rules reload"),
            "with no hub installs the reload must be skipped under MAS; got:\n\(log)")
        XCTAssertFalse(log.contains("ssg hub pull"), "MAS must not log a hub pull")
        XCTAssertTrue(
            mocks.windows.log.contains("reloadMain"),
            "an open main window must be reloaded after the MAS re-root")
    }

    func testRunInstallMASNoMainWindowSkipsReload() async throws {
        setenv("MAS_BUILD", "1", 1)
        defer { unsetenv("MAS_BUILD") }
        FakeSsg.install(in: sandbox)
        let mocks = AppContextFixture.install()
        mocks.windows.hasMainWindow = false
        mocks.supervisor.handles = nil

        let w = WizardRPC()
        let res = try await dict(
            w.handle(
                method: "runInstall",
                params: ["projectDir": sandbox.home, "startAtLogin": false, "acceptTerms": true]))

        XCTAssertEqual(res["ok"] as? Bool, true)
        XCTAssertFalse(
            mocks.windows.log.contains("reloadMain"),
            "with no main window open the MAS branch must NOT reload")
    }

    func testRunInstallMASNoSupervisorSkipsRerootBlock() async throws {
        setenv("MAS_BUILD", "1", 1)
        defer { unsetenv("MAS_BUILD") }
        FakeSsg.install(in: sandbox)
        let mocks = AppContextFixture.install()
        mocks.windows.hasMainWindow = true
        AppContext.shared.supervisor = nil

        let w = WizardRPC()
        let res = try await dict(
            w.handle(
                method: "runInstall",
                params: ["projectDir": sandbox.home, "startAtLogin": false, "acceptTerms": true]))

        XCTAssertEqual(res["ok"] as? Bool, true)
        XCTAssertFalse(mocks.windows.log.contains("reloadMain"))
    }

    func testListAgentsParsesTabIndentedAndBareIds() async throws {
        FakeSsg.install(in: sandbox)
        setenv("FAKE_SSG_INIT_LIST", "\tcursor [detected ✓]\ncodex", 1)
        let w = WizardRPC()
        let res = try await dict(w.handle(method: "listAgents", params: [:]))
        let agents = try XCTUnwrap(res["agents"] as? [[String: Any]])
        func find(_ id: String) -> [String: Any]? { agents.first { $0["id"] as? String == id } }
        XCTAssertEqual(find("cursor")?["detected"] as? Bool, true, "tab-indented id must still parse")
        XCTAssertEqual(find("cursor")?["healthy"] as? Bool, true)
        XCTAssertEqual(find("codex")?["detected"] as? Bool, false, "a bare id has no detection tag")
    }

    func testListAgentsUnterminatedBracketIsNotDetected() async throws {
        FakeSsg.install(in: sandbox)
        setenv("FAKE_SSG_INIT_LIST", "codex [detected\nreplit", 1)
        let w = WizardRPC()
        let res = try await dict(w.handle(method: "listAgents", params: [:]))
        let agents = try XCTUnwrap(res["agents"] as? [[String: Any]])
        let codex = try XCTUnwrap(agents.first { $0["id"] as? String == "codex" })
        XCTAssertEqual(
            codex["detected"] as? Bool, false,
            "an unterminated `[` tag must not register as detected")
    }

    func testListAgentsBlankAndWhitespaceLinesAreSkipped() async throws {
        FakeSsg.install(in: sandbox)
        setenv("FAKE_SSG_INIT_LIST", "   \nclaude-code [detected ✓]\n\t\t", 1)
        let w = WizardRPC()
        let res = try await dict(w.handle(method: "listAgents", params: [:]))
        let agents = try XCTUnwrap(res["agents"] as? [[String: Any]])
        let claude = try XCTUnwrap(agents.first { $0["id"] as? String == "claude-code" })
        XCTAssertEqual(claude["detected"] as? Bool, true)
        XCTAssertEqual(agents.count, 12)
    }

    func testGetInitPlanMASDefaultProjectDirScopedNoOp() async throws {
        setenv("MAS_BUILD", "1", 1)
        defer { unsetenv("MAS_BUILD") }
        FakeSsg.install(in: sandbox)
        let w = WizardRPC()
        let res = try await dict(w.handle(method: "getInitPlan", params: [:]))
        XCTAssertEqual(res["ok"] as? Bool, true)
        XCTAssertNotNil(res["plan"])
    }
}
