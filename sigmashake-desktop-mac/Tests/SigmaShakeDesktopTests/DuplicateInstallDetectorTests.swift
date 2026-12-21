import Foundation
import XCTest

@testable import SigmaShakeDesktop

@MainActor
final class DuplicateInstallDetectorTests: SSDTestCase {
    override func tearDown() {
        DuplicateInstallDetector.listAppBundles = DuplicateInstallDetector.listAppBundlesOnDisk
        DuplicateInstallDetector.readBundleInfo = DuplicateInstallDetector.readBundleInfoFromDisk
        super.tearDown()
    }

    private func installFakeFilesystem(rootsToPaths: [String: [String]], infoByPath: [String: (String, String)]) {
        DuplicateInstallDetector.listAppBundles = { root in rootsToPaths[root] ?? [] }
        DuplicateInstallDetector.readBundleInfo = { path in infoByPath[path] }
    }

    func testScanFindsOtherBundleWithKnownIdentifier() {
        installFakeFilesystem(
            rootsToPaths: ["/Applications": ["/Applications/SigmaShake Desktop.app"]],
            infoByPath: ["/Applications/SigmaShake Desktop.app": ("com.sigmashake.desktop", "1.0.13")]
        )
        let found = DuplicateInstallDetector.scan(roots: ["/Applications"], excludingPath: "/Applications/Other.app")
        XCTAssertEqual(found.count, 1)
        XCTAssertEqual(found.first?.bundleIdentifier, "com.sigmashake.desktop")
        XCTAssertEqual(found.first?.version, "1.0.13")
    }

    func testScanExcludesTheRunningBundlePath() {
        let path = "/Applications/SigmaShake Desktop.app"
        installFakeFilesystem(
            rootsToPaths: ["/Applications": [path]],
            infoByPath: [path: ("com.sigmashake.desktop", "1.0.13")]
        )
        let found = DuplicateInstallDetector.scan(roots: ["/Applications"], excludingPath: path)
        XCTAssertTrue(found.isEmpty, "the currently-running bundle must never be reported as a duplicate of itself")
    }

    func testScanExcludesRunningBundleEvenWithNonStandardizedPath() {
        let path = "/Applications/SigmaShake Desktop.app"
        installFakeFilesystem(
            rootsToPaths: ["/Applications": [path]],
            infoByPath: [path: ("com.sigmashake.desktop", "1.0.13")]
        )
        let found = DuplicateInstallDetector.scan(
            roots: ["/Applications"], excludingPath: "/Applications/./SigmaShake Desktop.app")
        XCTAssertTrue(found.isEmpty)
    }

    func testScanIgnoresUnrelatedBundleIdentifiers() {
        installFakeFilesystem(
            rootsToPaths: ["/Applications": ["/Applications/SomeOtherApp.app"]],
            infoByPath: ["/Applications/SomeOtherApp.app": ("com.example.unrelated", "3.0")]
        )
        let found = DuplicateInstallDetector.scan(roots: ["/Applications"], excludingPath: "/nowhere")
        XCTAssertTrue(found.isEmpty)
    }

    func testScanIgnoresUnreadableBundles() {
        installFakeFilesystem(
            rootsToPaths: ["/Applications": ["/Applications/Corrupt.app"]],
            infoByPath: [:]
        )
        let found = DuplicateInstallDetector.scan(roots: ["/Applications"], excludingPath: "/nowhere")
        XCTAssertTrue(found.isEmpty)
    }

    func testScanRecognizesBothBundleIdentifiersAcrossBothRoots() {
        installFakeFilesystem(
            rootsToPaths: [
                "/Applications": ["/Applications/SigmaShake Desktop.app"],
                "/Users/example/Applications": ["/Users/example/Applications/SigmaShake Desktop 2.app"],
            ],
            infoByPath: [
                "/Applications/SigmaShake Desktop.app": ("com.sigmashake.desktop.mas", "1.0.10"),
                "/Users/example/Applications/SigmaShake Desktop 2.app": ("com.sigmashake.desktop", "1.0.13"),
            ]
        )
        let found = DuplicateInstallDetector.scan(
            roots: ["/Applications", "/Users/example/Applications"], excludingPath: "/nowhere")
        XCTAssertEqual(found.count, 2)
        XCTAssertTrue(found.contains { $0.bundleIdentifier == "com.sigmashake.desktop.mas" })
        XCTAssertTrue(found.contains { $0.bundleIdentifier == "com.sigmashake.desktop" })
    }

    func testDefaultScanRootsCoversApplicationsAndHomeApplications() {
        let roots = DuplicateInstallDetector.defaultScanRoots(homeDir: "/Users/example")
        XCTAssertEqual(roots, ["/Applications", "/Users/example/Applications"])
    }

    func testNoticeBodyListsEveryDuplicateWithVersionAndPath() {
        let duplicates = [
            DuplicateInstallDetector.FoundBundle(
                path: "/Applications/SigmaShake Desktop.app", bundleIdentifier: "com.sigmashake.desktop.mas",
                version: "1.0.10"),
            DuplicateInstallDetector.FoundBundle(
                path: "/Users/example/Applications/SigmaShake Desktop.app",
                bundleIdentifier: "com.sigmashake.desktop", version: "1.0.12"),
        ]
        let body = DuplicateInstallDetector.noticeBody(for: duplicates)
        XCTAssertTrue(body.contains("2 other SigmaShake Desktop installs"))
        XCTAssertTrue(body.contains("v1.0.10 at /Applications/SigmaShake Desktop.app"))
        XCTAssertTrue(body.contains("v1.0.12 at /Users/example/Applications/SigmaShake Desktop.app"))
    }

    func testNoticeBodySingularForOneDuplicate() {
        let duplicates = [
            DuplicateInstallDetector.FoundBundle(
                path: "/Applications/SigmaShake Desktop.app", bundleIdentifier: "com.sigmashake.desktop",
                version: "1.0.13")
        ]
        let body = DuplicateInstallDetector.noticeBody(for: duplicates)
        XCTAssertTrue(body.contains("1 other SigmaShake Desktop install:"))
    }
}
