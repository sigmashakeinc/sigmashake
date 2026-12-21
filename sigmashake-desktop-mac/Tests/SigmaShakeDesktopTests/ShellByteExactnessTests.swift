import Foundation
import XCTest

@testable import SigmaShakeDesktop

final class ShellByteExactnessTests: SSDTestCase {

    private func stageFakeSsg() throws -> (ssg: String, out: String) {
        let out = sandbox.path("f292-out")
        try FileManager.default.createDirectory(atPath: out, withIntermediateDirectories: true)
        let ssg = sandbox.makeFakeExecutable(
            "bin/fake-ssg-f292",
            body: """
                #!/bin/sh
                printf '%s' "$1" > "$F292_OUT/arg1.bin"
                printf '%s' "$3" > "$F292_OUT/arg3.bin"
                printf '%s' "$F292_VAL" > "$F292_OUT/env.bin"
                """)
        return (ssg, out)
    }

    private func bytes(_ dir: String, _ name: String) -> [UInt8] {
        Array(FileManager.default.contents(atPath: (dir as NSString).appendingPathComponent(name)) ?? Data())
    }

    private func runFake(args: [String], envValue: String) throws -> (Shell.Result, String) {
        let (ssg, out) = try stageFakeSsg()
        let saved = SsgSignatureCheck.devLaneAllowed
        SsgSignatureCheck.devLaneAllowed = true
        defer { SsgSignatureCheck.devLaneAllowed = saved }
        let result = Shell.runSsg(
            ssg, args,
            env: ["PATH": "/usr/bin:/bin", "F292_OUT": out, "F292_VAL": envValue],
            timeout: 5)
        return (result, out)
    }

    func testChildGetsTheExactBytesOfAnArgumentAndAnEnvValue() throws {
        let arg = "caf\u{00E9}"
        let value = String(repeating: "\u{00E9}", count: 128)
        let (result, out) = try runFake(args: [arg, "second", "third"], envValue: value)
        XCTAssertTrue(result.ok, "the fake must run: \(result)")
        XCTAssertEqual(bytes(out, "arg1.bin"), Array(arg.utf8))
        XCTAssertEqual(bytes(out, "arg1.bin"), [0x63, 0x61, 0x66, 0xC3, 0xA9])
        XCTAssertEqual(bytes(out, "env.bin"), Array(value.utf8))
        XCTAssertEqual(bytes(out, "env.bin").count, 256)
    }

    func testADecomposedInputStaysDecomposed() throws {
        let arg = "cafe\u{0301}"
        let (result, out) = try runFake(args: [arg, "second", "third"], envValue: arg)
        XCTAssertTrue(result.ok)
        XCTAssertEqual(bytes(out, "arg1.bin"), [0x63, 0x61, 0x66, 0x65, 0xCC, 0x81])
        XCTAssertEqual(bytes(out, "env.bin"), [0x63, 0x61, 0x66, 0x65, 0xCC, 0x81])
    }

    func testAHubQueryArgvKeepsMultiScriptTextExact() throws {
        let query = "caf\u{00E9} \u{65E5}\u{672C}\u{8A9E} \u{1F600} \u{00C5}ngstr\u{00F6}m"
        let (result, out) = try runFake(args: ["hub", "search", query, "--json"], envValue: "x")
        XCTAssertTrue(result.ok)
        XCTAssertEqual(bytes(out, "arg1.bin"), Array("hub".utf8))
        XCTAssertEqual(bytes(out, "arg3.bin"), Array(query.utf8))
    }
}
