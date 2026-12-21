import AppKit
import XCTest

@testable import SigmaShakeDesktop

final class WindowFrameClampTests: XCTestCase {
    private let primary = NSRect(x: 0, y: 0, width: 1440, height: 875)
    private let external = NSRect(x: 1440, y: 0, width: 1920, height: 1055)
    private let saved = NSRect(x: 200, y: 50, width: 1200, height: 780)

    func testFrameOnPrimaryScreenIsKept() {
        let out = WindowFrameClamp.clamp(saved, visibleFrames: [primary], mainVisible: primary)
        XCTAssertEqual(out, saved)
    }

    func testFrameOnSecondScreenIsKeptWhileThatScreenExists() {
        let onExternal = NSRect(x: 1800, y: 100, width: 1200, height: 800)
        let out = WindowFrameClamp.clamp(onExternal, visibleFrames: [primary, external], mainVisible: primary)
        XCTAssertEqual(out, onExternal)
    }

    func testFrameOnRemovedScreenMovesToMainScreenCentered() {
        let onExternal = NSRect(x: 1800, y: 100, width: 1200, height: 800)
        let out = WindowFrameClamp.clamp(onExternal, visibleFrames: [primary], mainVisible: primary)
        XCTAssertEqual(out.size, onExternal.size)
        XCTAssertEqual(out.midX, primary.midX, accuracy: 1)
        XCTAssertEqual(out.midY, primary.midY, accuracy: 1)
        XCTAssertTrue(primary.contains(out))
    }

    func testFrameFarOffEveryScreenIsRescued() {
        let far = NSRect(x: -30000, y: 5000, width: 900, height: 700)
        let out = WindowFrameClamp.clamp(far, visibleFrames: [primary], mainVisible: primary)
        XCTAssertTrue(WindowFrameClamp.isReachable(out, visibleFrames: [primary]))
        XCTAssertTrue(primary.contains(out))
    }

    func testFrameLargerThanMainScreenIsShrunkToFit() {
        let huge = NSRect(x: 5000, y: 5000, width: 3000, height: 2000)
        let out = WindowFrameClamp.clamp(huge, visibleFrames: [primary], mainVisible: primary)
        XCTAssertEqual(out.width, primary.width)
        XCTAssertEqual(out.height, primary.height)
        XCTAssertEqual(out.origin, primary.origin)
    }

    func testSmallFrameIsNeverGrown() {
        let small = NSRect(x: 9000, y: 9000, width: 400, height: 300)
        let out = WindowFrameClamp.clamp(small, visibleFrames: [primary], mainVisible: primary)
        XCTAssertEqual(out.size, small.size)
    }

    func testTitleStripJustOffScreenIsNotReachable() {
        let abovePrimary = NSRect(x: 100, y: primary.maxY, width: 600, height: 500)
        XCTAssertFalse(WindowFrameClamp.isReachable(abovePrimary, visibleFrames: [primary]))
        let out = WindowFrameClamp.clamp(abovePrimary, visibleFrames: [primary], mainVisible: primary)
        XCTAssertTrue(WindowFrameClamp.isReachable(out, visibleFrames: [primary]))
    }

    func testBodyOnScreenWithTitleStripAboveTheTopIsNotReachable() {
        let body = NSRect(x: 100, y: 600, width: 600, height: 500)
        XCTAssertTrue(primary.intersects(body))
        XCTAssertFalse(WindowFrameClamp.isReachable(body, visibleFrames: [primary]))
        let out = WindowFrameClamp.clamp(body, visibleFrames: [primary], mainVisible: primary)
        XCTAssertNotEqual(out, body)
        XCTAssertTrue(WindowFrameClamp.isReachable(out, visibleFrames: [primary]))
    }

    func testTitleStripNeedsHalfItsHeightOnTheScreenAtTheTop() {
        let h = WindowFrameClamp.titleStripHeight / 2
        let exact = NSRect(x: 100, y: primary.maxY + h - 500, width: 600, height: 500)
        let less = NSRect(x: 100, y: primary.maxY + h + 1 - 500, width: 600, height: 500)
        XCTAssertTrue(WindowFrameClamp.isReachable(exact, visibleFrames: [primary]))
        XCTAssertFalse(WindowFrameClamp.isReachable(less, visibleFrames: [primary]))
    }

    func testTitleStripBarelyAboveTheScreenBottomIsNotReachable() {
        let h = WindowFrameClamp.titleStripHeight / 2
        let exact = NSRect(x: 100, y: -500 + h, width: 600, height: 500)
        let less = NSRect(x: 100, y: -500 + h - 1, width: 600, height: 500)
        let sliver = NSRect(x: 100, y: -495, width: 600, height: 500)
        XCTAssertTrue(WindowFrameClamp.isReachable(exact, visibleFrames: [primary]))
        XCTAssertFalse(WindowFrameClamp.isReachable(less, visibleFrames: [primary]))
        XCTAssertFalse(WindowFrameClamp.isReachable(sliver, visibleFrames: [primary]))
    }

    func testTitleStripNeedsMinVisibleWidthOnTheSide() {
        let w = WindowFrameClamp.minVisibleWidth
        let exact = NSRect(x: primary.maxX - w, y: 100, width: 900, height: 600)
        let less = NSRect(x: primary.maxX - w + 1, y: 100, width: 900, height: 600)
        XCTAssertTrue(WindowFrameClamp.isReachable(exact, visibleFrames: [primary]))
        XCTAssertFalse(WindowFrameClamp.isReachable(less, visibleFrames: [primary]))
    }

    func testWindowHangingOffTheSideWithTitleStripVisibleIsKept() {
        let hanging = NSRect(x: primary.maxX - 300, y: 100, width: 900, height: 600)
        XCTAssertTrue(WindowFrameClamp.isReachable(hanging, visibleFrames: [primary]))
        XCTAssertEqual(
            WindowFrameClamp.clamp(hanging, visibleFrames: [primary], mainVisible: primary), hanging)
    }

    func testSliverOfTitleStripIsNotEnough() {
        let sliver = NSRect(x: primary.maxX - 50, y: 100, width: 900, height: 600)
        XCTAssertFalse(WindowFrameClamp.isReachable(sliver, visibleFrames: [primary]))
    }

    func testNoScreenInformationKeepsSavedFrame() {
        XCTAssertEqual(WindowFrameClamp.clamp(saved, visibleFrames: [], mainVisible: nil), saved)
    }

    func testMissingMainScreenFallsBackToFirstVisibleFrame() {
        let far = NSRect(x: 9000, y: 9000, width: 800, height: 600)
        let out = WindowFrameClamp.clamp(far, visibleFrames: [primary, external], mainVisible: nil)
        XCTAssertTrue(primary.contains(out))
    }

    func testMainScreenOnTheRightIsTheCenteringTarget() {
        let far = NSRect(x: -9000, y: 100, width: 800, height: 600)
        let out = WindowFrameClamp.clamp(far, visibleFrames: [primary, external], mainVisible: external)
        XCTAssertEqual(out.midX, external.midX, accuracy: 1)
        XCTAssertEqual(out.midY, external.midY, accuracy: 1)
    }
}
