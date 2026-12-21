import Foundation
import SsfwContract
import XCTest

@testable import SigmaShakeDesktop

@MainActor
final class DefaultWiringTests: SSDTestCase {


    func testADashboardGatewayWithoutAHostInfoProviderAnswersAnOpaqueWindow() async throws {
        let gateway = SsfwGateway.main(opacity: { _ in }, livePort: { 5599 })
        let raw = #"{"v":1,"id":"t1","method":"desktopHostInfo","params":{}}"#
        let reply = await gateway.dispatch(raw, window: "main", origin: "http://127.0.0.1:5599")
        let envelope = try XCTUnwrap(JSON.parse(reply) as? [String: Any], reply)
        XCTAssertEqual(envelope["ok"] as? Bool, true, reply)
        let result = try XCTUnwrap(envelope["result"] as? [String: Any])
        XCTAssertEqual(result["platform"] as? String, "mac")
        XCTAssertEqual(result["glass"] as? Bool, false, "no window state means an opaque window")
        XCTAssertEqual(result["opacity"] as? Double, 1)
    }
}
