import Foundation

enum JSON {
    static func parse(_ string: String) -> Any? {
        guard let data = string.data(using: .utf8) else { return nil }
        return try? JSONSerialization.jsonObject(with: data, options: [.fragmentsAllowed])
    }

    static func string(_ object: Any) -> String {
        guard
            JSONSerialization.isValidJSONObject(object)
                || object is String || object is NSNumber
        else { return "null" }
        let opts: JSONSerialization.WritingOptions = [.fragmentsAllowed, .withoutEscapingSlashes]
        guard let data = try? JSONSerialization.data(withJSONObject: object, options: opts),
            let s = String(data: data, encoding: .utf8)
        else { return "null" }
        return s
    }

    static func jsLiteral(_ object: Any) -> String {
        string(object)
            .replacingOccurrences(of: "\u{2028}", with: "\\u2028")
            .replacingOccurrences(of: "\u{2029}", with: "\\u2029")
            .replacingOccurrences(of: "</", with: "<\\/")
    }
}
