import AppKit
import Foundation

enum HeadlessCli {
    static let versionFlag = "--version"
    static let statusFlag = "--status"
    static let cliFlag = "--cli"
    static let rollbackCheckFlag = "--rollback-check"
    static let rollbackFlag = "--rollback"

    static let productName = "sigmashake-desktop-mac"

    enum Command: Equatable {
        case version, status, parity, rollbackCheck, rollback
    }

    static func command(in arguments: [String]) -> Command? {
        let tokens = Array(arguments.dropFirst())
        for (index, token) in tokens.enumerated() {
            switch token.lowercased() {
            case versionFlag: return .version
            case statusFlag: return .status
            case ParitySelfCheck.flag: return .parity
            case rollbackCheckFlag: return .rollbackCheck
            case rollbackFlag: return .rollback
            case cliFlag:
                let sub = index + 1 < tokens.count ? tokens[index + 1].trimmingCharacters(in: .whitespaces).lowercased() : "status"
                return sub == "version" ? .version : .status
            default: continue
            }
        }
        return nil
    }

    static var architecture: String {
        #if arch(arm64)
            return "arm64"
        #elseif arch(x86_64)
            return "x64"
        #else
            return "unknown"
        #endif
    }

    private static func json(_ object: [String: Any]) -> String {
        guard let data = try? JSONSerialization.data(withJSONObject: object, options: [.prettyPrinted, .sortedKeys, .withoutEscapingSlashes]),
            let text = String(data: data, encoding: .utf8)
        else { return "{}" }
        return text
    }

    static func versionDocument(version: String = AppVersion.current) -> String {
        json([
            "command": "version", "ok": true, "name": productName, "version": version,
            "platform": "darwin", "arch": architecture,
        ])
    }

    static func statusDocument(
        version: String = AppVersion.current,
        home: String = Paths.sigmashakeHome(),
        ssgPath: String? = SsgPath.resolveUnverified()
    ) -> String {
        let wizardPath = (home as NSString).appendingPathComponent("wizard.json")
        var state: Any = NSNull()
        var wizardExists = false
        if let data = FileManager.default.contents(atPath: wizardPath),
            let parsed = try? JSONSerialization.jsonObject(with: data)
        {
            state = parsed
            wizardExists = true
        }
        return json([
            "command": "status", "ok": true, "version": version, "platform": "darwin", "arch": architecture,
            "sigmashakeHome": home,
            "ssgBinary": ["path": ssgPath ?? NSNull(), "exists": ssgPath != nil] as [String: Any],
            "wizard": ["path": wizardPath, "exists": wizardExists, "state": state] as [String: Any],
        ])
    }

    static let storeRollbackMessage = "Rollback is not available in the App Store build. The App Store owns the version history."

    @MainActor
    static func rollbackCheck(controller: RollbackController) async -> (message: String, exitCode: Int32) {
        guard controller.canRollback else { return (storeRollbackMessage, 1) }
        do {
            let candidate = try await controller.rollbackCandidate()
            return (
                "Would roll back SigmaShake Desktop to \(candidate.version) (you have \(AppVersion.current)).\nDownload: \(candidate.url)",
                0
            )
        } catch {
            return ((error as? RollbackError)?.description ?? "\(error)", 1)
        }
    }

    @MainActor
    static func rollbackRun(controller: RollbackController) async -> (message: String, exitCode: Int32) {
        guard controller.canRollback else { return (storeRollbackMessage, 1) }
        var downloaded: URL?
        var next = ""
        controller.openDownload = { downloaded = $0 }
        controller.presentInstallInstructions = { version in
            next = "SigmaShake Desktop \(version) is downloaded and verified. Quit the app, open the disk image, drag the app into Applications, then start it again."
        }
        do {
            try await controller.performRollback()
        } catch {
            return ((error as? RollbackError)?.description ?? "\(error)", 1)
        }
        let place = downloaded.map { "\nDisk image: \($0.path)" } ?? ""
        return (next + place, 0)
    }

    @MainActor static var makeRollbackController: () -> RollbackController = { RollbackController() }
    static var writeOut: (String) -> Void = { print($0) }
    static var writeErr: (String) -> Void = { FileHandle.standardError.write(Data(($0 + "\n").utf8)) }

    @MainActor
    static func run(_ arguments: [String]) -> Int32? {
        guard let command = command(in: arguments) else { return nil }
        switch command {
        case .version:
            writeOut(versionDocument())
            return 0
        case .status:
            writeOut(statusDocument())
            return 0
        case .parity:
            let result = ParitySelfCheck.run()
            writeOut(result.text)
            return result.exitCode
        case .rollbackCheck:
            return report(blocking { await rollbackCheck(controller: makeRollbackController()) })
        case .rollback:
            return report(blocking { await rollbackRun(controller: makeRollbackController()) })
        }
    }

    private static func report(_ result: (message: String, exitCode: Int32)) -> Int32 {
        if result.exitCode == 0 { writeOut(result.message) } else { writeErr("[SigmaShakeDesktop] \(result.message)") }
        return result.exitCode
    }

    @MainActor
    static func blocking(_ body: @escaping @MainActor () async -> (message: String, exitCode: Int32)) -> (message: String, exitCode: Int32) {
        let box = Locked<(message: String, exitCode: Int32)?>(nil)
        Task { @MainActor in
            let value = await body()
            box.mutate { $0 = value }
        }
        while box.value == nil {
            RunLoop.main.run(mode: .default, before: Date(timeIntervalSinceNow: 0.05))
        }
        return box.value ?? ("", 1)
    }
}
