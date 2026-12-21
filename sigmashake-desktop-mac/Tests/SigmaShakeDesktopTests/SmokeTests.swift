import XCTest

@testable import SigmaShakeDesktop

final class SmokeTests: XCTestCase {
    func testTestableImportResolvesPureSymbols() {
        XCTAssertEqual(JSON.string(["a": 1]), "{\"a\":1}")
        XCTAssertNil(JSON.parse("{not json"))
        XCTAssertFalse(AppVersion.fallback.isEmpty)
    }

    func testSetenvIsObservedByProcessInfo() {
        let key = "SSD_SMOKE_ENV_PROBE"
        unsetenv(key)
        XCTAssertNil(Paths.env(key))
        setenv(key, "  hello  ", 1)
        XCTAssertEqual(Paths.env(key), "hello")
        setenv(key, "   ", 1)
        XCTAssertNil(Paths.env(key))
        unsetenv(key)
    }

    func testSandboxRedirectsSigmashakeHome() throws {
        let sandbox = try Sandbox()
        defer { sandbox.tearDown() }
        XCTAssertEqual(Paths.sigmashakeHome(), sandbox.home)
        XCTAssertTrue(
            Paths.sigmashakeHome().hasPrefix(NSTemporaryDirectory())
                || Paths.sigmashakeHome().contains("ssd-sandbox"))
    }
}
