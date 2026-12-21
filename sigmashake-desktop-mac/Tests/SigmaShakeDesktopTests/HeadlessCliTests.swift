import CryptoKit
import Foundation
import XCTest

@testable import SigmaShakeDesktop

@MainActor
final class HeadlessCliTests: SSDTestCase {
    private var out: [String] = []
    private var err: [String] = []
    private var savedOut: ((String) -> Void)!
    private var savedErr: ((String) -> Void)!
    private var savedFactory: (() -> RollbackController)!

    override func setUpWithError() throws {
        try super.setUpWithError()
        out = []
        err = []
        savedOut = HeadlessCli.writeOut
        savedErr = HeadlessCli.writeErr
        savedFactory = HeadlessCli.makeRollbackController
        HeadlessCli.writeOut = { [unowned self] in self.out.append($0) }
        HeadlessCli.writeErr = { [unowned self] in self.err.append($0) }
    }

    override func tearDown() {
        HeadlessCli.writeOut = savedOut
        HeadlessCli.writeErr = savedErr
        HeadlessCli.makeRollbackController = savedFactory
        unsetenv("MAS_BUILD")
        super.tearDown()
    }

    private func parse(_ text: String) throws -> [String: Any] {
        try XCTUnwrap(JSON.parse(text) as? [String: Any], text)
    }

    func testTheFirstHeadlessFlagDecidesTheCommand() {
        let table: [([String], HeadlessCli.Command?)] = [
            (["app", "--version"], .version),
            (["app", "--status"], .status),
            (["app", "--parity-selfcheck"], .parity),
            (["app", "--parity-selfcheck", "--json"], .parity),
            (["app", "--rollback-check"], .rollbackCheck),
            (["app", "--rollback"], .rollback),
            (["app", "--cli"], .status),
            (["app", "--cli", "status"], .status),
            (["app", "--cli", "version"], .version),
            (["app", "--cli", " VERSION "], .version),
            (["app", "--cli", "bogus"], .status),
            (["app", "--VERSION"], .version),
            (["app", "--status", "--version"], .status),
            (["app", "--other", "--rollback"], .rollback),
            (["app"], nil),
            (["app", "/tmp/x.rules"], nil),
            (["app", "ssg://open?x=1"], nil),
            (["--version"], nil),
            ([], nil),
        ]
        for (arguments, expected) in table {
            XCTAssertEqual(HeadlessCli.command(in: arguments), expected, arguments.joined(separator: " "))
        }
    }

    func testTheVersionDocument() throws {
        let doc = try parse(HeadlessCli.versionDocument(version: "9.8.7"))
        XCTAssertEqual(doc["command"] as? String, "version")
        XCTAssertEqual(doc["ok"] as? Bool, true)
        XCTAssertEqual(doc["name"] as? String, "sigmashake-desktop-mac")
        XCTAssertEqual(doc["version"] as? String, "9.8.7")
        XCTAssertEqual(doc["platform"] as? String, "darwin")
        XCTAssertEqual(doc["arch"] as? String, HeadlessCli.architecture)
        XCTAssertTrue(["arm64", "x64"].contains(HeadlessCli.architecture))
    }

    func testTheStatusDocumentWithNoWizardFileAndNoSsg() throws {
        let doc = try parse(HeadlessCli.statusDocument(version: "1.2.3", home: sandbox.home, ssgPath: nil))
        XCTAssertEqual(doc["command"] as? String, "status")
        XCTAssertEqual(doc["sigmashakeHome"] as? String, sandbox.home)
        let ssg = try XCTUnwrap(doc["ssgBinary"] as? [String: Any])
        XCTAssertEqual(ssg["exists"] as? Bool, false)
        XCTAssertTrue(ssg["path"] is NSNull)
        let wizard = try XCTUnwrap(doc["wizard"] as? [String: Any])
        XCTAssertEqual(wizard["exists"] as? Bool, false)
        XCTAssertTrue(wizard["state"] is NSNull)
        XCTAssertEqual(wizard["path"] as? String, sandbox.path("wizard.json"))
    }

    func testTheStatusDocumentReadsTheWizardStateAndTheSsgPath() throws {
        sandbox.writeWizardJSON(#"{"profile":"newcomer","setupCompleted":true}"#)
        let doc = try parse(HeadlessCli.statusDocument(version: "1.2.3", home: sandbox.home, ssgPath: "/x/ssg"))
        let wizard = try XCTUnwrap(doc["wizard"] as? [String: Any])
        XCTAssertEqual(wizard["exists"] as? Bool, true)
        XCTAssertEqual((wizard["state"] as? [String: Any])?["profile"] as? String, "newcomer")
        let ssg = try XCTUnwrap(doc["ssgBinary"] as? [String: Any])
        XCTAssertEqual(ssg["path"] as? String, "/x/ssg")
        XCTAssertEqual(ssg["exists"] as? Bool, true)
    }

    func testAnUnreadableWizardFileCountsAsAbsent() throws {
        sandbox.writeWizardJSON("not json")
        let doc = try parse(HeadlessCli.statusDocument(home: sandbox.home, ssgPath: nil))
        XCTAssertEqual((doc["wizard"] as? [String: Any])?["exists"] as? Bool, false)
    }

    func testTheStatusDocumentDefaultsReadTheSandboxHome() throws {
        let doc = try parse(HeadlessCli.statusDocument())
        XCTAssertEqual(doc["sigmashakeHome"] as? String, Paths.sigmashakeHome())
        XCTAssertEqual(doc["version"] as? String, AppVersion.current)
    }

    func testRunReturnsNilForALaunchWithoutAHeadlessFlag() {
        XCTAssertNil(HeadlessCli.run(["app"]))
        XCTAssertNil(HeadlessCli.run(["app", "/tmp/a.rules"]))
        XCTAssertTrue(out.isEmpty)
        XCTAssertTrue(err.isEmpty)
    }

    func testRunPrintsTheVersionAndExitsZero() throws {
        XCTAssertEqual(HeadlessCli.run(["app", "--version"]), 0)
        XCTAssertEqual(try parse(try XCTUnwrap(out.first))["command"] as? String, "version")
    }

    func testRunPrintsTheStatusForTheStatusAndCliFlags() throws {
        XCTAssertEqual(HeadlessCli.run(["app", "--status"]), 0)
        XCTAssertEqual(HeadlessCli.run(["app", "--cli"]), 0)
        XCTAssertEqual(out.count, 2)
        for text in out { XCTAssertEqual(try parse(text)["command"] as? String, "status") }
    }

    func testRunPrintsTheParityDocumentAndExitsZero() throws {
        XCTAssertEqual(HeadlessCli.run(["app", "--parity-selfcheck", "--json"]), 0)
        let doc = try parse(try XCTUnwrap(out.first))
        XCTAssertEqual(doc["schemaVersion"] as? String, "1")
        XCTAssertEqual(Set((doc["rows"] as? [String: Any] ?? [:]).keys), Set(ParitySelfCheck.rowIds))
    }

    private func makeController(older: Bool = true) throws -> RollbackController {
        let controller = RollbackController()
        let versions =
            older
            ? #"{"version":"0.0.2","filename":"SigmaShake Desktop-0.0.2.dmg","url":"https://github.com/sigmashakeinc/sigmashake/releases/download/desktop-mac-v0.0.2/SigmaShake%20Desktop-0.0.2.dmg","sha256":null,"size":1,"uploaded":"2026-08-01T00:00:00Z"}"#
            : ""
        let json = #"{"channel":"swift","latest":"1.0.9","versions":[\#(versions)]}"#
        let signer = Curve25519.Signing.PrivateKey()
        controller.updateSigningKeyHex = SigTestKit.spkiHex(signer.publicKey)
        let document = SigTestKit.document(
            key: signer, version: "0.0.2", sha256: SigTestKit.sha256Hex(Data("fake dmg bytes".utf8)))
        controller.fetchData = { url in url == RollbackController.versionsEndpoint ? Data(json.utf8) : document }
        let downloads = sandbox.path("downloads")
        try FileManager.default.createDirectory(atPath: downloads, withIntermediateDirectories: true)
        controller.downloadsDirectory = { URL(fileURLWithPath: downloads) }
        controller.downloadFile = { _, destination in try Data("fake dmg bytes".utf8).write(to: destination) }
        return controller
    }

    func testRollbackCheckNamesTheReleaseAndExitsZero() throws {
        let controller = try makeController()
        HeadlessCli.makeRollbackController = { controller }
        XCTAssertEqual(HeadlessCli.run(["app", "--rollback-check"]), 0)
        let text = try XCTUnwrap(out.first)
        XCTAssertTrue(text.contains("Would roll back SigmaShake Desktop to 0.0.2 (you have \(AppVersion.current))"), text)
        XCTAssertTrue(text.contains("SigmaShake%20Desktop-0.0.2.dmg"), text)
        XCTAssertNil(RollbackPinStore.load(), "a check changes nothing")
    }

    func testRollbackCheckWithNoOlderReleaseExitsOne() throws {
        let controller = try makeController(older: false)
        HeadlessCli.makeRollbackController = { controller }
        XCTAssertEqual(HeadlessCli.run(["app", "--rollback-check"]), 1)
        XCTAssertTrue(out.isEmpty)
        XCTAssertEqual(err, ["[SigmaShakeDesktop] No older version is available to roll back to."])
    }

    func testRollbackCheckRefusesWithoutASigningKeyAndMakesNoRequest() {
        let controller = RollbackController()
        controller.updateSigningKeyHex = ""
        controller.fetchData = { _ in
            XCTFail("a build with no key makes no network request")
            return Data()
        }
        HeadlessCli.makeRollbackController = { controller }
        XCTAssertEqual(HeadlessCli.run(["app", "--rollback-check"]), 1)
        XCTAssertEqual(err.count, 1)
    }

    func testRollbackCheckReportsAFailedFetch() {
        let controller = RollbackController()
        controller.updateSigningKeyHex = SigTestKit.spkiHex(Curve25519.Signing.PrivateKey().publicKey)
        controller.fetchData = { _ in throw RollbackError.downloadFailed("offline") }
        HeadlessCli.makeRollbackController = { controller }
        XCTAssertEqual(HeadlessCli.run(["app", "--rollback-check"]), 1)
        XCTAssertEqual(err, ["[SigmaShakeDesktop] Download failed: offline"])
    }

    func testRollbackDownloadsVerifiesPinsAndSaysWhatToDoNext() throws {
        let controller = try makeController()
        HeadlessCli.makeRollbackController = { controller }
        XCTAssertEqual(HeadlessCli.run(["app", "--rollback"]), 0)
        let text = try XCTUnwrap(out.first)
        XCTAssertTrue(text.contains("SigmaShake Desktop 0.0.2 is downloaded and verified"), text)
        XCTAssertTrue(text.contains("drag the app into Applications"), text)
        XCTAssertTrue(text.contains(sandbox.path("downloads/SigmaShake Desktop-0.0.2.dmg")), text)
        XCTAssertEqual(RollbackPinStore.load()?.rolledBackTo, "0.0.2")
        XCTAssertTrue(
            FileManager.default.fileExists(atPath: sandbox.path("downloads/SigmaShake Desktop-0.0.2.dmg")))
    }

    func testRollbackStopsOnABadSignatureAndDeletesTheFile() throws {
        let controller = try makeController()
        controller.updateSigningKeyHex = SigTestKit.spkiHex(Curve25519.Signing.PrivateKey().publicKey)
        HeadlessCli.makeRollbackController = { controller }
        XCTAssertEqual(HeadlessCli.run(["app", "--rollback"]), 1)
        XCTAssertTrue(try XCTUnwrap(err.first).contains("Rollback refused"), "\(err)")
        XCTAssertNil(RollbackPinStore.load())
        XCTAssertFalse(
            FileManager.default.fileExists(atPath: sandbox.path("downloads/SigmaShake Desktop-0.0.2.dmg")))
    }

    func testTheStoreBuildHasNoRollback() {
        setenv("MAS_BUILD", "1", 1)
        HeadlessCli.makeRollbackController = {
            let controller = RollbackController()
            controller.fetchData = { _ in
                XCTFail("no request on the store lane")
                return Data()
            }
            return controller
        }
        XCTAssertEqual(HeadlessCli.run(["app", "--rollback-check"]), 1)
        XCTAssertEqual(HeadlessCli.run(["app", "--rollback"]), 1)
        XCTAssertEqual(err, Array(repeating: "[SigmaShakeDesktop] \(HeadlessCli.storeRollbackMessage)", count: 2))
    }

    func testTheDefaultSeamsAreTheProductionWiring() {
        XCTAssertNotNil(savedFactory())
        savedOut("")
        savedErr("")
    }
}
