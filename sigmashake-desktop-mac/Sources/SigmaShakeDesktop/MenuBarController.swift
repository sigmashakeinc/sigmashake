import AppKit

@MainActor
final class MenuBarController: NSObject, MenuBarControlling {
    private var statusItem: NSStatusItem?
    private var pendingUpdateVersion: String?
    private var pendingSsgUpdateVersion: String?

    private var pulseTimer: Timer?
    private var pulseOn = false

    private var loggedPulse: AttentionEvidenceLog.PulseState = .off
    static var evidenceLogLine: (String) -> Void = { Log.line($0) }

    private func notePulse(_ state: AttentionEvidenceLog.PulseState) {
        guard
            let line = AttentionEvidenceLog.pulseTransition(
                from: loggedPulse, to: state, pending: AppContext.shared.pendingApprovalCount ?? 0)
        else { return }
        loggedPulse = state
        Self.evidenceLogLine(line)
    }
    static let pulseInterval: TimeInterval = 0.7

    func install() {
        let item = NSStatusBar.system.statusItem(withLength: NSStatusItem.variableLength)
        statusItem = item

        if let button = item.button {
            if let img = NSImage(
                systemSymbolName: "shield.lefthalf.filled",
                accessibilityDescription: "SigmaShake Desktop")
            {
                img.isTemplate = true
                button.image = img
            } else {
                button.image = Self.fallbackTemplateImage()
            }
            button.toolTip = "SigmaShake Desktop"
        }

        item.menu = buildMenu()
        applyAttentionAffordance()
    }

    func refresh() {
        guard let statusItem else { return }
        statusItem.menu = buildMenu()
        applyAttentionAffordance()
    }

    func remove() {
        stopPulse()
        guard let statusItem else { return }
        NSStatusBar.system.removeStatusItem(statusItem)
        self.statusItem = nil
    }

    func setPendingUpdate(version: String?) {
        pendingUpdateVersion = version
        refresh()
    }

    func setPendingSsgUpdate(version: String?) {
        pendingSsgUpdateVersion = SsgPath.isMAS ? nil : version
        refresh()
    }

    func buildMenu() -> NSMenu {
        let menu = NSMenu()
        menu.autoenablesItems = false

        menu.addItem(disabledItem("SigmaShake Desktop v\(AppContext.shared.version)"))
        menu.addItem(.separator())

        if let version = pendingUpdateVersion {
            let versionTag = version.isEmpty ? "" : "v\(version) "
            menu.addItem(
                actionItem(
                    "Update \(versionTag)ready — Restart to apply",
                    action: .applyUpdate))
            menu.addItem(.separator())
        }

        if let ssgVersion = pendingSsgUpdateVersion {
            let tag = ssgVersion.isEmpty ? "" : " — v\(ssgVersion)"
            menu.addItem(actionItem("SSG update available\(tag)", action: .updateSsg))
            menu.addItem(.separator())
        }

        if let count = AppContext.shared.pendingApprovalCount, count > 0 {
            menu.addItem(
                actionItem(
                    "\(count) pending approval\(count == 1 ? "" : "s") — Open Dashboard",
                    action: .pendingApproval))
            menu.addItem(.separator())
        }

        if let p = AppContext.shared.protectionStatus {
            menu.addItem(actionItem(p.badgeLabel, action: .configGuard))
        }

        if let m = AppContext.shared.memoryProtectionStatus {
            menu.addItem(actionItem(m.badgeLabel, action: .memoryGuard))
        }

        if AppContext.shared.protectionStatus != nil
            || AppContext.shared.memoryProtectionStatus != nil
        {
            menu.addItem(.separator())
        }

        menu.addItem(actionItem("Open Dashboard", action: .open))
        menu.addItem(actionItem("Open Workspace", action: .workspace))
        if !SsgPath.isMAS {
            menu.addItem(actionItem("Open Plugins", action: .plugins))
        }
        menu.addItem(actionItem("Reload Dashboard", action: .reload))

        menu.addItem(.separator())
        menu.addItem(actionItem("First-run Wizard", action: .wizard))
        let folderInfo = NSMenuItem(
            title: SecurityScopedBookmarks.folderLabel(
                path: SecurityScopedBookmarks.primaryGovernedPath(), home: Paths.homeDir()),
            action: nil, keyEquivalent: "")
        folderInfo.isEnabled = false
        menu.addItem(folderInfo)
        menu.addItem(actionItem("Change Governed Folder…", action: .changeGovernedFolder))
        menu.addItem(actionItem("View Logs", action: .logs))
        if !SsgPath.isMAS {
            menu.addItem(actionItem("Roll Back to Previous Version…", action: .rollback))
        }

        if let loginItem = AppContext.shared.loginItem {
            menu.addItem(.separator())
            let toggle = actionItem("Start at Login", action: .autostartToggle)
            toggle.state = loginItem.isEnabled ? .on : .off
            menu.addItem(toggle)
        }

        if !SsgPath.isMAS {
            if AppContext.shared.loginItem == nil { menu.addItem(.separator()) }
            let pending = KeepSessionsSetting.isOn && (AppContext.shared.supervisor?.pipeBoundChildrenRunning ?? false)
            let keep = actionItem(
                pending ? "\(KeepSessionsSetting.label) (applies after quit and reopen)" : KeepSessionsSetting.label,
                action: .keepSessionsToggle)
            keep.state = KeepSessionsSetting.isOn ? .on : .off
            menu.addItem(keep)
        }

        menu.addItem(.separator())
        menu.addItem(opacityMenuItem())

        menu.addItem(.separator())
        menu.addItem(actionItem("About SigmaShake", action: .about))
        menu.addItem(actionItem("SigmaShake.com", action: .site))
        menu.addItem(actionItem("Docs", action: .docs))
        menu.addItem(actionItem("Privacy Policy", action: .privacy))

        menu.addItem(.separator())
        menu.addItem(actionItem("Quit", action: .quit))
        if !SsgPath.isMAS {
            menu.addItem(actionItem("Quit and Stop SSG", action: .quitAndStop))
        }

        return menu
    }

    static var reduceMotionProvider: () -> Bool = {
        NSWorkspace.shared.accessibilityDisplayShouldReduceMotion
    }

    func currentAttentionInput() -> MenuBarAttentionInput {
        MenuBarAttentionInput(
            pendingUpdateVersion: pendingUpdateVersion,
            pendingApprovalCount: AppContext.shared.pendingApprovalCount,
            protection: AppContext.shared.protectionStatus,
            memoryProtection: AppContext.shared.memoryProtectionStatus,
            reduceMotion: Self.reduceMotionProvider()
        )
    }

    private func applyAttentionAffordance() {
        guard let button = statusItem?.button else {
            stopPulse()
            return
        }
        let decision = MenuBarAttention.decide(currentAttentionInput())
        button.toolTip = decision.tooltip

        if decision.animate {
            startPulse()
        } else {
            stopPulse()
            setIcon(decision.icon, pulsePhaseOn: false)
            notePulse(decision.icon == .pendingAttention(pulsing: false) ? .steady : .off)
        }
    }

    private func startPulse() {
        pulseOn = true
        setIcon(.pendingAttention(pulsing: true), pulsePhaseOn: pulseOn)
        notePulse(.on)
        guard pulseTimer == nil else { return }
        let t = Timer(timeInterval: Self.pulseInterval, repeats: true) { [weak self] _ in
            MainActor.assumeIsolated { self?.tickPulse() }
        }
        RunLoop.main.add(t, forMode: .common)
        pulseTimer = t
    }

    private func tickPulse() {
        guard let button = statusItem?.button else { stopPulse(); return }
        pulseOn.toggle()
        button.contentTintColor =
            pulseOn ? NSColor.systemRed : NSColor.systemRed.withAlphaComponent(0.35)
    }

    private func stopPulse() {
        pulseTimer?.invalidate()
        pulseTimer = nil
        pulseOn = false
    }

    private func setIcon(_ icon: MenuBarIcon, pulsePhaseOn: Bool) {
        guard let button = statusItem?.button else { return }
        switch icon {
        case .calmShield:
            button.contentTintColor = nil
            if let img = NSImage(
                systemSymbolName: "shield.lefthalf.filled",
                accessibilityDescription: "SigmaShake Desktop")
            {
                img.isTemplate = true
                button.image = img
            } else {
                button.image = Self.fallbackTemplateImage()
            }

        case .tamperShield:
            if let img = NSImage(
                systemSymbolName: "exclamationmark.shield.fill",
                accessibilityDescription: "Config Guard: tamper detected")
            {
                img.isTemplate = false
                button.image = img
            }
            button.contentTintColor = NSColor.systemRed

        case .pendingAttention(let pulsing):
            if let img = NSImage(
                systemSymbolName: "exclamationmark.bubble.fill",
                accessibilityDescription: "Sessions awaiting approval")
            {
                img.isTemplate = false
                button.image = img
            }
            button.contentTintColor =
                (pulsing && !pulsePhaseOn)
                ? NSColor.systemRed.withAlphaComponent(0.35)
                : NSColor.systemRed
        }
    }

    private func disabledItem(_ title: String) -> NSMenuItem {
        let item = NSMenuItem(title: title, action: nil, keyEquivalent: "")
        item.isEnabled = false
        return item
    }

    private func actionItem(_ title: String, action: AppAction) -> NSMenuItem {
        let item = NSMenuItem(title: title, action: #selector(fire(_:)), keyEquivalent: "")
        item.target = self
        item.isEnabled = true
        item.representedObject = action
        return item
    }

    static var currentOpacityProvider: () -> Double = {
        resolveDesktopWindowOpacity(
            getenv: { Paths.env($0) }, persisted: persistedDesktopWindowOpacity()
        ).opacity
    }

    func opacityMenuItem() -> NSMenuItem {
        let current = Self.currentOpacityProvider()
        let submenu = NSMenu(title: "Window Opacity")
        submenu.autoenablesItems = false
        for preset in AppAction.windowOpacityPresets {
            guard let value = preset.windowOpacityValue else { continue }
            let item = actionItem("Window opacity \(Int((value * 100).rounded()))%", action: preset)
            item.state = abs(value - current) < 0.005 ? .on : .off
            submenu.addItem(item)
        }
        let parent = NSMenuItem(title: "Window Opacity", action: nil, keyEquivalent: "")
        parent.submenu = submenu
        return parent
    }

    @objc private func fire(_ sender: NSMenuItem) {
        guard let action = sender.representedObject as? AppAction else {
            Log.line("menu-bar: item '\(sender.title)' has no AppAction — ignored")
            return
        }
        AppContext.shared.dispatch(action)
    }

    private static func fallbackTemplateImage() -> NSImage {
        let size = NSSize(width: 16, height: 16)
        let image = NSImage(size: size, flipped: false) { rect in
            NSColor.black.setFill()
            NSBezierPath(ovalIn: rect.insetBy(dx: 2, dy: 2)).fill()
            return true
        }
        image.isTemplate = true
        return image
    }
}
