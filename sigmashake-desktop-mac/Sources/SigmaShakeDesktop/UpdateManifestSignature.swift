import CryptoKit
import Foundation

enum UpdateSigningKey {
    static let publicKeySpkiHex = ""
}

enum UpdateManifestSignature {
    static let schema = 1
    static let platform = "desktop-darwin"

    static let maxSignatureDocumentBytes = 16 * 1024

    private static let signatureURLBase =
        "https://github.com/sigmashakeinc/sigmashake/releases/download/desktop-mac-v"

    private static let spkiPrefix: [UInt8] = [0x30, 0x2a, 0x30, 0x05, 0x06, 0x03, 0x2b, 0x65, 0x70, 0x03, 0x21, 0x00]

    private struct Document: Decodable {
        let schema: Int
        let manifest: Manifest
        let signature: String
    }

    private struct Manifest: Decodable {
        let schema: Int
        let version: String
        let sha256: String
        let platform: String
    }

    static func signatureURL(version: String) -> URL? {
        guard isStrictSemver(version) else { return nil }
        return URL(string: "\(signatureURLBase)\(version)/dmg-\(version).sig.json")
    }

    static func keyRefusal(publicKeySpkiHex: String) -> String? {
        var reason: String?
        _ = parsePublicKey(spkiHex: publicKeySpkiHex, error: &reason)
        return reason
    }

    static func verify(
        artifactSHA256: String,
        version: String,
        signatureDocument: Data?,
        publicKeySpkiHex: String
    ) -> String? {
        var keyError: String?
        guard let publicKey = parsePublicKey(spkiHex: publicKeySpkiHex, error: &keyError) else {
            return keyError
        }
        guard isStrictSemver(version) else {
            return "the version is not a strict x.y.z version"
        }
        guard let signatureDocument, !signatureDocument.isEmpty else {
            return "the update signature is missing"
        }
        guard signatureDocument.count <= maxSignatureDocumentBytes else {
            return "the update signature document is too large"
        }
        guard let doc = try? JSONDecoder().decode(Document.self, from: signatureDocument) else {
            return "the update signature document is not valid"
        }
        guard doc.schema == schema, doc.manifest.schema == schema else {
            return "the update signature schema is not supported"
        }
        guard doc.manifest.version == version else {
            return "the signed version does not match the update version"
        }
        guard doc.manifest.platform == platform else {
            return "the signed platform is not \(platform)"
        }
        guard isLowerHex(doc.manifest.sha256, length: 64) else {
            return "the signed sha256 is not 64 lowercase hex characters"
        }
        guard let signature = hexBytes(doc.signature), signature.count == 64 else {
            return "the signature is not 128 hex characters"
        }
        guard artifactSHA256 == doc.manifest.sha256 else {
            return "the download does not match the signed hash (the file was changed after signing)"
        }
        let message = Data("[\(schema),\"\(version)\",\"\(doc.manifest.sha256)\",\"\(platform)\"]".utf8)
        guard publicKey.isValidSignature(Data(signature), for: message) else {
            return "the update signature is not valid for the embedded public key"
        }
        return nil
    }

    static func isStrictSemver(_ version: String) -> Bool {
        let parts = version.split(separator: ".", omittingEmptySubsequences: false)
        guard parts.count == 3 else { return false }
        return parts.allSatisfy { part in
            (1...9).contains(part.utf8.count) && part.utf8.allSatisfy { $0 >= 0x30 && $0 <= 0x39 }
        }
    }

    private static func parsePublicKey(spkiHex: String, error: inout String?) -> Curve25519.Signing.PublicKey? {
        let hex = spkiHex.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !hex.isEmpty else {
            error = "no update signing public key is embedded in this build"
            return nil
        }
        guard let der = hexBytes(hex) else {
            error = "the embedded update signing public key is not valid hex"
            return nil
        }
        guard der.count == spkiPrefix.count + 32, Array(der.prefix(spkiPrefix.count)) == spkiPrefix else {
            error = "the embedded update signing public key is not an Ed25519 SPKI key"
            return nil
        }
        guard let key = try? Curve25519.Signing.PublicKey(rawRepresentation: Data(der.suffix(32))) else {
            error = "the embedded update signing public key is not an Ed25519 SPKI key"
            return nil
        }
        return key
    }

    private static func hexBytes(_ hex: String) -> [UInt8]? {
        let utf8 = Array(hex.utf8)
        guard utf8.count % 2 == 0 else { return nil }
        func nibble(_ c: UInt8) -> UInt8? {
            switch c {
            case 0x30...0x39: return c - 0x30
            case 0x61...0x66: return c - 0x61 + 10
            case 0x41...0x46: return c - 0x41 + 10
            default: return nil
            }
        }
        var out: [UInt8] = []
        out.reserveCapacity(utf8.count / 2)
        var i = 0
        while i < utf8.count {
            guard let hi = nibble(utf8[i]), let lo = nibble(utf8[i + 1]) else { return nil }
            out.append(hi << 4 | lo)
            i += 2
        }
        return out
    }

    private static func isLowerHex(_ value: String, length: Int) -> Bool {
        value.utf8.count == length && value.utf8.allSatisfy { ($0 >= 0x30 && $0 <= 0x39) || ($0 >= 0x61 && $0 <= 0x66) }
    }
}
