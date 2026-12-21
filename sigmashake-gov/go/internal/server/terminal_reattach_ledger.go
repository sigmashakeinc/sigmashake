package server

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"sync/atomic"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/config"
	"github.com/sigmashakeinc/ssg-go/internal/terminal"
)

const (
	reattachLedgerFile     = "terminal-reattach.jsonl"
	reattachLedgerQueue    = 256
	reattachLedgerMaxBytes = 1 << 20
)

const reattachFlushWait = 50 * time.Millisecond

var reattachSummaryDeadline = 120 * time.Second

type reattachLedger struct {
	bootID   string
	lat      []int64
	arrive   []int64
	accept   []int64
	visLat   []int64
	startNS  int64
	pending  map[string]struct{}
	expected map[string]struct{}
	stages   map[string]int64
	timer    *time.Timer
	q        chan []byte
	wdone    chan struct{}

	mu     sync.Mutex
	done   atomic.Bool
	signal bool
	closed bool
}

func newReattachLedger(hub *terminal.Hub, bootID string) *reattachLedger {
	return newReattachLedgerFull(hub, bootID, filepath.Join(config.Dir(), reattachLedgerFile), takeReexecBegin(), takeReexecAttached(), takeReexecStages())
}

func newReattachLedgerAt(hub *terminal.Hub, bootID, path string, beginNS int64) *reattachLedger {
	return newReattachLedgerWith(hub, bootID, path, beginNS, nil)
}

func newReattachLedgerWith(hub *terminal.Hub, bootID, path string, beginNS int64, attached []string) *reattachLedger {
	return newReattachLedgerFull(hub, bootID, path, beginNS, attached, nil)
}

func newReattachLedgerFull(hub *terminal.Hub, bootID, path string, beginNS int64, attached []string, stages map[string]int64) *reattachLedger {
	if beginNS <= 0 || hub == nil {
		return nil
	}
	ns := beginNS
	pending := make(map[string]struct{})
	for _, s := range hub.List() {
		if !s.IsDormant() {
			pending[s.ID] = struct{}{}
		}
	}
	if len(pending) == 0 {
		return nil
	}
	l := &reattachLedger{
		bootID:  bootID,
		startNS: ns,
		pending: pending,
		stages:  stages,
		q:       make(chan []byte, reattachLedgerQueue),
		wdone:   make(chan struct{}),
	}
	if len(attached) > 0 {
		l.signal = true
		l.expected = make(map[string]struct{})
		for _, id := range attached {
			if _, ok := pending[id]; ok {
				l.expected[id] = struct{}{}
			}
		}
	}
	go l.writeLoop(path)
	l.mu.Lock()
	l.timer = time.AfterFunc(reattachSummaryDeadline, func() {
		l.mu.Lock()
		defer l.mu.Unlock()
		l.finishLocked(false)
	})
	if l.readyLocked() {
		l.finishLocked(false)
	}
	l.mu.Unlock()
	return l
}

func (l *reattachLedger) noteAttach(sessionID string) {
	l.noteAttachAt(sessionID, time.Time{}, -1)
}

func parseAttachTier(v string) int {
	switch v {
	case "0":
		return 0
	case "1":
		return 1
	case "2":
		return 2
	}
	return -1
}

func parseAttachVis(v string) string {
	if v == "v" || v == "h" {
		return v
	}
	return ""
}

func (l *reattachLedger) noteAttachAt(sessionID string, arrived time.Time, tier int) {
	l.noteAttachAtVis(sessionID, arrived, tier, "")
}

func (l *reattachLedger) noteAttachAtVis(sessionID string, arrived time.Time, tier int, vis string) {
	l.noteAttachAtVisAccept(sessionID, arrived, time.Time{}, tier, vis)
}

func (l *reattachLedger) noteAttachAtVisAccept(sessionID string, arrived, accepted time.Time, tier int, vis string) {
	if l == nil || l.done.Load() {
		return
	}
	now := time.Now()
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.closed {
		return
	}
	if _, ok := l.pending[sessionID]; !ok {
		return
	}
	delete(l.pending, sessionID)
	delete(l.expected, sessionID)
	l.recordAttachLocked(sessionID, now, arrived, accepted, tier, vis)
	if l.readyLocked() {
		l.finishLocked(false)
	}
}

func (l *reattachLedger) sinceStartMS(t time.Time) int64 {
	v := (t.UnixNano() - l.startNS) / int64(time.Millisecond)
	if v < 0 {
		return 0
	}
	return v
}

func (l *reattachLedger) recordAttachLocked(sessionID string, now, arrived, accepted time.Time, tier int, vis string) {
	ms := l.sinceStartMS(now)
	l.lat = append(l.lat, ms)
	rec := map[string]any{
		"ts":            now.UTC().Format(time.RFC3339Nano),
		"boot_id":       l.bootID,
		"session_id":    sessionID,
		"exec_start_ms": l.startNS / int64(time.Millisecond),
		"reattach_ms":   ms,
	}
	am := int64(-1)
	if !arrived.IsZero() {
		am = l.noteArriveLocked(rec, arrived, ms)
	}
	if !accepted.IsZero() {
		l.noteAcceptLocked(rec, accepted, ms, am)
	}
	l.noteTierLocked(rec, tier, ms)
	if vis = parseAttachVis(vis); vis != "" {
		rec["vis"] = vis
	}
	l.enqueueLocked(rec)
}

func (l *reattachLedger) noteArriveLocked(rec map[string]any, arrived time.Time, ms int64) int64 {
	am := l.sinceStartMS(arrived)
	if am > ms {
		am = ms
	}
	l.arrive = append(l.arrive, am)
	rec["arrive_ms"] = am
	return am
}

func (l *reattachLedger) noteAcceptLocked(rec map[string]any, accepted time.Time, ms, am int64) {
	cm := l.sinceStartMS(accepted)
	if cm > ms {
		cm = ms
	}
	if am >= 0 && cm > am {
		cm = am
	}
	l.accept = append(l.accept, cm)
	rec["accept_ms"] = cm
}

func (l *reattachLedger) noteTierLocked(rec map[string]any, tier int, ms int64) {
	if tier < 0 || tier > 2 {
		return
	}
	rec["tier"] = tier
	if tier <= 1 {
		l.visLat = append(l.visLat, ms)
	}
}

func (l *reattachLedger) readyLocked() bool {
	if l.signal {
		return len(l.expected) == 0
	}
	return len(l.pending) == 0
}

func (l *reattachLedger) flush(wait time.Duration) {
	if l == nil {
		return
	}
	l.mu.Lock()
	l.finishLocked(true)
	l.mu.Unlock()
	t := time.NewTimer(wait)
	defer t.Stop()
	select {
	case <-l.wdone:
	case <-t.C:
	}
}

func (l *reattachLedger) finishLocked(partial bool) {
	if l.closed {
		return
	}
	l.closed = true
	l.done.Store(true)
	if l.timer != nil {
		l.timer.Stop()
	}
	lat := append([]int64(nil), l.lat...)
	sort.Slice(lat, func(i, j int) bool { return lat[i] < lat[j] })
	sum := map[string]any{
		"ts":            time.Now().UTC().Format(time.RFC3339Nano),
		"boot_id":       l.bootID,
		"summary":       true,
		"exec_start_ms": l.startNS / int64(time.Millisecond),
		"n":             len(lat),
		"p50":           percentileMS(lat, 50),
		"p95":           percentileMS(lat, 95),
		"max":           percentileMS(lat, 100),
		"missing":       len(l.pending),
		"visible":       summaryOf(l.visLat),
	}
	if len(l.arrive) > 0 {
		sum["arrive_p95"] = percentileMS(sortedCopy(l.arrive), 95)
	}
	if len(l.accept) > 0 {
		sum["accept_p95"] = percentileMS(sortedCopy(l.accept), 95)
	}
	if len(l.stages) > 0 {
		sum["stage_ms"] = l.stages
	}
	if partial {
		sum["partial"] = true
	}
	l.enqueueLocked(sum)
	close(l.q)
}

func sortedCopy(v []int64) []int64 {
	out := append([]int64(nil), v...)
	sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
	return out
}

func summaryOf(v []int64) map[string]any {
	s := sortedCopy(v)
	return map[string]any{
		"n":   len(s),
		"p50": percentileMS(s, 50),
		"p95": percentileMS(s, 95),
		"max": percentileMS(s, 100),
	}
}

func percentileMS(sorted []int64, p int) int64 {
	if len(sorted) == 0 {
		return 0
	}
	rank := (p*len(sorted) + 99) / 100
	if rank < 1 {
		rank = 1
	}
	if rank > len(sorted) {
		rank = len(sorted)
	}
	return sorted[rank-1]
}

func (l *reattachLedger) enqueueLocked(rec map[string]any) {
	b, err := json.Marshal(rec)
	if err != nil {
		return
	}
	select {
	case l.q <- append(b, '\n'):
	default:
	}
}

func (l *reattachLedger) writeLoop(path string) {
	var f *os.File
	defer close(l.wdone)
	defer func() {
		if f != nil {
			_ = f.Close()
		}
	}()
	for line := range l.q {
		if f == nil {
			if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
				continue
			}
			if fi, err := os.Stat(path); err == nil && fi.Size() > reattachLedgerMaxBytes {
				_ = os.Rename(path, path+".1")
			}
			var err error
			f, err = os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
			if err != nil {
				f = nil
				continue
			}
		}
		_, _ = f.Write(line)
	}
}
