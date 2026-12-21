import Foundation
import SsfwContract
import WebKit

#if MAS && !MAS_BUILD
    #error("The MAS flag needs MAS_BUILD. Pass -Xswiftc -DMAS_BUILD -Xswiftc -DMAS together.")
#endif
#if MAS_BUILD && !MAS
    #error("The MAS_BUILD flag needs MAS. Pass -Xswiftc -DMAS_BUILD -Xswiftc -DMAS together.")
#endif

enum SsfwBuild {
    static let os: SSFWOs = .mac

    static var lane: SSFWLane { SsgPath.isMAS ? .mas : .direct }
}

enum SsfwOrigin {
    static func string(scheme: String, host: String, port: Int) -> String {
        port == 0 ? "\(scheme)://\(host)" : "\(scheme)://\(host):\(port)"
    }

    static func string(of url: URL?) -> String {
        guard let url, let scheme = url.scheme, let host = url.host else { return "" }
        return string(scheme: scheme, host: host, port: url.port ?? 0)
    }
}

enum SsfwCodec {
    static func dictionary<P: Encodable>(from value: P) throws -> [String: Any] {
        let data = try JSONEncoder().encode(value)
        guard let object = try JSONSerialization.jsonObject(with: data) as? [String: Any] else {
            throw RPCError("the call params are not a JSON object")
        }
        return object
    }

    static let textLimits: [String: Int] = [
        "error": 4000, "equivalentCommand": 4000, "message": 4000, "log": 262_144, "reason": 1000,
    ]

    static func clip(_ text: String, to limit: Int) -> String {
        let scalars = text.unicodeScalars
        guard scalars.count > limit else { return text }
        var cut = String.UnicodeScalarView()
        cut.append(contentsOf: scalars.prefix(limit))
        return String(cut)
    }

    static func clipped(_ object: [String: Any]) -> [String: Any] {
        var out = object
        for (key, limit) in textLimits {
            if let text = out[key] as? String { out[key] = clip(text, to: limit) }
        }
        return out
    }

    static func decode<R: Decodable>(_ type: R.Type, from raw: Any, method: String) throws -> R {
        let value: Any = (raw as? [String: Any]).map(clipped) ?? raw
        guard value is NSNull || value is NSNumber || value is String || JSONSerialization.isValidJSONObject(value)
        else { throw RPCError("\(method): the handler result is not JSON") }
        do {
            let data = try JSONSerialization.data(withJSONObject: value, options: [.fragmentsAllowed])
            return try JSONDecoder().decode(R.self, from: data)
        } catch {
            Log.line("SsfwCodec: \(method) result does not match the contract: \(error)")
            throw error
        }
    }

}

final class SSFWDesktopHost: SSFWHost, @unchecked Sendable {
    typealias Route = @MainActor (_ method: String, _ params: [String: Any]) async throws -> Any
    typealias OpacityApply = @MainActor (_ opacity: Double) -> Void

    private let route: Route?
    private let applyOpacity: OpacityApply?
    let lane: SSFWLane
    let cells: SsfwCells

    init(
        route: Route? = nil,
        opacity: OpacityApply? = nil,
        lane: SSFWLane = SsfwBuild.lane,
        cells: SsfwCells = SsfwCells()
    ) {
        self.route = route
        self.applyOpacity = opacity
        self.lane = lane
        self.cells = cells
    }

    private func call<P: Encodable, R: Decodable>(_ method: String, _ params: P) async throws -> R {
        guard let route else { throw RPCError("\(method): this window has no handler") }
        let out = try await route(method, try SsfwCodec.dictionary(from: params))
        return try SsfwCodec.decode(R.self, from: out, method: method)
    }

    func setTermsAccepted(_ p: SetTermsAcceptedParams) async throws -> SetTermsAcceptedResult {
        let r = await setTermsAccepted(version: p.version)
        return SetTermsAcceptedResult(error: r.error, ok: r.ok)
    }

    func getPendingNavigation(_ p: GetPendingNavigationParams) async throws -> GetPendingNavigationResult {
        GetPendingNavigationResult(url: await getPendingNavigation().url)
    }

    func desktopHostInfo(_ p: DesktopHostInfoParams) async throws -> DesktopHostInfoResult {
        let i = await desktopHostInfo()
        return DesktopHostInfoResult(glass: i.glass, opacity: i.opacity, platform: i.platform, reduceTransparency: i.reduceTransparency)
    }

    func saveBlobDownload(_ p: SaveBlobDownloadParams) async throws -> SaveBlobDownloadResult {
        SaveBlobDownloadResult(path: try await saveBlobDownload(filename: p.filename, contentB64: p.contentB64).path)
    }

    func getHostLane(_ p: GetHostLaneParams) async throws -> GetHostLaneResult {
        guard let wireLane = GetHostLaneResultLane(rawValue: lane.rawValue),
            let wireOs = GetHostLaneResultOs(rawValue: SsfwBuild.os.rawValue)
        else { throw RPCError("getHostLane: the lane is not in the contract") }
        return GetHostLaneResult(lane: wireLane, os: wireOs)
    }

    func finishWizard(_ p: FinishWizardParams) async throws -> FinishWizardResult { try await call("finishWizard", p) }
    func finishWizardToPath(_ p: FinishWizardToPathParams) async throws -> FinishWizardToPathResult {
        try await call("finishWizardToPath", p)
    }
    func getAgentToggles(_ p: GetAgentTogglesParams) async throws -> GetAgentTogglesResult {
        guard let route else { throw RPCError("getAgentToggles: this window has no handler") }
        let out = try await route("getAgentToggles", try SsfwCodec.dictionary(from: p))
        guard let legacy = out as? [String: Any] else { throw RPCError("getAgentToggles: the handler result is not an object") }
        return try SsfwCodec.decode(
            GetAgentTogglesResult.self, from: SsfwShapes.contractAgentToggles(fromLegacy: legacy), method: "getAgentToggles")
    }
    func getAppInfo(_ p: GetAppInfoParams) async throws -> GetAppInfoResult { try await call("getAppInfo", p) }
    func getDefaultProjectDir(_ p: GetDefaultProjectDirParams) async throws -> GetDefaultProjectDirResult {
        try await call("getDefaultProjectDir", p)
    }
    func getInitPlan(_ p: GetInitPlanParams) async throws -> GetInitPlanResult { try await call("getInitPlan", p) }

    func getStartupStatus(_ p: GetStartupStatusParams) async throws -> GetStartupStatusResult {
        guard let route else { throw RPCError("getStartupStatus: this window has no handler") }
        let out = try await route("getStartupStatus", try SsfwCodec.dictionary(from: p))
        if out is NSNull { return GetStartupStatusResult(hasStatus: false) }
        let status = try SsfwCodec.decode(GetStartupStatusResultStatus.self, from: out, method: "getStartupStatus")
        return GetStartupStatusResult(hasStatus: true, status: status)
    }

    func getWizardState(_ p: GetWizardStateParams) async throws -> GetWizardStateResult {
        try await call("getWizardState", p)
    }
    func listAgents(_ p: ListAgentsParams) async throws -> ListAgentsResult { try await call("listAgents", p) }
    func listHubRulesets(_ p: ListHubRulesetsParams) async throws -> ListHubRulesetsResult {
        try await call("listHubRulesets", p)
    }
    func markComplete(_ p: MarkCompleteParams) async throws -> MarkCompleteResult { try await call("markComplete", p) }
    func openStartupLog(_ p: OpenStartupLogParams) async throws -> OpenStartupLogResult {
        try await call("openStartupLog", p)
    }
    func pickDirectory(_ p: PickDirectoryParams) async throws -> PickDirectoryResult { try await call("pickDirectory", p) }

    func retryStartup(_ p: RetryStartupParams) async throws -> RetryStartupResult { try await call("retryStartup", p) }
    func runInstall(_ p: RunInstallParams) async throws -> RunInstallResult { try await call("runInstall", p) }
    func setAgent(_ p: SetAgentParams) async throws -> SetAgentResult { try await call("setAgent", p) }
    func setAgentToggles(_ p: SetAgentTogglesParams) async throws -> SetAgentTogglesResult {
        guard let route else { throw RPCError("setAgentToggles: this window has no handler") }
        let legacy: [String: Any] = ["agentId": p.agentId, "changes": SsfwShapes.legacyChanges(fromContract: p.changes)]
        return try SsfwCodec.decode(
            SetAgentTogglesResult.self, from: try await route("setAgentToggles", legacy), method: "setAgentToggles")
    }
    func setProfile(_ p: SetProfileParams) async throws -> SetProfileResult { try await call("setProfile", p) }

    func setWindowOpacity(_ p: SetWindowOpacityParams) async throws -> SetWindowOpacityResult {
        guard let applyOpacity else { throw RPCError("setWindowOpacity: this window has no handler") }
        let clamped = p.opacity.isFinite ? min(max(p.opacity, 0), 1) : 0
        await MainActor.run { applyOpacity(clamped) }
        return SetWindowOpacityResult(ok: true, opacity: clamped)
    }

    func skipAgent(_ p: SkipAgentParams) async throws -> SkipAgentResult { try await call("skipAgent", p) }
}

struct SsfwGateway: Sendable {
    typealias LivePort = @MainActor @Sendable () -> Int

    let dispatcher: SSFWDispatcher
    let lane: SSFWLane
    let livePort: LivePort

    static let supervisorLivePort: LivePort = { AppContext.shared.dashboardPort ?? 0 }

    init(
        host: SSFWHost,
        lane: SSFWLane = SsfwBuild.lane,
        hostVersion: String = AppVersion.current,
        livePort: @escaping LivePort = SsfwGateway.supervisorLivePort
    ) {
        self.dispatcher = SSFWDispatcher(host: host, hostVersion: hostVersion)
        self.lane = lane
        self.livePort = livePort
    }

    init(
        desktopHost: SSFWDesktopHost,
        hostVersion: String = AppVersion.current,
        livePort: @escaping LivePort = SsfwGateway.supervisorLivePort
    ) {
        self.init(
            host: desktopHost, lane: desktopHost.lane, hostVersion: hostVersion, livePort: livePort)
    }

    static func main(
        opacity: @escaping SSFWDesktopHost.OpacityApply,
        hostInfo: @escaping @MainActor () -> SsfwHostInfo? = { nil },
        lane: SSFWLane = SsfwBuild.lane,
        livePort: @escaping LivePort = SsfwGateway.supervisorLivePort
    ) -> SsfwGateway {
        SsfwGateway(
            desktopHost: SSFWDesktopHost(
                opacity: opacity, lane: lane, cells: SsfwCells(hostInfo: hostInfo)),
            livePort: livePort)
    }

    func dispatch(_ raw: String, window: String, origin: String) async -> String {
        let port = await livePort()
        return await dispatcher.dispatch(
            raw, SSFWDispatchContext(window: window, os: SsfwBuild.os, lane: lane, origin: origin, livePort: port))
    }

    @MainActor
    func handle(_ message: SsfwIncoming, window: String) async {
        guard let raw = message.body as? String, let webView = message.webView else {
            Log.line("SsfwGateway: ssfw message without a string body, ignored")
            return
        }
        let reply = await dispatch(raw, window: window, origin: message.origin)
        do {
            _ = try await webView.evaluateJavaScript("window.__ssfw.receive(\(JSON.jsLiteral(reply)))")
        } catch {
            Log.line("SsfwGateway: reply eval failed: \(error)")
        }
    }
}

struct SsfwIncoming {
    let name: String
    let body: Any
    weak var webView: WKWebView?
    let origin: String

    @MainActor
    init(_ message: WKScriptMessage) {
        name = message.name
        body = message.body
        webView = message.webView
        origin = Self.origin(of: message.frameInfo)
    }

    @MainActor
    static func origin(of frame: WKFrameInfo) -> String {
        let security = frame.securityOrigin
        return SsfwOrigin.string(scheme: security.protocol, host: security.host, port: security.port)
    }
}

final class SsfwMainHandler: NSObject, WKScriptMessageHandler {
    nonisolated static let channelName = "ssfw"
    nonisolated static let window = "main"
    private let gateway: SsfwGateway

    init(gateway: SsfwGateway) {
        self.gateway = gateway
    }

    nonisolated func userContentController(
        _ userContentController: WKUserContentController,
        didReceive message: WKScriptMessage
    ) {
        let incoming = MainActor.assumeIsolated { SsfwIncoming(message) }
        let gateway = self.gateway
        Task { @MainActor in await gateway.handle(incoming, window: Self.window) }
    }
}
