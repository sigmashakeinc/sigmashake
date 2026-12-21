import Foundation
import XCTest

@testable import SigmaShakeDesktop

final class PathsAndSsgPathTests: SSDTestCase {

    private func restoreLater(_ key: String) {
        let saved = ProcessInfo.processInfo.environment[key]
        addTeardownBlock {
            if let saved { setenv(key, saved, 1) } else { unsetenv(key) }
        }
    }

    func testEnvReturnsTrimmedValue() {
        restoreLater("SSD_TEST_TRIM")
        setenv("SSD_TEST_TRIM", "  hello  ", 1)
        XCTAssertEqual(Paths.env("SSD_TEST_TRIM"), "hello")
    }

    func testEnvTrimsNewlinesAndTabs() {
        restoreLater("SSD_TEST_TRIM")
        setenv("SSD_TEST_TRIM", "\t value \n", 1)
        XCTAssertEqual(Paths.env("SSD_TEST_TRIM"), "value")
    }

    func testEnvEmptyStringIsNil() {
        restoreLater("SSD_TEST_TRIM")
        setenv("SSD_TEST_TRIM", "", 1)
        XCTAssertNil(Paths.env("SSD_TEST_TRIM"))
    }

    func testEnvWhitespaceOnlyIsNil() {
        restoreLater("SSD_TEST_TRIM")
        setenv("SSD_TEST_TRIM", "   \t\n  ", 1)
        XCTAssertNil(Paths.env("SSD_TEST_TRIM"))
    }

    func testEnvMissingIsNil() {
        unsetenv("SSD_TEST_DEFINITELY_MISSING_KEY_XYZ")
        XCTAssertNil(Paths.env("SSD_TEST_DEFINITELY_MISSING_KEY_XYZ"))
    }

    func testEnvPreservesInteriorWhitespace() {
        restoreLater("SSD_TEST_TRIM")
        setenv("SSD_TEST_TRIM", "  a b c  ", 1)
        XCTAssertEqual(Paths.env("SSD_TEST_TRIM"), "a b c")
    }

    func testSigmashakeHomeResolvesToSandboxHome() {
        XCTAssertEqual(Paths.sigmashakeHome(), sandbox.home)
    }

    func testSigmashakeHomeURLMatchesHome() {
        let url = Paths.sigmashakeHomeURL()
        XCTAssertEqual(url.path, sandbox.home)
        XCTAssertTrue(url.isFileURL)
    }

    func testSigmashakeHomeFallsBackToSigmashakeDir() {
        let legacy = sandbox.path("legacy-home")
        restoreLater("SIGMASHAKE_HOME")
        restoreLater("SIGMASHAKE_DIR")
        unsetenv("SIGMASHAKE_HOME")
        setenv("SIGMASHAKE_DIR", legacy, 1)
        XCTAssertEqual(Paths.sigmashakeHome(), legacy)
    }

    func testSigmashakeHomePrefersHomeOverDir() {
        let primary = sandbox.path("primary-home")
        let legacy = sandbox.path("legacy-home")
        restoreLater("SIGMASHAKE_HOME")
        restoreLater("SIGMASHAKE_DIR")
        setenv("SIGMASHAKE_HOME", primary, 1)
        setenv("SIGMASHAKE_DIR", legacy, 1)
        XCTAssertEqual(Paths.sigmashakeHome(), primary)
    }

    func testSigmashakeHomeDefaultBranchAppendsDotSigmashake() {
        restoreLater("SIGMASHAKE_HOME")
        restoreLater("SIGMASHAKE_DIR")
        restoreLater("HOME")
        let fakeHome = sandbox.path("fake-user-home")
        unsetenv("SIGMASHAKE_HOME")
        unsetenv("SIGMASHAKE_DIR")
        setenv("HOME", fakeHome, 1)
        let expected = (fakeHome as NSString).appendingPathComponent(".sigmashake")
        XCTAssertEqual(Paths.sigmashakeHome(), expected)
    }

    func testSigmashakeHomeTreatsWhitespaceOverrideAsAbsent() {
        restoreLater("SIGMASHAKE_HOME")
        restoreLater("SIGMASHAKE_DIR")
        restoreLater("HOME")
        let fakeHome = sandbox.path("ws-home")
        setenv("SIGMASHAKE_HOME", "   ", 1)
        unsetenv("SIGMASHAKE_DIR")
        setenv("HOME", fakeHome, 1)
        let expected = (fakeHome as NSString).appendingPathComponent(".sigmashake")
        XCTAssertEqual(Paths.sigmashakeHome(), expected)
    }

    func testHomeDirReadsHOME() {
        restoreLater("HOME")
        let fakeHome = sandbox.path("custom-home")
        setenv("HOME", fakeHome, 1)
        XCTAssertEqual(Paths.homeDir(), fakeHome)
    }

    func testHomeDirFallsBackToUserProfile() {
        restoreLater("HOME")
        restoreLater("USERPROFILE")
        let profile = sandbox.path("win-style-home")
        unsetenv("HOME")
        setenv("USERPROFILE", profile, 1)
        XCTAssertEqual(Paths.homeDir(), profile)
    }

    func testHomeDirFallsBackToNSHomeDirectoryWhenAllUnset() {
        restoreLater("HOME")
        restoreLater("USERPROFILE")
        unsetenv("HOME")
        unsetenv("USERPROFILE")
        let dir = Paths.homeDir()
        XCTAssertFalse(dir.isEmpty)
        XCTAssertEqual(dir, NSHomeDirectory())
    }

    func testIsMASFalseByDefault() {
        XCTAssertFalse(SsgPath.isMAS)
    }

    func testIsMASTrueWhenSetToOne() {
        restoreLater("MAS_BUILD")
        setenv("MAS_BUILD", "1", 1)
        XCTAssertTrue(SsgPath.isMAS)
    }

    func testIsMASFalseForNonOneValue() {
        restoreLater("MAS_BUILD")
        setenv("MAS_BUILD", "0", 1)
        XCTAssertFalse(SsgPath.isMAS)
        setenv("MAS_BUILD", "true", 1)
        XCTAssertFalse(SsgPath.isMAS)
    }

    func testBinName() {
        XCTAssertEqual(SsgPath.binName, "ssg")
    }

    func testResolveReturnsExistingSsgBinOverride() {
        let exe = sandbox.makeFakeExecutable("override/ssg")
        restoreLater("SSG_BIN")
        setenv("SSG_BIN", exe, 1)
        XCTAssertEqual(SsgPath.resolve(), exe)
    }

    func testResolveFallsThroughWhenSsgBinDoesNotExist() {
        let bogus = sandbox.path("nope/ssg-missing")
        restoreLater("SSG_BIN")
        setenv("SSG_BIN", bogus, 1)
        let resolved = SsgPath.resolve()
        XCTAssertNotEqual(resolved, bogus)
    }

    func testResolveTreatsWhitespaceSsgBinAsAbsent() {
        restoreLater("SSG_BIN")
        setenv("SSG_BIN", "   ", 1)
        let resolved = SsgPath.resolve()
        XCTAssertNotEqual(resolved, "   ")
    }

    func testResolveFindsCachedBinUnderSigmashakeHome() {
        let cached = sandbox.makeFakeExecutable("bin/ssg")
        restoreLater("SSG_BIN")
        unsetenv("SSG_BIN")
        restoreLater("MAS_BUILD")
        unsetenv("MAS_BUILD")
        XCTAssertEqual(SsgPath.resolve(), cached)
    }

    func testResolveCachedBinIsAtExpectedPath() {
        let cached = sandbox.makeFakeExecutable("bin/ssg")
        restoreLater("SSG_BIN")
        unsetenv("SSG_BIN")
        let expected =
            ((sandbox.home as NSString)
            .appendingPathComponent("bin") as NSString)
            .appendingPathComponent("ssg")
        XCTAssertEqual(cached, expected)
        XCTAssertEqual(SsgPath.resolve(), expected)
    }

    func testResolveReturnsNilUnderMASWithNoBundledOrOverride() {
        sandbox.makeFakeExecutable("bin/ssg")
        restoreLater("SSG_BIN")
        restoreLater("MAS_BUILD")
        unsetenv("SSG_BIN")
        setenv("MAS_BUILD", "1", 1)
        XCTAssertNil(SsgPath.resolve())
    }

    func testResolveUnderMASIgnoresOverride() {
        let exe = sandbox.makeFakeExecutable("override/ssg")
        restoreLater("SSG_BIN")
        restoreLater("MAS_BUILD")
        setenv("SSG_BIN", exe, 1)
        setenv("MAS_BUILD", "1", 1)
        XCTAssertNotEqual(SsgPath.resolve(), exe)
    }

    func testBundledPathDoesNotCrashAndShapesUnderResources() {
        let bundled = SsgPath.bundledPath()
        if let bundled {
            XCTAssertTrue(bundled.hasSuffix("binaries/ssg"))
        }
    }

    func testEnvCarriesDesktopMarkers() {
        let e = SsgPath.env()
        XCTAssertEqual(e["SSG_DESKTOP"], "1")
        XCTAssertEqual(e["SSG_DESKTOP_VARIANT"], "swift")
        XCTAssertEqual(e["SSG_NO_BROWSER"], "1")
    }

    func testEnvInheritsProcessEnvironment() {
        restoreLater("SSD_ENV_MARKER")
        setenv("SSD_ENV_MARKER", "carried-through", 1)
        let e = SsgPath.env()
        XCTAssertEqual(e["SSD_ENV_MARKER"], "carried-through")
        XCTAssertNotNil(e["PATH"])
    }

    func testViewsRootUsesSsdResources() {
        let root = sandbox.path("res-root")
        restoreLater("SSD_RESOURCES")
        setenv("SSD_RESOURCES", root, 1)
        let expected = (root as NSString).appendingPathComponent("views")
        XCTAssertEqual(Resources.viewsRoot().path, expected)
    }

    func testViewDirResolvesExistingView() throws {
        let root = sandbox.path("res-root")
        sandbox.write("res-root/views/setup/index.html", "<html>setup</html>")
        restoreLater("SSD_RESOURCES")
        setenv("SSD_RESOURCES", root, 1)

        let dir = Resources.viewDir("setup")
        XCTAssertNotNil(dir)
        let expectedDir =
            (((root as NSString)
                .appendingPathComponent("views") as NSString)
                .appendingPathComponent("setup"))
        XCTAssertEqual(dir?.path, expectedDir)
    }

    func testViewHTMLResolvesIndexHTML() throws {
        let root = sandbox.path("res-root")
        sandbox.write("res-root/views/setup/index.html", "<html>setup</html>")
        restoreLater("SSD_RESOURCES")
        setenv("SSD_RESOURCES", root, 1)

        let html = Resources.viewHTML("setup")
        XCTAssertNotNil(html)
        XCTAssertTrue(html?.path.hasSuffix("views/setup/index.html") ?? false)
        XCTAssertTrue(FileManager.default.fileExists(atPath: html!.path))
    }

    func testViewDirReturnsNilForMissingView() {
        let root = sandbox.path("res-root")
        sandbox.write("res-root/views/setup/index.html", "<html>setup</html>")
        restoreLater("SSD_RESOURCES")
        setenv("SSD_RESOURCES", root, 1)

        XCTAssertNil(Resources.viewDir("missing"))
    }

    func testViewHTMLReturnsNilForMissingView() {
        let root = sandbox.path("res-root")
        sandbox.write("res-root/views/setup/index.html", "<html>setup</html>")
        restoreLater("SSD_RESOURCES")
        setenv("SSD_RESOURCES", root, 1)

        XCTAssertNil(Resources.viewHTML("missing"))
    }

    func testViewDirReturnsNilWhenViewsRootMissingEntirely() {
        let root = sandbox.path("empty-res")
        try? FileManager.default.createDirectory(
            atPath: root, withIntermediateDirectories: true)
        restoreLater("SSD_RESOURCES")
        setenv("SSD_RESOURCES", root, 1)
        XCTAssertNil(Resources.viewDir("setup"))
    }

    func testViewsRootDevFallbackWhenNoEnvAndNoBundleViews() {
        restoreLater("SSD_RESOURCES")
        unsetenv("SSD_RESOURCES")
        let root = Resources.viewsRoot()
        XCTAssertEqual(root.lastPathComponent, "views")
    }

    func testViewsRootTreatsWhitespaceSsdResourcesAsAbsent() {
        restoreLater("SSD_RESOURCES")
        setenv("SSD_RESOURCES", "   ", 1)
        let root = Resources.viewsRoot()
        XCTAssertEqual(root.lastPathComponent, "views")
        XCTAssertFalse(root.path.contains("   /views"))
    }
}
