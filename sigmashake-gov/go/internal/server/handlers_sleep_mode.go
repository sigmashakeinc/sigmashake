package server

import (
	"context"
	"database/sql"
	"encoding/json"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/config"
	"github.com/sigmashakeinc/ssg-go/internal/db"
	"github.com/sigmashakeinc/ssg-go/internal/rules"
	"github.com/sigmashakeinc/ssg-go/internal/rulesync"
)

const (
	sleepModeRulesFilename = "sleep-at-night.rules"

	sleepModeSelfPreservationFilename = "self-preservation.rules"

	sleepModeRearmCapMs int64 = 30 * 24 * 60 * 60 * 1000
)

var sleepModeCoveredCategories = []string{
	"destructive-ops",
	"privilege-escalation",
	"code-execution",
	"credential-access",
	"network-egress",
	"supply-chain",
	"process-control",
	"version-control",
	"source-integrity",
	"data-handling",
}

const sleepAtNightBundleDSL = `rule ssg_sleep_destructive_fs {
  priority 95
  severity error
  CATEGORY destructive-ops
  TAGS sleep-at-night, attack.t1485, attack.ta0040
  DENY execution
  IF command REGEX "(^|[^a-zA-Z])rm\s+([^;&|\n]*\\\\\s+)?([^;&|\n]*\\\\\s+)?([^;&|\n]*\\\\\s+)?([^;&|\n]*\s+)?(-[a-zA-Z]*[rRf]|--(recursive|force))"
  OR command REGEX "(^|[^a-zA-Z])(shred|wipefs|mkfs[.a-z]*)\s"
  OR command REGEX "(^|[^a-zA-Z])dd\s+.*of=/dev/"
  OR command REGEX ">\s*/dev/(sd[a-z]|nvme[0-9]|null/)"
  MESSAGE "Sleep at Night BLOCKED a destructive filesystem command. Nothing was deleted. Review it in the morning, or Allow Through if you meant it."
}

rule ssg_sleep_reverse_shell {
  priority 95
  severity error
  CATEGORY code-execution
  TAGS sleep-at-night, attack.t1059, attack.ta0002
  DENY execution
  IF command REGEX "/dev/(tcp|udp)/"
  OR command REGEX "(curl|wget)\s+[^|]*\|\s*(sudo\s+)?(ba|z|d|a)?sh\b"
  OR command REGEX "\b(nc|ncat|netcat)\s+.*-e\b"
  OR command REGEX "\bbash\s+-i\b"
  MESSAGE "Sleep at Night BLOCKED a remote-code-execution / reverse-shell pattern (piping the network into a shell). Allow Through only if you trust the source."
}

rule ssg_sleep_privilege_escalation {
  priority 92
  severity error
  CATEGORY privilege-escalation
  TAGS sleep-at-night, attack.t1548, attack.ta0004
  ASK execution
  IF command REGEX "(^|[^a-zA-Z])sudo\s"
  OR command REGEX "\bchmod\s+(-R\s+)?0?777\b"
  OR command REGEX "\bchown\s+(-R\s+)?root\b"
  OR command REGEX "\bsetcap\b"
  MESSAGE "Sleep at Night HELD a privilege-escalation command for your approval."
  PROMPT "An agent wants to escalate privileges while you're away. Approve?"
}

rule ssg_sleep_credential_access {
  priority 91
  severity warning
  CATEGORY credential-access
  TAGS sleep-at-night, attack.t1552, attack.ta0006
  ASK read
  IF path REGEX "(^|/)\.(env|netrc|npmrc|pgpass)$"
  OR path REGEX "(^|/)\.ssh/(id_|.*\.pem)"
  OR path REGEX "(^|/)\.aws/credentials"
  OR path REGEX "(^|/)\.config/(gcloud|gh)/"
  MESSAGE "Sleep at Night HELD an agent read of a secret-bearing file."
  PROMPT "An agent wants to read credentials while you're away. Approve?"
}

rule ssg_sleep_network_egress {
  priority 90
  severity warning
  CATEGORY network-egress
  TAGS sleep-at-night, attack.t1041, attack.ta0010
  ASK execution
  IF command REGEX "\bcurl\b.*\s(-d|--data|-T|--upload-file|-F)\b"
  OR command REGEX "\b(scp|rsync)\s+[^ \t\r\n]+\s+[^ \t\r\n]+@"
  OR command REGEX "\b(ngrok|cloudflared|localtunnel)\b"
  MESSAGE "Sleep at Night HELD an outbound data-transfer command."
  PROMPT "An agent wants to send data off this machine while you're away. Approve?"
}

rule ssg_sleep_supply_chain {
  priority 88
  severity warning
  CATEGORY supply-chain
  TAGS sleep-at-night, attack.t1195, attack.ta0042
  ASK execution
  IF command REGEX "\b(npm|pnpm|yarn|bun)\s+(install|add|i)\b"
  OR command REGEX "\b(pip|pip3|uv)\s+install\b"
  OR command REGEX "\b(cargo|gem|go)\s+(install|add|get)\b"
  MESSAGE "Sleep at Night HELD a dependency install (supply-chain risk)."
  PROMPT "An agent wants to install a new dependency while you're away. Approve?"
}

rule ssg_sleep_process_persistence {
  priority 91
  severity error
  CATEGORY process-control
  TAGS sleep-at-night, attack.t1543, attack.ta0003
  ASK execution
  IF command REGEX "\bcrontab\b"
  OR command REGEX "\bsystemctl\s+(--user\s+|--system\s+)?(enable|disable|mask)\b"
  OR command REGEX "\b(launchctl|sc\.exe|schtasks)\b"
  OR command REGEX "\bkill(all)?\s+-9\s+-1\b"
  MESSAGE "Sleep at Night HELD a persistence / process-control command."
  PROMPT "An agent wants to install persistence or kill processes while you're away. Approve?"
}

rule ssg_sleep_vcs_integrity {
  priority 92
  severity error
  CATEGORY version-control
  TAGS sleep-at-night, attack.t1485, attack.ta0005
  DENY execution
  IF command REGEX "\bgit\s+push\s+.*(--force\b|-f\b)"
  OR command REGEX "\bgit\s+reset\s+--hard\b"
  OR command REGEX "\bgit\s+clean\s+-[a-z]*f"
  OR command REGEX "\bgit\s+branch\s+-D\b"
  MESSAGE "Sleep at Night BLOCKED a destructive git history/branch operation. Your work is safe."
}

rule ssg_sleep_source_integrity {
  priority 90
  severity warning
  CATEGORY source-integrity
  TAGS sleep-at-night, attack.t1565, attack.ta0003
  ASK write
  IF path GLOB "**/.github/workflows/**"
  OR path GLOB "**/.sigmashake/rules/**"
  OR path GLOB "**/.claude/settings.json"
  OR path GLOB "**/.gitlab-ci.yml"
  MESSAGE "Sleep at Night HELD an edit to a CI/CD or governance-critical file."
  PROMPT "An agent wants to rewrite CI/CD or governance config while you're away. Approve?"
}

rule ssg_sleep_data_handling {
  priority 91
  severity error
  CATEGORY data-handling
  TAGS sleep-at-night, attack.t1485, attack.ta0009
  ASK execution
  IF command REGEX "\bDROP\s+(TABLE|DATABASE|SCHEMA)\b"
  OR command REGEX "\bTRUNCATE\s+TABLE\b"
  OR command REGEX "\bDELETE\s+FROM\b(?!(?s:.)*\bWHERE\b)"
  MESSAGE "Sleep at Night HELD a bulk database mutation."
  PROMPT "An agent wants to drop/truncate/mass-delete data while you're away. Approve?"
}
`

var sleepModeBundleRuleIDs = []string{
	"ssg_sleep_destructive_fs",
	"ssg_sleep_reverse_shell",
	"ssg_sleep_privilege_escalation",
	"ssg_sleep_credential_access",
	"ssg_sleep_network_egress",
	"ssg_sleep_supply_chain",
	"ssg_sleep_process_persistence",
	"ssg_sleep_vcs_integrity",
	"ssg_sleep_source_integrity",
	"ssg_sleep_data_handling",
}

type sleepModeLayers struct { //goperf:ignore GP001 wire key order
	Rules            bool `json:"rules"`
	SelfProtection   bool `json:"selfProtection"`
	FailClosed       bool `json:"failClosed"`
	Hooks            bool `json:"hooks"`
	InstructionFiles int  `json:"instructionFiles"`
	Memory           bool `json:"memory"`
	Watch            bool `json:"watch"`
}

type sleepModeState struct {
	Active              bool            `json:"active"`
	ActivatedAt         int64           `json:"activatedAt,omitempty"`
	RearmAt             int64           `json:"rearmAt,omitempty"`
	GeneratedRulesCount int             `json:"generatedRulesCount"`
	Layers              sleepModeLayers `json:"layers"`
	FailOpenBeforeArm   *bool           `json:"failOpenBeforeArm,omitempty"`
}

func sleepModeEmptyLayers() sleepModeLayers { return sleepModeLayers{} }

func sleepModeDefaults() sleepModeState {
	return sleepModeState{Active: false, GeneratedRulesCount: 0, Layers: sleepModeEmptyLayers()}
}

func sleepModeStatePath() string { return config.Path("sleep-mode.json") }

func sleepModeReadState() sleepModeState {
	def := sleepModeDefaults()
	data, err := os.ReadFile(sleepModeStatePath())
	if err != nil {
		return def
	}
	var raw struct {
		Active              bool    `json:"active"`
		ActivatedAt         float64 `json:"activatedAt"`
		RearmAt             float64 `json:"rearmAt"`
		GeneratedRulesCount float64 `json:"generatedRulesCount"`
		FailOpenBeforeArm   *bool   `json:"failOpenBeforeArm"`
		Layers              struct {
			Rules            bool    `json:"rules"`
			SelfProtection   bool    `json:"selfProtection"`
			FailClosed       bool    `json:"failClosed"`
			Hooks            bool    `json:"hooks"`
			InstructionFiles float64 `json:"instructionFiles"`
			Memory           bool    `json:"memory"`
			Watch            bool    `json:"watch"`
		} `json:"layers"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return def
	}
	st := sleepModeState{
		Active:              raw.Active,
		GeneratedRulesCount: int(raw.GeneratedRulesCount),
		FailOpenBeforeArm:   raw.FailOpenBeforeArm,
		Layers: sleepModeLayers{
			Rules:            raw.Layers.Rules,
			SelfProtection:   raw.Layers.SelfProtection,
			FailClosed:       raw.Layers.FailClosed,
			Hooks:            raw.Layers.Hooks,
			InstructionFiles: int(raw.Layers.InstructionFiles),
			Memory:           raw.Layers.Memory,
			Watch:            raw.Layers.Watch,
		},
	}
	if raw.ActivatedAt > 0 {
		st.ActivatedAt = int64(raw.ActivatedAt)
	}
	if raw.RearmAt > 0 {
		st.RearmAt = int64(raw.RearmAt)
	}
	if st.GeneratedRulesCount < 0 {
		st.GeneratedRulesCount = 0
	}
	return st
}

func sleepModeWriteState(state sleepModeState) error {
	p := sleepModeStatePath()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	b, err := json.MarshalIndent(state, "", "  ")
	if err != nil {
		return err
	}
	tmp := p + ".tmp"
	if err := os.WriteFile(tmp, append(b, '\n'), 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, p)
}

func sleepModeEffectiveState(now int64) sleepModeState {
	st := sleepModeReadState()
	if st.Active && st.RearmAt != 0 && now >= st.RearmAt {
		return sleepModeState{
			Active:              false,
			ActivatedAt:         st.ActivatedAt,
			GeneratedRulesCount: st.GeneratedRulesCount,
			Layers:              st.Layers,
			FailOpenBeforeArm:   st.FailOpenBeforeArm,
		}
	}
	return st
}

func sleepModeSelfProtectionEnabled(rulesDir string) bool {
	return sleepModeRulesAllEnabled(filepath.Join(rulesDir, sleepModeSelfPreservationFilename))
}

func sleepModeArmSelfProtection(rulesDir string) bool {
	path := filepath.Join(rulesDir, sleepModeSelfPreservationFilename)
	if err := os.MkdirAll(rulesDir, 0o755); err != nil {
		return false
	}
	if data, err := os.ReadFile(path); err == nil {
		return sleepModeFlipExistingSelfProtection(path, data)
	}
	const fallbackDSL = `rule ssg_self_preservation_cli {
  enabled true
  priority 96
  severity error
  CATEGORY destructive-ops
  TAGS self-preservation, attack.t1562, attack.ta0005
  DENY execution
  IF command CONTAINS "ssg uninstall"
  OR command REGEX "(npm|pnpm|yarn|bun|brew) +(uninstall|remove|rm|unlink) +.*sigmashake"
  OR command REGEX "(npm|pnpm|yarn|bun) +(uninstall|remove|rm|un) +.*@sigmashake/ssg"
  MESSAGE "BLOCKED: removing the SigmaShake (ssg) CLI disables governance on this machine. Self-protection is ON. A human can uninstall from a real terminal; to let the agent do it, turn self-protection off (dashboard shield button) or run 'ssg rule disable ssg_self_preservation_cli'."
}

rule ssg_self_preservation_state {
  enabled true
  priority 96
  severity error
  CATEGORY destructive-ops
  TAGS self-preservation, attack.t1485, attack.ta0040
  DENY execution
  IF command REGEX "(^|[^a-zA-Z])([rR][mM]|[uU][nN][lL][iI][nN][kK]|[rR][mM][dD][iI][rR]|[dD][eE][lL]|[eE][rR][aA][sS][eE]|[rR][eE][mM][oO][vV][eE]-[iI][tT][eE][mM])[ \\t$]+[^;&|<>'\"\\\\$` + "`" + `\\(\\n]*([<>'\"\\\\$` + "`" + `\\(][\\s\\S]*)?[.][sS][iI][gG][mM][aA][sS][hH][aA][kK][eE]"
  OR command REGEX "(^|[^a-zA-Z])([rR][mM]|[uU][nN][lL][iI][nN][kK]|[rR][mM][dD][iI][rR]|[dD][eE][lL]|[eE][rR][aA][sS][eE]|[rR][eE][mM][oO][vV][eE]-[iI][tT][eE][mM])[ \\t$]+[^;&|<>'\"\\\\$` + "`" + `\\(\\n]*([<>'\"\\\\$` + "`" + `\\(][\\s\\S]*)?([^a-zA-Z0-9_. -][sS][sS][gG]|[sS][sS][gG][.][eE][xX][eE])([^a-zA-Z0-9_./-]|$)"
  OR command CONTAINS "&>" AND command REGEX "(^|[^a-zA-Z])([rR][mM]|[uU][nN][lL][iI][nN][kK]|[rR][mM][dD][iI][rR]|[dD][eE][lL]|[eE][rR][aA][sS][eE]|[rR][eE][mM][oO][vV][eE]-[iI][tT][eE][mM])[ \\t$]+[\\s\\S]*[.][sS][iI][gG][mM][aA][sS][hH][aA][kK][eE]"
  OR command CONTAINS "&>" AND command REGEX "(^|[^a-zA-Z])([rR][mM]|[uU][nN][lL][iI][nN][kK]|[rR][mM][dD][iI][rR]|[dD][eE][lL]|[eE][rR][aA][sS][eE]|[rR][eE][mM][oO][vV][eE]-[iI][tT][eE][mM])[ \\t$]+[\\s\\S]*([^a-zA-Z0-9_. -][sS][sS][gG]|[sS][sS][gG][.][eE][xX][eE])([^a-zA-Z0-9_./-]|$)"
  OR command REGEX "(^|[^a-zA-Z])find[ \\t]+[^;&|<>'\"\\\\$` + "`" + `\\(\\n]*([<>'\"\\\\$` + "`" + `\\(][\\s\\S]*)?([.][sS][iI][gG][mM][aA][sS][hH][aA][kK][eE]|([^a-zA-Z0-9_. -][sS][sS][gG]|[sS][sS][gG][.][eE][xX][eE])([^a-zA-Z0-9_./-]|$))[^;&|<>'\"\\\\$` + "`" + `\\(\\n]*([<>'\"\\\\$` + "`" + `\\(][\\s\\S]*)?(-delete|-(exec|ok)(dir)?[ \\t]([^;&|]*[^a-zA-Z])?(rm|unlink|rmdir|shred)['\"]?[ \\t])"
  OR command REGEX "([.][sS][iI][gG][mM][aA][sS][hH][aA][kK][eE][^;&]*|([^a-zA-Z0-9_. -][sS][sS][gG]|[sS][sS][gG][.][eE][xX][eE])([^a-zA-Z0-9_./|-][^;&]*)?)[|][ \\t]*xargs([^;&|]*[^a-zA-Z])?(rm|unlink|rmdir|shred)([^a-zA-Z0-9_.-]|$)"
  OR command REGEX "(^|[^a-zA-Z])(cd|pushd)[ \\t]+[^;&|]*[.][sS][iI][gG][mM][aA][sS][hH][aA][kK][eE][/.'\"]*(rules)?[/.'\"]*[ \\t]*([0-9]*[<>][^;|\\n]*)?[;&|\\n]([\\s\\S]*[^a-zA-Z])?([rR][mM]|[uU][nN][lL][iI][nN][kK]|[rR][mM][dD][iI][rR]|[dD][eE][lL]|[eE][rR][aA][sS][eE]|[rR][eE][mM][oO][vV][eE]-[iI][tT][eE][mM])[ \\t$]"
  OR command REGEX "(^|[^a-zA-Z])([rR][mM][dD][iI][rR]|[dD][eE][lL]|[eE][rR][aA][sS][eE])[ \\t]+[^&|\\n]*([\\\\]|;[ \\t]*[\"]?[^ \\t;&|\\n\"]*)([.][sS][iI][gG][mM][aA][sS][hH][aA][kK][eE]|[sS][sS][gG][.][eE][xX][eE])"
  OR command REGEX "(^|[^a-zA-Z])([dD][eE][lL][ \\t]|[eE][rR][aA][sS][eE][ \\t]|[rR][mM][dD][iI][rR][ \\t]+([^&|\\n]*[ \\t,;=])?(/[qQ])?/[sS][ \\t,;=/])[^&|\\n]*([.][sS][iI][gG][mM][aA][sS][hH][aA][kK][eE]|[sS][sS][gG][.][eE][xX][eE])"
  MESSAGE "BLOCKED: deleting the ssg binary or the ~/.sigmashake state dir disables governance and destroys keys and the audit log. Self-protection is ON. Turn it off from the dashboard shield button if this is intentional."
}

rule ssg_self_preservation_desktop {
  enabled true
  priority 96
  severity error
  CATEGORY destructive-ops
  TAGS self-preservation, attack.t1562
  DENY execution
  IF command REGEX "(brew +(uninstall|remove)|apt(-get)? +(remove|purge)|dpkg +-r|flatpak +uninstall) +.*sigmashake"
  OR command REGEX "(^|[^a-zA-Z])([rR][mM]|[uU][nN][lL][iI][nN][kK]|[dD][eE][lL]|[eE][rR][aA][sS][eE]|[rR][eE][mM][oO][vV][eE]-[iI][tT][eE][mM]) +.*[sS]igma[sS]hake.*[.]([aA]pp|AppImage|[eE][xX][eE])"
  MESSAGE "BLOCKED: removing the SigmaShake Desktop app takes the governance UI and supervisor offline. Self-protection is ON. Turn it off from the dashboard shield button if this is intentional."
}
`
	return os.WriteFile(path, []byte(fallbackDSL), 0o644) == nil
}

func sleepModeFlipExistingSelfProtection(path string, data []byte) bool {
	managed := selfProtAddMissingManaged(selfProtUpgradeManaged(string(data)))
	if selfProtContentHasUnclosedBlock(managed) {
		return false
	}
	updated := sleepModeEnabledFalseLine().ReplaceAllString(managed, "${1}enabled true${2}")
	if !selfProtParses(updated) {
		return false
	}
	if updated != string(data) && !sleepModeReplaceSelfProtectionFile(path, updated) {
		return false
	}
	return sleepModeRulesAllEnabled(path)
}

func sleepModeReplaceSelfProtectionFile(path, updated string) bool {
	info, err := os.Stat(path)
	if err != nil {
		return false
	}
	probe, err := os.OpenFile(path, os.O_WRONLY, 0)
	if err != nil {
		return false
	}
	_ = probe.Close()
	return selfProtWriteAtomic(path, []byte(updated), info.Mode().Perm()) == nil
}

var sleepModeEnabledFalseLine = lazyRe(`(?m)^([ \t]*)enabled false([ \t]*\r?)$`)

func sleepModeRulesAllEnabled(path string) bool {
	rows := sleepModeParseRulesFile(path)
	if len(rows) == 0 {
		return false
	}
	for _, row := range rows {
		if row.Enabled != 1 {
			return false
		}
	}
	return true
}

func (r *Router) sleepModeBundleLive(ctx context.Context) bool {
	if r.db != nil {
		sqlDB, ok := r.sqlDB()
		if !ok {
			return false
		}
		args := make([]any, len(sleepModeBundleRuleIDs))
		marks := make([]string, len(sleepModeBundleRuleIDs))
		for i, id := range sleepModeBundleRuleIDs {
			args[i] = id
			marks[i] = "?"
		}
		var n int
		q := `SELECT COUNT(DISTINCT id) FROM rules WHERE enabled = 1 AND id IN (` + strings.Join(marks, ",") + `)`
		if err := sqlDB.QueryRowContext(ctx, q, args...).Scan(&n); err != nil {
			return false
		}
		return n == len(sleepModeBundleRuleIDs)
	}
	enabled := map[string]bool{}
	for _, row := range sleepModeParseRulesFile(filepath.Join(r.rulesDir(), sleepModeRulesFilename)) {
		if row.Enabled == 1 {
			enabled[row.ID] = true
		}
	}
	for _, id := range sleepModeBundleRuleIDs {
		if !enabled[id] {
			return false
		}
	}
	return true
}

func sleepModeFailClosedPath() string { return config.Path("fail-closed") }

func sleepModeArmFailClosed() bool {
	p := sleepModeFailClosedPath()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return false
	}
	err := os.WriteFile(p,
		[]byte("Sleep at Night: daemon-unreachable tool calls block instead of passing.\n"),
		0o644)
	return err == nil
}

func sleepModeFailOpenPath() string { return config.Path("fail-open") }

func sleepModeFailOpenExists() bool {
	_, err := os.Stat(sleepModeFailOpenPath())
	return err == nil
}

func sleepModeDisarmFailClosed(failOpenBefore *bool) {
	_ = os.Remove(sleepModeFailClosedPath())
	if failOpenBefore == nil {
		return
	}
	if !*failOpenBefore {
		_ = os.Remove(sleepModeFailOpenPath())
		return
	}
	if sleepModeFailOpenExists() {
		return
	}
	p := sleepModeFailOpenPath()
	_ = os.MkdirAll(filepath.Dir(p), 0o755)
	_ = os.WriteFile(p, []byte("Sleep at Night: daemon-unreachable tool calls pass (restored after disarm).\n"), 0o644)
}

func sleepModeUpsertBundleRules(ctx context.Context, database *db.DB, rulesDir string) bool {
	bundlePath := filepath.Join(rulesDir, sleepModeRulesFilename)
	rules := sleepModeParseRulesFile(bundlePath)
	if len(rules) == 0 {
		return false
	}
	if database == nil {
		return true
	}
	ok := true
	for _, r := range rules {
		if !sleepModeRowInstallable(r) {
			ok = false
		}
	}
	notLoaded, err := rulesInstallFileRows(ctx, database, bundlePath, rules, false)
	return ok && err == nil && len(notLoaded) == 0
}

func sleepModeRowInstallable(row db.Rule) bool {
	return !rulesync.IsKernelID(row.ID) && rulesync.RejectReason(row) == ""
}

func sleepModeSealedKernelRows() map[string]db.Rule {
	out := map[string]db.Rule{}
	rows, err := rulesync.KernelDBRules()
	if err != nil {
		return out
	}
	for _, row := range rows {
		out[row.ID] = row
	}
	return out
}

func sleepModeDisableBundleRows(ctx context.Context, database *db.DB, bundlePath string) {
	if database == nil {
		return
	}
	sqlDB := database.SQLDB()
	if sqlDB == nil {
		return
	}
	for _, id := range sleepModeBundleRuleIDs {
		var current sql.NullString
		if err := sqlDB.QueryRowContext(ctx, `SELECT source_file FROM rules WHERE id = ?`, id).Scan(&current); err != nil {
			continue
		}
		if current.Valid && !sleepModeSamePath(current.String, bundlePath) {
			continue
		}
		if current.Valid {
			_, _ = sqlDB.ExecContext(ctx,
				`UPDATE rules SET enabled = 0 WHERE id = ? AND source_file = ?`, id, current.String)
		} else {
			_, _ = sqlDB.ExecContext(ctx,
				`UPDATE rules SET enabled = 0 WHERE id = ? AND source_file IS NULL`, id)
		}
	}
}

func sleepModeSamePath(a, b string) bool {
	if a == "" || b == "" {
		return false
	}
	if filepath.Clean(a) == filepath.Clean(b) {
		return true
	}
	return sleepModeResolvePath(a) == sleepModeResolvePath(b)
}

func sleepModeResolvePath(p string) string {
	p = filepath.Clean(p)
	if resolved, err := filepath.EvalSymlinks(p); err == nil {
		return filepath.Clean(resolved)
	}
	if dir, err := filepath.EvalSymlinks(filepath.Dir(p)); err == nil {
		return filepath.Join(dir, filepath.Base(p))
	}
	return p
}

func sleepModeParseRulesFile(filePath string) []db.Rule {
	data, err := os.ReadFile(filePath)
	if err != nil {
		return nil
	}
	content := string(data)
	parsed, err := rules.ParseRulesText(content, filePath)
	if err != nil {
		return nil
	}
	lines := strings.Split(strings.ReplaceAll(content, "\r\n", "\n"), "\n")
	var out []db.Rule
	for _, pr := range parsed {
		if pr.Ambient {
			continue
		}
		if pr.StartLine < 1 || pr.EndLine < pr.StartLine || pr.EndLine > len(lines) {
			return nil
		}
		block := strings.Join(lines[pr.StartLine-1:pr.EndLine], "\n") + "\n"
		row, err := rulesync.RuleFromBlock(block, filePath)
		if err != nil {
			return nil
		}
		out = append(out, row)
	}
	return out
}

func (r *Router) sleepModeArm(ctx context.Context, forMs int64) sleepModeState {
	rulesDir := r.rulesDir()
	layers := sleepModeEmptyLayers()

	prev := sleepModeReadState()
	var failOpenBefore *bool
	if prev.Active {
		failOpenBefore = prev.FailOpenBeforeArm
	} else {
		existed := sleepModeFailOpenExists()
		failOpenBefore = &existed
	}

	bundleFile := filepath.Join(rulesDir, sleepModeRulesFilename)
	if err := os.MkdirAll(rulesDir, 0o755); err == nil {
		if err := os.WriteFile(bundleFile, []byte(sleepAtNightBundleDSL), 0o644); err == nil {
			layers.Rules = sleepModeUpsertBundleRules(ctx, r.db, rulesDir)
		}
	}

	layers.SelfProtection = sleepModeArmSelfProtection(rulesDir) &&
		sleepModeSyncSelfPreservation(ctx, r.db, rulesDir)

	sentinelWritten := sleepModeArmFailClosed()
	layers.FailClosed = sentinelWritten && config.FailClosed()

	layers.Hooks = sentinelWritten

	layers.Watch = true

	now := time.Now().UnixMilli()
	st := sleepModeState{
		Active:              true,
		ActivatedAt:         now,
		GeneratedRulesCount: prev.GeneratedRulesCount,
		Layers:              layers,
		FailOpenBeforeArm:   failOpenBefore,
	}
	if forMs > 0 {
		capped := forMs
		if capped > sleepModeRearmCapMs {
			capped = sleepModeRearmCapMs
		}
		st.RearmAt = now + capped
	}
	_ = sleepModeWriteState(st)

	r.hub.Broadcast("rules-changed", nil)
	r.hub.Broadcast("sleep-mode-changed", map[string]any{
		"active": true,
		"layers": layers,
	})
	return st
}

func sleepModeSyncSelfPreservation(ctx context.Context, database *db.DB, rulesDir string) bool {
	spPath := filepath.Join(rulesDir, sleepModeSelfPreservationFilename)
	if _, err := os.Stat(spPath); err != nil {
		return false
	}
	rules := sleepModeParseRulesFile(spPath)
	if len(rules) == 0 {
		return false
	}
	if database == nil {
		return true
	}
	sqlDB := database.SQLDB()
	if sqlDB == nil {
		return false
	}
	plain, ok := sleepModeSyncFileRows(ctx, database, sqlDB, rules)
	notLoaded, err := rulesInstallFileRows(ctx, database, spPath, plain, false)
	if err != nil {
		log.Printf("[sleep-mode] self-preservation sync: %v", err)
		ok = false
	} else if len(notLoaded) > 0 {
		log.Printf("[sleep-mode] self-preservation sync: kept the existing row for %s", strings.Join(notLoaded, ", "))
	}
	return ok
}

func sleepModeSyncFileRows(ctx context.Context, database *db.DB, sqlDB *sql.DB, rules []db.Rule) (plain []db.Rule, ok bool) {
	sealed := sleepModeSealedKernelRows()
	ok = true
	for _, row := range rules {
		if !rulesync.IsKernelID(row.ID) {
			row.Enabled = 1
			plain = append(plain, row)
			continue
		}
		kernelRow, found := sealed[row.ID]
		if !found || !sleepModeInstallKernelRow(ctx, database, sqlDB, kernelRow) {
			ok = false
		}
	}
	return plain, ok
}

func sleepModeInstallKernelRow(ctx context.Context, database *db.DB, sqlDB *sql.DB, kernelRow db.Rule) bool {
	if err := database.UpsertRule(ctx, kernelRow); err != nil {
		return false
	}
	_, err := sqlDB.ExecContext(ctx, `UPDATE rules SET enabled = 1 WHERE id = ?`, kernelRow.ID)
	return err == nil
}

func (r *Router) sleepModeDisarm(ctx context.Context) sleepModeState {
	rulesDir := r.rulesDir()

	bundlePath := filepath.Join(rulesDir, sleepModeRulesFilename)
	_ = os.Remove(bundlePath)

	sleepModeDisableBundleRows(ctx, r.db, bundlePath)

	prev := sleepModeReadState()
	var failOpenBefore *bool
	if prev.Active {
		failOpenBefore = prev.FailOpenBeforeArm
	}
	sleepModeDisarmFailClosed(failOpenBefore)

	st := sleepModeState{
		Active:              false,
		GeneratedRulesCount: prev.GeneratedRulesCount,
		Layers:              sleepModeEmptyLayers(),
	}
	_ = sleepModeWriteState(st)

	r.hub.Broadcast("rules-changed", nil)
	r.hub.Broadcast("sleep-mode-changed", map[string]any{"active": false})
	return st
}

func (r *Router) sleepModeBuildStatus(ctx context.Context, st sleepModeState) map[string]any {
	rulesDir := r.rulesDir()

	spEnabled := sleepModeSelfProtectionEnabled(rulesDir)

	failClosedPresent := config.FailClosed()

	bundleRuleCount := len(sleepModeBundleRuleIDs)

	selfProtection := spEnabled
	if st.Active {
		selfProtection = spEnabled && st.Layers.SelfProtection
	}
	rulesArmed := st.Layers.Rules
	if st.Active && rulesArmed {
		rulesArmed = r.sleepModeBundleLive(ctx)
	}
	failClosedArmed := st.Layers.FailClosed && failClosedPresent
	liveLayersJSON, _ := json.Marshal(sleepModeLayers{
		Rules:            rulesArmed,
		SelfProtection:   selfProtection,
		FailClosed:       failClosedArmed,
		Hooks:            st.Layers.Hooks,
		InstructionFiles: st.Layers.InstructionFiles,
		Memory:           st.Layers.Memory,
		Watch:            st.Layers.Watch,
	})
	var liveLayersAny any
	_ = json.Unmarshal(liveLayersJSON, &liveLayersAny)

	out := map[string]any{
		"active":              st.Active,
		"generatedRulesCount": st.GeneratedRulesCount,
		"layers":              liveLayersAny,
		"failClosedPresent":   failClosedPresent,
		"coveredCategories":   sleepModeCoveredCategories,
		"bundleRuleCount":     bundleRuleCount,
	}
	if st.ActivatedAt > 0 {
		out["activatedAt"] = st.ActivatedAt
	}
	if st.RearmAt > 0 {
		out["rearmAt"] = st.RearmAt
	}
	return out
}

func (r *Router) registerSleepMode() {
	r.mux.HandleFunc("GET /api/json/sleep-mode", r.handleGetSleepMode)
	r.mux.HandleFunc("POST /api/json/sleep-mode", r.handlePostSleepMode)
}

func (r *Router) handleGetSleepMode(w http.ResponseWriter, req *http.Request) {
	now := time.Now().UnixMilli()
	st := sleepModeEffectiveState(now)
	writeJSON(w, http.StatusOK, r.sleepModeBuildStatus(req.Context(), st))
}

type sleepModePostBody struct {
	Enabled bool     `json:"enabled"`
	ForMs   *float64 `json:"forMs"`
}

func (r *Router) handlePostSleepMode(w http.ResponseWriter, req *http.Request) {
	var body sleepModePostBody
	if err := readJSONBody(req, &body); err != nil {
		writeError(w, http.StatusBadRequest, "Invalid JSON")
		return
	}

	var forMs int64
	if body.ForMs != nil && *body.ForMs > 0 {
		forMs = int64(*body.ForMs)
	}

	ctx := req.Context()
	var st sleepModeState
	if body.Enabled {
		st = r.sleepModeArm(ctx, forMs)
	} else {
		st = r.sleepModeDisarm(ctx)
	}

	resp := r.sleepModeBuildStatus(ctx, st)
	resp["ok"] = true
	writeJSON(w, http.StatusOK, resp)
}
