package netallow

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/allowrule"
	"github.com/sigmashakeinc/ssg-go/internal/config"
	"github.com/sigmashakeinc/ssg-go/internal/procancestry"
)

const (
	EnvPaneID = "SSG_TERMINAL_SESSION_ID"

	RuleID = "terminal-network-allow-all"

	Reason = "All domains are allowed in this SS Terminal pane (Network rules strip)."

	MaxPaneIDLen = 128

	MaxPanes = 256

	maxStateBytes = 256 << 10

	statThrottle = 200 * time.Millisecond

	racyWindow = 2 * time.Second
)

var ErrBadPane = errors.New("netallow: pane id is empty or too long")

var ErrTooManyPanes = errors.New("netallow: too many panes have the switch ON")

var egressAskRuleIDs = map[string]struct{}{
	"ask-external-curl":                     {},
	"ask-external-webfetch":                 {},
	"gate-unlisted-domains":                 {},
	"gate-unlisted-ips":                     {},
	"baseline-lockdown-ask-external-egress": {},
}

func IsEgressAskRuleID(id string) bool {
	_, ok := egressAskRuleIDs[id]
	return ok
}

func StorePath() string { return config.Path("terminal", "network-allow-all.json") }

type Root struct {
	PID   int    `json:"pid"`
	Start string `json:"start"`
}

func (r Root) valid() bool { return r.PID > 0 && r.Start != "" }

func RootOf(pid int) (Root, bool) {
	start, ok := procancestry.StartToken(pid)
	if !ok {
		return Root{}, false
	}
	return Root{PID: pid, Start: start}, true
}

type fileState struct {
	Panes map[string]bool `json:"panes"`
	Roots map[string]Root `json:"roots,omitempty"`
}

type Store struct {
	checked time.Time
	path    string
	panes   map[string]bool
	roots   map[string]Root
	mod     int64
	size    int64
	mu      sync.Mutex
	loaded  bool
	exists  bool
}

func NewStore(path string) *Store { return &Store{path: path} }

func validPane(id string) bool { return id != "" && len(id) <= MaxPaneIDLen }

func (s *Store) Enabled(id string) bool {
	if !validPane(id) {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.refreshLocked(false)
	return s.panes[id]
}

func (s *Store) Root(id string) (Root, bool) {
	if !validPane(id) {
		return Root{}, false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.refreshLocked(false)
	r, ok := s.roots[id]
	return r, ok && s.panes[id] && r.valid()
}

func (s *Store) Bound(id string) bool {
	_, ok := s.Root(id)
	return ok
}

var setMu sync.Mutex

func (s *Store) Set(id string, on bool) error { return s.SetBound(id, on, Root{}) }

func (s *Store) SetBound(id string, on bool, root Root) error {
	if !validPane(id) {
		return ErrBadPane
	}
	setMu.Lock()
	defer setMu.Unlock()
	s.mu.Lock()
	defer s.mu.Unlock()
	s.refreshLocked(true)
	return s.writeLocked(id, on, root)
}

func (s *Store) Rebind(id string, root Root) error {
	if !validPane(id) {
		return ErrBadPane
	}
	setMu.Lock()
	defer setMu.Unlock()
	s.mu.Lock()
	defer s.mu.Unlock()
	s.refreshLocked(true)
	if !s.panes[id] {
		return nil
	}
	return s.writeLocked(id, true, root)
}

func (s *Store) writeLocked(id string, on bool, root Root) error {
	if !on || !root.valid() {
		root = Root{}
	}
	if s.panes[id] == on && s.roots[id] == root {
		return nil
	}
	panes, roots, err := s.nextState(id, on, root)
	if err != nil {
		return err
	}
	if err := s.persist(panes, roots); err != nil {
		return err
	}
	s.panes, s.roots = panes, roots
	s.loaded = false
	return nil
}

func (s *Store) nextState(id string, on bool, root Root) (map[string]bool, map[string]Root, error) {
	panes, roots := s.cloneState()
	if !on {
		delete(panes, id)
		delete(roots, id)
		return panes, roots, nil
	}
	if !panes[id] && len(panes) >= MaxPanes {
		return nil, nil, ErrTooManyPanes
	}
	panes[id] = true
	if root.valid() {
		roots[id] = root
	} else {
		delete(roots, id)
	}
	return panes, roots, nil
}

func (s *Store) cloneState() (map[string]bool, map[string]Root) {
	panes := make(map[string]bool, len(s.panes)+1)
	for k := range s.panes {
		panes[k] = true
	}
	roots := make(map[string]Root, len(s.roots)+1)
	for k, r := range s.roots {
		if panes[k] {
			roots[k] = r
		}
	}
	return panes, roots
}

func ForgetDefault(id string) {
	if !validPane(id) {
		return
	}
	_ = NewStore(StorePath()).Set(id, false)
}

func RebindDefault(id string, pid int) {
	if !validPane(id) {
		return
	}
	root, _ := RootOf(pid)
	_ = NewStore(StorePath()).Rebind(id, root)
}

func (s *Store) refreshLocked(force bool) {
	now := time.Now()
	if !force && s.loaded && now.Sub(s.checked) < statThrottle {
		return
	}
	s.checked = now
	s.loaded = true
	fi, err := os.Lstat(s.path)
	if err != nil || !fi.Mode().IsRegular() {
		s.panes, s.roots, s.exists, s.mod, s.size = nil, nil, false, 0, 0
		return
	}
	if !force && s.unchangedAndOld(fi, now) {
		return
	}
	s.exists, s.mod, s.size = true, fi.ModTime().UnixNano(), fi.Size()
	s.panes, s.roots = readState(s.path)
}

func (s *Store) unchangedAndOld(fi os.FileInfo, now time.Time) bool {
	return s.exists && fi.ModTime().UnixNano() == s.mod && fi.Size() == s.size &&
		now.Sub(fi.ModTime()) > racyWindow
}

func readState(path string) (map[string]bool, map[string]Root) {
	f, err := os.Open(path)
	if err != nil {
		return nil, nil
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, maxStateBytes+1))
	if err != nil || len(b) > maxStateBytes {
		return nil, nil
	}
	var st fileState
	if err := json.Unmarshal(b, &st); err != nil {
		return nil, nil
	}
	return st.active()
}

func (st fileState) active() (map[string]bool, map[string]Root) {
	panes := make(map[string]bool, len(st.Panes))
	roots := make(map[string]Root, len(st.Roots))
	for id, on := range st.Panes {
		if !on || !validPane(id) {
			continue
		}
		panes[id] = true
		if r := st.Roots[id]; r.valid() {
			roots[id] = r
		}
	}
	return panes, roots
}

func (s *Store) persist(panes map[string]bool, roots map[string]Root) error {
	b, err := json.MarshalIndent(fileState{Panes: panes, Roots: roots}, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(s.path), 0o700); err != nil {
		return fmt.Errorf("netallow: create state dir: %w", err)
	}
	if err := allowrule.WriteFileAtomic(s.path, append(b, '\n'), 0o600); err != nil {
		return fmt.Errorf("netallow: write %s: %w", s.path, err)
	}
	return nil
}
