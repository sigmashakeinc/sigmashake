import Foundation
import XCTest

@testable import SigmaShakeDesktop

@MainActor
final class PluginDaemonsTests: SSDTestCase {

    private final class Seen {
        var resolved: [String] = []
        var probed: [String] = []
        var watchdogs: [[Int32]] = []
    }

    private func makePlugins(
        specs: [PluginDaemonSpec] = [.vitals], seen: Seen = Seen()
    ) -> (PluginDaemons, Seen) {
        let logDir = sandbox.path("plugin-logs")
        let plugins = PluginDaemons()
        plugins.specs = specs
        plugins.isMAS = { false }
        plugins.logDirectory = { logDir }
        plugins.baseEnvironment = { ["PATH": "/usr/bin:/bin"] }
        plugins.armWatchdog = { children in
            seen.watchdogs.append(children.map(\.pid))
            return nil
        }
        plugins.readyAttempts = 3
        plugins.readyIntervalMicros = 1_000
        plugins.terminateGraceSeconds = 2
        plugins.portFree = { _ in true }
        plugins.listeners = { _ in [] }
        plugins.probe = { spec in
            seen.probed.append(spec.name)
            return .unreachable
        }
        plugins.resolveBinary = { spec in
            seen.resolved.append(spec.name)
            return nil
        }
        return (plugins, seen)
    }

    private func fakeDaemon(_ name: String, body: String? = nil) -> String {
        let args = sandbox.path("\(name).args")
        let addr = sandbox.path("\(name).addr")
        let script =
            body ?? "#!/bin/sh\necho \"$@\" > '\(args)'\necho \"$OPENRIG_ADDR\" > '\(addr)'\nexec /bin/sleep 30\n"
        return sandbox.makeFakeExecutable(name, body: script)
    }

    private func isAlive(_ pid: Int32) -> Bool { kill(pid, 0) == 0 }

    private func waitUntil(timeout: TimeInterval = 3, _ condition: () -> Bool) -> Bool {
        let deadline = Date().addingTimeInterval(timeout)
        while Date() < deadline {
            if condition() { return true }
            usleep(10_000)
        }
        return condition()
    }

    private func read(_ path: String) -> String? {
        try? String(contentsOfFile: path, encoding: .utf8).trimmingCharacters(in: .whitespacesAndNewlines)
    }

    func testTheVitalsSpecRunsWithoutUiOnTheLoopbackPort() {
        let spec = PluginDaemonSpec.vitals
        XCTAssertEqual(spec.port, 7914)
        XCTAssertEqual(spec.address, "127.0.0.1:7914")
        XCTAssertEqual(spec.arguments(logFile: "/x"), ["daemon", "--no-ui", "--listen", "127.0.0.1:7914"])
        XCTAssertEqual(spec.binaryName, "sigmashake-vitals")
        XCTAssertEqual(spec.identity, .header(name: "X-Sigmashake-Service", value: "sigmashake-vitals"))
        XCTAssertNil(spec.environment(base: [:])["OPENRIG_ADDR"], "vitals takes its address from the argument")
    }

    func testTheOpenrigSpecRunsWithoutUiAndTakesItsAddressFromTheEnvironment() {
        let spec = PluginDaemonSpec.openrig
        XCTAssertEqual(spec.port, 7957)
        XCTAssertEqual(spec.arguments(logFile: "/logs/openrigd.log"), ["--no-ui", "--log-file", "/logs/openrigd.log"])
        XCTAssertEqual(spec.environment(base: ["A": "1"])["OPENRIG_ADDR"], "127.0.0.1:7957")
        XCTAssertEqual(spec.environment(base: ["OPENRIG_ADDR": "0.0.0.0:1"])["OPENRIG_ADDR"], "127.0.0.1:7957")
        XCTAssertEqual(spec.environment(base: ["A": "1"])["A"], "1")
        XCTAssertEqual(spec.identity, .jsonService("openrigd"))
    }

    func testNoSpecAsksForANonLoopbackBindOrATailnetBind() {
        XCTAssertEqual(PluginDaemonSpec.all.map(\.name), ["vitals", "openrig"])
        for spec in PluginDaemonSpec.all {
            XCTAssertTrue(spec.address.hasPrefix("127.0.0.1:"), spec.name)
            let words = spec.arguments(logFile: "/l") + spec.environment(base: [:]).map { "\($0.key)=\($0.value)" }
            for word in words {
                XCTAssertFalse(word.contains("tailnet"), "\(spec.name): \(word)")
                XCTAssertFalse(word.contains("0.0.0.0"), "\(spec.name): \(word)")
                XCTAssertFalse(word.contains("localhost"), "\(spec.name): \(word)")
            }
        }
    }

    func testTheHeaderIdentityMustMatchExactly() {
        let id = PluginDaemonSpec.vitals.identity
        XCTAssertEqual(PluginDaemons.judge(id, header: { _ in "sigmashake-vitals" }, body: Data()), .proven)
        XCTAssertEqual(PluginDaemons.judge(id, header: { _ in " sigmashake-vitals " }, body: Data()), .proven)
        XCTAssertEqual(PluginDaemons.judge(id, header: { _ in "sigmashake-other" }, body: Data()), .foreign)
        XCTAssertEqual(PluginDaemons.judge(id, header: { _ in nil }, body: Data()), .foreign)
    }

    func testTheJsonIdentityNeedsTheServiceNameAndOkTrue() {
        let id = PluginDaemonSpec.openrig.identity
        func judge(_ json: String) -> PluginProbe {
            PluginDaemons.judge(id, header: { _ in nil }, body: Data(json.utf8))
        }
        XCTAssertEqual(judge(#"{"service":"openrigd","ok":true}"#), .proven)
        XCTAssertEqual(judge(#"{"service":"openrigd","ok":false}"#), .foreign)
        XCTAssertEqual(judge(#"{"service":"openrigd"}"#), .foreign, "a missing field is no proof")
        XCTAssertEqual(judge(#"{"ok":true}"#), .foreign)
        XCTAssertEqual(judge(#"{"service":"other","ok":true}"#), .foreign)
        XCTAssertEqual(judge("ok"), .foreign)
        XCTAssertEqual(judge("[]"), .foreign)
    }

    func testTheProductionBinaryLookupFindsNothingInTheTestHost() {
        XCTAssertNil(PluginDaemons.bundledBinary(.vitals))
        XCTAssertNil(PluginDaemons.bundledBinary(.openrig))
    }

    func testTheIdentityProbeOfAClosedLoopbackPortIsUnreachable() {
        let closed = PluginDaemonSpec(
            kind: .vitals, name: "closed", binaryName: "closed", port: 1, identity: .jsonService("x"))
        XCTAssertEqual(PluginDaemons.probeIdentity(closed, timeoutMs: 300), .unreachable)
    }

    func testTheIdentityProbeReadsTheHealthzReplyOfALoopbackServer() throws {
        let body = Locked(#"{"service":"openrigd","ok":true}"#)
        let server = try XCTUnwrap(LocalHTTPServer { _, _ in (200, body.value) })
        defer { server.stop() }
        let spec = PluginDaemonSpec(
            kind: .openrig, name: "rig", binaryName: "openrigd", port: server.port, identity: .jsonService("openrigd"))
        XCTAssertEqual(PluginDaemons.probeIdentity(spec, timeoutMs: 2000), .proven)
        body.mutate { $0 = "ok" }
        XCTAssertEqual(PluginDaemons.probeIdentity(spec, timeoutMs: 2000), .foreign, "a plain body is no proof")
        XCTAssertTrue(server.requests.contains { $0.hasPrefix("GET /healthz") }, "the probe asks /healthz")
        let header = PluginDaemonSpec(
            kind: .vitals, name: "v", binaryName: "sigmashake-vitals", port: server.port,
            identity: .header(name: "X-Sigmashake-Service", value: "sigmashake-vitals"))
        XCTAssertEqual(PluginDaemons.probeIdentity(header, timeoutMs: 2000), .foreign, "no header, no proof")
    }

    func testTheStoreBuildDoesNotRunTheDaemonsAndNamesTheReason() {
        let (plugins, seen) = makePlugins(specs: PluginDaemonSpec.all)
        plugins.isMAS = { true }
        let result = plugins.startAll()
        XCTAssertEqual(result["vitals"], .notApplicable(PluginDaemons.masReason))
        XCTAssertEqual(result["openrig"], .notApplicable(PluginDaemons.masReason))
        XCTAssertTrue(PluginDaemons.masReason.contains("App Sandbox child-process rule"))
        XCTAssertTrue(seen.resolved.isEmpty)
        XCTAssertTrue(plugins.ownedPids.isEmpty)
    }

    func testAMissingBinarySkipsTheDaemonAndNeverFailsTheStart() {
        let (plugins, seen) = makePlugins(specs: PluginDaemonSpec.all)
        let result = plugins.startAll()
        XCTAssertEqual(seen.resolved, ["vitals", "openrig"])
        for outcome in result.values {
            guard case .skipped(let why) = outcome else { return XCTFail("\(outcome)") }
            XCTAssertTrue(why.contains("binary"), why)
        }
        XCTAssertTrue(plugins.ownedPids.isEmpty)
        XCTAssertEqual(plugins.lastOutcomes, result)
    }

    func testBothChildrenGetTheAddressOfTheProvenServe() {
        for spec in PluginDaemonSpec.all {
            let env = spec.environment(base: ["A": "1"], servePort: 5601)
            XCTAssertEqual(env["SSG_DASHBOARD_URL"], "http://127.0.0.1:5601", spec.name)
            XCTAssertEqual(env["A"], "1")
        }
    }

    func testNoPortMeansNoVariableAndAnInheritedValueIsRemoved() {
        for spec in PluginDaemonSpec.all {
            XCTAssertNil(spec.environment(base: [:], servePort: nil)["SSG_DASHBOARD_URL"], spec.name)
            XCTAssertNil(spec.environment(base: [:])["SSG_DASHBOARD_URL"], spec.name)
            let inherited = spec.environment(base: ["SSG_DASHBOARD_URL": "http://127.0.0.1:5599"], servePort: nil)
            XCTAssertNil(inherited["SSG_DASHBOARD_URL"], "an inherited value is not proven")
            let replaced = spec.environment(base: ["SSG_DASHBOARD_URL": "http://127.0.0.1:5599"], servePort: 5602)
            XCTAssertEqual(replaced["SSG_DASHBOARD_URL"], "http://127.0.0.1:5602")
        }
    }

    func testARealChildSeesTheProvenPortAndNoneWhenUnknown() throws {
        for (port, expected) in [(Int?.some(5603), "http://127.0.0.1:5603"), (nil, "")] {
            let (plugins, _) = makePlugins()
            let out = sandbox.path("vitals-url-\(port ?? 0)")
            let body = "#!/bin/sh\necho \"$SSG_DASHBOARD_URL\" > '\(out)'\nexec /bin/sleep 30\n"
            let binary = fakeDaemon("sigmashake-vitals", body: body)
            plugins.resolveBinary = { _ in binary }
            plugins.probe = { _ in .proven }
            plugins.listeners = { _ in Set(plugins.ownedPids) }
            guard case .started? = plugins.startAll(servePort: port)["vitals"] else {
                return XCTFail("no start")
            }
            XCTAssertTrue(waitUntil { self.read(out) != nil })
            XCTAssertEqual(read(out), expected)
            plugins.stopAll()
        }
    }

    func testTheStoreBuildStaysWithoutChildrenWhenAPortIsKnown() {
        let (plugins, seen) = makePlugins(specs: PluginDaemonSpec.all)
        plugins.isMAS = { true }
        let result = plugins.startAll(servePort: 5599)
        XCTAssertEqual(result["vitals"], .notApplicable(PluginDaemons.masReason))
        XCTAssertTrue(seen.resolved.isEmpty)
        XCTAssertTrue(plugins.ownedPids.isEmpty)
    }

    func testTheSameDaemonOnABusyPortIsAdoptedAndNeverStopped() {
        let (plugins, seen) = makePlugins()
        plugins.resolveBinary = { _ in self.fakeDaemon("sigmashake-vitals") }
        plugins.portFree = { _ in false }
        plugins.probe = { spec in
            seen.probed.append(spec.name)
            return .proven
        }
        XCTAssertEqual(plugins.startAll()["vitals"], .adopted)
        XCTAssertTrue(plugins.ownedPids.isEmpty, "an adopted daemon is not owned")
        XCTAssertTrue(seen.watchdogs.isEmpty, "no watchdog guards a daemon that the app does not own")
        plugins.stopAll()
        XCTAssertEqual(seen.probed, ["vitals"], "stopAll() does not touch an adopted daemon")
        XCTAssertNil(read(sandbox.path("sigmashake-vitals.args")), "no child was started")
    }

    func testAnotherProgramOnABusyPortSkipsTheDaemonWithAnActionableReason() {
        for answer in [PluginProbe.foreign, PluginProbe.unreachable] {
            let (plugins, _) = makePlugins()
            plugins.resolveBinary = { _ in self.fakeDaemon("sigmashake-vitals") }
            plugins.portFree = { _ in false }
            plugins.probe = { _ in answer }
            let outcome = plugins.startAll()["vitals"]
            guard case .skipped(let why)? = outcome else { return XCTFail("\(String(describing: outcome))") }
            XCTAssertTrue(why.contains("7914"), why)
            XCTAssertTrue(plugins.ownedPids.isEmpty, "no child starts on a port that another program holds")
            XCTAssertNil(read(sandbox.path("sigmashake-vitals.args")))
        }
    }

    func testTheVitalsDaemonStartsWithTheC2ArgumentsAndEndsOnStopAll() throws {
        let (plugins, seen) = makePlugins()
        let binary = fakeDaemon("sigmashake-vitals")
        plugins.resolveBinary = { _ in binary }
        plugins.probe = { _ in .proven }
        plugins.listeners = { _ in Set(plugins.ownedPids) }

        let outcome = plugins.startAll()["vitals"]
        guard case .started(let pid)? = outcome else { return XCTFail("\(String(describing: outcome))") }
        XCTAssertTrue(isAlive(pid))
        XCTAssertEqual(plugins.ownedPids, [pid])
        XCTAssertTrue(waitUntil { self.read(self.sandbox.path("sigmashake-vitals.args")) != nil })
        XCTAssertEqual(read(sandbox.path("sigmashake-vitals.args")), "daemon --no-ui --listen 127.0.0.1:7914")
        XCTAssertFalse(seen.watchdogs.isEmpty, "a watchdog guards the child")
        XCTAssertEqual(seen.watchdogs.last, [pid])

        plugins.stopAll()
        XCTAssertTrue(waitUntil { !self.isAlive(pid) }, "the daemon ends with the app")
        XCTAssertTrue(plugins.ownedPids.isEmpty)
    }

    func testTheOpenrigDaemonGetsNoUiTheLogFileAndTheLoopbackAddress() throws {
        let (plugins, _) = makePlugins(specs: [.openrig])
        let binary = fakeDaemon("openrigd")
        plugins.resolveBinary = { _ in binary }
        plugins.probe = { _ in .proven }
        plugins.listeners = { _ in Set(plugins.ownedPids) }

        guard case .started(let pid)? = plugins.startAll()["openrig"] else {
            return XCTFail("openrig did not start")
        }
        XCTAssertTrue(waitUntil { self.read(self.sandbox.path("openrigd.addr")) != nil })
        XCTAssertEqual(read(sandbox.path("openrigd.addr")), "127.0.0.1:7957")
        let logFile = sandbox.path("plugin-logs/openrigd.log")
        XCTAssertEqual(read(sandbox.path("openrigd.args")), "--no-ui --log-file \(logFile)")
        var isDir: ObjCBool = false
        XCTAssertTrue(FileManager.default.fileExists(atPath: sandbox.path("plugin-logs"), isDirectory: &isDir))
        XCTAssertTrue(isDir.boolValue, "the log folder exists")
        plugins.stopAll()
        XCTAssertTrue(waitUntil { !self.isAlive(pid) })
    }

    func testASecondStartRunsNoSecondCopy() throws {
        let (plugins, _) = makePlugins()
        let binary = fakeDaemon("sigmashake-vitals")
        plugins.resolveBinary = { _ in binary }
        plugins.probe = { _ in .proven }
        plugins.listeners = { _ in Set(plugins.ownedPids) }
        guard case .started(let first)? = plugins.startAll()["vitals"] else {
            return XCTFail("no first start")
        }
        plugins.portFree = { _ in false }
        XCTAssertEqual(plugins.startAll()["vitals"], .started(pid: first))
        XCTAssertEqual(plugins.ownedPids, [first])
        plugins.stopAll()
        XCTAssertTrue(waitUntil { !self.isAlive(first) })
    }

    func testADaemonThatExitsAtTheStartIsSkippedNotOwned() {
        let (plugins, _) = makePlugins()
        let binary = fakeDaemon("sigmashake-vitals", body: "#!/bin/sh\necho port busy 1>&2\nexit 3\n")
        plugins.resolveBinary = { _ in binary }
        plugins.readyAttempts = 200
        plugins.readyIntervalMicros = 5_000
        let outcome = plugins.startAll()["vitals"]
        guard case .skipped(let why)? = outcome else { return XCTFail("\(String(describing: outcome))") }
        XCTAssertTrue(why.contains("exited"), why)
        XCTAssertTrue(plugins.ownedPids.isEmpty)
    }

    func testADaemonThatNeverProvesItselfIsEnded() {
        let (plugins, _) = makePlugins()
        let binary = fakeDaemon("sigmashake-vitals")
        plugins.resolveBinary = { _ in binary }
        plugins.probe = { _ in .unreachable }
        var started: Int32 = 0
        plugins.armWatchdog = { children in
            started = children.first?.pid ?? 0
            return nil
        }
        let outcome = plugins.startAll()["vitals"]
        guard case .skipped(let why)? = outcome else { return XCTFail("\(String(describing: outcome))") }
        XCTAssertTrue(why.contains("ready"), why)
        XCTAssertTrue(plugins.ownedPids.isEmpty)
        XCTAssertGreaterThan(started, 0)
        XCTAssertTrue(waitUntil { !self.isAlive(started) }, "the app ends a daemon that it cannot prove")
    }

    func testAnotherOwnerOfThePortEndsTheNewChildAndUsesNothingFromThePort() {
        let (plugins, _) = makePlugins()
        let binary = fakeDaemon("sigmashake-vitals")
        plugins.resolveBinary = { _ in binary }
        plugins.probe = { _ in .proven }
        plugins.listeners = { _ in [1] }
        var childPid: Int32 = 0
        plugins.armWatchdog = { children in
            childPid = children.first?.pid ?? 0
            return nil
        }
        let outcome = plugins.startAll()["vitals"]
        guard case .skipped(let why)? = outcome else { return XCTFail("\(String(describing: outcome))") }
        XCTAssertTrue(why.contains("7914"), why)
        XCTAssertTrue(plugins.ownedPids.isEmpty)
        XCTAssertTrue(waitUntil { !self.isAlive(childPid) })
    }

    func testAnUnknownOwnerFailsClosedAtTheDeadline() {
        let (plugins, _) = makePlugins()
        let binary = fakeDaemon("sigmashake-vitals")
        plugins.resolveBinary = { _ in binary }
        plugins.probe = { _ in .proven }
        plugins.listeners = { _ in [] }
        guard case .skipped? = plugins.startAll()["vitals"] else {
            return XCTFail("an owner that is not proven must not count as started")
        }
        XCTAssertTrue(plugins.ownedPids.isEmpty)
    }

    func testABinaryThatFailsThePreflightIsSkipped() {
        let (plugins, _) = makePlugins()
        plugins.resolveBinary = { _ in self.sandbox.path("no-such-daemon") }
        guard case .skipped? = plugins.startAll()["vitals"] else {
            return XCTFail("a missing file must skip the daemon")
        }
        let plain = sandbox.write("plain-daemon", "#!/bin/sh\nexit 0\n")
        plugins.resolveBinary = { _ in plain }
        guard case .skipped? = plugins.startAll()["vitals"] else {
            return XCTFail("a file without +x must skip the daemon")
        }
        XCTAssertTrue(plugins.ownedPids.isEmpty)
    }

    func testAnEndedAppCancelsAStartThatIsStillWaiting() throws {
        let (plugins, _) = makePlugins(specs: PluginDaemonSpec.all)
        plugins.resolveBinary = { spec in self.fakeDaemon(spec.binaryName) }
        plugins.readyAttempts = 100
        plugins.readyIntervalMicros = 10_000
        plugins.probe = { _ in
            plugins.stopAll()
            return .proven
        }
        plugins.listeners = { _ in Set(plugins.ownedPids) }
        let result = plugins.startAll()
        XCTAssertEqual(result["vitals"], .skipped("the app is quitting"))
        XCTAssertEqual(result["openrig"], .skipped("the app is quitting"))
        XCTAssertTrue(plugins.ownedPids.isEmpty, "nothing runs after the quit")
    }

    func testStopAllWithNothingRunningIsSafe() {
        let (plugins, _) = makePlugins()
        plugins.stopAll()
        plugins.stopAll()
        XCTAssertTrue(plugins.ownedPids.isEmpty)
    }
}
