import Foundation

enum PathRegistration {
    static let markerComment = "# Added by SigmaShake Desktop (ssg CLI)"

    static let legacyFencedOpen = "# >>> SigmaShake Desktop (ssg CLI) >>>"
    static let legacyFencedClose = "# <<< SigmaShake Desktop (ssg CLI) <<<"

    static func binDir() -> String {
        (Paths.sigmashakeHome() as NSString).appendingPathComponent("bin")
    }

    static func symlinkPath() -> String {
        (binDir() as NSString).appendingPathComponent(SsgPath.binName)
    }

    static func exportLine(binDir: String) -> String {
        "export PATH=\"\(binDir):$PATH\""
    }

    static func profileBlock(binDir: String) -> String {
        "\(markerComment)\n\(exportLine(binDir: binDir))\n"
    }

    static func profilePath() -> String {
        (Paths.homeDir() as NSString).appendingPathComponent(".zprofile")
    }

    private static func isPathExportLine(_ line: String) -> Bool {
        line.hasPrefix("export PATH=\"") && line.hasSuffix(":$PATH\"")
    }

    static func migrateLegacyBlocks(in content: String, binDir: String) -> String {
        guard content.contains("SigmaShake Desktop (ssg CLI)") else { return content }
        let target = exportLine(binDir: binDir)
        let lines = content.components(separatedBy: "\n")
        var result: [String] = []
        var keptCanonicalAlready = false
        var i = 0
        while i < lines.count {
            let line = lines[i]
            if line == legacyFencedOpen, i + 2 < lines.count,
                isPathExportLine(lines[i + 1]), lines[i + 2] == legacyFencedClose
            {
                i += 3
                continue
            }
            if line == markerComment, i + 1 < lines.count, isPathExportLine(lines[i + 1]) {
                if keptCanonicalAlready {
                    i += 2
                    continue
                }
                keptCanonicalAlready = true
                result.append(line)
                result.append(target)
                i += 2
                continue
            }
            result.append(line)
            i += 1
        }
        return result.joined(separator: "\n")
    }

    static func nextProfileContent(existing: String, binDir: String) -> String {
        let migrated = migrateLegacyBlocks(in: existing, binDir: binDir)
        if migrated.contains(exportLine(binDir: binDir)) {
            return migrated
        }
        let block = profileBlock(binDir: binDir)
        return migrated.isEmpty ? block : migrated + "\n" + block
    }

    static func ensureInstalled() {
        guard !SsgPath.isMAS, !Paths.isRunningUnitTests else { return }
        guard let target = SsgPath.bundledPath(), FileManager.default.fileExists(atPath: target) else {
            Log.line("path-registration: no bundled ssg found — skipping")
            return
        }
        let fm = FileManager.default
        let dir = binDir()
        do {
            try fm.createDirectory(atPath: dir, withIntermediateDirectories: true)
        } catch {
            Log.line("path-registration: could not create \(dir): \(error)")
            return
        }

        let link = symlinkPath()
        do {
            if let existing = try? fm.destinationOfSymbolicLink(atPath: link), existing != target {
                try fm.removeItem(atPath: link)
            }
            if !fm.fileExists(atPath: link) {
                try fm.createSymbolicLink(atPath: link, withDestinationPath: target)
                Log.line("path-registration: linked \(link) → \(target)")
            }
        } catch {
            Log.line("path-registration: symlink failed: \(error)")
        }

        installProfile(
            binDir: dir, home: Paths.homeDir(), systemHome: NSHomeDirectory(), profile: profilePath())
    }

    static func shouldWriteProfile(binDir: String, home: String, systemHome: String) -> Bool {
        func norm(_ p: String) -> String { (p as NSString).standardizingPath }
        let canonical = (norm(home) as NSString).appendingPathComponent(".sigmashake/bin")
        return norm(binDir) == canonical && norm(home) == norm(systemHome)
    }

    @discardableResult
    static func installProfile(binDir: String, home: String, systemHome: String, profile: String) -> Bool {
        guard shouldWriteProfile(binDir: binDir, home: home, systemHome: systemHome) else {
            Log.line("path-registration: isolated/non-canonical home (\(binDir)) — skipping login-profile write")
            return false
        }
        ensureProfileEntry(dir: binDir, path: profile)
        return true
    }

    private static func ensureProfileEntry(dir: String, path: String) {
        let existing = (try? String(contentsOfFile: path, encoding: .utf8)) ?? ""
        let fileExisted = FileManager.default.fileExists(atPath: path)
        let final = nextProfileContent(existing: existing, binDir: dir)
        guard final != existing else { return }
        guard let data = final.data(using: .utf8) else { return }
        do {
            try data.write(to: URL(fileURLWithPath: path), options: .atomic)
            if !fileExisted {
                Log.line("path-registration: created \(path) with PATH entry")
            } else {
                Log.line("path-registration: updated PATH entry in \(path)")
            }
        } catch {
            Log.line("path-registration: could not write \(path): \(error)")
        }
    }
}
