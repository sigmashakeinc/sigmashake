import Foundation
import XCTest

@testable import SigmaShakeDesktop

final class WizardStateAndModelsTests: SSDTestCase {

    func testLoadMissingFileReturnsEmpty() {
        let state = WizardStateStore.load()
        XCTAssertNil(state.profile)
        XCTAssertNil(state.agent)
        XCTAssertNil(state.authCompleted)
        XCTAssertFalse(state.setupCompleted)
    }

    func testLoadMissingFileMatchesEmptyConstant() {
        let state = WizardStateStore.load()
        XCTAssertEqual(state.profile, WizardState.empty.profile)
        XCTAssertEqual(state.agent, WizardState.empty.agent)
        XCTAssertEqual(state.authCompleted, WizardState.empty.authCompleted)
        XCTAssertEqual(state.setupCompleted, WizardState.empty.setupCompleted)
    }

    func testLoadCorruptJSONReturnsEmpty() {
        sandbox.writeWizardJSON("{ this is not valid json ]]")
        let state = WizardStateStore.load()
        XCTAssertNil(state.profile)
        XCTAssertNil(state.agent)
        XCTAssertNil(state.authCompleted)
        XCTAssertFalse(state.setupCompleted)
    }

    func testLoadEmptyFileReturnsEmpty() {
        sandbox.writeWizardJSON("")
        let state = WizardStateStore.load()
        XCTAssertFalse(state.setupCompleted)
        XCTAssertNil(state.profile)
    }

    func testLoadJSONMissingRequiredKeyReturnsEmpty() {
        sandbox.writeWizardJSON("{\"profile\":\"strict\"}")
        let state = WizardStateStore.load()
        XCTAssertNil(state.profile)
        XCTAssertFalse(state.setupCompleted)
    }

    func testLoadWellFormedJSONDecodesAllFields() {
        sandbox.writeWizardJSON(
            "{\"profile\":\"balanced\",\"agent\":\"claude-code\",\"authCompleted\":true,\"setupCompleted\":true}")
        let state = WizardStateStore.load()
        XCTAssertEqual(state.profile, "balanced")
        XCTAssertEqual(state.agent, "claude-code")
        XCTAssertEqual(state.authCompleted, true)
        XCTAssertTrue(state.setupCompleted)
    }

    func testLoadWellFormedJSONWithNullOptionals() {
        sandbox.writeWizardJSON(
            "{\"profile\":null,\"agent\":null,\"authCompleted\":null,\"setupCompleted\":false}")
        let state = WizardStateStore.load()
        XCTAssertNil(state.profile)
        XCTAssertNil(state.agent)
        XCTAssertNil(state.authCompleted)
        XCTAssertFalse(state.setupCompleted)
    }

    func testSavePersistsAndReturnsPatched() {
        let result = WizardStateStore.save { s in
            s.profile = "strict"
            s.agent = "cursor"
            s.authCompleted = true
            s.setupCompleted = true
        }
        XCTAssertEqual(result.profile, "strict")
        XCTAssertEqual(result.agent, "cursor")
        XCTAssertEqual(result.authCompleted, true)
        XCTAssertTrue(result.setupCompleted)

        let reloaded = WizardStateStore.load()
        XCTAssertEqual(reloaded.profile, "strict")
        XCTAssertEqual(reloaded.agent, "cursor")
        XCTAssertEqual(reloaded.authCompleted, true)
        XCTAssertTrue(reloaded.setupCompleted)
    }

    func testSaveCreatesHomeDirectoryWhenMissing() {
        try? FileManager.default.removeItem(atPath: sandbox.home)
        XCTAssertFalse(FileManager.default.fileExists(atPath: sandbox.home))

        let result = WizardStateStore.save { s in s.profile = "fresh-dir" }
        XCTAssertEqual(result.profile, "fresh-dir")

        let p = (sandbox.home as NSString).appendingPathComponent("wizard.json")
        XCTAssertTrue(FileManager.default.fileExists(atPath: p))

        let reloaded = WizardStateStore.load()
        XCTAssertEqual(reloaded.profile, "fresh-dir")
    }

    func testSaveWritesFileToDisk() {
        WizardStateStore.save { s in s.setupCompleted = true }
        let p = (sandbox.home as NSString).appendingPathComponent("wizard.json")
        XCTAssertTrue(FileManager.default.fileExists(atPath: p))
        let data = FileManager.default.contents(atPath: p)
        XCTAssertNotNil(data)
        let obj = (try? JSONSerialization.jsonObject(with: data!)) as? [String: Any]
        XCTAssertEqual(obj?["setupCompleted"] as? Bool, true)
    }

    func testSaveAtomicReplaceOnExistingFile() {
        WizardStateStore.save { s in
            s.profile = "v1"
            s.setupCompleted = false
        }
        XCTAssertEqual(WizardStateStore.load().profile, "v1")

        let result = WizardStateStore.save { s in
            s.profile = "v2"
            s.setupCompleted = true
        }
        XCTAssertEqual(result.profile, "v2")
        let reloaded = WizardStateStore.load()
        XCTAssertEqual(reloaded.profile, "v2")
        XCTAssertTrue(reloaded.setupCompleted)
    }

    func testSavePatchSeesPriorState() {
        WizardStateStore.save { s in
            s.profile = "base"
            s.agent = "claude-code"
        }
        let result = WizardStateStore.save { s in s.setupCompleted = true }
        XCTAssertEqual(result.profile, "base")
        XCTAssertEqual(result.agent, "claude-code")
        XCTAssertTrue(result.setupCompleted)
    }

    func testSaveEmptyPatchPersistsEmptyState() {
        let result = WizardStateStore.save { _ in }
        XCTAssertFalse(result.setupCompleted)
        XCTAssertNil(result.profile)
        let reloaded = WizardStateStore.load()
        XCTAssertFalse(reloaded.setupCompleted)
    }

    func testSaveDiscardableResultUsableAsVoid() {
        WizardStateStore.save { s in s.agent = "codex" }
        XCTAssertEqual(WizardStateStore.load().agent, "codex")
    }

    func testIsCompleteFalseWhenMissing() {
        XCTAssertFalse(WizardStateStore.isComplete())
    }

    func testIsCompleteFalseWhenSetupNotCompleted() {
        WizardStateStore.save { s in s.setupCompleted = false }
        XCTAssertFalse(WizardStateStore.isComplete())
    }

    func testIsCompleteTrueWhenSetupCompleted() {
        WizardStateStore.save { s in s.setupCompleted = true }
        XCTAssertTrue(WizardStateStore.isComplete())
    }

    func testIsCompleteReadsCorruptAsFalse() {
        sandbox.writeWizardJSON("not json")
        XCTAssertFalse(WizardStateStore.isComplete())
    }

    func testSetupStatusResolvingJSON() {
        let json = SetupStatus.resolving.json
        XCTAssertEqual(json["status"] as? String, "resolving")
        XCTAssertEqual(json.count, 1)
    }

    func testSetupStatusStartingDaemonJSON() {
        let json = SetupStatus.startingDaemon.json
        XCTAssertEqual(json["status"] as? String, "starting-daemon")
        XCTAssertEqual(json.count, 1)
    }

    func testSetupStatusReadyJSON() {
        let json = SetupStatus.ready.json
        XCTAssertEqual(json["status"] as? String, "ready")
        XCTAssertEqual(json.count, 1)
    }

    func testSetupStatusDownloadingWithBytesAndTotal() {
        let json = SetupStatus.downloadingSsg(percent: 42, bytes: 100, total: 200).json
        XCTAssertEqual(json["status"] as? String, "downloading-ssg")
        XCTAssertEqual(json["percent"] as? Int, 42)
        XCTAssertEqual(json["bytes"] as? Int, 100)
        XCTAssertEqual(json["total"] as? Int, 200)
        XCTAssertEqual(json.count, 4)
    }

    func testSetupStatusDownloadingWithNilBytesAndTotal() {
        let json = SetupStatus.downloadingSsg(percent: 7, bytes: nil, total: nil).json
        XCTAssertEqual(json["status"] as? String, "downloading-ssg")
        XCTAssertEqual(json["percent"] as? Int, 7)
        XCTAssertNil(json["bytes"])
        XCTAssertNil(json["total"])
        XCTAssertEqual(json.count, 2)
    }

    func testSetupStatusDownloadingWithBytesOnly() {
        let json = SetupStatus.downloadingSsg(percent: 50, bytes: 512, total: nil).json
        XCTAssertEqual(json["status"] as? String, "downloading-ssg")
        XCTAssertEqual(json["percent"] as? Int, 50)
        XCTAssertEqual(json["bytes"] as? Int, 512)
        XCTAssertNil(json["total"])
        XCTAssertEqual(json.count, 3)
    }

    func testSetupStatusDownloadingWithTotalOnly() {
        let json = SetupStatus.downloadingSsg(percent: 90, bytes: nil, total: 4096).json
        XCTAssertEqual(json["status"] as? String, "downloading-ssg")
        XCTAssertEqual(json["percent"] as? Int, 90)
        XCTAssertNil(json["bytes"])
        XCTAssertEqual(json["total"] as? Int, 4096)
        XCTAssertEqual(json.count, 3)
    }

    func testSetupStatusDownloadingZeroPercent() {
        let json = SetupStatus.downloadingSsg(percent: 0, bytes: 0, total: 0).json
        XCTAssertEqual(json["percent"] as? Int, 0)
        XCTAssertEqual(json["bytes"] as? Int, 0)
        XCTAssertEqual(json["total"] as? Int, 0)
    }

    func testSetupStatusErrorJSONForEveryStage() {
        let stages: [(SetupErrorStage, String)] = [
            (.ssgNotFound, "ssg-not-found"),
            (.daemonSpawnFailed, "daemon-spawn-failed"),
            (.daemonFailed, "daemon-failed"),
            (.windowFailed, "window-failed"),
        ]
        for (stage, raw) in stages {
            let json = SetupStatus.error(stage: stage, message: "boom-\(raw)").json
            XCTAssertEqual(json["status"] as? String, "error")
            XCTAssertEqual(json["stage"] as? String, raw)
            XCTAssertEqual(json["message"] as? String, "boom-\(raw)")
            XCTAssertEqual(json.count, 3)
        }
    }

    func testSetupStatusErrorEmptyMessage() {
        let json = SetupStatus.error(stage: .windowFailed, message: "").json
        XCTAssertEqual(json["status"] as? String, "error")
        XCTAssertEqual(json["stage"] as? String, "window-failed")
        XCTAssertEqual(json["message"] as? String, "")
    }

    func testSetupStatusJSONIsSerializable() {
        let statuses: [SetupStatus] = [
            .resolving, .startingDaemon, .ready,
            .downloadingSsg(percent: 10, bytes: 1, total: 2),
            .downloadingSsg(percent: 10, bytes: nil, total: nil),
            .error(stage: .ssgNotFound, message: "x"),
        ]
        for status in statuses {
            XCTAssertTrue(
                JSONSerialization.isValidJSONObject(status.json),
                "json not serializable for \(status.json)")
        }
    }

    func testSetupErrorStageRawValues() {
        XCTAssertEqual(SetupErrorStage.ssgNotFound.rawValue, "ssg-not-found")
        XCTAssertEqual(SetupErrorStage.daemonSpawnFailed.rawValue, "daemon-spawn-failed")
        XCTAssertEqual(SetupErrorStage.daemonFailed.rawValue, "daemon-failed")
        XCTAssertEqual(SetupErrorStage.windowFailed.rawValue, "window-failed")
    }

    func testSetupErrorStageInitFromRawValue() {
        XCTAssertEqual(SetupErrorStage(rawValue: "ssg-not-found"), .ssgNotFound)
        XCTAssertEqual(SetupErrorStage(rawValue: "daemon-spawn-failed"), .daemonSpawnFailed)
        XCTAssertEqual(SetupErrorStage(rawValue: "daemon-failed"), .daemonFailed)
        XCTAssertEqual(SetupErrorStage(rawValue: "window-failed"), .windowFailed)
        XCTAssertNil(SetupErrorStage(rawValue: "nope"))
    }

    func testWizardStateEmptyConstant() {
        let empty = WizardState.empty
        XCTAssertNil(empty.profile)
        XCTAssertNil(empty.agent)
        XCTAssertNil(empty.authCompleted)
        XCTAssertFalse(empty.setupCompleted)
    }

    func testWizardStateEncodeDecodeRoundTrip() throws {
        let original = WizardState(
            profile: "balanced", agent: "codex", authCompleted: true, setupCompleted: true)
        let data = try JSONEncoder().encode(original)
        let decoded = try JSONDecoder().decode(WizardState.self, from: data)
        XCTAssertEqual(decoded.profile, "balanced")
        XCTAssertEqual(decoded.agent, "codex")
        XCTAssertEqual(decoded.authCompleted, true)
        XCTAssertTrue(decoded.setupCompleted)
    }

    func testWizardStateEmptyRoundTrip() throws {
        let data = try JSONEncoder().encode(WizardState.empty)
        let decoded = try JSONDecoder().decode(WizardState.self, from: data)
        XCTAssertNil(decoded.profile)
        XCTAssertNil(decoded.agent)
        XCTAssertNil(decoded.authCompleted)
        XCTAssertFalse(decoded.setupCompleted)
    }

    func testWizardStateDecodeFromMinimalJSON() throws {
        let json = "{\"setupCompleted\":true}"
        let decoded = try JSONDecoder().decode(WizardState.self, from: Data(json.utf8))
        XCTAssertTrue(decoded.setupCompleted)
        XCTAssertNil(decoded.profile)
        XCTAssertNil(decoded.agent)
        XCTAssertNil(decoded.authCompleted)
    }

    func testWizardStateDecodeMissingRequiredFieldThrows() {
        let json = "{\"profile\":\"x\"}"
        XCTAssertThrowsError(
            try JSONDecoder().decode(WizardState.self, from: Data(json.utf8)))
    }

    func testWizardStateMutationIndependence() {
        var a = WizardState.empty
        a.profile = "mutated"
        XCTAssertNil(WizardState.empty.profile)
        XCTAssertEqual(a.profile, "mutated")
    }

    func testDaemonHandlesFieldAccess() {
        let h = DaemonHandles(dashboardPort: 9123, adopted: true, daemonPID: 42, servePID: 99)
        XCTAssertEqual(h.dashboardPort, 9123)
        XCTAssertTrue(h.adopted)
        XCTAssertEqual(h.daemonPID, 42)
        XCTAssertEqual(h.servePID, 99)
    }

    func testDaemonHandlesNilPIDs() {
        let h = DaemonHandles(dashboardPort: 1, adopted: false, daemonPID: nil, servePID: nil)
        XCTAssertEqual(h.dashboardPort, 1)
        XCTAssertFalse(h.adopted)
        XCTAssertNil(h.daemonPID)
        XCTAssertNil(h.servePID)
    }

    func testDaemonHandlesMutablePIDs() {
        var h = DaemonHandles(dashboardPort: 5, adopted: false, daemonPID: nil, servePID: nil)
        h.daemonPID = 1234
        h.servePID = 5678
        XCTAssertEqual(h.daemonPID, 1234)
        XCTAssertEqual(h.servePID, 5678)
    }

    func testSupervisorErrorConstructionEachKind() {
        let cases: [(SupervisorError.Kind, SetupErrorStage)] = [
            (.spawnFailed, .daemonSpawnFailed),
            (.staleUnreapable, .daemonFailed),
            (.notFound, .ssgNotFound),
            (.didNotBind, .daemonFailed),
        ]
        for (kind, stage) in cases {
            let err = SupervisorError(kind: kind, stage: stage, detail: "detail-text")
            XCTAssertEqual(err.kind, kind)
            XCTAssertEqual(err.stage, stage)
            XCTAssertEqual(err.detail, "detail-text")
        }
    }

    func testSupervisorErrorIsError() {
        let err: Error = SupervisorError(kind: .notFound, stage: .ssgNotFound, detail: "x")
        XCTAssertTrue(err is SupervisorError)
        if let se = err as? SupervisorError {
            XCTAssertEqual(se.kind, .notFound)
            XCTAssertEqual(se.stage, .ssgNotFound)
        } else {
            XCTFail("expected SupervisorError")
        }
    }

    func testSupervisorErrorKindEquatableViaSwitch() {
        let err = SupervisorError(kind: .didNotBind, stage: .daemonFailed, detail: "no bind")
        switch err.kind {
        case .didNotBind:
            XCTAssertEqual(err.detail, "no bind")
        default:
            XCTFail("wrong kind")
        }
    }

    func testAppActionDefaultRawValues() {
        XCTAssertEqual(AppAction(rawValue: "open"), .open)
        XCTAssertEqual(AppAction(rawValue: "workspace"), .workspace)
        XCTAssertEqual(AppAction(rawValue: "plugins"), .plugins)
        XCTAssertEqual(AppAction(rawValue: "reload"), .reload)
        XCTAssertEqual(AppAction(rawValue: "wizard"), .wizard)
        XCTAssertEqual(AppAction(rawValue: "feedback"), .feedback)
        XCTAssertEqual(AppAction(rawValue: "logs"), .logs)
        XCTAssertEqual(AppAction(rawValue: "site"), .site)
        XCTAssertEqual(AppAction(rawValue: "docs"), .docs)
        XCTAssertEqual(AppAction(rawValue: "minimize"), .minimize)
        XCTAssertEqual(AppAction(rawValue: "zoom"), .zoom)
        XCTAssertEqual(AppAction(rawValue: "about"), .about)
        XCTAssertEqual(AppAction(rawValue: "quit"), .quit)
    }

    func testAppActionCustomRawValues() {
        XCTAssertEqual(AppAction(rawValue: "new-window"), .newWindow)
        XCTAssertEqual(AppAction(rawValue: "close-window"), .closeWindow)
        XCTAssertEqual(AppAction(rawValue: "toggle-devtools"), .toggleDevtools)
        XCTAssertEqual(AppAction(rawValue: "apply-update"), .applyUpdate)
        XCTAssertEqual(AppAction(rawValue: "update-ssg"), .updateSsg)
        XCTAssertEqual(AppAction(rawValue: "config-guard"), .configGuard)
        XCTAssertEqual(AppAction(rawValue: "autostart-toggle"), .autostartToggle)
    }

    func testAppActionCustomRawValueRoundTrip() {
        XCTAssertEqual(AppAction.newWindow.rawValue, "new-window")
        XCTAssertEqual(AppAction.closeWindow.rawValue, "close-window")
        XCTAssertEqual(AppAction.toggleDevtools.rawValue, "toggle-devtools")
        XCTAssertEqual(AppAction.applyUpdate.rawValue, "apply-update")
        XCTAssertEqual(AppAction.updateSsg.rawValue, "update-ssg")
        XCTAssertEqual(AppAction.autostartToggle.rawValue, "autostart-toggle")
    }

    func testAppActionDefaultRawValueRoundTrip() {
        XCTAssertEqual(AppAction.open.rawValue, "open")
        XCTAssertEqual(AppAction.workspace.rawValue, "workspace")
        XCTAssertEqual(AppAction.plugins.rawValue, "plugins")
        XCTAssertEqual(AppAction.reload.rawValue, "reload")
        XCTAssertEqual(AppAction.wizard.rawValue, "wizard")
        XCTAssertEqual(AppAction.feedback.rawValue, "feedback")
        XCTAssertEqual(AppAction.logs.rawValue, "logs")
        XCTAssertEqual(AppAction.site.rawValue, "site")
        XCTAssertEqual(AppAction.docs.rawValue, "docs")
        XCTAssertEqual(AppAction.minimize.rawValue, "minimize")
        XCTAssertEqual(AppAction.zoom.rawValue, "zoom")
        XCTAssertEqual(AppAction.about.rawValue, "about")
        XCTAssertEqual(AppAction.quit.rawValue, "quit")
    }

    func testAppActionUnknownRawValueIsNil() {
        XCTAssertNil(AppAction(rawValue: "nonexistent"))
        XCTAssertNil(AppAction(rawValue: ""))
        XCTAssertNil(AppAction(rawValue: "newWindow"))
        XCTAssertNil(AppAction(rawValue: "OPEN"))
    }
}
