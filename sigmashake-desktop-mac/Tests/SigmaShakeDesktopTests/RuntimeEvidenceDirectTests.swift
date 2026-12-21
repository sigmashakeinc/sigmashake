import AppKit
import XCTest

@preconcurrency import UserNotifications

@testable import SigmaShakeDesktop

@MainActor
final class RuntimeEvidenceDirectTests: SSDTestCase {

    func testNoScreenGivesNoTarget() {
        XCTAssertNil(PositionEvidence.targetScreen(from: [], primary: 1))
    }

    func testTheOnlyScreenIsThePrimaryAndGivesNoTarget() throws {
        let screens = Array(NSScreen.screens.prefix(1))
        try XCTSkipIf(screens.isEmpty, "the host has no screen")
        let primary = try XCTUnwrap(EvidenceData.displayID(screens[0]))
        XCTAssertNil(PositionEvidence.targetScreen(from: screens, primary: primary))
    }

    func testAScreenThatIsNotThePrimaryIsTheTarget() throws {
        let screens = Array(NSScreen.screens.prefix(1))
        try XCTSkipIf(screens.isEmpty, "the host has no screen")
        let target = PositionEvidence.targetScreen(from: screens, primary: -1)
        XCTAssertEqual(target, screens[0])
    }

    func testTheFirstNonPrimaryScreenWinsWhenTheHostHasTwo() throws {
        let screens = NSScreen.screens
        try XCTSkipIf(screens.count < 2, "the host has one screen")
        let primary = try XCTUnwrap(EvidenceData.displayID(screens[0]))
        let target = PositionEvidence.targetScreen(from: screens, primary: primary)
        XCTAssertNotNil(target)
        XCTAssertNotEqual(EvidenceData.displayID(target), primary)
    }

    func testStatusNameNamesEveryKnownState() {
        XCTAssertEqual(PanelEvidence.statusName(.notDetermined), "notDetermined")
        XCTAssertEqual(PanelEvidence.statusName(.denied), "denied")
        XCTAssertEqual(PanelEvidence.statusName(.authorized), "authorized")
        XCTAssertEqual(PanelEvidence.statusName(.provisional), "provisional")
    }

    func testStatusNameKeepsTheRawValueOfAnUnknownState() throws {
        let unknown = try XCTUnwrap(UNAuthorizationStatus(rawValue: 99))
        XCTAssertEqual(PanelEvidence.statusName(unknown), "other(99)")
    }
}
