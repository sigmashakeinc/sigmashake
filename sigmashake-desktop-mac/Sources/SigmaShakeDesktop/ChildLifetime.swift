import Darwin
import Foundation

enum ChildLifetime {
    static let flag = "--child-watchdog"

    struct Child: Equatable {
        let pid: Int32
        let startSec: Int64
    }

    enum Outcome: Equatable {
        case ownerExited
        case childrenGone
    }

    static func shouldBind(isMAS: Bool, keepSessions: Bool) -> Bool {
        ServeLifecyclePolicy.bindsChildren(isMAS: isMAS, keepSessions: keepSessions)
    }

    static func requested(_ arguments: [String]) -> Bool {
        arguments.dropFirst().first == flag
    }

    static func arguments(owner: Int32, children: [Child]) -> [String] {
        [flag, String(owner)] + children.map { "\($0.pid):\($0.startSec)" }
    }

    static func parse(_ arguments: [String]) -> (owner: Int32, children: [Child])? {
        guard requested(arguments), arguments.count >= 4, let owner = Int32(arguments[2]), owner > 1 else {
            return nil
        }
        var children: [Child] = []
        for item in arguments.dropFirst(3) {
            let parts = item.split(separator: ":", omittingEmptySubsequences: false)
            guard parts.count == 2, let pid = Int32(parts[0]), pid > 1, let start = Int64(parts[1]), start > 0
            else { return nil }
            children.append(Child(pid: pid, startSec: start))
        }
        return (owner, children)
    }

    static func resetSignalsForWatchdog() {
        signal(SIGTERM, SIG_DFL)
        signal(SIGINT, SIG_DFL)
        var none = sigset_t()
        sigemptyset(&none)
        sigprocmask(SIG_SETMASK, &none, nil)
    }

    static func startTime(of pid: Int32) -> Int64? {
        guard pid > 0 else { return nil }
        var info = proc_bsdinfo()
        let size = Int32(MemoryLayout<proc_bsdinfo>.size)
        guard proc_pidinfo(pid, PROC_PIDTBSDINFO, 0, &info, size) == size else { return nil }
        return Int64(info.pbi_start_tvsec)
    }

    static func isSame(_ child: Child) -> Bool {
        startTime(of: child.pid) == child.startSec
    }

    static func wait(owner: Int32, children: [Child], timeout: TimeInterval? = nil) -> Outcome? {
        let queue = kqueue()
        guard queue >= 0 else {
            Log.line("childLifetime: kqueue failed (errno \(errno))")
            return .ownerExited
        }
        defer { close(queue) }

        func register(_ pid: Int32, tag: Int) -> Bool {
            var change = kevent(
                ident: UInt(pid), filter: Int16(EVFILT_PROC), flags: UInt16(EV_ADD | EV_ONESHOT),
                fflags: UInt32(NOTE_EXIT), data: 0, udata: UnsafeMutableRawPointer(bitPattern: tag))
            return kevent(queue, &change, 1, nil, 0, nil) == 0
        }

        guard register(owner, tag: 1) else { return .ownerExited }
        var live = 0
        for child in children where isSame(child) && register(child.pid, tag: 2) { live += 1 }
        if live == 0 { return .childrenGone }

        let deadline = timeout.map { Date().addingTimeInterval($0) }
        while true {
            var event = kevent()
            let count: Int32
            if let deadline {
                let left = deadline.timeIntervalSinceNow
                if left <= 0 { return nil }
                var spec = timespec(tv_sec: Int(left), tv_nsec: Int((left - Double(Int(left))) * 1_000_000_000))
                count = kevent(queue, nil, 0, &event, 1, &spec)
            } else {
                count = kevent(queue, nil, 0, &event, 1, nil)
            }
            if count < 0 {
                if errno == EINTR { continue }
                Log.line("childLifetime: kevent failed (errno \(errno))")
                return .ownerExited
            }
            if count == 0 { return nil }
            if Int(bitPattern: event.udata) == 1 { return .ownerExited }
            live -= 1
            if live <= 0 { return .childrenGone }
        }
    }

    static func terminate(
        _ children: [Child],
        grace: TimeInterval = 3,
        send: (Int32, Int32) -> Void = { pid, signal in _ = kill(pid, signal) },
        isAlive: (Child) -> Bool = { isSame($0) }
    ) {
        let targets = children.filter(isAlive)
        for child in targets { send(child.pid, SIGTERM) }
        let deadline = Date().addingTimeInterval(grace)
        while Date() < deadline, targets.contains(where: isAlive) { usleep(20_000) }
        for child in targets where isAlive(child) { send(child.pid, SIGKILL) }
    }

    @discardableResult
    static func runWatchdog(
        owner: Int32, children: [Child], grace: TimeInterval = 3, timeout: TimeInterval? = nil
    ) -> Int32 {
        switch wait(owner: owner, children: children, timeout: timeout) {
        case .ownerExited:
            Log.line("childLifetime: the owner \(owner) exited; ending \(children.count) child process(es)")
            terminate(children, grace: grace)
            return 0
        case .childrenGone:
            return 0
        case nil:
            return 2
        }
    }

    static var launcher: (_ arguments: [String]) -> SpawnedChild? = { arguments in
        guard !Paths.isRunningUnitTests, let executable = Bundle.main.executableURL else { return nil }
        return start(executable: executable, arguments: arguments)
    }

    static func start(executable: URL, arguments: [String]) -> SpawnedChild? {
        let nullFd = open("/dev/null", O_WRONLY | O_CLOEXEC)
        guard nullFd >= 0 else {
            Log.line("childLifetime: the watchdog did not start: cannot open /dev/null (errno \(errno))")
            return nil
        }
        defer { close(nullFd) }
        do {
            let pid = try ExactSpawn.spawn(
                executable: ExactSpawn.absolutePath(executable.path), args: arguments, env: nil, cwd: nil,
                stdout: nullFd, stderr: nullFd, ownProcessGroup: true)
            return ExactChild(pid: pid)
        } catch {
            Log.line("childLifetime: the watchdog did not start: \(error)")
            return nil
        }
    }

    @discardableResult
    static func bindIfRequired(
        isMAS: Bool = SsgPath.isMAS, keepSessions: Bool = KeepSessionsSetting.isOn,
        owner: Int32 = getpid(), pids: [Int32]
    ) -> SpawnedChild? {
        guard shouldBind(isMAS: isMAS, keepSessions: keepSessions) else { return nil }
        let children = pids.compactMap { pid in startTime(of: pid).map { Child(pid: pid, startSec: $0) } }
        guard !children.isEmpty else { return nil }
        return launcher(arguments(owner: owner, children: children))
    }
}
