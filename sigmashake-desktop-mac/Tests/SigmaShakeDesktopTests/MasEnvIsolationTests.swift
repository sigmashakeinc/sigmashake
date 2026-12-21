import Foundation
import XCTest

@testable import SigmaShakeDesktop

final class MasEnvIsolationTests: SSDTestCase {
    private let overrideNames = [
        "SSG_BIN", "SSD_RESOURCES", "SSG_ALLOW_DOWNGRADE", "SSG_ALLOW_READONLY_VOLUME",
        "SSG_OTEL_ENDPOINT", "SIGMASHAKE_DESKTOP_TRANSPARENT",
        "SIGMASHAKE_DESKTOP_OPACITY", "SSG_WORKSPACE_NS", "SSG_PROJECT_CWD", "SSG_DAEMON_SOCKET",
        "SSG_DAEMON_PID",
    ]
    private let extraNames = ["SSG_FOO", "LC_ALL", "SIGMASHAKE_DIR"]

    override func tearDown() {
        for k in overrideNames + extraNames + ["MAS_BUILD"] { unsetenv(k) }
        super.tearDown()
    }

    private func enterMAS() {
        setenv("MAS_BUILD", "1", 1)
        XCTAssertTrue(SsgPath.isMAS)
        #if DEBUG
            Paths.testAllowedNames = []
            Paths.testAllowedPrefixes = []
        #endif
    }

    private func makeExecutable(_ name: String) -> String {
        let path = sandbox.write("bin/\(name)", "#!/bin/sh\necho other\n")
        try? FileManager.default.setAttributes([.posixPermissions: 0o755], ofItemAtPath: path)
        return path
    }

    func testMasIgnoresEveryDeveloperOverride() {
        enterMAS()
        for k in overrideNames { setenv(k, "1", 1) }
        for k in overrideNames {
            XCTAssertNil(Paths.env(k), "\(k) must be ignored under MAS")
            XCTAssertNil(Paths.envExact(k), "\(k) must be ignored under MAS (exact read)")
            XCTAssertFalse(Paths.gatedEnvironment().keys.contains(k), "\(k) must not be in the gated env")
        }
        XCTAssertNotNil(Paths.env("HOME"))
    }

    func testMasIgnoresSigmashakeHomeAndPassesTheAppComputedHomeToTheChild() {
        enterMAS()
        setenv("SIGMASHAKE_HOME", "/elsewhere/state", 1)
        XCTAssertNil(Paths.env("SIGMASHAKE_HOME"))
        let expected = (sandbox.home as NSString).appendingPathComponent(".sigmashake")
        XCTAssertEqual(Paths.sigmashakeHome(), expected)
        let e = SsgPath.env()
        XCTAssertEqual(e["SIGMASHAKE_HOME"], expected, "the child gets the app-computed home")
        XCTAssertNotEqual(e["SIGMASHAKE_HOME"], "/elsewhere/state")
        let e2 = SsgPath.env(parent: ["HOME": sandbox.home, "SIGMASHAKE_HOME": "/elsewhere/state"])
        XCTAssertEqual(e2["SIGMASHAKE_HOME"], expected)
    }

    func testDeveloperIdHonorsSigmashakeHome() {
        XCTAssertFalse(SsgPath.isMAS)
        setenv("SIGMASHAKE_HOME", "/elsewhere/state", 1)
        XCTAssertEqual(Paths.sigmashakeHome(), "/elsewhere/state")
    }

    func testDeveloperIdHonorsEveryOverride() {
        XCTAssertFalse(SsgPath.isMAS)
        for k in overrideNames { setenv(k, "1", 1) }
        for k in overrideNames {
            XCTAssertEqual(Paths.env(k), "1", "\(k) must still work off MAS")
        }
    }

    func testMasIgnoresInjectedSsgBin() {
        enterMAS()
        let other = makeExecutable("other-ssg")
        setenv("SSG_BIN", other, 1)
        XCTAssertNotEqual(SsgPath.resolve(), other, "an injected SSG_BIN must not pick the executable")
    }

    func testDeveloperIdHonorsInjectedSsgBin() {
        XCTAssertFalse(SsgPath.isMAS)
        let other = makeExecutable("other-ssg")
        setenv("SSG_BIN", other, 1)
        XCTAssertEqual(SsgPath.resolve(), other)
    }

    func testMasIgnoresInjectedSsdResources() {
        enterMAS()
        let dir = sandbox.path("res")
        try? FileManager.default.createDirectory(atPath: dir, withIntermediateDirectories: true)
        setenv("SSD_RESOURCES", dir, 1)
        XCTAssertNotEqual(
            Resources.viewsRoot().path, (dir as NSString).appendingPathComponent("views"),
            "an injected SSD_RESOURCES must not pick the web view directory")
    }

    func testDeveloperIdHonorsInjectedSsdResources() {
        XCTAssertFalse(SsgPath.isMAS)
        let dir = sandbox.path("res")
        setenv("SSD_RESOURCES", dir, 1)
        XCTAssertEqual(Resources.viewsRoot().path, (dir as NSString).appendingPathComponent("views"))
    }

    func testMasIgnoresDowngradeOverride() {
        enterMAS()
        setenv("SSG_ALLOW_DOWNGRADE", "1", 1)
        XCTAssertFalse(DowngradePolicy.overrideEnabled())
        XCTAssertTrue(DowngradePolicy.overrideEnabled(["SSG_ALLOW_DOWNGRADE": "1"]))
    }

    func testDeveloperIdHonorsDowngradeOverride() {
        setenv("SSG_ALLOW_DOWNGRADE", "1", 1)
        XCTAssertTrue(DowngradePolicy.overrideEnabled())
    }

    func testMasChildEnvDropsAnArbitraryParentVariable() {
        enterMAS()
        let parent = [
            "HOME": "/c/home", "SIGMASHAKE_HOME": "/parent/override", "TMPDIR": "/c/tmp/",
            "LANG": "en_US.UTF-8", "LC_ALL": "C", "PATH": "/opt/evil/bin:/usr/bin",
            "SSG_FOO": "bar", "SSG_BIN": "/x/ssg", "SSG_ALLOW_DOWNGRADE": "1",
            "SIGMASHAKE_DIR": "/x", "DYLD_INSERT_LIBRARIES": "/x/evil.dylib",
        ]
        let e = SsgPath.env(parent: parent)
        XCTAssertNil(e["SSG_FOO"])
        XCTAssertNil(e["SSG_BIN"])
        XCTAssertNil(e["SSG_ALLOW_DOWNGRADE"])
        XCTAssertNil(e["SIGMASHAKE_DIR"])
        XCTAssertNil(e["DYLD_INSERT_LIBRARIES"])
        XCTAssertEqual(e["HOME"], "/c/home")
        XCTAssertEqual(e["SIGMASHAKE_HOME"], Paths.sigmashakeHome(), "app-set, never the parent value")
        XCTAssertNotEqual(e["SIGMASHAKE_HOME"], "/parent/override")
        XCTAssertEqual(e["TMPDIR"], "/c/tmp/")
        XCTAssertEqual(e["LANG"], "en_US.UTF-8")
        XCTAssertEqual(e["LC_ALL"], "C")
        XCTAssertEqual(e["PATH"], SsgPath.masChildPath, "PATH is a fixed minimal value")
        XCTAssertEqual(e["SSG_MAS"], "1")
        XCTAssertEqual(e["SSG_DESKTOP"], "1")
        XCTAssertEqual(e["SSG_DESKTOP_VARIANT"], "swift")
        XCTAssertEqual(e["SSG_NO_BROWSER"], "1")
        XCTAssertEqual(e["SSG_SERVE_PID"], String(ProcessInfo.processInfo.processIdentifier))
        let allowed: Set<String> = [
            "HOME", "SIGMASHAKE_HOME", "TMPDIR", "LANG", "LC_ALL", "PATH", "SSG_MAS", "SSG_DESKTOP",
            "SSG_DESKTOP_VARIANT", "SSG_NO_BROWSER", "SSG_SERVE_PID",
        ]
        XCTAssertEqual(Set(e.keys), allowed)
    }

    func testMasChildEnvFromTheRealProcessEnvironmentHasNoSsgFoo() {
        enterMAS()
        setenv("SSG_FOO", "bar", 1)
        setenv("LC_ALL", "C", 1)
        let e = SsgPath.env()
        XCTAssertNil(e["SSG_FOO"], "an arbitrary SSG_FOO of the parent must not reach the child")
        XCTAssertEqual(e["LC_ALL"], "C")
        XCTAssertEqual(e["SSG_MAS"], "1")
        XCTAssertEqual(e["PATH"], SsgPath.masChildPath)
    }

    func testDeveloperIdChildEnvStillInheritsTheParent() {
        XCTAssertFalse(SsgPath.isMAS)
        setenv("SSG_FOO", "bar", 1)
        let e = SsgPath.env()
        XCTAssertEqual(e["SSG_FOO"], "bar")
        XCTAssertNil(e["SSG_MAS"])
        XCTAssertEqual(e["SSG_DESKTOP"], "1")
    }
}
