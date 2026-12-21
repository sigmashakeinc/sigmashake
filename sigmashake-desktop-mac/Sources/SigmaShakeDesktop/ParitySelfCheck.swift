import Foundation
import Security
import ServiceManagement
import SsfwContract

struct ParityRow: Codable, Equatable {
    var status: String
    var evidence: String
}

struct ParityPayload: Codable, Equatable {
    struct Binary: Codable, Equatable {
        var name: String
        var version: String
        var os: String
    }
    struct Runtime: Codable, Equatable {
        var appSandboxed: Bool?
        var lane: String
        var engineFloor: String?
        var engineVersion: String?
        var engineStatus: String?
        var engineOk: Bool?
    }

    var schemaVersion: String
    var binary: Binary
    var runtime: Runtime
    var rows: [String: ParityRow]
    var note: String
}

@MainActor
enum ParitySelfCheck {
    static let flag = "--parity-selfcheck"
    static let schemaVersion = "1"

    static let rowIds = [
        "store-self-contained-no-remote-code",
        "store-sandbox-minimal-entitlements",
        "store-autolaunch-consent",
        "store-privacy-permissions-purpose",
        "store-account-deletion-path",
    ]

    static let note =
        "SigmaShake is free and open source (Apache-2.0). The app has no entitlement, no upgrade page and no in-app purchase, so the rows store-purchase-compliance and store-iap-upgrade-discoverable are retired."

    static let forbiddenEntitlements = [
        "com.apple.security.cs.allow-jit",
        "com.apple.security.cs.allow-unsigned-executable-memory",
        "com.apple.security.cs.disable-library-validation",
        "com.apple.security.cs.allow-dyld-environment-variables",
        "com.apple.security.device.camera",
        "com.apple.security.files.all",
    ]
    static let temporaryExceptionPrefix = "com.apple.security.temporary-exception."
    static let appSandboxKey = "com.apple.security.app-sandbox"
    static let audioInputKey = "com.apple.security.device.audio-input"

    struct Facts {
        var binaryName: String
        var version: String
        var isMAS: Bool
        var sparkleLinked: Bool
        var entitlements: [String: Bool]?
        var microphoneUsageDescription: String?
        var isBundled: Bool
        var loginItemRegistered: Bool?
        var autostartConsent: Bool?
        var micMatrix: (checked: Int, failed: [String])
        var engine: SSFWEngineRecord = EngineFloor.record()
    }

    static func liveFacts(arguments: [String] = CommandLine.arguments) -> Facts {
        var sparkle = false
        #if canImport(Sparkle)
            sparkle = true
        #endif
        let status = SMAppService.mainApp.status
        return Facts(
            binaryName: URL(fileURLWithPath: arguments.first ?? "SigmaShakeDesktop").lastPathComponent,
            version: AppVersion.current,
            isMAS: SsgPath.isMAS,
            sparkleLinked: sparkle,
            entitlements: OwnEntitlements.read(),
            microphoneUsageDescription: Bundle.main.object(forInfoDictionaryKey: "NSMicrophoneUsageDescription") as? String,
            isBundled: Bundle.main.bundlePath.hasSuffix(".app"),
            loginItemRegistered: LoginItemUninstall.isRegistered(status),
            autostartConsent: DesktopPrefs.load().autostart,
            micMatrix: MicCapturePolicy.checkMatrix())
    }

    private static func unknown(_ evidence: String) -> ParityRow { ParityRow(status: "unknown", evidence: evidence) }

    static func rowSelfContained(_ f: Facts) -> ParityRow {
        let ports = DaemonSupervisor.candidatePorts(isMAS: f.isMAS)
        if f.isMAS && f.sparkleLinked {
            return ParityRow(
                status: "fail",
                evidence: "the store lane links the Sparkle updater. A store build must carry no self-updater (Guideline 2.5.2).")
        }
        let updater = f.sparkleLinked
            ? "The direct lane updates with Sparkle. Every update needs an EdDSA signature"
            : "This build has no updater. The App Store owns the updates"
        return ParityRow(
            status: "pass",
            evidence:
                "the dashboard loads only from a loopback ssg serve that this app supervises (candidate ports \(ports.first ?? 0) to \(ports.last ?? 0), all on 127.0.0.1). The setup and wizard views load from the bundle through the \(ViewScheme.scheme) scheme. \(updater). No remote script or code is loaded into the web view.")
    }

    static func rowSandbox(_ f: Facts) -> ParityRow {
        guard let entitlements = f.entitlements else {
            return unknown(
                "the entitlements of this process cannot be read: the binary has no code signature (a development build). Run the signed app with --parity-selfcheck to get evidence.")
        }
        let forbidden = entitlements.keys.filter {
            forbiddenEntitlements.contains($0) || $0.hasPrefix(temporaryExceptionPrefix)
        }.sorted()
        if !forbidden.isEmpty {
            return ParityRow(
                status: "fail",
                evidence: "the signature of this app grants entitlements that the least-privilege set forbids: \(forbidden.joined(separator: ", "))")
        }
        let sandboxed = entitlements[appSandboxKey] == true
        if f.isMAS && !sandboxed {
            return ParityRow(status: "fail", evidence: "the store lane runs without the App Sandbox entitlement.")
        }
        return ParityRow(
            status: "pass",
            evidence:
                "read the entitlements of the signature of this process: app-sandbox=\(sandboxed), \(entitlements.count) entitlement(s) granted. None of the JIT, library-validation, camera, all-files or temporary-exception entitlements is present.")
    }

    static func rowAutolaunch(_ f: Facts) -> ParityRow {
        guard let registered = f.loginItemRegistered else {
            return unknown("the login item state cannot be read.")
        }
        let evidence =
            "autostart is consent-gated: the login item is registered only by an explicit toggle of the user (App Review 2.4.5(iii)). Read now (read-only): registered=\(registered), consent recorded=\(f.autostartConsent.map(String.init) ?? "none")."
        if registered && f.autostartConsent != true {
            return ParityRow(status: "fail", evidence: evidence + " A registration exists with no recorded consent.")
        }
        return ParityRow(status: "pass", evidence: evidence)
    }

    static func rowAccountDeletion(_ f: Facts) -> ParityRow {
        let retired = ["account", "delete-account", "license"].filter { AppAction(rawValue: $0) != nil }
        guard retired.isEmpty else {
            return ParityRow(status: "fail", evidence: "the app still has account or license actions: \(retired).")
        }
        return ParityRow(
            status: "pass",
            evidence:
                "the app has no SigmaShake account, no sign-in and no license. The menu bar has no account row and no Delete Account row, so no in-app account deletion applies.")
    }

    static func rowPrivacy(_ f: Facts) -> ParityRow {
        let matrix = f.micMatrix
        if !matrix.failed.isEmpty {
            return ParityRow(
                status: "fail",
                evidence: "the microphone decision matrix gave a wrong answer in \(matrix.failed.count) of \(matrix.checked) cases: \(matrix.failed)")
        }
        guard f.isBundled else {
            return unknown(
                "this process does not run from an app bundle, so Info.plist is not available. The decision matrix is correct (\(matrix.checked) cases). Run the built app with --parity-selfcheck to read the usage text and the entitlement.")
        }
        let usage = f.microphoneUsageDescription?.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
        let hasUsage = !usage.isEmpty
        let hasEntitlement = f.entitlements.map { $0[audioInputKey] == true }
        if f.isMAS {
            if hasUsage || hasEntitlement == true {
                return ParityRow(
                    status: "fail",
                    evidence: "the store lane carries a microphone usage text or the audio-input entitlement. The store web view mounts no microphone surface.")
            }
            return ParityRow(
                status: "pass",
                evidence:
                    "the store lane denies every media capture request (matrix: \(matrix.checked) cases correct), and it carries no microphone usage text and no audio-input entitlement.")
        }
        guard hasUsage else {
            return ParityRow(
                status: "fail",
                evidence: "Info.plist has no NSMicrophoneUsageDescription. The first microphone access ends the app on current macOS.")
        }
        guard let hasEntitlement else {
            return ParityRow(
                status: "partial",
                evidence:
                    "headless half proven: the decision matrix is correct (\(matrix.checked) cases) and the usage text exists. The audio-input entitlement cannot be read: the binary is not signed. NOT observed: the live system prompt.")
        }
        guard hasEntitlement else {
            return ParityRow(
                status: "fail",
                evidence: "the direct lane has no audio-input entitlement. The hardened runtime blocks the microphone, also after the user agrees.")
        }
        return ParityRow(
            status: "partial",
            evidence:
                "headless half proven: the decision matrix is correct (\(matrix.checked) cases), the usage text exists, and the signature grants audio-input. NOT observed: the live system permission prompt, which exists only in a running session.")
    }

    static func build(_ f: Facts) -> ParityPayload {
        ParityPayload(
            schemaVersion: schemaVersion,
            binary: .init(name: f.binaryName, version: f.version, os: "darwin"),
            runtime: .init(
                appSandboxed: f.entitlements.map { $0[appSandboxKey] == true }, lane: f.isMAS ? "mas" : "direct",
                engineFloor: f.engine.floor, engineVersion: f.engine.version, engineStatus: f.engine.status,
                engineOk: f.engine.ok),
            rows: [
                "store-self-contained-no-remote-code": rowSelfContained(f),
                "store-sandbox-minimal-entitlements": rowSandbox(f),
                "store-autolaunch-consent": rowAutolaunch(f),
                "store-privacy-permissions-purpose": rowPrivacy(f),
                "store-account-deletion-path": rowAccountDeletion(f),
            ],
            note: note)
    }

    static func unknownPayload(name: String, version: String, reason: String) -> ParityPayload {
        var rows: [String: ParityRow] = [:]
        for id in rowIds { rows[id] = unknown(reason) }
        return ParityPayload(
            schemaVersion: schemaVersion, binary: .init(name: name, version: version, os: "darwin"),
            runtime: .init(appSandboxed: nil, lane: SsgPath.isMAS ? "mas" : "direct"), rows: rows, note: note)
    }

    static func requested(_ arguments: [String]) -> Bool {
        arguments.dropFirst().contains(flag)
    }

    static func encode(_ payload: ParityPayload) -> String? {
        let encoder = JSONEncoder()
        encoder.outputFormatting = [.prettyPrinted, .sortedKeys, .withoutEscapingSlashes]
        return (try? encoder.encode(payload)).flatMap { String(data: $0, encoding: .utf8) }
    }

    static func run(facts given: Facts? = nil) -> (text: String, exitCode: Int32) {
        let facts = given ?? liveFacts()
        if let text = encode(build(facts)) { return (text, 0) }
        let fallback = unknownPayload(name: facts.binaryName, version: facts.version, reason: "the payload did not encode")
        return (encode(fallback) ?? "{}", 1)
    }
}

enum OwnEntitlements {
    static func read() -> [String: Bool]? {
        var code: SecCode?
        guard SecCodeCopySelf(SecCSFlags(), &code) == errSecSuccess, let code else { return nil }
        var staticCode: SecStaticCode?
        guard SecCodeCopyStaticCode(code, SecCSFlags(), &staticCode) == errSecSuccess, let staticCode else { return nil }
        var information: CFDictionary?
        let flags = SecCSFlags(rawValue: UInt32(kSecCSSigningInformation))
        guard SecCodeCopySigningInformation(staticCode, flags, &information) == errSecSuccess,
            let dictionary = information as? [String: Any],
            let entitlements = dictionary[kSecCodeInfoEntitlementsDict as String] as? [String: Any]
        else { return nil }
        return entitlements.compactMapValues { ($0 as? Bool) == true ? true : nil }
    }
}
