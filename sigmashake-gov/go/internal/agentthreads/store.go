package agentthreads

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

const (
	storeDirName  = "agent-threads"
	storeFileName = "state.json"
	maxChildren   = 200
)

//goperf:ignore GP001 wire key order
type ThreadRef struct {
	Key           string    `json:"key"`
	ThreadID      string    `json:"thread_id"`
	ChannelID     string    `json:"channel_id,omitempty"`
	FirstMsgID    string    `json:"first_msg_id,omitempty"`
	FirstHash     string    `json:"first_hash,omitempty"`
	Pinned        bool      `json:"pinned,omitempty"`
	StatusMsgID   string    `json:"status_msg_id,omitempty"`
	Name          string    `json:"name"`
	Entity        Entity    `json:"entity"`
	State         string    `json:"state,omitempty"`
	Children      []string  `json:"children,omitempty"`
	CreatedAt     time.Time `json:"created_at"`
	Reused        bool      `json:"reused,omitempty"`
	Archived      bool      `json:"archived,omitempty"`
	Ended         bool      `json:"ended,omitempty"`
	EndedAt       time.Time `json:"ended_at,omitzero"`
	Adopted       bool      `json:"adopted,omitempty"`
	Stats         Stats     `json:"stats,omitzero"`
	PendingRetire string    `json:"pending_retire,omitempty"`
	External      bool      `json:"external,omitempty"`
}

type storeFile struct {
	Version     int                   `json:"version"`
	ChannelID   string                `json:"channel_id,omitempty"`
	ChannelName string                `json:"channel_name,omitempty"`
	Threads     map[string]*ThreadRef `json:"threads"`
	Aliases     map[string]string     `json:"aliases,omitempty"`
	Sessions    map[string]string     `json:"sessions,omitempty"`
	Cursors     map[string]int64      `json:"cursors,omitempty"`
}

type Store struct {
	mu   sync.Mutex
	path string
	f    storeFile
}

func StorePath(configDir string) string {
	return filepath.Join(configDir, storeDirName, storeFileName)
}

func OpenStore(path string) (*Store, error) {
	s := &Store{path: path}
	s.f = storeFile{Version: 1, Threads: map[string]*ThreadRef{}}
	if path == "" {
		return s, nil
	}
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
	if f.Threads == nil {
		f.Threads = map[string]*ThreadRef{}
	}
	s.f = f
	return s, nil
}

func (s *Store) saveLocked() error {
	if s.path == "" {
		return nil
	}
	raw, err := json.MarshalIndent(s.f, "", " ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(s.path), 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(s.path), ".state-*.tmp")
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
	if err := os.Rename(name, s.path); err != nil {
		_ = os.Remove(name)
		return err
	}
	return nil
}

func (s *Store) Get(key string) (ThreadRef, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	r, ok := s.f.Threads[key]
	if !ok {
		return ThreadRef{}, false
	}
	return copyRef(*r), true
}

func copyRef(r ThreadRef) ThreadRef {
	r.Children = append([]string(nil), r.Children...)
	return r
}

func (s *Store) Put(ref ThreadRef) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	ref = copyRef(ref)
	ref.Entity.Prompt = ""
	s.f.Threads[ref.Key] = &ref
	return s.saveLocked()
}

func (s *Store) Delete(key string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.f.Threads, key)
	return s.saveLocked()
}

func (s *Store) AddChild(parent, child string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	r, ok := s.f.Threads[parent]
	if !ok {
		return false, nil
	}
	for _, c := range r.Children {
		if c == child {
			return false, nil
		}
	}
	r.Children = append(r.Children, child)
	if len(r.Children) > maxChildren {
		r.Children = r.Children[len(r.Children)-maxChildren:]
	}
	return true, s.saveLocked()
}

func (s *Store) Keys() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]string, 0, len(s.f.Threads))
	for k := range s.f.Threads {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func (s *Store) Len() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.f.Threads)
}

func (s *Store) Resolve(key string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if c, ok := s.f.Aliases[key]; ok {
		return c
	}
	if id, found := strings.CutPrefix(key, string(KindSession)+":"); found {
		if owner, ok := s.f.Sessions[id]; ok {
			return owner
		}
	}
	return key
}

func (s *Store) PutThreadIfAbsent(ref ThreadRef) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if cur, ok := s.f.Threads[ref.Key]; ok && cur.ThreadID != "" {
		return false, nil
	}
	ref = copyRef(ref)
	ref.Entity.Prompt = ""
	s.f.Threads[ref.Key] = &ref
	return true, s.saveLocked()
}

func (s *Store) LinkSession(sessionID, key string) (owner, displaced string, err error) {
	if sessionID == "" {
		return key, "", nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.f.Sessions == nil {
		s.f.Sessions = map[string]string{}
	}
	cur, ok := s.f.Sessions[sessionID]
	switch {
	case !ok:
		s.f.Sessions[sessionID] = key
		return key, "", s.saveLocked()
	case cur == key:
		return key, "", nil
	}
	if s.f.Aliases == nil {
		s.f.Aliases = map[string]string{}
	}
	if s.hasThreadLocked(key) {
		s.takeOverLocked(sessionID, key, cur)
		return key, cur, s.saveLocked()
	}
	if s.f.Aliases[key] == cur {
		return cur, "", nil
	}
	s.f.Aliases[key] = cur
	return cur, "", s.saveLocked()
}

func (s *Store) hasThreadLocked(key string) bool {
	r, ok := s.f.Threads[key]
	return ok && r.ThreadID != ""
}

func (s *Store) takeOverLocked(sessionID, key, old string) {
	s.f.Sessions[sessionID] = key
	for a, v := range s.f.Aliases {
		if v == old {
			s.f.Aliases[a] = key
		}
	}
	s.f.Aliases[old] = key
}

func (s *Store) Prune(now time.Time, maxAge time.Duration, keep map[string]bool) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	gone, stamped := s.selectPrunableLocked(now, maxAge, keep)
	if len(gone) == 0 && !stamped {
		return 0, nil
	}
	for k := range gone {
		if sid := s.f.Threads[k].Entity.SessionID; sid != "" {
			delete(s.f.Cursors, turnCursorPrefix+sid)
		}
		delete(s.f.Threads, k)
	}
	pruneIndex(s.f.Sessions, gone)
	pruneIndex(s.f.Aliases, gone)
	return len(gone), s.saveLocked()
}

func (s *Store) selectPrunableLocked(now time.Time, maxAge time.Duration, keep map[string]bool) (gone map[string]bool, stamped bool) {
	gone = map[string]bool{}
	for k, r := range s.f.Threads {
		if r.Ended && r.Archived && r.EndedAt.IsZero() {
			r.EndedAt, stamped = now, true
		}
		if prunable(r, now, maxAge) && !keep[k] {
			gone[k] = true
		}
	}
	return gone, stamped
}

func prunable(r *ThreadRef, now time.Time, maxAge time.Duration) bool {
	return r.Ended && r.Archived && !r.EndedAt.IsZero() && now.Sub(r.EndedAt) > maxAge
}

func pruneIndex(idx map[string]string, gone map[string]bool) {
	for k, v := range idx {
		if gone[v] {
			delete(idx, k)
		}
	}
}

func (s *Store) Cursor(name string) int64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.f.Cursors[name]
}

func (s *Store) SetCursor(name string, v int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.f.Cursors == nil {
		s.f.Cursors = map[string]int64{}
	}
	if s.f.Cursors[name] == v {
		return nil
	}
	s.f.Cursors[name] = v
	return s.saveLocked()
}

func (s *Store) SaveCursor(c Cursor) error {
	if c.Value >= 0 {
		return s.SetCursor(c.Name, c.Value)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.f.Cursors[c.Name]; !ok {
		return nil
	}
	delete(s.f.Cursors, c.Name)
	return s.saveLocked()
}

func (s *Store) Channel() (id, name string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.f.ChannelID, s.f.ChannelName
}

func (s *Store) SetChannel(id, name string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.f.ChannelID == id && s.f.ChannelName == name {
		return nil
	}
	s.f.ChannelID, s.f.ChannelName = id, name
	return s.saveLocked()
}
