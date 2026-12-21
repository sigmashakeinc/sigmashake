import Foundation

enum DashboardToken {
    private static var cached: String?
    private static var cachedMtime: TimeInterval = 0
    private static let lock = NSLock()

    static let defaultMinimumLength = 32
    static let maximumLength = 512
    static var minimumLength = defaultMinimumLength

    static func isWellFormed(_ token: String) -> Bool {
        let count = token.unicodeScalars.count
        guard count >= minimumLength, count <= maximumLength else { return false }
        return token.unicodeScalars.allSatisfy { s in
            (s.value >= 0x30 && s.value <= 0x39) || (s.value >= 0x41 && s.value <= 0x5A)
                || (s.value >= 0x61 && s.value <= 0x7A) || s == "-" || s == "_" || s == "." || s == "~"
        }
    }

    private static func tokenFileIsPrivate(path: String, attrs: [FileAttributeKey: Any]) -> Bool {
        guard let mode = (attrs[.posixPermissions] as? NSNumber)?.intValue, mode & 0o077 != 0 else {
            return true
        }
        do {
            try FileManager.default.setAttributes([.posixPermissions: 0o600], ofItemAtPath: path)
            Log.line("security: dashboard.token could be read by others; the mode is now 0600")
            return true
        } catch {
            Log.line("security: dashboard.token could be read by others and the mode could not be fixed; the token is not used")
            return false
        }
    }

    static func read() -> String {
        lock.lock()
        defer { lock.unlock() }
        let path = (Paths.sigmashakeHome() as NSString).appendingPathComponent("dashboard.token")
        guard let attrs = try? FileManager.default.attributesOfItem(atPath: path),
            let mtime = (attrs[.modificationDate] as? Date)?.timeIntervalSince1970
        else {
            cached = nil
            cachedMtime = 0
            return ""
        }
        guard tokenFileIsPrivate(path: path, attrs: attrs) else {
            cached = nil
            cachedMtime = 0
            return ""
        }
        if let cached, mtime == cachedMtime { return cached }
        let value: String
        if let raw = try? String(contentsOfFile: path, encoding: .utf8) {
            let trimmed = raw.trimmingCharacters(in: .whitespacesAndNewlines)
            if let data = trimmed.data(using: .utf8),
                let obj = try? JSONSerialization.jsonObject(with: data) as? [String: Any],
                let t = obj["token"] as? String
            {
                value = t
            } else {
                value = trimmed
            }
        } else {
            value = ""
        }
        guard isWellFormed(value) else {
            if !value.isEmpty { Log.line("security: dashboard.token is not a well-formed token; it is not used") }
            cached = ""
            cachedMtime = mtime
            return ""
        }
        cached = value
        cachedMtime = mtime
        return value
    }

    static func withToken(_ urlString: String) -> String {
        let token = read()
        if token.isEmpty { return urlString }
        if urlString.range(of: "[?&]token=", options: .regularExpression) != nil { return urlString }
        let sep = urlString.contains("?") ? "&" : "?"
        let encoded = token.addingPercentEncoding(withAllowedCharacters: .urlQueryAllowed) ?? token
        return "\(urlString)\(sep)token=\(encoded)"
    }
}
