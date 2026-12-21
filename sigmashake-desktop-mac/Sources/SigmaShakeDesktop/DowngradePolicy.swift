import Foundation

enum DowngradeDecision: Equatable {
    case allow
    case allowBothUnknown
    case refuse
}

struct SsgBuildInfo: Equatable {
    var version: String?
    var commit: String?
    var commitUnix: Int64
}

enum DowngradePolicy {
    static let overrideEnv = "SSG_ALLOW_DOWNGRADE"

    static func decide(live: Int64, target: Int64) -> DowngradeDecision {
        if live > 0 {
            return target > 0 && target >= live ? .allow : .refuse
        }
        return target == 0 ? .allowBothUnknown : .allow
    }

    static func overrideEnabled(_ env: [String: String] = Paths.gatedEnvironment()) -> Bool {
        env[overrideEnv] == "1"
    }

    static func commitUnix(from value: Any?) -> Int64 {
        let n: Int64
        if let num = value as? NSNumber, CFGetTypeID(num) != CFBooleanGetTypeID() {
            n = num.int64Value
        } else if let s = value as? String, let parsed = Int64(s.trimmingCharacters(in: .whitespaces)) {
            n = parsed
        } else {
            return 0
        }
        return max(n, 0)
    }

    static func parseBuildInfo(_ stdout: String) -> SsgBuildInfo {
        let unknown = SsgBuildInfo(version: nil, commit: nil, commitUnix: 0)
        for line in stdout.split(whereSeparator: \.isNewline) {
            let t = line.trimmingCharacters(in: .whitespaces)
            guard t.hasPrefix("{"), let obj = JSON.parse(t) as? [String: Any] else { continue }
            return SsgBuildInfo(
                version: obj["version"] as? String, commit: obj["commit"] as? String,
                commitUnix: commitUnix(from: obj["commitUnix"]))
        }
        return unknown
    }

    static func refusalLine(
        liveVersion: String, liveCommitUnix: Int64, bundledVersion: String, bundledCommitUnix: Int64
    ) -> String {
        "reconcile: keeping live v\(liveVersion) (commit \(liveCommitUnix)); bundled v\(bundledVersion) is older or has no build time (\(bundledCommitUnix)) — downgrade refused"
    }

    static func identity(
        liveVersion: String, liveCommitUnix: Int64, bundledVersion: String, bundledCommitUnix: Int64
    ) -> String {
        "\(liveVersion)@\(liveCommitUnix)->\(bundledVersion)@\(bundledCommitUnix)"
    }
}
