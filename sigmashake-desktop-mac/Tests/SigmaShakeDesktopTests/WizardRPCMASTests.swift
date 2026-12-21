import AppKit
import Foundation
import XCTest

@testable import SigmaShakeDesktop

@MainActor
final class WizardRPCMASTests: SSDTestCase {

    private func dict(_ any: Any, _ message: String = "expected dictionary result") throws
        -> [String: Any]
    {
        try XCTUnwrap(any as? [String: Any], message)
    }

    func testGetDefaultProjectDirMASRequiresPickWithEmptyDir() async throws {
        setenv("MAS_BUILD", "1", 1)
        defer { unsetenv("MAS_BUILD") }
        XCTAssertTrue(SsgPath.isMAS, "precondition: MAS_BUILD=1 must make isMAS true")

        let w = WizardRPC()
        let res = try await dict(w.handle(method: "getDefaultProjectDir", params: [:]))

        XCTAssertEqual(
            res["dir"] as? String, "",
            "MAS getDefaultProjectDir must return an EMPTY default (no container path)")
        XCTAssertEqual(
            res["requiresPick"] as? Bool, true,
            "MAS must flag requiresPick so the wizard forces an NSOpenPanel pick")
        XCTAssertEqual(res["home"] as? String, Paths.homeDir())
        XCTAssertEqual(res["cwd"] as? String, FileManager.default.currentDirectoryPath)
    }

    func testGetDefaultProjectDirNonMASPrefillsAndDoesNotRequirePick() async throws {
        XCTAssertFalse(SsgPath.isMAS, "precondition: default sandbox has MAS_BUILD unset")

        let w = WizardRPC()
        let res = try await dict(w.handle(method: "getDefaultProjectDir", params: [:]))

        XCTAssertEqual(
            res["requiresPick"] as? Bool, false,
            "non-MAS must NOT require a pick (it pre-fills a sensible default)")
        XCTAssertEqual(
            res["dir"] as? String, WizardRPC.defaultProjectDir(),
            "non-MAS dir must equal the computed defaultProjectDir()")
        XCTAssertFalse((res["dir"] as? String ?? "").isEmpty)
        XCTAssertTrue((res["dir"] as? String ?? "").hasPrefix("/"))
        XCTAssertEqual(res["home"] as? String, Paths.homeDir())
        XCTAssertEqual(res["cwd"] as? String, FileManager.default.currentDirectoryPath)
    }

    func testRunInstallMASNoStoredBookmarkSucceeds() async throws {
        setenv("MAS_BUILD", "1", 1)
        defer { unsetenv("MAS_BUILD") }
        FakeSsg.install(in: sandbox)
        let mocks = AppContextFixture.install()
        mocks.supervisor.handles = nil

        XCTAssertTrue(SsgPath.isMAS, "precondition: MAS build")
        XCTAssertNotNil(
            SsgPath.resolve(),
            "the FakeSsg SSG_BIN override must resolve even under MAS")

        let w = WizardRPC()
        let res = try await dict(
            w.handle(
                method: "runInstall",
                params: ["projectDir": sandbox.home, "startAtLogin": false, "acceptTerms": true]))

        XCTAssertEqual(res["ok"] as? Bool, true, "MAS install with no bookmark must still succeed")
        let log = try XCTUnwrap(res["log"] as? String)
        XCTAssertFalse(log.isEmpty, "the install must collect a non-empty log")
        XCTAssertTrue(log.contains("init done"), "the FakeSsg init output must land in the log")
        XCTAssertEqual((res["hubInstalled"] as? [String])?.count, 0)
        XCTAssertEqual((res["hubFailed"] as? [String])?.count, 0)
        let cmd = try XCTUnwrap(res["equivalentCommand"] as? String)
        XCTAssertTrue(cmd.hasPrefix("ssg init --yes --no-autostart"))
    }

    func testRunInstallMASAcceptTermsTruePassesFlag() async throws {
        setenv("MAS_BUILD", "1", 1)
        defer { unsetenv("MAS_BUILD") }
        FakeSsg.install(in: sandbox)
        let mocks = AppContextFixture.install()
        mocks.supervisor.handles = nil

        let w = WizardRPC()
        let res = try await dict(
            w.handle(
                method: "runInstall",
                params: [
                    "projectDir": sandbox.home, "startAtLogin": false, "acceptTerms": true,
                ]))

        XCTAssertEqual(res["ok"] as? Bool, true)
        let cmd = try XCTUnwrap(res["equivalentCommand"] as? String)
        XCTAssertTrue(cmd.contains("--accept-terms"))
    }

    func testRunInstallMASMissingDirErrorsAfterScopingNoOp() async throws {
        setenv("MAS_BUILD", "1", 1)
        defer { unsetenv("MAS_BUILD") }
        FakeSsg.install(in: sandbox)
        AppContextFixture.install()

        let missing = sandbox.path("mas-no-such-dir")
        let w = WizardRPC()
        let res = try await dict(
            w.handle(method: "runInstall", params: ["projectDir": missing, "acceptTerms": true]))
        XCTAssertEqual(res["ok"] as? Bool, false)
        XCTAssertEqual(res["error"] as? String, "Directory does not exist: \(missing)")
    }

    func testGetInitPlanMASReturnsPlan() async throws {
        setenv("MAS_BUILD", "1", 1)
        defer { unsetenv("MAS_BUILD") }
        FakeSsg.install(in: sandbox)

        XCTAssertTrue(SsgPath.isMAS, "precondition: MAS build")
        let w = WizardRPC()
        let res = try await dict(w.handle(method: "getInitPlan", params: ["projectDir": sandbox.home]))

        XCTAssertEqual(res["ok"] as? Bool, true, "MAS dry-run must succeed via the inherited child")
        XCTAssertNotNil(res["plan"], "the parsed plan JSON must be relayed verbatim")
        let cmd = try XCTUnwrap(res["equivalentCommand"] as? String)
        XCTAssertTrue(cmd.hasPrefix("ssg init --json --dry-run --no-autostart"))
        XCTAssertTrue(cmd.contains("--no-smart"))
    }

    func testMASFirstRunJourneyPickThenInstall() async throws {
        setenv("MAS_BUILD", "1", 1)
        defer { unsetenv("MAS_BUILD") }
        FakeSsg.install(in: sandbox)
        let mocks = AppContextFixture.install()
        mocks.supervisor.handles = nil
        let wizard = WizardRPC()

        let profileRes = try dict(
            await wizard.handle(method: "setProfile", params: ["profile": "newcomer"]))
        XCTAssertEqual(profileRes["ok"] as? Bool, true)
        XCTAssertEqual(WizardStateStore.load().profile, "newcomer")

        let defaultRes = try dict(
            await wizard.handle(method: "getDefaultProjectDir", params: [:]))
        XCTAssertEqual(
            defaultRes["requiresPick"] as? Bool, true,
            "the MAS journey must force a pick (no pre-filled container path)")
        XCTAssertEqual(defaultRes["dir"] as? String, "")

        let installRes = try dict(
            await wizard.handle(
                method: "runInstall",
                params: [
                    "projectDir": sandbox.home,
                    "client": "claude-code",
                    "startAtLogin": true,
                    "acceptTerms": true,
                ]))
        XCTAssertEqual(installRes["ok"] as? Bool, true, "the MAS install must complete")
        XCTAssertTrue(
            mocks.loginItem.log.contains("setEnabled"),
            "startAtLogin=true must route a setEnabled call to the login-item slot")
        XCTAssertTrue(
            mocks.loginItem.isEnabled,
            "the login-item slot must reflect the enabled state after the MAS install")
        let installLog = try XCTUnwrap(installRes["log"] as? String)
        XCTAssertTrue(installLog.contains("init done"))

        let finishRes = try dict(
            await wizard.handle(method: "finishWizard", params: [:]))
        XCTAssertEqual(finishRes["ok"] as? Bool, true)
        XCTAssertTrue(
            mocks.windows.log.contains("showMain"),
            "finishWizard must ask the windows slot to open the dashboard")
        XCTAssertTrue(
            WizardStateStore.isComplete(),
            "after the MAS journey the wizard must be marked complete on disk")
        XCTAssertEqual(WizardStateStore.load().profile, "newcomer")
    }
}
