import Darwin
import Foundation
import XCTest

@testable import SigmaShakeDesktop

private final class StuckChild: SpawnedChild {
    let processIdentifier: Int32 = 999_999_999
    var isRunning: Bool { true }
    func terminate() {}
    func sendSignal(_ signal: Int32) -> Bool { true }
    func waitUntilExit() { XCTFail("the code must not wait without a limit for a child that does not exit") }
}

private final class ReportsNotRunning: SpawnedChild {
    let processIdentifier: Int32
    init(pid: Int32) { processIdentifier = pid }
    var isRunning: Bool { false }
    func terminate() {}
    func sendSignal(_ signal: Int32) -> Bool { false }
    func waitUntilExit() {}
}

final class MacFollowUpSeamTests: SSDTestCase {

    private func waitUntil(timeout: TimeInterval = 4.0, _ predicate: () -> Bool) -> Bool {
        let deadline = Date().addingTimeInterval(timeout)
        while Date() < deadline {
            if predicate() { return true }
            usleep(10_000)
        }
        return predicate()
    }

    private func recordLauncher() -> Locked<[[String]]> {
        let launches = Locked<[[String]]>([])
        let standIns = Locked<[Process]>([])
        let saved = ChildLifetime.launcher
        ChildLifetime.launcher = { arguments in
            launches.mutate { $0.append(arguments) }
            let standIn = Process()
            standIn.executableURL = URL(fileURLWithPath: "/bin/sleep")
            standIn.arguments = ["30"]
            try? standIn.run()
            standIns.mutate { $0.append(standIn) }
            return standIn
        }
        addTeardownBlock {
            ChildLifetime.launcher = saved
            for process in standIns.value where process.isRunning { process.terminate() }
        }
        return launches
    }

    private func exitedChild() throws -> ExactChild {
        let fd = open("/dev/null", O_WRONLY)
        defer { close(fd) }
        let pid = try ExactSpawn.spawn(
            executable: "/usr/bin/true", args: [], env: [:], cwd: nil, stdout: fd, stderr: fd)
        let child = ExactChild(pid: pid)
        child.waitUntilExit()
        return child
    }

    func testTheWatchdogGuardsTheRespawnedServeWhileItWaitsForItsPort() throws {
        try XCTSkipIf(SsgPath.isMAS, "the Developer ID lane")
        KeepSessionsSetting.isOn = false
        let launches = recordLauncher()
        setenv("FAKE_SSG_REEXEC_STATUS", "405", 1)
        FakeSsg.install(in: sandbox, version: "1.2.6")
        sandbox.writeDashboardToken("tok-f313")
        let port = kernelAssignedPort()
        let supervisor = DaemonSupervisor(ports: [port])
        supervisor.respawnWaitAttempts = 2
        let handles = try supervisor.start()
        defer { supervisor.stop() }
        let oldServe = try XCTUnwrap(handles.servePID)
        let daemon = try XCTUnwrap(handles.daemonPID)
        let armedByStart = launches.value.count
        XCTAssertEqual(armedByStart, 2, "start() armed after the daemon spawn and after the serve spawn")

        FakeSsg.install(in: sandbox, version: "1.2.8")
        let marker = sandbox.path("f313-respawn.marker")
        setenv("FAKE_SSG_SERVE_NOBIND", marker, 1)
        setenv("FAKE_SSG_SERVE_NOBIND_PORT", String(port), 1)
        AppContext.shared.supervisor = supervisor
        defer { AppContext.shared.supervisor = nil }
        _ = supervisor.reconcileVersion()

        XCTAssertTrue(FileManager.default.fileExists(atPath: marker), "the respawned serve started and never bound")
        XCTAssertEqual(
            launches.value.count, armedByStart + 1, "the respawn armed the watchdog before it waited for the port")
        let second = try XCTUnwrap(launches.value.last)
        let parsed = try XCTUnwrap(ChildLifetime.parse(["/x/app"] + second))
        let pids = Set(parsed.children.map(\.pid))
        XCTAssertTrue(pids.contains(daemon), "the daemon stays guarded")
        XCTAssertFalse(pids.contains(oldServe), "the ended serve is not guarded")
        XCTAssertEqual(pids.count, 2, "the daemon and the respawned serve")
    }

    func testAHandleThatIsNotRunningIsNotInTheWatchdogArguments() throws {
        try XCTSkipIf(SsgPath.isMAS, "the Developer ID lane")
        KeepSessionsSetting.isOn = false
        let launches = recordLauncher()
        let fd = open("/dev/null", O_WRONLY)
        defer { close(fd) }
        let livePid = try ExactSpawn.spawn(
            executable: "/bin/sleep", args: ["30"], env: ["PATH": "/usr/bin:/bin"], cwd: nil,
            stdout: fd, stderr: fd)
        let running = ExactChild(pid: livePid)
        let otherPid = try ExactSpawn.spawn(
            executable: "/bin/sleep", args: ["30"], env: ["PATH": "/usr/bin:/bin"], cwd: nil,
            stdout: fd, stderr: fd)
        let ended = ReportsNotRunning(pid: otherPid)
        addTeardownBlock {
            kill(livePid, SIGKILL)
            kill(otherPid, SIGKILL)
        }
        let supervisor = DaemonSupervisor(ports: [kernelAssignedPort()])
        supervisor.setHandles(
            DaemonHandles(dashboardPort: 1, adopted: false, daemonPID: livePid, servePID: otherPid),
            daemon: running, serve: ended, governedRoot: nil)
        defer { supervisor.stop() }
        let arguments = try XCTUnwrap(launches.value.last, "the running daemon needs a watchdog")
        let parsed = try XCTUnwrap(ChildLifetime.parse(["/x/app"] + arguments))
        let pids = Set(parsed.children.map(\.pid))
        XCTAssertTrue(pids.contains(livePid), "the running handle is guarded")
        XCTAssertFalse(pids.contains(otherPid), "a handle that is not running is not guarded")
    }

    func testTheWatchdogBranchTakesBackTheDefaultSigtermAndSigint() {
        let oldTerm = signal(SIGTERM, SIG_IGN)
        let oldInt = signal(SIGINT, SIG_IGN)
        var oldMask = sigset_t()
        pthread_sigmask(SIG_SETMASK, nil, &oldMask)
        defer {
            signal(SIGTERM, oldTerm)
            signal(SIGINT, oldInt)
            pthread_sigmask(SIG_SETMASK, &oldMask, nil)
        }
        ChildLifetime.resetSignalsForWatchdog()
        XCTAssertNil(signal(SIGTERM, SIG_DFL), "SIGTERM has the default action again")
        XCTAssertNil(signal(SIGINT, SIG_DFL), "SIGINT has the default action again")
    }

    func testAProcessThatFailsTheRunningIdentityCheckIsEndedAndNotUsed() throws {
        let ssg = sandbox.makeFakeExecutable("bin/fake-ssg-l3", body: "#!/bin/sh\nexec sleep 30\n")
        let saved = SsgSignatureCheck.devLaneAllowed
        SsgSignatureCheck.devLaneAllowed = true
        addTeardownBlock { SsgSignatureCheck.devLaneAllowed = saved }
        KeepSessionsSetting.isOn = false
        let supervisor = DaemonSupervisor(ports: [kernelAssignedPort()])
        let asked = Locked<Int32?>(nil)
        supervisor.runningIdentityRefusal = { pid, _ in
            asked.mutate { $0 = pid }
            return "forced refusal"
        }
        let started = Date()
        let outcome = supervisor.spawnLongLived(
            label: "ssg serve", ssgPath: ssg, args: ["x"], env: ["PATH": "/usr/bin:/bin"])
        XCTAssertNil(outcome.process, "a refused process is not used")
        XCTAssertNotNil(outcome.error)
        XCTAssertNotNil(asked.value, "the check ran on the pid of the running process")
        XCTAssertLessThan(Date().timeIntervalSince(started), 2.5, "the wait for the end is bounded")
        XCTAssertTrue(waitUntil { !supervisor.pipeBoundChildrenRunning }, "SIGKILL ended the refused process")
    }

    func testAwaitExitGivesUpAfterTheLimitForAChildThatDoesNotExit() throws {
        let supervisor = DaemonSupervisor(ports: [kernelAssignedPort()])
        let started = Date()
        XCTAssertFalse(supervisor.awaitExit(StuckChild(), seconds: 0.3))
        XCTAssertLessThan(Date().timeIntervalSince(started), 1.5)
        XCTAssertTrue(supervisor.awaitExit(try exitedChild(), seconds: 0.3), "an exited child is confirmed at once")
    }

    func testTerminateDaemonReturnsTheConfirmationOfTheExit() throws {
        let supervisor = DaemonSupervisor(ports: [kernelAssignedPort()])
        XCTAssertTrue(supervisor.terminateDaemon(pid: 999_999_998, handle: nil), "no such process: gone")
        XCTAssertTrue(supervisor.terminateDaemon(pid: 1, handle: try exitedChild()), "an exited handle: no signal, gone")
        let started = Date()
        XCTAssertFalse(
            supervisor.terminateDaemon(pid: 999_999_999, handle: StuckChild()), "no confirmed exit: false")
        XCTAssertLessThan(Date().timeIntervalSince(started), 4.0, "SIGTERM, 1 s, SIGKILL, 1 s")
    }

    func testTheMasDaemonRecordStaysWhenTheExitIsNotConfirmed() throws {
        setenv("MAS_BUILD", "1", 1)
        let supervisor = DaemonSupervisor(ports: [kernelAssignedPort()])
        let record = supervisor.masDaemonRecordPath()
        try "999999999\n".write(toFile: record, atomically: true, encoding: .utf8)
        supervisor.terminateSpawnedDaemon(StuckChild())
        XCTAssertTrue(
            FileManager.default.fileExists(atPath: record), "an unconfirmed exit keeps the ownership record")
    }

    func testTheMasDaemonRecordGoesWhenTheHandleConfirmsTheExit() throws {
        setenv("MAS_BUILD", "1", 1)
        let supervisor = DaemonSupervisor(ports: [kernelAssignedPort()])
        let record = supervisor.masDaemonRecordPath()
        try "999999999\n".write(toFile: record, atomically: true, encoding: .utf8)
        supervisor.terminateSpawnedDaemon(try exitedChild())
        XCTAssertFalse(FileManager.default.fileExists(atPath: record), "the handle knows the child is reaped")
    }
}
