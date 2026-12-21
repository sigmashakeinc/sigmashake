import Darwin
import Foundation

enum ProcQuery {
    enum Liveness {
        case alive, dead, unsignalable, noSuch
    }

    static func signalable(_ pid: Int32) -> Liveness {
        guard pid > 0 else { return .noSuch }
        if kill(pid, 0) == 0 { return .alive }
        switch errno {
        case ESRCH: return .dead
        case EPERM: return .unsignalable
        default: return .dead
        }
    }

    static func processCmdline(_ pid: Int32) -> String? {
        guard pid > 0 else { return nil }
        let r = Shell.run("/bin/ps", ["-p", String(pid), "-o", "command="], timeout: 5)
        guard r.status == 0 else { return nil }
        let out = r.stdout.trimmingCharacters(in: .whitespacesAndNewlines)
        return out.isEmpty ? nil : out
    }

    static func executablePath(_ pid: Int32) -> String? {
        guard pid > 0 else { return nil }
        var buffer = [CChar](repeating: 0, count: 4096)
        let n = proc_pidpath(pid, &buffer, UInt32(buffer.count))
        guard n > 0 else { return nil }
        return String(cString: buffer)
    }

    static func samePath(_ a: String, _ b: String) -> Bool {
        func real(_ p: String) -> String { URL(fileURLWithPath: p).resolvingSymlinksInPath().path }
        return real(a) == real(b)
    }

    static func processCwd(_ pid: Int32) -> String? {
        guard pid > 0 else { return nil }
        let r = Shell.run("/usr/sbin/lsof", ["-a", "-p", String(pid), "-d", "cwd", "-Fn"], timeout: 5)
        guard r.status == 0 else { return nil }
        for line in r.stdout.split(separator: "\n") where line.hasPrefix("n") {
            let path = String(line.dropFirst())
            return path.isEmpty ? nil : path
        }
        return nil
    }

    static func processStartTime(_ pid: Int32) -> Double? {
        guard pid > 0 else { return nil }
        let r = Shell.run("/bin/ps", ["-p", String(pid), "-o", "lstart="], timeout: 5)
        guard r.status == 0 else { return nil }
        let out = r.stdout
            .trimmingCharacters(in: .whitespacesAndNewlines)
            .replacingOccurrences(of: #"\s+"#, with: " ", options: .regularExpression)
        if out.isEmpty { return nil }
        let fmt = DateFormatter()
        fmt.locale = Locale(identifier: "en_US_POSIX")
        fmt.dateFormat = "EEE MMM d HH:mm:ss yyyy"
        guard let date = fmt.date(from: out) else { return nil }
        return date.timeIntervalSince1970 * 1000
    }

    private static let pidReuseSkewMs: Double = 5_000

    static func pidFileHolderReused(_ pidFilePath: String, _ pid: Int32) -> Bool {
        guard let attrs = try? FileManager.default.attributesOfItem(atPath: pidFilePath),
            let mtime = (attrs[.modificationDate] as? Date)?.timeIntervalSince1970
        else { return false }
        let mtimeMs = mtime * 1000
        guard let startMs = processStartTime(pid) else { return false }
        return startMs > mtimeMs + pidReuseSkewMs
    }
}
