import Foundation
import SsfwContract

enum SsfwSelfCheck {
    static let flag = "--ssfw-selfcheck"

    static let context = SSFWDispatchContext(
        window: "main", os: SsfwBuild.os, lane: .dev, origin: "http://127.0.0.1:1", livePort: 1)

    static func requested(_ arguments: [String]) -> Bool {
        arguments.dropFirst().contains(flag)
    }

    static func run(hostVersion: String = AppVersion.current) async -> (line: String?, exitCode: Int32) {
        let dispatcher = SSFWDispatcher(host: SSFWDesktopHost(), hostVersion: hostVersion)
        let outcome = await dispatcher.selfCheckLine(context)
        return (outcome.line.isEmpty ? nil : outcome.line, outcome.exitCode)
    }

    static func runBlocking(hostVersion: String = AppVersion.current) -> Int32 {
        let box = Box()
        let done = DispatchSemaphore(value: 0)
        Task.detached {
            box.value = await run(hostVersion: hostVersion)
            done.signal()
        }
        done.wait()
        guard let line = box.value.line else {
            FileHandle.standardError.write(Data("ssfw selfcheck: the result fails its own schema\n".utf8))
            return 1
        }
        print(line)
        fflush(stdout)
        return box.value.exitCode
    }

    private final class Box: @unchecked Sendable {
        var value: (line: String?, exitCode: Int32) = (nil, 1)
    }
}
