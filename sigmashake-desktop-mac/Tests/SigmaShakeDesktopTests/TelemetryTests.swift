import Foundation
import XCTest

@testable import SigmaShakeDesktop

private final class TelemetryURLProtocol: URLProtocol {
    enum Result {
        case response(status: Int, data: Data)
        case failure(Error)
    }

    private static let lock = NSLock()
    private static var _requests: [URLRequest] = []
    private static var _handler: ((URLRequest, Int) -> Result)?

    static var requests: [URLRequest] {
        lock.lock()
        defer { lock.unlock() }
        return _requests
    }

    static func reset(handler: @escaping (URLRequest, Int) -> Result) {
        lock.lock()
        _requests = []
        _handler = handler
        lock.unlock()
    }

    override class func canInit(with request: URLRequest) -> Bool { true }
    override class func canonicalRequest(for request: URLRequest) -> URLRequest { request }

    override func startLoading() {
        var captured = request
        if captured.httpBody == nil, let stream = captured.httpBodyStream {
            stream.open()
            var body = Data()
            var bytes = [UInt8](repeating: 0, count: 4096)
            while stream.hasBytesAvailable {
                let count = stream.read(&bytes, maxLength: bytes.count)
                if count <= 0 { break }
                body.append(bytes, count: count)
            }
            stream.close()
            captured.httpBody = body
        }
        Self.lock.lock()
        Self._requests.append(captured)
        let index = Self._requests.count
        let handler = Self._handler
        Self.lock.unlock()

        switch handler?(captured, index) ?? .response(status: 200, data: Data()) {
        case .response(let status, let data):
            let response = HTTPURLResponse(
                url: request.url!, statusCode: status, httpVersion: "HTTP/1.1", headerFields: nil)!
            client?.urlProtocol(self, didReceive: response, cacheStoragePolicy: .notAllowed)
            if !data.isEmpty { client?.urlProtocol(self, didLoad: data) }
            client?.urlProtocolDidFinishLoading(self)
        case .failure(let error):
            client?.urlProtocol(self, didFailWithError: error)
        }
    }

    override func stopLoading() {}
}

final class TelemetryTests: XCTestCase {
    private var savedEndpoint: String?

    override func setUp() {
        super.setUp()
        savedEndpoint = ProcessInfo.processInfo.environment["SSG_OTEL_ENDPOINT"]
        unsetenv("SSG_OTEL_ENDPOINT")
        TelemetryURLProtocol.reset { _, _ in .response(status: 200, data: Data()) }
    }

    override func tearDown() {
        if let savedEndpoint { setenv("SSG_OTEL_ENDPOINT", savedEndpoint, 1) } else { unsetenv("SSG_OTEL_ENDPOINT") }
        super.tearDown()
    }

    private func makeTelemetry(
        threshold: Int = 1,
        interval: TimeInterval = 60,
        now: @escaping () -> String = { "1700000000000000000" }
    ) -> Telemetry {
        let configuration = URLSessionConfiguration.ephemeral
        configuration.protocolClasses = [TelemetryURLProtocol.self]
        return Telemetry(
            endpointOverride: URL(string: "https://otel.internal.example/base")!,
            sessionConfiguration: configuration,
            flushInterval: interval,
            flushThreshold: threshold,
            nowUnixNano: now
        )
    }

    @discardableResult
    private func eventually(
        timeout: TimeInterval = 2,
        file: StaticString = #filePath,
        line: UInt = #line,
        _ condition: () -> Bool
    ) -> Bool {
        let deadline = Date().addingTimeInterval(timeout)
        while Date() < deadline {
            if condition() { return true }
            RunLoop.current.run(until: Date().addingTimeInterval(0.005))
        }
        XCTFail("condition was not met before timeout", file: file, line: line)
        return false
    }

    func testOffByDefaultMakesEveryCallNoOp() {
        let configuration = URLSessionConfiguration.ephemeral
        configuration.protocolClasses = [TelemetryURLProtocol.self]
        let telemetry = Telemetry(
            endpointOverride: nil,
            sessionConfiguration: configuration,
            flushInterval: 0.01,
            flushThreshold: 1
        )
        telemetry.record(.appStart, appVersion: "1.2.3", uptimeS: 1, daemonHealthy: false)
        telemetry.shutdown()
        XCTAssertEqual(TelemetryURLProtocol.requests.count, 0)
        XCTAssertEqual(telemetry.stats(), TelemetryStats(exported: 0, dropped: 0, rejected: 0))
    }

    func testEnvironmentEndpointEnablesExporterAndTimerFlushes() {
        setenv("SSG_OTEL_ENDPOINT", "https://otel.internal.example/env", 1)
        let configuration = URLSessionConfiguration.ephemeral
        configuration.protocolClasses = [TelemetryURLProtocol.self]
        let telemetry = Telemetry(
            endpointOverride: nil,
            sessionConfiguration: configuration,
            flushInterval: 0.01,
            flushThreshold: 256
        )
        telemetry.record(.updateCheck, appVersion: "1", uptimeS: 1, daemonHealthy: true)
        XCTAssertTrue(eventually { telemetry.stats().exported == 1 })
        XCTAssertEqual(TelemetryURLProtocol.requests.first?.url?.path, "/env/v1/logs")
        telemetry.shutdown()
    }

    func testInvalidEndpointStaysFullyOff() {
        let configuration = URLSessionConfiguration.ephemeral
        configuration.protocolClasses = [TelemetryURLProtocol.self]
        let telemetry = Telemetry(
            endpointOverride: URL(string: "file:///tmp/not-allowed")!,
            sessionConfiguration: configuration,
            flushInterval: 0.01,
            flushThreshold: 1
        )
        telemetry.record(.other, appVersion: "1", uptimeS: 1, daemonHealthy: false)
        telemetry.shutdown()
        XCTAssertEqual(TelemetryURLProtocol.requests.count, 0)
        XCTAssertEqual(telemetry.stats(), TelemetryStats(exported: 0, dropped: 0, rejected: 0))
    }

    func testGoldenOTLPJSONShapeAndExactAttributeAllowlist() throws {
        let telemetry = makeTelemetry()
        telemetry.record(.appStart, appVersion: "1.2.3-beta+4", uptimeS: 42, daemonHealthy: false)
        XCTAssertTrue(eventually { TelemetryURLProtocol.requests.count == 1 })
        telemetry.shutdown()

        let request = try XCTUnwrap(TelemetryURLProtocol.requests.first)
        XCTAssertEqual(request.url?.absoluteString, "https://otel.internal.example/base/v1/logs")
        XCTAssertEqual(request.value(forHTTPHeaderField: "Content-Type"), "application/json")
        let root = try XCTUnwrap(
            JSONSerialization.jsonObject(with: try XCTUnwrap(request.httpBody)) as? [String: Any])
        XCTAssertEqual(Set(root.keys), ["resourceLogs"])
        let resourceLog = try XCTUnwrap((root["resourceLogs"] as? [[String: Any]])?.first)
        let resource = try XCTUnwrap(resourceLog["resource"] as? [String: Any])
        let resourceAttributes = try XCTUnwrap(resource["attributes"] as? [[String: Any]])
        XCTAssertEqual(attributeKeys(resourceAttributes), ["service.name", "service.version"])
        XCTAssertEqual(stringValue("service.name", in: resourceAttributes), "sigmashake-desktop-mac")
        XCTAssertEqual(stringValue("service.version", in: resourceAttributes), "1.2.3-beta+4")

        let scopeLog = try XCTUnwrap((resourceLog["scopeLogs"] as? [[String: Any]])?.first)
        XCTAssertEqual((scopeLog["scope"] as? [String: String])?["name"], "sigmashake-desktop-mac")
        let record = try XCTUnwrap((scopeLog["logRecords"] as? [[String: Any]])?.first)
        XCTAssertEqual(record["timeUnixNano"] as? String, "1700000000000000000")
        XCTAssertEqual((record["body"] as? [String: String])?["stringValue"], "appStart")
        let attributes = try XCTUnwrap(record["attributes"] as? [[String: Any]])
        XCTAssertEqual(attributeKeys(attributes), ["appVersion", "daemonHealthy", "os", "uptimeS"])
        XCTAssertEqual(stringValue("appVersion", in: attributes), "1.2.3-beta+4")
        XCTAssertEqual(stringValue("os", in: attributes), "darwin")
        XCTAssertEqual(intValue("uptimeS", in: attributes), "42")
        XCTAssertEqual(boolValue("daemonHealthy", in: attributes), false)
        XCTAssertEqual(telemetry.stats().exported, 1)
    }

    func testOtherIsTheOnlyUnknownBucket() throws {
        XCTAssertNil(TelemetryEvent(rawValue: "arbitraryEvent"))
        XCTAssertEqual(Set(TelemetryEvent.allCases.map(\.rawValue)), [
            "appStart", "appStop", "daemonAdopted", "daemonSpawned", "daemonUnhealthy", "updateCheck", "other",
        ])
        let telemetry = makeTelemetry()
        telemetry.record(.other, appVersion: "2", uptimeS: -9, daemonHealthy: true)
        telemetry.shutdown()
        let request = try XCTUnwrap(TelemetryURLProtocol.requests.first)
        let record = try firstRecord(request)
        XCTAssertEqual((record["body"] as? [String: String])?["stringValue"], "other")
        let attributes = try XCTUnwrap(record["attributes"] as? [[String: Any]])
        XCTAssertEqual(intValue("uptimeS", in: attributes), "0")
    }

    func testBufferDropsAt256WhileOneRequestIsInFlight() {
        let releaseFirst = DispatchSemaphore(value: 0)
        TelemetryURLProtocol.reset { _, index in
            if index == 1 { _ = releaseFirst.wait(timeout: .now() + 2) }
            return .response(status: 200, data: Data())
        }
        let telemetry = makeTelemetry(threshold: 1)
        telemetry.record(.appStart, appVersion: "1", uptimeS: 1, daemonHealthy: false)
        XCTAssertTrue(eventually { TelemetryURLProtocol.requests.count == 1 })
        for _ in 0..<257 {
            telemetry.record(.other, appVersion: "1", uptimeS: 2, daemonHealthy: true)
        }
        XCTAssertTrue(eventually { telemetry.stats().dropped == 1 })
        XCTAssertEqual(TelemetryURLProtocol.requests.count, 1)
        releaseFirst.signal()
        telemetry.shutdown()
        XCTAssertEqual(telemetry.stats(), TelemetryStats(exported: 257, dropped: 1, rejected: 0))
    }

    func testOnlyOneFlushCanBeInFlight() {
        let releaseFirst = DispatchSemaphore(value: 0)
        TelemetryURLProtocol.reset { _, index in
            if index == 1 { _ = releaseFirst.wait(timeout: .now() + 2) }
            return .response(status: 200, data: Data())
        }
        let telemetry = makeTelemetry(threshold: 1)
        telemetry.record(.appStart, appVersion: "1", uptimeS: 1, daemonHealthy: false)
        XCTAssertTrue(eventually { TelemetryURLProtocol.requests.count == 1 })
        telemetry.record(.appStop, appVersion: "1", uptimeS: 2, daemonHealthy: true)
        RunLoop.current.run(until: Date().addingTimeInterval(0.05))
        XCTAssertEqual(TelemetryURLProtocol.requests.count, 1)
        releaseFirst.signal()
        telemetry.shutdown()
        XCTAssertEqual(TelemetryURLProtocol.requests.count, 2)
    }

    func testEndpointDownIsSilentAndCountsDrop() {
        TelemetryURLProtocol.reset { _, _ in
            .failure(URLError(.cannotConnectToHost))
        }
        let telemetry = makeTelemetry()
        telemetry.record(.daemonUnhealthy, appVersion: "1", uptimeS: 3, daemonHealthy: false)
        XCTAssertTrue(eventually { telemetry.stats().dropped == 1 })
        telemetry.shutdown()
        XCTAssertEqual(telemetry.stats(), TelemetryStats(exported: 0, dropped: 1, rejected: 0))
    }

    func testPartialSuccessCountsRejectedRecords() {
        let response = Data(#"{"partialSuccess":{"rejectedLogRecords":"1","errorMessage":"ignored"}}"#.utf8)
        TelemetryURLProtocol.reset { _, _ in .response(status: 200, data: response) }
        let telemetry = makeTelemetry(threshold: 2)
        telemetry.record(.daemonAdopted, appVersion: "1", uptimeS: 1, daemonHealthy: true)
        telemetry.record(.daemonSpawned, appVersion: "1", uptimeS: 2, daemonHealthy: true)
        XCTAssertTrue(eventually { telemetry.stats().rejected == 1 })
        telemetry.shutdown()
        XCTAssertEqual(telemetry.stats(), TelemetryStats(exported: 1, dropped: 0, rejected: 1))
    }

    func testPartialSuccessWithANumberCountsRejectedRecords() {
        let response = Data(#"{"partialSuccess":{"rejectedLogRecords":2}}"#.utf8)
        TelemetryURLProtocol.reset { _, _ in .response(status: 200, data: response) }
        let telemetry = makeTelemetry(threshold: 2)
        telemetry.record(.daemonAdopted, appVersion: "1", uptimeS: 1, daemonHealthy: true)
        telemetry.record(.daemonSpawned, appVersion: "1", uptimeS: 2, daemonHealthy: true)
        XCTAssertTrue(eventually { telemetry.stats().rejected == 2 })
        telemetry.shutdown()
        XCTAssertEqual(telemetry.stats(), TelemetryStats(exported: 0, dropped: 0, rejected: 2))
    }

    func testPartialSuccessWithNoRejectedFieldCountsNone() {
        let response = Data(#"{"partialSuccess":{"errorMessage":"fine"}}"#.utf8)
        TelemetryURLProtocol.reset { _, _ in .response(status: 200, data: response) }
        let telemetry = makeTelemetry(threshold: 2)
        telemetry.record(.daemonAdopted, appVersion: "1", uptimeS: 1, daemonHealthy: true)
        telemetry.record(.daemonSpawned, appVersion: "1", uptimeS: 2, daemonHealthy: true)
        XCTAssertTrue(eventually { telemetry.stats().exported == 2 })
        telemetry.shutdown()
        XCTAssertEqual(telemetry.stats(), TelemetryStats(exported: 2, dropped: 0, rejected: 0))
    }

    func testShutdownDrainsBelowThresholdBatch() {
        let telemetry = makeTelemetry(threshold: 256)
        telemetry.record(.appStop, appVersion: "1.0.0", uptimeS: 8, daemonHealthy: true)
        XCTAssertEqual(TelemetryURLProtocol.requests.count, 0)
        telemetry.shutdown()
        XCTAssertEqual(TelemetryURLProtocol.requests.count, 1)
        XCTAssertEqual(telemetry.stats().exported, 1)
    }

    func testSecondShutdownAndPostShutdownRecordStayBounded() {
        let telemetry = makeTelemetry(threshold: 256)
        telemetry.record(.appStop, appVersion: "1", uptimeS: 1, daemonHealthy: true)
        telemetry.shutdown()
        telemetry.record(.other, appVersion: "1", uptimeS: 2, daemonHealthy: false)
        XCTAssertTrue(eventually { telemetry.stats().dropped == 1 })
        telemetry.shutdown()
        XCTAssertEqual(telemetry.stats(), TelemetryStats(exported: 1, dropped: 1, rejected: 0))
    }

    func testInvalidVersionIsDroppedWithoutARequest() {
        let telemetry = makeTelemetry()
        telemetry.record(.other, appVersion: "https://secret.example/path", uptimeS: 1, daemonHealthy: false)
        XCTAssertTrue(eventually { telemetry.stats().dropped == 1 })
        telemetry.shutdown()
        XCTAssertEqual(TelemetryURLProtocol.requests.count, 0)
    }

    func testNonSuccessAndOversizedResponsesAreDropped() {
        TelemetryURLProtocol.reset { _, index in
            index == 1
                ? .response(status: 503, data: Data())
                : .response(status: 200, data: Data(repeating: 65, count: 4097))
        }
        let telemetry = makeTelemetry()
        telemetry.record(.other, appVersion: "1", uptimeS: 1, daemonHealthy: false)
        XCTAssertTrue(eventually { telemetry.stats().dropped == 1 })
        telemetry.record(.other, appVersion: "1", uptimeS: 2, daemonHealthy: false)
        XCTAssertTrue(eventually { telemetry.stats().dropped == 2 })
        telemetry.shutdown()
    }

    func testMetricsHeartbeatOffByDefaultIsFullyInert() {
        let configuration = URLSessionConfiguration.ephemeral
        configuration.protocolClasses = [TelemetryURLProtocol.self]
        let telemetry = Telemetry(
            endpointOverride: nil,
            sessionConfiguration: configuration,
            flushInterval: 0.01,
            flushThreshold: 1
        )
        telemetry.startMetricsHeartbeat(interval: 0.01)
        telemetry.recordDaemonSpawn()
        RunLoop.current.run(until: Date().addingTimeInterval(0.05))
        telemetry.shutdown()
        XCTAssertEqual(TelemetryURLProtocol.requests.count, 0)
        XCTAssertEqual(telemetry.metricsStats(), TelemetryStats(exported: 0, dropped: 0, rejected: 0))
    }

    func testMetricsHeartbeatEmitsImmediatelyWithGoldenShape() throws {
        let telemetry = makeTelemetry()
        telemetry.startMetricsHeartbeat(interval: 3600)
        XCTAssertTrue(eventually { TelemetryURLProtocol.requests.count == 1 })
        telemetry.shutdown()

        let request = try XCTUnwrap(TelemetryURLProtocol.requests.first)
        XCTAssertEqual(request.url?.absoluteString, "https://otel.internal.example/base/v1/metrics")
        XCTAssertEqual(request.value(forHTTPHeaderField: "Content-Type"), "application/json")
        let root = try XCTUnwrap(
            JSONSerialization.jsonObject(with: try XCTUnwrap(request.httpBody)) as? [String: Any])
        XCTAssertEqual(Set(root.keys), ["resourceMetrics"])
        let resourceMetric = try XCTUnwrap((root["resourceMetrics"] as? [[String: Any]])?.first)
        let resource = try XCTUnwrap(resourceMetric["resource"] as? [String: Any])
        let resourceAttributes = try XCTUnwrap(resource["attributes"] as? [[String: Any]])
        XCTAssertEqual(attributeKeys(resourceAttributes), ["service.name"])
        XCTAssertEqual(stringValue("service.name", in: resourceAttributes), "sigmashake-desktop-mac")

        let scopeMetric = try XCTUnwrap((resourceMetric["scopeMetrics"] as? [[String: Any]])?.first)
        XCTAssertEqual((scopeMetric["scope"] as? [String: String])?["name"], "sigmashake-desktop-mac")
        let metrics = try XCTUnwrap(scopeMetric["metrics"] as? [[String: Any]])
        let names = Set(metrics.compactMap { $0["name"] as? String })
        XCTAssertEqual(names, ["desktop_uptime_seconds", "desktop_daemon_spawns_total"])

        let gauge = try XCTUnwrap(metrics.first { ($0["name"] as? String) == "desktop_uptime_seconds" })
        XCTAssertEqual(gauge["unit"] as? String, "s")
        let gaugeDataPoints = try XCTUnwrap((gauge["gauge"] as? [String: Any])?["dataPoints"] as? [[String: Any]])
        XCTAssertNotNil(gaugeDataPoints.first?["asDouble"] as? Double)
        XCTAssertNotNil(gaugeDataPoints.first?["timeUnixNano"] as? String)

        let counter = try XCTUnwrap(metrics.first { ($0["name"] as? String) == "desktop_daemon_spawns_total" })
        XCTAssertEqual(counter["unit"] as? String, "1")
        let sum = try XCTUnwrap(counter["sum"] as? [String: Any])
        XCTAssertEqual(sum["isMonotonic"] as? Bool, true)
        XCTAssertEqual(sum["aggregationTemporality"] as? Int, 2)
        let counterDataPoints = try XCTUnwrap(sum["dataPoints"] as? [[String: Any]])
        XCTAssertEqual(counterDataPoints.first?["asInt"] as? String, "0")
        XCTAssertNotNil(counterDataPoints.first?["startTimeUnixNano"] as? String)

        XCTAssertEqual(telemetry.metricsStats().exported, 1)
    }

    func testRecordDaemonSpawnCounterIsReflectedInNextEmit() throws {
        let telemetry = makeTelemetry()
        telemetry.recordDaemonSpawn()
        telemetry.recordDaemonSpawn()
        telemetry.startMetricsHeartbeat(interval: 3600)
        XCTAssertTrue(eventually { TelemetryURLProtocol.requests.count == 1 })
        telemetry.shutdown()

        let request = try XCTUnwrap(TelemetryURLProtocol.requests.first)
        let root = try XCTUnwrap(
            JSONSerialization.jsonObject(with: try XCTUnwrap(request.httpBody)) as? [String: Any])
        let resourceMetric = try XCTUnwrap((root["resourceMetrics"] as? [[String: Any]])?.first)
        let scopeMetric = try XCTUnwrap((resourceMetric["scopeMetrics"] as? [[String: Any]])?.first)
        let metrics = try XCTUnwrap(scopeMetric["metrics"] as? [[String: Any]])
        let counter = try XCTUnwrap(metrics.first { ($0["name"] as? String) == "desktop_daemon_spawns_total" })
        let sum = try XCTUnwrap(counter["sum"] as? [String: Any])
        let dataPoints = try XCTUnwrap(sum["dataPoints"] as? [[String: Any]])
        XCTAssertEqual(dataPoints.first?["asInt"] as? String, "2")
    }

    func testStartMetricsHeartbeatIsIdempotent() {
        let telemetry = makeTelemetry()
        telemetry.startMetricsHeartbeat(interval: 3600)
        telemetry.startMetricsHeartbeat(interval: 3600)
        XCTAssertTrue(eventually { TelemetryURLProtocol.requests.count == 1 })
        RunLoop.current.run(until: Date().addingTimeInterval(0.05))
        XCTAssertEqual(TelemetryURLProtocol.requests.count, 1)
        telemetry.shutdown()
    }

    func testMetricsHeartbeatDoesNotStartAfterShutdown() {
        let telemetry = makeTelemetry()
        telemetry.shutdown()
        telemetry.startMetricsHeartbeat(interval: 0.01)
        RunLoop.current.run(until: Date().addingTimeInterval(0.05))
        XCTAssertEqual(TelemetryURLProtocol.requests.count, 0)
    }

    func testMetricsFailureIsIndependentOfLogPipelineAndNeverCrashes() {
        TelemetryURLProtocol.reset { request, _ in
            if request.url?.path.hasSuffix("/v1/metrics") == true {
                return .failure(URLError(.cannotConnectToHost))
            }
            return .response(status: 200, data: Data())
        }
        let telemetry = makeTelemetry(threshold: 1)
        telemetry.startMetricsHeartbeat(interval: 3600)
        telemetry.record(.appStart, appVersion: "1", uptimeS: 1, daemonHealthy: false)
        XCTAssertTrue(eventually { telemetry.metricsStats().dropped == 1 })
        XCTAssertTrue(eventually { telemetry.stats().exported == 1 })
        telemetry.shutdown()
        XCTAssertEqual(telemetry.metricsStats(), TelemetryStats(exported: 0, dropped: 1, rejected: 0))
        XCTAssertEqual(telemetry.stats(), TelemetryStats(exported: 1, dropped: 0, rejected: 0))
    }

    private func firstRecord(_ request: URLRequest) throws -> [String: Any] {
        let root = try XCTUnwrap(
            JSONSerialization.jsonObject(with: try XCTUnwrap(request.httpBody)) as? [String: Any])
        let resourceLog = try XCTUnwrap((root["resourceLogs"] as? [[String: Any]])?.first)
        let scopeLog = try XCTUnwrap((resourceLog["scopeLogs"] as? [[String: Any]])?.first)
        return try XCTUnwrap((scopeLog["logRecords"] as? [[String: Any]])?.first)
    }

    private func attributeKeys(_ attributes: [[String: Any]]) -> Set<String> {
        Set(attributes.compactMap { $0["key"] as? String })
    }

    private func value(_ key: String, in attributes: [[String: Any]]) -> [String: Any]? {
        attributes.first { ($0["key"] as? String) == key }?["value"] as? [String: Any]
    }

    private func stringValue(_ key: String, in attributes: [[String: Any]]) -> String? {
        value(key, in: attributes)?["stringValue"] as? String
    }

    private func intValue(_ key: String, in attributes: [[String: Any]]) -> String? {
        value(key, in: attributes)?["intValue"] as? String
    }

    private func boolValue(_ key: String, in attributes: [[String: Any]]) -> Bool? {
        value(key, in: attributes)?["boolValue"] as? Bool
    }
}
