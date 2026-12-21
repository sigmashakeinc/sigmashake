package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/config"
	"github.com/sigmashakeinc/ssg-go/internal/configguard"
	"github.com/sigmashakeinc/ssg-go/internal/mode"
	"github.com/sigmashakeinc/ssg-go/internal/resourcelimit"
)

type sfpStatus string

const (
	sfpFull          sfpStatus = "full"
	sfpPartial       sfpStatus = "partial"
	sfpNone          sfpStatus = "none"
	sfpUnknown       sfpStatus = "unknown"
	sfpNotApplicable sfpStatus = "not-applicable"
)

type sfpProbe struct {
	Detail        string
	Present       bool
	Enforced      bool
	NotApplicable bool
	Unknown       bool
}

type sfpResult struct {
	Status        sfpStatus `json:"status"`
	Evidence      string    `json:"evidence"`
	LastCheckedAt int64     `json:"lastCheckedAt"`
	Attestation   string    `json:"attestation"`
	Source        string    `json:"source"`
}

func sfpClassify(id string, probe sfpProbe, now int64) sfpResult {
	const source = "ssg-feature-live-probe"
	const attestation = "auto"

	if probe.Unknown {
		return sfpResult{
			Status:        sfpUnknown,
			Evidence:      "Per-host live probe for '" + id + "' is not yet implemented in the Go port: " + probe.Detail,
			LastCheckedAt: now,
			Attestation:   attestation,
			Source:        source,
		}
	}
	if probe.NotApplicable {
		return sfpResult{
			Status:        sfpNotApplicable,
			Evidence:      "Per-host live probe for '" + id + "': " + probe.Detail,
			LastCheckedAt: now,
			Attestation:   attestation,
			Source:        source,
		}
	}

	var status sfpStatus
	var verdict string
	switch {
	case !probe.Present:
		status = sfpNone
		verdict = "the capability is absent on this host"
	case probe.Enforced:
		status = sfpFull
		verdict = "the capability is present and actively enforced on this host"
	default:
		status = sfpPartial
		verdict = "the mechanism is present but not currently configured/enforced on this host"
	}

	return sfpResult{
		Status:        status,
		Evidence:      "Per-host live probe for '" + id + "' found that " + verdict + ": " + probe.Detail,
		LastCheckedAt: now,
		Attestation:   attestation,
		Source:        source,
	}
}

func sfpProbeConfigGuard(watcher *configguard.Watcher) sfpProbe {
	h := watcher.Health()
	return sfpProbe{
		Present:  true,
		Enforced: h.Enabled,
		Detail: "configguard.Watcher.Health(): enabled=" + sfpBoolStr(h.Enabled) +
			", status=" + string(h.Status) + ", protectedFileCount=" + itoaSfp(h.ProtectedFileCount),
	}
}

func sfpProbeMemoryGuard(watcher *configguard.Watcher) sfpProbe {
	h := watcher.Health()
	return sfpProbe{
		Present:  true,
		Enforced: h.Enabled,
		Detail: "configguard.Watcher.Health() (memory): enabled=" + sfpBoolStr(h.Enabled) +
			", status=" + string(h.Status) + ", protectedFileCount=" + itoaSfp(h.ProtectedFileCount),
	}
}

func sfpProbeEvalMode() sfpProbe {
	m := mode.Effective()
	valid := mode.Valid(m)
	return sfpProbe{
		Present:  true,
		Enforced: valid,
		Detail:   "mode.Effective(): mode=" + m,
	}
}

func sfpProbeResourceLimits() sfpProbe {
	cfg, err := resourcelimit.Load()
	if err != nil {
		return sfpProbe{
			Present:  true,
			Enforced: false,
			Detail:   "resourcelimit.Load() returned an error (falls back to defaults): " + err.Error(),
		}
	}
	enforced := cfg.CPUPercent > 0 || cfg.MemoryLimitMB > 0
	return sfpProbe{
		Present:  true,
		Enforced: enforced,
		Detail: "resourcelimit.Load(): cpuPercent=" + itoaSfp(cfg.CPUPercent) +
			", memoryLimitMB=" + itoaSfp(cfg.MemoryLimitMB),
	}
}

func sfpProbeSelfProtect(r *Router) sfpProbe {
	state := selfProtReadState(r.rulesDir())
	return sfpProbe{
		Present:  state.Present,
		Enforced: state.Present && state.Enabled,
		Detail:   fmt.Sprintf("selfProtReadState(): present=%v, enabled=%v", state.Present, state.Enabled),
	}
}

func sfpProbePluginDeploy() sfpProbe {
	loaded, _ := pluginsScan()
	enabledCount := 0
	for _, p := range loaded {
		if p.install.Enabled {
			enabledCount++
		}
	}
	return sfpProbe{
		Present:  true,
		Enforced: len(loaded) > 0 && enabledCount > 0,
		Detail:   fmt.Sprintf("pluginsScan(): %d installed, %d enabled", len(loaded), enabledCount),
	}
}

func sfpCountAutopilotRuleBlocks(text string) int {
	count := 0
	for _, line := range strings.Split(text, "\n") {
		if strings.HasPrefix(line, "rule ") || strings.HasPrefix(line, "rule\t") {
			count++
		}
	}
	return count
}

func sfpProbeApprovalsAutopilot(r *Router) sfpProbe {
	path := filepath.Join(r.rulesDir(), "autopilot.rules")
	data, err := os.ReadFile(path)
	if err != nil {
		return sfpProbe{
			Present:  true,
			Enforced: false,
			Detail:   fmt.Sprintf("writeAutopilotRule() mechanism exists but %s is absent — no always-allow/always-deny decision has been made on this host yet", path),
		}
	}
	ruleCount := sfpCountAutopilotRuleBlocks(string(data))
	return sfpProbe{
		Present:  true,
		Enforced: ruleCount > 0,
		Detail:   fmt.Sprintf("%s exists with %d rule block(s)", path, ruleCount),
	}
}

func sfpProbeRulePacks() sfpProbe {
	installs := hubFlattenInstalls()
	if len(installs) == 0 {
		return sfpProbe{
			Present:  true,
			Enforced: false,
			Detail:   "hubFlattenInstalls(): 0 hub rule-packs installed on this host",
		}
	}
	inSync := 0
	for _, i := range installs {
		if i.InSync {
			inSync++
		}
	}
	return sfpProbe{
		Present:  true,
		Enforced: inSync == len(installs),
		Detail:   fmt.Sprintf("hubFlattenInstalls(): %d installed, %d in sync with disk", len(installs), inSync),
	}
}

func sfpProbeRuleWriteLock() sfpProbe {
	enforced := config.HookRuleWriteEnforcement()
	return sfpProbe{
		Present:  true,
		Enforced: enforced,
		Detail:   fmt.Sprintf("config.HookRuleWriteEnforcement()=%v", enforced),
	}
}

func sfpProbeAuditSinks() sfpProbe {
	f := auditLoadSinksFile()
	return sfpProbe{
		Present:  true,
		Enforced: len(f.Sinks) > 0,
		Detail:   fmt.Sprintf("auditLoadSinksFile(): %d sink(s) configured", len(f.Sinks)),
	}
}

func sfpCapsHaveAny(c budgetCaps) bool {
	return c.SessionUsd != nil || c.HourlyUsd != nil || c.DailyUsd != nil || c.WeeklyUsd != nil || c.MonthlyUsd != nil ||
		c.SessionCalls != nil || c.HourlyCalls != nil || c.DailyCalls != nil || c.WeeklyCalls != nil || c.MonthlyCalls != nil
}

func sfpProbeSpendingLimits() sfpProbe {
	cfg := budgetReadConfig()
	globalHasCap := sfpCapsHaveAny(cfg.Global)
	enforced := cfg.Mode != "off" && globalHasCap
	return sfpProbe{
		Present:  true,
		Enforced: enforced,
		Detail:   fmt.Sprintf("budgetReadConfig(): mode=%s, globalHasCap=%v", cfg.Mode, globalHasCap),
	}
}

func sfpProbeNetworkAllowlist(r *Router, ctx context.Context) sfpProbe {
	entries := r.allowlistCollectEntries(ctx)
	domainAllows := 0
	for _, e := range entries {
		if e.Kind == "domain" && e.Enabled {
			domainAllows++
		}
	}
	return sfpProbe{
		Present:  true,
		Enforced: domainAllows > 0,
		Detail:   fmt.Sprintf("allowlistCollectEntries(): %d total entries, %d enabled domain allow rule(s)", len(entries), domainAllows),
	}
}

func RunSsgFeatureAutoProbes(r *Router, ctx context.Context) map[string]sfpResult {
	now := time.Now().UnixMilli()
	probes := map[string]sfpProbe{
		"config-guard":        sfpProbeConfigGuard(r.configGuard),
		"memory-guard":        sfpProbeMemoryGuard(r.memoryGuard),
		"self-protect":        sfpProbeSelfProtect(r),
		"plugin-deploy":       sfpProbePluginDeploy(),
		"eval-mode":           sfpProbeEvalMode(),
		"approvals-autopilot": sfpProbeApprovalsAutopilot(r),
		"rule-packs":          sfpProbeRulePacks(),
		"rule-write-lock":     sfpProbeRuleWriteLock(),
		"audit-sinks":         sfpProbeAuditSinks(),
		"spending-limits":     sfpProbeSpendingLimits(),
		"resource-limits":     sfpProbeResourceLimits(),
		"network-allowlist":   sfpProbeNetworkAllowlist(r, ctx),
	}

	out := make(map[string]sfpResult, len(probes))
	for id, p := range probes {
		out[id] = sfpClassify(id, p, now)
	}
	return out
}

func sfpBoolStr(b bool) string {
	if b {
		return "true"
	}
	return "false"
}

func itoaSfp(n int) string {
	if n == 0 {
		return "0"
	}
	neg := n < 0
	if neg {
		n = -n
	}
	var buf [20]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	if neg {
		i--
		buf[i] = '-'
	}
	return string(buf[i:])
}

type sfpCatalogEntry struct {
	ID           string `json:"id"`
	Label        string `json:"label"`
	Category     string `json:"category"`
	Description  string `json:"description"`
	Severity     string `json:"severity"`
	Distribution string `json:"distribution"`
	Reference    string `json:"reference,omitempty"`
	Verification string `json:"verification"`
}

var sfpCatalog = []sfpCatalogEntry{
	{"config-guard", "Config file guard", "guard",
		"SSG's ConfigGuard watches harness config files for unauthorized changes. Fleet management lets an operator push a canonical config snapshot and receive drift alerts across all enrolled hosts.",
		"core", "both",
		"Fleet GET /fleet/hosts/:id/ssg/config-guard returns {enabled, watchedPaths[], lastDriftAt}; POST /fleet/hosts/:id/ssg/config-guard/enforce pushes the baseline config and confirms ConfigGuard is active (probe via GET /api/json/config-guard-files).",
		"sigmashake-gov/src/server/handlers/core.ts getJsonConfigGuardFiles"},
	{"memory-guard", "Memory / context guard", "guard",
		"MemoryGuard protects ~/.claude/CLAUDE.md and agent-context files from unauthorized injection. Fleet management lets an operator audit the protected files list and push a policy update to all hosts.",
		"core", "both",
		"Fleet GET /fleet/hosts/:id/ssg/memory-guard returns {enabled, protectedPaths[], lastCheckAt}; POST /fleet/hosts/:id/ssg/memory-guard/enforce pushes the protected_paths list and confirms the daemon has reloaded it.",
		"sigmashake-gov/docs/memory-guard.md"},
	{"self-protect", "Self-protection mode", "guard",
		"SSG's self-protection mode (SSG_SELF_PROTECT) prevents agents from disabling or modifying SSG's own hooks. Fleet management lets an operator verify and enable self-protection remotely across all hosts.",
		"core", "both",
		"Fleet GET /fleet/hosts/:id/ssg/self-protect returns {enabled, level}; POST /fleet/hosts/:id/ssg/self-protect/enforce sets the level and confirms via re-read that the daemon env reflects SSG_SELF_PROTECT.",
		"sigmashake-gov/src/server/handlers/core.ts getJsonSelfProtection"},
	{"plugin-deploy", "Plugin distribution and lifecycle", "plugin",
		"SSG plugins are installed per host. Fleet management lets an operator push a plugin bundle to all enrolled hosts in one operation and confirm the installed version matches the fleet-pinned version.",
		"enhanced", "both",
		"Fleet GET /fleet/hosts/:id/ssg/plugins returns [{id, version, enabled}]; POST /fleet/hosts/:id/ssg/plugins/install body {id, version} triggers daemon POST /api/json/plugins/install and polls GET /api/json/plugins until the target version appears.",
		"sigmashake-gov/src/server/handlers/core.ts (plugins group)"},
	{"eval-mode", "Eval mode (ask / allow / deny)", "mode",
		"The SSG daemon eval mode controls how governance decisions are surfaced. Fleet management lets an operator set or read the eval mode across all enrolled hosts.",
		"core", "both",
		"Fleet GET /fleet/hosts/:id/ssg/mode returns {mode, locked}; POST /fleet/hosts/:id/ssg/mode body {mode, lock?:true} calls daemon POST /api/json/mode; confirm via re-read.",
		"sigmashake-gov/src/server/handlers/core.ts getJsonMode / postJsonMode"},
	{"approvals-autopilot", "Approvals autopilot (always-allow / always-deny)", "mode",
		"The autopilot table records permanent allow/deny decisions for tool-call patterns. Fleet management lets an operator push a canonical autopilot table to all hosts.",
		"enhanced", "push",
		"Fleet POST /fleet/hosts/:id/ssg/autopilot/sync body {alwaysAllow:[...], alwaysDeny:[...]} pushes the canonical table; confirm by calling daemon GET /api/json/approvals and asserting the pushed patterns appear.",
		"sigmashake-gov/src/server/handlers/core.ts postAutopilotAlwaysAllow"},
	{"rule-packs", "Rule-pack distribution", "rules",
		"SSG rule packs are the primary governance artifact. Fleet management lets an operator push a canonical rule pack to all enrolled hosts and verify the running rules match the fleet-pinned set.",
		"core", "bundle",
		"Live per-host probe (gov's probeRulePacks / the Go port's sfpProbeRulePacks, both invoked via classifySsgFeatureHostProbe) reads this host's own ~/.sigmashake/hub-pins.json through flattenHubInstalls(): 'present' once any hub rule pack is installed, 'full' only when every installed pack reports in_sync against the on-disk .rules files. Run 'ssg hub list --json' to see each install's in_sync flag and drift_reason, and 'ssg hub uninstall <ruleset-id> --path=<dir>' to remove an orphaned or drifted install. There is no fleet-side rules/sync push route today; the score reflects only this host's local hub-pins state.",
		"sigmashake-gov/docs/rule-packs.md"},
	{"rule-write-lock", "Rule-write-lock enforcement", "rules",
		"The rule-write-lock (SSG_RULE_WRITE_LOCK) prevents unauthorized modification of .rules files. Fleet management lets an operator enable or tighten the lock across all hosts.",
		"core", "bundle",
		"Fleet GET /fleet/hosts/:id/ssg/rule-write-lock returns {level}; POST /fleet/hosts/:id/ssg/rule-write-lock body {level} calls daemon POST /api/json/rule-write-enforcement; confirm via re-read.",
		"sigmashake-gov/src/server/handlers/core.ts getJsonRuleWriteEnforcement"},
	{"audit-sinks", "Audit-log SIEM sink configuration", "audit",
		"SSG forwards its audit log to SIEM sinks. Fleet management lets an operator push the canonical sink list to all enrolled hosts and confirm each host is forwarding to the expected endpoints.",
		"enhanced", "bundle",
		"Fleet POST /fleet/hosts/:id/ssg/audit-sinks/sync body {sinks:[{url,format,secret?}]} calls daemon POST /api/json/audit-sinks for each sink and confirms via GET /api/json/audit-sinks the list matches.",
		"sigmashake-gov/src/server/handlers/core.ts (audit sinks group)"},
	{"spending-limits", "Spending / token-budget limits", "limits",
		"SSG's per-session and per-period spending limits cap agent tool calls. Fleet management lets an operator push a canonical limits policy to all enrolled hosts.",
		"enhanced", "push",
		"Fleet GET /fleet/hosts/:id/ssg/limits returns {perSessionToolCalls, perPeriodTokens, ...}; POST /fleet/hosts/:id/ssg/limits calls daemon POST /api/json/limits; confirm via re-read.",
		"sigmashake-gov/src/server/handlers/core.ts getJsonLimits / postJsonLimits"},
	{"resource-limits", "Resource-cap / eval-rate limits", "limits",
		"SSG supports hard caps on eval throughput to prevent runaway agentic loops. Fleet management lets an operator read and set these caps remotely across all enrolled hosts.",
		"enhanced", "push",
		"Fleet GET /fleet/hosts/:id/ssg/resource-limits returns {maxEvalsPerSec, maxQueueDepth, ...}; POST /fleet/hosts/:id/ssg/resource-limits pushes updated caps; confirm via daemon GET /api/json/daemon-status.",
		"sigmashake-gov/src/server/handlers/core.ts getJsonDaemonMetrics"},
	{"network-allowlist", "Network egress allow/deny list", "network",
		"SSG governs agent network egress via WebFetch/WebSearch deny rules and the allowed-domains mirror. Fleet management lets an operator push a canonical allowlist to all enrolled hosts.",
		"core", "push",
		"Fleet POST /fleet/hosts/:id/ssg/network/allowlist/sync body {domains:[]} calls daemon POST /api/allowed-domains/webfetch for each domain; confirm via GET /api/json/rules that matching ALLOW rules are present.",
		"sigmashake-gov/src/server/handlers/core.ts (allowed-domains group)"},
}

type sfpCatalogRow struct {
	ID           string    `json:"id"`
	Label        string    `json:"label"`
	Category     string    `json:"category"`
	Description  string    `json:"description"`
	Severity     string    `json:"severity"`
	Distribution string    `json:"distribution"`
	Reference    string    `json:"reference,omitempty"`
	Verification string    `json:"verification"`
	Result       sfpResult `json:"result"`
}

type sfpSnapshot struct {
	GeneratedAt int64           `json:"generatedAt"`
	Source      string          `json:"source"`
	Features    []sfpCatalogRow `json:"features"`
	StoreError  *string         `json:"storeError"`
}

const sfpStoreRel = "ssg-feature-parity.json"

func sfpStorePath() string { return filepath.Join(miscHome(), ".sigmashake", sfpStoreRel) }

func sfpPersistSnapshot(snapshot sfpSnapshot) string {
	path := sfpStorePath()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return "failed to create ~/.sigmashake: " + err.Error()
	}
	data, err := json.MarshalIndent(snapshot, "", "  ")
	if err != nil {
		return "failed to encode ssg-feature-parity.json: " + err.Error()
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		return "failed to write ssg-feature-parity.json: " + err.Error()
	}
	return ""
}

func sfpBuildSnapshot(r *Router, ctx context.Context) sfpSnapshot {
	results := RunSsgFeatureAutoProbes(r, ctx)
	generatedAt := time.Now().UnixMilli()

	features := make([]sfpCatalogRow, 0, len(sfpCatalog))
	for _, entry := range sfpCatalog {
		result := results[entry.ID]
		features = append(features, sfpCatalogRow{
			ID:           entry.ID,
			Label:        entry.Label,
			Category:     entry.Category,
			Description:  entry.Description,
			Severity:     entry.Severity,
			Distribution: entry.Distribution,
			Reference:    entry.Reference,
			Verification: entry.Verification,
			Result:       result,
		})
	}

	snapshot := sfpSnapshot{
		GeneratedAt: generatedAt,
		Source:      "live",
		Features:    features,
		StoreError:  nil,
	}
	if werr := sfpPersistSnapshot(snapshot); werr != "" {
		snapshot.StoreError = &werr
	}
	return snapshot
}

func (r *Router) registerWorkspaceSsgFeatureParity() {
	r.mux.HandleFunc("GET /api/json/workspace/ssg-feature-parity", r.handleJSONWorkspaceSsgFeatureParity)
	r.mux.HandleFunc("POST /api/json/workspace/ssg-feature-parity/run", r.postJSONWorkspaceSsgFeatureParityRun)
}

const sfpBuildTimeout = 30 * time.Second

type sfpBody struct {
	body []byte
	err  error
}

func (r *Router) sfpSharedBody(ctx context.Context) sfpBody {
	build := r.sfpBuild
	if build == nil {
		build = sfpBuildSnapshot
	}
	return routeSnapDo(&r.sfpSnap, "ssg-feature-parity", func() (sfpBody, bool) {
		bctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), sfpBuildTimeout)
		defer cancel()
		data, err := json.Marshal(build(r, bctx))
		return sfpBody{body: data, err: err}, err == nil && bctx.Err() == nil
	})
}

func (r *Router) handleJSONWorkspaceSsgFeatureParity(w http.ResponseWriter, req *http.Request) {
	ans := r.sfpSharedBody(req.Context())
	if ans.err != nil {
		http.Error(w, "Internal Server Error", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Cache-Control", "private, no-cache")
	writeSnapshotConditional(w, req, ans.body)
}

func (r *Router) postJSONWorkspaceSsgFeatureParityRun(w http.ResponseWriter, req *http.Request) {
	r.sfpSnap.invalidate()
	build := r.sfpBuild
	if build == nil {
		build = sfpBuildSnapshot
	}
	snapshot := build(r, req.Context())
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "snapshot": snapshot})
}
