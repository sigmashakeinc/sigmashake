import Foundation

enum Paths {
    static func sigmashakeHome() -> String {
        if let v = env("SIGMASHAKE_HOME") ?? env("SIGMASHAKE_DIR") { return v }
        return (homeDir() as NSString).appendingPathComponent(".sigmashake")
    }

    static func sigmashakeHomeURL() -> URL {
        URL(fileURLWithPath: sigmashakeHome(), isDirectory: true)
    }

    static func homeDir() -> String {
        if let v = env("HOME") ?? env("USERPROFILE") { return v }
        return NSHomeDirectory()
    }

    static let masEnvAllowlist: Set<String> = ["HOME"]

    #if DEBUG
        static var testAllowedNames: Set<String> = []
        static var testAllowedPrefixes: [String] = []
    #endif

    static func envReadAllowed(_ key: String) -> Bool {
        guard SsgPath.isMAS else { return true }
        if masEnvAllowlist.contains(key) { return true }
        #if DEBUG
            if testAllowedNames.contains(key) { return true }
            if testAllowedPrefixes.contains(where: { key.hasPrefix($0) }) { return true }
        #endif
        return false
    }

    static func env(_ key: String) -> String? {
        guard envReadAllowed(key), let raw = ProcessInfo.processInfo.environment[key] else { return nil }
        let trimmed = raw.trimmingCharacters(in: .whitespacesAndNewlines)
        return trimmed.isEmpty ? nil : trimmed
    }

    static func envExact(_ key: String) -> String? {
        guard envReadAllowed(key) else { return nil }
        return ProcessInfo.processInfo.environment[key]
    }

    static func gatedEnvironment() -> [String: String] {
        ProcessInfo.processInfo.environment.filter { envReadAllowed($0.key) }
    }

    static func rawEnv(_ key: String) -> String? {
        guard let raw = ProcessInfo.processInfo.environment[key] else { return nil }
        let trimmed = raw.trimmingCharacters(in: .whitespacesAndNewlines)
        return trimmed.isEmpty ? nil : trimmed
    }

    static var isRunningUnitTests: Bool {
        NSClassFromString("XCTestCase") != nil
    }
}
