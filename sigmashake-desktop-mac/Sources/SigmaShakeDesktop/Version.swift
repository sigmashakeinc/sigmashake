import Foundation

enum AppVersion {
    static let fallback = "1.0.16"
    static var current: String {
        (Bundle.main.infoDictionary?["CFBundleShortVersionString"] as? String) ?? fallback
    }
    static var bundleIdentifier: String {
        Bundle.main.bundleIdentifier ?? "com.sigmashake.desktop"
    }
}
