import Foundation
import XCTest

@testable import SigmaShakeDesktop

final class LogRedactionTests: SSDTestCase {

    @discardableResult
    private func waitUntil(
        timeout: TimeInterval = 2.0,
        _ predicate: () -> Bool
    ) -> Bool {
        let deadline = Date().addingTimeInterval(timeout)
        while Date() < deadline {
            if predicate() { return true }
            RunLoop.current.run(until: Date().addingTimeInterval(0.02))
        }
        return predicate()
    }

    private func readTodayLog() -> String {
        (try? String(contentsOfFile: Log.todayLogPath(), encoding: .utf8)) ?? ""
    }

    func testRedactsTokenInDashboardURL() {
        let secret = "8f3c1d2e-SECRET-TOKEN-VALUE"
        let out = Log.redact(
            "showMain: could not form dashboard URL from http://127.0.0.1:41337/?token=\(secret)")
        XCTAssertFalse(out.contains(secret), "the token value must not survive redaction: \(out)")
        XCTAssertTrue(
            out.contains("?token=\(Log.redactionPlaceholder)"),
            "the key must stay visible with a masked value: \(out)")
        XCTAssertTrue(out.contains("http://127.0.0.1:41337/"), out)
        XCTAssertTrue(out.hasPrefix("showMain: could not form dashboard URL from "), out)
    }

    func testRedactsTokenAppendedAfterAnExistingQuery() {
        let secret = "b7a0-SECOND-SECRET"
        let out = Log.redact(
            "reloadMain: could not form reload URL from "
                + "http://127.0.0.1:41337/plugins?view=rules&token=\(secret)")
        XCTAssertFalse(out.contains(secret), out)
        XCTAssertTrue(out.contains("&token=\(Log.redactionPlaceholder)"), out)
        XCTAssertTrue(out.contains("?view=rules"), out)
    }

    func testRedactsEveryCredentialParameterInOneMessage() {
        let out = Log.redact(
            "nav http://h/?a=1&token=AAA&access_token=BBB&b=2 "
                + "X-Api-Key=KKK client_secret=CCC password=PPP")
        for secret in ["AAA", "BBB", "KKK", "CCC", "PPP"] {
            XCTAssertFalse(out.contains(secret), "\(secret) leaked: \(out)")
        }
        XCTAssertTrue(out.contains("a=1"), out)
        XCTAssertTrue(out.contains("b=2"), out)
    }

    func testRedactsCliInstallTokenFlag() {
        let out = Log.redact("runInstall: ssg run --install-token=MAGICLINK --json (cwd=/Users/x/p)")
        XCTAssertFalse(out.contains("MAGICLINK"), out)
        XCTAssertTrue(out.contains("--install-token=\(Log.redactionPlaceholder)"), out)
        XCTAssertTrue(out.contains("(cwd=/Users/x/p)"), "cwd is a diagnostic, not a credential: \(out)")
    }

    func testRedactionIsCaseInsensitive() {
        let out = Log.redact("?TOKEN=UPPERSECRET&Api_Key=MIXEDSECRET")
        XCTAssertFalse(out.contains("UPPERSECRET"), out)
        XCTAssertFalse(out.contains("MIXEDSECRET"), out)
    }

    func testRedactionIsIdempotent() {
        let once = Log.redact("http://127.0.0.1:9/?token=abc123")
        XCTAssertEqual(Log.redact(once), once, "re-redacting an already-masked line must be a no-op")
    }

    private static let canonicalTable: [(input: String, expected: String)] = [
        ("Authorization: Bearer S3CRETabcd1234", "Authorization: Bearer [redacted]"),
        ("Authorization=Bearer S3CRETabcd1234", "Authorization=[redacted] [redacted]"),
        ("{\"token\":\"S3CRETabcd1234\"}", "{\"token\":\"[redacted]\"}"),
        ("{\"api_key\": \"S3CRETabcd1234\"}", "{\"api_key\": \"[redacted]\"}"),
        ("got eyJhbGci.eyJzdWIi.c2lnbmF0 back", "got [redacted-jwt] back"),
        ("token=S3CRETabcd1234", "token=[redacted]"),
        ("password=S3CRETabcd1234", "password=[redacted]"),
        ("license=LIC-9f8e7d6c", "license=[redacted]"),
        (
            "https://example.com/callback?license=eyJhbGci.eyJzdWIi.c2lnbmF0",
            "https://example.com/callback?license=[redacted]"
        ),
        ("key=S3CRETabcd1234", "key=[redacted]"),
        ("http://127.0.0.1:5599/?token=S3CRETabcd1234&x=1", "http://127.0.0.1:5599/?token=[redacted]&x=1"),
        (
            "GET /?token=S3CRETabcd1234 Authorization: Bearer S3CRETabcd1234 {\"api_key\":\"S3CRETabcd1234\"} eyJhbGci.eyJzdWIi.c2lnbmF0",
            "GET /?token=[redacted] Authorization: Bearer [redacted] {\"api_key\":\"[redacted]\"} [redacted-jwt]"
        ),
        ("ssg serve listening on 127.0.0.1:5599 pid=4242", "ssg serve listening on 127.0.0.1:5599 pid=4242"),
        ("SSG_TOKEN=S3CRETabcd1234", "SSG_TOKEN=[redacted]"),
        ("session_token=S3CRETabcd1234", "session_token=[redacted]"),
        ("args --install-token=S3CRETabcd1234", "args --install-token=[redacted]"),
        ("args=[--token=S3CRETabcd1234]", "args=[--token=[redacted]"),
        ("a=1,token=S3CRETabcd1234", "a=1,token=[redacted]"),
        ("msg=x token=\"S3CRETabcd1234\"", "msg=x token=[redacted]"),
        ("token= next", "token= next"),
        ("token=S3CRETabcd1234<br>", "token=[redacted]<br>"),
        ("license_key=S3CRETabcd1234", "license_key=[redacted]"),
        ("X-Api-Key=S3CRETabcd1234", "X-Api-Key=[redacted]"),
        ("{\"github_token\":\"S3CRETabcd1234\"}", "{\"github_token\":\"[redacted]\"}"),
        ("Authorization=\"Bearer S3CRETabcd1234\"", "Authorization=[redacted]"),
        ("{\"token\":12345678}", "{\"token\":\"[redacted]\"}"),
        ("token=\"S3CRETabcd1234", "token=[redacted]"),
        (
            "{\"password\":\"ab\\\"cd S3CRETabcd1234\",\"user\":\"bob\"}",
            "{\"password\":\"[redacted]\",\"user\":\"bob\"}"
        ),
        ("Proxy-Authorization=Bearer S3CRETabcd1234", "Proxy-Authorization=[redacted] [redacted]"),
        (
            "refresh_token=S3CRETabcd1234&id_token=LIC-9f8e7d6c",
            "refresh_token=[redacted]&id_token=[redacted]"
        ),
        ("client_secret=S3CRETabcd1234", "client_secret=[redacted]"),
        ("eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiIxIn0", "[redacted-jwt]"),
        ("token='S3CRETabcd1234'", "token=[redacted]"),
        ("Cookie: session_token=S3CRETabcd1234; other=1", "Cookie: session_token=[redacted] other=1"),
        ("Authorization: Bearer [redacted] token=[redacted]", "Authorization: Bearer [redacted] token=[redacted]"),
        ("", ""),
        ("tokens=S3CRETabcd1234", "tokens=[redacted]"),
        ("secret_value=S3CRETabcd1234", "secret_value=[redacted]"),
        ("password1=S3CRETabcd1234", "password1=[redacted]"),
        ("tokenValue=S3CRETabcd1234", "tokenValue=[redacted]"),
        ("privateKeyPem=S3CRETabcd1234", "privateKeyPem=[redacted]"),
        ("X-Auth-Token-Value=S3CRETabcd1234", "X-Auth-Token-Value=[redacted]"),
        ("client_secret_b64=S3CRETabcd1234", "client_secret_b64=[redacted]"),
        ("authToken2=S3CRETabcd1234", "authToken2=[redacted]"),
        ("password_hash=S3CRETabcd1234", "password_hash=[redacted]"),
        ("api_key_v2=S3CRETabcd1234", "api_key_v2=[redacted]"),
        ("{\"tokens\":\"S3CRETabcd1234\"}", "{\"tokens\":\"[redacted]\"}"),
        ("{\"secret_value\":\"S3CRETabcd1234\"}", "{\"secret_value\":\"[redacted]\"}"),
        ("\u{e9}Bearer S3CRETabcd1234", "\u{e9}Bearer [redacted]"),
        ("\u{e9}Token=S3CRETabcd1234", "\u{e9}Token=[redacted]"),
        ("token=p\u{e4}ssw\u{f6}rd", "token=[redacted]"),
        ("{\"token\":\"p\u{e4}ssw\u{f6}rd\"}", "{\"token\":\"[redacted]\"}"),
        ("Authorization:\tBearer\tS3CRETabcd1234", "Authorization:\tBearer\t[redacted]"),
        ("\u{c0}eyJhbGci.eyJzdWIi.c2lnbmF0", "\u{c0}[redacted-jwt]"),
        ("\u{e9}tokens=S3CRETabcd1234", "\u{e9}tokens=[redacted]"),
        ("\u{212a}Bearer S3CRETabcd1234", "\u{212a}Bearer [redacted]"),
        ("\u{17f}Bearer S3CRETabcd1234", "\u{17f}Bearer [redacted]"),
        ("to\u{212a}en=S3CRETabcd1234", "to\u{212a}en=[redacted]"),
        ("\u{17f}ecret=S3CRETabcd1234", "\u{17f}ecret=[redacted]"),
        ("x\u{130}token=S3CRETabcd1234", "x\u{130}token=[redacted]"),
        ("token=S3CRETabcd1234\npassword=LIC-9f8e7d6c", "token=[redacted]\npassword=[redacted]"),
        ("token=S3CRETabcd1234\r\nsecret=LIC-9f8e7d6c\r\n", "token=[redacted]\nsecret=[redacted]\n"),
    ]

    func testEveryRowOfTheCanonicalTableGivesTheExactOutput() {
        XCTAssertEqual(Self.canonicalTable.count, 62)
        let secrets = [
            "S3CRETabcd1234", "LIC-9f8e7d6c", "c2lnbmF0", "eyJzdWIi", "12345678", "cd S3CRET",
            "p\u{e4}ssw\u{f6}rd",
        ]
        for (index, row) in Self.canonicalTable.enumerated() {
            let out = Log.redact(row.input)
            XCTAssertEqual(out, row.expected, "row \(index + 1): \(row.input)")
            XCTAssertEqual(Log.redact(out), out, "row \(index + 1) must be idempotent")
            for secret in secrets {
                XCTAssertFalse(out.contains(secret), "row \(index + 1) leaks \(secret): \(out)")
            }
        }
    }

    private let marker = " [line truncated]"
    private let secret = "S3CRETabcd1234"

    func testALineOfExactlyTheCapIsUnchangedAndOneByteMoreIsMarked() {
        let exact = String(repeating: "a", count: Log.maxLineBytes)
        XCTAssertEqual(Log.redact(exact), exact)
        XCTAssertEqual(Log.maxLineBytes, 8192)
        XCTAssertEqual(Log.redact(exact + "a"), exact + marker)
    }

    func testA64KibLineIsCutAndNoSecretOfItsCutPartSurvives() {
        let cutAway = String(repeating: "a", count: 65536) + "token=" + secret
        let c1 = Log.redact(cutAway)
        XCTAssertEqual(c1, String(repeating: "a", count: Log.maxLineBytes) + marker)
        let c2 = Log.redact("token=" + secret + String(repeating: "a", count: 65536))
        XCTAssertTrue(c2.hasPrefix("token=[redacted]"), String(c2.prefix(40)))
        XCTAssertTrue(c2.hasSuffix(marker))
        XCTAssertFalse(c2.contains(secret))
        XCTAssertLessThanOrEqual(c2.utf8.count, Log.maxLineBytes + marker.utf8.count)
    }

    func testTheMarkerComesAfterTheRedactionSoAnOpenQuoteCannotSwallowIt() {
        let out = Log.redact("x token=\"" + String(repeating: "a", count: 9000))
        XCTAssertEqual(out, "x token=[redacted]" + marker)
        XCTAssertEqual(Log.redact(out), out, "the short output of C6 is idempotent")
    }

    func testALongMultiLineTraceIsNotCutWhenNoLineIsLong() {
        let frames = (0..<400).map { String(format: "frame %04d at module.function+0x1f", $0) }
        let trace = frames.joined(separator: "\n") + "\ntoken=" + secret
        XCTAssertGreaterThan(trace.utf8.count, Log.maxLineBytes)
        let out = Log.redact(trace)
        XCTAssertEqual(out, frames.joined(separator: "\n") + "\ntoken=[redacted]")
        XCTAssertFalse(out.contains(marker), "no line is cut")
        XCTAssertEqual(out.utf8.count, 14016)
    }

    func testOnlyTheLongLineOfAMultiLineMessageIsCut() {
        let out = Log.redact("ok line\n" + String(repeating: "a", count: 9000) + "\nnext")
        XCTAssertEqual(out, "ok line\n" + String(repeating: "a", count: Log.maxLineBytes) + marker + "\nnext")
    }

    func testAQuotedValueNeverSpansALineAndTheGapG5IsPinned() {
        XCTAssertEqual(
            Log.redact("login failed: password=\"ab\n\(secret)\" retry"),
            "login failed: password=[redacted]\n\(secret)\" retry")
        XCTAssertEqual(
            Log.redact("{\"token\":\"ab\n\(secret)\"}"), "{\"token\":\"[redacted]\"\n\(secret)\"}")
    }

    func testTheCaseClassesBuildTheWordsFromTheList() {
        XCTAssertEqual(Log.caseClasses("token"), "[Tt][Oo][Kk\\x{212A}][Ee][Nn]")
        XCTAssertEqual(Log.caseClasses("bearer"), "[Bb][Ee][Aa][Rr][Ee][Rr]")
        XCTAssertEqual(Log.caseClasses("secret"), "[Ss\\x{17F}][Ee][Cc][Rr][Ee][Tt]")
        XCTAssertEqual(Log.caseClasses("api-key"), "[Aa][Pp][Ii]\\-[Kk\\x{212A}][Ee][Yy]")
        XCTAssertEqual(Log.caseClasses("api_key"), "[Aa][Pp][Ii]_[Kk\\x{212A}][Ee][Yy]")
    }

    func testAnEqualsSignWithACombiningMarkStillRedactsTheValue() {
        XCTAssertEqual(Log.redact("token=\u{301}\(secret)"), "token=[redacted]")
        XCTAssertEqual(Log.redact("x token=\u{301}\(secret) y"), "x token=[redacted] y")
    }

    func testTheByteGateFindsTheLiteralWhateverFollowsIt() {
        XCTAssertTrue(Log.utf8Contains("a=\u{301}b", "=", ignoringASCIICase: false))
        XCTAssertTrue(Log.utf8Contains("x\u{301}eyJabc", "eyJ", ignoringASCIICase: false))
        XCTAssertTrue(Log.utf8Contains("eyJ\u{301}", "eyJ", ignoringASCIICase: false))
        XCTAssertTrue(Log.utf8Contains("Auth BEARER\u{301}", "bearer", ignoringASCIICase: true))
        XCTAssertFalse(Log.utf8Contains("EYJ", "eyJ", ignoringASCIICase: false), "eyJ is case sensitive")
        XCTAssertFalse(Log.utf8Contains("beare", "bearer", ignoringASCIICase: true))
        XCTAssertFalse(Log.utf8Contains("", "bearer", ignoringASCIICase: true))
        XCTAssertTrue(Log.utf8Contains("anything", "", ignoringASCIICase: true))
    }

    func testACutInsideAMultiByteCharacterGivesOneReplacementCharacter() {
        let out = Log.redact(String(repeating: "a", count: 8191) + "\u{e9}")
        XCTAssertEqual(out, String(repeating: "a", count: 8191) + "\u{fffd}" + marker)
    }

    func testACutBacksUpToASpaceSoATokenIsNotCutInTwo() {
        let line = String(repeating: "x", count: 8100) + " " + String(repeating: "secretword", count: 30)
        XCTAssertEqual(Log.redact(line), String(repeating: "x", count: 8100) + marker)
    }

    func testAOneMebibyteLineIsProcessedInBoundedTime() {
        let hostile = [
            "a=1 " + String(repeating: "token", count: 200_000),
            "a=1 " + String(repeating: "a", count: 1_000_000),
            "\"token\"" + String(repeating: ":", count: 1_000_000),
            "eyJabcdef" + String(repeating: ".", count: 1_000_000),
            "Bearer " + String(repeating: "a", count: 1_000_000) + "!",
        ]
        let start = Date()
        for line in hostile {
            let out = Log.redact(line)
            XCTAssertLessThanOrEqual(out.utf8.count, 3 * Log.maxLineBytes + marker.utf8.count)
        }
        let plain = Log.redact(String(repeating: "a", count: 1_000_000))
        XCTAssertEqual(plain, String(repeating: "a", count: Log.maxLineBytes) + marker)
        let jwtHead = Log.redact("eyJabcdef" + String(repeating: ".", count: 1_000_000))
        XCTAssertEqual(jwtHead.utf8.count, Log.maxLineBytes - 11 + 14 + marker.utf8.count)
        XCTAssertLessThan(Date().timeIntervalSince(start), 2.0, "the cap and the linear patterns bound the work")
    }

    func testRedactsABearerHeader() {
        XCTAssertEqual(
            Log.redact("Authorization: Bearer abc.def.ghi"), "Authorization: Bearer [redacted]")
        XCTAssertEqual(Log.redact("sent bearer ABCDEFGH12345678 ok"), "sent bearer [redacted] ok")
    }

    func testABearerValueUnderEightCharactersStays() {
        XCTAssertEqual(Log.redact("Bearer abc"), "Bearer abc")
    }

    func testRedactsAJsonSecretMember() {
        XCTAssertEqual(Log.redact(#"{"token":"s3cr3t"}"#), #"{"token":"[redacted]"}"#)
        XCTAssertEqual(
            Log.redact(#"{"a":1, "Refresh_Token" : "r-1", "license":"L"}"#),
            #"{"a":1, "Refresh_Token" : "[redacted]", "license":"[redacted]"}"#)
        XCTAssertEqual(Log.redact(#"{"version":"1.2.3"}"#), #"{"version":"1.2.3"}"#)
    }

    func testRedactsABareJwt() {
        let jwt = "eyJhbGci.eyJzdWIi.c2lnbmF0"
        XCTAssertEqual(Log.redact("got \(jwt) back"), "got [redacted-jwt] back")
    }

    func testTheThreeShapesInOneLineAndOnePairShapeAllGoTogether() {
        let jwt = "eyJhbGci.eyJzdWIi.c2lnbmF0"
        let out = Log.redact(
            "Authorization: Bearer abc.def.ghi {\"token\":\"s3cr3t\"} \(jwt) ?token=LIC123")
        XCTAssertEqual(
            out,
            "Authorization: Bearer [redacted] {\"token\":\"[redacted]\"} [redacted-jwt] ?token=[redacted]")
    }

    func testRedactingTheNewShapesIsIdempotent() {
        let once = Log.redact(#"Bearer abc.def.ghi {"token":"s3cr3t"} eyJhbGci.eyJzdWIi.c2lnbmF0"#)
        XCTAssertEqual(Log.redact(once), once)
    }

    func testTheNewShapesNeverReachTheLogFile() {
        let tag = UUID().uuidString
        Log.line("child \(tag) Authorization: Bearer leak.canary.\(tag) {\"token\":\"canary-\(tag)\"}")
        XCTAssertTrue(waitUntil { self.readTodayLog().contains(tag) })
        let contents = readTodayLog()
        XCTAssertFalse(contents.contains("leak.canary"), contents)
        XCTAssertFalse(contents.contains("canary-\(tag)"), contents)
    }

    func testLeavesNonCredentialDiagnosticsIntact() {
        let intact = [
            "attention-poller: /api/json/pending non-200 or unparseable (status=404)",
            "SigmaShake Desktop starting — version=1.0.8 (swift/macOS)",
            "could not reap stale serve PID=1234: errno=3",
            "terminal-exec-subscriber: terminal-exec event (session=desktop-exec command=ls -la)",
            "updater: Sparkle started (feed=https://github.com/sigmashakeinc/sigmashake/releases/download/updates/desktop-mac-appcast.xml)",
            "login-item: register → status=enabled",
        ]
        for line in intact {
            XCTAssertEqual(Log.redact(line), line, "must pass through unchanged: \(line)")
        }
    }

    func testMessagesWithoutAParameterPassThrough() {
        let plain = "hello world unique-token-ABC123"
        XCTAssertEqual(Log.redact(plain), plain)
        XCTAssertEqual(Log.redact(""), "")
    }

    func testLineNeverWritesATokenValueToTheLogFile() {
        let secret = "leak-canary-\(UUID().uuidString)"
        Log.line("showMain: could not form dashboard URL from http://127.0.0.1:41337/?token=\(secret)")

        XCTAssertTrue(
            waitUntil { self.readTodayLog().contains("showMain: could not form dashboard URL") },
            "the line should have been written within the timeout")
        let contents = readTodayLog()
        XCTAssertFalse(
            contents.contains(secret),
            "the dashboard token must NEVER appear in the log file (CWE-200): \(contents)")
        XCTAssertTrue(
            contents.contains("?token=\(Log.redactionPlaceholder)"),
            "the masked parameter should be what landed instead: \(contents)")
    }

    func testLineStillWritesTheSurroundingDiagnosticContext() {
        let secret = "context-canary-\(UUID().uuidString)"
        Log.line("reloadMain: could not form reload URL from http://127.0.0.1:5599/x?view=rules&token=\(secret)")
        XCTAssertTrue(waitUntil { self.readTodayLog().contains("reloadMain: could not form reload URL") })
        let contents = readTodayLog()
        XCTAssertFalse(contents.contains(secret), contents)
        XCTAssertTrue(contents.contains("http://127.0.0.1:5599/x?view=rules"), contents)
    }
}
