package chatbridge

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"sync"
	"sync/atomic"
	"time"
)

const (
	BindingActive = "active"
	BindingEnded  = "ended"
)

type Binding struct {
	Provider  string    `json:"provider"`
	ChannelID string    `json:"channel_id"`
	ThreadID  string    `json:"thread_id"`
	SessionID string    `json:"session_id"`
	Agent     string    `json:"agent"`
	Project   string    `json:"project"`
	Account   string    `json:"account"`
	UserID    string    `json:"user_id"`
	State     string    `json:"state"`
	Title     string    `json:"title,omitempty"`
	Name      string    `json:"name,omitempty"`
	Offset    int64     `json:"offset"`
	CreatedAt time.Time `json:"created_at"`
	Origin    string    `json:"origin,omitempty"`
	Archived  bool      `json:"archived,omitempty"`
	Mirror    bool      `json:"mirror,omitempty"`
}

type storeFile struct {
	Version  int       `json:"version"`
	Bindings []Binding `json:"bindings"`
}

type bindingStore struct {
	mu   sync.Mutex
	path string
	list []Binding
	rev  atomic.Int64
}

func openStore(path string) (*bindingStore, error) {
	s := &bindingStore{path: path}
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return s, err
	}
	var f storeFile
	if err := json.Unmarshal(raw, &f); err != nil {
		return s, err
	}
	s.list = f.Bindings
	return s, nil
}

func (s *bindingStore) saveLocked() error {
	raw, err := json.MarshalIndent(storeFile{Version: 1, Bindings: s.list}, "", "  ")
	if err != nil {
		return err
	}
	return writeFileAtomic0600(s.path, ".sessions-*.tmp", raw)
}

func writeFileAtomic0600(path, pattern string, raw []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), pattern)
	if err != nil {
		return err
	}
	name := tmp.Name()
	_, werr := tmp.Write(raw)
	cerr := tmp.Close()
	if err := errors.Join(werr, cerr, os.Chmod(name, 0o600)); err != nil {
		_ = os.Remove(name)
		return err
	}
	if err := renameWithRetry(name, path); err != nil {
		_ = os.Remove(name)
		return err
	}
	return nil
}

const (
	renameAttempts = 5
	renameWait     = 20 * time.Millisecond
)

var (
	renameOS   = runtime.GOOS
	renameFile = os.Rename
)

func renameWithRetry(oldpath, newpath string) error {
	err := renameFile(oldpath, newpath)
	for i := 1; i < renameAttempts && renameOS == "windows" && errors.Is(err, os.ErrPermission); i++ {
		time.Sleep(renameWait)
		err = renameFile(oldpath, newpath)
	}
	return err
}

func (s *bindingStore) add(b Binding) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.list = append(s.list, b)
	s.rev.Add(1)
	return s.saveLocked()
}

func (s *bindingStore) find(provider, channelID, threadID string) (Binding, bool) {
	if threadID == "" {
		return Binding{}, false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, b := range s.list {
		if b.Provider == provider && b.ThreadID == threadID &&
			(provider == "discord" || b.ChannelID == channelID) {
			return b, true
		}
	}
	return Binding{}, false
}

func (s *bindingStore) idxLocked(sessionID string) int {
	last := -1
	for i := range s.list {
		if s.list[i].SessionID != sessionID {
			continue
		}
		if s.list[i].State == BindingActive {
			return i
		}
		last = i
	}
	return last
}

func (s *bindingStore) bySession(sessionID string) (Binding, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if i := s.idxLocked(sessionID); i >= 0 {
		return s.list[i], true
	}
	return Binding{}, false
}

func (s *bindingStore) forSession(sessionID string) []Binding {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []Binding
	for _, b := range s.list {
		if b.SessionID == sessionID {
			out = append(out, b)
		}
	}
	return out
}

func (s *bindingStore) update(sessionID string, fn func(*Binding)) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	changed := false
	for i := range s.list {
		if s.list[i].SessionID != sessionID {
			continue
		}
		before := s.list[i].State
		fn(&s.list[i])
		if s.list[i].State != before {
			s.rev.Add(1)
		}
		changed = true
	}
	if !changed {
		return nil
	}
	return s.saveLocked()
}

func (s *bindingStore) markEnded(sessionID string) (Binding, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var first Binding
	picked, changed := false, false
	for i := range s.list {
		b := &s.list[i]
		if b.SessionID != sessionID {
			continue
		}
		switch {
		case b.State != BindingEnded:
			if !changed || (first.Mirror && !b.Mirror) {
				first = *b
			}
			changed = true
			b.State = BindingEnded
			s.rev.Add(1)
		case !picked && !changed:
			first, picked = *b, true
		}
	}
	if !changed {
		return first, false, nil
	}
	return first, true, s.saveLocked()
}

func (s *bindingStore) markThreadEnded(provider, channelID, threadID string) (Binding, bool, error) {
	if threadID == "" {
		return Binding{}, false, nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.list {
		b := s.list[i]
		if b.Provider != provider || b.ThreadID != threadID || (provider != "discord" && b.ChannelID != channelID) {
			continue
		}
		if b.State == BindingEnded {
			return b, false, nil
		}
		s.list[i].State = BindingEnded
		s.rev.Add(1)
		return b, true, s.saveLocked()
	}
	return Binding{}, false, nil
}

func (s *bindingStore) adopt(b Binding) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	kept := make([]Binding, 0, len(s.list)+1)
	for _, x := range s.list {
		endedHere := x.Provider == b.Provider && x.ThreadID == b.ThreadID &&
			x.State == BindingEnded && x.Origin != OriginMirror
		oldMirror := x.Mirror && x.SessionID == b.SessionID
		if !endedHere && !oldMirror {
			kept = append(kept, x)
		}
	}
	s.list = append(kept, b)
	s.rev.Add(1)
	return s.saveLocked()
}

func (s *bindingStore) all() []Binding {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := append([]Binding(nil), s.list...)
	sort.SliceStable(out, func(i, j int) bool { return out[i].CreatedAt.Before(out[j].CreatedAt) })
	return out
}
