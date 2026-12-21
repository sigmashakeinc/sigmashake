import Foundation
import WebKit

enum ViewScheme {
    static let scheme = "ssgview"
    static let host = "app"

    static func url(_ view: String, _ file: String = "index.html") -> URL {
        URL(string: "\(scheme)://\(host)/\(view)/\(file)")!
    }
}

enum ViewSecurity {
    static let metaCSP = "default-src 'none'; script-src 'self' ssgview://app; style-src 'self' ssgview://app; img-src 'self' ssgview://app data:; font-src 'self' ssgview://app; connect-src 'self' ssgview://app; base-uri 'none'; form-action 'none'; object-src 'none'"
    static let headerCSP = "default-src 'none'; script-src 'self' ssgview://app; style-src 'self' ssgview://app; img-src 'self' ssgview://app data:; font-src 'self' ssgview://app; connect-src 'self' ssgview://app; base-uri 'none'; form-action 'none'; object-src 'none'; frame-ancestors 'none'"
}

final class ViewSchemeHandler: NSObject, WKURLSchemeHandler {
    static func register(on config: WKWebViewConfiguration) {
        if config.urlSchemeHandler(forURLScheme: ViewScheme.scheme) == nil {
            config.setURLSchemeHandler(ViewSchemeHandler(), forURLScheme: ViewScheme.scheme)
        }
    }

    static func containedFileURL(root: URL, relativePath: String) -> URL? {
        let realRoot = resolvingAllowingMissingTail(root)
        let candidate = resolvingAllowingMissingTail(realRoot.appendingPathComponent(relativePath))
        guard candidate.path == realRoot.path || candidate.path.hasPrefix(realRoot.path + "/") else {
            return nil
        }
        return candidate
    }

    private static func resolvingAllowingMissingTail(_ url: URL, hops: Int = 0) -> URL {
        let fm = FileManager.default
        var existing = url.standardizedFileURL
        var tail: [String] = []
        while existing.path != "/",
            !fm.fileExists(atPath: existing.path),
            (try? fm.destinationOfSymbolicLink(atPath: existing.path)) == nil
        {
            tail.insert(existing.lastPathComponent, at: 0)
            existing = existing.deletingLastPathComponent()
        }
        if existing.path != "/", !fm.fileExists(atPath: existing.path),
            let dest = try? fm.destinationOfSymbolicLink(atPath: existing.path)
        {
            guard hops < 16 else { return URL(fileURLWithPath: "/") }
            var target = dest.hasPrefix("/")
                ? URL(fileURLWithPath: dest)
                : existing.deletingLastPathComponent().appendingPathComponent(dest)
            for component in tail { target = target.appendingPathComponent(component) }
            return resolvingAllowingMissingTail(target, hops: hops + 1)
        }
        var resolved = existing.resolvingSymlinksInPath()
        for component in tail { resolved = resolved.appendingPathComponent(component) }
        return resolved.standardizedFileURL
    }

    func webView(_ webView: WKWebView, start task: WKURLSchemeTask) {
        guard let url = task.request.url, url.scheme == ViewScheme.scheme else {
            task.didFailWithError(URLError(.badURL))
            return
        }

        let rel = url.path.hasPrefix("/") ? String(url.path.dropFirst()) : url.path

        guard let fileURL = Self.containedFileURL(root: Resources.viewsRoot(), relativePath: rel) else {
            task.didFailWithError(URLError(.noPermissionsToReadFile))
            return
        }

        guard let data = try? Data(contentsOf: fileURL) else {
            respond(task, url: url, status: 404, mime: "text/plain; charset=utf-8", data: Data())
            return
        }

        respond(task, url: url, status: 200, mime: Self.mime(for: fileURL.pathExtension), data: data)
    }

    func webView(_ webView: WKWebView, stop task: WKURLSchemeTask) {
    }

    private func respond(_ task: WKURLSchemeTask, url: URL, status: Int, mime: String, data: Data) {
        let headers = [
            "Content-Type": mime,
            "Content-Length": String(data.count),
            "Access-Control-Allow-Origin": "*",
            "Cache-Control": "no-cache",
            "Content-Security-Policy": ViewSecurity.headerCSP,
            "X-Content-Type-Options": "nosniff",
            "Referrer-Policy": "no-referrer",
        ]
        let response = HTTPURLResponse(
            url: url, statusCode: status, httpVersion: "HTTP/1.1", headerFields: headers
        )!
        task.didReceive(response)
        task.didReceive(data)
        task.didFinish()
    }

    static func mime(for ext: String) -> String {
        switch ext.lowercased() {
        case "html", "htm": return "text/html; charset=utf-8"
        case "js", "mjs": return "text/javascript; charset=utf-8"
        case "css": return "text/css; charset=utf-8"
        case "json": return "application/json; charset=utf-8"
        case "svg": return "image/svg+xml"
        case "png": return "image/png"
        case "jpg", "jpeg": return "image/jpeg"
        case "gif": return "image/gif"
        case "webp": return "image/webp"
        case "woff2": return "font/woff2"
        case "woff": return "font/woff"
        case "ttf": return "font/ttf"
        case "map": return "application/json"
        default: return "application/octet-stream"
        }
    }
}
