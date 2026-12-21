import ServiceManagement
import XCTest

@testable import SigmaShakeDesktop

final class LoginItemUninstallTests: XCTestCase {
    func testRequestedOnlyByTheExactArgument() {
        XCTAssertTrue(LoginItemUninstall.requested(["/x/SigmaShakeDesktop", "--unregister-login-item"]))
        XCTAssertFalse(LoginItemUninstall.requested(["/x/SigmaShakeDesktop"]))
        XCTAssertFalse(LoginItemUninstall.requested(["--unregister-login-item"]))
        XCTAssertFalse(LoginItemUninstall.requested(["/x/SigmaShakeDesktop", "--unregister"]))
    }

    @MainActor
    func testRuntimeEvidencePrivacyFlagIsNotTheLoginItemFlag() {
        let args = ["/x/SigmaShakeDesktop", "--runtime-evidence=privacy"]
        XCTAssertFalse(LoginItemUninstall.requested(args))
        XCTAssertEqual(RuntimeEvidence.requestedNames(arguments: args), ["privacy"])
    }

    func testExitCodes() {
        XCTAssertEqual(LoginItemUninstall.exitCode(before: .enabled, after: .notRegistered), 0)
        XCTAssertEqual(LoginItemUninstall.exitCode(before: .requiresApproval, after: .notFound), 0)
        XCTAssertEqual(LoginItemUninstall.exitCode(before: .enabled, after: .enabled), 1)
        XCTAssertEqual(LoginItemUninstall.exitCode(before: .notRegistered, after: .notRegistered), 2)
        XCTAssertEqual(LoginItemUninstall.exitCode(before: .notFound, after: .notFound), 2)
    }

    func testInfoPlistAdvertisesTheMode() throws {
        let plist = URL(fileURLWithPath: #filePath)
            .deletingLastPathComponent().deletingLastPathComponent().deletingLastPathComponent()
            .appendingPathComponent("Support/Info.plist")
        let data = try Data(contentsOf: plist)
        let dict = try PropertyListSerialization.propertyList(from: data, format: nil) as? [String: Any]
        XCTAssertEqual(dict?["SSGUnregisterLoginItemArg"] as? String, LoginItemUninstall.argument)
    }
}
