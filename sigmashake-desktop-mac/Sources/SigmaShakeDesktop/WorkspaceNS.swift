import CryptoKit
import Foundation

enum WorkspaceNS {
    private static let fm = FileManager.default

    private static func ssgDir() -> String {
        Paths.sigmashakeHome()
    }

    private static func runDir() -> String {
        (ssgDir() as NSString).appendingPathComponent("run")
    }

    private static let fallbackMarkers = [".sigmashake", ".claude"]

    static func workspaceHashOf(_ dir: String) -> String {
        let digest = SHA256.hash(data: Data(dir.utf8))
        let hex = digest.map { String(format: "%02x", $0) }.joined()
        return String(hex.prefix(12))
    }

    static func findProjectRootFast(_ startDir: String) -> String? {
        var dir = startDir
        var outermostGit: String?
        for _ in 0..<50 {
            if fm.fileExists(atPath: (dir as NSString).appendingPathComponent(".git")) {
                outermostGit = dir
            }
            let parent = (dir as NSString).deletingLastPathComponent
            if parent == dir { break }
            dir = parent
        }
        if let outermostGit { return outermostGit }
        dir = startDir
        for _ in 0..<50 {
            for marker in fallbackMarkers {
                if fm.fileExists(atPath: (dir as NSString).appendingPathComponent(marker)) {
                    return dir
                }
            }
            let parent = (dir as NSString).deletingLastPathComponent
            if parent == dir { return nil }
            dir = parent
        }
        return nil
    }

    static func workspaceHash(anchor: String? = nil) -> String {
        let ns = Paths.env("SSG_WORKSPACE_NS")
        if let ns, ns.range(of: "^[a-f0-9]{8,64}$", options: .regularExpression) != nil {
            return ns
        }
        let startDir = Paths.env("SSG_PROJECT_CWD") ?? anchor ?? fm.currentDirectoryPath
        let projectRoot = findProjectRootFast(startDir) ?? startDir
        return workspaceHashOf(projectRoot)
    }

    private static func workspaceDir(_ hash: String) -> NSString {
        (runDir() as NSString).appendingPathComponent(hash) as NSString
    }

    static let socketPathReserve = ".next".utf8.count

    static let socketPathLimit = 103 - socketPathReserve

    static let fallbackSocketBase = "/tmp"

    static func socketPathTooLong(_ path: String) -> Bool {
        path.utf8.count > socketPathLimit
    }

    private static func realPath(_ path: String) -> String? {
        guard let resolved = realpath(path, nil) else { return nil }
        defer { free(resolved) }
        return String(cString: resolved)
    }

    static func fallbackSocketPath(for long: String, base: String = fallbackSocketBase) -> String? {
        guard let resolvedBase = realPath(base) else { return nil }
        let name = "ssg-\(getuid())-\(workspaceHashOf(long))"
        let path = ((resolvedBase as NSString).appendingPathComponent(name) as NSString)
            .appendingPathComponent("evald.sock")
        return socketPathTooLong(path) ? nil : path
    }

    static func ownedSocketDir(_ dir: String) -> (exists: Bool, safe: Bool) {
        var st = stat()
        guard lstat(dir, &st) == 0 else { return (false, false) }
        guard (st.st_mode & S_IFMT) == S_IFDIR else { return (true, false) }
        let safe = st.st_uid == getuid() && (st.st_mode & 0o022) == 0
        return (true, safe)
    }

    static func daemonSocketPath(
        _ hash: String = workspaceHash(), fallbackBase: String = fallbackSocketBase
    ) -> String {
        if let override = Paths.env("SSG_DAEMON_SOCKET") { return override }
        let long = workspaceDir(hash).appendingPathComponent("evald.sock")
        guard socketPathTooLong(long) else { return long }
        guard let fb = fallbackSocketPath(for: long, base: fallbackBase) else { return long }
        let dir = (fb as NSString).deletingLastPathComponent
        let state = ownedSocketDir(dir)
        if state.exists && !state.safe { return long }
        return fb
    }

    static func daemonPidPath(_ hash: String = workspaceHash()) -> String {
        if let override = Paths.env("SSG_DAEMON_PID") { return override }
        return workspaceDir(hash).appendingPathComponent("evald.pid")
    }

    static func daemonSocketLikelyExists(_ socketPath: String, _ pidPath: String) -> Bool {
        fm.fileExists(atPath: socketPath)
    }

    static func socketAnswers(
        _ socketPath: String, peerUID: (Int32) -> uid_t? = WorkspaceNS.realPeerUID
    ) -> Bool {
        var addr = sockaddr_un()
        let maxLen = MemoryLayout.size(ofValue: addr.sun_path)
        let bytes = Array(socketPath.utf8)
        guard bytes.count < maxLen else { return false }
        let fd = socket(AF_UNIX, SOCK_STREAM, 0)
        guard fd >= 0 else { return true }
        defer { close(fd) }
        _ = fcntl(fd, F_SETFL, fcntl(fd, F_GETFL) | O_NONBLOCK)
        addr.sun_family = sa_family_t(AF_UNIX)
        withUnsafeMutableBytes(of: &addr.sun_path) { buf in
            for (i, b) in bytes.enumerated() { buf[i] = b }
            buf[bytes.count] = 0
        }
        let len = socklen_t(MemoryLayout<sockaddr_un>.size)
        let rc = withUnsafePointer(to: &addr) {
            $0.withMemoryRebound(to: sockaddr.self, capacity: 1) { connect(fd, $0, len) }
        }
        if rc == 0 { return peerIsTrusted(fd, peerUID: peerUID) }
        if errno == EAGAIN || errno == EINPROGRESS {
            return peerAnswersAfterPending(
                fd, timeoutMs: pendingConnectTimeoutMs, peerUID: peerUID)
        }
        return false
    }

    static let pendingConnectTimeoutMs: Int32 = 200

    static func peerIsTrusted(_ fd: Int32, peerUID: (Int32) -> uid_t?) -> Bool {
        guard let peer = peerUID(fd) else { return false }
        return peerUIDTrusted(peer: peer, own: geteuid())
    }

    static func peerAnswersAfterPending(
        _ fd: Int32, timeoutMs: Int32, peerUID: (Int32) -> uid_t? = WorkspaceNS.realPeerUID
    ) -> Bool {
        var pfd = pollfd(fd: fd, events: Int16(POLLOUT), revents: 0)
        guard poll(&pfd, 1, timeoutMs) > 0 else { return false }
        guard (pfd.revents & Int16(POLLOUT)) != 0,
            (pfd.revents & Int16(POLLERR | POLLHUP | POLLNVAL)) == 0
        else { return false }
        var soError: Int32 = 0
        var len = socklen_t(MemoryLayout<Int32>.size)
        guard getsockopt(fd, SOL_SOCKET, SO_ERROR, &soError, &len) == 0, soError == 0 else {
            return false
        }
        return peerIsTrusted(fd, peerUID: peerUID)
    }

    static func peerUIDTrusted(peer: uid_t, own: uid_t) -> Bool {
        peer == own || peer == 0
    }

    static func realPeerUID(_ fd: Int32) -> uid_t? {
        var cred = xucred()
        var len = socklen_t(MemoryLayout<xucred>.size)
        guard getsockopt(fd, 0, 1, &cred, &len) == 0 else { return nil }
        return cred.cr_uid
    }

    static func realPeerPid(_ fd: Int32) -> Int32? {
        var pid: pid_t = 0
        var len = socklen_t(MemoryLayout<pid_t>.size)
        guard getsockopt(fd, 0, 2, &pid, &len) == 0, pid > 0 else { return nil }
        return pid
    }

    static func socketPeerPid(_ socketPath: String) -> Int32? {
        var addr = sockaddr_un()
        let bytes = Array(socketPath.utf8)
        guard bytes.count < MemoryLayout.size(ofValue: addr.sun_path) else { return nil }
        let fd = socket(AF_UNIX, SOCK_STREAM, 0)
        guard fd >= 0 else { return nil }
        defer { close(fd) }
        _ = fcntl(fd, F_SETFL, fcntl(fd, F_GETFL) | O_NONBLOCK)
        addr.sun_family = sa_family_t(AF_UNIX)
        withUnsafeMutableBytes(of: &addr.sun_path) { buf in
            for (i, b) in bytes.enumerated() { buf[i] = b }
            buf[bytes.count] = 0
        }
        let len = socklen_t(MemoryLayout<sockaddr_un>.size)
        let rc = withUnsafePointer(to: &addr) {
            $0.withMemoryRebound(to: sockaddr.self, capacity: 1) { connect(fd, $0, len) }
        }
        if rc != 0 {
            guard errno == EAGAIN || errno == EINPROGRESS else { return nil }
            var pfd = pollfd(fd: fd, events: Int16(POLLOUT), revents: 0)
            guard poll(&pfd, 1, pendingConnectTimeoutMs) > 0,
                (pfd.revents & Int16(POLLOUT)) != 0,
                (pfd.revents & Int16(POLLERR | POLLHUP | POLLNVAL)) == 0
            else { return nil }
            var soError: Int32 = 0
            var errLen = socklen_t(MemoryLayout<Int32>.size)
            guard getsockopt(fd, SOL_SOCKET, SO_ERROR, &soError, &errLen) == 0, soError == 0 else { return nil }
        }
        return realPeerPid(fd)
    }

    static func isSsgServeCmdline(_ cmdline: String) -> Bool {
        cmdline.contains("serve") && (cmdline.contains("ssg") || cmdline.contains("cli.ts"))
    }

    static func isSsgDaemonCmdline(_ cmdline: String) -> Bool {
        let hasDaemon = cmdline.contains("daemon")
        let hasSsgId = cmdline.contains("ssg") || cmdline.contains("cli.ts")
        return hasDaemon && hasSsgId
    }
}
