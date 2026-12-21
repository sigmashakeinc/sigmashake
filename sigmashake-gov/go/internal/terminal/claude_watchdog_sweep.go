package terminal

import (
	"errors"
	"fmt"
	"log"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

type wdPaneState struct {
	verdict                 PaneVerdict
	reason                  string
	since                   time.Time
	candKey                 string
	candSweeps              int
	candSince               time.Time
	firstSeen               time.Time
	lastAction              string
	lastActionAt            time.Time
	actions                 int
	classActs               map[watchdogAction][]time.Time
	hourActs                []time.Time
	dayActs                 []time.Time
	resumedKeys             map[string]time.Time
	windowEnd               time.Time
	windowAcct              string
	lastRecheckAt           time.Time
	hookErrKey, hookErrConv string
	hookErrBase             bool
}

func (st *wdPaneState) observe(key string, now time.Time) (sweeps int, since time.Time) {
	if key != st.candKey {
		st.candKey, st.candSweeps, st.candSince = key, 0, now
	}
	st.candSweeps++
	return st.candSweeps, st.candSince
}

func (st *wdPaneState) budgetBlock(a watchdogAction, now time.Time) (why string, hard bool) {
	st.hourActs = pruneBefore(st.hourActs, now.Add(-watchdogHourWindow))
	if len(st.hourActs) >= watchdogHourBudget {
		return "the action budget is used up (3 repairs in one hour)", true
	}
	acts := pruneBefore(st.classActs[a], now.Add(-watchdogClassWindow))
	st.classActs[a] = acts
	if len(acts) > 0 {
		return fmt.Sprintf("the last %s was %d minutes ago (one in 10 minutes)", a, int(now.Sub(acts[len(acts)-1])/time.Minute)), false
	}
	return "", false
}

func (st *wdPaneState) record(a watchdogAction, desc string, now time.Time) {
	st.classActs[a] = append(st.classActs[a], now)
	st.hourActs = append(st.hourActs, now)
	st.lastAction, st.lastActionAt = desc, now
	st.actions++
}

func pruneBefore(ts []time.Time, cut time.Time) []time.Time {
	out := ts[:0]
	for _, t := range ts {
		if t.After(cut) {
			out = append(out, t)
		}
	}
	return out
}

type paneWatchdog struct {
	mu      sync.Mutex
	clock   func() time.Time
	nextAt  time.Time
	sweeps  int
	panes   map[string]*wdPaneState
	report  WatchdogReport
	cands   []ClaudeAccountCandidate
	candsAt time.Time
	candsOK bool
}

func (h *Hub) paneWatchdog() *paneWatchdog {
	if w := h.wd.Load(); w != nil {
		return w
	}
	w := &paneWatchdog{clock: func() time.Time { return now() }, panes: map[string]*wdPaneState{}}
	if h.wd.CompareAndSwap(nil, w) {
		return w
	}
	return h.wd.Load()
}

func (h *Hub) watchdogTick() {
	w := h.paneWatchdog()
	t := w.clock()
	w.mu.Lock()
	switch {
	case w.nextAt.IsZero():
		w.nextAt = t.Add(watchdogPeriod)
		w.mu.Unlock()
		return
	case t.Before(w.nextAt):
		w.mu.Unlock()
		return
	}
	w.nextAt = t.Add(watchdogPeriod)
	w.mu.Unlock()
	h.watchdogSweep(t)
}

type WatchdogPane struct {
	SessionID     string `json:"sessionId"`
	Title         string `json:"title"`
	Agent         string `json:"agent"`
	Verdict       string `json:"verdict"`
	Reason        string `json:"reason"`
	Since         string `json:"since"`
	LastAction    string `json:"lastAction"`
	LastActionAt  string `json:"lastActionAt"`
	Actions       int    `json:"actions"`
	NeedsOperator bool   `json:"needsOperator"`
	Answered      bool   `json:"answered,omitempty"`
}

type WatchdogReport struct {
	OK        bool           `json:"ok"`
	SweptAt   string         `json:"sweptAt"`
	PeriodSec int            `json:"periodSec"`
	Counts    map[string]int `json:"counts"`
	Panes     []WatchdogPane `json:"panes"`
	sweptTime time.Time
}

func (h *Hub) WatchdogReport() WatchdogReport {
	w := h.paneWatchdog()
	w.mu.Lock()
	r := w.report
	r.Panes = append([]WatchdogPane(nil), r.Panes...)
	w.mu.Unlock()
	r.OK, r.PeriodSec = true, int(watchdogPeriod/time.Second)
	if r.Counts == nil {
		r.Counts = map[string]int{}
	}
	if r.Panes == nil {
		r.Panes = []WatchdogPane{}
	}
	swept := r.sweptTime
	if swept.IsZero() {
		swept, _ = time.Parse(time.RFC3339, r.SweptAt)
	}
	if swept.IsZero() {
		return r
	}
	for i := range r.Panes {
		if !r.Panes[i].NeedsOperator {
			continue
		}
		h.mu.RLock()
		s := h.sessions[r.Panes[i].SessionID]
		h.mu.RUnlock()
		if s != nil && s.OperatorInputAt().After(swept) {
			r.Panes[i].NeedsOperator, r.Panes[i].Answered = false, true
		}
	}
	return r
}

func (h *Hub) SetWatchdogReportForTest(r WatchdogReport) {
	w := h.paneWatchdog()
	w.mu.Lock()
	w.report = r
	w.mu.Unlock()
}

func (h *Hub) watchdogSweep(now time.Time) {
	w := h.paneWatchdog()
	began := time.Now()
	defer func() {
		if r := recover(); r != nil {
			log.Printf("terminal watchdog: sweep panic: %v", r)
		}
	}()
	sessions := h.watchdogSessions()
	rows, seen := h.watchdogSweepRows(w, sessions, now)

	w.mu.Lock()
	for id := range w.panes {
		if !seen[id] {
			delete(w.panes, id)
		}
	}
	w.report = watchdogBuildReport(rows, now)
	w.sweeps++
	n := w.sweeps
	w.mu.Unlock()
	if n%10 == 0 {
		log.Printf("terminal watchdog: sweep %d took %s for %d agent pane(s)", n, time.Since(began).Round(time.Millisecond), len(rows))
	}
}

func (h *Hub) watchdogSessions() []*Session {
	h.mu.RLock()
	sessions := make([]*Session, 0, len(h.sessions))
	for _, s := range h.sessions {
		sessions = append(sessions, s)
	}
	h.mu.RUnlock()
	sort.Slice(sessions, func(i, j int) bool { return sessions[i].ID < sessions[j].ID })
	return sessions
}

type wdSweepRow struct {
	s  *Session
	st wdPaneState
	v  paneVerdict
}

func (h *Hub) watchdogSweepRows(w *paneWatchdog, sessions []*Session, now time.Time) ([]wdSweepRow, map[string]bool) {
	var rows []wdSweepRow
	seen := map[string]bool{}
	for _, s := range sessions {
		if s.ID == SharedExecSessionID || s.AgentSnapshot() == "" {
			continue
		}
		seen[s.ID] = true
		v, ok := h.watchdogPane(w, s, now)
		if !ok {
			continue
		}
		w.mu.Lock()
		cp := *w.panes[s.ID]
		w.mu.Unlock()
		rows = append(rows, wdSweepRow{s: s, st: cp, v: v})
	}
	return rows, seen
}

func watchdogBuildReport(rows []wdSweepRow, now time.Time) WatchdogReport {
	rep := WatchdogReport{SweptAt: now.UTC().Format(time.RFC3339), sweptTime: now, Counts: map[string]int{}, Panes: []WatchdogPane{}}
	for _, r := range rows {
		rep.Counts[string(r.v.Verdict)]++
		if r.v.Verdict.isOK() {
			continue
		}
		p := WatchdogPane{
			SessionID: r.s.ID, Title: r.s.TitleSnapshot(), Agent: r.s.AgentSnapshot(),
			Verdict: string(r.v.Verdict), Reason: r.v.Reason, Since: r.st.since.UTC().Format(time.RFC3339),
			LastAction: r.st.lastAction, Actions: r.st.actions, NeedsOperator: r.v.Verdict.needsOperator(),
		}
		if !r.st.lastActionAt.IsZero() {
			p.LastActionAt = r.st.lastActionAt.UTC().Format(time.RFC3339)
		}
		rep.Panes = append(rep.Panes, p)
	}
	return rep
}

func (h *Hub) watchdogPane(w *paneWatchdog, s *Session, now time.Time) (final paneVerdict, ok bool) {
	defer func() {
		if r := recover(); r != nil {
			log.Printf("terminal watchdog: %s: pane panic: %v", short8(s.ID), r)
			ok = false
		}
	}()
	st, first := w.paneStateFor(s.ID, now)

	snap := h.watchdogCollect(w, s, now, first)
	w.noteWindowEnd(st, &snap)
	v0 := classifyPane(snap, now)

	w.mu.Lock()
	sweeps, since := st.observe(string(v0.Verdict)+"|"+v0.Key+"|"+string(v0.Action), now)
	w.mu.Unlock()

	final, actionDesc := v0, "none"
	if v0.Action != actionNone && sweeps >= watchdogHoldSweeps && now.Sub(since) >= v0.MinHold {
		final, actionDesc = h.watchdogAct(w, s, st, snap, v0, now)
	}

	w.mu.Lock()
	defer w.mu.Unlock()
	st.noteFinalLocked(s.ID, final, actionDesc, now)
	return final, true
}

func (w *paneWatchdog) paneStateFor(id string, now time.Time) (st *wdPaneState, first time.Time) {
	w.mu.Lock()
	defer w.mu.Unlock()
	st = w.panes[id]
	if st == nil {
		st = &wdPaneState{firstSeen: now, classActs: map[watchdogAction][]time.Time{}, resumedKeys: map[string]time.Time{}}
		w.panes[id] = st
	}
	return st, st.firstSeen
}

func (w *paneWatchdog) noteWindowEnd(st *wdPaneState, snap *paneSnap) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if snap.BoundAccount != "" && snap.BoundAccount != st.windowAcct {
		st.windowEnd, st.windowAcct = time.Time{}, snap.BoundAccount
	}
	if snap.BoundResetAt.After(st.windowEnd) {
		st.windowEnd = snap.BoundResetAt
	}
	snap.BoundResetAt = st.windowEnd
}

func (st *wdPaneState) noteFinalLocked(id string, final paneVerdict, actionDesc string, now time.Time) {
	old := st.verdict
	changed := final.Verdict != old
	if changed {
		st.verdict, st.since = final.Verdict, now
	}
	acted := actionDesc != "none" && actionDesc != "blocked"
	okChange := (old == "" || old.isOK()) && final.Verdict.isOK()
	if (changed && !okChange) || acted {
		log.Printf("terminal watchdog: %s: %s -> %s reason=%s action=%s%s",
			short8(id), orNew(old), final.Verdict, final.Reason, actionDesc, markerNote(final.Marker))
	}
	st.reason = final.Reason
}

func orNew(v PaneVerdict) string {
	if v == "" {
		return "new"
	}
	return string(v)
}

func markerNote(m string) string {
	if m == "" {
		return ""
	}
	return " marker=" + m
}

func short8(id string) string {
	if len(id) > 8 {
		return id[:8]
	}
	return id
}

func (h *Hub) watchdogCollect(w *paneWatchdog, s *Session, now time.Time, firstSeen time.Time) paneSnap {
	p := paneSnap{ID: s.ID, Agent: s.AgentSnapshot()}
	p.Claude = p.Agent == claudeAgentID

	s.watchdogSessionFacts(&p, now)

	if p.Dormant {
		p.DormantRestorable = h.AutoRestore()
		return p
	}
	if p.LastOutput.IsZero() {
		p.LastOutput = firstSeen
	}
	if info, ok := s.ClaudeExitedSnapshot(); ok {
		p.Exited, p.ExitedReason = true, info.Reason
		return p
	}
	p.Screen, p.ScreenOK = claudeScreenFresh(s)
	if !p.Claude {
		return p
	}
	h.watchdogClaudeFacts(w, s, &p, now)
	return p
}

func (s *Session) watchdogSessionFacts(p *paneSnap, now time.Time) {
	s.snapshotMu.Lock()
	defer s.snapshotMu.Unlock()
	p.Title = s.Title
	p.Dormant = s.dormant
	fo := &s.claudeFO
	p.Latched = s.quotaKind != QuotaNone
	p.SwitchRunning = fo.running
	p.HoldActive = fo.hold.target != ""
	p.WaitActive = fo.info.WaitState != ""
	p.Cooldown = (!fo.lastSwitchAt.IsZero() && now.Sub(fo.lastSwitchAt) < claudeFailoverCooldown) || now.Before(fo.cooldownUntil)
	p.AllExhausted = fo.info.AllExhausted
	p.EarliestReset = fo.info.NextResetAt
	p.LastOutput = s.lastOutput
	p.OperatorInputAt = s.operatorInputAt
}

func (h *Hub) watchdogClaudeFacts(w *paneWatchdog, s *Session, p *paneSnap, now time.Time) {
	pr := claudeSessionStateFresh(s)
	if pr.status == claudeProbeFound {
		p.ProbeState = pr.state
	}
	p.ToolBusy = claudeToolBusyFresh(s)
	watchdogHookFacts(p, s.ID, pr)
	if p.HookError && p.ScreenOK {
		w.noteHookErrorConv(p, s.ID, now)
	}
	p.AcceptBlock = s.AcceptBlocked(watchdogSettle)
	if p.ScreenOK && analyzeScreen(p.Screen).Limit != "" {
		h.watchdogAccounts(w, s, p, now)
	}
}

const claudeHookErrorBaselineWindow = 2 * time.Minute

const claudeHookErrorRenewWindow = claudeHookErrorRedrawMargin + watchdogPeriod

func (w *paneWatchdog) noteHookErrorConv(p *paneSnap, id string, now time.Time) {
	conv := analyzeScreen(p.Screen).ConvKey
	if conv == "" {
		return
	}
	age := now.Sub(p.HookErrorAt)
	w.mu.Lock()
	defer w.mu.Unlock()
	st := w.panes[id]
	if st == nil {
		return
	}
	switch {
	case st.hookErrKey != p.HookErrorKey:
		st.hookErrKey, st.hookErrConv, st.hookErrBase = p.HookErrorKey, conv, age < claudeHookErrorBaselineWindow
	case st.hookErrBase && age < claudeHookErrorRenewWindow:
		st.hookErrConv = conv
	}
	if st.hookErrBase {
		p.HookConvKnown, p.HookConvMoved = true, conv != st.hookErrConv
	}
}

func watchdogHookFacts(p *paneSnap, id string, pr claudeProbe) {
	hs, fresh := claudeHookState(id)
	if !claudeHookTrusted(hs, true, pr) {
		if fresh && !hs.sessionEndAt.IsZero() && pr.status == claudeProbeAbsent {
			p.HookExited = true
		}
		return
	}
	if fresh && claudeHookKnowsTurn(hs) {
		p.HookUsable, p.HookBusy = true, claudeHookWatchdogBusy(hs) && !claudeHookTurnStuck(hs, pr)
	}
	watchdogHookErrorFacts(p, hs)
}

func watchdogHookErrorFacts(p *paneSnap, hs claudeHookPane) {
	if !hs.errorAt.IsZero() && claudeHookRetryableErrors[hs.errorKind] && claudeHookNow().Sub(hs.errorAt) <= claudeHookErrorMaxAge {
		p.HookError, p.HookErrorKey, p.HookErrorAt = true, "hook:"+strconv.FormatInt(hs.errorAt.UnixMilli(), 10), hs.errorAt
	}
}

func (h *Hub) watchdogAccounts(w *paneWatchdog, s *Session, p *paneSnap, now time.Time) {
	s.snapshotMu.Lock()
	bound := s.effectiveClaudeAccountLocked()
	ownDir := s.ClaudeAccount == "" && s.agentConfigDir != ""
	s.snapshotMu.Unlock()
	if ownDir {
		return
	}
	store := ActiveClaudeAccountStore()
	acct, err := store.Get(bound)
	if err != nil {
		return
	}
	cands, ok := w.candidates(store, now)
	if !ok {
		return
	}
	p.AccountsKnown = true
	if until, exhausted := claudeAccountExhaustedNow(store, acct, now); exhausted {
		p.BoundUntil = until
	}
	p.BoundAccount = bound
	if acct.ExhaustedUntil > 0 {
		p.BoundResetAt = time.UnixMilli(acct.ExhaustedUntil)
	}
	if _, _, found := pickClaudeNext(store, cands, now, nil, bound, nil, 0, nil); found {
		p.UsableOther = true
	}
	if _, at, has := EarliestClaudeReset(cands, now); has && p.EarliestReset.IsZero() {
		p.EarliestReset = at
	}
}

func (w *paneWatchdog) candidates(store *ClaudeAccountStore, now time.Time) ([]ClaudeAccountCandidate, bool) {
	w.mu.Lock()
	if age := now.Sub(w.candsAt); w.candsOK && age >= 0 && age < 2*time.Minute {
		c, ok := w.cands, w.candsOK
		w.mu.Unlock()
		return c, ok
	}
	w.mu.Unlock()
	c, err := store.Candidates("")
	w.mu.Lock()
	w.cands, w.candsAt, w.candsOK = c, now, err == nil
	w.mu.Unlock()
	return c, err == nil
}

var (
	watchdogRecheck  = func(s *Session, now time.Time) { s.recheckClaudeLimitFor(now, "watchdog") }
	watchdogResumeFn = (*Session).watchdogResume
)

func (h *Hub) watchdogAct(w *paneWatchdog, s *Session, st *wdPaneState, snap paneSnap, v0 paneVerdict, now time.Time) (paneVerdict, string) {
	g := watchdogGuard(snap, v0, now)
	if g.NeedsOperator {
		return watchdogNeedsOperator(v0, g.Block)
	}
	if g.Block != "" {
		return watchdogBlockedVerdict(v0, g.Block)
	}
	if why := watchdogRepairBlock(); why != "" {
		return watchdogBlockedVerdict(v0, why)
	}
	if v, desc, done := watchdogActBudget(w, st, &v0, now); done {
		return v, desc
	}

	switch v0.Action {
	case actionRecheck:
		watchdogRecheck(s, now)
		w.mu.Lock()
		st.record(actionRecheck, "recheck limit", now)
		w.mu.Unlock()
		return v0, "recheck"
	case actionResume:
		return h.watchdogResumePane(w, s, st, v0, now)
	}
	return v0, "none"
}

func watchdogBlockedVerdict(v0 paneVerdict, why string) (paneVerdict, string) {
	v := v0
	v.Reason = v0.Reason + "; repair blocked: " + why
	return v, "blocked"
}

func watchdogNeedsOperator(v0 paneVerdict, reason string) (paneVerdict, string) {
	v := v0
	v.Verdict, v.Reason, v.Action = VerdictNeedsOperator, reason, actionNone
	return v, "none"
}

func watchdogActBudget(w *paneWatchdog, st *wdPaneState, v0 *paneVerdict, now time.Time) (v paneVerdict, desc string, done bool) {
	w.mu.Lock()
	if v0.Verdict == VerdictErrorStalled && v0.Key != "" {
		v0.Key += "@" + strconv.FormatInt(st.candSince.Unix(), 10)
	}
	if st.resumeKeyDoneLocked(*v0, now) {
		w.mu.Unlock()
		v, desc = watchdogBlockedVerdict(*v0, "this occurrence got its resume already")
		return v, desc, true
	}
	if st.dayBudgetUsedLocked(v0.Action, now) {
		w.mu.Unlock()
		v, desc = watchdogNeedsOperator(*v0, fmt.Sprintf("the budget for one day is used up (%d resumes in 24 hours)", watchdogDayBudget))
		return v, desc, true
	}
	why, hard := st.budgetBlock(v0.Action, now)
	w.mu.Unlock()
	if hard {
		v, desc = watchdogNeedsOperator(*v0, why)
		return v, desc, true
	}
	if why != "" {
		v, desc = watchdogBlockedVerdict(*v0, why)
		return v, desc, true
	}
	return paneVerdict{}, "", false
}

func (st *wdPaneState) resumeKeyDoneLocked(v0 paneVerdict, now time.Time) bool {
	if v0.Action != actionResume || v0.Key == "" {
		return false
	}
	for k, at := range st.resumedKeys {
		if now.Sub(at) >= watchdogDayWindow {
			delete(st.resumedKeys, k)
		}
	}
	_, done := st.resumedKeys[v0.Key]
	return done
}

func (st *wdPaneState) dayBudgetUsedLocked(action watchdogAction, now time.Time) bool {
	if action != actionResume {
		return false
	}
	st.dayActs = pruneBefore(st.dayActs, now.Add(-watchdogDayWindow))
	return len(st.dayActs) >= watchdogDayBudget
}

func (h *Hub) watchdogResumePane(w *paneWatchdog, s *Session, st *wdPaneState, v0 paneVerdict, now time.Time) (paneVerdict, string) {
	if why := watchdogRepairBlock(); why != "" {
		v := v0
		v.Reason = v0.Reason + "; repair blocked: " + why
		return v, "blocked"
	}
	if v0.Verdict == VerdictLimitStuck {
		w.mu.Lock()
		ask := now.Sub(st.lastRecheckAt) >= watchdogClassWindow
		if ask {
			st.lastRecheckAt = now
		}
		w.mu.Unlock()
		if ask {
			watchdogRecheck(s, now)
		}
		s.snapshotMu.Lock()
		inHand := s.quotaKind != QuotaNone || s.claudeFO.running
		s.snapshotMu.Unlock()
		if inHand {
			w.mu.Lock()
			st.record(actionResume, "recheck limit (the failover took the pane)", now)
			w.mu.Unlock()
			return v0, "recheck"
		}
	}
	if why := watchdogRepairBlock(); why != "" {
		v := v0
		v.Reason = v0.Reason + "; repair blocked: " + why
		return v, "blocked"
	}
	desc, err := watchdogResumeFn(s, now, v0.Verdict == VerdictLimitStuck)
	if err != nil {
		v := v0
		v.Reason = v0.Reason + "; resume skipped: " + err.Error()
		return v, "blocked"
	}
	w.mu.Lock()
	st.record(actionResume, desc, now)
	st.dayActs = append(st.dayActs, now)
	if v0.Key != "" {
		st.resumedKeys[v0.Key] = now
	}
	w.mu.Unlock()
	return v0, desc
}

var (
	errWatchdogLaneBusy = errors.New("the input lane is busy")
	errWatchdogScreen   = errors.New("the screen cannot be read")
	errWatchdogBox      = errors.New("the input box is not empty and not `continue`")
	errWatchdogWorking  = errors.New("the pane printed output just now")
	errWatchdogOperator = errors.New("the operator typed just now")
	errWatchdogAgent    = errors.New("the pane is not a Claude Code pane")
	errWatchdogOff      = errors.New("the repair is off")
	errWatchdogDialog   = errors.New("a dialog is open")
	errWatchdogChanged  = errors.New("the pane changed since the verdict")
	errWatchdogDone     = errors.New("a continue was typed for this limit already")
)

func WatchdogRepairEnvOff() bool {
	v := strings.ToLower(strings.TrimSpace(os.Getenv("SSG_TERMINAL_WATCHDOG_REPAIR")))
	switch v {
	case "", "1", "true", "on", "yes":
		return false
	}
	return true
}

func watchdogRepairBlock() string {
	if WatchdogRepairEnvOff() {
		return "SSG_TERMINAL_WATCHDOG_REPAIR forces the repair off"
	}
	st, err := ActiveClaudeAccountStore().Settings()
	if err != nil {
		return "the settings cannot be read"
	}
	if !st.WatchdogRepairOn() {
		return "the watchdogRepair setting is off"
	}
	return ""
}

func (s *Session) watchdogResume(now time.Time, expectLimit bool) (string, error) {
	if err := s.watchdogResumeEntry(); err != nil {
		return "", err
	}
	release, ok := s.TryInputLane()
	if !ok {
		return "", errWatchdogLaneBusy
	}
	defer release()
	screen, ok := claudeScreenFresh(s)
	if !ok {
		return "", errWatchdogScreen
	}
	typeText, err := s.watchdogResumeChecks(now, screen, expectLimit)
	if err != nil {
		return "", err
	}
	if expectLimit && s.noteMarkHeldBack(claudeLimitTextKey(screen)) {
		return "", errWatchdogDone
	}
	desc, err := s.watchdogResumeType(now, typeText)
	if err != nil {
		return "", err
	}
	if expectLimit {
		s.endLimitContinueDebt()
	}
	return desc, nil
}

func (s *Session) watchdogResumeEntry() error {
	if s.AgentSnapshot() != claudeAgentID {
		return errWatchdogAgent
	}
	if why := watchdogRepairBlock(); why != "" {
		return fmt.Errorf("%w: %s", errWatchdogOff, why)
	}
	return nil
}

func (s *Session) watchdogResumeChecks(now time.Time, screen string, expectLimit bool) (typeText bool, err error) {
	f := analyzeScreen(screen)
	if err := watchdogResumeScreenCheck(f, expectLimit); err != nil {
		return false, err
	}
	if claudeWatchdogResumeBusy(s) {
		return false, errWatchdogChanged
	}
	typeText, err = watchdogResumeBox(f)
	if err != nil {
		return false, err
	}
	if err := s.watchdogResumeQuietCheck(now); err != nil {
		return false, err
	}
	return typeText, nil
}

func watchdogResumeScreenCheck(f screenFacts, expectLimit bool) error {
	switch {
	case f.Trust != "" || f.Dialog != "":
		return errWatchdogDialog
	case f.Shell, expectLimit && f.Limit == "", !expectLimit && f.Limit != "":
		return errWatchdogChanged
	}
	return nil
}

func watchdogResumeBox(f screenFacts) (typeText bool, err error) {
	switch {
	case f.Box == claudeInputEmpty:
		return true, nil
	case f.Box == claudeInputDraft && f.Draft == watchdogContinue:
		return false, nil
	}
	return false, errWatchdogBox
}

func (s *Session) watchdogResumeQuietCheck(now time.Time) error {
	s.snapshotMu.Lock()
	last, op := s.lastOutput, s.operatorInputAt
	s.snapshotMu.Unlock()
	if !last.IsZero() && now.Sub(last) < watchdogWorkingWindow {
		return errWatchdogWorking
	}
	if !op.IsZero() && now.Sub(op) < watchdogOperatorQuiet {
		return errWatchdogOperator
	}
	return nil
}

func (s *Session) watchdogResumeType(now time.Time, typeText bool) (string, error) {
	desc := "resume: pressed Enter"
	if typeText {
		if err := s.WriteAcceptKey([]byte(watchdogContinue), watchdogSettle); err != nil {
			return "", err
		}
		sleepFunc(claudeNoticeEnterGap)
		s.snapshotMu.Lock()
		op := s.operatorInputAt
		s.snapshotMu.Unlock()
		if !op.IsZero() && now.Sub(op) < watchdogOperatorQuiet {
			return "", errWatchdogOperator
		}
		desc = "resume: typed continue and Enter"
	}
	if err := s.WriteAcceptKey([]byte{'\r'}, watchdogSettle); err != nil {
		return "", err
	}
	return desc, nil
}

func (s *Session) NoteOperatorInput() {
	if s == nil {
		return
	}
	s.snapshotMu.Lock()
	s.operatorInputAt = now()
	s.operatorKeyAt = s.operatorInputAt
	s.clearContinueNoticeLocked()
	s.snapshotMu.Unlock()
}

func (s *Session) noteTerminalReport() {
	s.snapshotMu.Lock()
	s.operatorInputAt = now()
	s.snapshotMu.Unlock()
}

func (s *Session) OperatorKeyAt() time.Time {
	s.snapshotMu.Lock()
	defer s.snapshotMu.Unlock()
	return s.operatorKeyAt
}

func (s *Session) OperatorInputAt() time.Time {
	s.snapshotMu.Lock()
	defer s.snapshotMu.Unlock()
	return s.operatorInputAt
}

func (s *Session) WriteOperatorInput(b []byte) (int, error) {
	if terminalReportOnly(b) {
		s.noteTerminalReport()
	} else {
		s.NoteOperatorInput()
		s.NoteOperatorBytes(b)
	}
	return s.WriteInput(b)
}

func terminalReportOnly(b []byte) bool {
	if len(b) == 0 {
		return false
	}
	for i := 0; i < len(b); {
		n := terminalReportLen(b[i:])
		if n == 0 {
			return false
		}
		i += n
	}
	return true
}

func terminalReportLen(b []byte) int {
	if len(b) < 3 || b[0] != 0x1b {
		return 0
	}
	switch b[1] {
	case ']':
		return terminalReportLenOSC(b)
	case '[':
		return terminalReportLenCSI(b)
	}
	return 0
}

func terminalReportLenOSC(b []byte) int {
	for j := 2; j < len(b); j++ {
		if b[j] == 0x07 {
			return j + 1
		}
		if b[j] == 0x1b && j+1 < len(b) && b[j+1] == '\\' {
			return j + 2
		}
	}
	return 0
}

func terminalReportLenCSI(b []byte) int {
	if b[2] == 'I' || b[2] == 'O' {
		return 3
	}
	j := 2
	prefix := byte(0)
	if b[j] == '?' || b[j] == '>' {
		prefix = b[j]
		j++
	}
	j = terminalReportLenCSIParams(b, j)
	if j >= len(b) {
		return 0
	}
	return terminalReportLenCSIFinal(b, j, prefix)
}

func terminalReportLenCSIParams(b []byte, j int) int {
	for j < len(b) && (b[j] >= '0' && b[j] <= '9' || b[j] == ';') {
		j++
	}
	return j
}

func terminalReportLenCSIFinal(b []byte, j int, prefix byte) int {
	if !terminalReportLenCSIFinalOK(b, j, prefix) {
		return 0
	}
	if b[j] == '$' {
		return j + 2
	}
	return j + 1
}

func terminalReportLenCSIFinalOK(b []byte, j int, prefix byte) bool {
	switch b[j] {
	case 'R':
		return prefix != '>' && j > 2+boolInt(prefix != 0)
	case 'c':
		return prefix != 0
	case 'n':
		return prefix == 0 && j > 2
	case '$':
		return prefix == '?' && j+1 < len(b) && b[j+1] == 'y'
	}
	return false
}

func boolInt(v bool) int {
	if v {
		return 1
	}
	return 0
}
