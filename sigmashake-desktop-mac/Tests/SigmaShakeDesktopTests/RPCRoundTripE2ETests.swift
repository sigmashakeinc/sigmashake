import AppKit
import Foundation
import WebKit
import XCTest

@testable import SigmaShakeDesktop

@MainActor
final class RPCRoundTripE2ETests: SSDTestCase {

    private final class LoadDelegate: NSObject, WKNavigationDelegate {
        let loaded: XCTestExpectation
        init(_ loaded: XCTestExpectation) { self.loaded = loaded }
        func webView(_ webView: WKWebView, didFinish navigation: WKNavigation!) {
            loaded.fulfill()
        }
    }

    private static let recorderPage = """
        <html><body>e2e<script>
        window.__events = [];
        window.__ssfw = { receive: function (d) { window.__events.push(typeof d === 'string' ? d : JSON.stringify(d)); } };
        </script></body></html>
        """

    private func makeWebView(_ bridge: RPCBridge, _ view: String) -> WKWebView {
        let web = WKWebView(
            frame: NSRect(x: 0, y: 0, width: 400, height: 300), configuration: bridge.configuration(for: view))
        bridge.attach(view: view, webView: web)
        return web
    }

    private func loadRecorder(
        _ bridge: RPCBridge, _ view: String, base: String = "ssgview://app/e2e/"
    ) async -> (web: WKWebView, delegate: LoadDelegate) {
        let web = makeWebView(bridge, view)
        let exp = expectation(description: "loaded-\(view)-\(base)")
        let delegate = LoadDelegate(exp)
        web.navigationDelegate = delegate
        web.loadHTMLString(Self.recorderPage, baseURL: URL(string: base))
        await fulfillment(of: [exp], timeout: 15)
        return (web, delegate)
    }

    private func evalString(_ web: WKWebView, _ js: String) async -> String? {
        await withCheckedContinuation { (cont: CheckedContinuation<String?, Never>) in
            web.evaluateJavaScript(js) { value, _ in
                cont.resume(returning: value as? String)
            }
        }
    }

    @discardableResult
    private func waitUntil(_ timeout: TimeInterval = 15, _ cond: @MainActor () async -> Bool) async -> Bool {
        let deadline = Date().addingTimeInterval(timeout)
        while Date() < deadline {
            if await cond() { return true }
            try? await Task.sleep(nanoseconds: 50_000_000)
        }
        return await cond()
    }

    private func events(_ web: WKWebView) async -> [[String: Any]] {
        let text = await evalString(web, "JSON.stringify(window.__events || [])") ?? "[]"
        let raw = (JSON.parse(text) as? [String]) ?? []
        return raw.compactMap { JSON.parse($0) as? [String: Any] }
    }

    private func waitForEvents(_ web: WKWebView, count: Int) async -> [[String: Any]] {
        _ = await waitUntil { await self.events(web).count >= count }
        return await events(web)
    }

    private func postEnvelope(_ web: WKWebView, _ envelope: String) async {
        _ = await evalString(web, "window.webkit.messageHandlers.ssfw.postMessage(\(JSON.jsLiteral(envelope))); ''")
    }

    private func status(_ event: [String: Any]) -> String? {
        (event["payload"] as? [String: Any])?["status"] as? String
    }

    func testThePageThatInstallsSsfwPingsTheBridgeReady() async throws {
        let bridge = RPCBridge()
        let (web, delegate) = await loadRecorder(bridge, "setup")
        defer { withExtendedLifetime((web, delegate)) {} }
        let ready = await waitUntil { bridge.readyViews.contains("setup") }
        XCTAssertTrue(ready, "the bootstrap script never posted the ready ping")
        XCTAssertFalse(bridge.readyViews.contains("wizard"), "the ping takes the view from the attached webview")
    }

    func testEventsQueuedBeforeThePageLoadsArriveInOrder() async throws {
        let bridge = RPCBridge()
        let web = makeWebView(bridge, "setup")
        bridge.push(view: "setup", message: "setupStatus", payload: SetupStatus.resolving.json)
        bridge.push(view: "setup", message: "setupStatus", payload: SetupStatus.startingDaemon.json)
        let exp = expectation(description: "loaded")
        let delegate = LoadDelegate(exp)
        web.navigationDelegate = delegate
        web.loadHTMLString(Self.recorderPage, baseURL: URL(string: "ssgview://app/e2e/"))
        await fulfillment(of: [exp], timeout: 15)
        defer { withExtendedLifetime(delegate) {} }

        let got = await waitForEvents(web, count: 2)
        XCTAssertEqual(got.compactMap(status), ["resolving", "starting-daemon"])
        for event in got {
            XCTAssertEqual(event["v"] as? Int, 1)
            XCTAssertEqual(event["event"] as? String, "setupStatus")
        }
    }

    func testPushToAReadyPageDeliversTheEventEnvelope() async throws {
        let bridge = RPCBridge()
        let (web, delegate) = await loadRecorder(bridge, "setup")
        defer { withExtendedLifetime(delegate) {} }
        _ = await waitUntil { bridge.readyViews.contains("setup") }

        bridge.push(
            view: "setup", message: "setupStatus",
            payload: SetupStatus.downloadingSsg(percent: 42, bytes: 100, total: 200).json)
        bridge.push(
            view: "setup", message: "setupStatus",
            payload: SetupStatus.error(stage: .daemonFailed, message: "no daemon").json)

        let got = await waitForEvents(web, count: 2)
        XCTAssertEqual(got.compactMap(status), ["downloading-ssg", "error"])
        let download = try XCTUnwrap(got.first?["payload"] as? [String: Any])
        XCTAssertEqual(download["percent"] as? Int, 42)
        XCTAssertEqual(download["bytes"] as? Int, 100)
        XCTAssertEqual(download["total"] as? Int, 200)
        let failure = try XCTUnwrap(got.last?["payload"] as? [String: Any])
        XCTAssertEqual(failure["stage"] as? String, "daemon-failed")
        XCTAssertEqual(failure["message"] as? String, "no daemon")
    }

    func testAPayloadThatFailsTheContractNeverReachesThePage() async throws {
        let bridge = RPCBridge()
        let (web, delegate) = await loadRecorder(bridge, "setup")
        defer { withExtendedLifetime(delegate) {} }
        _ = await waitUntil { bridge.readyViews.contains("setup") }

        bridge.push(view: "setup", message: "setupStatus", payload: ["status": "bogus"])
        bridge.push(view: "setup", message: "setupStatus", payload: ["status": "ready", "percent": 500])
        bridge.push(view: "setup", message: "setupStatus", payload: SetupStatus.ready.json)

        let got = await waitForEvents(web, count: 1)
        XCTAssertEqual(got.compactMap(status), ["ready"])
    }

    func testAnEventThatIsNotInTheContractNeverReachesThePage() async throws {
        let bridge = RPCBridge()
        let (web, delegate) = await loadRecorder(bridge, "setup")
        defer { withExtendedLifetime(delegate) {} }
        _ = await waitUntil { bridge.readyViews.contains("setup") }

        bridge.push(view: "setup", message: "ping", payload: ["hello": "world"])
        bridge.push(view: "setup", message: "setupStatus", payload: SetupStatus.ready.json)

        let got = await waitForEvents(web, count: 1)
        XCTAssertEqual(got.compactMap { $0["event"] as? String }, ["setupStatus"])
    }

    func testAPageOfAForeignOriginGetsNoEvent() async throws {
        let bridge = RPCBridge()
        let (web, delegate) = await loadRecorder(bridge, "setup", base: "https://evil.example/")
        defer { withExtendedLifetime(delegate) {} }
        _ = await waitUntil { bridge.readyViews.contains("setup") }

        bridge.push(view: "setup", message: "setupStatus", payload: SetupStatus.ready.json)
        await postEnvelope(web, #"{"v":1,"id":"w1","method":"getAppInfo","params":{}}"#)
        let got = await waitForEvents(web, count: 1)
        XCTAssertEqual(got.count, 1, "only the reply of the denied request: \(got)")
        XCTAssertEqual(got.first?["ok"] as? Bool, false)
        XCTAssertNil(got.first?["event"])
    }

    func testAnEventForTheWizardWindowIsRefusedBecauseItsGrantHasNoSetupStatus() async throws {
        let bridge = RPCBridge()
        let (web, delegate) = await loadRecorder(bridge, "wizard")
        defer { withExtendedLifetime(delegate) {} }
        _ = await waitUntil { bridge.readyViews.contains("wizard") }

        bridge.push(view: "wizard", message: "setupStatus", payload: SetupStatus.ready.json)
        await postEnvelope(web, #"{"v":1,"id":"w2","method":"getWizardState","params":{}}"#)
        let got = await waitForEvents(web, count: 1)
        XCTAssertEqual(got.count, 1, "\(got)")
        XCTAssertNil(got.first?["event"])
    }

    func testGetAppInfoRequestRoundTripsOverTheEnvelope() async throws {
        let bridge = RPCBridge()
        let (web, delegate) = await loadRecorder(bridge, "setup")
        defer { withExtendedLifetime(delegate) {} }

        await postEnvelope(web, #"{"v":1,"id":"a1","method":"getAppInfo","params":{}}"#)
        let got = await waitForEvents(web, count: 1)
        let reply = try XCTUnwrap(got.first, "getAppInfo never resolved over the channel")
        XCTAssertEqual(reply["ok"] as? Bool, true, "\(reply)")
        XCTAssertEqual(reply["id"] as? String, "a1")
        XCTAssertEqual((reply["result"] as? [String: Any])?["version"] as? String, AppContext.shared.version)
    }

    func testSetProfileRoundTripsAndPersistsToWizardJSON() async throws {
        XCTAssertNil(WizardStateStore.load().profile, "sandbox should start without a profile")

        let bridge = RPCBridge()
        let (web, delegate) = await loadRecorder(bridge, "wizard")
        defer { withExtendedLifetime(delegate) {} }

        await postEnvelope(web, #"{"v":1,"id":"s1","method":"setProfile","params":{"profile":"newcomer"}}"#)
        let got = await waitForEvents(web, count: 1)
        let reply = try XCTUnwrap(got.first, "setProfile never resolved over the channel")
        XCTAssertEqual(reply["ok"] as? Bool, true, "\(reply)")

        let persisted = await waitUntil { WizardStateStore.load().profile == "newcomer" }
        XCTAssertTrue(
            persisted,
            "setProfile should persist profile=newcomer to wizard.json; got \(WizardStateStore.load().profile ?? "nil")"
        )
    }

    private func bundledViewExists(_ view: String) -> Bool {
        guard let dir = Resources.viewDir(view) else { return false }
        return FileManager.default.fileExists(atPath: dir.appendingPathComponent("index.js").path)
    }

    private func loadBundledView(_ bridge: RPCBridge, _ view: String) async throws -> (WKWebView, LoadDelegate) {
        try XCTSkipUnless(
            bundledViewExists(view), "run `bun run scripts/bundle-views.ts` first: Resources/views/\(view) is missing")
        let web = makeWebView(bridge, view)
        let exp = expectation(description: "loaded-bundled-\(view)")
        let delegate = LoadDelegate(exp)
        web.navigationDelegate = delegate
        web.load(URLRequest(url: ViewScheme.url(view)))
        await fulfillment(of: [exp], timeout: 15)
        return (web, delegate)
    }

    func testTheBundledSetupViewAsksForTheVersionAndRendersThePushedStatus() async throws {
        AppContext.shared.lastSetupStatus = nil
        let bridge = RPCBridge()
        let (web, delegate) = try await loadBundledView(bridge, "setup")
        defer { withExtendedLifetime(delegate) {} }

        let version = "v\(AppContext.shared.version)"
        let shown = await waitUntil {
            await self.evalString(web, "document.getElementById('version').textContent") == version
        }
        XCTAssertTrue(shown, "the setup view never showed the version of getAppInfo")
        XCTAssertTrue(bridge.readyViews.contains("setup"), "the generated client installs window.__ssfw")

        bridge.push(view: "setup", message: "setupStatus", payload: SetupStatus.startingDaemon.json)
        let starting = await waitUntil {
            await self.evalString(web, "document.getElementById('stage').textContent")?.hasPrefix("Starting governance service") == true
        }
        XCTAssertTrue(starting, "the view did not render the starting-daemon status")

        bridge.push(
            view: "setup", message: "setupStatus",
            payload: SetupStatus.error(stage: .daemonFailed, message: "The service did not start.").json)
        let failed = await waitUntil {
            await self.evalString(web, "document.getElementById('title').textContent") == "Startup failed"
        }
        XCTAssertTrue(failed, "the view did not render the startup-failed screen")
    }

    func testTheBundledSetupViewCatchesUpWithTheLastStatus() async throws {
        AppContext.shared.lastSetupStatus = SetupStatus.error(stage: .daemonFailed, message: "late").json
        let bridge = RPCBridge()
        let (web, delegate) = try await loadBundledView(bridge, "setup")
        defer { withExtendedLifetime(delegate) {} }
        let caught = await waitUntil {
            await self.evalString(web, "document.getElementById('title').textContent") == "Startup failed"
        }
        XCTAssertTrue(caught, "the reloaded setup view did not render the last status")
    }

    func testTheBundledWizardViewInstallsTheGeneratedClient() async throws {
        let bridge = RPCBridge()
        let (web, delegate) = try await loadBundledView(bridge, "wizard")
        defer { withExtendedLifetime((web, delegate)) {} }
        let ready = await waitUntil { bridge.readyViews.contains("wizard") }
        XCTAssertTrue(ready, "the wizard view never installed window.__ssfw")
    }
}
