import AppKit
import Foundation
import WebKit
import XCTest

@testable import SigmaShakeDesktop

@MainActor
final class BridgeContractApiTests: SSDTestCase {

    func testSetupRpcMethodSetIsTheStableApiSurface() {
        XCTAssertEqual(
            SetupRPC.methods,
            ["retryStartup", "openStartupLog", "getStartupStatus", "getAppInfo"])
        let overlap = SetupRPC.methods.intersection(WizardRPC.methods)
        XCTAssertTrue(
            overlap.isEmpty,
            "setup + wizard method sets must be disjoint for unambiguous routing, overlap=\(overlap)")
    }

    func testGetAppInfoReplyShapeIsVersionString() async throws {
        let reply = try await SetupRPC().handle(method: "getAppInfo", params: [:])
        let dict = try XCTUnwrap(reply as? [String: Any], "getAppInfo must return a JSON object")
        let version = try XCTUnwrap(dict["version"] as? String, "version must be a string")
        XCTAssertFalse(version.isEmpty, "version must be non-empty")
        XCTAssertEqual(version, AppContext.shared.version)
    }

    func testGetStartupStatusContractIsNullableObject() async throws {
        AppContext.shared.lastSetupStatus = nil
        let none = try await SetupRPC().handle(method: "getStartupStatus", params: [:])
        XCTAssertTrue(none is NSNull, "absent status must serialize to JSON null")

        AppContext.shared.lastSetupStatus = ["status": "ready", "n": 3]
        let some = try await SetupRPC().handle(method: "getStartupStatus", params: [:])
        let dict = try XCTUnwrap(some as? [String: Any])
        XCTAssertEqual(dict["status"] as? String, "ready")
        XCTAssertFalse(some is NSNull)
    }

    func testSetupStatusMessageEncodingMatchesUnionContract() {
        XCTAssertEqual(SetupStatus.resolving.json["status"] as? String, "resolving")
        XCTAssertEqual(SetupStatus.startingDaemon.json["status"] as? String, "starting-daemon")
        XCTAssertEqual(SetupStatus.ready.json["status"] as? String, "ready")

        let dl = SetupStatus.downloadingSsg(percent: 42, bytes: 100, total: 200).json
        XCTAssertEqual(dl["status"] as? String, "downloading-ssg")
        XCTAssertEqual(dl["percent"] as? Int, 42)
        XCTAssertEqual(dl["bytes"] as? Int, 100)
        XCTAssertEqual(dl["total"] as? Int, 200)

        let dlBare = SetupStatus.downloadingSsg(percent: 5, bytes: nil, total: nil).json
        XCTAssertEqual(dlBare["percent"] as? Int, 5)
        XCTAssertNil(dlBare["bytes"], "absent bytes must be omitted from the wire object")
        XCTAssertNil(dlBare["total"])

        let err = SetupStatus.error(stage: .ssgNotFound, message: "boom").json
        XCTAssertEqual(err["status"] as? String, "error")
        XCTAssertEqual(err["stage"] as? String, "ssg-not-found")
        XCTAssertEqual(err["message"] as? String, "boom")
    }

    func testWizardStateCodableRoundTripPreservesFields() throws {
        let original = WizardState(
            profile: "balanced", agent: "claude-code",
            authCompleted: true, setupCompleted: false)
        let data = try JSONEncoder().encode(original)
        let decoded = try JSONDecoder().decode(WizardState.self, from: data)
        XCTAssertEqual(decoded.profile, "balanced")
        XCTAssertEqual(decoded.agent, "claude-code")
        XCTAssertEqual(decoded.authCompleted, true)
        XCTAssertEqual(decoded.setupCompleted, false)
    }

    func testBridgeGatewayHonorsTheRequestEnvelopeContract() async throws {
        let bridge = RPCBridge()
        let ok = await bridge.gateway.dispatch(
            #"{"v":1,"id":"1","method":"getAppInfo","params":{}}"#, window: "setup", origin: "ssgview://app")
        XCTAssertEqual((JSON.parse(ok) as? [String: Any])?["ok"] as? Bool, true)
        let refused = await bridge.gateway.dispatch(
            #"{"v":1,"id":"2","method":"no-such-api","params":{"k":"v"}}"#, window: "setup", origin: "ssgview://app")
        let envelope = try XCTUnwrap(JSON.parse(refused) as? [String: Any])
        XCTAssertEqual(envelope["ok"] as? Bool, false)
        XCTAssertEqual((envelope["error"] as? [String: Any])?["code"] as? String, "unknown_method")
        XCTAssertEqual(
            RPCBridge.ssfwChannelName, "ssfw",
            "the message channel name of the generated transport is part of the contract")
    }
}
