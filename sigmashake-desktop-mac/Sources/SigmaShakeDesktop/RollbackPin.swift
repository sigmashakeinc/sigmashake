import Foundation

struct RollbackPin: Codable, Equatable {
    var skipVersion: String
    var rolledBackTo: String
    var reason: String
    var at: String
}

enum RollbackPinStore {
    private static var path: String {
        (Paths.sigmashakeHome() as NSString).appendingPathComponent("desktop-rollback.json")
    }

    static func load() -> RollbackPin? {
        guard let data = FileManager.default.contents(atPath: path) else { return nil }
        return try? JSONDecoder().decode(RollbackPin.self, from: data)
    }

    static func save(_ pin: RollbackPin) {
        let fm = FileManager.default
        let dir = (path as NSString).deletingLastPathComponent
        guard let data = try? JSONEncoder().encode(pin) else { return }
        let tmp = "\(path).\(ProcessInfo.processInfo.globallyUniqueString).tmp"
        do {
            try fm.createDirectory(atPath: dir, withIntermediateDirectories: true)
            try data.write(to: URL(fileURLWithPath: tmp))
            _ = try fm.replaceItemAt(URL(fileURLWithPath: path), withItemAt: URL(fileURLWithPath: tmp))
        } catch {
            try? data.write(to: URL(fileURLWithPath: path))
            try? fm.removeItem(atPath: tmp)
        }
    }

    static func clear() {
        try? FileManager.default.removeItem(atPath: path)
    }
}

enum RollbackVeto {
    static func shouldSkip(itemVersion: String, pin: RollbackPin?) -> Bool {
        guard let pin else { return false }
        return SemVer.compare(itemVersion, pin.skipVersion) == 0
    }

    static func supersedes(itemVersion: String, pin: RollbackPin?) -> Bool {
        guard let pin else { return false }
        return SemVer.compare(itemVersion, pin.skipVersion) > 0
    }
}
