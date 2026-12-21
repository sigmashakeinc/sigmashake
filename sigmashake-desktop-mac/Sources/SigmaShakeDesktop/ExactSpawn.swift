import Foundation

enum ExactSpawn {
    struct Failure: Error, CustomStringConvertible {
        let executable: String
        let cwd: String?
        let code: Int32
        var description: String {
            let place = cwd.map { " in the working directory \($0)" } ?? ""
            return "cannot start \(executable)\(place): \(String(cString: strerror(code))) (errno \(code))"
        }
    }

    static func absolutePath(_ path: String) -> String {
        path.hasPrefix("/") ? path : URL(fileURLWithPath: path).standardizedFileURL.path
    }

    static func spawn(
        executable: String,
        args: [String],
        env: [String: String]?,
        cwd: String?,
        stdout: Int32,
        stderr: Int32,
        ownProcessGroup: Bool = false
    ) throws -> pid_t {
        func check(_ code: Int32) throws {
            if code != 0 { throw Failure(executable: executable, cwd: cwd, code: code) }
        }

        var texts: [String] = [executable]
        texts.append(contentsOf: args)
        if let cwd { texts.append(cwd) }
        if let env {
            for (name, value) in env {
                texts.append(name)
                texts.append(value)
            }
        }
        if texts.contains(where: { $0.utf8.contains(0) }) { try check(EINVAL) }

        var actions: posix_spawn_file_actions_t?
        try check(posix_spawn_file_actions_init(&actions))
        defer { posix_spawn_file_actions_destroy(&actions) }
        try check(posix_spawn_file_actions_addopen(&actions, 0, "/dev/null", O_RDONLY, 0))
        try check(posix_spawn_file_actions_adddup2(&actions, stdout, 1))
        try check(posix_spawn_file_actions_adddup2(&actions, stderr, 2))
        if let cwd { try check(posix_spawn_file_actions_addchdir_np(&actions, cwd)) }

        var attr: posix_spawnattr_t?
        try check(posix_spawnattr_init(&attr))
        defer { posix_spawnattr_destroy(&attr) }
        var allSignals = sigset_t()
        sigfillset(&allSignals)
        sigdelset(&allSignals, SIGKILL)
        sigdelset(&allSignals, SIGSTOP)
        var noSignals = sigset_t()
        sigemptyset(&noSignals)
        try check(posix_spawnattr_setsigdefault(&attr, &allSignals))
        try check(posix_spawnattr_setsigmask(&attr, &noSignals))
        var flags = Int16(POSIX_SPAWN_SETSIGDEF | POSIX_SPAWN_SETSIGMASK | POSIX_SPAWN_CLOEXEC_DEFAULT)
        if ownProcessGroup {
            try check(posix_spawnattr_setpgroup(&attr, 0))
            flags |= Int16(POSIX_SPAWN_SETPGROUP)
        }
        try check(posix_spawnattr_setflags(&attr, flags))

        let argv = cStrings([executable] + args)
        defer { argv.forEach { free($0) } }
        var pid: pid_t = 0
        func start(_ envp: UnsafePointer<UnsafeMutablePointer<CChar>?>) -> Int32 {
            posix_spawn(&pid, executable, &actions, &attr, argv + [nil], envp)
        }
        let code: Int32
        if let env {
            let envp = cStrings(env.map { "\($0.key)=\($0.value)" })
            defer { envp.forEach { free($0) } }
            code = start(envp + [nil])
        } else {
            guard let live = inheritedEnvironment() else {
                throw Failure(executable: executable, cwd: cwd, code: ENOSYS)
            }
            code = start(live)
        }
        try check(code)
        return pid
    }

    private static func inheritedEnvironment() -> UnsafeMutablePointer<UnsafeMutablePointer<CChar>?>? {
        typealias EnvironFunction =
            @convention(c) () -> UnsafeMutablePointer<UnsafeMutablePointer<UnsafeMutablePointer<CChar>?>?>
        guard let symbol = dlsym(UnsafeMutableRawPointer(bitPattern: -2), "_NSGetEnviron") else {
            return nil
        }
        return unsafeBitCast(symbol, to: EnvironFunction.self)().pointee
    }

    static func poll(_ pid: pid_t, block: Bool) -> Int32? {
        var raw: Int32 = 0
        while true {
            let r = waitpid(pid, &raw, block ? 0 : WNOHANG)
            if r == pid {
                let signal = raw & 0x7f
                return signal == 0 ? (raw >> 8) & 0xff : signal
            }
            if r == 0 { return nil }
            if errno != EINTR { return -1 }
        }
    }

    private static func cStrings(_ strings: [String]) -> [UnsafeMutablePointer<CChar>?] {
        strings.map { $0.withCString { strdup($0) } }
    }
}

protocol SpawnedChild: AnyObject {
    var processIdentifier: Int32 { get }
    var isRunning: Bool { get }
    func terminate()
    @discardableResult
    func sendSignal(_ signal: Int32) -> Bool
    func waitUntilExit()
}

extension Process: SpawnedChild {
    @discardableResult
    func sendSignal(_ signal: Int32) -> Bool {
        guard isRunning else { return false }
        return kill(processIdentifier, signal) == 0
    }
}

final class ExactChild: SpawnedChild {
    let processIdentifier: Int32
    private let condition = NSCondition()
    private var exited = false
    private var status: Int32 = 0

    init(pid: pid_t, onExit: ((Int32) -> Void)? = nil) {
        processIdentifier = pid
        let thread = Thread { [self] in
            var info = siginfo_t()
            var waited = false
            while true {
                if waitid(P_PID, id_t(pid), &info, WEXITED | WNOWAIT) == 0 {
                    waited = true
                    break
                }
                if errno != EINTR { break }
            }
            condition.lock()
            let code: Int32
            if waited {
                code = ExactSpawn.poll(pid, block: false) ?? ExactSpawn.poll(pid, block: true) ?? -1
            } else {
                condition.unlock()
                let blocking = ExactSpawn.poll(pid, block: true) ?? -1
                condition.lock()
                code = blocking
            }
            status = code
            exited = true
            condition.broadcast()
            condition.unlock()
            onExit?(code)
        }
        thread.name = "com.sigmashake.desktop.reaper.\(pid)"
        thread.start()
    }

    var isRunning: Bool {
        condition.lock()
        defer { condition.unlock() }
        return !exited
    }

    var terminationStatus: Int32 {
        condition.lock()
        defer { condition.unlock() }
        return status
    }

    func terminate() { sendSignal(SIGTERM) }

    @discardableResult
    func sendSignal(_ signal: Int32) -> Bool {
        condition.lock()
        defer { condition.unlock() }
        guard !exited else { return false }
        return kill(processIdentifier, signal) == 0
    }

    func waitUntilExit() {
        condition.lock()
        defer { condition.unlock() }
        while !exited { condition.wait() }
    }
}
