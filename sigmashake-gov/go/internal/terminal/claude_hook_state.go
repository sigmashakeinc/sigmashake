package terminal

import (
	"errors"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

const (
	hookEvSessionStart     = "SessionStart"
	hookEvUserPromptSubmit = "UserPromptSubmit"
	hookEvStop             = "Stop"
	hookEvStopFailure      = "StopFailure"
	hookEvSubagentStart    = "SubagentStart"
	hookEvSubagentStop     = "SubagentStop"
	hookEvNotification     = "Notification"
	hookEvSessionEnd       = "SessionEnd"
)

var claudeHookEvents = map[string]bool{
	hookEvSessionStart: true, hookEvUserPromptSubmit: true, hookEvStop: true,
	hookEvStopFailure: true, hookEvSubagentStart: true, hookEvSubagentStop: true,
	hookEvNotification: true, hookEvSessionEnd: true,
}

const (
	claudeHookMaxSubagents   = 256
	claudeHookMaxPanes       = 4096
	claudeHookMaxText        = 300
	claudeHookMaxField       = 128
	claudeHookMaxKinds       = 8
	claudeHookFutureSkew     = time.Minute
	claudeHookSubagentMaxAge = time.Hour
	claudeHookTombstoneTTL   = time.Minute
)

var claudeHookFreshTTL = 10 * time.Minute

var claudeHookNow = time.Now

var (
	ErrClaudeHookBadEvent        = errors.New("terminal: invalid claude hook event")
	ErrClaudeHookSessionMismatch = errors.New("terminal: claude hook event is for another conversation")
)

type ClaudeHookEvent struct {
	Event            string   `json:"event"`
	SessionID        string   `json:"session_id"`
	Pane             string   `json:"pane"`
	Slot             string   `json:"slot,omitempty"`
	Source           string   `json:"source,omitempty"`
	Reason           string   `json:"reason,omitempty"`
	Error            string   `json:"error,omitempty"`
	ErrorText        string   `json:"error_text,omitempty"`
	LimitKind        string   `json:"limit_kind,omitempty"`
	BgCount          *int     `json:"bg_count,omitempty"`
	BgKinds          []string `json:"bg_kinds,omitempty"`
	BgUnknown        bool     `json:"bg_unknown,omitempty"`
	CronCount        *int     `json:"cron_count,omitempty"`
	AgentID          string   `json:"agent_id,omitempty"`
	AgentType        string   `json:"agent_type,omitempty"`
	NotificationType string   `json:"notification_type,omitempty"`
	TsMs             int64    `json:"ts_ms"`
	CronZeroProofMs  int64    `json:"-"`
}

type claudeHookPane struct {
	busySince          time.Time
	lastStopAt         time.Time
	sessionStartAt     time.Time
	bgKinds            []string
	limitHitAt         time.Time
	limitSeenAt        time.Time
	errorAt            time.Time
	sessionEndAt       time.Time
	lastNotificationAt time.Time
	lastActiveAt       time.Time
	resumeAt           time.Time
	endedDoneStopAt    time.Time
	lastEventAt        time.Time
	sessionID          string
	slot               string
	limitText          string
	limitKind          string
	errorKind          string
	sessionEndReason   string
	lastNotification   string
	lastActiveEv       string
	bgTasks            int
	bgSubagents        int
	turnDoneSeq        uint64
	cronCount          int
	cronReportMs       int64
	liveSubagents      map[string]time.Time
	lastTsMs           int64
	events             map[string]int
	stale              int
	busy               bool
	turnKnown          bool
	subagentsPruned    bool
	cronKnown          bool
	cronQuiet          bool
	restored           bool
}

var claudeHookStore = struct {
	mu         sync.Mutex
	panes      map[string]*claudeHookPane
	tombstones map[string]int64
	ver        uint64
}{panes: map[string]*claudeHookPane{}, tombstones: map[string]int64{}}

func claudeHookState(id string) (claudeHookPane, bool) {
	claudeHookStore.mu.Lock()
	defer claudeHookStore.mu.Unlock()
	p, ok := claudeHookStore.panes[id]
	if !ok {
		return claudeHookPane{}, false
	}
	return p.copyLocked(), p.freshLocked(claudeHookNow())
}

func claudeHookTurnDoneSeq(id string) uint64 {
	claudeHookStore.mu.Lock()
	defer claudeHookStore.mu.Unlock()
	if p, ok := claudeHookStore.panes[id]; ok {
		return p.turnDoneSeq
	}
	return 0
}

func (p *claudeHookPane) freshLocked(now time.Time) bool {
	return !p.restored && !p.lastEventAt.IsZero() && now.Sub(p.lastEventAt) <= claudeHookFreshTTL
}

func claudeHookLookup(id string) (claudeHookPane, bool) {
	claudeHookStore.mu.Lock()
	defer claudeHookStore.mu.Unlock()
	p, ok := claudeHookStore.panes[id]
	if !ok {
		return claudeHookPane{}, false
	}
	return p.copyLocked(), true
}

func (p *claudeHookPane) copyLocked() claudeHookPane {
	p.pruneSubagentsLocked(claudeHookNow())
	c := *p
	c.bgKinds = append([]string(nil), p.bgKinds...)
	c.liveSubagents = make(map[string]time.Time, len(p.liveSubagents))
	for k, v := range p.liveSubagents {
		c.liveSubagents[k] = v
	}
	c.events = make(map[string]int, len(p.events))
	for k, v := range p.events {
		c.events[k] = v
	}
	return c
}

func (p *claudeHookPane) pruneSubagentsLocked(now time.Time) {
	for id, started := range p.liveSubagents {
		if now.Sub(started) > claudeHookSubagentMaxAge {
			delete(p.liveSubagents, id)
			p.subagentsPruned = true
		}
	}
}

func (p *claudeHookPane) bgCountIsSubagentsOnly() bool {
	for _, k := range p.bgKinds {
		if k = strings.ToLower(k); k != "local_agent" && k != "agent" {
			return false
		}
	}
	return p.bgTasks <= p.bgSubagents
}

func forgetClaudeHookState(id string) {
	claudeHookStore.mu.Lock()
	defer claudeHookStore.mu.Unlock()
	delete(claudeHookStore.panes, id)
	claudeLoopForget(id)
	claudeHookStore.ver++
	now := claudeHookNow()
	for tid, ms := range claudeHookStore.tombstones {
		if now.Sub(time.UnixMilli(ms)) > claudeHookTombstoneTTL {
			delete(claudeHookStore.tombstones, tid)
		}
	}
	if id != "" && len(claudeHookStore.tombstones) < claudeHookMaxPanes {
		claudeHookStore.tombstones[id] = now.UnixMilli()
	}
}

func ForgetClaudeHookState(id string) { forgetClaudeHookState(id) }

var (
	hookEmailRe = lazyRe(`[A-Za-z0-9._%+\-]+@[A-Za-z0-9\-]+(?:\.[A-Za-z0-9\-]+)+`)
	hookTokenRe = lazyRe(`[A-Za-z0-9_\-]{24,}`)
)

func noteClaudeHookLimit(id, text string) {
	claudeHookStore.mu.Lock()
	defer claudeHookStore.mu.Unlock()
	p, ok := claudeHookStore.panes[id]
	if !ok || !p.limitHitAt.IsZero() {
		return
	}
	now := claudeHookNow()
	p.limitHitAt, p.limitSeenAt = now, now
	p.limitText = clipHookText(RedactClaudeHookText(text), claudeHookMaxText)
	p.limitKind = ClaudeLimitKind(text)
	claudeHookStore.ver++
}

func RedactClaudeHookText(s string) string {
	s = hookEmailRe().ReplaceAllString(s, "[email]")
	return hookTokenRe().ReplaceAllStringFunc(s, func(tok string) string {
		if strings.ContainsAny(tok, "0123456789") {
			return "[redacted]"
		}
		return tok
	})
}

func clipHookText(s string, n int) string {
	s = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return ' '
		}
		return r
	}, s)
	s = strings.TrimSpace(s)
	if len(s) <= n {
		return s
	}
	s = s[:n]
	for !utf8.ValidString(s) && len(s) > 0 {
		s = s[:len(s)-1]
	}
	return s
}

func validHookID(s string) bool {
	if s == "" || len(s) > claudeHookMaxField {
		return false
	}
	for i := 0; i < len(s); i++ {
		if !validHookIDChar(s[i]) {
			return false
		}
	}
	return true
}

func validHookIDChar(c byte) bool {
	return hookIDAlnum(c) || c == '-' || c == '_' || c == '.' || c == ':'
}

func hookIDAlnum(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9'
}

func evictOldestPaneLocked() {
	var oldest string
	var oldestAt time.Time
	first := true
	for id, p := range claudeHookStore.panes {
		if first || p.lastEventAt.Before(oldestAt) {
			oldest, oldestAt, first = id, p.lastEventAt, false
		}
	}
	if !first {
		delete(claudeHookStore.panes, oldest)
		claudeLoopForget(oldest)
	}
}

func ApplyClaudeHookEvent(ev ClaudeHookEvent) (applied bool, err error) {
	applied, _, err = applyClaudeHookEvent(ev)
	return applied, err
}

func ApplyClaudeHookEventProved(ev ClaudeHookEvent) (applied, cronDropped bool, err error) {
	ev.CronZeroProofMs = 0
	if ev.Event == hookEvSessionStart && ev.Source != "compact" {
		ev.CronZeroProofMs = ProveClaudeHookCronZero(ev)
	}
	return applyClaudeHookEvent(ev)
}

func applyClaudeHookEvent(ev ClaudeHookEvent) (applied, cronDropped bool, err error) {
	applied, cronDropped, err = foldClaudeHookEvent(ev)
	if applied {
		queueClaudeLoop(ev.Pane)
	}
	return applied, cronDropped, err
}

func foldClaudeHookEvent(ev ClaudeHookEvent) (applied, cronDropped bool, err error) {
	if !claudeHookEvents[ev.Event] || !validHookID(ev.Pane) || !validHookID(ev.SessionID) {
		return false, false, ErrClaudeHookBadEvent
	}
	now := claudeHookNow()
	ts := claudeHookEventTs(ev.TsMs, now)
	slot := clipHookText(ev.Slot, claudeHookMaxField)

	claudeHookStore.mu.Lock()
	defer claudeHookStore.mu.Unlock()
	if tombstoneHoldsLocked(ev.Pane, ts, now) {
		return false, false, nil
	}
	p := claudeHookPaneForLocked(ev.Pane)
	sameConv := p.sessionID != "" && p.sessionID == ev.SessionID
	wasKnown := p.cronKnown
	stale, err := p.bindLocked(ev, ts)
	if err != nil {
		return false, false, err
	}
	if stale || ts < p.lastTsMs {
		p.stale++
		return false, false, nil
	}
	p.acceptEventLocked(ev, ts, slot, now, sameConv)
	claudeHookStore.ver++
	return true, wasKnown && !p.cronKnown, nil
}

func claudeHookEventTs(ts int64, now time.Time) int64 {
	if ts <= 0 || ts > now.Add(claudeHookFutureSkew).UnixMilli() {
		return now.UnixMilli()
	}
	return ts
}

func claudeHookPaneForLocked(id string) *claudeHookPane {
	p := claudeHookStore.panes[id]
	if p == nil {
		if len(claudeHookStore.panes) >= claudeHookMaxPanes {
			evictOldestPaneLocked()
		}
		p = &claudeHookPane{
			liveSubagents: map[string]time.Time{}, events: map[string]int{},
		}
		claudeHookStore.panes[id] = p
	}
	return p
}

func (p *claudeHookPane) acceptEventLocked(ev ClaudeHookEvent, ts int64, slot string, now time.Time, sameConv bool) {
	if slot != "" {
		p.slot = slot
	}
	p.events[ev.Event]++
	p.lastEventAt = now
	p.lastTsMs = ts
	p.pruneSubagentsLocked(now)
	keep := p.cronKeepForStartLocked(ev, now, sameConv)
	doneStop := p.doneStopBeforeResumeLocked(ev, sameConv)
	p.restored = false
	p.fold(ev, time.UnixMilli(ts), now)
	if keep != nil && ev.CronCount == nil {
		p.putBackCronKeepLocked(keep, doneStop, time.UnixMilli(ts))
	}
}

func tombstoneHoldsLocked(pane string, ts int64, now time.Time) bool {
	tomb, ok := claudeHookStore.tombstones[pane]
	if !ok {
		return false
	}
	if now.Sub(time.UnixMilli(tomb)) > claudeHookTombstoneTTL {
		delete(claudeHookStore.tombstones, pane)
		return false
	}
	return ts < tomb
}

func (p *claudeHookPane) putBackCronKeepLocked(keep *cronKeep, doneStop, at time.Time) {
	p.cronCount, p.cronKnown = keep.count, true
	p.cronReportMs, p.cronQuiet = keep.reportMs, keep.quiet
	if keep.count == 0 && keep.quiet && !doneStop.IsZero() {
		p.keepDoneAcrossResumeLocked(doneStop, at)
	}
}

type cronKeep struct {
	count    int
	reportMs int64
	quiet    bool
}

const claudeHookCronZeroMaxAge = 24 * time.Hour

func (p *claudeHookPane) cronKeepForStartLocked(ev ClaudeHookEvent, now time.Time, sameConv bool) *cronKeep {
	if !claudeHookStartKeepable(ev, sameConv) || !p.cronKnown {
		return nil
	}
	if p.cronCount > 0 {
		return &cronKeep{count: p.cronCount, reportMs: p.cronReportMs, quiet: p.cronQuiet}
	}
	if !p.cronQuiet || p.cronReportMs <= 0 || ev.CronZeroProofMs != p.cronReportMs {
		return nil
	}
	if age := now.Sub(time.UnixMilli(p.cronReportMs)); age < -claudeHookFutureSkew || age > claudeHookCronZeroMaxAge {
		return nil
	}
	return &cronKeep{count: 0, reportMs: p.cronReportMs, quiet: true}
}

func claudeHookStartKeepable(ev ClaudeHookEvent, sameConv bool) bool {
	return ev.Event == hookEvSessionStart && ev.Source != "compact" && sameConv
}

func (p *claudeHookPane) doneStopBeforeResumeLocked(ev ClaudeHookEvent, sameConv bool) time.Time {
	if ev.Event != hookEvSessionStart || ev.Source != "resume" || !sameConv {
		return time.Time{}
	}
	return p.doneStopMarkLocked()
}

func (p *claudeHookPane) doneStopMarkLocked() time.Time {
	from, viaEnd, ok := closeOnDoneStart(p.copyLocked())
	if ok && !viaEnd {
		return from
	}
	if p.lastActiveEv == hookEvSessionEnd && p.sessionEndReason != claudeSessionEndExit {
		return p.endedDoneStopAt
	}
	return time.Time{}
}

func (p *claudeHookPane) keepDoneAcrossResumeLocked(stop, at time.Time) {
	p.lastActiveEv, p.lastActiveAt = hookEvStop, stop
	p.resumeAt = at
}

func (p *claudeHookPane) bindLocked(ev ClaudeHookEvent, ts int64) (stale bool, err error) {
	if p.sessionID == "" || p.sessionID == ev.SessionID {
		p.sessionID = ev.SessionID
		return false, nil
	}
	isStart := ev.Event == hookEvSessionStart
	if isStart || !p.sessionEndAt.IsZero() {
		if ts < p.lastTsMs {
			return true, nil
		}
		p.rebindLocked(ev.SessionID, ts, isStart && ev.Source == "compact")
		return false, nil
	}
	if ts >= p.lastTsMs {
		p.lastEventAt = time.Time{}
	}
	return false, ErrClaudeHookSessionMismatch
}

func (p *claudeHookPane) rebindLocked(id string, ts int64, keep bool) {
	p.sessionID = id
	if !keep {
		p.resetSessionLocked()
		p.sessionStartAt = time.UnixMilli(ts)
	}
	if ts > p.lastTsMs {
		p.lastTsMs = ts
	}
}

func (p *claudeHookPane) resetSessionLocked() {
	p.busy = false
	p.busySince = time.Time{}
	p.turnKnown = false
	p.bgTasks = 0
	p.bgKinds = nil
	p.bgSubagents, p.subagentsPruned = 0, false
	p.cronCount, p.cronKnown = 0, false
	p.cronReportMs, p.cronQuiet = 0, false
	p.liveSubagents = map[string]time.Time{}
	p.limitHitAt = time.Time{}
	p.limitText = ""
	p.limitKind = ""
	p.limitSeenAt = time.Time{}
	p.errorAt = time.Time{}
	p.errorKind = ""
	p.sessionEndAt = time.Time{}
	p.sessionEndReason = ""
	p.lastNotification = ""
	p.lastNotificationAt = time.Time{}
}

func (p *claudeHookPane) fold(ev ClaudeHookEvent, at, now time.Time) {
	hadSubagents := false
	wasBusy := p.busy
	p.markActivityLocked(ev, at)
	switch ev.Event {
	case hookEvSessionStart:
		p.foldSessionStartLocked(ev, at)
	case hookEvUserPromptSubmit:
		p.foldUserPromptLocked(at)
	case hookEvStop:
		hadSubagents = p.foldStopLocked(ev, at)
	case hookEvStopFailure:
		p.foldStopFailureLocked(ev, at, now)
	case hookEvSubagentStart:
		p.foldSubagentStartLocked(ev, now)
	case hookEvSubagentStop:
		p.foldSubagentStopLocked(ev)
	case hookEvNotification:
		p.foldNotificationLocked(ev, at)
	case hookEvSessionEnd:
		p.foldSessionEndLocked(ev, at)
	}
	p.foldCronCountLocked(ev, at, wasBusy, hadSubagents)
}

func (p *claudeHookPane) foldSubagentStopLocked(ev ClaudeHookEvent) {
	_, wasLive := p.liveSubagents[clipHookText(ev.AgentID, claudeHookMaxField)]
	delete(p.liveSubagents, clipHookText(ev.AgentID, claudeHookMaxField))
	if wasLive && len(p.liveSubagents) == 0 && p.bgCountIsSubagentsOnly() {
		p.bgTasks, p.bgKinds, p.bgSubagents = 0, nil, 0
	}
}

func (p *claudeHookPane) foldSessionStartLocked(ev ClaudeHookEvent, at time.Time) {
	if ev.Source != "compact" {
		p.resetSessionLocked()
		p.sessionStartAt = at
		p.turnKnown = true
	}
}

func (p *claudeHookPane) foldUserPromptLocked(at time.Time) {
	p.busy = true
	p.turnKnown = true
	p.busySince = at
	p.errorAt, p.errorKind = time.Time{}, ""
	p.cronCount, p.cronKnown = 0, false
}

func (p *claudeHookPane) foldStopLocked(ev ClaudeHookEvent, at time.Time) (hadSubagents bool) {
	p.turnDoneSeq++
	p.busy = false
	p.turnKnown = true
	p.lastStopAt = at
	p.errorAt, p.errorKind = time.Time{}, ""
	p.limitHitAt, p.limitText, p.limitSeenAt = time.Time{}, "", time.Time{}
	p.limitKind = ""
	hadSubagents = len(p.liveSubagents) > 0
	if ev.BgCount != nil {
		p.bgTasks = clampInt(*ev.BgCount, 0, 1<<16)
		p.bgKinds = cleanKinds(ev.BgKinds)
		p.bgSubagents = len(p.liveSubagents)
		if p.bgTasks == 0 {
			p.liveSubagents = map[string]time.Time{}
			p.bgSubagents, p.subagentsPruned = 0, false
		}
	} else if ev.BgUnknown {
		if p.bgTasks < 1 {
			p.bgTasks = 1
		}
		p.bgKinds = []string{"unknown"}
		p.bgSubagents = 0
	}
	return hadSubagents
}

func (p *claudeHookPane) foldStopFailureLocked(ev ClaudeHookEvent, at, now time.Time) {
	p.busy = false
	p.turnKnown = true
	p.cronCount, p.cronKnown = 0, false
	if ev.Error == "rate_limit" {
		p.limitHitAt = at
		p.limitText = clipHookText(RedactClaudeHookText(ev.ErrorText), claudeHookMaxText)
		p.limitKind = cleanClaudeLimitKind(ev.LimitKind)
		p.limitSeenAt = now
	} else {
		p.errorAt = at
		if p.errorKind = clipHookText(ev.Error, claudeHookMaxField); p.errorKind == "" {
			p.errorKind = "unknown"
		}
	}
}

func (p *claudeHookPane) foldSubagentStartLocked(ev ClaudeHookEvent, now time.Time) {
	if id := clipHookText(ev.AgentID, claudeHookMaxField); id != "" {
		if _, ok := p.liveSubagents[id]; ok || len(p.liveSubagents) < claudeHookMaxSubagents {
			p.liveSubagents[id] = now
		}
	}
}

func (p *claudeHookPane) foldNotificationLocked(ev ClaudeHookEvent, at time.Time) {
	p.lastNotification = clipHookText(ev.NotificationType, claudeHookMaxField)
	p.lastNotificationAt = at
	if ev.NotificationType == "idle_prompt" {
		if p.busy {
			p.cronCount, p.cronKnown = 0, false
		}
		p.busy = false
		p.turnKnown = true
	}
}

func (p *claudeHookPane) foldSessionEndLocked(ev ClaudeHookEvent, at time.Time) {
	p.sessionEndAt = at
	p.sessionEndReason = clipHookText(ev.Reason, claudeHookMaxField)
	p.busy = false
	p.bgTasks = 0
	p.bgKinds = nil
	p.bgSubagents, p.subagentsPruned = 0, false
	p.liveSubagents = map[string]time.Time{}
}

func (p *claudeHookPane) markActivityLocked(ev ClaudeHookEvent, at time.Time) {
	endedDone := time.Time{}
	if ev.Event == hookEvSessionEnd && clipHookText(ev.Reason, claudeHookMaxField) != claudeSessionEndExit {
		endedDone = p.doneStopMarkLocked()
	}
	if ev.Event != hookEvNotification || ev.NotificationType != "idle_prompt" {
		p.lastActiveEv, p.lastActiveAt = ev.Event, at
		p.resumeAt = time.Time{}
		p.endedDoneStopAt = endedDone
	}
}

func (p *claudeHookPane) foldCronCountLocked(ev ClaudeHookEvent, at time.Time, wasBusy, hadSubagents bool) {
	if ev.CronCount == nil {
		return
	}
	n := clampInt(*ev.CronCount, -1, 1<<16)
	switch {
	case n < 0:
		p.cronCount, p.cronKnown = 0, false
	case ev.Event == hookEvUserPromptSubmit:
	case p.idlePromptKeepsReportLocked(ev, n, wasBusy):
	case hookEventEndsTurn(ev):
		p.foldCronTurnEndLocked(ev, n, at, hadSubagents)
	case n > 0:
		if !p.cronKnown || n > p.cronCount {
			p.cronCount = n
		}
		p.cronKnown = true
	}
}

func hookEventEndsTurn(ev ClaudeHookEvent) bool {
	return ev.Event == hookEvStop || ev.Event == hookEvStopFailure ||
		(ev.Event == hookEvNotification && ev.NotificationType == "idle_prompt")
}

func (p *claudeHookPane) idlePromptKeepsReportLocked(ev ClaudeHookEvent, n int, wasBusy bool) bool {
	return ev.Event == hookEvNotification && ev.NotificationType == "idle_prompt" &&
		!wasBusy && p.cronKnown && n == p.cronCount
}

func (p *claudeHookPane) foldCronTurnEndLocked(ev ClaudeHookEvent, n int, at time.Time, hadSubagents bool) {
	p.cronCount, p.cronKnown = n, true
	p.cronReportMs = at.UnixMilli()
	p.cronQuiet = ev.Event == hookEvStop && ev.BgCount != nil && *ev.BgCount == 0 && !hadSubagents
}

func clampInt(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

func cleanKinds(in []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, k := range in {
		k = clipHookText(k, 32)
		if k == "" || seen[k] {
			continue
		}
		seen[k] = true
		out = append(out, k)
	}
	sort.Strings(out)
	if len(out) > claudeHookMaxKinds {
		out = out[:claudeHookMaxKinds]
	}
	return out
}

//goperf:ignore GP001 wire key order
type ClaudeHookStateView struct {
	Pane               string          `json:"pane"`
	SessionID          string          `json:"sessionId"`
	Slot               string          `json:"slot,omitempty"`
	Fresh              bool            `json:"fresh"`
	TurnKnown          bool            `json:"turnKnown"`
	Busy               bool            `json:"busy"`
	BusySinceMs        int64           `json:"busySinceMs,omitempty"`
	LastStopAtMs       int64           `json:"lastStopAtMs,omitempty"`
	BgTasks            int             `json:"bgTasks"`
	BgKinds            []string        `json:"bgKinds,omitempty"`
	Crons              int             `json:"crons"`
	CronsKnown         bool            `json:"cronsKnown"`
	LiveSubagents      int             `json:"liveSubagents"`
	LimitHitAtMs       int64           `json:"limitHitAtMs,omitempty"`
	LimitText          string          `json:"limitText,omitempty"`
	LimitKind          string          `json:"limitKind,omitempty"`
	ErrorAtMs          int64           `json:"errorAtMs,omitempty"`
	ErrorKind          string          `json:"errorKind,omitempty"`
	SessionEndAtMs     int64           `json:"sessionEndAtMs,omitempty"`
	SessionEndReason   string          `json:"sessionEndReason,omitempty"`
	LastNotification   string          `json:"lastNotification,omitempty"`
	LastNotificationMs int64           `json:"lastNotificationAtMs,omitempty"`
	LastEventAtMs      int64           `json:"lastEventAtMs"`
	Events             map[string]int  `json:"events"`
	StaleEvents        int             `json:"staleEvents,omitempty"`
	Loop               *ClaudeLoopView `json:"loop,omitempty"`
}

func msOrZero(t time.Time) int64 {
	if t.IsZero() {
		return 0
	}
	return t.UnixMilli()
}

func ClaudeHookStates() []ClaudeHookStateView {
	claudeHookStore.mu.Lock()
	now := claudeHookNow()
	out := make([]ClaudeHookStateView, 0, len(claudeHookStore.panes))
	var needLoop []string
	for id, p := range claudeHookStore.panes {
		p.pruneSubagentsLocked(now)
		ev := make(map[string]int, len(p.events))
		for k, v := range p.events {
			ev[k] = v
		}
		loop, queue := claudeLoopViewLocked(id, p, now)
		if queue {
			needLoop = append(needLoop, id)
		}
		out = append(out, ClaudeHookStateView{
			Pane: id, SessionID: p.sessionID, Slot: p.slot,
			Fresh:     p.freshLocked(now),
			TurnKnown: p.turnKnown,
			Busy:      p.busy, BusySinceMs: msOrZero(p.busySince), LastStopAtMs: msOrZero(p.lastStopAt),
			BgTasks: p.bgTasks, BgKinds: append([]string(nil), p.bgKinds...),
			Crons: p.cronCount, CronsKnown: p.cronKnown,
			LiveSubagents: len(p.liveSubagents),
			LimitHitAtMs:  msOrZero(p.limitHitAt), LimitText: p.limitText, LimitKind: p.limitKind,
			ErrorAtMs: msOrZero(p.errorAt), ErrorKind: p.errorKind,
			SessionEndAtMs: msOrZero(p.sessionEndAt), SessionEndReason: p.sessionEndReason,
			LastNotification: p.lastNotification, LastNotificationMs: msOrZero(p.lastNotificationAt),
			LastEventAtMs: msOrZero(p.lastEventAt), Events: ev, StaleEvents: p.stale,
			Loop: loop,
		})
	}
	claudeHookStore.mu.Unlock()
	for _, id := range needLoop {
		queueClaudeLoop(id)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Pane < out[j].Pane })
	return out
}
