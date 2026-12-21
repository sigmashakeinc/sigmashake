package server

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"os"
	"runtime"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/config"
	"github.com/sigmashakeinc/ssg-go/internal/remote"
	"github.com/sigmashakeinc/ssg-go/internal/resourcelimit"
	"github.com/sigmashakeinc/ssg-go/internal/terminal"
)

const remoteSettingsSchemaVersion = 1

func (r *Router) registerRemoteSettings() {
	r.mux.HandleFunc("GET /api/remote/settings", r.handleRemoteSettings)
}

type remoteWeakens struct {
	Values    []string `json:"values,omitempty"`
	To        *bool    `json:"to,omitempty"`
	Direction string   `json:"direction,omitempty"`
}

type remoteSettingWrite struct {
	Method string         `json:"method"`
	Path   string         `json:"path"`
	Body   map[string]any `json:"body"`
}

type remoteSettingRow struct { //goperf:ignore GP001 wire key order
	Key             string              `json:"key"`
	Title           string              `json:"title"`
	Help            string              `json:"help"`
	Type            string              `json:"type"`
	Options         []string            `json:"options,omitempty"`
	Min             *float64            `json:"min,omitempty"`
	Max             *float64            `json:"max,omitempty"`
	Unit            string              `json:"unit,omitempty"`
	Value           any                 `json:"value,omitempty"`
	Present         *bool               `json:"present,omitempty"`
	Source          string              `json:"source,omitempty"`
	EnvOverride     string              `json:"envOverride,omitempty"`
	Safety          string              `json:"safety"`
	WeakensWhen     *remoteWeakens      `json:"weakensWhen,omitempty"`
	Writable        bool                `json:"writable"`
	ReadOnlyReason  string              `json:"readOnlyReason,omitempty"`
	HardenOnly      bool                `json:"hardenOnly"`
	Write           *remoteSettingWrite `json:"write,omitempty"`
	RestartRequired bool                `json:"restartRequired"`
}

type remoteSettingGroup struct {
	ID       string             `json:"id"`
	Title    string             `json:"title"`
	Order    int                `json:"order"`
	Settings []remoteSettingRow `json:"settings"`
}

type remoteSettingDef struct {
	group string
	row   remoteSettingRow
	env   string
	read  func(*Router) any
	has   func() bool
	write func(*Router) *remoteSettingWrite
}

var remoteSettingGroups = []struct {
	id, title string
}{
	{"governance-core", "Governance"},
	{"approvals", "Approvals and auto-accept"},
	{"terminal", "Terminal"},
	{"spend-limits", "Spend and limits"},
	{"workspace", "Workspace"},
	{"host-managed", "Managed on the host"},
	{"secrets", "Secrets and keys"},
}

func fptr(v float64) *float64 { return &v }
func bptr(v bool) *bool       { return &v }

func wr(method, path string, body map[string]any) func(*Router) *remoteSettingWrite {
	return func(*Router) *remoteSettingWrite {
		return &remoteSettingWrite{Method: method, Path: path, Body: body}
	}
}

func boolRow(key, title, help string) remoteSettingRow {
	return remoteSettingRow{Key: key, Title: title, Help: help, Type: "bool"}
}

func enumRow(key, title, help string, options ...string) remoteSettingRow {
	return remoteSettingRow{Key: key, Title: title, Help: help, Type: "enum", Options: options}
}

func withWeakens(row remoteSettingRow, w remoteWeakens) remoteSettingRow {
	row.WeakensWhen = &w
	return row
}

func hardenOnly(row remoteSettingRow) remoteSettingRow {
	row.HardenOnly = true
	return row
}

func readOnlyRow(row remoteSettingRow, reason string) remoteSettingRow {
	row.ReadOnlyReason = reason
	return row
}

func guardEnabled(r *Router, mem bool) bool {
	if mem {
		return r.memoryGuard != nil && r.memoryGuard.IsEnabled()
	}
	return r.configGuard != nil && r.configGuard.IsEnabled()
}

func guardModeOf(r *Router, mem bool) string {
	if mem {
		return string(r.memoryGuard.GetMode())
	}
	return string(r.configGuard.GetMode())
}

func claudeSettingsValue(pick func(settings claudeSettingsLite) any) func(*Router) any {
	return func(*Router) any {
		s, err := claudeAccountStoreFunc().Settings()
		if err != nil {
			return nil
		}
		return pick(claudeSettingsLite{AutoSwitch: s.AutoSwitch, WatchdogRepair: s.WatchdogRepair})
	}
}

type claudeSettingsLite struct {
	AutoSwitch     bool
	WatchdogRepair *bool
}

var remoteSettingDefs = []remoteSettingDef{
	{group: "governance-core",
		row: withWeakens(enumRow("mode", "Enforcement mode",
			"on blocks and asks. soft, audit and off let more calls through.", "on", "soft", "audit", "off"),
			remoteWeakens{Values: []string{"soft", "audit", "off"}}),
		read:  func(*Router) any { return evalModeReadState().Mode },
		write: wr("POST", "/api/json/mode", map[string]any{"mode": "$value"})},
	{group: "governance-core",
		row: enumRow("ask_mode", "Ask handler",
			"Where an ASK decision is shown: native dialog, terminal or dashboard.", "native", "tty", "dashboard"),
		read:  func(*Router) any { return evalModeReadAskMode(evalModeAskConfigPath()) },
		write: wr("POST", "/api/json/ask-mode", map[string]any{"mode": "$value"})},
	{group: "governance-core",
		row:   boolRow("session_banner", "Session banner", "Show the governance banner when a session starts."),
		env:   "SSG_SESSION_BANNER",
		read:  func(*Router) any { return sessionBannerReadEnabled(evalModeDashboardConfigPath()) },
		write: wr("POST", "/api/json/session-banner", map[string]any{"enabled": "$value"})},
	{group: "governance-core",
		row: withWeakens(boolRow("sleep_mode", "Sleep mode",
			"Arm the unattended rule layers. Disarm turns them off."), remoteWeakens{To: bptr(false)}),
		read:  func(*Router) any { return sleepModeEffectiveState(time.Now().UnixMilli()).Active },
		write: wr("POST", "/api/json/sleep-mode", map[string]any{"enabled": "$value"})},
	{group: "governance-core",
		row: hardenOnly(withWeakens(boolRow("self_protection", "Self-protection",
			"Rules that stop an agent from changing ssg itself. You can turn it on here. Turn it off on the host."),
			remoteWeakens{To: bptr(false)})),
		read:  func(r *Router) any { return selfProtReadState(r.rulesDir()).Enabled },
		write: wr("POST", "/api/json/self-protection", map[string]any{"enabled": "$value"})},
	{group: "governance-core",
		row: withWeakens(boolRow("rule_write_enforcement", "Rule-write enforcement",
			"Block rule edits that bypass the rule tools. Turning it off asks you to confirm."),
			remoteWeakens{To: bptr(false)}),
		env:   "SSG_RULE_WRITE_ENFORCEMENT",
		read:  func(*Router) any { return rulesReadWriteEnforcement() },
		write: wr("POST", "/api/json/rule-write-enforcement", map[string]any{"enforced": "$value"})},
	{group: "governance-core",
		row: withWeakens(boolRow("config_guard_enabled", "Config guard",
			"Watch the config files of AI agents. Turning it off asks you to confirm."),
			remoteWeakens{To: bptr(false)}),
		read:  func(r *Router) any { return guardEnabled(r, false) },
		write: wr("POST", "/api/config-guard/enabled", map[string]any{"enabled": "$value"})},
	{group: "governance-core",
		row: hardenOnly(withWeakens(enumRow("config_guard_mode", "Config guard mode",
			"prevent blocks a change. detect only reports it.", "detect", "prevent"),
			remoteWeakens{Values: []string{"detect"}})),
		read:  func(r *Router) any { return guardModeOf(r, false) },
		write: wr("POST", "/api/config-guard/mode", map[string]any{"mode": "$value"})},
	{group: "governance-core",
		row: withWeakens(boolRow("memory_guard_enabled", "Memory guard",
			"Watch the memory files of AI agents. Turning it off asks you to confirm."),
			remoteWeakens{To: bptr(false)}),
		read:  func(r *Router) any { return guardEnabled(r, true) },
		write: wr("POST", "/api/memory-guard/enabled", map[string]any{"enabled": "$value"})},
	{group: "governance-core",
		row: hardenOnly(withWeakens(enumRow("memory_guard_mode", "Memory guard mode",
			"prevent blocks a change. detect only reports it.", "detect", "prevent"),
			remoteWeakens{Values: []string{"detect"}})),
		read:  func(r *Router) any { return guardModeOf(r, true) },
		write: wr("POST", "/api/memory-guard/mode", map[string]any{"mode": "$value"})},

	{group: "approvals",
		row: withWeakens(boolRow("auto_accept", "Auto-accept (all sessions)",
			"Let the engine answer prompts in all sessions."), remoteWeakens{To: bptr(true)}),
		read:  func(r *Router) any { return r.acceptEngine != nil && r.acceptEngine.Store().Enabled() },
		write: wr("PUT", "/api/terminal/accept", map[string]any{"enabled": "$value"})},

	{group: "terminal",
		row: boolRow("restore_policy", "Restore sessions on start",
			"Bring terminal sessions back when the host starts."),
		read:  func(r *Router) any { return r.termHub != nil && r.termHub.AutoRestore() },
		write: wr("PUT", "/api/terminal/restore-policy", map[string]any{"autoRestore": "$value"})},
	{group: "terminal",
		row: withWeakens(boolRow("terminal_eval", "Evaluate terminal commands",
			"Evaluate the shell commands of terminal agents with ssg."), remoteWeakens{To: bptr(false)}),
		read: func(*Router) any {
			if v, ok := terminalPrefsEvalValue().(bool); ok {
				return v
			}
			return false
		},
		write: wr("PUT", "/api/terminal/prefs", map[string]any{"ssg_eval_terminal": "$value"})},
	{group: "terminal",
		row:   boolRow("claude_auto_switch", "Switch account at a limit", "Switch to another Claude account when a limit is hit."),
		read:  claudeSettingsValue(func(s claudeSettingsLite) any { return s.AutoSwitch }),
		write: wr("PUT", "/api/terminal/claude-accounts/settings", map[string]any{"autoSwitch": "$value"})},
	{group: "terminal",
		row: boolRow("claude_watchdog_repair", "Watchdog repair", "Let the watchdog type continue into a stalled Claude pane."),
		env: "SSG_TERMINAL_WATCHDOG_REPAIR",
		read: claudeSettingsValue(func(s claudeSettingsLite) any {
			return !terminal.WatchdogRepairEnvOff() && (s.WatchdogRepair == nil || *s.WatchdogRepair)
		}),
		write: wr("PUT", "/api/terminal/claude-accounts/settings", map[string]any{"watchdogRepair": "$value"})},
	{group: "terminal",
		row:   boolRow("voice_enabled", "Voice (speech to speech)", "Offer the speech-to-speech transport."),
		read:  func(*Router) any { return voiceStore.Get().Enabled },
		write: wr("POST", "/api/voice/s2s/settings", map[string]any{"enabled": "$value"})},

	{group: "spend-limits",
		row: withWeakens(enumRow("budget_mode", "Spend limit mode",
			"off turns the limits off. monitor, warn and enforce react to spend.", "off", "monitor", "warn", "enforce"),
			remoteWeakens{Values: []string{"off"}}),
		read:  func(*Router) any { return budgetReadConfig().Mode },
		write: wr("POST", "/api/json/budget", map[string]any{"mode": "$value"})},
	{group: "spend-limits",
		row: func() remoteSettingRow {
			r := remoteSettingRow{Key: "budget_warn_at_pct", Title: "Spend warning point",
				Help: "Warn at this share of a cap.", Type: "float", Min: fptr(0.01), Max: fptr(1), Unit: "fraction"}
			return r
		}(),
		read:  func(*Router) any { return budgetReadConfig().WarnAtPct },
		write: wr("POST", "/api/json/budget", map[string]any{"warnAtPct": "$value"})},
	{group: "spend-limits",
		row: remoteSettingRow{Key: "resource_memory_limit_mb", Title: "Daemon memory limit",
			Help: "0 means no limit. The daemon reads it at the next start.", Type: "int", Min: fptr(0), Unit: "MB", RestartRequired: true},
		env:  "SSG_MEMORY_LIMIT_MB",
		read: func(*Router) any { c, _ := resourcelimit.Load(); return c.MemoryLimitMB },
		write: func(*Router) *remoteSettingWrite {
			c, _ := resourcelimit.Load()
			return &remoteSettingWrite{Method: "POST", Path: "/api/json/resource-limits",
				Body: map[string]any{"memoryLimitMB": "$value", "cpuPercent": c.CPUPercent}}
		}},
	{group: "spend-limits",
		row: remoteSettingRow{Key: "resource_cpu_percent", Title: "Daemon CPU limit",
			Help: "0 means no limit. The daemon reads it at the next start.", Type: "int", Min: fptr(0), Max: fptr(100), Unit: "%", RestartRequired: true},
		env:  "SSG_CPU_PERCENT",
		read: func(*Router) any { c, _ := resourcelimit.Load(); return c.CPUPercent },
		write: func(*Router) *remoteSettingWrite {
			c, _ := resourcelimit.Load()
			return &remoteSettingWrite{Method: "POST", Path: "/api/json/resource-limits",
				Body: map[string]any{"memoryLimitMB": c.MemoryLimitMB, "cpuPercent": "$value"}}
		}},
	{group: "spend-limits",
		row: remoteSettingRow{Key: "limits_cpu_pct", Title: "CPU breach threshold",
			Help: "Report a breach above this daemon CPU share.", Type: "float", Min: fptr(0), Max: fptr(100), Unit: "%"},
		env:   "SSG_CPU_LIMIT",
		read:  func(*Router) any { return statsLoadLimitsConfig().CPULimitPct },
		write: wr("POST", "/api/json/limits", map[string]any{"cpu_limit_pct": "$value"})},
	{group: "spend-limits",
		row: remoteSettingRow{Key: "limits_memory_mb", Title: "Memory breach threshold",
			Help: "Report a breach above this daemon memory use.", Type: "float", Min: fptr(1), Unit: "MB"},
		env:   "SSG_MEMORY_LIMIT",
		read:  func(*Router) any { return statsLoadLimitsConfig().MemoryLimitMB },
		write: wr("POST", "/api/json/limits", map[string]any{"memory_limit_mb": "$value"})},
	{group: "spend-limits",
		row:   enumRow("limits_breach_action", "Breach action", "What the daemon does on a breach.", "warn", "log"),
		read:  func(*Router) any { return statsLoadLimitsConfig().BreachAction },
		write: wr("POST", "/api/json/limits", map[string]any{"breach_action": "$value"})},
	{group: "spend-limits",
		row: withWeakens(remoteSettingRow{Key: "audit_max_rows", Title: "Audit log rows",
			Help: "The audit log rotates above this row count.", Type: "int",
			Min: fptr(auditLimitMaxRows.Min), Max: fptr(auditLimitMaxRows.Max)}, remoteWeakens{Direction: "decrease"}),
		read:  func(*Router) any { return auditLoadConfig().MaxRows },
		write: wr("POST", "/api/json/audit-config", map[string]any{"maxRows": "$value"})},
	{group: "spend-limits",
		row: withWeakens(remoteSettingRow{Key: "audit_min_retention_hours", Title: "Audit minimum retention",
			Help: "Keep audit rows at least this long.", Type: "float",
			Min: fptr(auditLimitMinRetention.Min), Max: fptr(auditLimitMinRetention.Max), Unit: "h"},
			remoteWeakens{Direction: "decrease"}),
		read:  func(*Router) any { return auditLoadConfig().MinRetentionHours },
		write: wr("POST", "/api/json/audit-config", map[string]any{"minRetentionHours": "$value"})},

	{group: "workspace",
		row:   enumRow("workspace_mode", "Workspace mode", "The layout of the workspace app.", "stack", "services", "hybrid"),
		read:  func(*Router) any { return wssetReadSettings().Mode },
		write: wr("PUT", "/api/json/workspace/settings", map[string]any{"mode": "$value"})},

	{group: "host-managed",
		row: readOnlyRow(enumRow("guardrails_level", "Guardrails level",
			"Change it on the host with ssg level.", config.GuardrailsLevels...), "cli_only"),
		env:  "SSG_GUARDRAILS_LEVEL",
		read: func(*Router) any { return config.GuardrailsLevel() }},
	{group: "host-managed",
		row: readOnlyRow(enumRow("ask_fallback", "Ask fallback",
			"The decision when no person can answer an ASK.", "allow", "deny"), "cli_only"),
		env:  "SSG_ASK_FALLBACK",
		read: func(*Router) any { return config.AskFallback() }},
	{group: "host-managed",
		row:  readOnlyRow(boolRow("jev_enabled", "Jev assist", "Change it in config.toml on the host."), "cli_only"),
		env:  "SSG_JEV_ASSIST",
		read: func(*Router) any { return config.JevEnabled() }},
	{group: "host-managed",
		row:  readOnlyRow(boolRow("terminal_govern", "Govern terminals", "Change it in config.toml on the host."), "cli_only"),
		read: func(*Router) any { return config.TerminalGoverned() }},
	{group: "host-managed",
		row:  readOnlyRow(boolRow("update_auto", "Automatic updates", "Change it on the host."), "cli_only"),
		env:  "SSG_AUTO_UPDATE",
		read: func(*Router) any { return config.UpdateAutoEnabled() }},
	{group: "host-managed",
		row:  readOnlyRow(enumRow("update_channel", "Update channel", "Change it on the host.", "stable", "unstable"), "cli_only"),
		read: func(*Router) any { return config.UpdateConfiguredChannel() }},
	{group: "host-managed",
		row:  readOnlyRow(boolRow("remote_mode", "Remote mode", "Turn it off on the host. Off here would lock the phone out."), "host_only"),
		read: func(*Router) any { return remote.Enabled() }},

	{group: "secrets",
		row: secretRow("remote_token", "Remote token"),
		has: func() bool { return remote.ReadToken() != "" }},
	{group: "secrets",
		row: secretRow("dashboard_token", "Dashboard token"),
		has: func() bool {
			rec, err := config.ReadDashboardToken()
			return err == nil && rec.Token != ""
		}},
	{group: "secrets", row: secretRow("slack_bot_token", "Slack bot token"),
		has: func() bool { return notifReadFileState(evalModeDashboardConfigPath()).slackBot != "" }},
	{group: "secrets", row: secretRow("slack_app_token", "Slack app token"),
		has: func() bool { return notifReadFileState(evalModeDashboardConfigPath()).slackApp != "" }},
	{group: "secrets", row: secretRow("discord_webhook", "Discord webhook"),
		has: func() bool { return notifReadFileState(evalModeDashboardConfigPath()).discordHook != "" }},
	{group: "secrets", row: secretRow("discord_bot_token", "Discord bot token"),
		has: func() bool { return readDiscordApprovalsConfig(evalModeDashboardConfigPath()).botToken != "" }},
	{group: "secrets", row: secretRow("audit_sink_keys", "Audit sink keys"),
		has: auditSinksHoldAuth},
	{group: "secrets", row: secretRow("chatbridge_tokens", "Chat bridge tokens"),
		has: func() bool {
			cfg, err := chatbridgeLoadConfig("")
			return err == nil && (cfg.Discord.BotToken != "" || cfg.Slack.BotToken != "" || cfg.Slack.AppToken != "")
		}},
	{group: "secrets", row: secretRow("voice_key", "Voice key"),
		has: func() bool { return os.Getenv("NVIDIA_API_KEY") != "" }},
	{group: "secrets",
		row: remoteSettingRow{Key: "fleet_enrolled", Title: "Fleet enrolment", Help: "Manage the enrolment on the host.",
			Type: "bool", Safety: "HOST_ONLY", ReadOnlyReason: "host_only"},
		read: func(*Router) any { return wsfleetReadAgentJwt() != nil }},
}

func auditSinksHoldAuth() bool {
	for _, raw := range auditLoadSinksFile().Sinks {
		var sink struct {
			Auth map[string]any `json:"auth"`
		}
		if json.Unmarshal(raw, &sink) != nil {
			continue
		}
		for _, v := range sink.Auth {
			if str, ok := v.(string); ok && str != "" {
				return true
			}
		}
	}
	return false
}

func secretRow(key, title string) remoteSettingRow {
	return remoteSettingRow{Key: key, Title: title, Help: "The value is never sent.",
		Type: "string", Safety: "SECRET", ReadOnlyReason: "secret"}
}

func (d remoteSettingDef) build(r *Router) remoteSettingRow {
	row := d.row
	row.Source = "file"
	if d.has != nil {
		row.Present = bptr(d.has())
		row.Source = ""
		return row
	}
	if row.Safety == "" {
		row.Safety = "SAFE"
		if row.WeakensWhen != nil {
			row.Safety = "WEAKENING"
		}
	}
	if d.read != nil {
		row.Value = d.read(r)
	}
	switch {
	case d.env != "" && os.Getenv(d.env) != "":
		row.Source, row.EnvOverride = "env", d.env
		row.ReadOnlyReason = "env_override"
	case d.write != nil && row.ReadOnlyReason == "":
		row.Writable = true
		row.Write = d.write(r)
	}
	return row
}

func (r *Router) remoteSettingsSchema() map[string]any {
	groups := make([]remoteSettingGroup, len(remoteSettingGroups))
	index := map[string]int{}
	for i, g := range remoteSettingGroups {
		groups[i] = remoteSettingGroup{ID: g.id, Title: g.title, Order: i + 1, Settings: []remoteSettingRow{}}
		index[g.id] = i
	}
	type revItem struct {
		Key   string `json:"key"`
		Value any    `json:"value"`
	}
	var rev []revItem
	for _, d := range remoteSettingDefs {
		row := d.build(r)
		i := index[d.group]
		groups[i].Settings = append(groups[i].Settings, row)
		if row.Safety != "SECRET" {
			rev = append(rev, revItem{row.Key, row.Value})
		}
	}
	revJSON, _ := json.Marshal(rev)
	sum := sha256.Sum256(revJSON)
	host, _ := os.Hostname()
	return map[string]any{
		"schemaVersion": remoteSettingsSchemaVersion,
		"host":          map[string]any{"name": host, "os": runtime.GOOS, "ssgVersion": r.version},
		"rev":           hex.EncodeToString(sum[:]),
		"groups":        groups,
	}
}

func (r *Router) handleRemoteSettings(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, r.remoteSettingsSchema())
}
