package terminal

import (
	"context"
	"errors"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/tokenstore"
)

const (
	activityRefreshEvery   = time.Second
	activityTotalsEvery    = 5 * time.Second
	activityIdleAfter      = 30 * time.Second
	activityFirstWait      = 300 * time.Millisecond
	activityQueryTimeout   = 2 * time.Second
	activityDiscoverBudget = 250 * time.Millisecond
	activityRediscover     = 15 * time.Second
	activityLiveWindow     = 2 * time.Minute
	activityRateWindow     = 60 * time.Second
	activityKeep           = 26 * time.Hour
	activityFallback5h     = 5 * time.Hour
	activityGoodMaxAge     = 30 * time.Second

	activityMaxSessions  = 256
	activityMaxSubagents = 64
	activityMaxHistory   = 256
	activityMaxBinds     = 1024
)

const (
	ActivitySourceTokens      = "tokens"
	ActivitySourceUnavailable = "unavailable"
)

type ClaudeActivityFigures struct {
	LiveSessions int     `json:"liveSessions"`
	LiveAgents   int     `json:"liveAgents"`
	TokPerSec    float64 `json:"tokPerSec"`
	Total5h      int64   `json:"total5h"`
	TotalToday   int64   `json:"totalToday"`
	CacheRead    int64   `json:"cacheRead"`
}

type ClaudeAccountActivity struct {
	Slot string `json:"slot"`
	ClaudeActivityFigures
}

type ClaudeActivitySnapshot struct {
	At       time.Time
	Source   string
	Pending  bool
	Accounts []ClaudeAccountActivity
	All      *ClaudeActivityFigures
}

type activityLive struct {
	Dirs                 []string
	SwitchAt             time.Time
	SID                  string
	Slot                 string
	SwitchFrom, SwitchTo string
	HookAgents           int
	Dormant              bool
	HookKnown            bool
}

func (l activityLive) hookAgents() int {
	if l.HookKnown {
		return l.HookAgents
	}
	return 0
}

type activityBind struct {
	since time.Time
	slot  string
}

type activityBinding struct {
	hist []activityBind
	seen time.Time
}

type activityPath struct {
	path string
	at   time.Time
}

type activityDeps struct {
	live        func() []activityLive
	windowStart func(slot string) time.Time
}

type activityTracker struct {
	now           func() time.Time
	wall          func() time.Time
	refreshEvery  time.Duration
	idleAfter     time.Duration
	firstWait     time.Duration
	queryTimeout  time.Duration
	discoverLimit time.Duration
	totalsEvery   time.Duration
	usage         func(ctx context.Context, q tokenstore.ActivityQuery) (tokenstore.ActivityResult, error)
	afterPass     func()

	mu       sync.Mutex
	deps     activityDeps
	lastReq  time.Time
	running  bool
	last     ClaudeActivitySnapshot
	hasLast  bool
	good     tokenstore.ActivityResult
	goodAt   time.Time
	totalsAt time.Time
	haveOK   bool
	ready    chan struct{}
	once     sync.Once
	done     chan struct{}
	stopped  sync.Once

	passMu sync.Mutex
	binds  map[string]*activityBinding
	paths  map[string]*activityPath
}

func newActivityTracker() *activityTracker {
	return &activityTracker{
		now:           time.Now,
		wall:          time.Now,
		refreshEvery:  activityRefreshEvery,
		idleAfter:     activityIdleAfter,
		firstWait:     activityFirstWait,
		queryTimeout:  activityQueryTimeout,
		discoverLimit: activityDiscoverBudget,
		totalsEvery:   activityTotalsEvery,
		usage: func(ctx context.Context, q tokenstore.ActivityQuery) (tokenstore.ActivityResult, error) {
			return tokenstore.Default.ClaudeActivity(ctx, q)
		},
		ready: make(chan struct{}),
		done:  make(chan struct{}),
		binds: map[string]*activityBinding{},
		paths: map[string]*activityPath{},
	}
}

func activitySlot(s string) string {
	if s == "" {
		return DefaultClaudeAccountID
	}
	return s
}

func (t *activityTracker) Get(deps activityDeps) ClaudeActivitySnapshot {
	t.mu.Lock()
	t.deps = deps
	t.lastReq = t.now()
	start := !t.running
	t.running = true
	t.mu.Unlock()
	if start {
		go t.loop()
	}
	select {
	case <-t.ready:
	default:
		timer := time.NewTimer(t.firstWait)
		select {
		case <-t.ready:
		case <-timer.C:
		}
		timer.Stop()
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if !t.hasLast {
		return ClaudeActivitySnapshot{Pending: true}
	}
	return t.last
}

func (t *activityTracker) loop() {
	for {
		t.refresh()
		t.mu.Lock()
		if t.isStopped() || t.now().Sub(t.lastReq) > t.idleAfter {
			t.running = false
			t.mu.Unlock()
			return
		}
		t.mu.Unlock()
		timer := time.NewTimer(t.refreshEvery)
		select {
		case <-timer.C:
		case <-t.done:
		}
		timer.Stop()
	}
}

func (t *activityTracker) isStopped() bool {
	select {
	case <-t.done:
		return true
	default:
		return false
	}
}

func (t *activityTracker) stop() {
	t.stopped.Do(func() { close(t.done) })
	t.passMu.Lock()
	t.passMu.Unlock()
}

func (t *activityTracker) refresh() {
	defer func() {
		if recover() != nil {
			t.markReady()
		}
	}()
	t.passMu.Lock()
	defer t.passMu.Unlock()
	if t.isStopped() {
		return
	}
	t.mu.Lock()
	deps := t.deps
	t.mu.Unlock()
	snap := t.compute(deps, t.now())
	t.mu.Lock()
	t.last, t.hasLast = snap, true
	t.mu.Unlock()
	t.markReady()
}

func (t *activityTracker) markReady() {
	t.once.Do(func() { close(t.ready) })
	if t.afterPass != nil {
		t.afterPass()
	}
}

func (t *activityTracker) compute(deps activityDeps, now time.Time) ClaudeActivitySnapshot {
	live := deps.live()
	if len(live) > activityMaxSessions {
		live = live[:activityMaxSessions]
	}
	started := t.wall()
	budgetLeft := func() bool { return t.wall().Sub(started) < t.discoverLimit }

	sessions := map[string]int{}
	agents := map[string]int{}
	livePath := map[string]bool{}
	for _, l := range live {
		slot := activitySlot(l.Slot)
		if !l.Dormant {
			sessions[slot]++
			agents[slot] += l.hookAgents()
		}
		if !ValidAgentSessionID(l.SID) {
			continue
		}
		t.noteSession(l, slot, now)
		if l.Dormant {
			continue
		}
		livePath[l.SID] = true
		agents[slot] += t.liveAgents(l, now, budgetLeft)
	}
	t.dropPathsExcept(livePath)
	t.trimHistories(now)
	t.pruneBinds(now)

	segs := t.segmentsOf(now, deps.windowStart)
	res, source := t.tokens(now, tokenstore.ActivityQuery{NowMs: now.UnixMilli(), Segments: segs})
	return activityBuild(now, source, res, sessions, agents)
}

func (t *activityTracker) noteSession(l activityLive, slot string, now time.Time) {
	b := t.binds[l.SID]
	if b == nil {
		b = &activityBinding{}
		t.binds[l.SID] = b
	}
	b.seen = now
	activityNoteBinding(b, l, slot, now)
}

func (t *activityTracker) liveAgents(l activityLive, now time.Time, budgetLeft func() bool) int {
	if l.HookKnown {
		return 0
	}
	main := t.transcriptPath(l, now, budgetLeft)
	if main == "" {
		return 0
	}
	n := activityFreshSubagents(filepath.Join(strings.TrimSuffix(main, ".jsonl"), "subagents"), now)
	if activityFresh(main, now) {
		n++
	}
	return n
}

func (t *activityTracker) dropPathsExcept(live map[string]bool) {
	for sid := range t.paths {
		if !live[sid] {
			delete(t.paths, sid)
		}
	}
}

func (t *activityTracker) segmentsOf(now time.Time, windowStart func(slot string) time.Time) []tokenstore.ActivitySegment {
	start5h := slotWindowStarts(now, windowStart)
	segs := make([]tokenstore.ActivitySegment, 0, len(t.binds))
	for sid, b := range t.binds {
		segs = append(segs, bindingSegments(sid, b, start5h)...)
	}
	return segs
}

func slotWindowStarts(now time.Time, windowStart func(slot string) time.Time) func(slot string) int64 {
	starts := map[string]int64{}
	return func(slot string) int64 {
		if ms, ok := starts[slot]; ok {
			return ms
		}
		start := now.Add(-activityFallback5h)
		if windowStart != nil {
			if w := windowStart(slot); !w.IsZero() && !w.After(now) && now.Sub(w) <= activityFallback5h {
				start = w
			}
		}
		starts[slot] = start.UnixMilli()
		return starts[slot]
	}
}

func bindingSegments(sid string, b *activityBinding, start5h func(slot string) int64) []tokenstore.ActivitySegment {
	segs := make([]tokenstore.ActivitySegment, 0, len(b.hist))
	for i, e := range b.hist {
		from, to := int64(0), int64(math.MaxInt64)
		if i > 0 {
			from = e.since.UnixMilli()
		}
		if i+1 < len(b.hist) {
			to = b.hist[i+1].since.UnixMilli()
		}
		segs = append(segs, tokenstore.ActivitySegment{SessionID: sid, Slot: e.slot, FromMs: from, ToMs: to, Window5hMs: start5h(e.slot)})
	}
	return segs
}

func (t *activityTracker) tokens(now time.Time, q tokenstore.ActivityQuery) (tokenstore.ActivityResult, string) {
	t.mu.Lock()
	q.RateOnly = t.haveOK && !t.totalsAt.IsZero() && now.Sub(t.totalsAt) < t.totalsEvery
	t.mu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), t.queryTimeout)
	defer cancel()
	res, err := t.usage(ctx, q)
	t.mu.Lock()
	defer t.mu.Unlock()
	switch {
	case err == nil:
		if q.RateOnly {
			t.good = activityWithRate(t.good, res)
		} else {
			t.good, t.totalsAt = res, now
		}
		t.goodAt, t.haveOK = now, true
		return t.good, ActivitySourceTokens
	case !errors.Is(err, tokenstore.ErrUnavailable) && t.haveOK && now.Sub(t.goodAt) <= activityGoodMaxAge:
		return t.good, ActivitySourceTokens
	}
	t.haveOK, t.totalsAt = false, time.Time{}
	return tokenstore.ActivityResult{}, ActivitySourceUnavailable
}

func activityWithRate(base, rate tokenstore.ActivityResult) tokenstore.ActivityResult {
	out := tokenstore.ActivityResult{All: base.All, BySlot: make(map[string]tokenstore.ActivityFigures, len(rate.BySlot))}
	out.All.Rate60Tokens = rate.All.Rate60Tokens
	for slot, f := range base.BySlot {
		f.Rate60Tokens = rate.BySlot[slot].Rate60Tokens
		out.BySlot[slot] = f
	}
	for slot, f := range rate.BySlot {
		if _, ok := out.BySlot[slot]; !ok {
			out.BySlot[slot] = tokenstore.ActivityFigures{Rate60Tokens: f.Rate60Tokens}
		}
	}
	return out
}

func activityBuild(now time.Time, source string, res tokenstore.ActivityResult, sessions, agents map[string]int) ClaudeActivitySnapshot {
	slots := map[string]bool{}
	for s := range sessions {
		slots[s] = true
	}
	for s := range res.BySlot {
		slots[s] = true
	}
	figures := func(f tokenstore.ActivityFigures) ClaudeActivityFigures {
		return ClaudeActivityFigures{
			TokPerSec:  float64(f.Rate60Tokens) / activityRateWindow.Seconds(),
			Total5h:    f.Total5h,
			TotalToday: f.TotalToday,
			CacheRead:  f.CacheRead5h,
		}
	}
	out := make([]ClaudeAccountActivity, 0, len(slots))
	all := figures(res.All)
	for slot := range slots {
		row := ClaudeAccountActivity{Slot: slot, ClaudeActivityFigures: figures(res.BySlot[slot])}
		row.LiveSessions, row.LiveAgents = sessions[slot], agents[slot]
		all.LiveSessions += row.LiveSessions
		all.LiveAgents += row.LiveAgents
		out = append(out, row)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Slot < out[j].Slot })
	snap := ClaudeActivitySnapshot{At: now, Source: source, Accounts: out}
	if source == ActivitySourceTokens {
		snap.All = &all
	}
	return snap
}

func (t *activityTracker) transcriptPath(l activityLive, now time.Time, budgetLeft func() bool) string {
	e := t.paths[l.SID]
	if p := cachedTranscript(e); p != "" {
		return p
	}
	if e != nil && !e.at.IsZero() && now.Sub(e.at) < activityRediscover {
		return ""
	}
	if !budgetLeft() {
		return ""
	}
	p := firstTranscript(l.Dirs, l.SID)
	t.paths[l.SID] = &activityPath{path: p, at: now}
	return p
}

func cachedTranscript(e *activityPath) string {
	if e == nil || e.path == "" {
		return ""
	}
	if fi, err := os.Stat(e.path); err == nil && fi.Mode().IsRegular() {
		return e.path
	}
	e.path, e.at = "", time.Time{}
	return ""
}

func firstTranscript(dirs []string, sid string) string {
	for _, d := range dirs {
		if p := findClaudeTranscript(d, sid); p != "" {
			return p
		}
	}
	return ""
}

func (t *activityTracker) trimHistories(now time.Time) {
	cut := min(tokenstore.TodayStartMs(now.UnixMilli()), now.Add(-activityFallback5h).UnixMilli()) - 2*activityRateWindow.Milliseconds()
	for _, b := range t.binds {
		trimHistory(b, cut)
	}
}

func trimHistory(b *activityBinding, cutMs int64) {
	for len(b.hist) > 1 && b.hist[1].since.UnixMilli() <= cutMs {
		b.hist = b.hist[1:]
	}
}

func (t *activityTracker) pruneBinds(now time.Time) {
	for sid, b := range t.binds {
		if now.Sub(b.seen) > activityKeep {
			delete(t.binds, sid)
		}
	}
	if len(t.binds) <= activityMaxBinds {
		return
	}
	sids := make([]string, 0, len(t.binds))
	for sid := range t.binds {
		sids = append(sids, sid)
	}
	sort.Slice(sids, func(i, j int) bool {
		a, b := t.binds[sids[i]].seen, t.binds[sids[j]].seen
		if !a.Equal(b) {
			return a.Before(b)
		}
		return sids[i] < sids[j]
	})
	for _, sid := range sids[:len(sids)-activityMaxBinds] {
		delete(t.binds, sid)
	}
}

func activityNoteBinding(b *activityBinding, l activityLive, slot string, now time.Time) {
	if len(b.hist) == 0 {
		b.hist = append(b.hist, activityFirstBinds(l, slot, now)...)
		return
	}
	last := b.hist[len(b.hist)-1]
	if last.slot == slot {
		return
	}
	at := now
	if activitySwitchedTo(l, slot) && l.SwitchAt.After(last.since) && !l.SwitchAt.After(now) {
		at = l.SwitchAt
	}
	b.hist = append(b.hist, activityBind{since: at, slot: slot})
	if len(b.hist) > activityMaxHistory {
		b.hist = b.hist[len(b.hist)-activityMaxHistory:]
	}
}

func activitySwitchedTo(l activityLive, slot string) bool {
	return l.SwitchTo != "" && activitySlot(l.SwitchTo) == slot
}

func activityFirstBinds(l activityLive, slot string, now time.Time) []activityBind {
	if activitySwitchedTo(l, slot) && !l.SwitchAt.IsZero() && l.SwitchFrom != "" && !l.SwitchAt.After(now) {
		return []activityBind{{slot: activitySlot(l.SwitchFrom)}, {since: l.SwitchAt, slot: slot}}
	}
	return []activityBind{{slot: slot}}
}

func activityFresh(path string, now time.Time) bool {
	fi, err := os.Stat(path)
	if err != nil {
		return false
	}
	return now.Sub(fi.ModTime()) <= activityLiveWindow
}

func activityFreshSubagents(dir string, now time.Time) int {
	ents, err := os.ReadDir(dir)
	if err != nil {
		return 0
	}
	n := 0
	for _, e := range ents {
		name := e.Name()
		if e.IsDir() || !strings.HasPrefix(name, "agent-") || !strings.HasSuffix(name, ".jsonl") {
			continue
		}
		if fi, err := e.Info(); err == nil && fi.Mode().IsRegular() && now.Sub(fi.ModTime()) <= activityLiveWindow {
			if n++; n >= activityMaxSubagents {
				break
			}
		}
	}
	return n
}
