import WebKit
import XCTest

@testable import SigmaShakeDesktop

final class MicCapturePolicyTests: XCTestCase {
    private let port = 5599

    private func decide(
        _ type: WKMediaCaptureType = .microphone,
        proto: String = "http",
        host: String = "127.0.0.1",
        originPort: Int? = nil,
        dashboardPort: Int?? = nil,
        isMAS: Bool = false
    ) -> WKPermissionDecision {
        MicCapturePolicy.decide(
            captureType: type,
            originProtocol: proto,
            originHost: host,
            originPort: originPort ?? port,
            dashboardPort: dashboardPort ?? port,
            isMAS: isMAS
        )
    }

    func testMicrophoneOnDashboardOriginIsGranted() {
        XCTAssertEqual(decide(), .grant)
    }

    func testCameraIsDenied() {
        XCTAssertEqual(decide(.camera), .deny)
    }

    func testCameraAndMicrophoneIsDenied() {
        XCTAssertEqual(decide(.cameraAndMicrophone), .deny)
    }

    func testLocalhostHostIsDenied() {
        XCTAssertEqual(decide(host: "localhost"), .deny)
    }

    func testOtherHostIsDenied() {
        XCTAssertEqual(decide(host: "example.com"), .deny)
    }

    func testPortOffByOneIsDenied() {
        XCTAssertEqual(decide(originPort: port + 1), .deny)
        XCTAssertEqual(decide(originPort: port - 1), .deny)
    }

    func testSsgviewSchemeIsDenied() {
        XCTAssertEqual(decide(proto: "ssgview"), .deny)
    }

    func testHttpsSchemeIsDenied() {
        XCTAssertEqual(decide(proto: "https"), .deny)
    }

    func testDaemonNotUpIsDenied() {
        XCTAssertEqual(decide(dashboardPort: .some(nil)), .deny)
    }

    func testMASLaneIsDenied() {
        XCTAssertEqual(decide(isMAS: true), .deny)
    }

    func testDelegateRespondsToMediaCaptureSelector() {
        let sel = NSSelectorFromString(
            "webView:requestMediaCapturePermissionForOrigin:initiatedByFrame:type:decisionHandler:")
        XCTAssertTrue(WebDialogUIDelegate.instancesRespond(to: sel))
    }
}
