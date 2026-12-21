import AppKit
@preconcurrency import UserNotifications

enum EvidenceData {
    static func json(_ object: [String: Any]) -> String {
        guard JSONSerialization.isValidJSONObject(object),
            let data = try? JSONSerialization.data(
                withJSONObject: object, options: [.sortedKeys, .withoutEscapingSlashes]),
            let text = String(data: data, encoding: .utf8)
        else { return "{}" }
        return text
    }

    static func frame(_ r: NSRect?) -> Any {
        guard let r else { return NSNull() }
        return ["x": r.origin.x, "y": r.origin.y, "w": r.size.width, "h": r.size.height]
    }

    static func displayID(_ screen: NSScreen?) -> Int? {
        (screen?.deviceDescription[NSDeviceDescriptionKey("NSScreenNumber")] as? NSNumber)?.intValue
    }
}

@MainActor
enum PositionEvidence: RuntimeEvidenceProviding {
    nonisolated static let names = ["position-place", "position-observe"]

    static let stateKey = "main"

    static var hasGUISession: () -> Bool = { !NSScreen.screens.isEmpty }
    static var screens: () -> [NSScreen] = { NSScreen.screens }
    static var primaryDisplayID: () -> Int = { Int(CGMainDisplayID()) }
    static var saveTimeout: TimeInterval = 4
    static var settleSeconds: TimeInterval = 0.6

    static let partialBlocker = "the verdict needs both runs: the runner compares the placement and the relaunch"

    static func run(name: String, report: @escaping (RuntimeEvidenceResult) -> Void) {
        Task { @MainActor in
            guard hasGUISession() else {
                report(
                    RuntimeEvidenceResult(
                        check: name, status: .partial,
                        evidence:
                            "the check did not run: NSScreen.screens is empty data="
                            + EvidenceData.json(["displayCount": 0, "primaryDisplayId": 0]),
                        blocker: "MISSING: a GUI session"))
                return
            }
            switch name {
            case "position-place": report(await place())
            case "position-observe": report(await observe())
            default:
                report(
                    RuntimeEvidenceResult(
                        check: name, status: .fail, evidence: "no provider has this check name",
                        blocker: "unknown check"))
            }
        }
    }

    static func targetScreen(from all: [NSScreen], primary: Int) -> NSScreen? {
        all.first { (EvidenceData.displayID($0) ?? primary) != primary }
    }

    static func placement(size: NSSize, in visible: NSRect) -> NSRect {
        let w = min(size.width, visible.width - 120)
        let h = min(size.height, visible.height - 120)
        return NSRect(x: visible.minX + 60, y: visible.maxY - h - 60, width: w, height: h)
    }

    private static func line(
        check: String, text: String, displayCount: Int, primary: Int, displayId: Int?, frame: NSRect?,
        saved: NSRect?, blocker: String
    ) -> RuntimeEvidenceResult {
        let data: [String: Any] = [
            "displayCount": displayCount, "primaryDisplayId": primary,
            "displayId": displayId.map { $0 as Any } ?? NSNull(),
            "frame": EvidenceData.frame(frame), "saved": EvidenceData.frame(saved),
        ]
        return RuntimeEvidenceResult(
            check: check, status: .partial, evidence: "\(text) data=\(EvidenceData.json(data))",
            blocker: blocker)
    }

    static func place() async -> RuntimeEvidenceResult {
        let all = screens()
        let primary = primaryDisplayID()
        guard let target = targetScreen(from: all, primary: primary) else {
            return line(
                check: "position-place",
                text: "\(all.count) active screen(s). Mirrored displays count as one. No window was moved.",
                displayCount: all.count, primary: primary, displayId: nil, frame: nil, saved: nil,
                blocker: "MISSING: a second extended display (mirroring off)")
        }
        let controller = WindowEvidence.makeDashboardController(stateKey: stateKey)
        guard let window = controller.window else {
            return line(
                check: "position-place", text: "WebViewController has no window",
                displayCount: all.count, primary: primary, displayId: nil, frame: nil, saved: nil,
                blocker: "MISSING: a window")
        }
        window.makeKeyAndOrderFront(nil)
        window.setFrame(placement(size: window.frame.size, in: target.visibleFrame), display: true)
        let placed = window.frame
        let saved = await WindowEvidence.pollUntil(saveTimeout) {
            guard let s = WindowState.load(stateKey) else { return false }
            return abs(s.origin.x - placed.origin.x) <= 1 && abs(s.origin.y - placed.origin.y) <= 1
                && abs(s.width - placed.width) <= 1 && abs(s.height - placed.height) <= 1
        }
        let savedFrame = WindowState.load(stateKey)
        let landed = EvidenceData.displayID(window.screen)
        window.orderOut(nil)
        return line(
            check: "position-place",
            text:
                "moved the window to display \(target.localizedName) (id \(landed.map(String.init) ?? "none"), primary \(primary)); saved frame reached the file=\(saved)",
            displayCount: all.count, primary: primary, displayId: landed, frame: placed, saved: savedFrame,
            blocker: partialBlocker)
    }

    static func observe() async -> RuntimeEvidenceResult {
        let all = screens()
        let primary = primaryDisplayID()
        let controller = WindowEvidence.makeDashboardController(stateKey: stateKey)
        guard let window = controller.window else {
            return line(
                check: "position-observe", text: "WebViewController has no window",
                displayCount: all.count, primary: primary, displayId: nil, frame: nil, saved: nil,
                blocker: "MISSING: a window")
        }
        window.makeKeyAndOrderFront(nil)
        _ = await WindowEvidence.pollUntil(settleSeconds) { false }
        let frame = window.frame
        let landed = EvidenceData.displayID(window.screen)
        let saved = WindowState.load(stateKey)
        window.orderOut(nil)
        return line(
            check: "position-observe",
            text:
                "new launch: the window opened on display id \(landed.map(String.init) ?? "none") (primary \(primary))",
            displayCount: all.count, primary: primary, displayId: landed, frame: frame, saved: saved,
            blocker: partialBlocker)
    }
}

struct AttentionObservation: Equatable {
    var source: String
    var gate: String?
    var pendingSeen = false
    var delivered = false
    var deliveredAfterMs: Int?
    var deliveredId: String?
    var redSeen = false
    var phases: [String] = []
    var drained = false
    var calmReturned = false
    var drainTimedOut = false

    var data: [String: Any] {
        [
            "source": source, "pendingSeen": pendingSeen, "delivered": delivered,
            "deliveredAfterMs": deliveredAfterMs.map { $0 as Any } ?? NSNull(),
            "deliveredId": deliveredId.map { $0 as Any } ?? NSNull(),
            "redSeen": redSeen, "phases": phases, "drained": drained, "calmReturned": calmReturned,
        ]
    }
}

enum StatusTint: String, Equatable {
    case pendingFull, pendingDim, calm, other
}

@MainActor
enum AttentionEvidence: RuntimeEvidenceProviding {
    nonisolated static let names = ["attention"]

    static let deliveryLimitMs = 4500
    static let portEnv = "SSD_EVIDENCE_ATTENTION_PORT"

    static let stubBlocker =
        "MISSING: a governed ASK on a live serve. The pending count came from an in-process stub, so only the notification and the tray tint of the real code were observed. Raise one ASK on a scratch serve and run again with \(portEnv)=<port>."
    static let identifierPrefixes = ["session-attention-", "attention-count-"]

    static var hasGUISession: () -> Bool = { !NSScreen.screens.isEmpty }
    static var authorizationStatus: () async -> UNAuthorizationStatus = { await PanelEvidence.authorizationStatus() }
    static var delivered: () async -> [(id: String, date: Date)] = {
        await UNUserNotificationCenter.current().deliveredNotifications().map { ($0.request.identifier, $0.date) }
    }
    static var removeDelivered: ([String]) -> Void = { PanelEvidence.removeDelivered($0) }
    static var pendingWaitLive: TimeInterval = 15
    static var pendingWaitStub: TimeInterval = 5
    static var deliveryWait: TimeInterval = 6
    static var tintSampleSeconds: TimeInterval = 2
    static var drainWait: TimeInterval = 40
    static var calmWait: TimeInterval = 10

    private static var retainedNotifier: NotificationController?
    private static var retainedMenu: MenuBarController?

    static func run(name: String, report: @escaping (RuntimeEvidenceResult) -> Void) {
        Task { @MainActor in report(await attention()) }
    }

    static func classifyTint(tint: NSColor?, isTemplate: Bool, imageDescription: String?) -> StatusTint {
        guard let tint else {
            return isTemplate ? .calm : .other
        }
        guard imageDescription == "Sessions awaiting approval", !isTemplate,
            let c = tint.usingColorSpace(.sRGB), c.redComponent > 0.7, c.greenComponent < 0.5, c.blueComponent < 0.5
        else { return .other }
        return c.alphaComponent > 0.9 ? .pendingFull : .pendingDim
    }

    static func isAttentionIdentifier(_ id: String) -> Bool {
        identifierPrefixes.contains { id.hasPrefix($0) }
    }

    static func verdict(_ o: AttentionObservation) -> RuntimeEvidenceResult {
        let data = EvidenceData.json(o.data)
        func result(_ status: RuntimeEvidenceResult.Status, _ text: String, _ blocker: String = "")
            -> RuntimeEvidenceResult
        {
            RuntimeEvidenceResult(
                check: "attention", status: status, evidence: "\(text) data=\(data)", blocker: blocker)
        }
        if let gate = o.gate {
            return result(.partial, "the check did not run: \(gate)", "MISSING: \(gate)")
        }
        if !o.pendingSeen {
            return result(
                .partial, "the poller did not report a pending count above 0 (source \(o.source))",
                "MISSING: a pending ask. Raise one governed ASK on the serve, then run again.")
        }
        guard o.delivered, let ms = o.deliveredAfterMs else {
            return result(
                .fail,
                "the poller saw a pending count (source \(o.source)) but no attention notification was listed as delivered",
                "getDeliveredNotifications did not list session-attention-* or attention-count-* in \(Int(deliveryWait)) s")
        }
        if ms > deliveryLimitMs {
            return result(
                .fail, "the notification came \(ms) ms after the pending count",
                "the delivery took longer than \(deliveryLimitMs) ms")
        }
        guard o.redSeen else {
            return result(
                .fail, "the notification was delivered after \(ms) ms; the status item never showed the red pending icon (phases \(o.phases.joined(separator: ",")))",
                "the status item tint did not turn red")
        }
        if o.drainTimedOut {
            return result(
                .partial,
                "notification after \(ms) ms and the red icon were observed; the queue did not drain in \(Int(drainWait)) s",
                "MISSING: the ask was not resolved, so the calm icon return was not observed")
        }
        guard o.drained else {
            return result(.partial, "the queue did not drain", "MISSING: the queue draining")
        }
        guard o.calmReturned else {
            return result(
                .fail, "the queue drained but the status item did not return to the calm icon (phases \(o.phases.joined(separator: ",")))",
                "the calm icon did not return after the queue drained")
        }
        let text =
            "notification \(o.deliveredId ?? "?") delivered \(ms) ms after the pending count; red icon seen (phases \(o.phases.joined(separator: ","))); queue drained; calm icon returned; source \(o.source)"
        if o.source != "live" { return result(.partial, text, stubBlocker) }
        return result(.pass, text)
    }

    private final class StubState: @unchecked Sendable {
        var pending = true
    }

    private static func tintNow(_ menu: MenuBarController) -> StatusTint {
        guard let button = WindowEvidence.statusItem(of: menu)?.button else { return .other }
        return classifyTint(
            tint: button.contentTintColor, isTemplate: button.image?.isTemplate ?? false,
            imageDescription: button.image?.accessibilityDescription)
    }

    private static func note(_ phases: inout [String], _ t: StatusTint) {
        if phases.last != t.rawValue { phases.append(t.rawValue) }
    }

    static func attention() async -> RuntimeEvidenceResult {
        let env = Paths.gatedEnvironment()
        let livePort = env[portEnv].flatMap { Int($0.trimmingCharacters(in: .whitespaces)) }
        var obs = AttentionObservation(source: livePort == nil ? "stub" : "live")
        guard hasGUISession() else {
            obs.gate = "a GUI session (NSScreen.screens is empty)"
            return verdict(obs)
        }
        let status = await authorizationStatus()
        if let gate = PanelEvidence.notificationGate(check: "attention", status: status) {
            obs.gate = "Notifications for SigmaShake Desktop (\(PanelEvidence.statusName(status))): \(gate.blocker)"
            return verdict(obs)
        }

        let notifier = retainedNotifier ?? NotificationController()
        retainedNotifier = notifier
        notifier.installHandler(onActivate: { _ in })
        let menu = MenuBarController()
        menu.install()
        retainedMenu = menu
        let ctx = AppContext.shared
        ctx.notifications = notifier
        ctx.menuBar = menu

        let savedHealth = AttentionPoller.fetchHealth
        let savedPending = AttentionPoller.fetchPending
        let stub = StubState()
        if let port = livePort {
            AttentionPoller.portOverride = port
        } else {
            AttentionPoller.portOverride = 1
            let askId = "ssd-evidence-ask-\(ProcessInfo.processInfo.processIdentifier)"
            AttentionPoller.fetchHealth = { req, done in
                let body = stub.pending ? "{\"pending\":1}" : "{\"pending\":0}"
                done(Data(body.utf8), Self.okResponse(req), nil)
            }
            AttentionPoller.fetchPending = { req, done in
                let rows =
                    "[{\"id\":\"\(askId)\",\"ruleId\":\"evidence\",\"ruleMessage\":\"runtime evidence stub\",\"prompt\":null,\"toolCall\":{\"tool\":\"Bash\",\"input\":{\"command\":\"runtime evidence\"}}}]"
                done(Data(rows.utf8), Self.okResponse(req), nil)
            }
        }

        let startedAt = Date()
        let poller = AttentionPoller()
        poller.start()

        let pendingWait = livePort == nil ? pendingWaitStub : pendingWaitLive
        var seenAt: Date?
        let sawPending = await WindowEvidence.pollUntil(pendingWait) { (ctx.pendingApprovalCount ?? 0) > 0 }
        if sawPending { seenAt = Date() }
        obs.pendingSeen = sawPending

        if let seenAt {
            let end = seenAt.addingTimeInterval(max(deliveryWait, tintSampleSeconds))
            let tintEnd = seenAt.addingTimeInterval(tintSampleSeconds)
            while Date() < end && !(obs.delivered && Date() >= tintEnd) {
                let t = tintNow(menu)
                note(&obs.phases, t)
                if t == .pendingFull || t == .pendingDim { obs.redSeen = true }
                if !obs.delivered {
                    let list = await delivered()
                    if let hit = list.first(where: {
                        isAttentionIdentifier($0.id) && $0.date >= startedAt.addingTimeInterval(-1)
                    }) {
                        obs.delivered = true
                        obs.deliveredId = hit.id
                        obs.deliveredAfterMs = max(0, Int(Date().timeIntervalSince(seenAt) * 1000))
                    }
                }
                try? await Task.sleep(nanoseconds: 100_000_000)
            }
        }

        if obs.pendingSeen {
            if livePort == nil { stub.pending = false }
            let wait = livePort == nil ? 8 : drainWait
            obs.drained = await WindowEvidence.pollUntil(wait) { (ctx.pendingApprovalCount ?? -1) == 0 }
            obs.drainTimedOut = !obs.drained
            if obs.drained {
                let calmEnd = Date().addingTimeInterval(calmWait)
                while Date() < calmEnd {
                    let t = tintNow(menu)
                    note(&obs.phases, t)
                    if t == .calm {
                        obs.calmReturned = true
                        break
                    }
                    try? await Task.sleep(nanoseconds: 100_000_000)
                }
            }
        }

        poller.stop()
        menu.remove()
        retainedMenu = nil
        ctx.menuBar = nil
        ctx.notifications = nil
        AttentionPoller.portOverride = nil
        AttentionPoller.fetchHealth = savedHealth
        AttentionPoller.fetchPending = savedPending
        if livePort == nil, let id = obs.deliveredId { removeDelivered([id]) }
        return verdict(obs)
    }

    private static func okResponse(_ req: URLRequest) -> URLResponse {
        HTTPURLResponse(
            url: req.url ?? URL(fileURLWithPath: "/"), statusCode: 200, httpVersion: "HTTP/1.1",
            headerFields: ["Content-Type": "application/json"]) ?? URLResponse()
    }
}
