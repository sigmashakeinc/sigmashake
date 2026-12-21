import AppKit
import Foundation
import WebKit
import XCTest

@testable import SigmaShakeDesktop

final class RPCBridgeAndSetupRPCTests: SSDTestCase {
    private let ssgviewOrigin = "ssgview://app"

    func testRPCErrorDescriptionIsMessage() {
        let e = RPCError("boom")
        XCTAssertEqual(e.description, "boom")
        XCTAssertEqual("\(e)", "boom")
    }

    func testRPCErrorEmptyMessage() {
        XCTAssertEqual(RPCError("").description, "")
    }

    func testWeakHoldsValueWhileAlive() {
        let obj = NSObject()
        let box = Weak(obj)
        XCTAssertNotNil(box.value)
        XCTAssertTrue(box.value === obj)
    }

    func testWeakReleasesWhenSourceDeallocated() {
        var box: Weak<NSObject>!
        autoreleasepool {
            let obj = NSObject()
            box = Weak(obj)
            XCTAssertNotNil(box.value)
        }
        XCTAssertNil(box.value)
    }

    private func bootstrapSource(_ view: String) -> String {
        RPCBridge().configuration(for: view).userContentController.userScripts.first?.source ?? ""
    }

    func testConfigurationSetsUserContentController() {
        let b = RPCBridge()
        let config = b.configuration(for: "setup")
        XCTAssertFalse(config.userContentController.userScripts.isEmpty)
        XCTAssertEqual(config.userContentController.userScripts.first?.injectionTime, .atDocumentStart)
        XCTAssertTrue(config.userContentController.userScripts.first?.isForMainFrameOnly ?? false)
    }

    func testConfigurationForWizardAlsoBuilds() {
        let config = RPCBridge().configuration(for: "wizard")
        XCTAssertFalse(config.userContentController.userScripts.isEmpty)
    }

    func testTheBootstrapWatchesTheSsfwAssignmentAndPostsTheReadyPing() {
        for view in ["setup", "wizard"] {
            let src = bootstrapSource(view)
            XCTAssertTrue(src.contains("Object.defineProperty(window, \"__ssfw\""), view)
            XCTAssertTrue(src.contains("messageHandlers.\(RPCBridge.readyChannelName).postMessage"), view)
        }
    }

    func testTheBootstrapHasNoLegacyPrimitives() {
        let src = bootstrapSource("setup")
        for legacy in ["__ssgPending", "__ssgResolve", "__ssgMessage", "__ssgRegisterMessage", "ssgrpc"] {
            XCTAssertFalse(src.contains(legacy), "the bootstrap must not define \(legacy)")
        }
    }

    func testChannelNameConstants() {
        XCTAssertEqual(RPCBridge.ssfwChannelName, "ssfw")
        XCTAssertEqual(RPCBridge.readyChannelName, "ssfwReady")
    }

    func testPushBeforeTheReadyPingQueuesInOrder() {
        let b = RPCBridge()
        let webView = WKWebView(frame: .zero, configuration: b.configuration(for: "setup"))
        b.attach(view: "setup", webView: webView)
        b.push(view: "setup", message: "setupStatus", payload: SetupStatus.resolving.json)
        b.push(view: "setup", message: "setupStatus", payload: SetupStatus.startingDaemon.json)
        XCTAssertFalse(b.readyViews.contains("setup"))
        XCTAssertEqual(b.pendingPushes["setup"]?.map { $0.payload["status"] as? String ?? "" }, ["resolving", "starting-daemon"])
    }

    func testMarkReadyFlushesTheQueueOnce() {
        let b = RPCBridge()
        let webView = WKWebView(frame: .zero, configuration: b.configuration(for: "setup"))
        b.attach(view: "setup", webView: webView)
        b.push(view: "setup", message: "setupStatus", payload: SetupStatus.ready.json)
        b.markReady(view: "setup")
        XCTAssertTrue(b.readyViews.contains("setup"))
        XCTAssertNil(b.pendingPushes["setup"], "the flush takes the queue")
        b.markReady(view: "setup")
        XCTAssertNil(b.pendingPushes["setup"])
    }

    func testAttachResetsTheReadinessAndTheQueueOfTheView() {
        let b = RPCBridge()
        let first = WKWebView(frame: .zero, configuration: b.configuration(for: "setup"))
        b.attach(view: "setup", webView: first)
        b.push(view: "setup", message: "setupStatus", payload: SetupStatus.resolving.json)
        b.markReady(view: "setup")
        let second = WKWebView(frame: .zero, configuration: b.configuration(for: "setup"))
        b.attach(view: "setup", webView: second)
        XCTAssertFalse(b.readyViews.contains("setup"), "a new document has not installed __ssfw yet")
        b.push(view: "setup", message: "setupStatus", payload: SetupStatus.ready.json)
        b.attach(view: "setup", webView: first)
        XCTAssertNil(b.pendingPushes["setup"], "a new attach drops the stale queue")
    }

    func testAttachAndPushToAReadyLiveWebViewDoesNotCrash() {
        let b = RPCBridge()
        let webView = WKWebView(frame: .zero, configuration: b.configuration(for: "setup"))
        b.attach(view: "setup", webView: webView)
        b.markReady(view: "setup")
        b.push(view: "setup", message: "setupStatus", payload: ["status": "ready"])
    }

    func testPushOfAnUnknownEventOrABadPayloadIsNotSent() {
        let b = RPCBridge()
        let webView = WKWebView(frame: .zero, configuration: b.configuration(for: "setup"))
        b.attach(view: "setup", webView: webView)
        b.markReady(view: "setup")
        b.push(view: "setup", message: "no-such-event", payload: ["a": 1])
        b.push(view: "setup", message: "setupStatus", payload: ["status": "bogus"])
    }

    func testPushToUnattachedViewHitsDropBranch() {
        let b = RPCBridge()
        b.markReady(view: "setup")
        b.push(view: "setup", message: "setupStatus", payload: ["status": "ready"])
    }

    func testPushAfterWebViewDeallocatedHitsDropBranch() {
        let b = RPCBridge()
        autoreleasepool {
            let webView = WKWebView(frame: .zero, configuration: b.configuration(for: "setup"))
            b.attach(view: "setup", webView: webView)
        }
        b.markReady(view: "setup")
        b.push(view: "setup", message: "setupStatus", payload: ["status": "gone"])
    }

    func testRouteSendsASetupMethodToTheSetupHandler() async throws {
        let result = try await RPCBridge().route(method: "getAppInfo", params: [:])
        XCTAssertEqual((result as? [String: Any])?["version"] as? String, AppContext.shared.version)
    }

    func testRouteSendsAWizardMethodToTheWizardHandler() async throws {
        let result = try await RPCBridge().route(method: "getWizardState", params: [:])
        XCTAssertNotNil((result as? [String: Any])?["setupCompleted"])
    }

    func testRouteRefusesAnUnknownMethod() async {
        do {
            _ = try await RPCBridge().route(method: "totally-unknown", params: [:])
            XCTFail("an unknown method must throw")
        } catch {
            XCTAssertEqual("\(error)", "unknown RPC method: totally-unknown")
        }
    }

    func testRouteRetryStartupPostsTheNotification() async throws {
        let exp = expectation(forNotification: .ssgRetryStartup, object: nil, handler: nil)
        let result = try await RPCBridge().route(method: "retryStartup", params: [:])
        await fulfillment(of: [exp], timeout: 2.0)
        XCTAssertEqual((result as? [String: Any])?["ok"] as? Bool, true)
    }

    func testTheGatewayOfTheBridgeRoutesToTheHandlers() async throws {
        let b = RPCBridge()
        let raw = #"{"v":1,"id":"r1","method":"getAppInfo","params":{}}"#
        let reply = await b.gateway.dispatch(raw, window: "setup", origin: ssgviewOrigin)
        let envelope = try XCTUnwrap(JSON.parse(reply) as? [String: Any])
        XCTAssertEqual(envelope["ok"] as? Bool, true, "\(envelope)")
        XCTAssertEqual((envelope["result"] as? [String: Any])?["version"] as? String, AppContext.shared.version)
    }

    func testTheGatewayAnswersTheContractShapeOfTheStartupStatus() async throws {
        AppContext.shared.lastSetupStatus = nil
        let b = RPCBridge()
        let raw = #"{"v":1,"id":"r2","method":"getStartupStatus","params":{}}"#
        let noneReply = await b.gateway.dispatch(raw, window: "setup", origin: ssgviewOrigin)
        let none = try XCTUnwrap(JSON.parse(noneReply) as? [String: Any])
        XCTAssertEqual((none["result"] as? [String: Any])?["hasStatus"] as? Bool, false)
        AppContext.shared.lastSetupStatus = SetupStatus.startingDaemon.json
        let someReply = await b.gateway.dispatch(raw, window: "setup", origin: ssgviewOrigin)
        let some = try XCTUnwrap(JSON.parse(someReply) as? [String: Any])
        let result = try XCTUnwrap(some["result"] as? [String: Any])
        XCTAssertEqual(result["hasStatus"] as? Bool, true)
        XCTAssertEqual((result["status"] as? [String: Any])?["status"] as? String, "starting-daemon")
    }

    func testSetupRPCMethodsSet() {
        XCTAssertEqual(
            SetupRPC.methods,
            ["retryStartup", "openStartupLog", "getStartupStatus", "getAppInfo"])
        XCTAssertTrue(SetupRPC.methods.contains("getAppInfo"))
        for removed in ["openSubscribeUrl", "signInAndRetry", "getInitialAuthState", "activateSubscription"] {
            XCTAssertFalse(SetupRPC.methods.contains(removed), removed)
        }
        XCTAssertFalse(SetupRPC.methods.contains("getWizardState"))
    }

    func testSetupHandleRetryStartupPostsNotificationAndReturnsOk() async throws {
        let exp = expectation(forNotification: .ssgRetryStartup, object: nil, handler: nil)
        let s = SetupRPC()
        let result = try await s.handle(method: "retryStartup", params: [:])
        await fulfillment(of: [exp], timeout: 2.0)
        let dict = try XCTUnwrap(result as? [String: Any])
        XCTAssertEqual(dict["ok"] as? Bool, true)
    }

    func testSetupHandleGetStartupStatusReturnsNSNullWhenNil() async throws {
        AppContext.shared.lastSetupStatus = nil
        let s = SetupRPC()
        let result = try await s.handle(method: "getStartupStatus", params: [:])
        XCTAssertTrue(result is NSNull)
    }

    func testSetupHandleGetStartupStatusReturnsDictWhenSet() async throws {
        let payload: [String: Any] = ["phase": "booting", "step": 2]
        AppContext.shared.lastSetupStatus = payload
        let s = SetupRPC()
        let result = try await s.handle(method: "getStartupStatus", params: [:])
        let dict = try XCTUnwrap(result as? [String: Any])
        XCTAssertEqual(dict["phase"] as? String, "booting")
        XCTAssertEqual(dict["step"] as? Int, 2)
        XCTAssertFalse(result is NSNull)
    }

    func testSetupHandleGetAppInfoReturnsVersion() async throws {
        let s = SetupRPC()
        let result = try await s.handle(method: "getAppInfo", params: [:])
        let dict = try XCTUnwrap(result as? [String: Any])
        XCTAssertEqual(dict["version"] as? String, AppContext.shared.version)
        XCTAssertNotNil(dict["version"])
    }

    func testSetupHandleGetAppInfoIgnoresParams() async throws {
        let s = SetupRPC()
        let result = try await s.handle(method: "getAppInfo", params: ["junk": 42, "x": "y"])
        let dict = try XCTUnwrap(result as? [String: Any])
        XCTAssertEqual(dict["version"] as? String, AppContext.shared.version)
    }

    func testSetupHandleBogusMethodThrows() async {
        let s = SetupRPC()
        do {
            _ = try await s.handle(method: "bogus", params: [:])
            XCTFail("expected SetupRPC to throw on unknown method")
        } catch let error as RPCError {
            XCTAssertTrue(error.description.contains("bogus"))
            XCTAssertTrue(error.description.contains("SetupRPC"))
        } catch {
            XCTFail("expected RPCError, got \(error)")
        }
    }

    func testSetupHandleAnotherUnhandledMethodThrows() async {
        let s = SetupRPC()
        do {
            _ = try await s.handle(method: "openStartupLogXYZ", params: [:])
            XCTFail("expected throw")
        } catch {
            XCTAssertTrue(error is RPCError)
        }
    }

    func testSetupHandleRefusesTheRemovedRecoveryMethodsAndOpensNothing() async throws {
        var opened: [URL] = []
        let saved = AppContext.openURL
        AppContext.openURL = { opened.append($0) }
        defer { AppContext.openURL = saved }
        for method in ["openSubscribeUrl", "signInAndRetry", "getInitialAuthState", "activateSubscription"] {
            do {
                _ = try await SetupRPC().handle(method: method, params: ["url": "https://example.invalid/x"])
                XCTFail("\(method) must be unhandled")
            } catch {
                XCTAssertTrue(error is RPCError, method)
            }
        }
        XCTAssertTrue(opened.isEmpty)
    }

}
