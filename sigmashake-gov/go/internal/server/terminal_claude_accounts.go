package server

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"runtime"
	"strings"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/ccusage"
	"github.com/sigmashakeinc/ssg-go/internal/terminal"
)

const (
	claudeAccountsMaxBody = 4 << 10
	claudeAutoAccount     = "auto"
)

const (
	claudeErrInvalidBody       = "claude_invalid_body"
	claudeErrBodyTooLarge      = "claude_body_too_large"
	claudeErrInvalid           = "claude_account_invalid"
	claudeErrNotFound          = "claude_account_not_found"
	claudeErrExists            = "claude_account_exists"
	claudeErrDefault           = "claude_account_default"
	claudeErrUngoverned        = "claude_account_ungoverned"
	claudeErrDisabled          = "claude_account_disabled"
	claudeErrSignedOut         = "claude_account_signed_out"
	claudeErrCurrent           = "claude_account_current"
	claudeErrNoneAvailable     = "claude_account_none_available"
	claudeErrAgentMismatch     = "claude_account_agent_mismatch"
	claudeErrNotClaude         = "claude_session_not_claude"
	claudeErrNotResumable      = "claude_session_not_resumable"
	claudeErrSwitchBusy        = "claude_switch_in_progress"
	claudeErrNotHeld           = "claude_switch_not_held"
	claudeErrNoAutoWait        = "claude_no_auto_wait"
	claudeErrSwitchFailed      = "claude_switch_failed"
	claudeErrNotForeground     = "claude_not_foreground"
	claudeErrStateUnknown      = "claude_state_unknown"
	claudeErrInferenceRestart  = "claude_inference_restart"
	claudeErrInferenceRefused  = "claude_inference_refused"
	claudeErrInferenceHosted   = "claude_inference_hosted"
	claudeErrHostedUnavailable = "hosted_credits_unavailable"
	claudeErrFailed            = "claude_account_failed"
)

var claudeAccountStoreFunc = terminal.ActiveClaudeAccountStore

func (r *Router) registerTerminalClaudeAccounts() {
	r.mux.HandleFunc("GET /api/terminal/claude-accounts/settings", r.handleClaudeSettingsGet)
	r.mux.HandleFunc("PUT /api/terminal/claude-accounts/settings", r.handleClaudeSettingsPut)
	r.mux.HandleFunc("GET /api/terminal/claude-accounts/usage", r.handleClaudeUsage)
	r.mux.HandleFunc("GET /api/terminal/claude-accounts/activity", r.handleClaudeActivity)
	r.mux.HandleFunc("GET /api/terminal/claude-accounts", r.handleClaudeAccountsList)
	r.mux.HandleFunc("POST /api/terminal/claude-accounts", r.handleClaudeAccountCreate)
	r.mux.HandleFunc("PATCH /api/terminal/claude-accounts/{id}", r.handleClaudeAccountPatch)
	r.mux.HandleFunc("DELETE /api/terminal/claude-accounts/{id}", r.handleClaudeAccountDelete)
	r.mux.HandleFunc("POST /api/terminal/claude-accounts/{id}/login", r.handleClaudeAccountLogin)
	r.mux.HandleFunc("POST /api/terminal/sessions/{id}/claude-account", r.handleTerminalClaudeAccountSwitch)
	r.mux.HandleFunc("DELETE /api/terminal/sessions/{id}/claude-account/hold", r.handleTerminalClaudeAccountSwitchCancel)
	r.mux.HandleFunc("POST /api/terminal/sessions/{id}/claude-account/failover/now", r.handleTerminalClaudeFailoverNow)
	r.mux.HandleFunc("DELETE /api/terminal/sessions/{id}/claude-account/failover", r.handleTerminalClaudeFailoverCancel)
}

type claudeAccountJSON struct { //goperf:ignore GP001 wire key order
	ID             string  `json:"id"`
	Label          string  `json:"label"`
	Enabled        bool    `json:"enabled"`
	Order          int     `json:"order"`
	SignedIn       bool    `json:"signedIn"`
	Email          string  `json:"email,omitempty"`
	Plan           string  `json:"plan,omitempty"`
	Status         string  `json:"status"`
	ExhaustedUntil int64   `json:"exhaustedUntil,omitempty"`
	LastLimitAt    int64   `json:"lastLimitAt,omitempty"`
	LastResort     bool    `json:"lastResort"`
	LimitSource    *string `json:"limitSource"`
}

type claudeUsageJSON struct { //goperf:ignore GP001 wire key order
	ID              string                  `json:"id"`
	Label           string                  `json:"label"`
	Enabled         bool                    `json:"enabled"`
	Order           int                     `json:"order"`
	SignedIn        bool                    `json:"signedIn"`
	Email           string                  `json:"email,omitempty"`
	Plan            string                  `json:"plan,omitempty"`
	UsageKnown      bool                    `json:"usageKnown"`
	SessionPct      *float64                `json:"sessionPct"`
	WeeklyPct       *float64                `json:"weeklyPct"`
	SessionResetsAt *int64                  `json:"sessionResetsAt"`
	WeeklyResetsAt  *int64                  `json:"weeklyResetsAt"`
	ExhaustedUntil  int64                   `json:"exhaustedUntil,omitempty"`
	Status          string                  `json:"status"`
	LimitSource     *string                 `json:"limitSource"`
	UsageFetchedAt  *int64                  `json:"usageFetchedAt"`
	UsageStale      bool                    `json:"usageStale"`
	UsageError      *string                 `json:"usageError"`
	WeeklyLimits    []claudeWeeklyLimitJSON `json:"weeklyLimits"`
	NextPrimeAt     int64                   `json:"nextPrimeAt"`
	LastPrimeAt     int64                   `json:"lastPrimeAt"`
	RebalanceTarget bool                    `json:"rebalanceTarget"`
	LiveSessions    int                     `json:"liveSessions"`
	SessionCap      int                     `json:"sessionCap"`
	AgentBudget     int                     `json:"agentBudget"`
	limitedUntil    int64
}

type claudeStaggerJSON struct {
	Enabled             bool `json:"enabled"`
	GapMinutes          int  `json:"gapMinutes"`
	EffectiveGapMinutes int  `json:"effectiveGapMinutes"`
	EligibleAccounts    int  `json:"eligibleAccounts"`
}

type claudeRebalanceJSON struct {
	Enabled        bool `json:"enabled"`
	WindowMinutes  int  `json:"windowMinutes"`
	MinLeftPct     int  `json:"minLeftPct"`
	SpreadAbovePct int  `json:"spreadAbovePct"`
	PerAccountMax  int  `json:"perAccountMax"`
}

type claudeAgentBudgetJSON struct {
	Enabled bool `json:"enabled"`
	High    int  `json:"high"`
	Mid     int  `json:"mid"`
	Low     int  `json:"low"`
	HighPct int  `json:"highPct"`
	LowPct  int  `json:"lowPct"`
}

type claudeSettingsJSON struct {
	AutoSwitch              bool                              `json:"autoSwitch"`
	ContinuePrompt          string                            `json:"continuePrompt"`
	DefaultAccount          string                            `json:"defaultAccount"`
	Stagger                 claudeStaggerJSON                 `json:"stagger"`
	Rebalance               claudeRebalanceJSON               `json:"rebalance"`
	AgentBudget             claudeAgentBudgetJSON             `json:"agentBudget"`
	Advisor                 string                            `json:"advisor"`
	NewSessionDefaults      terminal.ClaudeNewSessionDefaults `json:"newSessionDefaults"`
	WatchdogRepair          bool                              `json:"watchdogRepair"`
	WatchdogRepairForcedOff bool                              `json:"watchdogRepairForcedOff"`
}

func claudeSettingsView(store *terminal.ClaudeAccountStore, st terminal.ClaudeAccountSettings, now time.Time) (claudeSettingsJSON, error) {
	gap, eligible, err := store.StaggerSummary(now)
	if err != nil {
		return claudeSettingsJSON{}, err
	}
	return claudeSettingsJSON{
		AutoSwitch: st.AutoSwitch, ContinuePrompt: st.ContinuePrompt, DefaultAccount: st.DefaultAccount,
		Stagger:   claudeStaggerJSON{Enabled: st.Stagger.On(), GapMinutes: st.Stagger.GapMinutes, EffectiveGapMinutes: gap, EligibleAccounts: eligible},
		Rebalance: claudeRebalanceJSON{Enabled: st.Rebalance.On(), WindowMinutes: st.Rebalance.WindowMinutes, MinLeftPct: st.Rebalance.MinLeftPct, SpreadAbovePct: st.Rebalance.SpreadAbovePct, PerAccountMax: st.Rebalance.PerAccountMax},
		AgentBudget: claudeAgentBudgetJSON{
			Enabled: st.AgentBudget.On(), High: st.AgentBudget.High, Mid: st.AgentBudget.Mid, Low: st.AgentBudget.Low,
			HighPct: st.AgentBudget.HighPct, LowPct: st.AgentBudget.LowPct,
		},
		NewSessionDefaults:      st.NewSessionDefaults,
		Advisor:                 st.AdvisorValue(),
		WatchdogRepair:          st.WatchdogRepairOn() && !terminal.WatchdogRepairEnvOff(),
		WatchdogRepairForcedOff: terminal.WatchdogRepairEnvOff(),
	}, nil
}

type terminalClaudeFailoverJSON struct { //goperf:ignore GP001 wire key order
	FromAccount        string `json:"fromAccount,omitempty"`
	ToAccount          string `json:"toAccount,omitempty"`
	SwitchedAt         int64  `json:"switchedAt,omitempty"`
	AllExhausted       bool   `json:"allExhausted"`
	NextResetAt        int64  `json:"nextResetAt,omitempty"`
	NextResetAccount   string `json:"nextResetAccount,omitempty"`
	State              string `json:"state,omitempty"`
	Held               bool   `json:"held,omitempty"`
	WaitingSince       int64  `json:"waitingSince,omitempty"`
	NextCheckAt        int64  `json:"nextCheckAt,omitempty"`
	TargetAccount      string `json:"targetAccount,omitempty"`
	WaitReason         string `json:"waitReason,omitempty"`
	WaitBgTasks        int    `json:"waitBgTasks,omitempty"`
	WaitFromAccount    string `json:"waitFromAccount,omitempty"`
	LimitConfirmed     bool   `json:"limitConfirmed,omitempty"`
	Relaunch           bool   `json:"relaunch,omitempty"`
	InputBoxClass      string `json:"inputBoxClass,omitempty"`
	TrustDialogOpen    bool   `json:"trustDialogOpen,omitempty"`
	TrustDialogSince   int64  `json:"trustDialogSince,omitempty"`
	TrustDialogAccount string `json:"trustDialogAccount,omitempty"`
	Switching          bool   `json:"switching,omitempty"`
	LastFailure        string `json:"lastFailure,omitempty"`
	FailedAt           string `json:"failedAt,omitempty"`
	UsageBack          bool   `json:"usageBack,omitempty"`
	UsageBackAt        int64  `json:"usageBackAt,omitempty"`
	ContinueHeld       bool   `json:"continueHeld,omitempty"`
	ContinueHeldSince  int64  `json:"continueHeldSince,omitempty"`
	ContinueHeldReason string `json:"continueHeldReason,omitempty"`
	EpisodeStartedAt   int64  `json:"episodeStartedAt,omitempty"`
	ForceAt            int64  `json:"forceAt,omitempty"`
	ForceInMs          int64  `json:"forceInMs,omitempty"`
	ForceAction        string `json:"forceAction,omitempty"`
	WaitCancelled      bool   `json:"waitCancelled,omitempty"`
	APIFallback        bool   `json:"apiFallback,omitempty"`
	APIFallbackAt      int64  `json:"apiFallbackAt,omitempty"`
	APIBackAt          int64  `json:"apiBackAt,omitempty"`
	APIBackAccount     string `json:"apiBackAccount,omitempty"`
	CredSwitchAt       int64  `json:"credSwitchAt,omitempty"`
	CredFrom           string `json:"credFrom,omitempty"`
	CredTo             string `json:"credTo,omitempty"`
	CredKind           string `json:"credKind,omitempty"`
	CredAllRefused     bool   `json:"credAllRefused,omitempty"`
	CredAllRefusedAt   int64  `json:"credAllRefusedAt,omitempty"`
	CredWaitAt         int64  `json:"credWaitAt,omitempty"`
	CredWaitFrom       string `json:"credWaitFrom,omitempty"`
	CredWaitKind       string `json:"credWaitKind,omitempty"`
}

type terminalClaudeExitedJSON struct {
	At             int64  `json:"at"`
	ConversationID string `json:"conversationId"`
	Reason         string `json:"reason,omitempty"`
}

func fillSessionRestorableJSON(row *terminalSessionJSON, s *terminal.Session) {
	reason := s.RestorableReason()
	row.Restorable = reason != ""
	row.RestorableReason = reason
	if info, ok := s.ClaudeExitedSnapshot(); ok && reason == "claude exited" {
		row.ClaudeExited = &terminalClaudeExitedJSON{At: info.At.UnixMilli(), ConversationID: info.ConversationID, Reason: info.Reason}
	}
}

func maskClaudeAccountLabel(label string) string {
	if !strings.Contains(label, "@") {
		return label
	}
	parts := strings.Split(label, ",")
	for i, part := range parts {
		part = strings.TrimSpace(part)
		if at := strings.LastIndex(part, "@"); at >= 0 {
			first := ""
			for _, r := range part[:at] {
				first = string(r)
				break
			}
			if part[:at] == "•••" {
				first = ""
			}
			part = first + "•••@" + part[at+1:]
		}
		parts[i] = part
	}
	return strings.Join(parts, ", ")
}

func claudeSessionAccountLabel(bound string, labels map[string]string) string {
	id := bound
	if id == "" {
		id = terminal.DefaultClaudeAccountID
	}
	if l, ok := labels[id]; ok {
		return l
	}
	label := ""
	if a, err := claudeAccountStoreFunc().Get(id); err == nil {
		label = a.Label
	}
	labels[id] = label
	return label
}

func fillSessionClaudeJSON(row *terminalSessionJSON, s *terminal.Session, labels map[string]string) {
	row.ClaudeAccount = s.ClaudeAccountSnapshot()
	if row.Agent == "claude" || row.LiveAgent == "claude" {
		row.ClaudeAccountLabel = claudeSessionAccountLabel(row.ClaudeAccount, labels)
	}
	row.AgentOrigin = s.AgentOriginSnapshot()
	fillSessionClaudeHook(row, s)
	if s.ClaudeFailoverEligible() {
		st, err := claudeAccountStoreFunc().Settings()
		row.AutoFailover = err == nil && st.AutoSwitch
	}
	info, ok := s.ClaudeFailoverSnapshot()
	if !ok {
		return
	}
	row.ClaudeFailover = claudeFailoverJSONFrom(info)
}

func fillSessionClaudeHook(row *terminalSessionJSON, s *terminal.Session) {
	hv := s.ClaudeHookViewSnapshot()
	row.HookFresh, row.HookBusy, row.HookBgTasks = hv.Fresh, hv.Busy, hv.BgTasks
	if hv.Fresh && hv.CronsKnown {
		n := hv.Crons
		row.HookCrons, row.HookCronsKnown = &n, true
	}
	row.HookLastEventAt = hv.LastEventAtMs
	row.ClaudeTurnDoneSeq = hv.TurnDoneSeq
}

func claudeFailoverJSONFrom(info terminal.ClaudeFailoverInfo) *terminalClaudeFailoverJSON {
	f := &terminalClaudeFailoverJSON{
		FromAccount:      info.FromAccount,
		ToAccount:        info.ToAccount,
		AllExhausted:     info.AllExhausted,
		NextResetAccount: info.NextResetAccount,
		State:            info.WaitState,
		Held:             info.WaitHeld,
		TargetAccount:    info.WaitTarget,
		WaitReason:       info.WaitReason,
		WaitBgTasks:      info.WaitBgTasks,
		WaitFromAccount:  info.WaitFrom,
		LimitConfirmed:   info.LimitConfirmed,
		Relaunch:         info.WaitRelaunch,
		InputBoxClass:    info.InputBoxClass,
		Switching:        info.Switching,
		LastFailure:      info.LastFailure,
		UsageBack:        info.UsageBack,
		ContinueHeld:     info.ContinueHeld,
		ForceAction:      info.ForceAction,
		WaitCancelled:    info.WaitCancelled,
	}
	if !info.ForceAt.IsZero() {
		f.ForceAt = info.ForceAt.UnixMilli()
		f.ForceInMs = max(f.ForceAt-time.Now().UnixMilli(), 0)
	}
	fillClaudeFailoverHeld(f, info)
	fillClaudeFailoverReport(f, info)
	fillClaudeFailoverAPI(f, info)
	fillClaudeFailoverCred(f, info)
	if !info.SwitchedAt.IsZero() {
		f.SwitchedAt = info.SwitchedAt.UnixMilli()
	}
	if !info.WaitSince.IsZero() {
		f.WaitingSince = info.WaitSince.UnixMilli()
	}
	if !info.WaitNextAt.IsZero() {
		f.NextCheckAt = info.WaitNextAt.UnixMilli()
	}
	if !info.NextResetAt.IsZero() {
		f.NextResetAt = info.NextResetAt.UnixMilli()
	}
	if info.TrustDialogOpen {
		f.TrustDialogOpen, f.TrustDialogAccount = true, info.TrustDialogAccount
		if !info.TrustDialogSince.IsZero() {
			f.TrustDialogSince = info.TrustDialogSince.UnixMilli()
		}
	}
	return f
}

func fillClaudeFailoverAPI(f *terminalClaudeFailoverJSON, info terminal.ClaudeFailoverInfo) {
	if info.APIFallback {
		f.APIFallback = true
		if !info.APIFallbackAt.IsZero() {
			f.APIFallbackAt = info.APIFallbackAt.UnixMilli()
		}
	}
	if !info.APIBackAt.IsZero() {
		f.APIBackAt, f.APIBackAccount = info.APIBackAt.UnixMilli(), info.APIBackAccount
	}
}

func fillClaudeFailoverCred(f *terminalClaudeFailoverJSON, info terminal.ClaudeFailoverInfo) {
	if !info.CredSwitchAt.IsZero() {
		f.CredSwitchAt, f.CredFrom, f.CredTo, f.CredKind = info.CredSwitchAt.UnixMilli(), info.CredFrom, info.CredTo, info.CredKind
	}
	if info.CredAllRefused {
		f.CredAllRefused = true
		if !info.CredAllRefusedAt.IsZero() {
			f.CredAllRefusedAt = info.CredAllRefusedAt.UnixMilli()
		}
	}
	if !info.CredWaitAt.IsZero() {
		f.CredWaitAt, f.CredWaitFrom, f.CredWaitKind = info.CredWaitAt.UnixMilli(), info.CredWaitFrom, info.CredWaitKind
	}
}

func fillClaudeFailoverHeld(f *terminalClaudeFailoverJSON, info terminal.ClaudeFailoverInfo) {
	if info.ContinueHeld && !info.ContinueHeldSince.IsZero() {
		f.ContinueHeldSince = info.ContinueHeldSince.UnixMilli()
	}
	if info.ContinueHeld {
		f.ContinueHeldReason = info.ContinueHeldReason
	}
	if info.UsageBack && !info.UsageBackAt.IsZero() {
		f.UsageBackAt = info.UsageBackAt.UnixMilli()
	}
}

func fillClaudeFailoverReport(f *terminalClaudeFailoverJSON, info terminal.ClaudeFailoverInfo) {
	if !info.FailedAt.IsZero() {
		f.FailedAt = info.FailedAt.UTC().Format(time.RFC3339)
	}
	if !info.EpisodeStartedAt.IsZero() {
		f.EpisodeStartedAt = info.EpisodeStartedAt.UnixMilli()
	}
}

const (
	claudeLimitUsage           = "usage"
	claudeLimitMark            = "mark"
	claudeLimitMarkUnconfirmed = "mark_unconfirmed"
)

func claudeAccountStatus(a terminal.ClaudeAccount, signedIn bool, d ccusage.Detail, nowMs int64) (status string, source *string, heal bool) {
	switch {
	case !a.Enabled:
		return "disabled", nil, false
	case !signedIn:
		return "signed_out", nil, false
	}
	src := func(v string) *string { return &v }
	if until, exhausted := terminal.ClaudeUsageExhausted(d); exhausted && (until.IsZero() || until.UnixMilli() > nowMs) {
		return "limited", src(claudeLimitUsage), false
	}
	if a.ExhaustedUntil <= nowMs {
		return "active", nil, false
	}
	switch {
	case terminal.ClaudeMarkStale(a, d):
		return "active", nil, true
	case d.Known && !d.Stale:
		return "limited", src(claudeLimitMark), false
	}
	return "limited", src(claudeLimitMarkUnconfirmed), false
}

func claudeAccountState(store *terminal.ClaudeAccountStore, a terminal.ClaudeAccount, signedIn bool, d ccusage.Detail, nowMs int64) (terminal.ClaudeAccount, string, *string) {
	status, source, heal := claudeAccountStatus(a, signedIn, d, nowMs)
	if heal {
		if err := store.ClearExhausted(a.ID); err != nil {
			log.Printf("[terminal/claude-accounts] clear stale limit mark of %q: %v", a.ID, err)
		} else {
			a.ExhaustedUntil = 0
		}
	}
	return a, status, source
}

func claudeAccountRow(store *terminal.ClaudeAccountStore, a terminal.ClaudeAccount, nowMs int64) claudeAccountJSON {
	id := store.Identity(a)
	var d ccusage.Detail
	if a.Enabled && id.SignedIn {
		d = store.UsageCached(a)
	}
	a, status, source := claudeAccountState(store, a, id.SignedIn, d, nowMs)
	return claudeAccountJSON{
		ID: a.ID, Label: a.Label, Enabled: a.Enabled, Order: a.Order,
		SignedIn: id.SignedIn, Email: id.Email, Plan: id.Plan,
		Status:         status,
		ExhaustedUntil: a.ExhaustedUntil, LastLimitAt: a.LastLimitAt,
		LastResort: a.LastResort, LimitSource: source,
	}
}

type claudeWeeklyLimitJSON struct {
	Label    string   `json:"label"`
	Pct      *float64 `json:"pct"`
	ResetsAt *int64   `json:"resetsAt"`
	Active   bool     `json:"active"`
}

func claudeWeeklyLimits(d ccusage.Detail, nowMs int64) []claudeWeeklyLimitJSON {
	out := []claudeWeeklyLimitJSON{}
	out = claudeWeeklyAdd(out, "All models", d.SevenDayUtil, d.SevenDayResetsAt)
	out = claudeWeeklyAdd(out, "Opus", d.SevenDayOpusUtil, d.SevenDayOpusResetsAt)
	out = claudeWeeklyAdd(out, "Sonnet", d.SevenDaySonnetUtil, d.SevenDaySonnetResetsAt)
	for _, l := range d.Limits {
		if l.Group != "weekly" {
			continue
		}
		label := l.Model
		if label == "" {
			label = "All models"
		}
		p := l.Percent
		out = claudeWeeklyAdd(out, label, &p, l.ResetsAt)
	}
	for i := range out {
		e := &out[i]
		e.Active = claudeWeeklyActive(e, nowMs)
	}
	return out
}

func claudeWeeklyAdd(out []claudeWeeklyLimitJSON, label string, pct *float64, resets int64) []claudeWeeklyLimitJSON {
	if pct == nil && resets <= 0 {
		return out
	}
	for i := range out {
		if out[i].Label == label {
			claudeWeeklyMerge(&out[i], pct, resets)
			return out
		}
	}
	e := claudeWeeklyLimitJSON{Label: label}
	if pct != nil {
		v := *pct
		e.Pct = &v
	}
	if resets > 0 {
		v := resets
		e.ResetsAt = &v
	}
	return append(out, e)
}

func claudeWeeklyMerge(e *claudeWeeklyLimitJSON, pct *float64, resets int64) {
	if pct != nil && (e.Pct == nil || *pct > *e.Pct) {
		v := *pct
		e.Pct = &v
	}
	if resets > 0 && e.ResetsAt == nil {
		v := resets
		e.ResetsAt = &v
	}
}

func claudeWeeklyActive(e *claudeWeeklyLimitJSON, nowMs int64) bool {
	return e.Pct != nil && *e.Pct >= terminal.ClaudeExhaustedUtil &&
		(e.ResetsAt == nil || *e.ResetsAt > nowMs)
}

func decodeClaudeBody(w http.ResponseWriter, req *http.Request, v any, required bool) bool {
	req.Body = http.MaxBytesReader(w, req.Body, claudeAccountsMaxBody)
	dec := json.NewDecoder(req.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		if errors.Is(err, io.EOF) && !required {
			return true
		}
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			writeTerminalError(w, http.StatusRequestEntityTooLarge, claudeErrBodyTooLarge, "request body too large")
			return false
		}
		writeTerminalError(w, http.StatusBadRequest, claudeErrInvalidBody, "invalid JSON body")
		return false
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		writeTerminalError(w, http.StatusBadRequest, claudeErrInvalidBody, "invalid JSON body: unexpected trailing data")
		return false
	}
	return true
}

type claudeErrorEntry struct {
	target error
	status int
	code   string
}

var claudeErrorTable = []claudeErrorEntry{
	{terminal.ErrClaudeAccountNotFound, http.StatusNotFound, claudeErrNotFound},
	{terminal.ErrClaudeAccountExists, http.StatusConflict, claudeErrExists},
	{terminal.ErrClaudeAccountDefault, http.StatusConflict, claudeErrDefault},
	{terminal.ErrClaudeAccountUngoverned, http.StatusConflict, claudeErrUngoverned},
	{terminal.ErrClaudeAccountInvalid, http.StatusBadRequest, claudeErrInvalid},
	{terminal.ErrClaudeAccountAgent, http.StatusBadRequest, claudeErrAgentMismatch},
	{terminal.ErrClaudeSwitchDisabled, http.StatusConflict, claudeErrDisabled},
	{terminal.ErrClaudeSwitchSignedOut, http.StatusConflict, claudeErrSignedOut},
	{terminal.ErrClaudeSwitchSame, http.StatusConflict, claudeErrCurrent},
	{terminal.ErrClaudeSwitchNotClaude, http.StatusBadRequest, claudeErrNotClaude},
	{terminal.ErrClaudeSwitchNoSession, http.StatusConflict, claudeErrNotResumable},
	{terminal.ErrClaudeSwitchBusy, http.StatusConflict, claudeErrSwitchBusy},
	{terminal.ErrClaudeSwitchNotHeld, http.StatusConflict, claudeErrNotHeld},
	{terminal.ErrClaudeNoAutoWait, http.StatusConflict, claudeErrNoAutoWait},
	{terminal.ErrClaudeNotForeground, http.StatusConflict, claudeErrNotForeground},
	{terminal.ErrClaudeStateUnknown, http.StatusConflict, claudeErrStateUnknown},
	{terminal.ErrInferenceRestart, http.StatusConflict, claudeErrInferenceRestart},
	{terminal.ErrInferenceHostedUnavailable, http.StatusServiceUnavailable, claudeErrHostedUnavailable},
	{terminal.ErrInferenceClaudeHosted, http.StatusConflict, claudeErrInferenceHosted},
	{terminal.ErrClaudeNotExited, http.StatusInternalServerError, claudeErrSwitchFailed},
	{terminal.ErrClaudeSwitchWrongAccount, http.StatusInternalServerError, claudeErrFailed},
}

func claudeErrorLookup(err error) (int, string, bool) {
	for _, e := range claudeErrorTable {
		if errors.Is(err, e.target) {
			return e.status, e.code, true
		}
	}
	var refusal terminal.InferenceRefusal
	if errors.As(err, &refusal) {
		return http.StatusConflict, claudeErrInferenceRefused, true
	}
	return http.StatusInternalServerError, claudeErrFailed, false
}

func claudeErrorStatus(err error) (int, string) {
	status, code, _ := claudeErrorLookup(err)
	return status, code
}

func claudeErrorKnown(err error) bool {
	_, _, known := claudeErrorLookup(err)
	return known
}

func writeClaudeAccountError(w http.ResponseWriter, err error) {
	status, code := claudeErrorStatus(err)
	writeTerminalError(w, status, code, err.Error())
}

func claudePathID(w http.ResponseWriter, req *http.Request) (string, bool) {
	id := req.PathValue("id")
	if !terminal.ValidClaudeAccountID(id) {
		writeTerminalError(w, http.StatusBadRequest, claudeErrInvalid, "invalid claude account id")
		return "", false
	}
	return id, true
}

func (r *Router) handleClaudeAccountsList(w http.ResponseWriter, _ *http.Request) {
	store := claudeAccountStoreFunc()
	accts, err := store.List()
	if err != nil {
		writeClaudeAccountError(w, err)
		return
	}
	settings, err := store.Settings()
	if err != nil {
		writeClaudeAccountError(w, err)
		return
	}
	view, err := claudeSettingsView(store, settings, time.Now())
	if err != nil {
		writeClaudeAccountError(w, err)
		return
	}
	now := time.Now().UnixMilli()
	rows := make([]claudeAccountJSON, 0, len(accts))
	for _, a := range accts {
		rows = append(rows, claudeAccountRow(store, a, now))
	}
	writeJSON(w, http.StatusOK, map[string]any{"accounts": rows, "settings": view})
}

type claudeAccountCreateRequest struct {
	ID    string `json:"id"`
	Label string `json:"label"`
}

func (r *Router) handleClaudeAccountCreate(w http.ResponseWriter, req *http.Request) {
	var body claudeAccountCreateRequest
	if !decodeClaudeBody(w, req, &body, true) {
		return
	}
	if body.ID == claudeAutoAccount {
		writeTerminalError(w, http.StatusBadRequest, claudeErrInvalid, `"auto" is reserved`)
		return
	}
	store := claudeAccountStoreFunc()
	a, err := store.Add(body.ID, body.Label)
	if err != nil {
		writeClaudeAccountError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, claudeAccountRow(store, a, time.Now().UnixMilli()))
}

func (r *Router) handleClaudeAccountPatch(w http.ResponseWriter, req *http.Request) {
	id, ok := claudePathID(w, req)
	if !ok {
		return
	}
	var patch terminal.ClaudeAccountPatch
	if !decodeClaudeBody(w, req, &patch, true) {
		return
	}
	store := claudeAccountStoreFunc()
	a, err := store.Update(id, patch)
	if err != nil {
		writeClaudeAccountError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, claudeAccountRow(store, a, time.Now().UnixMilli()))
}

func (r *Router) handleClaudeAccountDelete(w http.ResponseWriter, req *http.Request) {
	id, ok := claudePathID(w, req)
	if !ok {
		return
	}
	if err := claudeAccountStoreFunc().Delete(id); err != nil {
		writeClaudeAccountError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

type claudeLoginRequest struct {
	Shell string `json:"shell"`
	Cols  uint16 `json:"cols"`
	Rows  uint16 `json:"rows"`
}

func (r *Router) handleClaudeAccountLogin(w http.ResponseWriter, req *http.Request) {
	id, ok := claudePathID(w, req)
	if !ok {
		return
	}
	var body claudeLoginRequest
	if !decodeClaudeBody(w, req, &body, false) {
		return
	}
	store := claudeAccountStoreFunc()
	acct, err := store.Get(id)
	if err != nil {
		writeClaudeAccountError(w, err)
		return
	}
	if err := store.Provision(id); err != nil {
		writeClaudeAccountError(w, fmt.Errorf("%w: %v", terminal.ErrClaudeAccountUngoverned, err))
		return
	}
	if err := store.VerifyGoverned(acct); err != nil {
		writeClaudeAccountError(w, err)
		return
	}
	if body.Cols == 0 {
		body.Cols = 80
	}
	if body.Rows == 0 {
		body.Rows = 24
	}
	title := "Claude login · " + maskClaudeAccountLabel(acct.Label)
	sess, err := r.termHub.CreateWithGovern(title, body.Cols, body.Rows, "", body.Shell, nil)
	if err != nil {
		if errors.Is(err, terminal.ErrMaxLiveSessions) {
			writeTermCapRefusal(w, err, err.Error())
			return
		}
		writeTerminalError(w, http.StatusInternalServerError, errCodeTermCreateFailed, err.Error())
		return
	}
	launch := terminal.ClaudeLoginCommand(terminal.RunningShellFamily(sess.ShellPref, runtime.GOOS), acct)
	writeJSON(w, http.StatusCreated, map[string]any{"sessionId": sess.ID, "launch": launch, "title": title})
}

func (r *Router) handleClaudeSettingsGet(w http.ResponseWriter, _ *http.Request) {
	r.writeClaudeSettings(w)
}

func (r *Router) writeClaudeSettings(w http.ResponseWriter) {
	store := claudeAccountStoreFunc()
	settings, err := store.Settings()
	if err != nil {
		writeClaudeAccountError(w, err)
		return
	}
	view, err := claudeSettingsView(store, settings, time.Now())
	if err != nil {
		writeClaudeAccountError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, view)
}

type claudeSettingsPutRequest struct {
	AutoSwitch     *bool   `json:"autoSwitch"`
	ContinuePrompt *string `json:"continuePrompt"`
	DefaultAccount *string `json:"defaultAccount"`
	WatchdogRepair *bool   `json:"watchdogRepair"`
	Advisor        *string `json:"advisor"`
	Stagger        *struct {
		Enabled    *bool `json:"enabled"`
		GapMinutes *int  `json:"gapMinutes"`
	} `json:"stagger"`
	Rebalance          *claudeRebalancePut          `json:"rebalance"`
	AgentBudget        *claudeAgentBudgetPut        `json:"agentBudget"`
	NewSessionDefaults *claudeNewSessionDefaultsPut `json:"newSessionDefaults"`
}

type claudeNewSessionDefaultsPut struct {
	PermissionMode     *string `json:"permissionMode"`
	SkipPermissionsEnv *bool   `json:"skipPermissionsEnv"`
	Ultracode          *bool   `json:"ultracode"`
}

func (p *claudeNewSessionDefaultsPut) applyTo(d *terminal.ClaudeNewSessionDefaults) {
	if p.PermissionMode != nil {
		d.PermissionMode = *p.PermissionMode
	}
	if p.SkipPermissionsEnv != nil {
		d.SkipPermissionsEnv = *p.SkipPermissionsEnv
	}
	if p.Ultracode != nil {
		d.Ultracode = *p.Ultracode
	}
}

type claudeRebalancePut struct {
	Enabled        *bool `json:"enabled"`
	WindowMinutes  *int  `json:"windowMinutes"`
	MinLeftPct     *int  `json:"minLeftPct"`
	SpreadAbovePct *int  `json:"spreadAbovePct"`
	PerAccountMax  *int  `json:"perAccountMax"`
}

func (p *claudeRebalancePut) applyTo(rb *terminal.ClaudeRebalanceSettings) {
	if p.Enabled != nil {
		rb.Enabled = p.Enabled
	}
	setClaudeInt(&rb.WindowMinutes, p.WindowMinutes)
	setClaudeInt(&rb.MinLeftPct, p.MinLeftPct)
	setClaudeInt(&rb.SpreadAbovePct, p.SpreadAbovePct)
	setClaudeInt(&rb.PerAccountMax, p.PerAccountMax)
}

type claudeAgentBudgetPut struct {
	Enabled *bool `json:"enabled"`
	High    *int  `json:"high"`
	Mid     *int  `json:"mid"`
	Low     *int  `json:"low"`
	HighPct *int  `json:"highPct"`
	LowPct  *int  `json:"lowPct"`
}

func (p *claudeAgentBudgetPut) applyTo(b *terminal.ClaudeAgentBudgetSettings) {
	if p.Enabled != nil {
		b.Enabled = p.Enabled
	}
	setClaudeInt(&b.High, p.High)
	setClaudeInt(&b.Mid, p.Mid)
	setClaudeInt(&b.Low, p.Low)
	setClaudeInt(&b.HighPct, p.HighPct)
	setClaudeInt(&b.LowPct, p.LowPct)
}

func setClaudeInt(dst, src *int) {
	if src != nil {
		*dst = *src
	}
}

func (r *Router) handleClaudeSettingsPut(w http.ResponseWriter, req *http.Request) {
	var body claudeSettingsPutRequest
	if !decodeClaudeBody(w, req, &body, true) {
		return
	}
	store := claudeAccountStoreFunc()
	cur, err := store.Settings()
	if err != nil {
		writeClaudeAccountError(w, err)
		return
	}
	before := cur.NewSessionDefaults
	body.applyTo(&cur)
	if isRemoteListenerRequest(req) && claudeNewSessionDefaultsTurnedOn(before, cur.NewSessionDefaults) {
		writeTerminalError(w, http.StatusForbidden, "harden_only", claudeNewSessionDefaultsRefuse)
		return
	}
	if err := store.SetSettings(cur); err != nil {
		writeClaudeAccountError(w, err)
		return
	}
	r.writeClaudeSettings(w)
}

func claudeNewSessionDefaultsTurnedOn(prev, next terminal.ClaudeNewSessionDefaults) bool {
	return (next.PermissionMode != "" && next.PermissionMode != prev.PermissionMode) ||
		(next.SkipPermissionsEnv && !prev.SkipPermissionsEnv) ||
		(next.Ultracode && !prev.Ultracode)
}

func (p *claudeSettingsPutRequest) applyTo(cur *terminal.ClaudeAccountSettings) {
	if p.AutoSwitch != nil {
		cur.AutoSwitch = *p.AutoSwitch
	}
	if p.ContinuePrompt != nil {
		cur.ContinuePrompt = *p.ContinuePrompt
	}
	if p.DefaultAccount != nil {
		cur.DefaultAccount = *p.DefaultAccount
	}
	if p.WatchdogRepair != nil {
		cur.WatchdogRepair = p.WatchdogRepair
	}
	if p.Advisor != nil {
		cur.Advisor = p.Advisor
	}
	p.applyStaggerTo(cur)
	if p.Rebalance != nil {
		p.Rebalance.applyTo(&cur.Rebalance)
	}
	if p.AgentBudget != nil {
		p.AgentBudget.applyTo(&cur.AgentBudget)
	}
	if p.NewSessionDefaults != nil {
		p.NewSessionDefaults.applyTo(&cur.NewSessionDefaults)
	}
}

func (p *claudeSettingsPutRequest) applyStaggerTo(cur *terminal.ClaudeAccountSettings) {
	if p.Stagger == nil {
		return
	}
	if p.Stagger.Enabled != nil {
		cur.Stagger.Enabled = p.Stagger.Enabled
	}
	if p.Stagger.GapMinutes != nil {
		cur.Stagger.GapMinutes = *p.Stagger.GapMinutes
	}
}

func (r *Router) handleClaudeUsage(w http.ResponseWriter, _ *http.Request) {
	var load map[string]int
	if r.termHub != nil {
		load = r.termHub.ClaudeAccountLoad()
	}
	now := time.Now()
	rows, err := claudeUsageRowsWithLoad(now, load)
	if err != nil {
		writeClaudeAccountError(w, err)
		return
	}
	next, err := claudeNextJSONWithLoad(now, load)
	if err != nil {
		writeClaudeAccountError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"accounts": rows, "next": next})
}

type claudeNextJSON struct {
	ID              string   `json:"id"`
	WeeklyResetsAt  *int64   `json:"weeklyResetsAt"`
	WeeklyPct       *float64 `json:"weeklyPct"`
	SessionResetsAt *int64   `json:"sessionResetsAt"`
	SessionPct      *float64 `json:"sessionPct"`
	Reason          string   `json:"reason"`
}

func claudeNextJSONWithLoad(now time.Time, load map[string]int) (*claudeNextJSON, error) {
	cands, err := claudeAccountStoreFunc().Candidates("")
	if err != nil {
		return nil, err
	}
	pick, ok := terminal.NextClaudeAccount(cands, now, load)
	if !ok {
		return nil, nil
	}
	out := &claudeNextJSON{ID: pick.ID, WeeklyPct: pick.WeeklyPct, SessionPct: pick.SessionPct, Reason: pick.Reason}
	if pick.WeeklyResetsAt > 0 {
		out.WeeklyResetsAt = &pick.WeeklyResetsAt
	}
	if pick.SessionResetsAt > 0 {
		out.SessionResetsAt = &pick.SessionResetsAt
	}
	return out, nil
}

func claudeLimitedUntil(a terminal.ClaudeAccount, d ccusage.Detail, nowMs int64) int64 {
	if a.ExhaustedUntil > nowMs {
		return a.ExhaustedUntil
	}
	if until, exhausted := terminal.ClaudeUsageExhausted(d); exhausted && !until.IsZero() {
		return until.UnixMilli()
	}
	return 0
}

type claudeUsagePass struct {
	nowMs   int64
	stagger terminal.StaggerPlan
	targets map[string]bool
	load    map[string]int
	cap     int
}

func newClaudeUsagePass(store *terminal.ClaudeAccountStore, now time.Time, load map[string]int) (claudeUsagePass, error) {
	stag, err := store.StaggerPlan(now)
	if err != nil {
		return claudeUsagePass{}, err
	}
	targets, err := store.RebalanceTargets(now)
	if err != nil {
		return claudeUsagePass{}, err
	}
	sessionCap, err := store.SessionCap(load, now)
	if err != nil {
		return claudeUsagePass{}, err
	}
	return claudeUsagePass{nowMs: now.UnixMilli(), stagger: stag, targets: targets, load: load, cap: sessionCap}, nil
}

func claudeAccountUsage(store *terminal.ClaudeAccountStore, a terminal.ClaudeAccount) (terminal.ClaudeAccountIdentity, ccusage.Detail, string) {
	id := store.Identity(a)
	var d ccusage.Detail
	if a.Enabled && id.SignedIn {
		d = store.Usage(a)
	}
	plan := id.Plan
	if plan == "" {
		plan = d.Plan
	}
	return id, d, plan
}

func (row *claudeUsageJSON) fillUsageOptionals(d ccusage.Detail) {
	if d.FetchedAt > 0 {
		v := d.FetchedAt
		row.UsageFetchedAt = &v
	}
	if d.FetchError != "" {
		v := d.FetchError
		row.UsageError = &v
	}
	if d.FiveHourResetsAt > 0 {
		v := d.FiveHourResetsAt
		row.SessionResetsAt = &v
	}
	if d.SevenDayResetsAt > 0 {
		v := d.SevenDayResetsAt
		row.WeeklyResetsAt = &v
	}
}

func claudeUsageRow(store *terminal.ClaudeAccountStore, a terminal.ClaudeAccount, p claudeUsagePass) claudeUsageJSON {
	id, d, plan := claudeAccountUsage(store, a)
	a, status, source := claudeAccountState(store, a, id.SignedIn, d, p.nowMs)
	row := claudeUsageJSON{
		ID: a.ID, Label: a.Label, Enabled: a.Enabled, Order: a.Order,
		SignedIn: id.SignedIn, Email: id.Email, Plan: plan,
		UsageKnown: d.Known, SessionPct: d.FiveHourUtil, WeeklyPct: d.SevenDayUtil,
		ExhaustedUntil: a.ExhaustedUntil,
		Status:         status, LimitSource: source,
		UsageStale:   d.Stale,
		WeeklyLimits: claudeWeeklyLimits(d, p.nowMs),
		NextPrimeAt:  p.stagger.NextPrimeAt[a.ID], LastPrimeAt: a.LastPrimeAt,
		RebalanceTarget: p.targets[a.ID],
		LiveSessions:    p.load[a.ID], SessionCap: p.cap, AgentBudget: store.AgentBudget(a),
	}
	if status == "limited" {
		row.limitedUntil = claudeLimitedUntil(a, d, p.nowMs)
	}
	row.fillUsageOptionals(d)
	return row
}

func claudeUsageRowsWithLoad(now time.Time, load map[string]int) ([]claudeUsageJSON, error) {
	store := claudeAccountStoreFunc()
	accts, err := store.List()
	if err != nil {
		return nil, err
	}
	pass, err := newClaudeUsagePass(store, now, load)
	if err != nil {
		return nil, err
	}
	rows := make([]claudeUsageJSON, 0, len(accts))
	for _, a := range accts {
		rows = append(rows, claudeUsageRow(store, a, pass))
	}
	return rows, nil
}

type claudeSwitchRequest struct {
	Account string `json:"account"`
}

func (r *Router) handleTerminalClaudeAccountSwitch(w http.ResponseWriter, req *http.Request) {
	id := strings.TrimSpace(req.PathValue("id"))
	if id == "" {
		writeTerminalError(w, http.StatusBadRequest, errCodeTermMissingID, "missing session id")
		return
	}
	sess := r.termHub.Get(id)
	if sess == nil {
		writeTerminalError(w, http.StatusNotFound, errCodeTermNotFound, "session not found")
		return
	}
	var body claudeSwitchRequest
	if !decodeClaudeBody(w, req, &body, true) {
		return
	}
	res, err := sess.SwitchClaudeAccountChecked(body.Account)
	if err != nil {
		writeClaudeAccountError(w, err)
		return
	}
	reply := map[string]any{
		"ok": true, "sessionId": sess.ID,
		"fromAccount": res.FromAccount, "toAccount": res.ToAccount, "resumed": res.Resumed,
		"held": res.Held,
	}
	if res.Warning != "" {
		reply["warning"] = res.Warning
	}
	writeJSON(w, http.StatusOK, reply)
}

func (r *Router) handleTerminalClaudeAccountSwitchCancel(w http.ResponseWriter, req *http.Request) {
	id := strings.TrimSpace(req.PathValue("id"))
	if id == "" {
		writeTerminalError(w, http.StatusBadRequest, errCodeTermMissingID, "missing session id")
		return
	}
	sess := r.termHub.Get(id)
	if sess == nil {
		writeTerminalError(w, http.StatusNotFound, errCodeTermNotFound, "session not found")
		return
	}
	if err := sess.CancelClaudeSwitchHold(); err != nil {
		writeClaudeAccountError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "sessionId": sess.ID})
}

func (r *Router) handleTerminalClaudeFailoverNow(w http.ResponseWriter, req *http.Request) {
	r.claudeFailoverControl(w, req, (*terminal.Session).SwitchClaudeNow)
}

func (r *Router) handleTerminalClaudeFailoverCancel(w http.ResponseWriter, req *http.Request) {
	r.claudeFailoverControl(w, req, (*terminal.Session).CancelClaudeAutoWait)
}

func (r *Router) claudeFailoverControl(w http.ResponseWriter, req *http.Request, act func(*terminal.Session) error) {
	id := strings.TrimSpace(req.PathValue("id"))
	if id == "" {
		writeTerminalError(w, http.StatusBadRequest, errCodeTermMissingID, "missing session id")
		return
	}
	sess := r.termHub.Get(id)
	if sess == nil {
		writeTerminalError(w, http.StatusNotFound, errCodeTermNotFound, "session not found")
		return
	}
	if err := act(sess); err != nil {
		writeClaudeAccountError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "sessionId": sess.ID})
}

func (r *Router) resolveCreateClaudeAccount(w http.ResponseWriter, req *http.Request, agent, want string) (terminal.ClaudeAccount, bool) {
	if agent != "claude" {
		writeTerminalError(w, http.StatusBadRequest, claudeErrAgentMismatch, `claudeAccount requires agent "claude"`)
		return terminal.ClaudeAccount{}, false
	}
	store := claudeAccountStoreFunc()
	var acct terminal.ClaudeAccount
	if want == claudeAutoAccount {
		cands, err := store.Candidates("")
		if err != nil {
			writeClaudeAccountError(w, err)
			return terminal.ClaudeAccount{}, false
		}
		a, ok := terminal.SelectClaudeAccount(cands, time.Now(), nil)
		if !ok {
			writeTerminalError(w, http.StatusConflict, claudeErrNoneAvailable,
				"no enabled, signed-in Claude account is available — sign in to an account (Terminal settings → Claude accounts) or wait for a usage limit to reset")
			return terminal.ClaudeAccount{}, false
		}
		acct = a
	} else {
		if !terminal.ValidClaudeAccountID(want) {
			writeTerminalError(w, http.StatusBadRequest, claudeErrInvalid, "invalid claude account id")
			return terminal.ClaudeAccount{}, false
		}
		a, err := store.Get(want)
		if err != nil {
			writeClaudeAccountError(w, err)
			return terminal.ClaudeAccount{}, false
		}
		if !a.Enabled {
			writeTerminalError(w, http.StatusConflict, claudeErrDisabled, fmt.Sprintf("claude account %q is disabled", want))
			return terminal.ClaudeAccount{}, false
		}
		acct = a
	}
	if err := store.VerifyGoverned(acct); err != nil {
		writeClaudeAccountError(w, err)
		return terminal.ClaudeAccount{}, false
	}
	return acct, true
}

func (r *Router) resolveDefaultClaudeAccount(agent string) *terminal.ClaudeAccount {
	if agent != "claude" {
		return nil
	}
	store := claudeAccountStoreFunc()
	settings, err := store.Settings()
	if err != nil {
		return nil
	}
	prefer := settings.DefaultAccount
	if prefer == "" {
		prefer = terminal.DefaultClaudeAccountID
	}
	if acct, decided := claudeDefaultPick(store, prefer); decided {
		return acct
	}
	return claudeDefaultFallback(store, settings.DefaultAccount)
}

func claudeDefaultPick(store *terminal.ClaudeAccountStore, prefer string) (acct *terminal.ClaudeAccount, decided bool) {
	cands, err := store.Candidates("")
	if err != nil {
		return nil, false
	}
	var skip []string
	for {
		a, ok := terminal.SelectClaudeAccountPrefer(cands, time.Now(), skip, prefer)
		if !ok {
			return nil, false
		}
		if a.ID == terminal.DefaultClaudeAccountID {
			return nil, true
		}
		if store.VerifyGoverned(a) == nil {
			return &a, true
		}
		skip = append(skip, a.ID)
	}
}

func claudeDefaultFallback(store *terminal.ClaudeAccountStore, defaultAccount string) *terminal.ClaudeAccount {
	if defaultAccount == "" {
		return nil
	}
	a, err := store.Get(defaultAccount)
	if err != nil || !a.Enabled {
		return nil
	}
	if !store.Identity(a).SignedIn || store.VerifyGoverned(a) != nil {
		return nil
	}
	return &a
}
