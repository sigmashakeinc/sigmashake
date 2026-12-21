import Darwin
import XCTest

@testable import SigmaShakeDesktop

@MainActor
final class SignalHandlingTests: SSDTestCase {

    override func tearDown() {
        SignalHandling.onTerminationSignal = { AppContext.shared.gracefulShutdown() }
        super.tearDown()
    }

    private func pump(timeout: TimeInterval = 4.0, until cond: () -> Bool) -> Bool {
        let deadline = Date().addingTimeInterval(timeout)
        while Date() < deadline {
            if cond() { return true }
            RunLoop.current.run(mode: .default, before: Date().addingTimeInterval(0.02))
        }
        return cond()
    }

    func testRealSigtermReachesGracefulShutdownSeam() {
        var received: [Int32] = []
        SignalHandling.onTerminationSignal = { received.append(SIGTERM) }

        SignalHandling.installGracefulShutdownHandlers()
        kill(getpid(), SIGTERM)

        XCTAssertTrue(
            pump { received.count >= 1 },
            "a real SIGTERM delivered to this process must invoke SignalHandling.onTerminationSignal — "
                + "if this hangs, signal(SIGTERM, SIG_IGN) + the DispatchSourceSignal wiring regressed and "
                + "the process would have died outright instead"
        )
    }

    func testInstallIsIdempotent() {
        SignalHandling.installGracefulShutdownHandlers()
        var callCount = 0
        SignalHandling.onTerminationSignal = { callCount += 1 }
        SignalHandling.installGracefulShutdownHandlers()

        kill(getpid(), SIGINT)
        XCTAssertTrue(pump { callCount >= 1 })
        RunLoop.current.run(mode: .default, before: Date().addingTimeInterval(0.3))
        XCTAssertEqual(callCount, 1, "installGracefulShutdownHandlers() must be idempotent")
    }
}
