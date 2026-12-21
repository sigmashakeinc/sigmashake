import Foundation

enum Shell {
    struct Result {
        let status: Int32
        let stdout: String
        let stderr: String
        let spawnError: String?
        var ok: Bool { spawnError == nil && status == 0 }
    }

    static func runSsg(
        _ ssg: String,
        _ args: [String],
        cwd: String? = nil,
        env: [String: String]? = nil,
        timeout: TimeInterval = 30
    ) -> Result {
        let exe = ExactSpawn.absolutePath(ssg)
        if case .invalid(let why) = SsgSignatureCheck.verdict(path: exe) {
            Log.line("ssg refused (\(SsgSignatureCheck.logName(exe))): \(why)")
            return Result(
                status: -1, stdout: "", stderr: "",
                spawnError: "the code signature check refused ssg: \(why)")
        }
        return run(exe, args, cwd: cwd, env: env, timeout: timeout)
    }

    static func endAfterTimeout(_ pid: pid_t, grace: TimeInterval = 1) -> Int32? {
        kill(pid, SIGTERM)
        let deadline = Date().addingTimeInterval(grace)
        while Date() < deadline {
            if let status = ExactSpawn.poll(pid, block: false) { return status }
            usleep(20_000)
        }
        if let status = ExactSpawn.poll(pid, block: false) { return status }
        kill(pid, SIGKILL)
        return ExactSpawn.poll(pid, block: true)
    }

    static func run(
        _ executable: String,
        _ args: [String],
        cwd: String? = nil,
        env: [String: String]? = nil,
        timeout: TimeInterval = 30
    ) -> Result {
        let outPipe = Pipe()
        let errPipe = Pipe()
        let outRead = outPipe.fileHandleForReading
        let errRead = errPipe.fileHandleForReading
        let outWrite = outPipe.fileHandleForWriting
        let errWrite = errPipe.fileHandleForWriting
        for fd in [outRead, errRead, outWrite, errWrite].map(\.fileDescriptor) {
            _ = fcntl(fd, F_SETFD, FD_CLOEXEC)
        }

        let outData = Locked(Data())
        let errData = Locked(Data())
        outPipe.fileHandleForReading.readabilityHandler = { h in
            let d = h.availableData
            if d.isEmpty { h.readabilityHandler = nil } else { outData.mutate { $0.append(d) } }
        }
        errPipe.fileHandleForReading.readabilityHandler = { h in
            let d = h.availableData
            if d.isEmpty { h.readabilityHandler = nil } else { errData.mutate { $0.append(d) } }
        }

        let pid: pid_t
        do {
            pid = try ExactSpawn.spawn(
                executable: ExactSpawn.absolutePath(executable), args: args, env: env, cwd: cwd,
                stdout: outWrite.fileDescriptor, stderr: errWrite.fileDescriptor)
        } catch {
            try? outWrite.close()
            try? errWrite.close()
            return Result(status: -1, stdout: "", stderr: "", spawnError: "\(error)")
        }
        try? outWrite.close()
        try? errWrite.close()

        let deadline = DispatchTime.now() + timeout
        var timedOut = false
        var exitStatus = ExactSpawn.poll(pid, block: false)
        while exitStatus == nil {
            if DispatchTime.now() > deadline {
                timedOut = true
                exitStatus = endAfterTimeout(pid)
                break
            }
            usleep(20_000)
            exitStatus = ExactSpawn.poll(pid, block: false)
        }

        if timedOut {
            outRead.readabilityHandler = nil
            errRead.readabilityHandler = nil
        } else {
            let restOut = (try? outRead.readToEnd()) ?? Data()
            let restErr = (try? errRead.readToEnd()) ?? Data()
            outData.mutate { $0.append(restOut) }
            errData.mutate { $0.append(restErr) }
        }

        let out = String(data: outData.value, encoding: .utf8) ?? ""
        let err = String(data: errData.value, encoding: .utf8) ?? ""
        return Result(
            status: timedOut ? -2 : (exitStatus ?? -1),
            stdout: out,
            stderr: err,
            spawnError: nil
        )
    }
}

final class Locked<T> {
    private var _value: T
    private let lock = NSLock()
    init(_ value: T) { _value = value }
    var value: T {
        lock.lock()
        defer { lock.unlock() }
        return _value
    }
    func mutate(_ body: (inout T) -> Void) {
        lock.lock()
        body(&_value)
        lock.unlock()
    }
}
