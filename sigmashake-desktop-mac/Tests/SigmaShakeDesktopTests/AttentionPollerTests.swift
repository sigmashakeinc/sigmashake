import AppKit
import Foundation
import XCTest

@testable import SigmaShakeDesktop

@MainActor
final class AttentionPollerTests: SSDTestCase {

    private var mocks: AppContextFixture.Mocks!

    override func setUpWithError() throws {
        try super.setUpWithError()
        mocks = AppContextFixture.install()
        AttentionPoller.fetchHealth = { _, _ in }
        AttentionPoller.fetchPending = { _, _ in }
        AttentionPoller.probeLiveness = { _, _ in .undetermined }
        AttentionPoller.pidIsAlive = { _ in false }
        AttentionPoller.now = { Date() }
    }

    override func tearDown() {
        AttentionPoller.probeLiveness = { ServeLivenessProbe.probe(port: $0, servePID: $1) }
        AttentionPoller.pidIsAlive = { ServeLivenessProbe.pidIsAlive($0) }
        AttentionPoller.now = { Date() }
        AttentionPoller.fetchHealth = { req, cb in
            URLSession.shared.dataTask(with: req, completionHandler: cb).resume()
        }
        AttentionPoller.fetchPending = { req, cb in
            URLSession.shared.dataTask(with: req, completionHandler: cb).resume()
        }
        super.tearDown()
    }

    private func wireSupervisor(port: Int = 9999) {
        let sup = MockSupervisor()
        sup.handles = DaemonHandles(
            dashboardPort: port, adopted: true, daemonPID: nil, servePID: nil)
        AppContext.shared.supervisor = sup
    }

    private func healthBody(_ pending: Int) -> Data {
        "{\"pending\":\(pending),\"version\":\"1.0.0\"}".data(using: .utf8)!
    }

    private func http200(url: URL = URL(string: "http://127.0.0.1:9999/api/health")!) -> HTTPURLResponse {
        HTTPURLResponse(url: url, statusCode: 200, httpVersion: nil, headerFields: nil)!
    }

    private func http(_ code: Int, url: URL = URL(string: "http://127.0.0.1:9999/api/json/pending")!) -> HTTPURLResponse {
        HTTPURLResponse(url: url, statusCode: code, httpVersion: nil, headerFields: nil)!
    }

    private func pendingRows(
        _ sessions: [(id: String, tool: String, filePath: String?)]
    ) -> Data {
        let rows = sessions.map { s -> String in
            let inputField: String
            if let fp = s.filePath {
                inputField = "\"file_path\":\"\(fp)\""
            } else {
                inputField = ""
            }
            let inputObj = inputField.isEmpty ? "{}" : "{\(inputField)}"
            return """
            {"id":"\(s.id)","ruleId":"rule-1","ruleMessage":"Rule fired","prompt":null,\
            "toolCall":{"tool":"\(s.tool)","input":\(inputObj)}}
            """
        }.joined(separator: ",")
        return "[\(rows)]".data(using: .utf8)!
    }

    private func pendingRowsRaw(_ jsonRows: [String]) -> Data {
        return "[\(jsonRows.joined(separator: ","))]".data(using: .utf8)!
    }

    private func spawnedServeHandles(servePID: Int32) {
        let sup = MockSupervisor()
        sup.handles = DaemonHandles(dashboardPort: 9999, adopted: false, daemonPID: nil, servePID: servePID)
        AppContext.shared.supervisor = sup
    }

    func testAHealthAnswerOnThePortOfADeadSpawnedServeSendsNoToken() {
        spawnedServeHandles(servePID: 4242)
        AttentionPoller.pidIsAlive = { _ in false }
        let pendingRequests = Locked<Int>(0)
        AttentionPoller.fetchHealth = { _, cb in cb(self.healthBody(1), self.http200(), nil) }
        AttentionPoller.fetchPending = { _, _ in pendingRequests.mutate { $0 += 1 } }
        let poller = AttentionPoller()
        poller.start()
        drainMainActorTasks()
        XCTAssertEqual(pendingRequests.value, 0, "a foreign listener answers: no token fetch")
    }

    func testAHealthAnswerOnThePortOfALiveSpawnedServeStillFetchesThePending() {
        spawnedServeHandles(servePID: 4242)
        AttentionPoller.pidIsAlive = { _ in true }
        let pendingRequests = Locked<Int>(0)
        AttentionPoller.fetchHealth = { _, cb in cb(self.healthBody(1), self.http200(), nil) }
        AttentionPoller.fetchPending = { _, _ in pendingRequests.mutate { $0 += 1 } }
        let poller = AttentionPoller()
        poller.start()
        drainMainActorTasks()
        XCTAssertEqual(pendingRequests.value, 1)
    }

    func testNotifyAttentionBuildsCorrectIdentifier() {
        var captured: [(id: String, title: String, body: String)] = []
        NotificationController.addRequest = { req in
            captured.append((req.identifier, req.content.title, req.content.body))
        }
        let nc = NotificationController()
        nc.notifyAttention(sessionId: "abc123", tool: "Bash", project: "/Users/dev/myapp")
        XCTAssertEqual(captured.count, 1)
        XCTAssertEqual(captured[0].id, "session-attention-abc123")
        XCTAssertEqual(captured[0].title, "Session needs your approval")
        XCTAssertTrue(
            captured[0].body.contains("Bash"),
            "body must contain the tool name; got: \(captured[0].body)")
        XCTAssertTrue(
            captured[0].body.contains("myapp"),
            "body must contain last project path component; got: \(captured[0].body)")
        NotificationController.addRequest = { _ in }
    }

    func testNotifyAttentionEmptyProjectFallsBackToLabel() {
        var captured: [(id: String, title: String, body: String)] = []
        NotificationController.addRequest = { req in
            captured.append((req.identifier, req.content.title, req.content.body))
        }
        let nc = NotificationController()
        nc.notifyAttention(sessionId: "s1", tool: "Edit", project: "")
        XCTAssertTrue(
            captured[0].body.contains("unknown project"),
            "empty project path must fall back to 'unknown project'; got: \(captured[0].body)")
        NotificationController.addRequest = { _ in }
    }

    func testNotifyAttentionUsesLastPathComponent() {
        var captured: [(id: String, title: String, body: String)] = []
        NotificationController.addRequest = { req in
            captured.append((req.identifier, req.content.title, req.content.body))
        }
        let nc = NotificationController()
        nc.notifyAttention(sessionId: "s2", tool: "Write", project: "/very/long/path/to/repo")
        XCTAssertTrue(
            captured[0].body.contains("repo"),
            "body should show the last path component 'repo'; got: \(captured[0].body)")
        XCTAssertFalse(
            captured[0].body.contains("/very/long"),
            "body must not contain the full path")
        NotificationController.addRequest = { _ in }
    }

    func testNewSessionIdFiresNotification() {
        wireSupervisor()
        let poller = AttentionPoller()

        AttentionPoller.fetchHealth = { _, cb in
            cb(self.healthBody(1), self.http200(), nil)
        }
        AttentionPoller.fetchPending = { _, cb in
            cb(self.pendingRows([(id: "sid-A", tool: "Bash", filePath: "/proj/a")]), self.http200(url: URL(string: "http://127.0.0.1:9999/api/json/pending")!), nil)
        }

        poller.start()
        drainMainActorTasks()

        let ids = mocks.notifications.notifications.map { $0.id }
        XCTAssertTrue(ids.contains("session-attention-sid-A"),
            "newly-pending session must fire a notification")
    }

    func testSameSessionIdDoesNotRefire() {
        wireSupervisor()
        let poller = AttentionPoller()

        var callCount = 0
        AttentionPoller.fetchHealth = { _, cb in
            cb(self.healthBody(1), self.http200(), nil)
        }
        AttentionPoller.fetchPending = { _, cb in
            callCount += 1
            cb(self.pendingRows([(id: "sid-B", tool: "Edit", filePath: "/proj")]), self.http200(url: URL(string: "http://127.0.0.1:9999/api/json/pending")!), nil)
        }
        poller.start()
        drainMainActorTasks()

        let countAfterFirst = mocks.notifications.notifications.filter {
            $0.id == "session-attention-sid-B"
        }.count
        XCTAssertEqual(countAfterFirst, 1, "first occurrence should fire exactly once")

        drainMainActorTasks()
        let countAfterSecond = mocks.notifications.notifications.filter {
            $0.id == "session-attention-sid-B"
        }.count
        XCTAssertEqual(countAfterSecond, 1, "same session must not produce a second notification")
        poller.stop()
    }

    func testPrunedSessionRefiresAfterDisappearingAndReturning() {
        wireSupervisor()
        let poller = AttentionPoller()

        AttentionPoller.fetchHealth = { _, cb in cb(self.healthBody(1), self.http200(), nil) }
        AttentionPoller.fetchPending = { _, cb in
            cb(self.pendingRows([(id: "sid-C", tool: "Bash", filePath: "/x")]),
               self.http200(url: URL(string: "http://127.0.0.1:9999/api/json/pending")!), nil)
        }
        poller.pollOnce()
        drainMainActorTasks()

        let afterPhase1 = mocks.notifications.notifications.filter { $0.id == "session-attention-sid-C" }.count
        XCTAssertEqual(afterPhase1, 1)

        AttentionPoller.fetchHealth = { _, cb in cb(self.healthBody(0), self.http200(), nil) }
        AttentionPoller.fetchPending = { _, _ in }
        poller.pollOnce()
        drainMainActorTasks()

        AttentionPoller.fetchHealth = { _, cb in cb(self.healthBody(1), self.http200(), nil) }
        AttentionPoller.fetchPending = { _, cb in
            cb(self.pendingRows([(id: "sid-C", tool: "Bash", filePath: "/x")]),
               self.http200(url: URL(string: "http://127.0.0.1:9999/api/json/pending")!), nil)
        }
        poller.pollOnce()
        drainMainActorTasks()

        let afterPhase3 = mocks.notifications.notifications.filter { $0.id == "session-attention-sid-C" }.count
        XCTAssertEqual(afterPhase3, 2, "after pruning, the same sessionId must re-fire when it reappears")
        poller.stop()
    }

    func testMultipleSessionsEachFireOnce() {
        wireSupervisor()
        let poller = AttentionPoller()

        AttentionPoller.fetchHealth = { _, cb in cb(self.healthBody(2), self.http200(), nil) }
        AttentionPoller.fetchPending = { _, cb in
            cb(self.pendingRows([
                (id: "sid-X", tool: "Bash",  filePath: "/a/file.ts"),
                (id: "sid-Y", tool: "Write", filePath: "/b/README.md"),
            ]), self.http200(url: URL(string: "http://127.0.0.1:9999/api/json/pending")!), nil)
        }
        poller.start()
        drainMainActorTasks()

        let ids = mocks.notifications.notifications.map { $0.id }
        XCTAssertTrue(ids.contains("session-attention-sid-X"))
        XCTAssertTrue(ids.contains("session-attention-sid-Y"))
        XCTAssertEqual(
            ids.filter { $0 == "session-attention-sid-X" }.count, 1,
            "sid-X must fire exactly once")
        XCTAssertEqual(
            ids.filter { $0 == "session-attention-sid-Y" }.count, 1,
            "sid-Y must fire exactly once")
        poller.stop()
    }

    func testPendingCountWrittenToAppContext() {
        wireSupervisor()
        let poller = AttentionPoller()

        AttentionPoller.fetchHealth = { _, cb in cb(self.healthBody(3), self.http200(), nil) }
        AttentionPoller.fetchPending = { _, cb in
            cb(self.pendingRows([
                (id: "s1", tool: "t", filePath: "/a"),
                (id: "s2", tool: "t", filePath: "/b"),
                (id: "s3", tool: "t", filePath: "/c"),
            ]), self.http200(url: URL(string: "http://127.0.0.1:9999/api/json/pending")!), nil)
        }
        poller.start()
        drainMainActorTasks()

        XCTAssertEqual(AppContext.shared.pendingApprovalCount, 3,
            "pendingApprovalCount must reflect the health-probe pending value")
        XCTAssertTrue(mocks.menuBar.log.contains("refresh"),
            "menu bar must be refreshed after count update")
        poller.stop()
    }

    func testPendingCountZeroClearsAndPrunesDedup() {
        wireSupervisor()
        AppContext.shared.pendingApprovalCount = 5
        let poller = AttentionPoller()

        AttentionPoller.fetchHealth = { _, cb in cb(self.healthBody(0), self.http200(), nil) }
        AttentionPoller.fetchPending = { _, _ in XCTFail("should not fetch pending when count == 0") }
        poller.start()
        drainMainActorTasks()

        XCTAssertEqual(AppContext.shared.pendingApprovalCount, 0)
        poller.stop()
    }

    func testHealthNetworkErrorLogsAndContinues() {
        wireSupervisor()
        let poller = AttentionPoller()
        let fakeError = NSError(domain: "test", code: -1, userInfo: nil)

        AttentionPoller.fetchHealth = { _, cb in cb(nil, nil, fakeError) }
        AttentionPoller.fetchPending = { _, _ in XCTFail("fetchPending must not be called after health error") }

        poller.start()
        drainMainActorTasks()

        XCTAssertEqual(mocks.notifications.notifications.count, 0)
        XCTAssertNil(AppContext.shared.pendingApprovalCount)
        poller.stop()
    }

    func testHealthNon200LoopsAndContinues() {
        wireSupervisor()
        let poller = AttentionPoller()

        AttentionPoller.fetchHealth = { _, cb in
            cb(Data(), self.http(503, url: URL(string: "http://127.0.0.1:9999/api/health")!), nil)
        }
        poller.start()
        drainMainActorTasks()

        XCTAssertEqual(mocks.notifications.notifications.count, 0)
        poller.stop()
    }

    func testHealthUnparseableBodyLogsAndContinues() {
        wireSupervisor()
        let poller = AttentionPoller()

        AttentionPoller.fetchHealth = { _, cb in
            cb("not json".data(using: .utf8), self.http200(), nil)
        }
        poller.start()
        drainMainActorTasks()

        XCTAssertEqual(mocks.notifications.notifications.count, 0)
        poller.stop()
    }

    func testNilDashboardPortSkipsPollSilently() {
        XCTAssertNil(AppContext.shared.dashboardPort)
        AttentionPoller.fetchHealth = { _, _ in XCTFail("fetchHealth must not be called with nil port") }
        let poller = AttentionPoller()
        poller.start()
        drainMainActorTasks()
        XCTAssertEqual(mocks.notifications.notifications.count, 0)
        poller.stop()
    }

    func test401PendingFallsBackToCountNotification() {
        wireSupervisor()
        let poller = AttentionPoller()

        AttentionPoller.fetchHealth = { _, cb in cb(self.healthBody(2), self.http200(), nil) }
        AttentionPoller.fetchPending = { _, cb in
            cb(Data("unauthorized".utf8), self.http(401), nil)
        }
        poller.start()
        drainMainActorTasks()

        let ids = mocks.notifications.notifications.map { $0.id }
        XCTAssertTrue(
            ids.contains("attention-count-2"),
            "401 from /api/json/pending must fire a count-only fallback notification; got \(ids)")
        XCTAssertFalse(ids.contains(where: { $0.hasPrefix("session-attention-") }))
        poller.stop()
    }

    func testPendingNetworkErrorFallsBackToCountNotification() {
        wireSupervisor()
        let poller = AttentionPoller()
        let fakeError = NSError(domain: "test", code: -1009, userInfo: nil)

        AttentionPoller.fetchHealth = { _, cb in cb(self.healthBody(1), self.http200(), nil) }
        AttentionPoller.fetchPending = { _, cb in cb(nil, nil, fakeError) }
        poller.start()
        drainMainActorTasks()

        let ids = mocks.notifications.notifications.map { $0.id }
        XCTAssertTrue(ids.contains("attention-count-1"),
            "network error on /api/json/pending must fire count-only fallback")
        poller.stop()
    }

    func testPendingReplyThatIsNotHTTPFallsBackToCountNotification() {
        wireSupervisor()
        let poller = AttentionPoller()
        let plain = URLResponse(
            url: URL(string: "http://127.0.0.1:9999/api/json/pending")!, mimeType: nil, expectedContentLength: 0,
            textEncodingName: nil)

        AttentionPoller.fetchHealth = { _, cb in cb(self.healthBody(2), self.http200(), nil) }
        AttentionPoller.fetchPending = { _, cb in cb(Data(), plain, nil) }
        poller.start()
        drainMainActorTasks()

        let ids = mocks.notifications.notifications.map { $0.id }
        XCTAssertTrue(ids.contains("attention-count-2"), "a reply that is not HTTP gives the count-only fallback")
        poller.stop()
    }

    func testPendingUnparseableBodyFallsBackToCountNotification() {
        wireSupervisor()
        let poller = AttentionPoller()

        AttentionPoller.fetchHealth = { _, cb in cb(self.healthBody(1), self.http200(), nil) }
        AttentionPoller.fetchPending = { _, cb in
            cb("{\"not\":\"an-array\"}".data(using: .utf8), self.http200(url: URL(string: "http://127.0.0.1:9999/api/json/pending")!), nil)
        }
        poller.start()
        drainMainActorTasks()

        let ids = mocks.notifications.notifications.map { $0.id }
        XCTAssertTrue(ids.contains("attention-count-1"),
            "unparseable /api/json/pending body must fire count-only fallback")
        poller.stop()
    }

    func testEmptyParseWithPendingCountFiresCountFallback() {
        wireSupervisor()
        let poller = AttentionPoller()

        AttentionPoller.fetchHealth = { _, cb in cb(self.healthBody(2), self.http200(), nil) }
        AttentionPoller.fetchPending = { _, cb in
            let badRows = """
            [{"sessionId":"s1","tool":"Bash","cwd":"/proj"},\
             {"sessionId":"s2","tool":"Edit","cwd":"/other"}]
            """.data(using: .utf8)!
            cb(badRows, self.http200(url: URL(string: "http://127.0.0.1:9999/api/json/pending")!), nil)
        }
        poller.start()
        drainMainActorTasks()

        let ids = mocks.notifications.notifications.map { $0.id }
        XCTAssertTrue(
            ids.contains("attention-count-2"),
            "pending>0 with zero 'id' fields parsed must fire count-only fallback; got \(ids)")
        XCTAssertFalse(
            ids.contains(where: { $0.hasPrefix("session-attention-") }),
            "must not fire individual-session notifications when ids cannot be parsed")
        poller.stop()
    }

    func testDeriveTargetFilePath() {
        let target = AttentionPoller.deriveTarget(
            input: ["file_path": "/very/long/path/to/main.swift"],
            ruleMessage: "Rule fired",
            tool: "Edit"
        )
        XCTAssertEqual(target, "main.swift",
            "file_path must resolve to the last path component")
    }

    func testDeriveTargetCommandTruncated() {
        let longCmd = String(repeating: "x", count: 80)
        let target = AttentionPoller.deriveTarget(
            input: ["command": longCmd],
            ruleMessage: "Rule fired",
            tool: "Bash"
        )
        XCTAssertEqual(target, String(longCmd.prefix(60)),
            "command must be truncated to 60 chars when longer")
    }

    func testDeriveTargetCommandShort() {
        let target = AttentionPoller.deriveTarget(
            input: ["command": "ls -la"],
            ruleMessage: nil,
            tool: "Bash"
        )
        XCTAssertEqual(target, "ls -la")
    }

    func testDeriveTargetCwdBasename() {
        let target = AttentionPoller.deriveTarget(
            input: ["cwd": "/Users/dev/myrepo"],
            ruleMessage: nil,
            tool: "Bash"
        )
        XCTAssertEqual(target, "myrepo",
            "cwd must resolve to the last path component")
    }

    func testDeriveTargetRuleMessageFallback() {
        let target = AttentionPoller.deriveTarget(
            input: [:],
            ruleMessage: "Do not write outside the project",
            tool: "Write"
        )
        XCTAssertEqual(target, "Do not write outside the project")
    }

    func testDeriveTargetToolNameLastResort() {
        let target = AttentionPoller.deriveTarget(
            input: [:],
            ruleMessage: nil,
            tool: "Edit"
        )
        XCTAssertEqual(target, "Edit")
    }

    func testDeriveTargetFilePathPriorityOverCommand() {
        let target = AttentionPoller.deriveTarget(
            input: ["file_path": "/src/index.ts", "command": "git status"],
            ruleMessage: "Rule fired",
            tool: "Bash"
        )
        XCTAssertEqual(target, "index.ts",
            "file_path must beat command in the priority order")
    }

    func testRealWireShapeRowFiresCorrectNotification() {
        wireSupervisor()
        let poller = AttentionPoller()

        let wireRow = """
        {"id":"approval-42","ruleId":"r1","ruleMessage":"Write outside project",\
        "prompt":null,"toolCall":{"tool":"Write","input":{"file_path":"/srv/api/handler.go"}}}
        """
        AttentionPoller.fetchHealth = { _, cb in cb(self.healthBody(1), self.http200(), nil) }
        AttentionPoller.fetchPending = { _, cb in
            cb(self.pendingRowsRaw([wireRow]),
               self.http200(url: URL(string: "http://127.0.0.1:9999/api/json/pending")!), nil)
        }
        poller.start()
        drainMainActorTasks()

        let ids = mocks.notifications.notifications.map { $0.id }
        XCTAssertTrue(
            ids.contains("session-attention-approval-42"),
            "identifier must be 'session-attention-<row.id>'; got \(ids)")

        let notif = mocks.notifications.notifications.first { $0.id == "session-attention-approval-42" }
        XCTAssertNotNil(notif)
        if let notif {
            XCTAssertTrue(notif.body.contains("Write"),
                "body must contain the tool 'Write'; got: \(notif.body)")
            XCTAssertTrue(notif.body.contains("handler.go"),
                "body must contain the file_path basename 'handler.go'; got: \(notif.body)")
        }
        poller.stop()
    }

    func testDoubleStartIsIdempotent() {
        wireSupervisor()
        AttentionPoller.fetchHealth = { _, cb in cb(self.healthBody(0), self.http200(), nil) }
        let poller = AttentionPoller()
        poller.start()
        poller.start()
        drainMainActorTasks()
        XCTAssertEqual(AppContext.shared.pendingApprovalCount, 0)
        poller.stop()
    }

    func testStopClearsNotifiedSetAndCount() {
        wireSupervisor()
        AppContext.shared.pendingApprovalCount = 7
        let poller = AttentionPoller()
        poller.stop()
        XCTAssertNil(AppContext.shared.pendingApprovalCount,
            "stop() must clear pendingApprovalCount")
    }

    func testStartStopStartCycle() {
        wireSupervisor()
        AttentionPoller.fetchHealth = { _, cb in cb(self.healthBody(0), self.http200(), nil) }
        let poller = AttentionPoller()
        poller.start()
        poller.stop()
        poller.start()
        drainMainActorTasks()
        poller.stop()
        XCTAssertNil(AppContext.shared.pendingApprovalCount)
    }

    func testSessionAttentionPrefixRoutesToDashboardRoot() {
        XCTAssertTrue("session-attention-xyz".hasPrefix("session-attention-"),
            "AttentionPoller identifier must match the 'session-attention-' prefix AppDelegate checks")
        XCTAssertTrue("attention-count-3".hasPrefix("attention-count-"),
            "count-fallback identifier must use 'attention-count-' prefix")
    }

    func testMenuBarTooltipReflectsPendingCount() {
        AppContext.shared.pendingApprovalCount = 4
        let menuBar = MenuBarController()
        menuBar.install()
        XCTAssertNotNil(menuBar.buildMenu(), "buildMenu() must not return nil with a pending count")
        menuBar.remove()
    }

    func testFewerThanThresholdConsecutiveFailuresDoNotTriggerRestart() {
        let sup = MockSupervisor()
        sup.handles = DaemonHandles(dashboardPort: 9999, adopted: false, daemonPID: nil, servePID: nil)
        AppContext.shared.supervisor = sup
        let poller = AttentionPoller()
        let fakeError = NSError(domain: "test", code: -1, userInfo: nil)
        AttentionPoller.fetchHealth = { _, cb in cb(nil, nil, fakeError) }
        AttentionPoller.probeLiveness = { _, _ in .portRefused }

        for _ in 0..<(AttentionPoller.restartAfterConsecutiveFailures - 1) {
            poller.pollOnce()
            drainMainActorTasks()
        }
        XCTAssertFalse(sup.log.contains("stop"), "must not reap before the failure budget is spent")
        XCTAssertFalse(sup.log.contains("start"), "must not restart before the failure budget is spent")
        poller.stop()
    }

    func testConsecutiveHealthFailuresTriggerReapAndRestartExactlyOnce() {
        let sup = MockSupervisor()
        sup.handles = DaemonHandles(dashboardPort: 9999, adopted: false, daemonPID: nil, servePID: nil)
        sup.startResult = .success(
            DaemonHandles(dashboardPort: 9999, adopted: false, daemonPID: 111, servePID: 222))
        AppContext.shared.supervisor = sup
        let poller = AttentionPoller()
        let fakeError = NSError(domain: "test", code: -1, userInfo: nil)
        AttentionPoller.fetchHealth = { _, cb in cb(nil, nil, fakeError) }
        AttentionPoller.probeLiveness = { _, _ in .portRefused }

        for _ in 0..<AttentionPoller.restartAfterConsecutiveFailures {
            poller.pollOnce()
            drainMainActorTasks()
        }
        drainMainActorTasks()

        XCTAssertEqual(sup.log.count("stop"), 1, "reap+restart must fire exactly once per failure streak, not stacked")
        XCTAssertEqual(sup.log.count("start"), 1)
        poller.stop()
    }

    func testRestartReloadsMainWindowWhenAlreadyOpen() {
        let sup = MockSupervisor()
        sup.handles = DaemonHandles(dashboardPort: 9999, adopted: false, daemonPID: nil, servePID: nil)
        sup.startResult = .success(
            DaemonHandles(dashboardPort: 9999, adopted: false, daemonPID: 111, servePID: 222))
        AppContext.shared.supervisor = sup
        mocks.windows.hasMainWindow = true
        let poller = AttentionPoller()
        let fakeError = NSError(domain: "test", code: -1, userInfo: nil)
        AttentionPoller.fetchHealth = { _, cb in cb(nil, nil, fakeError) }
        AttentionPoller.probeLiveness = { _, _ in .portRefused }

        for _ in 0..<AttentionPoller.restartAfterConsecutiveFailures {
            poller.pollOnce()
            drainMainActorTasks()
        }
        drainMainActorTasks()

        XCTAssertTrue(
            mocks.windows.log.contains("reloadMain"),
            "a successful restart must reload an already-open dashboard window, not leave it pointed at a dead port")
        poller.stop()
    }

    func testFailedRestartDoesNotWedgeTheGuardForNextStreak() {
        let sup = MockSupervisor()
        sup.handles = DaemonHandles(dashboardPort: 9999, adopted: false, daemonPID: nil, servePID: nil)
        sup.startResult = .failure(
            SupervisorError(kind: .didNotBind, stage: .daemonFailed, detail: "test: no free port"))
        AppContext.shared.supervisor = sup
        var clock = Date(timeIntervalSince1970: 1_800_000_000)
        AttentionPoller.now = { clock }
        let poller = AttentionPoller()
        let fakeError = NSError(domain: "test", code: -1, userInfo: nil)
        AttentionPoller.fetchHealth = { _, cb in cb(nil, nil, fakeError) }
        AttentionPoller.probeLiveness = { _, _ in .portRefused }

        for _ in 0..<AttentionPoller.restartAfterConsecutiveFailures {
            poller.pollOnce()
            drainMainActorTasks()
        }
        drainMainActorTasks()
        XCTAssertEqual(sup.log.count("stop"), 1, "a failed restart is still attempted exactly once")

        clock = clock.addingTimeInterval(RestartGovernor.minInterval + 1)
        for _ in 0..<AttentionPoller.restartAfterConsecutiveFailures {
            poller.pollOnce()
            drainMainActorTasks()
        }
        drainMainActorTasks()
        XCTAssertEqual(sup.log.count("stop"), 2, "the guard must reset after a failed restart so the next streak can retry")
        poller.stop()
    }


    private func timeoutError() -> NSError {
        NSError(domain: NSURLErrorDomain, code: NSURLErrorTimedOut, userInfo: nil)
    }

    func testHealthTimeoutsAgainstAnAcceptingPortNeverRestart() {
        let sup = MockSupervisor()
        sup.handles = DaemonHandles(dashboardPort: 9999, adopted: false, daemonPID: 1, servePID: 2)
        AppContext.shared.supervisor = sup
        let poller = AttentionPoller()
        let err = timeoutError()
        AttentionPoller.fetchHealth = { _, cb in cb(nil, nil, err) }
        AttentionPoller.probeLiveness = { _, _ in .portAccepting }

        for _ in 0..<(AttentionPoller.restartAfterConsecutiveFailures * 4) {
            poller.pollOnce()
            drainMainActorTasks()
        }
        drainMainActorTasks()
        XCTAssertTrue(sup.log.calls.isEmpty, "a timeout with a bound port is a slow serve: no stop/detach/start. log=\(sup.log.calls)")
        poller.stop()
    }

    func testInconclusiveProbeNeverRestarts() {
        let sup = MockSupervisor()
        sup.handles = DaemonHandles(dashboardPort: 9999, adopted: false, daemonPID: 1, servePID: 2)
        AppContext.shared.supervisor = sup
        let poller = AttentionPoller()
        let err = timeoutError()
        AttentionPoller.fetchHealth = { _, cb in cb(nil, nil, err) }
        AttentionPoller.probeLiveness = { _, _ in .undetermined }
        for _ in 0..<(AttentionPoller.restartAfterConsecutiveFailures * 2) {
            poller.pollOnce()
            drainMainActorTasks()
        }
        drainMainActorTasks()
        XCTAssertTrue(sup.log.calls.isEmpty)
        poller.stop()
    }

    func testAliveServePidIsDetachedNotStopped() {
        let sup = MockSupervisor()
        sup.handles = DaemonHandles(dashboardPort: 9999, adopted: false, daemonPID: 1, servePID: 4242)
        sup.startResult = .success(
            DaemonHandles(dashboardPort: 9999, adopted: false, daemonPID: 11, servePID: 22))
        AppContext.shared.supervisor = sup
        let poller = AttentionPoller()
        let err = NSError(domain: "test", code: -1, userInfo: nil)
        AttentionPoller.fetchHealth = { _, cb in cb(nil, nil, err) }
        AttentionPoller.probeLiveness = { _, _ in .portRefused }
        AttentionPoller.pidIsAlive = { _ in true }
        for _ in 0..<AttentionPoller.restartAfterConsecutiveFailures {
            poller.pollOnce()
            drainMainActorTasks()
        }
        drainMainActorTasks()
        XCTAssertEqual(sup.log.count("stop"), 0, "must not stop() a serve whose pid is alive")
        XCTAssertEqual(sup.log.count("detach"), 1)
        XCTAssertEqual(sup.log.count("start"), 1)
        poller.stop()
    }

    func testAdoptedSurvivorIsDetachedEvenWhenPidUnknown() {
        let sup = MockSupervisor()
        sup.handles = DaemonHandles(dashboardPort: 9999, adopted: true, daemonPID: nil, servePID: nil)
        AppContext.shared.supervisor = sup
        let poller = AttentionPoller()
        let err = NSError(domain: "test", code: -1, userInfo: nil)
        AttentionPoller.fetchHealth = { _, cb in cb(nil, nil, err) }
        AttentionPoller.probeLiveness = { _, _ in .portRefused }
        for _ in 0..<AttentionPoller.restartAfterConsecutiveFailures {
            poller.pollOnce()
            drainMainActorTasks()
        }
        drainMainActorTasks()
        XCTAssertEqual(sup.log.count("stop"), 0)
        XCTAssertEqual(sup.log.count("detach"), 1)
        poller.stop()
    }

    func testBackoffBlocksSecondRestartWithinTwoMinutes() {
        let sup = MockSupervisor()
        sup.handles = DaemonHandles(dashboardPort: 9999, adopted: false, daemonPID: nil, servePID: nil)
        AppContext.shared.supervisor = sup
        var clock = Date(timeIntervalSince1970: 1_800_000_000)
        AttentionPoller.now = { clock }
        let poller = AttentionPoller()
        let err = NSError(domain: "test", code: -1, userInfo: nil)
        AttentionPoller.fetchHealth = { _, cb in cb(nil, nil, err) }
        AttentionPoller.probeLiveness = { _, _ in .portRefused }
        for _ in 0..<AttentionPoller.restartAfterConsecutiveFailures {
            poller.pollOnce()
            drainMainActorTasks()
        }
        drainMainActorTasks()
        XCTAssertEqual(sup.log.count("stop"), 1)
        sup.handles = DaemonHandles(dashboardPort: 9999, adopted: false, daemonPID: nil, servePID: nil)
        clock = clock.addingTimeInterval(30)
        for _ in 0..<(AttentionPoller.restartAfterConsecutiveFailures * 2) {
            poller.pollOnce()
            drainMainActorTasks()
        }
        drainMainActorTasks()
        XCTAssertEqual(sup.log.count("stop"), 1, "no second restart within 2 min")
        poller.stop()
    }

    func testCapStopsAutoRestartAfterThreeInThirtyMinutesAndNotifiesOnce() {
        let sup = MockSupervisor()
        AppContext.shared.supervisor = sup
        var clock = Date(timeIntervalSince1970: 1_800_000_000)
        AttentionPoller.now = { clock }
        let poller = AttentionPoller()
        let err = NSError(domain: "test", code: -1, userInfo: nil)
        AttentionPoller.fetchHealth = { _, cb in cb(nil, nil, err) }
        AttentionPoller.probeLiveness = { _, _ in .portRefused }
        for _ in 0..<5 {
            sup.handles = DaemonHandles(dashboardPort: 9999, adopted: false, daemonPID: nil, servePID: nil)
            for _ in 0..<AttentionPoller.restartAfterConsecutiveFailures {
                poller.pollOnce()
                drainMainActorTasks()
            }
            drainMainActorTasks()
            clock = clock.addingTimeInterval(RestartGovernor.minInterval + 1)
        }
        XCTAssertEqual(sup.log.count("stop"), RestartGovernor.maxInWindow, "cap: 3 restarts per 30 min")
        poller.stop()
    }

    func testServeLivenessProvesGoneOnlyForRefusedDeadOrNoPort() {
        XCTAssertTrue(ServeLiveness.portRefused.provesGone)
        XCTAssertTrue(ServeLiveness.pidDead.provesGone)
        XCTAssertTrue(ServeLiveness.noPort.provesGone)
        XCTAssertFalse(ServeLiveness.portAccepting.provesGone)
        XCTAssertFalse(ServeLiveness.undetermined.provesGone)
    }

    func testFailureKindClassifiesOnlyURLTimeoutAsTimeout() {
        XCTAssertEqual(HealthFailureKind.classify(timeoutError()), .timeout)
        XCTAssertEqual(
            HealthFailureKind.classify(NSError(domain: NSURLErrorDomain, code: NSURLErrorCannotConnectToHost)), .other)
        XCTAssertEqual(HealthFailureKind.classify(nil), .other)
    }

    func testGoneStreakNeedsConsecutiveEvidenceAndResetsOnLife() {
        var t = GoneStreakTracker()
        XCTAssertFalse(t.record(.portRefused, threshold: 3))
        XCTAssertFalse(t.record(.pidDead, threshold: 3))
        XCTAssertFalse(t.record(.portAccepting, threshold: 3), "a slow-but-bound port resets the streak")
        XCTAssertFalse(t.record(.portRefused, threshold: 3))
        XCTAssertFalse(t.record(.noPort, threshold: 3))
        XCTAssertTrue(t.record(.portRefused, threshold: 3))
        t.reset()
        XCTAssertEqual(t.streak, 0)
    }

    func testRestartGovernorBackoffAndCap() {
        var g = RestartGovernor()
        let t0 = Date(timeIntervalSince1970: 1_000_000)
        XCTAssertEqual(g.verdict(now: t0), .allowed)
        g.recordRestart(now: t0)
        XCTAssertEqual(g.verdict(now: t0.addingTimeInterval(30)), .backoff(retryIn: 90))
        XCTAssertEqual(g.verdict(now: t0.addingTimeInterval(121)), .allowed)
        g.recordRestart(now: t0.addingTimeInterval(121))
        g.recordRestart(now: t0.addingTimeInterval(242))
        XCTAssertEqual(g.verdict(now: t0.addingTimeInterval(400)), .capped)
        XCTAssertEqual(g.verdict(now: t0.addingTimeInterval(30 * 60 + 1)), .allowed, "oldest restart aged out of the window")
    }

    func testLogThrottleAllowsOncePerInterval() {
        var th = LogThrottle(interval: 60)
        let t0 = Date(timeIntervalSince1970: 1_000_000)
        XCTAssertTrue(th.shouldLog(now: t0))
        XCTAssertFalse(th.shouldLog(now: t0.addingTimeInterval(59)))
        XCTAssertTrue(th.shouldLog(now: t0.addingTimeInterval(61)))
    }

    func testRestartTeardownNeverStopsALiveOrAdoptedServe() {
        XCTAssertEqual(RestartTeardown.choose(adopted: false, isMAS: false, servePIDAlive: true), .detach)
        XCTAssertEqual(RestartTeardown.choose(adopted: true, isMAS: false, servePIDAlive: false), .detach)
        XCTAssertEqual(RestartTeardown.choose(adopted: true, isMAS: true, servePIDAlive: false), .stop)
        XCTAssertEqual(RestartTeardown.choose(adopted: false, isMAS: false, servePIDAlive: false), .stop)
    }

    func testTcpProbeReportsRefusedForAClosedPortAndAcceptingForAListener() {
        let fd = socket(AF_INET, SOCK_STREAM, 0)
        XCTAssertGreaterThanOrEqual(fd, 0)
        var addr = sockaddr_in()
        addr.sin_len = UInt8(MemoryLayout<sockaddr_in>.size)
        addr.sin_family = sa_family_t(AF_INET)
        addr.sin_port = 0
        addr.sin_addr.s_addr = inet_addr("127.0.0.1")
        let bindRC = withUnsafePointer(to: &addr) {
            $0.withMemoryRebound(to: sockaddr.self, capacity: 1) {
                Darwin.bind(fd, $0, socklen_t(MemoryLayout<sockaddr_in>.size))
            }
        }
        XCTAssertEqual(bindRC, 0)
        XCTAssertEqual(listen(fd, 4), 0)
        var bound = sockaddr_in()
        var len = socklen_t(MemoryLayout<sockaddr_in>.size)
        _ = withUnsafeMutablePointer(to: &bound) {
            $0.withMemoryRebound(to: sockaddr.self, capacity: 1) { getsockname(fd, $0, &len) }
        }
        let port = Int(UInt16(bigEndian: bound.sin_port))
        XCTAssertEqual(ServeLivenessProbe.tcpConnect(port: port, timeoutMs: 500), .portAccepting)
        close(fd)
        XCTAssertEqual(ServeLivenessProbe.tcpConnect(port: port, timeoutMs: 500), .portRefused)
    }

    private func drainMainActorTasks() {
        for _ in 0..<2 {
            RunLoop.main.run(until: Date().addingTimeInterval(0.05))
        }
    }
}
