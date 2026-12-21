import AppKit
import Foundation
import XCTest

@testable import SigmaShakeDesktop

final class SecurityHardeningTests: SSDTestCase {

    func testSafeExternalURLAllowsPlainWebLinks() {
        for s in [
            "https://github.com/sigmashakeinc/sigmashake",
            "http://example.com/a?b=c",
            "HTTPS://Example.com/x",
        ] {
            XCTAssertTrue(AppContext.isSafeExternalURL(URL(string: s)!), s)
        }
    }

    func testSafeExternalURLRejectsEveryOtherScheme() {
        for s in [
            "file:///etc/passwd",
            "ssh://attacker.example/x",
            "smb://attacker.example/share",
            "x-apple.systempreferences:com.apple.preference.security",
            "javascript:alert(1)",
            "data:text/html,hi",
            "mailto:user@example.com",
            "ssgview://app/wizard/index.html",
            "about:blank",
        ] {
            XCTAssertFalse(AppContext.isSafeExternalURL(URL(string: s)!), s)
        }
    }

    func testSafeExternalURLRejectsMissingHostAndUserInfo() {
        XCTAssertFalse(AppContext.isSafeExternalURL(URL(string: "https:///nohost")!))
        XCTAssertFalse(AppContext.isSafeExternalURL(URL(string: "https://good.example@example.com/")!))
        XCTAssertFalse(AppContext.isSafeExternalURL(URL(string: "https://user:pw@example.com/")!))
    }

    func testOpenExternalDropsAFileURLAndKeepsAnHttpsURL() {
        let saved = AppContext.openURL
        defer { AppContext.openURL = saved }
        var opened: [String] = []
        AppContext.openURL = { opened.append($0.absoluteString) }
        AppContext.shared.openExternal("file:///etc/passwd")
        AppContext.shared.openExternal("ssh://attacker.example/x")
        AppContext.shared.openExternal("https://github.com/sigmashakeinc/sigmashake")
        XCTAssertEqual(opened, ["https://github.com/sigmashakeinc/sigmashake"])
    }

    func testMainFrameNavigationToAFileURLNeverReachesTheBrowser() {
        let saved = AppContext.openURL
        defer { AppContext.openURL = saved }
        var opened: [URL] = []
        AppContext.openURL = { opened.append($0) }
        let policy = WebDownloadDelegate.navigationDecision(
            url: URL(string: "file:///Applications/Utilities/Terminal.app")!,
            isMainFrame: true,
            isMAS: false,
            openExternal: { AppContext.shared.openExternal($0) })
        XCTAssertEqual(policy, .cancel)
        XCTAssertTrue(opened.isEmpty, "a file: URL must not reach the browser seam, got \(opened)")
    }

    private func makeViewsRoot() throws -> (root: URL, outside: URL) {
        let base = URL(fileURLWithPath: sandbox.path("symlink-views"), isDirectory: true)
        let root = base.appendingPathComponent("views", isDirectory: true)
        let outsideDir = base.appendingPathComponent("outside", isDirectory: true)
        try FileManager.default.createDirectory(at: root, withIntermediateDirectories: true)
        try FileManager.default.createDirectory(at: outsideDir, withIntermediateDirectories: true)
        try "inside".write(to: root.appendingPathComponent("ok.html"), atomically: true, encoding: .utf8)
        let secret = outsideDir.appendingPathComponent("secret.txt")
        try "secret".write(to: secret, atomically: true, encoding: .utf8)
        return (root, secret)
    }

    func testContainedFileURLAcceptsARegularFileInsideTheRoot() throws {
        let (root, _) = try makeViewsRoot()
        let resolved = ViewSchemeHandler.containedFileURL(root: root, relativePath: "ok.html")
        XCTAssertEqual(
            resolved?.resolvingSymlinksInPath().path,
            root.appendingPathComponent("ok.html").resolvingSymlinksInPath().path)
    }

    func testContainedFileURLRejectsDotDotEscape() throws {
        let (root, _) = try makeViewsRoot()
        XCTAssertNil(ViewSchemeHandler.containedFileURL(root: root, relativePath: "../outside/secret.txt"))
        XCTAssertNil(ViewSchemeHandler.containedFileURL(root: root, relativePath: "../../../../etc/passwd"))
    }

    func testContainedFileURLRejectsASymlinkFileThatPointsOutside() throws {
        let (root, secret) = try makeViewsRoot()
        try FileManager.default.createSymbolicLink(
            at: root.appendingPathComponent("link.txt"), withDestinationURL: secret)
        XCTAssertNil(ViewSchemeHandler.containedFileURL(root: root, relativePath: "link.txt"))
    }

    func testContainedFileURLRejectsAFileBehindASymlinkDirectory() throws {
        let (root, secret) = try makeViewsRoot()
        try FileManager.default.createSymbolicLink(
            at: root.appendingPathComponent("dir"),
            withDestinationURL: secret.deletingLastPathComponent())
        XCTAssertNil(ViewSchemeHandler.containedFileURL(root: root, relativePath: "dir/secret.txt"))
    }

    func testContainedFileURLAcceptsASymlinkThatStaysInsideTheRoot() throws {
        let (root, _) = try makeViewsRoot()
        try FileManager.default.createSymbolicLink(
            at: root.appendingPathComponent("alias.html"),
            withDestinationURL: root.appendingPathComponent("ok.html"))
        XCTAssertNotNil(ViewSchemeHandler.containedFileURL(root: root, relativePath: "alias.html"))
    }

    func testContainedFileURLKeepsAMissingFileInsideATempDirRoot() throws {
        let (root, _) = try makeViewsRoot()
        let realRoot = root.resolvingSymlinksInPath().standardizedFileURL
        for rel in ["missing.js", "no/such/dir/missing.js"] {
            let url = try XCTUnwrap(
                ViewSchemeHandler.containedFileURL(root: root, relativePath: rel), rel)
            XCTAssertTrue(url.path.hasPrefix(realRoot.path + "/"), "\(url.path) is not under \(realRoot.path)")
            XCTAssertFalse(FileManager.default.fileExists(atPath: url.path))
        }
    }

    func testContainedFileURLStillRejectsAnEscapeThroughAMissingTail() throws {
        let (root, secret) = try makeViewsRoot()
        try FileManager.default.createSymbolicLink(
            at: root.appendingPathComponent("dir"),
            withDestinationURL: secret.deletingLastPathComponent())
        XCTAssertNil(ViewSchemeHandler.containedFileURL(root: root, relativePath: "dir/missing.txt"))
        XCTAssertNil(ViewSchemeHandler.containedFileURL(root: root, relativePath: "dir/no/such/missing.txt"))
        XCTAssertNil(ViewSchemeHandler.containedFileURL(root: root, relativePath: "../outside/missing.txt"))
        try FileManager.default.createSymbolicLink(
            at: root.appendingPathComponent("dangling.txt"),
            withDestinationURL: secret.deletingLastPathComponent().appendingPathComponent("gone.txt"))
        XCTAssertNil(ViewSchemeHandler.containedFileURL(root: root, relativePath: "dangling.txt"))
    }

    func testSanitizedFilenameKeepsAPlainName() {
        XCTAssertEqual(WebDownloadDelegate.sanitizedFilename("report.pdf"), "report.pdf")
        XCTAssertEqual(WebDownloadDelegate.sanitizedFilename("ssg-config-bundle.json"), "ssg-config-bundle.json")
    }

    func testSanitizedFilenameDropsPathParts() {
        XCTAssertEqual(WebDownloadDelegate.sanitizedFilename("../../etc/passwd"), "passwd")
        XCTAssertEqual(WebDownloadDelegate.sanitizedFilename("a/b\\c.txt"), "c.txt")
        XCTAssertEqual(WebDownloadDelegate.sanitizedFilename("Macintosh HD:Users:x:note.txt"), "note.txt")
    }

    func testSanitizedFilenameDropsLeadingDotsSoNoHiddenFile() {
        XCTAssertEqual(WebDownloadDelegate.sanitizedFilename(".bashrc"), "bashrc")
        XCTAssertEqual(WebDownloadDelegate.sanitizedFilename(".."), "download")
    }

    func testSanitizedFilenameDropsControlAndBidiCharacters() {
        XCTAssertEqual(WebDownloadDelegate.sanitizedFilename("invoice\u{202E}fdp.exe"), "invoicefdp.exe")
        XCTAssertEqual(WebDownloadDelegate.sanitizedFilename("na\u{0}me\n.txt"), "name.txt")
    }

    func testSanitizedFilenameFallsBackWhenNothingIsLeft() {
        XCTAssertEqual(WebDownloadDelegate.sanitizedFilename(""), "download")
        XCTAssertEqual(WebDownloadDelegate.sanitizedFilename("///"), "download")
        XCTAssertEqual(WebDownloadDelegate.sanitizedFilename("   "), "download")
    }

    func testSanitizedFilenameCapsTheLength() {
        let long = String(repeating: "a", count: 600) + ".txt"
        XCTAssertLessThanOrEqual(WebDownloadDelegate.sanitizedFilename(long).count, 200)
    }

    private func invisible(_ value: UInt32) -> String {
        guard let scalar = Unicode.Scalar(value) else {
            preconditionFailure("not a Unicode scalar: \(value)")
        }
        return String(Character(scalar))
    }

    func testSanitizedFilenameDropsZeroWidthSpace() {
        let zwsp = invisible(0x200B)
        XCTAssertEqual(WebDownloadDelegate.sanitizedFilename("re\(zwsp)port.pdf"), "report.pdf")
    }

    func testSanitizedFilenameDropsWordJoiner() {
        let joiner = invisible(0x2060)
        XCTAssertEqual(WebDownloadDelegate.sanitizedFilename("re\(joiner)port.pdf"), "report.pdf")
    }

    func testSanitizedFilenameDropsByteOrderMark() {
        let bom = invisible(0xFEFF)
        XCTAssertEqual(WebDownloadDelegate.sanitizedFilename("re\(bom)port.pdf"), "report.pdf")
    }

    func testSanitizedFilenameInvisibleCharacterDoesNotHideALeadingDot() {
        for value: UInt32 in [0x200B, 0x2060, 0xFEFF] {
            XCTAssertEqual(
                WebDownloadDelegate.sanitizedFilename(invisible(value) + ".bashrc"), "bashrc",
                "U+\(String(value, radix: 16, uppercase: true)) before the dot")
        }
    }

    func testSanitizedFilenameStripsLeadingDotsAndSpacesInAnyOrder() {
        XCTAssertEqual(WebDownloadDelegate.sanitizedFilename(". .bashrc"), "bashrc")

        let capped = WebDownloadDelegate.sanitizedFilename(
            ". ." + String(repeating: "a", count: 300) + ".txt")
        XCTAssertTrue(capped.hasSuffix(".txt"), "the extension must survive: \(capped.suffix(12))")
        XCTAssertFalse(capped.hasPrefix("."), "no hidden file: \(capped.prefix(6))")
        XCTAssertFalse(capped.hasPrefix(" "), "no leading space: \(capped.prefix(6))")

        let odd = WebDownloadDelegate.sanitizedFilename(
            ". .a." + String(repeating: "x", count: 500))
        XCTAssertFalse(odd.hasPrefix("."), "no hidden file: \(odd.prefix(6))")
        XCTAssertFalse(odd.hasPrefix(" "), "no leading space: \(odd.prefix(6))")
    }

    func testSanitizedFilenameOnlyInvisibleCharactersFallsBack() {
        let all = [UInt32(0x200B), 0x2060, 0xFEFF].map { invisible($0) }.joined()
        XCTAssertEqual(WebDownloadDelegate.sanitizedFilename(all), "download")
    }

    func testSanitizedFilenameLengthCapKeepsTheExtension() {
        let long = String(repeating: "a", count: 600) + ".json"
        let name = WebDownloadDelegate.sanitizedFilename(long)
        XCTAssertTrue(name.hasSuffix(".json"), "the extension must survive the cap: \(name.suffix(12))")
        XCTAssertEqual(name.count, 200)
        XCTAssertTrue(name.hasPrefix("aaaa"))
    }

    func testSanitizedFilenameLengthCapKeepsTheLastExtensionOfAMultiDotName() {
        let long = String(repeating: "b", count: 400) + ".tar.gz"
        let name = WebDownloadDelegate.sanitizedFilename(long)
        XCTAssertTrue(name.hasSuffix(".gz"))
        XCTAssertEqual(name.count, 200)
    }

    func testSanitizedFilenameLengthCapWithAnOverlongExtensionStillBounds() {
        let long = "a." + String(repeating: "x", count: 500)
        let name = WebDownloadDelegate.sanitizedFilename(long)
        XCTAssertLessThanOrEqual(name.count, 200)
        XCTAssertFalse(name.isEmpty)
    }

    func testSanitizedFilenameNameAtTheLimitIsUnchanged() {
        let exact = String(repeating: "c", count: 195) + ".json"
        XCTAssertEqual(exact.count, 200)
        XCTAssertEqual(WebDownloadDelegate.sanitizedFilename(exact), exact)
    }

    func testMakeSavePanelUsesTheCleanName() throws {
        let dir = URL(fileURLWithPath: sandbox.path("savepanel"), isDirectory: true)
        try FileManager.default.createDirectory(at: dir, withIntermediateDirectories: true)
        let panel = WebDownloadDelegate.makeSavePanel(
            suggestedFilename: "../../.ssh/authorized_keys", directory: dir)
        XCTAssertEqual(panel.nameFieldStringValue, "authorized_keys")
        XCTAssertEqual(panel.message, "Choose where to save authorized_keys")
    }

    func testClientIdValidation() {
        for ok in ["all", "claude-code", "vscode.insiders", "cursor_2"] {
            XCTAssertTrue(WizardRPC.isValidClientId(ok), ok)
        }
        for bad in ["", "--evil", "a b", "a=b", "x/../y", "-x", ".x", String(repeating: "a", count: 64)] {
            XCTAssertFalse(WizardRPC.isValidClientId(bad), bad)
        }
    }

    private func installRecordingSsg() -> String {
        let marker = sandbox.path("ssg-called.marker")
        let stub = sandbox.makeFakeExecutable(
            "bin/ssg", body: "#!/bin/sh\necho \"$@\" >> \"\(marker)\"\nexit 0\n")
        setenv("SSG_BIN", stub, 1)
        return marker
    }

    func testCliAuthInstallTokenIsUnhandledAndNeverSpawnsSsg() async throws {
        let marker = installRecordingSsg()
        for token in ["bad token\n", "abc123"] {
            do {
                _ = try await WizardRPC().handle(method: "cliAuthInstallToken", params: ["token": token])
                XCTFail("cliAuthInstallToken must be unhandled")
            } catch {
                XCTAssertTrue(error is RPCError)
            }
        }
        XCTAssertFalse(FileManager.default.fileExists(atPath: marker), "ssg must not run for a token")
    }

    func testGetInitPlanRejectsABadClientBeforeAnySpawn() async throws {
        let marker = installRecordingSsg()
        let res = try await WizardRPC().handle(method: "getInitPlan", params: ["client": "--evil flag"])
        let dict = try XCTUnwrap(res as? [String: Any])
        XCTAssertEqual(dict["ok"] as? Bool, false)
        XCTAssertTrue((dict["error"] as? String)?.contains("client") == true)
        XCTAssertFalse(FileManager.default.fileExists(atPath: marker), "ssg must not run for a bad client id")
    }

    func testRunInstallRejectsABadClientBeforeAnySpawn() async throws {
        let marker = installRecordingSsg()
        let res = try await WizardRPC().handle(method: "runInstall", params: ["client": "a=b"])
        let dict = try XCTUnwrap(res as? [String: Any])
        XCTAssertEqual(dict["ok"] as? Bool, false)
        XCTAssertTrue((dict["error"] as? String)?.contains("client") == true)
        XCTAssertFalse(FileManager.default.fileExists(atPath: marker), "ssg must not run for a bad client id")
    }
}
