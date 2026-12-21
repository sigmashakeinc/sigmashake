import Foundation

enum LoginItemPolicy {
    enum Target: Equatable {
        case runningBundle
        case installedCopy(String)
    }

    enum Repair: Equatable {
        case none
        case unregisterRunning
        case register
        case reregister
    }

    static func isInstalledLocation(_ path: String, home: String) -> Bool {
        let standardized = (path as NSString).standardizingPath
        let userApplications = (home as NSString).appendingPathComponent("Applications")
        return standardized.hasPrefix("/Applications/")
            || standardized.hasPrefix((userApplications as NSString).standardizingPath + "/")
    }

    static func pickInstalledCopy(
        from found: [DuplicateInstallDetector.FoundBundle],
        bundleIdentifier: String,
        home: String
    ) -> String? {
        found.first {
            $0.bundleIdentifier == bundleIdentifier && isInstalledLocation($0.path, home: home)
        }?.path
    }

    static func target(
        runningPath: String,
        home: String,
        isMAS: Bool,
        bundleIdentifier: String,
        scan: () -> [DuplicateInstallDetector.FoundBundle]
    ) -> Target {
        if isMAS || isInstalledLocation(runningPath, home: home) { return .runningBundle }
        if let installed = pickInstalledCopy(from: scan(), bundleIdentifier: bundleIdentifier, home: home) {
            return .installedCopy(installed)
        }
        return .runningBundle
    }

    static func repair(
        autostartPref: Bool?,
        registered: Bool,
        recordedPath: String?,
        runningPath: String,
        target: Target,
        isMAS: Bool
    ) -> Repair {
        guard let pref = autostartPref else { return .none }
        if isMAS { return (pref && !registered) ? .register : .none }
        if case .installedCopy = target { return registered ? .unregisterRunning : .none }
        guard pref else { return .none }
        if !registered { return .register }
        let running = (runningPath as NSString).standardizingPath
        return recordedPath.map { ($0 as NSString).standardizingPath } == running ? .none : .reregister
    }
}
