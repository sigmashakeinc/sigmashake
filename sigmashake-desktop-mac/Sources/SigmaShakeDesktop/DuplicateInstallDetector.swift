import Foundation

enum DuplicateInstallDetector {
    static let knownBundleIdentifiers: Set<String> = [
        "com.sigmashake.desktop",
        "com.sigmashake.desktop.mas",
    ]

    struct FoundBundle: Equatable {
        let path: String
        let bundleIdentifier: String
        let version: String
    }

    static func defaultScanRoots(homeDir: String = Paths.homeDir()) -> [String] {
        ["/Applications", (homeDir as NSString).appendingPathComponent("Applications")]
    }

    static var listAppBundles: (String) -> [String] = DuplicateInstallDetector.listAppBundlesOnDisk

    static func listAppBundlesOnDisk(_ root: String) -> [String] {
        guard let entries = try? FileManager.default.contentsOfDirectory(atPath: root) else { return [] }
        return entries
            .filter { $0.hasSuffix(".app") }
            .map { (root as NSString).appendingPathComponent($0) }
    }

    static var readBundleInfo: (String) -> (identifier: String, version: String)? =
        DuplicateInstallDetector.readBundleInfoFromDisk

    static func readBundleInfoFromDisk(_ path: String) -> (identifier: String, version: String)? {
        guard let bundle = Bundle(path: path),
            let identifier = bundle.infoDictionary?["CFBundleIdentifier"] as? String
        else { return nil }
        let version = bundle.infoDictionary?["CFBundleShortVersionString"] as? String ?? "?"
        return (identifier, version)
    }

    static func scan(roots: [String], excludingPath: String) -> [FoundBundle] {
        let excluded = (excludingPath as NSString).standardizingPath
        var found: [FoundBundle] = []
        for root in roots {
            for appPath in listAppBundles(root) {
                let standardized = (appPath as NSString).standardizingPath
                guard standardized != excluded else { continue }
                guard let info = readBundleInfo(appPath), knownBundleIdentifiers.contains(info.identifier)
                else { continue }
                found.append(FoundBundle(path: standardized, bundleIdentifier: info.identifier, version: info.version))
            }
        }
        return found
    }

    static func scanRunningInstall() -> [FoundBundle] {
        scan(roots: defaultScanRoots(), excludingPath: Bundle.main.bundlePath)
    }

    static func noticeBody(for duplicates: [FoundBundle]) -> String {
        let listed = duplicates.map { "v\($0.version) at \($0.path)" }.joined(separator: "; ")
        let plural = duplicates.count == 1 ? "install" : "installs"
        return "Found \(duplicates.count) other SigmaShake Desktop \(plural): \(listed). "
            + "Running more than one copy at a time can conflict — move the extras to the Trash and keep one."
    }
}
