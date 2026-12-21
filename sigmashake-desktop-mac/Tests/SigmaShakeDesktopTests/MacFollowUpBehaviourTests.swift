import Darwin
import Foundation
import XCTest

@testable import SigmaShakeDesktop

final class MacFollowUpBehaviourTests: SSDTestCase {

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

    func testTheWatchdogHoldsTheInFlightDaemonAndServeWhileStartWaitsForThePort() throws {
        try XCTSkipIf(SsgPath.isMAS, "the Developer ID lane")
        KeepSessionsSetting.isOn = false
        let launches = recordLauncher()
        FakeSsg.install(in: sandbox, version: "7.7.7")
        let marker = sandbox.path("f313-serve.marker")
        setenv("FAKE_SSG_SERVE_NOBIND", marker, 1)
        setenv("FAKE_SSG_SERVE_IGNORE_TERM", "1", 1)
        let supervisor = DaemonSupervisor(ports: [kernelAssignedPort()])
        supervisor.bindWaitAttempts = 5
        defer { supervisor.stop() }

        XCTAssertThrowsError(try supervisor.start())
        XCTAssertNil(supervisor.handles, "start() waited for a serve that never bound, so it published nothing")

        let text = (try? String(contentsOfFile: marker, encoding: .utf8)) ?? ""
        let servePid = try XCTUnwrap(Int32(text.trimmingCharacters(in: .whitespacesAndNewlines)), text)
        let first = try XCTUnwrap(
            launches.value.first, "no watchdog started while start() waited in waitForPort")
        let daemonOnly = try XCTUnwrap(ChildLifetime.parse(["/x/app"] + first))
        XCTAssertEqual(daemonOnly.children.count, 1, "only the in-flight daemon exists at the first arm")
        XCTAssertFalse(daemonOnly.children.map(\.pid).contains(servePid))
        XCTAssertGreaterThanOrEqual(launches.value.count, 2, "a second arm follows the serve spawn")
        let last = try XCTUnwrap(launches.value.last)
        let parsed = try XCTUnwrap(ChildLifetime.parse(["/x/app"] + last))
        XCTAssertEqual(parsed.children.count, 2, "the in-flight daemon and the in-flight serve")
        XCTAssertTrue(parsed.children.map(\.pid).contains(servePid), "the in-flight serve is guarded")
    }

    func testAStartThatSucceedsArmsAfterTheDaemonAndAfterTheServeAndNotAgainAtThePublish() throws {
        try XCTSkipIf(SsgPath.isMAS, "the Developer ID lane")
        KeepSessionsSetting.isOn = false
        let launches = recordLauncher()
        FakeSsg.install(in: sandbox, version: "7.7.7")
        let supervisor = DaemonSupervisor(ports: [kernelAssignedPort()])
        defer { supervisor.stop() }
        let handles = try supervisor.start()
        let serve = try XCTUnwrap(handles.servePID)
        let daemon = try XCTUnwrap(handles.daemonPID)
        XCTAssertEqual(launches.value.count, 2, "daemon spawn, serve spawn; the publish starts no third one")
        let first = try XCTUnwrap(ChildLifetime.parse(["/x/app"] + (try XCTUnwrap(launches.value.first))))
        XCTAssertEqual(Set(first.children.map(\.pid)), [daemon])
        let parsed = try XCTUnwrap(ChildLifetime.parse(["/x/app"] + (try XCTUnwrap(launches.value.last))))
        XCTAssertEqual(Set(parsed.children.map(\.pid)), [serve, daemon])
    }

    private func appExecutable() throws -> URL {
        let url = Bundle(for: Self.self).bundleURL.deletingLastPathComponent()
            .appendingPathComponent("SigmaShakeDesktop")
        try XCTSkipUnless(
            FileManager.default.isExecutableFile(atPath: url.path),
            "the SigmaShakeDesktop executable is not next to the test bundle")
        return url
    }

    func testAReArmEndsThePreviousRealWatchdogEvenWhenTheAppIgnoresSigterm() throws {
        try XCTSkipIf(SsgPath.isMAS, "the Developer ID lane")
        let exe = try appExecutable()
        KeepSessionsSetting.isOn = false
        let started = Locked<[SpawnedChild]>([])
        let saved = ChildLifetime.launcher
        ChildLifetime.launcher = { arguments in
            let watchdog = ChildLifetime.start(executable: exe, arguments: arguments)
            if let watchdog { started.mutate { $0.append(watchdog) } }
            return watchdog
        }
        addTeardownBlock {
            ChildLifetime.launcher = saved
            for watchdog in started.value where watchdog.isRunning { watchdog.terminate() }
        }
        FakeSsg.install(in: sandbox, version: "7.7.7")
        let oldTerm = signal(SIGTERM, SIG_IGN)
        defer { signal(SIGTERM, oldTerm) }

        let supervisor = DaemonSupervisor(ports: [kernelAssignedPort()])
        defer { supervisor.stop() }
        _ = try supervisor.start()
        let armed = started.value.count
        XCTAssertGreaterThanOrEqual(armed, 1, "start() must arm the watchdog")
        let first = try XCTUnwrap(started.value.last)
        XCTAssertTrue(first.isRunning)

        supervisor.applyKeepSessions()
        XCTAssertEqual(started.value.count, armed + 1, "the re-arm starts a new watchdog")
        XCTAssertTrue(
            waitUntil { !first.isRunning },
            "the re-arm must end the previous watchdog with SIGTERM, though the app ignores it")
        XCTAssertTrue(try XCTUnwrap(started.value.last).isRunning, "the new watchdog runs")
    }

    private func spawnPwdFake(cwd: String?) throws -> (outcome: DaemonSupervisor.SpawnOutcome, out: String) {
        let out = sandbox.path("l1-pwd.txt")
        let ssg = sandbox.makeFakeExecutable(
            "bin/fake-ssg-l1",
            body: """
                #!/bin/sh
                echo $$ > "$L1_OUT.pid"
                pwd -P > "$L1_OUT"
                exec sleep 5
                """)
        let saved = SsgSignatureCheck.devLaneAllowed
        SsgSignatureCheck.devLaneAllowed = true
        addTeardownBlock { SsgSignatureCheck.devLaneAllowed = saved }
        KeepSessionsSetting.isOn = false
        let supervisor = DaemonSupervisor(ports: [kernelAssignedPort()])
        let outcome = supervisor.spawnLongLived(
            label: "ssg serve", ssgPath: ssg, args: ["x"],
            env: ["PATH": "/usr/bin:/bin", "L1_OUT": out], cwd: cwd)
        if let child = outcome.process { addTeardownBlock { if child.isRunning { child.terminate() } } }
        return (outcome, out)
    }

    func testAMissingWorkingDirectoryStartsTheChildInTheHomeFolderNotInTheParentCwd() throws {
        let missing = sandbox.path("gone-disk/governed-\(UUID().uuidString)")
        let (outcome, out) = try spawnPwdFake(cwd: missing)
        XCTAssertNotNil(outcome.process, outcome.error?.detail ?? "spawn failed")
        XCTAssertTrue(waitUntil { FileManager.default.fileExists(atPath: out) })
        let seen = (try? String(contentsOfFile: out, encoding: .utf8)) ?? ""
        func physical(_ path: String) -> String {
            guard let r = realpath(path, nil) else { return path }
            defer { free(r) }
            return String(cString: r)
        }
        let home = physical(Paths.homeDir())
        XCTAssertFalse(seen.isEmpty, "the child wrote no folder")
        XCTAssertEqual(physical(seen.trimmingCharacters(in: .whitespacesAndNewlines)), home)
    }

    func testAMissingWorkingDirectoryAndAMissingHomeFolderFailTheSpawnWithAnError() throws {
        let ssg = sandbox.makeFakeExecutable("bin/fake-ssg-l1b", body: "#!/bin/sh\nexec sleep 5\n")
        let saved = SsgSignatureCheck.devLaneAllowed
        SsgSignatureCheck.devLaneAllowed = true
        addTeardownBlock { SsgSignatureCheck.devLaneAllowed = saved }
        KeepSessionsSetting.isOn = false
        let supervisor = DaemonSupervisor(ports: [kernelAssignedPort()])
        setenv("HOME", sandbox.path("no-such-home"), 1)
        let outcome = supervisor.spawnLongLived(
            label: "ssg serve", ssgPath: ssg, args: ["x"], env: ["PATH": "/usr/bin:/bin"],
            cwd: sandbox.path("no-such-governed-folder"))
        XCTAssertNil(outcome.process, "no child starts in an unknown folder")
        XCTAssertNotNil(outcome.error, "the setup window gets an error, not a silent start")
    }

    func testShellRunReturnsAtOnceFromAChildThatIgnoresSigtermAndKeepsAGrandchild() {
        let start = Date()
        let r = Shell.run("/bin/sh", ["-c", "trap '' TERM; sleep 3"], timeout: 0.2)
        XCTAssertEqual(r.status, -2)
        XCTAssertLessThan(Date().timeIntervalSince(start), 2.5, "SIGTERM, a 1 s poll, then SIGKILL")
    }

    func testANulByteInAnArgumentOrAnEnvironmentTextFailsTheSpawnWithEinval() {
        let fd = open("/dev/null", O_WRONLY)
        defer { close(fd) }
        func code(args: [String], env: [String: String]?, executable: String = "/usr/bin/true") -> Int32? {
            do {
                let pid = try ExactSpawn.spawn(
                    executable: executable, args: args, env: env, cwd: nil, stdout: fd, stderr: fd)
                _ = ExactSpawn.poll(pid, block: true)
                return nil
            } catch let failure as ExactSpawn.Failure {
                return failure.code
            } catch {
                return -1
            }
        }
        XCTAssertEqual(code(args: ["a\u{0}b"], env: [:]), EINVAL, "NUL in an argument")
        XCTAssertEqual(code(args: [], env: ["K": "x\u{0}y"]), EINVAL, "NUL in an env value")
        XCTAssertEqual(code(args: [], env: ["K\u{0}J": "x"]), EINVAL, "NUL in an env name")
        XCTAssertEqual(code(args: [], env: [:], executable: "/usr/bin/tr\u{0}ue"), EINVAL, "NUL in the path")
        XCTAssertNil(code(args: ["ab"], env: [:]), "text without a NUL byte starts")
    }
}
