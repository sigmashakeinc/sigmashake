import AppKit

@MainActor
final class AppContext {
    static let shared = AppContext()
    private init() {}

    var supervisor: Supervisor?
    var windows: WindowManaging?
    var menuBar: MenuBarControlling?
    var appMenu: AppMenuControlling?
    var notifications: NotificationControlling?
    var dockBadge: DockBadging?
    var deepLink: DeepLinkHandling?
    var loginItem: LoginItemManaging?
    var updater: UpdaterControlling?
    var rollbackController: RollbackController?
    var singleInstance: SingleInstanceGuarding?
    var webBridge: WebBridge?
    var attentionPoller: AttentionPolling?
    var terminalExecSubscriber: TerminalExecSubscriber?
    var pluginDaemons: PluginDaemonManaging?

    var pendingApprovalCount: Int?

    let version = AppVersion.current

    var lastSetupStatus: [String: Any]?

    var protectionStatus: ProtectionStatus?

    var memoryProtectionStatus: MemoryProtectionStatus?

    var pendingSsgUpdate: String?

    var dashboardPort: Int? { supervisor?.handles?.dashboardPort }

    private func changeGovernedFolder() {
        guard
            let url = WizardRPC.promptForFolder(
                startDir: SecurityScopedBookmarks.primaryGovernedPath(),
                title: "Choose the governed folder for SigmaShake")
        else { return }
        SecurityScopedBookmarks.store(url)
        SecurityScopedBookmarks.recordPrimary(url.path)
        Log.line("governed-folder: changed to \(url.path); restarting daemon and serve")
        menuBar?.refresh()
        guard let supervisor else { return }
        Task { @MainActor in
            _ = await Task.detached { supervisor.restartForGovernedFolder() }.value
            if AppContext.shared.windows?.hasMainWindow == true {
                AppContext.shared.windows?.reloadMain()
            }
        }
    }

    func dispatch(_ action: AppAction) {
        switch action {
        case .open:
            windows?.showMain(path: "")
        case .workspace:
            windows?.showMain(path: "/plugins/workspace/")
        case .plugins:
            windows?.showMain(path: "/plugins")
        case .reload:
            windows?.reloadMain()
        case .wizard:
            windows?.showWizard()
        case .changeGovernedFolder:
            changeGovernedFolder()
        case .feedback:
            windows?.showMain(path: "/support")
        case .logs:
            Log.openTodayLog()
        case .site:
            openExternal("https://sigmashake.com")
        case .docs:
            openExternal("https://github.com/sigmashakeinc/sigmashake")
        case .privacy:
            openExternal("https://sigmashake.com/privacy")
        case .pendingApproval:
            windows?.showMain(path: "")
        case .windowOpacity100, .windowOpacity80, .windowOpacity65, .windowOpacity50, .windowOpacity35:
            if let opacity = action.windowOpacityValue {
                windows?.setMainWindowOpacity(opacity)
                menuBar?.refresh()
            }
        case .newWindow:
            windows?.showMain(path: "")
        case .closeWindow:
            NSApp.keyWindow?.performClose(nil)
        case .minimize:
            NSApp.keyWindow?.performMiniaturize(nil)
        case .zoom:
            NSApp.keyWindow?.performZoom(nil)
        case .toggleDevtools:
            NotificationCenter.default.post(name: .ssgToggleDevtools, object: nil)
        case .applyUpdate:
            updater?.checkForUpdates()
        case .updateSsg:
            windows?.showMain(path: SsgPath.isMAS ? "/" : "/?update=ssg")
        case .configGuard:
            windows?.showMain(path: "/config-guard")
        case .memoryGuard:
            windows?.showMain(path: "/memory-guard")
        case .autostartToggle:
            handleAutostartToggle()
        case .keepSessionsToggle:
            handleKeepSessionsToggle()
        case .rollback:
            rollbackController?.startRollback()
        case .about:
            showAboutDialog()
        case .quit:
            gracefulShutdown(.menuQuit)
        case .quitAndStop:
            gracefulShutdown(.quitAndStop)
        }
    }

    enum ShutdownInitiator: String {
        case menuQuit = "menu-quit"
        case quitAndStop = "quit-and-stop"
        case terminate = "cmd-q/terminate"
        case sigterm
        case sigint
        case sparkleRelaunch = "sparkle-relaunch"
        case rollback
        case wizard
        case unknown
    }

    private(set) var shutdownInitiator: ShutdownInitiator?
    private var shutdownInitiatorLogged = false

    func recordShutdownInitiator(_ initiator: ShutdownInitiator) {
        if shutdownInitiator == nil { shutdownInitiator = initiator }
    }

    func logShutdownInitiator(fallback: ShutdownInitiator) {
        guard !shutdownInitiatorLogged else { return }
        shutdownInitiatorLogged = true
        Log.line("shutdown: initiator=\((shutdownInitiator ?? fallback).rawValue)")
    }

    func resetShutdownStateForTesting() {
        shutdownInitiator = nil
        shutdownInitiatorLogged = false
    }

    func gracefulShutdown(_ initiator: ShutdownInitiator = .unknown) {
        shutdownCleanup(initiator)
        NSApp.terminate(nil)
    }

    func shutdownCleanup(_ initiator: ShutdownInitiator = .unknown) {
        recordShutdownInitiator(initiator)
        logShutdownInitiator(fallback: initiator)
        attentionPoller?.stop()
        dockBadge?.stop()
        stopSupervisor(fallback: initiator)
        menuBar?.remove()
        singleInstance?.release()
    }

    func stopSupervisor(fallback: ShutdownInitiator) {
        pluginDaemons?.stopAll()
        let disposition = ServeLifecyclePolicy.shutdownDisposition(
            initiator: shutdownInitiator ?? fallback, isMAS: SsgPath.isMAS,
            keepSessions: KeepSessionsSetting.isOn)
        switch disposition {
        case .detach: supervisor?.detach()
        case .terminate: supervisor?.stop()
        }
    }

    static var openURL: (URL) -> Void = { NSWorkspace.shared.open($0) }

    static func isSafeExternalURL(_ url: URL) -> Bool {
        guard let scheme = url.scheme?.lowercased(), scheme == "http" || scheme == "https" else {
            return false
        }
        guard let host = url.host, !host.isEmpty else { return false }
        return url.user == nil && url.password == nil
    }

    static let firstPartyExternalHosts: Set<String> = ["sigmashake.com", "www.sigmashake.com", "github.com"]

    static func isFirstPartyExternalHost(_ url: URL) -> Bool {
        guard let host = url.host?.lowercased(), !host.isEmpty else { return false }
        let known = firstPartyExternalHosts
        return known.contains(host)
    }

    static var confirmForeignHost: (String) -> Bool = { host in
        let alert = NSAlert()
        alert.alertStyle = .warning
        alert.messageText = "Open an outside website?"
        alert.informativeText = "A page asks to open \(host) in your browser. SigmaShake does not control this site."
        alert.addButton(withTitle: "Cancel")
        alert.addButton(withTitle: "Open \(host)")
        return alert.runModal() == .alertSecondButtonReturn
    }

    func openExternal(_ urlString: String) {
        guard let url = URL(string: urlString) else { return }
        guard Self.isSafeExternalURL(url) else {
            Log.line("openExternal: dropped a URL that is not a plain http or https link (scheme=\(url.scheme ?? "none"))")
            return
        }
        if !Self.isFirstPartyExternalHost(url) {
            let host = url.host ?? ""
            guard Self.confirmForeignHost(host) else {
                Log.line("openExternal: the user declined an outside host (\(host))")
                return
            }
        }
        AppContext.openURL(url)
    }

    private func handleAutostartToggle() {
        guard let loginItem else { return }
        let before = loginItem.isEnabled
        loginItem.setEnabled(!before)
        menuBar?.refresh()
        notifications?.notify(
            identifier: "autostart-toggle",
            title: loginItem.isEnabled ? "Start at Login enabled" : "Start at Login disabled",
            body: loginItem.isEnabled
                ? "SigmaShake Desktop will start automatically next time you sign in."
                : "SigmaShake Desktop will not start automatically. Re-enable any time from the menu.",
            subtitle: nil,
            silent: true
        )
    }

    private func handleKeepSessionsToggle() {
        guard !SsgPath.isMAS else { return }
        KeepSessionsSetting.isOn.toggle()
        supervisor?.applyKeepSessions()
        menuBar?.refresh()
        let on = KeepSessionsSetting.isOn
        let afterRestart = on && (supervisor?.pipeBoundChildrenRunning ?? false)
        notifications?.notify(
            identifier: "keep-sessions-toggle",
            title: on ? "Terminal sessions are kept after quit" : "Terminal sessions end on quit",
            body: on
                ? (afterRestart
                    ? "The ssg serve that runs now stops when you quit, and its terminal sessions end. The setting applies to the ssg that starts after you quit and open SigmaShake Desktop again."
                    : "A quit leaves ssg serve running, so your terminal sessions stay. This applies now.")
                : "A quit ends ssg serve and your terminal sessions. This applies now.",
            subtitle: nil,
            silent: true
        )
    }

    private func showAboutDialog() {
        aboutAlert().runModal()
    }

    func aboutAlert() -> NSAlert {
        let alert = NSAlert()
        alert.alertStyle = .informational
        alert.messageText = "About SigmaShake Desktop"
        alert.informativeText = [
            "SigmaShake Desktop",
            "Version \(version)",
            "",
            "Bundle: \(AppVersion.bundleIdentifier)",
            "AI agent governance dashboard.",
            "https://sigmashake.com",
        ].joined(separator: "\n")
        alert.addButton(withTitle: "OK")
        return alert
    }
}

extension Notification.Name {
    static let ssgToggleDevtools = Notification.Name("ssg.toggleDevtools")
    static let ssgRetryStartup = Notification.Name("ssg.retryStartup")
}
