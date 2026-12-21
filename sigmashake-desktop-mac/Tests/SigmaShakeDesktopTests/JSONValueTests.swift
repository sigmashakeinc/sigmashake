import Foundation
import XCTest

@testable import SigmaShakeDesktop

final class JSONValueTests: SSDTestCase {

    func testStringEncodesSimpleObject() {
        let out = JSON.string(["a": 1])
        XCTAssertEqual(out, "{\"a\":1}")
    }

    func testStringEncodesObjectWithStringValue() {
        let out = JSON.string(["a": "b"])
        XCTAssertEqual(out, "{\"a\":\"b\"}")
    }

    func testStringEncodesArray() {
        let out = JSON.string([1, 2, 3])
        XCTAssertEqual(out, "[1,2,3]")
    }

    func testStringEncodesArrayOfStrings() {
        let out = JSON.string(["x", "y"])
        XCTAssertEqual(out, "[\"x\",\"y\"]")
    }

    func testStringEncodesEmptyObject() {
        XCTAssertEqual(JSON.string([String: Any]()), "{}")
    }

    func testStringEncodesEmptyArray() {
        XCTAssertEqual(JSON.string([Any]()), "[]")
    }

    func testStringEncodesNestedStructure() {
        let out = JSON.string(["a": ["b": [1, 2]]])
        XCTAssertEqual(out, "{\"a\":{\"b\":[1,2]}}")
    }

    func testStringEncodesBareStringFragment() {
        let out = JSON.string("hello")
        XCTAssertEqual(out, "\"hello\"")
    }

    func testStringEncodesBareStringFragmentWithQuotes() {
        let out = JSON.string("say \"hi\"")
        XCTAssertEqual(out, "\"say \\\"hi\\\"\"")
    }

    func testStringEncodesBareIntFragment() {
        let out = JSON.string(NSNumber(value: 123))
        XCTAssertEqual(out, "123")
    }

    func testStringEncodesBareDoubleFragment() {
        let out = JSON.string(NSNumber(value: 1.5))
        XCTAssertEqual(out, "1.5")
    }

    func testStringEncodesBareSwiftIntFragment() {
        let out = JSON.string(7)
        XCTAssertEqual(out, "7")
    }

    func testStringEncodesBoolFragment() {
        XCTAssertEqual(JSON.string(true), "true")
        XCTAssertEqual(JSON.string(false), "false")
    }

    func testStringDoesNotEscapeSlashes() {
        let out = JSON.string(["url": "https://a/b"])
        XCTAssertEqual(out, "{\"url\":\"https://a/b\"}")
        XCTAssertFalse(out.contains("\\/"))
    }

    func testStringDoesNotEscapeSlashesInArray() {
        let out = JSON.string(["a/b", "c/d"])
        XCTAssertEqual(out, "[\"a/b\",\"c/d\"]")
        XCTAssertFalse(out.contains("\\/"))
    }

    func testStringInvalidObjectReturnsNull() {
        let out = JSON.string(Date())
        XCTAssertEqual(out, "null")
    }

    func testStringInvalidNestedValueReturnsNull() {
        let out = JSON.string(["when": Date()])
        XCTAssertEqual(out, "null")
    }

    func testStringRoundTripsThroughParse() {
        let encoded = JSON.string(["k": "v", "n": 2])
        let decoded = JSON.parse(encoded) as? [String: Any]
        XCTAssertEqual(decoded?["k"] as? String, "v")
        XCTAssertEqual(decoded?["n"] as? Int, 2)
    }

    func testParseValidObject() {
        let obj = JSON.parse("{\"a\":1}") as? [String: Any]
        XCTAssertNotNil(obj)
        XCTAssertEqual(obj?["a"] as? Int, 1)
    }

    func testParseValidArray() {
        let arr = JSON.parse("[1,2,3]") as? [Any]
        XCTAssertEqual(arr?.count, 3)
        XCTAssertEqual(arr?[0] as? Int, 1)
    }

    func testParseNestedObject() {
        let obj = JSON.parse("{\"a\":{\"b\":[true,false]}}") as? [String: Any]
        let inner = obj?["a"] as? [String: Any]
        let list = inner?["b"] as? [Any]
        XCTAssertEqual(list?.count, 2)
        XCTAssertEqual(list?[0] as? Bool, true)
        XCTAssertEqual(list?[1] as? Bool, false)
    }

    func testParseNumberFragment() {
        let n = JSON.parse("123") as? NSNumber
        XCTAssertEqual(n, NSNumber(value: 123))
    }

    func testParseBoolFragment() {
        let b = JSON.parse("true") as? Bool
        XCTAssertEqual(b, true)
    }

    func testParseStringFragment() {
        let s = JSON.parse("\"hi\"") as? String
        XCTAssertEqual(s, "hi")
    }

    func testParseNullFragment() {
        let v = JSON.parse("null")
        XCTAssertTrue(v is NSNull)
    }

    func testParseInvalidReturnsNil() {
        XCTAssertNil(JSON.parse("{nope"))
    }

    func testParseTruncatedArrayReturnsNil() {
        XCTAssertNil(JSON.parse("[1,2"))
    }

    func testParseEmptyStringReturnsNil() {
        XCTAssertNil(JSON.parse(""))
    }

    func testParseGarbageReturnsNil() {
        XCTAssertNil(JSON.parse("not json at all"))
    }

    func testParseUnicodeObject() {
        let obj = JSON.parse("{\"emoji\":\"😀\"}") as? [String: Any]
        XCTAssertEqual(obj?["emoji"] as? String, "😀")
    }

    func testJsLiteralEscapesScriptCloser() {
        let out = JSON.jsLiteral(["html": "</script>"])
        XCTAssertTrue(out.contains("<\\/script>"))
        XCTAssertFalse(out.contains("</script>"))
    }

    func testJsLiteralEscapesBareSlashSequence() {
        let out = JSON.jsLiteral("a</b")
        XCTAssertEqual(out, "\"a<\\/b\"")
    }

    func testJsLiteralEscapesLineSeparator() {
        let out = JSON.jsLiteral("a\u{2028}b")
        XCTAssertTrue(out.contains("\\u2028"))
        XCTAssertFalse(out.contains("\u{2028}"))
    }

    func testJsLiteralEscapesParagraphSeparator() {
        let out = JSON.jsLiteral("a\u{2029}b")
        XCTAssertTrue(out.contains("\\u2029"))
        XCTAssertFalse(out.contains("\u{2029}"))
    }

    func testJsLiteralEscapesAllThreeAtOnce() {
        let out = JSON.jsLiteral("</\u{2028}\u{2029}")
        XCTAssertTrue(out.contains("<\\/"))
        XCTAssertTrue(out.contains("\\u2028"))
        XCTAssertTrue(out.contains("\\u2029"))
        XCTAssertFalse(out.contains("\u{2028}"))
        XCTAssertFalse(out.contains("\u{2029}"))
    }

    func testJsLiteralPlainObjectMatchesString() {
        let object: [String: Any] = ["a": 1, "b": "two"]
        let lit = JSON.jsLiteral(object)
        XCTAssertEqual(lit, JSON.string(object))
    }

    func testJsLiteralKeepsNonEscapedSlashes() {
        let out = JSON.jsLiteral(["url": "https://x.test/path"])
        XCTAssertTrue(out.contains("https://x.test/path"))
        XCTAssertFalse(out.contains("\\/"))
    }

    func testJsLiteralPropagatesNullForInvalidObject() {
        XCTAssertEqual(JSON.jsLiteral(Date()), "null")
    }

    func testJsLiteralOnBareStringFragment() {
        let out = JSON.jsLiteral("plain")
        XCTAssertEqual(out, "\"plain\"")
    }

    func testJsLiteralEscapesMultipleScriptClosers() {
        let out = JSON.jsLiteral(["a": "</x", "list_marker": "</y"])
        XCTAssertFalse(out.contains("</x"))
        XCTAssertFalse(out.contains("</y"))
        XCTAssertTrue(out.contains("<\\/x"))
        XCTAssertTrue(out.contains("<\\/y"))
    }
}
