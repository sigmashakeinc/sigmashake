import Foundation
import Security
import XCTest

@testable import SigmaShakeDesktop

final class SsgSignatureCheckTests: SSDTestCase {
    private var savedValidator: SsgSignatureCheck.Validator!
    private var savedDevLaneAllowed = true

    override func setUpWithError() throws {
        try super.setUpWithError()
        savedValidator = SsgSignatureCheck.validator
        savedDevLaneAllowed = SsgSignatureCheck.devLaneAllowed
        SsgSignatureCheck.resetCacheForTests()
    }

    override func tearDown() {
        SsgSignatureCheck.validator = savedValidator
        SsgSignatureCheck.devLaneAllowed = savedDevLaneAllowed
        SsgSignatureCheck.resetCacheForTests()
        unsetenv(SsgSignatureCheck.devEnv)
        super.tearDown()
    }

    func testASignedSystemBinaryHasAnIntactSignature() {
        XCTAssertEqual(SsgSignatureCheck.securityValidator("/bin/ls", "anchor apple"), errSecSuccess)
        for lane in [SsgSignatureCheck.Lane.team, .store, .standalone] {
            guard case .invalid = SsgSignatureCheck.verdict(path: "/bin/ls", devLane: false, lane: lane) else {
                return XCTFail("a system binary is not ssg: \(lane)")
            }
        }
    }

    func testAnUnsignedFileIsInvalidOutsideTheDevLane() {
        let script = sandbox.makeFakeExecutable("ssg-unsigned")
        guard case .invalid(let reason) = SsgSignatureCheck.verdict(path: script, devLane: false) else {
            return XCTFail("an unsigned file must be invalid")
        }
        XCTAssertTrue(reason.contains("OSStatus"), reason)
    }

    func testAMissingFileIsInvalidOutsideTheDevLane() {
        guard case .invalid = SsgSignatureCheck.verdict(path: sandbox.path("nope"), devLane: false) else {
            return XCTFail("a missing file must be invalid")
        }
    }

    func testABrokenSignatureIsInvalid() {
        let result = SsgSignatureCheck.verdict(
            path: "/x/ssg", devLane: false, validator: { _, _ in OSStatus(errSecCSSignatureFailed) })
        guard case .invalid(let reason) = result else { return XCTFail("must be invalid") }
        XCTAssertTrue(reason.contains("\(errSecCSSignatureFailed)"), reason)
    }

    func testTheDefaultIdentifierIsSsgInEveryLane() {
        for lane in [SsgSignatureCheck.Lane.team, .store, .standalone] {
            let text = SsgSignatureCheck.requirement(for: lane)
            XCTAssertEqual(text, SsgSignatureCheck.requirement(for: lane, identifier: "ssg"), "\(lane)")
            XCTAssertTrue(text.contains("identifier \"ssg\""), text)
        }
    }

    func testAPluginIdentifierReplacesTheSsgIdentifierAndKeepsTheRest() {
        for lane in [SsgSignatureCheck.Lane.team, .store, .standalone] {
            let ssg = SsgSignatureCheck.requirement(for: lane)
            let plugin = SsgSignatureCheck.requirement(for: lane, identifier: "sigmashake-vitals")
            XCTAssertTrue(plugin.contains("identifier \"sigmashake-vitals\""), plugin)
            XCTAssertFalse(plugin.contains("identifier \"ssg\""), plugin)
            XCTAssertEqual(
                plugin.replacingOccurrences(of: "sigmashake-vitals", with: "ssg"), ssg,
                "only the identifier differs: \(lane)")
        }
    }

    func testTheVerdictPassesTheIdentifierToTheValidatorAndCachesPerRequirement() {
        var seen: [String] = []
        let validator: SsgSignatureCheck.Validator = { _, text in seen.append(text); return errSecSuccess }
        _ = SsgSignatureCheck.verdict(path: "/bin/ls", devLane: false, lane: .team, validator: validator)
        _ = SsgSignatureCheck.verdict(
            path: "/bin/ls", devLane: false, lane: .team, validator: validator, identifier: "openrigd")
        XCTAssertEqual(seen.count, 2)
        XCTAssertTrue(seen[0].contains("identifier \"ssg\""), seen[0])
        XCTAssertTrue(seen[1].contains("identifier \"openrigd\""), seen[1])
    }

    func testTheRefusalOfAPluginDaemonNamesItsIdentifierAndTheDevLaneStillSkips() {
        let script = sandbox.makeFakeExecutable("sigmashake-vitals")
        let base = SpawnDiagnostics.preflight(script)
        XCTAssertNil(
            SsgSignatureCheck.refusal(path: script, after: base, lane: .team, identifier: "sigmashake-vitals"),
            "the test host is a dev lane: no refusal")
        SsgSignatureCheck.devLaneAllowed = false
        XCTAssertNotNil(
            SsgSignatureCheck.refusal(path: script, after: base, lane: .team, identifier: "sigmashake-vitals"),
            "outside the dev lane, an unsigned file is refused")
    }

    func testTheDevLaneSkipsTheCheck() {
        var called = false
        let result = SsgSignatureCheck.verdict(
            path: "/x/ssg", devLane: true, validator: { _, _ in called = true; return OSStatus(errSecCSUnsigned) })
        XCTAssertEqual(result, .devExempt)
        XCTAssertFalse(called, "the dev lane does not even run the check")
    }

    func testTheDevLaneNeedsADebugBuildAndTheFlagOrTheTests() {
        SsgSignatureCheck.devLaneAllowed = true
        setenv(SsgSignatureCheck.devEnv, "1", 1)
        XCTAssertTrue(SsgSignatureCheck.isDevLane)
        SsgSignatureCheck.devLaneAllowed = false
        XCTAssertFalse(SsgSignatureCheck.isDevLane, "a release build has no dev lane, whatever the variable says")
        SsgSignatureCheck.devLaneAllowed = true
        setenv(SsgSignatureCheck.devEnv, "true", 1)
        XCTAssertTrue(SsgSignatureCheck.isDevLane, "the unit test host is a dev lane by itself")
    }

    func testTheDefaultOfTheDevLaneFollowsTheDebugFlag() {
        #if DEBUG
            XCTAssertTrue(SsgSignatureCheck.defaultDevLaneAllowed)
        #else
            XCTAssertFalse(SsgSignatureCheck.defaultDevLaneAllowed)
        #endif
    }

    func testTheVerdictOfOneFileIsCachedUntilTheFileChanges() throws {
        let path = sandbox.write("ssg-cache", "#!/bin/sh\n")
        var calls = 0
        SsgSignatureCheck.validator = { _, _ in calls += 1; return errSecSuccess }
        XCTAssertEqual(SsgSignatureCheck.verdict(path: path, devLane: false), .valid)
        XCTAssertEqual(SsgSignatureCheck.verdict(path: path, devLane: false), .valid)
        XCTAssertEqual(calls, 1, "the second call reads the cache")
        _ = sandbox.write("ssg-cache", "#!/bin/sh\nexit 0\n")
        XCTAssertEqual(SsgSignatureCheck.verdict(path: path, devLane: false), .valid)
        XCTAssertEqual(calls, 2, "a changed file is checked again")
    }

    func testAFileThatCannotBeStatedIsNotCached() {
        var calls = 0
        SsgSignatureCheck.validator = { _, _ in calls += 1; return OSStatus(errSecCSUnsigned) }
        let path = sandbox.path("absent")
        _ = SsgSignatureCheck.verdict(path: path, devLane: false)
        _ = SsgSignatureCheck.verdict(path: path, devLane: false)
        XCTAssertEqual(calls, 2)
    }

    func testRefusalNamesTheFileAndKeepsThePreflightFacts() throws {
        SsgSignatureCheck.devLaneAllowed = false
        let script = sandbox.makeFakeExecutable("ssg-refused")
        let base = SpawnDiagnostics.preflight(script)
        XCTAssertTrue(base.ok)
        let refusal = try XCTUnwrap(SsgSignatureCheck.refusal(path: script, after: base))
        XCTAssertFalse(refusal.ok)
        XCTAssertEqual(refusal.reason, "bad-signature")
        XCTAssertEqual(refusal.size, base.size)
        XCTAssertEqual(refusal.headBytesHex, base.headBytesHex)
        let detail = try XCTUnwrap(refusal.detail)
        XCTAssertTrue(detail.contains(script))
        XCTAssertTrue(detail.contains("signed installer"))
        let formatted = SpawnDiagnostics.format(
            label: "ssg daemon", path: script, args: ["daemon"], cwd: nil, errorText: detail, preflight: refusal)
        XCTAssertTrue(formatted.summary.contains("bad-signature"), formatted.summary)
        XCTAssertTrue(formatted.detail.contains("preflight=fail reason=bad-signature"))
    }

    func testRefusalIsNilForAnIntactSignatureAndInTheDevLane() {
        SsgSignatureCheck.validator = { _, _ in errSecSuccess }
        SsgSignatureCheck.devLaneAllowed = false
        let script = sandbox.makeFakeExecutable("ssg-ok")
        let base = SpawnDiagnostics.preflight(script)
        XCTAssertNil(SsgSignatureCheck.refusal(path: script, after: base))
        SsgSignatureCheck.validator = { _, _ in OSStatus(errSecCSUnsigned) }
        SsgSignatureCheck.resetCacheForTests()
        SsgSignatureCheck.devLaneAllowed = true
        XCTAssertNil(SsgSignatureCheck.refusal(path: script, after: base), "the unit tests run in the dev lane")
    }

    func testTheRefusalTextHasNoAdviceToTurnOffASecurityFeature() throws {
        SsgSignatureCheck.devLaneAllowed = false
        let script = sandbox.makeFakeExecutable("ssg-text")
        let refusal = try XCTUnwrap(
            SsgSignatureCheck.refusal(path: script, after: SpawnDiagnostics.preflight(script)))
        let detail = (refusal.detail ?? "").lowercased()
        for forbidden in ["xattr", "quarantine", "spctl", "gatekeeper", "disable", "chmod"] {
            XCTAssertFalse(detail.contains(forbidden), forbidden)
        }
    }

    func testStartRefusesAnUnsignedSsgBeforeItRunsAnyCode() throws {
        SsgSignatureCheck.devLaneAllowed = false
        let fake = FakeSsg.install(in: sandbox)
        let marker = sandbox.path("ran.env")
        setenv("FAKE_SSG_ENV_DUMP", marker, 1)
        defer { unsetenv("FAKE_SSG_ENV_DUMP") }
        XCTAssertTrue(FileManager.default.isExecutableFile(atPath: fake))
        let supervisor = DaemonSupervisor(ports: [59171])
        XCTAssertThrowsError(try supervisor.start()) { error in
            guard let failure = error as? SupervisorError else { return XCTFail("\(error)") }
            XCTAssertEqual(failure.kind, .spawnFailed)
            XCTAssertEqual(failure.stage, .daemonSpawnFailed)
            XCTAssertTrue(failure.detail.contains("bad-signature"), failure.detail)
        }
        XCTAssertFalse(
            FileManager.default.fileExists(atPath: marker), "the binary never ran, not even for --version")
        XCTAssertNil(supervisor.handles)
    }
}
