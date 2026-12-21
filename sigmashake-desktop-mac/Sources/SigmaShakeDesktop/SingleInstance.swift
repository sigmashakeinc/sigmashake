import AppKit
import Foundation

final class SingleInstanceController: SingleInstanceGuarding {
    private var fd: Int32 = -1

    func acquire() -> Bool {
        let path = lockPath()

        try? FileManager.default.createDirectory(
            atPath: (path as NSString).deletingLastPathComponent,
            withIntermediateDirectories: true
        )

        let descriptor = open(path, O_CREAT | O_RDWR, 0o644)
        guard descriptor >= 0 else {
            Log.line("single-instance: open(\(path)) failed (errno=\(errno)) — failing open")
            return true
        }

        if flock(descriptor, LOCK_EX | LOCK_NB) == 0 {
            fd = descriptor
            writeHolderPID(descriptor)
            return true
        }

        let lockErrno = errno
        close(descriptor)
        if lockErrno == EWOULDBLOCK {
            Log.line("single-instance: lock held by another instance — activating it and yielding")
            activateRunningInstance()
            return false
        }
        Log.line("single-instance: flock failed unexpectedly (errno=\(lockErrno)) — failing open")
        return true
    }

    func release() {
        guard fd >= 0 else { return }
        if ftruncate(fd, 0) == -1 {
            Log.line(
                "single-instance: ftruncate in release failed (errno=\(errno)) — a dead PID can stay in the lock file; the probe checks that the PID is live"
            )
        }
        flock(fd, LOCK_UN)
        close(fd)
        fd = -1
    }

    private func writeHolderPID(_ descriptor: Int32) {
        if ftruncate(descriptor, 0) != 0 {
            Log.line("single-instance: ftruncate failed (errno=\(errno)) — continuing")
            return
        }
        let bytes = Array("\(getpid())\n".utf8)
        let written = bytes.withUnsafeBytes { pwrite(descriptor, $0.baseAddress, $0.count, 0) }
        if written != bytes.count {
            Log.line("single-instance: PID write failed (errno=\(errno)) — continuing")
        }
    }

    private func lockPath() -> String {
        (Paths.sigmashakeHome() as NSString).appendingPathComponent("desktop-mac.lock")
    }

    private func activateRunningInstance() {
        let me = ProcessInfo.processInfo.processIdentifier
        let bundleID = AppVersion.bundleIdentifier
        let others = NSRunningApplication.runningApplications(withBundleIdentifier: bundleID)
            .filter { $0.processIdentifier != me }
        guard let other = others.first else { return }
        other.activate(options: [])
    }
}
