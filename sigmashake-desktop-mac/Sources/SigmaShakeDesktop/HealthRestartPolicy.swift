import Darwin
import Foundation

enum ServeLiveness: Equatable {
    case portAccepting
    case portRefused
    case pidDead
    case noPort
    case undetermined

    var provesGone: Bool {
        switch self {
        case .portRefused, .pidDead, .noPort: return true
        case .portAccepting, .undetermined: return false
        }
    }
}

enum HealthFailureKind: Equatable {
    case timeout
    case other

    static func classify(_ error: Error?) -> HealthFailureKind {
        guard let error else { return .other }
        let ns = error as NSError
        if ns.domain == NSURLErrorDomain && ns.code == NSURLErrorTimedOut { return .timeout }
        return .other
    }
}

struct GoneStreakTracker {
    private(set) var streak = 0

    mutating func record(_ liveness: ServeLiveness, threshold: Int) -> Bool {
        if liveness.provesGone {
            streak += 1
        } else {
            streak = 0
        }
        return streak >= threshold
    }

    mutating func reset() { streak = 0 }
}

struct RestartGovernor {
    static let minInterval: TimeInterval = 120
    static let window: TimeInterval = 30 * 60
    static let maxInWindow = 3

    enum Verdict: Equatable {
        case allowed
        case backoff(retryIn: TimeInterval)
        case capped
    }

    private(set) var history: [Date] = []

    func verdict(now: Date) -> Verdict {
        let recent = history.filter { now.timeIntervalSince($0) < Self.window }
        if recent.count >= Self.maxInWindow { return .capped }
        if let last = recent.max() {
            let since = now.timeIntervalSince(last)
            if since < Self.minInterval { return .backoff(retryIn: Self.minInterval - since) }
        }
        return .allowed
    }

    mutating func recordRestart(now: Date) {
        history = history.filter { now.timeIntervalSince($0) < Self.window }
        history.append(now)
    }
}

struct LogThrottle {
    let interval: TimeInterval
    private var last: Date?

    init(interval: TimeInterval = 60) { self.interval = interval }

    mutating func shouldLog(now: Date) -> Bool {
        if let last, now.timeIntervalSince(last) < interval { return false }
        last = now
        return true
    }

    mutating func reset() { last = nil }
}

enum RestartTeardown: Equatable {
    case stop
    case detach

    static func choose(adopted: Bool, isMAS: Bool, servePIDAlive: Bool) -> RestartTeardown {
        if servePIDAlive { return .detach }
        if adopted && !isMAS { return .detach }
        return .stop
    }
}

enum ServeLivenessProbe {
    static func probe(port: Int, servePID: Int32?, timeoutMs: Int32 = 200) -> ServeLiveness {
        if let pid = servePID, pid > 0, !pidIsAlive(pid) { return .pidDead }
        return tcpConnect(port: port, timeoutMs: timeoutMs)
    }

    static func pidIsAlive(_ pid: Int32) -> Bool {
        if kill(pid, 0) == 0 { return true }
        return errno != ESRCH
    }

    static func tcpConnect(port: Int, timeoutMs: Int32) -> ServeLiveness {
        guard port > 0, port <= 65535 else { return .undetermined }
        let fd = socket(AF_INET, SOCK_STREAM, 0)
        guard fd >= 0 else { return .undetermined }
        defer { close(fd) }
        let flags = fcntl(fd, F_GETFL)
        guard flags >= 0, fcntl(fd, F_SETFL, flags | O_NONBLOCK) >= 0 else { return .undetermined }

        var addr = sockaddr_in()
        addr.sin_len = UInt8(MemoryLayout<sockaddr_in>.size)
        addr.sin_family = sa_family_t(AF_INET)
        addr.sin_port = in_port_t(UInt16(port)).bigEndian
        addr.sin_addr.s_addr = inet_addr("127.0.0.1")

        let rc = withUnsafePointer(to: &addr) { ptr -> Int32 in
            ptr.withMemoryRebound(to: sockaddr.self, capacity: 1) {
                connect(fd, $0, socklen_t(MemoryLayout<sockaddr_in>.size))
            }
        }
        if rc == 0 { return .portAccepting }
        if errno == ECONNREFUSED { return .portRefused }
        guard errno == EINPROGRESS else { return .undetermined }

        var pfd = pollfd(fd: fd, events: Int16(POLLOUT), revents: 0)
        let ready = poll(&pfd, 1, timeoutMs)
        guard ready > 0 else { return .undetermined }
        var soErr: Int32 = 0
        var len = socklen_t(MemoryLayout<Int32>.size)
        guard getsockopt(fd, SOL_SOCKET, SO_ERROR, &soErr, &len) == 0 else { return .undetermined }
        if soErr == 0 { return .portAccepting }
        if soErr == ECONNREFUSED { return .portRefused }
        return .undetermined
    }
}
