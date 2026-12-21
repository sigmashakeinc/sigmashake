import Foundation
import SsfwContract

enum SsfwEvents {
    enum Failure: Error, Equatable {
        case unknownEvent(String)
        case notAnObject(String)
        case invalidUrl
    }

    static func envelope(
        _ name: String,
        payload: [String: Any],
        window: String,
        origin: String,
        livePort: Int = 0,
        os: SSFWOs = SsfwBuild.os,
        lane: SSFWLane = SsfwBuild.lane
    ) throws -> String {
        guard let event = SSFWEvent.ssfwNamed(name) else { throw Failure.unknownEvent(name) }
        func build<P: Codable>(_ type: P.Type) throws -> String {
            let typed = try SsfwCodec.decode(type, from: payload, method: name)
            return try ssfwEventEnvelope(
                event, typed, to: window, origin: origin, livePort: livePort, os: os, lane: lane)
        }
        switch event {
        case .setupStatus: return try build(SetupStatusPayload.self)
        case .configTamper: return try build(ConfigTamperPayload.self)
        case .memoryTamper: return try build(MemoryTamperPayload.self)
        case .sessionAttention: return try build(SessionAttentionPayload.self)
        case .ssgUpdateAvailable: return try build(SsgUpdateAvailablePayload.self)
        case .navigate: throw Failure.notAnObject(name)
        }
    }

    static func navigateEnvelope(
        url: String,
        window: String,
        origin: String,
        livePort: Int = 0,
        os: SSFWOs = SsfwBuild.os,
        lane: SSFWLane = SsfwBuild.lane
    ) throws -> String {
        guard PendingNavigation.isAcceptable(url) else { throw Failure.invalidUrl }
        return try ssfwEventEnvelope(
            .navigate, url, to: window, origin: origin, livePort: livePort, os: os, lane: lane)
    }

    static func script(envelope: String) -> String {
        "window.__ssfw && window.__ssfw.receive(\(JSON.jsLiteral(envelope)))"
    }
}
