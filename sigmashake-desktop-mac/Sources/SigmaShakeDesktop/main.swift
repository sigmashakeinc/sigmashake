import AppKit

if ChildLifetime.requested(CommandLine.arguments) {
    ChildLifetime.resetSignalsForWatchdog()
    guard let watchdog = ChildLifetime.parse(CommandLine.arguments) else { exit(64) }
    exit(ChildLifetime.runWatchdog(owner: watchdog.owner, children: watchdog.children))
}

if LoginItemUninstall.requested(CommandLine.arguments) {
    exit(LoginItemUninstall.run())
}

if SsfwSelfCheck.requested(CommandLine.arguments) {
    exit(SsfwSelfCheck.runBlocking())
}

if let code = MainActor.assumeIsolated({ HeadlessCli.run(CommandLine.arguments) }) {
    exit(code)
}

CrashCapture.install()

MainActor.assumeIsolated {
    let app = NSApplication.shared
    ReadOnlyVolumeGuard.enforce()
    let delegate = AppDelegate()
    app.delegate = delegate
    app.setActivationPolicy(.regular)
    SignalHandling.installGracefulShutdownHandlers()
    app.run()
}
