import Foundation
import XCTest

@testable import SigmaShakeDesktop

final class SpawnDiagnosticsTests: SSDTestCase {

    @discardableResult
    private func writeBytes(_ component: String, _ bytes: [UInt8], executable: Bool = false) -> String {
        let p = sandbox.path(component)
        try? FileManager.default.createDirectory(
            atPath: (p as NSString).deletingLastPathComponent,
            withIntermediateDirectories: true)
        let data = Data(bytes)
        try? data.write(to: URL(fileURLWithPath: p))
        if executable {
            try? FileManager.default.setAttributes(
                [.posixPermissions: 0o755], ofItemAtPath: p)
        } else {
            try? FileManager.default.setAttributes(
                [.posixPermissions: 0o644], ofItemAtPath: p)
        }
        return p
    }

    @discardableResult
    private func writeText(_ component: String, _ text: String, executable: Bool = false) -> String {
        writeBytes(component, [UInt8](text.utf8), executable: executable)
    }

    func testPreflightMissingPath() {
        let p = sandbox.path("does/not/exist/ssg")
        let pre = SpawnDiagnostics.preflight(p)
        XCTAssertFalse(pre.ok)
        XCTAssertEqual(pre.reason, "missing")
        XCTAssertEqual(pre.path, p)
        XCTAssertNotNil(pre.detail)
        XCTAssertTrue(pre.detail!.contains(p))
        XCTAssertTrue(pre.detail!.contains("does not exist"))
        XCTAssertNil(pre.size)
        XCTAssertNil(pre.mtimeMs)
        XCTAssertNil(pre.headBytesHex)
        XCTAssertNil(pre.looksExecutable)
    }

    func testPreflightDirectory() {
        let pre = SpawnDiagnostics.preflight(sandbox.home)
        XCTAssertFalse(pre.ok)
        XCTAssertEqual(pre.reason, "is-directory")
        XCTAssertEqual(pre.path, sandbox.home)
        XCTAssertNotNil(pre.detail)
        XCTAssertTrue(pre.detail!.contains("is a directory"))
        XCTAssertTrue(pre.detail!.contains(sandbox.home))
        XCTAssertNil(pre.size)
        XCTAssertNil(pre.headBytesHex)
        XCTAssertNil(pre.looksExecutable)
    }

    func testPreflightEmptyFile() {
        let p = writeBytes("bin/empty", [])
        let pre = SpawnDiagnostics.preflight(p)
        XCTAssertFalse(pre.ok)
        XCTAssertEqual(pre.reason, "empty")
        XCTAssertEqual(pre.size, 0)
        XCTAssertNotNil(pre.mtimeMs)
        XCTAssertNotNil(pre.detail)
        XCTAssertTrue(pre.detail!.contains("0 bytes"))
        XCTAssertNil(pre.headBytesHex)
        XCTAssertNil(pre.looksExecutable)
    }

    func testPreflightMachOExecutableOk() {
        let p = writeBytes("bin/macho", [0xCF, 0xFA, 0xED, 0xFE, 0x07, 0x00, 0x00, 0x01], executable: true)
        let pre = SpawnDiagnostics.preflight(p)
        XCTAssertTrue(pre.ok)
        XCTAssertNil(pre.reason)
        XCTAssertNil(pre.detail)
        XCTAssertEqual(pre.path, p)
        XCTAssertEqual(pre.size, 8)
        XCTAssertNotNil(pre.mtimeMs)
        XCTAssertEqual(pre.headBytesHex, "cffaedfe")
        XCTAssertEqual(pre.looksExecutable, true)
    }

    func testPreflightAllMachOMagicsLookExecutable() {
        let magics: [(String, [UInt8], String)] = [
            ("magic64le", [0xCF, 0xFA, 0xED, 0xFE], "cffaedfe"),
            ("magic32le", [0xCE, 0xFA, 0xED, 0xFE], "cefaedfe"),
            ("magic64be", [0xFE, 0xED, 0xFA, 0xCF], "feedfacf"),
            ("magic32be", [0xFE, 0xED, 0xFA, 0xCE], "feedface"),
            ("fatbe", [0xCA, 0xFE, 0xBA, 0xBE], "cafebabe"),
            ("fatle", [0xBE, 0xBA, 0xFE, 0xCA], "bebafeca"),
        ]
        for (name, bytes, hex) in magics {
            let p = writeBytes("bin/\(name)", bytes + [0x00, 0x00], executable: true)
            let pre = SpawnDiagnostics.preflight(p)
            XCTAssertTrue(pre.ok, "\(name) should be ok")
            XCTAssertEqual(pre.looksExecutable, true, "\(name) looksExecutable")
            XCTAssertEqual(pre.headBytesHex, hex, "\(name) hex")
        }
    }

    func testPreflightShebangScriptLooksExecutable() {
        let p = writeText("bin/script", "#!/bin/sh\nexit 0\n", executable: true)
        let pre = SpawnDiagnostics.preflight(p)
        XCTAssertTrue(pre.ok)
        XCTAssertNil(pre.reason)
        XCTAssertEqual(pre.looksExecutable, true)
        XCTAssertNotNil(pre.headBytesHex)
        XCTAssertTrue(pre.headBytesHex!.hasPrefix("2321"))
        XCTAssertEqual(pre.headBytesHex!.count, 8)
    }

    func testPreflightNonExecutableMagicLooksFalseButOk() {
        let p = writeBytes("bin/weird", [0x00, 0x01, 0x02, 0x03, 0x04], executable: true)
        let pre = SpawnDiagnostics.preflight(p)
        XCTAssertTrue(pre.ok)
        XCTAssertEqual(pre.looksExecutable, false)
        XCTAssertEqual(pre.headBytesHex, "00010203")
    }

    func testPreflightNotExecutable() {
        let p = writeBytes("bin/noexec", [0xCF, 0xFA, 0xED, 0xFE, 0x42], executable: false)
        let pre = SpawnDiagnostics.preflight(p)
        XCTAssertFalse(pre.ok)
        XCTAssertEqual(pre.reason, "not-executable")
        XCTAssertNotNil(pre.detail)
        XCTAssertTrue(pre.detail!.contains("not marked executable"))
        XCTAssertTrue(pre.detail!.contains("chmod +x"))
        XCTAssertTrue(pre.detail!.contains(p))
        XCTAssertEqual(pre.size, 5)
        XCTAssertNotNil(pre.mtimeMs)
        XCTAssertEqual(pre.headBytesHex, "cffaedfe")
        XCTAssertEqual(pre.looksExecutable, true)
    }

    func testPreflightShortHeadStillHashed() {
        let p = writeBytes("bin/onebyte", [0x23], executable: true)
        let pre = SpawnDiagnostics.preflight(p)
        XCTAssertTrue(pre.ok)
        XCTAssertEqual(pre.size, 1)
        XCTAssertEqual(pre.headBytesHex, "23")
        XCTAssertEqual(pre.looksExecutable, false)
    }

    func testFormatWithFailingPreflight() {
        let p = sandbox.path("bin/ghost")
        let pre = SpawnDiagnostics.preflight(p)
        XCTAssertFalse(pre.ok)
        let fe = SpawnDiagnostics.format(
            label: "ssg daemon",
            path: p,
            args: ["daemon", "--foreground"],
            cwd: "/tmp/work",
            errorText: "synthesized preflight failure",
            preflight: pre
        )
        XCTAssertTrue(fe.summary.contains("ssg daemon failed:"))
        XCTAssertTrue(fe.summary.contains("missing"))
        XCTAssertTrue(fe.summary.contains(p))
        XCTAssertEqual(fe.hint, pre.detail)
        XCTAssertTrue(fe.detail.contains("preflight=fail"))
        XCTAssertTrue(fe.detail.contains("reason=missing"))
        XCTAssertTrue(fe.detail.contains("detail="))
        XCTAssertTrue(fe.detail.contains("hint="))
    }

    func testFormatFailingPreflightReasonNilFallback() {
        let pre = SpawnDiagnostics.Preflight(
            ok: false, path: "/x/y", reason: nil, detail: nil,
            size: nil, mtimeMs: nil, headBytesHex: nil, looksExecutable: nil)
        let fe = SpawnDiagnostics.format(
            label: "L", path: "/x/y", args: [], cwd: nil,
            errorText: "boom", preflight: pre)
        XCTAssertTrue(fe.summary.contains("L failed: preflight (/x/y)"))
        XCTAssertTrue(fe.detail.contains("reason=?"))
        XCTAssertTrue(fe.detail.contains("detail="))
        XCTAssertNil(fe.hint)
        XCTAssertFalse(fe.detail.contains("hint="))
    }

    private func okPreflightFixture() -> SpawnDiagnostics.Preflight {
        let p = writeBytes("bin/ok", [0xCF, 0xFA, 0xED, 0xFE, 0x99], executable: true)
        let pre = SpawnDiagnostics.preflight(p)
        XCTAssertTrue(pre.ok)
        return pre
    }

    func testFormatOkPreflightNoSuchFileHint() {
        let pre = okPreflightFixture()
        let fe = SpawnDiagnostics.format(
            label: "spawn", path: pre.path, args: ["serve"], cwd: nil,
            errorText: "Error: No such file or directory", preflight: pre)
        XCTAssertNotNil(fe.hint)
        XCTAssertTrue(fe.hint!.contains("was not on disk"))
        XCTAssertTrue(fe.hint!.contains(pre.path))
        XCTAssertEqual(fe.summary, "spawn failed: Error: No such file or directory")
        XCTAssertTrue(fe.detail.contains("preflight=ok"))
        XCTAssertTrue(fe.detail.contains("looksExecutable=true"))
        XCTAssertTrue(fe.detail.contains("headBytesHex=cffaedfe"))
    }

    func testFormatOkPreflightEnoentHint() {
        let pre = okPreflightFixture()
        let fe = SpawnDiagnostics.format(
            label: "spawn", path: pre.path, args: [], cwd: nil,
            errorText: "spawn ssg ENOENT", preflight: pre)
        XCTAssertNotNil(fe.hint)
        XCTAssertTrue(fe.hint!.contains("was not on disk"))
    }

    func testFormatOkPreflightPermissionHint() {
        let pre = okPreflightFixture()
        let fe = SpawnDiagnostics.format(
            label: "spawn", path: pre.path, args: [], cwd: nil,
            errorText: "Permission denied", preflight: pre)
        XCTAssertNotNil(fe.hint)
        XCTAssertTrue(fe.hint!.contains("does not have execute permission"))
        XCTAssertTrue(fe.hint!.contains("chmod +x"))
    }

    func testFormatOkPreflightEaccesHint() {
        let pre = okPreflightFixture()
        let fe = SpawnDiagnostics.format(
            label: "spawn", path: pre.path, args: [], cwd: nil,
            errorText: "spawn EACCES", preflight: pre)
        XCTAssertNotNil(fe.hint)
        XCTAssertTrue(fe.hint!.contains("does not have execute permission"))
    }

    func testFormatOkPreflightOperationNotPermittedHint() {
        let pre = okPreflightFixture()
        let fe = SpawnDiagnostics.format(
            label: "spawn", path: pre.path, args: [], cwd: nil,
            errorText: "Operation not permitted", preflight: pre)
        XCTAssertNotNil(fe.hint)
        XCTAssertTrue(fe.hint!.contains("Gatekeeper"))
        XCTAssertTrue(fe.hint!.contains("com.apple.quarantine"))
        XCTAssertTrue(fe.hint!.contains("xattr -dr com.apple.quarantine"))
        XCTAssertTrue(fe.hint!.contains(pre.path))
    }

    func testFormatOkPreflightEpermHint() {
        let pre = okPreflightFixture()
        let fe = SpawnDiagnostics.format(
            label: "spawn", path: pre.path, args: [], cwd: nil,
            errorText: "spawn EPERM", preflight: pre)
        XCTAssertNotNil(fe.hint)
        XCTAssertTrue(fe.hint!.contains("Gatekeeper"))
    }

    func testFormatOkPreflightUnrecognizedErrorNoHint() {
        let pre = okPreflightFixture()
        let fe = SpawnDiagnostics.format(
            label: "spawn", path: pre.path, args: [], cwd: nil,
            errorText: "some totally novel failure mode", preflight: pre)
        XCTAssertNil(fe.hint)
        XCTAssertFalse(fe.detail.contains("hint="))
        XCTAssertEqual(fe.summary, "spawn failed: some totally novel failure mode")
    }

    func testFormatNilPreflightHintFromErrorText() {
        let fe = SpawnDiagnostics.format(
            label: "spawn", path: "/usr/bin/ssg", args: ["x"], cwd: "/w",
            errorText: "No such file", preflight: nil)
        XCTAssertNotNil(fe.hint)
        XCTAssertTrue(fe.hint!.contains("was not on disk"))
        XCTAssertFalse(fe.detail.contains("preflight="))
        XCTAssertEqual(fe.summary, "spawn failed: No such file")
    }

    func testFormatNilPreflightNoHint() {
        let fe = SpawnDiagnostics.format(
            label: "spawn", path: "/usr/bin/ssg", args: [], cwd: nil,
            errorText: "weird", preflight: nil)
        XCTAssertNil(fe.hint)
        XCTAssertFalse(fe.detail.contains("preflight="))
        XCTAssertFalse(fe.detail.contains("hint="))
    }

    func testFormatDetailLineStructure() {
        let fe = SpawnDiagnostics.format(
            label: "ssg serve",
            path: "/opt/ssg",
            args: ["serve", "--port", "59123"],
            cwd: "/Users/x/work",
            errorText: "kaboom",
            preflight: nil)
        let lines = fe.detail.split(separator: "\n").map(String.init)
        XCTAssertEqual(lines[0], "spawn-error label=ssg serve")
        XCTAssertEqual(lines[1], "  path=/opt/ssg")
        XCTAssertEqual(lines[2], "  args=[serve --port 59123]")
        XCTAssertEqual(lines[3], "  cwd=/Users/x/work")
        XCTAssertEqual(lines[4], "  message=kaboom")
    }

    func testFormatDetailInheritedCwd() {
        let fe = SpawnDiagnostics.format(
            label: "L", path: "/p", args: [], cwd: nil,
            errorText: "msg", preflight: nil)
        XCTAssertTrue(fe.detail.contains("cwd=<inherited>"))
        XCTAssertTrue(fe.detail.contains("args=[]"))
    }

    func testFormatDetailArgsJoinedWithSpaces() {
        let fe = SpawnDiagnostics.format(
            label: "L", path: "/p", args: ["a", "b", "c"], cwd: nil,
            errorText: "msg", preflight: nil)
        XCTAssertTrue(fe.detail.contains("args=[a b c]"))
    }

    func testFormatOkPreflightNAFallbacks() {
        let pre = SpawnDiagnostics.Preflight(
            ok: true, path: "/p", reason: nil, detail: nil,
            size: nil, mtimeMs: nil, headBytesHex: nil, looksExecutable: nil)
        let fe = SpawnDiagnostics.format(
            label: "L", path: "/p", args: [], cwd: nil,
            errorText: "novel", preflight: pre)
        XCTAssertTrue(fe.detail.contains("preflight=ok"))
        XCTAssertTrue(fe.detail.contains("size=-1"))
        XCTAssertTrue(fe.detail.contains("mtimeMs=<n/a>"))
        XCTAssertTrue(fe.detail.contains("headBytesHex=<n/a>"))
        XCTAssertTrue(fe.detail.contains("looksExecutable=<n/a>"))
    }

    func testFormatOkPreflightLooksFalseRendered() {
        let pre = SpawnDiagnostics.Preflight(
            ok: true, path: "/p", reason: nil, detail: nil,
            size: 10, mtimeMs: 1234.0, headBytesHex: "00010203", looksExecutable: false)
        let fe = SpawnDiagnostics.format(
            label: "L", path: "/p", args: [], cwd: nil,
            errorText: "novel", preflight: pre)
        XCTAssertTrue(fe.detail.contains("size=10"))
        XCTAssertTrue(fe.detail.contains("mtimeMs=1234"))
        XCTAssertTrue(fe.detail.contains("headBytesHex=00010203"))
        XCTAssertTrue(fe.detail.contains("looksExecutable=false"))
    }

    func testFailingPreflightTakesPrecedenceOverErrorTextHint() {
        let p = writeBytes("bin/noexec2", [0xCF, 0xFA, 0xED, 0xFE, 0x01], executable: false)
        let pre = SpawnDiagnostics.preflight(p)
        XCTAssertEqual(pre.reason, "not-executable")
        let fe = SpawnDiagnostics.format(
            label: "L", path: p, args: [], cwd: nil,
            errorText: "Operation not permitted", preflight: pre)
        XCTAssertEqual(fe.hint, pre.detail)
        XCTAssertTrue(fe.hint!.contains("not marked executable"))
        XCTAssertFalse(fe.hint!.contains("Gatekeeper"))
        XCTAssertTrue(fe.summary.contains("not-executable"))
    }

    func testEndToEndEmptyFileSummaryAndHint() {
        let p = writeBytes("bin/empty2", [])
        let pre = SpawnDiagnostics.preflight(p)
        let fe = SpawnDiagnostics.format(
            label: "ssg daemon", path: p, args: ["daemon"], cwd: nil,
            errorText: "n/a", preflight: pre)
        XCTAssertTrue(fe.summary.contains("empty"))
        XCTAssertEqual(fe.hint, pre.detail)
        XCTAssertTrue(fe.detail.contains("reason=empty"))
    }

    func testEndToEndDirectorySummary() {
        let pre = SpawnDiagnostics.preflight(sandbox.home)
        let fe = SpawnDiagnostics.format(
            label: "ssg serve", path: sandbox.home, args: [], cwd: nil,
            errorText: "n/a", preflight: pre)
        XCTAssertTrue(fe.summary.contains("is-directory"))
        XCTAssertTrue(fe.detail.contains("reason=is-directory"))
        XCTAssertEqual(fe.hint, pre.detail)
    }
}
