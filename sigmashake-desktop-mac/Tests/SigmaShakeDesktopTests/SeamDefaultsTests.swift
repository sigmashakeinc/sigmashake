import Foundation
import XCTest

@testable import SigmaShakeDesktop

@MainActor
final class SeamDefaultsTests: SSDTestCase {

    func testTheDefaultFetchReturnsTheBodyOfA200() async throws {
        let server = try XCTUnwrap(LocalHTTPServer { _, _ in (200, "{\"ok\":true}") })
        defer { server.stop() }
        let url = try XCTUnwrap(URL(string: "http://127.0.0.1:\(server.port)/versions"))
        let data = try await RollbackController().fetchData(url)
        XCTAssertEqual(String(decoding: data, as: UTF8.self), "{\"ok\":true}")
    }

    func testTheDefaultFetchRefusesAnErrorStatus() async throws {
        let server = try XCTUnwrap(LocalHTTPServer { _, _ in (503, "down") })
        defer { server.stop() }
        let url = try XCTUnwrap(URL(string: "http://127.0.0.1:\(server.port)/versions"))
        do {
            _ = try await RollbackController().fetchData(url)
            XCTFail("a 503 must fail the fetch")
        } catch let error as RollbackError {
            XCTAssertTrue(error.description.contains("503"), error.description)
        }
    }

    func testTheDefaultDownloadMovesTheBodyToTheDestination() async throws {
        let server = try XCTUnwrap(LocalHTTPServer { _, _ in (200, "dmg-bytes") })
        defer { server.stop() }
        let source = try XCTUnwrap(URL(string: "http://127.0.0.1:\(server.port)/a.dmg"))
        let destination = URL(fileURLWithPath: sandbox.path("a.dmg"))
        try await RollbackController().downloadFile(source, destination)
        XCTAssertEqual(try String(contentsOf: destination, encoding: .utf8), "dmg-bytes")
        try await RollbackController().downloadFile(source, destination)
        XCTAssertEqual(try String(contentsOf: destination, encoding: .utf8), "dmg-bytes")
    }

    func testTheDefaultDownloadRefusesAnErrorStatus() async throws {
        let server = try XCTUnwrap(LocalHTTPServer { _, _ in (404, "none") })
        defer { server.stop() }
        let source = try XCTUnwrap(URL(string: "http://127.0.0.1:\(server.port)/a.dmg"))
        let destination = URL(fileURLWithPath: sandbox.path("missing.dmg"))
        do {
            try await RollbackController().downloadFile(source, destination)
            XCTFail("a 404 must fail the download")
        } catch let error as RollbackError {
            XCTAssertTrue(error.description.contains("404"), error.description)
        }
        XCTAssertFalse(FileManager.default.fileExists(atPath: destination.path))
    }

    func testTheDefaultDownloadsFolderIsCalledDownloads() {
        XCTAssertEqual(RollbackController().downloadsDirectory().lastPathComponent, "Downloads")
    }

    func testTheTextHelpersKeepAKnownValueAndFallBackOtherwise() {
        XCTAssertEqual(DaemonSupervisor.text("v1", or: "?"), "v1")
        XCTAssertEqual(DaemonSupervisor.text(nil, or: "?"), "?")
        XCTAssertEqual(DaemonSupervisor.pidText(77, or: "adopted"), "77")
        XCTAssertEqual(DaemonSupervisor.pidText(nil, or: "adopted"), "adopted")
    }

    func testTheLegacyRawChildLogsAreNamedAndPurged() throws {
        let paths = DaemonSupervisor.legacyChildLogPaths()
        XCTAssertEqual(
            paths.map { ($0 as NSString).lastPathComponent },
            [
                "desktop-ssg-serve.log", "desktop-ssg-serve.log.1",
                "desktop-ssg-daemon.log", "desktop-ssg-daemon.log.1",
            ])
        let fm = FileManager.default
        try fm.createDirectory(
            atPath: (paths[0] as NSString).deletingLastPathComponent, withIntermediateDirectories: true)
        for path in paths { try "Authorization: Bearer abc.def.ghi\n".write(toFile: path, atomically: true, encoding: .utf8) }
        let keep = (paths[0] as NSString).deletingLastPathComponent + "/other.log"
        try "keep".write(toFile: keep, atomically: true, encoding: .utf8)

        DaemonSupervisor.purgeLegacyChildLogs()

        for path in paths { XCTAssertFalse(fm.fileExists(atPath: path), path) }
        XCTAssertTrue(fm.fileExists(atPath: keep), "an unrelated log stays")
        DaemonSupervisor.purgeLegacyChildLogs()
    }

    func testTheDefaultDeliveryCheckRunsTheWorkAfterTheDelay() {
        let ran = expectation(description: "work")
        NotificationController.scheduleOnMainQueue(0.01) { ran.fulfill() }
        wait(for: [ran], timeout: 2)
    }

    func testTheDefaultEvidenceLineGoesToTheDailyLog() {
        let marker = "evidence-line-\(UUID().uuidString)"
        NotificationController.writeEvidenceLine(marker)
        let deadline = Date().addingTimeInterval(3)
        var text = ""
        while Date() < deadline {
            text = (try? String(contentsOfFile: Log.todayLogPath(), encoding: .utf8)) ?? ""
            if text.contains(marker) { break }
            RunLoop.current.run(until: Date().addingTimeInterval(0.02))
        }
        XCTAssertTrue(text.contains(marker))
    }
}
