import Foundation
import XCTest

@testable import SigmaShakeDesktop

#if !MAS_BUILD

@MainActor
final class UpdaterControllerCoverageTests: SSDTestCase {

    @discardableResult
    private func waitUntil(timeout: TimeInterval = 2.0, _ predicate: () -> Bool) -> Bool {
        let deadline = Date().addingTimeInterval(timeout)
        while Date() < deadline {
            if predicate() { return true }
            RunLoop.current.run(until: Date().addingTimeInterval(0.02))
        }
        return predicate()
    }

    private func readTodayLog() -> String {
        (try? String(contentsOfFile: Log.todayLogPath(), encoding: .utf8)) ?? ""
    }

    func testNotifyDesktopUpdateSkipsWhenPortUnknown() {
        XCTAssertNil(AppContext.shared.dashboardPort)
        UpdaterController.notifyDesktopUpdate(hash: "abc123", version: "1.2.3")
        XCTAssertTrue(
            waitUntil {
                self.readTodayLog().contains(
                    "updater: notifyDesktopUpdate skipped — daemon port unknown")
            }, "with no daemon port, notifyDesktopUpdate must log the skip and not POST")
    }

    func testNotifyDesktopUpdatePostsToLocalDaemon() throws {
        var hits: [(method: String, path: String)] = []
        let lock = NSLock()
        let server = try XCTUnwrap(
            LocalHTTPServer { method, path in
                lock.lock()
                hits.append((method, path))
                lock.unlock()
                return (200, "{}")
            }, "failed to bind loopback HTTP server")
        defer { server.stop() }

        sandbox.writeDashboardToken("tok-update-9")

        let mock = MockSupervisor()
        mock.handles = DaemonHandles(
            dashboardPort: server.port, adopted: false, daemonPID: 1, servePID: 2)
        AppContext.shared.supervisor = mock
        XCTAssertEqual(AppContext.shared.dashboardPort, server.port)

        UpdaterController.notifyDesktopUpdate(hash: "deadbeef", version: "9.9.9")

        let landed = waitUntil {
            lock.lock(); defer { lock.unlock() }
            return hits.contains { $0.method == "POST" && $0.path.hasPrefix("/api/notify-desktop-update") }
        }
        XCTAssertTrue(landed, "notifyDesktopUpdate must POST to /api/notify-desktop-update; saw \(hits)")

        lock.lock()
        let post = hits.first { $0.method == "POST" }
        lock.unlock()
        XCTAssertTrue(
            post?.path.contains("token=tok-update-9") ?? false,
            "the request URL should carry the dashboard token query; got \(String(describing: post?.path))")
    }

    func testNotifyDesktopUpdatePostsWithoutTokenWhenNoneSet() throws {
        var hits: [(method: String, path: String)] = []
        let lock = NSLock()
        let server = try XCTUnwrap(
            LocalHTTPServer { method, path in
                lock.lock(); hits.append((method, path)); lock.unlock()
                return (200, "{}")
            })
        defer { server.stop() }

        let mock = MockSupervisor()
        mock.handles = DaemonHandles(
            dashboardPort: server.port, adopted: true, daemonPID: 10, servePID: 20)
        AppContext.shared.supervisor = mock

        UpdaterController.notifyDesktopUpdate(hash: "h", version: "")

        let landed = waitUntil {
            lock.lock(); defer { lock.unlock() }
            return hits.contains { $0.method == "POST" }
        }
        XCTAssertTrue(landed, "notifyDesktopUpdate must POST even with no token; saw \(hits)")
        lock.lock()
        let post = hits.first { $0.method == "POST" }
        lock.unlock()
        XCTAssertFalse(
            post?.path.contains("token=") ?? true,
            "with no token file the URL must not carry a token query; got \(String(describing: post?.path))")
    }

    func testNotifyDesktopUpdateToleratesEmptyHashAndVersion() throws {
        var posted = false
        let lock = NSLock()
        let server = try XCTUnwrap(
            LocalHTTPServer { method, _ in
                if method == "POST" { lock.lock(); posted = true; lock.unlock() }
                return (200, "{}")
            })
        defer { server.stop() }

        let mock = MockSupervisor()
        mock.handles = DaemonHandles(
            dashboardPort: server.port, adopted: false, daemonPID: 1, servePID: 2)
        AppContext.shared.supervisor = mock

        UpdaterController.notifyDesktopUpdate(hash: "", version: "")
        XCTAssertTrue(
            waitUntil { lock.lock(); defer { lock.unlock() }; return posted },
            "empty hash/version must still produce a dispatched POST")
    }

    private func updateStatePath() -> String {
        sandbox.path("desktop-update-state.json")
    }

    func testRecordUpdateStateWritesFile() {
        XCTAssertFalse(FileManager.default.fileExists(atPath: updateStatePath()))
        UpdaterController.recordUpdateState(hash: "1.2.3", version: "1.2.3")
        XCTAssertTrue(FileManager.default.fileExists(atPath: updateStatePath()))
    }

    func testRecordUpdateStateContainsExpectedFields() throws {
        UpdaterController.recordUpdateState(hash: "abc123", version: "9.9.9")
        let data = try XCTUnwrap(FileManager.default.contents(atPath: updateStatePath()))
        let obj = try XCTUnwrap(JSONSerialization.jsonObject(with: data) as? [String: Any])
        XCTAssertEqual(obj["notifiedHash"] as? String, "abc123")
        XCTAssertEqual(obj["notifiedVersion"] as? String, "9.9.9")
        let notifiedAt = try XCTUnwrap(obj["notifiedAt"] as? String)
        XCTAssertNotNil(ISO8601DateFormatter().date(from: notifiedAt))
    }

    func testRecordUpdateStateOverwritesPriorState() throws {
        UpdaterController.recordUpdateState(hash: "old", version: "1.0.0")
        UpdaterController.recordUpdateState(hash: "new", version: "2.0.0")
        let data = try XCTUnwrap(FileManager.default.contents(atPath: updateStatePath()))
        let obj = try XCTUnwrap(JSONSerialization.jsonObject(with: data) as? [String: Any])
        XCTAssertEqual(obj["notifiedHash"] as? String, "new")
        XCTAssertEqual(obj["notifiedVersion"] as? String, "2.0.0")
    }

    func testRecordUpdateStateLeavesNoStrayTempFiles() throws {
        UpdaterController.recordUpdateState(hash: "h", version: "v")
        let dirEntries = try FileManager.default.contentsOfDirectory(atPath: sandbox.home)
        XCTAssertFalse(
            dirEntries.contains { $0.hasSuffix(".tmp") },
            "the atomic write must not leave a stray .tmp file; saw \(dirEntries)")
    }

    func testRecordUpdateStateCreatesParentDirectoryWhenMissing() {
        try? FileManager.default.removeItem(atPath: sandbox.home)
        XCTAssertFalse(FileManager.default.fileExists(atPath: sandbox.home))
        UpdaterController.recordUpdateState(hash: "h", version: "v")
        XCTAssertTrue(FileManager.default.fileExists(atPath: updateStatePath()))
    }
}
#endif
