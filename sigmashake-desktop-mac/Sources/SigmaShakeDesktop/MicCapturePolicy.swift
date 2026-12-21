import WebKit

enum MicCapturePolicy {
    static let allowedHost = "127.0.0.1"
    static let allowedProtocol = "http"

    static func decide(
        captureType: WKMediaCaptureType,
        originProtocol: String,
        originHost: String,
        originPort: Int,
        dashboardPort: Int?,
        isMAS: Bool
    ) -> WKPermissionDecision {
        guard captureType == .microphone else { return .deny }
        guard !isMAS else { return .deny }
        guard let dashboardPort else { return .deny }
        guard originProtocol == allowedProtocol else { return .deny }
        guard originHost == allowedHost else { return .deny }
        guard originPort == dashboardPort else { return .deny }
        return .grant
    }

    struct MatrixCase {
        let name: String
        let captureType: WKMediaCaptureType
        let originProtocol: String
        let originHost: String
        let originPort: Int
        let dashboardPort: Int?
        let isMAS: Bool
        let want: WKPermissionDecision
    }

    private static let matrixPort = 5599

    static var matrixCases: [MatrixCase] {
        func row(
            _ name: String, _ want: WKPermissionDecision, type: WKMediaCaptureType = .microphone,
            proto: String = "http",
            host: String = "127.0.0.1", port: Int = matrixPort, dashboard: Int? = matrixPort, mas: Bool = false
        ) -> MatrixCase {
            MatrixCase(
                name: name, captureType: type, originProtocol: proto, originHost: host, originPort: port,
                dashboardPort: dashboard, isMAS: mas, want: want)
        }
        return [
            row("microphone from the dashboard origin is granted", .grant),
            row("camera only is denied", .deny, type: .camera),
            row("camera and microphone together are denied", .deny, type: .cameraAndMicrophone),
            row("a different port is denied", .deny, port: matrixPort + 1),
            row("localhost is denied", .deny, host: "localhost"),
            row("a different scheme is denied", .deny, proto: "https"),
            row("the bundle view scheme is denied", .deny, proto: "ssgview"),
            row("a remote origin is denied", .deny, proto: "https", host: "example.com", port: 443),
            row("an empty host is denied", .deny, host: ""),
            row("an origin prefix attack is denied", .deny, host: "127.0.0.1.evil.example"),
            row("an unset dashboard port denies everything", .deny, dashboard: nil),
            row("the store lane denies every request", .deny, mas: true),
        ]
    }

    static func checkMatrix(cases: [MatrixCase] = matrixCases) -> (checked: Int, failed: [String]) {
        let failed = cases.filter {
            decide(
                captureType: $0.captureType, originProtocol: $0.originProtocol, originHost: $0.originHost,
                originPort: $0.originPort, dashboardPort: $0.dashboardPort, isMAS: $0.isMAS) != $0.want
        }.map(\.name)
        return (cases.count, failed)
    }
}
