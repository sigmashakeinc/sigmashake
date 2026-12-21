import AppKit
import Foundation
import SsfwContract

struct SsfwCellOk: Codable, Equatable {
    var ok: Bool
    var error: String?
}

struct SsfwPendingNavigationResult: Codable, Equatable {
    var url: String
}

struct SsfwBlobResult: Codable, Equatable {
    var path: String
}

struct SsfwHostInfo: Codable, Equatable {
    var platform: String
    var glass: Bool
    var reduceTransparency: Bool
    var opacity: Double

    static func opaque(reduceTransparency: Bool) -> SsfwHostInfo {
        SsfwHostInfo(platform: "mac", glass: false, reduceTransparency: reduceTransparency, opacity: 1)
    }

    @MainActor
    static func live(translucent: Bool, opacity: Double, reduceTransparency: Bool) -> SsfwHostInfo {
        SsfwHostInfo(
            platform: "mac", glass: translucent, reduceTransparency: reduceTransparency,
            opacity: DesktopGlassController.clampOpacity(opacity))
    }
}

final class TermsSession {
    static let currentVersion = "2026-06-13"
    static let maxVersionLength = 64

    private let flag = Locked(false)

    var accepted: Bool { flag.value }

    func record(version: String, now: Date = Date()) -> SsfwCellOk {
        let trimmed = version.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmed.isEmpty, trimmed.count <= Self.maxVersionLength,
            !trimmed.unicodeScalars.contains(where: { $0.properties.generalCategory == .control })
        else {
            return SsfwCellOk(ok: false, error: "The version of the Apache-2.0 terms is not valid.")
        }
        let stamp = ISO8601DateFormatter().string(from: now)
        WizardStateStore.save {
            $0.termsAccepted = true
            $0.termsVersion = trimmed
            $0.termsAcceptedAt = stamp
        }
        let saved = WizardStateStore.load()
        guard saved.termsAccepted == true, saved.termsVersion == trimmed else {
            Log.line("setTermsAccepted: the acceptance was not saved")
            return SsfwCellOk(ok: false, error: "The acceptance could not be saved.")
        }
        flag.mutate { $0 = true }
        Log.line("setTermsAccepted: version \(trimmed)")
        return SsfwCellOk(ok: true)
    }
}

final class PendingNavigation {
    static let maxLength = 2048

    private let slot = Locked<String?>(nil)

    static func isAcceptable(_ url: String) -> Bool {
        guard !url.isEmpty, url.utf8.count <= maxLength,
            !url.unicodeScalars.contains(where: {
                $0.properties.generalCategory == .control || $0.properties.isWhitespace
            })
        else { return false }
        if url.hasPrefix("/") { return !url.hasPrefix("//") && !url.hasPrefix("/\\") }
        guard let parts = URLComponents(string: url), parts.scheme == "http", parts.host == "127.0.0.1",
            parts.port != nil, parts.user == nil, parts.password == nil
        else { return false }
        return true
    }

    @discardableResult
    func queue(_ url: String) -> Bool {
        guard Self.isAcceptable(url) else {
            Log.line("pendingNavigation: refused a url (length=\(url.utf8.count))")
            return false
        }
        slot.mutate { $0 = url }
        return true
    }

    func take() -> String {
        var taken = ""
        slot.mutate {
            taken = $0 ?? ""
            $0 = nil
        }
        return taken
    }
}

final class BlobDownload {
    static let maxBase64Length = 16_777_216
    static let maxFilenameLength = 255

    var chooseDestination: @MainActor (_ suggestedFilename: String) async -> URL? = { name in
        await BlobDownload.nativePanel(suggestedFilename: name)
    }
    var write: (_ data: Data, _ url: URL) throws -> Void = { data, url in
        try data.write(to: url, options: [.atomic])
    }

    static func decode(_ contentB64: String) -> Data? {
        Data(base64Encoded: contentB64)
    }

    @MainActor
    func save(filename: String, contentB64: String) async throws -> SsfwBlobResult {
        guard contentB64.utf8.count <= Self.maxBase64Length else {
            throw RPCError("saveBlobDownload: the content is too large (the limit is 16 MiB of base64)")
        }
        guard let data = Self.decode(contentB64) else {
            throw RPCError("saveBlobDownload: the content is not valid base64")
        }
        let name = WebDownloadDelegate.sanitizedFilename(filename)
        guard let url = await chooseDestination(name) else {
            return SsfwBlobResult(path: "")
        }
        do {
            try write(data, url)
        } catch {
            Log.line("saveBlobDownload: write failed: \(error)")
            throw RPCError("saveBlobDownload: the file could not be written")
        }
        Log.line("saveBlobDownload: saved \(data.count) bytes")
        return SsfwBlobResult(path: url.path)
    }

    @MainActor
    static func nativePanel(suggestedFilename: String) async -> URL? {
        let panel = WebDownloadDelegate.makeSavePanel(suggestedFilename: suggestedFilename)
        AppActivator.activateApp()
        return await withCheckedContinuation { continuation in
            let finish: (NSApplication.ModalResponse) -> Void = { response in
                continuation.resume(returning: WebDownloadDelegate.destination(for: response, panelURL: panel.url))
            }
            if let present = WebDownloadDelegate.presentSavePanel {
                present(panel, finish)
            } else if let window = NSApp.keyWindow {
                panel.beginSheetModal(for: window, completionHandler: finish)
            } else {
                finish(panel.runModal())
            }
        }
    }
}

final class SsfwCells {
    let terms: TermsSession
    let pending: PendingNavigation
    let blob: BlobDownload

    var hostInfo: @MainActor () -> SsfwHostInfo?

    init(
        terms: TermsSession = TermsSession(),
        pending: PendingNavigation = PendingNavigation(),
        blob: BlobDownload = BlobDownload(),
        hostInfo: @escaping @MainActor () -> SsfwHostInfo? = { nil }
    ) {
        self.terms = terms
        self.pending = pending
        self.blob = blob
        self.hostInfo = hostInfo
    }
}

extension SSFWDesktopHost {
    func setTermsAccepted(version: String) async -> SsfwCellOk {
        cells.terms.record(version: version)
    }

    func getPendingNavigation() async -> SsfwPendingNavigationResult {
        SsfwPendingNavigationResult(url: cells.pending.take())
    }

    func desktopHostInfo() async -> SsfwHostInfo {
        let provider = cells.hostInfo
        let live = await MainActor.run { provider() }
        return live ?? SsfwHostInfo.opaque(reduceTransparency: desktopReduceTransparencyProvider())
    }

    func saveBlobDownload(filename: String, contentB64: String) async throws -> SsfwBlobResult {
        let blob = cells.blob
        return try await blob.save(filename: filename, contentB64: contentB64)
    }
}
