import AppKit

@MainActor
final class AppDelegate: NSObject, NSApplicationDelegate {
    private let ctx = AppContext.shared
    private var startupInFlight = false
    let wakeRefresh = WakeRefresh()

    func applicationWillFinishLaunching(_ notification: Notification) {
        NSAppleEventManager.shared().setEventHandler(
            self,
            andSelector: #selector(handleGetURLEvent(_:withReplyEvent:)),
            forEventClass: AEEventClass(kInternetEventClass),
            andEventID: AEEventID(kAEGetURL)
        )
    }

    func applicationDidFinishLaunching(_ notification: Notification) {
        if RuntimeEvidence.runIfRequested(
            arguments: CommandLine.arguments, environment: Paths.gatedEnvironment())
        {
            return
        }

        ctx.singleInstance = ctx.singleInstance ?? SingleInstanceController()
        if ctx.singleInstance?.acquire() == false {
            Log.line("another instance is already running — exiting")
            NSApp.terminate(nil)
            return
        }

        Log.line(
            AttentionEvidenceLog.startLine(
                version: ctx.version, pid: ProcessInfo.processInfo.processIdentifier))

        Telemetry.shared.startMetricsHeartbeat()
        Telemetry.shared.record(.appStart, daemonHealthy: false)

        ctx.supervisor = ctx.supervisor ?? DaemonSupervisor()
        ctx.windows = ctx.windows ?? WindowManager()
        ctx.menuBar = ctx.menuBar ?? MenuBarController()
        ctx.appMenu = ctx.appMenu ?? AppMenuController()
        ctx.notifications = ctx.notifications ?? NotificationController()
        ctx.dockBadge = ctx.dockBadge ?? DockBadgeController()
        ctx.deepLink = ctx.deepLink ?? DeepLinkController()
        ctx.loginItem = ctx.loginItem ?? LoginItemController()
        ctx.updater = ctx.updater ?? UpdaterController()
        ctx.rollbackController = ctx.rollbackController ?? RollbackController()
        ctx.webBridge = ctx.webBridge ?? RPCBridge()
        ctx.attentionPoller = ctx.attentionPoller ?? AttentionPoller()
        ctx.pluginDaemons = ctx.pluginDaemons ?? PluginDaemons()

        (ctx.supervisor as? DaemonSupervisor)?.portStateChanged = { revoked in
            Task { @MainActor in
                if revoked {
                    AppContext.shared.windows?.showReconnecting()
                } else {
                    AppContext.shared.windows?.syncMainOrigin()
                }
            }
        }

        NotificationCenter.default.addObserver(
            forName: .ssgRetryStartup, object: nil, queue: .main
        ) { [weak self] _ in
            MainActor.assumeIsolated { self?.startupSequence() }
        }

        fenced("engineFloor.check") { checkEngineFloor() }
        fenced("wakeRefresh.start") { wakeRefresh.start() }
        fenced("menuBar.install") { ctx.menuBar?.install() }
        fenced("appMenu.install") { ctx.appMenu?.install() }
        fenced("updater.start") { ctx.updater?.start() }
        fenced("pathRegistration.ensureInstalled") { PathRegistration.ensureInstalled() }
        fenced("duplicateInstall.check") { checkDuplicateInstalls() }
        fenced("windows.showSetup") { ctx.windows?.showSetup() }

        startupSequence()
    }

    func applicationShouldTerminateAfterLastWindowClosed(_ sender: NSApplication) -> Bool {
        false
    }

    func applicationShouldHandleReopen(_ sender: NSApplication, hasVisibleWindows flag: Bool) -> Bool {
        guard ctx.supervisor?.handles != nil, WizardStateStore.isComplete() else { return true }
        Log.line("reopen — focusing main window")
        ctx.windows?.showMain(path: "")
        return true
    }

    func application(_ application: NSApplication, open urls: [URL]) {
        for url in urls { ctx.deepLink?.handle(url: url) }
    }

    func applicationWillTerminate(_ notification: Notification) {
        let wasDaemonHealthy = ctx.supervisor?.handles != nil
        ctx.logShutdownInitiator(fallback: .terminate)
        ctx.terminalExecSubscriber?.stop()
        ctx.attentionPoller?.stop()
        ctx.dockBadge?.stop()
        wakeRefresh.stop()
        ctx.stopSupervisor(fallback: .terminate)
        ctx.singleInstance?.release()
        Telemetry.shared.record(.appStop, daemonHealthy: wasDaemonHealthy)
        Telemetry.shared.shutdown()
    }

    @objc private func handleGetURLEvent(_ event: NSAppleEventDescriptor, withReplyEvent: NSAppleEventDescriptor) {
        guard let s = event.paramDescriptor(forKeyword: AEKeyword(keyDirectObject))?.stringValue,
            let url = URL(string: s)
        else { return }
        ctx.deepLink?.handle(url: url)
    }

    func startupSequence() {
        guard !startupInFlight else {
            Log.line("startupSequence already in flight — ignoring duplicate trigger")
            return
        }
        startupInFlight = true

        ctx.windows?.emitSetupStatus(.resolving)
        guard SsgPath.resolveUnverified() != nil else {
            ctx.windows?.emitSetupStatus(
                .error(
                    stage: .ssgNotFound,
                    message: "Bundled `ssg` binary is missing and none was found on PATH or in ~/.sigmashake/bin."
                ))
            startupInFlight = false
            return
        }

        continueStartup()
    }

    func continueStartup() {
        ctx.windows?.emitSetupStatus(.startingDaemon)

        let supervisor = ctx.supervisor
        Task.detached(priority: .userInitiated) { [weak self] in
            do {
                _ = try supervisor?.start()
                await self?.onDaemonReady()
            } catch let e as SupervisorError {
                await self?.onStartupError(stage: e.stage, message: e.detail)
            } catch {
                await self?.onStartupError(stage: .daemonFailed, message: "\(error)")
            }
        }
    }

    func onStartupError(stage: SetupErrorStage, message: String) {
        ctx.windows?.emitSetupStatus(.error(stage: stage, message: message))
        startupInFlight = false
    }

    private func onDaemonReady() {
        ctx.loginItem?.ensureFirstRun()

        ctx.windows?.emitSetupStatus(.ready)
        startPluginDaemons()

        ctx.notifications?.installHandler { [weak self] identifier in
            Log.line("notification-activated: id=\(identifier)")
            let path: String
            if identifier.hasPrefix("config-tamper-") {
                path = "/config-guard"
            } else if identifier.hasPrefix("memory-tamper-") {
                path = "/memory-guard"
            } else if identifier.hasPrefix("ssg-update-") {
                path = SsgPath.isMAS ? "/" : "/?update=ssg"
            } else if identifier.hasPrefix("session-attention-")
                || identifier.hasPrefix("attention-count-")
            {
                path = ""
            } else {
                path = ""
            }
            self?.ctx.windows?.showMain(path: path)
        }
        ctx.dockBadge?.start()

        ctx.attentionPoller?.start()

        if let supervisor = ctx.supervisor, supervisor.handles?.dashboardPort != nil {
            let subscriber = TerminalExecSubscriber { [weak self] event in
                self?.ctx.windows?.navigateToTerminal(sessionId: event.sessionId)
            }
            ctx.terminalExecSubscriber = subscriber
            subscriber.start(port: { supervisor.handles?.dashboardPort }, token: { DashboardToken.read() })
        }

        if WizardStateStore.isComplete() {
            ctx.windows?.showMain(path: "")
            ctx.deepLink?.flushPendingFileOpens()
        } else {
            ctx.windows?.showWizard()
        }

        startProtectionHealthPoll()

        DispatchQueue.main.asyncAfter(deadline: .now() + 0.4) { [weak self] in
            self?.ctx.windows?.closeSetup()
        }
        startupInFlight = false

        if !Paths.isRunningUnitTests {
            DispatchQueue.main.asyncAfter(deadline: .now() + 1.0) {
                OssNotice.showIfNeeded()
            }
        }
    }

    func startPluginDaemons() {
        guard let plugins = ctx.pluginDaemons else { return }
        let servePort = ctx.supervisor?.handles?.dashboardPort
        Task.detached(priority: .utility) {
            _ = plugins.startAll(servePort: servePort)
        }
    }

    private static let protectionPollInterval: TimeInterval = 30

    private var lastConfigCriticalOpen = -1

    private var lastMemoryCriticalOpen = -1

    private var lastNotifiedSsgUpdateVersion: String?

    private var protectionPollTimer: Timer?

    private func startProtectionHealthPoll() {
        pollProtectionHealthOnce()
        protectionPollTimer?.invalidate()
        let timer = Timer.scheduledTimer(
            withTimeInterval: Self.protectionPollInterval, repeats: true
        ) { [weak self] _ in
            MainActor.assumeIsolated { self?.pollProtectionHealthOnce() }
        }
        RunLoop.main.add(timer, forMode: .common)
        protectionPollTimer = timer
    }

    private func pollProtectionHealthOnce() {
        guard let port = ctx.supervisor?.handles?.dashboardPort,
            let supervisor = ctx.supervisor
        else { return }
        Task.detached(priority: .utility) { [weak self] in
            supervisor.reconcileVersion()
            let status = supervisor.probeConfigGuardHealth(port: port, timeoutMs: 3000)
            let memStatus = supervisor.probeMemoryGuardHealth(port: port, timeoutMs: 3000)
            let weakSelf = self
            await MainActor.run {
                weakSelf?.applyProtectionStatus(status)
                weakSelf?.applyMemoryProtectionStatus(memStatus)
            }
        }
    }

    func applyProtectionStatus(_ status: ProtectionStatus) {
        ctx.protectionStatus = status
        ctx.menuBar?.refresh()

        if status.present {
            let prevCritical = lastConfigCriticalOpen
            lastConfigCriticalOpen = status.driftCriticalOpen
            if status.isTamper, status.driftCriticalOpen > prevCritical {
                ctx.notifications?.notify(
                    identifier: "config-tamper",
                    title: "SigmaShake",
                    body: "AI-agent config tamper detected - open the dashboard to review",
                    subtitle: nil,
                    silent: false
                )
                Log.line(
                    "configguard: tamper detected (criticalOpen=\(status.driftCriticalOpen), lastEventAt=\(status.lastEventAt)) — notified"
                )
            }
        }

        let ssgUpdateOffered = status.ssgUpdateAvailable && !SsgPath.isMAS
        let ssgVersion = ssgUpdateOffered ? status.ssgLatestVersion : nil
        ctx.pendingSsgUpdate = ssgVersion
        ctx.menuBar?.setPendingSsgUpdate(version: ssgVersion)
        if ssgUpdateOffered, !status.ssgLatestVersion.isEmpty,
            status.ssgLatestVersion != lastNotifiedSsgUpdateVersion
        {
            lastNotifiedSsgUpdateVersion = status.ssgLatestVersion
            ctx.notifications?.notify(
                identifier: "ssg-update-\(status.ssgLatestVersion)",
                title: "SigmaShake",
                body: "SSG update available - v\(status.ssgLatestVersion). Open the dashboard to update.",
                subtitle: nil,
                silent: false
            )
            Log.line("ssg-update: update available (v\(status.ssgLatestVersion)) — notified")
        }
    }

    func applyMemoryProtectionStatus(_ status: MemoryProtectionStatus) {
        ctx.memoryProtectionStatus = status
        ctx.menuBar?.refresh()

        if status.present {
            let prevCritical = lastMemoryCriticalOpen
            lastMemoryCriticalOpen = status.driftCriticalOpen
            if status.isTamper, status.driftCriticalOpen > prevCritical {
                ctx.notifications?.notify(
                    identifier: "memory-tamper",
                    title: "SigmaShake",
                    body: "AI-agent memory tamper detected - open the dashboard to review",
                    subtitle: nil,
                    silent: false
                )
                Log.line(
                    "memoryguard: tamper detected (criticalOpen=\(status.driftCriticalOpen), lastEventAt=\(status.lastEventAt)) — notified"
                )
            }
        }
    }

    private func fenced(_ label: String, _ body: () throws -> Void) {
        do { try body() } catch { Log.line("\(label) threw: \(error)") }
    }

    func checkEngineFloor(
        osVersion: OperatingSystemVersion = ProcessInfo.processInfo.operatingSystemVersion
    ) {
        EngineFloor.checkAtLaunch(osVersion: osVersion) { title, body in
            ctx.notifications?.notify(
                identifier: "engine-floor", title: title, body: body, subtitle: nil, silent: true)
        }
    }

    func checkDuplicateInstalls() {
        guard !Paths.isRunningUnitTests else { return }
        let duplicates = DuplicateInstallDetector.scanRunningInstall()
        guard !duplicates.isEmpty else { return }
        Log.line(
            "duplicate-install: found \(duplicates.count) other install(s): "
                + duplicates.map(\.path).joined(separator: ", "))
        ctx.notifications?.notify(
            identifier: "duplicate-install",
            title: "Multiple SigmaShake Desktop installs found",
            body: DuplicateInstallDetector.noticeBody(for: duplicates),
            subtitle: nil,
            silent: true
        )
    }
}
