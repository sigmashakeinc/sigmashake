import Foundation
import WebKit
import XCTest

@testable import SigmaShakeDesktop

@MainActor
final class ViewSchemeHandlerCoverageTests: SSDTestCase {

    private final class FakeSchemeTask: NSObject, WKURLSchemeTask {
        let request: URLRequest
        private(set) var response: URLResponse?
        private(set) var receivedData = Data()
        private(set) var finished = false
        private(set) var failureError: Error?

        init(url: URL) {
            self.request = URLRequest(url: url)
        }
        init(request: URLRequest) {
            self.request = request
        }

        func didReceive(_ response: URLResponse) { self.response = response }
        func didReceive(_ data: Data) { receivedData.append(data) }
        func didFinish() { finished = true }
        func didFailWithError(_ error: Error) { failureError = error }

        var httpResponse: HTTPURLResponse? { response as? HTTPURLResponse }
    }

    private func dummyWebView() -> WKWebView {
        WKWebView(frame: .zero)
    }

    @discardableResult
    private func installFixture(view: String, file: String, contents: String) -> () -> Void {
        let root = sandbox.path("scheme-cov")
        let dir = "\(root)/views/\(view)"
        try? FileManager.default.createDirectory(atPath: dir, withIntermediateDirectories: true)
        try? contents.write(toFile: "\(dir)/\(file)", atomically: true, encoding: .utf8)
        let saved = ProcessInfo.processInfo.environment["SSD_RESOURCES"]
        setenv("SSD_RESOURCES", root, 1)
        return { if let saved { setenv("SSD_RESOURCES", saved, 1) } else { unsetenv("SSD_RESOURCES") } }
    }

    func testViewSchemeConstants() {
        XCTAssertEqual(ViewScheme.scheme, "ssgview")
        XCTAssertEqual(ViewScheme.host, "app")
    }

    func testViewSchemeURLDefaultsToIndexHTML() {
        let url = ViewScheme.url("wizard")
        XCTAssertEqual(url.absoluteString, "ssgview://app/wizard/index.html")
        XCTAssertEqual(url.scheme, "ssgview")
        XCTAssertEqual(url.host, "app")
    }

    func testViewSchemeURLWithExplicitFile() {
        let url = ViewScheme.url("setup", "index.js")
        XCTAssertEqual(url.absoluteString, "ssgview://app/setup/index.js")
    }

    func testMimeMapKnownTypes() {
        let cases: [(String, String)] = [
            ("html", "text/html; charset=utf-8"),
            ("htm", "text/html; charset=utf-8"),
            ("js", "text/javascript; charset=utf-8"),
            ("mjs", "text/javascript; charset=utf-8"),
            ("css", "text/css; charset=utf-8"),
            ("json", "application/json; charset=utf-8"),
            ("svg", "image/svg+xml"),
            ("png", "image/png"),
            ("jpg", "image/jpeg"),
            ("jpeg", "image/jpeg"),
            ("gif", "image/gif"),
            ("webp", "image/webp"),
            ("woff2", "font/woff2"),
            ("woff", "font/woff"),
            ("ttf", "font/ttf"),
            ("map", "application/json"),
        ]
        for (ext, expected) in cases {
            XCTAssertEqual(ViewSchemeHandler.mime(for: ext), expected, "mime(\(ext))")
        }
    }

    func testMimeMapIsCaseInsensitive() {
        XCTAssertEqual(ViewSchemeHandler.mime(for: "HTML"), "text/html; charset=utf-8")
        XCTAssertEqual(ViewSchemeHandler.mime(for: "JS"), "text/javascript; charset=utf-8")
        XCTAssertEqual(ViewSchemeHandler.mime(for: "PNG"), "image/png")
    }

    func testMimeMapUnknownExtensionIsOctetStream() {
        XCTAssertEqual(ViewSchemeHandler.mime(for: "bin"), "application/octet-stream")
        XCTAssertEqual(ViewSchemeHandler.mime(for: ""), "application/octet-stream")
        XCTAssertEqual(ViewSchemeHandler.mime(for: "xyz"), "application/octet-stream")
    }

    func testRegisterIsIdempotent() {
        let config = WKWebViewConfiguration()
        XCTAssertNil(config.urlSchemeHandler(forURLScheme: ViewScheme.scheme))
        ViewSchemeHandler.register(on: config)
        let first = config.urlSchemeHandler(forURLScheme: ViewScheme.scheme)
        XCTAssertNotNil(first, "register installs a handler for the scheme")
        ViewSchemeHandler.register(on: config)
        let second = config.urlSchemeHandler(forURLScheme: ViewScheme.scheme)
        XCTAssertTrue(first === second, "register is idempotent — same handler instance kept")
    }

    func testStartServesExistingFileWith200AndMime() {
        let restore = installFixture(view: "probe", file: "index.html", contents: "<html>hi</html>")
        defer { restore() }
        let handler = ViewSchemeHandler()
        let task = FakeSchemeTask(url: ViewScheme.url("probe", "index.html"))

        handler.webView(dummyWebView(), start: task)

        XCTAssertNil(task.failureError)
        XCTAssertEqual(task.httpResponse?.statusCode, 200)
        XCTAssertEqual(
            task.httpResponse?.allHeaderFields["Content-Type"] as? String,
            "text/html; charset=utf-8")
        XCTAssertEqual(String(decoding: task.receivedData, as: UTF8.self), "<html>hi</html>")
        XCTAssertTrue(task.finished)
    }

    func testStartServesJavaScriptFileWithJSMime() {
        let restore = installFixture(view: "probe", file: "index.js", contents: "export const x = 1;")
        defer { restore() }
        let handler = ViewSchemeHandler()
        let task = FakeSchemeTask(url: ViewScheme.url("probe", "index.js"))

        handler.webView(dummyWebView(), start: task)

        XCTAssertEqual(task.httpResponse?.statusCode, 200)
        XCTAssertTrue(
            (task.httpResponse?.allHeaderFields["Content-Type"] as? String ?? "").contains("javascript"))
        XCTAssertTrue(task.finished)
    }

    func testStartMissingFileReplies404() {
        let restore = installFixture(view: "probe", file: "index.html", contents: "<html>x</html>")
        defer { restore() }
        let handler = ViewSchemeHandler()
        let task = FakeSchemeTask(url: ViewScheme.url("probe", "missing.js"))

        handler.webView(dummyWebView(), start: task)

        XCTAssertNil(task.failureError, "a missing sub-resource is a 404, not a task failure")
        XCTAssertEqual(task.httpResponse?.statusCode, 404)
        XCTAssertEqual(task.receivedData.count, 0)
        XCTAssertTrue(task.finished)
    }

    func testStartRejectsWrongSchemeWithBadURL() {
        let handler = ViewSchemeHandler()
        let task = FakeSchemeTask(request: URLRequest(url: URL(string: "https://evil.test/x")!))

        handler.webView(dummyWebView(), start: task)

        XCTAssertNotNil(task.failureError)
        XCTAssertEqual((task.failureError as? URLError)?.code, .badURL)
        XCTAssertNil(task.httpResponse)
        XCTAssertFalse(task.finished)
    }

    func testStartRejectsPathTraversalEscape() {
        let restore = installFixture(view: "probe", file: "index.html", contents: "<html>x</html>")
        defer { restore() }
        let handler = ViewSchemeHandler()
        let escapeURL = URL(string: "ssgview://app/../../../../etc/passwd")!
        let task = FakeSchemeTask(url: escapeURL)

        handler.webView(dummyWebView(), start: task)

        XCTAssertNotNil(task.failureError, "a path-traversal escape must be rejected")
        XCTAssertEqual((task.failureError as? URLError)?.code, .noPermissionsToReadFile)
        XCTAssertNil(task.httpResponse)
        XCTAssertFalse(task.finished)
    }

    func testStopIsHarmlessNoOp() {
        let handler = ViewSchemeHandler()
        let task = FakeSchemeTask(url: ViewScheme.url("probe"))
        handler.webView(dummyWebView(), stop: task)
        XCTAssertFalse(task.finished)
        XCTAssertNil(task.failureError)
    }
}
