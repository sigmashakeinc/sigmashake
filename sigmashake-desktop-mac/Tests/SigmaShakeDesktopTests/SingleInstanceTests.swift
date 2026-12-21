import Foundation
import XCTest

@testable import SigmaShakeDesktop

final class SingleInstanceTests: SSDTestCase {
    private func lockPath() -> String {
        (Paths.sigmashakeHome() as NSString).appendingPathComponent("desktop-mac.lock")
    }

    func testAcquireSucceedsAndCreatesLockFile() {
        let c = SingleInstanceController()
        defer { c.release() }

        XCTAssertTrue(c.acquire(), "first acquire should win the flock")
        XCTAssertTrue(
            FileManager.default.fileExists(atPath: lockPath()),
            "acquire() must create ~/.sigmashake/desktop-mac.lock")
    }

    func testAcquireUnderSandboxHome() {
        XCTAssertTrue(
            lockPath().hasPrefix(sandbox.home),
            "lock path should resolve under the sandbox home")

        let c = SingleInstanceController()
        defer { c.release() }
        XCTAssertTrue(c.acquire())
        XCTAssertTrue(FileManager.default.fileExists(atPath: lockPath()))
    }

    func testAcquireCreatesMissingSigmashakeDirectory() {
        let parent = (lockPath() as NSString).deletingLastPathComponent
        try? FileManager.default.removeItem(atPath: parent)
        XCTAssertFalse(
            FileManager.default.fileExists(atPath: parent),
            "precondition: sigmashake home dir not yet created")

        let c = SingleInstanceController()
        defer { c.release() }
        XCTAssertTrue(c.acquire())

        var isDir: ObjCBool = false
        XCTAssertTrue(FileManager.default.fileExists(atPath: parent, isDirectory: &isDir))
        XCTAssertTrue(isDir.boolValue, "acquire() should have created the home directory")
    }

    func testReleaseThenAcquireAgainSucceeds() {
        let c = SingleInstanceController()
        XCTAssertTrue(c.acquire(), "initial acquire")
        c.release()

        XCTAssertTrue(c.acquire(), "re-acquire after release should succeed")
        c.release()
    }

    func testReleaseIsIdempotent() {
        let c = SingleInstanceController()
        XCTAssertTrue(c.acquire())
        c.release()
        c.release()
        c.release()
        XCTAssertTrue(c.acquire())
        c.release()
    }

    func testReleaseOnFreshControllerIsSafeNoOp() {
        let c = SingleInstanceController()
        c.release()
        XCTAssertFalse(FileManager.default.fileExists(atPath: lockPath()))
    }

    func testSecondControllerCannotAcquireWhileHeld() {
        let first = SingleInstanceController()
        defer { first.release() }
        XCTAssertTrue(first.acquire(), "first controller takes the lock")

        let second = SingleInstanceController()
        XCTAssertFalse(
            second.acquire(),
            "second acquire must fail while the first holds the lock")
        second.release()
    }

    func testHandoffAfterFirstReleases() {
        let first = SingleInstanceController()
        XCTAssertTrue(first.acquire())

        let second = SingleInstanceController()
        XCTAssertFalse(second.acquire(), "blocked while first holds")

        first.release()
        XCTAssertTrue(second.acquire(), "second acquires after first releases")
        second.release()
    }

    func testThirdControllerAlsoBlockedThenChainHandoff() {
        let a = SingleInstanceController()
        XCTAssertTrue(a.acquire())

        let b = SingleInstanceController()
        let cc = SingleInstanceController()
        XCTAssertFalse(b.acquire())
        XCTAssertFalse(cc.acquire())

        a.release()
        let bWon = b.acquire()
        XCTAssertTrue(bWon, "b should acquire the freed lock")
        XCTAssertFalse(cc.acquire(), "lock is still exclusively held by b")

        b.release()
        XCTAssertTrue(cc.acquire(), "cc acquires after b releases")
        cc.release()
    }

    func testConformsToSingleInstanceGuarding() {
        let guard_: SingleInstanceGuarding = SingleInstanceController()
        XCTAssertTrue(guard_.acquire())
        guard_.release()
        let other: SingleInstanceGuarding = SingleInstanceController()
        XCTAssertTrue(other.acquire())
        other.release()
    }

    private func lockContents() -> String? {
        try? String(contentsOfFile: lockPath(), encoding: .utf8)
    }

    func testAcquireWritesHolderPID() {
        let c = SingleInstanceController()
        defer { c.release() }
        XCTAssertTrue(c.acquire())
        XCTAssertEqual(lockContents(), "\(getpid())\n")
    }

    func testSecondControllerKeepsFirstPID() {
        let first = SingleInstanceController()
        defer { first.release() }
        XCTAssertTrue(first.acquire())

        let second = SingleInstanceController()
        XCTAssertFalse(second.acquire())
        XCTAssertEqual(lockContents(), "\(getpid())\n", "a losing launch must not erase the PID")
    }

    func testReleaseEmptiesFileAndAllowsReacquire() {
        let c = SingleInstanceController()
        XCTAssertTrue(c.acquire())
        c.release()
        XCTAssertEqual(lockContents(), "", "release() must empty the lock file")

        let next = SingleInstanceController()
        defer { next.release() }
        XCTAssertTrue(next.acquire())
        XCTAssertEqual(lockContents(), "\(getpid())\n")
    }

    func testOpenFailureFailsOpen() throws {
        try XCTSkipIf(geteuid() == 0, "root ignores directory permissions")
        let dir = sandbox.path("readonly-home")
        try FileManager.default.createDirectory(atPath: dir, withIntermediateDirectories: true)
        XCTAssertEqual(chmod(dir, 0o500), 0)
        defer { _ = chmod(dir, 0o700) }
        setenv("SIGMASHAKE_HOME", dir, 1)

        let c = SingleInstanceController()
        defer { c.release() }
        XCTAssertTrue(c.acquire(), "open() failure must fail open")
        XCTAssertFalse(FileManager.default.fileExists(atPath: (dir as NSString).appendingPathComponent("desktop-mac.lock")))
    }

    func testStaleNonNumericContentDoesNotBlockAcquire() throws {
        try "not-a-pid\n".write(toFile: lockPath(), atomically: true, encoding: .utf8)
        let c = SingleInstanceController()
        defer { c.release() }
        XCTAssertTrue(c.acquire())
        XCTAssertEqual(lockContents(), "\(getpid())\n", "stale content must be replaced")
    }
}
