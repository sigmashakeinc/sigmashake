import Foundation
import XCTest

@testable import SigmaShakeDesktop

final class MockSupervisorGuardTests: XCTestCase {

    private static let iterations = 20_000

    func testDetachedTaskAndTestThreadShareHandlesWithoutLosingACall() {
        let mock = MockSupervisor()
        let finished = expectation(description: "detached task finished")
        Task.detached {
            for _ in 0..<MockSupervisorGuardTests.iterations {
                _ = try? mock.start()
                _ = mock.handles
                mock.stop()
            }
            finished.fulfill()
        }
        for _ in 0..<200 {
            _ = mock.handles
            mock.handles = nil
            _ = mock.probeDashboardHealthz(port: 8765, timeoutMs: 1)
        }
        wait(for: [finished], timeout: 4.0)
        XCTAssertEqual(mock.log.count("start"), MockSupervisorGuardTests.iterations)
        XCTAssertEqual(mock.log.count("stop"), MockSupervisorGuardTests.iterations)
        XCTAssertNil(mock.handles)
    }

    func testResultFieldsCanBeWrittenWhileTheProbesRun() {
        let mock = MockSupervisor()
        let finished = expectation(description: "probe task finished")
        Task.detached {
            for _ in 0..<MockSupervisorGuardTests.iterations {
                _ = mock.probeConfigGuardHealth(port: 8765, timeoutMs: 1)
                _ = mock.probeMemoryGuardHealth(port: 8765, timeoutMs: 1)
                _ = mock.probeDashboardHealthz(port: 8765, timeoutMs: 1)
                _ = try? mock.start()
            }
            finished.fulfill()
        }
        for i in 0..<200 {
            mock.dashboardHealthzResult = i % 2 == 0 ? 200 : 401
            mock.protectionStatusResult = ProtectionStatus()
            mock.memoryProtectionStatusResult = MemoryProtectionStatus()
            mock.startResult = .success(
                DaemonHandles(dashboardPort: 8765, adopted: i % 2 == 0, daemonPID: 1, servePID: 2))
        }
        wait(for: [finished], timeout: 4.0)
        XCTAssertEqual(mock.log.count("probeConfigGuardHealth"), MockSupervisorGuardTests.iterations)
        XCTAssertEqual(mock.log.count("probeMemoryGuardHealth"), MockSupervisorGuardTests.iterations)
        XCTAssertEqual(mock.log.count("start"), MockSupervisorGuardTests.iterations)

        mock.dashboardHealthzResult = 503
        XCTAssertEqual(mock.probeDashboardHealthz(port: 8765, timeoutMs: 1), 503)
        XCTAssertEqual(mock.log.count("probeDashboardHealthz"), MockSupervisorGuardTests.iterations + 1)
    }

    func testEveryFieldRoundTripsOnOneThread() {
        let mock = MockSupervisor()
        XCTAssertNil(mock.handles)
        XCTAssertEqual(mock.dashboardHealthzResult, 200)

        let handles = DaemonHandles(dashboardPort: 5599, adopted: true, daemonPID: 7, servePID: 8)
        mock.handles = handles
        XCTAssertEqual(mock.handles?.dashboardPort, 5599)
        XCTAssertEqual(mock.handles?.adopted, true)

        mock.dashboardHealthzResult = nil
        XCTAssertNil(mock.probeDashboardHealthz(port: 5599, timeoutMs: 1))

        mock.detach()
        XCTAssertNil(mock.handles)
        XCTAssertTrue(mock.log.contains("detach"))
    }
}
