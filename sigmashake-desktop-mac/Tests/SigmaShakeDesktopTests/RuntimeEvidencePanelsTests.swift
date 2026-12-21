import AppKit
import ServiceManagement
import UserNotifications
import XCTest

@testable import SigmaShakeDesktop

@MainActor
final class RuntimeEvidencePanelsTests: SSDTestCase {
    private var savedMakeDriver: ((NSSavePanel) -> PanelDriver)!
    private var savedAppear: TimeInterval = 0
    private var savedCancel: TimeInterval = 0

    override func setUpWithError() throws {
        try super.setUpWithError()
        savedMakeDriver = PanelEvidence.makeDriver
        savedAppear = PanelEvidence.panelAppearTimeout
        savedCancel = PanelEvidence.panelCancelTimeout
        PanelEvidence.panelAppearTimeout = 0.3
        PanelEvidence.panelCancelTimeout = 0.3
    }

    override func tearDown() {
        PanelEvidence.makeDriver = savedMakeDriver
        PanelEvidence.panelAppearTimeout = savedAppear
        PanelEvidence.panelCancelTimeout = savedCancel
        super.tearDown()
    }

    func testNotDeterminedIsPartialWithGrantBlocker() {
        let result = PanelEvidence.toastVerdict(check: "toast", status: .notDetermined, delivered: false)
        XCTAssertEqual(result.status, .partial)
        XCTAssertEqual(result.blocker, "grant Notifications to SigmaShake Desktop in System Settings once")
    }

    func testDeniedIsPartialEvenWhenDeliveredIsTrue() {
        let result = PanelEvidence.toastVerdict(check: "toast", status: .denied, delivered: true)
        XCTAssertEqual(result.status, .partial)
        XCTAssertEqual(result.blocker, PanelEvidence.notificationBlocker)
    }

    func testAuthorizedAndDeliveredIsPass() {
        for status in [UNAuthorizationStatus.authorized, .provisional] {
            let result = PanelEvidence.toastVerdict(check: "toast", status: status, delivered: true)
            XCTAssertEqual(result.status, .pass)
            XCTAssertEqual(result.blocker, "")
        }
    }

    func testAuthorizedAndNotDeliveredIsFail() {
        let result = PanelEvidence.toastVerdict(check: "toast", status: .authorized, delivered: false)
        XCTAssertEqual(result.status, .fail)
        XCTAssertTrue(result.blocker.contains("getDeliveredNotifications"))
    }

    func testClickNeverFiredIsPartialNotPass() {
        let result = PanelEvidence.clickVerdict(routed: false, appActive: true, keyWindowVisible: true)
        XCTAssertEqual(result.status, .partial)
        XCTAssertEqual(result.blocker, "banner click needs Accessibility for the runner or a person")
    }

    func testClickRoutedAndFrontIsPass() {
        let result = PanelEvidence.clickVerdict(routed: true, appActive: true, keyWindowVisible: true)
        XCTAssertEqual(result.status, .pass)
    }

    func testClickRoutedButAppNotFrontIsFail() {
        XCTAssertEqual(
            PanelEvidence.clickVerdict(routed: true, appActive: false, keyWindowVisible: true).status, .fail)
        XCTAssertEqual(
            PanelEvidence.clickVerdict(routed: true, appActive: true, keyWindowVisible: false).status, .fail)
    }

    func testReadyLineMatchesTheContract() {
        let line = RuntimeEvidenceResult(
            check: "click", status: .partial, evidence: "READY", blocker: "waiting for banner click"
        ).jsonLine
        XCTAssertEqual(
            line,
            #"{"check":"click","status":"partial","evidence":"READY","blocker":"waiting for banner click"}"#)
    }

    private func cleanPrefs() -> DesktopPrefs {
        var prefs = DesktopPrefs()
        prefs.autostart = false
        prefs.autostartFirstRunDone = true
        prefs.autostartStatus = "notRegistered"
        return prefs
    }

    func testCleanPrefsPassTheBaseline() {
        XCTAssertEqual(PanelEvidence.loginBaseline(prefs: cleanPrefs(), live: .notRegistered, prior: .notRegistered), .pass)
    }

    func testAutostartTrueFailsTheBaseline() {
        var prefs = cleanPrefs()
        prefs.autostart = true
        guard case .fail(let reason) = PanelEvidence.loginBaseline(prefs: prefs, live: .notRegistered, prior: .notRegistered) else {
            return XCTFail("expected a fail")
        }
        XCTAssertTrue(reason.contains("autostart is true"))
        XCTAssertEqual(PanelEvidence.loginVerdict(baseline: .fail(reason), toggle: .notRequested).status, .fail)
    }

    func testMissingFirstRunMarkerFailsTheBaseline() {
        var prefs = cleanPrefs()
        prefs.autostartFirstRunDone = nil
        prefs.autostartStatus = nil
        guard case .fail(let reason) = PanelEvidence.loginBaseline(prefs: prefs, live: .notRegistered, prior: .notRegistered) else {
            return XCTFail("expected a fail")
        }
        XCTAssertTrue(reason.contains("autostartFirstRunDone"))
        XCTAssertTrue(reason.contains("autostartStatus"))
    }

    func testEnabledStatusIsPartialOptedIn() {
        var prefs = cleanPrefs()
        prefs.autostartStatus = "enabled"
        let baseline = PanelEvidence.loginBaseline(prefs: prefs, live: .enabled, prior: .enabled)
        XCTAssertEqual(baseline, .alreadyOptedIn)
        let result = PanelEvidence.loginVerdict(baseline: baseline, toggle: .notRequested)
        XCTAssertEqual(result.status, .partial)
        XCTAssertEqual(result.blocker, "this account already opted in; run on a clean account")
    }

    func testConsentRegressionFailsTheBaseline() {
        let baseline = PanelEvidence.loginBaseline(prefs: cleanPrefs(), live: .enabled, prior: .notRegistered)
        XCTAssertEqual(baseline, .fail("first run registered the login item without consent"))
        let result = PanelEvidence.loginVerdict(baseline: baseline, toggle: .notRequested)
        XCTAssertEqual(result.status, .fail)
        XCTAssertEqual(result.blocker, "first run registered the login item without consent")
    }

    func testPriorEnabledAndLiveEnabledIsAlreadyOptedIn() {
        let baseline = PanelEvidence.loginBaseline(prefs: cleanPrefs(), live: .enabled, prior: .enabled)
        XCTAssertEqual(baseline, .alreadyOptedIn)
    }

    func testPriorAndLiveNotRegisteredWithGoodPrefsPasses() {
        let baseline = PanelEvidence.loginBaseline(prefs: cleanPrefs(), live: .notRegistered, prior: .notRegistered)
        XCTAssertEqual(baseline, .pass)
    }

    func testToggleEnvAbsentIsPartialAndNamesTheEnv() {
        XCTAssertFalse(PanelEvidence.toggleRequested(environment: [:]))
        XCTAssertFalse(PanelEvidence.toggleRequested(environment: [PanelEvidence.toggleEnv: "0"]))
        XCTAssertTrue(PanelEvidence.toggleRequested(environment: [PanelEvidence.toggleEnv: "1"]))
        let result = PanelEvidence.loginVerdict(baseline: .pass, toggle: .notRequested)
        XCTAssertEqual(result.status, .partial)
        XCTAssertTrue(result.blocker.contains("toggle half not run"))
        XCTAssertTrue(result.blocker.contains("SSD_EVIDENCE_ALLOW_LOGIN_TOGGLE"))
    }

    func testToggleSkippedIsPartial() {
        let result = PanelEvidence.loginVerdict(baseline: .pass, toggle: .skipped("the status was notFound"))
        XCTAssertEqual(result.status, .partial)
        XCTAssertTrue(result.blocker.contains("notFound"))
    }

    func testToggleEnabledThenNotRegisteredIsPass() {
        let result = PanelEvidence.loginVerdict(
            baseline: .pass, toggle: .ran(onStatus: "enabled", offStatus: "notRegistered"))
        XCTAssertEqual(result.status, .pass)
    }

    func testToggleThatStaysEnabledIsFail() {
        let result = PanelEvidence.loginVerdict(
            baseline: .pass, toggle: .ran(onStatus: "enabled", offStatus: "enabled"))
        XCTAssertEqual(result.status, .fail)
    }

    func testOfflinePassNeedsTheSetupViewComplete() {
        let ok = PanelEvidence.offlineVerdict(
            href: "ssgview://app/setup/index.html", readyState: "complete", firstTag: "MAIN", width: 540, height: 400)
        XCTAssertEqual(ok.status, .pass)
        let loading = PanelEvidence.offlineVerdict(
            href: "ssgview://app/setup/index.html", readyState: "loading", firstTag: "MAIN", width: 540, height: 400)
        XCTAssertEqual(loading.status, .fail)
        let blank = PanelEvidence.offlineVerdict(
            href: "about:blank", readyState: "complete", firstTag: "", width: 0, height: 0)
        XCTAssertEqual(blank.status, .fail)
    }

    func testDeepLinkVerdictNeedsMatchingActions() {
        XCTAssertEqual(PanelEvidence.deepLinkVerdict(openPaths: [""], linkPaths: [""]).status, .pass)
        XCTAssertEqual(PanelEvidence.deepLinkVerdict(openPaths: [""], linkPaths: []).status, .fail)
        XCTAssertEqual(PanelEvidence.deepLinkVerdict(openPaths: [], linkPaths: []).status, .fail)
    }

    func testDeepLinkCheckObservesTheOpenAction() {
        let result = PanelEvidence.deepLink()
        XCTAssertEqual(result.status, .pass, result.evidence + " " + result.blocker)
        XCTAssertNil(AppContext.shared.windows)
        XCTAssertNil(AppContext.shared.supervisor)
        XCTAssertFalse(WizardStateStore.isComplete())
    }

    private func fakeDriver(visible: Bool, answers: NSApplication.ModalResponse?) -> PanelDriver {
        final class Held { var handler: ((NSApplication.ModalResponse) -> Void)? }
        let held = Held()
        return PanelDriver(
            isVisible: { visible },
            begin: { held.handler = $0 },
            cancel: { if let answers { held.handler?(answers) } })
    }

    func testPanelThatNeverBecomesVisibleFails() {
        let outcome = PanelEvidence.drive(
            fakeDriver(visible: false, answers: .cancel), appearTimeout: 0.2, cancelTimeout: 0.2)
        XCTAssertFalse(outcome.appeared)
        let result = PanelEvidence.panelVerdict(check: "folder-picker", configProblems: [], outcome: outcome)
        XCTAssertEqual(result.status, .fail)
        XCTAssertEqual(result.blocker, "panel did not appear")
    }

    func testVisiblePanelThatCancelsPasses() {
        let outcome = PanelEvidence.drive(
            fakeDriver(visible: true, answers: .cancel), appearTimeout: 0.2, cancelTimeout: 0.2)
        XCTAssertEqual(outcome, PanelOutcome(appeared: true, response: .cancel))
        XCTAssertEqual(
            PanelEvidence.panelVerdict(check: "save-panel", configProblems: [], outcome: outcome).status, .pass)
    }

    func testVisiblePanelWithoutResponseFails() {
        let outcome = PanelEvidence.drive(
            fakeDriver(visible: true, answers: nil), appearTimeout: 0.2, cancelTimeout: 0.2)
        XCTAssertNil(outcome.response)
        XCTAssertEqual(
            PanelEvidence.panelVerdict(check: "save-panel", configProblems: [], outcome: outcome).status, .fail)
    }

    func testWrongPanelSettingsFailEvenWhenTheOutcomeIsGood() {
        let good = PanelOutcome(appeared: true, response: .cancel)
        let result = PanelEvidence.panelVerdict(
            check: "folder-picker", configProblems: ["canChooseFiles is true"], outcome: good)
        XCTAssertEqual(result.status, .fail)
        XCTAssertTrue(result.blocker.contains("canChooseFiles"))
    }

    func testFolderPickerCheckUsesTheWizardPanelSettings() {
        var seenDirectories = false
        var seenFiles = true
        PanelEvidence.makeDriver = { panel in
            let open = panel as? NSOpenPanel
            seenDirectories = open?.canChooseDirectories ?? false
            seenFiles = open?.canChooseFiles ?? true
            return self.fakeDriver(visible: true, answers: .cancel)
        }
        let result = PanelEvidence.folderPicker()
        XCTAssertEqual(result.status, .pass, result.evidence + " " + result.blocker)
        XCTAssertTrue(seenDirectories)
        XCTAssertFalse(seenFiles)
    }

    func testFolderPickerCheckFailsWhenThePanelNeverAppears() {
        PanelEvidence.makeDriver = { _ in self.fakeDriver(visible: false, answers: .cancel) }
        let result = PanelEvidence.folderPicker()
        XCTAssertEqual(result.status, .fail)
        XCTAssertEqual(result.blocker, "panel did not appear")
    }

    func testSavePanelCheckUsesTheDownloadPanel() {
        var seenName = ""
        PanelEvidence.makeDriver = { panel in
            seenName = panel.nameFieldStringValue
            return self.fakeDriver(visible: true, answers: .cancel)
        }
        let result = PanelEvidence.savePanel()
        XCTAssertEqual(result.status, .pass, result.evidence + " " + result.blocker)
        XCTAssertEqual(seenName, "ssg-runtime-evidence.json")
    }

    func testProviderIsRegisteredAndNamesDoNotClash() {
        XCTAssertTrue(RuntimeEvidence.providers.contains { ObjectIdentifier($0) == ObjectIdentifier(PanelEvidence.self) })
        let others = RuntimeEvidence.providers.filter { ObjectIdentifier($0) != ObjectIdentifier(PanelEvidence.self) }
        for name in PanelEvidence.names {
            XCTAssertFalse(others.contains { $0.names.contains(name) }, "\(name) is also in another provider")
        }
    }

    private func realTrayMenu() -> (menu: NSMenu, owner: AnyObject?) {
        let controller = MenuBarController()
        return (controller.buildMenu(), controller)
    }

    private func realMainMenu() -> (menu: NSMenu, owner: AnyObject?) {
        let controller = AppMenuController()
        return (controller.buildMainMenu().main, controller)
    }

    private func withPrivacySeams(_ body: () -> Void) {
        let savedTray = PrivacyEvidence.makeTrayMenu
        let savedMain = PrivacyEvidence.makeMainMenu
        let savedOpen = AppContext.openURL
        defer {
            PrivacyEvidence.makeTrayMenu = savedTray
            PrivacyEvidence.makeMainMenu = savedMain
            AppContext.openURL = savedOpen
        }
        body()
    }

    private func assertScopeNote(_ result: RuntimeEvidenceResult, file: StaticString = #filePath, line: UInt = #line) {
        XCTAssertTrue(result.evidence.contains("App Store Connect privacy URL is NOT observed"), result.evidence, file: file, line: line)
        XCTAssertTrue(result.evidence.contains("No App Review verdict is claimed"), result.evidence, file: file, line: line)
    }

    func testPrivacyCheckPassesOffMASWithBothMenusAndTheUrl() {
        withPrivacySeams {
            var leaked: [URL] = []
            AppContext.openURL = { leaked.append($0) }
            XCTAssertFalse(SsgPath.isMAS)
            let result = PrivacyEvidence.check()
            XCTAssertEqual(result.check, "privacy")
            XCTAssertEqual(result.status, .pass, result.evidence + " " + result.blocker)
            XCTAssertEqual(result.blocker, "")
            XCTAssertTrue(result.evidence.contains("[tray menu]"), result.evidence)
            XCTAssertTrue(result.evidence.contains("[main menu > Help]"), result.evidence)
            XCTAssertTrue(result.evidence.contains("item='Privacy Policy'"), result.evidence)
            XCTAssertTrue(result.evidence.contains("url=https://sigmashake.com/privacy"), result.evidence)
            XCTAssertTrue(result.evidence.contains("SsgPath.isMAS=false"), result.evidence)
            assertScopeNote(result)
            XCTAssertTrue(leaked.isEmpty, "the check opened \(leaked)")
        }
    }

    func testPrivacyCheckPassesUnderMASAndTheMASMenusAreReallyBuilt() throws {
        setenv("MAS_BUILD", "1", 1)
        defer { unsetenv("MAS_BUILD") }
        XCTAssertTrue(SsgPath.isMAS)
        XCTAssertNil(realTrayMenu().menu.items.first { $0.title == "Open Plugins" })
        withPrivacySeams {
            let result = PrivacyEvidence.check()
            XCTAssertEqual(result.status, .pass, result.evidence + " " + result.blocker)
            XCTAssertTrue(result.evidence.contains("SsgPath.isMAS=true"), result.evidence)
            XCTAssertTrue(result.evidence.contains("[tray menu]"), result.evidence)
            XCTAssertTrue(result.evidence.contains("[main menu > Help]"), result.evidence)
            assertScopeNote(result)
        }
    }

    func testPrivacyCheckFailsWhenTheTrayMenuHasNoItem() {
        withPrivacySeams {
            PrivacyEvidence.makeTrayMenu = {
                let built = self.realTrayMenu()
                if let item = built.menu.items.first(where: { $0.title == "Privacy Policy" }) {
                    built.menu.removeItem(item)
                }
                return built
            }
            let result = PrivacyEvidence.check()
            XCTAssertEqual(result.status, .fail, result.evidence)
            XCTAssertTrue(result.blocker.contains("tray menu has no 'Privacy Policy' item"), result.blocker)
            XCTAssertFalse(result.blocker.contains("main menu"), result.blocker)
            XCTAssertTrue(result.evidence.contains("[tray menu] item=none"), result.evidence)
            XCTAssertTrue(result.evidence.contains("Open Dashboard"), result.evidence)
            assertScopeNote(result)
        }
    }

    func testPrivacyCheckFailsWhenTheHelpMenuHasNoItem() {
        withPrivacySeams {
            PrivacyEvidence.makeMainMenu = {
                let built = self.realMainMenu()
                let help = built.menu.items.first { $0.title == "Help" }?.submenu
                if let item = help?.items.first(where: { $0.title == "Privacy Policy" }) {
                    help?.removeItem(item)
                }
                return built
            }
            let result = PrivacyEvidence.check()
            XCTAssertEqual(result.status, .fail, result.evidence)
            XCTAssertTrue(result.blocker.contains("main menu > Help has no 'Privacy Policy' item"), result.blocker)
            XCTAssertFalse(result.blocker.contains("tray menu"), result.blocker)
            XCTAssertTrue(result.evidence.contains("SigmaShake Help"), result.evidence)
        }
    }

    func testPrivacyCheckFailsWhenTheClickOpensAWrongUrl() {
        withPrivacySeams {
            PrivacyEvidence.makeTrayMenu = {
                let built = self.realTrayMenu()
                built.menu.items.first { $0.title == "Privacy Policy" }?.representedObject = AppAction.site
                return built
            }
            let result = PrivacyEvidence.check()
            XCTAssertEqual(result.status, .fail, result.evidence)
            XCTAssertTrue(result.blocker.contains("tray menu click opened https://sigmashake.com,"), result.blocker)
            XCTAssertTrue(result.blocker.contains("not https://sigmashake.com/privacy"), result.blocker)
            XCTAssertTrue(result.evidence.contains("url=https://sigmashake.com "), result.evidence)
        }
    }

    func testPrivacyCheckFailsWhenTheItemHasNoAction() {
        withPrivacySeams {
            PrivacyEvidence.makeMainMenu = {
                let built = self.realMainMenu()
                let help = built.menu.items.first { $0.title == "Help" }?.submenu
                help?.items.first { $0.title == "Privacy Policy" }?.representedObject = nil
                return built
            }
            let result = PrivacyEvidence.check()
            XCTAssertEqual(result.status, .fail, result.evidence)
            XCTAssertTrue(result.blocker.contains("main menu > Help click opened no url"), result.blocker)
        }
    }

    func testPrivacyVerdictAcceptsOnlyTheCanonicalUrl() {
        func observation(_ path: String, urls: [String], action: String? = "privacy") -> PrivacyMenuObservation {
            PrivacyMenuObservation(
                path: path, titles: ["Privacy Policy"], itemTitle: "Privacy Policy", action: action, urls: urls)
        }
        let good = observation("tray menu", urls: ["https://sigmashake.com/privacy"])
        let second = observation("main menu > Help", urls: ["https://sigmashake.com/privacy"])
        XCTAssertEqual(PrivacyEvidence.verdict(tray: good, help: second, isMAS: false).status, .pass)
        for wrong in ["https://sigmashake.com/", "https://docs.sigmashake.com/policies/privacy-policy", "https://docs.sigmashake.com", "http://sigmashake.com/privacy", "https://sigmashake.com/privacy/x"] {
            let result = PrivacyEvidence.verdict(
                tray: observation("tray menu", urls: [wrong]), help: good, isMAS: true)
            XCTAssertEqual(result.status, .fail, wrong)
            XCTAssertTrue(result.evidence.contains(wrong), result.evidence)
        }
        let twice = observation("tray menu", urls: ["https://sigmashake.com/privacy", "https://sigmashake.com/privacy"])
        XCTAssertEqual(PrivacyEvidence.verdict(tray: twice, help: good, isMAS: false).status, .fail)
        let wrongAction = observation("tray menu", urls: ["https://sigmashake.com/privacy"], action: "site")
        XCTAssertEqual(PrivacyEvidence.verdict(tray: wrongAction, help: good, isMAS: false).status, .fail)
    }

    func testPrivacyProviderIsRegisteredAndNamesDoNotClash() {
        XCTAssertEqual(PrivacyEvidence.names, ["privacy"])
        XCTAssertTrue(RuntimeEvidence.providers.contains { ObjectIdentifier($0) == ObjectIdentifier(PrivacyEvidence.self) })
        let others = RuntimeEvidence.providers.filter { ObjectIdentifier($0) != ObjectIdentifier(PrivacyEvidence.self) }
        XCTAssertFalse(others.contains { $0.names.contains("privacy") })
    }

    func testPrivacyProviderRejectsAnotherName() {
        var got: RuntimeEvidenceResult?
        PrivacyEvidence.run(name: "tray") { got = $0 }
        XCTAssertEqual(got?.status, .fail)
        XCTAssertEqual(got?.blocker, "unknown check")
    }

    func testRealPanelsAppearAndCancel() throws {
        try XCTSkipIf(NSScreen.screens.isEmpty, "no WindowServer session")
        try XCTSkipUnless(
            ProcessInfo.processInfo.environment["SSD_EVIDENCE_REAL_PANELS"] == "1",
            "set SSD_EVIDENCE_REAL_PANELS=1 to show real panels")
        PanelEvidence.panelAppearTimeout = 3
        PanelEvidence.panelCancelTimeout = 3
        XCTAssertEqual(PanelEvidence.savePanel().status, .pass)
        XCTAssertEqual(PanelEvidence.folderPicker().status, .pass)
    }
}
