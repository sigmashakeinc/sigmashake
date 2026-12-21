package terminal

import (
	"encoding/json"
	"log"
	"os"
	"path/filepath"
	"sort"
	"time"
)

const (
	claudeHookFileVersion  = 1
	claudeHookFileName     = "claude-hook-state.json"
	claudeHookRecordMaxAge = 7 * 24 * time.Hour
)

//goperf:ignore GP001 wire key order
type claudeHookRecord struct {
	Pane              string   `json:"pane"`
	SessionID         string   `json:"sessionId"`
	Slot              string   `json:"slot,omitempty"`
	LastEventAtMs     int64    `json:"lastEventAtMs"`
	LastTsMs          int64    `json:"lastTsMs"`
	TurnKnown         bool     `json:"turnKnown,omitempty"`
	Busy              bool     `json:"busy,omitempty"`
	BgTasks           int      `json:"bgTasks,omitempty"`
	BgKinds           []string `json:"bgKinds,omitempty"`
	CronCount         int      `json:"cronCount,omitempty"`
	CronKnown         bool     `json:"cronKnown,omitempty"`
	CronReportMs      int64    `json:"cronReportMs,omitempty"`
	CronQuiet         bool     `json:"cronQuiet,omitempty"`
	SessionEndAtMs    int64    `json:"sessionEndAtMs,omitempty"`
	SessionEndReason  string   `json:"sessionEndReason,omitempty"`
	LastActiveEv      string   `json:"lastActiveEv,omitempty"`
	LastActiveAtMs    int64    `json:"lastActiveAtMs,omitempty"`
	ResumeAtMs        int64    `json:"resumeAtMs,omitempty"`
	EndedDoneStopAtMs int64    `json:"endedDoneStopAtMs,omitempty"`
}

type claudeHookFile struct {
	Version int                `json:"version"`
	SavedAt int64              `json:"savedAtMs"`
	Panes   []claudeHookRecord `json:"panes"`
}

func (s *store) claudeHookPath() string { return filepath.Join(s.root, claudeHookFileName) }

func claudeHookSnapshotRecords() (recs []claudeHookRecord, ver uint64) {
	claudeHookStore.mu.Lock()
	defer claudeHookStore.mu.Unlock()
	ver = claudeHookStore.ver
	for id, p := range claudeHookStore.panes {
		if p.lastEventAt.IsZero() || p.sessionID == "" {
			continue
		}
		recs = append(recs, claudeHookRecord{
			Pane: id, SessionID: p.sessionID, Slot: p.slot,
			LastEventAtMs: p.lastEventAt.UnixMilli(), LastTsMs: p.lastTsMs,
			TurnKnown: p.turnKnown, Busy: p.busy,
			BgTasks: p.bgTasks, BgKinds: append([]string(nil), p.bgKinds...),
			CronCount: p.cronCount, CronKnown: p.cronKnown,
			CronReportMs: p.cronReportMs, CronQuiet: p.cronQuiet,
			SessionEndAtMs: msOrZero(p.sessionEndAt), SessionEndReason: p.sessionEndReason,
			LastActiveEv: p.lastActiveEv, LastActiveAtMs: msOrZero(p.lastActiveAt),
			ResumeAtMs: msOrZero(p.resumeAt), EndedDoneStopAtMs: msOrZero(p.endedDoneStopAt),
		})
	}
	sort.Slice(recs, func(i, j int) bool { return recs[i].Pane < recs[j].Pane })
	return recs, ver
}

func (h *Hub) persistClaudeHookState(force bool) {
	if h == nil || h.st == nil {
		return
	}
	h.st.hookMu.Lock()
	defer h.st.hookMu.Unlock()
	recs, ver := claudeHookSnapshotRecords()
	h.writeClaudeHookRecordsLocked(recs, ver, force)
}

func (h *Hub) writeClaudeHookRecordsLocked(recs []claudeHookRecord, ver uint64, force bool) {
	if h.st.hookSaved && ver < h.st.hookVer {
		return
	}
	if !force && h.st.hookSaved && h.st.hookVer == ver {
		return
	}
	body, err := json.Marshal(claudeHookFile{Version: claudeHookFileVersion, SavedAt: time.Now().UnixMilli(), Panes: recs})
	if err != nil {
		return
	}
	if err := writeFileAtomic0600(h.st.claudeHookPath(), body); err != nil {
		log.Printf("[terminal/persist] claude hook state: %v", err)
		return
	}
	h.st.hookSaved, h.st.hookVer = true, ver
}

func (h *Hub) PersistClaudeHookNow() { h.persistClaudeHookState(false) }

func writeFileAtomic0600(path string, data []byte) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), ".claude-hook-*.tmp")
	if err != nil {
		return err
	}
	name := tmp.Name()
	fail := func(err error) error {
		_ = tmp.Close()
		_ = os.Remove(name)
		return err
	}
	if err := tmp.Chmod(0o600); err != nil {
		return fail(err)
	}
	if _, err := tmp.Write(data); err != nil {
		return fail(err)
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(name)
		return err
	}
	if err := os.Rename(name, path); err != nil {
		_ = os.Remove(name)
		return err
	}
	return nil
}

func (h *Hub) restoreClaudeHookState() {
	if h == nil || h.st == nil {
		return
	}
	data, err := os.ReadFile(h.st.claudeHookPath())
	if err != nil {
		return
	}
	h.mu.RLock()
	have := make(map[string]struct{}, len(h.sessions))
	for id := range h.sessions {
		have[id] = struct{}{}
	}
	h.mu.RUnlock()
	n := restoreClaudeHookRecords(data, have, claudeHookNow())
	if n > 0 {
		log.Printf("[terminal/persist] restored the hook state of %d pane(s)", n)
	}
}

func restoreClaudeHookRecords(data []byte, have map[string]struct{}, now time.Time) int {
	var f claudeHookFile
	if json.Unmarshal(data, &f) != nil || f.Version != claudeHookFileVersion {
		return 0
	}
	claudeHookStore.mu.Lock()
	defer claudeHookStore.mu.Unlock()
	n := 0
	for _, r := range f.Panes {
		at, ok := claudeHookRecordAdmitted(r, have, now)
		if !ok {
			continue
		}
		if _, exists := claudeHookStore.panes[r.Pane]; exists || len(claudeHookStore.panes) >= claudeHookMaxPanes {
			continue
		}
		claudeHookStore.panes[r.Pane] = restoredClaudeHookPane(r, at)
		n++
	}
	if n > 0 {
		claudeHookStore.ver++
	}
	return n
}

func claudeHookRecordAdmitted(r claudeHookRecord, have map[string]struct{}, now time.Time) (at time.Time, ok bool) {
	if _, inHave := have[r.Pane]; !inHave || !validHookID(r.Pane) || !validHookID(r.SessionID) {
		return time.Time{}, false
	}
	at = time.UnixMilli(r.LastEventAtMs)
	if r.LastEventAtMs <= 0 || at.After(now.Add(claudeHookFutureSkew)) || now.Sub(at) > claudeHookRecordMaxAge {
		return time.Time{}, false
	}
	return at, true
}

func restoredClaudeHookPane(r claudeHookRecord, at time.Time) *claudeHookPane {
	p := &claudeHookPane{
		sessionID: r.SessionID, slot: clipHookText(r.Slot, claudeHookMaxField),
		lastEventAt: at, lastTsMs: r.LastTsMs,
		turnKnown: r.TurnKnown, busy: r.Busy,
		bgTasks: clampInt(r.BgTasks, 0, 1<<16), bgKinds: cleanKinds(r.BgKinds),
		cronCount: clampInt(r.CronCount, 0, 1<<16), cronKnown: r.CronKnown,
		cronReportMs: max(r.CronReportMs, 0), cronQuiet: r.CronQuiet,
		liveSubagents: map[string]time.Time{}, events: map[string]int{},
		restored:        true,
		subagentsPruned: true,
	}
	if r.SessionEndAtMs > 0 {
		p.sessionEndAt = time.UnixMilli(r.SessionEndAtMs)
		p.sessionEndReason = clipHookText(r.SessionEndReason, claudeHookMaxField)
	}
	restoreLastActive(p, r)
	if p.busy {
		p.busySince = at
	}
	return p
}

func restoreLastActive(p *claudeHookPane, r claudeHookRecord) {
	if !claudeHookEvents[r.LastActiveEv] || r.LastActiveAtMs <= 0 {
		return
	}
	p.lastActiveEv, p.lastActiveAt = r.LastActiveEv, time.UnixMilli(r.LastActiveAtMs)
	if r.LastActiveEv == hookEvStop && r.ResumeAtMs > 0 {
		p.resumeAt = time.UnixMilli(r.ResumeAtMs)
	}
	if r.LastActiveEv == hookEvSessionEnd && r.EndedDoneStopAtMs > 0 {
		p.endedDoneStopAt = time.UnixMilli(r.EndedDoneStopAtMs)
	}
}
