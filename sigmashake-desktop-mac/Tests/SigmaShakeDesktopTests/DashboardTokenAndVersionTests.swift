import Foundation
import XCTest

@testable import SigmaShakeDesktop

final class DashboardTokenAndVersionTests: SSDTestCase {

    @discardableResult
    private func rewriteTokenWithBumpedMtime(_ contents: String) -> String {
        usleep(40_000)
        let p = sandbox.write("dashboard.token", contents)
        let newer = Date().addingTimeInterval(2)
        try? FileManager.default.setAttributes([.modificationDate: newer], ofItemAtPath: p)
        return p
    }

    func testReadReturnsEmptyWhenNoFile() {
        XCTAssertEqual(DashboardToken.read(), "")
    }

    func testReadReturnsEmptyRepeatedlyWhenMissing() {
        XCTAssertEqual(DashboardToken.read(), "")
        XCTAssertEqual(DashboardToken.read(), "")
    }

    func testReadParsesJSONTokenForm() {
        sandbox.writeDashboardToken("abc")
        XCTAssertEqual(DashboardToken.read(), "abc")
    }

    func testReadJSONFormViaRawWrite() {
        sandbox.write("dashboard.token", "{\"token\":\"json-shaped-9z\"}")
        XCTAssertEqual(DashboardToken.read(), "json-shaped-9z")
    }

    func testReadJSONWithSurroundingWhitespaceIsTrimmedBeforeParse() {
        sandbox.write("dashboard.token", "  \n {\"token\":\"trimmed-tok\"}  \n")
        XCTAssertEqual(DashboardToken.read(), "trimmed-tok")
    }

    func testReadJSONWithExtraKeysStillReadsToken() {
        sandbox.write("dashboard.token", "{\"other\":1,\"token\":\"multi-key-tok\",\"x\":\"y\"}")
        XCTAssertEqual(DashboardToken.read(), "multi-key-tok")
    }

    func testReadLegacyPlainUUIDToken() {
        sandbox.writeDashboardToken("uuid-text", legacyPlain: true)
        XCTAssertEqual(DashboardToken.read(), "uuid-text")
    }

    func testReadLegacyPlainIsTrimmed() {
        sandbox.write("dashboard.token", "  plain-uuid-1234  \n")
        XCTAssertEqual(DashboardToken.read(), "plain-uuid-1234")
    }

    func testReadJSONObjectWithoutTokenKeyIsRejected() {
        sandbox.write("dashboard.token", "  {\"nope\":\"value\"}  ")
        XCTAssertEqual(DashboardToken.read(), "")
    }

    func testReadJSONArrayIsRejected() {
        sandbox.write("dashboard.token", "[\"a\",\"b\"]")
        XCTAssertEqual(DashboardToken.read(), "")
    }

    func testReadJSONTokenNonStringIsRejected() {
        sandbox.write("dashboard.token", "{\"token\":123}")
        XCTAssertEqual(DashboardToken.read(), "")
    }

    func testReadRefreshesAfterRewrite() {
        sandbox.write("dashboard.token", "{\"token\":\"first-value\"}")
        XCTAssertEqual(DashboardToken.read(), "first-value")
        rewriteTokenWithBumpedMtime("{\"token\":\"second-value\"}")
        XCTAssertEqual(DashboardToken.read(), "second-value")
    }

    func testReadCacheHitReturnsSameValueOnRepeatedReads() {
        sandbox.writeDashboardToken("cached-tok")
        let a = DashboardToken.read()
        let b = DashboardToken.read()
        XCTAssertEqual(a, "cached-tok")
        XCTAssertEqual(b, "cached-tok")
    }

    func testReadRefreshLegacyToJSON() {
        sandbox.write("dashboard.token", "legacy-plain-form")
        XCTAssertEqual(DashboardToken.read(), "legacy-plain-form")
        rewriteTokenWithBumpedMtime("{\"token\":\"now-json\"}")
        XCTAssertEqual(DashboardToken.read(), "now-json")
    }

    func testWithTokenLeavesURLUnchangedWhenNoToken() {
        let url = "http://127.0.0.1:8765/dashboard"
        XCTAssertEqual(DashboardToken.withToken(url), url)
    }

    func testWithTokenLeavesURLWithQueryUnchangedWhenNoToken() {
        let url = "http://127.0.0.1:8765/dashboard?foo=bar"
        XCTAssertEqual(DashboardToken.withToken(url), url)
    }

    func testWithTokenLeavesURLUnchangedWhenTokenFileIsEmptyJSON() {
        sandbox.write("dashboard.token", "{\"token\":\"\"}")
        let url = "http://127.0.0.1:8765/dashboard"
        XCTAssertEqual(DashboardToken.withToken(url), url)
    }

    func testWithTokenAppendsQuestionMarkSeparatorWhenNoQuery() {
        sandbox.writeDashboardToken("tok123")
        let out = DashboardToken.withToken("http://127.0.0.1:8765/dashboard")
        XCTAssertEqual(out, "http://127.0.0.1:8765/dashboard?token=tok123")
    }

    func testWithTokenAppendsAmpersandSeparatorWhenQueryPresent() {
        sandbox.writeDashboardToken("tok456")
        let out = DashboardToken.withToken("http://127.0.0.1:8765/dashboard?view=rules")
        XCTAssertEqual(out, "http://127.0.0.1:8765/dashboard?view=rules&token=tok456")
    }

    func testWithTokenUsesAmpersandWhenURLEndsWithQuestionMark() {
        sandbox.writeDashboardToken("tokQ")
        let out = DashboardToken.withToken("http://127.0.0.1:8765/dashboard?")
        XCTAssertEqual(out, "http://127.0.0.1:8765/dashboard?&token=tokQ")
    }

    func testWithTokenLeavesUnchangedWhenTokenAlreadyInQueryStart() {
        sandbox.writeDashboardToken("newtok")
        let url = "http://127.0.0.1:8765/dashboard?token=existing"
        XCTAssertEqual(DashboardToken.withToken(url), url)
    }

    func testWithTokenLeavesUnchangedWhenTokenAlreadyInQueryMiddle() {
        sandbox.writeDashboardToken("newtok")
        let url = "http://127.0.0.1:8765/dashboard?view=rules&token=existing"
        XCTAssertEqual(DashboardToken.withToken(url), url)
    }

    func testWithTokenRefusesATokenWithSpaces() {
        sandbox.writeDashboardToken("tok with spaces")
        let url = "http://127.0.0.1:8765/dashboard"
        XCTAssertEqual(DashboardToken.withToken(url), url)
    }

    func testWithTokenRefusesATokenWithQueryCharacters() {
        sandbox.writeDashboardToken("a&c=d")
        let url = "http://127.0.0.1:8765/dashboard?x=1"
        XCTAssertEqual(DashboardToken.withToken(url), url)
    }

    func testWithTokenPlainTokenPassesThroughUnencoded() {
        sandbox.writeDashboardToken("PLAINtoken-09_")
        let out = DashboardToken.withToken("https://example.test/x")
        XCTAssertEqual(out, "https://example.test/x?token=PLAINtoken-09_")
    }

    func testWithTokenLegacyPlainTokenIsAppended() {
        sandbox.writeDashboardToken("legacy-uuid-xyz", legacyPlain: true)
        let out = DashboardToken.withToken("http://127.0.0.1:8765/")
        XCTAssertEqual(out, "http://127.0.0.1:8765/?token=legacy-uuid-xyz")
    }

    func testAppVersionFallbackIsNonEmpty() {
        XCTAssertFalse(AppVersion.fallback.isEmpty)
        XCTAssertNotNil(
            AppVersion.fallback.range(of: #"^\d+\.\d+\.\d+"#, options: .regularExpression),
            "fallback should be semver-shaped, got \(AppVersion.fallback)")
    }

    func testAppVersionCurrentIsNonEmpty() {
        XCTAssertFalse(AppVersion.current.isEmpty)
    }

    func testAppVersionBundleIdentifierIsNonEmpty() {
        XCTAssertFalse(AppVersion.bundleIdentifier.isEmpty)
    }

    func testAppVersionCurrentIsStableAcrossCalls() {
        XCTAssertEqual(AppVersion.current, AppVersion.current)
    }
}
