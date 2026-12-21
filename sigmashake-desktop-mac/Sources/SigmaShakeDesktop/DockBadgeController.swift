import AppKit

@MainActor
final class DockBadgeController: DockBadging {
    private static let pollInterval: TimeInterval = 30
    private static let requestTimeout: TimeInterval = 5

    private var timer: Timer?

    func start() {
        guard timer == nil else { return }
        refresh()
        let t = Timer(timeInterval: Self.pollInterval, repeats: true) { [weak self] _ in
            Task { @MainActor in self?.refresh() }
        }
        RunLoop.main.add(t, forMode: .common)
        timer = t
    }

    func stop() {
        timer?.invalidate()
        timer = nil
        AppActivator.setDockBadge(nil)
    }

    private func refresh() {
        guard let port = AppContext.shared.dashboardPort else { return }
        let urlString = DashboardToken.withToken("http://127.0.0.1:\(port)/api/json/pending")
        guard let url = URL(string: urlString) else { return }

        var request = URLRequest(url: url)
        request.timeoutInterval = Self.requestTimeout

        let task = URLSession.shared.dataTask(with: request) { data, response, error in
            if error != nil { return }
            guard let http = response as? HTTPURLResponse, http.statusCode == 200,
                let data, let body = String(data: data, encoding: .utf8),
                let rows = JSON.parse(body) as? [Any]
            else { return }

            let count = rows.count
            DispatchQueue.main.async {
                AppActivator.setDockBadge(count > 0 ? String(count) : nil)
            }
        }
        task.resume()
    }
}
