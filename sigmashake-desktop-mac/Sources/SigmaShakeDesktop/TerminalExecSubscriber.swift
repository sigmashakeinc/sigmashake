import Foundation

struct TerminalExecEvent: Decodable {
    let sessionId: String
    let command: String
    let title: String
}

final class TerminalExecSubscriber {

    static let baseReconnectDelay: TimeInterval = 3
    static let maxReconnectDelay: TimeInterval = 30
    static let staleConnectionTimeout: TimeInterval = 90
    static let watchdogPollInterval: TimeInterval = 10

    static func nextBackoff(_ current: TimeInterval) -> TimeInterval {
        min(current * 2, maxReconnectDelay)
    }

    private let handler: @MainActor (TerminalExecEvent) -> Void

    private let q = DispatchQueue(label: "com.sigmashake.TerminalExecSubscriber")
    private var stopped = false
    private var currentStreamTask: Task<Void, Never>?
    private var reconnectWorkItem: DispatchWorkItem?
    private var backoff: TimeInterval = TerminalExecSubscriber.baseReconnectDelay
    private var stallForced = false
    private var watchdogTimer: DispatchSourceTimer?
    private let lastActivity = Locked(Date())

    init(handler: @escaping @MainActor (TerminalExecEvent) -> Void) {
        self.handler = handler
    }

    func start(port: Int, token: String) {
        start(port: { port }, token: { token })
    }

    func start(port: @escaping () -> Int?, token: @escaping () -> String) {
        let source = Source(port: port, token: token)
        q.async { [weak self] in
            guard let self, !self.stopped, self.currentStreamTask == nil else { return }
            self.launchStreamTask(source: source)
        }
    }

    struct Source {
        let port: () -> Int?
        let token: () -> String
    }

    var reconnectDelayOverride: TimeInterval?

    static func eventsRequest(port: Int?, token: String) -> URLRequest? {
        guard let port, let url = URL(string: "http://127.0.0.1:\(port)/api/events") else { return nil }
        var req = URLRequest(url: url)
        req.setValue("text/event-stream", forHTTPHeaderField: "Accept")
        req.setValue("no-cache", forHTTPHeaderField: "Cache-Control")
        if !token.isEmpty {
            req.setValue("Bearer \(token)", forHTTPHeaderField: "Authorization")
        }
        return req
    }

    func stop() {
        q.async { [weak self] in
            guard let self else { return }
            self.stopped = true
            self.stopWatchdogLocked()
            self.reconnectWorkItem?.cancel()
            self.reconnectWorkItem = nil
            self.currentStreamTask?.cancel()
            self.currentStreamTask = nil
        }
    }

    private func launchStreamTask(source: Source) {
        let sub = self
        let task = Task.detached(priority: .utility) {
            await sub.streamLoop(source: source)
        }
        currentStreamTask = task
    }

    private func taskFinished(source: Source) {
        currentStreamTask = nil
        guard !stopped else { return }

        let delay = reconnectDelayOverride ?? backoff
        backoff = Self.nextBackoff(backoff)

        let item = DispatchWorkItem { [weak self] in
            guard let self, !self.stopped else { return }
            self.launchStreamTask(source: source)
        }
        reconnectWorkItem = item
        q.asyncAfter(deadline: .now() + delay, execute: item)
    }

    private func startWatchdog(port: Int) {
        guard !stopped else { return }
        stopWatchdogLocked()
        lastActivity.mutate { $0 = Date() }
        let timer = DispatchSource.makeTimerSource(queue: q)
        timer.schedule(deadline: .now() + Self.watchdogPollInterval, repeating: Self.watchdogPollInterval)
        timer.setEventHandler { [weak self] in
            guard let self, !self.stopped else { return }
            let idleFor = Date().timeIntervalSince(self.lastActivity.value)
            guard idleFor > Self.staleConnectionTimeout else { return }
            Log.line(
                "terminal-exec-subscriber: /api/events silent for \(Int(idleFor))s (port \(port)) — treating as dead, forcing reconnect"
            )
            self.stallForced = true
            self.currentStreamTask?.cancel()
        }
        timer.resume()
        watchdogTimer = timer
    }

    private func stopWatchdogLocked() {
        watchdogTimer?.cancel()
        watchdogTimer = nil
    }

    private func armWatchdogAsync(port: Int) {
        q.async { [weak self] in self?.startWatchdog(port: port) }
    }

    private func disarmWatchdogAsync() {
        q.async { [weak self] in self?.stopWatchdogLocked() }
    }

    private func consumeStallForced() -> Bool {
        q.sync {
            let v = stallForced
            stallForced = false
            return v
        }
    }

    private func noteActivity() {
        lastActivity.mutate { $0 = Date() }
    }

    private func streamLoop(source: Source) async {
        guard !isStopped() else { return }

        guard let port = source.port() else {
            Log.line("terminal-exec-subscriber: no live dashboard port — not connecting, retry in \(currentBackoff())s")
            scheduleReconnectAsync(source: source)
            return
        }
        guard let req = Self.eventsRequest(port: port, token: source.token()) else {
            Log.line("terminal-exec-subscriber: could not form /api/events URL for port \(port)")
            scheduleReconnectAsync(source: source)
            return
        }

        do {
            let (asyncBytes, response) = try await URLSession.shared.bytes(for: req)
            guard !isStopped() else { return }

            guard let http = response as? HTTPURLResponse,
                (200..<300).contains(http.statusCode)
            else {
                let code = (response as? HTTPURLResponse)?.statusCode ?? -1
                Log.line(
                    "terminal-exec-subscriber: /api/events status \(code) — reconnecting in \(currentBackoff())s"
                )
                scheduleReconnectAsync(source: source)
                return
            }

            Log.line("terminal-exec-subscriber: connected to /api/events (port \(port))")
            resetBackoffAsync()
            armWatchdogAsync(port: port)

            var eventName = ""
            var dataLines: [String] = []

            for try await line in asyncBytes.lines {
                if isStopped() { return }
                noteActivity()

                if line.hasPrefix("event:") {
                    eventName = String(line.dropFirst("event:".count))
                        .trimmingCharacters(in: .whitespaces)
                } else if line.hasPrefix("data:") {
                    let d = String(line.dropFirst("data:".count))
                        .trimmingCharacters(in: .whitespaces)
                    dataLines.append(d)
                } else if line.isEmpty {
                    let capturedEvent = eventName
                    let capturedData = dataLines.joined(separator: "\n")
                    eventName = ""
                    dataLines.removeAll()

                    if let ev = Self.parseFrame(event: capturedEvent, data: capturedData) {
                        Log.line("terminal-exec-subscriber: terminal-exec event (session=\(ev.sessionId) command=\(ev.command.prefix(60)))")
                        let deliverEv = ev
                        let h = handler
                        await MainActor.run { h(deliverEv) }
                    }
                }
            }

            if !isStopped() {
                Log.line("terminal-exec-subscriber: /api/events EOF — reconnecting in \(currentBackoff())s")
            }

        } catch {
            if isStopped() { return }
            let nsErr = error as NSError
            if nsErr.code == NSURLErrorCancelled {
                guard consumeStallForced() else { return }
                Log.line("terminal-exec-subscriber: /api/events reconnecting in \(currentBackoff())s (forced by stall watchdog)")
            } else {
                Log.line(
                    "terminal-exec-subscriber: /api/events error: \(error.localizedDescription) — reconnecting in \(currentBackoff())s"
                )
            }
        }

        disarmWatchdogAsync()
        if !isStopped() {
            scheduleReconnectAsync(source: source)
        }
    }

    private func isStopped() -> Bool {
        q.sync { stopped }
    }

    private func currentBackoff() -> TimeInterval {
        q.sync { backoff }
    }

    private func resetBackoffAsync() {
        q.async { [weak self] in self?.backoff = Self.baseReconnectDelay }
    }

    private func scheduleReconnectAsync(source: Source) {
        q.async { [weak self] in self?.taskFinished(source: source) }
    }

    static func parseFrame(event: String, data: String) -> TerminalExecEvent? {
        guard event == "terminal-exec", !data.isEmpty else { return nil }
        guard let bytes = data.data(using: .utf8) else { return nil }
        return try? JSONDecoder().decode(TerminalExecEvent.self, from: bytes)
    }

    static func parseRawLines(_ lines: [String]) -> TerminalExecEvent? {
        var eventName = ""
        var dataLines: [String] = []

        for line in lines {
            if line.hasPrefix("event:") {
                eventName = String(line.dropFirst("event:".count))
                    .trimmingCharacters(in: .whitespaces)
            } else if line.hasPrefix("data:") {
                let d = String(line.dropFirst("data:".count))
                    .trimmingCharacters(in: .whitespaces)
                dataLines.append(d)
            } else if line.isEmpty {
                break
            }
        }

        return parseFrame(event: eventName, data: dataLines.joined(separator: "\n"))
    }
}
