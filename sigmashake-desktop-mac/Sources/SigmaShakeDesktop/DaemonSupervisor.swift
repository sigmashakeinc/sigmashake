import Darwin
import Foundation

final class DaemonSupervisor: Supervisor {
    static let defaultPorts = [5599]

    static let masPorts = Array(5610...5619)

    static func candidatePorts(isMAS: Bool) -> [Int] {
        isMAS ? masPorts : defaultPorts
    }

    let ports: [Int]

    init(ports: [Int]? = nil) {
        self.ports = ports ?? Self.candidatePorts(isMAS: SsgPath.isMAS)
    }

    private let lock = NSLock()
    private var _handles: DaemonHandles?
    private var daemonProcess: SpawnedChild?
    private var serveProcess: SpawnedChild?
    private var watchdog: SpawnedChild?
    private let watchdogLock = NSLock()
    private let pipeBoundChildren = Locked<[SpawnedChild]>([])
    private var adoptedServePid: Int32?
    private var adoptedServeStartMs: Double?
    private var takenOverServe: ChildLifetime.Child?
    private var adoptedDaemonPid: Int32?
    private var takenOverDaemon: ChildLifetime.Child?
    private var takenOverDaemonSsgPath: String?
    private var takenOverDaemonStartMs: Double?
    private var watchedSuccessorPid: Int32?
    private var inFlightDaemonProcess: SpawnedChild?
    private var inFlightServeProcess: SpawnedChild?
    private var respawningServe: SpawnedChild?
    private var watchdogGuarded: Set<Int32> = []
    private var heldGovernedScope: URL?
    private var currentGovernedRoot: String?

    private struct CachedBundledVersion {
        let path: String
        let mtime: Date?
        let size: UInt64?
        let inode: UInt64?
        let version: String?
        let commitUnix: Int64
    }
    private var cachedBundledVersion: CachedBundledVersion?
    private var downgradeNoticeKeys: Set<String> = []
    private var lastReconcileActionAt: Date?
    private(set) var lastReconcileError: String?
    private var noReexecNoticeKey: String?
    private static let reconcileMinActionInterval: TimeInterval = 30
    private static let reconcileWaitMs = 10_000

    var handles: DaemonHandles? {
        lock.lock()
        defer { lock.unlock() }
        return portRevoked ? nil : _handles
    }

    private var portRevoked = false

    var portStateChanged: ((_ revoked: Bool) -> Void)?

    var isPortRevoked: Bool {
        lock.lock()
        defer { lock.unlock() }
        return portRevoked
    }

    private var stopGeneration = 0

    private func servePidPath() -> String {
        (Paths.sigmashakeHome() as NSString).appendingPathComponent("servd.pid")
    }

    var serveStartMs: Double?

    var spawnedDaemonSsgPath: String?
    var spawnedDaemonStartMs: Double?

    var bindWaitAttempts = 150

    var respawnWaitAttempts = 50

    var runningIdentityRefusal: (Int32, SsgSignatureCheck.Lane) -> String? = { pid, lane in
        SsgRunningCodeCheck.refusalReason(pid: pid, lane: lane)
    }

    var listeningPidsSeam: ((Int) -> Set<Int32>)?

    func listeningPids(onPort port: Int) -> Set<Int32> {
        if let listeningPidsSeam { return listeningPidsSeam(port) }
        let r = Shell.run("/usr/sbin/lsof", ["-nP", "-iTCP:\(port)", "-sTCP:LISTEN", "-Fpn"], timeout: 5)
        guard r.status == 0 else { return [] }
        return Self.parseListeningPids(lsofOutput: r.stdout, port: port)
    }

    static func parseListeningPids(lsofOutput: String, port: Int) -> Set<Int32> {
        var pids = Set<Int32>()
        var current: Int32?
        for line in lsofOutput.split(whereSeparator: \.isNewline) {
            guard let tag = line.first else { continue }
            let value = line.dropFirst()
            if tag == "p" {
                current = Int32(value)
            } else if tag == "n", let pid = current, isLoopbackListener(String(value), port: port) {
                pids.insert(pid)
            }
        }
        return pids
    }

    static func isLoopbackListener(_ name: String, port: Int) -> Bool {
        guard !name.contains("->"), let colon = name.lastIndex(of: ":"),
            Int(name[name.index(after: colon)...]) == port
        else { return false }
        let host = String(name[..<colon])
        return ["127.0.0.1", "*", "[::ffff:127.0.0.1]"].contains(host)
    }

    func masServeOwnsPort(_ port: Int) -> Bool {
        lock.lock()
        let h = _handles
        let recorded = serveStartMs
        lock.unlock()
        guard let h, h.dashboardPort == port, let pid = h.servePID, pid > 1, let recorded else { return false }
        guard kill(pid, 0) == 0, let now = ProcQuery.processStartTime(pid), abs(now - recorded) <= 1500
        else { return false }
        return listeningPids(onPort: port).contains(pid)
    }

    func dashboardCredential(forPort port: Int) -> String {
        if SsgPath.isMAS && !masServeOwnsPort(port) { return "" }
        return DashboardToken.read()
    }

    var processExecutablePath: (Int32) -> String? = { ProcQuery.executablePath($0) }

    func masOwnLeftoverServePid(bundledSsg: String) -> Int32? {
        let path = servePidPath()
        let check = checkPidLiveness(path)
        guard check.liveness == .alive, let pid = check.pid, pid > 1,
            pid != ProcessInfo.processInfo.processIdentifier
        else { return nil }
        guard !ProcQuery.pidFileHolderReused(path, pid) else { return nil }
        guard let exe = processExecutablePath(pid), ProcQuery.samePath(exe, bundledSsg) else { return nil }
        return pid
    }

    @discardableResult
    func reapOwnLeftoverServe(
        pid: Int32, anchor: String?,
        terminate: ((Int32) -> Void)? = nil
    ) -> Bool {
        if let terminate { terminate(pid) } else { terminateServe(pid: pid, handle: nil) }
        guard waitForPidExit(pid, timeoutMs: 1000) else {
            Log.line("MAS: own leftover serve PID=\(pid) did not exit — keeping servd.pid")
            return false
        }
        reapStaleCohort([], anchor: anchor)
        return true
    }

    func terminateSpawnedDaemon(_ d: SpawnedChild) {
        let ended = d.isRunning ? terminateDaemon(pid: d.processIdentifier, handle: d) : true
        if SsgPath.isMAS, ended { clearDaemonRecord() }
    }

    func masDaemonRecordPath() -> String {
        (Paths.sigmashakeHome() as NSString).appendingPathComponent("desktop-mas-daemon.pid")
    }

    private func recordSpawnedDaemon(_ pid: Int32) {
        try? "\(pid)\n".write(toFile: masDaemonRecordPath(), atomically: true, encoding: .utf8)
    }

    private func clearDaemonRecord() {
        unlinkIfExists(masDaemonRecordPath())
    }

    func masRecordsDaemon(_ pid: Int32) -> Bool {
        let path = masDaemonRecordPath()
        guard let raw = try? String(contentsOfFile: path, encoding: .utf8),
            let first = raw.split(whereSeparator: \.isNewline).first,
            Int32(first.trimmingCharacters(in: .whitespaces)) == pid
        else { return false }
        return !ProcQuery.pidFileHolderReused(path, pid)
    }

    static func isPortBindable(_ port: Int) -> Bool {
        let fd = socket(AF_INET, SOCK_STREAM, 0)
        guard fd >= 0 else { return false }
        defer { close(fd) }
        var yes: Int32 = 1
        setsockopt(fd, SOL_SOCKET, SO_REUSEADDR, &yes, socklen_t(MemoryLayout<Int32>.size))
        var addr = sockaddr_in()
        addr.sin_family = sa_family_t(AF_INET)
        addr.sin_port = in_port_t(UInt16(port).bigEndian)
        addr.sin_addr.s_addr = inet_addr("127.0.0.1")
        let bound = withUnsafePointer(to: &addr) { ptr -> Bool in
            ptr.withMemoryRebound(to: sockaddr.self, capacity: 1) { sa in
                Darwin.bind(fd, sa, socklen_t(MemoryLayout<sockaddr_in>.size)) == 0
            }
        }
        return bound
    }

    private func findFreePort(excluding tried: Set<Int> = []) -> Int? {
        for p in ports where !tried.contains(p) && Self.isPortBindable(p) { return p }
        return nil
    }

    private func probePort(_ port: Int, timeoutMs: Int = 250) -> Bool {
        guard
            let status = httpStatus(
                url: "http://127.0.0.1:\(port)/healthz",
                headers: [:],
                timeoutMs: timeoutMs
            )
        else { return false }
        return (200...299).contains(status) || status == 401
    }

    func probeDashboardHealthz(port: Int, timeoutMs: Int = 1000) -> Int? {
        httpStatus(
            url: "http://127.0.0.1:\(port)/healthz",
            headers: [:],
            timeoutMs: timeoutMs
        )
    }

    private func waitForPort(_ port: Int, attempts: Int = 150, ownerPid: Int32? = nil) -> Bool {
        waitForPortOutcome(port, attempts: attempts, ownerPid: ownerPid) == .ready
    }

    enum PortWait: Equatable {
        case ready
        case foreign
        case timedOut
    }

    private func waitForPortOutcome(_ port: Int, attempts: Int, ownerPid: Int32?) -> PortWait {
        let deadline = Date().addingTimeInterval(Double(max(attempts, 1)) * 0.2)
        repeat {
            if probePort(port) {
                guard let ownerPid else { return .ready }
                let holders = listeningPids(onPort: port)
                if holders.contains(ownerPid) { return .ready }
                if !holders.isEmpty {
                    Log.line("port :\(port) answers, but the serve that we spawned (pid=\(ownerPid)) does not hold it — not using it")
                    return .foreign
                }
            }
            usleep(200_000)
        } while Date() < deadline
        return .timedOut
    }

    private func waitForPidExit(_ pid: Int32, timeoutMs: Int) -> Bool {
        let attempts = max(1, timeoutMs / 100)
        for _ in 0..<attempts {
            if kill(pid, 0) != 0 { return true }
            usleep(100_000)
        }
        return kill(pid, 0) != 0
    }

    private func waitForPortReleaseBestEffort(_ port: Int, timeoutMs: Int) {
        let attempts = max(1, timeoutMs / 100)
        for _ in 0..<attempts where !Self.isPortBindable(port) {
            usleep(100_000)
        }
    }

    private func httpStatus(url: String, headers: [String: String], timeoutMs: Int) -> Int? {
        guard let u = URL(string: url) else { return nil }
        var req = URLRequest(url: u)
        req.httpMethod = "GET"
        req.timeoutInterval = Double(timeoutMs) / 1000.0
        for (k, v) in headers { req.setValue(v, forHTTPHeaderField: k) }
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

    private func httpJSON(url: String, headers: [String: String], timeoutMs: Int) -> (status: Int, body: [String: Any])?
    {
        guard let u = URL(string: url) else { return nil }
        var req = URLRequest(url: u)
        req.httpMethod = "GET"
        req.timeoutInterval = Double(timeoutMs) / 1000.0
        for (k, v) in headers { req.setValue(v, forHTTPHeaderField: k) }
        let sem = DispatchSemaphore(value: 0)
        var result: (Int, [String: Any])?
        let task = URLSession.shared.dataTask(with: req) { data, response, _ in
            defer { sem.signal() }
            guard let http = response as? HTTPURLResponse else { return }
            let body = (data.flatMap { JSON.parse(String(decoding: $0, as: UTF8.self)) } as? [String: Any]) ?? [:]
            result = (http.statusCode, body)
        }
        task.resume()
        _ = sem.wait(timeout: .now() + Double(timeoutMs) / 1000.0 + 0.5)
        return result
    }

    func bundledSsgVersion(_ ssgPath: String) -> String? {
        let r = Shell.runSsg(ssgPath, ["--version"], env: SsgPath.env(), timeout: 5)
        guard r.status == 0, !r.stdout.isEmpty else { return nil }
        guard
            let range = r.stdout.range(
                of: #"\d+\.\d+\.\d+\S*"#, options: .regularExpression
            )
        else { return nil }
        return String(r.stdout[range])
    }

    func cachedBundledSsgVersion(_ ssgPath: String) -> String? {
        cachedBundledIdentity(ssgPath).version
    }

    func bundledSsgBuildInfo(_ ssgPath: String) -> SsgBuildInfo {
        let r = Shell.runSsg(ssgPath, ["--build-info"], env: SsgPath.env(), timeout: 5)
        guard r.status == 0 else { return SsgBuildInfo(version: nil, commit: nil, commitUnix: 0) }
        return DowngradePolicy.parseBuildInfo(r.stdout)
    }

    func cachedBundledIdentity(_ ssgPath: String) -> (version: String?, commitUnix: Int64) {
        let resolved = (ssgPath as NSString).resolvingSymlinksInPath
        let attrs = try? FileManager.default.attributesOfItem(atPath: resolved)
        let mtime = attrs?[.modificationDate] as? Date
        let size = (attrs?[.size] as? NSNumber)?.uint64Value
        let inode = (attrs?[.systemFileNumber] as? NSNumber)?.uint64Value
        lock.lock()
        if let c = cachedBundledVersion, c.path == resolved, c.mtime == mtime, c.size == size, c.inode == inode {
            lock.unlock()
            return (c.version, c.commitUnix)
        }
        lock.unlock()
        let v = bundledSsgVersion(ssgPath)
        let unix = v == nil ? 0 : bundledSsgBuildInfo(ssgPath).commitUnix
        lock.lock()
        cachedBundledVersion = CachedBundledVersion(
            path: resolved, mtime: mtime, size: size, inode: inode, version: v, commitUnix: unix)
        lock.unlock()
        return (v, unix)
    }

    enum LifecycleState: String {
        case normal = "NORMAL"
        case quiescing = "QUIESCING"
        case removed = "REMOVED"
        case reinstalling = "REINSTALLING"
    }

    struct LifecycleReadResult {
        let state: LifecycleState?
        let legacyNormal: Bool
        let failClosed: Bool
        let detail: String

        var mayAdoptOrSpawn: Bool {
            if failClosed { return false }
            if legacyNormal { return true }
            return state == .normal
        }
    }

    static let lifecycleSchemaVersion = 1

    static func lifecycleMarkerPath() -> String {
        (Paths.sigmashakeHome() as NSString).appendingPathComponent("lifecycle.json")
    }

    func readLifecycleMarker() -> LifecycleReadResult {
        let path = Self.lifecycleMarkerPath()
        guard FileManager.default.fileExists(atPath: path) else {
            return LifecycleReadResult(
                state: .normal, legacyNormal: true, failClosed: false,
                detail: "no lifecycle marker at \(path) (legacy install)")
        }
        guard let raw = try? String(contentsOfFile: path, encoding: .utf8) else {
            return LifecycleReadResult(
                state: nil, legacyNormal: false, failClosed: true,
                detail: "lifecycle marker at \(path) exists but could not be read")
        }
        guard let obj = JSON.parse(raw) as? [String: Any] else {
            return LifecycleReadResult(
                state: nil, legacyNormal: false, failClosed: true,
                detail: "lifecycle marker at \(path) is corrupt/unparseable JSON")
        }
        guard
            let schemaVersion = (obj["schema_version"] as? NSNumber)?.intValue,
            schemaVersion > 0, schemaVersion <= Self.lifecycleSchemaVersion
        else {
            let seen = obj["schema_version"].map { "\($0)" } ?? "<missing>"
            return LifecycleReadResult(
                state: nil, legacyNormal: false, failClosed: true,
                detail: "lifecycle marker at \(path) has unknown schema_version \(seen)")
        }
        guard
            let rawState = obj["state"] as? String,
            let state = LifecycleState(rawValue: rawState)
        else {
            let seen = (obj["state"] as? String) ?? "<missing>"
            return LifecycleReadResult(
                state: nil, legacyNormal: false, failClosed: true,
                detail: "lifecycle marker at \(path) has unrecognized state \(seen)")
        }
        return LifecycleReadResult(
            state: state, legacyNormal: false, failClosed: false,
            detail: "lifecycle marker at \(path): state=\(state.rawValue)")
    }

    func lifecycleBlockedDetail(_ r: LifecycleReadResult) -> String {
        if r.failClosed {
            return [
                "SigmaShake's governance state file (~/.sigmashake/lifecycle.json) is",
                "unreadable or corrupted, so the desktop app refuses to start the",
                "governance daemon until it's repaired.",
                "",
                r.detail,
                "",
                "Fix it from a terminal:",
                "  ssg doctor --fix",
                "",
                "Then relaunch SigmaShake Desktop.",
            ].joined(separator: "\n")
        }
        let state = r.state?.rawValue ?? "UNKNOWN"
        let explain: String
        switch r.state {
        case .quiescing:
            explain = "An uninstall (`ssg uninstall --package-remove`) is currently in progress."
        case .removed:
            explain = "SigmaShake's governance package was removed from this machine."
        case .reinstalling:
            explain = "A reinstall (`ssg init`) is currently in progress."
        default:
            explain = "The governance state file reports an unexpected state."
        }
        return [
            "SigmaShake governance is in state \(state) and cannot start the",
            "daemon/dashboard right now.",
            "",
            explain,
            "",
            "Wait for that operation to finish, then relaunch SigmaShake Desktop.",
            "If this state persists unexpectedly, run `ssg doctor --fix` from a terminal.",
        ].joined(separator: "\n")
    }

    private func unlinkIfExists(_ path: String) {
        if FileManager.default.fileExists(atPath: path) {
            try? FileManager.default.removeItem(atPath: path)
        }
    }

    private struct PidCheck {
        let liveness: ProcQuery.Liveness
        let pid: Int32?
    }

    static func pidLabel(_ pid: Int32?) -> String {
        Self.pidText(pid, or: "?")
    }

    static func pidText(_ pid: Int32?, or fallback: String) -> String {
        guard let pid else { return fallback }
        return String(pid)
    }

    static func text(_ value: String?, or fallback: String) -> String {
        guard let value else { return fallback }
        return value
    }

    static func directoryExists(_ path: String) -> Bool {
        var isDirectory: ObjCBool = false
        return FileManager.default.fileExists(atPath: path, isDirectory: &isDirectory) && isDirectory.boolValue
    }

    private func checkPidLiveness(_ pidPath: String) -> PidCheck {
        guard FileManager.default.fileExists(atPath: pidPath) else {
            return PidCheck(liveness: .noSuch, pid: nil)
        }
        guard let raw = try? String(contentsOfFile: pidPath, encoding: .utf8) else {
            return PidCheck(liveness: .noSuch, pid: nil)
        }
        let firstLine =
            raw.split(omittingEmptySubsequences: false, whereSeparator: { $0 == "\n" || $0 == "\r\n" })
            .first.map(String.init) ?? ""
        let trimmed = firstLine.trimmingCharacters(in: .whitespacesAndNewlines)
        guard let pid = Int32(trimmed), pid > 0 else {
            return PidCheck(liveness: .noSuch, pid: nil)
        }
        return PidCheck(liveness: ProcQuery.signalable(pid), pid: pid)
    }

    private func pidHolderProvablyReused(_ pidPath: String, _ check: PidCheck) -> Bool {
        guard let pid = check.pid else { return false }
        if ProcQuery.pidFileHolderReused(pidPath, pid) { return true }
        if let cmdline = ProcQuery.processCmdline(pid), !WorkspaceNS.isSsgDaemonCmdline(cmdline) {
            return true
        }
        return false
    }

    enum ReapStatus {
        case cleanedOrphan, cleanedDead, live, blocked, absent
    }

    struct ReapResult {
        let status: ReapStatus
        let pid: Int32?
        let detail: String
    }

    func reapStaleDaemon(anchor: String? = nil) -> ReapResult {
        let hash = WorkspaceNS.workspaceHash(anchor: anchor)
        let sock = WorkspaceNS.daemonSocketPath(hash)
        let pidPath = WorkspaceNS.daemonPidPath(hash)
        if !WorkspaceNS.daemonSocketLikelyExists(sock, pidPath) {
            let absentCheck = checkPidLiveness(pidPath)
            let holderLive: Bool
            switch absentCheck.liveness {
            case .noSuch, .dead: holderLive = false
            case .alive, .unsignalable:
                holderLive = !pidHolderProvablyReused(pidPath, absentCheck)
            }
            if !holderLive { unlinkIfExists(pidPath) }
            return ReapResult(status: .absent, pid: nil, detail: "no stale socket")
        }
        let check = checkPidLiveness(pidPath)
        if check.liveness != .unsignalable, WorkspaceNS.socketAnswers(sock) {
            return ReapResult(
                status: .live, pid: check.liveness == .alive ? check.pid : nil,
                detail:
                    "live daemon answering on \(sock) (PID=\(Self.pidText(check.pid, or: "unrecorded")))")
        }
        switch check.liveness {
        case .noSuch:
            unlinkIfExists(sock)
            return ReapResult(status: .cleanedOrphan, pid: nil, detail: "orphan socket at \(sock)")
        case .dead:
            unlinkIfExists(sock)
            unlinkIfExists(pidPath)
            return ReapResult(
                status: .cleanedDead, pid: check.pid,
                detail: "reaped dead daemon PID=\(Self.pidLabel(check.pid))")
        case .alive:
            if let pid = check.pid, ProcQuery.pidFileHolderReused(pidPath, pid) {
                unlinkIfExists(sock)
                unlinkIfExists(pidPath)
                return ReapResult(
                    status: .cleanedDead, pid: pid,
                    detail: "reaped PID-reused daemon PID=\(pid) (holder newer than pidfile)")
            }
            if let pid = check.pid, let cmdline = ProcQuery.processCmdline(pid),
                !WorkspaceNS.isSsgDaemonCmdline(cmdline)
            {
                unlinkIfExists(sock)
                unlinkIfExists(pidPath)
                return ReapResult(status: .cleanedDead, pid: pid, detail: "reaped PID-reused non-daemon PID=\(pid)")
            }
            return ReapResult(
                status: .live, pid: check.pid, detail: "live daemon PID=\(Self.pidLabel(check.pid))")
        case .unsignalable:
            if let pid = check.pid, ProcQuery.pidFileHolderReused(pidPath, pid) {
                unlinkIfExists(sock)
                unlinkIfExists(pidPath)
                return ReapResult(
                    status: .cleanedDead, pid: pid,
                    detail: "reaped PID-reused daemon PID=\(pid) (unsignalable holder newer than pidfile)")
            }
            return ReapResult(
                status: .blocked, pid: check.pid,
                detail:
                    "daemon PID=\(Self.pidLabel(check.pid)) is alive but not signalable from this process (likely launched under a different uid)"
            )
        }
    }

    func reapStaleServe() -> ReapResult {
        let pidPath = servePidPath()
        let check = checkPidLiveness(pidPath)
        switch check.liveness {
        case .noSuch:
            return ReapResult(status: .absent, pid: nil, detail: "no serve PID file")
        case .dead:
            unlinkIfExists(pidPath)
            return ReapResult(
                status: .cleanedDead, pid: check.pid,
                detail: "reaped dead serve PID=\(Self.pidLabel(check.pid))")
        case .alive:
            if let pid = check.pid, ProcQuery.pidFileHolderReused(pidPath, pid) {
                unlinkIfExists(pidPath)
                return ReapResult(
                    status: .cleanedDead, pid: pid,
                    detail: "reaped PID-reused serve PID=\(pid) (holder newer than pidfile)")
            }
            return ReapResult(
                status: .live, pid: check.pid, detail: "live serve PID=\(Self.pidLabel(check.pid))")
        case .unsignalable:
            if let pid = check.pid, ProcQuery.pidFileHolderReused(pidPath, pid) {
                unlinkIfExists(pidPath)
                return ReapResult(
                    status: .cleanedDead, pid: pid,
                    detail: "reaped PID-reused serve PID=\(pid) (unsignalable holder newer than pidfile)")
            }
            return ReapResult(
                status: .blocked, pid: check.pid,
                detail:
                    "serve PID=\(Self.pidLabel(check.pid)) is alive but not signalable from this process (likely launched under a different uid)"
            )
        }
    }

    func probeServe(_ port: Int, timeoutMs: Int = 1500) -> (version: String?, pid: Int32?, commitUnix: Int64)? {
        guard
            let (status, body) = httpJSON(
                url: "http://127.0.0.1:\(port)/api/health", headers: [:], timeoutMs: timeoutMs),
            (200...299).contains(status)
        else { return nil }
        let version = body["version"] as? String
        let pid = (body["pid"] as? NSNumber).map { Int32(truncating: $0) }
        return (version, pid, DowngradePolicy.commitUnix(from: body["commitUnix"]))
    }

    func probeSsgUpdate(port: Int, timeoutMs: Int = 3000) -> (available: Bool, latest: String) {
        guard
            let (status, body) = httpJSON(
                url: "http://127.0.0.1:\(port)/api/health", headers: [:], timeoutMs: timeoutMs
            ), (200...299).contains(status)
        else {
            return (false, "")
        }
        let available = (body["updateAvailable"] as? Bool) ?? false
        let latest = (body["latestVersion"] as? String) ?? ""
        return (available, latest)
    }

    func probeConfigGuardHealth(port: Int, timeoutMs: Int = 3000) -> ProtectionStatus {
        let token = dashboardCredential(forPort: port)
        let headers = token.isEmpty ? [:] : ["Authorization": "Bearer \(token)"]
        guard
            let (status, body) = httpJSON(
                url: "http://127.0.0.1:\(port)/api/health", headers: headers, timeoutMs: timeoutMs
            ), (200...299).contains(status)
        else {
            return ProtectionStatus()
        }
        let ssgVersion = (body["version"] as? String) ?? ""
        let ssgUpdateAvailable = (body["updateAvailable"] as? Bool) ?? false
        let ssgLatestVersion = (body["latestVersion"] as? String) ?? ""
        guard let cg = body["configGuard"] as? [String: Any] else {
            var s = ProtectionStatus()
            s.ssgVersion = ssgVersion
            s.ssgUpdateAvailable = ssgUpdateAvailable
            s.ssgLatestVersion = ssgLatestVersion
            return s
        }
        func intOf(_ key: String) -> Int { (cg[key] as? NSNumber).map { $0.intValue } ?? 0 }
        var s = ProtectionStatus(
            present: true,
            enabled: (cg["protectionEnabled"] as? Bool) ?? false,
            status: (cg["status"] as? String) ?? "",
            protectedFileCount: intOf("protectedFileCount"),
            driftOpenCount: intOf("driftOpenCount"),
            driftCriticalOpen: intOf("driftCriticalOpen"),
            lastEventAt: intOf("lastEventAt")
        )
        s.ssgVersion = ssgVersion
        s.ssgUpdateAvailable = ssgUpdateAvailable
        s.ssgLatestVersion = ssgLatestVersion
        return s
    }

    func probeMemoryGuardHealth(port: Int, timeoutMs: Int = 3000) -> MemoryProtectionStatus {
        let token = dashboardCredential(forPort: port)
        let headers = token.isEmpty ? [:] : ["Authorization": "Bearer \(token)"]
        guard
            let (status, body) = httpJSON(
                url: "http://127.0.0.1:\(port)/api/health", headers: headers, timeoutMs: timeoutMs
            ), (200...299).contains(status)
        else {
            return MemoryProtectionStatus()
        }
        guard let mg = body["memoryGuard"] as? [String: Any] else {
            return MemoryProtectionStatus()
        }
        func intOf(_ key: String) -> Int { (mg[key] as? NSNumber).map { $0.intValue } ?? 0 }
        return MemoryProtectionStatus(
            present: true,
            enabled: (mg["protectionEnabled"] as? Bool) ?? false,
            status: (mg["status"] as? String) ?? "",
            protectedFileCount: intOf("protectedFileCount"),
            driftOpenCount: intOf("driftOpenCount"),
            driftCriticalOpen: intOf("driftCriticalOpen"),
            lastEventAt: intOf("lastEventAt")
        )
    }

    private func readServePidIfAlive() -> Int32? {
        let check = checkPidLiveness(servePidPath())
        return check.liveness == .alive ? check.pid : nil
    }

    private struct ScanResult {
        let adoptPort: Int?
        let staleServePids: [Int32]
        let upgradeFromVersion: String?
        var adoptPid: Int32?
        var staleServeStarts: [Int32: Double] = [:]
    }

    private func scanDefaultPorts(_ bundledVersion: String?, expectedCwd: String, ssgPath: String) -> ScanResult {
        if SsgPath.isMAS {
            return ScanResult(adoptPort: nil, staleServePids: [], upgradeFromVersion: nil)
        }
        var stale = Set<Int32>()
        var starts: [Int32: Double] = [:]
        let ownPid = checkPidLiveness(servePidPath()).pid
        let normalizedExpectedCwd = (expectedCwd as NSString).standardizingPath
        for p in ports {
            if !probePort(p) { continue }
            let info = probeServe(p)
            let cwdMatches: Bool? = info?.pid.flatMap { ProcQuery.processCwd($0) }.map {
                ($0 as NSString).standardizingPath == normalizedExpectedCwd
            }
            let pid = info?.pid ?? readServePidIfAlive()
            let decision = ServeLifecyclePolicy.classifyServe(
                bundledVersion: bundledVersion, liveVersion: info?.version, cwdMatches: cwdMatches,
                isOwnedByThisInstall: pid != nil && pid == ownPid, isMAS: false)
            switch decision {
            case .adopt:
                if let refusal = adoptRefusal(
                    what: "serve on :\(p)", pid: pid, ssgPath: ssgPath, port: p, job: (Self.serveLaunchdLabel, launchdServeJobState))
                {
                    logNotAdopted(what: "serve on :\(p)", refusal: refusal)
                    continue
                }
                return ScanResult(adoptPort: p, staleServePids: [], upgradeFromVersion: nil, adoptPid: pid)
            case .adoptForUpgrade:
                if let refusal = adoptRefusal(
                    what: "serve on :\(p)", pid: pid, ssgPath: ssgPath, port: p, job: (Self.serveLaunchdLabel, launchdServeJobState))
                {
                    logNotAdopted(what: "serve on :\(p)", refusal: refusal)
                    continue
                }
                return ScanResult(
                    adoptPort: p, staleServePids: [], upgradeFromVersion: info?.version, adoptPid: pid)
            case .reap:
                if let pid {
                    let startBefore = processStartMsOf(pid)
                    if let why = serveReapRefusal(pid: pid, port: p, ownPid: ownPid) {
                        Log.line(
                            "serve on :\(p) names PID=\(pid), but \(why) — not signalled, not adopted, leaving it alone")
                        continue
                    }
                    guard let startMs = startBefore else {
                        Log.line("serve on :\(p) PID=\(pid): the start time is not readable — not signalled, leaving it alone")
                        continue
                    }
                    guard let startAfter = processStartMsOf(pid), abs(startAfter - startMs) <= 1500 else {
                        Log.line("serve on :\(p) PID=\(pid) changed during the proof (pid reuse) — not signalled, leaving it alone")
                        continue
                    }
                    starts[pid] = startMs
                    if cwdMatches == false {
                        Log.line(
                            "serve on :\(p) PID=\(pid) is rooted at a different folder than \(normalizedExpectedCwd) — treating as stale, not adopting"
                        )
                    }
                    stale.insert(pid)
                }
            case .leaveAlone:
                if let pid {
                    Log.line("serve on :\(p) PID=\(pid) is not owned by this install (foreign home) — leaving it alone")
                }
            }
        }
        return ScanResult(
            adoptPort: nil, staleServePids: Array(stale), upgradeFromVersion: nil, staleServeStarts: starts)
    }

    func serveReapRefusal(pid: Int32, port: Int, ownPid: Int32?) -> String? {
        guard pid > 1, pid != ProcessInfo.processInfo.processIdentifier else {
            return "this pid is not a serve of another process"
        }
        if pid == ownPid, ProcQuery.pidFileHolderReused(servePidPath(), pid) {
            return "the holder of this pid started after servd.pid was written"
        }
        guard listeningPids(onPort: port).contains(pid) else {
            return "this pid does not hold the listening socket on the port"
        }
        guard let cmdline = processCmdlineOf(pid), WorkspaceNS.isSsgServeCmdline(cmdline) else {
            return "the command line of this pid is not readable or is not an ssg serve"
        }
        return nil
    }

    func reapStaleCohort(
        _ staleServePids: [Int32], anchor: String? = nil, shellCommitUnix: Int64 = 0,
        provenStartMs: [Int32: Double] = [:]
    ) {
        for pid in staleServePids {
            if !provenStartMs.isEmpty {
                guard let proven = provenStartMs[pid], let now = processStartMsOf(pid), abs(now - proven) <= 1500 else {
                    Log.line("stale serve PID=\(pid) is not proven or changed since the proof (pid reuse) — not signalled")
                    continue
                }
            }
            if kill(pid, SIGTERM) == 0 {
                Log.line("reaped version-mismatched ssg serve PID=\(pid)")
            } else {
                Log.line("could not reap stale serve PID=\(pid): errno=\(errno)")
            }
        }
        let servd = checkPidLiveness(servePidPath())
        if let recorded = servd.pid, servd.liveness != .dead, !staleServePids.contains(recorded) {
            Log.line("reapStaleCohort: servd.pid names a live serve PID=\(recorded) that was not reaped — keeping the file")
        } else {
            unlinkIfExists(servePidPath())
        }
        let hash = WorkspaceNS.workspaceHash(anchor: anchor)
        let daemonPidPath = WorkspaceNS.daemonPidPath(hash)
        let check = checkPidLiveness(daemonPidPath)
        var daemonStillUntouchable = false
        let cohortSock = WorkspaceNS.daemonSocketPath(hash)
        if check.liveness == .alive, let pid = check.pid, shellCommitUnix > 0,
            let daemonUnix = Self.daemonCommitUnix(socketPath: cohortSock, pid: pid), daemonUnix >= shellCommitUnix
        {
            Log.line(
                "reapStaleCohort: daemon PID=\(pid) build \(daemonUnix) is not older than the shell ssg build \(shellCommitUnix) — keeping it"
            )
            daemonStillUntouchable = true
        } else if check.liveness == .alive, let pid = check.pid, SsgPath.isMAS, !masRecordsDaemon(pid) {
            Log.line("reapStaleCohort: daemon PID=\(pid) is not recorded by this install — leaving it alone")
            daemonStillUntouchable = true
        } else if check.liveness == .alive, let pid = check.pid {
            if kill(pid, SIGTERM) == 0 {
                Log.line("reaped stale eval daemon PID=\(pid) (paired with mismatched serve)")
            } else {
                Log.line("could not reap stale daemon PID=\(pid): errno=\(errno)")
                daemonStillUntouchable = true
            }
        }
        if daemonStillUntouchable || check.liveness == .unsignalable
            || (check.liveness != .alive && WorkspaceNS.socketAnswers(cohortSock))
        {
            Log.line("reapStaleCohort: leaving daemon socket/pid files in place (live owner not terminated)")
            return
        }
        unlinkIfExists(cohortSock)
        unlinkIfExists(daemonPidPath)
    }

    static func daemonCommitUnix(socketPath: String, pid: Int32) -> Int64? {
        guard let raw = try? String(contentsOfFile: socketPath + ".build", encoding: .utf8),
            let obj = JSON.parse(raw.trimmingCharacters(in: .whitespacesAndNewlines)) as? [String: Any],
            let recorded = obj["pid"] as? NSNumber, recorded.int32Value == pid
        else { return nil }
        let unix = DowngradePolicy.commitUnix(from: obj["commit_unix"])
        return unix > 0 ? unix : nil
    }

    func postReexec(port: Int, operationId: String, binaryPath: String, timeoutMs: Int = 3000) -> Int? {
        postReexecResponse(port: port, operationId: operationId, binaryPath: binaryPath, timeoutMs: timeoutMs)?.status
    }

    func postReexecResponse(
        port: Int, operationId: String, binaryPath: String, timeoutMs: Int = 3000
    ) -> (status: Int, error: String?)? {
        guard let u = URL(string: "http://127.0.0.1:\(port)/api/internal/reexec") else { return nil }
        var req = URLRequest(url: u)
        req.httpMethod = "POST"
        req.timeoutInterval = Double(timeoutMs) / 1000.0
        req.setValue("application/json", forHTTPHeaderField: "Content-Type")
        let token = dashboardCredential(forPort: port)
        if !token.isEmpty { req.setValue(token, forHTTPHeaderField: "X-SigmaShake-Token") }
        let body: [String: Any] = ["operation_id": operationId, "binary_path": binaryPath]
        req.httpBody = try? JSONSerialization.data(withJSONObject: body)
        let sem = DispatchSemaphore(value: 0)
        var result: (status: Int, error: String?)?
        let task = URLSession.shared.dataTask(with: req) { data, response, _ in
            if let http = response as? HTTPURLResponse {
                let obj = data.flatMap { JSON.parse(String(decoding: $0, as: UTF8.self)) } as? [String: Any]
                result = (http.statusCode, obj?["error"] as? String)
            }
            sem.signal()
        }
        task.resume()
        _ = sem.wait(timeout: .now() + Double(timeoutMs) / 1000.0 + 0.5)
        return result
    }

    private func waitForVersionMatch(port: Int, expected: String, timeoutMs: Int) -> Bool {
        let attempts = max(1, timeoutMs / 300)
        for _ in 0..<attempts {
            if probeServe(port)?.version == expected { return true }
            usleep(300_000)
        }
        return probeServe(port)?.version == expected
    }

    private func respawnServe(port: Int, waitAttempts: Int, generation: Int) -> SpawnedChild? {
        guard let ssgPath = SsgPath.resolve() else {
            Log.line("reconcile: cannot respawn ssg serve on :\(port) — ssg binary no longer resolves")
            return nil
        }
        lock.lock()
        let cwd = currentGovernedRoot
        let stoppedBefore = stopGeneration != generation
        lock.unlock()
        if stoppedBefore {
            Log.line("reconcile: respawn of ssg serve on :\(port) skipped — stop() came first")
            return nil
        }
        var env = SsgPath.env()
        env["SSG_SUPERVISOR"] = "desktop-mac"
        if SsgPath.isMAS, let cwd = cwd { env["SSG_PROJECT_CWD"] = cwd }
        let outcome = spawnLongLived(
            label: "ssg serve (reconcile respawn)", ssgPath: ssgPath,
            args: ["serve", "--port", String(port)], env: env, cwd: cwd,
            onExit: { [weak self] pid in self?.serveExited(pid: pid) })
        guard let proc = outcome.process else {
            Log.line("reconcile: respawn ssg serve on :\(port) failed: \(Self.text(outcome.error?.detail, or: "<no detail>"))")
            return nil
        }
        lock.lock()
        respawningServe = proc
        lock.unlock()
        rearmWatchdog()
        let ready = waitForPort(port, attempts: waitAttempts, ownerPid: proc.processIdentifier)
        lock.lock()
        respawningServe = nil
        lock.unlock()
        guard ready else {
            terminateServe(pid: proc.processIdentifier, handle: proc)
            Log.line("reconcile: respawned ssg serve on :\(port) did not become ready in time — the port stays revoked")
            return nil
        }
        lock.lock()
        if stopGeneration != generation {
            lock.unlock()
            terminateServe(pid: proc.processIdentifier, handle: proc)
            Log.line("reconcile: respawned ssg serve on :\(port) ended — stop() came while it started")
            return nil
        }
        serveProcess = proc
        let daemonPID = _handles?.daemonPID
        _handles = DaemonHandles(dashboardPort: port, adopted: false, daemonPID: daemonPID, servePID: proc.processIdentifier)
        let wasRevoked = portRevoked
        portRevoked = false
        lock.unlock()
        if wasRevoked { portStateChanged?(false) }
        if !proc.isRunning { serveExited(pid: proc.processIdentifier) }
        rearmWatchdog(onlyIfChanged: true)
        recordOwnedServe(proc.processIdentifier)
        Log.line("reconcile: respawned ssg serve on :\(port) pid=\(proc.processIdentifier)")
        return proc
    }

    private func recycleOwnChild(port: Int, pid: Int32) {
        Log.line("reconcile: recycling own ssg serve pid=\(pid) on :\(port) (bundled version moved on, reexec unavailable)")
        lock.lock()
        let handle = serveProcess
        let generation = stopGeneration
        let wasRevoked = portRevoked
        portRevoked = true
        lock.unlock()
        if !wasRevoked { portStateChanged?(true) }
        terminateServe(pid: pid, handle: handle)
        _ = waitForPidExit(pid, timeoutMs: Self.reconcileWaitMs)
        waitForPortReleaseBestEffort(port, timeoutMs: Self.reconcileWaitMs)
        _ = respawnServe(port: port, waitAttempts: respawnWaitAttempts, generation: generation)
    }

    private func serveExited(pid: Int32) {
        lock.lock()
        guard serveProcess?.processIdentifier == pid, _handles != nil, !portRevoked else {
            lock.unlock()
            return
        }
        portRevoked = true
        lock.unlock()
        Log.line("ssg serve pid=\(pid) exited — the port is revoked until a proven start or respawn")
        portStateChanged?(true)
    }

    func recordAdoptedServePid(_ pid: Int32?, daemonPid: Int32?) {
        let startMs = pid.flatMap { processStartMsOf($0) }
        lock.lock()
        adoptedServePid = pid
        adoptedServeStartMs = startMs
        adoptedDaemonPid = daemonPid
        lock.unlock()
    }

    func adoptedServeGone() -> Bool {
        lock.lock()
        let adopted = _handles?.adopted == true
        let pid = adoptedServePid
        let recorded = adoptedServeStartMs
        lock.unlock()
        guard adopted, let pid, pid > 1 else { return false }
        if kill(pid, 0) != 0, errno != EPERM { return true }
        guard let recorded, let now = processStartMsOf(pid) else { return false }
        return abs(now - recorded) > 1500
    }

    @discardableResult
    func revokeIfAdoptedServeGone() -> Bool {
        guard adoptedServeGone() else { return isPortRevoked }
        revokeAdoptedPort(reason: "the adopted ssg serve is gone")
        return true
    }

    func adoptedPortForeignOwned() -> Bool {
        lock.lock()
        let adopted = _handles?.adopted == true
        let spawned = adopted ? nil : serveProcess
        let pid = adopted ? adoptedServePid : spawned?.processIdentifier
        let port = _handles?.dashboardPort
        let revoked = portRevoked
        lock.unlock()
        guard !revoked, let pid, pid > 1, let port else { return false }
        if let spawned, !spawned.isRunning { return false }
        let holders = listeningPids(onPort: port)
        return !holders.isEmpty && !holders.contains(pid)
    }

    @discardableResult
    func revokeIfAdoptedPortForeignOwned() -> Bool {
        guard adoptedPortForeignOwned() else { return isPortRevoked }
        revokeAdoptedPort(reason: "another process owns the loopback port of the ssg serve")
        return true
    }

    private func revokeAdoptedPort(reason: String) {
        lock.lock()
        let already = portRevoked
        portRevoked = true
        lock.unlock()
        if !already {
            Log.line("\(reason) — the port is revoked until a proven start")
            portStateChanged?(true)
        }
    }

    var rawHandles: DaemonHandles? {
        lock.lock()
        defer { lock.unlock() }
        return _handles
    }

    var spawnedServeRunning: Bool? {
        lock.lock()
        let serve = serveProcess
        lock.unlock()
        return serve?.isRunning
    }

    private func noteOnce(_ key: String) -> Bool {
        lock.lock()
        defer { lock.unlock() }
        return downgradeNoticeKeys.insert(key).inserted
    }

    private func hasNotice(_ key: String) -> Bool {
        lock.lock()
        defer { lock.unlock() }
        return downgradeNoticeKeys.contains(key)
    }

    enum ReconcileDecision: Equatable {
        case reexec
        case keepEqual
        case keepNotNewer
        case keepUnordered
    }

    static func isLocalDevBuild(_ version: String) -> Bool {
        version.hasPrefix("0.0.0-dev")
    }

    static func reconcileDecision(live: String, bundled: String) -> ReconcileDecision {
        if live == bundled { return .keepEqual }
        if isLocalDevBuild(bundled) { return .keepUnordered }
        guard let first = live.first, first.isNumber else { return .reexec }
        let order = SemVer.compare(numericCore(bundled), numericCore(live))
        if order > 0 { return .reexec }
        if order == 0, !hasPrerelease(bundled), hasPrerelease(live) { return .reexec }
        return .keepNotNewer
    }

    static func numericCore(_ version: String) -> String {
        String(version.prefix { $0 != "-" && $0 != "+" })
    }

    static func hasPrerelease(_ version: String) -> Bool {
        version.contains("-")
    }

    @discardableResult
    func reconcileVersion() -> Bool {
        lastReconcileError = nil
        rebindHandoffSuccessor()
        guard let port = handles?.dashboardPort else { return false }
        guard let ssgPath = SsgPath.resolve() else { return false }
        let bundled = cachedBundledIdentity(ssgPath)
        guard let bundledVersion = bundled.version else { return false }
        guard let info = probeServe(port), let livePid = info.pid, livePid > 0,
            let liveVersion = info.version, !liveVersion.isEmpty
        else { return false }
        if liveVersion == bundledVersion { return false }
        if SsgPath.isMAS, handles?.servePID != livePid {
            if noteOnce("mas-foreign:\(livePid)@\(liveVersion)") {
                Log.line(
                    "reconcile: serve pid=\(livePid) on :\(port) is not our child — MAS leaves it alone")
            }
            return false
        }
        let identity = DowngradePolicy.identity(
            liveVersion: liveVersion, liveCommitUnix: info.commitUnix,
            bundledVersion: bundledVersion, bundledCommitUnix: bundled.commitUnix)
        if !DowngradePolicy.overrideEnabled() {
            if info.commitUnix > 0 && bundled.commitUnix > 0 {
                if DowngradePolicy.decide(live: info.commitUnix, target: bundled.commitUnix) == .refuse {
                    if noteOnce("refuse:" + identity) {
                        Log.line(
                            DowngradePolicy.refusalLine(
                                liveVersion: liveVersion, liveCommitUnix: info.commitUnix,
                                bundledVersion: bundledVersion, bundledCommitUnix: bundled.commitUnix))
                    }
                    return false
                }
            } else {
                switch Self.reconcileDecision(live: liveVersion, bundled: bundledVersion) {
                case .reexec, .keepEqual: break
                case .keepNotNewer, .keepUnordered:
                    let key = "\(livePid)@\(liveVersion)->\(bundledVersion)"
                    lock.lock()
                    let alreadyNoticed = noReexecNoticeKey == key
                    noReexecNoticeKey = key
                    lock.unlock()
                    if !alreadyNoticed {
                        Log.line(
                            "reconcile: ssg on :\(port) pid=\(livePid) is v\(liveVersion), bundled is v\(bundledVersion) — bundled is not newer or cannot be ordered, keeping the live serve"
                        )
                    }
                    return false
                }
            }
        }
        if hasNotice("host:" + identity) { return false }

        lock.lock()
        if let last = lastReconcileActionAt, Date().timeIntervalSince(last) < Self.reconcileMinActionInterval {
            lock.unlock()
            return false
        }
        lastReconcileActionAt = Date()
        let ourServePID = _handles?.servePID
        lock.unlock()

        let isOwnChild = ourServePID != nil && ourServePID == livePid
        Log.line(
            "reconcile: ssg on :\(port) pid=\(livePid) reports v\(liveVersion), bundled is v\(bundledVersion) (own child=\(isOwnChild)) — reconciling"
        )

        if !isOwnChild,
            let refusal = adoptRefusal(
                what: "serve on :\(port)", pid: livePid, ssgPath: ssgPath, port: port,
                job: (Self.serveLaunchdLabel, launchdServeJobState))
        {
            let message =
                "the serve on :\(port) (pid \(livePid)) failed the identity check before the reexec request (\(refusal.why)) — no request sent"
            lastReconcileError = message
            Log.line("reconcile: \(message)")
            return false
        }

        let operationId = UUID().uuidString
        let reexecResponse = postReexecResponse(port: port, operationId: operationId, binaryPath: ssgPath)
        let reexecStatus = reexecResponse?.status
        let reexecError = reexecResponse?.error

        switch reexecStatus {
        case 202:
            if waitForVersionMatch(port: port, expected: bundledVersion, timeoutMs: Self.reconcileWaitMs) {
                Log.line("reconcile: reexec accepted — ssg on :\(port) now v\(bundledVersion)")
                return true
            }
            Log.line(
                "reconcile: reexec accepted (pid=\(livePid)) but version did not change within \(Self.reconcileWaitMs)ms"
            )
            guard isOwnChild else {
                lastReconcileError =
                    "stale dashboard on :\(port) (pid \(livePid), version \(liveVersion)) accepted a reexec but never came up on v\(bundledVersion)"
                return false
            }
            recycleOwnChild(port: port, pid: livePid)
            return true
        case 404, 405:
            if isOwnChild {
                recycleOwnChild(port: port, pid: livePid)
            } else {
                let key = "\(livePid)@\(liveVersion)->\(bundledVersion)"
                lock.lock()
                let alreadyNoticed = noReexecNoticeKey == key
                noReexecNoticeKey = key
                lock.unlock()
                if !alreadyNoticed {
                    Log.line(
                        "reconcile: ssg serve pid=\(livePid) on :\(port) is v\(liveVersion), bundled is v\(bundledVersion), and it has no reexec route (HTTP \(reexecStatus!)) — keeping it running (terminal sessions); use \"Quit and Stop SSG\" to move to the bundled build"
                    )
                }
            }
            return true
        case 409 where reexecError == "downgrade_refused":
            if noteOnce("host:" + identity) {
                Log.line(
                    "reconcile: ssg on :\(port) pid=\(livePid) refused the reexec to bundled v\(bundledVersion) (commit \(bundled.commitUnix)) — downgrade_refused; keeping live v\(liveVersion)"
                )
            }
            return false
        case 409:
            Log.line("reconcile: reexec on :\(port) pid=\(livePid) returned 409 (operation in flight) — retrying next tick")
            return false
        case 401, 403:
            Log.line("reconcile: reexec on :\(port) pid=\(livePid) returned \(reexecStatus!) (auth) — leaving cohort alone")
            return false
        case nil:
            Log.line("reconcile: reexec on :\(port) pid=\(livePid) had no response (transport failure) — leaving cohort alone this tick")
            return false
        default:
            Log.line("reconcile: reexec on :\(port) pid=\(livePid) returned unexpected \(reexecStatus!) — leaving cohort alone")
            return false
        }
    }

    struct SpawnOutcome {
        let process: SpawnedChild?
        let error: SpawnDiagnostics.FormattedError?
    }

    func spawnLongLived(
        label: String,
        ssgPath: String,
        args: [String],
        env: [String: String],
        cwd: String? = nil,
        onExit: ((_ pid: Int32) -> Void)? = nil
    ) -> SpawnOutcome {
        let pre = SpawnDiagnostics.preflight(ssgPath)
        if !pre.ok {
            let formatted = SpawnDiagnostics.format(
                label: label, path: ssgPath, args: args, cwd: nil,
                errorText: Self.text(pre.detail, or: "preflight failed"), preflight: pre
            )
            return SpawnOutcome(process: nil, error: formatted)
        }
        if let bad = SsgSignatureCheck.refusal(path: ssgPath, after: pre) {
            let formatted = SpawnDiagnostics.format(
                label: label, path: ssgPath, args: args, cwd: nil,
                errorText: Self.text(bad.detail, or: "bad signature"), preflight: bad
            )
            return SpawnOutcome(process: nil, error: formatted)
        }

        var spawnCwd: String? = nil
        if let cwd {
            if Self.directoryExists(cwd) {
                spawnCwd = cwd
            } else {
                let home = Paths.homeDir()
                Log.line("\(label): the working directory \(cwd) does not exist; using the home folder \(home)")
                guard Self.directoryExists(home) else {
                    let why = "the working directory \(cwd) does not exist, and the home folder \(home) does not exist"
                    return SpawnOutcome(
                        process: nil,
                        error: SpawnDiagnostics.format(
                            label: label, path: ssgPath, args: args, cwd: cwd, errorText: why, preflight: pre))
                }
                spawnCwd = home
            }
        }

        Self.purgeLegacyChildLogs()
        let sink = Self.childOutputSink(isMAS: SsgPath.isMAS, keepSessions: KeepSessionsSetting.isOn)
        let outPipe: Pipe? = sink == .pipes ? Pipe() : nil
        let errPipe: Pipe? = sink == .pipes ? Pipe() : nil
        var nullFd: Int32 = -1
        if sink != .pipes {
            nullFd = open("/dev/null", O_WRONLY | O_CLOEXEC)
            if nullFd < 0 {
                let why = "cannot open /dev/null: \(String(cString: strerror(errno))) (errno \(errno))"
                return SpawnOutcome(
                    process: nil,
                    error: SpawnDiagnostics.format(
                        label: label, path: ssgPath, args: args, cwd: nil, errorText: why, preflight: pre))
            }
        }
        defer { if nullFd >= 0 { close(nullFd) } }
        var outFd = nullFd
        var errFd = nullFd
        if let outPipe, let errPipe {
            for end in [
                outPipe.fileHandleForReading, outPipe.fileHandleForWriting,
                errPipe.fileHandleForReading, errPipe.fileHandleForWriting,
            ] {
                _ = fcntl(end.fileDescriptor, F_SETFD, FD_CLOEXEC)
            }
            outFd = outPipe.fileHandleForWriting.fileDescriptor
            errFd = errPipe.fileHandleForWriting.fileDescriptor
            attachLineLogger(outPipe.fileHandleForReading, prefix: "[\(label) stdout]", keeping: outPipe)
            attachLineLogger(errPipe.fileHandleForReading, prefix: "[\(label) stderr]", keeping: errPipe)
        } else {
            Log.line("\(label) output -> /dev/null (kept session: no pipe that can break, no raw file)")
        }

        let process: ExactChild
        do {
            let pid = try ExactSpawn.spawn(
                executable: ExactSpawn.absolutePath(ssgPath), args: args, env: env, cwd: spawnCwd,
                stdout: outFd, stderr: errFd, ownProcessGroup: true)
            process = ExactChild(pid: pid) { code in
                Log.line("\(label) exited code=\(code)")
                onExit?(pid)
            }
            for pipe in [outPipe, errPipe].compactMap({ $0 }) { try? pipe.fileHandleForWriting.close() }
        } catch {
            for pipe in [outPipe, errPipe].compactMap({ $0 }) {
                pipe.fileHandleForReading.readabilityHandler = nil
                try? pipe.fileHandleForReading.close()
                try? pipe.fileHandleForWriting.close()
            }
            let formatted = SpawnDiagnostics.format(
                label: label, path: ssgPath, args: args, cwd: nil,
                errorText: "\(error)", preflight: pre
            )
            return SpawnOutcome(process: nil, error: formatted)
        }
        if sink == .pipes {
            pipeBoundChildren.mutate { children in
                children.removeAll { !$0.isRunning }
                children.append(process)
            }
        }
        if let why = runningIdentityRefusal(process.processIdentifier, SsgSignatureCheck.lane(for: ssgPath)) {
            let pid = process.processIdentifier
            Log.line(
                "\(label) pid=\(pid) failed the code identity check of the running process: \(why) — ended, not used"
            )
            process.sendSignal(SIGKILL)
            if !awaitExit(process) {
                Log.line("\(label) pid=\(pid) did not exit within 1 s after SIGKILL; not waiting longer")
            }
            let refused = SpawnDiagnostics.Preflight(
                ok: false, path: ssgPath, reason: "bad-running-identity",
                detail:
                    "the running process of \(ssgPath) failed the code identity check (\(why)). The app ended the process and does not use it. Reinstall SigmaShake Desktop from the signed installer.",
                size: pre.size, mtimeMs: pre.mtimeMs, headBytesHex: pre.headBytesHex,
                looksExecutable: pre.looksExecutable)
            return SpawnOutcome(
                process: nil,
                error: SpawnDiagnostics.format(
                    label: label, path: ssgPath, args: args, cwd: nil,
                    errorText: Self.text(refused.detail, or: "bad running identity"), preflight: refused))
        }
        return SpawnOutcome(process: process, error: nil)
    }

    func adoptRefusal(
        what: String, pid: Int32?, ssgPath: String, port: Int?, socketPath: String? = nil,
        job: (label: String, state: () -> LaunchdJob)
    ) -> AdoptRefusal? {
        let listeners: (() -> Set<Int32>)? = port.map { port in { self.listeningPids(onPort: port) } }
        let peer: (() -> Int32?)? = socketPath.map { path in { WorkspaceNS.socketPeerPid(path) } }
        guard
            let why = SsgRunningCodeCheck.adoptRefusalReason(
                pid: pid, ssgPath: ssgPath, executablePath: processExecutablePath, listeners: listeners,
                peer: peer)
        else { return nil }
        var executable: String?
        var label: String?
        if let pid, pid > 0 {
            executable = processExecutablePath(pid)
            if !SsgPath.isMAS, case .pid(let running) = job.state(), running == pid { label = job.label }
        }
        let refusal = AdoptRefusal(why: why, pid: pid, executable: executable, jobLabel: label)
        Log.line("refused to adopt \(what) \(refusal.subject): \(why)")
        return refusal
    }

    struct AdoptRefusal {
        let why: String
        let pid: Int32?
        let executable: String?
        let jobLabel: String?

        var subject: String {
            var parts: [String] = []
            if let pid { parts.append("pid=\(pid)") }
            if let executable { parts.append("runs \(executable)") }
            if let jobLabel { parts.append("launchd job \(jobLabel)") }
            return parts.isEmpty ? "(process not known)" : "(" + parts.joined(separator: ", ") + ")"
        }
    }

    private func logNotAdopted(what: String, refusal: AdoptRefusal) {
        Log.line("\(what) \(refusal.subject) is not adopted and not signalled — a new cohort starts on a free port")
    }

    private func adoptRefusedError(what: String, refusal: AdoptRefusal) -> SupervisorError {
        var hint = "Quit the process, then start the app again, or reinstall SigmaShake Desktop from the signed installer."
        if let label = refusal.jobLabel {
            hint = "launchd runs it as the job \(label). Stop that job (launchctl bootout gui/\(getuid())/\(label)), then start the app again."
        }
        return SupervisorError(
            kind: .spawnFailed, stage: .daemonSpawnFailed,
            detail:
                "SigmaShake Desktop did not adopt the running ssg \(what) \(refusal.subject): the identity check of the process failed (\(refusal.why)). The app does not use an ssg process that it cannot prove. \(hint)"
        )
    }

    private func waitUntilGone(_ pid: Int32, seconds: Double) {
        let deadline = Date().addingTimeInterval(seconds)
        while kill(pid, 0) == 0, Date() < deadline { usleep(100_000) }
    }

    enum ChildOutputSink: Equatable {
        case pipes
        case discard
    }

    static func childOutputSink(isMAS: Bool, keepSessions: Bool) -> ChildOutputSink {
        ServeLifecyclePolicy.bindsChildren(isMAS: isMAS, keepSessions: keepSessions) ? .pipes : .discard
    }

    static func legacyChildLogPaths() -> [String] {
        let dir = (Paths.sigmashakeHome() as NSString).appendingPathComponent("logs")
        return ["desktop-ssg-serve.log", "desktop-ssg-daemon.log"].flatMap { name -> [String] in
            let path = (dir as NSString).appendingPathComponent(name)
            return [path, path + ".1"]
        }
    }

    static func purgeLegacyChildLogs() {
        for path in legacyChildLogPaths() { unlink(path) }
    }

    struct ChildLineAssembler {
        private static let keptBytes = Log.maxLineBytes + 1
        private var buffer = Data()

        mutating func feed(_ chunk: Data) -> [String] {
            var lines: [String] = []
            var rest = chunk
            while !rest.isEmpty {
                if let newline = rest.firstIndex(of: UInt8(ascii: "\n")) {
                    keep(rest[rest.startIndex..<newline])
                    if let line = takeLine() { lines.append(line) }
                    rest = rest[(newline + 1)...]
                } else {
                    keep(rest)
                    rest = Data()
                }
            }
            return lines
        }

        mutating func finish() -> String? { takeLine() }

        private mutating func keep(_ part: Data) {
            let room = Self.keptBytes - buffer.count
            if room > 0 { buffer.append(part.prefix(room)) }
        }

        private mutating func takeLine() -> String? {
            defer { buffer.removeAll() }
            if buffer.last == UInt8(ascii: "\r") { buffer.removeLast() }
            let line = String(decoding: buffer, as: UTF8.self)
            return line.isEmpty ? nil : line
        }
    }

    private func attachLineLogger(_ handle: FileHandle, prefix: String, keeping owner: AnyObject) {
        let assembler = Locked(ChildLineAssembler())
        handle.readabilityHandler = { [owner] h in
            _ = owner
            let chunk = h.availableData
            if chunk.isEmpty {
                assembler.mutate { if let line = $0.finish() { Log.line("\(prefix) \(line)") } }
                h.readabilityHandler = nil
                return
            }
            assembler.mutate { acc in
                for line in acc.feed(chunk) { Log.line("\(prefix) \(line)") }
            }
        }
    }

    var pipeBoundChildrenRunning: Bool {
        pipeBoundChildren.mutate { children in children.removeAll { !$0.isRunning } }
        return !pipeBoundChildren.value.isEmpty
    }

    private func isPipeBound(_ process: SpawnedChild?) -> Bool {
        guard let process else { return false }
        return pipeBoundChildren.value.contains { $0 === process }
    }

    func start() throws -> DaemonHandles {
        lock.lock()
        let startGeneration = stopGeneration
        lock.unlock()
        let lifecycle = readLifecycleMarker()
        Log.line("lifecycle marker: \(lifecycle.detail)")
        if !lifecycle.mayAdoptOrSpawn {
            throw SupervisorError(
                kind: .lifecycleBlocked, stage: .daemonFailed,
                detail: lifecycleBlockedDetail(lifecycle)
            )
        }
        guard let ssgPath = SsgPath.resolveUnverified() else {
            throw SupervisorError(
                kind: .notFound, stage: .ssgNotFound,
                detail: "Bundled `ssg` binary is missing and none was found on PATH or in ~/.sigmashake/bin."
            )
        }
        if let bad = SsgSignatureCheck.refusal(path: ssgPath, after: SpawnDiagnostics.preflight(ssgPath)) {
            let formatted = SpawnDiagnostics.format(
                label: "ssg", path: ssgPath, args: [], cwd: nil,
                errorText: Self.text(bad.detail, or: "bad signature"), preflight: bad)
            throw SupervisorError(kind: .spawnFailed, stage: .daemonSpawnFailed, detail: formatted.detail)
        }
        if let prior = heldGovernedScope {
            SecurityScopedBookmarks.endAccess(prior)
            heldGovernedScope = nil
        }
        var env = SsgPath.env()
        env["SSG_SUPERVISOR"] = "desktop-mac"
        var governedCwd: String? = Paths.homeDir()
        if let root = SecurityScopedBookmarks.primaryGovernedPath() {
            if SsgPath.isMAS {
                if let scoped = SecurityScopedBookmarks.beginAccess(path: root) {
                    heldGovernedScope = scoped
                    governedCwd = root
                    env["SSG_PROJECT_CWD"] = root
                    Log.line("MAS: rooting ssg daemon/serve at governed folder \(root)")
                }
            } else {
                governedCwd = root
                Log.line("rooting ssg daemon/serve at governed folder \(root)")
            }
        }

        let bundledVersion = cachedBundledSsgVersion(ssgPath)
        let anchorCwd = governedCwd ?? Paths.homeDir()
        let scan = scanDefaultPorts(bundledVersion, expectedCwd: anchorCwd, ssgPath: ssgPath)
        if let adoptPort = scan.adoptPort {
            if let from = scan.upgradeFromVersion {
                Log.line(
                    "adopted running ssg serve v\(from) on :\(adoptPort) (bundled is v\(Self.text(bundledVersion, or: "?"))) — not killing it (terminal sessions); asking it to reexec onto the bundled build"
                )
            } else {
                Log.line("adopted existing ssg serve (v\(Self.text(bundledVersion, or: "?"))) on :\(adoptPort)")
            }
            Telemetry.shared.record(.daemonAdopted, daemonHealthy: true)
            let h = DaemonHandles(
                dashboardPort: adoptPort, adopted: true,
                daemonPID: nil, servePID: nil)
            setHandles(h, daemon: nil, serve: nil, governedRoot: governedCwd)
            let adoptedDaemon = checkPidLiveness(WorkspaceNS.daemonPidPath(WorkspaceNS.workspaceHash(anchor: anchorCwd)))
            recordAdoptedServePid(
                scan.adoptPid, daemonPid: adoptedDaemon.liveness == .alive ? adoptedDaemon.pid : nil)
            applyKeepSessions()
            reconcileVersion()
            return h
        }
        let stalePids = scan.staleServePids
        if SsgPath.isMAS, let own = masOwnLeftoverServePid(bundledSsg: ssgPath) {
            Log.line("MAS: reaping own leftover ssg serve PID=\(own) (recorded in servd.pid, runs the bundled ssg)")
            if reapOwnLeftoverServe(pid: own, anchor: anchorCwd) { usleep(600_000) }
        }
        if !stalePids.isEmpty {
            Log.line(
                "found stale ssg serve(s) \(stalePids.map(String.init).joined(separator: ", ")) not matching bundled v\(Self.text(bundledVersion, or: "?")) — reaping"
            )
            reapStaleCohort(
                stalePids, anchor: anchorCwd, shellCommitUnix: cachedBundledIdentity(ssgPath).commitUnix,
                provenStartMs: scan.staleServeStarts)
            usleep(600_000)
        }

        var daemonReap = reapStaleDaemon(anchor: anchorCwd)
        Log.line("reap daemon: \(daemonReap.status) — \(daemonReap.detail)")
        if daemonReap.status == .blocked {
            throw SupervisorError(
                kind: .staleUnreapable, stage: .daemonFailed,
                detail: staleUnreapableDetail(which: "daemon", pid: daemonReap.pid, reapDetail: daemonReap.detail)
            )
        }
        let serveReap = reapStaleServe()
        Log.line("reap serve: \(serveReap.status) — \(serveReap.detail)")
        if serveReap.status == .blocked {
            throw SupervisorError(
                kind: .staleUnreapable, stage: .daemonFailed,
                detail: staleUnreapableDetail(which: "serve", pid: serveReap.pid, reapDetail: serveReap.detail)
            )
        }

        if daemonReap.status == .live,
            let refusal = adoptRefusal(
                what: "daemon", pid: daemonReap.pid, ssgPath: ssgPath, port: nil,
                socketPath: WorkspaceNS.daemonSocketPath(WorkspaceNS.workspaceHash(anchor: anchorCwd)),
                job: (Self.daemonLaunchdLabel, launchdJobState))
        {
            if refusal.why == SsgRunningCodeCheck.peerMismatchReason {
                Log.line("daemon refused — \(refusal.why), so nothing is signalled")
                throw adoptRefusedError(what: "daemon", refusal: refusal)
            }
            let daemonPidPath = WorkspaceNS.daemonPidPath(WorkspaceNS.workspaceHash(anchor: anchorCwd))
            guard let pid = daemonReap.pid, pid > 1,
                !ProcQuery.pidFileHolderReused(daemonPidPath, pid),
                let cmdline = processCmdlineOf(pid), WorkspaceNS.isSsgDaemonCmdline(cmdline)
            else {
                Log.line("daemon refused — the pid file does not prove an ssg daemon, so nothing is signalled")
                throw adoptRefusedError(what: "daemon", refusal: refusal)
            }
            Log.line("daemon refused — handing it to reapStaleCohort (the never-downgrade guard applies)")
            reapStaleCohort(
                [], anchor: anchorCwd, shellCommitUnix: cachedBundledIdentity(ssgPath).commitUnix)
            waitUntilGone(pid, seconds: 1.5)
            daemonReap = reapStaleDaemon(anchor: anchorCwd)
            Log.line("reap daemon after refusal: \(daemonReap.status) — \(daemonReap.detail)")
            if daemonReap.status == .live || daemonReap.status == .blocked {
                throw adoptRefusedError(what: "daemon", refusal: refusal)
            }
        }

        var spawnedDaemon: SpawnedChild?
        var spawnedDaemonStart: Double?
        if daemonReap.status != .live {
            let outcome = spawnLongLived(
                label: "ssg daemon", ssgPath: ssgPath, args: ["daemon"], env: env, cwd: governedCwd)
            guard let proc = outcome.process else {
                let err = outcome.error
                Log.line("ssg daemon spawn failed:\n\(Self.text(err?.detail, or: "<no detail>"))")
                throw SupervisorError(
                    kind: .spawnFailed, stage: .daemonSpawnFailed,
                    detail: Self.text(err?.detail, or: "ssg daemon spawn failed")
                )
            }
            spawnedDaemon = proc
            spawnedDaemonStart = ProcQuery.processStartTime(proc.processIdentifier)
            if SsgPath.isMAS { recordSpawnedDaemon(proc.processIdentifier) }
            lock.lock()
            inFlightDaemonProcess = proc
            lock.unlock()
            rearmWatchdog()
        }

        func killSpawnedDaemon() {
            lock.lock()
            inFlightDaemonProcess = nil
            lock.unlock()
            guard let d = spawnedDaemon else { return }
            terminateSpawnedDaemon(d)
        }

        var triedPorts = Set<Int>()
        var chosen: (port: Int, proc: SpawnedChild)?
        func stoppedMeanwhile() -> Bool {
            lock.lock()
            defer { lock.unlock() }
            return stopGeneration != startGeneration
        }
        func throwStopped() -> SupervisorError {
            Log.line("start() ended: stop() was called while the serve started")
            return SupervisorError(
                kind: .didNotBind, stage: .daemonFailed,
                detail: "SigmaShake Desktop stopped while ssg serve was starting")
        }
        while chosen == nil {
            if stoppedMeanwhile() {
                killSpawnedDaemon()
                throw throwStopped()
            }
            guard let port = findFreePort(excluding: triedPorts) else {
                killSpawnedDaemon()
                let msg = "No free port for ssg serve in \(ports.map(String.init).joined(separator: ", "))"
                Log.line(msg)
                throw SupervisorError(kind: .didNotBind, stage: .daemonFailed, detail: msg)
            }
            triedPorts.insert(port)

            let serveOutcome = spawnLongLived(
                label: "ssg serve", ssgPath: ssgPath,
                args: ["serve", "--port", String(port)], env: env, cwd: governedCwd,
                onExit: { [weak self] pid in self?.serveExited(pid: pid) }
            )
            guard let serveProc = serveOutcome.process else {
                killSpawnedDaemon()
                let err = serveOutcome.error
                Log.line("ssg serve spawn failed:\n\(Self.text(err?.detail, or: "<no detail>"))")
                throw SupervisorError(
                    kind: .spawnFailed, stage: .daemonSpawnFailed,
                    detail: Self.text(err?.detail, or: "ssg serve spawn failed")
                )
            }
            lock.lock()
            inFlightServeProcess = serveProc
            lock.unlock()
            rearmWatchdog()

            let wait = waitForPortOutcome(
                port, attempts: bindWaitAttempts, ownerPid: serveProc.processIdentifier)
            if wait == .ready {
                chosen = (port, serveProc)
                continue
            }
            lock.lock()
            inFlightServeProcess = nil
            lock.unlock()
            terminateServe(pid: serveProc.processIdentifier, handle: serveProc)
            if stoppedMeanwhile() {
                killSpawnedDaemon()
                throw throwStopped()
            }
            if wait == .foreign {
                Log.line("port :\(port) is held by another process — trying the next free port")
                continue
            }
            killSpawnedDaemon()
            Telemetry.shared.record(.daemonUnhealthy, daemonHealthy: false)
            throw SupervisorError(
                kind: .didNotBind, stage: .daemonFailed,
                detail: "ssg serve did not become ready on :\(port) within 30s, or another process holds that port"
            )
        }
        guard let (port, serveProc) = chosen else { fatalError("unreachable: the loop ends only with a chosen port") }

        Log.line(
            "spawned ssg \(spawnedDaemon != nil ? "daemon + " : "")serve on :\(port)\(spawnedDaemon != nil ? "" : " (adopted live daemon)")"
        )
        Telemetry.shared.record(.daemonSpawned, daemonHealthy: true)
        if spawnedDaemon != nil { Telemetry.shared.recordDaemonSpawn() }
        let liveDaemonPID: Int32? = (daemonReap.status == .live) ? daemonReap.pid : nil
        let h = DaemonHandles(
            dashboardPort: port,
            adopted: false,
            daemonPID: spawnedDaemon.map { $0.processIdentifier } ?? liveDaemonPID,
            servePID: serveProc.processIdentifier
        )
        guard
            setHandles(
                h, daemon: spawnedDaemon, serve: serveProc, governedRoot: governedCwd,
                expectedGeneration: startGeneration, keepGuardingWatchdog: true)
        else {
            terminateServe(pid: serveProc.processIdentifier, handle: serveProc)
            killSpawnedDaemon()
            throw throwStopped()
        }
        lock.lock()
        inFlightDaemonProcess = nil
        inFlightServeProcess = nil
        lock.unlock()
        if !serveProc.isRunning { serveExited(pid: serveProc.processIdentifier) }
        recordOwnedServe(serveProc.processIdentifier)
        if let spawnedDaemon { recordOwnedDaemon(spawnedDaemon.processIdentifier) }
        lock.lock()
        spawnedDaemonSsgPath = ssgPath
        spawnedDaemonStartMs = spawnedDaemonStart
        lock.unlock()
        reconcileVersion()
        return h
    }

    func restartForGovernedFolder() -> DaemonHandles? {
        guard let desired = SecurityScopedBookmarks.primaryGovernedPath() else { return handles }
        lock.lock()
        let current = currentGovernedRoot
        let oldPort = _handles?.dashboardPort
        lock.unlock()
        guard desired != current else { return handles }
        Log.line("re-rooting ssg daemon/serve at governed folder \(desired) (was \(Self.text(current, or: "default")))")
        stop()
        terminateOrphanDaemon(oldAnchor: current ?? Paths.homeDir())
        if let oldPort {
            for _ in 0..<240 where !Self.isPortBindable(oldPort) { usleep(50_000) }
        }
        do {
            return try start()
        } catch {
            Log.line("MAS re-root start() failed: \(error) — governance re-roots on next launch")
            return nil
        }
    }

    func terminateOrphanDaemon(oldAnchor: String) {
        let hash = WorkspaceNS.workspaceHash(anchor: oldAnchor)
        let pidPath = WorkspaceNS.daemonPidPath(hash)
        let check = checkPidLiveness(pidPath)
        guard check.liveness == .alive, let pid = check.pid else { return }
        if SsgPath.isMAS, !masRecordsDaemon(pid) {
            Log.line("re-root: daemon PID=\(pid) is not recorded by this install — leaving it alone")
            return
        }
        guard let cmdline = ProcQuery.processCmdline(pid), WorkspaceNS.isSsgDaemonCmdline(cmdline)
        else {
            Log.line("re-root: PID=\(pid) in old bucket is not a provable ssg daemon — leaving it alone")
            return
        }
        if let cwd = ProcQuery.processCwd(pid),
            (cwd as NSString).standardizingPath != (oldAnchor as NSString).standardizingPath
        {
            Log.line("re-root: daemon PID=\(pid) cwd \(cwd) is not the old anchor — leaving it alone")
            return
        }
        Log.line("re-root: terminating old-anchor daemon PID=\(pid)")
        terminateDaemon(pid: pid, handle: nil)
        unlinkIfExists(WorkspaceNS.daemonSocketPath(hash))
        unlinkIfExists(pidPath)
    }

    func detach() {
        if SsgPath.isMAS {
            stop()
            return
        }
        watchdogLock.lock()
        lock.lock()
        let handles = _handles
        let inFlightDaemon = inFlightDaemonProcess
        let inFlightServe = inFlightServeProcess
        let spawnedDaemon = daemonProcess
        let spawnedServe = serveProcess
        stopGeneration += 1
        portRevoked = false
        _handles = nil
        daemonProcess = nil
        serveProcess = nil
        heldGovernedScope = nil
        inFlightDaemonProcess = nil
        inFlightServeProcess = nil
        adoptedServePid = nil
        adoptedServeStartMs = nil
        adoptedDaemonPid = nil
        takenOverServe = nil
        takenOverDaemon = nil
        takenOverDaemonSsgPath = nil
        takenOverDaemonStartMs = nil
        watchedSuccessorPid = nil
        let guardian = watchdog
        watchdog = nil
        lock.unlock()
        watchdogLock.unlock()
        var endedServe = false
        var endedDaemon = false
        if let spawnedServe, spawnedServe.isRunning, isPipeBound(spawnedServe) {
            Log.line("shutdown: serve terminate pid=\(spawnedServe.processIdentifier) (it has pipes; a pipe breaks when the app exits)")
            terminateServe(pid: spawnedServe.processIdentifier, handle: spawnedServe)
            endedServe = true
        }
        if let spawnedDaemon, spawnedDaemon.isRunning, isPipeBound(spawnedDaemon) {
            Log.line("shutdown: daemon terminate pid=\(spawnedDaemon.processIdentifier) (it has pipes; a pipe breaks when the app exits)")
            terminateDaemon(pid: spawnedDaemon.processIdentifier, handle: spawnedDaemon)
            endedDaemon = true
        }
        if let guardian, guardian.isRunning { guardian.terminate() }

        if let inFlightServe, inFlightServe.isRunning {
            Log.line("shutdown: serve terminate pid=\(inFlightServe.processIdentifier) spawned=true in-flight=true (start() had not finished)")
            terminateServe(pid: inFlightServe.processIdentifier, handle: inFlightServe)
        }
        if let inFlightDaemon, inFlightDaemon.isRunning {
            Log.line("shutdown: daemon terminate pid=\(inFlightDaemon.processIdentifier) spawned=true in-flight=true (start() had not finished)")
            terminateDaemon(pid: inFlightDaemon.processIdentifier, handle: inFlightDaemon)
        }
        guard let handles else {
            Log.line("shutdown: no completed handles (start() still in flight or never ran) — nothing to detach")
            return
        }
        let servePid = Self.pidText(handles.servePID, or: "adopted")
        if !endedServe { Log.line("shutdown: leaving ssg serve pid=\(servePid) running (detached)") }
        let daemonPid = Self.pidText(handles.daemonPID, or: "unknown")
        if !endedDaemon { Log.line("shutdown: leaving ssg daemon pid=\(daemonPid) running (detached)") }
    }

    func stop() {
        lock.lock()
        let handles = _handles
        let daemon = daemonProcess
        let serve = serveProcess
        let governedScope = heldGovernedScope
        let inFlightDaemon = inFlightDaemonProcess
        let inFlightServe = inFlightServeProcess
        let daemonAnchor = currentGovernedRoot ?? Paths.homeDir()
        let spawnSsgPath = spawnedDaemonSsgPath
        let spawnStartMs = spawnedDaemonStartMs
        spawnedDaemonSsgPath = nil
        spawnedDaemonStartMs = nil
        let takenOver = takenOverServe
        let takenOverKeptDaemon = takenOverDaemon
        let keptSsgPath = takenOverDaemonSsgPath
        let keptStartMs = takenOverDaemonStartMs
        stopGeneration += 1
        portRevoked = false
        _handles = nil
        daemonProcess = nil
        serveProcess = nil
        heldGovernedScope = nil
        inFlightDaemonProcess = nil
        inFlightServeProcess = nil
        adoptedServePid = nil
        adoptedServeStartMs = nil
        adoptedDaemonPid = nil
        takenOverServe = nil
        takenOverDaemon = nil
        takenOverDaemonSsgPath = nil
        takenOverDaemonStartMs = nil
        watchedSuccessorPid = nil
        watchdog = nil
        lock.unlock()

        SecurityScopedBookmarks.endAccess(governedScope)

        if let inFlightServe, inFlightServe.isRunning {
            Log.line(
                "shutdown: serve terminate pid=\(inFlightServe.processIdentifier) spawned=true in-flight=true (start() had not finished)"
            )
            terminateServe(pid: inFlightServe.processIdentifier, handle: inFlightServe)
        }
        if let inFlightDaemon, inFlightDaemon.isRunning {
            Log.line(
                "shutdown: daemon terminate pid=\(inFlightDaemon.processIdentifier) spawned=true in-flight=true (start() had not finished)"
            )
            let ended = terminateDaemon(pid: inFlightDaemon.processIdentifier, handle: inFlightDaemon)
            if SsgPath.isMAS, ended { clearDaemonRecord() }
        }

        guard let handles else {
            Log.line("shutdown: no completed handles (start() still in flight or never ran) — in-flight reap above is the only teardown available")
            return
        }
        let isMAS = SsgPath.isMAS
        if handles.adopted {
            if let owned = takenOver, ChildLifetime.isSame(owned) {
                Log.line("shutdown: serve terminate pid=\(owned.pid) spawned=earlier-session adopted=true")
                terminateServe(pid: owned.pid, handle: nil)
            } else {
                Log.line("shutdown: serve left running — adopted (not ours)")
            }
            if let kept = takenOverKeptDaemon {
                if ChildLifetime.isSame(kept) {
                    Log.line("shutdown: daemon terminate pid=\(kept.pid) spawned=earlier-session adopted=true")
                    terminateDaemon(pid: kept.pid, handle: nil)
                } else if kill(kept.pid, 0) != 0, errno == ESRCH,
                    let next = handedOffSuccessorPid(
                        anchor: daemonAnchor, ssgPath: keptSsgPath, spawnedStartMs: keptStartMs)
                {
                    Log.line("shutdown: daemon terminate pid=\(next) spawned=handoff-successor (taken-over pid=\(kept.pid) is gone)")
                    terminateDaemon(pid: next, handle: nil)
                }
            }
            return
        }
        if let spid = handles.servePID, spid > 0 {
            Log.line("shutdown: serve terminate pid=\(spid) spawned=\(serve != nil) adopted=\(handles.adopted) mas=\(isMAS)")
            terminateServe(pid: spid, handle: serve)
        } else if let serve, serve.isRunning {
            Log.line("shutdown: serve terminate (no captured pid, using live handle) spawned=true")
            serve.terminate()
        }

        let weSpawnedDaemon = (daemon != nil)
        if let pid = handles.daemonPID, weSpawnedDaemon || (isMAS && masRecordsDaemon(pid)) {
            Log.line("shutdown: daemon terminate pid=\(pid) spawned=\(weSpawnedDaemon) mas=\(isMAS)")
            let recordedGone =
                weSpawnedDaemon && (daemon?.isRunning == false || (kill(pid, 0) != 0 && errno == ESRCH))
            var daemonEnded = true
            if recordedGone {
                if let next = handedOffSuccessorPid(
                    anchor: daemonAnchor, ssgPath: spawnSsgPath, spawnedStartMs: spawnStartMs)
                {
                    Log.line("shutdown: daemon terminate pid=\(next) spawned=handoff-successor (recorded pid=\(pid) is gone)")
                    daemonEnded = terminateDaemon(pid: next, handle: nil)
                }
            } else {
                daemonEnded = terminateDaemon(pid: pid, handle: daemon)
            }
            if isMAS, daemonEnded { clearDaemonRecord() }
        } else {
            Log.line(
                "shutdown: daemon left running — not spawned or recorded by this install, pid=\(Self.pidText(handles.daemonPID, or: "nil"))"
            )
        }
    }

    enum LaunchdJob: Equatable {
        case unreadable
        case noPid
        case pid(Int32)
    }

    static let daemonLaunchdLabel = "com.sigmashake.daemon"

    static let serveLaunchdLabel = "com.sigmashake.ssg-serve"

    var launchdJobState: () -> LaunchdJob = { DaemonSupervisor.readLaunchdJob() }

    var launchdServeJobState: () -> LaunchdJob = { DaemonSupervisor.readLaunchdJob(label: DaemonSupervisor.serveLaunchdLabel) }

    static func readLaunchdJob(label: String = daemonLaunchdLabel) -> LaunchdJob {
        let r = Shell.run(
            "/bin/launchctl", ["print", "gui/\(getuid())/\(label)"], timeout: 2)
        return parseLaunchdPrint(
            status: r.status, stdout: r.stdout, stderr: r.stderr, spawnError: r.spawnError)
    }

    static func parseLaunchdPrint(status: Int32, stdout: String, stderr: String, spawnError: String?) -> LaunchdJob {
        if spawnError != nil { return .unreadable }
        if status != 0 {
            return (stdout + stderr).contains("Could not find service") ? .noPid : .unreadable
        }
        guard let m = stdout.range(of: #"(?m)^\tpid = \d+[ \t]*$"#, options: .regularExpression),
            let n = Int32(stdout[m].filter(\.isNumber))
        else { return .noPid }
        return .pid(n)
    }

    var processCmdlineOf: (Int32) -> String? = { ProcQuery.processCmdline($0) }
    var processStartMsOf: (Int32) -> Double? = { ProcQuery.processStartTime($0) }

    var terminateDaemonObserver: ((Int32) -> Void)?

    private func successorCandidate(pidPath: String, ssgPath: String, spawnedStartMs: Double) -> Int32? {
        let check = checkPidLiveness(pidPath)
        guard check.liveness == .alive, let pid = check.pid, pid > 1,
            pid != ProcessInfo.processInfo.processIdentifier,
            !ProcQuery.pidFileHolderReused(pidPath, pid),
            let exe = processExecutablePath(pid), ProcQuery.samePath(exe, ssgPath),
            let cmdline = processCmdlineOf(pid), WorkspaceNS.isSsgDaemonCmdline(cmdline),
            cmdline.contains("--handoff"),
            let startMs = processStartMsOf(pid), startMs > spawnedStartMs
        else { return nil }
        return pid
    }

    func handedOffSuccessorPid(anchor: String, ssgPath: String?, spawnedStartMs: Double?) -> Int32? {
        guard let ssgPath, let spawnedStartMs else { return nil }
        let pidPath = WorkspaceNS.daemonPidPath(WorkspaceNS.workspaceHash(anchor: anchor))
        guard let pid = successorCandidate(pidPath: pidPath, ssgPath: ssgPath, spawnedStartMs: spawnedStartMs)
        else { return nil }
        switch SsgPath.isMAS ? LaunchdJob.noPid : launchdJobState() {
        case .unreadable: return nil
        case .pid(let job) where job == pid: return nil
        case .pid, .noPid: break
        }
        let again = successorCandidate(pidPath: pidPath, ssgPath: ssgPath, spawnedStartMs: spawnedStartMs)
        return again == pid ? pid : nil
    }

    @discardableResult
    func terminateDaemon(pid: Int32, handle: SpawnedChild?) -> Bool {
        terminateDaemonObserver?(pid)
        return terminateChild(pid: pid, handle: handle)
    }

    func awaitExit(_ child: SpawnedChild, seconds: Double = 1) -> Bool {
        let polls = max(1, Int(seconds / 0.05))
        for _ in 0..<polls {
            if !child.isRunning { return true }
            usleep(50_000)
        }
        return !child.isRunning
    }

    @discardableResult
    private func terminateChild(pid: Int32, handle: SpawnedChild?) -> Bool {
        if let handle {
            guard handle.sendSignal(SIGTERM) else { return true }
            if awaitExit(handle) { return true }
            handle.sendSignal(SIGKILL)
            return awaitExit(handle)
        }
        kill(pid, SIGTERM)
        for _ in 0..<20 {
            if kill(pid, 0) != 0 { return true }
            usleep(50_000)
        }
        kill(pid, SIGKILL)
        for _ in 0..<20 {
            if kill(pid, 0) != 0 { return true }
            usleep(50_000)
        }
        return false
    }

    @discardableResult
    func terminateServe(pid: Int32, handle: SpawnedChild?) -> Bool {
        terminateChild(pid: pid, handle: handle)
    }

    @discardableResult
    func setHandles(
        _ h: DaemonHandles, daemon: SpawnedChild?, serve: SpawnedChild?, governedRoot: String?,
        expectedGeneration: Int? = nil, keepGuardingWatchdog: Bool = false
    ) -> Bool {
        lock.lock()
        if let expectedGeneration, stopGeneration != expectedGeneration {
            lock.unlock()
            return false
        }
        _handles = h
        let wasRevoked = portRevoked
        portRevoked = false
        daemonProcess = daemon
        serveProcess = serve
        serveStartMs = serve.flatMap { ProcQuery.processStartTime($0.processIdentifier) }
        currentGovernedRoot = governedRoot
        adoptedServePid = nil
        adoptedServeStartMs = nil
        adoptedDaemonPid = nil
        takenOverServe = nil
        takenOverDaemon = nil
        takenOverDaemonSsgPath = nil
        takenOverDaemonStartMs = nil
        watchedSuccessorPid = nil
        lock.unlock()
        if wasRevoked { portStateChanged?(false) }
        rearmWatchdog(onlyIfChanged: keepGuardingWatchdog)
        return true
    }

    func applyKeepSessions() {
        refreshTakeover()
        rearmWatchdog()
    }

    private func rearmWatchdog(onlyIfChanged: Bool = false) {
        watchdogLock.lock()
        defer { watchdogLock.unlock() }
        lock.lock()
        let inFlight: [SpawnedChild] = [inFlightDaemonProcess, inFlightServeProcess, respawningServe].compactMap { $0 }.filter { $0.isRunning }
        let spawned: [SpawnedChild] = [daemonProcess, serveProcess].compactMap { $0 }.filter { $0.isRunning } + inFlight
        var listed: [Int32] = spawned.map { $0.processIdentifier }
        listed.append(contentsOf: [takenOverServe?.pid, takenOverDaemon?.pid, watchedSuccessorPid].compactMap { $0 })
        var seen = Set<Int32>()
        let pids: [Int32] = listed.filter { seen.insert($0).inserted }
        let previous = watchdog
        let guarded = watchdogGuarded
        lock.unlock()
        let keepOn = !ChildLifetime.shouldBind(isMAS: SsgPath.isMAS, keepSessions: KeepSessionsSetting.isOn)
        let pipedPids = spawned.filter { isPipeBound($0) && $0.isRunning }.map(\.processIdentifier)
        let bindPids = keepOn ? pipedPids : pids
        let liveKey = Set(bindPids.filter { ChildLifetime.startTime(of: $0) != nil })
        if onlyIfChanged, let previous, previous.isRunning, !liveKey.isEmpty, liveKey == guarded { return }
        let next = ChildLifetime.bindIfRequired(keepSessions: false, pids: bindPids)
        if next == nil, !bindPids.isEmpty, bindPids.contains(where: { ChildLifetime.startTime(of: $0) != nil }) {
            Log.line("childLifetime: the new watchdog did not start; the old watchdog keeps guarding the children")
            return
        }
        lock.lock()
        watchdog = next
        watchdogGuarded = next == nil ? [] : liveKey
        lock.unlock()
        if let previous, previous.isRunning { previous.terminate() }
    }

    private func refreshTakeover() {
        lock.lock()
        defer { lock.unlock() }
        guard ChildLifetime.shouldBind(isMAS: SsgPath.isMAS, keepSessions: KeepSessionsSetting.isOn) else {
            takenOverServe = nil
            takenOverDaemon = nil
            takenOverDaemonSsgPath = nil
            takenOverDaemonStartMs = nil
            return
        }
        let serve = adoptedServePid.flatMap { OwnedServeRecord.match(pid: $0) }
        if let serve, serve != takenOverServe {
            Log.line("adopted ssg serve pid=\(serve.pid) is recorded as spawned by this app — taking it over")
        }
        takenOverServe = serve
        let daemon = adoptedDaemonPid.flatMap { OwnedDaemonRecord.match(pid: $0) }
        if let daemon {
            if daemon != takenOverDaemon {
                Log.line("adopted ssg daemon pid=\(daemon.pid) is recorded as spawned by this app — taking it over")
                takenOverDaemonSsgPath = processExecutablePath(daemon.pid)
                takenOverDaemonStartMs = processStartMsOf(daemon.pid)
            }
            takenOverDaemon = daemon
        } else if let held = takenOverDaemon, ChildLifetime.startTime(of: held.pid) == nil {
        } else {
            takenOverDaemon = nil
            takenOverDaemonSsgPath = nil
            takenOverDaemonStartMs = nil
        }
    }

    func rebindHandoffSuccessor() {
        lock.lock()
        let source: (pid: Int32, ssgPath: String?, startMs: Double?)? =
            daemonProcess.map { ($0.processIdentifier, spawnedDaemonSsgPath, spawnedDaemonStartMs) }
            ?? takenOverDaemon.map { ($0.pid, takenOverDaemonSsgPath, takenOverDaemonStartMs) }
        let anchor = currentGovernedRoot ?? Paths.homeDir()
        let watched = watchedSuccessorPid
        lock.unlock()
        guard let source, kill(source.pid, 0) != 0, errno == ESRCH,
            let next = handedOffSuccessorPid(anchor: anchor, ssgPath: source.ssgPath, spawnedStartMs: source.startMs),
            next != watched
        else { return }
        Log.line("daemon handed off to pid=\(next)")
        lock.lock()
        watchedSuccessorPid = next
        lock.unlock()
        recordOwnedDaemon(next)
        if ChildLifetime.shouldBind(isMAS: SsgPath.isMAS, keepSessions: KeepSessionsSetting.isOn) {
            Log.line("the watchdog now guards pid=\(next)")
            rearmWatchdog()
        }
    }

    private func recordOwnedServe(_ pid: Int32) {
        if !SsgPath.isMAS { OwnedServeRecord.write(pid: pid) }
    }

    private func recordOwnedDaemon(_ pid: Int32) {
        if !SsgPath.isMAS { OwnedDaemonRecord.write(pid: pid) }
    }

    func staleUnreapableDetail(which: String, pid: Int32?, reapDetail: String) -> String {
        let pidStr = pid.map(String.init) ?? "<pid>"
        return [
            "A previous SigmaShake install left an ssg \(which) process running that this",
            "process can't terminate (likely launched as root / under sudo).",
            "",
            reapDetail,
            "",
            "Unblock it from a terminal:",
            "  sudo kill -9 \(pidStr)",
            which == "serve"
                ? "  rm -f ~/.sigmashake/servd.pid"
                : "  (SigmaShake clears the stale socket itself on the next launch)",
            "",
            "Then relaunch SigmaShake Desktop.",
        ].joined(separator: "\n")
    }
}
