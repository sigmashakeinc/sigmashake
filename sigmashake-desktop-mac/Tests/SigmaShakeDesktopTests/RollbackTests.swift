import CryptoKit
import Foundation
import XCTest

@testable import SigmaShakeDesktop

final class RollbackTests: SSDTestCase {
    private static let legacyPagesHost = ["sigmashakeinc", "github", "io"].joined(separator: ".")
    private static let legacyRepoPath = ["sigmashakeinc", "sigmashake-desktop"].joined(separator: "/")
    private static let at = "@"

    func testSemVerCompareOrdering() {
        XCTAssertEqual(SemVer.compare("1.0.8", "1.0.9"), -1)
        XCTAssertEqual(SemVer.compare("1.0.9", "1.0.8"), 1)
        XCTAssertEqual(SemVer.compare("1.0.9", "1.0.9"), 0)
    }

    func testSemVerCompareMissingTrailingComponentsAreZero() {
        XCTAssertEqual(SemVer.compare("1.0", "1.0.0"), 0)
        XCTAssertEqual(SemVer.compare("1.0.1", "1.0"), 1)
    }

    func testSemVerCompareNonNumericComponentDoesNotCrash() {
        XCTAssertEqual(SemVer.compare("1.0.x", "1.0.0"), 0)
    }

    func testRollbackPinStoreLoadReturnsNilWhenFileMissing() {
        XCTAssertNil(RollbackPinStore.load())
    }

    func testRollbackPinStoreRoundTrips() throws {
        let pin = RollbackPin(
            skipVersion: "1.0.9", rolledBackTo: "1.0.8", reason: "user rollback via menu",
            at: "2026-08-13T20:00:00Z")
        RollbackPinStore.save(pin)
        let loaded = try XCTUnwrap(RollbackPinStore.load())
        XCTAssertEqual(loaded, pin)
    }

    func testRollbackPinStoreWritesExpectedCamelCaseJSON() throws {
        RollbackPinStore.save(
            RollbackPin(
                skipVersion: "1.0.9", rolledBackTo: "1.0.8", reason: "user rollback via menu",
                at: "2026-08-13T20:00:00Z"))
        let data = try XCTUnwrap(
            FileManager.default.contents(atPath: sandbox.path("desktop-rollback.json")))
        let obj = try XCTUnwrap(JSONSerialization.jsonObject(with: data) as? [String: Any])
        XCTAssertEqual(obj["skipVersion"] as? String, "1.0.9")
        XCTAssertEqual(obj["rolledBackTo"] as? String, "1.0.8")
        XCTAssertEqual(obj["reason"] as? String, "user rollback via menu")
        XCTAssertEqual(obj["at"] as? String, "2026-08-13T20:00:00Z")
    }

    func testRollbackPinStoreLeavesNoStrayTempFiles() throws {
        RollbackPinStore.save(
            RollbackPin(skipVersion: "1.0.9", rolledBackTo: "1.0.8", reason: "x", at: "x"))
        let entries = try FileManager.default.contentsOfDirectory(atPath: sandbox.home)
        XCTAssertFalse(entries.contains { $0.hasSuffix(".tmp") })
    }

    func testRollbackPinStoreOverwritesPriorPin() throws {
        RollbackPinStore.save(
            RollbackPin(skipVersion: "1.0.9", rolledBackTo: "1.0.8", reason: "old", at: "t1"))
        RollbackPinStore.save(
            RollbackPin(skipVersion: "1.0.10", rolledBackTo: "1.0.9", reason: "new", at: "t2"))
        let loaded = try XCTUnwrap(RollbackPinStore.load())
        XCTAssertEqual(loaded.skipVersion, "1.0.10")
        XCTAssertEqual(loaded.reason, "new")
    }

    func testRollbackPinStoreLoadReturnsNilOnMalformedJSON() {
        sandbox.write("desktop-rollback.json", "{ not json")
        XCTAssertNil(RollbackPinStore.load(), "a corrupt pin file must degrade to nil, never throw/crash")
    }

    func testRollbackPinStoreClearDeletesFile() {
        RollbackPinStore.save(
            RollbackPin(skipVersion: "1.0.9", rolledBackTo: "1.0.8", reason: "x", at: "x"))
        XCTAssertNotNil(RollbackPinStore.load())
        RollbackPinStore.clear()
        XCTAssertNil(RollbackPinStore.load())
    }

    func testRollbackPinStoreClearOnMissingFileIsHarmless() {
        RollbackPinStore.clear()
        XCTAssertNil(RollbackPinStore.load())
    }

    func testRollbackVetoSkipsExactPinnedVersion() {
        let pin = RollbackPin(skipVersion: "1.0.9", rolledBackTo: "1.0.8", reason: "x", at: "x")
        XCTAssertTrue(RollbackVeto.shouldSkip(itemVersion: "1.0.9", pin: pin))
    }

    func testRollbackVetoAllowsStrictlyNewerVersion() {
        let pin = RollbackPin(skipVersion: "1.0.9", rolledBackTo: "1.0.8", reason: "x", at: "x")
        XCTAssertFalse(RollbackVeto.shouldSkip(itemVersion: "1.0.10", pin: pin))
        XCTAssertTrue(RollbackVeto.supersedes(itemVersion: "1.0.10", pin: pin))
    }

    func testRollbackVetoAllowsOlderVersionWithoutClearingPin() {
        let pin = RollbackPin(skipVersion: "1.0.9", rolledBackTo: "1.0.8", reason: "x", at: "x")
        XCTAssertFalse(RollbackVeto.shouldSkip(itemVersion: "1.0.8", pin: pin))
        XCTAssertFalse(RollbackVeto.supersedes(itemVersion: "1.0.8", pin: pin))
    }

    func testRollbackVetoWithNoPinNeverVetoesOrSupersedes() {
        XCTAssertFalse(RollbackVeto.shouldSkip(itemVersion: "1.0.9", pin: nil))
        XCTAssertFalse(RollbackVeto.supersedes(itemVersion: "1.0.9", pin: nil))
    }

    private func entry(_ version: String) -> DesktopVersionEntry {
        DesktopVersionEntry(
            version: version, filename: "SigmaShake Desktop-\(version).dmg",
            url: "https://github.com/sigmashakeinc/sigmashake/releases/download/desktop-mac-v\(version)/SigmaShake%20Desktop-\(version).dmg",
            sha256: nil, size: 1, uploaded: "2026-08-01T00:00:00Z")
    }

    func testPickCandidatePicksNewestStrictlyOlderThanInstalled() {
        let versions = [entry("1.0.9"), entry("1.0.7"), entry("1.0.8")]
        let candidate = RollbackController.pickCandidate(installed: "1.0.9", versions: versions)
        XCTAssertEqual(candidate?.version, "1.0.8")
    }

    func testPickCandidateIgnoresFeedOrdering() {
        let versions = [entry("1.0.6"), entry("1.0.9"), entry("1.0.7"), entry("1.0.8")]
        let candidate = RollbackController.pickCandidate(installed: "1.0.9", versions: versions)
        XCTAssertEqual(candidate?.version, "1.0.8")
    }

    func testPickCandidateExcludesEqualAndNewerVersions() {
        let versions = [entry("1.0.9"), entry("1.0.10")]
        let candidate = RollbackController.pickCandidate(installed: "1.0.9", versions: versions)
        XCTAssertNil(candidate, "no version is strictly older than installed")
    }

    func testPickCandidateReturnsNilOnEmptyList() {
        XCTAssertNil(RollbackController.pickCandidate(installed: "1.0.9", versions: []))
    }

    func testSkipVersionUsesLatestWhenAtOrAheadOfInstalled() {
        XCTAssertEqual(RollbackController.skipVersion(latest: "1.0.9", installed: "1.0.9"), "1.0.9")
        XCTAssertEqual(RollbackController.skipVersion(latest: "1.0.10", installed: "1.0.9"), "1.0.10")
    }

    func testSkipVersionFallsBackToInstalledWhenCDNIsBehind() {
        XCTAssertEqual(RollbackController.skipVersion(latest: "1.0.8", installed: "1.0.9"), "1.0.9")
    }

    func testVerifyPassesWhenExpectedIsNil() {
        XCTAssertTrue(RollbackController.verify(expected: nil, computed: "deadbeef"))
    }

    func testVerifyPassesWhenExpectedIsEmptyString() {
        XCTAssertTrue(RollbackController.verify(expected: "", computed: "deadbeef"))
    }

    func testVerifyPassesOnCaseInsensitiveMatch() {
        XCTAssertTrue(RollbackController.verify(expected: "DEADBEEF", computed: "deadbeef"))
    }

    func testVerifyFailsClosedOnMismatch() {
        XCTAssertFalse(RollbackController.verify(expected: "deadbeef", computed: "cafef00d"))
    }

    func testSha256HexMatchesCryptoKitComputation() throws {
        let path = sandbox.write("rollback-fixture.bin", "hello sigmashake")
        let url = URL(fileURLWithPath: path)
        let computed = try RollbackController.sha256Hex(of: url)
        let expected = SHA256.hash(data: Data("hello sigmashake".utf8))
            .map { String(format: "%02x", $0) }.joined()
        XCTAssertEqual(computed, expected)
        XCTAssertEqual(computed.count, 64, "sha256 hex digest must be 64 chars")
    }

    @MainActor
    func testStartRollbackHappyPathWritesPinAndOpensDMG() async throws {
        let controller = RollbackController()
        let versionsJSON = """
            {"channel":"swift","latest":"1.0.9","versions":[
              {"version":"0.0.2","filename":"SigmaShake Desktop-0.0.2.dmg","url":"https://github.com/sigmashakeinc/sigmashake/releases/download/desktop-mac-v0.0.2/SigmaShake%20Desktop-0.0.2.dmg","sha256":null,"size":1,"uploaded":"2026-08-01T00:00:00Z"},
              {"version":"0.0.1","filename":"SigmaShake Desktop-0.0.1.dmg","url":"https://github.com/sigmashakeinc/sigmashake/releases/download/desktop-mac-v0.0.1/SigmaShake%20Desktop-0.0.1.dmg","sha256":null,"size":1,"uploaded":"2026-07-01T00:00:00Z"}
            ]}
            """
        let signer = Curve25519.Signing.PrivateKey()
        controller.updateSigningKeyHex = SigTestKit.spkiHex(signer.publicKey)
        let signatureDocument = SigTestKit.document(
            key: signer, version: "0.0.2", sha256: SigTestKit.sha256Hex(Data("fake dmg bytes".utf8)))
        controller.fetchData = { url in
            url == RollbackController.versionsEndpoint ? Data(versionsJSON.utf8) : signatureDocument
        }

        let downloadCalled = expectation(description: "downloadFile invoked")
        let destinationDir = sandbox.path("downloads")
        try FileManager.default.createDirectory(atPath: destinationDir, withIntermediateDirectories: true)
        controller.downloadsDirectory = { URL(fileURLWithPath: destinationDir) }
        controller.downloadFile = { _, destination in
            try Data("fake dmg bytes".utf8).write(to: destination)
            downloadCalled.fulfill()
        }
        var openedURL: URL?
        var installVersion: String?
        controller.openDownload = { openedURL = $0 }
        controller.presentInstallInstructions = { installVersion = $0 }

        controller.startRollback()
        await fulfillment(of: [downloadCalled], timeout: 2.0)

        var pin: RollbackPin?
        let deadline = Date().addingTimeInterval(2.0)
        while pin == nil, Date() < deadline {
            pin = RollbackPinStore.load()
            if pin == nil { try await Task.sleep(nanoseconds: 20_000_000) }
        }
        let loaded = try XCTUnwrap(pin, "rollback flow must write the pin file on success")
        XCTAssertEqual(loaded.rolledBackTo, "0.0.2")
        XCTAssertEqual(loaded.reason, "user rollback via menu")
        XCTAssertEqual(installVersion, "0.0.2")
        XCTAssertEqual(openedURL?.lastPathComponent, "SigmaShake Desktop-0.0.2.dmg")
    }

    @MainActor
    private func assertRollbackRefusedBySignature(
        signatureDocument: @escaping (Curve25519.Signing.PrivateKey, String) -> Data?,
        trustedKey: Curve25519.Signing.PrivateKey = Curve25519.Signing.PrivateKey(),
        file: StaticString = #filePath,
        line: UInt = #line
    ) async throws {
        let controller = RollbackController()
        let versionsJSON = """
            {"channel":"swift","latest":"1.0.9","versions":[
              {"version":"0.0.2","filename":"SigmaShake Desktop-0.0.2.dmg","url":"https://github.com/sigmashakeinc/sigmashake/releases/download/desktop-mac-v0.0.2/SigmaShake%20Desktop-0.0.2.dmg","sha256":null,"size":1,"uploaded":"2026-08-01T00:00:00Z"}
            ]}
            """
        let dmgBytes = Data("fake dmg bytes".utf8)
        let dmgSha = SigTestKit.sha256Hex(dmgBytes)
        controller.updateSigningKeyHex = SigTestKit.spkiHex(trustedKey.publicKey)
        controller.fetchData = { url in
            if url == RollbackController.versionsEndpoint { return Data(versionsJSON.utf8) }
            guard let doc = signatureDocument(trustedKey, dmgSha) else {
                throw RollbackError.downloadFailed("HTTP 404 fetching \(url)")
            }
            return doc
        }
        let destinationDir = sandbox.path("downloads-refused")
        try FileManager.default.createDirectory(atPath: destinationDir, withIntermediateDirectories: true)
        controller.downloadsDirectory = { URL(fileURLWithPath: destinationDir) }
        controller.downloadFile = { _, destination in try dmgBytes.write(to: destination) }
        var opened = false
        var instructed = false
        controller.openDownload = { _ in opened = true }
        controller.presentInstallInstructions = { _ in instructed = true }
        RollbackPinStore.clear()

        do {
            try await controller.performRollback()
            XCTFail("performRollback must refuse a DMG with a bad signature", file: file, line: line)
        } catch let error as RollbackError {
            guard case .signatureRejected = error else {
                return XCTFail("expected signatureRejected, got \(error)", file: file, line: line)
            }
        }
        XCTAssertFalse(
            FileManager.default.fileExists(atPath: destinationDir + "/SigmaShake Desktop-0.0.2.dmg"),
            "a refused DMG must be deleted", file: file, line: line)
        XCTAssertNil(RollbackPinStore.load(), "a refused rollback must not write the pin", file: file, line: line)
        XCTAssertFalse(opened, "a refused DMG must not be opened", file: file, line: line)
        XCTAssertFalse(instructed, "a refused rollback must show no install instructions", file: file, line: line)
    }

    @MainActor
    func testPerformRollbackRefusesAMutatedSignature() async throws {
        try await assertRollbackRefusedBySignature { key, sha in
            SigTestKit.document(key: key, version: "0.0.2", sha256: sha, mutateSignature: true)
        }
    }

    @MainActor
    func testPerformRollbackRefusesASignatureFromAnotherKey() async throws {
        try await assertRollbackRefusedBySignature { _, sha in
            SigTestKit.document(key: Curve25519.Signing.PrivateKey(), version: "0.0.2", sha256: sha)
        }
    }

    @MainActor
    func testPerformRollbackRefusesAMissingSignature() async throws {
        try await assertRollbackRefusedBySignature { _, _ in nil }
    }

    @MainActor
    private func assertRollbackRefusedBeforeDownload(
        url: String, filename: String = "SigmaShake Desktop-0.0.2.dmg",
        file: StaticString = #filePath, line: UInt = #line
    ) async throws {
        let controller = RollbackController()
        let versionsJSON = """
            {"channel":"swift","latest":"1.0.9","versions":[
              {"version":"0.0.2","filename":"\(filename)","url":"\(url)","sha256":null,"size":1,"uploaded":"2026-08-01T00:00:00Z"}
            ]}
            """
        let signer = Curve25519.Signing.PrivateKey()
        controller.updateSigningKeyHex = SigTestKit.spkiHex(signer.publicKey)
        controller.fetchData = { _ in Data(versionsJSON.utf8) }
        let destinationDir = sandbox.path("downloads-ssrf")
        try FileManager.default.createDirectory(atPath: destinationDir, withIntermediateDirectories: true)
        controller.downloadsDirectory = { URL(fileURLWithPath: destinationDir) }
        var downloadCalled = false
        controller.downloadFile = { _, _ in downloadCalled = true }
        var opened = false
        controller.openDownload = { _ in opened = true }
        controller.presentInstallInstructions = { _ in opened = true }
        RollbackPinStore.clear()

        do {
            try await controller.performRollback()
            XCTFail("performRollback must refuse \(url) / \(filename)", file: file, line: line)
        } catch let error as RollbackError {
            guard case .downloadFailed = error else {
                return XCTFail("expected downloadFailed, got \(error)", file: file, line: line)
            }
        }
        XCTAssertFalse(downloadCalled, "a refused URL must never reach downloadFile", file: file, line: line)
        XCTAssertFalse(opened, "a refused rollback must not open anything", file: file, line: line)
        XCTAssertNil(RollbackPinStore.load(), "a refused rollback must not write the pin", file: file, line: line)
    }

    @MainActor
    func testPerformRollbackRefusesAnOffHostURL() async throws {
        try await assertRollbackRefusedBeforeDownload(url: "https://evil.example.com/desktop/swift/x.dmg")
    }

    @MainActor
    func testPerformRollbackRefusesALoopbackAndMetadataURL() async throws {
        try await assertRollbackRefusedBeforeDownload(url: "https://127.0.0.1/desktop/swift/x.dmg")
        try await assertRollbackRefusedBeforeDownload(url: "https://169.254.169.254/desktop/swift/x.dmg")
    }

    @MainActor
    func testPerformRollbackRefusesAPlainHTTPURL() async throws {
        try await assertRollbackRefusedBeforeDownload(
            url: "http://github.com/sigmashakeinc/sigmashake/releases/download/desktop-mac-v0.0.2/x.dmg")
    }

    @MainActor
    func testPerformRollbackRefusesAFilenameWithAPathSeparator() async throws {
        try await assertRollbackRefusedBeforeDownload(
            url: "https://github.com/sigmashakeinc/sigmashake/releases/download/desktop-mac-v0.0.2/x.dmg", filename: "../../escape.dmg")
    }

    func testIsAllowedDownloadURLAcceptsTheRealFeedShape() throws {
        let ok = try XCTUnwrap(
            URL(string: "https://github.com/sigmashakeinc/sigmashake/releases/download/desktop-mac-v0.0.2/SigmaShake%20Desktop-0.0.2.dmg"))
        XCTAssertTrue(RollbackController.isAllowedDownloadURL(ok))
    }

    func testIsAllowedDownloadURLRefusesTheManifestHostForBinaries() throws {
        let url = try XCTUnwrap(URL(string: "https://\(Self.legacyPagesHost)/updates/desktop/swift/x.dmg"))
        XCTAssertFalse(RollbackController.isAllowedDownloadURL(url))
    }

    func testIsAllowedDownloadURLRefusesEveryOtherShape() throws {
        let refused = [
            "http://github.com/sigmashakeinc/sigmashake/releases/download/desktop-mac-v0.0.2/x.dmg",
            "https://github.com.evil.example/sigmashakeinc/sigmashake/releases/download/desktop-mac-v0.0.2/x.dmg",
            "https://evil.example/github.com/sigmashakeinc/sigmashake/releases/download/desktop-mac-v0.0.2/x.dmg",
            "https://github.com\(Self.at)evil.example/sigmashakeinc/sigmashake/releases/download/desktop-mac-v0.0.2/x.dmg",
            "https://user:pw\(Self.at)github.com/sigmashakeinc/sigmashake/releases/download/desktop-mac-v0.0.2/x.dmg",
            "https://github.com:8443/sigmashakeinc/sigmashake/releases/download/desktop-mac-v0.0.2/x.dmg",
            "https://github.com/other/repo/releases/download/mac-v0.0.2/x.dmg",
            "https://github.com/sigmashakeinc/sigmashake/releases/download/desktop-mac-v0.0.2/x.zip",
            "https://github.com/sigmashakeinc/sigmashake/releases/download/desktop-mac-v0.0.2/../../secret.dmg",
            "https://github.com/sigmashakeinc/sigmashake/releases/download/desktop-mac-v0.0.2/%2e%2e/secret.dmg",
            "https://github.com/sigmashakeinc/sigmashake/releases/download/desktop-mac-v0.0.2/x.dmg?next=https://evil.example",
            "https://objects.githubusercontent.com/x.dmg",
            "https://\(Self.legacyPagesHost)/other/x.dmg",
            "https://github.com/sigmashakeinc/sigmashake/releases/download/mac-v0.0.2/x.dmg",
            "https://github.com/\(Self.legacyRepoPath)/releases/download/desktop-mac-v0.0.2/x.dmg",
            "https://evilgithubusercontent.com/x.dmg",
            "https://download.sigmashake.com/desktop/swift/x.dmg",
            "file:///etc/passwd",
        ]
        for raw in refused {
            let url = try XCTUnwrap(URL(string: raw), raw)
            XCTAssertFalse(RollbackController.isAllowedDownloadURL(url), "must refuse \(raw)")
        }
    }

    func testIsSafeFilenameRefusesSeparatorsAndDotSegments() {
        XCTAssertTrue(RollbackController.isSafeFilename("SigmaShake Desktop-0.0.2.dmg"))
        for bad in ["", ".", "..", "../x.dmg", "a/b.dmg", "a\\b.dmg"] {
            XCTAssertFalse(RollbackController.isSafeFilename(bad), "must refuse \(bad)")
        }
    }

    func testDownloadHostAllowlistMatchesTheContract() {
        for host in [
            "github.com", "GitHub.com", "objects.githubusercontent.com",
            "release-assets.githubusercontent.com",
        ] {
            XCTAssertTrue(RollbackController.isAllowedDownloadHost(host), host)
        }
        for host in [
            "", "evil.example", "githubusercontent.com", ".githubusercontent.com", "evilgithubusercontent.com",
            "githubusercontent.com.evil.example", "github.com.evil.example", "download.sigmashake.com",
            Self.legacyPagesHost, "\(Self.legacyPagesHost).evil.example",
        ] {
            XCTAssertFalse(RollbackController.isAllowedDownloadHost(host), host)
        }
        XCTAssertFalse(RollbackController.isAllowedDownloadHost(nil))
    }

    func testRedirectGuardAllowsOnlyHttpsAllowlistedHosts() throws {
        for ok in [
            "https://objects.githubusercontent.com/github-production-release-asset/y.dmg?sig=abc",
            "https://release-assets.githubusercontent.com/y.dmg",
            "https://github.com/sigmashakeinc/sigmashake/releases/download/desktop-mac-v0.0.2/y.dmg",
        ] {
            XCTAssertTrue(RollbackRedirectGuard.allowsRedirect(to: URL(string: ok)), ok)
        }
        for refused in [
            "https://evil.example/y.dmg", "http://github.com/y.dmg", "http://objects.githubusercontent.com/y.dmg",
            "https://evilgithubusercontent.com/y.dmg", "https://github.com.evil.example/y.dmg",
            "https://download.sigmashake.com/desktop/swift/y.dmg", "https://127.0.0.1/y.dmg",
            "https://\(Self.legacyPagesHost)/updates/desktop/swift/y.dmg",
            "https://objects.githubusercontent.com:8443/y.dmg", "https://user\(Self.at)objects.githubusercontent.com/y.dmg",
        ] {
            XCTAssertFalse(RollbackRedirectGuard.allowsRedirect(to: URL(string: refused)), refused)
        }
        XCTAssertFalse(RollbackRedirectGuard.allowsRedirect(to: nil))
    }

    func testTheVersionsEndpointIsAnAssetOfTheUpdatesRelease() {
        XCTAssertEqual(
            RollbackController.versionsEndpoint.absoluteString,
            "https://github.com/sigmashakeinc/sigmashake/releases/download/updates/desktop-mac-versions.json")
    }

    @MainActor
    func testPerformRollbackDeletesADownloadWhoseChecksumDiffers() async throws {
        let controller = RollbackController()
        let wrongSha = String(repeating: "ab", count: 32)
        let versionsJSON = """
            {"channel":"swift","latest":"1.0.9","versions":[
              {"version":"0.0.2","filename":"SigmaShake Desktop-0.0.2.dmg","url":"https://github.com/sigmashakeinc/sigmashake/releases/download/desktop-mac-v0.0.2/SigmaShake%20Desktop-0.0.2.dmg","sha256":"\(wrongSha)","size":1,"uploaded":"2026-08-01T00:00:00Z"}
            ]}
            """
        let signer = Curve25519.Signing.PrivateKey()
        controller.updateSigningKeyHex = SigTestKit.spkiHex(signer.publicKey)
        var signatureFetched = false
        controller.fetchData = { url in
            if url == RollbackController.versionsEndpoint { return Data(versionsJSON.utf8) }
            signatureFetched = true
            return Data()
        }
        let destinationDir = sandbox.path("downloads-checksum")
        try FileManager.default.createDirectory(atPath: destinationDir, withIntermediateDirectories: true)
        controller.downloadsDirectory = { URL(fileURLWithPath: destinationDir) }
        controller.downloadFile = { _, destination in try Data("other bytes".utf8).write(to: destination) }
        var opened = false
        controller.openDownload = { _ in opened = true }
        RollbackPinStore.clear()

        do {
            try await controller.performRollback()
            XCTFail("a download with another checksum must be refused")
        } catch let error as RollbackError {
            guard case .checksumMismatch(let expected, let computed) = error else {
                return XCTFail("expected checksumMismatch, got \(error)")
            }
            XCTAssertEqual(expected, wrongSha)
            XCTAssertEqual(computed, SigTestKit.sha256Hex(Data("other bytes".utf8)))
            XCTAssertTrue(error.description.contains("failed the integrity check"), error.description)
            XCTAssertTrue(error.description.contains("was deleted"), error.description)
        }
        XCTAssertFalse(FileManager.default.fileExists(atPath: destinationDir + "/SigmaShake Desktop-0.0.2.dmg"))
        XCTAssertFalse(signatureFetched, "the checksum gate comes before the signature fetch")
        XCTAssertNil(RollbackPinStore.load())
        XCTAssertFalse(opened)
    }

    @MainActor
    func testPerformRollbackRefusesAMalformedDownloadURL() async throws {
        let controller = RollbackController()
        let versionsJSON = """
            {"channel":"swift","latest":"1.0.9","versions":[
              {"version":"0.0.2","filename":"x.dmg","url":"","sha256":null,"size":1,"uploaded":"2026-08-01T00:00:00Z"}
            ]}
            """
        let signer = Curve25519.Signing.PrivateKey()
        controller.updateSigningKeyHex = SigTestKit.spkiHex(signer.publicKey)
        controller.fetchData = { _ in Data(versionsJSON.utf8) }
        var downloads = 0
        controller.downloadFile = { _, _ in downloads += 1 }
        do {
            try await controller.performRollback()
            XCTFail("a malformed URL must be refused")
        } catch let error as RollbackError {
            guard case .downloadFailed(let detail) = error else {
                return XCTFail("expected downloadFailed, got \(error)")
            }
            XCTAssertTrue(detail.contains("malformed download URL"), detail)
        }
        XCTAssertEqual(downloads, 0)
    }

    @MainActor
    func testStartRollbackNoOpsWhenNotCanRollback() {
        setenv("MAS_BUILD", "1", 1)
        defer { unsetenv("MAS_BUILD") }
        let controller = RollbackController()
        XCTAssertFalse(controller.canRollback)
        controller.fetchData = { _ in
            XCTFail("fetchData must not be called when canRollback is false")
            return Data()
        }
        controller.startRollback()
    }

    func testMenuBarHasRollbackEntry() {
        let mb = MenuBarController()
        let item = mb.buildMenu().items.first { $0.title == "Roll Back to Previous Version…" }
        XCTAssertNotNil(item)
        XCTAssertEqual(item?.representedObject as? AppAction, .rollback)
    }

    func testMenuBarOmitsRollbackInMASBuild() {
        setenv("MAS_BUILD", "1", 1)
        defer { unsetenv("MAS_BUILD") }
        let mb = MenuBarController()
        XCTAssertNil(mb.buildMenu().items.first { $0.title == "Roll Back to Previous Version…" })
    }

    @MainActor
    func testDispatchRollbackRoutesToRollbackController() async {
        let controller = RollbackController()
        controller.updateSigningKeyHex = SigTestKit.spkiHex(Curve25519.Signing.PrivateKey().publicKey)
        controller.fetchData = { _ in
            throw NSError(domain: "test", code: 1)
        }
        let presented = expectation(description: "presentError invoked")
        var message: String?
        controller.presentError = {
            message = $0
            presented.fulfill()
        }
        AppContext.shared.rollbackController = controller
        AppContext.shared.dispatch(.rollback)
        await fulfillment(of: [presented], timeout: 2.0)
        XCTAssertNotNil(message)
    }
}
