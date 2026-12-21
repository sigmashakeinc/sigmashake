import Darwin
import Foundation
import XCTest

@testable import SigmaShakeDesktop

final class DaemonSupervisorReconcileTests: SSDTestCase {
    private func freeHighPort() -> Int { kernelAssignedPort() }

    private func waitUntilDead(_ pid: Int32, file: StaticString = #filePath, line: UInt = #line) {
        for _ in 0..<50 {
            if kill(pid, 0) != 0 { return }
            usleep(100_000)
        }
        XCTFail("pid \(pid) is still alive", file: file, line: line)
    }

    func testReconcileNoActionWhenVersionsMatch() throws {
        FakeSsg.install(in: sandbox, version: "5.5.5")
        let port = freeHighPort()
        let sup = DaemonSupervisor(ports: [port])
        let handles = try sup.start()
        XCTAssertFalse(sup.reconcileVersion())
        XCTAssertEqual(sup.handles?.servePID, handles.servePID, "no recycle should have happened")
        sup.stop()
        usleep(200_000)
    }

    func testCachedBundledVersionFollowsSymlinkTarget() throws {
        let target = sandbox.makeFakeExecutable(
            "bin/ssg-real", body: "#!/bin/sh\necho 1.0.0\n")
        let link = (target as NSString).deletingLastPathComponent + "/ssg-link"
        try FileManager.default.createSymbolicLink(atPath: link, withDestinationPath: target)
        let sup = DaemonSupervisor(ports: [freeHighPort()])
        XCTAssertEqual(sup.cachedBundledSsgVersion(link), "1.0.0")
        let linkMtime = try FileManager.default.attributesOfItem(atPath: link)[.modificationDate] as? Date
        try "#!/bin/sh\necho 2.0.0-dev.99\n".write(toFile: target, atomically: false, encoding: .utf8)
        try FileManager.default.setAttributes(
            [.modificationDate: Date().addingTimeInterval(5)], ofItemAtPath: target)
        XCTAssertEqual(
            try FileManager.default.attributesOfItem(atPath: link)[.modificationDate] as? Date,
            linkMtime, "the link itself must stay untouched")
        XCTAssertEqual(sup.cachedBundledSsgVersion(link), "2.0.0-dev.99")
    }

    func testDefaultPortsIsCanonicalOnly() {
        XCTAssertEqual(DaemonSupervisor.defaultPorts, [5599])
    }

    func testStartNeverTriesASecondPortWhenTheOnlyCandidateIsTaken() throws {
        let server = try XCTUnwrap(LocalHTTPServer { _, _ in (404, "not ssg") })
        defer { server.stop() }
        FakeSsg.install(in: sandbox, version: "1.0.0")
        let sup = DaemonSupervisor(ports: [server.port])
        XCTAssertThrowsError(try sup.start()) { error in
            guard let e = error as? SupervisorError else {
                return XCTFail("expected SupervisorError, got \(error)")
            }
            XCTAssertEqual(e.kind, .didNotBind)
        }
    }

    func testStopTerminatesSpawnedServeProcess() throws {
        FakeSsg.install(in: sandbox, version: "2.2.2")
        let port = freeHighPort()
        let sup = DaemonSupervisor(ports: [port])
        let handles = try sup.start()
        let servePID = try XCTUnwrap(handles.servePID)
        XCTAssertEqual(kill(servePID, 0), 0, "spawned serve should be alive before stop()")
        sup.stop()
        waitUntilDead(servePID)
    }

    func testStartSetsSsgSupervisorEnvOnSpawnedChildren() throws {
        FakeSsg.install(in: sandbox, version: "6.6.6")
        let dumpPath = sandbox.path("env-dump.txt")
        setenv("FAKE_SSG_ENV_DUMP", dumpPath, 1)
        let port = freeHighPort()
        let sup = DaemonSupervisor(ports: [port])
        _ = try sup.start()
        let dump = try String(contentsOfFile: dumpPath, encoding: .utf8)
        XCTAssertTrue(dump.contains("SSG_SUPERVISOR=desktop-mac"), "spawn env must carry SSG_SUPERVISOR=desktop-mac:\n\(dump)")
        sup.stop()
        usleep(200_000)
    }

    func testReconcileOwnChildReexecAcceptedNoSignal() throws {
        setenv("FAKE_SSG_REEXEC_STATUS", "202", 1)
        setenv("FAKE_SSG_REEXEC_NEW_VERSION", "1.1.8", 1)
        FakeSsg.install(in: sandbox, version: "1.1.6")
        let port = freeHighPort()
        let sup = DaemonSupervisor(ports: [port])
        let handles = try sup.start()
        let servePID = try XCTUnwrap(handles.servePID)

        FakeSsg.install(in: sandbox, version: "1.1.8")

        XCTAssertTrue(sup.reconcileVersion(), "a mismatch was present, so this must count as an action")
        XCTAssertNil(sup.lastReconcileError)
        XCTAssertEqual(sup.handles?.servePID, servePID)
        XCTAssertEqual(kill(servePID, 0), 0, "own child must NOT be signalled when reexec is accepted and takes")
        XCTAssertEqual(sup.probeServe(port)?.version, "1.1.8", "the live serve must now report the bundled version")

        sup.stop()
        waitUntilDead(servePID)
    }

    private func startThenRebundle(
        port: Int, liveUnix: Int, bundledVersion: String, bundledUnix: Int, reexecStatus: String
    ) throws -> (DaemonSupervisor, Int32) {
        setenv("FAKE_SSG_REEXEC_STATUS", reexecStatus, 1)
        setenv("FAKE_SSG_HEALTH_COMMIT_UNIX", String(liveUnix), 1)
        setenv("FAKE_SSG_COMMIT_UNIX", String(liveUnix), 1)
        FakeSsg.install(in: sandbox, version: "1.3.9")
        let sup = DaemonSupervisor(ports: [port])
        let handles = try sup.start()
        let pid = try XCTUnwrap(handles.servePID)
        FakeSsg.install(in: sandbox, version: bundledVersion)
        if bundledUnix > 0 {
            setenv("FAKE_SSG_COMMIT_UNIX", String(bundledUnix), 1)
        } else {
            unsetenv("FAKE_SSG_COMMIT_UNIX")
        }
        return (sup, pid)
    }

    func testReconcileRefusesOlderBundledBuild() throws {
        let (sup, pid) = try startThenRebundle(
            port: freeHighPort(), liveUnix: 2000, bundledVersion: "1.3.1",
            bundledUnix: 1000, reexecStatus: "202")
        XCTAssertFalse(sup.reconcileVersion(), "older bundled build: no action")
        XCTAssertEqual(sup.handles?.servePID, pid, "no recycle")
        XCTAssertEqual(kill(pid, 0), 0)
        XCTAssertEqual(sup.probeServe(sup.ports[0])?.version, "1.3.9", "the serve keeps its build")
        sup.stop()
        waitUntilDead(pid)
    }

    func testReconcileRefusesBundledBuildWithoutBuildTime() throws {
        let (sup, pid) = try startThenRebundle(
            port: freeHighPort(), liveUnix: 2000, bundledVersion: "1.3.1",
            bundledUnix: 0, reexecStatus: "405")
        XCTAssertFalse(sup.reconcileVersion(), "no build time: no recycle even when reexec is missing")
        XCTAssertEqual(sup.handles?.servePID, pid)
        sup.stop()
        waitUntilDead(pid)
    }

    func testReconcileOverrideRestoresOldBehavior() throws {
        let (sup, pid) = try startThenRebundle(
            port: freeHighPort(), liveUnix: 2000, bundledVersion: "1.3.1",
            bundledUnix: 1000, reexecStatus: "405")
        setenv("SSG_ALLOW_DOWNGRADE", "1", 1)
        XCTAssertTrue(sup.reconcileVersion(), "override: reconcile as before")
        waitUntilDead(pid)
        XCTAssertNotEqual(sup.handles?.servePID, pid)
        if let n = sup.handles?.servePID { sup.stop(); waitUntilDead(n) }
    }

    func testReconcileCommitTimeDecidesWhenBothKnown() throws {
        let (sup, pid) = try startThenRebundle(
            port: freeHighPort(), liveUnix: 1000, bundledVersion: "1.3.1",
            bundledUnix: 2000, reexecStatus: "405")
        XCTAssertTrue(sup.reconcileVersion())
        waitUntilDead(pid)
        if let n = sup.handles?.servePID { sup.stop(); waitUntilDead(n) }
    }

    func testReconcileFallsBackToVersionRuleWhenBundledHasNoBuildTime() throws {
        let (sup, pid) = try startThenRebundle(
            port: freeHighPort(), liveUnix: 2000, bundledVersion: "1.3.10",
            bundledUnix: 0, reexecStatus: "405")
        XCTAssertTrue(sup.reconcileVersion())
        waitUntilDead(pid)
        if let n = sup.handles?.servePID { sup.stop(); waitUntilDead(n) }
    }

    func testReconcileAllowsNewerCommitTimeAndVersion() throws {
        let (sup, pid) = try startThenRebundle(
            port: freeHighPort(), liveUnix: 1000, bundledVersion: "1.3.10",
            bundledUnix: 2000, reexecStatus: "405")
        XCTAssertTrue(sup.reconcileVersion())
        waitUntilDead(pid)
        if let n = sup.handles?.servePID { sup.stop(); waitUntilDead(n) }
    }

    func testReconcileTreats409DowngradeRefusedAsTerminal() throws {
        setenv("FAKE_SSG_REEXEC_DOWNGRADE", "1", 1)
        setenv("FAKE_SSG_REEXEC_STATUS", "409", 1)
        FakeSsg.install(in: sandbox, version: "1.3.1")
        let port = freeHighPort()
        let sup = DaemonSupervisor(ports: [port])
        let pid = try XCTUnwrap(try sup.start().servePID)
        FakeSsg.install(in: sandbox, version: "1.3.9")
        XCTAssertFalse(sup.reconcileVersion(), "409 downgrade_refused is not an action")
        XCTAssertEqual(sup.handles?.servePID, pid, "no recycle")
        XCTAssertEqual(kill(pid, 0), 0)
        XCTAssertFalse(sup.reconcileVersion())
        XCTAssertEqual(sup.handles?.servePID, pid)
        sup.stop()
        waitUntilDead(pid)
    }

    func testBundledIdentityIsReadAgainAfterReplace() throws {
        setenv("FAKE_SSG_COMMIT_UNIX", "100", 1)
        FakeSsg.install(in: sandbox, version: "1.0.0")
        let sup = DaemonSupervisor(ports: [freeHighPort()])
        let path = try XCTUnwrap(SsgPath.resolve())
        XCTAssertEqual(sup.cachedBundledIdentity(path).commitUnix, 100)
        setenv("FAKE_SSG_COMMIT_UNIX", "200", 1)
        FakeSsg.install(in: sandbox, version: "1.0.1")
        let after = sup.cachedBundledIdentity(path)
        XCTAssertEqual(after.version, "1.0.1")
        XCTAssertEqual(after.commitUnix, 200)
    }

    func testReconcileOwnChildRecycleOn405() throws {
        setenv("FAKE_SSG_REEXEC_STATUS", "405", 1)
        FakeSsg.install(in: sandbox, version: "1.2.6")
        let port = freeHighPort()
        let sup = DaemonSupervisor(ports: [port])
        let handles = try sup.start()
        let oldServePID = try XCTUnwrap(handles.servePID)

        FakeSsg.install(in: sandbox, version: "1.2.8")

        XCTAssertTrue(sup.reconcileVersion())
        XCTAssertNil(sup.lastReconcileError)
        waitUntilDead(oldServePID)

        let newServePID = try XCTUnwrap(sup.handles?.servePID)
        XCTAssertNotEqual(newServePID, oldServePID, "recycle must respawn a NEW process, not resurrect the old pid")
        XCTAssertEqual(sup.probeServe(port)?.version, "1.2.8", "the respawned serve must report the (now current) bundled version")

        sup.stop()
        waitUntilDead(newServePID)
    }

    private func makeRecognizedVictim() throws -> Process {
        let ssgGoPath = (Paths.sigmashakeHome() as NSString).appendingPathComponent("bin/ssg-go")
        try FileManager.default.createDirectory(
            atPath: (ssgGoPath as NSString).deletingLastPathComponent, withIntermediateDirectories: true)
        try FileManager.default.copyItem(atPath: "/bin/sleep", toPath: ssgGoPath)
        try FileManager.default.setAttributes([.posixPermissions: 0o755], ofItemAtPath: ssgGoPath)
        let sign = Process()
        sign.executableURL = URL(fileURLWithPath: "/usr/bin/codesign")
        sign.arguments = ["--force", "--sign", "-", ssgGoPath]
        sign.standardOutput = FileHandle.nullDevice
        sign.standardError = FileHandle.nullDevice
        try sign.run()
        sign.waitUntilExit()
        XCTAssertEqual(sign.terminationStatus, 0, "ad-hoc codesign of the sleep copy failed")
        let victim = Process()
        victim.executableURL = URL(fileURLWithPath: ssgGoPath)
        victim.arguments = ["30"]
        victim.standardOutput = FileHandle.nullDevice
        victim.standardError = FileHandle.nullDevice
        try victim.run()
        usleep(100_000)
        XCTAssertTrue(victim.isRunning, "copied sleep must stay alive")
        return victim
    }

    func testReconcileMasForeignOrphanIsNeverSignalled() throws {
        setenv("MAS_BUILD", "1", 1)
        defer { unsetenv("MAS_BUILD") }
        setenv("FAKE_SSG_REEXEC_STATUS", "405", 1)
        FakeSsg.install(in: sandbox, version: "1.1.8")
        let port = freeHighPort()

        let victim = try makeRecognizedVictim()
        let victimPID = victim.processIdentifier
        defer { if victim.isRunning { victim.terminate() } }

        let reexecPosted = ReexecCounter()
        let server = try XCTUnwrap(
            LocalHTTPServer(port: port) { _, path in
                if path.hasPrefix("/api/internal/reexec") {
                    reexecPosted.bump()
                    return (405, "{}")
                }
                if path.hasPrefix("/api/health") {
                    return (200, "{\"version\":\"1.1.6\",\"pid\":\(victimPID),\"healthy\":true}")
                }
                return (200, "{}")
            })
        defer { server.stop() }

        let sup = DaemonSupervisor(ports: [port])
        XCTAssertFalse(sup.reconcileVersion(), "no action on a serve that MAS did not spawn")
        XCTAssertNil(sup.lastReconcileError)
        XCTAssertEqual(reexecPosted.count, 0, "MAS must not even ask a foreign serve to reexec")
        XCTAssertEqual(kill(victimPID, 0), 0, "the foreign serve must stay alive")
        XCTAssertNil(sup.handles, "no respawn must have happened")
    }

    func testReconcileOffMasOrphanWithoutReexecIsKeptRunning() throws {
        XCTAssertFalse(SsgPath.isMAS)
        setenv("FAKE_SSG_REEXEC_STATUS", "405", 1)
        FakeSsg.install(in: sandbox, version: "1.1.8")
        let port = freeHighPort()
        let victim = try makeRecognizedVictim()
        let victimPID = victim.processIdentifier
        defer { if victim.isRunning { victim.terminate() } }

        let server = try XCTUnwrap(
            LocalHTTPServer(port: port) { _, path in
                if path.hasPrefix("/api/internal/reexec") { return (405, "{}") }
                if path.hasPrefix("/api/health") {
                    return (200, "{\"version\":\"1.1.6\",\"pid\":\(victimPID),\"healthy\":true}")
                }
                return (200, "{}")
            })
        defer { server.stop() }

        let sup = DaemonSupervisor(ports: [port])
        sup.setHandles(
            DaemonHandles(dashboardPort: port, adopted: true, daemonPID: nil, servePID: nil),
            daemon: nil, serve: nil, governedRoot: nil)
        XCTAssertTrue(sup.reconcileVersion(), "reexec was POSTed, so an action was attempted")
        XCTAssertNil(sup.lastReconcileError, "keeping the old serve is a notice, not an error")
        usleep(300_000)
        XCTAssertEqual(kill(victimPID, 0), 0, "off MAS the orphan serve must never be signalled")
        XCTAssertNil(sup.handles?.servePID, "no respawn must have happened")
        XCTAssertEqual(sup.handles?.adopted, true)
    }
}

final class ReconcileDecisionTests: XCTestCase {
    func testLiveNewerThanBundledDoesNotReexec() {
        XCTAssertEqual(
            DaemonSupervisor.reconcileDecision(live: "1.1.9-dev.f4a18e5493", bundled: "0.0.0-dev+884974595ea2"),
            .keepUnordered)
        XCTAssertEqual(DaemonSupervisor.reconcileDecision(live: "1.1.9", bundled: "1.1.8"), .keepNotNewer)
    }

    func testBundledNewerReexecs() {
        XCTAssertEqual(DaemonSupervisor.reconcileDecision(live: "1.1.6", bundled: "1.1.8"), .reexec)
        XCTAssertEqual(DaemonSupervisor.reconcileDecision(live: "0.0.0-dev+abc", bundled: "1.1.8"), .reexec)
    }

    func testEqualAndUnorderedKeep() {
        XCTAssertEqual(DaemonSupervisor.reconcileDecision(live: "1.1.8", bundled: "1.1.8"), .keepEqual)
        XCTAssertEqual(
            DaemonSupervisor.reconcileDecision(live: "0.0.0-dev+aaa", bundled: "0.0.0-dev+bbb"), .keepUnordered)
    }

    func testReleaseReplacesPrereleaseOfSameTrain() {
        XCTAssertEqual(DaemonSupervisor.reconcileDecision(live: "1.1.9-dev.abc", bundled: "1.1.9"), .reexec)
    }

    func testPrereleaseBundleDoesNotReplaceRelease() {
        XCTAssertEqual(DaemonSupervisor.reconcileDecision(live: "1.1.9", bundled: "1.1.9-dev.abc"), .keepNotNewer)
    }

    func testDigitLeadingPrereleaseHashDoesNotChangeOrder() {
        XCTAssertEqual(DaemonSupervisor.reconcileDecision(live: "1.1.9-dev.5abc", bundled: "1.1.9"), .reexec)
        XCTAssertEqual(DaemonSupervisor.reconcileDecision(live: "1.1.9-dev.5abc", bundled: "1.1.8"), .keepNotNewer)
        XCTAssertEqual(
            DaemonSupervisor.reconcileDecision(live: "1.1.9-dev.f4a18e5493", bundled: "1.1.9-dev.7aaa809f26"),
            .keepNotNewer)
        XCTAssertEqual(DaemonSupervisor.reconcileDecision(live: "1.1.8-dev.9abc", bundled: "1.1.9"), .reexec)
        XCTAssertEqual(DaemonSupervisor.reconcileDecision(live: "1.1.10-dev.1", bundled: "1.1.9"), .keepNotNewer)
    }

    func testUnparseableLiveReexecs() {
        XCTAssertEqual(DaemonSupervisor.reconcileDecision(live: "unknown", bundled: "1.1.8"), .reexec)
    }
}

final class ReexecCounter: @unchecked Sendable {
    private let lock = NSLock()
    private var n = 0
    func bump() { lock.lock(); n += 1; lock.unlock() }
    var count: Int { lock.lock(); defer { lock.unlock() }; return n }
}
