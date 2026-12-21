import Darwin
import Foundation
import XCTest

@testable import SigmaShakeDesktop

final class DaemonPidRecordLivenessTests: SSDTestCase {
    private var dir = ""
    private var sockPath: String { dir + "/evald.sock" }
    private var pidPath: String { dir + "/evald.pid" }
    private var listenFD: Int32 = -1
    private var savedSock: String?
    private var savedPid: String?

    override func setUpWithError() throws {
        try super.setUpWithError()
        var tmpl = Array("/tmp/ssd-pidrec-XXXXXX".utf8CString)
        guard let p = mkdtemp(&tmpl) else { throw XCTSkip("mkdtemp failed") }
        dir = String(cString: p)
        savedSock = getenv("SSG_DAEMON_SOCKET").map { String(cString: $0) }
        savedPid = getenv("SSG_DAEMON_PID").map { String(cString: $0) }
        setenv("SSG_DAEMON_SOCKET", sockPath, 1)
        setenv("SSG_DAEMON_PID", pidPath, 1)
    }

    override func tearDown() {
        if listenFD >= 0 { close(listenFD); listenFD = -1 }
        if let s = savedSock { setenv("SSG_DAEMON_SOCKET", s, 1) } else { unsetenv("SSG_DAEMON_SOCKET") }
        if let s = savedPid { setenv("SSG_DAEMON_PID", s, 1) } else { unsetenv("SSG_DAEMON_PID") }
        try? FileManager.default.removeItem(atPath: dir)
        super.tearDown()
    }

    private func startListener() throws {
        let fd = socket(AF_UNIX, SOCK_STREAM, 0)
        XCTAssertGreaterThanOrEqual(fd, 0)
        var addr = sockaddr_un()
        addr.sun_family = sa_family_t(AF_UNIX)
        let bytes = Array(sockPath.utf8)
        XCTAssertLessThan(bytes.count, MemoryLayout.size(ofValue: addr.sun_path))
        withUnsafeMutableBytes(of: &addr.sun_path) { buf in
            for (i, b) in bytes.enumerated() { buf[i] = b }
            buf[bytes.count] = 0
        }
        let len = socklen_t(MemoryLayout<sockaddr_un>.size)
        let rc = withUnsafePointer(to: &addr) {
            $0.withMemoryRebound(to: sockaddr.self, capacity: 1) { Darwin.bind(fd, $0, len) }
        }
        XCTAssertEqual(rc, 0, "bind failed errno=\(errno)")
        XCTAssertEqual(listen(fd, 8), 0)
        listenFD = fd
    }

    private func goRecord(pid: Int32) -> String {
        "\(pid)\n1.1.8\n/Applications/SigmaShake Desktop.app/Contents/Resources/binaries/ssg\n"
            + "workspace=54cec4801dc3\nbirth=Tue Oct 13 04:30:00 2026\nnonce=abc123\ncwd=/Users/test\n"
    }

    private func exists(_ p: String) -> Bool { FileManager.default.fileExists(atPath: p) }

    func testMultiLineGoRecordWithLiveListenerReturnsLiveAndKeepsBothFiles() throws {
        try startListener()
        try goRecord(pid: getpid()).write(toFile: pidPath, atomically: true, encoding: .utf8)
        let r = DaemonSupervisor(ports: [59301]).reapStaleDaemon()
        XCTAssertEqual(r.status, .live, "a live daemon with a multi-line pid record must read live")
        XCTAssertEqual(r.pid, getpid(), "the pid is the first line of the record")
        XCTAssertTrue(exists(sockPath), "live daemon's socket must not be unlinked")
        XCTAssertTrue(exists(pidPath), "live daemon's pid file must not be unlinked")
    }

    func testListenerWithUnparseablePidFileIsLiveNotOrphan() throws {
        try startListener()
        try "not-a-pid".write(toFile: pidPath, atomically: true, encoding: .utf8)
        let r = DaemonSupervisor(ports: [59302]).reapStaleDaemon()
        XCTAssertEqual(r.status, .live)
        XCTAssertTrue(exists(sockPath))
        XCTAssertTrue(exists(pidPath))
    }

    func testListenerWithDeadPidRecordIsStillLiveAndNotUnlinked() throws {
        try startListener()
        try goRecord(pid: 999_002).write(toFile: pidPath, atomically: true, encoding: .utf8)
        let r = DaemonSupervisor(ports: [59303]).reapStaleDaemon()
        XCTAssertEqual(r.status, .live, "connect() succeeding outranks a dead pid in the record")
        XCTAssertTrue(exists(sockPath))
    }

    func testStaleSocketInodeWithDeadPidMultiLineRecordIsReaped() throws {
        try startListener()
        close(listenFD)
        listenFD = -1
        XCTAssertTrue(exists(sockPath))
        try goRecord(pid: 999_002).write(toFile: pidPath, atomically: true, encoding: .utf8)
        let r = DaemonSupervisor(ports: [59304]).reapStaleDaemon()
        XCTAssertEqual(r.status, .cleanedDead)
        XCTAssertEqual(r.pid, 999_002, "dead pid is parsed from line 1 of the record")
        XCTAssertFalse(exists(sockPath))
        XCTAssertFalse(exists(pidPath))
    }

    func testLegacySingleIntegerPidFileStillParses() throws {
        let sup = DaemonSupervisor(ports: [59305])
        for body in ["\(getpid())\n", "\(getpid())"] {
            let servePid = sandbox.write("servd.pid", body)
            let r = sup.reapStaleServe()
            XCTAssertEqual(r.status, .live, "legacy body \(body.debugDescription)")
            XCTAssertEqual(r.pid, getpid())
            XCTAssertTrue(exists(servePid))
        }
    }

    func testAbsentBranchRemovesPidFileOfDeadHolderFromMultiLineRecord() throws {
        try goRecord(pid: 999_003).write(toFile: pidPath, atomically: true, encoding: .utf8)
        let r = DaemonSupervisor(ports: [59306]).reapStaleDaemon()
        XCTAssertEqual(r.status, .absent)
        XCTAssertFalse(exists(pidPath), "dead holder with no socket: pid file is stale and removed")
    }

    func testSocketAnswersProbe() throws {
        XCTAssertFalse(WorkspaceNS.socketAnswers(sockPath), "missing path does not answer")
        FileManager.default.createFile(atPath: sockPath, contents: Data())
        XCTAssertFalse(WorkspaceNS.socketAnswers(sockPath), "a regular file does not answer")
        try FileManager.default.removeItem(atPath: sockPath)
        try startListener()
        XCTAssertTrue(WorkspaceNS.socketAnswers(sockPath), "a live listener answers")
    }

    func testSocketAnswersRefusesPeerOfAnotherUser() throws {
        try startListener()
        let other = geteuid() + 1
        XCTAssertFalse(
            WorkspaceNS.socketAnswers(sockPath, peerUID: { _ in other }),
            "a peer of another user does not answer")
        XCTAssertFalse(
            WorkspaceNS.socketAnswers(sockPath, peerUID: { _ in nil }),
            "an unreadable peer user fails closed")
        XCTAssertTrue(
            WorkspaceNS.socketAnswers(sockPath, peerUID: { _ in 0 }),
            "a root peer is trusted")
        XCTAssertTrue(
            WorkspaceNS.socketAnswers(sockPath, peerUID: { _ in geteuid() }),
            "a peer of this user answers")
    }

    func testSocketAnswersTooLongPathIsNotAnswering() throws {
        let missing = dir + "/" + String(repeating: "a", count: 120) + "/evald.sock"
        XCTAssertFalse(WorkspaceNS.socketAnswers(missing), "a missing long path does not answer")

        let long = dir + "/" + String(repeating: "b", count: 60) + "/" + String(repeating: "c", count: 60)
        try FileManager.default.createDirectory(atPath: long, withIntermediateDirectories: true)
        let cwd = FileManager.default.currentDirectoryPath
        defer { _ = chdir(cwd) }
        XCTAssertEqual(chdir(long), 0)
        let fd = socket(AF_UNIX, SOCK_STREAM, 0)
        XCTAssertGreaterThanOrEqual(fd, 0)
        defer { close(fd) }
        var addr = sockaddr_un()
        addr.sun_family = sa_family_t(AF_UNIX)
        let name = Array("evald.sock".utf8)
        withUnsafeMutableBytes(of: &addr.sun_path) { buf in
            for (i, b) in name.enumerated() { buf[i] = b }
            buf[name.count] = 0
        }
        let rc = withUnsafePointer(to: &addr) {
            $0.withMemoryRebound(to: sockaddr.self, capacity: 1) {
                Darwin.bind(fd, $0, socklen_t(MemoryLayout<sockaddr_un>.size))
            }
        }
        XCTAssertEqual(rc, 0, "relative bind failed errno=\(errno)")
        XCTAssertEqual(listen(fd, 4), 0)
        _ = chdir(cwd)
        let path = long + "/evald.sock"
        XCTAssertGreaterThan(path.utf8.count, 104)
        XCTAssertFalse(WorkspaceNS.socketAnswers(path), "a socket at a too-long path does not answer")
    }

    func testPeerAnswersAfterPendingChecksThePeer() throws {
        var pair: [Int32] = [-1, -1]
        XCTAssertEqual(socketpair(AF_UNIX, SOCK_STREAM, 0, &pair), 0)
        defer { close(pair[0]); close(pair[1]) }
        let own = geteuid()
        XCTAssertTrue(
            WorkspaceNS.peerAnswersAfterPending(pair[0], timeoutMs: 200, peerUID: { _ in own }),
            "a finished connect to a peer of this user answers")
        XCTAssertFalse(
            WorkspaceNS.peerAnswersAfterPending(pair[0], timeoutMs: 200, peerUID: { _ in own + 1 }),
            "a peer of another user does not answer")
        XCTAssertFalse(
            WorkspaceNS.peerAnswersAfterPending(pair[0], timeoutMs: 200, peerUID: { _ in nil }),
            "an unreadable peer does not answer")
    }

    func testPeerAnswersAfterPendingTimesOutAndRejectsUnconnected() throws {
        try startListener()
        let t0 = Date()
        XCTAssertFalse(
            WorkspaceNS.peerAnswersAfterPending(listenFD, timeoutMs: 30, peerUID: { _ in geteuid() }),
            "a socket that never becomes writable does not answer")
        XCTAssertLessThan(Date().timeIntervalSince(t0), 1.0, "the wait is bounded")
        let fd = socket(AF_UNIX, SOCK_STREAM, 0)
        defer { close(fd) }
        XCTAssertFalse(
            WorkspaceNS.peerAnswersAfterPending(fd, timeoutMs: 200),
            "an unconnected socket has no peer to check")
    }

    func testRealPeerUIDIsThisUser() throws {
        try startListener()
        let fd = socket(AF_UNIX, SOCK_STREAM, 0)
        XCTAssertGreaterThanOrEqual(fd, 0)
        defer { close(fd) }
        var addr = sockaddr_un()
        addr.sun_family = sa_family_t(AF_UNIX)
        let bytes = Array(sockPath.utf8)
        withUnsafeMutableBytes(of: &addr.sun_path) { buf in
            for (i, b) in bytes.enumerated() { buf[i] = b }
            buf[bytes.count] = 0
        }
        let rc = withUnsafePointer(to: &addr) {
            $0.withMemoryRebound(to: sockaddr.self, capacity: 1) {
                connect(fd, $0, socklen_t(MemoryLayout<sockaddr_un>.size))
            }
        }
        XCTAssertEqual(rc, 0)
        XCTAssertEqual(WorkspaceNS.realPeerUID(fd), geteuid())
    }
}
