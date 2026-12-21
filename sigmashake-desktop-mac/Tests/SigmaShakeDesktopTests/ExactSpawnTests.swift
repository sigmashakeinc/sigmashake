import Foundation
import XCTest

@testable import SigmaShakeDesktop

final class ExactSpawnTests: SSDTestCase {

    private func devNull() -> Int32 { open("/dev/null", O_WRONLY) }

    func testSpawnFailureThrowsTheErrnoAndNamesTheFile() {
        let fd = devNull()
        defer { close(fd) }
        XCTAssertThrowsError(
            try ExactSpawn.spawn(
                executable: "/no/such/ssg", args: [], env: nil, cwd: nil, stdout: fd, stderr: fd)
        ) { error in
            guard let failure = error as? ExactSpawn.Failure else { return XCTFail("\(error)") }
            XCTAssertEqual(failure.code, ENOENT)
            XCTAssertTrue(failure.description.contains("/no/such/ssg"))
            XCTAssertTrue(failure.description.contains("errno \(ENOENT)"))
        }
    }

    func testPollReturnsNilWhileTheChildRunsThenTheSignalNumber() throws {
        let fd = devNull()
        defer { close(fd) }
        let pid = try ExactSpawn.spawn(
            executable: "/bin/sleep", args: ["4"], env: [:], cwd: nil, stdout: fd, stderr: fd)
        XCTAssertNil(ExactSpawn.poll(pid, block: false), "the child still runs")
        kill(pid, SIGTERM)
        XCTAssertEqual(ExactSpawn.poll(pid, block: true), SIGTERM)
    }

    func testPollReturnsTheExitCode() throws {
        let fd = devNull()
        defer { close(fd) }
        let pid = try ExactSpawn.spawn(
            executable: "/bin/sh", args: ["-c", "exit 7"], env: [:], cwd: nil, stdout: fd, stderr: fd)
        XCTAssertEqual(ExactSpawn.poll(pid, block: true), 7)
    }

    func testPollForAPidThatIsNotOurChildReturnsMinusOne() {
        XCTAssertEqual(ExactSpawn.poll(1, block: false), -1)
    }

    func testASignalThatEndsTheChildGivesTheSignalNumber() {
        let r = Shell.run("/bin/sh", ["-c", "kill -9 $$"])
        XCTAssertEqual(r.status, SIGKILL)
        XCTAssertNil(r.spawnError)
        XCTAssertFalse(r.ok)
    }

    func testTheChildGetsNoStdinFromTheParent() {
        let r = Shell.run("/bin/cat", [], timeout: 5)
        XCTAssertEqual(r.status, 0)
        XCTAssertEqual(r.stdout, "")
    }

    func testTimeoutStopsAChildWhenTheAppIgnoresSigterm() {
        let old = signal(SIGTERM, SIG_IGN)
        defer { signal(SIGTERM, old) }
        let start = Date()
        let r = Shell.run("/bin/sleep", ["3"], timeout: 0.4)
        XCTAssertEqual(r.status, -2)
        XCTAssertLessThan(Date().timeIntervalSince(start), 2.5)
    }

    func testTheChildDoesNotInheritAnOpenDescriptorOfTheParent() {
        let fd = open("/dev/null", O_RDONLY)
        defer { close(fd) }
        let r = Shell.run("/bin/sh", ["-c", "[ -e /dev/fd/\(fd) ] && printf open"])
        XCTAssertEqual(r.stdout, "", "the descriptor must be closed in the child")
    }

    func testNilEnvGivesTheChildTheParentEnvironmentWithExactBytes() {
        setenv("F292_INHERIT", "caf\u{00E9}", 1)
        defer { unsetenv("F292_INHERIT") }
        let r = Shell.run("/bin/sh", ["-c", "printf %s \"$F292_INHERIT\""])
        XCTAssertEqual(Array(r.stdout.utf8), [0x63, 0x61, 0x66, 0xC3, 0xA9])
    }

    func testAnEmptyEnvGivesTheChildNoVariable() {
        setenv("F292_HIDDEN", "leaked", 1)
        defer { unsetenv("F292_HIDDEN") }
        let r = Shell.run("/bin/sh", ["-c", "printf %s \"$F292_HIDDEN\""], env: [:])
        XCTAssertEqual(r.stdout, "")
        XCTAssertTrue(r.ok)
    }

    func testAMissingWorkingDirectoryIsASpawnErrorThatNamesTheDirectory() {
        let missing = sandbox.path("no-such-dir")
        let r = Shell.run("/bin/echo", ["x"], cwd: missing)
        XCTAssertEqual(r.status, -1)
        XCTAssertEqual(r.stdout, "")
        XCTAssertTrue(r.spawnError?.contains(missing) == true, "the error names the directory: \(r.spawnError ?? "nil")")
        XCTAssertTrue(r.spawnError?.contains("working directory") == true)
    }

    func testAWorkingDirectoryLongerThanPathMaxIsASpawnErrorNotAChildInTheWrongFolder() {
        let long = "/" + String(repeating: "a", count: 1100)
        let r = Shell.run("/bin/pwd", [], cwd: long)
        XCTAssertNotNil(r.spawnError, "no child may start. Output was: \(r.stdout)")
        XCTAssertEqual(r.status, -1)
        XCTAssertEqual(r.stdout, "")
    }

    func testSpawnThrowsWhenTheWorkingDirectoryActionFails() {
        let fd = devNull()
        defer { close(fd) }
        XCTAssertThrowsError(
            try ExactSpawn.spawn(
                executable: "/bin/pwd", args: [], env: [:], cwd: "/" + String(repeating: "a", count: 1100),
                stdout: fd, stderr: fd))
    }

    private func relativeFromCwd(_ absolute: String) -> String {
        let depth = FileManager.default.currentDirectoryPath.split(separator: "/").count
        return String(repeating: "../", count: depth) + String(absolute.dropFirst())
    }

    func testARelativeExecutableResolvesAgainstTheAppCwdNotTheChildCwd() throws {
        let fake = sandbox.makeFakeExecutable("bin/rel-ssg", body: "#!/bin/sh\nprintf right")
        let other = sandbox.path("other-dir")
        try FileManager.default.createDirectory(atPath: other, withIntermediateDirectories: true)
        let relative = relativeFromCwd(fake)
        XCTAssertTrue(FileManager.default.fileExists(atPath: relative), "precondition: relative path names the fake")

        let r = Shell.run(relative, [], cwd: other)
        XCTAssertNil(r.spawnError, "\(r.spawnError ?? "")")
        XCTAssertEqual(r.stdout, "right")

        let saved = SsgSignatureCheck.devLaneAllowed
        SsgSignatureCheck.devLaneAllowed = true
        defer { SsgSignatureCheck.devLaneAllowed = saved }
        let viaSsg = Shell.runSsg(relative, [], cwd: other)
        XCTAssertNil(viaSsg.spawnError, "\(viaSsg.spawnError ?? "")")
        XCTAssertEqual(viaSsg.stdout, "right")
    }

    func testAbsolutePathKeepsAnAbsolutePathAndMakesARelativeOneAbsolute() {
        XCTAssertEqual(ExactSpawn.absolutePath("/bin/echo"), "/bin/echo")
        let fake = sandbox.makeFakeExecutable("bin/abs-ssg")
        let made = ExactSpawn.absolutePath(relativeFromCwd(fake))
        XCTAssertTrue(made.hasPrefix("/"))
        XCTAssertTrue(made.hasSuffix("/bin/abs-ssg"))
        XCTAssertTrue(FileManager.default.fileExists(atPath: made))
    }

    func testNilEnvPassesAValueThatIsNotValidUtf8Unchanged() {
        let raw: [CChar] = [0x61, CChar(bitPattern: 0xFF), 0x62, 0]
        setenv("F292_RAW", raw, 1)
        defer { unsetenv("F292_RAW") }
        let r = Shell.run("/bin/sh", ["-c", "printf %s \"$F292_RAW\" | /usr/bin/od -An -tx1"])
        XCTAssertEqual(r.stdout.split(whereSeparator: \.isWhitespace).map(String.init), ["61", "ff", "62"])
    }

    func testAnArgumentWithSpacesAndQuotesStaysOneArgument() {
        let arg = "a b \"c\" 'd' $E `f`"
        let r = Shell.run("/bin/sh", ["-c", "printf %s \"$1\"", "x", arg])
        XCTAssertEqual(r.stdout, arg)
    }
}
