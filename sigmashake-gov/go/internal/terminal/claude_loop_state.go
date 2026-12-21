package terminal

import (
	"sync"
	"sync/atomic"
	"time"
)

const claudeLoopQueueMax = 256

type ClaudeLoopView struct {
	Mode        string `json:"mode"`
	IntervalSec int64  `json:"intervalSec"`
	Schedule    string `json:"schedule,omitempty"`
	Iterations  int    `json:"iterations"`
	NextAt      int64  `json:"nextAt,omitempty"`
	StartedAt   int64  `json:"startedAt"`
	LastFireAt  int64  `json:"lastFireAt,omitempty"`
	Slash       bool   `json:"slash"`
}

func (r *claudeLoopRun) view() *ClaudeLoopView {
	return &ClaudeLoopView{
		Mode: r.mode, IntervalSec: r.intervalSec, Schedule: r.schedule,
		Iterations: r.iterations, NextAt: r.nextAt, StartedAt: r.startedAt,
		LastFireAt: r.lastFireAt, Slash: r.slash,
	}
}

type claudeLoopSnap struct {
	sid      string
	run      *claudeLoopRun
	readAtMs int64
}

var claudeLoopStore = struct {
	mu    sync.Mutex
	snaps map[string]claudeLoopSnap
}{snaps: map[string]claudeLoopSnap{}}

var claudeLoopWork = struct {
	mu       sync.Mutex
	trackers map[string]*claudeLoopTracker
}{trackers: map[string]*claudeLoopTracker{}}

var claudeLoopQueue = struct {
	mu       sync.Mutex
	queued   map[string]struct{}
	ch       chan string
	once     sync.Once
	inFlight atomic.Int32
}{queued: map[string]struct{}{}, ch: make(chan string, claudeLoopQueueMax)}

func queueClaudeLoop(pane string) {
	if pane == "" {
		return
	}
	q := &claudeLoopQueue
	q.once.Do(func() { go claudeLoopWorker() })
	q.mu.Lock()
	defer q.mu.Unlock()
	if _, dup := q.queued[pane]; dup {
		return
	}
	select {
	case q.ch <- pane:
		q.inFlight.Add(1)
		q.queued[pane] = struct{}{}
	default:
	}
}

func claudeLoopWorker() {
	for pane := range claudeLoopQueue.ch {
		claudeLoopQueue.mu.Lock()
		delete(claudeLoopQueue.queued, pane)
		claudeLoopQueue.mu.Unlock()
		refreshClaudeLoop(pane)
		claudeLoopQueue.inFlight.Add(-1)
	}
}

func claudeLoopForget(pane string) {
	claudeLoopStore.mu.Lock()
	delete(claudeLoopStore.snaps, pane)
	claudeLoopStore.mu.Unlock()
}

type claudeLoopPane struct {
	sid          string
	cronKnown    bool
	cronCount    int
	cronReportMs int64
}

func claudeLoopPaneInfo(pane string) claudeLoopPane {
	claudeHookStore.mu.Lock()
	defer claudeHookStore.mu.Unlock()
	for id := range claudeLoopWork.trackers {
		if _, ok := claudeHookStore.panes[id]; !ok {
			delete(claudeLoopWork.trackers, id)
			claudeLoopForget(id)
		}
	}
	if p := claudeHookStore.panes[pane]; p != nil {
		return claudeLoopPane{sid: p.sessionID, cronKnown: p.cronKnown, cronCount: p.cronCount, cronReportMs: p.cronReportMs}
	}
	return claudeLoopPane{}
}

func claudeLoopTranscriptPath(sid string) (path, home string) {
	st := ActiveClaudeAccountStore()
	if st == nil {
		return "", ""
	}
	return claudeTranscriptPathOf(st.claudeHome, sid), st.claudeHome
}

var claudeLoopAfterIO atomic.Pointer[func(pane string)]

func refreshClaudeLoop(pane string) {
	claudeLoopWork.mu.Lock()
	defer claudeLoopWork.mu.Unlock()
	info := claudeLoopPaneInfo(pane)
	sid := info.sid
	if !ValidAgentSessionID(sid) {
		delete(claudeLoopWork.trackers, pane)
		claudeLoopForget(pane)
		return
	}
	t := claudeLoopWork.trackers[pane]
	if t == nil || t.sid != sid {
		t = newClaudeLoopTracker(sid)
		claudeLoopWork.trackers[pane] = t
	}
	readAt := time.Now().UnixMilli()
	path, home := claudeLoopTranscriptPath(sid)
	switch {
	case path == "":
		t.reset()
	case !t.syncFile(path):
		claudeTranscriptPaths.Delete(home + "|" + sid)
		return
	}
	t.endByHook(info.cronKnown, info.cronCount, info.cronReportMs, readAt)
	if hook := claudeLoopAfterIO.Load(); hook != nil {
		(*hook)(pane)
	}
	claudeHookStore.mu.Lock()
	defer claudeHookStore.mu.Unlock()
	if p := claudeHookStore.panes[pane]; p == nil || p.sessionID != sid {
		return
	}
	claudeLoopStore.mu.Lock()
	claudeLoopStore.snaps[pane] = claudeLoopSnap{sid: sid, run: t.snapshot(), readAtMs: readAt}
	claudeLoopStore.mu.Unlock()
}

func claudeLoopViewLocked(id string, p *claudeHookPane, now time.Time) (v *ClaudeLoopView, queue bool) {
	if p.sessionID == "" {
		return nil, false
	}
	claudeLoopStore.mu.Lock()
	snap, ok := claudeLoopStore.snaps[id]
	claudeLoopStore.mu.Unlock()
	if !ok || snap.sid != p.sessionID {
		return nil, true
	}
	r := snap.run
	if r == nil || !p.sessionEndAt.IsZero() || r.expired(now.UnixMilli()) {
		return nil, false
	}
	if r.endedByHook(p.cronKnown, p.cronCount, p.cronReportMs, snap.readAtMs) {
		return nil, false
	}
	return r.view(), false
}
