import AppKit
import CryptoKit
import Foundation

struct DesktopVersionsResponse: Codable {
    let channel: String
    let latest: String
    let versions: [DesktopVersionEntry]
}

struct DesktopVersionEntry: Codable {
    let version: String
    let filename: String
    let url: String
    let sha256: String?
    let size: Int
    let uploaded: String
}

enum RollbackError: Error, CustomStringConvertible {
    case noOlderVersion
    case downloadFailed(String)
    case checksumMismatch(expected: String, computed: String)
    case signatureRejected(String)

    var description: String {
        switch self {
        case .noOlderVersion:
            return "No older version is available to roll back to."
        case .downloadFailed(let detail):
            return "Download failed: \(detail)"
        case .checksumMismatch(let expected, let computed):
            return
                "Downloaded file failed the integrity check (expected \(expected), got \(computed)) and was deleted."
        case .signatureRejected(let reason):
            return "Rollback refused: \(reason). Nothing was installed."
        }
    }
}

final class RollbackRedirectGuard: NSObject, URLSessionTaskDelegate {
    func urlSession(
        _ session: URLSession, task: URLSessionTask,
        willPerformHTTPRedirection response: HTTPURLResponse, newRequest request: URLRequest,
        completionHandler: @escaping (URLRequest?) -> Void
    ) {
        completionHandler(Self.allowsRedirect(to: request.url) ? request : nil)
    }

    static func allowsRedirect(to url: URL?) -> Bool {
        guard let url, let parts = URLComponents(url: url, resolvingAgainstBaseURL: false) else { return false }
        return parts.scheme?.lowercased() == "https"
            && RollbackController.isAllowedDownloadHost(parts.host)
            && parts.port == nil && parts.user == nil && parts.password == nil
    }
}

@MainActor
final class RollbackController: NSObject {
    static let versionsEndpoint = URL(string: "https://github.com/sigmashakeinc/sigmashake/releases/download/updates/desktop-mac-versions.json")!

    var canRollback: Bool { !SsgPath.isMAS }

    static func pickCandidate(installed: String, versions: [DesktopVersionEntry]) -> DesktopVersionEntry? {
        versions
            .filter { SemVer.compare($0.version, installed) < 0 }
            .max { SemVer.compare($0.version, $1.version) < 0 }
    }

    static func skipVersion(latest: String, installed: String) -> String {
        SemVer.compare(latest, installed) >= 0 ? latest : installed
    }

    nonisolated static let releasesHost = "github.com"
    nonisolated static let assetHostSuffix = ".githubusercontent.com"
    nonisolated static let releasesPathPrefix = "/sigmashakeinc/sigmashake/releases/download/desktop-mac-v"

    nonisolated static func isAllowedDownloadHost(_ host: String?) -> Bool {
        guard let host = host?.lowercased(), !host.isEmpty else { return false }
        if host == releasesHost { return true }
        return host.hasSuffix(assetHostSuffix) && host.count > assetHostSuffix.count
    }

    nonisolated static func isAllowedDownloadURL(_ url: URL) -> Bool {
        guard let parts = URLComponents(url: url, resolvingAgainstBaseURL: false) else { return false }
        guard parts.scheme?.lowercased() == "https" else { return false }
        let host = parts.host?.lowercased()
        guard host == releasesHost else { return false }
        guard parts.port == nil, parts.user == nil, parts.password == nil else { return false }
        guard parts.query == nil, parts.fragment == nil else { return false }
        let path = parts.percentEncodedPath
        guard path.hasPrefix(releasesPathPrefix), path.lowercased().hasSuffix(".dmg") else { return false }
        let decoded = (path.removingPercentEncoding ?? path)
        for segment in decoded.split(separator: "/", omittingEmptySubsequences: false).dropFirst() {
            if segment == "." || segment == ".." || segment.contains("\\") { return false }
        }
        return !decoded.contains("\0")
    }

    nonisolated static func isSafeFilename(_ name: String) -> Bool {
        !name.isEmpty && name != "." && name != ".." && !name.contains("/") && !name.contains("\\")
            && !name.contains("\0")
    }

    static func sha256Hex(of fileURL: URL) throws -> String {
        let data = try Data(contentsOf: fileURL, options: .mappedIfSafe)
        let digest = SHA256.hash(data: data)
        return digest.map { String(format: "%02x", $0) }.joined()
    }

    static func verify(expected: String?, computed: String) -> Bool {
        guard let expected, !expected.isEmpty else { return true }
        return expected.caseInsensitiveCompare(computed) == .orderedSame
    }

    var updateSigningKeyHex: String = UpdateSigningKey.publicKeySpkiHex

    var fetchData: (URL) async throws -> Data = { url in
        let (data, response) = try await URLSession.shared.data(from: url)
        if let http = response as? HTTPURLResponse, !(200..<300).contains(http.statusCode) {
            throw RollbackError.downloadFailed("HTTP \(http.statusCode) fetching \(url)")
        }
        return data
    }

    var downloadFile: (URL, URL) async throws -> Void = { source, destination in
        let (tmp, response) = try await URLSession.shared.download(
            from: source, delegate: RollbackRedirectGuard())
        if let http = response as? HTTPURLResponse, !(200..<300).contains(http.statusCode) {
            throw RollbackError.downloadFailed("HTTP \(http.statusCode) downloading \(source)")
        }
        try? FileManager.default.removeItem(at: destination)
        try FileManager.default.moveItem(at: tmp, to: destination)
    }

    var downloadsDirectory: () -> URL = {
        FileManager.default.urls(for: .downloadsDirectory, in: .userDomainMask).first
            ?? URL(fileURLWithPath: Paths.homeDir()).appendingPathComponent("Downloads")
    }

    var openDownload: (URL) -> Void = { NSWorkspace.shared.open($0) }

    var presentInstallInstructions: (String) -> Void = { version in
        let alert = NSAlert()
        alert.alertStyle = .informational
        alert.messageText = "Roll Back to v\(version)"
        alert.informativeText =
            "The v\(version) disk image has opened. Quit SigmaShake Desktop, drag the app inside it into Applications to replace the current build, then relaunch."
        alert.addButton(withTitle: "Quit Now")
        alert.addButton(withTitle: "Later")
        if alert.runModal() == .alertFirstButtonReturn {
            AppContext.shared.gracefulShutdown(.rollback)
        }
    }

    var presentError: (String) -> Void = { detail in
        Log.line("rollback: failed — \(detail)")
        let alert = NSAlert()
        alert.alertStyle = .warning
        alert.messageText = "Roll Back Failed"
        alert.informativeText = detail
        alert.addButton(withTitle: "OK")
        alert.runModal()
    }

    func startRollback() {
        guard canRollback else { return }
        Task { [weak self] in
            guard let self else { return }
            do {
                try await self.performRollback()
            } catch {
                let message = (error as? RollbackError)?.description ?? "\(error)"
                self.presentError(message)
            }
        }
    }

    func rollbackCandidateAndFeed() async throws -> (candidate: DesktopVersionEntry, feed: DesktopVersionsResponse) {
        if let reason = UpdateManifestSignature.keyRefusal(publicKeySpkiHex: updateSigningKeyHex) {
            throw RollbackError.signatureRejected(reason)
        }
        let data = try await fetchData(Self.versionsEndpoint)
        let response = try JSONDecoder().decode(DesktopVersionsResponse.self, from: data)
        guard let candidate = Self.pickCandidate(installed: AppVersion.current, versions: response.versions) else {
            throw RollbackError.noOlderVersion
        }
        return (candidate, response)
    }

    func rollbackCandidate() async throws -> DesktopVersionEntry {
        try await rollbackCandidateAndFeed().candidate
    }

    func performRollback() async throws {
        let installed = AppVersion.current
        let (candidate, response) = try await rollbackCandidateAndFeed()
        guard let sourceURL = URL(string: candidate.url) else {
            throw RollbackError.downloadFailed("malformed download URL for v\(candidate.version)")
        }
        guard Self.isAllowedDownloadURL(sourceURL) else {
            throw RollbackError.downloadFailed("refused download URL for v\(candidate.version): not on the allowed download host")
        }
        guard Self.isSafeFilename(candidate.filename) else {
            throw RollbackError.downloadFailed("refused filename for v\(candidate.version): path separator or dot segment")
        }

        let downloadsDir = downloadsDirectory()
        let destination = downloadsDir.appendingPathComponent(candidate.filename)

        try await downloadFile(sourceURL, destination)

        let computed = try Self.sha256Hex(of: destination)
        Log.line("rollback: downloaded \(candidate.filename) sha256=\(computed)")
        guard Self.verify(expected: candidate.sha256, computed: computed) else {
            try? FileManager.default.removeItem(at: destination)
            throw RollbackError.checksumMismatch(expected: candidate.sha256 ?? "", computed: computed)
        }

        var signatureDocument: Data?
        if let sigURL = UpdateManifestSignature.signatureURL(version: candidate.version) {
            signatureDocument = try? await fetchData(sigURL)
        }
        if let reason = UpdateManifestSignature.verify(
            artifactSHA256: computed,
            version: candidate.version,
            signatureDocument: signatureDocument,
            publicKeySpkiHex: updateSigningKeyHex
        ) {
            try? FileManager.default.removeItem(at: destination)
            throw RollbackError.signatureRejected(reason)
        }

        let pinTarget = Self.skipVersion(latest: response.latest, installed: installed)
        RollbackPinStore.save(
            RollbackPin(
                skipVersion: pinTarget,
                rolledBackTo: candidate.version,
                reason: "user rollback via menu",
                at: ISO8601DateFormatter().string(from: Date())
            ))
        Log.line("rollback: pinned skipVersion=\(pinTarget) rolledBackTo=\(candidate.version)")

        openDownload(destination)
        presentInstallInstructions(candidate.version)
    }
}
