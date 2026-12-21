import XCTest

@testable import SigmaShakeDesktop

final class GovernedFolderLabelTests: XCTestCase {
    func testNoneShowsDefault() {
        XCTAssertEqual(SecurityScopedBookmarks.folderLabel(path: nil, home: "/Users/a"), "Folder: ~ (default)")
        XCTAssertEqual(SecurityScopedBookmarks.folderLabel(path: "", home: "/Users/a"), "Folder: ~ (default)")
    }

    func testHomeShowsTilde() {
        XCTAssertEqual(SecurityScopedBookmarks.folderLabel(path: "/Users/a", home: "/Users/a"), "Folder: ~")
        XCTAssertEqual(SecurityScopedBookmarks.folderLabel(path: "/Users/a/proj", home: "/Users/a"), "Folder: ~/proj")
    }

    func testOutsideHomeAndPrefixLookalike() {
        XCTAssertEqual(SecurityScopedBookmarks.folderLabel(path: "/Volumes/x", home: "/Users/a"), "Folder: /Volumes/x")
        XCTAssertEqual(SecurityScopedBookmarks.folderLabel(path: "/tmp/ab/x", home: "/tmp/a"), "Folder: /tmp/ab/x")
    }
}
