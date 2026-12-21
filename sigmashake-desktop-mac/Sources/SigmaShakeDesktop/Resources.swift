import Foundation

enum Resources {
    static func viewHTML(_ name: String) -> URL? {
        viewDir(name)?.appendingPathComponent("index.html")
    }

    static func viewDir(_ name: String) -> URL? {
        let base = viewsRoot()
        let dir = base.appendingPathComponent(name, isDirectory: true)
        return FileManager.default.fileExists(atPath: dir.path) ? dir : nil
    }

    static func viewsRoot() -> URL {
        if let env = Paths.env("SSD_RESOURCES") {
            return URL(fileURLWithPath: env, isDirectory: true).appendingPathComponent("views")
        }
        if let resources = Bundle.main.resourceURL {
            let inBundle = resources.appendingPathComponent("views", isDirectory: true)
            if FileManager.default.fileExists(atPath: inBundle.path) { return inBundle }
        }
        let here = URL(fileURLWithPath: #filePath)
        return
            here
            .deletingLastPathComponent()
            .deletingLastPathComponent()
            .deletingLastPathComponent()
            .appendingPathComponent("Resources/views", isDirectory: true)
    }
}
