import Foundation
import SsfwContract

extension SSFWAction {
    var appAction: AppAction? {
        switch self {
        case .about: return .about
        case .applyUpdate: return .applyUpdate
        case .autostartToggle: return .autostartToggle
        case .changeGovernedFolder: return .changeGovernedFolder
        case .closeWindow: return .closeWindow
        case .configGuard: return .configGuard
        case .docs: return .docs
        case .feedback: return .feedback
        case .logs: return .logs
        case .memoryGuard: return .memoryGuard
        case .minimize: return .minimize
        case .newWindow: return .newWindow
        case .open: return .open
        case .plugins: return .plugins
        case .privacy: return .privacy
        case .quit: return .quit
        case .quitAndStop: return .quitAndStop
        case .reload: return .reload
        case .rollback: return .rollback
        case .site: return .site
        case .toggleDevtools: return .toggleDevtools
        case .updateSsg: return .updateSsg
        case .wizard: return .wizard
        case .workspace: return .workspace
        case .zoom: return .zoom
        case .pendingApproval: return .pendingApproval
        case .windowOpacity100: return .windowOpacity100
        case .windowOpacity80: return .windowOpacity80
        case .windowOpacity65: return .windowOpacity65
        case .windowOpacity50: return .windowOpacity50
        case .windowOpacity35: return .windowOpacity35
        case .keepSessionsToggle: return .keepSessionsToggle
        case .gpuAccelToggle:
            return nil
        }
    }

    var capability: String {
        String(ssfwPermission.split(separator: ":", maxSplits: 1)[0])
    }

    func unsupportedCode(lane: SSFWLane = SsfwBuild.lane) -> SSFWErrorCode? {
        ssfwSupportFor(capability: capability, os: SsfwBuild.os, lane: lane)
    }
}

extension AppContext {
    @discardableResult
    func dispatchGenerated(_ action: SSFWAction, lane: SSFWLane = SsfwBuild.lane) -> Bool {
        guard action.unsupportedCode(lane: lane) == nil, let mapped = action.appAction else {
            Log.line("AppContext: action \(action.rawValue) is not supported on macOS (\(lane.rawValue))")
            return false
        }
        dispatch(mapped)
        return true
    }
}
