import AppKit
import Foundation
import SsfwContract
import WebKit
import XCTest

@testable import SigmaShakeDesktop

@MainActor
final class SsfwCellsTests: SSDTestCase {
    private var savedReduce: (() -> Bool)!

    override func setUpWithError() throws {
        try super.setUpWithError()
        WebDownloadDelegate.presentSavePanel = nil
        savedReduce = desktopReduceTransparencyProvider
    }

    override func tearDown() {
        WebDownloadDelegate.presentSavePanel = nil
        desktopReduceTransparencyProvider = savedReduce
        super.tearDown()
    }

    private func lockHome() throws {
        let home = sandbox.home
        try FileManager.default.setAttributes([.posixPermissions: 0o500], ofItemAtPath: home)
        addTeardownBlock { try? FileManager.default.setAttributes([.posixPermissions: 0o700], ofItemAtPath: home) }
    }

    func testRecordSavesTheAcceptanceAndSetsTheSessionFlag() throws {
        let session = TermsSession()
        XCTAssertFalse(session.accepted)
        let now = Date(timeIntervalSince1970: 1_800_000_000)
        XCTAssertEqual(session.record(version: "2026-06-13", now: now), SsfwCellOk(ok: true))
        XCTAssertTrue(session.accepted)
        let saved = WizardStateStore.load()
        XCTAssertEqual(saved.termsAccepted, true)
        XCTAssertEqual(saved.termsVersion, "2026-06-13")
        XCTAssertEqual(saved.termsAcceptedAt, ISO8601DateFormatter().string(from: now))
    }

    func testTheSessionFlagLivesInMemoryOnly() {
        XCTAssertTrue(TermsSession().record(version: "v1").ok)
        XCTAssertFalse(TermsSession().accepted)
        XCTAssertEqual(WizardStateStore.load().termsAccepted, true)
    }

    func testTheRecordKeepsTheOtherWizardFields() {
        WizardStateStore.save { $0.profile = "newcomer" }
        XCTAssertTrue(TermsSession().record(version: "v1").ok)
        XCTAssertEqual(WizardStateStore.load().profile, "newcomer")
    }

    func testVersionsThatAreNotValidAreRefused() {
        let bad = ["", "   ", String(repeating: "v", count: TermsSession.maxVersionLength + 1), "v\u{07}1"]
        for version in bad {
            let session = TermsSession()
            let result = session.record(version: version)
            XCTAssertFalse(result.ok, "version \(version.debugDescription)")
            XCTAssertEqual(result.error, "The version of the Apache-2.0 terms is not valid.")
            XCTAssertFalse(session.accepted)
        }
        XCTAssertNil(WizardStateStore.load().termsAccepted, "a refused version writes nothing")
    }

    func testTheLongestVersionIsAccepted() {
        XCTAssertTrue(TermsSession().record(version: String(repeating: "v", count: TermsSession.maxVersionLength)).ok)
    }

    func testASaveThatFailsLeavesTheFlagFalse() throws {
        try lockHome()
        let session = TermsSession()
        let result = session.record(version: "v1")
        XCTAssertFalse(result.ok)
        XCTAssertEqual(result.error, "The acceptance could not be saved.")
        XCTAssertFalse(session.accepted)
    }

    func testTheHostAnswersFromTheSharedSession() async {
        let wizard = WizardRPC()
        let host = SSFWDesktopHost(cells: SsfwCells(terms: wizard.terms))
        let result = await host.setTermsAccepted(version: "2026-06-13")
        XCTAssertEqual(result, SsfwCellOk(ok: true))
        XCTAssertTrue(wizard.terms.accepted)
    }

    func testRunInstallAddsTheFlagAfterSetTermsAcceptedWithoutTheParam() async throws {
        FakeSsg.install(in: sandbox)
        AppContextFixture.install()
        let wizard = WizardRPC()
        XCTAssertTrue(wizard.terms.record(version: "v1").ok)
        let raw = try await wizard.handle(method: "runInstall", params: ["projectDir": sandbox.home])
        let reply = try XCTUnwrap(raw as? [String: Any])
        XCTAssertEqual(reply["ok"] as? Bool, true)
        XCTAssertTrue((reply["equivalentCommand"] as? String ?? "").contains("--accept-terms"))
    }

    func testRunInstallWithoutAnyConsentStillOmitsTheFlagSoTheGateFailsClosed() async throws {
        FakeSsg.install(in: sandbox)
        AppContextFixture.install()
        let wizard = WizardRPC()
        let raw = try await wizard.handle(method: "runInstall", params: ["projectDir": sandbox.home])
        let reply = try XCTUnwrap(raw as? [String: Any])
        XCTAssertFalse((reply["equivalentCommand"] as? String ?? "").contains("--accept-terms"))
        XCTAssertFalse(wizard.terms.accepted)
        XCTAssertNil(WizardStateStore.load().termsAccepted)
    }

    func testRunInstallRecordsTheConsentOfTheCall() async throws {
        FakeSsg.install(in: sandbox)
        AppContextFixture.install()
        let wizard = WizardRPC()
        _ = try await wizard.handle(method: "runInstall", params: ["projectDir": sandbox.home, "acceptTerms": true])
        XCTAssertTrue(wizard.terms.accepted)
        XCTAssertEqual(WizardStateStore.load().termsVersion, TermsSession.currentVersion)
    }

    func testRunInstallRefusesWhenTheConsentCannotBeSaved() async throws {
        FakeSsg.install(in: sandbox)
        AppContextFixture.install()
        try lockHome()
        let wizard = WizardRPC()
        let raw = try await wizard.handle(method: "runInstall", params: ["projectDir": sandbox.home, "acceptTerms": true])
        let reply = try XCTUnwrap(raw as? [String: Any])
        XCTAssertEqual(reply["ok"] as? Bool, false)
        XCTAssertEqual(reply["error"] as? String, "The acceptance could not be saved.")
        XCTAssertNil(reply["equivalentCommand"], "ssg init did not run")
    }

    func testTheBridgeSharesItsTermsSessionWithTheWizardHandlers() {
        let bridge = RPCBridge()
        XCTAssertFalse(bridge.cells.terms.accepted)
        XCTAssertTrue(bridge.cells.terms.record(version: "v1").ok)
        XCTAssertTrue(bridge.cells.terms.accepted)
    }

    func testTheHostHasNoTokenSignInCall() async {
        let marker = sandbox.path("token-spawn.marker")
        let stub = sandbox.makeFakeExecutable(
            "bin/ssg", body: "#!/bin/sh\necho run >> \"\(marker)\"\nexit 0\n")
        setenv("SSG_BIN", stub, 1)
        let raw = #"{"v":1,"id":"t","method":"signInWithToken","params":{"token":"magic-link-token"}}"#
        let reply = await SsfwGateway(host: SSFWDesktopHost()).dispatch(
            raw, window: "setup", origin: "ssgview://app")
        XCTAssertTrue(reply.contains("unknown_method"), reply)
        XCTAssertFalse(FileManager.default.fileExists(atPath: marker), "no process starts for a token")
    }

    func testTheHostInfoMatchesTheGeneratedContractResult() throws {
        let info = SsfwHostInfo.live(translucent: true, opacity: 0.65, reduceTransparency: false)
        XCTAssertEqual(info, SsfwHostInfo(platform: "mac", glass: true, reduceTransparency: false, opacity: 0.65))
        let result = DesktopHostInfoResult(
            glass: info.glass, opacity: info.opacity, platform: info.platform,
            reduceTransparency: info.reduceTransparency)
        let host = try XCTUnwrap(
            JSONSerialization.jsonObject(with: JSONEncoder().encode(info)) as? [String: Any])
        let contract = try XCTUnwrap(
            JSONSerialization.jsonObject(with: JSONEncoder().encode(result)) as? [String: Any])
        XCTAssertEqual(NSDictionary(dictionary: host), NSDictionary(dictionary: contract), "one contract")
    }

    func testTheHostInfoClampsTheOpacity() {
        XCTAssertEqual(SsfwHostInfo.live(translucent: true, opacity: 2, reduceTransparency: false).opacity, 1)
        XCTAssertEqual(SsfwHostInfo.live(translucent: true, opacity: -1, reduceTransparency: false).opacity, 0)
        XCTAssertEqual(SsfwHostInfo.live(translucent: true, opacity: .nan, reduceTransparency: false).opacity, 0)
        XCTAssertEqual(SsfwHostInfo.live(translucent: true, opacity: .infinity, reduceTransparency: false).opacity, 0)
    }

    func testTheHostAnswersWithTheLiveStateOfTheWindow() async {
        let live = SsfwHostInfo.live(translucent: true, opacity: 0.5, reduceTransparency: true)
        let host = SSFWDesktopHost(cells: SsfwCells(hostInfo: { live }))
        let answer = await host.desktopHostInfo()
        XCTAssertEqual(answer, live)
    }

    func testTheHostAnswersOpaqueWhenNoWindowHasAState() async {
        desktopReduceTransparencyProvider = { true }
        let host = SSFWDesktopHost(cells: SsfwCells())
        let answer = await host.desktopHostInfo()
        XCTAssertEqual(answer, SsfwHostInfo(platform: "mac", glass: false, reduceTransparency: true, opacity: 1))
    }

    func testTheGlassControllerReportsItsState() throws {
        let vc = WebViewController(
            title: "host-info", configuration: WKWebViewConfiguration(),
            defaultSize: NSSize(width: 400, height: 300), stateKey: nil, resizable: true)
        let window = try XCTUnwrap(vc.window)
        let controller = DesktopGlassController(
            window: window, webView: vc.webView, materialView: NSView(frame: .zero),
            opacity: 0.65, translucent: true, reduceTransparency: false)
        XCTAssertEqual(
            controller.hostInfo, SsfwHostInfo(platform: "mac", glass: true, reduceTransparency: false, opacity: 0.65))
        controller.setReduceTransparency(true)
        XCTAssertTrue(controller.hostInfo.reduceTransparency)
    }

    func testTheDashboardGatewayReadsTheProvider() {
        var asked = 0
        let gateway = SsfwGateway.main(opacity: { _ in }, hostInfo: { asked += 1; return nil }, livePort: { 5599 })
        XCTAssertEqual(gateway.lane, SsfwBuild.lane)
        XCTAssertEqual(asked, 0, "nothing runs until the page calls")
    }

    func testTheQueueAcceptsInAppPathsAndLoopbackUrlsOnly() {
        let good = ["/", "/plugins", "/terminal?id=1", "http://127.0.0.1:5599/", "http://127.0.0.1:5599/a?token=t"]
        for url in good { XCTAssertTrue(PendingNavigation.isAcceptable(url), url) }
        let bad = [
            "", "//evil.example/x", "/\\evil", "https://127.0.0.1:5599/", "http://localhost:5599/",
            "http://127.0.0.1/", "http://user:pw@127.0.0.1:5599/", "http://127.0.0.1.evil.example:5599/",
            "javascript:alert(1)", "ssgview://app/index.html", "/a b", "/a\nb", "x", "http://",
        ]
        for url in bad { XCTAssertFalse(PendingNavigation.isAcceptable(url), url.debugDescription) }
    }

    func testTheQueueHasALengthLimit() {
        XCTAssertTrue(PendingNavigation.isAcceptable("/" + String(repeating: "a", count: PendingNavigation.maxLength - 1)))
        XCTAssertFalse(PendingNavigation.isAcceptable("/" + String(repeating: "a", count: PendingNavigation.maxLength)))
    }

    func testTakeReturnsTheUrlOnceAndClearsIt() {
        let queue = PendingNavigation()
        XCTAssertEqual(queue.take(), "", "nothing queued")
        XCTAssertTrue(queue.queue("/workspace"))
        XCTAssertEqual(queue.take(), "/workspace")
        XCTAssertEqual(queue.take(), "", "a view that reloads does not navigate again")
    }

    func testANewUrlReplacesTheOldOneAndARefusedUrlKeepsIt() {
        let queue = PendingNavigation()
        XCTAssertTrue(queue.queue("/a"))
        XCTAssertTrue(queue.queue("/b"))
        XCTAssertFalse(queue.queue("https://evil.example/"))
        XCTAssertEqual(queue.take(), "/b")
    }

    func testTheHostReturnsAndClearsTheQueuedUrl() async {
        let cells = SsfwCells()
        let host = SSFWDesktopHost(cells: cells)
        let first = await host.getPendingNavigation()
        XCTAssertEqual(first, SsfwPendingNavigationResult(url: ""))
        cells.pending.queue("/workspace")
        let second = await host.getPendingNavigation()
        XCTAssertEqual(second.url, "/workspace")
        let third = await host.getPendingNavigation()
        XCTAssertEqual(third.url, "")
    }

    func testTheNavigateEventHasAStringPayloadThatPassesTheGeneratedValidator() throws {
        let line = try SsfwEvents.navigateEnvelope(
            url: "/workspace", window: "setup", origin: "ssgview://app", os: .linux, lane: .direct)
        let envelope = try XCTUnwrap(JSON.parse(line) as? [String: Any])
        XCTAssertEqual(envelope["event"] as? String, "navigate")
        XCTAssertEqual(envelope["payload"] as? String, "/workspace")
        XCTAssertEqual(envelope["v"] as? Int, ssfwProtocolVersion)
    }

    func testTheNavigateEventFollowsTheSupportTableOnMac() {
        let supported = ssfwSupportFor(capability: "pending-navigation", os: .mac, lane: .direct) == nil
        let attempt = { try SsfwEvents.navigateEnvelope(
            url: "/workspace", window: "setup", origin: "ssgview://app", os: .mac, lane: .direct) }
        if supported {
            XCTAssertNoThrow(try attempt())
        } else {
            XCTAssertThrowsError(try attempt(), "the generated ACL refuses the event until the contract flips")
        }
    }

    func testTheNavigateEventRefusesAUrlThatTheQueueRefuses() {
        XCTAssertThrowsError(
            try SsfwEvents.navigateEnvelope(
                url: "https://evil.example/", window: "setup", origin: "ssgview://app", os: .linux, lane: .direct)
        ) { XCTAssertEqual($0 as? SsfwEvents.Failure, .invalidUrl) }
    }

    func testTheBridgeQueuesAHandOffEvenWhenThePageIsNotReady() {
        let bridge = RPCBridge()
        XCTAssertFalse(bridge.handOffNavigation(view: "setup", url: "https://evil.example/"))
        XCTAssertEqual(bridge.cells.pending.take(), "")
        XCTAssertTrue(bridge.handOffNavigation(view: "setup", url: "/wizard"))
        XCTAssertEqual(bridge.cells.pending.take(), "/wizard", "the view pulls it with getPendingNavigation")
    }

    func testTheBridgeSendsTheEventToAReadyPage() async throws {
        let bridge = RPCBridge()
        let webView = WKWebView(frame: .zero, configuration: bridge.configuration(for: "setup"))
        bridge.attach(view: "setup", webView: webView)
        bridge.markReady(view: "setup")
        XCTAssertTrue(bridge.handOffNavigation(view: "setup", url: "/wizard"))
        XCTAssertEqual(bridge.cells.pending.take(), "/wizard")
    }

    private func makeBlob(destination: URL?, shown: ((String) -> Void)? = nil) -> BlobDownload {
        let blob = BlobDownload()
        blob.chooseDestination = { name in
            shown?(name)
            return destination
        }
        return blob
    }

    private var sampleB64: String { Data("hello blob".utf8).base64EncodedString() }

    func testASavedBlobIsWrittenToTheChosenPathOnly() async throws {
        let target = URL(fileURLWithPath: sandbox.path("saved.txt"))
        var asked: [String] = []
        let blob = makeBlob(destination: target) { asked.append($0) }
        let result = try await blob.save(filename: "report.txt", contentB64: sampleB64)
        XCTAssertEqual(result, SsfwBlobResult(path: target.path))
        XCTAssertEqual(try String(contentsOf: target, encoding: .utf8), "hello blob")
        XCTAssertEqual(asked, ["report.txt"])
    }

    func testACancelledPanelReturnsAnEmptyPathAndWritesNothing() async throws {
        var wrote = false
        let blob = makeBlob(destination: nil)
        blob.write = { _, _ in wrote = true }
        let result = try await blob.save(filename: "a.txt", contentB64: sampleB64)
        XCTAssertEqual(result, SsfwBlobResult(path: ""))
        XCTAssertFalse(wrote)
    }

    func testTheSuggestedNameIsCleanedBeforeThePanel() async throws {
        var asked: [String] = []
        let blob = makeBlob(destination: nil) { asked.append($0) }
        for name in ["../../etc/passwd", ".hidden", "", "a\u{202E}b.txt"] {
            _ = try await blob.save(filename: name, contentB64: sampleB64)
        }
        XCTAssertEqual(asked, ["passwd", "hidden", "download", "ab.txt"])
    }

    func testTheContractLimitIsSixteenMebibytesOfBase64() async throws {
        var shown = 0
        let blob = makeBlob(destination: nil) { _ in shown += 1 }
        let atLimit = String(repeating: "A", count: 16_777_216)
        _ = try await blob.save(filename: "x", contentB64: atLimit)
        XCTAssertEqual(shown, 1, "exactly 16 MiB of base64 (12 MiB raw) reaches the panel")
        do {
            _ = try await blob.save(filename: "x", contentB64: String(repeating: "A", count: 16_777_217))
            XCTFail("a blob over the limit must be refused")
        } catch {
            XCTAssertTrue("\(error)".contains("too large"), "\(error)")
            XCTAssertTrue("\(error)".contains("16 MiB"), "\(error)")
        }
        XCTAssertEqual(shown, 1, "no panel for a blob that is too large")
    }

    func testTheLargestBlobIsWrittenWithEveryByte() async throws {
        let target = URL(fileURLWithPath: sandbox.path("big.bin"))
        let blob = makeBlob(destination: target)
        _ = try await blob.save(filename: "big.bin", contentB64: String(repeating: "A", count: BlobDownload.maxBase64Length))
        let size = try XCTUnwrap(try FileManager.default.attributesOfItem(atPath: target.path)[.size] as? NSNumber)
        XCTAssertEqual(size.intValue, 12_582_912)
    }

    func testAMaxSizeBlobPassesTheSsfwDispatchPathToThePanel() async throws {
        var shown = 0
        let cells = SsfwCells(blob: makeBlob(destination: nil) { _ in shown += 1 })
        let gateway = SsfwGateway(host: SSFWDesktopHost(route: { _, _ in ["ok": true] }, cells: cells), livePort: { 5599 })
        let content = String(repeating: "A", count: 16_777_216)
        let raw = #"{"v":1,"id":"blob-max","method":"saveBlobDownload","params":{"contentB64":""# + content + #"","filename":"max.bin"}}"#
        let reply = await gateway.dispatch(raw, window: "main", origin: "http://127.0.0.1:5599")
        let parsed = try XCTUnwrap(JSON.parse(reply) as? [String: Any], "the reply is not a JSON object")
        XCTAssertEqual(parsed["ok"] as? Bool, true, "a 16 MiB blob must pass every cap of the ssfw path: \(reply.prefix(300))")
        XCTAssertEqual(shown, 1, "the max-size blob reaches the panel")
    }

    func testContentThatIsNotBase64IsRefusedBeforeThePanel() async {
        var shown = 0
        let blob = makeBlob(destination: nil) { _ in shown += 1 }
        for bad in ["not base64!", "AAA", "AA AA", "AAAA\n"] {
            do {
                _ = try await blob.save(filename: "x", contentB64: bad)
                XCTFail("must refuse \(bad.debugDescription)")
            } catch {
                XCTAssertTrue("\(error)".contains("not valid base64"), "\(error)")
            }
        }
        XCTAssertEqual(shown, 0)
    }

    func testAnEmptyBlobIsAValidFile() async throws {
        let target = URL(fileURLWithPath: sandbox.path("empty.txt"))
        let blob = makeBlob(destination: target)
        let result = try await blob.save(filename: "empty.txt", contentB64: "")
        XCTAssertEqual(result.path, target.path)
        XCTAssertEqual(try Data(contentsOf: target).count, 0)
    }

    func testAFailedWriteIsAnError() async {
        let blob = makeBlob(destination: URL(fileURLWithPath: sandbox.path("no-dir/file.txt")))
        do {
            _ = try await blob.save(filename: "x", contentB64: sampleB64)
            XCTFail("a failed write must throw")
        } catch {
            XCTAssertTrue("\(error)".contains("could not be written"), "\(error)")
        }
    }

    func testTheHostSavesThroughTheCell() async throws {
        let target = URL(fileURLWithPath: sandbox.path("host.txt"))
        let host = SSFWDesktopHost(cells: SsfwCells(blob: makeBlob(destination: target)))
        let result = try await host.saveBlobDownload(filename: "host.txt", contentB64: sampleB64)
        XCTAssertEqual(result.path, target.path)
    }

    func testTheNativePanelIsSeededWithTheNameAndCancelGivesNil() async {
        var seeded: String?
        WebDownloadDelegate.presentSavePanel = { panel, done in
            seeded = panel.nameFieldStringValue
            done(.cancel)
        }
        let url = await BlobDownload.nativePanel(suggestedFilename: "ssg-layout.json")
        XCTAssertNil(url)
        XCTAssertEqual(seeded, "ssg-layout.json")
    }

    func testTheDefaultDestinationSeamUsesTheNativePanel() async {
        WebDownloadDelegate.presentSavePanel = { _, done in done(.cancel) }
        let blob = BlobDownload()
        let result = try? await blob.save(filename: "x.txt", contentB64: sampleB64)
        XCTAssertEqual(result, SsfwBlobResult(path: ""))
    }

    func testTheDefaultWriteSeamWritesAtomically() throws {
        let target = URL(fileURLWithPath: sandbox.path("atomic.txt"))
        try BlobDownload().write(Data("x".utf8), target)
        XCTAssertEqual(try String(contentsOf: target, encoding: .utf8), "x")
    }
}
