import Foundation
import XCTest

@testable import SigmaShakeDesktop

@MainActor
final class PathRegistrationTests: SSDTestCase {

    func testBinDirIsUnderSigmashakeHome() {
        let dir = PathRegistration.binDir()
        XCTAssertTrue(dir.hasSuffix("/bin"))
        XCTAssertTrue(dir.hasPrefix(Paths.sigmashakeHome()))
    }

    func testSymlinkPathEndsInSsgBinaryName() {
        let link = PathRegistration.symlinkPath()
        XCTAssertTrue(link.hasSuffix("/bin/ssg"))
    }

    func testProfileBlockContainsMarkerComment() {
        let block = PathRegistration.profileBlock(binDir: "/tmp/some/bin")
        XCTAssertTrue(block.contains(PathRegistration.markerComment))
    }

    func testProfileBlockExportsGivenDirOntoPath() {
        let block = PathRegistration.profileBlock(binDir: "/tmp/some/bin")
        XCTAssertTrue(block.contains("export PATH=\"/tmp/some/bin:$PATH\""))
    }

    func testProfileBlockEndsWithNewline() {
        let block = PathRegistration.profileBlock(binDir: "/x/bin")
        XCTAssertTrue(block.hasSuffix("\n"))
    }

    func testProfilePathIsZprofileUnderHome() {
        XCTAssertEqual(PathRegistration.profilePath(), (Paths.homeDir() as NSString).appendingPathComponent(".zprofile"))
    }

    func testEnsureInstalledDoesNotWriteSymlinkUnderXCTest() {
        XCTAssertTrue(Paths.isRunningUnitTests, "this suite must be linked into an XCTest bundle")
        PathRegistration.ensureInstalled()
        XCTAssertFalse(
            FileManager.default.fileExists(atPath: PathRegistration.symlinkPath()),
            "ensureInstalled() must no-op under XCTest, never create a real symlink")
    }

    func testEnsureInstalledDoesNotTouchProfileUnderXCTest() {
        let before = (try? String(contentsOfFile: PathRegistration.profilePath(), encoding: .utf8)) ?? ""
        PathRegistration.ensureInstalled()
        let after = (try? String(contentsOfFile: PathRegistration.profilePath(), encoding: .utf8)) ?? ""
        XCTAssertEqual(before, after, "ensureInstalled() must not modify the shell profile under XCTest")
    }

    private let dir = "/Users/example/.sigmashake/bin"

    func testMigrationCollapsesLegacyFencedDuplicate() {
        let existing = """
            \(PathRegistration.legacyFencedOpen)
            \(PathRegistration.exportLine(binDir: dir))
            \(PathRegistration.legacyFencedClose)

            \(PathRegistration.markerComment)
            \(PathRegistration.exportLine(binDir: dir))
            """
        let migrated = PathRegistration.migrateLegacyBlocks(in: existing, binDir: dir)
        XCTAssertFalse(migrated.contains(PathRegistration.legacyFencedOpen), "legacy fence must be removed")
        XCTAssertEqual(
            migrated.components(separatedBy: PathRegistration.exportLine(binDir: dir)).count - 1, 1,
            "exactly one export line must remain after migration")
        XCTAssertTrue(migrated.contains(PathRegistration.markerComment), "the canonical block must survive")
    }

    func testNextProfileContentMigratesLegacyFencedDuplicateToCanonicalOnly() {
        let existing = """
            \(PathRegistration.legacyFencedOpen)
            \(PathRegistration.exportLine(binDir: dir))
            \(PathRegistration.legacyFencedClose)

            \(PathRegistration.markerComment)
            \(PathRegistration.exportLine(binDir: dir))
            """
        let final = PathRegistration.nextProfileContent(existing: existing, binDir: dir)
        XCTAssertFalse(final.contains(PathRegistration.legacyFencedOpen))
        XCTAssertEqual(
            final.components(separatedBy: PathRegistration.exportLine(binDir: dir)).count - 1, 1)
    }

    func testNoMarkerButSameExportIsTreatedAsAlreadyPresent() {
        let existing = "eval \"$(some-other-tool init)\"\n\(PathRegistration.exportLine(binDir: dir))\n"
        let final = PathRegistration.nextProfileContent(existing: existing, binDir: dir)
        XCTAssertEqual(final, existing, "an existing unmarked export line must be left untouched, not duplicated")
        XCTAssertFalse(final.contains(PathRegistration.markerComment), "no marker block should be added on top of it")
    }

    func testRepeatedApplicationIsIdempotent() {
        let fresh = PathRegistration.nextProfileContent(existing: "", binDir: dir)
        let second = PathRegistration.nextProfileContent(existing: fresh, binDir: dir)
        XCTAssertEqual(fresh, second, "a second run over an already-canonical profile must not change it")
        let third = PathRegistration.nextProfileContent(existing: second, binDir: dir)
        XCTAssertEqual(second, third)
    }

    func testUnrelatedProfileContentIsPreservedByteForByte() {
        let existing = """
            export EDITOR=vim
            \(PathRegistration.legacyFencedOpen)
            \(PathRegistration.exportLine(binDir: dir))
            \(PathRegistration.legacyFencedClose)
            alias ll='ls -la'
            """
        let final = PathRegistration.nextProfileContent(existing: existing, binDir: dir)
        XCTAssertTrue(final.contains("export EDITOR=vim"))
        XCTAssertTrue(final.contains("alias ll='ls -la'"))
        XCTAssertFalse(final.contains(PathRegistration.legacyFencedOpen))
    }

    private func scratchProfile() -> String { sandbox.path("scratch.zprofile") }

    private func readScratch() -> String? {
        try? String(contentsOfFile: scratchProfile(), encoding: .utf8)
    }

    private func occurrences(of needle: String, in s: String) -> Int {
        s.components(separatedBy: needle).count - 1
    }

    func testOverriddenSigmashakeHomeLeavesProfileUntouched() {
        let home = "/Users/example"
        let isolated = "/Users/example/ssg-parity-isolated-home/bin"
        XCTAssertFalse(
            PathRegistration.shouldWriteProfile(binDir: isolated, home: home, systemHome: home))
        let ran = PathRegistration.installProfile(
            binDir: isolated, home: home, systemHome: home, profile: scratchProfile())
        XCTAssertFalse(ran)
        XCTAssertNil(readScratch(), "an overridden home must not create or write the profile")
    }

    func testHomeDifferingFromSystemHomeLeavesProfileUntouched() {
        let redirected = "/tmp/fake-home"
        let bin = "\(redirected)/.sigmashake/bin"
        XCTAssertFalse(
            PathRegistration.shouldWriteProfile(
                binDir: bin, home: redirected, systemHome: "/Users/example"))
        PathRegistration.installProfile(
            binDir: bin, home: redirected, systemHome: "/Users/example", profile: scratchProfile())
        XCTAssertNil(readScratch())
    }

    func testCanonicalBinDirWritesProfileOnceAndIsIdempotent() {
        let home = "/Users/example"
        let bin = "\(home)/.sigmashake/bin"
        XCTAssertTrue(PathRegistration.shouldWriteProfile(binDir: bin, home: home, systemHome: home))
        XCTAssertTrue(
            PathRegistration.installProfile(
                binDir: bin, home: home, systemHome: home, profile: scratchProfile()))
        let first = readScratch() ?? ""
        XCTAssertEqual(occurrences(of: PathRegistration.exportLine(binDir: bin), in: first), 1)
        XCTAssertEqual(occurrences(of: PathRegistration.markerComment, in: first), 1)
        PathRegistration.installProfile(
            binDir: bin, home: home, systemHome: home, profile: scratchProfile())
        XCTAssertEqual(readScratch(), first, "a second run must not change the profile")
    }

    func testStaleMarkerBlockIsReplacedByOneCanonicalBlock() {
        let stale = "/Users/example/ssg-parity-isolated-home/bin"
        let existing = """
            export EDITOR=vim
            \(PathRegistration.markerComment)
            \(PathRegistration.exportLine(binDir: stale))
            alias ll='ls -la'
            """
        let final = PathRegistration.nextProfileContent(existing: existing, binDir: dir)
        XCTAssertFalse(final.contains(stale), "the stale export must be gone")
        XCTAssertEqual(occurrences(of: PathRegistration.exportLine(binDir: dir), in: final), 1)
        XCTAssertEqual(occurrences(of: PathRegistration.markerComment, in: final), 1)
        XCTAssertTrue(final.contains("export EDITOR=vim"))
        XCTAssertTrue(final.contains("alias ll='ls -la'"))
        XCTAssertEqual(
            PathRegistration.nextProfileContent(existing: final, binDir: dir), final,
            "a second run over the replaced profile must be a no-op")
    }

    func testUnmarkedForeignExportIsNotTouched() {
        let foreign = PathRegistration.exportLine(binDir: "/opt/other/bin")
        let final = PathRegistration.nextProfileContent(existing: foreign + "\n", binDir: dir)
        XCTAssertTrue(final.contains(foreign))
        XCTAssertEqual(occurrences(of: PathRegistration.exportLine(binDir: dir), in: final), 1)
    }

    func testStaleBlockOnDiskIsReplacedThroughInstallProfile() {
        let home = "/Users/example"
        let bin = "\(home)/.sigmashake/bin"
        let stale = "/Users/example/ssg-parity-isolated-home/bin"
        try? "\(PathRegistration.profileBlock(binDir: stale))".write(
            toFile: scratchProfile(), atomically: true, encoding: .utf8)
        PathRegistration.installProfile(
            binDir: bin, home: home, systemHome: home, profile: scratchProfile())
        let out = readScratch() ?? ""
        XCTAssertFalse(out.contains(stale))
        XCTAssertEqual(occurrences(of: PathRegistration.exportLine(binDir: bin), in: out), 1)
        XCTAssertEqual(occurrences(of: PathRegistration.markerComment, in: out), 1)
    }

    func testNextProfileContentIsNoOpWhenCanonicalBlockAlreadyPresent() {
        let canonical = PathRegistration.profileBlock(binDir: dir)
        let existing = "export EDITOR=vim\n\n\(canonical)"
        let final = PathRegistration.nextProfileContent(existing: existing, binDir: dir)
        XCTAssertEqual(final, existing, "an already-canonical block must round-trip byte-for-byte")
    }
}
