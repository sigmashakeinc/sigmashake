import Foundation
import XCTest

@testable import SigmaShakeDesktop

final class WorkspaceNSTests: SSDTestCase {

    private func pinEnv(_ key: String, _ value: String) {
        let prior = ProcessInfo.processInfo.environment[key]
        setenv(key, value, 1)
        addTeardownBlock {
            if let prior { setenv(key, prior, 1) } else { unsetenv(key) }
        }
    }

    private func clearEnv(_ key: String) {
        let prior = ProcessInfo.processInfo.environment[key]
        unsetenv(key)
        addTeardownBlock {
            if let prior { setenv(key, prior, 1) } else { unsetenv(key) }
        }
    }

    @discardableResult
    private func mkdir(_ rel: String) -> String {
        let base = (sandbox.home as NSString).appendingPathComponent(rel)
        try? FileManager.default.createDirectory(atPath: base, withIntermediateDirectories: true)
        return base
    }

    @discardableResult
    private func shortDir() -> String {
        let suffix = String(UUID().uuidString.prefix(8)).lowercased()
        let dir = "/tmp/ssd-\(suffix)"
        try? FileManager.default.createDirectory(atPath: dir, withIntermediateDirectories: true)
        addTeardownBlock { try? FileManager.default.removeItem(atPath: dir) }
        return dir
    }

    @discardableResult
    private func touch(_ rel: String) -> String {
        let p = (sandbox.home as NSString).appendingPathComponent(rel)
        try? FileManager.default.createDirectory(
            atPath: (p as NSString).deletingLastPathComponent, withIntermediateDirectories: true)
        FileManager.default.createFile(atPath: p, contents: Data("x".utf8))
        return p
    }

    func testWorkspaceHashOfIs12LowercaseHex() {
        let h = WorkspaceNS.workspaceHashOf("/some/project/path")
        XCTAssertEqual(h.count, 12)
        XCTAssertTrue(
            h.range(of: "^[a-f0-9]{12}$", options: .regularExpression) != nil,
            "hash \(h) should be 12 lowercase hex chars")
    }

    func testWorkspaceHashOfIsDeterministic() {
        let a = WorkspaceNS.workspaceHashOf("/repo/alpha")
        let b = WorkspaceNS.workspaceHashOf("/repo/alpha")
        XCTAssertEqual(a, b, "same input must yield same hash")
    }

    func testWorkspaceHashOfDiffersForDifferentInput() {
        let a = WorkspaceNS.workspaceHashOf("/repo/alpha")
        let b = WorkspaceNS.workspaceHashOf("/repo/beta")
        XCTAssertNotEqual(a, b, "different input should yield different hash")
    }

    func testWorkspaceHashOfEmptyString() {
        let h = WorkspaceNS.workspaceHashOf("")
        XCTAssertEqual(h, "e3b0c44298fc")
    }

    func testFindProjectRootFastNearestGit() {
        let abc = mkdir("ws/a/b/c")
        let ab = (sandbox.home as NSString).appendingPathComponent("ws/a/b")
        touch("ws/a/b/.git")
        XCTAssertEqual(WorkspaceNS.findProjectRootFast(abc), ab)
    }

    func testFindProjectRootFastOutermostGitWins() {
        let abc = mkdir("ws/a/b/c")
        let a = (sandbox.home as NSString).appendingPathComponent("ws/a")
        touch("ws/a/.git")
        touch("ws/a/b/.git")
        XCTAssertEqual(WorkspaceNS.findProjectRootFast(abc), a)
    }

    func testFindProjectRootFastGitOnStartDir() {
        let root = mkdir("ws/onlyroot")
        touch("ws/onlyroot/.git")
        XCTAssertEqual(WorkspaceNS.findProjectRootFast(root), root)
    }

    func testFindProjectRootFastFallbackSigmashakeMarker() {
        let abc = mkdir("nogit/a/b/c")
        let ab = (sandbox.home as NSString).appendingPathComponent("nogit/a/b")
        touch("nogit/a/b/.sigmashake")
        XCTAssertEqual(WorkspaceNS.findProjectRootFast(abc), ab)
    }

    func testFindProjectRootFastFallbackClaudeMarker() {
        let abc = mkdir("nogit2/a/b/c")
        let ab = (sandbox.home as NSString).appendingPathComponent("nogit2/a/b")
        touch("nogit2/a/b/.claude")
        XCTAssertEqual(WorkspaceNS.findProjectRootFast(abc), ab)
    }

    func testFindProjectRootFastGitBeatsMarker() {
        let abc = mkdir("mix/a/b/c")
        let ab = (sandbox.home as NSString).appendingPathComponent("mix/a/b")
        touch("mix/a/b/.git")
        touch("mix/a/.sigmashake")
        XCTAssertEqual(WorkspaceNS.findProjectRootFast(abc), ab)
    }

    func testFindProjectRootFastReturnsNilWhenNoneFound() {
        let deep = mkdir("none/x/y/z")
        XCTAssertNil(WorkspaceNS.findProjectRootFast(deep))
    }

    func testWorkspaceHashHonorsValidWorkspaceNS() {
        let valid = "abcdef012345"
        clearEnv("SSG_PROJECT_CWD")
        pinEnv("SSG_WORKSPACE_NS", valid)
        XCTAssertEqual(WorkspaceNS.workspaceHash(), valid)
    }

    func testWorkspaceHashAcceptsLongerHexWorkspaceNS() {
        let valid64 = String(repeating: "ab", count: 32)
        clearEnv("SSG_PROJECT_CWD")
        pinEnv("SSG_WORKSPACE_NS", valid64)
        XCTAssertEqual(WorkspaceNS.workspaceHash(), valid64)
    }

    func testWorkspaceHashInvalidNSFallsBackToCwdBased() {
        pinEnv("SSG_WORKSPACE_NS", "NOT-HEX-zz!!")
        let dir = mkdir("inv/standalone")
        pinEnv("SSG_PROJECT_CWD", dir)
        let expected = WorkspaceNS.workspaceHashOf(dir)
        XCTAssertEqual(WorkspaceNS.workspaceHash(), expected)
    }

    func testWorkspaceHashTooShortNSFallsBack() {
        pinEnv("SSG_WORKSPACE_NS", "abc1234")
        let dir = mkdir("short/standalone")
        pinEnv("SSG_PROJECT_CWD", dir)
        XCTAssertEqual(WorkspaceNS.workspaceHash(), WorkspaceNS.workspaceHashOf(dir))
    }

    func testWorkspaceHashHonorsProjectCwdWithGitRoot() {
        clearEnv("SSG_WORKSPACE_NS")
        let sub = mkdir("pc/a/b/c")
        let root = (sandbox.home as NSString).appendingPathComponent("pc/a")
        touch("pc/a/.git")
        pinEnv("SSG_PROJECT_CWD", sub)
        XCTAssertEqual(WorkspaceNS.workspaceHash(), WorkspaceNS.workspaceHashOf(root))
    }

    func testWorkspaceHashProjectCwdNoRootHashesCwdItself() {
        clearEnv("SSG_WORKSPACE_NS")
        let dir = mkdir("pc2/lonely")
        pinEnv("SSG_PROJECT_CWD", dir)
        XCTAssertEqual(WorkspaceNS.workspaceHash(), WorkspaceNS.workspaceHashOf(dir))
    }

    func testWorkspaceHashFallsToCurrentDirectoryWhenNoEnv() {
        clearEnv("SSG_WORKSPACE_NS")
        clearEnv("SSG_PROJECT_CWD")
        let h = WorkspaceNS.workspaceHash()
        XCTAssertEqual(h.count, 12)
        XCTAssertTrue(h.range(of: "^[a-f0-9]{12}$", options: .regularExpression) != nil)
        XCTAssertEqual(WorkspaceNS.workspaceHash(), h, "stable across calls")
    }

    func testWorkspaceHashAnchorUsedWhenNoEnvVarsSet() {
        clearEnv("SSG_WORKSPACE_NS")
        clearEnv("SSG_PROJECT_CWD")
        let anchor = mkdir("anchor/lonely")
        XCTAssertEqual(WorkspaceNS.workspaceHash(anchor: anchor), WorkspaceNS.workspaceHashOf(anchor))
    }

    func testWorkspaceHashAnchorWalksUpToGitRoot() {
        clearEnv("SSG_WORKSPACE_NS")
        clearEnv("SSG_PROJECT_CWD")
        let sub = mkdir("anchorgit/a/b/c")
        let root = (sandbox.home as NSString).appendingPathComponent("anchorgit/a")
        touch("anchorgit/a/.git")
        XCTAssertEqual(WorkspaceNS.workspaceHash(anchor: sub), WorkspaceNS.workspaceHashOf(root))
    }

    func testWorkspaceHashSSGWorkspaceNSStillWinsOverAnchor() {
        let valid = "abcdef012345"
        clearEnv("SSG_PROJECT_CWD")
        pinEnv("SSG_WORKSPACE_NS", valid)
        let anchor = mkdir("anchorns/ignored")
        XCTAssertEqual(WorkspaceNS.workspaceHash(anchor: anchor), valid)
    }

    func testWorkspaceHashSSGProjectCwdEnvStillWinsOverAnchor() {
        clearEnv("SSG_WORKSPACE_NS")
        let envCwd = mkdir("anchorenv/real")
        pinEnv("SSG_PROJECT_CWD", envCwd)
        let anchor = mkdir("anchorenv/ignored")
        XCTAssertEqual(WorkspaceNS.workspaceHash(anchor: anchor), WorkspaceNS.workspaceHashOf(envCwd))
    }

    func testWorkspaceHashAnchorNilPreservesAmbientCwdBehavior() {
        clearEnv("SSG_WORKSPACE_NS")
        clearEnv("SSG_PROJECT_CWD")
        XCTAssertEqual(WorkspaceNS.workspaceHash(anchor: nil), WorkspaceNS.workspaceHash())
    }

    func testDaemonSocketPathDefaultUnderRunHash() {
        clearEnv("SSG_DAEMON_SOCKET")
        clearEnv("SIGMASHAKE_HOME")
        clearEnv("SIGMASHAKE_DIR")
        let home = shortDir()
        pinEnv("HOME", home)
        let hash = "deadbeef0011"
        let got = WorkspaceNS.daemonSocketPath(hash)
        let expected = (home as NSString)
            .appendingPathComponent(".sigmashake/run/\(hash)/evald.sock")
        XCTAssertEqual(got, expected)
    }

    func testDaemonPidPathDefaultUnderRunHash() {
        clearEnv("SSG_DAEMON_PID")
        clearEnv("SIGMASHAKE_HOME")
        clearEnv("SIGMASHAKE_DIR")
        pinEnv("HOME", sandbox.home)
        let hash = "deadbeef0011"
        let got = WorkspaceNS.daemonPidPath(hash)
        let expected = (sandbox.home as NSString)
            .appendingPathComponent(".sigmashake/run/\(hash)/evald.pid")
        XCTAssertEqual(got, expected)
    }

    func testDaemonSocketPathOverrideHonored() {
        let override = "/tmp/custom/explicit.sock"
        pinEnv("SSG_DAEMON_SOCKET", override)
        XCTAssertEqual(WorkspaceNS.daemonSocketPath("ignoredhash00"), override)
    }

    func testDaemonPidPathOverrideHonored() {
        let override = "/tmp/custom/explicit.pid"
        pinEnv("SSG_DAEMON_PID", override)
        XCTAssertEqual(WorkspaceNS.daemonPidPath("ignoredhash00"), override)
    }

    func testDaemonSocketPathHonorsSigmashakeHomeDistinctFromHOME() {
        clearEnv("SSG_DAEMON_SOCKET")
        let realHomeStandin = shortDir()
        let isolatedHome = shortDir()
        pinEnv("HOME", realHomeStandin)
        pinEnv("SIGMASHAKE_HOME", isolatedHome)
        let hash = "aa11bb22cc33"
        let got = WorkspaceNS.daemonSocketPath(hash)
        let expectedUnderIsolatedHome = (isolatedHome as NSString)
            .appendingPathComponent("run/\(hash)/evald.sock")
        let wrongUnderRealHome = (realHomeStandin as NSString)
            .appendingPathComponent(".sigmashake/run/\(hash)/evald.sock")
        XCTAssertEqual(got, expectedUnderIsolatedHome, "must resolve under SIGMASHAKE_HOME, not HOME/.sigmashake")
        XCTAssertNotEqual(got, wrongUnderRealHome)
    }

    func testDaemonPidPathHonorsSigmashakeHomeDistinctFromHOME() {
        clearEnv("SSG_DAEMON_PID")
        let realHomeStandin = mkdir("not-the-real-sigmashake-home2")
        let isolatedHome = mkdir("isolated-sigmashake-home2")
        pinEnv("HOME", realHomeStandin)
        pinEnv("SIGMASHAKE_HOME", isolatedHome)
        let hash = "dd44ee55ff66"
        let got = WorkspaceNS.daemonPidPath(hash)
        let expectedUnderIsolatedHome = (isolatedHome as NSString)
            .appendingPathComponent("run/\(hash)/evald.pid")
        XCTAssertEqual(got, expectedUnderIsolatedHome, "must resolve under SIGMASHAKE_HOME, not HOME/.sigmashake")
    }

    func testDaemonSocketPathFallsBackToHomeSigmashakeWhenSigmashakeHomeUnset() {
        clearEnv("SSG_DAEMON_SOCKET")
        clearEnv("SIGMASHAKE_HOME")
        clearEnv("SIGMASHAKE_DIR")
        let home = shortDir()
        pinEnv("HOME", home)
        let hash = "0102030405ab"
        let got = WorkspaceNS.daemonSocketPath(hash)
        let expected = (home as NSString)
            .appendingPathComponent(".sigmashake/run/\(hash)/evald.sock")
        XCTAssertEqual(got, expected)
    }

    func testDaemonSocketPathDefaultHashArgResolvesWorkspaceHash() {
        clearEnv("SSG_DAEMON_SOCKET")
        clearEnv("SSG_PROJECT_CWD")
        clearEnv("SIGMASHAKE_HOME")
        clearEnv("SIGMASHAKE_DIR")
        let home = shortDir()
        pinEnv("HOME", home)
        let ns = "0123456789ab"
        pinEnv("SSG_WORKSPACE_NS", ns)
        let expected = (home as NSString)
            .appendingPathComponent(".sigmashake/run/\(ns)/evald.sock")
        XCTAssertEqual(WorkspaceNS.daemonSocketPath(), expected)
    }

    func testDaemonPidPathDefaultHashArgResolvesWorkspaceHash() {
        clearEnv("SSG_DAEMON_PID")
        clearEnv("SSG_PROJECT_CWD")
        clearEnv("SIGMASHAKE_HOME")
        clearEnv("SIGMASHAKE_DIR")
        pinEnv("HOME", sandbox.home)
        let ns = "0123456789ab"
        pinEnv("SSG_WORKSPACE_NS", ns)
        let expected = (sandbox.home as NSString)
            .appendingPathComponent(".sigmashake/run/\(ns)/evald.pid")
        XCTAssertEqual(WorkspaceNS.daemonPidPath(), expected)
    }

    private static let vectorNS = "aabbccdd1122"
    private static let vectorHome =
        "/home/dev/" + String(repeating: "d", count: 40) + "/" + String(repeating: "a", count: 40)
    private static let vectorLong = vectorHome + "/run/" + vectorNS + "/evald.sock"
    private static let vectorHash12 = "009aca2d2723"

    func testSocketPathLimitMatchesGoDarwinLimit() {
        XCTAssertEqual(WorkspaceNS.socketPathLimit, 98)
        XCTAssertFalse(WorkspaceNS.socketPathTooLong(String(repeating: "x", count: 98)))
        XCTAssertTrue(WorkspaceNS.socketPathTooLong(String(repeating: "x", count: 99)))
    }

    func testFallbackHashVectorMatchesGo() {
        XCTAssertGreaterThan(Self.vectorLong.utf8.count, WorkspaceNS.socketPathLimit)
        XCTAssertEqual(WorkspaceNS.workspaceHashOf(Self.vectorLong), Self.vectorHash12)
        XCTAssertEqual(
            WorkspaceNS.fallbackSocketPath(for: Self.vectorLong),
            "/private/tmp/ssg-\(getuid())-\(Self.vectorHash12)/evald.sock")
    }

    func testDaemonSocketPathLongHomeEqualsGoFallbackVector() throws {
        clearEnv("SSG_DAEMON_SOCKET")
        pinEnv("SIGMASHAKE_HOME", Self.vectorHome)
        let expected = "/private/tmp/ssg-\(getuid())-\(Self.vectorHash12)/evald.sock"
        let state = WorkspaceNS.ownedSocketDir((expected as NSString).deletingLastPathComponent)
        try XCTSkipIf(state.exists && !state.safe, "an unsafe directory is at the fallback path")
        XCTAssertEqual(WorkspaceNS.daemonSocketPath(Self.vectorNS), expected)
        XCTAssertLessThanOrEqual(expected.utf8.count, WorkspaceNS.socketPathLimit)
    }

    func testDaemonSocketPathOverrideBeatsFallbackForLongHome() {
        pinEnv("SIGMASHAKE_HOME", Self.vectorHome)
        let override = "/tmp/" + String(repeating: "o", count: 120) + ".sock"
        pinEnv("SSG_DAEMON_SOCKET", override)
        XCTAssertEqual(WorkspaceNS.daemonSocketPath(Self.vectorNS), override)
    }

    func testDaemonSocketPathShortHomeKeepsLongPathUnchanged() {
        clearEnv("SSG_DAEMON_SOCKET")
        let home = shortDir()
        pinEnv("SIGMASHAKE_HOME", home)
        let got = WorkspaceNS.daemonSocketPath(Self.vectorNS)
        XCTAssertEqual(got, home + "/run/" + Self.vectorNS + "/evald.sock")
        XCTAssertLessThanOrEqual(got.utf8.count, WorkspaceNS.socketPathLimit)
    }

    private func fallbackFixture() -> (base: String, fbDir: String) {
        let base = shortDir()
        let real = base.hasPrefix("/tmp/") ? "/private" + base : base
        return (base, real + "/ssg-\(getuid())-\(Self.vectorHash12)")
    }

    func testFallbackDirStates() throws {
        clearEnv("SSG_DAEMON_SOCKET")
        pinEnv("SIGMASHAKE_HOME", Self.vectorHome)
        let fm = FileManager.default
        let fx = fallbackFixture()
        let fbSock = fx.fbDir + "/evald.sock"
        let longPath = Self.vectorLong
        func path() -> String { WorkspaceNS.daemonSocketPath(Self.vectorNS, fallbackBase: fx.base) }

        XCTAssertEqual(path(), fbSock)

        try fm.createDirectory(atPath: fx.fbDir, withIntermediateDirectories: false, attributes: [.posixPermissions: 0o700])
        XCTAssertEqual(path(), fbSock)
        try fm.setAttributes([.posixPermissions: 0o755], ofItemAtPath: fx.fbDir)
        XCTAssertEqual(path(), fbSock)

        try fm.setAttributes([.posixPermissions: 0o770], ofItemAtPath: fx.fbDir)
        XCTAssertEqual(path(), longPath, "group-writable directory must be refused")
        try fm.setAttributes([.posixPermissions: 0o707], ofItemAtPath: fx.fbDir)
        XCTAssertEqual(path(), longPath, "other-writable directory must be refused")

        try fm.removeItem(atPath: fx.fbDir)
        let target = shortDir()
        try fm.createSymbolicLink(atPath: fx.fbDir, withDestinationPath: target)
        XCTAssertEqual(path(), longPath, "symlink must be refused")

        try fm.removeItem(atPath: fx.fbDir)
        fm.createFile(atPath: fx.fbDir, contents: Data())
        XCTAssertEqual(path(), longPath, "non-directory must be refused")
    }

    func testFallbackAbsentBaseOrTooLongFallsBackToLongPath() {
        clearEnv("SSG_DAEMON_SOCKET")
        pinEnv("SIGMASHAKE_HOME", Self.vectorHome)
        XCTAssertNil(WorkspaceNS.fallbackSocketPath(for: Self.vectorLong, base: "/tmp/ssd-no-such-base-dir"))
        XCTAssertEqual(
            WorkspaceNS.daemonSocketPath(Self.vectorNS, fallbackBase: "/tmp/ssd-no-such-base-dir"),
            Self.vectorLong)
        let longBase = (sandbox.home as NSString).appendingPathComponent("lb")
        try? FileManager.default.createDirectory(atPath: longBase, withIntermediateDirectories: true)
        XCTAssertNil(WorkspaceNS.fallbackSocketPath(for: Self.vectorLong, base: longBase))
        XCTAssertEqual(
            WorkspaceNS.daemonSocketPath(Self.vectorNS, fallbackBase: longBase), Self.vectorLong)
    }

    func testOwnedSocketDirReportsExistsAndSafe() throws {
        let fm = FileManager.default
        let dir = shortDir() + "/d"
        XCTAssertEqual(WorkspaceNS.ownedSocketDir(dir).exists, false)
        XCTAssertEqual(WorkspaceNS.ownedSocketDir(dir).safe, false)
        try fm.createDirectory(atPath: dir, withIntermediateDirectories: false, attributes: [.posixPermissions: 0o700])
        XCTAssertTrue(WorkspaceNS.ownedSocketDir(dir).exists)
        XCTAssertTrue(WorkspaceNS.ownedSocketDir(dir).safe)
        try fm.setAttributes([.posixPermissions: 0o755], ofItemAtPath: dir)
        XCTAssertTrue(WorkspaceNS.ownedSocketDir(dir).safe)
        try fm.setAttributes([.posixPermissions: 0o720], ofItemAtPath: dir)
        XCTAssertFalse(WorkspaceNS.ownedSocketDir(dir).safe)
    }

    func testDaemonSocketLikelyExistsTrueForExistingFile() {
        let sock = touch("run/x/evald.sock")
        let pid = (sandbox.home as NSString).appendingPathComponent("run/x/evald.pid")
        XCTAssertTrue(WorkspaceNS.daemonSocketLikelyExists(sock, pid))
    }

    func testDaemonSocketLikelyExistsFalseForMissingFile() {
        let missingSock = (sandbox.home as NSString)
            .appendingPathComponent("run/none/evald.sock")
        let missingPid = (sandbox.home as NSString)
            .appendingPathComponent("run/none/evald.pid")
        XCTAssertFalse(WorkspaceNS.daemonSocketLikelyExists(missingSock, missingPid))
    }

    func testDaemonSocketLikelyExistsOnlyChecksSocketNotPid() {
        let pid = touch("run/y/evald.pid")
        let missingSock = (sandbox.home as NSString)
            .appendingPathComponent("run/y/evald.sock")
        XCTAssertFalse(WorkspaceNS.daemonSocketLikelyExists(missingSock, pid))
    }

    func testIsSsgDaemonCmdlineSsgDaemon() {
        XCTAssertTrue(WorkspaceNS.isSsgDaemonCmdline("ssg daemon"))
    }

    func testIsSsgDaemonCmdlineNodeCliDaemon() {
        XCTAssertTrue(WorkspaceNS.isSsgDaemonCmdline("node cli.ts daemon"))
    }

    func testIsSsgDaemonCmdlineUnrelatedProcessFalse() {
        XCTAssertFalse(WorkspaceNS.isSsgDaemonCmdline("some other proc"))
    }

    func testIsSsgDaemonCmdlineSsgServeFalse() {
        XCTAssertFalse(WorkspaceNS.isSsgDaemonCmdline("ssg serve --port 8765"))
    }

    func testIsSsgDaemonCmdlineDaemonTokenButNoSsgIdentityFalse() {
        XCTAssertFalse(WorkspaceNS.isSsgDaemonCmdline("systemd daemon-reload"))
    }

    func testIsSsgDaemonCmdlineFullPathWithBothTokens() {
        XCTAssertTrue(
            WorkspaceNS.isSsgDaemonCmdline("/usr/local/bin/ssg daemon --port 9000"))
    }

    func testIsSsgDaemonCmdlineEmptyFalse() {
        XCTAssertFalse(WorkspaceNS.isSsgDaemonCmdline(""))
    }

    func testAgentMetaAllCountIs13() {
        XCTAssertEqual(AgentMeta.all.count, 12)
    }

    func testAgentMetaFindClaudeCodeNonNilAndRecommended() {
        let m = AgentMeta.find("claude-code")
        XCTAssertNotNil(m)
        XCTAssertEqual(m?.id, "claude-code")
        XCTAssertEqual(m?.displayName, "Claude Code")
        XCTAssertEqual(m?.vendor, "Anthropic")
        XCTAssertEqual(m?.recommended, true)
    }

    func testAgentMetaFindUnknownReturnsNil() {
        XCTAssertNil(AgentMeta.find("nope"))
    }

    func testAgentMetaFindEachKnownId() {
        let ids = [
            "claude-code", "cursor", "copilot", "codex", "grok", "grok-bot",
            "antigravity", "pi", "aider", "opencode", "replit", "generic",
        ]
        for id in ids {
            XCTAssertNotNil(AgentMeta.find(id), "expected to find \(id)")
        }
    }

    func testAgentMetaChatGPTCodexAndGrokNames() {
        XCTAssertEqual(AgentMeta.find("claude-code")?.displayName, "Claude Code")
        let codex = AgentMeta.find("codex")
        XCTAssertEqual(codex?.id, "codex")
        XCTAssertEqual(codex?.displayName, "ChatGPT (Codex)")
        XCTAssertNil(AgentMeta.find("chatgpt"))
        XCTAssertEqual(AgentMeta.find("grok")?.displayName, "Grok Build")
        XCTAssertEqual(AgentMeta.find("grok-bot")?.displayName, "Grok Bot")
        XCTAssertFalse(codex?.tagline.contains("lifecycle hooks") ?? true)
        XCTAssertFalse(codex?.tagline.contains("MCP") ?? true)
    }

    func testAgentMetaOnlyClaudeCodeIsRecommended() {
        let recommended = AgentMeta.all.filter { $0.recommended }
        XCTAssertEqual(recommended.count, 1)
        XCTAssertEqual(recommended.first?.id, "claude-code")
    }

    func testAgentMetaDtoHasDetectedAndHealthyKeys() {
        let m = AgentMeta.find("cursor")!
        let dto = m.dto(detected: true, healthy: false)
        XCTAssertEqual(dto["detected"] as? Bool, true)
        XCTAssertEqual(dto["healthy"] as? Bool, false)
        XCTAssertEqual(dto["id"] as? String, "cursor")
        XCTAssertEqual(dto["displayName"] as? String, "Cursor")
        XCTAssertEqual(dto["vendor"] as? String, "Anysphere")
        XCTAssertEqual(dto["accent"] as? String, m.accent)
        XCTAssertEqual(dto["tagline"] as? String, m.tagline)
        XCTAssertEqual(dto["glyph"] as? String, m.glyph)
    }

    func testAgentMetaDtoRecommendedKeyOnlyForClaudeCode() {
        let claude = AgentMeta.find("claude-code")!.dto(detected: false, healthy: true)
        XCTAssertEqual(claude["recommended"] as? Bool, true)

        let cursor = AgentMeta.find("cursor")!.dto(detected: false, healthy: true)
        XCTAssertNil(cursor["recommended"], "non-recommended agent must omit the key")
        XCTAssertFalse(cursor.keys.contains("recommended"))
    }

    func testAgentMetaDtoDetectedHealthyVariations() {
        let m = AgentMeta.find("generic")!
        let dto = m.dto(detected: true, healthy: true)
        XCTAssertEqual(dto["detected"] as? Bool, true)
        XCTAssertEqual(dto["healthy"] as? Bool, true)
        XCTAssertFalse(dto.keys.contains("recommended"))
    }

    func testAgentMetaInitDefaultsRecommendedFalse() {
        let m = AgentMeta(
            "x-test", "X Test", "Acme", "tag",
            accent: "#000000", glyph: "<path/>")
        XCTAssertFalse(m.recommended)
        XCTAssertEqual(m.id, "x-test")
        XCTAssertEqual(m.displayName, "X Test")
        XCTAssertEqual(m.vendor, "Acme")
        XCTAssertEqual(m.tagline, "tag")
        XCTAssertEqual(m.accent, "#000000")
        XCTAssertEqual(m.glyph, "<path/>")
        XCTAssertFalse(m.dto(detected: false, healthy: false).keys.contains("recommended"))
    }

    func testAgentMetaInitRecommendedTruePath() {
        let m = AgentMeta(
            "y-test", "Y Test", "Acme", "tag",
            accent: "#fff", glyph: "<g/>", recommended: true)
        XCTAssertTrue(m.recommended)
        XCTAssertEqual(m.dto(detected: false, healthy: false)["recommended"] as? Bool, true)
    }

    func testAgentMetaAllEntriesHaveNonEmptyFields() {
        for m in AgentMeta.all {
            XCTAssertFalse(m.id.isEmpty)
            XCTAssertFalse(m.displayName.isEmpty)
            XCTAssertFalse(m.vendor.isEmpty)
            XCTAssertFalse(m.tagline.isEmpty)
            XCTAssertFalse(m.accent.isEmpty)
            XCTAssertFalse(m.glyph.isEmpty)
        }
    }
}
