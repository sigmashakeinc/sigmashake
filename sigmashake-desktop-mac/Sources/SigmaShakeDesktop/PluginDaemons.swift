import Darwin
import Foundation

struct PluginDaemonSpec: Equatable {
    enum Kind: Equatable {
        case vitals
        case openrig
    }

    enum Identity: Equatable {
        case header(name: String, value: String)
        case jsonService(String)
    }

    let kind: Kind
    let name: String
    let binaryName: String
    let port: Int
    let identity: Identity

    static let loopbackHost = "127.0.0.1"

    var address: String { "\(Self.loopbackHost):\(port)" }

    func arguments(logFile: String) -> [String] {
        switch kind {
        case .vitals:
            return ["daemon", "--no-ui", "--listen", address]
        case .openrig:
            return ["--no-ui", "--log-file", logFile]
        }
    }

    func environment(base: [String: String], servePort: Int? = nil) -> [String: String] {
        var env = base
        if kind == .openrig { env["OPENRIG_ADDR"] = address }
        env.removeValue(forKey: Self.dashboardURLKey)
        if let servePort, servePort > 0, servePort <= 65535 {
            env[Self.dashboardURLKey] = "http://\(Self.loopbackHost):\(servePort)"
        }
        return env
    }

    static let dashboardURLKey = "SSG_DASHBOARD_URL"

    static let vitals = PluginDaemonSpec(
        kind: .vitals, name: "vitals", binaryName: "sigmashake-vitals", port: 7914,
        identity: .header(name: "X-Sigmashake-Service", value: "sigmashake-vitals"))

    static let openrig = PluginDaemonSpec(
        kind: .openrig, name: "openrig", binaryName: "openrigd", port: 7957,
        identity: .jsonService("openrigd"))

    static let all: [PluginDaemonSpec] = [vitals, openrig]
}

enum PluginDaemonOutcome: Equatable {
    case started(pid: Int32)
    case adopted
    case skipped(String)
    case notApplicable(String)
}

enum PluginProbe: Equatable {
    case unreachable
    case proven
    case foreign
}

protocol PluginDaemonManaging: AnyObject {
    @discardableResult
    func startAll(servePort: Int?) -> [String: PluginDaemonOutcome]
    func stopAll()
}

final class PluginDaemons: PluginDaemonManaging {
    static let masReason =
        "the App Sandbox child-process rule: a store build may start only helper programs that carry the sandbox-inherit signature and that App Review checked, and this build has not checked these two daemons"

    private let lock = NSLock()
    private let watchdogLock = NSLock()
    private var owned: [(spec: PluginDaemonSpec, child: SpawnedChild)] = []
    private var watchdog: SpawnedChild?
    private var stopGeneration = 0
    private var outcomes: [String: PluginDaemonOutcome] = [:]

    var specs: [PluginDaemonSpec] = PluginDaemonSpec.all
    var isMAS: () -> Bool = { SsgPath.isMAS }
    var resolveBinary: (PluginDaemonSpec) -> String? = { PluginDaemons.bundledBinary($0) }
    var probe: (PluginDaemonSpec) -> PluginProbe = { PluginDaemons.probeIdentity($0) }
    var portFree: (Int) -> Bool = { DaemonSupervisor.isPortBindable($0) }
    var listeners: (Int) -> Set<Int32> = { DaemonSupervisor(ports: []).listeningPids(onPort: $0) }
    var logDirectory: () -> String = {
        (Paths.sigmashakeHome() as NSString).appendingPathComponent("logs")
    }
    var baseEnvironment: () -> [String: String] = { SsgPath.env() }
    var armWatchdog: ([ChildLifetime.Child]) -> SpawnedChild? = { children in
        ChildLifetime.launcher(ChildLifetime.arguments(owner: getpid(), children: children))
    }
    var readyAttempts = 25
    var readyIntervalMicros: useconds_t = 200_000
    var terminateGraceSeconds: TimeInterval = 3

    var lastOutcomes: [String: PluginDaemonOutcome] {
        lock.lock()
        defer { lock.unlock() }
        return outcomes
    }

    var ownedPids: [Int32] {
        lock.lock()
        defer { lock.unlock() }
        return owned.map { $0.child.processIdentifier }
    }

    var ownedNames: [String] {
        lock.lock()
        defer { lock.unlock() }
        return owned.map { $0.spec.name }
    }

    @discardableResult
    func startAll(servePort: Int? = nil) -> [String: PluginDaemonOutcome] {
        var result: [String: PluginDaemonOutcome] = [:]
        if isMAS() {
            Log.line("plugin daemons: not started in the store build: \(Self.masReason)")
            for spec in specs { result[spec.name] = .notApplicable(Self.masReason) }
            return record(result)
        }
        lock.lock()
        let generation = stopGeneration
        lock.unlock()
        for spec in specs {
            if currentGeneration() != generation {
                result[spec.name] = .skipped("the app is quitting")
                continue
            }
            result[spec.name] = startOne(spec, generation: generation, servePort: servePort)
        }
        return record(result)
    }

    private func record(_ result: [String: PluginDaemonOutcome]) -> [String: PluginDaemonOutcome] {
        lock.lock()
        outcomes = result
        lock.unlock()
        return result
    }

    private func currentGeneration() -> Int {
        lock.lock()
        defer { lock.unlock() }
        return stopGeneration
    }

    private func skip(_ spec: PluginDaemonSpec, _ reason: String, log: String) -> PluginDaemonOutcome {
        Log.line("plugin \(spec.name): \(log)")
        return .skipped(reason)
    }

    private func startOne(_ spec: PluginDaemonSpec, generation: Int, servePort: Int?) -> PluginDaemonOutcome {
        lock.lock()
        let running = owned.first { $0.spec.name == spec.name && $0.child.isRunning }
        lock.unlock()
        if let running { return .started(pid: running.child.processIdentifier) }
        guard let binary = resolveBinary(spec) else {
            return skip(
                spec, "the build has no \(spec.binaryName) binary",
                log: "skipped: this build does not carry \(spec.binaryName). Install the full SigmaShake Desktop app to run it.")
        }
        if !portFree(spec.port) {
            if probe(spec) == .proven {
                Log.line("plugin \(spec.name): the same daemon already runs on \(spec.address). The app uses it and does not own it.")
                return .adopted
            }
            return skip(
                spec, "port \(spec.port) is in use by another program",
                log:
                    "skipped: another program holds \(spec.address) and it is not \(spec.binaryName). Quit that program, then choose Reload in SigmaShake Desktop.")
        }
        let child: SpawnedChild
        switch launch(spec, binary: binary, servePort: servePort) {
        case .failed(let why):
            return skip(spec, why, log: "skipped: \(why)")
        case .running(let started):
            child = started
        }
        lock.lock()
        owned.append((spec: spec, child: child))
        lock.unlock()
        rearmWatchdog()

        for _ in 0..<readyAttempts {
            if currentGeneration() != generation {
                return .skipped("the app is quitting")
            }
            if !child.isRunning {
                forget(child)
                return skip(
                    spec, "the daemon exited at the start",
                    log: "skipped: \(spec.binaryName) exited at the start. The lines above show its last output.")
            }
            if probe(spec) == .proven {
                switch ownerProof(spec, pid: child.processIdentifier) {
                case .proven:
                    Log.line("plugin \(spec.name): ready on \(spec.address) pid=\(child.processIdentifier)")
                    return .started(pid: child.processIdentifier)
                case .foreign:
                    end(child, name: spec.name)
                    forget(child)
                    return skip(
                        spec, "another program holds port \(spec.port)",
                        log: "skipped: another program won port \(spec.port). The app ended its own \(spec.binaryName) and uses nothing from that port.")
                case .unreachable:
                    break
                }
            }
            usleep(readyIntervalMicros)
        }
        end(child, name: spec.name)
        forget(child)
        return skip(
            spec, "the daemon did not become ready",
            log: "skipped: \(spec.binaryName) did not prove itself on \(spec.address) in time. The app ended it.")
    }

    private func ownerProof(_ spec: PluginDaemonSpec, pid: Int32) -> PluginProbe {
        let holders = listeners(spec.port)
        if holders.isEmpty { return .unreachable }
        return holders.contains(pid) ? .proven : .foreign
    }

    private func forget(_ child: SpawnedChild) {
        lock.lock()
        owned.removeAll { $0.child === child }
        lock.unlock()
        rearmWatchdog()
    }

    private enum Launch {
        case running(SpawnedChild)
        case failed(String)
    }

    private func launch(_ spec: PluginDaemonSpec, binary: String, servePort: Int?) -> Launch {
        let label = spec.name
        let directory = logDirectory()
        try? FileManager.default.createDirectory(
            atPath: directory, withIntermediateDirectories: true,
            attributes: [.posixPermissions: 0o700])
        let logFile = (directory as NSString).appendingPathComponent("\(spec.binaryName).log")
        let args = spec.arguments(logFile: logFile)

        let pre = SpawnDiagnostics.preflight(binary)
        if !pre.ok {
            let formatted = SpawnDiagnostics.format(
                label: label, path: binary, args: args, cwd: nil,
                errorText: DaemonSupervisor.text(pre.detail, or: "preflight failed"), preflight: pre)
            Log.line("plugin \(label): \(formatted.detail)")
            return .failed(formatted.summary)
        }
        if let bad = SsgSignatureCheck.refusal(
            path: binary, after: pre, lane: .team, identifier: spec.binaryName)
        {
            let formatted = SpawnDiagnostics.format(
                label: label, path: binary, args: args, cwd: nil,
                errorText: DaemonSupervisor.text(bad.detail, or: "bad signature"), preflight: bad)
            Log.line("plugin \(label): \(formatted.detail)")
            return .failed(formatted.summary)
        }

        let outPipe = Pipe()
        let errPipe = Pipe()
        for end in [
            outPipe.fileHandleForReading, outPipe.fileHandleForWriting,
            errPipe.fileHandleForReading, errPipe.fileHandleForWriting,
        ] {
            _ = fcntl(end.fileDescriptor, F_SETFD, FD_CLOEXEC)
        }
        attachLineLogger(outPipe.fileHandleForReading, prefix: "[\(label) stdout]", keeping: outPipe)
        attachLineLogger(errPipe.fileHandleForReading, prefix: "[\(label) stderr]", keeping: errPipe)

        let home = Paths.homeDir()
        let cwd: String? = FileManager.default.fileExists(atPath: home) ? home : nil
        let env = spec.environment(base: baseEnvironment(), servePort: servePort)
        let child: ExactChild
        do {
            let pid = try ExactSpawn.spawn(
                executable: ExactSpawn.absolutePath(binary), args: args, env: env, cwd: cwd,
                stdout: outPipe.fileHandleForWriting.fileDescriptor,
                stderr: errPipe.fileHandleForWriting.fileDescriptor, ownProcessGroup: true)
            child = ExactChild(pid: pid) { code in Log.line("plugin \(label) exited code=\(code)") }
            for pipe in [outPipe, errPipe] { try? pipe.fileHandleForWriting.close() }
        } catch {
            for pipe in [outPipe, errPipe] {
                pipe.fileHandleForReading.readabilityHandler = nil
                try? pipe.fileHandleForReading.close()
                try? pipe.fileHandleForWriting.close()
            }
            let formatted = SpawnDiagnostics.format(
                label: label, path: binary, args: args, cwd: nil, errorText: "\(error)", preflight: pre)
            Log.line("plugin \(label): \(formatted.detail)")
            return .failed(formatted.summary)
        }
        if let why = SsgRunningCodeCheck.refusalReason(
            pid: child.processIdentifier, lane: .team, identifier: spec.binaryName)
        {
            Log.line(
                "plugin \(label) pid=\(child.processIdentifier) failed the code identity check of the running process: \(why). The app ended it.")
            child.sendSignal(SIGKILL)
            child.waitUntilExit()
            return .failed("the running process failed the code identity check")
        }
        return .running(child)
    }

    private func attachLineLogger(_ handle: FileHandle, prefix: String, keeping owner: AnyObject) {
        let assembler = Locked(DaemonSupervisor.ChildLineAssembler())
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

    private func rearmWatchdog() {
        watchdogLock.lock()
        defer { watchdogLock.unlock() }
        lock.lock()
        let pids = owned.map { $0.child.processIdentifier }
        let old = watchdog
        lock.unlock()
        let children = pids.compactMap { pid in ChildLifetime.startTime(of: pid).map { ChildLifetime.Child(pid: pid, startSec: $0) } }
        let next: SpawnedChild? = children.isEmpty ? nil : armWatchdog(children)
        lock.lock()
        watchdog = next
        lock.unlock()
        if let old, old.isRunning { old.terminate() }
    }

    private func end(_ child: SpawnedChild, name: String) {
        guard child.isRunning else { return }
        Log.line("plugin \(name): ending pid=\(child.processIdentifier)")
        child.terminate()
        let deadline = Date().addingTimeInterval(terminateGraceSeconds)
        while child.isRunning, Date() < deadline { usleep(20_000) }
        if child.isRunning {
            child.sendSignal(SIGKILL)
            let last = Date().addingTimeInterval(1)
            while child.isRunning, Date() < last { usleep(20_000) }
        }
    }

    func stopAll() {
        lock.lock()
        stopGeneration += 1
        let children = owned
        owned = []
        let guardian = watchdog
        watchdog = nil
        lock.unlock()
        for item in children { end(item.child, name: item.spec.name) }
        if let guardian, guardian.isRunning { guardian.terminate() }
    }

    static func bundledBinary(_ spec: PluginDaemonSpec) -> String? {
        guard let resources = Bundle.main.resourceURL else { return nil }
        let path = resources
            .appendingPathComponent("binaries", isDirectory: true)
            .appendingPathComponent(spec.binaryName)
            .path
        return FileManager.default.fileExists(atPath: path) ? path : nil
    }

    static func probeIdentity(_ spec: PluginDaemonSpec, timeoutMs: Int = 800) -> PluginProbe {
        guard let url = URL(string: "http://\(spec.address)/healthz") else { return .unreachable }
        var req = URLRequest(url: url)
        req.httpMethod = "GET"
        req.timeoutInterval = Double(timeoutMs) / 1000.0
        req.setValue("application/json", forHTTPHeaderField: "Accept")
        let sem = DispatchSemaphore(value: 0)
        var answer: (headers: HTTPURLResponse, body: Data)?
        let task = URLSession.shared.dataTask(with: req) { data, response, _ in
            if let http = response as? HTTPURLResponse { answer = (http, data ?? Data()) }
            sem.signal()
        }
        task.resume()
        _ = sem.wait(timeout: .now() + Double(timeoutMs) / 1000.0 + 0.5)
        guard let answer else { return .unreachable }
        return judge(
            spec.identity, header: { answer.headers.value(forHTTPHeaderField: $0) }, body: answer.body)
    }

    static func judge(_ identity: PluginDaemonSpec.Identity, header: (String) -> String?, body: Data) -> PluginProbe {
        switch identity {
        case .header(let name, let value):
            return header(name)?.trimmingCharacters(in: .whitespaces) == value ? .proven : .foreign
        case .jsonService(let service):
            guard let object = (try? JSONSerialization.jsonObject(with: body)) as? [String: Any],
                object["service"] as? String == service, object["ok"] as? Bool == true
            else { return .foreign }
            return .proven
        }
    }
}
