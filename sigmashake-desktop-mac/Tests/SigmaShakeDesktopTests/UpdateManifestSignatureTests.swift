import CryptoKit
import Foundation
import XCTest

@testable import SigmaShakeDesktop

enum SigTestKit {
    static let spkiPrefixHex = "302a300506032b6570032100"

    static func spkiHex(_ key: Curve25519.Signing.PublicKey) -> String {
        spkiPrefixHex + hex(key.rawRepresentation)
    }

    static func hex(_ data: Data) -> String {
        data.map { String(format: "%02x", $0) }.joined()
    }

    static func sha256Hex(_ data: Data) -> String {
        hex(Data(SHA256.hash(data: data)))
    }

    static func document(
        key: Curve25519.Signing.PrivateKey,
        version: String,
        sha256: String,
        platform: String = UpdateManifestSignature.platform,
        schema: Int = 1,
        mutateSignature: Bool = false
    ) -> Data {
        let message = Data("[\(schema),\"\(version)\",\"\(sha256)\",\"\(platform)\"]".utf8)
        var sig = try! key.signature(for: message)
        if mutateSignature { sig[0] ^= 0x01 }
        let json = """
            {"schema":\(schema),"kid":"test","manifest":{"schema":\(schema),"version":"\(version)","sha256":"\(sha256)","platform":"\(platform)"},"signature":"\(hex(sig))"}
            """
        return Data(json.utf8)
    }
}

final class UpdateManifestSignatureTests: XCTestCase {
    private let version = "1.2.3"
    private let dmg = Data("dmg bytes".utf8)
    private var sha: String { SigTestKit.sha256Hex(dmg) }

    private func verify(_ doc: Data?, key: Curve25519.Signing.PublicKey, version: String? = nil, sha: String? = nil) -> String? {
        UpdateManifestSignature.verify(
            artifactSHA256: sha ?? self.sha,
            version: version ?? self.version,
            signatureDocument: doc,
            publicKeySpkiHex: SigTestKit.spkiHex(key)
        )
    }

    func testGoodSignatureIsAccepted() {
        let key = Curve25519.Signing.PrivateKey()
        let doc = SigTestKit.document(key: key, version: version, sha256: sha)
        XCTAssertNil(verify(doc, key: key.publicKey))
    }

    func testBadSignatureIsRefused() {
        let key = Curve25519.Signing.PrivateKey()
        let doc = SigTestKit.document(key: key, version: version, sha256: sha, mutateSignature: true)
        XCTAssertEqual(verify(doc, key: key.publicKey), "the update signature is not valid for the embedded public key")
    }

    func testMissingSignatureIsRefused() {
        let key = Curve25519.Signing.PrivateKey()
        XCTAssertEqual(verify(nil, key: key.publicKey), "the update signature is missing")
        XCTAssertEqual(verify(Data(), key: key.publicKey), "the update signature is missing")
    }

    func testWrongKeyIsRefused() {
        let signer = Curve25519.Signing.PrivateKey()
        let other = Curve25519.Signing.PrivateKey()
        let doc = SigTestKit.document(key: signer, version: version, sha256: sha)
        XCTAssertEqual(verify(doc, key: other.publicKey), "the update signature is not valid for the embedded public key")
    }

    func testNoKeyRefusesEvenAValidDocument() {
        let key = Curve25519.Signing.PrivateKey()
        let doc = SigTestKit.document(key: key, version: version, sha256: sha)
        for empty in ["", "   ", "\n"] {
            let reason = UpdateManifestSignature.verify(
                artifactSHA256: sha, version: version, signatureDocument: doc, publicKeySpkiHex: empty)
            XCTAssertEqual(reason, "no update signing public key is embedded in this build")
            XCTAssertEqual(
                UpdateManifestSignature.keyRefusal(publicKeySpkiHex: empty),
                "no update signing public key is embedded in this build")
        }
        XCTAssertNil(UpdateManifestSignature.keyRefusal(publicKeySpkiHex: SigTestKit.spkiHex(key.publicKey)))
    }

    func testShippedKeyIsEmptyUntilTheOperatorProvisionsIt() {
        XCTAssertEqual(UpdateSigningKey.publicKeySpkiHex, "")
    }

    func testMalformedKeyIsRefused() {
        let doc = Data("{}".utf8)
        for bad in ["zz", "abc", String(repeating: "00", count: 44), "302a300506032b6570032100" + "00"] {
            let reason = UpdateManifestSignature.verify(
                artifactSHA256: sha, version: version, signatureDocument: doc, publicKeySpkiHex: bad)
            XCTAssertNotNil(reason, bad)
            XCTAssertTrue(reason!.contains("embedded update signing public key"), reason!)
        }
    }

    func testHashBindingRefusesAChangedDownload() {
        let key = Curve25519.Signing.PrivateKey()
        let doc = SigTestKit.document(key: key, version: version, sha256: sha)
        let other = SigTestKit.sha256Hex(Data("other bytes".utf8))
        XCTAssertEqual(
            verify(doc, key: key.publicKey, sha: other),
            "the download does not match the signed hash (the file was changed after signing)")
    }

    func testReplayOfAnotherVersionIsRefused() {
        let key = Curve25519.Signing.PrivateKey()
        let doc = SigTestKit.document(key: key, version: "1.2.2", sha256: sha)
        XCTAssertEqual(verify(doc, key: key.publicKey), "the signed version does not match the update version")
    }

    func testWrongPlatformAndSchemaAreRefused() {
        let key = Curve25519.Signing.PrivateKey()
        let platformDoc = SigTestKit.document(key: key, version: version, sha256: sha, platform: "desktop-win32-x64")
        XCTAssertEqual(verify(platformDoc, key: key.publicKey), "the signed platform is not desktop-darwin")
        let schemaDoc = SigTestKit.document(key: key, version: version, sha256: sha, schema: 2)
        XCTAssertEqual(verify(schemaDoc, key: key.publicKey), "the update signature schema is not supported")
    }

    func testMalformedAndOversizedDocumentsAreRefused() {
        let key = Curve25519.Signing.PrivateKey()
        XCTAssertEqual(verify(Data("not json".utf8), key: key.publicKey), "the update signature document is not valid")
        XCTAssertEqual(
            verify(Data("{\"schema\":true,\"manifest\":{},\"signature\":\"\"}".utf8), key: key.publicKey),
            "the update signature document is not valid")
        let big = Data(repeating: 0x20, count: UpdateManifestSignature.maxSignatureDocumentBytes + 1)
        XCTAssertEqual(verify(big, key: key.publicKey), "the update signature document is too large")
    }

    func testUppercaseShaInDocumentIsRefused() {
        let key = Curve25519.Signing.PrivateKey()
        let doc = SigTestKit.document(key: key, version: version, sha256: sha.uppercased())
        XCTAssertEqual(verify(doc, key: key.publicKey), "the signed sha256 is not 64 lowercase hex characters")
    }

    func testStrictSemverAndSignatureURL() {
        XCTAssertTrue(UpdateManifestSignature.isStrictSemver("1.2.3"))
        for bad in ["", "1.2", "1.2.3.4", "1..3", "1.2.x", "v1.2.3", "1.2.3-rc1", "1234567890.0.0", "1.2.3/../x"] {
            XCTAssertFalse(UpdateManifestSignature.isStrictSemver(bad), bad)
            XCTAssertNil(UpdateManifestSignature.signatureURL(version: bad), bad)
        }
        XCTAssertEqual(
            UpdateManifestSignature.signatureURL(version: "1.2.3")?.absoluteString,
            "https://github.com/sigmashakeinc/sigmashake/releases/download/desktop-mac-v1.2.3/dmg-1.2.3.sig.json")
    }

    func testCrossImplementationVector() {
        let spki = "302a300506032b657003210003a107bff3ce10be1d70dd18e74bc09967e4d6309ba50d5f1ddc8664125531b8"
        let vectorSha = "aaaaaaaa0123456789abcdef0123456789abcdef0123456789abcdefbbbbbbbb"
        let sig =
            "79b232992fd1fa2f55e7291949d885e4079a28bda15322fe739b5141d36d03dde9d31d9d711adb26b174ef2c661bb1314bb1d9bcfb7c906ac3556b28d8a5d70d"
        let doc = Data(
            """
            {"schema":1,"kid":"vector","manifest":{"schema":1,"version":"1.2.3","sha256":"\(vectorSha)","platform":"desktop-darwin"},"signature":"\(sig)"}
            """.utf8)
        XCTAssertNil(
            UpdateManifestSignature.verify(
                artifactSHA256: vectorSha, version: "1.2.3", signatureDocument: doc, publicKeySpkiHex: spki))
        XCTAssertNotNil(
            UpdateManifestSignature.verify(
                artifactSHA256: vectorSha, version: "1.2.4", signatureDocument: doc, publicKeySpkiHex: spki))
    }
}

final class RollbackSignatureGateTests: SSDTestCase {
    private let versionsJSON = """
        {"channel":"swift","latest":"1.0.9","versions":[
          {"version":"0.0.2","filename":"SigmaShake Desktop-0.0.2.dmg","url":"https://github.com/sigmashakeinc/sigmashake/releases/download/desktop-mac-v0.0.2/SigmaShake%20Desktop-0.0.2.dmg","sha256":null,"size":1,"uploaded":"2026-08-01T00:00:00Z"}
        ]}
        """
    private let dmg = Data("fake dmg bytes".utf8)

    @MainActor
    private func run(
        key: Curve25519.Signing.PrivateKey,
        trustedKeyHex: String,
        signatureFor: @escaping (URL) throws -> Data
    ) async -> (error: String?, opened: Bool, fetched: [URL], leftover: Bool) {
        let controller = RollbackController()
        controller.updateSigningKeyHex = trustedKeyHex
        let downloadsPath = sandbox.path("downloads")
        try? FileManager.default.createDirectory(atPath: downloadsPath, withIntermediateDirectories: true)
        controller.downloadsDirectory = { URL(fileURLWithPath: downloadsPath) }
        var fetched: [URL] = []
        controller.fetchData = { [versionsJSON] url in
            fetched.append(url)
            if url == RollbackController.versionsEndpoint { return Data(versionsJSON.utf8) }
            return try signatureFor(url)
        }
        var downloaded: URL?
        controller.downloadFile = { [dmg] _, destination in
            downloaded = destination
            try dmg.write(to: destination)
        }
        var opened = false
        controller.openDownload = { _ in opened = true }
        controller.presentInstallInstructions = { _ in }
        let done = expectation(description: "flow ended")
        var message: String?
        controller.presentError = {
            message = $0
            done.fulfill()
        }
        controller.presentInstallInstructions = { _ in done.fulfill() }
        controller.startRollback()
        await fulfillment(of: [done], timeout: 3.0)
        let leftover = downloaded.map { FileManager.default.fileExists(atPath: $0.path) } ?? false
        return (message, opened, fetched, leftover)
    }

    @MainActor
    func testNoKeyRefusesBeforeAnyRequest() async {
        let key = Curve25519.Signing.PrivateKey()
        let r = await run(key: key, trustedKeyHex: "") { _ in Data() }
        XCTAssertEqual(
            r.error, "Rollback refused: no update signing public key is embedded in this build. Nothing was installed.")
        XCTAssertFalse(r.opened)
        XCTAssertTrue(r.fetched.isEmpty, "an unarmed build must make no network request")
    }

    @MainActor
    func testDownloadDestinationIsTheInjectedFolder() async throws {
        let key = Curve25519.Signing.PrivateKey()
        let controller = RollbackController()
        controller.updateSigningKeyHex = SigTestKit.spkiHex(key.publicKey)
        let folder = sandbox.path("injected-downloads")
        controller.downloadsDirectory = { URL(fileURLWithPath: folder) }
        controller.fetchData = { [versionsJSON] url in
            if url == RollbackController.versionsEndpoint { return Data(versionsJSON.utf8) }
            throw NSError(domain: "test", code: 404)
        }
        var destinationDir: String?
        let done = expectation(description: "flow ended")
        controller.downloadFile = { _, destination in
            destinationDir = destination.deletingLastPathComponent().path
            done.fulfill()
            throw NSError(domain: "test", code: 1)
        }
        controller.presentError = { _ in }
        controller.startRollback()
        await fulfillment(of: [done], timeout: 3.0)
        XCTAssertEqual(destinationDir, folder)
    }

    @MainActor
    func testMissingSignatureRefusesAndOpensNothing() async {
        let key = Curve25519.Signing.PrivateKey()
        let r = await run(key: key, trustedKeyHex: SigTestKit.spkiHex(key.publicKey)) { _ in
            throw NSError(domain: "test", code: 404)
        }
        XCTAssertEqual(r.error, "Rollback refused: the update signature is missing. Nothing was installed.")
        XCTAssertFalse(r.opened)
        XCTAssertFalse(r.leftover, "a refused DMG must be deleted")
    }

    @MainActor
    func testEmptySignatureBodyRefusesWithNoUnsignedFallback() async {
        let key = Curve25519.Signing.PrivateKey()
        let r = await run(key: key, trustedKeyHex: SigTestKit.spkiHex(key.publicKey)) { _ in Data() }
        XCTAssertEqual(r.error, "Rollback refused: the update signature is missing. Nothing was installed.")
        XCTAssertFalse(r.opened)
        XCTAssertFalse(r.leftover, "a refused DMG must be deleted")
    }

    @MainActor
    func testTamperedSignatureBytesRefuseAndDeleteTheDMG() async {
        let key = Curve25519.Signing.PrivateKey()
        let doc = SigTestKit.document(
            key: key, version: "0.0.2", sha256: SigTestKit.sha256Hex(dmg), mutateSignature: true)
        let r = await run(key: key, trustedKeyHex: SigTestKit.spkiHex(key.publicKey)) { _ in doc }
        XCTAssertEqual(
            r.error,
            "Rollback refused: the update signature is not valid for the embedded public key. Nothing was installed.")
        XCTAssertFalse(r.opened)
        XCTAssertFalse(r.leftover, "a refused DMG must be deleted")
    }

    @MainActor
    func testWrongKeySignatureRefusesAndOpensNothing() async {
        let signer = Curve25519.Signing.PrivateKey()
        let trusted = Curve25519.Signing.PrivateKey()
        let doc = SigTestKit.document(key: signer, version: "0.0.2", sha256: SigTestKit.sha256Hex(dmg))
        let r = await run(key: signer, trustedKeyHex: SigTestKit.spkiHex(trusted.publicKey)) { _ in doc }
        XCTAssertEqual(
            r.error,
            "Rollback refused: the update signature is not valid for the embedded public key. Nothing was installed.")
        XCTAssertFalse(r.opened)
    }

    @MainActor
    func testSignatureOverOtherBytesRefusesAndOpensNothing() async {
        let key = Curve25519.Signing.PrivateKey()
        let doc = SigTestKit.document(key: key, version: "0.0.2", sha256: SigTestKit.sha256Hex(Data("other".utf8)))
        let r = await run(key: key, trustedKeyHex: SigTestKit.spkiHex(key.publicKey)) { _ in doc }
        XCTAssertTrue(r.error?.contains("changed after signing") == true, r.error ?? "nil")
        XCTAssertFalse(r.opened)
        XCTAssertFalse(r.leftover, "a refused DMG must be deleted")
    }
}
