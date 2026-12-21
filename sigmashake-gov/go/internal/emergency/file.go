package emergency

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

const (
	Version       = 1
	WriteEvery    = 5 * time.Second
	FileName      = "emergency.json"
	StateFileName = "emergency-state.json"
	stateMaxBytes = 1 << 20
)

type SessionEntry struct {
	ID     string `json:"id"`
	Since  string `json:"since"`
	Reason string `json:"reason"`
}

type PauseJSON struct {
	Active bool    `json:"active"`
	Since  *string `json:"since"`
	Until  *string `json:"until"`
	Reason string  `json:"reason"`
}

type Snapshot struct {
	Version   int            `json:"version"`
	Sessions  []SessionEntry `json:"sessions"`
	Pause     PauseJSON      `json:"pause"`
	UpdatedAt string         `json:"updatedAt"`
}

type FileBody struct {
	Snapshot
	WrittenAt   string `json:"writtenAt"`
	WrittenAtMs int64  `json:"writtenAtMs"`
}

func rfc3339(t time.Time) string { return t.UTC().Format(time.RFC3339) }

func NewSnapshot(now time.Time, honored []Emergency, pause PauseState) Snapshot {
	s := Snapshot{Version: Version, Sessions: []SessionEntry{}, UpdatedAt: rfc3339(now)}
	for _, e := range honored {
		s.Sessions = append(s.Sessions, SessionEntry{ID: e.ID, Since: rfc3339(e.Since), Reason: e.Reason})
	}
	if len(honored) == 0 {
		return s
	}
	s.Pause.Reason = pause.Reason
	if pause.Active {
		since, until := rfc3339(pause.Since), rfc3339(pause.Until)
		s.Pause.Active, s.Pause.Since, s.Pause.Until = true, &since, &until
	}
	return s
}

func (s Snapshot) Exists() bool { return len(s.Sessions) > 0 || s.Pause.Active }

func (s Snapshot) signature() string {
	var sig strings.Builder
	for _, e := range s.Sessions {
		sig.WriteString(e.ID)
		sig.WriteString("|")
		sig.WriteString(e.Since)
		sig.WriteString("|")
		sig.WriteString(e.Reason)
		sig.WriteString(";")
	}
	if s.Pause.Active {
		sig.WriteString("pause|")
		sig.WriteString(*s.Pause.Since)
		sig.WriteString("|")
		sig.WriteString(*s.Pause.Until)
		sig.WriteString("|")
		sig.WriteString(s.Pause.Reason)
	}
	return sig.String()
}

type Writer struct {
	Dir string

	lastAt     time.Time
	lastSig    string
	wroteEmpty bool
}

func (w *Writer) Path() string {
	if w.Dir == "" {
		return ""
	}
	return filepath.Join(w.Dir, FileName)
}

func (w *Writer) Maybe(now time.Time, snap Snapshot) (bool, error) {
	if w.Dir == "" {
		return false, nil
	}
	sig := snap.signature()
	if snap.Exists() {
		if !w.lastAt.IsZero() && sig == w.lastSig && now.Sub(w.lastAt) < WriteEvery {
			return false, nil
		}
	} else if w.wroteEmpty {
		return false, nil
	}
	body := FileBody{Snapshot: snap, WrittenAt: rfc3339(now), WrittenAtMs: now.UnixMilli()}
	data, err := json.Marshal(body)
	if err != nil {
		return false, err
	}
	if err := writeFileAtomic(filepath.Join(w.Dir, FileName), data); err != nil {
		return false, err
	}
	w.lastAt, w.lastSig, w.wroteEmpty = now, sig, !snap.Exists()
	return true, nil
}

func writeFileAtomic(path string, data []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, "."+filepath.Base(path)+".*.tmp")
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

type StateActive struct {
	ID     string `json:"id"`
	Key    string `json:"key"`
	Since  int64  `json:"since"`
	Reason string `json:"reason"`
}

type StateIgnored struct {
	ID  string `json:"id"`
	Key string `json:"key"`
	At  int64  `json:"at"`
}

type StateTyped struct {
	ID   string `json:"id"`
	Hash string `json:"hash"`
	At   int64  `json:"at"`
}

type State struct {
	Version   int            `json:"version"`
	Active    []StateActive  `json:"active"`
	Ignored   []StateIgnored `json:"ignored"`
	Typed     []StateTyped   `json:"typed"`
	SkipFirst []string       `json:"skipFirst"`
}

func (t *Tracker) Export() State {
	typed, skip := t.ledger.export()
	t.mu.Lock()
	defer t.mu.Unlock()
	st := State{Version: Version, Active: []StateActive{}, Ignored: []StateIgnored{}, Typed: typed, SkipFirst: skip}
	if st.Typed == nil {
		st.Typed = []StateTyped{}
	}
	if st.SkipFirst == nil {
		st.SkipFirst = []string{}
	}
	for _, e := range t.active {
		st.Active = append(st.Active, StateActive{ID: e.ID, Key: e.Key, Since: e.Since.UnixMilli(), Reason: e.Reason})
	}
	for id, e := range t.pending {
		if t.active[id] == nil {
			st.Active = append(st.Active, StateActive{ID: e.ID, Key: e.Key, Since: e.Since.UnixMilli(), Reason: e.Reason})
		}
	}
	sort.Slice(st.Active, func(i, j int) bool { return st.Active[i].ID < st.Active[j].ID })
	for id, keys := range t.ignored {
		for k, at := range keys {
			st.Ignored = append(st.Ignored, StateIgnored{ID: id, Key: k, At: at})
		}
	}
	sort.Slice(st.Ignored, func(i, j int) bool {
		if st.Ignored[i].ID != st.Ignored[j].ID {
			return st.Ignored[i].ID < st.Ignored[j].ID
		}
		return st.Ignored[i].Key < st.Ignored[j].Key
	})
	t.dirty = false
	return st
}

func (t *Tracker) Restore(st State) {
	t.ledger.restore(st.Typed, st.SkipFirst)
	t.mu.Lock()
	defer t.mu.Unlock()
	t.active = map[string]*Emergency{}
	t.pending = map[string]*Emergency{}
	t.ignored = map[string]map[string]int64{}
	for _, a := range st.Active {
		if a.ID == "" || a.Key == "" {
			continue
		}
		reason := a.Reason
		if reason != ReasonPrompt && reason != ReasonCommandArgs {
			reason = ReasonPrompt
		}
		t.pending[a.ID] = &Emergency{ID: a.ID, Key: a.Key, Since: time.UnixMilli(a.Since), Reason: reason}
	}
	for _, g := range st.Ignored {
		if g.ID == "" || g.Key == "" {
			continue
		}
		if t.ignored[g.ID] == nil {
			t.ignored[g.ID] = map[string]int64{}
		}
		t.ignored[g.ID][g.Key] = g.At
	}
	t.dirty = false
}

func SaveState(dir string, st State) error {
	if dir == "" {
		return nil
	}
	data, err := json.Marshal(st)
	if err != nil {
		return err
	}
	return writeFileAtomic(filepath.Join(dir, StateFileName), data)
}

func LoadState(dir string) State {
	empty := State{Version: Version}
	if dir == "" {
		return empty
	}
	path := filepath.Join(dir, StateFileName)
	fi, err := os.Stat(path)
	if err != nil || !fi.Mode().IsRegular() || fi.Size() > stateMaxBytes {
		return empty
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return empty
	}
	var st State
	if err := json.Unmarshal(data, &st); err != nil || st.Version != Version {
		return empty
	}
	return st
}
