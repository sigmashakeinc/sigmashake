import Foundation

#if canImport(Sparkle)
    import Sparkle
#endif

private let kAppcastFeedURL = "https://github.com/sigmashakeinc/sigmashake/releases/download/updates/desktop-mac-appcast.xml"

@MainActor
final class UpdaterController: NSObject, UpdaterControlling {

    #if canImport(Sparkle)

        private var controller: SPUStandardUpdaterController?
        private let delegate = SparkleDelegate()

        var canCheck: Bool { !SsgPath.isMAS }

        func start() {
            guard canCheck else {
                Log.line("updater: disabled (MAS build)")
                return
            }
            let c = SPUStandardUpdaterController(
                startingUpdater: false,
                updaterDelegate: delegate,
                userDriverDelegate: nil
            )
            controller = c
            do {
                try c.updater.start()
                Log.line("updater: Sparkle started (feed=\(kAppcastFeedURL))")
            } catch {
                Log.line("updater: Sparkle start failed: \(error)")
            }
        }

        func checkForUpdates() {
            guard canCheck else {
                Log.line("updater: checkForUpdates ignored (MAS build)")
                return
            }
            guard let controller else {
                Log.line("updater: checkForUpdates before start() — ignoring")
                return
            }
            controller.checkForUpdates(nil)
        }

    #else

        var canCheck: Bool { false }

        func start() {
            Log.line("updater: Sparkle not wired (SPM dependency not yet added)")
        }

        func checkForUpdates() {
            Log.line("updater: checkForUpdates — Sparkle not wired")
        }

    #endif
}

#if canImport(Sparkle)

    @MainActor
    final class SparkleDelegate: NSObject, SPUUpdaterDelegate {

        nonisolated func feedURLString(for updater: SPUUpdater) -> String? {
            kAppcastFeedURL
        }

        nonisolated func updater(_ updater: SPUUpdater, didFindValidUpdate item: SUAppcastItem) {
            let version = item.displayVersionString
            let hash = item.versionString
            Log.line("updater: ready to apply (version=\(version))")
            MainActor.assumeIsolated {
                AppContext.shared.menuBar?.setPendingUpdate(version: version)
                UpdaterController.notifyDesktopUpdate(hash: hash, version: version)
                UpdaterController.recordUpdateState(hash: hash, version: version)
                Telemetry.shared.record(
                    .updateCheck,
                    daemonHealthy: AppContext.shared.dashboardPort != nil)
            }
        }

        nonisolated func updaterWillRelaunchApplication(_ updater: SPUUpdater) {
            MainActor.assumeIsolated {
                AppContext.shared.recordShutdownInitiator(.sparkleRelaunch)
            }
        }

        nonisolated func updaterDidNotFindUpdate(_ updater: SPUUpdater) {
            Log.line("updater: no update available")
        }

        nonisolated func updater(
            _ updater: SPUUpdater,
            shouldProceedWithUpdate updateItem: SUAppcastItem,
            updateCheck: SPUUpdateCheck
        ) throws {
            let itemVersion = updateItem.versionString
            let pin = RollbackPinStore.load()
            if RollbackVeto.shouldSkip(itemVersion: itemVersion, pin: pin) {
                Log.line("updater: vetoing v\(itemVersion) — rollback pin skips it")
                throw NSError(
                    domain: "com.sigmashake.desktop.rollback",
                    code: 1,
                    userInfo: [
                        NSLocalizedDescriptionKey:
                            "Version \(itemVersion) was rolled back by the user and is currently skipped."
                    ])
            }
            if RollbackVeto.supersedes(itemVersion: itemVersion, pin: pin) {
                RollbackPinStore.clear()
            }
        }

        nonisolated func updater(_ updater: SPUUpdater, didAbortWithError error: Error) {
            Log.line("updater: aborted: \(error)")
        }
    }

    extension UpdaterController {
        static func notifyDesktopUpdate(hash: String, version: String) {
            guard let port = AppContext.shared.dashboardPort else {
                Log.line("updater: notifyDesktopUpdate skipped — daemon port unknown")
                return
            }
            let raw = "http://127.0.0.1:\(port)/api/notify-desktop-update"
            guard let url = URL(string: DashboardToken.withToken(raw)) else {
                Log.line("updater: notifyDesktopUpdate skipped — bad URL")
                return
            }
            var req = URLRequest(url: url, timeoutInterval: 2.0)
            req.httpMethod = "POST"
            req.setValue("application/json", forHTTPHeaderField: "Content-Type")
            let token = DashboardToken.read()
            if !token.isEmpty {
                req.setValue(token, forHTTPHeaderField: "X-SigmaShake-Token")
            }
            req.httpBody = JSON.string(["hash": hash, "version": version]).data(using: .utf8)

            URLSession.shared.dataTask(with: req) { _, _, error in
                if let error {
                    Log.line("updater: notifyDesktopUpdate failed: \(error)")
                }
            }.resume()
        }

        static func recordUpdateState(hash: String, version: String) {
            let path = (Paths.sigmashakeHome() as NSString)
                .appendingPathComponent("desktop-update-state.json")
            let dir = (path as NSString).deletingLastPathComponent
            let iso = ISO8601DateFormatter()
            let payload: [String: Any] = [
                "notifiedHash": hash,
                "notifiedVersion": version,
                "notifiedAt": iso.string(from: Date()),
            ]
            let body = JSON.string(payload)
            let fm = FileManager.default
            do {
                try fm.createDirectory(atPath: dir, withIntermediateDirectories: true)
                let tmpPath = path + ".\(ProcessInfo.processInfo.globallyUniqueString).tmp"
                try body.write(toFile: tmpPath, atomically: false, encoding: .utf8)
                if fm.fileExists(atPath: path) {
                    _ = try? fm.removeItem(atPath: path)
                }
                try fm.moveItem(atPath: tmpPath, toPath: path)
                Log.line("updater: recorded update state at \(path) (version=\(version))")
            } catch {
                Log.line("updater: recordUpdateState failed: \(error)")
            }
        }
    }

#endif
