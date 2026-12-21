import AppKit
import Foundation
import XCTest

@testable import SigmaShakeDesktop

@MainActor
final class AppDelegateLifecycleCoverageTests: SSDTestCase {

    private func pump(timeout: TimeInterval = 4.0, until cond: () -> Bool) -> Bool {
        let deadline = Date().addingTimeInterval(timeout)
        while Date() < deadline {
            if cond() { return true }
            RunLoop.current.run(mode: .default, before: Date().addingTimeInterval(0.02))
        }
        return cond()
    }

    func testDoesNotTerminateOnLastWindowClose() {
        let d = AppDelegate()
        XCTAssertFalse(
            d.applicationShouldTerminateAfterLastWindowClosed(NSApp),
            "the menu-bar app must keep supervising after the dashboard window closes")
    }

    func testReopenWithoutHandlesReturnsTrueWithoutShowingMain() {
        let m = AppContextFixture.install()
        m.supervisor.handles = nil
        let d = AppDelegate()
        XCTAssertTrue(d.applicationShouldHandleReopen(NSApp, hasVisibleWindows: false))
        XCTAssertFalse(m.windows.log.contains("showMain"), "no main window before the daemon is up")
    }

    func testReopenWithHandlesAndCompleteWizardFocusesMain() {
        let m = AppContextFixture.install()
        m.supervisor.handles = DaemonHandles(
            dashboardPort: 5599, adopted: false, daemonPID: 1, servePID: 2)
        sandbox.writeWizardJSON("{\"setupCompleted\":true}")
        let d = AppDelegate()
        XCTAssertTrue(d.applicationShouldHandleReopen(NSApp, hasVisibleWindows: false))
        XCTAssertTrue(m.windows.log.contains("showMain"), "dock-click must re-focus the dashboard")
        XCTAssertEqual(m.windows.lastShowMainPath, "")
    }

    func testReopenWithHandlesButIncompleteWizardDoesNotShowMain() {
        let m = AppContextFixture.install()
        m.supervisor.handles = DaemonHandles(
            dashboardPort: 5599, adopted: false, daemonPID: 1, servePID: 2)
        let d = AppDelegate()
        XCTAssertTrue(d.applicationShouldHandleReopen(NSApp, hasVisibleWindows: true))
        XCTAssertFalse(m.windows.log.contains("showMain"))
    }

    func testOpenURLsFanOutToDeepLink() {
        let m = AppContextFixture.install()
        let d = AppDelegate()
        let urls = [
            URL(string: "sigmashake://open/dashboard")!,
            URL(fileURLWithPath: "/tmp/example.rules"),
        ]
        d.application(NSApp, open: urls)
        XCTAssertEqual(m.deepLink.handledURLs.count, 2)
        XCTAssertEqual(m.deepLink.log.count("handle"), 2)
    }

    func testHandleGetURLEventRoutesToDeepLink() {
        let m = AppContextFixture.install()
        let d = AppDelegate()
        let event = NSAppleEventDescriptor(
            eventClass: AEEventClass(kInternetEventClass),
            eventID: AEEventID(kAEGetURL),
            targetDescriptor: nil, returnID: AEReturnID(kAutoGenerateReturnID),
            transactionID: AETransactionID(kAnyTransactionID))
        event.setParam(
            NSAppleEventDescriptor(string: "sigmashake://deeplink/test"),
            forKeyword: AEKeyword(keyDirectObject))
        let reply = NSAppleEventDescriptor.null()

        d.perform(
            NSSelectorFromString("handleGetURLEvent:withReplyEvent:"), with: event, with: reply)
        XCTAssertEqual(m.deepLink.handledURLs.first?.absoluteString, "sigmashake://deeplink/test")
    }

    func testHandleGetURLEventWithNoURLParamIsIgnored() {
        let m = AppContextFixture.install()
        let d = AppDelegate()
        let event = NSAppleEventDescriptor(
            eventClass: AEEventClass(kInternetEventClass),
            eventID: AEEventID(kAEGetURL),
            targetDescriptor: nil, returnID: AEReturnID(kAutoGenerateReturnID),
            transactionID: AETransactionID(kAnyTransactionID))
        d.perform(
            NSSelectorFromString("handleGetURLEvent:withReplyEvent:"),
            with: event, with: NSAppleEventDescriptor.null())
        XCTAssertTrue(m.deepLink.handledURLs.isEmpty)
    }

    func testStartupSequenceEmitsSsgNotFoundWhenUnresolvable() {
        setenv("MAS_BUILD", "1", 1)
        defer { unsetenv("MAS_BUILD") }
        XCTAssertNil(SsgPath.resolve(), "precondition: ssg must be unresolvable under MAS here")

        let m = AppContextFixture.install()
        let d = AppDelegate()
        d.startupSequence()

        guard case .error(let stage, let message)? = m.windows.lastStatus else {
            return XCTFail("expected an error status, got \(String(describing: m.windows.lastStatus))")
        }
        XCTAssertEqual(stage, .ssgNotFound)
        XCTAssertTrue(message.contains("ssg"), "message should name the missing ssg binary")
        XCTAssertTrue(m.windows.log.contains("emitSetupStatus"))
    }

    func testNotificationRoutingByIdentifierPrefix() {
        let m = AppContextFixture.install()
        FakeSsg.install(in: sandbox)
        sandbox.writeWizardJSON("{\"setupCompleted\":true}")
        let d = AppDelegate()
        d.applicationDidFinishLaunching(
            Notification(name: NSApplication.didFinishLaunchingNotification))
        XCTAssertTrue(pump { m.notifications.onActivate != nil }, "handler must install")

        m.notifications.onActivate?("config-tamper-abc")
        XCTAssertEqual(m.windows.lastShowMainPath, "/config-guard")

        m.notifications.onActivate?("memory-tamper-xyz")
        XCTAssertEqual(m.windows.lastShowMainPath, "/memory-guard")

        m.notifications.onActivate?("ssg-update-9.9.9")
        XCTAssertEqual(m.windows.lastShowMainPath, "/?update=ssg")

        m.notifications.onActivate?("approval-42")
        XCTAssertEqual(m.windows.lastShowMainPath, "")

        d.applicationWillTerminate(Notification(name: NSApplication.willTerminateNotification))
    }
}
