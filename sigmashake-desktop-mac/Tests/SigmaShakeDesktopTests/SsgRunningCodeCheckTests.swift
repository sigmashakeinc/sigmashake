import Darwin
import Foundation
import Security
import XCTest

@testable import SigmaShakeDesktop

final class SsgRunningCodeCheckTests: SSDTestCase {
    private var savedStatic: SsgSignatureCheck.Validator!
    private var savedRunning: SsgRunningCodeCheck.Validator!
    private var savedDevLaneAllowed = true

    override func setUpWithError() throws {
        try super.setUpWithError()
        savedStatic = SsgSignatureCheck.validator
        savedRunning = SsgRunningCodeCheck.validator
        savedDevLaneAllowed = SsgSignatureCheck.devLaneAllowed
        SsgSignatureCheck.resetCacheForTests()
    }

    override func tearDown() {
        SsgSignatureCheck.validator = savedStatic
        SsgRunningCodeCheck.validator = savedRunning
        SsgSignatureCheck.devLaneAllowed = savedDevLaneAllowed
        SsgSignatureCheck.resetCacheForTests()
        unsetenv(SsgSignatureCheck.devEnv)
        unsetenv("FAKE_SSG_COMMIT_UNIX")
        super.tearDown()
    }

    private let mismatch = OSStatus(errSecCSReqFailed)

    private func skipUnderMas() throws {
        try XCTSkipIf(SsgPath.isMAS, "the store build has no adopt lane and one store lane")
    }

    private func waitUntilGone(_ pid: Int32) -> Bool {
        let deadline = Date().addingTimeInterval(3)
        while Date() < deadline {
            if kill(pid, 0) != 0 { return true }
            usleep(20_000)
        }
        return kill(pid, 0) != 0
    }

    private func freePort(preferred: Int) -> Int { kernelAssignedPort() }

    func testTheDevLaneSkipsTheRunningCheck() {
        var called = false
        let reason = SsgRunningCodeCheck.refusalReason(
            pid: 4242, lane: .team, devLane: true, validator: { _, _ in called = true; return self.mismatch })
        XCTAssertNil(reason)
        XCTAssertFalse(called, "the dev lane does not run the check")
    }

    func testAMismatchGivesAReasonWithTheStatus() throws {
        let reason = try XCTUnwrap(
            SsgRunningCodeCheck.refusalReason(
                pid: 4242, lane: .team, devLane: false, validator: { _, _ in self.mismatch }))
        XCTAssertTrue(reason.contains("OSStatus \(mismatch)"), reason)
    }

    func testAValidProcessHasNoReason() {
        XCTAssertNil(
            SsgRunningCodeCheck.refusalReason(
                pid: 4242, lane: .standalone, devLane: false, validator: { _, _ in errSecSuccess }))
    }

    func testTheCheckUsesTheRequirementOfTheLane() {
        for lane in [SsgSignatureCheck.Lane.team, .store, .standalone] {
            var seen: (Int32, String)?
            _ = SsgRunningCodeCheck.refusalReason(
                pid: 4242, lane: lane, devLane: false,
                validator: { pid, text in seen = (pid, text); return errSecSuccess })
            XCTAssertEqual(seen?.0, 4242)
            XCTAssertEqual(seen?.1, SsgSignatureCheck.requirement(for: lane), "\(lane)")
        }
    }

    func testThePluginIdentifierReachesTheValidatorAndTheDefaultStaysSsg() {
        var seen: [String] = []
        let validator: SsgRunningCodeCheck.Validator = { _, text in seen.append(text); return errSecSuccess }
        _ = SsgRunningCodeCheck.refusalReason(pid: 4242, lane: .team, devLane: false, validator: validator)
        _ = SsgRunningCodeCheck.refusalReason(
            pid: 4242, lane: .team, devLane: false, validator: validator, identifier: "openrigd")
        XCTAssertEqual(seen.count, 2)
        XCTAssertEqual(seen[0], SsgSignatureCheck.requirement(for: .team))
        XCTAssertTrue(seen[0].contains("identifier \"ssg\""), seen[0])
        XCTAssertEqual(seen[1], SsgSignatureCheck.requirement(for: .team, identifier: "openrigd"))
        XCTAssertTrue(seen[1].contains("identifier \"openrigd\""), seen[1])
        XCTAssertNotNil(
            SsgRunningCodeCheck.refusalReason(
                pid: 4242, lane: .team, devLane: false, validator: { _, _ in self.mismatch },
                identifier: "openrigd"))
        XCTAssertNil(
            SsgRunningCodeCheck.refusalReason(
                pid: nil, lane: .team, devLane: true, validator: { _, _ in self.mismatch },
                identifier: "openrigd"))
    }

    func testAnUnknownPidFailsClosedOutsideTheDevLane() {
        var called = false
        let validator: SsgRunningCodeCheck.Validator = { _, _ in called = true; return errSecSuccess }
        for pid: Int32? in [nil, 0, -5] {
            let reason = SsgRunningCodeCheck.refusalReason(
                pid: pid, lane: .team, devLane: false, validator: validator)
            XCTAssertNotNil(reason, "pid \(String(describing: pid)) must fail")
        }
        XCTAssertFalse(called, "there is nothing to check without a pid")
        XCTAssertNil(
            SsgRunningCodeCheck.refusalReason(pid: nil, lane: .team, devLane: true), "the dev lane allows it")
    }

    func testTheRunningCodeCheckRefusesTheTeamAndStoreLanesInAReleaseBuildWithNoTeamID() {
        SsgSignatureCheck.teamID = nil
        var called = false
        let validator: SsgRunningCodeCheck.Validator = { _, _ in called = true; return errSecSuccess }
        for lane in [SsgSignatureCheck.Lane.team, .store] {
            XCTAssertEqual(
                SsgRunningCodeCheck.refusalReason(
                    pid: 4242, lane: lane, devLane: false, validator: validator, debugBuild: false),
                SsgSignatureCheck.missingTeamIDReason)
        }
        XCTAssertFalse(called, "the refusal comes before any code check")
        XCTAssertNil(
            SsgRunningCodeCheck.refusalReason(
                pid: 4242, lane: .team, devLane: false, validator: validator, debugBuild: true))
        XCTAssertTrue(called)
    }

    func testTheDevEnvironmentNameIsIgnoredInAReleaseBuild() {
        SsgSignatureCheck.devLaneAllowed = false
        setenv(SsgSignatureCheck.devEnv, "1", 1)
        SsgRunningCodeCheck.validator = { _, _ in self.mismatch }
        XCTAssertNotNil(SsgRunningCodeCheck.refusalReason(pid: 999_000, lane: .team))
    }

    private func adoptReason(
        pid: Int32?, exe: String?, listeners: Set<Int32>?, status: OSStatus = errSecSuccess, devLane: Bool = false,
        ssg: String = "/opt/app/ssg"
    ) -> (reason: String?, requirement: String?) {
        var requirement: String?
        let reason = SsgRunningCodeCheck.adoptRefusalReason(
            pid: pid, ssgPath: ssg, executablePath: { _ in exe }, listeners: listeners.map { set in { set } },
            devLane: devLane, validator: { _, text in requirement = text; return status })
        return (reason, requirement)
    }

    func testTheAdoptCheckNeedsTheExecutableToBeTheSsgOfTheApp() {
        XCTAssertNil(adoptReason(pid: 7, exe: "/opt/app/ssg", listeners: nil).reason)
        XCTAssertNotNil(adoptReason(pid: 7, exe: "/elsewhere/ssg", listeners: nil).reason)
        let none = adoptReason(pid: 7, exe: nil, listeners: nil)
        XCTAssertNotNil(none.reason, "a pid with no executable fails")
        XCTAssertNil(none.requirement, "the code check does not run after the executable check fails")
    }

    func testTheAdoptCheckNeedsThePidToHoldTheListeningSocket() {
        XCTAssertNil(adoptReason(pid: 7, exe: "/opt/app/ssg", listeners: [7, 9]).reason)
        let other = adoptReason(pid: 7, exe: "/opt/app/ssg", listeners: [9])
        XCTAssertTrue(other.reason?.contains("listen") == true, "\(String(describing: other.reason))")
        XCTAssertNil(other.requirement)
        XCTAssertNotNil(adoptReason(pid: 7, exe: "/opt/app/ssg", listeners: []).reason, "an empty answer fails closed")
    }

    func testTheAdoptCheckUsesTheLaneOfTheSsgFile() {
        let result = adoptReason(pid: 7, exe: "/opt/app/ssg", listeners: nil)
        XCTAssertEqual(result.requirement, SsgSignatureCheck.requirement(for: SsgSignatureCheck.lane(for: "/opt/app/ssg")))
        let refused = adoptReason(pid: 7, exe: "/opt/app/ssg", listeners: nil, status: imageChanged)
        XCTAssertTrue(refused.reason?.contains("OSStatus \(imageChanged)") == true, "\(String(describing: refused.reason))")
    }

    func testTheAdoptCheckFailsAnUnknownPidAndTheDevLaneSkipsIt() {
        XCTAssertNotNil(adoptReason(pid: nil, exe: "/opt/app/ssg", listeners: nil).reason)
        XCTAssertNotNil(adoptReason(pid: 0, exe: "/opt/app/ssg", listeners: nil).reason)
        XCTAssertNotNil(adoptReason(pid: -3, exe: "/opt/app/ssg", listeners: nil).reason)
        XCTAssertNil(adoptReason(pid: nil, exe: nil, listeners: [], devLane: true).reason)
    }

    func testASuccessThatGivesNoValueIsAFailure() {
        XCTAssertEqual(SsgSignatureCheck.missingValueStatus(errSecSuccess), OSStatus(errSecCSInternalError))
        XCTAssertEqual(SsgSignatureCheck.missingValueStatus(mismatch), mismatch)
        XCTAssertEqual(SsgSignatureCheck.missingValueStatus(imageChanged), imageChanged)
    }

    func testTheRealCheckRefusesAProcessThatIsNotSsg() {
        let status = SsgRunningCodeCheck.securityValidator(
            getpid(), SsgSignatureCheck.requirement(for: .standalone))
        XCTAssertEqual(status, mismatch, "the test host has not the identifier ssg")
        let store = SsgRunningCodeCheck.securityValidator(
            getpid(), SsgSignatureCheck.requirement(for: .store))
        XCTAssertNotEqual(store, errSecSuccess)
    }

    func testTheStoreTeamCheckRefusesAProcessWithoutTheSigmaShakeTeamId() {
        var me: SecCode?
        XCTAssertEqual(SecCodeCopySelf(SecCSFlags(), &me), errSecSuccess)
        guard let me else { return XCTFail("no code for this process") }
        XCTAssertEqual(SsgRunningCodeCheck.storeTeamStatus(of: me), mismatch)
    }

    func testTheRealCheckRefusesAPidThatDoesNotExist() {
        XCTAssertNotEqual(SsgRunningCodeCheck.securityValidator(999_000, "anchor apple"), errSecSuccess)
        XCTAssertEqual(SsgRunningCodeCheck.securityValidator(-1, "anchor apple"), OSStatus(errSecCSNoSuchCode))
    }

    func testTheRealCheckRefusesABrokenRequirementText() {
        XCTAssertNotEqual(SsgRunningCodeCheck.securityValidator(getpid(), "this is not ((( a requirement"), errSecSuccess)
    }

    func testTheRealCheckAcceptsTheProcessWhenItMeetsItsOwnDesignatedRequirement() throws {
        var me: SecCode?
        XCTAssertEqual(SecCodeCopySelf(SecCSFlags(), &me), errSecSuccess)
        var staticCode: SecStaticCode?
        guard let me, SecCodeCopyStaticCode(me, SecCSFlags(), &staticCode) == errSecSuccess, let staticCode
        else { throw XCTSkip("the test host has no static code") }
        var requirement: SecRequirement?
        guard SecCodeCopyDesignatedRequirement(staticCode, SecCSFlags(), &requirement) == errSecSuccess,
            let requirement
        else { throw XCTSkip("the test host has no designated requirement (unsigned)") }
        var text: CFString?
        guard SecRequirementCopyString(requirement, SecCSFlags(), &text) == errSecSuccess, let text
        else { throw XCTSkip("the requirement has no text") }
        XCTAssertEqual(SsgRunningCodeCheck.securityValidator(getpid(), text as String), errSecSuccess)
    }

    private func releaseLane() {
        SsgSignatureCheck.devLaneAllowed = false
        SsgSignatureCheck.validator = { _, _ in errSecSuccess }
    }

    func testASpawnedDaemonThatFailsTheCheckIsEndedAndNotUsed() {
        releaseLane()
        FakeSsg.install(in: sandbox, version: "3.3.3")
        let seen = Locked<[Int32]>([])
        SsgRunningCodeCheck.validator = { pid, _ in seen.mutate { $0.append(pid) }; return self.mismatch }
        let supervisor = DaemonSupervisor(ports: [freePort(preferred: 59611)])
        defer { supervisor.stop() }
        XCTAssertThrowsError(try supervisor.start()) { error in
            guard let failure = error as? SupervisorError else { return XCTFail("\(error)") }
            XCTAssertEqual(failure.kind, .spawnFailed)
            XCTAssertTrue(failure.detail.contains("running process"), failure.detail)
            XCTAssertTrue(failure.detail.contains("OSStatus"), failure.detail)
        }
        XCTAssertNil(supervisor.handles, "the shell must not keep a refused process")
        XCTAssertEqual(seen.value.count, 1, "the check stops the start at the daemon")
        if let pid = seen.value.first {
            XCTAssertTrue(waitUntilGone(pid), "the refused process must be ended")
        }
    }

    func testASpawnedServeThatFailsTheCheckIsEndedAndTheDaemonToo() {
        releaseLane()
        FakeSsg.install(in: sandbox, version: "3.3.3")
        let seen = Locked<[Int32]>([])
        SsgRunningCodeCheck.validator = { pid, _ in
            seen.mutate { $0.append(pid) }
            return seen.value.count == 1 ? errSecSuccess : self.mismatch
        }
        let supervisor = DaemonSupervisor(ports: [freePort(preferred: 59621)])
        defer { supervisor.stop() }
        XCTAssertThrowsError(try supervisor.start()) { error in
            guard let failure = error as? SupervisorError else { return XCTFail("\(error)") }
            XCTAssertEqual(failure.kind, .spawnFailed)
        }
        XCTAssertNil(supervisor.handles)
        XCTAssertEqual(seen.value.count, 2, "one check for the daemon and one for the serve")
        for pid in seen.value {
            XCTAssertTrue(waitUntilGone(pid), "pid \(pid) must be ended")
        }
    }

    func testSpawnedProcessesThatPassTheCheckAreKept() {
        releaseLane()
        FakeSsg.install(in: sandbox, version: "3.3.3")
        let seen = Locked<[Int32]>([])
        SsgRunningCodeCheck.validator = { pid, _ in seen.mutate { $0.append(pid) }; return errSecSuccess }
        let supervisor = DaemonSupervisor(ports: [freePort(preferred: 59631)])
        defer { supervisor.stop() }
        do {
            let handles = try supervisor.start()
            XCTAssertFalse(handles.adopted)
            XCTAssertEqual(Set(seen.value), Set([handles.daemonPID, handles.servePID].compactMap { $0 }))
            XCTAssertEqual(seen.value.count, 2)
        } catch {
            XCTFail("a process that passes the check must run: \(error)")
        }
    }

    private func serveAnswering(version: String, pid: Int) throws -> LocalHTTPServer {
        try XCTUnwrap(
            LocalHTTPServer { _, path in
                if path.hasPrefix("/healthz") { return (401, "unauthorized") }
                if path.hasPrefix("/api/health") { return (200, "{\"version\":\"\(version)\",\"pid\":\(pid)}") }
                return (200, "{}")
            })
    }

    private func watchSigterm() -> Locked<Int> {
        let count = Locked<Int>(0)
        signal(SIGTERM, SIG_IGN)
        let source = DispatchSource.makeSignalSource(signal: SIGTERM, queue: DispatchQueue.global())
        source.setEventHandler { count.mutate { $0 += 1 } }
        source.resume()
        addTeardownBlock {
            source.cancel()
            signal(SIGTERM, SIG_DFL)
        }
        return count
    }

    func testAServeThatFailsTheCheckIsNotAdoptedAndANewCohortStarts() throws {
        try skipUnderMas()
        releaseLane()
        try enterSandboxCwd()
        let signals = watchSigterm()
        let server = try serveAnswering(version: "7.7.7", pid: Int(getpid()))
        defer { server.stop() }
        let ssg = FakeSsg.install(in: sandbox, version: "7.7.7")
        let seen = Locked<[Int32]>([])
        SsgRunningCodeCheck.validator = { pid, _ in
            seen.mutate { $0.append(pid) }
            return pid == getpid() ? self.mismatch : errSecSuccess
        }
        let supervisor = DaemonSupervisor(ports: [server.port, freePort(preferred: 59601)])
        supervisor.processExecutablePath = { _ in ssg }
        defer { supervisor.stop() }
        let handles = try supervisor.start()
        XCTAssertFalse(handles.adopted, "a refused serve is not adopted")
        XCTAssertNotEqual(handles.dashboardPort, server.port, "the new cohort has a new port")
        XCTAssertEqual(seen.value.first, getpid(), "the check ran on the pid of the serve")
        XCTAssertEqual(seen.value.count, 3, "the refused serve, then the new daemon and the new serve")
        XCTAssertEqual(signals.value, 0, "the shell does not signal the pid that the serve names")
        XCTAssertFalse(DaemonSupervisor.isPortBindable(server.port), "the refused serve is still there")
    }

    func testAServeThatReportsNoPidIsNotAdoptedOutsideTheDevLane() throws {
        try skipUnderMas()
        releaseLane()
        let server = try XCTUnwrap(
            LocalHTTPServer { _, path in
                if path.hasPrefix("/healthz") { return (401, "unauthorized") }
                if path.hasPrefix("/api/health") { return (200, "{\"version\":\"7.7.7\"}") }
                return (200, "{}")
            })
        defer { server.stop() }
        FakeSsg.install(in: sandbox, version: "7.7.7")
        let seen = Locked<[Int32]>([])
        SsgRunningCodeCheck.validator = { pid, _ in seen.mutate { $0.append(pid) }; return errSecSuccess }
        let supervisor = DaemonSupervisor(ports: [server.port, freePort(preferred: 59611)])
        defer { supervisor.stop() }
        let handles = try supervisor.start()
        XCTAssertFalse(handles.adopted, "a serve with no pid cannot be checked, so it is not adopted")
        XCTAssertNotEqual(handles.dashboardPort, server.port)
        XCTAssertEqual(Set(seen.value), Set([handles.daemonPID, handles.servePID].compactMap { $0 }))
    }

    func testTheDevLaneStillAdoptsAServeWithoutACheck() throws {
        try skipUnderMas()
        let server = try serveAnswering(version: "7.7.7", pid: 999_000)
        defer { server.stop() }
        FakeSsg.install(in: sandbox, version: "7.7.7")
        var called = false
        SsgRunningCodeCheck.validator = { _, _ in called = true; return self.mismatch }
        let supervisor = DaemonSupervisor(ports: [server.port])
        let handles = try supervisor.start()
        XCTAssertTrue(handles.adopted)
        XCTAssertFalse(called)
        supervisor.stop()
    }

    private func stageRunDir() throws -> (sock: String, pid: String) {
        var template = Array("/tmp/ssd-runchk-XXXXXX".utf8CString)
        guard let made = mkdtemp(&template) else { throw XCTSkip("mkdtemp failed") }
        let dir = String(cString: made)
        let sock = dir + "/evald.sock"
        let pid = dir + "/evald.pid"
        let savedSock = getenv("SSG_DAEMON_SOCKET").map { String(cString: $0) }
        let savedPid = getenv("SSG_DAEMON_PID").map { String(cString: $0) }
        setenv("SSG_DAEMON_SOCKET", sock, 1)
        setenv("SSG_DAEMON_PID", pid, 1)
        #if DEBUG
            Paths.testAllowedNames.insert("SSG_DAEMON_SOCKET")
            Paths.testAllowedNames.insert("SSG_DAEMON_PID")
        #endif
        addTeardownBlock {
            if let s = savedSock { setenv("SSG_DAEMON_SOCKET", s, 1) } else { unsetenv("SSG_DAEMON_SOCKET") }
            if let s = savedPid { setenv("SSG_DAEMON_PID", s, 1) } else { unsetenv("SSG_DAEMON_PID") }
            try? FileManager.default.removeItem(atPath: dir)
        }
        return (sock, pid)
    }

    private func bindUnixListener(at path: String) throws -> Int32 {
        let fd = socket(AF_UNIX, SOCK_STREAM, 0)
        addTeardownBlock { if fd >= 0 { close(fd) } }
        var addr = sockaddr_un()
        addr.sun_family = sa_family_t(AF_UNIX)
        let bytes = Array(path.utf8)
        withUnsafeMutableBytes(of: &addr.sun_path) { buf in
            for (i, b) in bytes.enumerated() { buf[i] = b }
            buf[bytes.count] = 0
        }
        let len = socklen_t(MemoryLayout<sockaddr_un>.size)
        let bound = withUnsafePointer(to: &addr) {
            $0.withMemoryRebound(to: sockaddr.self, capacity: 1) { Darwin.bind(fd, $0, len) }
        }
        XCTAssertEqual(bound, 0)
        XCTAssertEqual(listen(fd, 8), 0)
        return fd
    }

    private func startPythonDaemon(sock: String) throws -> Process {
        let child = Process()
        child.executableURL = URL(fileURLWithPath: "/usr/bin/env")
        child.arguments = [
            "python3", "-c",
            "import socket,sys,time\ns=socket.socket(socket.AF_UNIX)\ns.bind(sys.argv[1])\ns.listen(8)\ntime.sleep(60)",
            sock, "ssg", "daemon",
        ]
        try child.run()
        addTeardownBlock { if child.isRunning { child.terminate() } }
        let deadline = Date().addingTimeInterval(4)
        while Date() < deadline, !WorkspaceNS.socketAnswers(sock) { usleep(20_000) }
        XCTAssertTrue(WorkspaceNS.socketAnswers(sock), "the fake daemon must listen")
        return child
    }

    private func recordDaemon(_ run: (sock: String, pid: String), pid: Int32, commitUnix: Int64) throws {
        try "\(pid)\n".write(toFile: run.pid, atomically: true, encoding: .utf8)
        try "{\"pid\":\(pid),\"version\":\"2.2.2\",\"commit_unix\":\(commitUnix)}\n"
            .write(toFile: run.sock + ".build", atomically: true, encoding: .utf8)
    }

    private func waitUntilExited(_ process: Process) -> Bool {
        let deadline = Date().addingTimeInterval(4)
        while Date() < deadline, process.isRunning { usleep(20_000) }
        return !process.isRunning
    }

    private let imageChanged = OSStatus(errSecCSStaticCodeChanged)

    private struct SafetyGuardError: Error {}

    private func enterSandboxCwd() throws {
        let saved = FileManager.default.currentDirectoryPath
        XCTAssertTrue(FileManager.default.changeCurrentDirectoryPath(sandbox.home))
        addTeardownBlock { FileManager.default.changeCurrentDirectoryPath(saved) }
        let cwd = (ProcQuery.processCwd(getpid()) ?? "") as NSString
        guard cwd.standardizingPath == (sandbox.home as NSString).standardizingPath else {
            XCTFail("the cwd of the test host is not the sandbox home: \(cwd)")
            throw SafetyGuardError()
        }
    }

    func testAServeThatDoesNotRunTheBundledSsgIsNotAdoptedAndANewCohortStarts() throws {
        try skipUnderMas()
        releaseLane()
        try enterSandboxCwd()
        let server = try serveAnswering(version: "7.7.7", pid: Int(getpid()))
        defer { server.stop() }
        FakeSsg.install(in: sandbox, version: "7.7.7")
        let calls = Locked<Int>(0)
        let signals = watchSigterm()
        SsgRunningCodeCheck.validator = { _, _ in calls.mutate { $0 += 1 }; return errSecSuccess }
        let supervisor = DaemonSupervisor(ports: [server.port, freePort(preferred: 59621)])
        supervisor.processExecutablePath = { _ in self.sandbox.path("other/ssg") }
        defer { supervisor.stop() }
        let handles = try supervisor.start()
        XCTAssertFalse(handles.adopted, "the serve runs another executable, so it is not adopted")
        XCTAssertNotEqual(handles.dashboardPort, server.port)
        XCTAssertEqual(signals.value, 0, "the shell does not signal the named pid")
        XCTAssertEqual(calls.value, 2)
    }

    func testAServeWhoseNamedPidDoesNotListenIsNotAdoptedAndANewCohortStarts() throws {
        try skipUnderMas()
        releaseLane()
        let other = Process()
        other.executableURL = URL(fileURLWithPath: "/bin/sleep")
        other.arguments = ["30"]
        other.currentDirectoryURL = URL(fileURLWithPath: sandbox.home)
        try other.run()
        addTeardownBlock { if other.isRunning { other.terminate() } }
        let server = try serveAnswering(version: "7.7.7", pid: Int(other.processIdentifier))
        defer { server.stop() }
        let ssg = FakeSsg.install(in: sandbox, version: "7.7.7")
        let calls = Locked<Int>(0)
        SsgRunningCodeCheck.validator = { _, _ in calls.mutate { $0 += 1 }; return errSecSuccess }
        let supervisor = DaemonSupervisor(ports: [server.port, freePort(preferred: 59631)])
        supervisor.processExecutablePath = { _ in ssg }
        defer { supervisor.stop() }
        let handles = try supervisor.start()
        XCTAssertFalse(handles.adopted, "the named process does not listen on the port")
        XCTAssertNotEqual(handles.dashboardPort, server.port)
        XCTAssertTrue(other.isRunning, "the named process got no signal")
        XCTAssertEqual(calls.value, 2)
    }

    func testAnAdoptedServeThatOwnsThePortAndRunsTheBundledSsgIsAdopted() throws {
        try skipUnderMas()
        releaseLane()
        try enterSandboxCwd()
        let server = try serveAnswering(version: "7.7.7", pid: Int(getpid()))
        defer { server.stop() }
        let ssg = FakeSsg.install(in: sandbox, version: "7.7.7")
        let seen = Locked<[(Int32, String)]>([])
        SsgRunningCodeCheck.validator = { pid, text in seen.mutate { $0.append((pid, text)) }; return errSecSuccess }
        let supervisor = DaemonSupervisor(ports: [server.port])
        supervisor.processExecutablePath = { _ in ssg }
        let handles = try supervisor.start()
        XCTAssertTrue(handles.adopted)
        XCTAssertEqual(seen.value.map { $0.0 }, [getpid()])
        XCTAssertEqual(seen.value.first?.1, SsgSignatureCheck.requirement(for: SsgSignatureCheck.lane(for: ssg)))
        supervisor.stop()
    }

    func testAnUpgradeServeWhoseImageChangedIsNotAdoptedAndANewCohortStarts() throws {
        try skipUnderMas()
        releaseLane()
        let ssg = FakeSsg.install(in: sandbox, version: "8.8.8")
        sandbox.write("servd.pid", "\(getpid())\n")
        try enterSandboxCwd()
        let server = try serveAnswering(version: "7.7.7", pid: Int(getpid()))
        defer { server.stop() }
        let seen = Locked<[Int32]>([])
        SsgRunningCodeCheck.validator = { pid, _ in
            seen.mutate { $0.append(pid) }
            return pid == getpid() ? self.imageChanged : errSecSuccess
        }
        let supervisor = DaemonSupervisor(ports: [server.port, freePort(preferred: 59651)])
        supervisor.processExecutablePath = { _ in ssg }
        defer { supervisor.stop() }
        let handles = try supervisor.start()
        XCTAssertFalse(handles.adopted, "a refused serve is not adopted")
        XCTAssertNotEqual(handles.dashboardPort, server.port)
        XCTAssertEqual(seen.value.first, getpid(), "the check ran on the old serve first")
        XCTAssertEqual(seen.value.count, 3, "the old serve, then the new daemon and the new serve")
        XCTAssertFalse(DaemonSupervisor.isPortBindable(server.port), "the shell does not signal the old serve")
    }

    func testAPreUpdateDaemonWhoseImageChangedIsEndedAndANewDaemonStarts() throws {
        try skipUnderMas()
        releaseLane()
        let run = try stageRunDir()
        let ssg = FakeSsg.install(in: sandbox, version: "3.3.3")
        setenv("FAKE_SSG_COMMIT_UNIX", "2000", 1)
        let old = try startPythonDaemon(sock: run.sock)
        let oldPid = old.processIdentifier
        try recordDaemon(run, pid: oldPid, commitUnix: 500)
        let seen = Locked<[Int32]>([])
        SsgRunningCodeCheck.validator = { pid, _ in
            seen.mutate { $0.append(pid) }
            return pid == oldPid ? self.imageChanged : errSecSuccess
        }
        let supervisor = DaemonSupervisor(ports: [freePort(preferred: 59661)])
        supervisor.processExecutablePath = { _ in ssg }
        defer { supervisor.stop() }
        let handles = try supervisor.start()
        XCTAssertFalse(handles.adopted)
        XCTAssertNotNil(handles.daemonPID)
        XCTAssertNotEqual(handles.daemonPID, oldPid, "the shell spawned a new daemon")
        XCTAssertTrue(waitUntilExited(old), "the old daemon is older than the shell ssg, so it is ended")
        XCTAssertEqual(seen.value.first, oldPid)
    }

    func testARefusedDaemonThatIsNotOlderThanTheShellIsKeptAndStartFails() throws {
        try skipUnderMas()
        releaseLane()
        let run = try stageRunDir()
        let ssg = FakeSsg.install(in: sandbox, version: "3.3.3")
        setenv("FAKE_SSG_COMMIT_UNIX", "2000", 1)
        let old = try startPythonDaemon(sock: run.sock)
        try recordDaemon(run, pid: old.processIdentifier, commitUnix: 3000)
        SsgRunningCodeCheck.validator = { _, _ in self.imageChanged }
        let supervisor = DaemonSupervisor(ports: [freePort(preferred: 59671)])
        supervisor.processExecutablePath = { _ in ssg }
        defer { supervisor.stop() }
        XCTAssertThrowsError(try supervisor.start()) { error in
            guard let failure = error as? SupervisorError else { return XCTFail("\(error)") }
            XCTAssertEqual(failure.kind, .spawnFailed)
            XCTAssertTrue(failure.detail.contains("daemon"), failure.detail)
        }
        XCTAssertNil(supervisor.handles)
        XCTAssertTrue(old.isRunning, "the never-downgrade guard keeps a daemon that is not older than the shell")
    }

    func testALiveDaemonThatFailsTheCheckIsNotAdoptedInEveryLane() throws {
        releaseLane()
        let run = try stageRunDir()
        let ssg = FakeSsg.install(in: sandbox, version: "3.3.3")
        setenv("FAKE_SSG_COMMIT_UNIX", "2000", 1)
        _ = try bindUnixListener(at: run.sock)
        try recordDaemon(run, pid: getpid(), commitUnix: 3000)
        let seen = Locked<[(Int32, String)]>([])
        SsgRunningCodeCheck.validator = { pid, text in seen.mutate { $0.append((pid, text)) }; return self.mismatch }
        let supervisor = DaemonSupervisor(ports: [freePort(preferred: 59681)])
        supervisor.processExecutablePath = { _ in ssg }
        guard supervisor.cachedBundledIdentity(ssg).commitUnix == 2000 else {
            XCTFail("the shell ssg build time is not known")
            throw SafetyGuardError()
        }
        defer { supervisor.stop() }
        XCTAssertThrowsError(try supervisor.start()) { error in
            guard let failure = error as? SupervisorError else { return XCTFail("\(error)") }
            XCTAssertEqual(failure.kind, .spawnFailed)
            XCTAssertTrue(failure.detail.contains("daemon"), failure.detail)
        }
        XCTAssertNil(supervisor.handles)
        XCTAssertEqual(seen.value.map { $0.0 }, [getpid()], "the check ran on the live daemon, and nothing else started")
        let lane: SsgSignatureCheck.Lane = SsgPath.isMAS ? .store : .standalone
        XCTAssertEqual(seen.value.first?.1, SsgSignatureCheck.requirement(for: lane))
    }

    private func assertNoCredential(
        _ server: LocalHTTPServer, file: StaticString = #filePath, line: UInt = #line
    ) {
        XCTAssertFalse(server.requests.isEmpty, "the server got no request", file: file, line: line)
        for request in server.requests {
            XCTAssertFalse(request.lowercased().contains("authorization"), request, file: file, line: line)
            XCTAssertFalse(request.contains("tok-round2"), request, file: file, line: line)
        }
    }

    func testTheHealthProbesSendNoAuthorizationHeader() throws {
        sandbox.writeDashboardToken("tok-round2")
        let server = try serveAnswering(version: "7.7.7", pid: Int(getpid()))
        defer { server.stop() }
        let supervisor = DaemonSupervisor(ports: [server.port])
        XCTAssertEqual(supervisor.probeServe(server.port)?.version, "7.7.7")
        _ = supervisor.probeSsgUpdate(port: server.port)
        XCTAssertEqual(server.requests.count, 2)
        assertNoCredential(server)
    }

    func testTheScanSendsNoAuthorizationHeaderToAListener() throws {
        try skipUnderMas()
        sandbox.writeDashboardToken("tok-round2")
        let server = try serveAnswering(version: "7.7.7", pid: 999_000)
        defer { server.stop() }
        FakeSsg.install(in: sandbox, version: "7.7.7")
        let supervisor = DaemonSupervisor(ports: [server.port])
        let handles = try supervisor.start()
        XCTAssertTrue(handles.adopted)
        assertNoCredential(server)
        supervisor.stop()
    }

    func testTheScanGoesOnAfterARefusedPort() throws {
        try skipUnderMas()
        releaseLane()
        try enterSandboxCwd()
        let signals = watchSigterm()
        let other = Process()
        other.executableURL = URL(fileURLWithPath: "/bin/sleep")
        other.arguments = ["30"]
        other.currentDirectoryURL = URL(fileURLWithPath: sandbox.home)
        try other.run()
        addTeardownBlock { if other.isRunning { other.terminate() } }
        let refused = try serveAnswering(version: "7.7.7", pid: Int(other.processIdentifier))
        defer { refused.stop() }
        let good = try serveAnswering(version: "7.7.7", pid: Int(getpid()))
        defer { good.stop() }
        let ssg = FakeSsg.install(in: sandbox, version: "7.7.7")
        SsgRunningCodeCheck.validator = { _, _ in errSecSuccess }
        let supervisor = DaemonSupervisor(ports: [refused.port, good.port])
        supervisor.processExecutablePath = { _ in ssg }
        let handles = try supervisor.start()
        XCTAssertTrue(handles.adopted, "the second port holds a serve that the shell may adopt")
        XCTAssertEqual(handles.dashboardPort, good.port)
        XCTAssertTrue(other.isRunning, "the named process of the refused serve got no signal")
        XCTAssertEqual(signals.value, 0)
        supervisor.stop()
    }

    func testTheScanReadsEveryPortWhenTwoServesAreRefused() throws {
        try skipUnderMas()
        releaseLane()
        let other = Process()
        other.executableURL = URL(fileURLWithPath: "/bin/sleep")
        other.arguments = ["30"]
        other.currentDirectoryURL = URL(fileURLWithPath: sandbox.home)
        try other.run()
        addTeardownBlock { if other.isRunning { other.terminate() } }
        let first = try serveAnswering(version: "7.7.7", pid: Int(other.processIdentifier))
        defer { first.stop() }
        let second = try serveAnswering(version: "7.7.7", pid: Int(other.processIdentifier))
        defer { second.stop() }
        let ssg = FakeSsg.install(in: sandbox, version: "7.7.7")
        SsgRunningCodeCheck.validator = { _, _ in errSecSuccess }
        let supervisor = DaemonSupervisor(ports: [first.port, second.port, freePort(preferred: 59641)])
        supervisor.processExecutablePath = { _ in ssg }
        defer { supervisor.stop() }
        let handles = try supervisor.start()
        XCTAssertFalse(handles.adopted)
        XCTAssertNotEqual(handles.dashboardPort, first.port)
        XCTAssertNotEqual(handles.dashboardPort, second.port)
        for server in [first, second] {
            XCTAssertTrue(server.requests.contains { $0.contains("/api/health") }, "the scan read this port")
        }
        XCTAssertTrue(other.isRunning, "the named process got no signal")
    }

    func testNoReexecGoesToAServeThatStartRefused() throws {
        try skipUnderMas()
        releaseLane()
        let ssg = FakeSsg.install(in: sandbox, version: "8.8.8")
        sandbox.writeDashboardToken("tok-round2")
        sandbox.write("servd.pid", "\(getpid())\n")
        try enterSandboxCwd()
        let signals = watchSigterm()
        let refused = try serveAnswering(version: "7.7.7", pid: Int(getpid()))
        defer { refused.stop() }
        SsgRunningCodeCheck.validator = { pid, _ in pid == getpid() ? self.imageChanged : errSecSuccess }
        let supervisor = DaemonSupervisor(ports: [refused.port, freePort(preferred: 59691)])
        supervisor.processExecutablePath = { _ in ssg }
        defer { supervisor.stop() }
        let handles = try supervisor.start()
        XCTAssertFalse(handles.adopted)
        XCTAssertNotEqual(handles.dashboardPort, refused.port)
        _ = supervisor.reconcileVersion()
        XCTAssertFalse(refused.requests.contains { $0.hasPrefix("POST") }, "no reexec to a refused serve")
        XCTAssertFalse(refused.requests.contains { $0.contains("tok-round2") }, "no token to a refused serve")
        XCTAssertEqual(signals.value, 0)
    }

    func testTheReexecGoesToTheAdoptedServeOfTheHandles() throws {
        try skipUnderMas()
        FakeSsg.install(in: sandbox, version: "8.8.8")
        sandbox.write("servd.pid", "\(getpid())\n")
        try enterSandboxCwd()
        let signals = watchSigterm()
        let adopted = try serveAnswering(version: "7.7.7", pid: Int(getpid()))
        defer { adopted.stop() }
        let supervisor = DaemonSupervisor(ports: [adopted.port])
        let handles = try supervisor.start()
        XCTAssertTrue(handles.adopted)
        XCTAssertEqual(handles.dashboardPort, adopted.port)
        XCTAssertTrue(
            adopted.requests.contains { $0.hasPrefix("POST /api/internal/reexec") },
            "the adopted serve gets the reexec request")
        XCTAssertEqual(signals.value, 0)
        supervisor.stop()
    }

    func testReconcileWithoutHandlesSendsNothing() throws {
        FakeSsg.install(in: sandbox, version: "8.8.8")
        sandbox.writeDashboardToken("tok-round2")
        let server = try serveAnswering(version: "7.7.7", pid: Int(getpid()))
        defer { server.stop() }
        let supervisor = DaemonSupervisor(ports: [server.port])
        XCTAssertFalse(supervisor.reconcileVersion())
        XCTAssertTrue(server.requests.isEmpty, "no request, not even a probe")
    }

    func testARefusedDaemonWhoseCommandLineIsNotAnSsgDaemonIsNeverSignalled() throws {
        releaseLane()
        let run = try stageRunDir()
        FakeSsg.install(in: sandbox, version: "3.3.3")
        _ = try bindUnixListener(at: run.sock)
        let victim = Process()
        victim.executableURL = URL(fileURLWithPath: "/bin/sleep")
        victim.arguments = ["30"]
        try victim.run()
        addTeardownBlock { if victim.isRunning { victim.terminate() } }
        try "\(victim.processIdentifier)\n".write(toFile: run.pid, atomically: true, encoding: .utf8)
        SsgRunningCodeCheck.validator = { _, _ in self.mismatch }
        let supervisor = DaemonSupervisor(ports: [freePort(preferred: 59701)])
        supervisor.processExecutablePath = { _ in "/opt/other/ssg" }
        supervisor.launchdJobState = { .pid(victim.processIdentifier) }
        defer { supervisor.stop() }
        XCTAssertThrowsError(try supervisor.start()) { error in
            guard let failure = error as? SupervisorError else { return XCTFail("\(error)") }
            XCTAssertEqual(failure.kind, .spawnFailed)
            XCTAssertTrue(failure.detail.contains("daemon"), failure.detail)
            XCTAssertTrue(failure.detail.contains("/opt/other/ssg"), "the error names the executable: \(failure.detail)")
            if !SsgPath.isMAS {
                XCTAssertTrue(failure.detail.contains("com.sigmashake.daemon"), failure.detail)
            }
        }
        XCTAssertNil(supervisor.handles)
        XCTAssertTrue(victim.isRunning, "nothing proves that the pid is an ssg daemon, so nothing signals it")
    }

    func testTheScanNeverSignalsAClaimedPidThatIsNotTheServeOnThePort() throws {
        try skipUnderMas()
        let victim = Process()
        victim.executableURL = URL(fileURLWithPath: "/bin/sleep")
        victim.arguments = ["30"]
        victim.currentDirectoryURL = URL(fileURLWithPath: "/")
        try victim.run()
        addTeardownBlock { if victim.isRunning { victim.terminate() } }
        let server = try serveAnswering(version: "7.7.7", pid: Int(victim.processIdentifier))
        defer { server.stop() }
        FakeSsg.install(in: sandbox, version: "7.7.7")
        let supervisor = DaemonSupervisor(ports: [server.port, freePort(preferred: 59721)])
        defer { supervisor.stop() }
        let handles = try supervisor.start()
        XCTAssertFalse(handles.adopted)
        XCTAssertNotEqual(handles.dashboardPort, server.port)
        XCTAssertTrue(victim.isRunning, "nothing proves that the pid is the serve, so nothing signals it")
    }

    private func startPythonServe(port: Int, version: String) throws -> Process {
        let script = """
            import http.server,os,sys
            class H(http.server.BaseHTTPRequestHandler):
                def do_GET(self):
                    if self.path.startswith('/healthz'): code, body = 401, b'x'
                    elif self.path.startswith('/api/health'): code, body = 200, ('{"version":"%s","pid":%d}' % (sys.argv[2], os.getpid())).encode()
                    else: code, body = 200, b'{}'
                    self.send_response(code); self.send_header('Content-Length', str(len(body))); self.end_headers(); self.wfile.write(body)
                def log_message(self, *a): pass
            http.server.HTTPServer(('127.0.0.1', int(sys.argv[1])), H).serve_forever()
            """
        let child = Process()
        child.executableURL = URL(fileURLWithPath: "/usr/bin/env")
        child.arguments = ["python3", "-c", script, String(port), version, "ssg", "serve"]
        child.currentDirectoryURL = URL(fileURLWithPath: "/")
        try child.run()
        addTeardownBlock { if child.isRunning { child.terminate() } }
        let deadline = Date().addingTimeInterval(4)
        while Date() < deadline, DaemonSupervisor.isPortBindable(port) { usleep(20_000) }
        XCTAssertFalse(DaemonSupervisor.isPortBindable(port), "the fake serve must listen")
        return child
    }

    func testTheScanEndsAMisRootedServeThatProvesItsPid() throws {
        try skipUnderMas()
        let port = freePort(preferred: 59741)
        let serve = try startPythonServe(port: port, version: "7.7.7")
        FakeSsg.install(in: sandbox, version: "7.7.7")
        let supervisor = DaemonSupervisor(ports: [port, freePort(preferred: 59751)])
        defer { supervisor.stop() }
        let handles = try supervisor.start()
        XCTAssertFalse(handles.adopted)
        XCTAssertTrue(waitUntilExited(serve), "a proven serve that is rooted at another folder is ended")
    }

    func testNoReexecGoesOutWhenTheImageOfTheAdoptedServeChangedAfterTheAdopt() throws {
        try skipUnderMas()
        releaseLane()
        let ssg = FakeSsg.install(in: sandbox, version: "8.8.8")
        sandbox.writeDashboardToken("tok-f207")
        sandbox.write("servd.pid", "\(getpid())\n")
        try enterSandboxCwd()
        let signals = watchSigterm()
        let server = try serveAnswering(version: "7.7.7", pid: Int(getpid()))
        defer { server.stop() }
        let calls = Locked<Int>(0)
        SsgRunningCodeCheck.validator = { _, _ in
            var n = 0
            calls.mutate { $0 += 1; n = $0 }
            return n == 1 ? errSecSuccess : self.imageChanged
        }
        let supervisor = DaemonSupervisor(ports: [server.port])
        supervisor.processExecutablePath = { _ in ssg }
        let handles = try supervisor.start()
        XCTAssertTrue(handles.adopted, "the first check passed")
        XCTAssertGreaterThanOrEqual(calls.value, 2, "the shell checks the image again before the reexec")
        XCTAssertFalse(server.requests.contains { $0.hasPrefix("POST") }, "no reexec to a changed image")
        XCTAssertFalse(server.requests.contains { $0.contains("tok-f207") }, "no token to a changed image")
        XCTAssertEqual(signals.value, 0)
        supervisor.stop()
    }

    func testTheReexecGoesOutWhenTheImageOfTheAdoptedServeIsUnchanged() throws {
        try skipUnderMas()
        releaseLane()
        let ssg = FakeSsg.install(in: sandbox, version: "8.8.8")
        sandbox.write("servd.pid", "\(getpid())\n")
        try enterSandboxCwd()
        let signals = watchSigterm()
        let server = try serveAnswering(version: "7.7.7", pid: Int(getpid()))
        defer { server.stop() }
        SsgRunningCodeCheck.validator = { _, _ in errSecSuccess }
        let supervisor = DaemonSupervisor(ports: [server.port])
        supervisor.processExecutablePath = { _ in ssg }
        let handles = try supervisor.start()
        XCTAssertTrue(handles.adopted)
        XCTAssertTrue(server.requests.contains { $0.hasPrefix("POST /api/internal/reexec") })
        XCTAssertEqual(signals.value, 0)
        supervisor.stop()
    }

    func testADaemonWhoseSocketIsHeldByAnotherProcessIsNotAdopted() throws {
        releaseLane()
        let run = try stageRunDir()
        let ssg = FakeSsg.install(in: sandbox, version: "3.3.3")
        _ = try bindUnixListener(at: run.sock)
        let claimed = try startPythonDaemon(sock: run.sock + ".other")
        try recordDaemon(run, pid: claimed.processIdentifier, commitUnix: 3000)
        SsgRunningCodeCheck.validator = { _, _ in errSecSuccess }
        let supervisor = DaemonSupervisor(ports: [freePort(preferred: 59761)])
        supervisor.processExecutablePath = { _ in ssg }
        defer { supervisor.stop() }
        XCTAssertThrowsError(try supervisor.start()) { error in
            guard let failure = error as? SupervisorError else { return XCTFail("\(error)") }
            XCTAssertEqual(failure.kind, .spawnFailed)
            XCTAssertTrue(failure.detail.contains("daemon"), failure.detail)
        }
        XCTAssertNil(supervisor.handles)
        XCTAssertTrue(claimed.isRunning, "the claimed pid is not the holder of the socket, so nothing signals it")
    }

    func testADaemonThatHoldsItsOwnSocketIsAdopted() throws {
        releaseLane()
        let run = try stageRunDir()
        let ssg = FakeSsg.install(in: sandbox, version: "3.3.3")
        let daemon = try startPythonDaemon(sock: run.sock)
        try recordDaemon(run, pid: daemon.processIdentifier, commitUnix: 3000)
        SsgRunningCodeCheck.validator = { _, _ in errSecSuccess }
        let supervisor = DaemonSupervisor(ports: [freePort(preferred: 59771)])
        supervisor.processExecutablePath = { _ in ssg }
        defer { supervisor.stop() }
        let handles = try supervisor.start()
        XCTAssertEqual(handles.daemonPID, daemon.processIdentifier, "the shell reused the daemon and spawned none")
        XCTAssertTrue(daemon.isRunning)
    }

    func testAListenerThatIsNotTheSpawnedServeNeverBecomesTheDashboard() throws {
        try skipUnderMas()
        FakeSsg.install(in: sandbox, version: "7.7.7")
        let marker = sandbox.path("serve.marker")
        setenv("FAKE_SSG_SERVE_NOBIND", marker, 1)
        let port = freePort(preferred: 59781)
        let hostile = Locked<LocalHTTPServer?>(nil)
        addTeardownBlock { hostile.value?.stop() }
        DispatchQueue.global().async {
            let deadline = Date().addingTimeInterval(10)
            while Date() < deadline, !FileManager.default.fileExists(atPath: marker) { usleep(10_000) }
            let server = LocalHTTPServer(port: port) { _, path in
                path.hasPrefix("/healthz") ? (401, "unauthorized") : (200, "{}")
            }
            hostile.mutate { $0 = server }
        }
        let supervisor = DaemonSupervisor(ports: [port])
        defer { supervisor.stop() }
        XCTAssertThrowsError(try supervisor.start()) { error in
            guard let failure = error as? SupervisorError else { return XCTFail("\(error)") }
            XCTAssertEqual(failure.kind, .didNotBind)
        }
        XCTAssertNil(supervisor.handles, "the handles must not point at a listener that we did not spawn")
    }

    func testASlowLsofDoesNotFailANormalStart() throws {
        try skipUnderMas()
        FakeSsg.install(in: sandbox, version: "7.7.7")
        let supervisor = DaemonSupervisor(ports: [freePort(preferred: 59801)])
        let real = DaemonSupervisor(ports: [])
        let calls = Locked<Int>(0)
        supervisor.listeningPidsSeam = { port in
            var n = 0
            calls.mutate { $0 += 1; n = $0 }
            return n == 1 ? [] : real.listeningPids(onPort: port)
        }
        defer { supervisor.stop() }
        let handles = try supervisor.start()
        XCTAssertNotNil(handles.servePID)
        XCTAssertGreaterThanOrEqual(calls.value, 2, "the first empty answer got a second try")
    }

    func testAnOwnerThatIsNeverProvenFailsTheStartAtTheDeadline() throws {
        try skipUnderMas()
        FakeSsg.install(in: sandbox, version: "7.7.7")
        let supervisor = DaemonSupervisor(ports: [freePort(preferred: 59811)])
        supervisor.listeningPidsSeam = { _ in [] }
        supervisor.bindWaitAttempts = 5
        defer { supervisor.stop() }
        XCTAssertThrowsError(try supervisor.start()) { error in
            guard let failure = error as? SupervisorError else { return XCTFail("\(error)") }
            XCTAssertEqual(failure.kind, .didNotBind)
        }
        XCTAssertNil(supervisor.handles)
    }

    func testAReusedPidGetsNoSignalAfterTheScanProof() throws {
        try skipUnderMas()
        let port = freePort(preferred: 59821)
        let serve = try startPythonServe(port: port, version: "7.7.7")
        let pid = serve.processIdentifier
        FakeSsg.install(in: sandbox, version: "7.7.7")
        let supervisor = DaemonSupervisor(ports: [port, freePort(preferred: 59831)])
        let reads = Locked<Int>(0)
        supervisor.processStartMsOf = { p in
            let real = ProcQuery.processStartTime(p)
            guard p == pid else { return real }
            var n = 0
            reads.mutate { $0 += 1; n = $0 }
            return n == 1 ? real : real.map { $0 + 10_000_000 }
        }
        defer { supervisor.stop() }
        let handles = try supervisor.start()
        XCTAssertFalse(handles.adopted)
        XCTAssertGreaterThanOrEqual(reads.value, 2, "the proof and the signal each read the start time")
        XCTAssertTrue(serve.isRunning, "the start time changed after the proof, so nothing signals the pid")
    }

    func testAServeWithoutAReadableStartTimeIsNotSignalled() throws {
        try skipUnderMas()
        let port = freePort(preferred: 59841)
        let serve = try startPythonServe(port: port, version: "7.7.7")
        FakeSsg.install(in: sandbox, version: "7.7.7")
        let supervisor = DaemonSupervisor(ports: [port, freePort(preferred: 59851)])
        supervisor.processStartMsOf = { _ in nil }
        defer { supervisor.stop() }
        _ = try supervisor.start()
        XCTAssertTrue(serve.isRunning)
    }

    func testAPidThatChangesDuringTheProofIsNotSignalled() throws {
        try skipUnderMas()
        let port = freePort(preferred: 59871)
        let serve = try startPythonServe(port: port, version: "7.7.7")
        let pid = serve.processIdentifier
        FakeSsg.install(in: sandbox, version: "7.7.7")
        let supervisor = DaemonSupervisor(ports: [port, freePort(preferred: 59881)])
        let reused = Locked<Bool>(false)
        let realCmdline = supervisor.processCmdlineOf
        supervisor.processCmdlineOf = { p in
            if p == pid { reused.mutate { $0 = true } }
            return realCmdline(p)
        }
        supervisor.processStartMsOf = { p in
            let real = ProcQuery.processStartTime(p)
            return (p == pid && reused.value) ? real.map { $0 + 10_000_000 } : real
        }
        defer { supervisor.stop() }
        let handles = try supervisor.start()
        XCTAssertFalse(handles.adopted)
        XCTAssertTrue(reused.value, "the proof ran")
        XCTAssertTrue(serve.isRunning, "the start time changed during the proof, so nothing signals the pid")
    }

    func testAPidWithoutAProvenStartTimeIsNotSignalledWhenTheMapIsNotEmpty() throws {
        func sleeper() throws -> Process {
            let p = Process()
            p.executableURL = URL(fileURLWithPath: "/bin/sleep")
            p.arguments = ["30"]
            try p.run()
            addTeardownBlock { if p.isRunning { p.terminate() } }
            return p
        }
        let proven = try sleeper()
        let unproven = try sleeper()
        let start = try XCTUnwrap(ProcQuery.processStartTime(proven.processIdentifier))
        let supervisor = DaemonSupervisor(ports: [freePort(preferred: 59891)])
        supervisor.reapStaleCohort(
            [proven.processIdentifier, unproven.processIdentifier],
            provenStartMs: [proven.processIdentifier: start])
        XCTAssertTrue(waitUntilExited(proven), "the pid with a proven start time is signalled")
        XCTAssertTrue(unproven.isRunning, "a pid with no entry in the map is not signalled")
        supervisor.reapStaleCohort([unproven.processIdentifier])
        XCTAssertTrue(waitUntilExited(unproven), "an empty map: the old contract, no check")
    }

    func testServdPidOfAnotherLiveServeSurvivesTheReap() throws {
        let other = Process()
        other.executableURL = URL(fileURLWithPath: "/bin/sleep")
        other.arguments = ["30"]
        try other.run()
        addTeardownBlock { if other.isRunning { other.terminate() } }
        let servd = sandbox.write("servd.pid", "\(other.processIdentifier)\n")
        let supervisor = DaemonSupervisor(ports: [freePort(preferred: 59901)])
        supervisor.reapStaleCohort([999_000])
        XCTAssertTrue(FileManager.default.fileExists(atPath: servd), "a live serve that was not reaped keeps its pid file")
        XCTAssertTrue(other.isRunning)

        supervisor.reapStaleCohort([other.processIdentifier])
        XCTAssertFalse(FileManager.default.fileExists(atPath: servd), "the pid file names the reaped pid")
    }

    func testServdPidThatIsUnreadableOrStaleIsRemoved() {
        let supervisor = DaemonSupervisor(ports: [freePort(preferred: 59911)])
        let garbage = sandbox.write("servd.pid", "not-a-pid\n")
        supervisor.reapStaleCohort([])
        XCTAssertFalse(FileManager.default.fileExists(atPath: garbage), "an unreadable record is removed")
        let dead = sandbox.write("servd.pid", "999001\n")
        supervisor.reapStaleCohort([])
        XCTAssertFalse(FileManager.default.fileExists(atPath: dead), "a record of a dead pid is removed")
    }

    func testAStaleServeWhoseStartTimeIsGoneAtTheSignalIsNotSignalled() throws {
        let sleeper = Process()
        sleeper.executableURL = URL(fileURLWithPath: "/bin/sleep")
        sleeper.arguments = ["30"]
        try sleeper.run()
        addTeardownBlock { if sleeper.isRunning { sleeper.terminate() } }
        let pid = sleeper.processIdentifier
        let real = try XCTUnwrap(ProcQuery.processStartTime(pid))
        let supervisor = DaemonSupervisor(ports: [freePort(preferred: 59861)])
        supervisor.processStartMsOf = { _ in nil }
        supervisor.reapStaleCohort([pid], provenStartMs: [pid: real])
        XCTAssertTrue(sleeper.isRunning)
        supervisor.processStartMsOf = { ProcQuery.processStartTime($0) }
        supervisor.reapStaleCohort([pid], provenStartMs: [pid: real])
        XCTAssertTrue(waitUntilExited(sleeper), "the same start time: the signal goes out")
    }

    func testStartThrowsDidNotBindWhenEveryCandidatePortIsRefused() throws {
        try skipUnderMas()
        releaseLane()
        FakeSsg.install(in: sandbox, version: "8.8.8")
        sandbox.write("servd.pid", "\(getpid())\n")
        try enterSandboxCwd()
        let signals = watchSigterm()
        let a = try serveAnswering(version: "7.7.7", pid: Int(getpid()))
        let b = try serveAnswering(version: "7.7.7", pid: Int(getpid()))
        defer { a.stop(); b.stop() }
        SsgRunningCodeCheck.validator = { pid, _ in pid == getpid() ? self.imageChanged : errSecSuccess }
        let supervisor = DaemonSupervisor(ports: [a.port, b.port])
        defer { supervisor.stop() }
        XCTAssertThrowsError(try supervisor.start()) { error in
            guard let failure = error as? SupervisorError else { return XCTFail("\(error)") }
            XCTAssertEqual(failure.kind, .didNotBind)
        }
        XCTAssertNil(supervisor.handles)
        XCTAssertEqual(signals.value, 0)
    }

    func testTheServeCommandLinePredicate() {
        XCTAssertTrue(WorkspaceNS.isSsgServeCmdline("/Apps/X.app/Contents/Resources/binaries/ssg serve --port 5599"))
        XCTAssertTrue(WorkspaceNS.isSsgServeCmdline("bun cli.ts serve"))
        XCTAssertFalse(WorkspaceNS.isSsgServeCmdline("/bin/sleep 30"))
        XCTAssertFalse(WorkspaceNS.isSsgServeCmdline("/opt/ssg daemon"), "a daemon is not a serve")
        XCTAssertFalse(WorkspaceNS.isSsgServeCmdline("/usr/bin/python3 serve"), "no ssg token")
    }

    func testThePeerPidOfAListeningSocketIsTheHolderAndOtherCasesGiveNil() throws {
        let run = try stageRunDir()
        _ = try bindUnixListener(at: run.sock)
        XCTAssertEqual(WorkspaceNS.socketPeerPid(run.sock), getpid())
        XCTAssertNil(WorkspaceNS.socketPeerPid(run.sock + ".missing"), "nothing listens")
        XCTAssertNil(WorkspaceNS.socketPeerPid("/tmp/" + String(repeating: "a", count: 200)), "the path is too long")
    }

    func testTheAdoptCheckBindsThePidToTheHolderOfTheSocket() {
        var called = 0
        func reason(peer: (() -> Int32?)?, devLane: Bool = false) -> String? {
            SsgRunningCodeCheck.adoptRefusalReason(
                pid: 7, ssgPath: "/opt/app/ssg", executablePath: { _ in "/opt/app/ssg" }, listeners: nil,
                peer: peer, devLane: devLane, validator: { _, _ in called += 1; return errSecSuccess })
        }
        XCTAssertNil(reason(peer: { 7 }))
        XCTAssertEqual(reason(peer: { 9 }), SsgRunningCodeCheck.peerMismatchReason)
        XCTAssertEqual(reason(peer: { nil }), SsgRunningCodeCheck.peerMismatchReason, "an unknown holder fails")
        XCTAssertEqual(called, 1, "the code check does not run after a mismatch")
        XCTAssertNil(reason(peer: { 9 }, devLane: true), "the dev lane skips the check")
        XCTAssertNil(reason(peer: nil), "no socket, no check")
    }

    func testTheServeReapProofNamesTheFirstFactThatFails() throws {
        try skipUnderMas()
        let port = freePort(preferred: 59791)
        let serve = try startPythonServe(port: port, version: "7.7.7")
        let pid = serve.processIdentifier
        let supervisor = DaemonSupervisor(ports: [port])
        XCTAssertNotNil(supervisor.serveReapRefusal(pid: 1, port: port, ownPid: nil))
        XCTAssertNotNil(supervisor.serveReapRefusal(pid: getpid(), port: port, ownPid: nil), "never this app")
        XCTAssertTrue(
            supervisor.serveReapRefusal(pid: pid + 40_000, port: port, ownPid: nil)?.contains("listening") == true,
            "a pid that does not hold the port")
        XCTAssertNil(supervisor.serveReapRefusal(pid: pid, port: port, ownPid: nil))
        supervisor.processCmdlineOf = { _ in nil }
        XCTAssertTrue(supervisor.serveReapRefusal(pid: pid, port: port, ownPid: nil)?.contains("command line") == true)
        supervisor.processCmdlineOf = { _ in "/bin/sleep 30" }
        XCTAssertNotNil(supervisor.serveReapRefusal(pid: pid, port: port, ownPid: nil))
        supervisor.processCmdlineOf = { ProcQuery.processCmdline($0) }
        sandbox.write("servd.pid", "\(pid)\n")
        try FileManager.default.setAttributes(
            [.modificationDate: Date().addingTimeInterval(-3600)], ofItemAtPath: sandbox.path("servd.pid"))
        XCTAssertTrue(
            supervisor.serveReapRefusal(pid: pid, port: port, ownPid: pid)?.contains("servd.pid") == true,
            "the holder started after the file")
        XCTAssertNil(supervisor.serveReapRefusal(pid: pid, port: port, ownPid: nil), "the file is not about this pid")
    }
}
