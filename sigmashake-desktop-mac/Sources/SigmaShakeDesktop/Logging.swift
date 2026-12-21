import AppKit
import Foundation

enum Log {
    private static let queue = DispatchQueue(label: "com.sigmashake.desktop.log")

    private static let stampFormatter: ISO8601DateFormatter = {
        let f = ISO8601DateFormatter()
        f.formatOptions = [.withInternetDateTime, .withFractionalSeconds]
        return f
    }()

    private static var dayHandle: FileHandle?
    private static var openPath = ""

    static let redactionPlaceholder = "[redacted]"

    static let redactionJwtPlaceholder = "[redacted-jwt]"

    private static let credentialWordList = [
        "token", "access_token", "id_token", "refresh_token", "session_token", "ssg_token", "license",
        "key", "api_key", "apikey", "api-key", "accesskey", "access_key", "access-key", "privatekey",
        "private_key", "private-key", "secret", "password", "passwd", "pwd", "credential",
        "authorization", "auth", "signature", "bearer", "jwt",
    ]

    static func caseClasses(_ word: String) -> String {
        word.map { ch -> String in
            switch ch {
            case "k": return "[Kk\\x{212A}]"
            case "s": return "[Ss\\x{17F}]"
            case "-": return "\\-"
            case "_": return "_"
            default: return "[\(ch.uppercased())\(ch)]"
            }
        }.joined()
    }

    private static let credentialWords = credentialWordList.map(caseClasses).joined(separator: "|")

    private static let bearerRegex: NSRegularExpression? = try? NSRegularExpression(
        pattern: "(^|[^A-Za-z0-9_])(\(caseClasses("bearer"))[ \\t]+)[A-Za-z0-9._~+/=\\-]{8,}")

    private static let credentialParameterRegex: NSRegularExpression? = try? NSRegularExpression(
        pattern:
            "(^|[^A-Za-z0-9_.\\-])([A-Za-z0-9_.\\-]*(?:\(credentialWords))[A-Za-z0-9_.\\-]{0,16}=)"
            + "(?:\"[^\"\\n]*\"?|'[^'\\n]*'?|[^&\\t\\n\\f\\r \"'<>]+)")

    private static let jsonMemberRegex: NSRegularExpression? = try? NSRegularExpression(
        pattern:
            "(\"[A-Za-z0-9_.\\-]*(?:\(credentialWords))[A-Za-z0-9_.\\-]{0,16}\"[ \\t]*:[ \\t]*)"
            + "(?:\"(?:[^\"\\\\\\n]|\\\\[^\\n])*\"?|[^ \\t\\n\\f\\r,}\\]\"]+)")

    private static let jwtRegex: NSRegularExpression? = try? NSRegularExpression(
        pattern: "(^|[^A-Za-z0-9_])(eyJ[A-Za-z0-9_\\-]{5,}(?:\\.[A-Za-z0-9_\\-]*){0,2})")

    static let maxLineBytes = 8192
    private static let capBackoffBytes = 256
    static let truncationMarker = " [line truncated]"

    private static func capLine(_ message: String) -> (text: String, cut: Bool) {
        guard message.utf8.count > maxLineBytes else { return (message, false) }
        var kept = Array(message.utf8.prefix(maxLineBytes))
        let from = maxLineBytes - capBackoffBytes
        if let cut = kept[from...].lastIndex(where: { $0 == 0x20 || $0 == 0x09 }) {
            kept.removeSubrange(cut...)
        }
        return (String(decoding: kept, as: UTF8.self), true)
    }

    static let withheldLine = "[log line withheld: redaction unavailable]"

    static func redact(_ message: String) -> String {
        guard let bearer = bearerRegex, let pair = credentialParameterRegex, let json = jsonMemberRegex,
            let jwt = jwtRegex
        else { return withheldLine }
        var lines: [String] = []
        for part in message.utf8.split(separator: UInt8(ascii: "\n"), omittingEmptySubsequences: false) {
            let bytes = part.last == UInt8(ascii: "\r") ? part.dropLast() : part
            lines.append(
                redactLine(String(decoding: bytes, as: UTF8.self), bearer: bearer, pair: pair, json: json, jwt: jwt))
        }
        return lines.joined(separator: "\n")
    }

    private static func redactLine(
        _ line: String, bearer: NSRegularExpression, pair: NSRegularExpression, json: NSRegularExpression,
        jwt: NSRegularExpression
    ) -> String {
        let capped = capLine(line)
        var out = capped.text
        if utf8Contains(out, "bearer", ignoringASCIICase: true) {
            out = replace(bearer, in: out, with: "$1$2\(redactionPlaceholder)")
        }
        if out.utf8.contains(UInt8(ascii: "=")) {
            out = replace(pair, in: out, with: "$1$2\(redactionPlaceholder)")
        }
        if out.utf8.contains(UInt8(ascii: "\"")) {
            out = replace(json, in: out, with: "$1\"\(redactionPlaceholder)\"")
        }
        if utf8Contains(out, "eyJ", ignoringASCIICase: false) {
            out = replace(jwt, in: out, with: "$1\(redactionJwtPlaceholder)")
        }
        return capped.cut ? out + truncationMarker : out
    }

    static func utf8Contains(_ text: String, _ needle: String, ignoringASCIICase: Bool) -> Bool {
        func fold(_ byte: UInt8) -> UInt8 {
            ignoringASCIICase && byte >= 0x41 && byte <= 0x5A ? byte + 0x20 : byte
        }
        let hay = Array(text.utf8).map(fold)
        let want = Array(needle.utf8).map(fold)
        guard !want.isEmpty, hay.count >= want.count else { return want.isEmpty }
        for start in 0...(hay.count - want.count) where hay[start] == want[0] {
            if Array(hay[start..<(start + want.count)]) == want { return true }
        }
        return false
    }

    private static func replace(_ regex: NSRegularExpression, in text: String, with template: String) -> String {
        regex.stringByReplacingMatches(
            in: text, options: [], range: NSRange(text.startIndex..<text.endIndex, in: text),
            withTemplate: template)
    }

    static func line(_ message: String) {
        let message = redact(message)
        queue.async {
            let dir = Paths.sigmashakeHome()
            let fm = FileManager.default
            if !fm.fileExists(atPath: dir) {
                try? fm.createDirectory(atPath: dir, withIntermediateDirectories: true)
            }
            let stamp = stampFormatter.string(from: Date())
            let day = String(stamp.prefix(10))
            let path = (dir as NSString).appendingPathComponent("desktop.\(day).log")
            let entry = "[\(stamp)] \(message)\n"
            guard let data = entry.data(using: .utf8) else { return }

            if path != openPath || dayHandle == nil {
                try? dayHandle?.close()
                dayHandle = handleForAppending(path: path)
                openPath = path
            }
            guard let handle = dayHandle else {
                try? data.write(to: URL(fileURLWithPath: path))
                return
            }
            do {
                try handle.write(contentsOf: data)
            } catch {
                try? handle.close()
                dayHandle = handleForAppending(path: path)
                if let h = dayHandle {
                    _ = try? h.write(contentsOf: data)
                } else {
                    try? data.write(to: URL(fileURLWithPath: path))
                }
            }
        }
    }

    private static func handleForAppending(path: String) -> FileHandle? {
        let fm = FileManager.default
        if !fm.fileExists(atPath: path) {
            fm.createFile(atPath: path, contents: nil)
        }
        guard let handle = FileHandle(forWritingAtPath: path) else { return nil }
        _ = try? handle.seekToEnd()
        return handle
    }

    static func todayLogPath() -> String {
        let day = dayString(Date())
        return (Paths.sigmashakeHome() as NSString).appendingPathComponent("desktop.\(day).log")
    }

    static func openTodayLog() {
        NSWorkspace.shared.open(URL(fileURLWithPath: todayLogPath()))
    }

    private static func dayString(_ date: Date) -> String {
        var cal = Calendar(identifier: .gregorian)
        cal.timeZone = .gmt
        return String(
            format: "%04d-%02d-%02d",
            cal.component(.year, from: date), cal.component(.month, from: date), cal.component(.day, from: date))
    }
}
