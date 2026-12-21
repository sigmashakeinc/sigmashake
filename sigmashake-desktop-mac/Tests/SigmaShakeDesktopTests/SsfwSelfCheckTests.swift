import Foundation
import SsfwContract
import XCTest

@testable import SigmaShakeDesktop

final class SsfwSelfCheckTests: XCTestCase {
    private func parse(_ line: String) throws -> [String: Any] {
        try XCTUnwrap(try JSONSerialization.jsonObject(with: Data(line.utf8)) as? [String: Any], line)
    }

    func testTheFlagIsRecognisedAfterTheProgramName() {
        XCTAssertTrue(SsfwSelfCheck.requested(["/x/SigmaShakeDesktop", "--ssfw-selfcheck"]))
        XCTAssertTrue(SsfwSelfCheck.requested(["/x/SigmaShakeDesktop", "--other", "--ssfw-selfcheck"]))
    }

    func testTheFlagIsNotTheProgramNameAndNotAnotherFlag() {
        XCTAssertFalse(SsfwSelfCheck.requested(["--ssfw-selfcheck"]), "argv[0] is the program")
        XCTAssertFalse(SsfwSelfCheck.requested(["/x/SigmaShakeDesktop"]))
        XCTAssertFalse(SsfwSelfCheck.requested(["/x/SigmaShakeDesktop", "--ssfw-selfcheck=1"]))
        XCTAssertFalse(SsfwSelfCheck.requested(["/x/SigmaShakeDesktop", "--unregister-login-item"]))
    }

    func testRunReturnsTheBareResultAndExitCodeZero() async throws {
        let outcome = await SsfwSelfCheck.run(hostVersion: "9.8.7")
        let line = try XCTUnwrap(outcome.line)
        XCTAssertEqual(outcome.exitCode, 0, line)
        XCTAssertFalse(line.contains("\n"), "one line")
        let result = try parse(line)
        XCTAssertEqual(result["ok"] as? Bool, true)
        XCTAssertEqual(result["lang"] as? String, "swift")
        XCTAssertEqual(result["os"] as? String, "mac")
        XCTAssertEqual(result["lane"] as? String, "dev")
        XCTAssertEqual(result["hostVersion"] as? String, "9.8.7")
        XCTAssertEqual(result["contractDigest"] as? String, ssfwContractDigest)
        XCTAssertEqual(result["generatorVersion"] as? String, ssfwGeneratorVersion)
        XCTAssertNil(result["v"], "the line is the bare result, not the reply envelope")
        XCTAssertNil(result["result"])
    }

    func testTheResultCountsEveryVectorAndMethod() async throws {
        let outcome = await SsfwSelfCheck.run()
        let result = try parse(try XCTUnwrap(outcome.line))
        let vectors = try XCTUnwrap(result["vectors"] as? [String: Any])
        XCTAssertEqual(vectors["failed"] as? Int, 0)
        XCTAssertEqual(vectors["canaryRejected"] as? Bool, true)
        XCTAssertGreaterThan(vectors["total"] as? Int ?? 0, 0)
        XCTAssertEqual(vectors["passed"] as? Int, vectors["total"] as? Int)
        let acl = try XCTUnwrap(result["acl"] as? [String: Any])
        XCTAssertEqual(acl["failed"] as? Int, 0)
        XCTAssertGreaterThan(acl["total"] as? Int ?? 0, 0)
        let methods = try XCTUnwrap(result["methods"] as? [String: Any])
        XCTAssertEqual(methods["total"] as? Int, SSFWMethod.allCases.count)
        XCTAssertEqual(methods["total"] as? Int, 38)
        XCTAssertEqual(
            (methods["supported"] as? Int ?? 0) + (methods["unsupported"] as? Int ?? 0), SSFWMethod.allCases.count)
        XCTAssertEqual((result["failures"] as? [Any])?.count, 0)
    }

    func testTheBridgeMethodsAndTheEventAreInTheContract() {
        XCTAssertNotNil(SSFWMethod.ssfwNamed("getHostLane"))
        XCTAssertNotNil(SSFWMethod.ssfwNamed("getStoreState"))
        XCTAssertNotNil(SSFWEvent.ssfwNamed("storeStateChanged"))
        XCTAssertEqual(SSFWMethod.allCases.count, 38)
        XCTAssertEqual(SSFWEvent.allCases.count, 7)
    }

    func testTheSelfCheckRunsOnTheDevLaneOfTheMacOs() {
        XCTAssertEqual(SsfwSelfCheck.context.lane, .dev)
        XCTAssertEqual(SsfwSelfCheck.context.os, .mac)
        XCTAssertEqual(SsfwSelfCheck.context.livePort, 1, "the main window origin kind needs the live port")
    }

    func testRunBlockingReturnsExitCodeZero() {
        XCTAssertEqual(SsfwSelfCheck.runBlocking(hostVersion: "1.0.0"), 0)
    }

    private func executableURL() -> URL {
        Bundle(for: Self.self).bundleURL.deletingLastPathComponent().appendingPathComponent("SigmaShakeDesktop")
    }

    private func runExecutable(_ arguments: [String]) throws -> (status: Int32, stdout: String, stderr: String) {
        let process = Process()
        process.executableURL = executableURL()
        process.arguments = arguments
        let scratch = NSTemporaryDirectory() + "ssfw-selfcheck-\(UUID().uuidString)"
        try FileManager.default.createDirectory(atPath: scratch, withIntermediateDirectories: true)
        process.environment = ["HOME": scratch, "PATH": "/usr/bin:/bin"]
        let out = Pipe()
        let err = Pipe()
        process.standardOutput = out
        process.standardError = err
        try process.run()
        process.waitUntilExit()
        let stdout = String(decoding: out.fileHandleForReading.readDataToEndOfFile(), as: UTF8.self)
        let stderr = String(decoding: err.fileHandleForReading.readDataToEndOfFile(), as: UTF8.self)
        return (process.terminationStatus, stdout, stderr)
    }

    func testTheExecutablePrintsOneResultLineAndExitsZero() throws {
        try XCTSkipUnless(
            FileManager.default.isExecutableFile(atPath: executableURL().path),
            "the SigmaShakeDesktop executable is not next to the test bundle")
        let run = try runExecutable(["--ssfw-selfcheck"])
        XCTAssertEqual(run.status, 0, "stderr: \(run.stderr)")
        let lines = run.stdout.split(separator: "\n", omittingEmptySubsequences: true)
        XCTAssertEqual(lines.count, 1, "stdout: \(run.stdout)")
        let result = try parse(String(lines.first ?? ""))
        XCTAssertEqual(result["ok"] as? Bool, true)
        XCTAssertEqual(result["os"] as? String, "mac")
        XCTAssertEqual(result["lane"] as? String, "dev")
        XCTAssertEqual(result["contractDigest"] as? String, ssfwContractDigest)
    }
}
