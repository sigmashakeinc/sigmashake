import Darwin
import Foundation
import XCTest

@testable import SigmaShakeDesktop

final class DaemonSupervisorMasLaneTests: SSDTestCase {
    private var servers: [LocalHTTPServer] = []
    private var victims: [Process] = []
    private var supervisors: [DaemonSupervisor] = []

    override func tearDown() {
        for s in supervisors { s.stop() }
        for s in servers { s.stop() }
        for v in victims where v.isRunning {
            v.terminate()
            kill(v.processIdentifier, SIGKILL)
        }
        supervisors.removeAll()
        servers.removeAll()
        victims.removeAll()
        unsetenv("MAS_BUILD")
        super.tearDown()
    }

    private func freeHighPort(preferred: Int) -> Int { kernelAssignedPort() }

    private func clearGovernedFolderDefaults() {
        for k in ["ssg.primaryGovernedPath", "ssg.securityScopedBookmarks"] {
            SecurityScopedBookmarks.defaults.removeObject(forKey: k)
        }
    }

    func testDeveloperIdPortsAreUnchanged() {
        XCTAssertEqual(DaemonSupervisor.defaultPorts, [5599])
        XCTAssertEqual(DaemonSupervisor.candidatePorts(isMAS: false), [5599])
    }

    func testMasPortsNeverIncludeTheDeveloperIdPortRange() {
        let mas = DaemonSupervisor.candidatePorts(isMAS: true)
        XCTAssertEqual(mas, DaemonSupervisor.masPorts)
        XCTAssertFalse(mas.isEmpty)
        for reserved in 5599...5603 {
            XCTAssertFalse(mas.contains(reserved), "MAS port range must not hold \(reserved)")
        }
    }

    func testDefaultInitPicksThePortSetOfTheLane() {
        XCTAssertEqual(DaemonSupervisor().ports, [5599])
        setenv("MAS_BUILD", "1", 1)
        XCTAssertEqual(DaemonSupervisor().ports, DaemonSupervisor.masPorts)
        XCTAssertEqual(DaemonSupervisor(ports: [59999]).ports, [59999])
    }

    func testMasStartAndQuitLeaveForeignSameVersionServeAlone() throws {
        setenv("MAS_BUILD", "1", 1)
        XCTAssertTrue(SsgPath.isMAS)
        clearGovernedFolderDefaults()
        FakeSsg.install(in: sandbox, version: "7.7.7")

        let victim = Process()
        victim.executableURL = URL(fileURLWithPath: "/bin/sleep")
        victim.arguments = ["120"]
        victim.currentDirectoryURL = URL(fileURLWithPath: Paths.homeDir(), isDirectory: true)
        try victim.run()
        victims.append(victim)
        let victimPID = victim.processIdentifier

        let foreignPort = freeHighPort(preferred: 58410)
        let ownPort = freeHighPort(preferred: foreignPort + 1)
        let foreign = try XCTUnwrap(
            LocalHTTPServer(port: foreignPort) { _, path in
                if path.hasPrefix("/healthz") { return (401, "unauthorized") }
                if path.hasPrefix("/api/health") {
                    return (200, "{\"version\":\"7.7.7\",\"pid\":\(victimPID)}")
                }
                return (200, "{}")
            })
        servers.append(foreign)
        XCTAssertEqual(foreign.port, foreignPort)

        let sup = DaemonSupervisor(ports: [foreignPort, ownPort])
        supervisors.append(sup)
        let h = try sup.start()

        XCTAssertFalse(h.adopted, "MAS must never adopt a serve")
        XCTAssertEqual(h.dashboardPort, ownPort, "MAS must spawn on the next free port")
        XCTAssertNotEqual(h.servePID, victimPID)
        XCTAssertNotNil(h.servePID)
        XCTAssertEqual(kill(victimPID, 0), 0, "start() must not signal the foreign serve")

        XCTAssertFalse(sup.reconcileVersion())
        XCTAssertEqual(kill(victimPID, 0), 0)

        sup.stop()
        XCTAssertNil(sup.handles)
        usleep(300_000)
        XCTAssertEqual(kill(victimPID, 0), 0, "quit must not kill the foreign serve")
        XCTAssertNotNil(
            URL(string: "http://127.0.0.1:\(foreignPort)/healthz"), "stand-in still bound")
        XCTAssertFalse(
            DaemonSupervisor.isPortBindable(foreignPort), "the foreign serve still holds its port")
    }

    func testMasWithOnlyForeignServePortFailsWithoutTouchingIt() throws {
        setenv("MAS_BUILD", "1", 1)
        clearGovernedFolderDefaults()
        FakeSsg.install(in: sandbox, version: "7.7.7")

        let victim = Process()
        victim.executableURL = URL(fileURLWithPath: "/bin/sleep")
        victim.arguments = ["120"]
        victim.currentDirectoryURL = URL(fileURLWithPath: Paths.homeDir(), isDirectory: true)
        try victim.run()
        victims.append(victim)
        let victimPID = victim.processIdentifier

        let port = freeHighPort(preferred: 58430)
        let foreign = try XCTUnwrap(
            LocalHTTPServer(port: port) { _, path in
                if path.hasPrefix("/healthz") { return (401, "unauthorized") }
                if path.hasPrefix("/api/health") {
                    return (200, "{\"version\":\"0.0.1\",\"pid\":\(victimPID)}")
                }
                return (200, "{}")
            })
        servers.append(foreign)

        let sup = DaemonSupervisor(ports: [port])
        supervisors.append(sup)
        XCTAssertThrowsError(try sup.start()) { error in
            guard let e = error as? SupervisorError else {
                return XCTFail("expected SupervisorError, got \(error)")
            }
            XCTAssertEqual(e.kind, .didNotBind)
        }
        XCTAssertEqual(kill(victimPID, 0), 0, "the foreign serve must stay alive")
        XCTAssertFalse(
            FileManager.default.fileExists(atPath: sup.masDaemonRecordPath()),
            "killSpawnedDaemon must clear the daemon record")
        sup.stop()
        usleep(300_000)
        XCTAssertEqual(kill(victimPID, 0), 0)
    }

    func testStopNeverSignalsAnAdoptedHandleUnderMas() throws {
        setenv("MAS_BUILD", "1", 1)
        let victim = Process()
        victim.executableURL = URL(fileURLWithPath: "/bin/sleep")
        victim.arguments = ["120"]
        try victim.run()
        victims.append(victim)
        let victimPID = victim.processIdentifier

        let sup = DaemonSupervisor(ports: [freeHighPort(preferred: 58450)])
        sup.setHandles(
            DaemonHandles(dashboardPort: 1, adopted: true, daemonPID: victimPID, servePID: victimPID),
            daemon: nil, serve: nil, governedRoot: nil)
        sup.stop()
        XCTAssertEqual(kill(victimPID, 0), 0, "stop() must not signal an adopted PID")
    }

    private func startSleepVictim() throws -> Process {
        let victim = Process()
        victim.executableURL = URL(fileURLWithPath: "/bin/sleep")
        victim.arguments = ["120"]
        try victim.run()
        victims.append(victim)
        return victim
    }

    func testMasStopNeverSignalsALiveDaemonThatIsNotRecorded() throws {
        setenv("MAS_BUILD", "1", 1)
        let victim = try startSleepVictim()
        let pid = victim.processIdentifier

        let sup = DaemonSupervisor(ports: [freeHighPort(preferred: 58470)])
        XCTAssertFalse(sup.masRecordsDaemon(pid))
        sup.setHandles(
            DaemonHandles(dashboardPort: 1, adopted: false, daemonPID: pid, servePID: nil),
            daemon: nil, serve: nil, governedRoot: nil)
        sup.stop()
        usleep(300_000)
        XCTAssertTrue(victim.isRunning, "stop() must not signal a daemon pid that it did not record")
        XCTAssertEqual(kill(pid, 0), 0)
    }

    func testMasStopTerminatesALiveDaemonThatThisInstallRecorded() throws {
        setenv("MAS_BUILD", "1", 1)
        let victim = try startSleepVictim()
        let pid = victim.processIdentifier

        let sup = DaemonSupervisor(ports: [freeHighPort(preferred: 58480)])
        usleep(1_200_000)
        try "\(pid)\n".write(toFile: sup.masDaemonRecordPath(), atomically: true, encoding: .utf8)
        XCTAssertTrue(sup.masRecordsDaemon(pid))
        XCTAssertFalse(sup.masRecordsDaemon(pid &+ 1), "a different pid is not recorded")
        sup.setHandles(
            DaemonHandles(dashboardPort: 1, adopted: false, daemonPID: pid, servePID: nil),
            daemon: nil, serve: nil, governedRoot: nil)
        sup.stop()
        let deadline = Date().addingTimeInterval(5)
        while victim.isRunning && Date() < deadline { usleep(50_000) }
        XCTAssertFalse(victim.isRunning, "a recorded daemon must be terminated on MAS quit")
        XCTAssertFalse(
            FileManager.default.fileExists(atPath: sup.masDaemonRecordPath()),
            "the record is removed after the teardown")
    }

    func testMasSpawnRecordsTheDaemonAndStopClearsTheRecord() throws {
        setenv("MAS_BUILD", "1", 1)
        clearGovernedFolderDefaults()
        FakeSsg.install(in: sandbox, version: "7.7.7")
        let sup = DaemonSupervisor(ports: [freeHighPort(preferred: 58490)])
        supervisors.append(sup)
        let h = try sup.start()
        let daemonPID = try XCTUnwrap(h.daemonPID)
        XCTAssertTrue(sup.masRecordsDaemon(daemonPID))
        sup.stop()
        XCTAssertFalse(FileManager.default.fileExists(atPath: sup.masDaemonRecordPath()))
    }

    private func startMasAgainstListener(
        victimPID: Int32, reportedPid: Int32?, servdAgeSeconds: TimeInterval
    ) throws {
        setenv("MAS_BUILD", "1", 1)
        clearGovernedFolderDefaults()
        FakeSsg.install(in: sandbox, version: "7.7.7")
        let servd = sandbox.write("servd.pid", "\(victimPID)\n")
        if servdAgeSeconds > 0 {
            try FileManager.default.setAttributes(
                [.modificationDate: Date().addingTimeInterval(-servdAgeSeconds)], ofItemAtPath: servd)
        }
        let port = freeHighPort(preferred: 58510)
        let body = reportedPid.map { "{\"version\":\"0.0.1\",\"pid\":\($0)}" } ?? "{\"version\":\"0.0.1\"}"
        let listener = try XCTUnwrap(
            LocalHTTPServer(port: port) { _, path in
                if path.hasPrefix("/healthz") { return (401, "unauthorized") }
                if path.hasPrefix("/api/health") { return (200, body) }
                return (200, "{}")
            })
        servers.append(listener)
        let sup = DaemonSupervisor(ports: [port])
        supervisors.append(sup)
        XCTAssertThrowsError(try sup.start())
    }

    private func startVictimAndWait() throws -> Process {
        let v = try startSleepVictim()
        usleep(1_200_000)
        return v
    }

    func testMasListenerWithoutSelfReportedPidIsNeverReaped() throws {
        let victim = try startVictimAndWait()
        try startMasAgainstListener(victimPID: victim.processIdentifier, reportedPid: nil, servdAgeSeconds: 0)
        usleep(300_000)
        XCTAssertTrue(victim.isRunning, "the pidfile fallback must not make a silent listener ours")
    }

    func testMasReusedServePidIsNeverReaped() throws {
        let victim = try startVictimAndWait()
        try startMasAgainstListener(
            victimPID: victim.processIdentifier, reportedPid: victim.processIdentifier,
            servdAgeSeconds: 3600)
        usleep(300_000)
        XCTAssertTrue(victim.isRunning, "a reused pid must not be signalled")
    }

    private func seedDaemonPidFile(sup: DaemonSupervisor, pid: Int32, anchor: String) -> String {
        let path = WorkspaceNS.daemonPidPath(WorkspaceNS.workspaceHash(anchor: anchor))
        try? FileManager.default.createDirectory(
            atPath: (path as NSString).deletingLastPathComponent, withIntermediateDirectories: true)
        try? "\(pid)\n".write(toFile: path, atomically: true, encoding: .utf8)
        return path
    }

    func testMasReapStaleCohortNeverSignalsAnUnrecordedDaemon() throws {
        setenv("MAS_BUILD", "1", 1)
        let victim = try startVictimAndWait()
        let sup = DaemonSupervisor(ports: [freeHighPort(preferred: 58530)])
        let pidFile = seedDaemonPidFile(sup: sup, pid: victim.processIdentifier, anchor: sandbox.home)
        sup.reapStaleCohort([], anchor: sandbox.home)
        usleep(300_000)
        XCTAssertTrue(victim.isRunning, "an unrecorded daemon must not be signalled")
        XCTAssertTrue(FileManager.default.fileExists(atPath: pidFile), "its pid file must stay")
    }

    func testMasReapStaleCohortTerminatesARecordedDaemon() throws {
        setenv("MAS_BUILD", "1", 1)
        let victim = try startVictimAndWait()
        let sup = DaemonSupervisor(ports: [freeHighPort(preferred: 58540)])
        _ = seedDaemonPidFile(sup: sup, pid: victim.processIdentifier, anchor: sandbox.home)
        try "\(victim.processIdentifier)\n".write(
            toFile: sup.masDaemonRecordPath(), atomically: true, encoding: .utf8)
        sup.reapStaleCohort([], anchor: sandbox.home)
        let deadline = Date().addingTimeInterval(5)
        while victim.isRunning && Date() < deadline { usleep(50_000) }
        XCTAssertFalse(victim.isRunning, "a recorded daemon is reaped with the stale cohort")
    }

    private func startMasWithLeftover(
        recordAgeSeconds: TimeInterval, exePath: (String) -> String, record: Bool = true
    ) throws -> Process {
        setenv("MAS_BUILD", "1", 1)
        clearGovernedFolderDefaults()
        let ssgPath = FakeSsg.install(in: sandbox, version: "7.7.7")
        let victim = try startSleepVictim()
        if record {
            let servd = sandbox.write("servd.pid", "\(victim.processIdentifier)\n")
            if recordAgeSeconds > 0 {
                try FileManager.default.setAttributes(
                    [.modificationDate: Date().addingTimeInterval(-recordAgeSeconds)], ofItemAtPath: servd)
            }
        }
        let sup = DaemonSupervisor(ports: [freeHighPort(preferred: 58560)])
        supervisors.append(sup)
        let pid = victim.processIdentifier
        let path = exePath(ssgPath)
        sup.processExecutablePath = { $0 == pid ? path : nil }
        _ = try sup.start()
        return victim
    }

    func testMasReapsTheOwnLeftoverServeOnAnyPort() throws {
        let victim = try startMasWithLeftover(recordAgeSeconds: 0, exePath: { $0 })
        let deadline = Date().addingTimeInterval(5)
        while victim.isRunning && Date() < deadline { usleep(50_000) }
        XCTAssertFalse(victim.isRunning, "a recorded, live, not-reused serve that runs the bundled ssg is reaped")
    }

    func testMasKeepsALeftoverWhoseExecutableIsNotTheBundledSsg() throws {
        let victim = try startMasWithLeftover(recordAgeSeconds: 0, exePath: { _ in "/bin/sleep" })
        XCTAssertTrue(victim.isRunning, "a pid that runs another executable must not be signalled")
    }

    func testMasKeepsALeftoverWhosePidWasReused() throws {
        let victim = try startMasWithLeftover(recordAgeSeconds: 3600, exePath: { $0 })
        XCTAssertTrue(victim.isRunning, "a pid newer than its record must not be signalled")
    }

    func testMasKeepsAProcessThatServdPidDoesNotRecord() throws {
        let victim = try startMasWithLeftover(recordAgeSeconds: 0, exePath: { $0 }, record: false)
        XCTAssertTrue(victim.isRunning, "an unrecorded process must not be signalled")
    }

    func testProcQueryExecutablePathReadsTheKernelImagePath() throws {
        let victim = try startSleepVictim()
        let path = try XCTUnwrap(ProcQuery.executablePath(victim.processIdentifier))
        XCTAssertTrue(ProcQuery.samePath(path, "/bin/sleep"), path)
        XCTAssertNil(ProcQuery.executablePath(0))
        XCTAssertFalse(ProcQuery.samePath(path, "/bin/ls"))
    }

    func testKillSpawnedDaemonKeepsTheRecordOfAReusedDaemon() throws {
        setenv("MAS_BUILD", "1", 1)
        clearGovernedFolderDefaults()
        FakeSsg.install(in: sandbox, version: "7.7.7")
        let daemon = Process()
        daemon.executableURL = URL(fileURLWithPath: "/bin/sh")
        daemon.arguments = ["-c", "while :; do sleep 1; done", "ssg", "daemon"]
        try daemon.run()
        victims.append(daemon)
        let pid = daemon.processIdentifier
        let hash = WorkspaceNS.workspaceHash(anchor: Paths.homeDir())
        let pidPath = WorkspaceNS.daemonPidPath(hash)
        let sockPath = WorkspaceNS.daemonSocketPath(hash)
        try FileManager.default.createDirectory(
            atPath: (pidPath as NSString).deletingLastPathComponent, withIntermediateDirectories: true)
        try "\(pid)\n".write(toFile: pidPath, atomically: true, encoding: .utf8)
        makeDaemonRunDirs(sock: sockPath, pid: pidPath)
        FileManager.default.createFile(atPath: sockPath, contents: Data())
        let sup = DaemonSupervisor(ports: [freeHighPort(preferred: 58580)])
        supervisors.append(sup)
        try "\(pid)\n".write(toFile: sup.masDaemonRecordPath(), atomically: true, encoding: .utf8)
        XCTAssertTrue(sup.masRecordsDaemon(pid))

        let port = freeHighPort(preferred: 58590)
        let blocker = try XCTUnwrap(LocalHTTPServer(port: port) { _, _ in (404, "x") })
        servers.append(blocker)
        let sup2 = DaemonSupervisor(ports: [port])
        supervisors.append(sup2)
        try "\(pid)\n".write(toFile: sup2.masDaemonRecordPath(), atomically: true, encoding: .utf8)
        XCTAssertThrowsError(try sup2.start())
        XCTAssertTrue(daemon.isRunning, "start() must not kill the reused daemon")
        XCTAssertTrue(
            FileManager.default.fileExists(atPath: sup2.masDaemonRecordPath()),
            "the record of a daemon that start() only reused must stay")
        XCTAssertTrue(sup2.masRecordsDaemon(pid))
    }

    private func olderServe(
        port: Int, pid: Int32, reexecStatus: Int, counter: ReexecCounter
    ) throws -> LocalHTTPServer {
        let server = try XCTUnwrap(
            LocalHTTPServer(port: port) { _, path in
                if path.hasPrefix("/api/internal/reexec") {
                    counter.bump()
                    return (reexecStatus, "{}")
                }
                if path.hasPrefix("/api/health") {
                    return (200, "{\"version\":\"1.1.6\",\"pid\":\(pid),\"healthy\":true}")
                }
                return (200, "{}")
            })
        servers.append(server)
        return server
    }

    func testReconcileMasUsesTheBoundPortAndNotPortsFirst() throws {
        setenv("MAS_BUILD", "1", 1)
        FakeSsg.install(in: sandbox, version: "1.1.8")
        let own = try startSleepVictim()
        let foreignPort = freeHighPort(preferred: 58600)
        let ownPort = freeHighPort(preferred: foreignPort + 1)
        let foreignCount = ReexecCounter()
        let ownCount = ReexecCounter()
        _ = try olderServe(port: foreignPort, pid: 999_001, reexecStatus: 401, counter: foreignCount)
        _ = try olderServe(port: ownPort, pid: own.processIdentifier, reexecStatus: 401, counter: ownCount)

        let sup = DaemonSupervisor(ports: [foreignPort, ownPort])
        sup.setHandles(
            DaemonHandles(dashboardPort: ownPort, adopted: false, daemonPID: nil, servePID: own.processIdentifier),
            daemon: nil, serve: nil, governedRoot: nil)
        _ = sup.reconcileVersion()

        XCTAssertEqual(foreignCount.count, 0, "the foreign serve on ports.first must not be asked to reexec")
        XCTAssertEqual(ownCount.count, 1, "our own child on the bound port is reconciled")
        XCTAssertTrue(own.isRunning)
    }

    func testReconcileMasLeavesAServeThatIsNotOurChildAlone() throws {
        setenv("MAS_BUILD", "1", 1)
        FakeSsg.install(in: sandbox, version: "1.1.8")
        let own = try startSleepVictim()
        let foreign = try startSleepVictim()
        let port = freeHighPort(preferred: 58620)
        let count = ReexecCounter()
        _ = try olderServe(port: port, pid: foreign.processIdentifier, reexecStatus: 405, counter: count)

        let sup = DaemonSupervisor(ports: [port])
        sup.setHandles(
            DaemonHandles(dashboardPort: port, adopted: false, daemonPID: nil, servePID: own.processIdentifier),
            daemon: nil, serve: nil, governedRoot: nil)

        XCTAssertFalse(sup.reconcileVersion(), "a serve that is not our child is not reconciled")
        XCTAssertEqual(count.count, 0, "MAS must not ask a serve that is not its child to reexec")
        XCTAssertTrue(foreign.isRunning)
        XCTAssertNil(sup.lastReconcileError)
    }

    private func writeToken() { sandbox.writeDashboardToken("s3cr3t-token") }

    func testMasStartSendsNothingToAForeignListenerOnAMasPort() throws {
        setenv("MAS_BUILD", "1", 1)
        clearGovernedFolderDefaults()
        FakeSsg.install(in: sandbox, version: "7.7.7")
        writeToken()
        let port = freeHighPort(preferred: 58650)
        let foreign = try XCTUnwrap(
            LocalHTTPServer(port: port) { _, path in
                if path.hasPrefix("/healthz") { return (401, "unauthorized") }
                return (200, "{\"version\":\"7.7.7\",\"pid\":999002}")
            })
        servers.append(foreign)
        let sup = DaemonSupervisor(ports: [port])
        supervisors.append(sup)
        XCTAssertThrowsError(try sup.start())
        XCTAssertTrue(foreign.requests.isEmpty, "MAS must not probe a listener it did not spawn: \(foreign.requests)")
        XCTAssertFalse(foreign.requests.contains { $0.contains("s3cr3t-token") })
    }

    private func seedSpawnedServe(
        _ sup: DaemonSupervisor, port: Int, servePID: Int32, startMs: Double?
    ) {
        sup.setHandles(
            DaemonHandles(dashboardPort: port, adopted: false, daemonPID: nil, servePID: servePID),
            daemon: nil, serve: nil, governedRoot: nil)
        sup.serveStartMs = startMs
    }

    private func tokenSeen(_ listener: LocalHTTPServer) -> Bool {
        listener.requests.contains { $0.contains("s3cr3t-token") }
    }

    func testMasProbeServeSendsTheTokenOnlyToTheProvenSpawnedServe() throws {
        setenv("MAS_BUILD", "1", 1)
        writeToken()
        let me = getpid()
        let myStart = try XCTUnwrap(ProcQuery.processStartTime(me))
        let port = freeHighPort(preferred: 58670)
        let listener = try XCTUnwrap(
            LocalHTTPServer(port: port) { _, _ in (200, "{\"version\":\"7.7.7\",\"pid\":1}") })
        servers.append(listener)
        let sup = DaemonSupervisor(ports: [port])

        _ = sup.probeConfigGuardHealth(port: port)
        XCTAssertFalse(listener.requests.isEmpty)
        XCTAssertFalse(tokenSeen(listener), "no credential before anything is bound")

        let other = try startSleepVictim()
        seedSpawnedServe(sup, port: port, servePID: other.processIdentifier,
                         startMs: ProcQuery.processStartTime(other.processIdentifier))
        _ = sup.probeConfigGuardHealth(port: port)
        XCTAssertFalse(tokenSeen(listener), "a listener that is not our serve gets no credential")
        XCTAssertFalse(sup.masServeOwnsPort(port))

        seedSpawnedServe(sup, port: port, servePID: me, startMs: myStart - 3_600_000)
        _ = sup.probeConfigGuardHealth(port: port)
        XCTAssertFalse(tokenSeen(listener), "a reused pid gets no credential")

        seedSpawnedServe(sup, port: port, servePID: me, startMs: myStart)
        XCTAssertTrue(sup.masServeOwnsPort(port))
        _ = sup.probeConfigGuardHealth(port: port)
        XCTAssertTrue(listener.requests.contains { $0.contains("Bearer s3cr3t-token") }, "the proven serve gets the token")
    }

    func testMasReexecPostSendsNoTokenToAnUnprovenListener() throws {
        setenv("MAS_BUILD", "1", 1)
        writeToken()
        let port = freeHighPort(preferred: 58690)
        let listener = try XCTUnwrap(LocalHTTPServer(port: port) { _, _ in (401, "{}") })
        servers.append(listener)
        let sup = DaemonSupervisor(ports: [port])
        let other = try startSleepVictim()
        seedSpawnedServe(sup, port: port, servePID: other.processIdentifier,
                         startMs: ProcQuery.processStartTime(other.processIdentifier))
        _ = sup.postReexec(port: port, operationId: "op", binaryPath: "/x/ssg")
        XCTAssertFalse(listener.requests.isEmpty)
        XCTAssertFalse(tokenSeen(listener), "no credential to a listener that is not our serve")
    }

    func testListeningPidsFindsTheOwnerOfAPort() throws {
        let port = freeHighPort(preferred: 58695)
        let listener = try XCTUnwrap(LocalHTTPServer(port: port) { _, _ in (200, "{}") })
        servers.append(listener)
        let pids = DaemonSupervisor(ports: [port]).listeningPids(onPort: port)
        XCTAssertTrue(pids.contains(getpid()), "\(pids)")
        XCTAssertTrue(DaemonSupervisor(ports: [port]).listeningPids(onPort: 1).isEmpty)
    }

    func testDeveloperIdProbeServeSendsNoTokenAndTheHealthProbeStillDoes() throws {
        XCTAssertFalse(SsgPath.isMAS)
        writeToken()
        let port = freeHighPort(preferred: 58680)
        let listener = try XCTUnwrap(LocalHTTPServer(port: port) { _, _ in (200, "{\"version\":\"7.7.7\"}") })
        servers.append(listener)
        _ = DaemonSupervisor(ports: [port]).probeServe(port)
        XCTAssertFalse(listener.requests.isEmpty)
        XCTAssertFalse(tokenSeen(listener), "GET /api/health is public: probeServe sends no credential")
        _ = DaemonSupervisor(ports: [port]).probeConfigGuardHealth(port: port)
        XCTAssertTrue(listener.requests.contains { $0.contains("Bearer s3cr3t-token") })
    }

    func testMasListenerWithRecordedPidButAnotherExecutableIsNotReaped() throws {
        let victim = try startVictimAndWait()
        try startMasAgainstListener(
            victimPID: victim.processIdentifier, reportedPid: victim.processIdentifier, servdAgeSeconds: 0)
        usleep(300_000)
        XCTAssertTrue(victim.isRunning, "a pid that runs another executable must not be signalled")
    }

    private func startFakeDaemon(cwd: String) throws -> Process {
        let p = Process()
        p.executableURL = URL(fileURLWithPath: "/bin/sh")
        p.arguments = ["-c", "while :; do sleep 1; done", "ssg", "daemon"]
        p.currentDirectoryURL = URL(fileURLWithPath: cwd, isDirectory: true)
        try p.run()
        victims.append(p)
        return p
    }

    func testMasTerminateOrphanDaemonNeverSignalsAnUnrecordedDaemon() throws {
        setenv("MAS_BUILD", "1", 1)
        let anchor = sandbox.path("old-anchor")
        try FileManager.default.createDirectory(atPath: anchor, withIntermediateDirectories: true)
        let daemon = try startFakeDaemon(cwd: anchor)
        usleep(500_000)
        let sup = DaemonSupervisor(ports: [freeHighPort(preferred: 58700)])
        _ = seedDaemonPidFile(sup: sup, pid: daemon.processIdentifier, anchor: anchor)
        sup.terminateOrphanDaemon(oldAnchor: anchor)
        usleep(300_000)
        XCTAssertTrue(daemon.isRunning, "an unrecorded daemon must not be signalled on re-root")
    }

    func testMasTerminateOrphanDaemonTerminatesARecordedDaemon() throws {
        setenv("MAS_BUILD", "1", 1)
        let anchor = sandbox.path("old-anchor")
        try FileManager.default.createDirectory(atPath: anchor, withIntermediateDirectories: true)
        let daemon = try startFakeDaemon(cwd: anchor)
        usleep(1_200_000)
        let sup = DaemonSupervisor(ports: [freeHighPort(preferred: 58710)])
        _ = seedDaemonPidFile(sup: sup, pid: daemon.processIdentifier, anchor: anchor)
        try "\(daemon.processIdentifier)\n".write(
            toFile: sup.masDaemonRecordPath(), atomically: true, encoding: .utf8)
        sup.terminateOrphanDaemon(oldAnchor: anchor)
        let deadline = Date().addingTimeInterval(5)
        while daemon.isRunning && Date() < deadline { usleep(50_000) }
        XCTAssertFalse(daemon.isRunning, "a recorded daemon is terminated on re-root")
    }

    func testIsMasEnvFallbackExistsOnlyUnderDebug() throws {
        let src = URL(fileURLWithPath: #filePath)
            .deletingLastPathComponent().deletingLastPathComponent().deletingLastPathComponent()
            .appendingPathComponent("Sources/SigmaShakeDesktop/SsgPath.swift")
        let text = try String(contentsOf: src, encoding: .utf8)
        let lines = text.components(separatedBy: "\n")
        let hit = try XCTUnwrap(lines.firstIndex { $0.contains("rawEnv(\"MAS_BUILD\")") }, "fallback line missing")
        let directive = lines[..<hit].reversed()
            .map { $0.trimmingCharacters(in: .whitespaces) }
            .first { $0.hasPrefix("#if") || $0.hasPrefix("#elseif") || $0.hasPrefix("#else") || $0.hasPrefix("#endif") }
        XCTAssertEqual(directive, "#elseif DEBUG", "a release build must not read MAS_BUILD from the env")
        XCTAssertEqual(
            lines.filter { $0.contains("rawEnv(\"MAS_BUILD\")") }.count, 1, "no other env read of MAS_BUILD")
    }

    private func startHungServe() throws -> Process {
        let p = Process()
        p.executableURL = URL(fileURLWithPath: "/bin/sh")
        p.arguments = ["-c", "trap '' TERM; while :; do sleep 1; done"]
        try p.run()
        victims.append(p)
        usleep(300_000)
        return p
    }

    func testReapOwnLeftoverServeKillsAHungServeAndThenDropsTheRecord() throws {
        setenv("MAS_BUILD", "1", 1)
        let hung = try startHungServe()
        let servd = sandbox.write("servd.pid", "\(hung.processIdentifier)\n")
        let sup = DaemonSupervisor(ports: [freeHighPort(preferred: 58720)])
        XCTAssertTrue(sup.reapOwnLeftoverServe(pid: hung.processIdentifier, anchor: sandbox.home))
        XCTAssertFalse(hung.isRunning, "a serve that ignores SIGTERM needs the SIGKILL backstop")
        XCTAssertFalse(FileManager.default.fileExists(atPath: servd), "the record goes after the exit")
    }

    func testReapOwnLeftoverServeKeepsTheRecordWhenTheExitIsNotConfirmed() throws {
        setenv("MAS_BUILD", "1", 1)
        let alive = try startSleepVictim()
        let servd = sandbox.write("servd.pid", "\(alive.processIdentifier)\n")
        let sup = DaemonSupervisor(ports: [freeHighPort(preferred: 58730)])
        let done = sup.reapOwnLeftoverServe(pid: alive.processIdentifier, anchor: sandbox.home, terminate: { _ in })
        XCTAssertFalse(done)
        XCTAssertTrue(FileManager.default.fileExists(atPath: servd), "an unconfirmed exit keeps the ownership record")
    }

    func testTerminateSpawnedDaemonKillsADaemonThatIgnoresSigtermAndThenClearsTheRecord() throws {
        setenv("MAS_BUILD", "1", 1)
        let hung = try startHungServe()
        let sup = DaemonSupervisor(ports: [freeHighPort(preferred: 58740)])
        try "\(hung.processIdentifier)\n".write(
            toFile: sup.masDaemonRecordPath(), atomically: true, encoding: .utf8)
        sup.terminateSpawnedDaemon(hung)
        XCTAssertFalse(hung.isRunning, "a daemon that ignores SIGTERM must be SIGKILLed")
        XCTAssertFalse(
            FileManager.default.fileExists(atPath: sup.masDaemonRecordPath()),
            "the record goes after the confirmed exit")
    }

    func testTerminateSpawnedDaemonKeepsTheRecordOfARunningReusedDaemonUntouched() throws {
        XCTAssertFalse(SsgPath.isMAS)
        let victim = try startSleepVictim()
        let sup = DaemonSupervisor(ports: [freeHighPort(preferred: 58750)])
        sup.terminateSpawnedDaemon(victim)
        let deadline = Date().addingTimeInterval(5)
        while victim.isRunning && Date() < deadline { usleep(50_000) }
        XCTAssertFalse(victim.isRunning)
        XCTAssertFalse(FileManager.default.fileExists(atPath: sup.masDaemonRecordPath()))
    }
}
