package accept

import (
	"encoding/json"
	"errors"
	"io"
	"log"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"sync"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/allowrule"
	"github.com/sigmashakeinc/ssg-go/internal/terminal"
)

const (
	seenFileName  = "accept-seen.json"
	seenVersion   = 1
	seenMaxBytes  = 8 << 20
	seenKeep      = 24 * time.Hour
	seenClaimsMax = 4 * usedAskMax
)

type seenCut struct {
	ID      string    `json:"id"`
	Key     string    `json:"key"`
	Started int64     `json:"started"`
	At      time.Time `json:"at"`
}

type seenDlg struct {
	ID      string    `json:"id"`
	Key     string    `json:"key"`
	Started int64     `json:"started"`
	Floor   time.Time `json:"floor"`
	Last    time.Time `json:"last"`
}

type seenClaim struct {
	ID string    `json:"id"`
	At time.Time `json:"at"`
}

type seenDisk struct {
	Version int         `json:"version"`
	Cut     []seenCut   `json:"cut"`
	Dlg     []seenDlg   `json:"dlg"`
	Claimed []seenClaim `json:"claimed"`
}

type seenStore struct {
	mu      sync.Mutex
	path    string
	cut     map[string]seenCut
	dlg     map[string]seenDlg
	claimed map[string]time.Time
}

func SeenPathFor(s *Store) string {
	path := DefaultStorePath()
	if s != nil {
		path = s.Path()
	}
	return filepath.Join(filepath.Dir(path), seenFileName)
}

func seenPersistKey(v terminal.AcceptView, sig string) (string, bool) {
	if v.Started.IsZero() {
		return "", false
	}
	return v.StateKey + "\x00" + sig + "\x00" + v.ID + "\x00" + strconv.FormatInt(v.Started.UnixNano(), 10), true
}

func loadSeenStore(path string, now time.Time) *seenStore {
	if path == "" {
		return nil
	}
	s := &seenStore{path: path, cut: map[string]seenCut{}, dlg: map[string]seenDlg{}, claimed: map[string]time.Time{}}
	f, err := os.Open(path)
	if err != nil {
		return s
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, seenMaxBytes+1))
	if err != nil {
		return s
	}
	var d seenDisk
	if err := json.Unmarshal(b, &d); err != nil || d.Version != seenVersion {
		return s
	}
	for _, c := range d.Cut {
		s.cut[c.ID] = c
	}
	for _, g := range d.Dlg {
		s.dlg[g.ID] = g
	}
	for _, c := range d.Claimed {
		s.claimed[c.ID] = c.At
	}
	s.pruneLocked(now)
	return s
}

func (s *seenStore) pruneLocked(now time.Time) bool {
	changed := false
	horizon := now.Add(-seenKeep)
	for id, c := range s.cut {
		if c.At.Before(horizon) {
			delete(s.cut, id)
			changed = true
		}
	}
	for id, g := range s.dlg {
		if g.Last.Before(horizon) {
			delete(s.dlg, id)
			changed = true
		}
	}
	for id, at := range s.claimed {
		if at.Before(horizon) {
			delete(s.claimed, id)
			changed = true
		}
	}
	for len(s.claimed) > seenClaimsMax {
		oldest, oldestAt := "", time.Time{}
		for id, at := range s.claimed {
			if oldest == "" || at.Before(oldestAt) {
				oldest, oldestAt = id, at
			}
		}
		delete(s.claimed, oldest)
		changed = true
	}
	return changed
}

func (s *seenStore) flushLocked() {
	d := seenDisk{Version: seenVersion, Cut: make([]seenCut, 0, len(s.cut)), Dlg: make([]seenDlg, 0, len(s.dlg)),
		Claimed: make([]seenClaim, 0, len(s.claimed))}
	for _, c := range s.cut {
		d.Cut = append(d.Cut, c)
	}
	for _, g := range s.dlg {
		d.Dlg = append(d.Dlg, g)
	}
	for id, at := range s.claimed {
		d.Claimed = append(d.Claimed, seenClaim{ID: id, At: at})
	}
	sort.Slice(d.Cut, func(i, j int) bool { return d.Cut[i].ID < d.Cut[j].ID })
	sort.Slice(d.Dlg, func(i, j int) bool { return d.Dlg[i].ID < d.Dlg[j].ID })
	sort.Slice(d.Claimed, func(i, j int) bool { return d.Claimed[i].ID < d.Claimed[j].ID })
	b, err := json.Marshal(d)
	if err == nil {
		err = os.MkdirAll(filepath.Dir(s.path), 0o700)
	}
	if err == nil {
		err = allowrule.WriteFileAtomic(s.path, b, 0o600)
	}
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		log.Printf("accept: seen state not saved: %v", err)
	}
}

func (s *seenStore) cutGet(id string) (seenCut, bool) {
	if s == nil {
		return seenCut{}, false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	c, ok := s.cut[id]
	return c, ok
}

func (s *seenStore) cutPut(c seenCut, now time.Time) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.cut[c.ID] = c
	s.pruneLocked(now)
	s.flushLocked()
}

func (s *seenStore) cutDel(id string) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.cut[id]; !ok {
		return
	}
	delete(s.cut, id)
	s.flushLocked()
}

func (s *seenStore) dlgGet(id string) (seenDlg, bool) {
	if s == nil {
		return seenDlg{}, false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	g, ok := s.dlg[id]
	return g, ok
}

func (s *seenStore) dlgPut(g seenDlg, now time.Time) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.dlg[g.ID] = g
	s.pruneLocked(now)
	s.flushLocked()
}

func (s *seenStore) dlgDel(id string) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.dlg[id]; !ok {
		return
	}
	delete(s.dlg, id)
	s.flushLocked()
}

func (s *seenStore) isClaimed(id string) bool {
	if s == nil {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	_, ok := s.claimed[id]
	return ok
}

func (s *seenStore) claim(id string, now time.Time) {
	if s == nil || id == "" {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.claimed[id] = now
	s.pruneLocked(now)
	s.flushLocked()
}
