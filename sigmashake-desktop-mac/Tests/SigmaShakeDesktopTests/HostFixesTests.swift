import Foundation
import SsfwContract
import XCTest

@testable import SigmaShakeDesktop

@MainActor
final class HostFixesTests: SSDTestCase {

    private func dict(_ value: Any) throws -> [String: Any] {
        try XCTUnwrap(value as? [String: Any], "not an object: \(value)")
    }

    private func installParams(_ extra: [String: Any] = [:]) -> [String: Any] {
        ["projectDir": sandbox.home].merging(extra) { _, new in new }
    }

    func testRunInstallRefusesWithoutConsentBeforeAnySideEffect() async throws {
        FakeSsg.install(in: sandbox)
        let w = WizardRPC()
        let res = try dict(try await w.handle(method: "runInstall", params: installParams()))
        XCTAssertEqual(res["ok"] as? Bool, false)
        XCTAssertEqual(res["error"] as? String, "Apache-2.0 terms not accepted. Tick the checkbox and try again.")
        XCTAssertNil(res["equivalentCommand"], "no ssg init command ran")
        XCTAssertNil(res["log"])
        XCTAssertNil(WizardStateStore.load().termsAccepted, "nothing is recorded without consent")
        XCTAssertFalse(w.terms.accepted)
    }

    func testRunInstallRefusesAnAcceptTermsThatIsNotTrue() async throws {
        FakeSsg.install(in: sandbox)
        let notTrue: [Any] = [false, "true", 1, NSNull(), "yes", ["x"]]
        for value in notTrue {
            let w = WizardRPC()
            let res = try dict(try await w.handle(method: "runInstall", params: installParams(["acceptTerms": value])))
            XCTAssertEqual(res["ok"] as? Bool, false, "\(value)")
            XCTAssertEqual(res["error"] as? String, WizardRPC.errTermsNotAccepted, "\(value)")
        }
    }

    func testRunInstallRefusalComesBeforeTheSsgLookupAndTheFolderRecord() async throws {
        setenv("MAS_BUILD", "1", 1)
        defer { unsetenv("MAS_BUILD") }
        XCTAssertNil(SsgPath.resolve(), "precondition: no ssg here")
        let res = try dict(try await WizardRPC().handle(method: "runInstall", params: installParams()))
        XCTAssertEqual(res["error"] as? String, WizardRPC.errTermsNotAccepted, "the consent gate is first")
    }

    func testRunInstallWithConsentRunsAndPassesTheFlag() async throws {
        FakeSsg.install(in: sandbox)
        AppContextFixture.install()
        let w = WizardRPC()
        let res = try dict(try await w.handle(method: "runInstall", params: installParams(["acceptTerms": true])))
        XCTAssertEqual(res["ok"] as? Bool, true, "\(res)")
        XCTAssertTrue((res["equivalentCommand"] as? String)?.contains("--accept-terms") == true)
        XCTAssertEqual(WizardStateStore.load().termsAccepted, true)
        XCTAssertEqual(WizardStateStore.load().termsVersion, TermsSession.currentVersion)
        XCTAssertTrue(w.terms.accepted)
    }

    func testRunInstallAfterSetTermsAcceptedInTheSameRunNeedsNoFlag() async throws {
        FakeSsg.install(in: sandbox)
        AppContextFixture.install()
        let w = WizardRPC()
        XCTAssertTrue(w.terms.record(version: TermsSession.currentVersion).ok)
        let res = try dict(try await w.handle(method: "runInstall", params: installParams()))
        XCTAssertEqual(res["ok"] as? Bool, true, "\(res)")
    }

    func testAnAcceptanceOnDiskFromAnEarlierRunIsNotConsent() async throws {
        FakeSsg.install(in: sandbox)
        WizardStateStore.save {
            $0.termsAccepted = true
            $0.termsVersion = "old"
        }
        let res = try dict(try await WizardRPC().handle(method: "runInstall", params: installParams()))
        XCTAssertEqual(res["error"] as? String, WizardRPC.errTermsNotAccepted)
    }

    func testRunInstallThroughTheGeneratedGatewayRefusesWithoutConsent() async throws {
        FakeSsg.install(in: sandbox)
        let wizard = WizardRPC()
        let gateway = SsfwGateway(
            host: SSFWDesktopHost(route: { method, params in try await wizard.handle(method: method, params: params) }))
        let raw = #"{"v":1,"id":"t","method":"runInstall","params":{"projectDir":"\#(sandbox.home)"}}"#
        let reply = await gateway.dispatch(raw, window: "wizard", origin: "ssgview://app")
        let obj = try dict(try XCTUnwrap(JSON.parse(reply)))
        XCTAssertEqual(obj["ok"] as? Bool, true, "the call itself is valid: \(reply)")
        let result = try dict(try XCTUnwrap(obj["result"]))
        XCTAssertEqual(result["ok"] as? Bool, false)
        XCTAssertEqual(result["error"] as? String, WizardRPC.errTermsNotAccepted)
    }

    func testSetProfileSavesAndReportsOk() async throws {
        let res = try dict(try await WizardRPC().handle(method: "setProfile", params: ["profile": "developer"]))
        XCTAssertEqual(res["ok"] as? Bool, true)
        XCTAssertNil(res["error"])
        XCTAssertEqual(WizardStateStore.load().profile, "developer")
    }

    func testSetProfileReportsAnErrorWhenTheFileCannotBeWritten() async throws {
        let blocked = (sandbox.home as NSString).appendingPathComponent("not-a-dir")
        try Data("x".utf8).write(to: URL(fileURLWithPath: blocked))
        let saved = getenv("SIGMASHAKE_HOME").map { String(cString: $0) }
        setenv("SIGMASHAKE_HOME", blocked, 1)
        defer {
            if let saved { setenv("SIGMASHAKE_HOME", saved, 1) } else { unsetenv("SIGMASHAKE_HOME") }
        }
        let res = try dict(try await WizardRPC().handle(method: "setProfile", params: ["profile": "developer"]))
        XCTAssertEqual(res["ok"] as? Bool, false)
        XCTAssertEqual(res["error"] as? String, "The profile could not be saved.")
    }

    func testSetProfileErrorPassesTheGeneratedResultCheck() async throws {
        let blocked = (sandbox.home as NSString).appendingPathComponent("not-a-dir2")
        try Data("x".utf8).write(to: URL(fileURLWithPath: blocked))
        let saved = getenv("SIGMASHAKE_HOME").map { String(cString: $0) }
        setenv("SIGMASHAKE_HOME", blocked, 1)
        defer {
            if let saved { setenv("SIGMASHAKE_HOME", saved, 1) } else { unsetenv("SIGMASHAKE_HOME") }
        }
        let wizard = WizardRPC()
        let gateway = SsfwGateway(
            host: SSFWDesktopHost(route: { method, params in try await wizard.handle(method: method, params: params) }))
        let raw = #"{"v":1,"id":"t","method":"setProfile","params":{"profile":"developer"}}"#
        let reply = await gateway.dispatch(raw, window: "wizard", origin: "ssgview://app")
        let obj = try dict(try XCTUnwrap(JSON.parse(reply)))
        XCTAssertEqual(obj["ok"] as? Bool, true, "\(obj)")
        let result = try dict(try XCTUnwrap(obj["result"]))
        XCTAssertEqual(result["ok"] as? Bool, false)
        XCTAssertEqual(result["error"] as? String, "The profile could not be saved.")
    }

    func testListAgentsHasNoErrorWhenDetectionRan() async throws {
        FakeSsg.install(in: sandbox)
        let res = try dict(try await WizardRPC().handle(method: "listAgents", params: [:]))
        XCTAssertEqual(res["ok"] as? Bool, true)
        XCTAssertNil(res["error"])
    }

    func testListAgentsSaysWhyWhenSsgIsMissing() async throws {
        setenv("MAS_BUILD", "1", 1)
        defer { unsetenv("MAS_BUILD") }
        XCTAssertNil(SsgPath.resolve())
        let res = try dict(try await WizardRPC().handle(method: "listAgents", params: [:]))
        XCTAssertEqual(res["ok"] as? Bool, true, "the static cards still show")
        XCTAssertEqual((res["agents"] as? [Any])?.count, AgentMeta.all.count)
        XCTAssertEqual(res["error"] as? String, "Agent detection did not run: the ssg binary was not found.")
    }

    func testListAgentsSaysWhyWhenSsgCannotStart() async throws {
        let notExecutable = (sandbox.home as NSString).appendingPathComponent("ssg-no-exec")
        try Data("not a program".utf8).write(to: URL(fileURLWithPath: notExecutable))
        setenv("SSG_BIN", notExecutable, 1)
        let res = try dict(try await WizardRPC().handle(method: "listAgents", params: [:]))
        XCTAssertEqual(res["ok"] as? Bool, true)
        XCTAssertEqual(res["error"] as? String, "Agent detection did not run: ssg could not start.")
    }

    func testListAgentsSaysWhyWhenSsgExitsWithAnErrorAndNoOutput() async throws {
        FakeSsg.install(in: sandbox)
        setenv("FAKE_SSG_EXIT", "3", 1)
        let res = try dict(try await WizardRPC().handle(method: "listAgents", params: [:]))
        XCTAssertEqual(res["ok"] as? Bool, true)
        XCTAssertEqual(res["error"] as? String, "Agent detection did not run: ssg init --list exited 3.")
    }

    func testListAgentsErrorPassesTheGeneratedResultCheck() async throws {
        setenv("MAS_BUILD", "1", 1)
        defer { unsetenv("MAS_BUILD") }
        let wizard = WizardRPC()
        let gateway = SsfwGateway(
            host: SSFWDesktopHost(route: { method, params in try await wizard.handle(method: method, params: params) }),
            lane: .direct)
        let raw = #"{"v":1,"id":"t","method":"listAgents","params":{}}"#
        let reply = await gateway.dispatch(raw, window: "wizard", origin: "ssgview://app")
        let obj = try dict(try XCTUnwrap(JSON.parse(reply)))
        XCTAssertEqual(obj["ok"] as? Bool, true, "\(obj)")
        let result = try dict(try XCTUnwrap(obj["result"]))
        XCTAssertNotNil(result["error"] as? String)
    }

    private func withoutSsg(_ body: () async throws -> Void) async rethrows {
        let prior = getenv("PATH").map { String(cString: $0) }
        setenv("PATH", "", 1)
        defer { if let prior { setenv("PATH", prior, 1) } else { unsetenv("PATH") } }
        try await body()
    }

    func testSignInAndRetryAndActivateSubscriptionAreUnhandledEvenWhenSsgIsMissing() async throws {
        try await withoutSsg {
            XCTAssertNil(SsgPath.resolve(), "precondition")
            for method in ["signInAndRetry", "activateSubscription"] {
                do {
                    _ = try await SetupRPC().handle(method: method, params: [:])
                    XCTFail("\(method) must be unhandled")
                } catch {
                    XCTAssertTrue(error is RPCError, method)
                }
            }
        }
    }

    func testSignInAndRetryNeverStartsSsgWhenSsgExists() async throws {
        let marker = sandbox.path("signin-spawn.marker")
        let stub = sandbox.makeFakeExecutable(
            "bin/ssg", body: "#!/bin/sh\necho run >> \"\(marker)\"\nexit 0\n")
        setenv("SSG_BIN", stub, 1)
        do {
            _ = try await SetupRPC().handle(method: "signInAndRetry", params: [:])
            XCTFail("signInAndRetry must be unhandled")
        } catch {
            XCTAssertTrue(error is RPCError)
        }
        try await Task.sleep(nanoseconds: 100_000_000)
        XCTAssertFalse(FileManager.default.fileExists(atPath: marker), "no ssg auth process starts")
    }

    func testAnActivateLinkIsNotSpecialAndOpensTheMainWindowLikeAnyShellLink() {
        let m = AppContextFixture.install()
        m.supervisor.handles = DaemonHandles(dashboardPort: 5599, adopted: false, daemonPID: 1, servePID: 2)
        WizardStateStore.save { $0.setupCompleted = true }
        let controller = DeepLinkController()
        controller.handle(url: URL(string: "sigmashake://activate?x=1")!)
        controller.handle(url: URL(string: "sigmashake://activate")!)
        XCTAssertEqual(m.windows.log.calls.filter { $0 == "showMain" }.count, 2)
    }

    func testTheDeepLinkControllerHasNoActivateMatcher() throws {
        let root = URL(fileURLWithPath: #filePath)
            .deletingLastPathComponent().deletingLastPathComponent().deletingLastPathComponent()
        let source = try String(
            contentsOf: root.appendingPathComponent("Sources/SigmaShakeDesktop/DeepLinkController.swift"),
            encoding: .utf8)
        XCTAssertFalse(source.lowercased().contains("activate"))
        XCTAssertFalse(source.lowercased().contains("license"))
    }

    func testOtherSchemeLinksKeepTheirBehavior() {
        let m = AppContextFixture.install()
        m.supervisor.handles = DaemonHandles(dashboardPort: 5599, adopted: false, daemonPID: 1, servePID: 2)
        WizardStateStore.save { $0.setupCompleted = true }
        DeepLinkController().handle(url: URL(string: "sigmashake://open")!)
        XCTAssertTrue(m.windows.log.contains("showMain"))
    }
}
