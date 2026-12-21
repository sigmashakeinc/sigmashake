import Foundation

enum DevtoolsPolicy {
    static let envName = "SSG_DESKTOP_DEVTOOLS"

    static func allowed(isMAS: Bool, envValue: String?, version: String) -> Bool {
        if isMAS { return false }
        return envValue == "1" || version.contains("-dev")
    }

    static var current: Bool {
        allowed(isMAS: SsgPath.isMAS, envValue: Paths.env(envName), version: AppVersion.current)
    }
}
