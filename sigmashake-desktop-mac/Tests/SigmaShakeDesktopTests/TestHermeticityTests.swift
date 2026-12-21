import Foundation
import XCTest

@testable import SigmaShakeDesktop

final class TestHermeticityTests: XCTestCase {

    private var realSigmashakeHome: String {
        (HermeticProcessEnv.realHome as NSString).appendingPathComponent(".sigmashake")
    }

    func testSandboxTeardownRestoresHermeticBaselineNotRealEnvironment() throws {
        let sandbox = try Sandbox()
        XCTAssertEqual(Paths.sigmashakeHome(), sandbox.home, "inside the sandbox: its own home")
        sandbox.tearDown()

        XCTAssertEqual(Paths.sigmashakeHome(), HermeticProcessEnv.home)
        XCTAssertEqual(Paths.homeDir(), HermeticProcessEnv.home)
        XCTAssertNotEqual(Paths.sigmashakeHome(), realSigmashakeHome)
        XCTAssertNotEqual(Paths.homeDir(), HermeticProcessEnv.realHome)
        XCTAssertNil(Paths.env("SSG_BIN"), "a late task must not see a real $SSG_BIN")
        XCTAssertNil(Paths.env("MAS_BUILD"))
    }

    func testLogPathAfterSandboxTeardownIsNotTheProductionLog() throws {
        let sandbox = try Sandbox()
        sandbox.tearDown()
        let logPath = Log.todayLogPath()
        XCTAssertFalse(
            logPath.hasPrefix(realSigmashakeHome + "/"),
            "late Log.line writes must not reach the live log: \(logPath)")
        XCTAssertTrue(logPath.hasPrefix(HermeticProcessEnv.home + "/"))
    }

    func testPathHasNoRealSsgAndResolveFindsNone() throws {
        let sandbox = try Sandbox()
        defer { sandbox.tearDown() }
        let dirs = (Paths.env("PATH") ?? "").split(separator: ":").map(String.init)
        for dir in dirs {
            XCTAssertFalse(
                FileManager.default.isExecutableFile(
                    atPath: (dir as NSString).appendingPathComponent("ssg")),
                "PATH entry \(dir) holds a real ssg")
        }
        XCTAssertFalse(SsgPath.isMAS)
        XCTAssertNil(
            SsgPath.resolve(),
            "with no FakeSsg installed, no real ssg may resolve in a test")
    }

    func testScrubbedPathDropsOnlyDirectoriesWithSsg() throws {
        let sandbox = try Sandbox()
        defer { sandbox.tearDown() }
        let withSsg = sandbox.path("with-ssg")
        let without = sandbox.path("without-ssg")
        try FileManager.default.createDirectory(atPath: without, withIntermediateDirectories: true)
        let ssg = sandbox.write("with-ssg/ssg", "#!/bin/sh\n")
        try FileManager.default.setAttributes([.posixPermissions: 0o755], ofItemAtPath: ssg)

        XCTAssertEqual(
            HermeticProcessEnv.scrubbedPath("\(withSsg):\(without):/usr/bin"),
            "\(without):/usr/bin")
        XCTAssertEqual(HermeticProcessEnv.scrubbedPath(""), "")
    }
}
