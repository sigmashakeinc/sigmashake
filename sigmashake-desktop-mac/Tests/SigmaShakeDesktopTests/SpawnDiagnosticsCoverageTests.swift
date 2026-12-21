import Foundation
import XCTest

@testable import SigmaShakeDesktop

final class SpawnDiagnosticsCoverageTests: SSDTestCase {

    func testPreflightHeadReadFailedOnUnreadableFile() throws {
        try XCTSkipIf(getuid() == 0, "root bypasses file permission bits — can't force a read failure")

        let p = sandbox.path("bin/unreadable")
        try? FileManager.default.createDirectory(
            atPath: (p as NSString).deletingLastPathComponent, withIntermediateDirectories: true)
        try Data([0xCF, 0xFA, 0xED, 0xFE, 0x01, 0x02]).write(to: URL(fileURLWithPath: p))
        try FileManager.default.setAttributes([.posixPermissions: 0o000], ofItemAtPath: p)
        defer { try? FileManager.default.setAttributes([.posixPermissions: 0o644], ofItemAtPath: p) }

        XCTAssertTrue(FileManager.default.fileExists(atPath: p))
        XCTAssertNil(
            FileHandle(forReadingAtPath: p),
            "precondition: the 0o000 file must be unopenable for reading")

        let pre = SpawnDiagnostics.preflight(p)
        XCTAssertFalse(pre.ok, "an unreadable executable must fail preflight")
        XCTAssertEqual(pre.reason, "head-read-failed")
        XCTAssertNotNil(pre.detail)
        XCTAssertTrue(pre.detail!.contains("read()"))
        XCTAssertTrue(pre.detail!.contains(p))
        XCTAssertEqual(pre.size, 6)
        XCTAssertNotNil(pre.mtimeMs)
        XCTAssertNil(pre.headBytesHex)
        XCTAssertNil(pre.looksExecutable)
    }

    func testFormatWithHeadReadFailedPreflight() throws {
        try XCTSkipIf(getuid() == 0, "root bypasses file permission bits")
        let p = sandbox.path("bin/unreadable2")
        try? FileManager.default.createDirectory(
            atPath: (p as NSString).deletingLastPathComponent, withIntermediateDirectories: true)
        try Data([0x01, 0x02, 0x03, 0x04]).write(to: URL(fileURLWithPath: p))
        try FileManager.default.setAttributes([.posixPermissions: 0o000], ofItemAtPath: p)
        defer { try? FileManager.default.setAttributes([.posixPermissions: 0o644], ofItemAtPath: p) }
        try XCTSkipIf(
            FileHandle(forReadingAtPath: p) != nil, "could not make the file unreadable on this box")

        let pre = SpawnDiagnostics.preflight(p)
        XCTAssertEqual(pre.reason, "head-read-failed")
        let fe = SpawnDiagnostics.format(
            label: "ssg daemon", path: p, args: ["daemon"], cwd: nil,
            errorText: "n/a", preflight: pre)
        XCTAssertTrue(fe.summary.contains("head-read-failed"))
        XCTAssertEqual(fe.hint, pre.detail)
        XCTAssertTrue(fe.detail.contains("reason=head-read-failed"))
    }
}
