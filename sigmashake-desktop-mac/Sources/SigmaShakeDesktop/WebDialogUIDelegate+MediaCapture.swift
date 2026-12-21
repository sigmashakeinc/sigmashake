import WebKit

extension WebDialogUIDelegate {
    static var micCaptureInputs: () -> (dashboardPort: Int?, isMAS: Bool) = {
        (AppContext.shared.dashboardPort, SsgPath.isMAS)
    }

    func webView(
        _ webView: WKWebView,
        requestMediaCapturePermissionFor origin: WKSecurityOrigin,
        initiatedByFrame frame: WKFrameInfo,
        type: WKMediaCaptureType,
        decisionHandler: @escaping @MainActor @Sendable (WKPermissionDecision) -> Void
    ) {
        let inputs = Self.micCaptureInputs()
        let decision = MicCapturePolicy.decide(
            captureType: type,
            originProtocol: origin.protocol,
            originHost: origin.host,
            originPort: origin.port,
            dashboardPort: inputs.dashboardPort,
            isMAS: inputs.isMAS
        )
        decisionHandler(decision)
    }
}
