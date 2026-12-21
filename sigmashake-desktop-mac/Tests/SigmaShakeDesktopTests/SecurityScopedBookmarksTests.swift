import Foundation
import XCTest

@testable import SigmaShakeDesktop

final class SecurityScopedBookmarksTests: SSDTestCase {
    private let defaultsKey = "ssg.securityScopedBookmarks"
    private let primaryKey = "ssg.primaryGovernedPath"

    private func storedMap() -> [String: Data] {
        (SecurityScopedBookmarks.defaults.dictionary(forKey: defaultsKey) as? [String: Data]) ?? [:]
    }

    private func realProjectDirURL() -> URL {
        let dir = sandbox.path("picked-project")
        try? FileManager.default.createDirectory(
            atPath: dir, withIntermediateDirectories: true)
        return URL(fileURLWithPath: dir, isDirectory: true)
    }

    func testLoadDefaultIsEmpty() {
        XCTAssertNil(
            SecurityScopedBookmarks.defaults.dictionary(forKey: defaultsKey),
            "no bookmark dictionary should exist before any store()")
        XCTAssertTrue(storedMap().isEmpty)
    }

    func testStoreIsNoOpWhenNotMAS() throws {
        try XCTSkipIf(SsgPath.isMAS, "the non-MAS arm: a MAS run covers the MAS arm")
        XCTAssertFalse(SsgPath.isMAS, "sandbox should leave MAS_BUILD unset")

        let url = realProjectDirURL()
        SecurityScopedBookmarks.store(url)

        XCTAssertNil(
            SecurityScopedBookmarks.defaults.dictionary(forKey: defaultsKey),
            "non-MAS store() must not write the defaults key")
        XCTAssertTrue(storedMap().isEmpty)
    }

    func testBeginAccessReturnsNilWhenNotMAS() throws {
        try XCTSkipIf(SsgPath.isMAS, "the non-MAS arm: a MAS run covers the MAS arm")
        XCTAssertFalse(SsgPath.isMAS)
        let result = SecurityScopedBookmarks.beginAccess(path: realProjectDirURL().path)
        XCTAssertNil(result)
    }

    func testBeginAccessReturnsNilWhenNotMASEvenAfterStoreAttempt() throws {
        try XCTSkipIf(SsgPath.isMAS, "the non-MAS arm: a MAS run covers the MAS arm")
        XCTAssertFalse(SsgPath.isMAS)
        let url = realProjectDirURL()
        SecurityScopedBookmarks.store(url)
        XCTAssertNil(SecurityScopedBookmarks.beginAccess(path: url.path))
        XCTAssertTrue(storedMap().isEmpty)
    }

    func testEndAccessWithNilIsSafe() {
        SecurityScopedBookmarks.endAccess(nil)
        XCTAssertTrue(true, "endAccess(nil) returned without crashing")
    }

    func testNonMASRoundTripBeginEndIsSafe() throws {
        try XCTSkipIf(SsgPath.isMAS, "the non-MAS arm: a MAS run covers the MAS arm")
        XCTAssertFalse(SsgPath.isMAS)
        let url = realProjectDirURL()
        let scoped = SecurityScopedBookmarks.beginAccess(path: url.path)
        XCTAssertNil(scoped, "non-MAS beginAccess yields nil")
        SecurityScopedBookmarks.endAccess(scoped)
        XCTAssertTrue(storedMap().isEmpty)
    }

    func testStoreUnderMASPersistsBookmark() {
        setenv("MAS_BUILD", "1", 1)
        defer { unsetenv("MAS_BUILD") }
        XCTAssertTrue(SsgPath.isMAS, "MAS_BUILD=1 should make isMAS true")

        let url = realProjectDirURL()
        SecurityScopedBookmarks.store(url)

        XCTAssertNotNil(
            storedMap()[url.path],
            "MAS store() must persist a bookmark for the picked folder")
        XCTAssertEqual(storedMap().count, 1)
    }

    func testBeginAccessUnderMASForUnstoredPathReturnsNil() {
        setenv("MAS_BUILD", "1", 1)
        defer { unsetenv("MAS_BUILD") }
        XCTAssertTrue(SsgPath.isMAS)

        let result = SecurityScopedBookmarks.beginAccess(path: realProjectDirURL().path)
        XCTAssertNil(result, "MAS beginAccess for an unstored path is nil")
    }

    func testStoreThenBeginAccessUnderMASResolvesAndStartsAccess() {
        setenv("MAS_BUILD", "1", 1)
        defer { unsetenv("MAS_BUILD") }
        XCTAssertTrue(SsgPath.isMAS)

        let url = realProjectDirURL()
        SecurityScopedBookmarks.store(url)
        let resolved = SecurityScopedBookmarks.beginAccess(path: url.path)
        XCTAssertNotNil(resolved, "MAS beginAccess after store should resolve the bookmark")
        XCTAssertEqual(resolved?.lastPathComponent, "picked-project")
        SecurityScopedBookmarks.endAccess(resolved)
    }

    func testEndAccessUnderMASWithRealFileURLIsSafe() {
        setenv("MAS_BUILD", "1", 1)
        defer { unsetenv("MAS_BUILD") }
        XCTAssertTrue(SsgPath.isMAS)

        let url = realProjectDirURL()
        SecurityScopedBookmarks.endAccess(url)
        XCTAssertTrue(true, "endAccess(realFileURL) returned without crashing")
    }

    func testEndAccessUnderMASWithNilIsSafe() {
        setenv("MAS_BUILD", "1", 1)
        defer { unsetenv("MAS_BUILD") }
        XCTAssertTrue(SsgPath.isMAS)
        SecurityScopedBookmarks.endAccess(nil)
        XCTAssertTrue(true, "endAccess(nil) under MAS returned without crashing")
    }

    func testMASGateFlipsBeginAccessBehaviorIdenticallyToNil() throws {
        try XCTSkipIf(SsgPath.isMAS, "the non-MAS arm: a MAS run covers the MAS arm")
        XCTAssertFalse(SsgPath.isMAS)
        XCTAssertNil(SecurityScopedBookmarks.beginAccess(path: "/nonexistent/path"))

        setenv("MAS_BUILD", "1", 1)
        defer { unsetenv("MAS_BUILD") }
        XCTAssertTrue(SsgPath.isMAS)
        XCTAssertNil(SecurityScopedBookmarks.beginAccess(path: "/nonexistent/path"))
    }

    func testRecordPrimaryPersistsAndReadsBackWhenNotMAS() throws {
        try XCTSkipIf(SsgPath.isMAS, "the non-MAS arm: a MAS run covers the MAS arm")
        XCTAssertFalse(SsgPath.isMAS)
        let path = realProjectDirURL().path
        SecurityScopedBookmarks.recordPrimary(path)
        XCTAssertEqual(SecurityScopedBookmarks.defaults.string(forKey: primaryKey), path)
        XCTAssertEqual(SecurityScopedBookmarks.primaryGovernedPath(), path)
    }

    func testDefaultsSeamIsPrivateSuiteNotStandard() {
        XCTAssertFalse(SecurityScopedBookmarks.defaults === UserDefaults.standard)
        let path = realProjectDirURL().path
        SecurityScopedBookmarks.recordPrimary(path)
        XCTAssertNotEqual(UserDefaults.standard.string(forKey: primaryKey), path)
        XCTAssertEqual(SecurityScopedBookmarks.defaults.string(forKey: primaryKey), path)
    }

    func testPrimaryGovernedPathNilWhenNotMASAndFolderIsGone() throws {
        try XCTSkipIf(SsgPath.isMAS, "the non-MAS arm: a MAS run covers the MAS arm")
        XCTAssertFalse(SsgPath.isMAS)
        let gone = sandbox.path("deleted-governed-folder")
        SecurityScopedBookmarks.recordPrimary(gone)
        XCTAssertNil(SecurityScopedBookmarks.primaryGovernedPath())
        let file = sandbox.path("a-file")
        FileManager.default.createFile(atPath: file, contents: Data())
        SecurityScopedBookmarks.recordPrimary(file)
        XCTAssertNil(SecurityScopedBookmarks.primaryGovernedPath())
    }

    func testPrimaryGovernedPathNilUnderMASWithoutStoredBookmark() {
        setenv("MAS_BUILD", "1", 1)
        defer { unsetenv("MAS_BUILD") }
        XCTAssertTrue(SsgPath.isMAS)
        SecurityScopedBookmarks.recordPrimary(realProjectDirURL().path)
        XCTAssertNil(SecurityScopedBookmarks.primaryGovernedPath())
    }

    func testStoreThenRecordPrimaryReadsBackUnderMAS() {
        setenv("MAS_BUILD", "1", 1)
        defer { unsetenv("MAS_BUILD") }
        XCTAssertTrue(SsgPath.isMAS)
        let url = realProjectDirURL()
        SecurityScopedBookmarks.store(url)
        SecurityScopedBookmarks.recordPrimary(url.path)
        XCTAssertEqual(
            SecurityScopedBookmarks.primaryGovernedPath(), url.path,
            "primaryGovernedPath should return the recorded, bookmark-backed folder")
    }

    func testRecordPrimaryEmptyPathIsIgnoredUnderMAS() {
        setenv("MAS_BUILD", "1", 1)
        defer { unsetenv("MAS_BUILD") }
        XCTAssertTrue(SsgPath.isMAS)
        SecurityScopedBookmarks.recordPrimary("")
        XCTAssertNil(SecurityScopedBookmarks.defaults.string(forKey: primaryKey))
        XCTAssertNil(SecurityScopedBookmarks.primaryGovernedPath())
    }

    func testStorePersistsOnlyUnderMAS() throws {
        try XCTSkipIf(SsgPath.isMAS, "the non-MAS arm: a MAS run covers the MAS arm")
        let url = realProjectDirURL()

        XCTAssertFalse(SsgPath.isMAS)
        SecurityScopedBookmarks.store(url)
        XCTAssertTrue(storedMap().isEmpty, "non-MAS store() must persist nothing")

        setenv("MAS_BUILD", "1", 1)
        defer { unsetenv("MAS_BUILD") }
        XCTAssertTrue(SsgPath.isMAS)
        SecurityScopedBookmarks.store(url)
        XCTAssertNotNil(storedMap()[url.path], "MAS store() must persist the bookmark")
    }
}
