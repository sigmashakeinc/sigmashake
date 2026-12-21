import AppKit
import WebKit
import XCTest

@testable import SigmaShakeDesktop

final class DevtoolsPolicyTests: SSDTestCase {

    private func setDevtoolsEnv(_ value: String?) {
        if let value { setenv(DevtoolsPolicy.envName, value, 1) } else { unsetenv(DevtoolsPolicy.envName) }
        addTeardownBlock { unsetenv(DevtoolsPolicy.envName) }
    }

    private func viewMenuTitles() -> [String] {
        let view = AppMenuController().buildMainMenu().main.items.first { $0.title == "View" }?.submenu
        return view?.items.map(\.title) ?? []
    }

    private func makeController(_ config: WKWebViewConfiguration) -> WebViewController {
        WebViewController(
            title: "x", configuration: config, defaultSize: NSSize(width: 400, height: 300),
            stateKey: nil, resizable: true)
    }

    func testAReleaseVersionWithoutTheEnvIsOff() {
        XCTAssertFalse(DevtoolsPolicy.allowed(isMAS: false, envValue: nil, version: "0.1.110"))
    }

    func testTheEnvValueOneTurnsItOn() {
        XCTAssertTrue(DevtoolsPolicy.allowed(isMAS: false, envValue: "1", version: "0.1.110"))
    }

    func testAnyOtherEnvValueStaysOff() {
        for value in ["0", "true", "", "yes", " 1"] {
            XCTAssertFalse(
                DevtoolsPolicy.allowed(isMAS: false, envValue: value, version: "0.1.110"), "value \(value)")
        }
    }

    func testADevVersionTurnsItOn() {
        XCTAssertTrue(DevtoolsPolicy.allowed(isMAS: false, envValue: nil, version: "0.1.111-dev"))
        XCTAssertTrue(DevtoolsPolicy.allowed(isMAS: false, envValue: nil, version: "1.0.0-dev.3"))
    }

    func testTheStoreLaneIsAlwaysOff() {
        XCTAssertFalse(DevtoolsPolicy.allowed(isMAS: true, envValue: "1", version: "0.1.111-dev"))
        XCTAssertFalse(DevtoolsPolicy.allowed(isMAS: true, envValue: nil, version: "0.1.110"))
    }

    func testTheProcessPolicyFollowsTheEnv() {
        setDevtoolsEnv(nil)
        XCTAssertFalse(DevtoolsPolicy.current)
        setDevtoolsEnv("1")
        #if MAS_BUILD
            XCTAssertFalse(DevtoolsPolicy.current)
        #else
            XCTAssertTrue(DevtoolsPolicy.current)
        #endif
    }

    func testTheEnvIsIgnoredWhenTheMasEnvMarkerIsSet() {
        setDevtoolsEnv("1")
        setenv("MAS_BUILD", "1", 1)
        addTeardownBlock { unsetenv("MAS_BUILD") }
        XCTAssertFalse(DevtoolsPolicy.current)
    }

    func testTheViewMenuOffersDevtoolsOnlyWhenThePolicyIsOn() {
        setDevtoolsEnv(nil)
        XCTAssertFalse(viewMenuTitles().contains("Toggle Developer Tools"))
        XCTAssertTrue(viewMenuTitles().contains("Reload Dashboard"))
        setDevtoolsEnv("1")
        #if !MAS_BUILD
            XCTAssertTrue(viewMenuTitles().contains("Toggle Developer Tools"))
        #endif
    }

    func testTheWebViewHasNoDeveloperExtrasWhenThePolicyIsOff() {
        setDevtoolsEnv(nil)
        let config = WKWebViewConfiguration()
        let vc = makeController(config)
        let flag = config.preferences.value(forKey: "developerExtrasEnabled") as? Bool
        XCTAssertNotEqual(flag, true)
        XCTAssertEqual((vc.webView as? ShellWebView)?.inspectorAllowed, false)
    }

    func testTheWebViewHasDeveloperExtrasWhenThePolicyIsOn() {
        setDevtoolsEnv("1")
        let config = WKWebViewConfiguration()
        let vc = makeController(config)
        let flag = config.preferences.value(forKey: "developerExtrasEnabled") as? Bool
        let shell = vc.webView as? ShellWebView
        #if MAS_BUILD
            XCTAssertNotEqual(flag, true)
            XCTAssertEqual(shell?.inspectorAllowed, false)
        #else
            XCTAssertEqual(flag, true)
            XCTAssertEqual(shell?.inspectorAllowed, true)
        #endif
    }

    func testTheToggleDoesNotMakeTheWebViewInspectableWhenThePolicyIsOff() {
        setDevtoolsEnv(nil)
        let vc = makeController(WKWebViewConfiguration())
        NotificationCenter.default.post(name: .ssgToggleDevtools, object: nil)
        let exp = expectation(description: "main queue")
        DispatchQueue.main.async { exp.fulfill() }
        wait(for: [exp], timeout: 2.0)
        XCTAssertFalse(vc.webView.isInspectable)
    }
}
