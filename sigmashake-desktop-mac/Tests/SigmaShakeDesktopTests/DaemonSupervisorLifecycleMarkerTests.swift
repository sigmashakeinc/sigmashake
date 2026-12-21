import Foundation
import XCTest

@testable import SigmaShakeDesktop

final class DaemonSupervisorLifecycleMarkerTests: SSDTestCase {
    private func markerJSON(schemaVersion: Any? = 1, state: String? = "NORMAL") -> String {
        var fields: [String] = []
        if let schemaVersion { fields.append("\"schema_version\":\(schemaVersion)") }
        if let state { fields.append("\"state\":\"\(state)\"") }
        fields.append("\"operation_id\":\"op-1\"")
        fields.append("\"actor\":\"cli-uninstall\"")
        fields.append("\"updated_at\":\"2026-07-25T00:00:00Z\"")
        return "{\(fields.joined(separator: ","))}"
    }

    func testMissingMarkerIsLegacyNormalAndAllowsAdoptSpawn() {
        let sup = DaemonSupervisor(ports: [kernelAssignedPort()])
        let r = sup.readLifecycleMarker()
        XCTAssertTrue(r.legacyNormal)
        XCTAssertFalse(r.failClosed)
        XCTAssertEqual(r.state, .normal)
        XCTAssertTrue(r.mayAdoptOrSpawn)
    }

    func testNormalStateAllowsAdoptSpawn() {
        sandbox.write("lifecycle.json", markerJSON(state: "NORMAL"))
        let sup = DaemonSupervisor(ports: [kernelAssignedPort()])
        let r = sup.readLifecycleMarker()
        XCTAssertFalse(r.legacyNormal)
        XCTAssertFalse(r.failClosed)
        XCTAssertEqual(r.state, .normal)
        XCTAssertTrue(r.mayAdoptOrSpawn)
    }

    func testQuiescingStateRefusesAdoptSpawn() {
        sandbox.write("lifecycle.json", markerJSON(state: "QUIESCING"))
        let sup = DaemonSupervisor(ports: [kernelAssignedPort()])
        let r = sup.readLifecycleMarker()
        XCTAssertEqual(r.state, .quiescing)
        XCTAssertFalse(r.failClosed)
        XCTAssertFalse(r.legacyNormal)
        XCTAssertFalse(r.mayAdoptOrSpawn)
        XCTAssertTrue(sup.lifecycleBlockedDetail(r).contains("uninstall"))
    }

    func testRemovedStateRefusesAdoptSpawn() {
        sandbox.write("lifecycle.json", markerJSON(state: "REMOVED"))
        let sup = DaemonSupervisor(ports: [kernelAssignedPort()])
        let r = sup.readLifecycleMarker()
        XCTAssertEqual(r.state, .removed)
        XCTAssertFalse(r.failClosed)
        XCTAssertFalse(r.mayAdoptOrSpawn)
        XCTAssertTrue(sup.lifecycleBlockedDetail(r).contains("removed"))
    }

    func testReinstallingStateRefusesAdoptSpawn() {
        sandbox.write("lifecycle.json", markerJSON(state: "REINSTALLING"))
        let sup = DaemonSupervisor(ports: [kernelAssignedPort()])
        let r = sup.readLifecycleMarker()
        XCTAssertEqual(r.state, .reinstalling)
        XCTAssertFalse(r.failClosed)
        XCTAssertFalse(r.mayAdoptOrSpawn)
        XCTAssertTrue(sup.lifecycleBlockedDetail(r).contains("reinstall"))
    }

    func testCorruptJSONFailsClosed() {
        sandbox.write("lifecycle.json", "{not valid json")
        let sup = DaemonSupervisor(ports: [kernelAssignedPort()])
        let r = sup.readLifecycleMarker()
        XCTAssertTrue(r.failClosed)
        XCTAssertNil(r.state)
        XCTAssertFalse(r.mayAdoptOrSpawn)
        XCTAssertTrue(sup.lifecycleBlockedDetail(r).contains("ssg doctor --fix"))
    }

    func testMissingSchemaVersionFailsClosed() {
        sandbox.write("lifecycle.json", markerJSON(schemaVersion: nil, state: "NORMAL"))
        let sup = DaemonSupervisor(ports: [kernelAssignedPort()])
        let r = sup.readLifecycleMarker()
        XCTAssertTrue(r.failClosed)
        XCTAssertFalse(r.mayAdoptOrSpawn)
    }

    func testZeroSchemaVersionFailsClosed() {
        sandbox.write("lifecycle.json", markerJSON(schemaVersion: 0, state: "NORMAL"))
        let sup = DaemonSupervisor(ports: [kernelAssignedPort()])
        let r = sup.readLifecycleMarker()
        XCTAssertTrue(r.failClosed)
        XCTAssertFalse(r.mayAdoptOrSpawn)
    }

    func testFutureUnknownSchemaVersionFailsClosed() {
        sandbox.write("lifecycle.json", markerJSON(schemaVersion: 99, state: "NORMAL"))
        let sup = DaemonSupervisor(ports: [kernelAssignedPort()])
        let r = sup.readLifecycleMarker()
        XCTAssertTrue(r.failClosed)
        XCTAssertFalse(r.mayAdoptOrSpawn)
    }

    func testUnrecognizedStateFailsClosed() {
        sandbox.write("lifecycle.json", markerJSON(state: "SOMETHING_ELSE"))
        let sup = DaemonSupervisor(ports: [kernelAssignedPort()])
        let r = sup.readLifecycleMarker()
        XCTAssertTrue(r.failClosed)
        XCTAssertFalse(r.mayAdoptOrSpawn)
    }

    func testMissingStateFieldFailsClosed() {
        sandbox.write("lifecycle.json", markerJSON(state: nil))
        let sup = DaemonSupervisor(ports: [kernelAssignedPort()])
        let r = sup.readLifecycleMarker()
        XCTAssertTrue(r.failClosed)
        XCTAssertFalse(r.mayAdoptOrSpawn)
    }

    func testUnreadableMarkerFailsClosed() {
        let path = sandbox.path("lifecycle.json")
        try? FileManager.default.createDirectory(atPath: path, withIntermediateDirectories: true)
        let sup = DaemonSupervisor(ports: [kernelAssignedPort()])
        let r = sup.readLifecycleMarker()
        XCTAssertTrue(r.failClosed)
        XCTAssertFalse(r.legacyNormal)
        XCTAssertFalse(r.mayAdoptOrSpawn)
    }

    func testStartThrowsLifecycleBlockedWhenQuiescing() {
        sandbox.write("lifecycle.json", markerJSON(state: "QUIESCING"))
        FakeSsg.install(in: sandbox)
        let sup = DaemonSupervisor(ports: [kernelAssignedPort()])
        XCTAssertThrowsError(try sup.start()) { error in
            guard let supErr = error as? SupervisorError else {
                XCTFail("expected SupervisorError, got \(error)")
                return
            }
            XCTAssertEqual(supErr.kind, .lifecycleBlocked)
            XCTAssertTrue(supErr.detail.contains("QUIESCING"))
        }
        XCTAssertNil(sup.handles)
    }

    func testStartThrowsLifecycleBlockedWhenMarkerCorrupt() {
        sandbox.write("lifecycle.json", "{not valid json")
        FakeSsg.install(in: sandbox)
        let sup = DaemonSupervisor(ports: [kernelAssignedPort()])
        XCTAssertThrowsError(try sup.start()) { error in
            guard let supErr = error as? SupervisorError else {
                XCTFail("expected SupervisorError, got \(error)")
                return
            }
            XCTAssertEqual(supErr.kind, .lifecycleBlocked)
            XCTAssertTrue(supErr.detail.contains("ssg doctor --fix"))
        }
        XCTAssertNil(sup.handles)
    }

    func testStartProceedsNormallyWhenMarkerAbsentLegacyInstall() {
        FakeSsg.install(in: sandbox)
        let sup = DaemonSupervisor(ports: [kernelAssignedPort()])
        XCTAssertNoThrow(try sup.start())
        XCTAssertNotNil(sup.handles)
        sup.stop()
    }

    func testStartProceedsNormallyWhenMarkerStatesNormal() {
        sandbox.write("lifecycle.json", markerJSON(state: "NORMAL"))
        FakeSsg.install(in: sandbox)
        let sup = DaemonSupervisor(ports: [kernelAssignedPort()])
        XCTAssertNoThrow(try sup.start())
        XCTAssertNotNil(sup.handles)
        sup.stop()
    }
}
