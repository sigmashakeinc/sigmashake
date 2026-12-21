import AppKit
import Darwin
import Foundation
import XCTest

@testable import SigmaShakeDesktop

final class LocalHTTPServer {
    private let fd: Int32
    private(set) var port: Int
    private let handler: (_ method: String, _ path: String) -> (status: Int, body: String)
    private let queue = DispatchQueue(label: "test.httpserver", attributes: .concurrent)
    private var running = true
    private let requestLock = NSLock()
    private var _requests: [String] = []
    var requests: [String] {
        requestLock.lock()
        defer { requestLock.unlock() }
        return _requests
    }

    init?(
        port: Int = 0,
        handler: @escaping (_ method: String, _ path: String) -> (status: Int, body: String)
    ) {
        let sockfd = socket(AF_INET, SOCK_STREAM, 0)
        guard sockfd >= 0 else { return nil }
        var yes: Int32 = 1
        setsockopt(sockfd, SOL_SOCKET, SO_REUSEADDR, &yes, socklen_t(MemoryLayout<Int32>.size))
        var addr = sockaddr_in()
        addr.sin_family = sa_family_t(AF_INET)
        addr.sin_port = in_port_t(UInt16(port).bigEndian)
        addr.sin_addr.s_addr = inet_addr("127.0.0.1")
        let bindOK = withUnsafePointer(to: &addr) { p in
            p.withMemoryRebound(to: sockaddr.self, capacity: 1) {
                Darwin.bind(sockfd, $0, socklen_t(MemoryLayout<sockaddr_in>.size)) == 0
            }
        }
        guard bindOK, listen(sockfd, 16) == 0 else {
            close(sockfd)
            return nil
        }
        var bound = sockaddr_in()
        var len = socklen_t(MemoryLayout<sockaddr_in>.size)
        _ = withUnsafeMutablePointer(to: &bound) { p in
            p.withMemoryRebound(to: sockaddr.self, capacity: 1) { getsockname(sockfd, $0, &len) }
        }
        self.fd = sockfd
        self.port = Int(UInt16(bigEndian: bound.sin_port))
        self.handler = handler
        queue.async { [weak self] in self?.acceptLoop() }
    }

    private func acceptLoop() {
        while running {
            let client = accept(fd, nil, nil)
            if client < 0 { if running { continue } else { break } }
            queue.async { [weak self] in self?.serve(client) }
        }
    }

    private func serve(_ client: Int32) {
        defer { close(client) }
        var buf = [UInt8](repeating: 0, count: 4096)
        let n = read(client, &buf, buf.count)
        guard n > 0 else { return }
        let req = String(decoding: buf[0..<n], as: UTF8.self)
        requestLock.lock()
        _requests.append(req)
        requestLock.unlock()
        let firstLine = req.split(separator: "\r\n", maxSplits: 1).first.map(String.init) ?? ""
        let parts = firstLine.split(separator: " ")
        let method = parts.count > 0 ? String(parts[0]) : "GET"
        let path = parts.count > 1 ? String(parts[1]) : "/"
        let (status, body) = handler(method, path)
        let bodyData = Array(body.utf8)
        let head =
            "HTTP/1.1 \(status) X\r\nContent-Type: application/json\r\nContent-Length: \(bodyData.count)\r\nConnection: close\r\n\r\n"
        let out = Array(head.utf8) + bodyData
        _ = out.withUnsafeBytes { write(client, $0.baseAddress, $0.count) }
    }

    func stop() {
        running = false
        close(fd)
    }
}

enum FakeSsg {
    @discardableResult
    static func install(in sandbox: Sandbox, version: String = "9.9.9") -> String {
        let script = #"""
            #!/bin/sh
            sub="$1"
            if [ -n "$FAKE_SSG_ENV_DUMP" ]; then env > "$FAKE_SSG_ENV_DUMP" 2>/dev/null || true; fi
            if [ -n "$FAKE_SSG_EXIT" ]; then
              [ -n "$FAKE_SSG_STDERR" ] && echo "$FAKE_SSG_STDERR" 1>&2
              exit "$FAKE_SSG_EXIT"
            fi
            case "$sub" in
              --version) echo "${FAKE_SSG_VERSION:-9.9.9}" ;;
              --build-info)
                if [ -n "$FAKE_SSG_COMMIT_UNIX" ]; then
                  echo "{\"version\":\"${FAKE_SSG_VERSION:-9.9.9}\",\"commit\":\"fake\",\"commitUnix\":$FAKE_SSG_COMMIT_UNIX}"
                else echo "unknown flag: --build-info" 1>&2; exit 2; fi ;;
              daemon) echo "fake daemon listening"; exec sleep 20 ;;
              serve)
                if [ -n "$FAKE_SSG_SERVE_EXIT" ]; then
                  [ -n "$FAKE_SSG_SERVE_STDERR" ] && echo "$FAKE_SSG_SERVE_STDERR" 1>&2
                  exit "$FAKE_SSG_SERVE_EXIT"
                fi
                nobind_port=""; prev=""
                for a in "$@"; do [ "$prev" = "--port" ] && nobind_port="$a"; prev="$a"; done
                if [ -n "$FAKE_SSG_SERVE_NOBIND" ] && { [ -z "$FAKE_SSG_SERVE_NOBIND_PORT" ] || [ "$nobind_port" = "$FAKE_SSG_SERVE_NOBIND_PORT" ]; }; then
                  if [ -n "$FAKE_SSG_SERVE_IGNORE_TERM" ]; then echo $$ > "$FAKE_SSG_SERVE_NOBIND"; trap '' TERM; while :; do sleep 0.2; done; fi
                  : > "$FAKE_SSG_SERVE_NOBIND"; exec sleep 30
                fi
                port=""
                while [ $# -gt 0 ]; do case "$1" in --port) shift; port="$1" ;; esac; shift; done
                exec python3 - "$port" <<'PY'
            import sys, os, http.server, socketserver
            port=int(sys.argv[1])
            # Mutable so a reconcile test's POST /api/internal/reexec can flip what
            # subsequent GET /api/health calls report — simulating a successful
            # in-place hot-swap without actually re-exec'ing this process.
            state = {"version": "__VER__"}
            cu = os.environ.get('FAKE_SSG_HEALTH_COMMIT_UNIX')
            class H(http.server.BaseHTTPRequestHandler):
                def _w(self, code, body=b'{}'):
                    self.send_response(code); self.send_header('Content-Length', str(len(body))); self.end_headers(); self.wfile.write(body)
                def do_GET(self):
                    if self.path.startswith('/healthz'): self._w(401, b'unauthorized')
                    elif self.path.startswith('/api/health'):
                        extra = (',"commitUnix":%s' % cu) if cu else ''
                        self._w(200, ('{"version":"%s","pid":%d,"healthy":true%s}' % (state["version"], os.getpid(), extra)).encode())
                    else: self._w(200)
                def do_POST(self):
                    length = int(self.headers.get('Content-Length', '0') or '0')
                    if length: self.rfile.read(length)
                    if self.path.startswith('/api/internal/reexec'):
                        code = int(os.environ.get('FAKE_SSG_REEXEC_STATUS', '404'))
                        if code == 202:
                            newv = os.environ.get('FAKE_SSG_REEXEC_NEW_VERSION')
                            if newv: state["version"] = newv
                        if code == 409 and os.environ.get('FAKE_SSG_REEXEC_DOWNGRADE'):
                            self._w(409, b'{"error":"downgrade_refused"}')
                        else:
                            self._w(code, b'{}')
                    else:
                        self._w(404)
                def log_message(self, *a): pass
            socketserver.TCPServer.allow_reuse_address=True
            with socketserver.TCPServer(("127.0.0.1", port), H) as s: s.serve_forever()
            PY
                ;;
              init)
                case "$*" in
                  *--list*)
                    if [ -n "$FAKE_SSG_INIT_LIST" ]; then printf "%s\n" "$FAKE_SSG_INIT_LIST";
                    else printf "%s\n" 'claude-code [detected ✓]
            cursor [detected, unhealthy]
            codex'; fi ;;
                  *--json*)
                    if [ -n "$FAKE_SSG_INIT_JSON" ]; then echo "$FAKE_SSG_INIT_JSON";
                    else echo '{"steps":[],"client":"claude-code"}'; fi ;;
                  *) echo "init done" ;;
                esac
                ;;
              hub)
                case "$2" in
                  search)
                    if [ -n "$FAKE_SSG_HUB_JSON" ]; then echo "$FAKE_SSG_HUB_JSON";
                    else echo '[{"id":"rules-ts","title":"TS","author":"a","rule_count":3,"download_count":9}]'; fi ;;
                  pull) echo "pulled ${3:-x}" ;;
                esac
                ;;
              auth)
                if [ -n "$FAKE_SSG_AUTH_OUT" ]; then echo "$FAKE_SSG_AUTH_OUT";
                else echo "Authenticated as user@example.com"; fi ;;
              *) echo "fake ssg: $*" ;;
            esac
            """#
            .replacingOccurrences(of: "__VER__", with: version)
        let path = sandbox.write("bin/ssg", script)
        try? FileManager.default.setAttributes([.posixPermissions: 0o755], ofItemAtPath: path)
        setenv("SSG_BIN", path, 1)
        #if DEBUG
            Paths.testAllowedNames.insert("SSG_BIN")
            if !Paths.testAllowedPrefixes.contains("FAKE_SSG_") { Paths.testAllowedPrefixes.append("FAKE_SSG_") }
        #endif
        setenv("FAKE_SSG_VERSION", version, 1)
        return path
    }

    static func clearEnv() {
        for k in [
            "SSG_BIN", "FAKE_SSG_VERSION", "FAKE_SSG_INIT_LIST", "FAKE_SSG_INIT_JSON",
            "FAKE_SSG_HUB_JSON", "FAKE_SSG_AUTH_OUT", "FAKE_SSG_EXIT", "FAKE_SSG_STDERR",
            "FAKE_SSG_ENV_DUMP", "FAKE_SSG_REEXEC_STATUS", "FAKE_SSG_REEXEC_NEW_VERSION",
            "FAKE_SSG_COMMIT_UNIX", "FAKE_SSG_HEALTH_COMMIT_UNIX", "FAKE_SSG_REEXEC_DOWNGRADE",
            "SSG_ALLOW_DOWNGRADE", "FAKE_SSG_SERVE_NOBIND", "FAKE_SSG_SERVE_NOBIND_PORT", "FAKE_SSG_SERVE_IGNORE_TERM",
        ] {
            unsetenv(k)
        }
        #if DEBUG
            Paths.testAllowedNames = []
            Paths.testAllowedPrefixes = []
        #endif
    }
}

enum TestDefaultsSuite {
    static func install() -> String {
        let name = "com.sigmashake.desktop.tests.\(getpid()).\(UUID().uuidString)"
        SecurityScopedBookmarks.defaults = UserDefaults(suiteName: name) ?? .standard
        return name
    }

    static func remove(_ name: String) {
        UserDefaults.standard.removePersistentDomain(forName: name)
        SecurityScopedBookmarks.defaults = .standard
    }
}

func kernelAssignedPort() -> Int {
    issuedPortsLock.lock()
    defer { issuedPortsLock.unlock() }
    for _ in 0..<200 {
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
        if port >= 49152, !issuedPorts.contains(port), DaemonSupervisor.isPortBindable(port) {
            issuedPorts.insert(port)
            return port
        }
    }
    preconditionFailure("the kernel gave no free loopback port")
}

private let issuedPortsLock = NSLock()
private var issuedPorts = Set<Int>()

@MainActor
class SSDTestCase: XCTestCase {
    var sandbox: Sandbox!
    var lastBadge: String?
    private var defaultsSuiteName: String?

    override func setUpWithError() throws {
        try super.setUpWithError()
        defaultsSuiteName = TestDefaultsSuite.install()
        _ = NSApplication.shared
        sandbox = try Sandbox()
        AppActivator.activate = { _ in }
        AppActivator.activateApp = {}
        AppActivator.setDockBadge = { [weak self] in self?.lastBadge = $0 }
        AppContextFixture.clear()
        DashboardToken.minimumLength = 1
        #if DEBUG
            Paths.testAllowedNames.insert("SIGMASHAKE_HOME")
            SsgSignatureCheck.teamID = "ABCDE12345"
        #endif
    }

    override func tearDown() {
        DashboardToken.minimumLength = DashboardToken.defaultMinimumLength
        #if DEBUG
            SsgSignatureCheck.teamID = SsgSignatureCheck.defaultTeamID
        #endif
        AppContextFixture.clear()
        sandbox?.tearDown()
        sandbox = nil
        FakeSsg.clearEnv()
        AppActivator.activate = { w in
            NSApp.activate()
            w.makeKeyAndOrderFront(nil)
        }
        AppActivator.activateApp = { NSApp.activate() }
        AppActivator.setDockBadge = { NSApp.dockTile.badgeLabel = $0 }
        if let name = defaultsSuiteName { TestDefaultsSuite.remove(name) }
        defaultsSuiteName = nil
        super.tearDown()
    }
}

extension SSDTestCase {
    func makeDaemonRunDirs(sock: String, pid: String = WorkspaceNS.daemonPidPath()) {
        let fm = FileManager.default
        let sockDir = (sock as NSString).deletingLastPathComponent
        for dir in [sockDir, (pid as NSString).deletingLastPathComponent] {
            try? fm.createDirectory(atPath: dir, withIntermediateDirectories: true)
        }
        let name = (sockDir as NSString).lastPathComponent
        let isFallbackDir =
            (sockDir as NSString).deletingLastPathComponent == "/private/tmp"
            && name.range(of: "^ssg-\(getuid())-[a-f0-9]{12}$", options: .regularExpression) != nil
        if isFallbackDir {
            addTeardownBlock { try? fm.removeItem(atPath: sockDir) }
        }
    }
}
