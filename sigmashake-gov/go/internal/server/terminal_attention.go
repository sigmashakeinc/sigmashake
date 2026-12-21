package server

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/accept"
	"github.com/sigmashakeinc/ssg-go/internal/terminal"
)

const (
	attnApproval = "approval"
	attnInput    = "input"
	attnWorking  = "working"
	attnIdle     = "idle"
	attnExited   = "exited"
	attnUnknown  = "unknown"
)

const (
	reasonSSGAsk           = "ssg-ask"
	reasonClaudePermission = "claude-permission"
	reasonTrustDialog      = "trust-dialog"
	reasonHeldDialog       = "held-dialog"
	reasonIdlePrompt       = "idle-prompt"
	reasonLimitDraft       = "limit-draft"
)

const (
	srcOK           = "ok"
	srcUnavailable  = "unavailable"
	srcNotInstalled = "not-installed"
)

const watchdogSessionFileMarker = "session file"

const attentionHostID = "_host"

const attentionHostTitle = "Host"

const brainTitlePrefix = "brain: "

var attentionHookStates = terminal.ClaudeHookStates

type attentionSources struct {
	Watchdog     string `json:"watchdog"`
	Hook         string `json:"hook"`
	AcceptEngine string `json:"acceptEngine"`
	AcceptSvc    string `json:"acceptSvc"`
	Brain        string `json:"brain"`
}

type attentionAsk struct {
	ID         string `json:"id"`
	RuleID     string `json:"ruleId"`
	Tool       string `json:"tool"`
	Summary    string `json:"summary"`
	Actionable bool   `json:"actionable"`
	CreatedAt  int64  `json:"createdAt"`
}

const (
	approveSSGAsk   = "ssg-ask"
	approveHeldOnce = "held-once"
)

type attentionApprove struct {
	Kind         string `json:"kind"`
	AttentionKey string `json:"attentionKey,omitempty"`
	StateKey     string `json:"stateKey,omitempty"`
	DialogID     string `json:"dialogId,omitempty"`
	Option       string `json:"option,omitempty"`
}

type attentionAuto struct {
	Mode      string `json:"mode"`
	Effective bool   `json:"effective"`
}

type attentionSession struct { //goperf:ignore GP001 wire key order
	ID               string                `json:"id"`
	Title            string                `json:"title"`
	Dormant          bool                  `json:"dormant"`
	State            string                `json:"state"`
	Since            int64                 `json:"since"`
	Reason           *string               `json:"reason"`
	AttentionKey     string                `json:"attentionKey"`
	Ask              *attentionAsk         `json:"ask"`
	Approve          *attentionApprove     `json:"approve"`
	AutoAccept       attentionAuto         `json:"autoAccept"`
	PermissionMode   string                `json:"permissionMode"`
	BrainOwned       bool                  `json:"brainOwned"`
	BrainOwnedSource *string               `json:"brainOwnedSource"`
	LastResolutions  []attentionResolution `json:"lastResolutions"`
	Detail           string                `json:"detail,omitempty"`
	Tool             string                `json:"tool,omitempty"`

	pushTool string
}

type attentionResponse struct {
	Cursor         string             `json:"cursor"`
	GeneratedAt    int64              `json:"generatedAt"`
	Sources        attentionSources   `json:"sources"`
	HostAutoAccept bool               `json:"hostAutoAccept"`
	Sessions       []attentionSession `json:"sessions"`
}

func (r *Router) registerTerminalAttention() {
	r.mux.HandleFunc("GET /api/terminal/attention", r.handleTerminalAttention)
	r.mux.HandleFunc("POST /api/terminal/sessions/{id}/attention/decide", r.handleTerminalAttentionDecide)
}

type attentionFacts struct {
	dormant bool
	ask     *attentionAsk
	held    *accept.HeldDialog
	wd      *terminal.WatchdogPane
	hook    *terminal.ClaudeHookStateView
	draft   *attentionDraft
}

type attentionDraft struct {
	since    int64
	relaunch bool
	class    string
}

type attentionVerdict struct {
	state  string
	reason string
	key    string
	since  int64
}

func attentionDerive(id string, f attentionFacts) attentionVerdict {
	if f.dormant {
		return attentionVerdict{state: attnExited, key: id + ":" + attnExited}
	}
	if f.ask != nil {
		return attentionVerdict{attnApproval, reasonSSGAsk, id + ":ask_" + f.ask.ID, f.ask.CreatedAt}
	}
	if f.held != nil {
		return attentionHeldVerdict(id, f.held)
	}
	if v, ok := attentionWatchdogVerdict(id, f.wd); ok {
		return v
	}
	if f.draft != nil {
		return attentionDraftVerdict(id, *f.draft)
	}
	if v, ok := attentionHookVerdict(id, f.hook); ok {
		return v
	}
	return attentionVerdict{state: attnUnknown, key: id + ":" + attnUnknown}
}

func attentionHeldVerdict(id string, held *accept.HeldDialog) attentionVerdict {
	key := id + ":" + held.StateKey
	if held.DialogID != "" {
		key += "#" + held.DialogID
	}
	return attentionVerdict{attnApproval, reasonHeldDialog, key, held.HeldAt.UnixMilli()}
}

func attentionDraftVerdict(id string, d attentionDraft) attentionVerdict {
	return attentionVerdict{attnInput, reasonLimitDraft, id + ":limit-draft@" + strconv.FormatInt(d.since, 10), d.since}
}

func attentionDraftOf(s *terminal.Session) *attentionDraft {
	info, ok := s.ClaudeFailoverSnapshot()
	if !ok || !info.HeldByDraft() {
		return nil
	}
	since := info.WaitSince
	if !info.InputBoxSince.IsZero() {
		since = info.InputBoxSince
	}
	return &attentionDraft{since: since.UnixMilli(), relaunch: info.WaitRelaunch, class: info.InputBoxClass}
}

func attentionDraftDetail(d attentionDraft) string {
	goal := "switch accounts"
	if d.relaunch {
		goal = "restart Claude"
	}
	if d.class == attnBoxClassNoBox {
		return "Out of usage: Claude's input box is not visible. Open the pane to " + goal
	}
	return "Out of usage: send or clear the draft to " + goal
}

const attnBoxClassNoBox = "nobox"

func attentionWatchdogVerdict(id string, wd *terminal.WatchdogPane) (attentionVerdict, bool) {
	if wd == nil || wd.Answered {
		return attentionVerdict{}, false
	}
	since := attentionParseRFC(wd.Since)
	key := id + ":" + wd.Verdict + "@" + wd.Since
	switch terminal.PaneVerdict(wd.Verdict) {
	case terminal.VerdictTrustDialog:
		return attentionVerdict{attnApproval, reasonTrustDialog, key, since}, true
	case terminal.VerdictWaitingForOperator:
		if strings.Contains(wd.Reason, watchdogSessionFileMarker) {
			return attentionVerdict{attnInput, reasonIdlePrompt, key, since}, true
		}
		return attentionVerdict{attnApproval, reasonClaudePermission, key, since}, true
	}
	return attentionVerdict{}, false
}

func attentionHookVerdict(id string, h *terminal.ClaudeHookStateView) (attentionVerdict, bool) {
	if h == nil || !h.Fresh {
		return attentionVerdict{}, false
	}
	switch {
	case h.LastNotification == "idle_prompt" && !h.Busy && h.LastNotificationMs >= h.LastStopAtMs:
		return attentionVerdict{attnInput, reasonIdlePrompt, id + ":idle@" + strconv.FormatInt(h.LastNotificationMs, 10), h.LastNotificationMs}, true
	case h.Busy || h.BgTasks > 0:
		return attentionVerdict{state: attnWorking, key: id + ":" + attnWorking, since: h.BusySinceMs}, true
	}
	since := h.LastStopAtMs
	if since == 0 {
		since = h.LastEventAtMs
	}
	return attentionVerdict{state: attnIdle, key: id + ":" + attnIdle, since: since}, true
}

func attentionParseRFC(s string) int64 {
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		return 0
	}
	return t.UnixMilli()
}

type attentionRow struct {
	answerAt time.Time
	id       string
	title    string
	perm     string
	conv     string
	detail   string
	origin   string
	verdict  attentionVerdict
	ask      *attentionAsk
	held     *accept.HeldDialog
	dormant  bool
	answered bool
}

func attentionIndexHooks() map[string]terminal.ClaudeHookStateView {
	hooks := map[string]terminal.ClaudeHookStateView{}
	for _, h := range attentionHookStates() {
		hooks[h.Pane] = h
	}
	return hooks
}

func (r *Router) attentionIndexWatchdog(src *attentionSources) map[string]terminal.WatchdogPane {
	wdByID := map[string]terminal.WatchdogPane{}
	if rep := r.termHub.WatchdogReport(); rep.SweptAt != "" {
		src.Watchdog = srcOK
		for _, p := range rep.Panes {
			wdByID[p.SessionID] = p
		}
	}
	return wdByID
}

func (r *Router) attentionIndexHeld(src *attentionSources) map[string]accept.HeldDialog {
	held := map[string]accept.HeldDialog{}
	if r.acceptEngine != nil {
		src.AcceptEngine = srcOK
		for _, h := range r.acceptEngine.Held() {
			held[h.SessionID] = h
		}
	}
	return held
}

type attentionLocal struct {
	hooks map[string]terminal.ClaudeHookStateView
	wd    map[string]terminal.WatchdogPane
	held  map[string]accept.HeldDialog
	asks  map[string]*attentionAsk
}

func attentionRowOf(s *terminal.Session, loc attentionLocal) attentionRow {
	row := attentionRow{id: s.ID, title: s.TitleSnapshot(), dormant: s.IsDormant(), perm: s.ClaudePermissionMode()}
	f := attentionFacts{dormant: row.dormant, ask: loc.asks[s.ID]}
	if h, ok := loc.hooks[s.ID]; ok {
		hv := h
		f.hook, row.conv = &hv, strings.ToLower(h.SessionID)
	}
	if h, ok := loc.held[s.ID]; ok {
		hd := h
		f.held = &hd
	}
	if p, ok := loc.wd[s.ID]; ok {
		wd := p
		f.wd = &wd
		if p.Answered {
			row.answered, row.answerAt, row.origin = true, s.OperatorInputAt(), s.LastInputOrigin()
		}
	}
	f.draft = attentionDraftOf(s)
	row.ask, row.held = f.ask, f.held
	row.verdict = attentionDerive(s.ID, f)
	if row.verdict.reason == reasonLimitDraft {
		row.detail = attentionDraftDetail(*f.draft)
	}
	return row
}

func (r *Router) attentionRows(now time.Time) ([]attentionRow, attentionSources) {
	src := attentionSources{Watchdog: srcUnavailable, Hook: srcNotInstalled, AcceptEngine: srcNotInstalled, AcceptSvc: srcUnavailable, Brain: srcUnavailable}
	if r.termHub == nil {
		return nil, src
	}
	loc := attentionLocal{hooks: map[string]terminal.ClaudeHookStateView{}}
	if terminal.ClaudeStateModEnabled() {
		src.Hook = srcOK
		loc.hooks = attentionIndexHooks()
	}
	loc.wd = r.attentionIndexWatchdog(&src)
	loc.held = r.attentionIndexHeld(&src)

	sessions := r.termHub.List()
	var hostAsk *attentionAsk
	loc.asks, hostAsk = r.attentionAsksByPane(attentionPlacer(attentionPaneFacts(sessions, loc.hooks)), now)
	rows := make([]attentionRow, 0, len(sessions)+1)
	for _, s := range sessions {
		rows = append(rows, attentionRowOf(s, loc))
	}
	if hostAsk != nil {
		rows = append(rows, attentionHostRow(hostAsk))
	}
	return rows, src
}

func attentionHostRow(ask *attentionAsk) attentionRow {
	return attentionRow{
		id: attentionHostID, title: attentionHostTitle, ask: ask,
		verdict: attentionDerive(attentionHostID, attentionFacts{ask: ask}),
	}
}

func attentionApproveOf(row attentionRow) *attentionApprove {
	switch row.verdict.reason {
	case reasonSSGAsk:
		if row.id != attentionHostID && row.ask != nil && row.ask.Actionable {
			return &attentionApprove{Kind: approveSSGAsk, AttentionKey: row.verdict.key}
		}
	case reasonHeldDialog:
		if row.held == nil {
			return nil
		}
		if digit, ok := accept.OnceApproveDigit(*row.held); ok {
			return &attentionApprove{Kind: approveHeldOnce, StateKey: row.held.StateKey, DialogID: row.held.DialogID, Option: digit}
		}
	}
	return nil
}

func attentionToolOf(row attentionRow) string {
	switch row.verdict.reason {
	case reasonSSGAsk:
		if row.ask != nil {
			return attentionClean(row.ask.Tool, attentionLabelMax)
		}
	case reasonHeldDialog:
		if row.held != nil {
			return attentionClean(row.held.Tool, attentionLabelMax)
		}
	}
	return ""
}

func (r *Router) attentionAutoOf(id string) attentionAuto {
	if id == attentionHostID || r.acceptEngine == nil || r.acceptEngine.Store() == nil {
		return attentionAuto{Mode: accept.ModeInherit}
	}
	st := r.acceptEngine.Store()
	return attentionAuto{Mode: st.Mode(id), Effective: st.Effective(id)}
}

func attentionResolutionsFor(row attentionRow, logRows, svcRows []attentionLogRow) []attentionResolution {
	out := []attentionResolution{}
	for _, lr := range logRows {
		if lr.sessionID == row.id {
			out = append(out, lr.res)
		}
	}
	for _, lr := range svcRows {
		if lr.sessionID == row.id {
			out = append(out, lr.res)
		}
	}
	if row.conv != "" {
		out = append(out, attentionAskResolutions(row.conv)...)
	}
	if row.answered {
		res := attentionResolution{At: row.answerAt.UnixMilli(), By: byUser, Result: "answered", Label: "typed"}
		if row.origin != "" {
			res.Device = strPtr(attentionClean(row.origin, attentionLabelMax))
		}
		out = append(out, res)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].At > out[j].At })
	if len(out) > attentionMaxResolved {
		out = out[:attentionMaxResolved]
	}
	return out
}

func attentionBrainOwner(brain attentionBrainResult, row attentionRow) (bool, *string) {
	if _, owned := brain.owned[row.id]; owned && brain.ok {
		return true, strPtr("brain-ledger")
	}
	if !brain.ok && strings.HasPrefix(strings.ToLower(row.title), brainTitlePrefix) {
		return true, strPtr("title")
	}
	return false, nil
}

func (r *Router) attentionSessionOf(row attentionRow, brain attentionBrainResult, logRows, svcRows []attentionLogRow) attentionSession {
	tool := attentionToolOf(row)
	s := attentionSession{
		ID: row.id, Title: attentionClean(row.title, attentionSummaryMax), Dormant: row.dormant,
		State: row.verdict.state, Since: row.verdict.since, AttentionKey: row.verdict.key,
		Ask: row.ask, Approve: attentionApproveOf(row), AutoAccept: r.attentionAutoOf(row.id), PermissionMode: row.perm,
		LastResolutions: attentionResolutionsFor(row, logRows, svcRows),
		Tool:            tool,
		pushTool:        tool,
		Detail:          row.detail,
	}
	if row.verdict.reason != "" {
		s.Reason = strPtr(row.verdict.reason)
	}
	s.BrainOwned, s.BrainOwnedSource = attentionBrainOwner(brain, row)
	return s
}

func (r *Router) buildAttention(ctx context.Context) attentionResponse {
	now := attentionNow()
	rows, src := r.attentionRows(now)
	brain := attentionBrain(ctx)
	if brain.ok {
		src.Brain = srcOK
	}
	svc := attentionAcceptSvc(ctx)
	if svc.ok {
		src.AcceptSvc = srcOK
	}
	logRows := attentionTailRows(attentionAcceptLogPath(r), now)

	resp := attentionResponse{Sources: src, Sessions: make([]attentionSession, 0, len(rows))}
	if r.acceptEngine != nil && r.acceptEngine.Store() != nil {
		resp.HostAutoAccept = r.acceptEngine.Store().Enabled()
	}
	for _, row := range rows {
		resp.Sessions = append(resp.Sessions, r.attentionSessionOf(row, brain, logRows, svc.rows))
	}
	sort.Slice(resp.Sessions, func(i, j int) bool { return resp.Sessions[i].ID < resp.Sessions[j].ID })
	resp.Cursor = attentionCursor(resp)
	resp.GeneratedAt = now.UnixMilli()
	r.pushNotify(resp.Sessions)
	return resp
}

func attentionCursor(resp attentionResponse) string {
	b, _ := json.Marshal(struct {
		S attentionSources   `json:"s"`
		H bool               `json:"h"`
		L []attentionSession `json:"l"`
	}{resp.Sources, resp.HostAutoAccept, resp.Sessions})
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:8])
}

func attentionETagMatches(header, etag string) bool {
	for _, part := range strings.Split(header, ",") {
		part = strings.TrimSpace(part)
		if part == "*" || strings.TrimPrefix(part, "W/") == etag {
			return true
		}
	}
	return false
}

func (r *Router) handleTerminalAttention(w http.ResponseWriter, req *http.Request) {
	resp := r.buildAttention(req.Context())
	etag := `"` + resp.Cursor + `"`
	w.Header().Set("ETag", etag)
	if attentionETagMatches(req.Header.Get("If-None-Match"), etag) {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	writeJSON(w, http.StatusOK, resp)
}
