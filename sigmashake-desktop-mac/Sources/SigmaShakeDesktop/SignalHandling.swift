import Darwin
import Dispatch

enum SignalHandling {
    private static var sources: [DispatchSourceSignal] = []
    private static var installedOnce = false

    static var onTerminationSignal: @MainActor () -> Void = {
        AppContext.shared.gracefulShutdown()
    }

    static func installGracefulShutdownHandlers() {
        guard !installedOnce else { return }
        installedOnce = true
        for sig in [SIGTERM, SIGINT] {
            signal(sig, SIG_IGN)
            let source = DispatchSource.makeSignalSource(signal: sig, queue: .main)
            source.setEventHandler {
                Log.line("received signal \(sig) — running graceful shutdown")
                MainActor.assumeIsolated {
                    AppContext.shared.recordShutdownInitiator(sig == SIGINT ? .sigint : .sigterm)
                    onTerminationSignal()
                }
            }
            source.resume()
            sources.append(source)
        }
    }
}
