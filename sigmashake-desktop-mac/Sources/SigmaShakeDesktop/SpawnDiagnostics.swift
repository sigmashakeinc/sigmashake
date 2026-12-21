import Foundation

enum SpawnDiagnostics {
    static let supportURL = "https://sigmashake.com/support"

    static func setupWindowHelpScript() -> String? {
        #if !MAS_BUILD
        if SsgPath.isMAS { return nil }
        let help =
            "macOS refused to start the ssg binary. The most common cause is Gatekeeper blocking an unsigned or quarantined binary on first launch. Try: (1) Reinstall SigmaShake Desktop from the signed installer, (2) if you moved the app manually, clear the quarantine flag in Terminal: xattr -dr com.apple.quarantine \"/Applications/SigmaShake Desktop.app\", then click Retry. Click 'Copy details' to send us the diagnostic."
        guard let data = try? JSONEncoder().encode(help), let json = String(data: data, encoding: .utf8)
        else { return nil }
        return "window.__SSG_SPAWN_HELP__ = \(json);"
        #else
        return nil
        #endif
    }

    struct Preflight {
        let ok: Bool
        let path: String
        let reason: String?
        let detail: String?
        let size: Int?
        let mtimeMs: Double?
        let headBytesHex: String?
        let looksExecutable: Bool?
    }

    struct FormattedError {
        let summary: String
        let detail: String
        let hint: String?
    }

    private static let machOMagics: [[UInt8]] = [
        [0xCF, 0xFA, 0xED, 0xFE],
        [0xCE, 0xFA, 0xED, 0xFE],
        [0xFE, 0xED, 0xFA, 0xCF],
        [0xFE, 0xED, 0xFA, 0xCE],
        [0xCA, 0xFE, 0xBA, 0xBE],
        [0xBE, 0xBA, 0xFE, 0xCA],
    ]

    static func preflight(_ path: String) -> Preflight {
        let fm = FileManager.default
        guard fm.fileExists(atPath: path) else {
            return Preflight(
                ok: false, path: path, reason: "missing",
                detail:
                    "executable does not exist at \(path) — most often this means Gatekeeper quarantined or removed the file after install, or the bundled binary was never staged.",
                size: nil, mtimeMs: nil, headBytesHex: nil, looksExecutable: nil
            )
        }
        let attrs: [FileAttributeKey: Any]
        do {
            attrs = try fm.attributesOfItem(atPath: path)
        } catch {
            return Preflight(
                ok: false, path: path, reason: "stat-failed",
                detail: "stat() on \(path) failed: \(error.localizedDescription)",
                size: nil, mtimeMs: nil, headBytesHex: nil, looksExecutable: nil
            )
        }
        if (attrs[.type] as? FileAttributeType) == .typeDirectory {
            return Preflight(
                ok: false, path: path, reason: "is-directory",
                detail: "\(path) is a directory, not an executable.",
                size: nil, mtimeMs: nil, headBytesHex: nil, looksExecutable: nil
            )
        }
        let size = (attrs[.size] as? NSNumber)?.intValue ?? 0
        let mtimeMs = ((attrs[.modificationDate] as? Date)?.timeIntervalSince1970).map { $0 * 1000 }
        if size == 0 {
            return Preflight(
                ok: false, path: path, reason: "empty",
                detail:
                    "\(path) is 0 bytes — a partial download or a quarantine action may have replaced the binary with an empty stub.",
                size: 0, mtimeMs: mtimeMs, headBytesHex: nil, looksExecutable: nil
            )
        }
        var headBytesHex: String?
        var looksExecutable: Bool?
        if let handle = FileHandle(forReadingAtPath: path) {
            defer { try? handle.close() }
            let head = (try? handle.read(upToCount: 4)) ?? Data()
            if !head.isEmpty {
                headBytesHex = head.map { String(format: "%02x", $0) }.joined()
                let bytes = [UInt8](head)
                let isMachO = machOMagics.contains { bytes.starts(with: $0) }
                let isScript = bytes.count >= 2 && bytes[0] == 0x23 && bytes[1] == 0x21
                looksExecutable = isMachO || isScript
            }
        } else {
            return Preflight(
                ok: false, path: path, reason: "head-read-failed",
                detail:
                    "read() of first bytes of \(path) failed — usually a permission problem or a concurrent security scan / file lock.",
                size: size, mtimeMs: mtimeMs, headBytesHex: nil, looksExecutable: nil
            )
        }
        if !fm.isExecutableFile(atPath: path) {
            #if !MAS_BUILD
            let fix = "Run `chmod +x \(path)`, or reinstall."
            #else
            let fix = "Reinstall the app from the App Store, or contact support at \(supportURL)."
            #endif
            return Preflight(
                ok: false, path: path, reason: "not-executable",
                detail: "\(path) is not marked executable (missing +x). \(fix)",
                size: size, mtimeMs: mtimeMs, headBytesHex: headBytesHex, looksExecutable: looksExecutable
            )
        }
        return Preflight(
            ok: true, path: path, reason: nil, detail: nil,
            size: size, mtimeMs: mtimeMs, headBytesHex: headBytesHex, looksExecutable: looksExecutable
        )
    }

    static func format(
        label: String,
        path: String,
        args: [String],
        cwd: String?,
        errorText: String,
        preflight: Preflight?
    ) -> FormattedError {
        var hint: String?
        if let preflight, !preflight.ok {
            hint = preflight.detail
        } else {
            let lower = errorText.lowercased()
            if lower.contains("no such file") || lower.contains("enoent") {
                hint =
                    "\(path) was not on disk when spawn ran. Reinstall, or check that a security tool didn't move it."
            } else if lower.contains("permission") || lower.contains("eacces") {
                #if !MAS_BUILD
                hint =
                    "This account does not have execute permission on \(path). Fix the file permissions (chmod +x), or reinstall under your user profile."
                #else
                hint =
                    "This account does not have execute permission on \(path). Reinstall the app from the App Store, or contact support at \(supportURL)."
                #endif
            } else if lower.contains("eperm") || lower.contains("operation not permitted") {
                #if !MAS_BUILD
                hint =
                    "The OS refused to spawn \(path). On macOS this is usually Gatekeeper blocking an unsigned/unnotarized binary, or a com.apple.quarantine xattr. Try: xattr -dr com.apple.quarantine \"\(path)\", or reinstall the signed bundle."
                #else
                hint =
                    "The OS refused to spawn \(path). Reinstall the app from the App Store, or contact support at \(supportURL)."
                #endif
            }
        }

        var lines = [
            "spawn-error label=\(label)",
            "  path=\(path)",
            "  args=[\(args.joined(separator: " "))]",
            "  cwd=\(cwd ?? "<inherited>")",
            "  message=\(errorText)",
        ]
        if let preflight {
            if preflight.ok {
                let looks = preflight.looksExecutable.map { $0 ? "true" : "false" } ?? "<n/a>"
                lines.append(
                    "  preflight=ok size=\(preflight.size ?? -1) mtimeMs=\(preflight.mtimeMs.map { String(Int($0)) } ?? "<n/a>") headBytesHex=\(preflight.headBytesHex ?? "<n/a>") looksExecutable=\(looks)"
                )
            } else {
                lines.append("  preflight=fail reason=\(preflight.reason ?? "?") detail=\(preflight.detail ?? "")")
            }
        }
        if let hint { lines.append("  hint=\(hint)") }

        let summary: String
        if let preflight, !preflight.ok {
            summary = "\(label) failed: \(preflight.reason ?? "preflight") (\(path))"
        } else {
            summary = "\(label) failed: \(errorText)"
        }
        return FormattedError(summary: summary, detail: lines.joined(separator: "\n"), hint: hint)
    }
}
