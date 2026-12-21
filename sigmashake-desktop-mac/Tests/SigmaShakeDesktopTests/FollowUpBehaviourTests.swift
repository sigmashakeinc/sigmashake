import AppKit
import Foundation
import WebKit
import XCTest

@testable import SigmaShakeDesktop

@MainActor
final class FollowUpBehaviourTests: SSDTestCase {
    private func restoreLater(_ key: String) {
        let saved = ProcessInfo.processInfo.environment[key]
        addTeardownBlock {
            if let saved { setenv(key, saved, 1) } else { unsetenv(key) }
        }
    }

    private func pump(timeout: TimeInterval = 4.0, until cond: () -> Bool) -> Bool {
        let deadline = Date().addingTimeInterval(timeout)
        while Date() < deadline {
            if cond() { return true }
            RunLoop.current.run(mode: .default, before: Date().addingTimeInterval(0.02))
        }
        return cond()
    }

    func testTheSsgLookupFallsBackToTheFirstFileOnPath() {
        let onPath = sandbox.makeFakeExecutable("pathdir/ssg")
        restoreLater("SSG_BIN")
        unsetenv("SSG_BIN")
        restoreLater("MAS_BUILD")
        unsetenv("MAS_BUILD")
        restoreLater("PATH")
        setenv("PATH", "\((onPath as NSString).deletingLastPathComponent):/usr/bin:/bin", 1)
        XCTAssertEqual(SsgPath.resolveUnverified(), onPath)
    }

    func testTheSsgLookupGivesNilWhenNothingIsOnPath() {
        let empty = sandbox.write("emptydir/readme.txt", "x")
        restoreLater("SSG_BIN")
        unsetenv("SSG_BIN")
        restoreLater("MAS_BUILD")
        unsetenv("MAS_BUILD")
        restoreLater("PATH")
        setenv("PATH", "\((empty as NSString).deletingLastPathComponent):/usr/bin:/bin", 1)
        XCTAssertNil(SsgPath.resolveUnverified())
    }

    func testTheReadOnlyVolumeGuardLetsAWritableVolumeLaunch() {
        ReadOnlyVolumeGuard.enforce(bundleURL: URL(fileURLWithPath: NSTemporaryDirectory()))
        ReadOnlyVolumeGuard.enforce(bundleURL: URL(fileURLWithPath: NSHomeDirectory()))
    }

    private func makeLaunchedDelegate(setupCompleted: Bool = true) -> (AppDelegate, AppContextFixture.Mocks) {
        let mocks = AppContextFixture.install()
        FakeSsg.install(in: sandbox)
        sandbox.writeWizardJSON("{\"setupCompleted\":\(setupCompleted)}")
        let delegate = AppDelegate()
        delegate.applicationDidFinishLaunching(Notification(name: NSApplication.didFinishLaunchingNotification))
        return (delegate, mocks)
    }

    func testASecondStartupTriggerWhileOneRunsIsIgnored() {
        let (delegate, mocks) = makeLaunchedDelegate()
        let statuses = mocks.windows.log.count("emitSetupStatus")
        delegate.startupSequence()
        XCTAssertEqual(mocks.windows.log.count("emitSetupStatus"), statuses, "no new status from the duplicate")
        XCTAssertTrue(pump { mocks.notifications.onActivate != nil }, "the first startup finished")
        delegate.applicationWillTerminate(Notification(name: NSApplication.willTerminateNotification))
    }

    func testAClickOnAnAttentionNotificationOpensTheDashboardRoot() {
        let (delegate, mocks) = makeLaunchedDelegate()
        XCTAssertTrue(pump { mocks.notifications.onActivate != nil }, "the handler is installed")
        for identifier in ["session-attention-7", "attention-count-3"] {
            mocks.windows.lastShowMainPath = "/stale"
            mocks.notifications.onActivate?(identifier)
            XCTAssertEqual(mocks.windows.lastShowMainPath, "", identifier)
        }
        delegate.applicationWillTerminate(Notification(name: NSApplication.willTerminateNotification))
    }

    func testAFailureOfACommittedNavigationGetsTheRetryTreatment() {
        let delegate = WebDownloadDelegate()
        let scheduled = Counter()
        delegate.scheduleRetry = { _ in scheduled.count += 1 }
        delegate.reloadURL = { URL(string: "http://127.0.0.1:5599/") }
        let web = WKWebView(frame: .zero)
        delegate.webView(
            web, didFail: nil, withError: NSError(domain: NSURLErrorDomain, code: NSURLErrorNetworkConnectionLost))
        XCTAssertEqual(delegate.retryAttempt, 1)
        XCTAssertEqual(scheduled.count, 1)
        delegate.webView(web, didFail: nil, withError: NSError(domain: NSURLErrorDomain, code: NSURLErrorCancelled))
        XCTAssertEqual(delegate.retryAttempt, 1, "a cancelled load is not a retry")
        withExtendedLifetime(web) {}
    }

    private final class Counter { var count = 0 }
}
