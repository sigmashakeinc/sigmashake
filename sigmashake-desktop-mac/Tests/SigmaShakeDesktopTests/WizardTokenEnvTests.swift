import Foundation
import XCTest

@testable import SigmaShakeDesktop

final class WizardTokenEnvTests: SSDTestCase {
    private var recordDir: String { sandbox.path("record") }

    override func setUpWithError() throws {
        try super.setUpWithError()
        try FileManager.default.createDirectory(atPath: recordDir, withIntermediateDirectories: true)
        let script = """
            #!/bin/sh
            : > "\(recordDir)/ran"
            printf '%s\\n' "$@" > "\(recordDir)/args"
            env > "\(recordDir)/env"
            echo "Authenticated as user@example.com"
            """
        let path = sandbox.write("bin/ssg", script)
        try FileManager.default.setAttributes([.posixPermissions: 0o755], ofItemAtPath: path)
        setenv("SSG_BIN", path, 1)
    }

    private var processStarted: Bool { FileManager.default.fileExists(atPath: "\(recordDir)/ran") }

    func testTheRemovedSignInMethodsAreUnhandledAndStartNoProcess() async throws {
        let tokens = ["eyJFZERT.eyJzdWIi.c2ln-_bg", "magic-link-token_123", "", "bad token"]
        for method in ["cliAuthBrowser", "cliAuthInstallToken", "skipAuth"] {
            XCTAssertFalse(WizardRPC.methods.contains(method), method)
            for token in tokens {
                do {
                    _ = try await WizardRPC().handle(method: method, params: ["token": token])
                    XCTFail("\(method) must be unhandled")
                } catch {
                    XCTAssertTrue(error is RPCError, method)
                }
            }
        }
        XCTAssertFalse(processStarted, "no process starts for a removed sign-in method")
        XCTAssertNil(WizardStateStore.load().authCompleted)
    }

    func testTheRemovedSetupSignInAndRefreshMethodsAreUnhandledAndStartNoProcess() async throws {
        for method in ["signInAndRetry", "activateSubscription", "openSubscribeUrl"] {
            do {
                _ = try await SetupRPC().handle(method: method, params: [:])
                XCTFail("\(method) must be unhandled")
            } catch {
                XCTAssertTrue(error is RPCError, method)
            }
        }
        XCTAssertFalse(processStarted, "the setup splash runs no ssg auth")
    }
}
