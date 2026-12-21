import Foundation

enum SsgPath {
    static let binName = "ssg"

    static var isMAS: Bool {
        #if MAS_BUILD
            return true
        #elseif DEBUG
            return Paths.rawEnv("MAS_BUILD") == "1"
        #else
            return false
        #endif
    }

    static func resolve() -> String? {
        guard let path = resolveUnverified() else { return nil }
        switch SsgSignatureCheck.verdict(path: path) {
        case .valid, .devExempt:
            return path
        case .invalid(let why):
            Log.line("ssg refused (\(SsgSignatureCheck.logName(path))): \(why)")
            return nil
        }
    }

    static func resolveUnverified() -> String? {
        let fm = FileManager.default
        if let override = Paths.env("SSG_BIN"), fm.fileExists(atPath: override) { return override }
        if let bundled = bundledPath(), fm.fileExists(atPath: bundled) { return bundled }
        if isMAS { return nil }
        let cache = (Paths.sigmashakeHome() as NSString)
            .appendingPathComponent("bin")
        let cached = (cache as NSString).appendingPathComponent(binName)
        if fm.fileExists(atPath: cached) { return cached }
        return whichLookup()
    }

    static func bundledPath() -> String? {
        guard let resources = Bundle.main.resourceURL else { return nil }
        return
            resources
            .appendingPathComponent("binaries", isDirectory: true)
            .appendingPathComponent(binName)
            .path
    }

    private static func whichLookup() -> String? {
        let r = Shell.run("/usr/bin/which", [binName], timeout: 5)
        guard r.status == 0 else { return nil }
        let first = r.stdout.split(separator: "\n").first.map(String.init)?
            .trimmingCharacters(in: .whitespaces)
        if let first, FileManager.default.fileExists(atPath: first) { return first }
        return nil
    }

    static let masChildEnvNames: Set<String> = ["HOME", "TMPDIR", "LANG"]

    static let masChildPath = "/usr/bin:/bin:/usr/sbin:/sbin"

    static func masChildEnvironment(parent: [String: String]) -> [String: String] {
        var e: [String: String] = [:]
        for (k, v) in parent where masChildEnvNames.contains(k) || k.hasPrefix("LC_") {
            e[k] = v
        }
        #if DEBUG
            for (k, v) in parent
            where Paths.testAllowedNames.contains(k)
                || Paths.testAllowedPrefixes.contains(where: { k.hasPrefix($0) })
            {
                e[k] = v
            }
        #endif
        e["PATH"] = masChildPath
        e["SIGMASHAKE_HOME"] = Paths.sigmashakeHome()
        return e
    }

    static func env(parent: [String: String] = ProcessInfo.processInfo.environment) -> [String: String] {
        var e = isMAS ? masChildEnvironment(parent: parent) : parent
        e["SSG_DESKTOP"] = "1"
        e["SSG_DESKTOP_VARIANT"] = "swift"
        e["SSG_NO_BROWSER"] = "1"
        if !isMAS {
            let binDir = PathRegistration.binDir()
            let currentPath = e["PATH"] ?? "/usr/bin:/bin:/usr/sbin:/sbin"
            let parts = currentPath.split(separator: ":").map(String.init)
            if !parts.contains(binDir) {
                e["PATH"] = "\(binDir):\(currentPath)"
            }
        }
        if isMAS {
            e["SSG_MAS"] = "1"
            e["SSG_SERVE_PID"] = String(ProcessInfo.processInfo.processIdentifier)
        }
        return e
    }
}
