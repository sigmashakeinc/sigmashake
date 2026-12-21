import XCTest

@testable import SigmaShakeDesktop

final class MouseNavPolicyTests: XCTestCase {
    func testBackButtonGoesBackOnlyWithHistory() {
        XCTAssertEqual(
            MouseNavPolicy.action(buttonNumber: 3, canGoBack: true, canGoForward: false), .back)
        XCTAssertEqual(
            MouseNavPolicy.action(buttonNumber: 3, canGoBack: false, canGoForward: true), .none)
    }

    func testForwardButtonGoesForwardOnlyWithHistory() {
        XCTAssertEqual(
            MouseNavPolicy.action(buttonNumber: 4, canGoBack: false, canGoForward: true), .forward)
        XCTAssertEqual(
            MouseNavPolicy.action(buttonNumber: 4, canGoBack: true, canGoForward: false), .none)
    }

    func testOtherButtonsAreNeverHandled() {
        for button in [0, 1, 2, 5, 6, -1] {
            XCTAssertEqual(
                MouseNavPolicy.action(buttonNumber: button, canGoBack: true, canGoForward: true),
                .none, "button \(button)")
        }
    }
}
