import AppKit
import UserNotifications
import XCTest

@testable import SigmaShakeDesktop

@MainActor
final class NotificationControllerCoverageTests: SSDTestCase {
    override func tearDown() {
        NotificationController.currentDelegate = { UNUserNotificationCenter.current().delegate }
        NotificationController.setDelegate = { UNUserNotificationCenter.current().delegate = $0 }
        NotificationController.requestAuth = {
            UNUserNotificationCenter.current()
                .requestAuthorization(options: [.alert, .sound, .badge]) { _, _ in }
        }
        NotificationController.addRequest = { request in
            UNUserNotificationCenter.current().add(request) { _ in }
        }
        super.tearDown()
    }

    func testResolveIdentifierKeepsNonEmpty() {
        XCTAssertEqual(NotificationController.resolveIdentifier("tamper-1"), "tamper-1")
    }

    func testResolveIdentifierEmptyFallsBackToUUID() {
        let id = NotificationController.resolveIdentifier("")
        XCTAssertFalse(id.isEmpty, "an empty id must fall back to a fresh UUID (UN dedupes on id)")
        XCTAssertNotNil(UUID(uuidString: id), "the fallback must be a real UUID string")
        XCTAssertNotEqual(id, NotificationController.resolveIdentifier(""))
    }

    func testMakeContentFullFields() {
        let c = NotificationController.makeContent(
            title: "T", body: "B", subtitle: "S", silent: false)
        XCTAssertEqual(c.title, "T")
        XCTAssertEqual(c.body, "B")
        XCTAssertEqual(c.subtitle, "S")
        XCTAssertNotNil(c.sound, "non-silent → default sound present")
    }

    func testMakeContentSilentDropsSound() {
        let c = NotificationController.makeContent(
            title: "T", body: "B", subtitle: nil, silent: true)
        XCTAssertNil(c.sound, "silent → no sound")
    }

    func testMakeContentEmptyBodyAndSubtitleOmitted() {
        let c = NotificationController.makeContent(
            title: "only-title", body: "", subtitle: "", silent: false)
        XCTAssertEqual(c.title, "only-title")
        XCTAssertEqual(c.body, "", "empty body is left unset (stays default empty)")
        XCTAssertEqual(c.subtitle, "", "empty subtitle is left unset")
    }

    func testMakeContentNilSubtitleOmitted() {
        let c = NotificationController.makeContent(
            title: "t", body: "b", subtitle: nil, silent: false)
        XCTAssertEqual(c.subtitle, "", "nil subtitle → unset")
    }

    func testNotifyBuildsAndSubmitsRequest() {
        var captured: UNNotificationRequest?
        NotificationController.addRequest = { captured = $0 }

        let controller = NotificationController()
        controller.notify(
            identifier: "approval-42", title: "Pending approval",
            body: "A tool call needs your OK.", subtitle: "claude-code", silent: false)

        let req = try? XCTUnwrap(captured)
        XCTAssertEqual(req?.identifier, "approval-42")
        let content = req?.content
        XCTAssertEqual(content?.title, "Pending approval")
        XCTAssertEqual(content?.body, "A tool call needs your OK.")
        XCTAssertEqual(content?.subtitle, "claude-code")
        XCTAssertNotNil(content?.sound)
    }

    func testNotifyEmptyIdentifierGetsUUID() {
        var captured: UNNotificationRequest?
        NotificationController.addRequest = { captured = $0 }

        let controller = NotificationController()
        controller.notify(
            identifier: "", title: "t", body: "b", subtitle: nil, silent: true)

        XCTAssertNotNil(UUID(uuidString: captured?.identifier ?? ""), "empty id → UUID request id")
        XCTAssertNil(captured?.content.sound, "silent → no sound on the submitted request")
    }

    func testInstallHandlerInstallsDelegateWhenSlotEmpty() {
        NotificationController.currentDelegate = { nil }
        var installed: UNUserNotificationCenterDelegate?
        NotificationController.setDelegate = { installed = $0 }
        var authRequested = false
        NotificationController.requestAuth = { authRequested = true }

        let controller = NotificationController()
        var routed: String?
        controller.installHandler { routed = $0 }

        let delegate = try? XCTUnwrap(installed)
        XCTAssertNotNil(delegate, "an empty delegate slot must be filled")
        XCTAssertTrue(authRequested, "authorization must be requested")

        let ssd = try? XCTUnwrap(delegate as? SSDNotifyDelegate)
        ssd?.routeActivation(identifier: "focus-me")
        let exp = expectation(description: "routed")
        DispatchQueue.main.async { exp.fulfill() }
        wait(for: [exp], timeout: 2.0)
        XCTAssertEqual(routed, "focus-me", "a banner click routes the identifier to onActivate")
    }

    func testInstallHandlerSkipsDelegateWhenSlotOccupied() {
        let existing = SSDNotifyDelegate { _ in }
        NotificationController.currentDelegate = { existing }
        var setCalled = false
        NotificationController.setDelegate = { _ in setCalled = true }
        var authRequested = false
        NotificationController.requestAuth = { authRequested = true }

        let controller = NotificationController()
        controller.installHandler { _ in }

        XCTAssertFalse(setCalled, "must not overwrite an existing UN delegate")
        XCTAssertTrue(authRequested, "still requests authorization even when delegate is occupied")
    }

    func testRouteActivationHopsToMainAndCallsBack() {
        var seen: String?
        let ssd = SSDNotifyDelegate { seen = $0 }
        ssd.routeActivation(identifier: "id-7")
        let exp = expectation(description: "main-hop")
        DispatchQueue.main.async { exp.fulfill() }
        wait(for: [exp], timeout: 2.0)
        XCTAssertEqual(seen, "id-7")
    }

    func testForegroundPresentationOptionsAllowBannerAndSound() {
        let opts = SSDNotifyDelegate.foregroundPresentationOptions
        XCTAssertTrue(opts.contains(.banner), "foreground notifications must still show a banner")
        XCTAssertTrue(opts.contains(.sound), "foreground notifications must still play sound")
    }

    func testDelegateConformsToUNDelegate() {
        let ssd = SSDNotifyDelegate { _ in }
        XCTAssertTrue(ssd.conforms(to: UNUserNotificationCenterDelegate.self))
        XCTAssertTrue(ssd.isKind(of: NSObject.self), "must be NSObject for the ObjC UN delegate slot")
    }
}
