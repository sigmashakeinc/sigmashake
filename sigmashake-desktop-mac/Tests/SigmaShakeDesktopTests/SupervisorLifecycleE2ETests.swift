import Darwin
import Foundation
import XCTest

@testable import SigmaShakeDesktop

@MainActor
final class SupervisorLifecycleE2ETests: SSDTestCase {

    private var supervisors: [DaemonSupervisor] = []
    private var servers: [LocalHTTPServer] = []

    override func tearDown() {
        for sup in supervisors { sup.stop() }
        supervisors.removeAll()
        for srv in servers { srv.stop() }
        servers.removeAll()
        super.tearDown()
    }

    private func waitUntil(_ timeout: TimeInterval = 15, _ cond: @MainActor () -> Bool) async -> Bool {
        let deadline = Date().addingTimeInterval(timeout)
        while Date() < deadline {
            if cond() { return true }
            try? await Task.sleep(nanoseconds: 50_000_000)
        }
        return cond()
    }

    private func freeHighPort() -> Int {
        for _ in 0..<50 {
            let fd = socket(AF_INET, SOCK_STREAM, 0)
            guard fd >= 0 else { break }
            var addr = sockaddr_in()
            addr.sin_family = sa_family_t(AF_INET)
            addr.sin_port = 0
            addr.sin_addr.s_addr = inet_addr("127.0.0.1")
            let bound = withUnsafePointer(to: &addr) { ptr -> Bool in
                ptr.withMemoryRebound(to: sockaddr.self, capacity: 1) { sa in
                    Darwin.bind(fd, sa, socklen_t(MemoryLayout<sockaddr_in>.size)) == 0
                }
            }
            var len = socklen_t(MemoryLayout<sockaddr_in>.size)
            let named = withUnsafeMutablePointer(to: &addr) { ptr -> Bool in
                ptr.withMemoryRebound(to: sockaddr.self, capacity: 1) { sa in
                    getsockname(fd, sa, &len) == 0
                }
            }
            close(fd)
            guard bound, named else { continue }
            let port = Int(UInt16(bigEndian: addr.sin_port))
            if port >= 49152, DaemonSupervisor.isPortBindable(port) { return port }
        }
        return 59410
    }

    private func httpStatus(_ url: String, timeoutMs: Int = 1500) -> Int? {
        guard let u = URL(string: url) else { return nil }
        var req = URLRequest(url: u)
        req.httpMethod = "GET"
        req.timeoutInterval = Double(timeoutMs) / 1000.0
        let sem = DispatchSemaphore(value: 0)
        var status: Int?
        let task = URLSession.shared.dataTask(with: req) { _, response, _ in
            status = (response as? HTTPURLResponse)?.statusCode
            sem.signal()
        }
        task.resume()
        _ = sem.wait(timeout: .now() + Double(timeoutMs) / 1000.0 + 0.5)
        return status
    }

    func testRealSpawnBringsServeUpThenStopFreesPort() async throws {
        FakeSsg.install(in: sandbox, version: "7.7.7")

        let port = freeHighPort()
        XCTAssertTrue(
            DaemonSupervisor.isPortBindable(port),
            "chosen high port must start free so the spawn can bind it")

        let sup = DaemonSupervisor(ports: [port])
        supervisors.append(sup)

        let h = try sup.start()

        XCTAssertEqual(
            h.dashboardPort, port,
            "serve must bind the single injected high port")
        XCTAssertFalse(
            h.adopted,
            "a real spawn must not be flagged adopted")
        XCTAssertNotNil(
            h.servePID,
            "the spawned serve must carry a PID")
        XCTAssertNotNil(
            h.daemonPID,
            "the spawned daemon must carry a PID (no live daemon to adopt)")
        XCTAssertEqual(
            sup.handles?.dashboardPort, port,
            "the handles getter mirrors the returned struct")

        let listening = await waitUntil(5) { !DaemonSupervisor.isPortBindable(port) }
        XCTAssertTrue(
            listening,
            "after start() the spawned serve must hold the port (not bindable)")

        let code = httpStatus("http://127.0.0.1:\(port)/healthz")
        XCTAssertEqual(
            code, 401,
            "FakeSsg serve gates /healthz behind 401 — proves a real ssg-shaped serve is up")

        sup.stop()
        XCTAssertNil(
            sup.handles,
            "stop() clears handles for a spawned cohort")
        let freed = await waitUntil(15) { DaemonSupervisor.isPortBindable(port) }
        XCTAssertTrue(
            freed,
            "stop() must terminate the spawned serve and free the port")
    }

    func testStartThrowsNotFoundWhenSsgUnresolvable() throws {
        setenv("MAS_BUILD", "1", 1)
        defer { unsetenv("MAS_BUILD") }

        let sup = DaemonSupervisor(ports: [freeHighPort()])
        supervisors.append(sup)

        XCTAssertThrowsError(try sup.start()) { error in
            guard let e = error as? SupervisorError else {
                return XCTFail("expected SupervisorError, got \(error)")
            }
            XCTAssertEqual(
                e.kind, .notFound,
                "an unresolvable ssg must throw .notFound")
            XCTAssertEqual(
                e.stage, .ssgNotFound,
                "the setup stage must be .ssgNotFound")
            XCTAssertFalse(
                e.detail.isEmpty,
                "the error must carry a copy-pasteable detail")
        }
        XCTAssertNil(
            sup.handles,
            "no handles are set when resolution fails before any spawn")
    }

    func testStartThrowsDidNotBindWhenOnlyPortHeldByNonSsg() throws {
        FakeSsg.install(in: sandbox, version: "8.8.8")

        let p = freeHighPort()
        let blocker = try XCTUnwrap(
            LocalHTTPServer(port: p) { _, _ in (404, "x") },
            "could not bind the blocker LocalHTTPServer on the chosen high port"
        )
        servers.append(blocker)
        XCTAssertEqual(
            blocker.port, p,
            "the blocker must hold exactly the supervisor's only candidate port")

        let sup = DaemonSupervisor(ports: [p])
        supervisors.append(sup)

        XCTAssertThrowsError(try sup.start()) { error in
            guard let e = error as? SupervisorError else {
                return XCTFail("expected SupervisorError, got \(error)")
            }
            XCTAssertEqual(
                e.kind, .didNotBind,
                "every candidate port held → .didNotBind")
            XCTAssertEqual(
                e.stage, .daemonFailed,
                "the no-free-port exit is staged .daemonFailed")
            XCTAssertFalse(
                e.detail.isEmpty,
                "the error must name the exhausted port list")
        }
        XCTAssertNil(
            sup.handles,
            "the failed start() must leave handles unset")
    }

    func testRestartForGovernedFolderRerootsUnderMAS() async throws {
        setenv("MAS_BUILD", "1", 1)
        defer { unsetenv("MAS_BUILD") }
        FakeSsg.install(in: sandbox, version: "9.9.9")

        let port = freeHighPort()
        let sup = DaemonSupervisor(ports: [port])
        supervisors.append(sup)

        let h1 = try sup.start()
        XCTAssertEqual(h1.dashboardPort, port)
        let serve1 = try XCTUnwrap(h1.servePID, "first cohort must carry a serve PID")

        let folder = sandbox.path("governed-project")
        try FileManager.default.createDirectory(
            atPath: folder, withIntermediateDirectories: true)
        SecurityScopedBookmarks.store(URL(fileURLWithPath: folder, isDirectory: true))
        SecurityScopedBookmarks.recordPrimary(folder)
        XCTAssertEqual(SecurityScopedBookmarks.primaryGovernedPath(), folder)

        let h2 = try XCTUnwrap(
            sup.restartForGovernedFolder(), "re-root must return new handles")
        XCTAssertEqual(h2.dashboardPort, port, "re-rooted serve re-binds the same port")
        let serve2 = try XCTUnwrap(h2.servePID, "re-rooted cohort must carry a serve PID")
        XCTAssertNotEqual(serve1, serve2, "re-root must spawn a NEW serve (different PID)")

        let listening = await waitUntil(5) { !DaemonSupervisor.isPortBindable(port) }
        XCTAssertTrue(listening, "the re-rooted serve must hold the port")
        XCTAssertEqual(
            httpStatus("http://127.0.0.1:\(port)/healthz"), 401,
            "the re-rooted FakeSsg serve answers /healthz → 401")

        let serve3 = sup.restartForGovernedFolder()?.servePID
        XCTAssertEqual(serve3, serve2, "re-root with an unchanged folder must NOT respawn")

        sup.stop()
        let freed = await waitUntil(15) { DaemonSupervisor.isPortBindable(port) }
        XCTAssertTrue(freed, "stop() frees the re-rooted cohort's port")
    }

    func testRestartForGovernedFolderIsNoOpWhenNotApplicable() async throws {
        FakeSsg.install(in: sandbox, version: "5.5.5")
        let port = freeHighPort()
        let sup = DaemonSupervisor(ports: [port])
        supervisors.append(sup)

        let h1 = try sup.start()
        let serve1 = try XCTUnwrap(h1.servePID)

        XCTAssertFalse(SsgPath.isMAS)
        let off = sup.restartForGovernedFolder()
        XCTAssertEqual(off?.servePID, serve1, "off-MAS re-root with no folder must not respawn")

        setenv("MAS_BUILD", "1", 1)
        defer { unsetenv("MAS_BUILD") }
        let masNoFolder = sup.restartForGovernedFolder()
        XCTAssertEqual(
            masNoFolder?.servePID, serve1, "MAS with no recorded folder must not respawn")

        sup.stop()
    }

    func testRestartForGovernedFolderRerootsOffMAS() async throws {
        XCTAssertFalse(SsgPath.isMAS)
        FakeSsg.install(in: sandbox, version: "9.9.9")
        let port = freeHighPort()
        let sup = DaemonSupervisor(ports: [port])
        supervisors.append(sup)
        let serve1 = try XCTUnwrap(try sup.start().servePID)

        let folder = sandbox.path("governed-project-devid")
        try FileManager.default.createDirectory(
            atPath: folder, withIntermediateDirectories: true)
        SecurityScopedBookmarks.recordPrimary(folder)
        XCTAssertEqual(SecurityScopedBookmarks.primaryGovernedPath(), folder)

        let h2 = try XCTUnwrap(sup.restartForGovernedFolder())
        let serve2 = try XCTUnwrap(h2.servePID)
        XCTAssertNotEqual(serve1, serve2, "off-MAS re-root must spawn a NEW serve")
        XCTAssertEqual(h2.dashboardPort, port)

        let serve3 = sup.restartForGovernedFolder()?.servePID
        XCTAssertEqual(serve3, serve2, "re-root with an unchanged folder must NOT respawn")

        sup.stop()
        let freed = await waitUntil(15) { DaemonSupervisor.isPortBindable(port) }
        XCTAssertTrue(freed, "stop() frees the re-rooted cohort's port")
    }

    func testTerminateOrphanDaemonLeavesNonDaemonPidAlone() throws {
        let anchor = sandbox.path("old-anchor")
        try FileManager.default.createDirectory(atPath: anchor, withIntermediateDirectories: true)
        let victim = Process()
        victim.executableURL = URL(fileURLWithPath: "/bin/sleep")
        victim.arguments = ["60"]
        try victim.run()
        defer { victim.terminate() }

        let hash = WorkspaceNS.workspaceHash(anchor: anchor)
        let pidPath = WorkspaceNS.daemonPidPath(hash)
        try FileManager.default.createDirectory(
            atPath: (pidPath as NSString).deletingLastPathComponent, withIntermediateDirectories: true)
        try "\(victim.processIdentifier)".write(toFile: pidPath, atomically: true, encoding: .utf8)

        let sup = DaemonSupervisor(ports: [freeHighPort()])
        supervisors.append(sup)
        sup.terminateOrphanDaemon(oldAnchor: anchor)
        XCTAssertTrue(victim.isRunning, "a non-ssg PID in the old bucket must not be killed")
    }
}
