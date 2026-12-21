import Foundation
import Security

enum SsgRunningCodeCheck {
    typealias Validator = (_ pid: Int32, _ requirement: String) -> OSStatus

    static let securityValidator: Validator = { pid, requirementText in
        guard pid > 0 else { return OSStatus(errSecCSNoSuchCode) }
        var guest: SecCode?
        let attributes = [kSecGuestAttributePid as String: NSNumber(value: pid)] as CFDictionary
        let found = SecCodeCopyGuestWithAttributes(nil, attributes, SecCSFlags(), &guest)
        guard found == errSecSuccess, let guest else { return SsgSignatureCheck.missingValueStatus(found) }
        var requirement: SecRequirement?
        let made = SecRequirementCreateWithString(requirementText as CFString, SecCSFlags(), &requirement)
        guard made == errSecSuccess, let requirement else { return SsgSignatureCheck.missingValueStatus(made) }
        let flags = SecCSFlags(rawValue: UInt32(kSecCSStrictValidate))
        let checked = SecCodeCheckValidityWithErrors(guest, flags, requirement, nil)
        guard checked == errSecSuccess,
            requirementText == SsgSignatureCheck.requirement(for: .store)
        else { return checked }
        return storeTeamStatus(of: guest)
    }

    static func storeTeamStatus(of guest: SecCode) -> OSStatus {
        var staticCode: SecStaticCode?
        let copied = SecCodeCopyStaticCode(guest, SecCSFlags(), &staticCode)
        guard copied == errSecSuccess, let staticCode else { return SsgSignatureCheck.missingValueStatus(copied) }
        return SsgSignatureCheck.storeTeamStatus(found: SsgSignatureCheck.signedTeamID(staticCode))
    }

    static var validator: Validator = SsgRunningCodeCheck.securityValidator

    static func refusalReason(
        pid: Int32?, lane: SsgSignatureCheck.Lane, devLane: Bool? = nil,
        validator validatorOverride: Validator? = nil, identifier: String = SsgSignatureCheck.identifier,
        debugBuild: Bool = SsgSignatureCheck.defaultDevLaneAllowed
    ) -> String? {
        if devLane ?? SsgSignatureCheck.isDevLane { return nil }
        guard let pid, pid > 0 else {
            return "the process id is not known, so the code identity of the process cannot be checked"
        }
        if let reason = SsgSignatureCheck.teamRefusal(
            lane: lane, teamID: SsgSignatureCheck.teamID, debugBuild: debugBuild)
        {
            return reason
        }
        let status = (validatorOverride ?? validator)(
            pid, SsgSignatureCheck.requirement(for: lane, identifier: identifier))
        return status == errSecSuccess ? nil : SsgSignatureCheck.describe(status)
    }

    static func adoptRefusalReason(
        pid: Int32?, ssgPath: String, executablePath: (Int32) -> String?, listeners: (() -> Set<Int32>)?,
        peer: (() -> Int32?)? = nil, devLane: Bool? = nil, validator validatorOverride: Validator? = nil
    ) -> String? {
        if devLane ?? SsgSignatureCheck.isDevLane { return nil }
        guard let pid, pid > 0 else {
            return "the process id is not known, so the code identity of the process cannot be checked"
        }
        guard let executable = executablePath(pid), ProcQuery.samePath(executable, ssgPath) else {
            return "the executable of the process is not the ssg file that this app runs"
        }
        if let listeners, !listeners().contains(pid) {
            return "the process does not listen on the port that it claims"
        }
        if let peer, peer() != pid { return peerMismatchReason }
        return refusalReason(
            pid: pid, lane: SsgSignatureCheck.lane(for: ssgPath), devLane: false, validator: validatorOverride)
    }

    static let peerMismatchReason = "the process that holds the daemon socket is not the process that the pid file names"
}
