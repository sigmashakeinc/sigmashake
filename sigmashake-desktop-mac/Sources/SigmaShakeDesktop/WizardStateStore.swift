import Foundation

enum WizardStateStore {
    private static var statePath: String {
        (Paths.sigmashakeHome() as NSString).appendingPathComponent("wizard.json")
    }

    static func load() -> WizardState {
        guard let data = FileManager.default.contents(atPath: statePath),
            let state = try? JSONDecoder().decode(WizardState.self, from: data)
        else { return .empty }
        return state
    }

    @discardableResult
    static func save(_ patch: (inout WizardState) -> Void) -> WizardState {
        var next = load()
        patch(&next)
        let dir = (statePath as NSString).deletingLastPathComponent
        try? FileManager.default.createDirectory(atPath: dir, withIntermediateDirectories: true)
        guard let data = try? JSONEncoder.pretty.encode(next) else { return next }
        let tmp = "\(statePath).\(ProcessInfo.processInfo.processIdentifier).tmp"
        do {
            try data.write(to: URL(fileURLWithPath: tmp))
            _ = try FileManager.default.replaceItemAt(
                URL(fileURLWithPath: statePath),
                withItemAt: URL(fileURLWithPath: tmp)
            )
        } catch {
            try? data.write(to: URL(fileURLWithPath: statePath))
            try? FileManager.default.removeItem(atPath: tmp)
        }
        return next
    }

    static func isComplete() -> Bool { load().setupCompleted }
}

extension JSONEncoder {
    fileprivate static let pretty: JSONEncoder = {
        let e = JSONEncoder()
        e.outputFormatting = [.prettyPrinted, .sortedKeys]
        return e
    }()
}
