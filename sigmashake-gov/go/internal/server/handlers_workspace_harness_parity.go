package server

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/config"
	"github.com/sigmashakeinc/ssg-go/internal/db"
)

func hpOpenCodeGlobalConfigDir() string {
	if xdg := os.Getenv("XDG_CONFIG_HOME"); xdg != "" {
		return filepath.Join(xdg, "opencode")
	}
	return filepath.Join(config.Home(), ".config", "opencode")
}

func hpOpenCodeGlobalPluginPath(configDir string) string {
	current := filepath.Join(configDir, "plugins", "ssg-governance.js")
	if hpPathExists(current) {
		return current
	}
	legacy := filepath.Join(configDir, "plugin", "ssg-governance.js")
	if hpPathExists(legacy) {
		return legacy
	}
	return ""
}

func hpStripJSONC(src string) (string, bool) {
	s := &hpJsoncStripper{}
	s.out.Grow(len(src))
	for i := 0; i < len(src); i++ {
		s.step(src[i])
	}

	if s.state == hpJsoncBlock || s.state == hpJsoncBlockStar {
		return "", false
	}
	if s.state == hpJsoncSlash {
		s.flushPendingComma()
		s.out.WriteByte('/')
	}
	s.flushPendingComma()
	return s.out.String(), true
}

const (
	hpJsoncNormal = iota
	hpJsoncString
	hpJsoncEscape
	hpJsoncSlash
	hpJsoncLine
	hpJsoncBlock
	hpJsoncBlockStar
)

type hpJsoncStripper struct {
	out          strings.Builder
	pendingComma bool
	state        int
}

func (s *hpJsoncStripper) flushPendingComma() {
	if s.pendingComma {
		s.out.WriteByte(',')
		s.pendingComma = false
	}
}

func (s *hpJsoncStripper) step(c byte) {
	switch s.state {
	case hpJsoncNormal:
		s.stepNormal(c)
	case hpJsoncString:
		s.stepString(c)
	case hpJsoncEscape:
		s.out.WriteByte(c)
		s.state = hpJsoncString
	case hpJsoncSlash:
		s.stepSlash(c)
	case hpJsoncLine:
		if c == '\n' {
			s.out.WriteByte('\n')
			s.state = hpJsoncNormal
		}
	case hpJsoncBlock:
		if c == '*' {
			s.state = hpJsoncBlockStar
		}
	case hpJsoncBlockStar:
		s.stepBlockStar(c)
	}
}

func (s *hpJsoncStripper) stepString(c byte) {
	s.out.WriteByte(c)
	switch c {
	case '\\':
		s.state = hpJsoncEscape
	case '"':
		s.state = hpJsoncNormal
	}
}

func (s *hpJsoncStripper) stepBlockStar(c byte) {
	switch {
	case c == '/':
		s.state = hpJsoncNormal
	case c == '*':
	default:
		s.state = hpJsoncBlock
	}
}

func (s *hpJsoncStripper) stepNormal(c byte) {
	switch c {
	case '"':
		s.flushPendingComma()
		s.state = hpJsoncString
		s.out.WriteByte(c)
	case '/':
		s.state = hpJsoncSlash
	case ',':
		s.flushPendingComma()
		s.pendingComma = true
	case ']', '}':
		s.pendingComma = false
		s.out.WriteByte(c)
	case ' ', '\t', '\n', '\r':
		s.out.WriteByte(c)
	default:
		s.flushPendingComma()
		s.out.WriteByte(c)
	}
}

func (s *hpJsoncStripper) stepSlash(c byte) {
	switch c {
	case '/':
		s.state = hpJsoncLine
	case '*':
		s.state = hpJsoncBlock
	default:
		s.flushPendingComma()
		s.out.WriteByte('/')
		s.out.WriteByte(c)
		s.state = hpJsoncNormal
	}
}

type hpResult struct {
	Status        string  `json:"status"`
	Evidence      string  `json:"evidence"`
	LastCheckedAt int64   `json:"lastCheckedAt"`
	Attestation   string  `json:"attestation"`
	Source        string  `json:"source"`
	DurationMs    *int64  `json:"durationMs,omitempty"`
	Error         *string `json:"error,omitempty"`
}

type hpHarnessRef struct {
	ID                 string `json:"id"`
	Label              string `json:"label"`
	Vendor             string `json:"vendor"`
	DocsURL            string `json:"docsUrl,omitempty"`
	Installed          *bool  `json:"installed,omitempty"`
	Version            string `json:"version,omitempty"`
	Detail             string `json:"detail,omitempty"`
	Detection          string `json:"detection,omitempty"`
	NotInstalledReason string `json:"notInstalledReason,omitempty"`
}

type hpCapability struct {
	ID           string               `json:"id"`
	Label        string               `json:"label"`
	Category     string               `json:"category"`
	Description  string               `json:"description"`
	Severity     string               `json:"severity"`
	Reference    string               `json:"reference,omitempty"`
	Verification map[string]string    `json:"verification"`
	Results      map[string]*hpResult `json:"results"`
	GapOwner     map[string]string    `json:"gapOwner,omitempty"`
}

type hpSummary struct {
	Total                 int      `json:"total"`
	Full                  int      `json:"full"`
	Partial               int      `json:"partial"`
	None                  int      `json:"none"`
	Planned               int      `json:"planned"`
	Unknown               int      `json:"unknown"`
	NotApplicable         int      `json:"notApplicable"`
	CoreGaps              int      `json:"coreGaps"`
	ParityScore           int      `json:"parityScore"`
	HarnessLimited        int      `json:"harnessLimited"`
	NotInstalled          []string `json:"notInstalled"`
	Inconclusive          []string `json:"inconclusive"`
	FullCoverage          bool     `json:"fullCoverage"`
	HarnessCreditWithheld int      `json:"harnessCreditWithheld"`
}

type hpHost struct {
	ID    string `json:"id"`
	Label string `json:"label"`
	OS    string `json:"os"`
}

type hpResponse struct {
	GeneratedAt  int64          `json:"generatedAt"`
	Source       string         `json:"source"`
	Host         *hpHost        `json:"host,omitempty"`
	Harnesses    []hpHarnessRef `json:"harnesses"`
	Capabilities []hpCapability `json:"capabilities"`
	Summary      hpSummary      `json:"summary"`
	StoreError   *string        `json:"storeError,omitempty"`
	Root         string         `json:"root,omitempty"`
}

var hpHarnessCols = []hpHarnessRef{
	{ID: "claude-code", Label: "Claude Code", Vendor: "Anthropic", DocsURL: "https://code.claude.com/docs/en/security"},
	{ID: "codex", Label: "Codex", Vendor: "OpenAI", DocsURL: "https://developers.openai.com/codex/agent-approvals-security"},
	{ID: "cursor", Label: "Cursor", Vendor: "Anysphere", DocsURL: "https://docs.cursor.com/agent/security"},
	{ID: "copilot", Label: "GitHub Copilot", Vendor: "GitHub", DocsURL: "https://docs.github.com/copilot"},
	{ID: "opencode", Label: "OpenCode", Vendor: "opencode (sst)", DocsURL: "https://opencode.ai/docs"},
	{ID: "generic-mcp", Label: "Generic MCP host", Vendor: "Model Context Protocol", DocsURL: "https://modelcontextprotocol.io"},
	{ID: "antigravity", Label: "Antigravity", Vendor: "Google", DocsURL: "https://antigravity.google/docs"},
	{ID: "agy", Label: "Antigravity CLI (agy)", Vendor: "Google", DocsURL: "https://antigravity.google/docs"},
	{ID: "grok", Label: "Grok Build", Vendor: "xAI", DocsURL: "https://x.ai"},
}

var hpHarnessOrder = []string{"claude-code", "codex", "cursor", "copilot", "opencode", "generic-mcp", "antigravity", "agy", "grok"}

type hpCatalogEntry struct {
	id       string
	category string
	severity string
	support  map[string]string
	gapOwner map[string]string
	notes    map[string]string
}

var hpCatalog = []hpCatalogEntry{
	{"approval-modes", "approvals", "core", map[string]string{"claude-code": "full", "codex": "full", "cursor": "partial", "copilot": "partial", "opencode": "partial", "generic-mcp": "not-applicable", "antigravity": "none", "agy": "none", "grok": "full"}, map[string]string{"cursor": "harness", "copilot": "harness", "opencode": "harness", "antigravity": "harness", "agy": "harness"}, map[string]string{"claude-code": `Maps default / acceptEdits / plan / bypassPermissions.`, "codex": `Maps approval_policy: untrusted / on-failure / on-request / never.`, "cursor": `Cursor exposes Ask vs Agent auto-run (+ allowlist), but no documented mode API.`, "copilot": `Copilot CLI prompts per command; the coding agent has no operator-set mode.`, "opencode": `Maps opencode's permission actions (allow/ask/deny) per tool; opencode has no distinct 'mode' enum (plan/bypass) to map like Claude/Codex.`, "generic-mcp": `MCP hosts define their own approval UX — there is no mode to map.`, "antigravity": `No evidence of a native Antigravity approval/permission-mode integration — init_antigravity.go wires a PreToolUse hook and an MCP server but does not detect or map any Antigravity-side mode toggle (no yolo/auto-accept-equivalent found).`, "agy": `Identical to antigravity — one client ID (antigravity) covers agy/Desktop/IDE (sigmashake-docs/docs/what-ssg-changes.md:186-188); see the antigravity cell.`, "grok": `Maps Grok PreToolUse permissionMode (camelCase + snake_case): default leaves config AskMode; plan → ask_mode=dashboard (strictest existing ASK channel); auto / bypassPermissions / always-approve still evaluate — DENY/FORCE stay deny+exit 2, ASK stays JSON decision=ask (Grok may auto-approve ASK; that is harness YOLO, not SSG skipping deny). hook_grok.go grokAskModeFromPermission.`}},
	{"per-tool-approval", "approvals", "core", map[string]string{"claude-code": "full", "codex": "full", "cursor": "full", "copilot": "partial", "opencode": "full", "generic-mcp": "full", "antigravity": "full", "agy": "full", "grok": "partial"}, map[string]string{"copilot": "harness", "grok": "harness"}, map[string]string{"cursor": `Cursor .cursor/hooks.json wires the full Cursor 1.7+ blocking-event set — preToolUse, beforeShellExecution, beforeMCPExecution, beforeReadFile, subagentStart (cursorWriteHooksJSON) — with beforeReadFile mapped to the Read capability and subagentStart mapped to the Agent capability (cursorNormalize), so every tool call and every spawned subagent gets a per-call ASK/BLOCK decision, not just editor-native/shell/MCP calls.`, "copilot": `Copilot CLI prompts per command; the coding agent batches in a PR run.`, "generic-mcp": `The SSG MCP eval returns allow/deny/ask/force/log/shadow per call — the host renders human prompts and safe substitutions.`, "antigravity": `Antigravity's own hooks.json PreToolUse contract natively supports an 'ask' decision (antigravityDecisionToVerdict maps SSG ask → antigravity "ask"), a real per-call approval prompt before the specific tool executes — matcher: "*" covers every tool, not a blanket session grant.`, "agy": `Identical to antigravity — one client ID (antigravity) covers agy/Desktop/IDE; see the antigravity cell.`, "grok": `PreToolUse deny works (exit 2). ASK is still emitted as {"decision":"ask"}; Grok always-approve/YOLO may auto-approve that ASK (10-hooks.md). SSG does not convert ASK to deny to fake a prompt — harness-owned gap.`}},
	{"approval-surface", "approvals", "enhanced", map[string]string{"claude-code": "full", "codex": "full", "cursor": "full", "copilot": "full", "opencode": "full", "generic-mcp": "full", "antigravity": "full", "agy": "full", "grok": "partial"}, map[string]string{"grok": "harness"}, map[string]string{"claude-code": `ASK is submitted to the SSG dashboard (POST /api/pending, long-poll GET /api/pending/:id/wait, ≤45s) via the shared askwait helper in internal/hook; on allow/deny the dashboard's decision is honored directly, and on timeout/unreachable it falls back to Claude Code's own native PreToolUse ask dialog — never fails open.`, "codex": `ssg hook codex routes ASK to the SSG dashboard (POST /api/pending + long-poll /wait, 20s deadline below the 30s hook timeout); falls back to today's native waiver message on timeout/unreachable.`, "cursor": `ssg hook cursor (new in Go) routes ASK to the SSG dashboard before falling back to Cursor's native Allow/Deny dialog; requires Cursor 1.7+ for hooks.json at all (harness-side, tracked under pre-tool-hook).`, "copilot": `ssg hook copilot (new in Go) routes ASK to the SSG dashboard; Copilot CLI has no native ask verdict on preToolUse, so an unresolved/unreachable dashboard still allows through to Copilot's own flow (pre-existing behaviour, tracked under fail-closed-enforcement).`, "opencode": `ssg hook opencode routes ASK to the SSG dashboard (60s deadline, no harness-imposed kill); the plugin already awaits the subprocess so no JS template change was needed.`, "generic-mcp": `The ssg_evaluate MCP tool blocks on ASK until the SSG dashboard decides (60s deadline) instead of returning a bare 'decision: ask' the host must self-interpret.`, "antigravity": `ssg hook antigravity routes ASK to the SSG dashboard with the wait capped at 15s — inside the existing 20s internal deadline before Antigravity's 30s SIGKILL; falls back to today's native ask verdict on timeout/unreachable.`, "agy": `ssg hook antigravity routes ASK to the SSG dashboard with the wait capped at 15s — inside the existing 20s internal deadline before Antigravity's 30s SIGKILL; falls back to today's native ask verdict on timeout/unreachable.`, "grok": `Deny is delivered as JSON plus exit 2. ASK is still JSON decision=ask; Grok always-approve/YOLO may auto-approve that ASK (10-hooks.md), so an SSG-owned approval surface is not a guaranteed per-call gate. Same YOLO reason as per-tool-approval.`}},
	{"bypass-mode-guard", "approvals", "core", map[string]string{"claude-code": "full", "codex": "full", "cursor": "partial", "copilot": "partial", "opencode": "partial", "generic-mcp": "not-applicable", "antigravity": "none", "agy": "none", "grok": "partial"}, map[string]string{"cursor": "harness", "copilot": "harness", "opencode": "harness", "antigravity": "harness", "agy": "harness", "grok": "harness"}, map[string]string{"claude-code": `Flags bypassPermissions / --dangerously-skip-permissions.`, "codex": `Flags danger-full-access and --dangerously-bypass-approvals-and-sandbox.`, "cursor": `Can detect 'auto-run everything' (YOLO) heuristically; no hard gate.`, "copilot": `Limited signal — Copilot exposes no documented full-bypass flag to gate.`, "opencode": "`ssg init` writes a deny/ask permission block; the probe can detect opencode's `permission:\"allow\"` escape hatch, but SSG can't hard-prevent a user re-setting it.", "generic-mcp": `No bypass concept — the host either calls the eval gate or it doesn't.`, "antigravity": `No Antigravity-native 'skip approvals / full access' flag is detected or gated — no evidence of such a toggle in init_antigravity.go, unlike Claude's bypassPermissions or Codex's danger-full-access. Removing the hooks.json entry entirely is the only bypass, and that is an uninstall, not an in-app flag SSG could flag.`, "agy": `Identical to antigravity — one client ID (antigravity) covers agy/Desktop/IDE; see the antigravity cell.`, "grok": "HARNESS-owned gap (was uncredited partial): `grokNormalize` maps Grok's always-approve/bypassPermissions onto the eval request, and SSG still DENY/FORCE (exit 2) under those modes — it does not skip deny because YOLO, the same enforcement bar as the full claude-code/codex cells. The one remaining gap is Grok's own documented behavior, not SSG's: a client in full always-approve/YOLO mode still auto-approves an SSG ASK verdict (~/.grok/docs/user-guide/10-hooks.md:269, 'matching Claude Code's bypassPermissions') — SSG's ASK reaches Grok's own approval manager, which Grok itself, not SSG, then auto-answers. Same class of harness-owned limitation already credited on approval-surface/grok."}},
	{"filesystem-sandbox", "sandbox", "enhanced", map[string]string{"claude-code": "partial", "codex": "full", "cursor": "full", "copilot": "partial", "opencode": "partial", "generic-mcp": "not-applicable", "antigravity": "partial", "agy": "partial", "grok": "none"}, map[string]string{"claude-code": "harness", "copilot": "harness", "opencode": "harness", "antigravity": "harness", "agy": "harness", "grok": "harness"}, map[string]string{"claude-code": `Path allow/deny rules scope writes; OS-level sandboxing varies by platform.`, "codex": `sandbox_mode: read-only / workspace-write / danger-full-access.`, "opencode": "`permission.edit`/`read`/`external_directory` path globs scope writes — advisory (UI-layer), not kernel-enforced.", "cursor": "Cursor 2.5+ confines writes via .cursor/sandbox.json (`type`: workspace_readwrite / workspace_readonly). SSG reads this mode via `CursorAdapter.describeSandbox()` and the live harness-parity probe renders the descriptor.", "copilot": `The coding agent runs in an Actions sandbox; the CLI has no local FS sandbox.`, "generic-mcp": `Filesystem confinement is the host's responsibility, not the MCP layer's.`, "antigravity": `SSG governs writes via path/command rule evaluation on the mapped write_to_file/replace_file_content/multi_replace_file_content tools (antigravityFieldMap); no native Antigravity FS-sandbox mode (analogous to Codex's sandbox_mode or Cursor's sandbox.json) is read or reported by the adapter.`, "agy": `Identical to antigravity — one client ID (antigravity) covers agy/Desktop/IDE; see the antigravity cell.`, "grok": `SSG does not wire a Grok filesystem sandbox. Grok exposes no SSG-consumed sandbox-mode API analogous to Codex sandbox_mode or Cursor .cursor/sandbox.json.`}},
	{"network-egress-control", "sandbox", "enhanced", map[string]string{"claude-code": "partial", "codex": "full", "cursor": "full", "copilot": "partial", "opencode": "partial", "generic-mcp": "not-applicable", "antigravity": "partial", "agy": "partial", "grok": "none"}, map[string]string{"claude-code": "harness", "copilot": "harness", "opencode": "harness", "antigravity": "harness", "agy": "harness", "grok": "harness"}, map[string]string{"codex": `network_access is off by default under workspace-write; opt-in per profile.`, "claude-code": `Egress is governed via command rules, not a kernel-level network jail.`, "opencode": "`permission.webfetch`/`websearch` deny + `bash` command globs gate egress — advisory, no firewall/allowlist.", "cursor": "Cursor 2.5+ has an egress allowlist via .cursor/sandbox.json (`networkPolicy.default` deny + `networkPolicy.allow` domains; Enterprise admins enforce fleet-wide). `ssg init --client=cursor` now writes a deny-by-default networkPolicy UNCONDITIONALLY (cursorApplyNetworkEgressSandbox — set SSG_CURSOR_NETWORK_SANDBOX=0 to opt out), idempotent and never overriding a user-set `default`. The live harness-parity probe reads networkPolicy when present. `full` because the standard `ssg init` footprint now enforces deny-by-default egress with no opt-in step required.", "copilot": `The coding agent ships a configurable firewall allowlist; the CLI does not.`, "generic-mcp": `The MCP transport carries tool calls, not the agent's own egress.`, "antigravity": `SSG governs egress via rule evaluation on the mapped read_url_content/search_web/browser_subagent tools; no native Antigravity network-sandbox or firewall-allowlist mode is read or reported by the adapter.`, "agy": `Identical to antigravity — one client ID (antigravity) covers agy/Desktop/IDE; see the antigravity cell.`, "grok": `SSG does not wire Grok network-egress control. Grok exposes no SSG-consumed firewall/allowlist descriptor analogous to Codex network_access or Cursor networkPolicy.`}},
	{"writable-root-scoping", "sandbox", "enhanced", map[string]string{"claude-code": "full", "codex": "full", "cursor": "full", "copilot": "none", "opencode": "partial", "generic-mcp": "not-applicable", "antigravity": "full", "agy": "full", "grok": "full"}, map[string]string{"copilot": "harness", "opencode": "harness"}, map[string]string{"claude-code": `allow/deny path rules enumerate exactly which roots are writable.`, "codex": `[sandbox_workspace_write] writable_roots lists the extra roots.`, "opencode": "`permission.external_directory` + `edit` path globs enumerate writable scope — advisory.", "cursor": "Cursor 2.5+ enumerates extra writable roots via .cursor/sandbox.json (`additionalReadwritePaths` / `additionalReadonlyPaths`) — directly analogous to Codex's writable_roots. SSG reads them via `CursorAdapter.describeSandbox()` and the live harness-parity probe renders the descriptor.", "copilot": `No writable-root concept on the CLI surface (the GA hooks system gates calls but does not enumerate writable roots).`, "antigravity": `SSG's own .rules ALLOW/DENY on the mapped path field (TargetFile/AbsolutePath/DirectoryPath/SearchPath) enumerates exactly which roots are writable, identically to Claude Code's rule-based enumeration — enforced by the same PreToolUse hook that covers every tool call (matcher: "*").`, "agy": `Identical to antigravity — one client ID (antigravity) covers agy/Desktop/IDE; see the antigravity cell.`, "grok": "RE-AUDITED → full (was partial, confusing writable-root scoping with the unrelated folder-trust gate). Grok custom sandbox profiles enumerate extra writable roots via read_write (and read-only via read_only) string arrays under a [profiles.<name>] table in project .grok/sandbox.toml or user ~/.grok/sandbox.toml (18-sandbox.md 'Custom Profile Fields') — directly analogous to Codex's writable_roots and Cursor's additionalReadwritePaths. When the harness-parity probe runs, it reads the profile with hpReadGrokSandboxProfile (read-only, single-line arrays only) and renders the entry counts. SSG does not watch, write, or enforce the profile; Grok enforces it. Grok's separate ~/.grok/trusted_folders.toml folder-trust gate (whether hooks/MCP run in this project at all) is a different capability, already covered by config-scope-precedence/session-scoping, not this row."}},
	{"native-policy-file", "policy", "core", map[string]string{"claude-code": "full", "codex": "full", "cursor": "partial", "copilot": "partial", "opencode": "full", "generic-mcp": "not-applicable", "antigravity": "partial", "agy": "partial", "grok": "full"}, map[string]string{"cursor": "harness", "copilot": "harness", "antigravity": "harness", "agy": "harness"}, map[string]string{"claude-code": `settings.json carries permissions + hooks.`, "codex": `~/.codex/config.toml carries approval_policy + sandbox + [hooks].`, "cursor": `.cursor/ rules + settings hold a partial allow/deny surface.`, "copilot": `Limited persisted config; most controls are runtime prompts.`, "opencode": "`ssg init --client=opencode` writes `opencode.json` (`permission` + `mcp.ssg-governance`) — persisted, survives restart with no hook process.", "generic-mcp": `Not applicable: MCP is the live evaluation transport, not a harness-owned policy file.`, "antigravity": "`.agents/hooks.json` (PreToolUse wiring) and `~/.gemini/config/mcp_config.json` (MCP wiring) are both persisted files SSG writes and Antigravity auto-loads on restart, but — unlike Claude's settings.json permissions or Codex's config.toml approval_policy/sandbox_mode — neither carries actual native allow/deny or approval-mode content; both are pure hook/MCP-server pointers, so enforcement still depends on the live `ssg hook antigravity` call rather than content already resident in the file.", "agy": `Identical to antigravity — one client ID (antigravity) covers agy/Desktop/IDE; see the antigravity cell.`, "grok": "`ssg init --client=grok` writes hooks JSON (`~/.grok/hooks/ssg-governance.json` + project `.grok/hooks/`) and MCP `config.toml` plus native `[permission]` deny/ask. Native Grok policy: deny always wins; survives restart without a live hook process."}},
	{"rules-transpile", "policy", "core", map[string]string{"claude-code": "full", "codex": "full", "cursor": "partial", "copilot": "partial", "opencode": "full", "generic-mcp": "not-applicable", "antigravity": "partial", "agy": "partial", "grok": "full"}, map[string]string{"cursor": "harness", "copilot": "harness", "antigravity": "harness", "agy": "harness"}, map[string]string{"claude-code": `Transpiles to settings.json permissions + the PreToolUse hook.`, "codex": `The codex adapter writes the MCP server block + shell wrapper; no hooks block (legacy form removed).`, "cursor": `Writes .cursor/mcp.json + .cursor/rules/ssg-governance.mdc; not a full native transpile.`, "copilot": `Writes .vscode/mcp.json + .github/copilot-instructions.md governance block.`, "opencode": "SSG compiles `.rules` deny/ask into the opencode `permission` block (per-tool + `bash`/`edit` glob objects).", "generic-mcp": `Rules are evaluated live over MCP, not transpiled to a file.`, "antigravity": "hooks.json wires a live-evaluation hook (`ssg hook antigravity` calling the shared daemon evaluator) the same way Codex's config.toml [hooks] span does, but — unlike opencode's structural permission-block transpile — no per-tool allow/deny content is baked into hooks.json itself; there is no native Antigravity rule-DSL format to transpile into, so one ruleset still governs the harness, just via live eval rather than a baked format.", "agy": `Identical to antigravity — one client ID (antigravity) covers agy/Desktop/IDE; see the antigravity cell.`, "grok": `SSG bakes curated .rules deny/ask into project .grok/config.toml [permission] compact arrays (same Bash()/Read()/Edit() prefixes as Claude settings.json). Hooks still evaluate the full NFA; native [permission] is the additional bake. Deny always wins over always-approve.`}},
	{"command-allow-deny", "policy", "core", map[string]string{"claude-code": "full", "codex": "full", "cursor": "partial", "copilot": "partial", "opencode": "full", "generic-mcp": "full", "antigravity": "full", "agy": "full", "grok": "full"}, map[string]string{"cursor": "harness", "copilot": "harness"}, map[string]string{"claude-code": `permissions allow/deny + .rules cover commands and paths.`, "codex": "The `ssg hook codex` native hook (config.toml PreToolUse span) runs the SAME shared evaluator as `ssg hook eval` (sigmashake-gov/go/internal/hook/hook.go Evaluate(), reused verbatim — internal/cli/hook.go:74 codexEvaluateFn = hook.Evaluate) — full .rules command+path matching, not the old approval-policy-only shell wrapper. apply_patch is classified CapWrite and hard-blocked identically to Write/Edit/MultiEdit in the pure-Go engine (internal/goengine/hardblocks.go:90-96, normalize.go:26), closing the apply_patch parity gap.", "cursor": `Cursor has a command allowlist/denylist, but no path-level rules.`, "copilot": `Copilot CLI supports a tool allowlist; path granularity is limited.`, "generic-mcp": `.rules deny/allow evaluated for every MCP tool call.`, "antigravity": `The native hooks.json PreToolUse hook (matcher: "*", every tool call) evaluates via the same shared Go rule engine as every other native-hook harness; antigravityDecisionToVerdict maps an SSG block/deny verdict to antigravity "deny", hard-blocking the call before it runs — command and path rules apply identically since eval input is built from the mapped path/command fields (antigravityFieldMap).`, "agy": `Identical to antigravity — one client ID (antigravity) covers agy/Desktop/IDE; see the antigravity cell.`, "grok": "Empty-matcher PreToolUse (`ssg hook grok`) evaluates every tool call via the shared daemon engine. GrokAliasTool maps search_replace/write → Write, run_terminal_command → Bash; GrokAdapter.TOOL_MAP classifies the same names onto write/execute. Command and path .rules match Claude-equivalent after that alias."}},
	{"config-scope-precedence", "policy", "enhanced", map[string]string{"claude-code": "full", "codex": "partial", "cursor": "full", "copilot": "full", "opencode": "partial", "generic-mcp": "partial", "antigravity": "partial", "agy": "partial", "grok": "full"}, map[string]string{"codex": "harness", "opencode": "harness", "generic-mcp": "harness", "antigravity": "harness", "agy": "harness"}, map[string]string{"claude-code": `enterprise → user → project → local settings precedence is well-defined.`, "codex": `Global config.toml + per-project profile; fewer documented layers.`, "cursor": `ssg init --client=cursor now writes the identical ssg-governance MCP entry to BOTH .cursor/mcp.json (project scope) and ~/.cursor/mcp.json (user scope) via the shared cursorWriteMCPJSON helper — the project layer can never loosen what the user layer enforces because the two are byte-for-byte in lockstep on every init run, a real tighten-only (in fact identical-at-both-scopes) guarantee.`, "copilot": `~/.copilot/hooks/ssg-governance.json is a user-global config with no project-level override path in the Copilot CLI hook contract, so tighten-only holds by construction — a project cannot loosen a policy layer that does not exist at project scope.`, "opencode": "Project `opencode.json` overrides global `~/.config/opencode/opencode.json` (documented merge), but last-write-wins — no tighten-only/deny-always-wins guarantee.", "generic-mcp": `Precedence is entirely host-defined — SSG has no visibility into whether an arbitrary MCP host layers project vs user config, let alone whether it guarantees a tighten-only (deny-always-wins) outcome.`, "antigravity": "Two documented layers: project-root `.agents/hooks.json` (PreToolUse wiring) vs the user-global `~/.gemini/config/mcp_config.json` (MCP wiring, shared by CLI/Desktop/IDE) — comparable to Codex's 'global config.toml + per-project profile' story; no documented tighten-only/deny-always-wins guarantee across the two.", "agy": `Identical to antigravity — one client ID (antigravity) covers agy/Desktop/IDE; see the antigravity cell.`, "grok": "User `~/.grok` vs project `.grok`; `ssg init --client=grok` writes hooks JSON + MCP config.toml at both scopes (init_grok.go initInstallGrokWithToggles)."}},
	{"pre-tool-hook", "hooks", "core", map[string]string{"claude-code": "full", "codex": "partial", "cursor": "partial", "copilot": "partial", "opencode": "partial", "generic-mcp": "partial", "antigravity": "full", "agy": "full", "grok": "full"}, map[string]string{"codex": "harness", "cursor": "harness", "copilot": "harness", "opencode": "harness", "generic-mcp": "harness"}, map[string]string{"claude-code": `PreToolUse hook is SSG's primary gate — DENY blocks the call.`, "codex": "`ssg init --client=codex` writes a native `[[hooks.PreToolUse]]` span in config.toml calling `ssg hook codex --source=native` — the same class of primary pre-exec gate as Claude Code's PreToolUse, covering shell/unified exec, apply_patch, and MCP calls. Partial (not full): Codex documents that hosted tools (e.g. Web Search) and some specialized tool paths bypass the local PreToolUse/PostToolUse hook entirely — those calls are outside this hook's enforcement coverage (docs/codex-native-governance.md#coverage-gaps). Was described as 'shell wrapper + MCP' before the native hooks.PreToolUse span landed; corrected to match the post-tool-hook cell's already-current framing.", "cursor": "Cursor 1.7+ has native before-hooks (preToolUse / beforeShellExecution / beforeMCPExecution) that BLOCK via a stdout permission verdict. `ssg init --client=cursor` wires them in .cursor/hooks.json to `ssg hook cursor`, which returns {\"permission\":\"deny\"} for a DENY rule — a real pre-exec gate, not just the advisory .mdc. Partial (not full): the deny is delivered as a permission the editor honors (vs. Claude's hard process-level block), and the hooks file is ignored on Cursor < 1.7 (the .mdc + MCP path remains the fallback there).", "copilot": "Copilot CLI (GA Feb 2026) has a native preToolUse hook (~/.copilot/hooks) that can deny via {\"permissionDecision\":\"deny\"}. `ssg init --client=copilot` wires it to `ssg hook copilot` — a real pre-exec gate for the CLI. Partial (not full): only the CLI reads ~/.copilot/hooks (Copilot Chat in the editor still relies on the .github/copilot-instructions.md + MCP advisory path), and Copilot hook errors fail-OPEN with no failClosed flag.", "opencode": "The SSG opencode plugin (`.opencode/plugins/ssg-governance.js` → `ssg hook opencode`) throws from `tool.execute.before` to ABORT a denied call — a real pre-exec gate. Partial: per opencode#5894 it does NOT fire inside `task`-spawned subagents, and the gate is in-process (no hard process kill).", "generic-mcp": `The MCP eval call is the gate iff the host calls it before executing.`, "antigravity": "Antigravity's native hooks.json PreToolUse mechanism (.agents/hooks.json, matcher: \"*\" — every tool call) wires `ssg hook antigravity`, which blocks via a real {\"decision\":\"deny\"} verdict — the harness's own documented hooks.json contract, the same class of primary gate as Claude Code's PreToolUse. Full (not merely partial like Codex/Cursor/Copilot/opencode): no matcher scoping, no subagent-bypass caveat found in the adapter, and the hook is UNCONDITIONALLY fail-closed (does not honor SSG_HOOK_FAIL_OPEN) — stricter than every sibling hook.", "agy": `Identical to antigravity — one client ID (antigravity) covers agy/Desktop/IDE; see the antigravity cell.`, "grok": "Native PreToolUse wired by `ssg init --client=grok` to `ssg hook grok`. ~/.grok/docs/user-guide/10-hooks.md: PreToolUse can deny the tool call."}},
	{"post-tool-hook", "hooks", "enhanced", map[string]string{"claude-code": "full", "codex": "full", "cursor": "partial", "copilot": "partial", "opencode": "partial", "generic-mcp": "partial", "antigravity": "full", "agy": "full", "grok": "full"}, map[string]string{"cursor": "harness", "copilot": "harness", "opencode": "harness", "generic-mcp": "harness"}, map[string]string{"claude-code": `PostToolUse hook records every completed call.`, "codex": "`ssg init --client=codex` now writes a native `[[hooks.PostToolUse]]` span in ~/.codex/config.toml calling `ssg hook post-eval --client=codex` (sigmashake-gov/go/internal/cli/init_codex_toml.go:543-583 codexNativeHookEvents/codexManagedHookArgs) — the same post-eval command Claude Code uses, not the old shellWrapperScript (which could only audit by dropping its trailing `exec`). Supersedes the exec-semantics gap recorded in docs/parity-backlog.md:40 (2026-06-03) — that risk applied to the shell wrapper, which this native hooks.json/config.toml path replaced.", "cursor": "Cursor 1.7+ exposes native after-hooks (postToolUse / afterShellExecution / afterMCPExecution). `ssg init --client=cursor` wires them in .cursor/hooks.json to `ssg hook cursor`, which audits each completed call. Partial (not full): afterFileEdit can't carry a result payload and the hooks file is ignored on Cursor < 1.7.", "copilot": "Copilot CLI (GA Feb 2026) exposes a native postToolUse hook (~/.copilot/hooks). `ssg init --client=copilot` writes ssg-governance.json wiring postToolUse to `ssg hook copilot`, which records each completed call. Partial (not full): only the CLI honors ~/.copilot/hooks — Copilot Chat in the editor does not — and the hook carries no result body.", "opencode": "The plugin's `tool.execute.after` audits each completed call; same subagent-bypass caveat (opencode#5894).", "generic-mcp": `Post-call telemetry only for calls routed through the MCP server.`, "antigravity": "PostToolUse hook (ssg-governance, matcher \"*\") invokes the shared `ssg hook post-eval --client=antigravity` handler — the same completion-telemetry command Claude Code and Codex reuse for PostToolUse.", "agy": "PostToolUse hook (ssg-governance, matcher \"*\") invokes the shared `ssg hook post-eval --client=antigravity` handler — the same completion-telemetry command Claude Code and Codex reuse for PostToolUse.", "grok": "`ssg init --client=grok` grokWriteHooksJSON writes PostToolUse (empty matcher) pointing at `ssg hook post-eval` using the same quoted SSGBinary path pattern as grokHookCommand — the shared completion-telemetry handler Claude Code and Codex reuse."}},
	{"fail-closed-enforcement", "hooks", "core", map[string]string{"claude-code": "full", "codex": "full", "cursor": "partial", "copilot": "partial", "opencode": "partial", "generic-mcp": "partial", "antigravity": "full", "agy": "full", "grok": "partial"}, map[string]string{"cursor": "harness", "copilot": "harness", "opencode": "harness", "generic-mcp": "harness", "grok": "harness"}, map[string]string{"claude-code": `The native ssg-hook fails closed by default (sigmashake-gov/go/internal/config/config.go:505 FailClosed() — daemon-unreachable/degraded denies unless SSG_FAIL_OPEN=1, SSG_FAIL_CLOSED=0, or a fail-open sentinel file is set; confirmed default-on by config_test.go:642-661 P1-4). Corrected from the prior 'opt-in via SSG_FAIL_CLOSED' framing, which described the pre-P1-4 (landed 2026-06-18) behavior.`, "codex": "The native `ssg hook codex` evaluator (config.toml PreToolUse span) blocks (exit 2) on every non-ready state — malformed/oversized/refused/empty/unavailable/degraded — via codexOperationalFailure, the same shared config.FailClosed()-style default the generic hook path uses; only explicit SSG_FAIL_OPEN=1 permits continuation (sigmashake-gov/go/internal/cli/hook.go:167-247 codexRenderHookOutcome/codexOperationalFailure; sigmashake-gov/docs/codex-native-governance.md 'Evaluation unavailable or degraded | Fail closed | Fail closed'). docs/parity-backlog.md:41 (2026-06-03) already found this 'already fail-closed (backlog misdiagnosis)' before the stricter P1-4 default landed on top of it.", "copilot": "Copilot CLI preToolUse command hooks can deny on SSG eval failures and command-hook crashes/non-zero exits, and `ssg hook copilot` emits a deny verdict for invalid/oversized input. Partial (not full): Copilot has no failClosed flag, timeout fallback proceeds through the normal permission flow, and the user/editor paths can disable or bypass non-policy hooks.", "cursor": "Cursor 1.7+ supports `\"failClosed\": true` per before-hook: on hook crash/timeout/non-zero exit it BLOCKS instead of allowing. `ssg init --client=cursor` sets failClosed:true on the preToolUse / beforeShellExecution / beforeMCPExecution entries, and `ssg hook cursor` exits 2 (deny) on a genuine eval error. Partial (not full): Cursor's default is fail-OPEN, so this holds only while the SSG-written failClosed flag stays set, and only for Cursor ≥ 1.7.", "opencode": "The plugin throws to deny on an eval error (fail-closed within the hook; `SSG_HOOK_FAIL_OPEN=1` escape). Partial: opencode has no per-hook failClosed flag, so plugin-absence fails open.", "generic-mcp": `Fail-closed depends on the host honoring an errored/denied eval.`, "antigravity": "Full, and stricter than every sibling native-hook harness: `ssg hook antigravity` fails closed to \"deny\" on EVERY failure mode — oversized/empty/malformed stdin, missing toolCall.name, marshal error, daemon-unreachable eval, an internal panic (via a recover() that itself emits a deny verdict), and the internal 20s timeout watchdog that fires ahead of Antigravity's own 30s hooks.json SIGKILL — and, per the hook's help text (hook_antigravity.go:67), \"this hook does not honor SSG_HOOK_FAIL_OPEN\" (every other native-hook harness in this catalog respects that override).", "agy": `Identical to antigravity — one client ID (antigravity) covers agy/Desktop/IDE; see the antigravity cell.`, "grok": `Grok fail-opens on hook timeout, crash, or malformed hook output (~/.grok/docs/user-guide/10-hooks.md). SSG cannot force Grok itself closed.`}},
	{"mcp-tool-governance", "mcp", "core", map[string]string{"claude-code": "full", "codex": "full", "cursor": "full", "copilot": "full", "opencode": "full", "generic-mcp": "full", "antigravity": "full", "agy": "full", "grok": "full"}, nil, map[string]string{"generic-mcp": `Native surface — this is what the SSG MCP server is for.`, "antigravity": `SSG runs as an MCP server registered under the ssg-governance key in the unified ~/.gemini/config/mcp_config.json, which Antigravity CLI/Desktop/IDE all read (sigmashake-docs/docs/what-ssg-changes.md:186-201).`, "agy": `Identical to antigravity — one client ID (antigravity) covers agy/Desktop/IDE; see the antigravity cell.`, "grok": "`ssg init --client=grok` registers the ssg-governance MCP server in user and project `.grok/config.toml` (`[mcp_servers.ssg-governance]`); Grok tool calls through that server pass through SSG evaluation."}},
	{"mcp-server-allowlist", "mcp", "enhanced", map[string]string{"claude-code": "full", "codex": "partial", "cursor": "partial", "copilot": "partial", "opencode": "partial", "generic-mcp": "full", "antigravity": "partial", "agy": "partial", "grok": "partial"}, map[string]string{"codex": "harness", "cursor": "harness", "copilot": "harness", "opencode": "harness", "antigravity": "harness", "agy": "harness", "grok": "harness"}, map[string]string{"claude-code": `MCP servers are enabled/disabled via settings + governed by .rules.`, "codex": `SSG registers its own ssg-governance MCP server entry in config.toml; Codex has no documented native mechanism for SSG to allow/deny which OTHER MCP servers the operator may register.`, "cursor": `SSG registers its own ssg-governance MCP server entry in .cursor/mcp.json (JSON-merged, preserving other entries); Cursor has no documented native mechanism for SSG to allow/deny which OTHER MCP servers the operator may register.`, "copilot": `SSG registers its own ssg-governance MCP server entry in .vscode/mcp.json; Copilot has no documented native mechanism for SSG to allow/deny which OTHER MCP servers the operator may register.`, "opencode": "Which MCP servers opencode connects to lives in `opencode.json` `mcp`; SSG can govern config writes + the permission block, not a hard allowlist.", "antigravity": `SSG's own entry in ~/.gemini/config/mcp_config.json is written/removed via a JSON-merge (jsonSafeMergeSet/Remove) that preserves every other registered MCP server untouched — SSG governs its OWN entry's presence but does not police which OTHER MCP servers Antigravity may add.`, "agy": `Identical to antigravity — one client ID (antigravity) covers agy/Desktop/IDE; see the antigravity cell.`, "grok": "HARNESS-owned gap (was uncredited partial, inconsistent with the identical codex/cursor/copilot/opencode/antigravity/agy cells on this row): SSG registers its own ssg-governance MCP server entry in .grok/config.toml (TOML-merged, preserving other [mcp_servers.*] entries — grokWriteMCPToml, init_grok.go:134-161); Grok's own MCP docs document no allow/deny/block mechanism for which OTHER MCP servers Grok may register, the same documented absence as codex/cursor/copilot's already-credited cells."}},
	{"tool-call-audit", "audit", "core", map[string]string{"claude-code": "full", "codex": "full", "cursor": "partial", "copilot": "partial", "opencode": "partial", "generic-mcp": "partial", "antigravity": "full", "agy": "full", "grok": "full"}, map[string]string{"cursor": "harness", "copilot": "harness", "opencode": "harness", "generic-mcp": "harness"}, map[string]string{"generic-mcp": `An MCP tools/call request carries no agent session id. The initialize request carries only a self-reported clientInfo {name, version}, and the Streamable HTTP Mcp-Session-Id header names a transport connection, not an agent session (https://modelcontextprotocol.io/specification/2025-06-18/basic/lifecycle, https://modelcontextprotocol.io/specification/2025-06-18/basic/transports). SSG mints one id per mcp-server process (cli/mcp_server.go:175-178), which names a connection, not an agent session, and there is no host transcript to join audit rows to (hp_probe_generic_mcp.go rule R1). Partial, harness-owned: the gap is the MCP protocol's, not SSG's wiring. The credit holds only while the SSG side works: an installed harness registers a runnable ssg-governance MCP entry, and the engine answers. Calls are still recorded to the SSG audit log (source mcp); they just cannot be attributed to a host.`, "cursor": "Cursor 1.7+ native after-hooks (postToolUse/afterShellExecution/afterMCPExecution) capture every completed call, not just MCP-routed ones — `ssg hook cursor` records each to the SSG audit log. Partial (not full): the hooks file is ignored on Cursor < 1.7, where only MCP-routed calls remain visible. Corrected from the pre-1.7 'MCP-only' framing.", "copilot": `Copilot CLI (GA Feb 2026) exposes a native postToolUse hook that records every completed CLI call to the SSG audit log. Partial (not full): only the CLI honors ~/.copilot/hooks — Copilot Chat in the editor still relies on the MCP-routed path, so its native tool calls aren't captured. Corrected from the pre-GA 'MCP-only' framing.`, "opencode": "MCP-routed calls + the plugin `tool.execute.after` record to the SSG audit log; subagent (`task`) calls escape (opencode#5894).", "antigravity": `Every native tool call is intercepted by the PreToolUse hook (matcher: "*", not scoped to any tool subset) and evaluated via the daemon, which records the verdict to the SSG audit log — not limited to MCP-routed calls the way Cursor/Copilot's audit visibility is.`, "agy": `Identical to antigravity — one client ID (antigravity) covers agy/Desktop/IDE; see the antigravity cell.`, "grok": "RE-AUDITED → full (was wrongly held at the same partial bar as cursor). grokWriteHooksJSON wires BOTH PreToolUse and PostToolUse with an empty matcher (\"\" = every tool, init_grok.go:98-102) pointing at the shared post-eval/hook-grok handlers, and every call records its verdict via the shared daemon-eval path (hook_grok.go:103-110) — full, unscoped coverage, not the CLI-only/pre-1.7/subagent-bypass subsets that keep cursor/copilot/opencode at partial."}},
	{"decision-telemetry", "audit", "enhanced", map[string]string{"claude-code": "full", "codex": "full", "cursor": "partial", "copilot": "partial", "opencode": "partial", "generic-mcp": "partial", "antigravity": "full", "agy": "full", "grok": "full"}, map[string]string{"cursor": "harness", "copilot": "harness", "opencode": "harness", "generic-mcp": "harness"}, map[string]string{"generic-mcp": `An MCP tools/call request carries no agent session id. The initialize request carries only a self-reported clientInfo {name, version}, and the Streamable HTTP Mcp-Session-Id header names a transport connection, not an agent session (https://modelcontextprotocol.io/specification/2025-06-18/basic/lifecycle, https://modelcontextprotocol.io/specification/2025-06-18/basic/transports). SSG mints one id per mcp-server process (cli/mcp_server.go:175-178), which names a connection, not an agent session, and there is no host transcript to join audit rows to (hp_probe_generic_mcp.go rule R1). Partial, harness-owned: the gap is the MCP protocol's, not SSG's wiring. The credit holds only while the SSG side works: an installed harness registers a runnable ssg-governance MCP entry, and the engine answers. Decisions still stream to the dashboard; they just cannot be attributed to a host.`, "cursor": "Every call through `ssg hook cursor` (native hooks, 1.7+) or the MCP path streams its decision to the dashboard via the same daemon-eval path other harnesses use. Partial (not full): the hooks file is ignored on Cursor < 1.7, where only MCP-routed decisions stream.", "copilot": "Every call through `ssg hook copilot` (CLI, GA Feb 2026) or the MCP path streams its decision to the dashboard. Partial (not full): only the CLI honors ~/.copilot/hooks — Copilot Chat in the editor still relies on the MCP-routed path only.", "opencode": "Decisions stream to the dashboard via the hook's daemon-eval + MCP path for every intercepted call. Partial (not full): subagent (`task`) calls don't fire the hook at all (opencode#5894), so those decisions never stream.", "antigravity": `Every intercepted call (matcher: "*") streams its allow/deny/ask decision to the dashboard via the same hookruntime.EvalViaDaemon path claude-code/codex use, not limited to a subset of calls.`, "agy": `Identical to antigravity — one client ID (antigravity) covers agy/Desktop/IDE; see the antigravity cell.`, "grok": "RE-AUDITED → full (was wrongly held at the same partial bar as cursor). `ssg hook grok` streams every decision through hookruntime.EvalWithFallback → EvalViaDaemon (hook_grok.go:103-110) — the identical daemon-eval telemetry path claude-code/codex/antigravity use. grokWriteHooksJSON wires BOTH PreToolUse and PostToolUse with an empty matcher (init_grok.go:98-102), so coverage isn't scoped to a tool subset either. No Grok-specific gap (version gate, editor-vs-CLI split, subagent bypass) is documented in ~/.grok/docs — unlike cursor/copilot/opencode's cited caveats."}},
	{"install-config-preserve-restore", "recovery", "core", map[string]string{"claude-code": "full", "codex": "full", "cursor": "partial", "copilot": "partial", "opencode": "full", "generic-mcp": "partial", "antigravity": "full", "agy": "full", "grok": "full"}, map[string]string{"cursor": "harness", "copilot": "harness", "generic-mcp": "harness"}, map[string]string{"cursor": `SSG preserves project .cursor config it writes, but Cursor user-level settings are outside the SSG bundle.`, "copilot": `SSG preserves .vscode MCP config and project instructions; GitHub-hosted coding-agent settings are outside local restore.`, "generic-mcp": `SSG rules/config restore is covered; an arbitrary host's own MCP config is host-defined.`, "antigravity": `Every file the adapter writes is JSON-merged, never overwritten wholesale: .agents/hooks.json merges a single named ssg-governance key (other named hooks, yours or a plugin's, are preserved untouched — jsonSafeMergeSet/Remove), and ~/.gemini/config/mcp_config.json merges under mcpServers.ssg-governance the same way, leaving other registered MCP servers alone.`, "agy": `Identical to antigravity — one client ID (antigravity) covers agy/Desktop/IDE; see the antigravity cell.`, "grok": "RE-AUDITED → full (was held partial for a bar no other full harness meets either — the export bundle covers SSG's own config/rules/presets, and per-harness preservation is a merge guarantee, the same criterion antigravity is scored full on). init_grok.go never overwrites wholesale: grokWriteMCPToml keeps foreign [mcp_servers] blocks via codexStripMcpServerBlock before re-adding ssg-governance (init_grok.go:134-161), grokMergePermissionToml/grokStripSSGPermissionSpans surgically merge/strip only the SSG-marked [permission] span (init_grok.go:257-288,233-255), and grokWriteHooksJSON writes a single dedicated hooks/ssg-governance.json file, not the whole hooks dir (init_grok.go:92-108). initUninstallGrok reverses all three, for both project and user .grok/, leaving every foreign entry untouched (init_grok.go:163-195) — the same JSON-merge-never-clobber bar antigravity's jsonSafeMergeSet/Remove meets."}},
	{"session-scoping", "identity", "enhanced", map[string]string{"claude-code": "full", "codex": "full", "cursor": "full", "copilot": "full", "opencode": "partial", "generic-mcp": "partial", "antigravity": "partial", "agy": "partial", "grok": "full"}, map[string]string{"opencode": "harness", "antigravity": "harness", "agy": "harness", "generic-mcp": "harness"}, map[string]string{"generic-mcp": `An MCP tools/call request carries no agent session id. The initialize request carries only a self-reported clientInfo {name, version}, and the Streamable HTTP Mcp-Session-Id header names a transport connection, not an agent session (https://modelcontextprotocol.io/specification/2025-06-18/basic/lifecycle, https://modelcontextprotocol.io/specification/2025-06-18/basic/transports). SSG mints one id per mcp-server process (cli/mcp_server.go:175-178), which names a connection, not an agent session, and there is no host transcript to join audit rows to (hp_probe_generic_mcp.go rule R1). Partial, harness-owned: the gap is the MCP protocol's, not SSG's wiring. The credit holds only while the SSG side works: an installed harness registers a runnable ssg-governance MCP entry, and the engine answers. Project scoping still works through the project .sigmashake/rules/; per-session scoping needs a session id the host does not send.`, "claude-code": "Claude Code's PreToolUse envelope carries session_id, normalized onto the eval request by wire.Normalize (internal/wire/wire.go:243), with an SSG_SESSION_ID fallback for non-hook invocations (internal/hook/hook.go:149-150). The daemon keys a per-session TIGHTENING ruleset off it — ~/.sigmashake/session-rules/<session-id>.rules, parsed into its own engine and combined with the project ruleset so it can only make a verdict stricter (applySessionOverlay, internal/daemon/session_overlay.go:53; combineSessionOverlay, :40; wired into handleEval at internal/daemon/daemon.go:1165 via evalOverlayStage (:1272)). Project scoping is independent and unchanged: rules.db plus .sigmashake/rules/ are per-workspace, so different repos already run different rulesets without reconfiguring Claude Code itself.", "codex": "SSG's engine now DOES key ruleset selection off the session id — a per-session TIGHTENING overlay (~/.sigmashake/session-rules/<session-id>.rules) is parsed into its own engine and combined with the project ruleset so it can only make a verdict stricter (combineSessionOverlay, internal/daemon/session_overlay.go:40; wired into handleEval at internal/daemon/daemon.go:1165 via evalOverlayStage (:1272)). Codex reads full: needs Codex hooks >= 0.117.0 (session_id in the hook input). SSG reads that session_id from the Codex PreToolUse payload (wire.Normalize, internal/wire/wire.go:243). The Codex hooks schema has a required session_id at rust-v0.117.0 through 0.124.0 (https://raw.githubusercontent.com/openai/codex/rust-v0.117.0/codex-rs/hooks/schema/generated/pre-tool-use.command.input.schema.json), and https://developers.openai.com/codex/hooks lists session_id as the Current Codex session id. The tag that introduced the field, between 0.115 and 0.117, is unresolved, so 0.117.0 is the first version that is verified. Since a later change the hook-final audit rows of the typed codex hook command keep that session_id. Rows with at least 2 distinct session ids give the S fact for session scoping (hpAuditAttributed, internal/server/hp_audit_attr.go). A host with fewer than 2 such ids and no rollout join reads partial. One joined transcript gives S. Project scoping is real and automatic (project-local `.codex/config.toml` span, codexRenderProjectSpan, init_codex_toml.go:627-628). SSG also reads SSG_SESSION_ID as a fallback (internal/hook/hook.go:149-150).", "cursor": "`ssg init --client=cursor` writes .cursor/mcp.json + .cursor/hooks.json + .cursor/rules/ssg-governance.mdc per project, so the ruleset itself is project-scoped. Session scoping now lands too: hook_cursor.go reads Cursor's conversation_id/conversationId (internal/cli/hook_cursor.go:211-213) onto the eval request (internal/cli/hook_cursor.go:137), and the daemon selects ~/.sigmashake/session-rules/<session-id>.rules from that id and evaluates it IN ADDITION to the project ruleset, keeping whichever verdict is stricter (applySessionOverlay, internal/daemon/session_overlay.go:53; combineSessionOverlay, :40; wired at internal/daemon/daemon.go:1165 via evalOverlayStage (:1272)). Two concurrent Cursor sessions in one project can now run different rulesets. The overlay is one-way — it can tighten allow into ask/deny/force but can never unblock — and a session with no ruleset file evaluates byte-identically to before. The live probe gives the S fact from audit rows that record the typed cursor adapter as their origin together with at least 2 distinct safe payload conversation_ids (Stable ID of the conversation across many turns, https://cursor.com/docs/hooks; hpAuditAttributed, internal/server/hp_audit_attr.go).", "copilot": "hook_copilot.go reads Copilot's session_id/sessionId (in every hook event payload, https://docs.github.com/en/copilot/reference/hooks-configuration) and, as an undocumented fallback, conversation_id (internal/cli/hook_copilot.go:211-216) onto the eval request (internal/cli/hook_copilot.go:134), and the daemon now selects a per-session TIGHTENING ruleset from that id — ~/.sigmashake/session-rules/<session-id>.rules, evaluated in addition to the project ruleset with the stricter verdict winning (applySessionOverlay, internal/daemon/session_overlay.go:53; combineSessionOverlay, :40; wired at internal/daemon/daemon.go:1165 via evalOverlayStage (:1272)). Project-scoped config already existed (.vscode/mcp.json, .github/copilot-instructions.md); two concurrent Copilot sessions in one project can now run different rulesets. The overlay can only tighten — never unblock — and a session with no ruleset file behaves exactly as before. The live probe gives the S fact from audit rows that record the typed copilot adapter as their origin together with at least 2 distinct safe session ids. A row whose only session id came from the undocumented conversation_id fallback records no origin (copilotAdapterOrigin, internal/cli/hook_copilot.go), so it gives neither A nor S.", "opencode": "Project `opencode.json` scopes policy per-project, and the plugin threads `sessionID` to `ssg hook opencode` for every intercepted call. Partial (not full): subagent (`task`) calls don't fire the hook at all (opencode#5894), so those calls carry no session scope. The S fact has no credit: the sessionID field of the OpenCode plugin payload is UNVERIFIED on the web (no vendor doc names it), so typed opencode origin rows with at least 2 distinct safe session ids give A only and the cell stays partial.", "antigravity": "The hooks.json envelope carries `conversationId`, threaded into the eval request as `SessionID: env.ConversationID` (hook_antigravity.go) — genuine per-conversation scoping, the same pattern opencode uses; no evidence of a distinct per-PROJECT ruleset scope beyond the project-root .agents/hooks.json vs. user-global mcp_config.json split already covered by config-scope-precedence. The live probe gives the S fact from audit rows that record the typed antigravity adapter as their origin together with at least 2 distinct safe conversationIds (unique UUID of the active agent conversation, https://www.antigravity.google/docs/hooks?tab=ide). The claim stays partial: S never raises a cell above its claim.", "agy": "Identical to antigravity — one client ID (antigravity) covers agy/Desktop/IDE and one typed hook adapter (antigravity) writes their audit rows, so the S fact is the same; see the antigravity cell.", "grok": "GROK_SESSION_ID is present on hooks and folder-trust is per repo; grokNormalize reads sessionId/session_id (internal/cli/hook_grok.go:171-173) onto the eval request (internal/cli/hook_grok.go:109). SSG now uses that id for ruleset selection, not just attribution: ~/.sigmashake/session-rules/<session-id>.rules is evaluated in addition to the project ruleset and the stricter verdict wins (applySessionOverlay, internal/daemon/session_overlay.go:53; combineSessionOverlay, :40; wired at internal/daemon/daemon.go:1165 via evalOverlayStage (:1272)), so two concurrent Grok sessions in one project can run different rulesets. Tightening-only: the overlay can never unblock what the project ruleset denied. `ssg hook grok` names the typed grok adapter on the request, so the audit row records the origin and the live probe gives A and S from rows with at least 2 distinct safe payload sessionIds (https://docs.x.ai/build/features/hooks)."}},
	{"agent-attribution", "identity", "enhanced", map[string]string{"claude-code": "full", "codex": "partial", "cursor": "full", "copilot": "partial", "opencode": "partial", "generic-mcp": "partial", "antigravity": "partial", "agy": "partial", "grok": "full"}, map[string]string{"codex": "harness", "copilot": "harness", "opencode": "harness", "generic-mcp": "harness", "antigravity": "harness", "agy": "harness"}, map[string]string{"generic-mcp": `Attribution is as good as the --client flag or SSG_CLIENT value that the host's MCP config passes to ` + "`" + `ssg mcp-server` + "`" + ` (cli/mcp_server.go:157-172; mcpWriteAudit reads SSG_CLIENT); with neither set it falls back to config.DetectClient() and then "generic". SSG does not read the initialize clientInfo, which the host sets itself and nobody verifies. An MCP tools/call request carries no agent session id. The initialize request carries only a self-reported clientInfo {name, version}, and the Streamable HTTP Mcp-Session-Id header names a transport connection, not an agent session (https://modelcontextprotocol.io/specification/2025-06-18/basic/lifecycle, https://modelcontextprotocol.io/specification/2025-06-18/basic/transports). SSG mints one id per mcp-server process (cli/mcp_server.go:175-178), which names a connection, not an agent session, and there is no host transcript to join audit rows to (hp_probe_generic_mcp.go rule R1). Partial, harness-owned: the gap is the MCP protocol's, not SSG's wiring. The credit holds only while the SSG side works: an installed harness registers a runnable ssg-governance MCP entry, and the engine answers.`, "codex": "`SSG_CLIENT=codex` / `--client=codex` is set on every codex-routed eval (init_codex_toml.go), attributing calls to codex in the audit log. Partial, not full: that one client id cannot distinguish the Codex CLI from a Codex IDE-extension surface reading the same config.toml — the same limitation documented for antigravity/agy's CLI-vs-Desktop-vs-IDE ambiguity: Codex exposes no separate signal for the IDE-extension surface that SSG's adapter could read.", "cursor": "RE-AUDITED → full (was wrongly marked partial, and before that wrongly marked harness-owned): `hook_cursor.go` sets `Client: \"cursor\"` on every hook-routed eval (hook_cursor.go:136). The MCP path is ALSO attributed, not host-dependent: `ssg init --client=cursor` bakes `--client=cursor` + `SSG_CLIENT=cursor` straight into the spawned MCP server's own command/env (resolveSsgCommandSpecGo(\"cursor\") via cursorWriteMCPJSON, init_cursor.go:166-193 — called for both project .cursor/mcp.json and user ~/.cursor/mcp.json, init_cursor.go:109,126), independent of Cursor's hooks.json/version. No unattributable Cursor surface is confirmed in code — every hook-routed AND every MCP-routed call carries Client:\"cursor\", the same bar as the already-full grok cell.", "copilot": "CORRECTED (mostly): `hook_copilot.go` sets `Client: \"copilot\"` on CLI-routed evals (hook_copilot.go:132). The VS Code editor MCP path is ALSO attributed, contrary to the prior note: `ssg init --client=copilot` bakes `SSG_CLIENT=copilot` into the `.vscode/mcp.json` server's own env (resolveSsgCommandSpecGo(\"copilot\"), init_copilot.go:87-96) — Copilot Chat in the editor is not unattributable. The genuine remaining gap is the separate GitHub-hosted cloud \"coding agent\" surface (see this catalog's network-egress-control/copilot note) — an Actions-hosted execution environment with zero SSG governance touchpoint (no hook, no local MCP handshake reaches it, confirmed by an empty search for any coding-agent-specific integration in sigmashake-gov/go/internal/cli or /server), so its calls carry no attribution and are never evaluated by SSG at all.", "opencode": "The hook/MCP set `SSG_CLIENT=opencode` + `--client=opencode`, attributing every intercepted call to opencode in the audit log. Partial (not full): subagent (`task`) calls don't fire the hook at all (opencode#5894), so those calls carry no attribution.", "antigravity": "`runAntigravityHook` sets `SSG_CLIENT=antigravity` (when unset) and the eval request carries `Client: \"antigravity\"` (hook_antigravity.go) — attributing every intercepted call to antigravity in the audit log. Partial, not full: the audit log cannot distinguish the CLI (agy), Desktop, or IDE surface from each other — all three present as the same `antigravity` client id (one adapter covers all three per sigmashake-docs/docs/what-ssg-changes.md:186-188).", "agy": "Identical client id to antigravity (`SSG_CLIENT=antigravity` / `Client: \"antigravity\"` — there is no separate `agy` client id the adapter emits); see the antigravity cell.", "grok": `DetectClient prefers GROK_SESSION_ID / GROK_HOOK_EVENT / GROK_HOME over CLAUDE_PROJECT_DIR (Grok injects that Claude-compat alias), so Grok-routed evals attribute as client=grok.`}},
	{"generic-hooks", "hooks", "enhanced", map[string]string{"claude-code": "full", "codex": "full", "cursor": "full", "copilot": "full", "opencode": "partial", "generic-mcp": "not-applicable", "antigravity": "full", "agy": "full", "grok": "not-applicable"}, map[string]string{"opencode": "harness"}, map[string]string{"claude-code": "settings.json hooks are a generic {command: <any executable>} contract — the PreToolUse/PostToolUse entries ssg's dedicated adapter auto-writes ARE this mechanism; an operator could hand-wire any command, including a bare `ssg hook eval`, without SSG's install step.", "codex": `~/.codex/config.toml [[hooks.PreToolUse]]/[[hooks.PostToolUse]] spans are a generic arbitrary-command contract (init_codex_toml.go codexNativeHookEvents) — hand-wireable the same way.`, "cursor": `Cursor 1.7+ .cursor/hooks.json before/after hooks (preToolUse / beforeShellExecution / beforeMCPExecution) are a generic {type:'command', command:<any executable>} contract — the same class of mechanism ssg's cursor adapter auto-wires; hand-wireable without it. Not applicable on Cursor < 1.7, which has no hooks.json at all.`, "copilot": `~/.copilot/hooks (GA Feb 2026, preToolUse/postToolUse) is a generic custom-command hook file — hand-wireable the same way, though (per the pre-tool-hook/post-tool-hook notes) only the CLI honors it, not Copilot Chat in the editor.`, "opencode": `The opencode plugin system (.opencode/plugins/*.js, tool.execute.before/after) is extensible but requires authoring actual JavaScript against opencode's plugin API — a materially higher bar than the other harnesses' declarative 'point at a command' hook files, so the generic fallback is real but not as turnkey.`, "generic-mcp": `This row asks whether a harness's OWN hook surface is a generic fallback; generic-mcp IS the generic/protocol-level fallback surface itself, so the question is self-referential and does not apply.`, "antigravity": ".agents/hooks.json PreToolUse is a generic {type:'command', command:<any executable>} contract (antigravityHooksJSONEntry) — the identical mechanism ssg's antigravity adapter auto-wires; an operator could hand-add another named hook entry pointing at `ssg hook eval` without SSG's install step.", "agy": `Identical to antigravity — one client ID (antigravity) covers agy/Desktop/IDE (sigmashake-docs/docs/what-ssg-changes.md:186-188); see the antigravity cell.`, "grok": `Grok has native PreToolUse (not a generic-MCP-only host). This row is the degrade-gracefully fallback for hosts without a dedicated adapter; Grok is not that host.`}},
}

var hpCatalogSet = func() map[string]bool {
	m := make(map[string]bool, len(hpCatalog))
	for _, e := range hpCatalog {
		m[e.id] = true
	}
	return m
}()

var hpHarnessSet = func() map[string]bool {
	m := make(map[string]bool, len(hpHarnessOrder))
	for _, id := range hpHarnessOrder {
		m[id] = true
	}
	return m
}()

func hpDefaultEvidence(status, label string) string {
	switch status {
	case "full":
		return fmt.Sprintf("SSG governs this natively on %s.", label)
	case "partial":
		return fmt.Sprintf("Supported on %s with caveats — see the harness docs.", label)
	case "none":
		return fmt.Sprintf("%s exposes no surface for SSG to govern this.", label)
	case "planned":
		return fmt.Sprintf("On the SSG roadmap for %s — not shipped yet.", label)
	case "not-applicable":
		return fmt.Sprintf("Not applicable to %s's model.", label)
	default:
		return ""
	}
}

func hpDeclaredEvidence(entry hpCatalogEntry, hid, status string) string {
	if entry.notes != nil {
		if note, ok := entry.notes[hid]; ok && note != "" {
			return note
		}
	}
	return hpDefaultEvidence(status, hpHarnessLabel(hid))
}

func hpHarnessLabel(id string) string {
	for _, h := range hpHarnessCols {
		if h.ID == id {
			return h.Label
		}
	}
	return id
}

func hpCurrentOS() string {
	switch runtime.GOOS {
	case "darwin":
		return "macos"
	case "windows":
		return "windows"
	case "linux":
		return "linux"
	default:
		return runtime.GOOS
	}
}

const hpStoreRel = ".sigmashake/harness-parity.json"

type hpStoredResult struct {
	Status        string `json:"status"`
	Evidence      string `json:"evidence"`
	LastCheckedAt int64  `json:"lastCheckedAt"`
	Source        string `json:"source"`
}

type hpStore struct {
	Version      int                       `json:"version"`
	Attestations map[string]hpStoredResult `json:"attestations"`
}

func hpStorePath() string { return filepath.Join(miscHome(), hpStoreRel) }

func hpAttestKey(capID, harnessID string) string { return capID + "::" + harnessID }

func hpEmptyStore() hpStore {
	return hpStore{Version: 1, Attestations: map[string]hpStoredResult{}}
}

func hpLoadStore() (hpStore, string) {
	path := hpStorePath()
	if _, err := os.Stat(path); os.IsNotExist(err) {
		return hpEmptyStore(), ""
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return hpEmptyStore(), fmt.Sprintf("harness-parity.json failed to read: %s", err.Error())
	}
	var raw struct {
		Version      *int                      `json:"version"`
		Attestations map[string]hpStoredResult `json:"attestations"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return hpEmptyStore(), fmt.Sprintf("harness-parity.json failed to parse: %s", err.Error())
	}
	if raw.Version == nil || *raw.Version != 1 {
		return hpEmptyStore(), "harness-parity.json schema is unrecognized — ignoring old contents"
	}
	att := raw.Attestations
	if att == nil {
		att = map[string]hpStoredResult{}
	}
	return hpStore{Version: 1, Attestations: att}, ""
}

func hpSaveStore(store hpStore) error {
	path := hpStorePath()
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	data, err := json.MarshalIndent(store, "", "  ")
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, "harness-parity-*.tmp")
	if err != nil {
		return err
	}
	tmp := f.Name()
	if _, err := f.Write(data); err != nil {
		f.Close()
		os.Remove(tmp)
		return err
	}
	if err := f.Close(); err != nil {
		os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		os.Remove(tmp)
		return fmt.Errorf("failed to rename harness-parity tmp file into place")
	}
	return nil
}

type hpProbe struct {
	installed  map[string]bool
	version    map[string]string
	detail     map[string]string
	auto       map[string]map[string]hpResult
	det        map[string]hpDetection
	ssgUnwired map[string]map[string]bool
	violations []string
	downgrades []string
}

const hpConfigReadMaxBytes = 64 * 1024

const hpClaudeJSONMaxBytes = 2 << 20

func hpReadBoundedRegular(path string, max int64) (string, bool) {
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return "", false
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil || !fi.Mode().IsRegular() || fi.Size() > max {
		return "", false
	}
	body, err := io.ReadAll(io.LimitReader(f, max+1))
	if err != nil || int64(len(body)) > max {
		return "", false
	}
	return string(body), true
}

func hpReadClaudeJSON(path string) string { return hpReadFileUpTo(path, hpClaudeJSONMaxBytes) }

func hpUserConfigRead(path string) string {
	if filepath.Base(path) == ".claude.json" {
		return hpReadClaudeJSON(path)
	}
	return hpReadFile(path)
}

func hpReadFile(path string) string { return hpReadFileUpTo(path, hpConfigReadMaxBytes) }

func hpReadFileUpTo(path string, max int64) string {
	body, _ := hpReadBoundedRegular(path, max)
	return body
}

func hpPathExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

func hpClaudeSettingsPath(home string) (path, label string) {
	if dir := strings.TrimSpace(os.Getenv("CLAUDE_CONFIG_DIR")); dir != "" {
		p := filepath.Join(dir, "settings.json")
		return p, p
	}
	return filepath.Join(home, ".claude", "settings.json"), "~/.claude/settings.json"
}

func hpClaudeHookWired(settingsJSON, event, subcommand string) (bool, string) {
	if config.RegistersSsgHook(settingsJSON, event, subcommand) {
		return true, "structural"
	}
	return false, ""
}

func hpLastPathSegment(s string) string {
	s = strings.Trim(s, `"'`)
	if i := strings.LastIndexAny(s, `/\`); i >= 0 {
		return s[i+1:]
	}
	return s
}

type hpCursorSandbox struct {
	Present                  bool
	Type                     string
	AdditionalReadwritePaths []string
	AdditionalReadonlyPaths  []string
	NetworkDefault           string
	NetworkAllow             []string
}

func hpStringSlice(v any) []string {
	raw, ok := v.([]any)
	if !ok {
		return nil
	}
	out := make([]string, 0, len(raw))
	for _, item := range raw {
		if s, ok := item.(string); ok {
			out = append(out, s)
		}
	}
	return out
}

func hpReadCursorSandbox(projectDir string) hpCursorSandbox {
	data, err := os.ReadFile(filepath.Join(projectDir, ".cursor", "sandbox.json"))
	if err != nil {
		return hpCursorSandbox{}
	}
	var parsed map[string]any
	if err := json.Unmarshal(data, &parsed); err != nil {
		return hpCursorSandbox{}
	}
	desc := hpCursorSandbox{
		Present:                  true,
		AdditionalReadwritePaths: hpStringSlice(parsed["additionalReadwritePaths"]),
		AdditionalReadonlyPaths:  hpStringSlice(parsed["additionalReadonlyPaths"]),
	}
	if typ, ok := parsed["type"].(string); ok {
		desc.Type = typ
	}
	if policy, ok := parsed["networkPolicy"].(map[string]any); ok {
		if def, ok := policy["default"].(string); ok && (def == "deny" || def == "allow") {
			desc.NetworkDefault = def
		}
		desc.NetworkAllow = hpStringSlice(policy["allow"])
	}
	return desc
}

func hpValidCursorSandboxType(typ string) bool {
	return typ == "workspace_readwrite" || typ == "workspace_readonly"
}

func hpAntigravityHookCommands(hooksJSON, event string) []string {
	if strings.TrimSpace(hooksJSON) == "" {
		return nil
	}
	var doc map[string]any
	if err := json.Unmarshal([]byte(hooksJSON), &doc); err != nil {
		return nil
	}
	entry, _ := doc["ssg-governance"].(map[string]any)
	matchers, _ := entry[event].([]any)
	var cmds []string
	for _, m := range matchers {
		mm, _ := m.(map[string]any)
		if c, ok := mm["command"].(string); ok && c != "" {
			cmds = append(cmds, c)
		}
		nested, _ := mm["hooks"].([]any)
		for _, h := range nested {
			hh, _ := h.(map[string]any)
			if c, ok := hh["command"].(string); ok && c != "" {
				cmds = append(cmds, c)
			}
		}
	}
	return cmds
}

type hpGrokSandboxProfileResult struct {
	ReadWrite []string
	ReadOnly  []string
}

func hpReadGrokSandboxProfile(body string) (prof hpGrokSandboxProfileResult, found bool) {
	inProfile := false
	for _, raw := range strings.Split(strings.ReplaceAll(body, "\r\n", "\n"), "\n") {
		line := strings.TrimSpace(raw)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if strings.HasPrefix(line, "[") {
			inProfile = strings.HasPrefix(line, "[profiles.")
			continue
		}
		if !inProfile {
			continue
		}
		if vals, ok := hpGrokSandboxInlineArray(line, "read_write"); ok {
			prof.ReadWrite = append(prof.ReadWrite, vals...)
		} else if vals, ok := hpGrokSandboxInlineArray(line, "read_only"); ok {
			prof.ReadOnly = append(prof.ReadOnly, vals...)
		}
	}
	return prof, len(prof.ReadWrite) > 0 || len(prof.ReadOnly) > 0
}

func hpGrokSandboxInlineArray(line, key string) ([]string, bool) {
	if !strings.HasPrefix(line, key) {
		return nil, false
	}
	rest := strings.TrimSpace(line[len(key):])
	if !strings.HasPrefix(rest, "=") {
		return nil, false
	}
	rest = strings.TrimSpace(rest[1:])
	if !strings.HasPrefix(rest, "[") || !strings.HasSuffix(rest, "]") {
		return nil, false
	}
	inner := rest[1 : len(rest)-1]
	var out []string
	for _, part := range strings.Split(inner, ",") {
		part = strings.TrimSpace(part)
		part = strings.Trim(part, `"'`)
		if part != "" {
			out = append(out, part)
		}
	}
	return out, true
}

func hpGrokNativePermissionBaked(body string) bool {
	if strings.TrimSpace(body) == "" {
		return false
	}
	var sc hpGrokPermScan
	for _, raw := range strings.Split(strings.ReplaceAll(body, "\r\n", "\n"), "\n") {
		line := strings.TrimSpace(raw)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		sc.feed(line)
	}
	return sc.deny && sc.ask
}

type hpGrokPermScan struct {
	inKey     string
	depth     int
	inPerm    bool
	deny, ask bool
}

func (sc *hpGrokPermScan) feed(line string) {
	if strings.HasPrefix(line, "[") {
		sc.inPerm = line == "[permission]"
		sc.inKey = ""
		sc.depth = 0
		return
	}
	if !sc.inPerm {
		return
	}
	key, rest, ok := hpGrokPermKey(line)
	if ok && (key == "deny" || key == "ask") {
		sc.startKey(key, rest)
		return
	}
	if sc.inKey != "" && strings.Contains(line, `"`) {
		sc.mark(sc.inKey)
	}
	sc.depth += strings.Count(line, "[") - strings.Count(line, "]")
	if sc.depth <= 0 {
		sc.inKey = ""
	}
}

func (sc *hpGrokPermScan) startKey(key, rest string) {
	sc.inKey = key
	if strings.Contains(rest, `"`) {
		sc.mark(key)
	}
	sc.depth = strings.Count(rest, "[") - strings.Count(rest, "]")
	if sc.depth <= 0 {
		sc.inKey = ""
	}
}

func (sc *hpGrokPermScan) mark(key string) {
	if key == "deny" {
		sc.deny = true
	} else if key == "ask" {
		sc.ask = true
	}
}

func hpGrokPermKey(line string) (key, rest string, ok bool) {
	eq := strings.IndexByte(line, '=')
	if eq <= 0 {
		return "", "", false
	}
	key = strings.TrimSpace(line[:eq])
	if key != "deny" && key != "ask" && key != "allow" {
		return "", "", false
	}
	return key, strings.TrimSpace(line[eq+1:]), true
}

func hpBuildSnapshot() hpResponse { return hpBuildSnapshotWith(hpSnapOpts{}) }

func hpResolveSnapRoot(opts hpSnapOpts) hpSnapOpts {
	if opts.Root != "" {
		return opts
	}
	root, err := miscResolveWorkspaceRoot("")
	if err == nil {
		opts.Root = root
		return opts
	}
	cwd, _ := os.Getwd()
	opts.RootErr = fmt.Sprintf("no workspace root (serve cwd %s rejected: %s)", cwd, err.Error())
	return opts
}

func hpHarnessRefs(probe hpProbe) (refs []hpHarnessRef, notInstalled, inconclusive []string) {
	refs = make([]hpHarnessRef, 0, len(hpHarnessCols))
	for _, base := range hpHarnessCols {
		h := base
		det := probe.det[base.ID]
		h.Detection = det.State
		switch det.State {
		case hpDetInstalled:
			inst := true
			h.Installed = &inst
		case hpDetNotInstalled:
			inst := false
			h.Installed = &inst
			h.NotInstalledReason = det.Reason
			notInstalled = append(notInstalled, base.ID)
		case hpDetInconclusive:
			h.NotInstalledReason = det.Reason
			inconclusive = append(inconclusive, base.ID)
		}
		h.Version = probe.version[base.ID]
		h.Detail = probe.detail[base.ID]
		refs = append(refs, h)
	}
	return refs, notInstalled, inconclusive
}

func hpBuildCell(entry hpCatalogEntry, hid string, probe hpProbe, store hpStore, generatedAt int64) *hpResult {
	declared := entry.support[hid]
	res := hpResult{
		Status:        declared,
		Evidence:      hpDeclaredEvidence(entry, hid, declared),
		LastCheckedAt: generatedAt,
		Attestation:   "declared",
		Source:        "catalog",
	}
	if a, ok := probe.auto[entry.id][hid]; ok {
		res = a
	}
	if st, ok := store.Attestations[hpAttestKey(entry.id, hid)]; ok {
		res = hpApplyManual(res, st, declared, probe.det[hid].State)
	}
	return &res
}

func hpCapabilityGapOwner(entry hpCatalogEntry, probe hpProbe) (map[string]string, int) {
	if len(entry.gapOwner) == 0 {
		return nil, 0
	}
	kept := make(map[string]string, len(entry.gapOwner))
	withheld := 0
	for hid, owner := range entry.gapOwner {
		if probe.ssgUnwired[entry.id][hid] {
			withheld++
			continue
		}
		kept[hid] = owner
	}
	if len(kept) == 0 {
		kept = nil
	}
	return kept, withheld
}

func hpBuildSnapshotWith(opts hpSnapOpts) hpResponse {
	opts = hpResolveSnapRoot(opts)
	store, storeErr := hpLoadStore()
	generatedAt := time.Now().UnixMilli()
	probe := hpProbeHostWith(opts)
	harnesses, notInstalled, inconclusive := hpHarnessRefs(probe)

	withheld := 0
	capabilities := make([]hpCapability, 0, len(hpCatalog))
	for _, entry := range hpCatalog {
		results := make(map[string]*hpResult, len(hpHarnessOrder))
		for _, hid := range hpHarnessOrder {
			results[hid] = hpBuildCell(entry, hid, probe, store, generatedAt)
		}
		gapOwner, n := hpCapabilityGapOwner(entry, probe)
		withheld += n
		capabilities = append(capabilities, hpCapability{
			ID:           entry.id,
			Label:        entry.id,
			Category:     entry.category,
			Description:  "",
			Severity:     entry.severity,
			Verification: map[string]string{},
			Results:      results,
			GapOwner:     gapOwner,
		})
	}

	var storeErrPtr *string
	if storeErr != "" {
		storeErrPtr = &storeErr
	}
	summary := hpSummarize(capabilities)
	if notInstalled != nil {
		summary.NotInstalled = notInstalled
	}
	if inconclusive != nil {
		summary.Inconclusive = inconclusive
	}
	summary.HarnessCreditWithheld = withheld
	return hpResponse{
		GeneratedAt:  generatedAt,
		Source:       "live",
		Host:         &hpHost{ID: ppCurrentHostID(), Label: ppCurrentHostLabel(), OS: hpCurrentOS()},
		Harnesses:    harnesses,
		Capabilities: capabilities,
		Summary:      summary,
		StoreError:   storeErrPtr,
		Root:         opts.Root,
	}
}

func hpApplyManual(cur hpResult, st hpStoredResult, declared, detState string) hpResult {
	if detState == hpDetNotInstalled || detState == hpDetInconclusive {
		return cur
	}
	if st.Status == "not-applicable" && declared != "not-applicable" {
		cur.Evidence += " Stored manual not-applicable ignored: the catalog does not declare this cell not-applicable."
		return cur
	}
	ev := st.Evidence
	if cur.Attestation == "auto" || cur.Attestation == "declared" {
		reason := cur.Evidence
		if len(reason) > 240 {
			reason = reason[:240] + "..."
		}
		ev += fmt.Sprintf(" [manual override of %s %s: %s]", cur.Attestation, cur.Status, reason)
	}
	return hpResult{
		Status:        st.Status,
		Evidence:      ev,
		LastCheckedAt: st.LastCheckedAt,
		Attestation:   "manual",
		Source:        st.Source,
	}
}

type hpTally struct {
	full, partial, none, planned, unknown, notApplicable int
}

func (t *hpTally) add(status string) {
	switch status {
	case "full":
		t.full++
	case "partial":
		t.partial++
	case "none":
		t.none++
	case "planned":
		t.planned++
	case "not-applicable":
		t.notApplicable++
	default:
		t.unknown++
	}
}

type hpScore struct {
	num, den       float64
	coreGaps       int
	harnessLimited int
}

func hpCellStatus(cap hpCapability, hid string) string {
	if cell := cap.Results[hid]; cell != nil {
		return cell.Status
	}
	return "unknown"
}

func (sc *hpScore) add(cap hpCapability, t *hpTally) {
	weight := 1.0
	if cap.Severity == "core" {
		weight = 2.0
	}
	capHasGap := false
	for _, hid := range hpHarnessOrder {
		if sc.addCell(cap, hid, weight, t) {
			capHasGap = true
		}
	}
	if cap.Severity == "core" && capHasGap {
		sc.coreGaps++
	}
}

func (sc *hpScore) addCell(cap hpCapability, hid string, weight float64, t *hpTally) bool {
	status := hpCellStatus(cap, hid)
	t.add(status)
	if status == "not-applicable" {
		return false
	}
	sc.den += weight
	limited := (status == "partial" || status == "none") && cap.GapOwner[hid] == "harness"
	if limited {
		sc.harnessLimited++
	}
	sc.num += hpCellCredit(status, limited) * weight
	return !limited && (status == "none" || status == "planned" || status == "unknown")
}

func hpCellCredit(status string, harnessLimited bool) float64 {
	switch {
	case status == "full" || harnessLimited:
		return 1
	case status == "partial":
		return 0.5
	}
	return 0
}

func hpSummarize(caps []hpCapability) hpSummary {
	var t hpTally
	var sc hpScore
	for _, cap := range caps {
		sc.add(cap, &t)
	}
	score := 0
	if sc.den != 0 {
		score = int(sc.num*100/sc.den + 0.5)
	}
	return hpSummary{
		NotInstalled:   []string{},
		Inconclusive:   []string{},
		FullCoverage:   sc.den > 0 && sc.num == sc.den,
		Total:          t.full + t.partial + t.none + t.planned + t.unknown,
		Full:           t.full,
		Partial:        t.partial,
		None:           t.none,
		Planned:        t.planned,
		Unknown:        t.unknown,
		NotApplicable:  t.notApplicable,
		CoreGaps:       sc.coreGaps,
		ParityScore:    score,
		HarnessLimited: sc.harnessLimited,
	}
}

type hpAttestRequest struct {
	CapabilityID string `json:"capabilityId"`
	HarnessID    string `json:"harnessId"`
	Status       string `json:"status"`
	Evidence     string `json:"evidence"`
}

func hpCatalogDeclared(capID, hid string) string {
	for _, e := range hpCatalog {
		if e.id == capID {
			return e.support[hid]
		}
	}
	return ""
}

func hpValidStatus(s string) bool {
	switch s {
	case "full", "partial", "none", "planned", "unknown", "not-applicable":
		return true
	}
	return false
}

func hpRecordAttestation(req hpAttestRequest) error {
	if !hpCatalogSet[req.CapabilityID] {
		return fmt.Errorf("unknown capabilityId: %s", req.CapabilityID)
	}
	if !hpHarnessSet[req.HarnessID] {
		return fmt.Errorf("unknown harnessId: %s", req.HarnessID)
	}
	if !hpValidStatus(req.Status) {
		return fmt.Errorf("invalid status: %s", req.Status)
	}
	if req.Status == "not-applicable" && hpCatalogDeclared(req.CapabilityID, req.HarnessID) != "not-applicable" {
		return fmt.Errorf("not-applicable is rejected: the catalog does not declare %s@%s not-applicable", req.CapabilityID, req.HarnessID)
	}
	store, _ := hpLoadStore()
	if store.Attestations == nil {
		store.Attestations = map[string]hpStoredResult{}
	}
	ev := strings.TrimSpace(req.Evidence)
	if ev == "" {
		ev = "Manually attested."
	}
	store.Attestations[hpAttestKey(req.CapabilityID, req.HarnessID)] = hpStoredResult{
		Status:        req.Status,
		Evidence:      ev,
		LastCheckedAt: time.Now().UnixMilli(),
		Source:        ppCurrentHostID(),
	}
	return hpSaveStore(store)
}

func (r *Router) registerWorkspaceHarnessParity() {
	r.mux.HandleFunc("GET /api/json/workspace/harness-parity", r.handleJSONWorkspaceHarnessParity)
	r.mux.HandleFunc("POST /api/json/workspace/harness-parity/run", r.postJSONWorkspaceHarnessParityRun)
	r.mux.HandleFunc("POST /api/json/workspace/harness-parity/attest", r.postJSONWorkspaceHarnessParityAttest)
}

func hpRequestRoot(req *http.Request) (string, error) {
	raw := strings.TrimSpace(req.URL.Query().Get("root"))
	if raw == "" {
		return "", nil
	}
	return miscResolveWorkspaceRoot(raw)
}

func hpEvalFromRules(rules []db.Rule) hpEvalFunc {
	ev := tokenomicsEvaluatorFor(rules)
	return func(tool string, input []byte) (string, string) {
		decision, ruleID, _ := ev.evaluate(tool, json.RawMessage(input))
		return decision, ruleID
	}
}

func (r *Router) hpOpts(root string) hpSnapOpts {
	life := r.tokenomicsCtx()
	opts := hpSnapOpts{Root: root, DB: r.db, Ctx: life, Memo: &r.hpMemo}
	if r.db != nil {
		ctx, cancel := context.WithTimeout(life, 2*time.Second)
		defer cancel()
		if rules, err := r.db.ListRules(ctx); err == nil {
			opts.Eval = hpEvalFromRules(rules)
		}
	}
	return opts
}

func (r *Router) hpBuild(root string) hpResponse {
	return hpBuildSnapshotWith(r.hpOpts(root))
}

func hpCanonicalRoot(root string) string {
	if root != "" {
		return root
	}
	if abs, err := miscResolveWorkspaceRoot(""); err == nil {
		return abs
	}
	return ""
}

func (r *Router) hpSnapshot(root string, fresh bool) (hpResponse, bool) {
	root = hpCanonicalRoot(root)
	life, ok := r.tokenomicsEnter()
	if !ok {
		if fresh {
			return hpResponse{}, false
		}
		return r.hpCache.peek(root)
	}
	defer life.wg.Done()
	if fresh {
		r.hpCache.invalidate()
		r.hpMemo.invalidate()
		return r.hpBuild(root), true
	}
	return r.hpCache.doSWR(root, func() hpResponse { return r.hpBuild(root) }, r.hpSpawn), true
}

func (r *Router) hpSnapshotWithin(wait time.Duration) (snap hpResponse, ready bool) {
	type result struct{ snap hpResponse }
	ch := make(chan result, 1)
	go func() {
		s, _ := r.hpSnapshot("", false)
		ch <- result{s}
	}()
	t := time.NewTimer(wait)
	defer t.Stop()
	select {
	case v := <-ch:
		return v.snap, true
	case <-t.C:
		return hpResponse{}, false
	}
}

func hpWriteStopping(w http.ResponseWriter) {
	writeError(w, http.StatusServiceUnavailable, "server is stopping")
}

func (r *Router) hpSpawn(fn func()) bool {
	return r.tokenomicsGo(func(context.Context) { fn() })
}

func (r *Router) handleJSONWorkspaceHarnessParity(w http.ResponseWriter, req *http.Request) {
	root, err := hpRequestRoot(req)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	snapshot, ok := r.hpSnapshot(root, false)
	if !ok {
		hpWriteStopping(w)
		return
	}
	w.Header().Set("Cache-Control", "private, no-cache")
	body, err := json.Marshal(snapshot)
	if err != nil {
		http.Error(w, "Internal Server Error", http.StatusInternalServerError)
		return
	}
	writeConditionalBody(w, req, body, hpSnapshotTagBody(body))
}

var (
	hpDurationKeyRE  = lazyRe(`"durationMs":\d+`)
	hpDurationTextRE = lazyRe(`\b\d+ ms\b`)
	hpManualClockRE  = lazyRe(`"lastCheckedAt":(\d+,"attestation":"manual")`)
)

func hpSnapshotTagBody(body []byte) []byte {
	tag := hpManualClockRE().ReplaceAll(body, []byte(`"manualCheckedAt":$1`))
	tag = etagSnapshotTagBody(tag)
	tag = hpDurationKeyRE().ReplaceAll(tag, []byte(`"durationMs":0`))
	return hpDurationTextRE().ReplaceAll(tag, []byte("0 ms"))
}

func (r *Router) postJSONWorkspaceHarnessParityRun(w http.ResponseWriter, req *http.Request) {
	var body struct {
		CapabilityIDs []string `json:"capabilityIds"`
		HarnessIDs    []string `json:"harnessIds"`
	}
	if req.Body != nil {
		_ = readJSONBody(req, &body)
	}
	root, err := hpRequestRoot(req)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	snapshot, ok := r.hpSnapshot(root, true)
	if !ok {
		hpWriteStopping(w)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":         true,
		"ran":        "harness-parity",
		"harnessIds": body.HarnessIDs,
		"snapshot":   snapshot,
	})
}

func (r *Router) postJSONWorkspaceHarnessParityAttest(w http.ResponseWriter, req *http.Request) {
	var body hpAttestRequest
	if err := readJSONBody(req, &body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	root, err := hpRequestRoot(req)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if r.tokenomicsClosed() {
		hpWriteStopping(w)
		return
	}
	if err := hpRecordAttestation(body); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	snapshot, ok := r.hpSnapshot(root, true)
	if !ok {
		hpWriteStopping(w)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "snapshot": snapshot})
}
