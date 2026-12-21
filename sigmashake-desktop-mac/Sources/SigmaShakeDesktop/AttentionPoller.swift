import Foundation

@MainActor
final class AttentionPoller: AttentionPolling {

    static let pollInterval: TimeInterval = 4

    static let requestTimeout: TimeInterval = 5

    static let healthRequestTimeout: TimeInterval = 10

    static let restartAfterConsecutiveFailures = 3

    typealias FetchCompletion = @Sendable (Data?, URLResponse?, Error?) -> Void

    static var fetchHealth: (URLRequest, @escaping FetchCompletion) -> Void = {
        req, cb in URLSession.shared.dataTask(with: req, completionHandler: cb).resume()
    }

    static var fetchPending: (URLRequest, @escaping FetchCompletion) -> Void = {
        req, cb in URLSession.shared.dataTask(with: req, completionHandler: cb).resume()
    }

    static var probeLiveness: (_ port: Int, _ servePID: Int32?) -> ServeLiveness = {
        ServeLivenessProbe.probe(port: $0, servePID: $1)
    }

    static var pidIsAlive: (Int32) -> Bool = { ServeLivenessProbe.pidIsAlive($0) }

    static var portOverride: Int?

    static var now: () -> Date = { Date() }

    private var notifiedIds: Set<String> = []

    private var loggedFallbackCount: Int?

    private var timer: Timer?

    private var goneStreak = GoneStreakTracker()

    private var governor = RestartGovernor()

    private var timeoutLogThrottle = LogThrottle(interval: 60)

    private var backoffLogThrottle = LogThrottle(interval: 60)

    private var capAnnounced = false

    private var restartInFlight = false

    private var ownerCheckInFlight = false

    func start() {
        guard timer == nil else { return }
        pollOnce()
        let t = Timer(timeInterval: Self.pollInterval, repeats: true) { [weak self] _ in
            Task { @MainActor in self?.pollOnce() }
        }
        RunLoop.main.add(t, forMode: .common)
        timer = t
    }

    func stop() {
        timer?.invalidate()
        timer = nil
        notifiedIds.removeAll()
        goneStreak.reset()
        AppContext.shared.pendingApprovalCount = nil
        AppContext.shared.menuBar?.refresh()
    }

    func pollOnce() {
        let daemonSupervisor = AppContext.shared.supervisor as? DaemonSupervisor
        daemonSupervisor?.revokeIfAdoptedServeGone()
        if let daemonSupervisor, daemonSupervisor.rawHandles != nil, !ownerCheckInFlight {
            ownerCheckInFlight = true
            let check = OwnerCheck(supervisor: daemonSupervisor)
            DispatchQueue.global(qos: .utility).async { [weak self] in
                check.supervisor.revokeIfAdoptedPortForeignOwned()
                Task { @MainActor [weak self] in self?.ownerCheckInFlight = false }
            }
        }
        guard let port = Self.portOverride ?? AppContext.shared.dashboardPort else {
            if !restartInFlight {
                noteHealthFailure(liveness: .noPort)
            }
            return
        }
        guard let healthURL = URL(string: "http://127.0.0.1:\(port)/api/health") else { return }
        var healthReq = URLRequest(url: healthURL)
        healthReq.timeoutInterval = Self.healthRequestTimeout

        Self.fetchHealth(healthReq) { [weak self] data, response, error in
            Task { @MainActor [weak self] in
                self?.handleHealthResponse(data: data, response: response, error: error, port: port)
            }
        }
    }

    private final class OwnerCheck: @unchecked Sendable {
        let supervisor: DaemonSupervisor
        init(supervisor: DaemonSupervisor) { self.supervisor = supervisor }
    }

    static func teardownChoice(supervisor: Supervisor) -> RestartTeardown {
        let handles = (supervisor as? DaemonSupervisor)?.rawHandles ?? supervisor.handles
        let servePIDAlive = handles?.servePID.map { pidIsAlive($0) } ?? false
        return RestartTeardown.choose(
            adopted: handles?.adopted ?? false, isMAS: SsgPath.isMAS, servePIDAlive: servePIDAlive)
    }

    static func spawnedServeAlive(servePID: Int32) -> Bool {
        if let running = (AppContext.shared.supervisor as? DaemonSupervisor)?.spawnedServeRunning {
            return running
        }
        return pidIsAlive(servePID)
    }

    private func handleHealthResponse(data: Data?, response: URLResponse?, error: Error?, port: Int) {
        if let error {
            if HealthFailureKind.classify(error) == .timeout {
                if timeoutLogThrottle.shouldLog(now: Self.now()) {
                    Log.line("attention-poller: /api/health timed out (\(Self.healthRequestTimeout)s) — serve may be busy; not restarting unless it is provably gone")
                }
            } else {
                Log.line("attention-poller: /api/health error: \(error.localizedDescription)")
            }
            noteHealthFailure(liveness: probeServe(port: port))
            return
        }
        guard let http = response as? HTTPURLResponse, http.statusCode == 200,
            let data,
            let json = (try? JSONSerialization.jsonObject(with: data)) as? [String: Any],
            let pending = json["pending"] as? Int
        else {
            Log.line("attention-poller: /api/health non-200 or unparseable")
            noteHealthFailure(liveness: probeServe(port: port))
            return
        }

        if let handles = AppContext.shared.supervisor?.handles, !handles.adopted,
            let servePID = handles.servePID, servePID > 0,
            !Self.spawnedServeAlive(servePID: servePID)
        {
            Log.line(
                "attention-poller: /api/health answers on :\(port), but the serve that we spawned (pid=\(servePID)) is gone — a foreign listener holds the port; no token is sent")
            noteHealthFailure(liveness: .pidDead)
            return
        }

        goneStreak.reset()

        AppContext.shared.pendingApprovalCount = pending
        AppContext.shared.menuBar?.refresh()

        if pending == 0 {
            notifiedIds.removeAll()
            loggedFallbackCount = nil
            NotificationController.resetDeliveryLog()
            return
        }

        let tokenURL = DashboardToken.withToken("http://127.0.0.1:\(port)/api/json/pending")
        guard let url = URL(string: tokenURL) else { return }
        var req = URLRequest(url: url)
        req.timeoutInterval = Self.requestTimeout

        Self.fetchPending(req) { [weak self] data, response, error in
            Task { @MainActor [weak self] in
                self?.handlePendingResponse(
                    data: data, response: response, error: error, countFallback: pending)
            }
        }
    }

    private func handlePendingResponse(
        data: Data?, response: URLResponse?, error: Error?, countFallback: Int
    ) {
        if let error {
            Log.line("attention-poller: /api/json/pending error: \(error.localizedDescription)")
            fireCountFallback(countFallback)
            return
        }
        guard let http = response as? HTTPURLResponse else {
            fireCountFallback(countFallback)
            return
        }

        if http.statusCode == 401 {
            Log.line("attention-poller: /api/json/pending 401 — count-only fallback")
            fireCountFallback(countFallback)
            return
        }

        guard http.statusCode == 200,
            let data,
            let rows = (try? JSONSerialization.jsonObject(with: data)) as? [[String: Any]]
        else {
            Log.line("attention-poller: /api/json/pending non-200 or unparseable (status=\(http.statusCode))")
            fireCountFallback(countFallback)
            return
        }

        let liveIds = Set(rows.compactMap { $0["id"] as? String })

        if liveIds.isEmpty {
            Log.line("attention-poller: /api/json/pending returned \(rows.count) row(s) but zero 'id' fields parsed — count-only fallback")
            fireCountFallback(countFallback)
            return
        }

        notifiedIds = notifiedIds.intersection(liveIds)
        NotificationController.pruneDeliveryLog(
            keeping: Set(liveIds.map { AttentionEvidenceLog.attentionIdentifier(askId: $0) }))

        for row in rows {
            guard let id = row["id"] as? String,
                !notifiedIds.contains(id)
            else { continue }

            let toolCall = row["toolCall"] as? [String: Any]
            let tool = toolCall?["tool"] as? String ?? "tool call"

            let input = toolCall?["input"] as? [String: Any]
            let target = Self.deriveTarget(input: input, ruleMessage: row["ruleMessage"] as? String, tool: tool)

            AppContext.shared.notifications?.notifyAttention(
                sessionId: id, tool: tool, project: target)
            Log.line(AttentionEvidenceLog.notifiedLine(askId: id))
            notifiedIds.insert(id)
        }
    }

    private func probeServe(port: Int) -> ServeLiveness {
        Self.probeLiveness(port, AppContext.shared.supervisor?.handles?.servePID)
    }

    private func noteHealthFailure(liveness: ServeLiveness) {
        guard goneStreak.record(liveness, threshold: Self.restartAfterConsecutiveFailures) else {
            return
        }
        guard !restartInFlight, let supervisor = AppContext.shared.supervisor else { return }

        let now = Self.now()
        switch governor.verdict(now: now) {
        case .capped:
            if !capAnnounced {
                capAnnounced = true
                Log.line(
                    "attention-poller: serve still gone after \(RestartGovernor.maxInWindow) auto-restarts in 30 min — auto-restart stopped; relaunch SigmaShake Desktop"
                )
                AppContext.shared.notifications?.notify(
                    identifier: "daemon-restart-capped",
                    title: "SigmaShake daemon is not responding",
                    body: "Automatic restarts were exhausted. Quit and reopen SigmaShake Desktop.",
                    subtitle: nil,
                    silent: false
                )
            }
            return
        case .backoff(let retryIn):
            if backoffLogThrottle.shouldLog(now: now) {
                Log.line("attention-poller: serve gone, restart backoff — next attempt in \(Int(retryIn))s")
            }
            return
        case .allowed:
            capAnnounced = false
        }

        goneStreak.reset()
        governor.recordRestart(now: now)
        restartInFlight = true

        let teardown = Self.teardownChoice(supervisor: supervisor)
        Log.line(
            "attention-poller: \(Self.restartAfterConsecutiveFailures) consecutive checks prove the serve gone (\(liveness)) — restarting the daemon/serve cohort (teardown=\(teardown))"
        )
        AppContext.shared.windows?.showReconnecting()
        Task.detached(priority: .userInitiated) { [weak self] in
            switch teardown {
            case .stop: supervisor.stop()
            case .detach: supervisor.detach()
            }
            let outcome: Result<DaemonHandles, Error>
            do {
                outcome = .success(try supervisor.start())
            } catch {
                outcome = .failure(error)
            }
            await self?.finishRestart(outcome)
        }
    }

    private func finishRestart(_ outcome: Result<DaemonHandles, Error>) {
        restartInFlight = false
        switch outcome {
        case .success(let handles):
            Log.line("attention-poller: restart recovered — dashboard now on :\(handles.dashboardPort)")
            if AppContext.shared.windows?.hasMainWindow == true {
                AppContext.shared.windows?.reloadMain()
            }
        case .failure(let error):
            Log.line("attention-poller: restart failed: \(error) — will retry on the next failure streak")
        }
    }

    static func deriveTarget(input: [String: Any]?, ruleMessage: String?, tool: String) -> String {
        if let fp = input?["file_path"] as? String, !fp.isEmpty {
            return (fp as NSString).lastPathComponent
        }
        if let cmd = input?["command"] as? String, !cmd.isEmpty {
            let truncated = cmd.count > 60 ? String(cmd.prefix(60)) : cmd
            return truncated
        }
        if let cwd = input?["cwd"] as? String, !cwd.isEmpty {
            return (cwd as NSString).lastPathComponent
        }
        if let msg = ruleMessage, !msg.isEmpty {
            return msg
        }
        return tool
    }

    private func fireCountFallback(_ count: Int) {
        guard count > 0 else { return }
        AppContext.shared.notifications?.notify(
            identifier: "attention-count-\(count)",
            title: "Sessions need your approval",
            body: "\(count) session(s) are waiting for your review",
            subtitle: nil,
            silent: false
        )
        if loggedFallbackCount != count {
            loggedFallbackCount = count
            Log.line(AttentionEvidenceLog.notifiedLine(askId: "count-\(count)"))
        }
    }
}
