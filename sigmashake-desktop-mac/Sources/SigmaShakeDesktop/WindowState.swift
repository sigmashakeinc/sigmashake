import AppKit

enum WindowState {
    private static let minWidth: CGFloat = 200
    private static let minHeight: CGFloat = 150

    private static let storeFile = "desktop-window-state.json"

    private static let lock = NSLock()
    private static var pending: [String: DispatchWorkItem] = [:]
    private static let debounce: TimeInterval = 0.6

    private static func storePath() -> String {
        (Paths.sigmashakeHome() as NSString).appendingPathComponent(storeFile)
    }

    static func load(_ id: String) -> NSRect? {
        lock.lock()
        defer { lock.unlock() }
        let store = loadStore()
        guard let frame = store[id] else { return nil }
        return isValid(frame) ? frame : nil
    }

    static func save(_ id: String, frame: NSRect) {
        guard isValid(frame) else { return }
        lock.lock()
        pending[id]?.cancel()
        let work = DispatchWorkItem {
            lock.lock()
            var store = loadStore()
            store[id] = frame
            saveStore(store)
            pending[id] = nil
            lock.unlock()
        }
        pending[id] = work
        lock.unlock()
        DispatchQueue.global(qos: .utility).asyncAfter(deadline: .now() + debounce, execute: work)
    }

    private static func isValid(_ r: NSRect) -> Bool {
        guard r.size.width.isFinite, r.size.height.isFinite,
            r.origin.x.isFinite, r.origin.y.isFinite
        else { return false }
        return r.size.width >= minWidth && r.size.height >= minHeight
    }

    private static func loadStore() -> [String: NSRect] {
        let path = storePath()
        guard let raw = try? String(contentsOfFile: path, encoding: .utf8),
            let data = raw.data(using: .utf8),
            let obj = try? JSONSerialization.jsonObject(with: data) as? [String: Any]
        else { return [:] }
        guard (obj["version"] as? Int) == 1,
            let windows = obj["windows"] as? [String: Any]
        else { return [:] }
        var out: [String: NSRect] = [:]
        for (id, value) in windows {
            guard let f = value as? [String: Any],
                let x = doubleValue(f["x"]),
                let y = doubleValue(f["y"]),
                let w = doubleValue(f["width"]),
                let h = doubleValue(f["height"])
            else { continue }
            out[id] = NSRect(x: x, y: y, width: w, height: h)
        }
        return out
    }

    private static func saveStore(_ store: [String: NSRect]) {
        let path = storePath()
        let dir = (path as NSString).deletingLastPathComponent
        let fm = FileManager.default
        if !fm.fileExists(atPath: dir) {
            try? fm.createDirectory(atPath: dir, withIntermediateDirectories: true)
        }
        var windows: [String: Any] = [:]
        for (id, r) in store {
            windows[id] = [
                "x": Double(r.origin.x),
                "y": Double(r.origin.y),
                "width": Double(r.size.width),
                "height": Double(r.size.height),
            ]
        }
        let root: [String: Any] = ["version": 1, "windows": windows]
        guard JSONSerialization.isValidJSONObject(root),
            let data = try? JSONSerialization.data(withJSONObject: root, options: [.prettyPrinted])
        else { return }
        let tmp = "\(path).\(UUID().uuidString.prefix(8)).tmp"
        do {
            try data.write(to: URL(fileURLWithPath: tmp))
            if fm.fileExists(atPath: path) {
                _ = try? fm.replaceItemAt(
                    URL(fileURLWithPath: path),
                    withItemAt: URL(fileURLWithPath: tmp)
                )
                if fm.fileExists(atPath: tmp) { try? fm.removeItem(atPath: tmp) }
            } else {
                try fm.moveItem(atPath: tmp, toPath: path)
            }
        } catch {
            try? fm.removeItem(atPath: tmp)
        }
    }

    private static func doubleValue(_ any: Any?) -> Double? {
        if let n = any as? NSNumber { return n.doubleValue }
        if let d = any as? Double { return d }
        if let i = any as? Int { return Double(i) }
        return nil
    }
}
