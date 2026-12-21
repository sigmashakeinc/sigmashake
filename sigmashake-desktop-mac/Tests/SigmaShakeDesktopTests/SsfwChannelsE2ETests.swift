import AppKit
import Foundation
import SsfwContract
import WebKit
import XCTest

@testable import SigmaShakeDesktop

@MainActor
final class SsfwChannelsE2ETests: SSDTestCase {
    private let dashboardOrigin = "http://127.0.0.1:5599"
    private var applied: [Double] = []

    override func setUpWithError() throws {
        try super.setUpWithError()
        applied = []
        let supervisor = MockSupervisor()
        supervisor.handles = DaemonHandles(dashboardPort: 5599, adopted: false, daemonPID: 1, servePID: 2)
        AppContext.shared.supervisor = supervisor
    }

    override func tearDown() {
        unsetenv("MAS_BUILD")
        super.tearDown()
    }

    private final class LoadDelegate: NSObject, WKNavigationDelegate {
        let loaded: XCTestExpectation
        init(_ loaded: XCTestExpectation) { self.loaded = loaded }
        func webView(_ webView: WKWebView, didFinish navigation: WKNavigation!) { loaded.fulfill() }
    }

    private func load(
        _ config: WKWebViewConfiguration, base: String, receive: Bool = true
    ) async -> (web: WKWebView, delegate: LoadDelegate) {
        let web = WKWebView(frame: NSRect(x: 0, y: 0, width: 300, height: 200), configuration: config)
        let exp = expectation(description: "loaded \(base)")
        let delegate = LoadDelegate(exp)
        web.navigationDelegate = delegate
        let script = receive ? "window.__ssfw = { receive: function (d) { window.__reply = d; } };" : ""
        web.loadHTMLString("<html><body><script>\(script)</script></body></html>", baseURL: URL(string: base))
        await fulfillment(of: [exp], timeout: 15)
        return (web, delegate)
    }

    private func eval(_ web: WKWebView, _ js: String) async -> String? {
        await withCheckedContinuation { (cont: CheckedContinuation<String?, Never>) in
            web.evaluateJavaScript(js) { value, _ in cont.resume(returning: value as? String) }
        }
    }

    private func eventually(_ timeout: TimeInterval = 10, _ condition: @MainActor () -> Bool) async -> Bool {
        let deadline = Date().addingTimeInterval(timeout)
        while Date() < deadline {
            if condition() { return true }
            try? await Task.sleep(nanoseconds: 20_000_000)
        }
        return condition()
    }

    private func reply(_ web: WKWebView) async -> [String: Any]? {
        var text = ""
        let deadline = Date().addingTimeInterval(10)
        while Date() < deadline && text.isEmpty {
            text = await eval(web, "window.__reply || ''") ?? ""
            if text.isEmpty { try? await Task.sleep(nanoseconds: 20_000_000) }
        }
        return JSON.parse(text) as? [String: Any]
    }

    private func mainConfig(lane: SSFWLane = .direct) -> WKWebViewConfiguration {
        let gateway = SsfwGateway.main(opacity: { [unowned self] in self.applied.append($0) }, lane: lane)
        return WindowManager.dashboardConfiguration(gateway: gateway)
    }

    private func call(_ web: WKWebView, id: String, method: String) async -> [String: Any]? {
        _ = await eval(web, "window.__reply = ''; ''")
        let envelope = #"{"v":1,"id":"\#(id)","method":"\#(method)","params":{}}"#
        _ = await eval(web, "window.webkit.messageHandlers.ssfw.postMessage(\(JSON.jsLiteral(envelope))); ''")
        return await reply(web)
    }

    func testTheDashboardChannelAppliesTheOpacityAndReplies() async throws {
        let (web, delegate) = await load(mainConfig(), base: dashboardOrigin + "/")
        defer { withExtendedLifetime(delegate) {} }
        let envelope = #"{"v":1,"id":"m1","method":"setWindowOpacity","params":{"opacity":0.3}}"#
        _ = await eval(web, "window.webkit.messageHandlers.ssfw.postMessage(\(JSON.jsLiteral(envelope))); ''")
        let received = await reply(web)
        let answer = try XCTUnwrap(received)
        XCTAssertEqual(answer["ok"] as? Bool, true, "\(answer)")
        XCTAssertEqual((answer["result"] as? [String: Any])?["opacity"] as? Double, 0.3)
        XCTAssertEqual(applied, [0.3])
    }

    func testTheDashboardChannelDeniesAWizardMethod() async throws {
        let (web, delegate) = await load(mainConfig(), base: dashboardOrigin + "/")
        defer { withExtendedLifetime(delegate) {} }
        let envelope = #"{"v":1,"id":"m2","method":"runInstall","params":{}}"#
        _ = await eval(web, "window.webkit.messageHandlers.ssfw.postMessage(\(JSON.jsLiteral(envelope))); ''")
        let received = await reply(web)
        let answer = try XCTUnwrap(received)
        XCTAssertEqual((answer["error"] as? [String: Any])?["code"] as? String, "denied")
        XCTAssertTrue(applied.isEmpty)
    }

    func testTheDashboardChannelDeniesALoopbackPageOnANonLivePort() async throws {
        let (web, delegate) = await load(mainConfig(), base: "http://127.0.0.1:5600/")
        defer { withExtendedLifetime(delegate) {} }
        let envelope = #"{"v":1,"id":"m3b","method":"setWindowOpacity","params":{"opacity":0.1}}"#
        _ = await eval(web, "window.webkit.messageHandlers.ssfw.postMessage(\(JSON.jsLiteral(envelope))); ''")
        let received = await reply(web)
        let answer = try XCTUnwrap(received)
        XCTAssertEqual((answer["error"] as? [String: Any])?["code"] as? String, "denied")
        XCTAssertEqual((answer["error"] as? [String: Any])?["message"] as? String, "origin is not allowed")
        XCTAssertTrue(applied.isEmpty)
    }

    func testTheDashboardChannelDeniesTheLivePortOriginWhenNoServeIsProven() async throws {
        (AppContext.shared.supervisor as? MockSupervisor)?.handles = nil
        let (web, delegate) = await load(mainConfig(), base: dashboardOrigin + "/")
        defer { withExtendedLifetime(delegate) {} }
        let envelope = #"{"v":1,"id":"m3c","method":"setWindowOpacity","params":{"opacity":0.1}}"#
        _ = await eval(web, "window.webkit.messageHandlers.ssfw.postMessage(\(JSON.jsLiteral(envelope))); ''")
        let received = await reply(web)
        let answer = try XCTUnwrap(received)
        XCTAssertEqual((answer["error"] as? [String: Any])?["code"] as? String, "denied")
        XCTAssertTrue(applied.isEmpty)
    }

    func testTheDashboardChannelDeniesAForeignPage() async throws {
        let (web, delegate) = await load(mainConfig(), base: "http://evil.example:5599/")
        defer { withExtendedLifetime(delegate) {} }
        let envelope = #"{"v":1,"id":"m3","method":"setWindowOpacity","params":{"opacity":0.1}}"#
        _ = await eval(web, "window.webkit.messageHandlers.ssfw.postMessage(\(JSON.jsLiteral(envelope))); ''")
        let received = await reply(web)
        let answer = try XCTUnwrap(received)
        XCTAssertEqual((answer["error"] as? [String: Any])?["code"] as? String, "denied")
        XCTAssertTrue(applied.isEmpty)
    }

    func testTheDashboardChannelSurvivesAPageThatCannotReceive() async throws {
        let (web, delegate) = await load(mainConfig(), base: dashboardOrigin + "/", receive: false)
        defer { withExtendedLifetime(delegate) {} }
        let envelope = #"{"v":1,"id":"m4","method":"setWindowOpacity","params":{"opacity":0.6}}"#
        _ = await eval(web, "window.webkit.messageHandlers.ssfw.postMessage(\(JSON.jsLiteral(envelope))); ''")
        let ran = await eventually { self.applied == [0.6] }
        XCTAssertTrue(ran)
    }

    func testTheDirectLanePageReadsTheHostLane() async throws {
        let (web, delegate) = await load(mainConfig(lane: .direct), base: dashboardOrigin + "/")
        defer { withExtendedLifetime(delegate) {} }
        let rawLane = await call(web, id: "l1", method: "getHostLane")
        let laneReply = try XCTUnwrap(rawLane)
        XCTAssertEqual(laneReply["ok"] as? Bool, true, "\(laneReply)")
        let laneResult = try XCTUnwrap(laneReply["result"] as? [String: Any])
        XCTAssertEqual(laneResult["lane"] as? String, "direct")
        XCTAssertEqual(laneResult["os"] as? String, "mac")
    }

    func testTheDirectLaneHasNoStoreMethods() async throws {
        let (web, delegate) = await load(mainConfig(lane: .direct), base: dashboardOrigin + "/")
        defer { withExtendedLifetime(delegate) {} }
        for method in ["getStoreState", "purchasePro", "restore"] {
            let raw = await call(web, id: "p-\(method)", method: method)
            let answer = try XCTUnwrap(raw)
            XCTAssertEqual(answer["ok"] as? Bool, false, "\(method): \(answer)")
            let code = (answer["error"] as? [String: Any])?["code"] as? String
            XCTAssertEqual(code, "unknown_method", "\(method): \(answer)")
        }
    }

    func testTheDashboardPageHasOnlyTheSsfwHandler() async throws {
        let (web, delegate) = await load(mainConfig(), base: dashboardOrigin + "/")
        defer { withExtendedLifetime(delegate) {} }
        let probe = await eval(
            web,
            "[typeof window.webkit.messageHandlers.ssfw, typeof window.webkit.messageHandlers.ssgrpc, typeof window.webkit.messageHandlers.mas, typeof window.__sigmashakeDesktop].join(',')"
        )
        XCTAssertEqual(probe, "object,undefined,undefined,undefined")
    }
}
