import Foundation

enum TelemetryEvent: String, CaseIterable {
    case appStart
    case appStop
    case daemonAdopted
    case daemonSpawned
    case daemonUnhealthy
    case updateCheck
    case other
}

struct TelemetryStats: Equatable {
    let exported: Int64
    let dropped: Int64
    let rejected: Int64
}

final class Telemetry: NSObject, URLSessionDataDelegate, @unchecked Sendable {
    static let shared = Telemetry()

    private struct Record {
        let event: TelemetryEvent
        let appVersion: String
        let uptimeS: Int64
        let daemonHealthy: Bool
        let timeUnixNano: String
    }

    private static let maximumBufferedRecords = 256
    private static let maximumRequestBytes = 4 * 1024 * 1024
    private static let maximumResponseBytes = 4 * 1024
    private static let serviceName = "sigmashake-desktop-mac"
    private static let defaultMetricsInterval: TimeInterval = 60
    private static let aggregationTemporalityCumulative = 2

    private let endpoint: URL?
    private let queue: DispatchQueue
    private let flushInterval: TimeInterval
    private let flushThreshold: Int
    private let nowUnixNano: () -> String
    private let sessionConfiguration: URLSessionConfiguration
    private let processStartDate = Date()
    private var timer: DispatchSourceTimer?
    private var buffer: [Record] = []
    private var inFlightCount = 0
    private var responseData = Data()
    private var responseStatus: Int?
    private var responseExceededLimit = false
    private var counters = TelemetryStats(exported: 0, dropped: 0, rejected: 0)
    private var shuttingDown = false
    private var shutdownWaiter: DispatchSemaphore?

    private var metricsTimer: DispatchSourceTimer?
    private var metricsInFlight = false
    private var metricsCounters = TelemetryStats(exported: 0, dropped: 0, rejected: 0)
    private var daemonSpawnsTotal: Int64 = 0

    private lazy var session: URLSession = {
        let operationQueue = OperationQueue()
        operationQueue.maxConcurrentOperationCount = 1
        return URLSession(
            configuration: sessionConfiguration,
            delegate: self,
            delegateQueue: operationQueue
        )
    }()

    private lazy var metricsSession: URLSession = URLSession(configuration: sessionConfiguration)

    override convenience init() {
        self.init(endpointOverride: nil)
    }

    init(
        endpointOverride: URL?,
        sessionConfiguration: URLSessionConfiguration = .ephemeral,
        flushInterval: TimeInterval = 5,
        flushThreshold: Int = 64,
        nowUnixNano: @escaping () -> String = Telemetry.currentUnixNano
    ) {
        if let endpointOverride {
            endpoint = Telemetry.validEndpoint(endpointOverride)
        } else if let raw = Paths.env("SSG_OTEL_ENDPOINT"),
            !raw.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty,
            let url = URL(string: raw)
        {
            endpoint = Telemetry.validEndpoint(url)
        } else {
            endpoint = nil
        }
        self.sessionConfiguration = sessionConfiguration
        self.sessionConfiguration.timeoutIntervalForRequest = 2
        self.sessionConfiguration.timeoutIntervalForResource = 2
        self.flushInterval = max(0.01, flushInterval)
        self.flushThreshold = max(1, flushThreshold)
        self.nowUnixNano = nowUnixNano
        queue = DispatchQueue(label: "com.sigmashake.desktop.telemetry", qos: .utility)
        super.init()
        guard endpoint != nil else { return }
        let timer = DispatchSource.makeTimerSource(queue: queue)
        timer.schedule(deadline: .now() + self.flushInterval, repeating: self.flushInterval)
        timer.setEventHandler { [weak self] in self?.flushIfPossible() }
        timer.resume()
        self.timer = timer
    }

    func record(
        _ event: TelemetryEvent,
        appVersion: String,
        uptimeS: Int64,
        daemonHealthy: Bool
    ) {
        guard endpoint != nil else { return }
        guard Telemetry.validAppVersion(appVersion) else {
            queue.async { self.incrementDropped(by: 1) }
            return
        }
        let record = Record(
            event: event,
            appVersion: appVersion,
            uptimeS: max(0, uptimeS),
            daemonHealthy: daemonHealthy,
            timeUnixNano: nowUnixNano()
        )
        queue.async {
            guard !self.shuttingDown else {
                self.incrementDropped(by: 1)
                return
            }
            guard self.buffer.count < Telemetry.maximumBufferedRecords else {
                self.incrementDropped(by: 1)
                return
            }
            self.buffer.append(record)
            if self.buffer.count >= self.flushThreshold { self.flushIfPossible() }
        }
    }

    func record(_ event: TelemetryEvent, daemonHealthy: Bool) {
        record(
            event,
            appVersion: AppVersion.current,
            uptimeS: Int64(ProcessInfo.processInfo.systemUptime),
            daemonHealthy: daemonHealthy
        )
    }

    func stats() -> TelemetryStats {
        guard endpoint != nil else { return TelemetryStats(exported: 0, dropped: 0, rejected: 0) }
        return queue.sync { counters }
    }

    func metricsStats() -> TelemetryStats {
        guard endpoint != nil else { return TelemetryStats(exported: 0, dropped: 0, rejected: 0) }
        return queue.sync { metricsCounters }
    }

    func startMetricsHeartbeat(interval: TimeInterval = Telemetry.defaultMetricsInterval) {
        guard endpoint != nil else { return }
        queue.async { [weak self] in
            guard let self else { return }
            guard self.metricsTimer == nil, !self.shuttingDown else { return }
            self.emitMetricsIfPossible()
            let bounded = max(1, interval)
            let timer = DispatchSource.makeTimerSource(queue: self.queue)
            timer.schedule(deadline: .now() + bounded, repeating: bounded)
            timer.setEventHandler { [weak self] in self?.emitMetricsIfPossible() }
            timer.resume()
            self.metricsTimer = timer
        }
    }

    func recordDaemonSpawn() {
        guard endpoint != nil else { return }
        queue.async { self.daemonSpawnsTotal += 1 }
    }

    func shutdown(timeout: TimeInterval = 2.25) {
        guard endpoint != nil else { return }
        let waiter = DispatchSemaphore(value: 0)
        queue.async {
            guard !self.shuttingDown else {
                waiter.signal()
                return
            }
            self.shuttingDown = true
            self.timer?.cancel()
            self.timer = nil
            self.metricsTimer?.cancel()
            self.metricsTimer = nil
            self.shutdownWaiter = waiter
            if self.inFlightCount == 0 {
                if self.buffer.isEmpty {
                    self.finishShutdown()
                } else {
                    self.flushIfPossible()
                }
            }
        }
        _ = waiter.wait(timeout: .now() + max(0, timeout))
    }

    private func flushIfPossible() {
        guard endpoint != nil, inFlightCount == 0, !buffer.isEmpty else { return }
        let records = buffer
        buffer.removeAll(keepingCapacity: true)
        guard let request = makeRequest(records: records) else {
            incrementDropped(by: records.count)
            if shuttingDown { finishShutdown() }
            return
        }
        inFlightCount = records.count
        responseData.removeAll(keepingCapacity: true)
        responseStatus = nil
        responseExceededLimit = false
        session.dataTask(with: request).resume()
    }

    private func makeRequest(records: [Record]) -> URLRequest? {
        guard let endpoint else { return nil }
        let version = records.first?.appVersion ?? AppVersion.current
        let logRecords: [[String: Any]] = records.map { record in
            [
                "timeUnixNano": record.timeUnixNano,
                "body": ["stringValue": record.event.rawValue],
                "attributes": [
                    Telemetry.attribute("appVersion", string: record.appVersion),
                    Telemetry.attribute("os", string: "darwin"),
                    Telemetry.attribute("uptimeS", int: record.uptimeS),
                    Telemetry.attribute("daemonHealthy", bool: record.daemonHealthy),
                ],
            ]
        }
        let payload: [String: Any] = [
            "resourceLogs": [[
                "resource": ["attributes": [
                    Telemetry.attribute("service.name", string: Telemetry.serviceName),
                    Telemetry.attribute("service.version", string: version),
                ]],
                "scopeLogs": [[
                    "scope": ["name": Telemetry.serviceName],
                    "logRecords": logRecords,
                ]],
            ]]
        ]
        guard let data = try? JSONSerialization.data(withJSONObject: payload),
            data.count <= Telemetry.maximumRequestBytes
        else { return nil }
        var request = URLRequest(url: endpoint.appendingPathComponent("v1/logs"), timeoutInterval: 2)
        request.httpMethod = "POST"
        request.setValue("application/json", forHTTPHeaderField: "Content-Type")
        request.httpBody = data
        return request
    }

    private func emitMetricsIfPossible() {
        guard endpoint != nil, !metricsInFlight, !shuttingDown else { return }
        guard let request = makeMetricsRequest() else { return }
        metricsInFlight = true
        let task = metricsSession.dataTask(with: request) { [weak self] _, response, error in
            guard let self else { return }
            let status = (response as? HTTPURLResponse)?.statusCode ?? 0
            let ok = error == nil && (200..<300).contains(status)
            self.queue.async {
                self.metricsInFlight = false
                if ok {
                    self.metricsCounters = TelemetryStats(
                        exported: self.metricsCounters.exported + 1,
                        dropped: self.metricsCounters.dropped,
                        rejected: self.metricsCounters.rejected
                    )
                } else {
                    self.metricsCounters = TelemetryStats(
                        exported: self.metricsCounters.exported,
                        dropped: self.metricsCounters.dropped + 1,
                        rejected: self.metricsCounters.rejected
                    )
                }
            }
        }
        task.resume()
    }

    private func makeMetricsRequest() -> URLRequest? {
        guard let endpoint else { return nil }
        let now = Date()
        let nowNano = Telemetry.unixNano(now)
        let startNano = Telemetry.unixNano(processStartDate)
        let uptimeSeconds = max(0, now.timeIntervalSince(processStartDate))
        let payload: [String: Any] = [
            "resourceMetrics": [[
                "resource": ["attributes": [
                    Telemetry.attribute("service.name", string: Telemetry.serviceName)
                ]],
                "scopeMetrics": [[
                    "scope": ["name": Telemetry.serviceName],
                    "metrics": [
                        [
                            "name": "desktop_uptime_seconds",
                            "unit": "s",
                            "gauge": ["dataPoints": [["timeUnixNano": nowNano, "asDouble": uptimeSeconds]]],
                        ],
                        Telemetry.counterMetric(
                            name: "desktop_daemon_spawns_total",
                            value: daemonSpawnsTotal,
                            nowNano: nowNano,
                            startNano: startNano
                        ),
                    ],
                ]],
            ]]
        ]
        guard let data = try? JSONSerialization.data(withJSONObject: payload),
            data.count <= Telemetry.maximumRequestBytes
        else { return nil }
        var request = URLRequest(url: endpoint.appendingPathComponent("v1/metrics"), timeoutInterval: 2)
        request.httpMethod = "POST"
        request.setValue("application/json", forHTTPHeaderField: "Content-Type")
        request.httpBody = data
        return request
    }

    private static func counterMetric(name: String, value: Int64, nowNano: String, startNano: String) -> [String: Any]
    {
        [
            "name": name,
            "unit": "1",
            "sum": [
                "aggregationTemporality": aggregationTemporalityCumulative,
                "isMonotonic": true,
                "dataPoints": [[
                    "startTimeUnixNano": startNano,
                    "timeUnixNano": nowNano,
                    "asInt": String(max(0, value)),
                ]],
            ],
        ]
    }

    private static func unixNano(_ date: Date) -> String {
        String(UInt64(max(0, date.timeIntervalSince1970) * 1_000_000_000))
    }

    private static func attribute(_ key: String, string: String) -> [String: Any] {
        ["key": key, "value": ["stringValue": string]]
    }

    private static func attribute(_ key: String, int: Int64) -> [String: Any] {
        ["key": key, "value": ["intValue": String(int)]]
    }

    private static func attribute(_ key: String, bool: Bool) -> [String: Any] {
        ["key": key, "value": ["boolValue": bool]]
    }

    private func incrementDropped(by count: Int) {
        counters = TelemetryStats(
            exported: counters.exported,
            dropped: counters.dropped + Int64(count),
            rejected: counters.rejected
        )
    }

    private func completeRequest(error: Error?) {
        let sent = inFlightCount
        inFlightCount = 0
        let success = error == nil && !responseExceededLimit && (200..<300).contains(responseStatus ?? 0)
        if success {
            let rejected = min(Int64(sent), rejectedRecordCount(responseData))
            counters = TelemetryStats(
                exported: counters.exported + Int64(sent) - rejected,
                dropped: counters.dropped,
                rejected: counters.rejected + rejected
            )
        } else {
            incrementDropped(by: sent)
        }
        if shuttingDown {
            if buffer.isEmpty { finishShutdown() } else { flushIfPossible() }
        } else if buffer.count >= flushThreshold {
            flushIfPossible()
        }
    }

    private func rejectedRecordCount(_ data: Data) -> Int64 {
        guard !data.isEmpty,
            let root = try? JSONSerialization.jsonObject(with: data) as? [String: Any],
            let partial = root["partialSuccess"] as? [String: Any]
        else { return 0 }
        if let value = partial["rejectedLogRecords"] as? String { return max(0, Int64(value) ?? 0) }
        if let value = partial["rejectedLogRecords"] as? NSNumber { return max(0, value.int64Value) }
        return 0
    }

    private func finishShutdown() {
        session.finishTasksAndInvalidate()
        metricsSession.finishTasksAndInvalidate()
        shutdownWaiter?.signal()
        shutdownWaiter = nil
    }

    private static func validEndpoint(_ url: URL) -> URL? {
        guard let scheme = url.scheme?.lowercased(), ["http", "https"].contains(scheme),
            url.host != nil
        else { return nil }
        return url
    }

    private static func validAppVersion(_ value: String) -> Bool {
        guard (1...64).contains(value.utf8.count),
            value.unicodeScalars.allSatisfy({ scalar in
                CharacterSet.alphanumerics.contains(scalar) || ".+-_".unicodeScalars.contains(scalar)
            }),
            value.unicodeScalars.first.map(CharacterSet.alphanumerics.contains) == true
        else { return false }
        return true
    }

    private static func currentUnixNano() -> String {
        String(UInt64(max(0, Date().timeIntervalSince1970) * 1_000_000_000))
    }

    func urlSession(
        _ session: URLSession,
        dataTask: URLSessionDataTask,
        didReceive response: URLResponse,
        completionHandler: @escaping (URLSession.ResponseDisposition) -> Void
    ) {
        queue.async { self.responseStatus = (response as? HTTPURLResponse)?.statusCode }
        completionHandler(.allow)
    }

    func urlSession(_ session: URLSession, dataTask: URLSessionDataTask, didReceive data: Data) {
        queue.async {
            let remaining = Telemetry.maximumResponseBytes - self.responseData.count
            if remaining > 0 { self.responseData.append(data.prefix(remaining)) }
            if data.count > remaining {
                self.responseExceededLimit = true
                dataTask.cancel()
            }
        }
    }

    func urlSession(
        _ session: URLSession,
        task: URLSessionTask,
        didCompleteWithError error: Error?
    ) {
        queue.async { self.completeRequest(error: error) }
    }
}
