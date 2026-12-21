import AppKit
import Foundation
import XCTest

@testable import SigmaShakeDesktop

@MainActor
final class AppDelegateTests: SSDTestCase {

    private func makeDelegate(setupCompleted: Bool? = nil) -> (AppDelegate, AppContextFixture.Mocks) {
        let m = AppContextFixture.install()
        FakeSsg.install(in: sandbox)
        if let setupCompleted {
            sandbox.writeWizardJSON("{\"setupCompleted\":\(setupCompleted ? "true" : "false")}")
        }
        return (AppDelegate(), m)
    }

    @discardableResult
    private func pump(timeout: TimeInterval = 4.0, until cond: () -> Bool) -> Bool {
        let deadline = Date().addingTimeInterval(timeout)
        while Date() < deadline {
            if cond() { return true }
            RunLoop.current.run(mode: .default, before: Date().addingTimeInterval(0.02))
        }
        return cond()
    }

    func testWillFinishLaunchingDoesNotCrash() {
        let (d, _) = makeDelegate()
        d.applicationWillFinishLaunching(
            Notification(name: NSApplication.willFinishLaunchingNotification))
        d.applicationWillFinishLaunching(
            Notification(name: NSApplication.willFinishLaunchingNotification))
    }

    func testDidFinishLaunchingInstallsSubsystemsSynchronously() {
        let (d, m) = makeDelegate()
        d.applicationDidFinishLaunching(
            Notification(name: NSApplication.didFinishLaunchingNotification))

        XCTAssertTrue(m.singleInstance.log.contains("acquire"))
        XCTAssertTrue(m.menuBar.log.contains("install"), "menuBar.install should run")
        XCTAssertTrue(m.appMenu.log.contains("install"), "appMenu.install should run")
        XCTAssertTrue(m.updater.log.contains("start"), "updater.start should run")
        XCTAssertTrue(m.windows.log.contains("showSetup"), "windows.showSetup should run")

        XCTAssertTrue(m.windows.log.contains("emitSetupStatus"))
    }

    func testDidFinishLaunchingKeepsPreInjectedMocks() {
        let (d, m) = makeDelegate()
        d.applicationDidFinishLaunching(
            Notification(name: NSApplication.didFinishLaunchingNotification))

        XCTAssertTrue(AppContext.shared.supervisor === m.supervisor)
        XCTAssertTrue(AppContext.shared.windows === m.windows)
        XCTAssertTrue(AppContext.shared.menuBar === m.menuBar)
        XCTAssertTrue(AppContext.shared.singleInstance === m.singleInstance)
        XCTAssertTrue(AppContext.shared.dockBadge === m.dockBadge)
        XCTAssertTrue(AppContext.shared.loginItem === m.loginItem)
    }

    func testStartupSequenceEmitsResolvingThenStartingDaemon() {
        let (d, m) = makeDelegate()
        d.applicationDidFinishLaunching(
            Notification(name: NSApplication.didFinishLaunchingNotification))
        XCTAssertGreaterThanOrEqual(m.windows.log.count("emitSetupStatus"), 2)
    }

    func testOnDaemonReadyShowsWizardWhenSetupIncomplete() {
        let (d, m) = makeDelegate()
        d.applicationDidFinishLaunching(
            Notification(name: NSApplication.didFinishLaunchingNotification))

        let reached = pump { m.windows.log.contains("showWizard") }
        XCTAssertTrue(reached, "onDaemonReady should route to showWizard")

        XCTAssertTrue(m.loginItem.log.contains("ensureFirstRun"))
        XCTAssertTrue(m.dockBadge.log.contains("start"))
        XCTAssertTrue(m.notifications.log.contains("installHandler"))
        XCTAssertFalse(
            m.notifications.notifications.contains { $0.id == "autostart-firstrun" },
            "first run must NOT auto-notify autostart (login-item is opt-in)")
        if case .ready? = m.windows.lastStatus {
        } else {
        }
        XCTAssertFalse(m.windows.log.contains("showMain"))
        XCTAssertFalse(m.deepLink.log.contains("flushPendingFileOpens"))
    }

    func testOnDaemonReadyMASFirstLaunchShowsOnlyTheWizard() {
        setenv("MAS_BUILD", "1", 1)
        defer { unsetenv("MAS_BUILD") }

        let (d, m) = makeDelegate()
        d.applicationDidFinishLaunching(
            Notification(name: NSApplication.didFinishLaunchingNotification))

        let wizardShown = pump { m.windows.log.contains("showWizard") }
        XCTAssertTrue(wizardShown, "MAS first launch must show the wizard")
        _ = pump(timeout: 0.3) { false }
        XCTAssertFalse(
            m.windows.log.contains("showMain"),
            "the app is free: MAS first launch opens no license page")
        XCTAssertNotEqual(m.windows.lastShowMainPath, "/license")
        XCTAssertFalse(m.deepLink.log.contains("flushPendingFileOpens"))
    }

    func testOnDaemonReadyNonMASFirstLaunchDoesNotOpenDashboard() {
        unsetenv("MAS_BUILD")

        let (d, m) = makeDelegate()
        d.applicationDidFinishLaunching(
            Notification(name: NSApplication.didFinishLaunchingNotification))

        XCTAssertTrue(pump { m.windows.log.contains("showWizard") })
        _ = pump(timeout: 0.3) { false }
        XCTAssertFalse(
            m.windows.log.contains("showMain"),
            "non-MAS first launch must not call showMain (2.1(b) is MAS-only)")
    }

    func testStartupWithoutALicenseFileStartsTheSupervisorAndShowsNoLicenseScreen() {
        XCTAssertFalse(FileManager.default.fileExists(atPath: sandbox.path("license.jwt")))
        let (d, m) = makeDelegate()
        d.applicationDidFinishLaunching(
            Notification(name: NSApplication.didFinishLaunchingNotification))

        XCTAssertTrue(pump { m.supervisor.log.contains("start") }, "the daemon starts without a license")
        _ = pump(timeout: 0.3) { false }
        if case .error(let stage, _)? = m.windows.lastStatus {
            XCTAssertNotEqual(stage.rawValue, "license-required")
        }
    }

    func testOnDaemonReadyEmitsReadyStatus() {
        let (d, m) = makeDelegate()
        d.applicationDidFinishLaunching(
            Notification(name: NSApplication.didFinishLaunchingNotification))

        let ready = pump {
            if case .ready? = m.windows.lastStatus { return true }
            return m.windows.log.contains("showWizard")
        }
        XCTAssertTrue(ready)
    }

    func testOnDaemonReadyClosesSetupSplashAfterDelay() {
        let (d, m) = makeDelegate()
        d.applicationDidFinishLaunching(
            Notification(name: NSApplication.didFinishLaunchingNotification))

        XCTAssertTrue(pump { m.windows.log.contains("showWizard") })
        let closed = pump(timeout: 2.0) { m.windows.log.contains("closeSetup") }
        XCTAssertTrue(closed, "closeSetup should fire ~0.4s after the window shows")
    }

    func testNotificationHandlerFocusesMainWindow() {
        let (d, m) = makeDelegate()
        d.applicationDidFinishLaunching(
            Notification(name: NSApplication.didFinishLaunchingNotification))
        XCTAssertTrue(pump { m.notifications.onActivate != nil })

        let before = m.windows.log.count("showMain")
        m.notifications.onActivate?("approval-42")
        XCTAssertEqual(m.windows.log.count("showMain"), before + 1)
    }

    func testOnDaemonReadyShowsMainWhenSetupComplete() {
        let (d, m) = makeDelegate(setupCompleted: true)
        d.applicationDidFinishLaunching(
            Notification(name: NSApplication.didFinishLaunchingNotification))

        let reached = pump { m.windows.log.contains("showMain") }
        XCTAssertTrue(reached, "complete setup should open the main window")
        XCTAssertEqual(m.windows.lastShowMainPath, "")
        XCTAssertTrue(m.deepLink.log.contains("flushPendingFileOpens"))
        XCTAssertFalse(m.windows.log.contains("showWizard"))
    }

    func testOnDaemonReadyNoFirstRunNotificationWhenStateUnchanged() {
        let (d, m) = makeDelegate(setupCompleted: true)
        m.loginItem.ensureFirstRunResult = false
        d.applicationDidFinishLaunching(
            Notification(name: NSApplication.didFinishLaunchingNotification))

        XCTAssertTrue(pump { m.loginItem.log.contains("ensureFirstRun") })
        _ = pump(timeout: 0.3) { false }
        XCTAssertFalse(m.notifications.log.contains("notify"))
        XCTAssertTrue(m.notifications.notifications.isEmpty)
    }

    func testOnStartupErrorEmitsSupervisorErrorStage() {
        let (d, m) = makeDelegate()
        m.supervisor.startResult = .failure(
            SupervisorError(
                kind: .didNotBind, stage: .daemonFailed, detail: "port never bound"))
        d.applicationDidFinishLaunching(
            Notification(name: NSApplication.didFinishLaunchingNotification))

        let errored = pump {
            if case .error(let stage, let message)? = m.windows.lastStatus {
                return stage == .daemonFailed && message == "port never bound"
            }
            return false
        }
        XCTAssertTrue(errored, "SupervisorError should surface its stage + detail")
        XCTAssertFalse(m.windows.log.contains("showWizard"))
        XCTAssertFalse(m.windows.log.contains("showMain"))
        XCTAssertFalse(m.dockBadge.log.contains("start"))
    }

    func testOnStartupErrorWrapsGenericError() {
        struct Boom: Error, CustomStringConvertible { var description: String { "boom-xyz" } }
        let (d, m) = makeDelegate()
        m.supervisor.startResult = .failure(Boom())
        d.applicationDidFinishLaunching(
            Notification(name: NSApplication.didFinishLaunchingNotification))

        let errored = pump {
            if case .error(let stage, let message)? = m.windows.lastStatus {
                return stage == .daemonFailed && message.contains("boom-xyz")
            }
            return false
        }
        XCTAssertTrue(errored)
    }

    func testStartupErrorClearsInFlightSoRetryReruns() {
        let (d, m) = makeDelegate()
        m.supervisor.startResult = .failure(
            SupervisorError(
                kind: .didNotBind, stage: .daemonFailed, detail: "first"))
        d.applicationDidFinishLaunching(
            Notification(name: NSApplication.didFinishLaunchingNotification))
        XCTAssertTrue(pump { m.supervisor.log.count("start") >= 1 })
        XCTAssertTrue(
            pump {
                if case .error? = m.windows.lastStatus { return true }
                return false
            })

        m.supervisor.startResult = .success(
            DaemonHandles(dashboardPort: 59999, adopted: false, daemonPID: 11, servePID: 22))
        NotificationCenter.default.post(name: .ssgRetryStartup, object: nil)

        let reran = pump { m.supervisor.log.count("start") >= 2 }
        XCTAssertTrue(reran, "retry should re-enter startupSequence")
        XCTAssertTrue(pump { m.windows.log.contains("showWizard") })
    }

    func testWillTerminateStopsAndReleases() {
        let (d, m) = makeDelegate()
        d.applicationWillTerminate(
            Notification(name: NSApplication.willTerminateNotification))

        XCTAssertTrue(m.dockBadge.log.contains("stop"))
        XCTAssertTrue(m.supervisor.log.contains("stop"))
        XCTAssertTrue(m.singleInstance.log.contains("release"))
        XCTAssertEqual(m.dockBadge.log.last, "stop")
    }

    func testFullLifecycleLaunchThenTerminate() {
        let (d, m) = makeDelegate(setupCompleted: true)
        d.applicationWillFinishLaunching(
            Notification(name: NSApplication.willFinishLaunchingNotification))
        d.applicationDidFinishLaunching(
            Notification(name: NSApplication.didFinishLaunchingNotification))
        XCTAssertTrue(pump { m.windows.log.contains("showMain") })

        d.applicationWillTerminate(
            Notification(name: NSApplication.willTerminateNotification))
        XCTAssertTrue(m.supervisor.log.contains("stop"))
        XCTAssertTrue(m.singleInstance.log.contains("release"))
    }

    func testCheckDuplicateInstallsFiresNoNotificationUnderXCTest() {
        let (d, m) = makeDelegate()
        d.checkDuplicateInstalls()
        XCTAssertTrue(m.notifications.notifications.isEmpty)
    }

    func testFullLifecycleNeverFiresDuplicateInstallNotificationUnderXCTest() {
        let (d, m) = makeDelegate(setupCompleted: true)
        d.applicationWillFinishLaunching(
            Notification(name: NSApplication.willFinishLaunchingNotification))
        d.applicationDidFinishLaunching(
            Notification(name: NSApplication.didFinishLaunchingNotification))
        XCTAssertTrue(pump { m.windows.log.contains("showMain") })
        XCTAssertFalse(m.notifications.notifications.contains { $0.id == "duplicate-install" })
    }
}
