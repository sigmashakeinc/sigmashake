import Foundation
import XCTest

@testable import SigmaShakeDesktop

final class DashboardTokenStrictnessTests: SSDTestCase {
    private let uuid = "123e4567-e89b-12d3-a456-426614174000"

    override func setUpWithError() throws {
        try super.setUpWithError()
        DashboardToken.minimumLength = DashboardToken.defaultMinimumLength
    }

    func testProductMinimumLengthIsThirtyTwo() {
        XCTAssertEqual(DashboardToken.defaultMinimumLength, 32)
    }

    func testAUUIDTokenIsAccepted() {
        sandbox.writeDashboardToken(uuid)
        XCTAssertEqual(DashboardToken.read(), uuid)
    }

    func testALegacyPlainUUIDTokenIsAccepted() {
        sandbox.writeDashboardToken(uuid, legacyPlain: true)
        XCTAssertEqual(DashboardToken.read(), uuid)
    }

    func testAShortTokenIsRefusedAndNoURLCarriesIt() {
        sandbox.writeDashboardToken("short-token")
        XCTAssertEqual(DashboardToken.read(), "")
        let url = "http://127.0.0.1:8765/"
        XCTAssertEqual(DashboardToken.withToken(url), url)
    }

    func testAnEmptyTokenIsRefused() {
        sandbox.write("dashboard.token", "{\"token\":\"\"}")
        XCTAssertEqual(DashboardToken.read(), "")
    }

    func testAMalformedTokenIsRefused() {
        let bad = [
            uuid + " extra",
            uuid + "\n" + uuid,
            uuid + "&admin=1",
            uuid + "%0d%0a",
            String(repeating: "a", count: DashboardToken.maximumLength + 1),
        ]
        for token in bad {
            XCTAssertFalse(DashboardToken.isWellFormed(token), token)
        }
        sandbox.write("dashboard.token", uuid + "&admin=1")
        XCTAssertEqual(DashboardToken.read(), "")
    }

    func testAWorldReadableTokenFileIsSetToPrivateMode() throws {
        let path = sandbox.writeDashboardToken(uuid)
        try FileManager.default.setAttributes([.posixPermissions: 0o644], ofItemAtPath: path)
        XCTAssertEqual(DashboardToken.read(), uuid)
        let mode = try XCTUnwrap(
            (FileManager.default.attributesOfItem(atPath: path)[.posixPermissions] as? NSNumber)?.intValue)
        XCTAssertEqual(mode & 0o077, 0, "group and other bits must be cleared, mode=\(String(mode, radix: 8))")
    }

    func testAFileThatBecomesWorldReadableAgainIsFixedOnTheNextRead() throws {
        let path = sandbox.writeDashboardToken(uuid)
        XCTAssertEqual(DashboardToken.read(), uuid)
        try FileManager.default.setAttributes([.posixPermissions: 0o666], ofItemAtPath: path)
        XCTAssertEqual(DashboardToken.read(), uuid)
        let mode = try XCTUnwrap(
            (FileManager.default.attributesOfItem(atPath: path)[.posixPermissions] as? NSNumber)?.intValue)
        XCTAssertEqual(mode & 0o077, 0)
    }
}
