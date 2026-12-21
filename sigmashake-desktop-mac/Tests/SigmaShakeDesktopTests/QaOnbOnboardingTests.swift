import AppKit
import Foundation
import SsfwContract
import XCTest

@testable import SigmaShakeDesktop

@MainActor
final class QaOnbOnboardingTests: SSDTestCase {
    private let viewOrigin = "ssgview://app"
    private var bridge: RPCBridge!
    private var routed: [String] = []
    private var openedURLs: [URL] = []
    private var savedOpenURL: ((URL) -> Void)!

    override func setUpWithError() throws {
        try super.setUpWithError()
        bridge = RPCBridge()
        routed = []
        openedURLs = []
        savedOpenURL = AppContext.openURL
        AppContext.openURL = { [unowned self] url in self.openedURLs.append(url) }
    }

    override func tearDown() {
        AppContext.openURL = savedOpenURL
        super.tearDown()
    }

    private func call(
        _ gateway: SsfwGateway, window: String, _ method: String, _ params: String = "{}", origin: String? = nil
    ) async throws -> [String: Any] {
        let raw = #"{"v":1,"id":"onb","method":"\#(method)","params":\#(params)}"#
        let reply = await gateway.dispatch(raw, window: window, origin: origin ?? viewOrigin)
        return try XCTUnwrap(JSON.parse(reply) as? [String: Any], "the reply is not a JSON object: \(reply.prefix(300))")
    }

    private func errorCode(_ reply: [String: Any]) -> String? {
        (reply["error"] as? [String: Any])?["code"] as? String
    }

    private func result(_ reply: [String: Any], _ what: String) throws -> [String: Any] {
        XCTAssertEqual(reply["ok"] as? Bool, true, "\(what): \(reply)")
        return try XCTUnwrap(reply["result"] as? [String: Any], "\(what) has no result object: \(reply)")
    }

    private func repoFile(_ relative: String, file: StaticString = #filePath) throws -> String {
        let root = URL(fileURLWithPath: "\(file)")
            .deletingLastPathComponent().deletingLastPathComponent().deletingLastPathComponent()
            .deletingLastPathComponent()
        return try String(contentsOf: root.appendingPathComponent(relative), encoding: .utf8)
    }

    private func matches(_ pattern: String, in text: String, group: Int = 1) throws -> [String] {
        let regex = try NSRegularExpression(pattern: pattern)
        let range = NSRange(text.startIndex..., in: text)
        return regex.matches(in: text, range: range).compactMap { match in
            Range(match.range(at: group), in: text).map { String(text[$0]) }
        }
    }

    private let firstRunSteps = ["install", "done"]
    private let customizeSteps = ["agents", "configure", "rules", "workspace", "install", "done"]

    private func stepList(_ name: String, in script: String) throws -> [String] {
        let block = try XCTUnwrap(
            try matches(#"const \#(name): Step\[\] = \[([^\]]*)\]"#, in: script).first, "\(name) not found")
        return try matches(#""([a-z]+)""#, in: block)
    }

    func testTheBundledWizardHasTwoFirstRunScreensAndAFixedCustomizeOrder() throws {
        let html = try repoFile("shared/desktop-views/wizard/index.html")
        let sections = try matches(#"id="step-([a-z]+)""#, in: html)
        XCTAssertEqual(Set(sections), Set(customizeSteps), "the sections of the wizard page")
        XCTAssertEqual(sections.count, customizeSteps.count, "no section is repeated")

        let script = try repoFile("shared/desktop-views/wizard/index.ts")
        XCTAssertEqual(try stepList("STEP_ORDER", in: script), firstRunSteps, "the first-run order")
        XCTAssertEqual(try stepList("CUSTOMIZE_STEP_ORDER", in: script), customizeSteps, "the Customize order")
        XCTAssertTrue(html.contains(#"id="btn-customize""#), "the Get started screen links to Customize")
    }

    func testTheWizardHasNoSignInStepOnEitherLane() throws {
        let html = try repoFile("shared/desktop-views/wizard/index.html")
        XCTAssertFalse(html.contains(#"id="step-auth""#), "the sign-in section is gone")
        XCTAssertFalse(html.contains(#"id="step-profile""#), "the profile section is gone")
        let script = try repoFile("shared/desktop-views/wizard/index.ts")
        for call in ["cliAuthBrowser", "cliAuthInstallToken", "skipAuth"] {
            XCTAssertFalse(script.contains(call), "the wizard no longer calls \(call)")
        }
    }

    func testTheWizardStillRefusesAnInstallWithoutTheTermsConsent() throws {
        let script = try repoFile("shared/desktop-views/wizard/index.ts")
        XCTAssertTrue(script.contains("syncInstallGate"), "the terms gate runs on the Get started screen")
        XCTAssertTrue(script.contains("acceptTerms"), "the install call carries the consent")
    }

    func testTheStartupHasNoLicenseGateBeforeTheWizard() throws {
        let delegate = try repoFile("sigmashake-desktop-mac/Sources/SigmaShakeDesktop/AppDelegate.swift")
        XCTAssertFalse(delegate.contains("LicenseGate"))
        XCTAssertFalse(delegate.contains("licenseGatePassed"))
        XCTAssertFalse(delegate.contains("StoreKit"))
    }

    func testRunInstallThroughTheDispatcherRefusesAConsentThatIsNotTheBoolTrue() async throws {
        FakeSsg.install(in: sandbox)
        let dir = sandbox.home
        for consent in ["false", #""true""#, "1", #""yes""#, "null", "[]"] {
            let wizard = WizardRPC()
            let gateway = SsfwGateway(
                host: SSFWDesktopHost(route: { method, params in try await wizard.handle(method: method, params: params) }))
            let reply = try await call(
                gateway, window: "wizard", "runInstall", #"{"projectDir":"\#(dir)","acceptTerms":\#(consent)}"#)
            if reply["ok"] as? Bool == true {
                let inner = try XCTUnwrap(reply["result"] as? [String: Any])
                XCTAssertEqual(inner["ok"] as? Bool, false, "acceptTerms=\(consent): \(reply)")
                XCTAssertEqual(inner["error"] as? String, WizardRPC.errTermsNotAccepted, "acceptTerms=\(consent)")
                XCTAssertNil(inner["equivalentCommand"], "no ssg init ran for acceptTerms=\(consent)")
            } else {
                XCTAssertEqual(errorCode(reply), "invalid_params", "acceptTerms=\(consent): \(reply)")
            }
            XCTAssertFalse(wizard.terms.accepted, "acceptTerms=\(consent) must not record a consent")
            XCTAssertNil(WizardStateStore.load().termsAccepted, "acceptTerms=\(consent) must not write wizard.json")
        }
    }

    private func freeGateway() -> SsfwGateway {
        SsfwGateway(
            host: SSFWDesktopHost(route: { [unowned self] method, params in
                self.routed.append(method)
                return try await self.bridge.route(method: method, params: params)
            }))
    }

    func testAFirstRunWithoutALicenseReachesTheKeptSetupHandlersAndNotTheRemovedOnes() async throws {
        let gateway = freeGateway()

        let info = try result(try await call(gateway, window: "setup", "getAppInfo"), "getAppInfo")
        XCTAssertEqual(info["version"] as? String, AppContext.shared.version)

        for method in ["openSubscribeUrl", "signInAndRetry", "getInitialAuthState", "activateSubscription"] {
            let reply = try await call(gateway, window: "setup", method)
            XCTAssertEqual(reply["ok"] as? Bool, false, method)
            XCTAssertEqual((reply["error"] as? [String: Any])?["code"] as? String, "unknown_method", method)
        }
        XCTAssertTrue(openedURLs.isEmpty, "no subscribe page opens")
        XCTAssertEqual(routed, ["getAppInfo"], "the removed handlers never run")
    }

    func testTheTokenSignInCallIsUnknownThroughTheDispatcher() async throws {
        let gateway = freeGateway()
        let cases: [(json: String, label: String)] = [
            (#"{"token":""}"#, "empty"),
            (#"{"token":"   "}"#, "blank"),
            (#"{"token":"ab\u0000cd"}"#, "NUL character"),
            (#"{"token":"0123abcd"}"#, "plain token"),
        ]
        for item in cases {
            let reply = try await call(gateway, window: "setup", "signInWithToken", item.json)
            XCTAssertEqual(reply["ok"] as? Bool, false, "no sign-in runs: \(item.label)")
            XCTAssertEqual((reply["error"] as? [String: Any])?["code"] as? String, "unknown_method", item.label)
        }
    }

    func testASixteenMebibyteBlobGetsAWellFormedReplyThroughTheDispatcher() async throws {
        let target = URL(fileURLWithPath: sandbox.path("max.bin"))
        let blob = BlobDownload()
        blob.chooseDestination = { _ in target }
        var written = 0
        blob.write = { data, _ in written = data.count }
        let gateway = SsfwGateway(
            host: SSFWDesktopHost(route: { _, _ in ["ok": true] }, cells: SsfwCells(blob: blob)),
            livePort: { 5599 })
        let content = String(repeating: "A", count: 16_777_216)
        let raw = #"{"v":1,"id":"blob-big","method":"saveBlobDownload","params":{"contentB64":""# + content + #"","filename":"max.bin"}}"#
        let text = await gateway.dispatch(raw, window: "main", origin: "http://127.0.0.1:5599")
        let reply = try XCTUnwrap(JSON.parse(text) as? [String: Any], "the reply is not JSON: \(text.prefix(200))")
        XCTAssertEqual(reply["ok"] as? Bool, true, "\(text.prefix(300))")
        XCTAssertEqual(reply["id"] as? String, "blob-big", "the reply keeps the id of the call")
        XCTAssertEqual(reply["v"] as? Int, 1)
        XCTAssertEqual((reply["result"] as? [String: Any])?["path"] as? String, target.path)
        XCTAssertEqual(written, 12_582_912, "12 MiB of raw bytes reach the writer")
        XCTAssertLessThan(text.utf8.count, 4096, "the reply is small: it never echoes the content")

        let over = #"{"v":1,"id":"blob-over","method":"saveBlobDownload","params":{"contentB64":""#
            + content + #"A","filename":"max.bin"}}"#
        let refused = JSON.parse(await gateway.dispatch(over, window: "main", origin: "http://127.0.0.1:5599"))
        XCTAssertEqual(errorCode(try XCTUnwrap(refused as? [String: Any])), "invalid_params", "one char over the limit")
    }

    func testALongSetupStatusMessageIsClippedAndTheReplyShapeHolds() async throws {
        for length in [4001, 100_000] {
            let long = String(repeating: "m", count: length)
            AppContext.shared.lastSetupStatus = SetupStatus.error(stage: .daemonFailed, message: long).json
            let gateway = SsfwGateway(host: SSFWDesktopHost(route: { [unowned self] method, params in
                try await self.bridge.route(method: method, params: params)
            }))
            let reply = try result(try await call(gateway, window: "setup", "getStartupStatus"), "length \(length)")
            XCTAssertEqual(reply["hasStatus"] as? Bool, true)
            let status = try XCTUnwrap(reply["status"] as? [String: Any], "\(reply)")
            XCTAssertEqual(status["stage"] as? String, "daemon-failed")
            let message = try XCTUnwrap(status["message"] as? String)
            XCTAssertEqual(message.unicodeScalars.count, 4000, "length \(length)")
            XCTAssertTrue(long.hasPrefix(message), "the clip keeps the start of the text")
        }
    }

    func testALongHandlerErrorIsClippedAndTheReplyIsNotInvalidResult() async throws {
        let long = String(repeating: "e", count: 9000)
        let gateway = SsfwGateway(
            host: SSFWDesktopHost(route: { _, _ in ["ok": false, "error": long] }))
        let reply = try result(try await call(gateway, window: "wizard", "setProfile", #"{"profile":"newcomer"}"#), "setProfile")
        XCTAssertEqual(reply["ok"] as? Bool, false)
        XCTAssertEqual((reply["error"] as? String)?.unicodeScalars.count, 4000)
    }
}
