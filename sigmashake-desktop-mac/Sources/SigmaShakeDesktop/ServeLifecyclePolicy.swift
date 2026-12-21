import Foundation

enum KeepSessionsSetting {
    static let key = "ssg.keepTerminalSessionsAfterQuit"
    static let label = "Keep terminal sessions after quit"

    static var isOn: Bool {
        get { SecurityScopedBookmarks.defaults.bool(forKey: key) }
        set { SecurityScopedBookmarks.defaults.set(newValue, forKey: key) }
    }
}

enum OwnedServeRecord {
    static let key = "ssg.ownedServe"
    private static let record = OwnedProcessRecord(key: key)

    static func write(pid: Int32) { record.write(pid: pid) }

    static func read() -> ChildLifetime.Child? { record.read() }

    static func match(pid: Int32, isSame: (ChildLifetime.Child) -> Bool = ChildLifetime.isSame)
        -> ChildLifetime.Child?
    {
        record.match(pid: pid, isSame: isSame)
    }
}

enum OwnedDaemonRecord {
    static let key = "ssg.ownedDaemon"
    private static let record = OwnedProcessRecord(key: key)

    static func write(pid: Int32) { record.write(pid: pid) }

    static func read() -> ChildLifetime.Child? { record.read() }

    static func match(pid: Int32, isSame: (ChildLifetime.Child) -> Bool = ChildLifetime.isSame)
        -> ChildLifetime.Child?
    {
        record.match(pid: pid, isSame: isSame)
    }
}

struct OwnedProcessRecord {
    let key: String

    func write(pid: Int32) {
        guard let start = ChildLifetime.startTime(of: pid) else { return }
        SecurityScopedBookmarks.defaults.set("\(pid):\(start)", forKey: key)
    }

    func read() -> ChildLifetime.Child? {
        guard let text = SecurityScopedBookmarks.defaults.string(forKey: key) else { return nil }
        let parts = text.split(separator: ":", omittingEmptySubsequences: false)
        guard parts.count == 2, let pid = Int32(parts[0]), pid > 1, let start = Int64(parts[1]), start > 0
        else { return nil }
        return ChildLifetime.Child(pid: pid, startSec: start)
    }

    func match(pid: Int32, isSame: (ChildLifetime.Child) -> Bool) -> ChildLifetime.Child? {
        guard let owned = read(), owned.pid == pid, isSame(owned) else { return nil }
        return owned
    }
}

enum ShutdownDisposition: String, Equatable {
    case detach
    case terminate
}

enum ServeAdoptDecision: Equatable {
    case adopt
    case adoptForUpgrade
    case reap
    case leaveAlone
}

enum ServeLifecyclePolicy {
    static func shutdownDisposition(
        initiator: AppContext.ShutdownInitiator?, isMAS: Bool, keepSessions: Bool
    ) -> ShutdownDisposition {
        if isMAS { return .terminate }
        if initiator == .quitAndStop { return .terminate }
        return keepSessions ? .detach : .terminate
    }

    static func bindsChildren(isMAS: Bool, keepSessions: Bool) -> Bool {
        isMAS || !keepSessions
    }

    static func classifyServe(
        bundledVersion: String?, liveVersion: String?, cwdMatches: Bool?,
        isOwnedByThisInstall: Bool, isMAS: Bool
    ) -> ServeAdoptDecision {
        if let bundledVersion, liveVersion == bundledVersion {
            return cwdMatches == false ? .reap : .adopt
        }
        guard isOwnedByThisInstall else { return .leaveAlone }
        if isMAS { return .reap }
        if cwdMatches != false, bundledVersion != nil, let liveVersion, !liveVersion.isEmpty {
            return .adoptForUpgrade
        }
        return .reap
    }
}
