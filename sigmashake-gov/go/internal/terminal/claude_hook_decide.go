package terminal

import (
	"log"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func claudeHookTrusted(hs claudeHookPane, fresh bool, p claudeProbe) bool {
	if !fresh || !hs.sessionEndAt.IsZero() || p.status != claudeProbeFound {
		return false
	}
	if hs.sessionID != "" && p.sessionID != "" && hs.sessionID != p.sessionID {
		return false
	}
	return true
}

func claudeHookUsable(s *Session) (claudeHookPane, bool) {
	if s == nil {
		return claudeHookPane{}, false
	}
	hs, fresh := claudeHookState(s.ID)
	if !fresh || !claudeHookTrusted(hs, true, claudeSessionStateFresh(s)) {
		return hs, false
	}
	return hs, true
}

func claudeHookBusyNow(hs claudeHookPane) bool { return hs.busy || hs.bgTasks > 0 }

func claudeHookTurnStuck(hs claudeHookPane, p claudeProbe) bool {
	return hs.busy && hs.bgTasks == 0 && len(hs.liveSubagents) == 0 &&
		p.status == claudeProbeFound && p.state == "idle"
}

func claudeHookWatchdogBusy(hs claudeHookPane) bool {
	if !hs.errorAt.IsZero() {
		return hs.busy
	}
	if claudeLimitDiscountsSubagents(hs) {
		return hs.busy || claudeLiveSubagentCount(hs) > 0
	}
	return claudeHookBusyNow(hs)
}

var claudeHookRetryableErrors = map[string]bool{
	"server_error": true, "overloaded": true, "max_output_tokens": true, "unknown": true,
}

const claudeHookErrorMaxAge = 30 * time.Minute

func claudeHookKnowsTurn(hs claudeHookPane) bool { return hs.turnKnown || claudeHookBusyNow(hs) }

func claudeHookIdleOverrules(s *Session) bool {
	last := s.quietOutputRef()
	return !last.IsZero() && claudeFailoverNow().Sub(last) >= watchdogWorkingWindow
}

func (s *Session) holdExitQuietRef() (release func()) {
	s.snapshotMu.Lock()
	s.exitQuietSet, s.exitQuietAt = true, s.lastOutput
	s.snapshotMu.Unlock()
	return func() {
		s.snapshotMu.Lock()
		s.exitQuietSet, s.exitQuietAt = false, time.Time{}
		s.snapshotMu.Unlock()
	}
}

func (s *Session) quietOutputRef() time.Time {
	s.snapshotMu.Lock()
	defer s.snapshotMu.Unlock()
	if s.exitQuietSet {
		return s.exitQuietAt
	}
	return s.lastOutput
}

const claudeHookDialogLines = 40

var claudeHookDialogRow = lazyRe(`^[\s│┃║|]*[❯›>]?\s*\d[.)]\s+\S`)

const claudeHookDialogIntroMax = 12

func claudeHookDialogShown(screen string) bool {
	lines := strings.Split(screen, "\n")
	seen := 0
	for i := len(lines) - 1; i >= 0 && seen < claudeHookDialogLines; i-- {
		text := strings.TrimSpace(lines[i])
		if text == "" {
			continue
		}
		seen++
		if !strings.EqualFold(strings.Trim(text, " \t│┃║|╭╮╰╯─━"), claudeBackgroundDialogTitle) {
			continue
		}
		if claudeHookDialogMenuBelow(lines[i+1:]) {
			return true
		}
	}
	return false
}

func claudeHookDialogMenuBelow(below []string) bool {
	var m claudeHookDialogMenuScan
	for _, raw := range below {
		text := strings.TrimSpace(strings.Trim(raw, " \t│┃║|╭╮╰╯─━"))
		if text == "" {
			continue
		}
		if !m.add(raw, strings.ToLower(text)) {
			return false
		}
	}
	return m.rows > 0 && (m.footer || m.label)
}

type claudeHookDialogMenuScan struct {
	rows, intro   int
	footer, label bool
}

func (m *claudeHookDialogMenuScan) add(raw, lower string) bool {
	switch {
	case claudeHookDialogRow().MatchString(raw):
		if m.footer {
			return false
		}
		m.rows++
		if claudeHookDialogExitLabel(lower) {
			m.label = true
		}
	case claudeHookDialogFooterLine(lower):
		if m.rows == 0 {
			return false
		}
		m.footer = true
	default:
		if m.rows > 0 {
			return false
		}
		if m.intro++; m.intro > claudeHookDialogIntroMax {
			return false
		}
	}
	return true
}

func claudeHookDialogExitLabel(lower string) bool {
	return strings.Contains(lower, "stay") || strings.Contains(lower, "exit")
}

func claudeHookDialogFooterLine(lower string) bool {
	return strings.Contains(lower, "enter to confirm") || strings.Contains(lower, "esc to cancel")
}

func claudeHookDialogOpen(s *Session) bool {
	screen, ok := claudeScreenFresh(s)
	return ok && claudeHookDialogShown(screen)
}

func claudeHookIdleDetail(s *Session) (busy, waiting bool) {
	screenBusy, screenWaiting := claudeAutoBusyDetailScreen(s)
	if screenWaiting || claudeHookDialogOpen(s) {
		return true, true
	}
	if !screenBusy {
		return false, false
	}
	if p := claudeSessionStateFresh(s); p.status == claudeProbeFound && p.state == "waiting" {
		return true, false
	}
	if claudeHookIdleOverrules(s) {
		return false, false
	}
	return true, false
}

func claudeWatchdogResumeBusy(s *Session) bool {
	pr := claudeSessionStateFresh(s)
	if hs, fresh := claudeHookState(s.ID); claudeHookTrusted(hs, fresh, pr) && claudeHookKnowsTurn(hs) {
		return (claudeHookWatchdogBusy(hs) && !claudeHookTurnStuck(hs, pr)) || pr.state == "waiting"
	}
	if pr.status == claudeProbeFound && (pr.state == "waiting" || pr.state == "busy") {
		return true
	}
	return claudeToolBusyFresh(s)
}

var claudeHookGenericLimitWords = []string{"session limit", "usage limit", "hit your limit"}

var claudeHookResetsRe = lazyRe(`\bresets (?:at )?\d`)

var claudeHookNotYourLimitRe = lazyRe(`\((?:this is )?not your [^)]*\)`)

func claudeHookLimitText(text string) bool {
	kind := ClassifyProviderQuota(text)
	if kind == QuotaTokensExhausted {
		return true
	}
	n := strings.ToLower(strings.ReplaceAll(text, "’", "'"))
	n = claudeHookNotYourLimitRe().ReplaceAllString(n, " ")
	for _, w := range claudeHookGenericLimitWords {
		if strings.Contains(n, w) {
			return true
		}
	}
	if kind == QuotaRateLimited {
		return false
	}
	return claudeHookResetsRe().MatchString(n)
}

func (s *Session) NoteClaudeHookEvent(ev ClaudeHookEvent, applied bool) {
	if s == nil || !applied {
		return
	}
	s.noteCredHookEvent(ev)
	switch ev.Event {
	case hookEvUserPromptSubmit:
		s.noteClaudeHookEventPrompt(ev)
		return
	case hookEvStop:
		s.noteClaudeHookEventStop(ev)
		return
	}
	s.noteClaudeHookEventLimit(ev)
}

func (s *Session) noteClaudeHookEventPrompt(ev ClaudeHookEvent) {
	at := claudeHookEventTime(ev.TsMs)
	s.snapshotMu.Lock()
	if at.After(s.claudeFO.turnSeenAt) {
		s.claudeFO.turnSeenAt = at
	}
	s.snapshotMu.Unlock()
}

func (s *Session) noteClaudeHookEventStop(ev ClaudeHookEvent) {
	at := claudeHookEventTime(ev.TsMs)
	s.snapshotMu.Lock()
	if seen := s.claudeFO.turnSeenAt; !seen.IsZero() && !at.Before(seen) {
		s.claudeFO.turnCompletedAt = seen
	}
	s.clearLaunchFieldsLocked()
	s.snapshotMu.Unlock()
}

func hookEventReportsLimit(ev ClaudeHookEvent) bool {
	return ev.Event == hookEvStopFailure && ev.Error == "rate_limit" && claudeHookLimitText(ev.ErrorText)
}

func (s *Session) latchHookLimit(ev ClaudeHookEvent) bool {
	set := LoadInferenceSettings()
	s.snapshotMu.Lock()
	defer s.snapshotMu.Unlock()
	if s.billsAPIKeyNowForLocked(set) || (ClassifyAPILimit(ev.ErrorText) != "" && s.billsAPIKeyLockedFor(set)) {
		return false
	}
	now, ok := s.quotaLatchGateLocked()
	latched := ok && s.latchQuotaKindLocked(QuotaTokensExhausted, now)
	if latched || s.quotaKind != QuotaNone {
		s.quotaFromClaude = true
	}
	return latched
}

func (s *Session) noteClaudeHookEventLimit(ev ClaudeHookEvent) {
	if !hookEventReportsLimit(ev) {
		return
	}
	if !s.latchHookLimit(ev) {
		return
	}
	log.Printf("[terminal/claude-failover] session %s: a hook StopFailure reports a usage limit — latching the quota", s.ID)
	s.maybeStartClaudeFailover()
}

const claudeHookSnapshotTTL = 2 * time.Second

var claudeHookSnapshotNow = time.Now

func (s *Session) claudeHookProbeCached() claudeProbe {
	if p, ok := s.hookProbeFresh(); ok {
		return p
	}
	s.hookProbeMu.Lock()
	defer s.hookProbeMu.Unlock()
	if p, ok := s.hookProbeFresh(); ok {
		return p
	}
	p := claudeSessionStateFresh(s)
	now := claudeHookSnapshotNow()
	s.snapshotMu.Lock()
	s.hookProbeAt, s.hookProbe = now, p
	s.snapshotMu.Unlock()
	return p
}

func (s *Session) hookProbeFresh() (claudeProbe, bool) {
	now := claudeHookSnapshotNow()
	s.snapshotMu.Lock()
	defer s.snapshotMu.Unlock()
	if at := s.hookProbeAt; !at.IsZero() && !now.Before(at) && now.Sub(at) < claudeHookSnapshotTTL {
		return s.hookProbe, true
	}
	return claudeProbe{}, false
}

func (s *Session) ClaudeHookSnapshot() (fresh, busy bool, bgTasks int) {
	f := s.claudeHookFacts(false)
	return f.fresh, f.busy, f.bgTasks
}

func (s *Session) ClaudeHookCrons() (count int, known bool) {
	f := s.claudeHookFacts(false)
	if !f.fresh || !f.cronsKnown {
		return 0, false
	}
	return f.crons, true
}

type ClaudeHookView struct {
	BgTasks       int
	Crons         int
	LastEventAtMs int64
	TurnDoneSeq   uint64
	Fresh, Busy   bool
	CronsKnown    bool
}

func (s *Session) ClaudeHookViewSnapshot() ClaudeHookView {
	f := s.claudeHookFacts(true)
	v := ClaudeHookView{Fresh: f.fresh, Busy: f.busy, BgTasks: f.bgTasks, Crons: f.crons, CronsKnown: f.cronsKnown, LastEventAtMs: f.lastEventMs}
	if s != nil {
		v.TurnDoneSeq = claudeHookTurnDoneSeq(s.ID)
	}
	return v
}

type claudeHookFacts struct {
	bgTasks     int
	crons       int
	lastEventMs int64
	fresh, busy bool
	cronsKnown  bool
}

func (s *Session) claudeHookFacts(wantLast bool) claudeHookFacts {
	if s == nil {
		return claudeHookFacts{}
	}
	hs, fresh := claudeHookState(s.ID)
	if hs.lastEventAt.IsZero() || (!fresh && !wantLast) || !claudeHookKnowsTurn(hs) {
		return claudeHookFacts{}
	}
	if !hs.sessionEndAt.IsZero() {
		return claudeHookFacts{}
	}
	if !claudeHookTrusted(hs, true, s.claudeHookProbeCached()) {
		return claudeHookFacts{}
	}
	f := claudeHookFacts{lastEventMs: hs.lastEventAt.UnixMilli()}
	if fresh {
		f.fresh, f.busy, f.bgTasks, f.crons, f.cronsKnown = true, hs.busy, hs.bgTasks, hs.cronCount, hs.cronKnown
	}
	return f
}

var claudeProbeOverride atomic.Pointer[func(s *Session) bool]

func claudeSessionStateDefault(s *Session) claudeProbe {
	if f := claudeProbeOverride.Load(); f != nil {
		if (*f)(s) {
			return claudeProbe{status: claudeProbeFound, state: "idle"}
		}
		return claudeProbe{status: claudeProbeAbsent}
	}
	return claudeNoticeProbe(s)
}

func SetClaudeProbeForTest(alive func(s *Session) bool) (restore func()) {
	if !testing.Testing() {
		panic("terminal.SetClaudeProbeForTest called outside a test binary")
	}
	if alive == nil {
		panic("terminal.SetClaudeProbeForTest: alive is nil")
	}
	prev := claudeProbeOverride.Swap(&alive)
	return func() { claudeProbeOverride.Store(prev) }
}

const (
	closeOnDoneGrace     = 120 * time.Second
	claudeSessionEndExit = "prompt_input_exit"
)

func (s *Session) NoteCloseOnDone(on bool) {
	s.snapshotMu.Lock()
	defer s.snapshotMu.Unlock()
	if s.closeOnDone == on {
		return
	}
	s.closeOnDone = on
	s.dirty = true
}

func (s *Session) CloseOnDone() bool {
	s.snapshotMu.Lock()
	defer s.snapshotMu.Unlock()
	return s.closeOnDone
}

func (s *Session) loadCloseOnDone(sr sessionRecord) {
	s.closeOnDone = sr.CloseOnDone && sr.Agent == claudeAgentID
}

func closeOnDoneStart(hs claudeHookPane) (from time.Time, viaEnd, ok bool) {
	if hs.lastActiveAt.IsZero() {
		return time.Time{}, false, false
	}
	switch hs.lastActiveEv {
	case hookEvSessionEnd:
		return hs.lastActiveAt, true, hs.sessionEndReason == claudeSessionEndExit
	case hookEvStop:
		return hs.lastActiveAt, false, closeOnDoneStopQuiet(hs)
	}
	return time.Time{}, false, false
}

func closeOnDoneStopQuiet(hs claudeHookPane) bool {
	return hs.sessionEndAt.IsZero() && hs.turnKnown && !hs.busy &&
		hs.bgTasks == 0 && len(hs.liveSubagents) == 0 &&
		hs.cronKnown && hs.cronCount == 0 && hs.cronQuiet &&
		hs.cronReportMs == hs.lastActiveAt.UnixMilli()
}

func (h *Hub) closeOnDoneTick() { h.closeOnDoneSweep(claudeHookNow()) }

func (h *Hub) closeOnDoneSweep(now time.Time) {
	if h.adoptHalt.Load() {
		return
	}
	h.mu.RLock()
	var tasks []*Session
	for _, s := range h.sessions {
		if s.CloseOnDone() {
			tasks = append(tasks, s)
		}
	}
	h.mu.RUnlock()
	for _, s := range tasks {
		if due, seen := h.closeOnDoneDue(s, now); due && h.closeOnDoneStill(s, seen) && h.Kill(s.ID) {
			log.Printf("terminal: closed the task window %s (the Claude work is done)", short8(s.ID))
		}
	}
}

type closeOnDoneSeen struct {
	typedAt      time.Time
	lastActiveEv string
	lastActiveAt time.Time
	resumeAt     time.Time
}

func (h *Hub) closeOnDoneStill(s *Session, seen closeOnDoneSeen) bool {
	if h.adoptHalt.Load() {
		return false
	}
	s.snapshotMu.Lock()
	typedAt, dormant, switching := s.operatorInputAt, s.dormant, s.claudeFailoverPendingLocked()
	s.snapshotMu.Unlock()
	if dormant || switching {
		return false
	}
	hs, known := claudeHookLookup(s.ID)
	return known && typedAt.Equal(seen.typedAt) && hs.lastActiveEv == seen.lastActiveEv &&
		hs.lastActiveAt.Equal(seen.lastActiveAt) && hs.resumeAt.Equal(seen.resumeAt)
}

func dropClaudeHookDone(id string, hs claudeHookPane) {
	claudeHookStore.mu.Lock()
	defer claudeHookStore.mu.Unlock()
	p := claudeHookStore.panes[id]
	if p == nil || p.lastActiveEv != hs.lastActiveEv || !p.lastActiveAt.Equal(hs.lastActiveAt) || !p.resumeAt.Equal(hs.resumeAt) {
		return
	}
	p.lastActiveEv, p.lastActiveAt, p.resumeAt = "", time.Time{}, time.Time{}
	claudeHookStore.ver++
}

func (h *Hub) closeOnDoneDue(s *Session, now time.Time) (due bool, seen closeOnDoneSeen) {
	typedAt, open := closeOnDoneOpen(s)
	if !open {
		return false, seen
	}
	hs, known := claudeHookLookup(s.ID)
	if !known {
		return false, seen
	}
	from, viaEnd, done := closeOnDoneStart(hs)
	if !done {
		return false, seen
	}
	seen = closeOnDoneSeen{typedAt: typedAt, lastActiveEv: hs.lastActiveEv, lastActiveAt: hs.lastActiveAt, resumeAt: hs.resumeAt}
	if !closeOnDoneGraceOver(from, now, typedAt, h.bootedAt, hs.resumeAt) {
		return false, seen
	}
	return closeOnDoneProven(s, hs, viaEnd), seen
}

func closeOnDoneOpen(s *Session) (typedAt time.Time, open bool) {
	s.snapshotMu.Lock()
	agent, dormant, switching, typedAt := s.Agent, s.dormant, s.claudeFailoverPendingLocked(), s.operatorInputAt
	s.snapshotMu.Unlock()
	return typedAt, agent == claudeAgentID && !dormant && !switching
}

func closeOnDoneGraceOver(from, now time.Time, marks ...time.Time) bool {
	for _, t := range marks {
		if t.After(from) {
			from = t
		}
	}
	return now.Sub(from) >= closeOnDoneGrace
}

func closeOnDoneProven(s *Session, hs claudeHookPane, viaEnd bool) bool {
	p := claudeSessionStateFresh(s)
	if viaEnd {
		return p.status == claudeProbeAbsent
	}
	if p.status != claudeProbeFound || p.state != "idle" || p.sessionID == "" || p.sessionID != hs.sessionID {
		return false
	}
	if hs.resumeAt.IsZero() {
		return true
	}
	if !claudeTranscriptQuietSince(hs.sessionID, hs.lastActiveAt.UnixMilli(), hs.slot) {
		dropClaudeHookDone(s.ID, hs)
		return false
	}
	return true
}

func claudeHookEventTime(tsMs int64) time.Time {
	now := claudeHookNow()
	if tsMs <= 0 || tsMs > now.Add(claudeHookFutureSkew).UnixMilli() {
		return now
	}
	return time.UnixMilli(tsMs)
}
