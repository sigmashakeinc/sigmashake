import Darwin
import Foundation

enum CrashCapture {
    static let fatalSignals: [Int32] = [SIGSEGV, SIGBUS, SIGILL, SIGABRT, SIGFPE, SIGTRAP]

    private static var logDescriptor: Int32 = -1
    private static var sendAgain = true
    private static var previousActions: [Int32: sigaction] = [:]
    private static var previousExceptionHandler: (@convention(c) (NSException) -> Void)?
    private static var alternateStack: UnsafeMutableRawPointer?
    private static let alternateStackSize = 64 * 1024
    private static var installed = false

    @discardableResult
    static func install(
        logPath: String = Log.todayLogPath(),
        signals: [Int32] = fatalSignals,
        sendAgain: Bool = true
    ) -> Bool {
        guard !installed else { return true }
        try? FileManager.default.createDirectory(
            atPath: (logPath as NSString).deletingLastPathComponent, withIntermediateDirectories: true)
        let descriptor = open(logPath, O_WRONLY | O_APPEND | O_CREAT, 0o600)
        guard descriptor >= 0 else { return false }
        logDescriptor = descriptor
        self.sendAgain = sendAgain

        previousExceptionHandler = NSGetUncaughtExceptionHandler()
        NSSetUncaughtExceptionHandler { exception in
            CrashCapture.recordException(exception)
            CrashCapture.previousExceptionHandler?(exception)
        }

        let stackMemory = UnsafeMutableRawPointer.allocate(byteCount: alternateStackSize, alignment: 16)
        alternateStack = stackMemory
        var stack = stack_t(ss_sp: stackMemory, ss_size: alternateStackSize, ss_flags: 0)
        _ = sigaltstack(&stack, nil)

        for signalNumber in signals {
            var action = sigaction()
            action.__sigaction_u = __sigaction_u(__sa_handler: { number in CrashCapture.handleSignal(number) })
            action.sa_flags = SA_ONSTACK
            sigemptyset(&action.sa_mask)
            var previous = sigaction()
            if sigaction(signalNumber, &action, &previous) == 0 { previousActions[signalNumber] = previous }
        }
        installed = true
        return true
    }

    static func uninstall() {
        guard installed else { return }
        for (signalNumber, previous) in previousActions {
            var action = previous
            _ = sigaction(signalNumber, &action, nil)
        }
        previousActions.removeAll()
        NSSetUncaughtExceptionHandler(previousExceptionHandler)
        previousExceptionHandler = nil
        if logDescriptor >= 0 { close(logDescriptor) }
        logDescriptor = -1
        sendAgain = true
        installed = false
    }

    static func exceptionRecord(name: String, reason: String?, stack: [String], now: Date = Date()) -> String {
        let stamp = ISO8601DateFormatter().string(from: now)
        var lines = ["[\(stamp)] [crash] uncaught exception \(name): \(Log.redact(reason ?? "(no reason)"))"]
        for (index, entry) in stack.prefix(64).enumerated() {
            lines.append("[\(stamp)] [crash]   \(index) \(entry)")
        }
        return lines.joined(separator: "\n") + "\n"
    }

    static func recordException(_ exception: NSException) {
        append(exceptionRecord(
            name: exception.name.rawValue, reason: exception.reason, stack: exception.callStackSymbols))
    }

    @discardableResult
    static func append(_ text: String) -> Bool {
        guard logDescriptor >= 0 else { return false }
        return Array(text.utf8).withUnsafeBufferPointer { buffer in
            write(logDescriptor, buffer.baseAddress, buffer.count) == buffer.count
        }
    }

    private static func handleSignal(_ number: Int32) {
        writeSignalRecord(number)
        guard sendAgain else { return }
        if var previous = previousActions[number] {
            _ = sigaction(number, &previous, nil)
        } else {
            signal(number, SIG_DFL)
        }
        raise(number)
    }

    static func writeSignalRecord(_ number: Int32) {
        let descriptor = logDescriptor
        guard descriptor >= 0 else { return }
        withUnsafeTemporaryAllocation(of: UInt8.self, capacity: 160) { buffer in
            var length = 0
            func put(_ text: StaticString) {
                text.withUTF8Buffer { source in
                    for byte in source where length < buffer.count {
                        buffer[length] = byte
                        length += 1
                    }
                }
            }
            func putNumber(_ value: Int) {
                if value < 0, length < buffer.count {
                    buffer[length] = 45
                    length += 1
                }
                var rest = value.magnitude
                let start = length
                repeat {
                    if length < buffer.count {
                        buffer[length] = UInt8(48 + rest % 10)
                        length += 1
                    }
                    rest /= 10
                } while rest > 0
                var low = start
                var high = length - 1
                while low < high {
                    buffer.swapAt(low, high)
                    low += 1
                    high -= 1
                }
            }
            put("[crash] fatal signal ")
            putNumber(Int(number))
            switch number {
            case SIGSEGV: put(" (SIGSEGV)")
            case SIGBUS: put(" (SIGBUS)")
            case SIGILL: put(" (SIGILL)")
            case SIGABRT: put(" (SIGABRT)")
            case SIGFPE: put(" (SIGFPE)")
            case SIGTRAP: put(" (SIGTRAP)")
            default: break
            }
            put(" pid=")
            putNumber(Int(getpid()))
            put(" epoch=")
            putNumber(Int(time(nil)))
            put("\n")
            _ = write(descriptor, buffer.baseAddress, length)
        }
        withUnsafeTemporaryAllocation(of: UnsafeMutableRawPointer?.self, capacity: 64) { frames in
            let count = backtrace(frames.baseAddress, 64)
            backtrace_symbols_fd(frames.baseAddress, count, descriptor)
        }
    }
}
