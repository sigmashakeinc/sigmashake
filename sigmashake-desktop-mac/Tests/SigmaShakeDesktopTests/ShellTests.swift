import Foundation
import XCTest

@testable import SigmaShakeDesktop

final class ShellTests: SSDTestCase {

    func testEchoSucceedsAndCapturesStdout() {
        let r = Shell.run("/bin/echo", ["hi"])
        XCTAssertEqual(r.status, 0)
        XCTAssertEqual(r.stdout, "hi\n")
        XCTAssertEqual(r.stderr, "")
        XCTAssertNil(r.spawnError)
        XCTAssertTrue(r.ok)
    }

    func testEchoMultipleArgsAreSpaceJoined() {
        let r = Shell.run("/bin/echo", ["alpha", "beta", "gamma"])
        XCTAssertEqual(r.status, 0)
        XCTAssertEqual(r.stdout, "alpha beta gamma\n")
        XCTAssertTrue(r.ok)
    }

    func testEchoNoArgsEmitsBlankLine() {
        let r = Shell.run("/bin/echo", [])
        XCTAssertEqual(r.status, 0)
        XCTAssertEqual(r.stdout, "\n")
        XCTAssertTrue(r.ok)
        XCTAssertNil(r.spawnError)
    }

    func testFalseExitsNonZero() {
        let r = Shell.run("/usr/bin/false", [])
        XCTAssertEqual(r.status, 1)
        XCTAssertFalse(r.ok)
        XCTAssertNil(r.spawnError)
        XCTAssertEqual(r.stdout, "")
    }

    func testTrueExitsZero() {
        let r = Shell.run("/usr/bin/true", [])
        XCTAssertEqual(r.status, 0)
        XCTAssertTrue(r.ok)
        XCTAssertNil(r.spawnError)
    }

    func testExplicitExitCodePropagates() {
        let r = Shell.run("/bin/sh", ["-c", "exit 7"])
        XCTAssertEqual(r.status, 7)
        XCTAssertFalse(r.ok)
        XCTAssertNil(r.spawnError)
    }

    func testStderrCapturedSeparately() {
        let r = Shell.run("/bin/sh", ["-c", "printf out; printf err 1>&2"])
        XCTAssertEqual(r.status, 0)
        XCTAssertEqual(r.stdout, "out")
        XCTAssertEqual(r.stderr, "err")
        XCTAssertTrue(r.ok)
    }

    func testStderrOnFailureStillCaptured() {
        let r = Shell.run("/bin/sh", ["-c", "echo boom 1>&2; exit 3"])
        XCTAssertEqual(r.status, 3)
        XCTAssertEqual(r.stderr, "boom\n")
        XCTAssertEqual(r.stdout, "")
        XCTAssertFalse(r.ok)
    }

    func testBogusExecutablePathReportsSpawnError() {
        let r = Shell.run("/no/such/bin", ["whatever"])
        XCTAssertNotNil(r.spawnError)
        XCTAssertEqual(r.status, -1)
        XCTAssertFalse(r.ok)
        XCTAssertEqual(r.stdout, "")
        XCTAssertEqual(r.stderr, "")
        XCTAssertFalse((r.spawnError ?? "").isEmpty)
    }

    func testNonExecutableFileReportsSpawnError() {
        let p = sandbox.write("not-executable.txt", "plain text, no shebang, no +x\n")
        let r = Shell.run(p, [])
        XCTAssertNotNil(r.spawnError)
        XCTAssertEqual(r.status, -1)
        XCTAssertFalse(r.ok)
    }

    func testTimeoutReturnsMinusTwo() {
        let start = Date()
        let r = Shell.run("/bin/sleep", ["3"], timeout: 0.4)
        let elapsed = Date().timeIntervalSince(start)
        XCTAssertEqual(r.status, -2)
        XCTAssertFalse(r.ok)
        XCTAssertNil(r.spawnError)
        XCTAssertLessThan(elapsed, 2.5)
    }

    func testFastProcessUnderTimeoutDoesNotTimeOut() {
        let r = Shell.run("/bin/echo", ["fast"], timeout: 5)
        XCTAssertEqual(r.status, 0)
        XCTAssertEqual(r.stdout, "fast\n")
        XCTAssertTrue(r.ok)
    }

    func testEnvReplacementProvidesVariable() {
        let r = Shell.run(
            "/bin/sh",
            ["-c", "printf %s \"$FOO\""],
            env: ["FOO": "bar", "PATH": "/usr/bin:/bin"]
        )
        XCTAssertEqual(r.status, 0)
        XCTAssertEqual(r.stdout, "bar")
        XCTAssertTrue(r.ok)
    }

    func testEnvReplacementHidesParentVariable() {
        setenv("SHELLTESTS_SECRET", "leaked", 1)
        defer { unsetenv("SHELLTESTS_SECRET") }
        let r = Shell.run(
            "/bin/sh",
            ["-c", "printf %s \"$SHELLTESTS_SECRET\""],
            env: ["PATH": "/usr/bin:/bin"]
        )
        XCTAssertEqual(r.status, 0)
        XCTAssertEqual(r.stdout, "")
    }

    func testNilEnvInheritsParentEnvironment() {
        setenv("SHELLTESTS_INHERIT", "yes", 1)
        defer { unsetenv("SHELLTESTS_INHERIT") }
        let r = Shell.run("/bin/sh", ["-c", "printf %s \"$SHELLTESTS_INHERIT\""])
        XCTAssertEqual(r.status, 0)
        XCTAssertEqual(r.stdout, "yes")
    }

    func testCwdSetsWorkingDirectory() {
        let r = Shell.run("/bin/pwd", [], cwd: sandbox.home)
        XCTAssertEqual(r.status, 0)
        let trimmed = r.stdout.trimmingCharacters(in: .whitespacesAndNewlines)
        let leaf = (sandbox.home as NSString).lastPathComponent
        XCTAssertTrue(
            trimmed.contains(leaf),
            "pwd output \(trimmed) should contain sandbox leaf \(leaf)")
        XCTAssertTrue(r.ok)
    }

    func testNilCwdRunsWithoutOverride() {
        let r = Shell.run("/bin/pwd", [])
        XCTAssertEqual(r.status, 0)
        XCTAssertFalse(r.stdout.isEmpty)
        XCTAssertTrue(r.ok)
    }

    func testLargeStdoutFullyCaptured() {
        let lineCount = 5000
        var builder = ""
        builder.reserveCapacity(lineCount * 20)
        for i in 0..<lineCount {
            builder += "line-\(i)-padding-xyz\n"
        }
        let filePath = sandbox.write("big.txt", builder)

        let r = Shell.run("/bin/cat", [filePath])
        XCTAssertEqual(r.status, 0)
        XCTAssertTrue(r.ok)
        XCTAssertEqual(r.stdout, builder)
        XCTAssertGreaterThan(r.stdout.utf8.count, 64 * 1024)
        XCTAssertTrue(r.stdout.hasPrefix("line-0-padding-xyz\n"))
        XCTAssertTrue(r.stdout.hasSuffix("line-\(lineCount - 1)-padding-xyz\n"))
    }

    func testLargeStderrFullyCaptured() {
        let r = Shell.run("/bin/sh", ["-c", "for i in $(seq 1 3000); do echo errline$i 1>&2; done"])
        XCTAssertEqual(r.status, 0)
        XCTAssertTrue(r.stderr.contains("errline1\n"))
        XCTAssertTrue(r.stderr.contains("errline3000\n"))
        XCTAssertEqual(r.stdout, "")
    }

    func testStagedFakeExecutableRuns() {
        let p = sandbox.makeFakeExecutable(
            "bin/say-hello",
            body: "#!/bin/sh\nprintf 'hello-from-fake'\n")
        let r = Shell.run(p, [])
        XCTAssertEqual(r.status, 0)
        XCTAssertEqual(r.stdout, "hello-from-fake")
        XCTAssertTrue(r.ok)
    }

    func testNonUTF8StdoutDecodesToEmptyString() {
        let r = Shell.run("/bin/sh", ["-c", "printf '\\377'"])
        XCTAssertEqual(r.status, 0)
        XCTAssertEqual(r.stdout, "")
        XCTAssertTrue(r.ok)
    }

    func testLockedValueGetter() {
        let locked = Locked<Int>(41)
        XCTAssertEqual(locked.value, 41)
    }

    func testLockedMutateUpdatesValue() {
        let locked = Locked<Int>(0)
        locked.mutate { $0 += 5 }
        XCTAssertEqual(locked.value, 5)
        locked.mutate { $0 *= 3 }
        XCTAssertEqual(locked.value, 15)
    }

    func testLockedMutateOnDataAppend() {
        let locked = Locked<Data>(Data())
        locked.mutate { $0.append(contentsOf: [0x61, 0x62]) }
        locked.mutate { $0.append(contentsOf: [0x63]) }
        XCTAssertEqual(String(data: locked.value, encoding: .utf8), "abc")
    }

    func testLockedConcurrentMutateIsSerialized() {
        let locked = Locked<Int>(0)
        let iterations = 1000
        DispatchQueue.concurrentPerform(iterations: iterations) { _ in
            locked.mutate { $0 += 1 }
        }
        XCTAssertEqual(locked.value, iterations)
    }
}
