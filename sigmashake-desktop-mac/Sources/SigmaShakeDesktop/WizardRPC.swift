import AppKit

@MainActor
final class WizardRPC {
    let terms = TermsSession()

    static let errTermsNotAccepted = "Apache-2.0 terms not accepted. Tick the checkbox and try again."

    static let methods: Set<String> = [
        "setProfile",
        "listAgents",
        "setAgent",
        "skipAgent",
        "finishWizard",
        "finishWizardToPath",
        "markComplete",
        "getWizardState",
        "getAgentToggles",
        "setAgentToggles",
        "listHubRulesets",
        "getInitPlan",
        "getDefaultProjectDir",
        "pickDirectory",
        "runInstall",
    ]

    func handle(method: String, params: [String: Any]) async throws -> Any {
        switch method {
        case "setProfile":
            let profile = (params["profile"] as? String) ?? ""
            WizardStateStore.save { $0.profile = profile }
            guard WizardStateStore.load().profile == profile else {
                Log.line("setProfile: the profile was not saved")
                return ["ok": false, "error": "The profile could not be saved."]
            }
            return ["ok": true]

        case "listAgents":
            return await listAgents()

        case "setAgent":
            let agent = (params["agent"] as? String) ?? ""
            guard AgentMeta.find(agent) != nil else {
                return ["ok": false, "error": "Unknown agent: \(agent)"]
            }
            WizardStateStore.save { $0.agent = agent }
            return ["ok": true]

        case "skipAgent":
            WizardStateStore.save { $0.agent = nil }
            return ["ok": true]

        case "finishWizard":
            finishWizard(path: "")
            return ["ok": true]

        case "finishWizardToPath":
            let raw = (params["path"] as? String) ?? "/"
            finishWizard(path: raw.hasPrefix("/") ? raw : "/")
            return ["ok": true]

        case "markComplete":
            WizardStateStore.save { $0.setupCompleted = true }
            return ["ok": true]

        case "getWizardState":
            return wizardStateJSON()

        case "getAgentToggles":
            let agentId = (params["agentId"] as? String) ?? ""
            return AgentToggles.getAgentToggles(agentId: agentId)

        case "setAgentToggles":
            let agentId = (params["agentId"] as? String) ?? ""
            let changes = (params["changes"] as? [String: Any]) ?? [:]
            return AgentToggles.setAgentToggles(agentId: agentId, changes: changes)

        case "listHubRulesets":
            let query = params["query"] as? String
            return await listHubRulesets(query: query)

        case "getInitPlan":
            return await getInitPlan(params: params)

        case "getDefaultProjectDir":
            let home = Paths.homeDir()
            let cwd = FileManager.default.currentDirectoryPath
            if SsgPath.isMAS {
                return ["dir": "", "home": home, "cwd": cwd, "requiresPick": true]
            }
            return ["dir": Self.defaultProjectDir(), "home": home, "cwd": cwd, "requiresPick": false]

        case "pickDirectory":
            let startDir = params["startDir"] as? String
            let title = params["title"] as? String
            return pickDirectory(startDir: startDir, title: title)

        case "runInstall":
            return await runInstall(params: params)

        default:
            throw RPCError("WizardRPC: unhandled method \(method)")
        }
    }

    private func finishWizard(path: String) {
        WizardStateStore.save { $0.setupCompleted = true }
        AppContext.shared.windows?.showMain(path: path)
        AppContext.shared.deepLink?.flushPendingFileOpens()
        NotificationCenter.default.post(name: .ssgCloseWizard, object: nil)
    }

    private func wizardStateJSON() -> [String: Any] {
        let s = WizardStateStore.load()
        return [
            "profile": s.profile ?? NSNull(),
            "agent": s.agent ?? NSNull(),
            "authCompleted": s.authCompleted ?? NSNull(),
            "setupCompleted": s.setupCompleted,
        ]
    }

    private func listAgents() async -> [String: Any] {
        let (detection, failure) = await detectAgentsViaSsg()
        let agents: [[String: Any]] = AgentMeta.all.map { m in
            let d = detection[m.id]
            return m.dto(detected: d?.detected ?? false, healthy: d?.healthy ?? false)
        }
        var out: [String: Any] = ["ok": true, "agents": agents]
        if let failure { out["error"] = failure }
        return out
    }

    private struct Detection {
        let detected: Bool
        let healthy: Bool
    }

    private func detectAgentsViaSsg() async -> (map: [String: Detection], failure: String?) {
        guard let ssg = SsgPath.resolve() else {
            return ([:], "Agent detection did not run: the ssg binary was not found.")
        }
        let r = await runShell(ssg, ["init", "--list"], timeout: 30)
        guard r.spawnError == nil else {
            return ([:], "Agent detection did not run: ssg could not start.")
        }
        let combined = r.stdout + r.stderr
        var map: [String: Detection] = [:]
        let knownIds = Set(AgentMeta.all.map { $0.id })
        for line in combined.split(whereSeparator: { $0 == "\n" || $0 == "\r\n" }) {
            guard let (id, tagRaw) = parseDetectLine(String(line)) else { continue }
            guard knownIds.contains(id) else { continue }
            let tag = tagRaw.lowercased()
            let detected = tag.contains("detected")
            let healthy = detected && !tag.contains("unhealthy")
            map[id] = Detection(detected: detected, healthy: healthy)
        }
        if r.status != 0 && map.isEmpty {
            return (map, "Agent detection did not run: ssg init --list exited \(r.status).")
        }
        return (map, nil)
    }

    private func parseDetectLine(_ line: String) -> (id: String, tag: String)? {
        let trimmed = line.drop(while: { $0 == " " || $0 == "\t" })
        var idx = trimmed.startIndex
        while idx < trimmed.endIndex {
            let c = trimmed[idx]
            if c.isLetter || c.isNumber || c == "_" || c == "-" { idx = trimmed.index(after: idx) } else { break }
        }
        let id = String(trimmed[trimmed.startIndex..<idx])
        guard !id.isEmpty else { return nil }
        var j = idx
        while j < trimmed.endIndex, trimmed[j] == " " || trimmed[j] == "\t" {
            j = trimmed.index(after: j)
        }
        var tag = ""
        if j < trimmed.endIndex, trimmed[j] == "[",
            let close = trimmed[j...].firstIndex(of: "]")
        {
            tag = String(trimmed[j...close])
        }
        return (id, tag)
    }

    private func listHubRulesets(query: String?) async -> [String: Any] {
        if SsgPath.isMAS {
            return ["ok": true, "rulesets": []]
        }
        guard let ssg = SsgPath.resolve() else {
            return ["ok": false, "error": "ssg binary not found"]
        }
        var args = ["hub", "search"]
        if let q = query?.trimmingCharacters(in: .whitespaces), !q.isEmpty {
            guard !q.hasPrefix("-") else {
                return ["ok": false, "error": "invalid search query"]
            }
            args.append(q)
        }
        args.append("--json")

        let r = await runShell(ssg, args, timeout: 30)
        if let spawnError = r.spawnError {
            return ["ok": false, "error": spawnError]
        }
        if r.status != 0 {
            let err = r.stderr.trimmingCharacters(in: .whitespacesAndNewlines)
            return ["ok": false, "error": err.isEmpty ? "ssg hub search exited \(r.status)" : err]
        }
        return hubRulesetsReply(stdout: r.stdout)
    }

    private func getInitPlan(params: [String: Any]) async -> [String: Any] {
        if let bad = Self.clientParamError(params) { return bad }
        guard let ssg = SsgPath.resolve() else {
            return ["ok": false, "error": "ssg binary not found"]
        }
        let projectDir = (params["projectDir"] as? String) ?? Self.defaultProjectDir()
        let scopedURL = SecurityScopedBookmarks.beginAccess(path: projectDir)
        defer { SecurityScopedBookmarks.endAccess(scopedURL) }
        let client = params["client"] as? String
        let noSmart = (params["noSmart"] as? Bool) != false
        let noRules = (params["noRules"] as? Bool) == true
        let noSelfProtection = (params["selfProtection"] as? Bool) == false
        let noDevkit = (params["noDevkit"] as? Bool) == true

        var args = ["init", "--json", "--dry-run", "--no-autostart"]
        if noDevkit { args.append("--no-devkit") }
        if noSmart { args.append("--no-smart") }
        if noRules { args.append("--no-rules") }
        if noSelfProtection { args.append("--no-self-protection") }
        if let client { args.append("--client=\(client)") }

        let equivalentCommand = "ssg " + args.joined(separator: " ")
        let r = await runShell(ssg, args, cwd: projectDir, timeout: 60)
        if let spawnError = r.spawnError {
            return ["ok": false, "error": spawnError, "equivalentCommand": equivalentCommand]
        }
        if r.status != 0 {
            let err = r.stderr.trimmingCharacters(in: .whitespacesAndNewlines)
            return [
                "ok": false,
                "error": err.isEmpty ? "ssg exited \(r.status)" : err,
                "equivalentCommand": equivalentCommand,
            ]
        }
        guard let plan = JSON.parse(r.stdout) else {
            return [
                "ok": false,
                "error": "Failed to parse ssg init JSON",
                "equivalentCommand": equivalentCommand,
            ]
        }
        return ["ok": true, "plan": plan, "equivalentCommand": equivalentCommand]
    }

    @MainActor static var runFolderPanel:
        (NSOpenPanel) -> (response: NSApplication.ModalResponse, url: URL?) = { panel in
            (panel.runModal(), panel.url)
        }

    static func promptForFolder(startDir: String?, title: String) -> URL? {
        let panel = NSOpenPanel()
        panel.canChooseDirectories = true
        panel.canChooseFiles = false
        panel.allowsMultipleSelection = false
        panel.canCreateDirectories = true
        panel.prompt = "Choose"
        panel.message = title

        if !SsgPath.isMAS {
            let home = Paths.homeDir()
            let candidate = startDir.flatMap { $0.isEmpty ? nil : $0 } ?? defaultProjectDir()
            var isDir: ObjCBool = false
            if FileManager.default.fileExists(atPath: candidate, isDirectory: &isDir), isDir.boolValue {
                panel.directoryURL = URL(fileURLWithPath: candidate, isDirectory: true)
            } else if FileManager.default.fileExists(atPath: home, isDirectory: &isDir), isDir.boolValue {
                panel.directoryURL = URL(fileURLWithPath: home, isDirectory: true)
            }
        }

        AppActivator.activateApp()
        let (response, chosenURL) = runFolderPanel(panel)
        return response == .OK ? chosenURL : nil
    }

    private func pickDirectory(startDir: String?, title: String?) -> [String: Any] {
        guard
            let url = Self.promptForFolder(
                startDir: startDir, title: title ?? "Choose where to set up SigmaShake")
        else {
            return ["ok": false, "reason": "cancelled"]
        }
        var stillDir: ObjCBool = false
        guard FileManager.default.fileExists(atPath: url.path, isDirectory: &stillDir),
            stillDir.boolValue
        else {
            return ["ok": false, "reason": "path no longer exists"]
        }
        SecurityScopedBookmarks.store(url)
        SecurityScopedBookmarks.recordPrimary(url.path)
        return ["ok": true, "path": url.path]
    }

    private func runInstall(params: [String: Any]) async -> [String: Any] {
        if let bad = Self.clientParamError(params) { return bad }
        if (params["acceptTerms"] as? Bool) == true {
            let recorded = terms.record(version: TermsSession.currentVersion)
            if !recorded.ok {
                return ["ok": false, "error": recorded.error ?? "The acceptance could not be saved."]
            }
        }
        guard terms.accepted else {
            Log.line("runInstall refused: Apache-2.0 terms not accepted this session")
            return ["ok": false, "error": Self.errTermsNotAccepted]
        }
        guard let ssg = SsgPath.resolve() else {
            return ["ok": false, "error": "ssg binary not found"]
        }
        let projectDir: String = {
            if let p = params["projectDir"] as? String, !p.isEmpty { return p }
            return Self.defaultProjectDir()
        }()
        let scopedURL = SecurityScopedBookmarks.beginAccess(path: projectDir)
        defer { SecurityScopedBookmarks.endAccess(scopedURL) }
        guard FileManager.default.fileExists(atPath: projectDir) else {
            return ["ok": false, "error": "Directory does not exist: \(projectDir)"]
        }
        SecurityScopedBookmarks.recordPrimary(projectDir)
        let client = params["client"] as? String
        let noSmart = (params["noSmart"] as? Bool) == true
        let noRules = (params["noRules"] as? Bool) == true
        let noSelfProtection = (params["selfProtection"] as? Bool) == false
        let hubRulesets = (params["hubRulesets"] as? [Any])?.compactMap { $0 as? String } ?? []
        let startAtLogin = (params["startAtLogin"] as? Bool) == true
        let noDevkit = (params["noDevkit"] as? Bool) == true
        var args = ["init", "--yes", "--no-autostart"]
        if noDevkit { args.append("--no-devkit") }
        if noSmart { args.append("--no-smart") }
        if noRules { args.append("--no-rules") }
        if noSelfProtection { args.append("--no-self-protection") }
        args.append("--accept-terms")
        if let client { args.append("--client=\(client)") }

        let equivalentCommand = "ssg " + args.joined(separator: " ")
        Log.line("runInstall: \(equivalentCommand) (cwd=\(projectDir))")

        let initResult = await runShell(ssg, args, cwd: projectDir, timeout: 120)
        if let spawnError = initResult.spawnError {
            return ["ok": false, "error": spawnError, "equivalentCommand": equivalentCommand]
        }
        let initOut = (initResult.stdout + initResult.stderr)
            .trimmingCharacters(in: .whitespacesAndNewlines)
        if initResult.status != 0 {
            return [
                "ok": false,
                "error": initOut.isEmpty ? "ssg init exited \(initResult.status)" : initOut,
                "log": initOut,
                "equivalentCommand": equivalentCommand,
            ]
        }

        var log = initOut
        var hubInstalled: [String] = []
        var hubFailed: [String] = []

        let hubRulesPath = (Paths.sigmashakeHome() as NSString).appendingPathComponent("rules")
        if !SsgPath.isMAS {
            for id in hubRulesets {
                guard Self.isValidRulesetId(id) else {
                    hubFailed.append(id)
                    continue
                }
                let pull = await runShell(
                    ssg, ["hub", "pull", id, "--path=\(hubRulesPath)"], cwd: projectDir, timeout: 60
                )
                let pullOut = (pull.stdout + pull.stderr).trimmingCharacters(in: .whitespacesAndNewlines)
                log +=
                    "\n\n$ ssg hub pull \(id) --path=\(hubRulesPath)\n\(pullOut.isEmpty ? (pull.spawnError ?? "") : pullOut)"
                if pull.status == 0, pull.spawnError == nil { hubInstalled.append(id) } else { hubFailed.append(id) }
            }
        }

        if !hubInstalled.isEmpty {
            let detail = await forceDaemonRulesReload()
            log += "\n\n$ force daemon rules reload\n\(detail)"
        }

        let changed = AppContext.shared.loginItem?.setEnabled(startAtLogin) ?? false
        log +=
            "\n\n$ autostart \(startAtLogin ? "enable" : "disable")\nlogin-item: \(changed ? "changed" : "no change")"

        if let supervisor = AppContext.shared.supervisor {
            _ = await Task.detached { supervisor.restartForGovernedFolder() }.value
            if AppContext.shared.windows?.hasMainWindow == true {
                AppContext.shared.windows?.reloadMain()
            }
        }

        return [
            "ok": true,
            "log": log.trimmingCharacters(in: .whitespacesAndNewlines),
            "equivalentCommand": equivalentCommand,
            "hubInstalled": hubInstalled,
            "hubFailed": hubFailed,
        ]
    }

    private func forceDaemonRulesReload() async -> String {
        guard let port = AppContext.shared.dashboardPort else { return "skipped: daemon not yet up" }
        guard let url = URL(string: "http://127.0.0.1:\(port)/api/rules/force-reload") else {
            return "skipped: bad url"
        }
        var req = URLRequest(url: url, timeoutInterval: 3)
        req.httpMethod = "POST"
        req.setValue("application/json", forHTTPHeaderField: "Content-Type")
        let token = DashboardToken.read()
        if !token.isEmpty { req.setValue(token, forHTTPHeaderField: "X-SigmaShake-Token") }
        do {
            let (_, response) = try await URLSession.shared.data(for: req)
            let code = (response as? HTTPURLResponse)?.statusCode ?? 0
            return (200..<300).contains(code) ? "ok (HTTP \(code))" : "failed: HTTP \(code)"
        } catch {
            return "failed: \(error)"
        }
    }

    static func isValidClientId(_ id: String) -> Bool {
        guard (1...63).contains(id.utf8.count), let first = id.unicodeScalars.first,
            first.isASCII, first.properties.isAlphabetic || (0x30...0x39).contains(first.value)
        else { return false }
        return id.unicodeScalars.allSatisfy {
            $0.isASCII && ($0.properties.isAlphabetic || (0x30...0x39).contains($0.value) || "._-".unicodeScalars.contains($0))
        }
    }

    private static func clientParamError(_ params: [String: Any]) -> [String: Any]? {
        guard let client = params["client"] as? String, !client.isEmpty else { return nil }
        return isValidClientId(client) ? nil : ["ok": false, "error": "The client id has an invalid format."]
    }

    static func isValidRulesetId(_ id: String) -> Bool {
        guard (1...63).contains(id.count) else { return false }
        let first = id.first!
        guard first.isLetter || first.isNumber else { return false }
        return id.allSatisfy { $0.isLetter || $0.isNumber || $0 == "-" }
    }

    static func defaultProjectDir() -> String {
        let home = Paths.homeDir()
        let cwd = FileManager.default.currentDirectoryPath
        if cwd.isEmpty || cwd == "/" || cwd == home { return home }
        guard cwd.hasPrefix(home) else { return home }
        let tail = String(cwd.dropFirst(home.count)).lowercased()
        let systemPrefixes = ["/library/", "/.cache/", "/.local/", "/onedrive/", "/applications/"]
        if systemPrefixes.contains(where: { tail.hasPrefix($0) }) { return home }
        return cwd
    }

    func runShell(
        _ exe: String, _ args: [String], cwd: String? = nil, env: [String: String]? = nil,
        timeout: TimeInterval
    ) async -> Shell.Result {
        let childEnv = env ?? SsgPath.env()
        return await Task.detached(priority: .userInitiated) {
            Shell.runSsg(exe, args, cwd: cwd, env: childEnv, timeout: timeout)
        }.value
    }
}

private enum HubLimit {
    static let id = 128
    static let title = 256
    static let author = 128
    static let technology = 64
    static let technologies = 64
    static let categoryID = 128
    static let categories = 128
    static let rulesets = 500
    static let maxCount = 9_007_199_254_740_991
}

private func hubRulesetsReply(stdout: String) -> [String: Any] {
    guard let parsed = JSON.parse(stdout) else {
        return ["ok": false, "error": "Failed to parse hub search JSON"]
    }
    let items = (parsed as? [Any]) ?? []
    var rulesets: [[String: Any]] = []
    for item in items {
        if rulesets.count == HubLimit.rulesets { break }
        if let entry = hubRuleset(item) { rulesets.append(entry) }
    }
    return ["ok": true, "rulesets": rulesets]
}

private func hubRuleset(_ item: Any) -> [String: Any]? {
    guard let o = item as? [String: Any],
        let id = o["id"] as? String, id.unicodeScalars.count <= HubLimit.id
    else { return nil }
    var entry: [String: Any] = [
        "id": id,
        "title": cutScalars((o["title"] as? String) ?? id, HubLimit.title),
        "author": cutScalars((o["author"] as? String) ?? "unknown", HubLimit.author),
        "technologies": hubTechnologies(o["technologies"]),
        "ruleCount": integerLiteralCount(o["rule_count"]) ?? 0,
        "downloadCount": integerLiteralCount(o["download_count"]) ?? 0,
    ]
    if let categories = o["categories"] as? [Any] {
        entry["categories"] = hubCategories(categories)
    }
    return entry
}

private func hubTechnologies(_ any: Any?) -> [String] {
    let elements = (any as? [Any]) ?? []
    let strings = elements.compactMap { $0 as? String }
    return strings.prefix(HubLimit.technologies).map { cutScalars($0, HubLimit.technology) }
}

private func hubCategories(_ raw: [Any]) -> [[String: Any]] {
    var out: [[String: Any]] = []
    for item in raw {
        if out.count == HubLimit.categories { break }
        guard let o = item as? [String: Any],
            let id = o["id"] as? String, id.unicodeScalars.count <= HubLimit.categoryID,
            let count = integerLiteralCount(o["count"])
        else { continue }
        out.append(["id": id, "count": count])
    }
    return out
}

private func integerLiteralCount(_ any: Any?) -> Int? {
    guard let n = any as? NSNumber, CFGetTypeID(n) != CFBooleanGetTypeID() else { return nil }
    guard !CFNumberIsFloatType(n as CFNumber) else { return nil }
    let value = n.int64Value
    guard value >= 0, value <= Int64(HubLimit.maxCount) else { return nil }
    return Int(value)
}

private func cutScalars(_ text: String, _ limit: Int) -> String {
    let scalars = text.unicodeScalars
    guard scalars.count > limit else { return text }
    var out = ""
    out.unicodeScalars.append(contentsOf: scalars.prefix(limit))
    return out
}

extension Notification.Name {
    static let ssgCloseWizard = Notification.Name("ssg.closeWizard")
}
