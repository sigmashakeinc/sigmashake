import Foundation

enum SecurityScopedBookmarks {
    private static let defaultsKey = "ssg.securityScopedBookmarks"
    private static let primaryKey = "ssg.primaryGovernedPath"

    #if DEBUG
        static var defaults: UserDefaults = .standard
    #else
        static var defaults: UserDefaults { .standard }
    #endif

    static func folderLabel(path: String?, home: String) -> String {
        guard let path, !path.isEmpty else { return "Folder: ~ (default)" }
        if path == home { return "Folder: ~" }
        if !home.isEmpty, home != "/", path.hasPrefix(home + "/") {
            return "Folder: ~" + path.dropFirst(home.count)
        }
        return "Folder: " + path
    }

    static func recordPrimary(_ path: String) {
        guard !path.isEmpty else { return }
        defaults.set(path, forKey: primaryKey)
    }

    static func primaryGovernedPath() -> String? {
        guard let path = defaults.string(forKey: primaryKey), !path.isEmpty else {
            return nil
        }
        if SsgPath.isMAS {
            guard load()[path] != nil else { return nil }
            return path
        }
        var isDir: ObjCBool = false
        guard FileManager.default.fileExists(atPath: path, isDirectory: &isDir), isDir.boolValue
        else { return nil }
        return path
    }

    static func store(_ url: URL) {
        guard SsgPath.isMAS else { return }
        do {
            let data = try url.bookmarkData(
                options: .withSecurityScope,
                includingResourceValuesForKeys: nil,
                relativeTo: nil
            )
            var map = load()
            map[url.path] = data
            defaults.set(map, forKey: defaultsKey)
        } catch {
            Log.line("security-scoped bookmark store failed for \(url.path): \(error)")
        }
    }

    static func beginAccess(path: String) -> URL? {
        guard SsgPath.isMAS else { return nil }
        guard let data = load()[path] else { return nil }
        var stale = false
        guard
            let url = try? URL(
                resolvingBookmarkData: data,
                options: .withSecurityScope,
                relativeTo: nil,
                bookmarkDataIsStale: &stale
            )
        else {
            Log.line("security-scoped bookmark resolve failed for \(path)")
            return nil
        }
        guard url.startAccessingSecurityScopedResource() else {
            Log.line("startAccessingSecurityScopedResource failed for \(path)")
            return nil
        }
        if stale { store(url) }
        return url
    }

    static func endAccess(_ url: URL?) {
        url?.stopAccessingSecurityScopedResource()
    }

    private static func load() -> [String: Data] {
        (defaults.dictionary(forKey: defaultsKey) as? [String: Data]) ?? [:]
    }
}
