import Foundation
import XCTest

@testable import SigmaShakeDesktop

final class MockPluginDaemons: PluginDaemonManaging {
    let log = CallLog()
    var onStart: (() -> Void)?

    private(set) var lastServePort: Int?

    func startAll(servePort: Int?) -> [String: PluginDaemonOutcome] {
        lastServePort = servePort
        log.record("startAll")
        onStart?()
        return [:]
    }

    func stopAll() { log.record("stopAll") }
}

@MainActor
final class PluginDaemonGateTests: SSDTestCase {
    private func pump(timeout: TimeInterval = 3, until cond: () -> Bool) {
        let deadline = Date().addingTimeInterval(timeout)
        while Date() < deadline, !cond() {
            RunLoop.current.run(mode: .default, before: Date().addingTimeInterval(0.02))
        }
    }

    private func settle(_ seconds: TimeInterval = 0.3) {
        let deadline = Date().addingTimeInterval(seconds)
        while Date() < deadline {
            RunLoop.current.run(mode: .default, before: Date().addingTimeInterval(0.02))
        }
    }

    override func setUpWithError() throws {
        try super.setUpWithError()
        AppContext.shared.pluginDaemons = nil
        settle(0.5)
    }

    override func tearDown() {
        AppContext.shared.pluginDaemons = nil
        super.tearDown()
    }

    private func assertTheSandboxHasNoLicense() {
        let path = (Paths.sigmashakeHome() as NSString).appendingPathComponent("license.jwt")
        XCTAssertFalse(FileManager.default.fileExists(atPath: path), "precondition: the sandbox has no license")
    }

    func testAStartupWithoutALicenseStartsTheSupervisorAndThePluginDaemons() {
        let m = AppContextFixture.install()
        let plugins = MockPluginDaemons()
        AppContext.shared.pluginDaemons = plugins
        FakeSsg.install(in: sandbox)
        assertTheSandboxHasNoLicense()

        let delegate = AppDelegate()
        delegate.startupSequence()
        pump { plugins.log.contains("startAll") }

        XCTAssertTrue(m.supervisor.log.contains("start"), "ssg serve and the daemon start with no license")
        XCTAssertEqual(plugins.log.calls, ["startAll"], "the plugin daemons start with no license")
    }

    func testARealPluginManagerStartsWithoutALicenseAndLooksForABinary() {
        let plugins = PluginDaemons()
        var looked = 0
        plugins.resolveBinary = { _ in
            looked += 1
            return nil
        }
        let result = plugins.startAll()
        XCTAssertEqual(looked, 2, "each daemon looks for its binary: no license check comes first")
        XCTAssertEqual(result.count, 2)
        XCTAssertTrue(plugins.ownedPids.isEmpty)
    }

    func testStartupStartsThePluginDaemonsOnlyAfterTheServeIsReady() {
        let m = AppContextFixture.install()
        let plugins = MockPluginDaemons()
        var serveWasStarted = false
        plugins.onStart = { serveWasStarted = m.supervisor.log.contains("start") }
        AppContext.shared.pluginDaemons = plugins
        FakeSsg.install(in: sandbox)

        let delegate = AppDelegate()
        delegate.startupSequence()
        pump { plugins.log.contains("startAll") }

        XCTAssertEqual(plugins.log.calls, ["startAll"])
        XCTAssertEqual(plugins.lastServePort, 8765, "the port that the supervisor proved is passed on")
        XCTAssertTrue(serveWasStarted, "the serve starts before the plugin daemons")
    }

    func testAServeThatFailsToStartLeavesThePluginDaemonsOff() {
        let m = AppContextFixture.install()
        m.supervisor.startResult = .failure(
            SupervisorError(kind: .spawnFailed, stage: .daemonSpawnFailed, detail: "boom"))
        let plugins = MockPluginDaemons()
        AppContext.shared.pluginDaemons = plugins
        FakeSsg.install(in: sandbox)

        let delegate = AppDelegate()
        delegate.startupSequence()
        pump { m.supervisor.log.contains("start") }
        settle()

        XCTAssertEqual(plugins.log.calls, [], "no ready serve, no plugin daemon")
    }

    func testEveryQuitPathEndsThePluginDaemons() {
        let m = AppContextFixture.install()
        _ = m
        let plugins = MockPluginDaemons()
        AppContext.shared.pluginDaemons = plugins

        AppContext.shared.stopSupervisor(fallback: .terminate)
        XCTAssertEqual(plugins.log.count("stopAll"), 1, "the terminate path")

        KeepSessionsSetting.isOn = true
        defer { KeepSessionsSetting.isOn = false }
        AppContext.shared.stopSupervisor(fallback: .terminate)
        XCTAssertEqual(plugins.log.count("stopAll"), 2, "the keep-sessions path")

        AppContext.shared.shutdownCleanup(.menuQuit)
        XCTAssertEqual(plugins.log.count("stopAll"), 3, "the shutdown cleanup")
    }

    func testThePluginDaemonCodeInstallsNoServiceAndAsksForNoPrivilege() throws {
        let url = URL(fileURLWithPath: "\(#filePath)")
            .deletingLastPathComponent().deletingLastPathComponent().deletingLastPathComponent()
            .appendingPathComponent("Sources/SigmaShakeDesktop/PluginDaemons.swift")
        let text = try String(contentsOf: url, encoding: .utf8)
        let code = text.split(separator: "\n", omittingEmptySubsequences: false)
            .filter { !$0.trimmingCharacters(in: .whitespaces).hasPrefix("//") }
            .joined(separator: "\n")
        for banned in [
            "SMAppService", "launchctl", "LaunchAgent", "LaunchDaemon", "SMJobBless", "osascript", "sudo",
            "AuthorizationExecuteWithPrivileges", "setuid", "tailnet", "0.0.0.0", "localhost",
        ] {
            XCTAssertFalse(code.contains(banned), "PluginDaemons.swift must not use \(banned)")
        }
        XCTAssertTrue(code.contains("ownProcessGroup: true"), "the child runs in its own process group")
    }

    func testTheAppWillTerminateHookEndsThePluginDaemons() {
        let m = AppContextFixture.install()
        _ = m
        let plugins = MockPluginDaemons()
        AppContext.shared.pluginDaemons = plugins
        AppDelegate().applicationWillTerminate(Notification(name: NSApplication.willTerminateNotification))
        XCTAssertTrue(plugins.log.contains("stopAll"))
    }
}
