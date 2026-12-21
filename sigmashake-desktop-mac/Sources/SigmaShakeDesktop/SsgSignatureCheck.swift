import Foundation
import Security

enum SsgSignatureCheck {
    enum Verdict: Equatable {
        case valid
        case devExempt
        case invalid(String)
    }

    enum Lane: Equatable {
        case team
        case store
        case standalone
    }

    static let storeLeafOID = "field.1.2.840.113635.100.6.1.9"

    static let devEnv = "SSG_DESKTOP_DEV"

    static let teamIDKey = "SSGSigningTeamID"

    static let missingTeamIDReason =
        "this build has no signing team id, so the signer of ssg cannot be checked. A release build needs MAC_TEAM_ID (MAS_TEAM_ID for the store build) set when scripts/build-app.ts runs"

    static let unsatisfiableIdentifier = "no-team-id-configured"

    static func configuredTeamID(info: [String: Any]?) -> String? {
        guard let raw = info?[teamIDKey] as? String else { return nil }
        let value = raw.trimmingCharacters(in: .whitespacesAndNewlines)
        guard value.count == 10, value.unicodeScalars.allSatisfy({ isTeamIDScalar($0) }) else { return nil }
        return value
    }

    private static func isTeamIDScalar(_ scalar: Unicode.Scalar) -> Bool {
        (scalar.value >= 0x30 && scalar.value <= 0x39) || (scalar.value >= 0x41 && scalar.value <= 0x5A)
    }

    static let defaultTeamID: String? = SsgSignatureCheck.configuredTeamID(info: Bundle.main.infoDictionary)

    #if DEBUG
        static var teamID: String? = SsgSignatureCheck.defaultTeamID
    #else
        static var teamID: String? { defaultTeamID }
    #endif

    static func teamRefusal(lane: Lane, teamID: String?, debugBuild: Bool) -> String? {
        guard lane != .standalone, teamID == nil, !debugBuild else { return nil }
        return missingTeamIDReason
    }

    private static let debugFallbackNotice: Void = Log.line(
        "ssg signature check: this debug build has no signing team id, so it accepts an ssg binary with any valid signature, ad-hoc included. A release build needs MAC_TEAM_ID (MAS_TEAM_ID for the store build) set when scripts/build-app.ts runs.")

    static let identifier = "ssg"

    static let defaultDevLaneAllowed: Bool = {
        #if DEBUG
            return true
        #else
            return false
        #endif
    }()

    #if DEBUG
        static var devLaneAllowed: Bool = SsgSignatureCheck.defaultDevLaneAllowed
    #else
        static var devLaneAllowed: Bool { false }
    #endif

    static var isDevLane: Bool {
        devLaneAllowed && (Paths.env(devEnv) == "1" || Paths.isRunningUnitTests)
    }

    static func requirement(
        for lane: Lane, identifier: String = SsgSignatureCheck.identifier,
        teamID: String? = SsgSignatureCheck.teamID
    ) -> String {
        if lane == .standalone { return "identifier \"\(identifier)\"" }
        guard let teamID else {
            if defaultDevLaneAllowed { return "identifier \"\(identifier)\"" }
            return "identifier \"\(identifier)\" and identifier \"\(unsatisfiableIdentifier)\""
        }
        switch lane {
        case .team:
            return "anchor apple generic and identifier \"\(identifier)\" "
                + "and certificate 1[field.1.2.840.113635.100.6.2.6] exists "
                + "and certificate leaf[field.1.2.840.113635.100.6.1.13] exists "
                + "and certificate leaf[subject.OU] = \"\(teamID)\""
        case .store:
            return "anchor apple generic and identifier \"\(identifier)\" "
                + "and (certificate leaf[\(storeLeafOID)] exists "
                + "or certificate leaf[subject.OU] = \"\(teamID)\")"
        case .standalone:
            return "identifier \"\(identifier)\""
        }
    }

    static func lane(
        for path: String, isMAS: Bool = SsgPath.isMAS, bundled: String? = SsgPath.bundledPath()
    ) -> Lane {
        if isMAS { return .store }
        guard let real = canonicalPath(path) else { return .team }
        if let bundled, let realBundled = canonicalPath(bundled), real == realBundled { return .team }
        return .standalone
    }

    typealias Validator = (_ path: String, _ requirement: String) -> OSStatus

    static let securityValidator: Validator = { path, requirementText in
        var code: SecStaticCode?
        let created = SecStaticCodeCreateWithPath(URL(fileURLWithPath: path) as CFURL, SecCSFlags(), &code)
        guard created == errSecSuccess, let code else { return missingValueStatus(created) }
        var requirement: SecRequirement?
        let made = SecRequirementCreateWithString(requirementText as CFString, SecCSFlags(), &requirement)
        guard made == errSecSuccess, let requirement else { return missingValueStatus(made) }
        let flags = SecCSFlags(
            rawValue: UInt32(kSecCSCheckAllArchitectures) | UInt32(kSecCSStrictValidate))
        let checked = SecStaticCodeCheckValidityWithErrors(code, flags, requirement, nil)
        guard checked == errSecSuccess, requirementText == SsgSignatureCheck.requirement(for: .store)
        else { return checked }
        return storeTeamStatus(found: signedTeamID(code))
    }

    static func missingValueStatus(_ status: OSStatus) -> OSStatus {
        status == errSecSuccess ? OSStatus(errSecCSInternalError) : status
    }

    static func signedTeamID(_ code: SecStaticCode) -> String? {
        var info: CFDictionary?
        let status = SecCodeCopySigningInformation(
            code, SecCSFlags(rawValue: UInt32(kSecCSSigningInformation)), &info)
        guard status == errSecSuccess, let dict = info as? [String: Any] else { return nil }
        return dict[kSecCodeInfoTeamIdentifier as String] as? String
    }

    static func storeTeamStatus(
        found: String?, teamID: String? = SsgSignatureCheck.teamID, debugBuild: Bool = SsgSignatureCheck.defaultDevLaneAllowed
    ) -> OSStatus {
        guard let teamID else { return debugBuild ? errSecSuccess : OSStatus(errSecCSReqFailed) }
        return found == teamID ? errSecSuccess : OSStatus(errSecCSReqFailed)
    }

    static var validator: Validator = SsgSignatureCheck.securityValidator

    private static let cache = Locked<[String: Verdict]>([:])

    static func resetCacheForTests() { cache.mutate { $0.removeAll() } }

    #if DEBUG
        static func cachedCountForTests() -> Int { cache.value.count }
    #endif

    static func verdict(
        path: String, devLane: Bool? = nil, lane laneOverride: Lane? = nil,
        validator validatorOverride: Validator? = nil, identifier: String = SsgSignatureCheck.identifier,
        debugBuild: Bool = SsgSignatureCheck.defaultDevLaneAllowed
    ) -> Verdict {
        if devLane ?? isDevLane { return .devExempt }
        let selectedLane = laneOverride ?? lane(for: path)
        if let reason = teamRefusal(lane: selectedLane, teamID: teamID, debugBuild: debugBuild) {
            return .invalid(reason)
        }
        if selectedLane != .standalone, teamID == nil { _ = debugFallbackNotice }
        let requirementText = requirement(for: selectedLane, identifier: identifier)
        let real = canonicalPath(path)
        let key = real.flatMap { cacheKey(real: $0, requirement: requirementText) }
        if validatorOverride == nil, let key, let known = cache.value[key] { return known }
        let status = (validatorOverride ?? validator)(real ?? path, requirementText)
        let result: Verdict = status == errSecSuccess ? .valid : .invalid(describe(status))
        if validatorOverride == nil, let key, let real,
            cacheKey(real: real, requirement: requirementText) == key
        {
            cache.mutate { $0[key] = result }
        }
        return result
    }

    static func canonicalPath(_ path: String) -> String? {
        guard let resolved = realpath(path, nil) else { return nil }
        defer { free(resolved) }
        return String(cString: resolved)
    }

    private static func cacheKey(real: String, requirement: String) -> String? {
        var info = stat()
        guard stat(real, &info) == 0 else { return nil }
        let ctime = "\(info.st_ctimespec.tv_sec).\(info.st_ctimespec.tv_nsec)"
        let mtime = "\(info.st_mtimespec.tv_sec).\(info.st_mtimespec.tv_nsec)"
        return "\(real)|\(info.st_dev)|\(info.st_ino)|\(info.st_size)|\(ctime)|\(mtime)|\(requirement)"
    }

    static func describe(_ status: OSStatus) -> String {
        let message = SecCopyErrorMessageString(status, nil) as String? ?? "the check failed"
        return "\(message) (OSStatus \(status))"
    }

    static func logName(_ path: String) -> String {
        (path as NSString).lastPathComponent
    }

    static func refusal(
        path: String, after base: SpawnDiagnostics.Preflight, lane: Lane? = nil,
        identifier: String = SsgSignatureCheck.identifier
    ) -> SpawnDiagnostics.Preflight? {
        guard case .invalid(let why) = verdict(path: path, lane: lane, identifier: identifier) else { return nil }
        Log.line("ssg signature check failed for \(logName(path)): \(why)")
        return SpawnDiagnostics.Preflight(
            ok: false, path: path, reason: "bad-signature",
            detail:
                "the code signature of \(path) is not valid (\(why)). The app does not run an ssg binary with a missing, broken or foreign signature. Reinstall SigmaShake Desktop from the signed installer.",
            size: base.size, mtimeMs: base.mtimeMs, headBytesHex: base.headBytesHex,
            looksExecutable: base.looksExecutable)
    }
}
