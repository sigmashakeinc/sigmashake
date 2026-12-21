import Foundation
import XCTest

@testable import SigmaShakeDesktop

@MainActor
final class SetupRPCRetryTests: SSDTestCase {

    private func retryPosted(after method: String, timeout: TimeInterval) async throws -> Bool {
        let posted = expectation(description: "retry startup")
        posted.assertForOverFulfill = false
        let token = NotificationCenter.default.addObserver(
            forName: .ssgRetryStartup, object: nil, queue: nil
        ) { _ in posted.fulfill() }
        defer { NotificationCenter.default.removeObserver(token) }
        let rpc = SetupRPC()
        let reply = try await rpc.handle(method: method, params: [:])
        XCTAssertEqual((reply as? [String: Any])?["ok"] as? Bool, true, "\(reply)")
        let result = await XCTWaiter().fulfillment(of: [posted], timeout: timeout)
        withExtendedLifetime(rpc) {}
        return result == .completed
    }

    func testRetryStartupPostsTheRetryWithNoLicenseFile() async throws {
        FakeSsg.install(in: sandbox)
        let posted = try await retryPosted(after: "retryStartup", timeout: 4)
        XCTAssertTrue(posted, "the app is free: no license file is needed")
        XCTAssertFalse(FileManager.default.fileExists(atPath: sandbox.path("license.jwt")))
    }

    func testTheRemovedSignInAndActivateMethodsPostNoRetry() async throws {
        FakeSsg.install(in: sandbox)
        for method in ["signInAndRetry", "activateSubscription"] {
            let posted = expectation(description: "no retry for \(method)")
            posted.isInverted = true
            let token = NotificationCenter.default.addObserver(
                forName: .ssgRetryStartup, object: nil, queue: nil
            ) { _ in posted.fulfill() }
            defer { NotificationCenter.default.removeObserver(token) }
            do {
                _ = try await SetupRPC().handle(method: method, params: [:])
                XCTFail("\(method) must be unhandled")
            } catch {
                XCTAssertTrue(error is RPCError, method)
            }
            await fulfillment(of: [posted], timeout: 0.3)
        }
    }
}
