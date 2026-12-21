package accept

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sync"

	"github.com/sigmashakeinc/ssg-go/internal/allowrule"
	"github.com/sigmashakeinc/ssg-go/internal/config"
)

const (
	ModeInherit = "inherit"
	ModeOn      = "on"
	ModeOff     = "off"
)

var ErrBadMode = errors.New("accept: mode must be inherit, on, or off")

var ErrBadSession = errors.New("accept: session id is empty")

func DefaultStorePath() string { return config.Path("terminal", "accept.json") }

type fileState struct {
	Enabled  bool              `json:"enabled"`
	Sessions map[string]string `json:"sessions"`
}

type Store struct {
	path string

	mu       sync.Mutex
	enabled  bool
	sessions map[string]string
	loadErr  error
}

func NewStore(path string) *Store {
	s := &Store{path: path, sessions: map[string]string{}}
	b, err := os.ReadFile(path)
	if err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			s.loadErr = err
		}
		return s
	}
	var st fileState
	if err := json.Unmarshal(b, &st); err != nil {
		s.loadErr = fmt.Errorf("accept: parse %s: %w", path, err)
		return s
	}
	s.enabled = st.Enabled
	for id, m := range st.Sessions {
		if id != "" && (m == ModeOn || m == ModeOff) {
			s.sessions[id] = m
		}
	}
	return s
}

func (s *Store) Path() string { return s.path }

func (s *Store) LoadErr() error { return s.loadErr }

func (s *Store) Enabled() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.enabled
}

func (s *Store) Active() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.enabled {
		return true
	}
	for _, m := range s.sessions {
		if m == ModeOn {
			return true
		}
	}
	return false
}

func (s *Store) Mode(id string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if m, ok := s.sessions[id]; ok {
		return m
	}
	return ModeInherit
}

func (s *Store) Effective(id string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	switch s.sessions[id] {
	case ModeOn:
		return true
	case ModeOff:
		return false
	}
	return s.enabled
}

func (s *Store) Overrides() map[string]string {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make(map[string]string, len(s.sessions))
	for id, m := range s.sessions {
		out[id] = m
	}
	return out
}

func (s *Store) SetEnabled(v bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.persist(v, s.sessions); err != nil {
		return err
	}
	s.enabled = v
	return nil
}

func (s *Store) SetMode(id, mode string) error {
	if id == "" {
		return ErrBadSession
	}
	if mode != ModeInherit && mode != ModeOn && mode != ModeOff {
		return fmt.Errorf("%w: %q", ErrBadMode, mode)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	next := make(map[string]string, len(s.sessions)+1)
	for k, v := range s.sessions {
		next[k] = v
	}
	if mode == ModeInherit {
		delete(next, id)
	} else {
		next[id] = mode
	}
	if err := s.persist(s.enabled, next); err != nil {
		return err
	}
	s.sessions = next
	return nil
}

func (s *Store) persist(enabled bool, sessions map[string]string) error {
	b, err := json.MarshalIndent(fileState{Enabled: enabled, Sessions: sessions}, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(s.path), 0o700); err != nil {
		return fmt.Errorf("accept: create store dir: %w", err)
	}
	if err := allowrule.WriteFileAtomic(s.path, append(b, '\n'), 0o600); err != nil {
		return fmt.Errorf("accept: write %s: %w", s.path, err)
	}
	return nil
}
