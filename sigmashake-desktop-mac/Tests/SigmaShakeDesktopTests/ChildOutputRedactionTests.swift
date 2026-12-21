import Darwin
import Foundation
import XCTest

@testable import SigmaShakeDesktop

@MainActor
final class ChildOutputRedactionTests: SSDTestCase {
    private static let bearer = "Authorization: Bearer abc.def.ghi"
    private static let jsonToken = #"{"token":"s3cr3t"}"#
    private static let jwt = "eyJhbGci.eyJzdWIi.c2lnbmF0"
    private static let secrets = ["abc.def.ghi", "s3cr3t", jwt]
    private static let tokenSecret = "S3CRETabcd1234"

    private var supervisors: [DaemonSupervisor] = []
    private var children: [SpawnedChild] = []

    override func tearDown() {
        for child in children where child.isRunning { child.terminate() }
        children.removeAll()
        supervisors.removeAll()
        super.tearDown()
    }

    func testSinkIsPipesWhenBoundAndDiscardWhenKept() {
        XCTAssertEqual(DaemonSupervisor.childOutputSink(isMAS: false, keepSessions: false), .pipes)
        XCTAssertEqual(DaemonSupervisor.childOutputSink(isMAS: false, keepSessions: true), .discard)
    }

    func testMasAlwaysUsesPipes() {
        XCTAssertEqual(DaemonSupervisor.childOutputSink(isMAS: true, keepSessions: false), .pipes)
        XCTAssertEqual(DaemonSupervisor.childOutputSink(isMAS: true, keepSessions: true), .pipes)
    }

    private func secretScript() throws -> (path: String, marker: String) {
        let path = sandbox.path("bin/leaky-ssg")
        let marker = sandbox.path("marker-\(UUID().uuidString)")
        try FileManager.default.createDirectory(
            atPath: (path as NSString).deletingLastPathComponent, withIntermediateDirectories: true)
        let body = """
            #!/bin/sh
            echo '\(Self.bearer)'
            echo '\(Self.jsonToken)'
            echo '\(Self.jwt)'
            echo '\(Self.bearer)' 1>&2
            echo '\(Self.jsonToken)' 1>&2
            echo '\(Self.jwt)' 1>&2
            : > "$MARKER"
            exec sleep 5
            """
        try body.write(toFile: path, atomically: true, encoding: .utf8)
        try FileManager.default.setAttributes([.posixPermissions: 0o755], ofItemAtPath: path)
        return (path, marker)
    }

    private func script(body: String) throws -> (path: String, marker: String) {
        let path = sandbox.path("bin/script-\(UUID().uuidString)")
        let marker = sandbox.path("marker-\(UUID().uuidString)")
        try FileManager.default.createDirectory(
            atPath: (path as NSString).deletingLastPathComponent, withIntermediateDirectories: true)
        try ("#!/bin/sh\n" + body + "\n").write(toFile: path, atomically: true, encoding: .utf8)
        try FileManager.default.setAttributes([.posixPermissions: 0o755], ofItemAtPath: path)
        return (path, marker)
    }

    private func spawn(script: (path: String, marker: String)) throws -> SpawnedChild {
        let sup = DaemonSupervisor(ports: [kernelAssignedPort()])
        supervisors.append(sup)
        let outcome = sup.spawnLongLived(
            label: "ssg daemon", ssgPath: script.path, args: [],
            env: ["PATH": "/usr/bin:/bin", "MARKER": script.marker])
        let process = try XCTUnwrap(outcome.process, outcome.error?.detail ?? "spawn failed")
        children.append(process)
        return process
    }

    private func waitUntil(timeout: TimeInterval = 4.0, _ predicate: () -> Bool) -> Bool {
        let deadline = Date().addingTimeInterval(timeout)
        while Date() < deadline {
            if predicate() { return true }
            RunLoop.current.run(until: Date().addingTimeInterval(0.02))
        }
        return predicate()
    }

    private func read(_ path: String) -> String {
        (try? String(contentsOfFile: path, encoding: .utf8)) ?? ""
    }

    private static let fixtureFolder = "bin/"

    private func filesHolding(_ needle: String) -> [String] {
        let home = Paths.sigmashakeHome()
        let names = ((try? FileManager.default.subpathsOfDirectory(atPath: home)) ?? [])
            .filter { !$0.hasPrefix(Self.fixtureFolder) }
        return names.filter { name in
            var isDir: ObjCBool = false
            let full = (home as NSString).appendingPathComponent(name)
            guard FileManager.default.fileExists(atPath: full, isDirectory: &isDir), !isDir.boolValue
            else { return false }
            return read(full).contains(needle)
        }
    }

    func testTheScanStillFindsASecretInAnAppWrittenFileAndSkipsTheFixtureFolder() throws {
        let planted = "needle-\(UUID().uuidString)"
        sandbox.write("logs/desktop.planted.log", "line with \(planted)\n")
        sandbox.write("deep/er/other.txt", "x \(planted)")
        sandbox.write("bin/fixture-script", "echo \(planted)")
        XCTAssertEqual(
            filesHolding(planted).sorted(), ["deep/er/other.txt", "logs/desktop.planted.log"],
            "an app-written file with the secret must be reported; the fixture folder must not")
        XCTAssertEqual(filesHolding("absent-\(UUID().uuidString)"), [])
    }

    func testBoundChildOutputIsRedactedInTheDesktopLogAndHasNoRawFile() throws {
        KeepSessionsSetting.isOn = false
        let script = try secretScript()
        _ = try spawn(script: script)

        XCTAssertTrue(waitUntil { FileManager.default.fileExists(atPath: script.marker) }, "the child ran")
        let want = [
            "[ssg daemon stdout] Authorization: Bearer [redacted]",
            "[ssg daemon stderr] Authorization: Bearer [redacted]",
            "[ssg daemon stdout] {\"token\":\"[redacted]\"}",
            "[ssg daemon stderr] {\"token\":\"[redacted]\"}",
            "[ssg daemon stdout] [redacted-jwt]",
            "[ssg daemon stderr] [redacted-jwt]",
        ]
        XCTAssertTrue(
            waitUntil {
                let log = self.read(Log.todayLogPath())
                return want.allSatisfy { log.contains($0) }
            },
            "the redacted lines of both streams must reach the desktop log: \(read(Log.todayLogPath()))")

        for secret in Self.secrets {
            XCTAssertEqual(filesHolding(secret), [], "\(secret) must not be on disk in any file")
        }
        for path in DaemonSupervisor.legacyChildLogPaths() {
            XCTAssertFalse(FileManager.default.fileExists(atPath: path), "a bound child has no raw file: \(path)")
        }
    }

    func testASpawnPurgesTheRawLogOfAnOlderBuild() throws {
        let old = DaemonSupervisor.legacyChildLogPaths()[0]
        try FileManager.default.createDirectory(
            atPath: (old as NSString).deletingLastPathComponent, withIntermediateDirectories: true)
        try "Authorization: Bearer abc.def.ghi\n".write(toFile: old, atomically: true, encoding: .utf8)
        let script = try secretScript()
        _ = try spawn(script: script)
        XCTAssertFalse(FileManager.default.fileExists(atPath: old), "the old raw log must be gone")
    }

    func testKeptChildOutputGoesNowhereAndNoFileHoldsASecret() throws {
        try XCTSkipIf(SsgPath.isMAS, "MAS always binds the children")
        KeepSessionsSetting.isOn = true
        defer { KeepSessionsSetting.isOn = false }
        let script = try secretScript()
        let process = try spawn(script: script)

        XCTAssertTrue(waitUntil { FileManager.default.fileExists(atPath: script.marker) }, "the child ran")
        XCTAssertTrue(process.isRunning, "a kept child must not die on its output")
        Log.line("child-output-barrier \(process.processIdentifier)")
        XCTAssertTrue(waitUntil { self.read(Log.todayLogPath()).contains("child-output-barrier") })

        for secret in Self.secrets {
            XCTAssertEqual(filesHolding(secret), [], "\(secret) must not be on disk in any file")
        }
        for path in DaemonSupervisor.legacyChildLogPaths() {
            XCTAssertFalse(FileManager.default.fileExists(atPath: path), "a kept child has no raw file: \(path)")
        }
        XCTAssertFalse(read(Log.todayLogPath()).contains("[ssg daemon stdout]"), "no pipe reader exists")
        XCTAssertFalse(supervisors[0].pipeBoundChildrenRunning, "a kept child has no pipe")
    }

    func testTheAssemblerSplitsLinesAcrossChunksAndFlushesTheLastPartialLine() {
        var assembler = DaemonSupervisor.ChildLineAssembler()
        XCTAssertEqual(assembler.feed(Data("one\ntw".utf8)), ["one"])
        XCTAssertEqual(assembler.feed(Data("o\r\n\nthree".utf8)), ["two"], "CR is trimmed, an empty line is dropped")
        XCTAssertEqual(assembler.finish(), "three")
        XCTAssertNil(assembler.finish(), "nothing is left")
    }

    func testTheAssemblerDropsExactlyOneTrailingCarriageReturnAndEmptyLines() {
        var assembler = DaemonSupervisor.ChildLineAssembler()
        XCTAssertEqual(assembler.feed(Data("x\r\r\n\r\n\n\ny\n".utf8)), ["x\r", "y"])
        XCTAssertEqual(assembler.feed(Data("z\r".utf8)), [])
        XCTAssertEqual(assembler.finish(), "z", "the partial last line is flushed, one CR dropped")
    }

    func testInvalidUtf8GivesOneReplacementCharacterForEachMaximalPart() {
        let fffd = "\u{FFFD}"
        let vectors: [(name: String, bytes: [UInt8], want: String)] = [
            ("valid text is kept", Array("ok \u{212a}".utf8), "ok \u{212a}"),
            ("a lone continuation byte", [0x61, 0x80, 0x62], "a" + fffd + "b"),
            ("two bad bytes are two parts", [0xFF, 0xFE], fffd + fffd),
            ("a cut 3-byte sequence is one part", [0x61, 0xE2, 0x82, 0x62], "a" + fffd + "b"),
            ("a cut 4-byte sequence is one part", [0x61, 0xF0, 0x9F, 0x98, 0x62], "a" + fffd + "b"),
            ("E0 needs A0 to BF", [0xE0, 0x80, 0x80], fffd + fffd + fffd),
            ("ED A0 is a surrogate", [0xED, 0xA0, 0x80], fffd + fffd + fffd),
            ("F4 90 is above U+10FFFF", [0xF4, 0x90, 0x80, 0x80], fffd + fffd + fffd + fffd),
            ("a cut 2-byte sequence at the end", [0x61, 0x62, 0xC3], "ab" + fffd),
            ("a secret next to bad bytes", [0xFF, 0x20] + Array("token=S3CRETabcd1234".utf8), fffd + " token=S3CRETabcd1234"),
        ]
        for vector in vectors {
            var assembler = DaemonSupervisor.ChildLineAssembler()
            XCTAssertEqual(assembler.feed(Data(vector.bytes + [0x0A])), [vector.want], vector.name)
            if vector.name == "a secret next to bad bytes" {
                XCTAssertEqual(Log.redact(vector.want), fffd + " token=[redacted]")
            }
        }
    }

    func testTheAssemblerKeepsAtMostTheCapPlusOneByteOfALineWithNoEnd() {
        var assembler = DaemonSupervisor.ChildLineAssembler()
        let chunk = Data(String(repeating: "a", count: 4096).utf8)
        var emitted: [String] = []
        for _ in 0..<64 { emitted += assembler.feed(chunk) }
        XCTAssertTrue(emitted.isEmpty, "a line is emitted at its newline")
        let lines = assembler.feed(Data("\nnext\n".utf8))
        XCTAssertEqual(lines.count, 2)
        XCTAssertEqual(lines[0].utf8.count, Log.maxLineBytes + 1, "one byte over the cap, so the cap sees the cut")
        XCTAssertEqual(lines[1], "next", "the rest of the long line was dropped, the next line is whole")
    }

    func testA64KibLineFromAChildIsBoundedAndRedactedInItsKeptPart() throws {
        KeepSessionsSetting.isOn = false
        let long = try script(
            body: """
                printf 'token=\(Self.tokenSecret)'
                head -c 65536 /dev/zero | tr '\\0' a
                echo
                echo after-the-long-line
                : > "$MARKER"
                exec sleep 5
                """)
        _ = try spawn(script: long)
        XCTAssertTrue(waitUntil { FileManager.default.fileExists(atPath: long.marker) }, "the child ran")
        XCTAssertTrue(
            waitUntil { self.read(Log.todayLogPath()).contains("[ssg daemon stdout] after-the-long-line") },
            "the line after the long one must be logged")
        let lines = read(Log.todayLogPath()).split(separator: "\n").filter { $0.contains("[ssg daemon stdout] token=") }
        XCTAssertEqual(lines.count, 1)
        let line = String(try XCTUnwrap(lines.first))
        XCTAssertTrue(line.contains("[ssg daemon stdout] token=[redacted]"), String(line.prefix(120)))
        XCTAssertTrue(line.hasSuffix(" [line truncated]"))
        XCTAssertLessThan(line.utf8.count, Log.maxLineBytes + 100, "a bounded log line, not 64 KiB")
        XCTAssertEqual(filesHolding(Self.tokenSecret), [], "the secret is on no disk file")
    }

    func testTheTailOfTheOutputAfterTheChildExitsIsLogged() throws {
        KeepSessionsSetting.isOn = false
        let tail = try script(
            body: """
                trap 'i=0; while [ $i -lt 400 ]; do echo "tail-line-$i xxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxx"; i=$((i+1)); done; printf "partial-tail-no-newline"; exit 0' TERM
                : > "$MARKER"
                while :; do sleep 0.05; done
                """)
        let process = try spawn(script: tail)
        XCTAssertTrue(waitUntil { FileManager.default.fileExists(atPath: tail.marker) }, "the child ran")
        process.terminate()
        XCTAssertTrue(
            waitUntil { self.read(Log.todayLogPath()).contains("[ssg daemon stdout] partial-tail-no-newline") },
            "the partial last line must be flushed at the end of the stream")
        let log = read(Log.todayLogPath())
        XCTAssertTrue(log.contains("[ssg daemon stdout] tail-line-399 "), "the last full line must be logged")
        XCTAssertTrue(log.contains("[ssg daemon stdout] tail-line-0 "))
    }

    private func openFileDescriptorCount() -> Int {
        (try? FileManager.default.contentsOfDirectory(atPath: "/dev/fd").count) ?? 0
    }

    func testAFailedLaunchLeavesNoOpenPipe() throws {
        KeepSessionsSetting.isOn = false
        let broken = try script(body: "echo unreachable")
        let text = try String(contentsOfFile: broken.path, encoding: .utf8)
        try text.replacingOccurrences(of: "#!/bin/sh", with: "#!\(sandbox.path("no/such/interp"))")
            .write(toFile: broken.path, atomically: true, encoding: .utf8)
        let sup = DaemonSupervisor(ports: [kernelAssignedPort()])
        supervisors.append(sup)
        let before = openFileDescriptorCount()
        for _ in 0..<8 {
            let outcome = sup.spawnLongLived(
                label: "ssg daemon", ssgPath: broken.path, args: [], env: ["PATH": "/usr/bin:/bin"])
            XCTAssertNil(outcome.process)
            XCTAssertNotNil(outcome.error)
        }
        XCTAssertLessThan(openFileDescriptorCount() - before, 8, "pipes of a failed launch must be closed")
    }
}
