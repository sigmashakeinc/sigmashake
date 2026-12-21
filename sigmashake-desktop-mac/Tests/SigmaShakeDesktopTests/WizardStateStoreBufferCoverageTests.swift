import Foundation
import XCTest

@testable import SigmaShakeDesktop

@MainActor
final class WizardStateStoreBufferCoverageTests: SSDTestCase {

    func testFirstSaveFallsBackToDirectWriteWhenNoFileToReplace() {
        XCTAssertNil(WizardStateStore.load().profile, "sandbox must start without a profile")

        let next = WizardStateStore.save { $0.profile = "buffer-newcomer" }
        XCTAssertEqual(next.profile, "buffer-newcomer", "save must return the merged state")
        XCTAssertEqual(
            WizardStateStore.load().profile, "buffer-newcomer",
            "the first-write fallback must persist the state to wizard.json")

        let again = WizardStateStore.save { $0.agent = "claude-code" }
        XCTAssertEqual(again.agent, "claude-code")
        XCTAssertEqual(again.profile, "buffer-newcomer", "the prior field must be preserved")
        XCTAssertEqual(WizardStateStore.load().agent, "claude-code")
    }
}
