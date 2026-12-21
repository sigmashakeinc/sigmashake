import Darwin
import Foundation
import XCTest

@testable import SigmaShakeDesktop

final class ChildLifetimeTests: XCTestCase {
    private var spawned: [Process] = []
    private var savedLauncher: (([String]) -> SpawnedChild?)!

    override func setUp() {
        super.setUp()
        savedLauncher = ChildLifetime.launcher
    }

    override func tearDown() {
        ChildLifetime.launcher = savedLauncher
        for process in spawned where process.isRunning { process.terminate() }
        spawned.removeAll()
        super.tearDown()
    }

    private func spawn(sleeping seconds: String) throws -> Process {
        let process = Process()
        process.executableURL = URL(fileURLWithPath: "/bin/sleep")
        process.arguments = [seconds]
        try process.run()
        spawned.append(process)
        return process
    }

    private func child(_ process: Process) throws -> ChildLifetime.Child {
        let start = try XCTUnwrap(ChildLifetime.startTime(of: process.processIdentifier))
        return ChildLifetime.Child(pid: process.processIdentifier, startSec: start)
    }

    private func waitUntil(timeout: TimeInterval = 4, _ condition: () -> Bool) -> Bool {
        let deadline = Date().addingTimeInterval(timeout)
        while Date() < deadline {
            if condition() { return true }
            usleep(10_000)
        }
        return condition()
    }

    func testTheArgumentsRoundTrip() throws {
        let children = [ChildLifetime.Child(pid: 4242, startSec: 1_800_000_000), ChildLifetime.Child(pid: 77, startSec: 5)]
        let arguments = ChildLifetime.arguments(owner: 99, children: children)
        XCTAssertEqual(arguments, ["--child-watchdog", "99", "4242:1800000000", "77:5"])
        let parsed = try XCTUnwrap(ChildLifetime.parse(["/x/app"] + arguments))
        XCTAssertEqual(parsed.owner, 99)
        XCTAssertEqual(parsed.children, children)
    }

    func testTheFlagIsRecognisedOnlyAsTheFirstArgument() {
        XCTAssertTrue(ChildLifetime.requested(["/x/app", "--child-watchdog", "1"]))
        XCTAssertFalse(ChildLifetime.requested(["/x/app", "--version", "--child-watchdog"]))
        XCTAssertFalse(ChildLifetime.requested(["--child-watchdog"]))
        XCTAssertFalse(ChildLifetime.requested([]))
    }

    func testAnInvalidCommandLineIsRefused() {
        let bad: [[String]] = [
            ["/x/app", "--child-watchdog"],
            ["/x/app", "--child-watchdog", "99"],
            ["/x/app", "--child-watchdog", "x", "5:5"],
            ["/x/app", "--child-watchdog", "1", "5:5"],
            ["/x/app", "--child-watchdog", "0", "5:5"],
            ["/x/app", "--child-watchdog", "-5", "5:5"],
            ["/x/app", "--child-watchdog", "99", "5"],
            ["/x/app", "--child-watchdog", "99", "5:"],
            ["/x/app", "--child-watchdog", "99", "5:5:5"],
            ["/x/app", "--child-watchdog", "99", "0:5"],
            ["/x/app", "--child-watchdog", "99", "-1:5"],
            ["/x/app", "--child-watchdog", "99", "1:5"],
            ["/x/app", "--child-watchdog", "99", "5:0"],
            ["/x/app", "--child-watchdog", "99", "5:x"],
            ["/x/app", "--version"],
        ]
        for line in bad { XCTAssertNil(ChildLifetime.parse(line), line.joined(separator: " ")) }
    }

    func testEveryLaneBindsUnlessTheDeveloperIdUserKeepsSessions() {
        XCTAssertTrue(ChildLifetime.shouldBind(isMAS: true, keepSessions: false), "App Review 2.4.5(iii)")
        XCTAssertTrue(ChildLifetime.shouldBind(isMAS: true, keepSessions: true), "MAS ignores the setting")
        XCTAssertTrue(ChildLifetime.shouldBind(isMAS: false, keepSessions: false), "bind by default (2026-10-27)")
        XCTAssertFalse(ChildLifetime.shouldBind(isMAS: false, keepSessions: true), "opt-in keep")
    }

    func testTheDirectLaneWithKeptSessionsStartsNoWatchdog() {
        var launched = 0
        ChildLifetime.launcher = { _ in launched += 1; return nil }
        XCTAssertNil(ChildLifetime.bindIfRequired(isMAS: false, keepSessions: true, pids: [getpid()]))
        XCTAssertEqual(launched, 0)
    }

    func testTheDirectLaneStartsTheWatchdogByDefault() {
        var launched = 0
        ChildLifetime.launcher = { _ in launched += 1; return nil }
        ChildLifetime.bindIfRequired(isMAS: false, keepSessions: false, pids: [getpid()])
        XCTAssertEqual(launched, 1)
    }

    func testTheStoreLaneStartsTheWatchdogWithTheOwnerAndTheChildren() throws {
        let process = try spawn(sleeping: "30")
        var seen: [String] = []
        ChildLifetime.launcher = { arguments in seen = arguments; return nil }
        _ = ChildLifetime.bindIfRequired(isMAS: true, owner: 4321, pids: [process.processIdentifier, 999_999_999])
        let parsed = try XCTUnwrap(ChildLifetime.parse(["/x/app"] + seen))
        XCTAssertEqual(parsed.owner, 4321)
        XCTAssertEqual(parsed.children.map(\.pid), [process.processIdentifier], "a pid with no process is not guarded")
    }

    func testTheStoreLaneStartsNothingWhenNoChildRuns() {
        var launched = 0
        ChildLifetime.launcher = { _ in launched += 1; return nil }
        XCTAssertNil(ChildLifetime.bindIfRequired(isMAS: true, pids: []))
        XCTAssertNil(ChildLifetime.bindIfRequired(isMAS: true, pids: [999_999_999]))
        XCTAssertEqual(launched, 0)
    }

    func testTheDefaultLauncherDoesNothingInsideTheTestHost() {
        XCTAssertNil(ChildLifetime.launcher(["--child-watchdog", "99", "5:5"]), "the test host must not start itself")
    }

    func testStartRunsAProcessWithNoOutputAndReportsAFailureAsNil() throws {
        let process = try XCTUnwrap(ChildLifetime.start(executable: URL(fileURLWithPath: "/bin/sleep"), arguments: ["30"]))
        defer { process.terminate() }
        XCTAssertTrue(process.isRunning)
        XCTAssertNil(ChildLifetime.start(executable: URL(fileURLWithPath: "/nonexistent/watchdog"), arguments: []))
    }

    func testTheStartTimeNamesTheProcess() throws {
        let process = try spawn(sleeping: "30")
        let start = try XCTUnwrap(ChildLifetime.startTime(of: process.processIdentifier))
        XCTAssertLessThanOrEqual(abs(Double(start) - Date().timeIntervalSince1970), 120)
        XCTAssertNil(ChildLifetime.startTime(of: 0))
        XCTAssertNil(ChildLifetime.startTime(of: -5))
        XCTAssertNil(ChildLifetime.startTime(of: 999_999_999))
        XCTAssertTrue(ChildLifetime.isSame(ChildLifetime.Child(pid: process.processIdentifier, startSec: start)))
        XCTAssertFalse(
            ChildLifetime.isSame(ChildLifetime.Child(pid: process.processIdentifier, startSec: start + 1000)),
            "a reused pid has another start time")
    }

    func testTheWaitSeesTheOwnerExit() throws {
        let owner = try spawn(sleeping: "0.3")
        let guarded = try spawn(sleeping: "30")
        let outcome = ChildLifetime.wait(
            owner: owner.processIdentifier, children: [try child(guarded)], timeout: 4)
        XCTAssertEqual(outcome, .ownerExited)
    }

    func testTheWaitSeesEveryChildExit() throws {
        let owner = try spawn(sleeping: "30")
        let first = try spawn(sleeping: "0.2")
        let second = try spawn(sleeping: "0.3")
        let outcome = ChildLifetime.wait(
            owner: owner.processIdentifier, children: [try child(first), try child(second)], timeout: 4)
        XCTAssertEqual(outcome, .childrenGone)
    }

    func testTheWaitTimesOutWhileEveryoneRuns() throws {
        let owner = try spawn(sleeping: "30")
        let guarded = try spawn(sleeping: "30")
        XCTAssertNil(ChildLifetime.wait(owner: owner.processIdentifier, children: [try child(guarded)], timeout: 0.2))
    }

    func testAnOwnerThatIsGoneCountsAsExited() throws {
        let guarded = try spawn(sleeping: "30")
        XCTAssertEqual(
            ChildLifetime.wait(owner: 999_999_999, children: [try child(guarded)], timeout: 2), .ownerExited)
    }

    func testAChildWithAnotherStartTimeIsNotOurs() throws {
        let owner = try spawn(sleeping: "30")
        let stranger = try spawn(sleeping: "30")
        let wrong = ChildLifetime.Child(pid: stranger.processIdentifier, startSec: 1)
        XCTAssertEqual(
            ChildLifetime.wait(owner: owner.processIdentifier, children: [wrong], timeout: 2), .childrenGone)
    }

    func testTerminateSendsTermThenKillToAChildThatStays() {
        var sent: [(Int32, Int32)] = []
        let guarded = ChildLifetime.Child(pid: 4242, startSec: 5)
        ChildLifetime.terminate(
            [guarded], grace: 0.1,
            send: { sent.append(($0, $1)) },
            isAlive: { _ in true })
        XCTAssertEqual(sent.map(\.1), [SIGTERM, SIGKILL])
        XCTAssertEqual(Set(sent.map(\.0)), [4242])
    }

    func testTerminateSkipsTheKillWhenTheChildExitsAfterTerm() {
        var sent: [Int32] = []
        var alive = true
        let guarded = ChildLifetime.Child(pid: 4242, startSec: 5)
        ChildLifetime.terminate(
            [guarded], grace: 2,
            send: { _, signal in
                sent.append(signal)
                alive = false
            },
            isAlive: { _ in alive })
        XCTAssertEqual(sent, [SIGTERM])
    }

    func testTerminateSignalsNothingWhenThePidIsNotOurChild() {
        var sent = 0
        ChildLifetime.terminate(
            [ChildLifetime.Child(pid: 4242, startSec: 5)], grace: 0.1, send: { _, _ in sent += 1 }, isAlive: { _ in false })
        XCTAssertEqual(sent, 0)
    }

    func testTheDefaultSignalSeamEndsARealChildAndLeavesAStrangerAlone() throws {
        let guarded = try spawn(sleeping: "30")
        let stranger = try spawn(sleeping: "30")
        let wrong = ChildLifetime.Child(pid: stranger.processIdentifier, startSec: 1)
        ChildLifetime.terminate([try child(guarded), wrong], grace: 3)
        XCTAssertTrue(waitUntil { !guarded.isRunning }, "the guarded child ended")
        XCTAssertTrue(stranger.isRunning, "a pid with another start time is not signalled")
    }

    func testTheWatchdogEndsTheChildWhenTheOwnerExits() throws {
        let owner = try spawn(sleeping: "0.3")
        let guarded = try spawn(sleeping: "30")
        let code = ChildLifetime.runWatchdog(
            owner: owner.processIdentifier, children: [try child(guarded)], grace: 3, timeout: 6)
        XCTAssertEqual(code, 0)
        XCTAssertTrue(waitUntil { !guarded.isRunning }, "the child must not outlive the owner")
    }

    func testTheWatchdogLeavesTheChildAloneWhileTheOwnerRuns() throws {
        let owner = try spawn(sleeping: "30")
        let guarded = try spawn(sleeping: "30")
        let code = ChildLifetime.runWatchdog(
            owner: owner.processIdentifier, children: [try child(guarded)], grace: 1, timeout: 0.3)
        XCTAssertEqual(code, 2, "the wait ended with no event")
        XCTAssertTrue(guarded.isRunning)
    }

    func testTheWatchdogExitsWhenTheChildrenAreGone() throws {
        let owner = try spawn(sleeping: "30")
        let guarded = try spawn(sleeping: "0.2")
        let code = ChildLifetime.runWatchdog(
            owner: owner.processIdentifier, children: [try child(guarded)], grace: 1, timeout: 6)
        XCTAssertEqual(code, 0)
        XCTAssertTrue(owner.isRunning, "the owner is not touched")
    }
}
