import Foundation
import Security
import XCTest

@testable import SigmaShakeDesktop

final class SsgAdoptRefusalMessageTests: SSDTestCase {
    private var savedStatic: SsgSignatureCheck.Validator!
    private var savedRunning: SsgRunningCodeCheck.Validator!
    private var savedDevLaneAllowed = true

    override func setUpWithError() throws {
        try super.setUpWithError()
        savedStatic = SsgSignatureCheck.validator
        savedRunning = SsgRunningCodeCheck.validator
        savedDevLaneAllowed = SsgSignatureCheck.devLaneAllowed
        SsgSignatureCheck.resetCacheForTests()
        SsgSignatureCheck.devLaneAllowed = false
        SsgSignatureCheck.validator = { _, _ in errSecSuccess }
        SsgRunningCodeCheck.validator = { _, _ in OSStatus(errSecCSReqFailed) }
    }

    override func tearDown() {
        SsgSignatureCheck.validator = savedStatic
        SsgRunningCodeCheck.validator = savedRunning
        SsgSignatureCheck.devLaneAllowed = savedDevLaneAllowed
        SsgSignatureCheck.resetCacheForTests()
        super.tearDown()
    }

    private func refusal(
        _ supervisor: DaemonSupervisor, pid: Int32?, state: LaunchdState, label: String
    ) -> DaemonSupervisor.AdoptRefusal? {
        supervisor.processExecutablePath = { _ in "/opt/other/ssg" }
        return supervisor.adoptRefusal(
            what: "serve on :5599", pid: pid, ssgPath: "/opt/app/ssg", port: nil, job: (label, { state }))
    }

    private typealias LaunchdState = DaemonSupervisor.LaunchdJob

    func testARefusalNamesThePidTheExecutableAndTheLaunchdJob() throws {
        let supervisor = DaemonSupervisor(ports: [1])
        let found = try XCTUnwrap(
            refusal(supervisor, pid: 4242, state: .pid(4242), label: DaemonSupervisor.serveLaunchdLabel))
        XCTAssertEqual(found.executable, "/opt/other/ssg")
        XCTAssertEqual(found.pid, 4242)
        if SsgPath.isMAS {
            XCTAssertNil(found.jobLabel, "MAS never asks launchd")
            XCTAssertEqual(found.subject, "(pid=4242, runs /opt/other/ssg)")
        } else {
            XCTAssertEqual(found.jobLabel, "com.sigmashake.ssg-serve")
            XCTAssertEqual(found.subject, "(pid=4242, runs /opt/other/ssg, launchd job com.sigmashake.ssg-serve)")
        }
    }

    func testALaunchdJobThatRunsAnotherPidOrIsNotReadableGivesNoLabel() throws {
        let supervisor = DaemonSupervisor(ports: [1])
        for state in [LaunchdState.pid(1), .noPid, .unreadable] {
            let found = try XCTUnwrap(
                refusal(supervisor, pid: 4242, state: state, label: DaemonSupervisor.daemonLaunchdLabel))
            XCTAssertNil(found.jobLabel, "\(state)")
            XCTAssertEqual(found.subject, "(pid=4242, runs /opt/other/ssg)")
        }
    }

    func testAnUnknownPidGivesAnHonestSubject() throws {
        let supervisor = DaemonSupervisor(ports: [1])
        let found = try XCTUnwrap(
            refusal(supervisor, pid: nil, state: .pid(4242), label: DaemonSupervisor.serveLaunchdLabel))
        XCTAssertNil(found.executable)
        XCTAssertNil(found.jobLabel)
        XCTAssertEqual(found.subject, "(process not known)")
    }

    func testTheServeJobSeamReadsTheLabelOfTheCliServeAgent() {
        XCTAssertEqual(DaemonSupervisor.serveLaunchdLabel, "com.sigmashake.ssg-serve")
        let supervisor = DaemonSupervisor(ports: [1])
        XCTAssertEqual(
            supervisor.launchdServeJobState(),
            DaemonSupervisor.readLaunchdJob(label: DaemonSupervisor.serveLaunchdLabel))
    }
}
