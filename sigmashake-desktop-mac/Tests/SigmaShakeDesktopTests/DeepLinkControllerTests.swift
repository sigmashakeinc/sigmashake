import Foundation
import XCTest

@testable import SigmaShakeDesktop

@MainActor
final class DeepLinkControllerTests: SSDTestCase {
    private func greenHandles() -> DaemonHandles {
        DaemonHandles(dashboardPort: 8765, adopted: false, daemonPID: 1, servePID: 2)
    }

    @discardableResult
    private func installGreen() -> AppContextFixture.Mocks {
        let m = AppContextFixture.install()
        m.supervisor.handles = greenHandles()
        sandbox.writeWizardJSON(#"{"setupCompleted":true}"#)
        return m
    }

    func testRulesFileRoutesToWorkspaceWithOpenFileQuery() {
        let m = installGreen()
        let c = DeepLinkController()

        c.handle(url: URL(fileURLWithPath: "/tmp/x.rules"))

        let path = m.windows.lastShowMainPath
        XCTAssertNotNil(path)
        XCTAssertTrue(
            path?.hasPrefix("/plugins/workspace/?openFile=") ?? false,
            "expected workspace openFile route, got \(String(describing: path))")
        XCTAssertEqual(m.windows.log.count("showMain"), 1)
        let encoded = path!.replacingOccurrences(
            of: "/plugins/workspace/?openFile=", with: "")
        XCTAssertEqual(encoded.removingPercentEncoding, "/tmp/x.rules")
    }

    func testNonRulesFileIsIgnored() {
        let m = installGreen()
        let c = DeepLinkController()

        c.handle(url: URL(fileURLWithPath: "/tmp/notes.txt"))

        XCTAssertNil(m.windows.lastShowMainPath)
        XCTAssertEqual(m.windows.log.count("showMain"), 0)
    }

    func testRulesSuffixIsCaseSensitiveUppercaseIgnored() {
        let m = installGreen()
        let c = DeepLinkController()

        c.handle(url: URL(fileURLWithPath: "/tmp/X.RULES"))

        XCTAssertNil(m.windows.lastShowMainPath)
        XCTAssertEqual(m.windows.log.count("showMain"), 0)
    }

    func testFileWithRulesInNameButWrongSuffixIgnored() {
        let m = installGreen()
        let c = DeepLinkController()

        c.handle(url: URL(fileURLWithPath: "/tmp/rules.json"))

        XCTAssertNil(m.windows.lastShowMainPath)
        XCTAssertEqual(m.windows.log.count("showMain"), 0)
    }

    func testRulesFileParkedWhenDaemonGateRed() {
        let m = AppContextFixture.install()
        m.supervisor.handles = nil
        sandbox.writeWizardJSON(#"{"setupCompleted":true}"#)
        let c = DeepLinkController()

        c.handle(url: URL(fileURLWithPath: "/tmp/parked.rules"))
        XCTAssertNil(m.windows.lastShowMainPath)
        XCTAssertEqual(m.windows.log.count("showMain"), 0)

        m.supervisor.handles = greenHandles()
        c.flushPendingFileOpens()
        XCTAssertEqual(m.windows.log.count("showMain"), 1)
        XCTAssertTrue(
            m.windows.lastShowMainPath?.contains("openFile=") ?? false)
        XCTAssertTrue(
            m.windows.lastShowMainPath?.contains("parked.rules") ?? false)
    }

    func testRulesFileParkedWhenWizardGateRed() {
        let m = AppContextFixture.install()
        m.supervisor.handles = greenHandles()
        let c = DeepLinkController()

        c.handle(url: URL(fileURLWithPath: "/tmp/wait.rules"))
        XCTAssertNil(m.windows.lastShowMainPath)
        XCTAssertEqual(m.windows.log.count("showMain"), 0)

        sandbox.writeWizardJSON(#"{"setupCompleted":true}"#)
        c.flushPendingFileOpens()
        XCTAssertEqual(m.windows.log.count("showMain"), 1)
        XCTAssertTrue(
            m.windows.lastShowMainPath?.contains("wait.rules") ?? false)
    }

    func testWizardJSONFalseKeepsGateRed() {
        let m = AppContextFixture.install()
        m.supervisor.handles = greenHandles()
        sandbox.writeWizardJSON(#"{"setupCompleted":false}"#)
        let c = DeepLinkController()

        c.handle(url: URL(fileURLWithPath: "/tmp/x.rules"))

        XCTAssertNil(m.windows.lastShowMainPath)
        XCTAssertEqual(m.windows.log.count("showMain"), 0)
    }

    func testMultiplePendingDrainInFIFOOrder() {
        let m = AppContextFixture.install()
        m.supervisor.handles = nil
        sandbox.writeWizardJSON(#"{"setupCompleted":true}"#)
        let c = DeepLinkController()

        c.handle(url: URL(fileURLWithPath: "/tmp/a.rules"))
        c.handle(url: URL(fileURLWithPath: "/tmp/b.rules"))
        c.handle(url: URL(fileURLWithPath: "/tmp/c.rules"))
        XCTAssertEqual(m.windows.log.count("showMain"), 0)

        m.supervisor.handles = greenHandles()
        c.flushPendingFileOpens()

        XCTAssertEqual(m.windows.log.count("showMain"), 3)
        XCTAssertTrue(m.windows.lastShowMainPath?.contains("c.rules") ?? false)
    }

    func testFlushClearsQueueSoSecondFlushIsNoOp() {
        let m = installGreen()
        let c = DeepLinkController()

        c.handle(url: URL(fileURLWithPath: "/tmp/once.rules"))
        XCTAssertEqual(m.windows.log.count("showMain"), 1)

        c.flushPendingFileOpens()
        XCTAssertEqual(m.windows.log.count("showMain"), 1)
    }

    func testFlushNoOpWhenDaemonGateRedAndQueueEmpty() {
        let m = AppContextFixture.install()
        m.supervisor.handles = nil
        sandbox.writeWizardJSON(#"{"setupCompleted":true}"#)
        let c = DeepLinkController()

        c.flushPendingFileOpens()

        XCTAssertEqual(m.windows.log.count("showMain"), 0)
        XCTAssertNil(m.windows.lastShowMainPath)
    }

    func testFlushNoOpWhenWizardIncompleteAndQueueEmpty() {
        let m = AppContextFixture.install()
        m.supervisor.handles = greenHandles()
        let c = DeepLinkController()

        c.flushPendingFileOpens()

        XCTAssertEqual(m.windows.log.count("showMain"), 0)
        XCTAssertNil(m.windows.lastShowMainPath)
    }

    func testFlushNoOpWhenBothGatesGreenButQueueEmpty() {
        let m = installGreen()
        let c = DeepLinkController()

        c.flushPendingFileOpens()

        XCTAssertEqual(m.windows.log.count("showMain"), 0)
        XCTAssertNil(m.windows.lastShowMainPath)
    }

    func testFlushNoOpWhenSupervisorSlotMissing() {
        let m = AppContextFixture.install()
        AppContext.shared.supervisor = nil
        sandbox.writeWizardJSON(#"{"setupCompleted":true}"#)
        let c = DeepLinkController()

        c.handle(url: URL(fileURLWithPath: "/tmp/x.rules"))

        XCTAssertEqual(m.windows.log.count("showMain"), 0)
        XCTAssertNil(m.windows.lastShowMainPath)
    }

    func testSchemeLaunchShowsMainEmptyPathWhenGatesGreen() {
        let m = installGreen()
        let c = DeepLinkController()

        c.handle(url: URL(string: "sigmashake://open")!)

        XCTAssertEqual(m.windows.log.count("showMain"), 1)
        XCTAssertEqual(m.windows.lastShowMainPath, "")
    }

    func testSchemeLaunchNoOpWhenDaemonGateRed() {
        let m = AppContextFixture.install()
        m.supervisor.handles = nil
        sandbox.writeWizardJSON(#"{"setupCompleted":true}"#)
        let c = DeepLinkController()

        c.handle(url: URL(string: "sigmashake://open")!)

        XCTAssertEqual(m.windows.log.count("showMain"), 0)
        XCTAssertNil(m.windows.lastShowMainPath)
    }

    func testSchemeLaunchNoOpWhenWizardIncomplete() {
        let m = AppContextFixture.install()
        m.supervisor.handles = greenHandles()
        let c = DeepLinkController()

        c.handle(url: URL(string: "sigmashake://open")!)

        XCTAssertEqual(m.windows.log.count("showMain"), 0)
        XCTAssertNil(m.windows.lastShowMainPath)
    }

    func testSchemeLaunchDoesNotPark() {
        let m = AppContextFixture.install()
        m.supervisor.handles = nil
        sandbox.writeWizardJSON(#"{"setupCompleted":true}"#)
        let c = DeepLinkController()

        c.handle(url: URL(string: "sigmashake://open")!)
        m.supervisor.handles = greenHandles()
        c.flushPendingFileOpens()

        XCTAssertEqual(m.windows.log.count("showMain"), 0)
    }

    func testUnknownSchemeIsIgnored() {
        let m = installGreen()
        let c = DeepLinkController()

        c.handle(url: URL(string: "https://sigmashake.com/x")!)

        XCTAssertEqual(m.windows.log.count("showMain"), 0)
        XCTAssertNil(m.windows.lastShowMainPath)
    }

    func testSchemeLaunchWithHostAndPathStillEmptyTarget() {
        let m = installGreen()
        let c = DeepLinkController()

        c.handle(url: URL(string: "sigmashake://open/rules/abc?x=1")!)

        XCTAssertEqual(m.windows.lastShowMainPath, "")
    }

    func testOpenFileEncodingRoundTripsSpaceAndAmpersand() {
        let m = installGreen()
        let c = DeepLinkController()

        let original = "/tmp/my rules & stuff/a&b=c.rules"
        c.handle(url: URL(fileURLWithPath: original))

        let path = m.windows.lastShowMainPath
        XCTAssertNotNil(path)
        let prefix = "/plugins/workspace/?openFile="
        XCTAssertTrue(path!.hasPrefix(prefix))
        let encoded = String(path!.dropFirst(prefix.count))

        XCTAssertFalse(encoded.contains(" "), "space must be encoded")
        XCTAssertFalse(encoded.contains("&"), "ampersand must be encoded")
        XCTAssertFalse(encoded.contains("="), "equals must be encoded")

        XCTAssertEqual(encoded.removingPercentEncoding, original)
    }

    func testOpenFileEncodingKeepsUnreservedCharsLiteral() {
        let m = installGreen()
        let c = DeepLinkController()

        let original = "/tmp/a-b_c.d!e~f.rules"
        c.handle(url: URL(fileURLWithPath: original))

        let prefix = "/plugins/workspace/?openFile="
        let encoded = String(m.windows.lastShowMainPath!.dropFirst(prefix.count))

        XCTAssertTrue(encoded.contains("a-b_c.d!e~f.rules"))
        XCTAssertFalse(encoded.hasPrefix("/tmp"), "leading slash must be encoded")
        XCTAssertTrue(encoded.contains("%2F"), "slash should encode to %2F")
        XCTAssertEqual(encoded.removingPercentEncoding, original)
    }

    func testOpenFileEncodingHandlesUnicodePath() {
        let m = installGreen()
        let c = DeepLinkController()

        let original = "/tmp/规则/café.rules"
        c.handle(url: URL(fileURLWithPath: original))

        let prefix = "/plugins/workspace/?openFile="
        let encoded = String(m.windows.lastShowMainPath!.dropFirst(prefix.count))
        XCTAssertEqual(encoded.removingPercentEncoding, original)
    }

    func testRulesFileWithWindowsSlotMissingDoesNotCrash() {
        let m = AppContextFixture.install()
        m.supervisor.handles = greenHandles()
        sandbox.writeWizardJSON(#"{"setupCompleted":true}"#)
        AppContext.shared.windows = nil
        let c = DeepLinkController()

        c.handle(url: URL(fileURLWithPath: "/tmp/x.rules"))

        let w = MockWindowManaging()
        AppContext.shared.windows = w
        c.flushPendingFileOpens()
        XCTAssertEqual(w.log.count("showMain"), 0)
    }

    func testSchemeWithWindowsSlotMissingDoesNotCrash() {
        let m = AppContextFixture.install()
        m.supervisor.handles = greenHandles()
        sandbox.writeWizardJSON(#"{"setupCompleted":true}"#)
        AppContext.shared.windows = nil
        let c = DeepLinkController()

        c.handle(url: URL(string: "sigmashake://open")!)
    }
}
