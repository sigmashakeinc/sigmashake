import Darwin
import Foundation
import XCTest

@testable import SigmaShakeDesktop

@MainActor
final class DeepLinkDrainE2ETests: SSDTestCase {
    private var realSup: DaemonSupervisor?

    override func tearDown() {
        realSup?.stop()
        realSup = nil
        usleep(300_000)
        super.tearDown()
    }

    private func freeHighPort(preferred: Int) -> Int { kernelAssignedPort() }

    @discardableResult
    private func waitUntil(_ timeout: TimeInterval = 15, _ cond: @MainActor () -> Bool) async -> Bool {
        let deadline = Date().addingTimeInterval(timeout)
        while Date() < deadline {
            if cond() { return true }
            try? await Task.sleep(nanoseconds: 50_000_000)
        }
        return cond()
    }

    private func completeWizard() {
        sandbox.writeWizardJSON(#"{"setupCompleted":true}"#)
    }

    func testParkedFileDrainsOnRealSupervisorUpAndWizardComplete() async throws {
        FakeSsg.install(in: sandbox, version: "6.6.6")
        let mocks = AppContextFixture.install()

        let port = freeHighPort(preferred: 59410)
        XCTAssertTrue(
            DaemonSupervisor.isPortBindable(port),
            "precondition: the injected high port must be free")
        let realSup = DaemonSupervisor(ports: [port])
        self.realSup = realSup
        AppContext.shared.supervisor = realSup

        let deep = DeepLinkController()
        AppContext.shared.deepLink = deep

        XCTAssertNil(realSup.handles, "precondition: supervisor has no handles before start()")
        XCTAssertFalse(WizardStateStore.isComplete(), "precondition: wizard not complete before write")

        let rulesPath = sandbox.path("demo.rules")
        sandbox.write("demo.rules", "x // a rule")
        deep.handle(url: URL(fileURLWithPath: rulesPath))

        XCTAssertFalse(
            mocks.windows.log.contains("showMain"),
            "parked file must not route while both gates are red")
        XCTAssertNil(mocks.windows.lastShowMainPath)

        let h = try realSup.start()
        XCTAssertEqual(
            h.dashboardPort, port,
            "spawned serve should bind the injected high port")
        XCTAssertNotNil(realSup.handles, "start() must set the supervisor's handles")
        completeWizard()
        XCTAssertTrue(WizardStateStore.isComplete(), "wizard.json should now read complete")

        deep.flushPendingFileOpens()

        let drained = await waitUntil { mocks.windows.log.contains("showMain") }
        XCTAssertTrue(
            drained,
            "the parked .rules file must drain to showMain once both real gates are green")
        XCTAssertEqual(mocks.windows.log.count("showMain"), 1)

        let routed = try XCTUnwrap(mocks.windows.lastShowMainPath)
        let prefix = "/plugins/workspace/?openFile="
        XCTAssertTrue(
            routed.hasPrefix(prefix),
            "drained route should target the workspace openFile query, got \(routed)")
        let encoded = String(routed.dropFirst(prefix.count))
        XCTAssertEqual(
            encoded.removingPercentEncoding, rulesPath,
            "the percent-encoded suffix must round-trip to the delivered path")
    }

    func testMultipleParkedFilesDrainFIFOThroughRealGate() async throws {
        FakeSsg.install(in: sandbox, version: "6.6.6")
        let mocks = AppContextFixture.install()

        let port = freeHighPort(preferred: 59430)
        let realSup = DaemonSupervisor(ports: [port])
        self.realSup = realSup
        AppContext.shared.supervisor = realSup

        let deep = DeepLinkController()
        AppContext.shared.deepLink = deep

        let p1 = sandbox.path("first.rules")
        let p2 = sandbox.path("second.rules")
        let p3 = sandbox.path("third.rules")
        for (rel, abs) in [("first.rules", p1), ("second.rules", p2), ("third.rules", p3)] {
            sandbox.write(rel, "// \(rel)")
            deep.handle(url: URL(fileURLWithPath: abs))
        }
        XCTAssertEqual(
            mocks.windows.log.count("showMain"), 0,
            "nothing routes while the real gate is red")

        let h = try realSup.start()
        XCTAssertEqual(h.dashboardPort, port)
        completeWizard()
        deep.flushPendingFileOpens()

        let drainedAll = await waitUntil { mocks.windows.log.count("showMain") == 3 }
        XCTAssertTrue(
            drainedAll,
            "all three parked files must drain on a single flush")
        XCTAssertEqual(
            mocks.windows.log.count("showMain"), 3,
            "every parked file routes exactly once")

        let routed = try XCTUnwrap(mocks.windows.lastShowMainPath)
        let prefix = "/plugins/workspace/?openFile="
        let encoded = String(routed.dropFirst(prefix.count))
        XCTAssertEqual(
            encoded.removingPercentEncoding, p3,
            "FIFO drain: the last recorded route must be the last-queued file")
    }

    func testSchemeLaunchForegroundsWhenRealGatesGreenAndIsNoOpWhenRed() async throws {
        FakeSsg.install(in: sandbox, version: "6.6.6")
        let mocks = AppContextFixture.install()

        let port = freeHighPort(preferred: 59450)
        let realSup = DaemonSupervisor(ports: [port])
        self.realSup = realSup
        AppContext.shared.supervisor = realSup

        let deep = DeepLinkController()
        AppContext.shared.deepLink = deep

        let h = try realSup.start()
        XCTAssertEqual(h.dashboardPort, port)
        completeWizard()
        XCTAssertTrue(WizardStateStore.isComplete())

        deep.handle(url: URL(string: "sigmashake://open")!)
        let schemeShown = await waitUntil { mocks.windows.log.contains("showMain") }
        XCTAssertTrue(
            schemeShown,
            "a scheme launch under green gates should foreground the dashboard")
        XCTAssertEqual(mocks.windows.log.count("showMain"), 1)
        XCTAssertEqual(
            mocks.windows.lastShowMainPath, "",
            "scheme foreground uses an empty target path")

        realSup.stop()
        XCTAssertNil(realSup.handles, "stop() clears the daemon gate")
        sandbox.write("wizard.json", #"{"setupCompleted":false}"#)
        XCTAssertFalse(WizardStateStore.isComplete(), "wizard gate is red again")

        mocks.windows.log.reset()
        mocks.windows.lastShowMainPath = nil

        deep.handle(url: URL(string: "sigmashake://open")!)
        XCTAssertFalse(
            mocks.windows.log.contains("showMain"),
            "scheme launch under red gates must be a no-op")

        deep.flushPendingFileOpens()
        XCTAssertEqual(
            mocks.windows.log.count("showMain"), 0,
            "scheme URLs do not park, so a later flush must not replay one")
        XCTAssertNil(mocks.windows.lastShowMainPath)
    }
}
