package store

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"sigmashake-openrig/internal/spec"
)

const (
	Starting = "starting"
	Ready    = "ready"
	Exited   = "exited"
	Failed   = "failed"
)

var ErrNotFound = errors.New("store: rig not found")

type Seat struct {
	//goperf:ignore GP001 the serialized field order is fixed
	ID             string `json:"id"`
	Address        string `json:"address"`
	Agent          string `json:"agent"`
	Model          string `json:"model"`
	SessionID      string `json:"sessionId"`
	Status         string `json:"status"`
	Mailbox        string `json:"mailbox"`
	AgentSessionID string `json:"agentSessionId,omitempty"`
	Role           string `json:"role,omitempty"`
	Worktree       string `json:"worktree,omitempty"`
	BriefFile      string `json:"briefFile,omitempty"`
	ModelApplied   *bool  `json:"modelApplied,omitempty"`
	Error          string `json:"error,omitempty"`
	Asleep         bool   `json:"asleep,omitempty"`
	Relaunch       bool   `json:"relaunch,omitempty"`
	Held           bool   `json:"held,omitempty"`
	HeldEnded      int64  `json:"heldEnded,omitempty"`
	Host           string `json:"host,omitempty"`
	TaskID         string `json:"taskId,omitempty"`
	DispatchedAtMs int64  `json:"dispatchedAtMs,omitempty"`
	Unreaped       bool   `json:"unreaped,omitempty"`
}

type Block struct {
	Task   string    `json:"task"`
	Seat   string    `json:"seat"`
	Reason string    `json:"reason"`
	At     time.Time `json:"at"`
}

type Reply struct {
	Seat string    `json:"seat"`
	Text string    `json:"text"`
	At   time.Time `json:"at"`
}

type Rig struct {
	Name      string       `json:"name"`
	Status    string       `json:"status"`
	Goal      string       `json:"goal"`
	CreatedAt time.Time    `json:"createdAt"`
	Seats     []Seat       `json:"seats"`
	Edges     []spec.Edge  `json:"edges"`
	Swarm     string       `json:"swarm,omitempty"`
	Blocks    []Block      `json:"blocks,omitempty"`
	Replies   []Reply      `json:"replies,omitempty"`
	Down      bool         `json:"down,omitempty"`
	Owner     string       `json:"owner,omitempty"`
	Spec      spec.RigSpec `json:"spec"`
}

func (r *Rig) Recompute() {
	live, total := 0, 0
	for _, s := range r.Seats {
		if s.Status == Starting || s.Status == Ready {
			live++
		}
		if s.Host == "" || s.Status != Exited {
			total++
		}
	}
	switch {
	case r.Down || live == 0:
		r.Status = "down"
	case live == total:
		r.Status = "up"
	default:
		r.Status = "partial"
	}
}

func (r Rig) Clone() Rig {
	r.Seats = append([]Seat{}, r.Seats...)
	r.Edges = append([]spec.Edge{}, r.Edges...)
	r.Blocks = append([]Block(nil), r.Blocks...)
	r.Replies = append([]Reply(nil), r.Replies...)
	return r
}

type state struct {
	Rigs map[string]Rig `json:"rigs"`
}

type Store struct {
	mu   sync.Mutex
	dir  string
	st   state
	Now  func() time.Time
	Logf func(format string, a ...any)
}

func Open(dir string) (*Store, error) {
	if err := os.MkdirAll(filepath.Join(dir, "snapshots"), 0o700); err != nil {
		return nil, err
	}
	for _, d := range []string{dir, filepath.Join(dir, "snapshots")} {
		if err := os.Chmod(d, 0o700); err != nil {
			return nil, err
		}
	}
	s := &Store{dir: dir, st: state{Rigs: map[string]Rig{}}, Now: time.Now}
	raw, err := os.ReadFile(filepath.Join(dir, "state.json"))
	switch {
	case errors.Is(err, os.ErrNotExist):
		return s, nil
	case err != nil:
		return nil, err
	}
	if err := json.Unmarshal(raw, &s.st); err != nil {
		return nil, fmt.Errorf("store: state.json is not valid: %w", err)
	}
	if s.st.Rigs == nil {
		s.st.Rigs = map[string]Rig{}
	}
	return s, nil
}

func Token(dir string) (string, error) {
	path := filepath.Join(dir, "token")
	if raw, err := os.ReadFile(path); err == nil && len(strings.TrimSpace(string(raw))) >= 32 {
		if err := os.Chmod(path, 0o600); err != nil {
			return "", err
		}
		return strings.TrimSpace(string(raw)), nil
	}
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	tok := hex.EncodeToString(buf)
	if err := writeAtomic(path, []byte(tok), 0o600, nil); err != nil {
		return "", err
	}
	return tok, nil
}

func (s *Store) Get(name string) (Rig, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	r, ok := s.st.Rigs[name]
	return r.Clone(), ok
}

func (s *Store) List() []Rig {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]Rig, 0, len(s.st.Rigs))
	for _, r := range s.st.Rigs {
		out = append(out, r.Clone())
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

func (s *Store) Put(r Rig) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	r.Recompute()
	prev, had := s.st.Rigs[r.Name]
	s.st.Rigs[r.Name] = r.Clone()
	if err := s.flush(); err != nil {
		if had {
			s.st.Rigs[r.Name] = prev
		} else {
			delete(s.st.Rigs, r.Name)
		}
		return err
	}
	return nil
}

func (s *Store) Update(name string, fn func(*Rig)) (Rig, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	prev, ok := s.st.Rigs[name]
	if !ok {
		return Rig{}, ErrNotFound
	}
	r := prev.Clone()
	fn(&r)
	r.Recompute()
	s.st.Rigs[name] = r
	if err := s.flush(); err != nil {
		s.st.Rigs[name] = prev
		return prev.Clone(), err
	}
	return r.Clone(), nil
}

func (s *Store) Snapshot(name string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	r, ok := s.st.Rigs[name]
	if !ok {
		return "", ErrNotFound
	}
	raw, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		return "", err
	}
	path := filepath.Join(s.dir, "snapshots", fmt.Sprintf("%s-%s.json", name, s.Now().UTC().Format("20060102T150405.000Z")))
	return path, writeAtomic(path, raw, 0o600, s.Logf)
}

func (s *Store) Prune(maxAge time.Duration) (int, string, error) {
	if maxAge <= 0 {
		return 0, "", nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	old := s.staleRigs(s.Now().Add(-maxAge))
	if len(old) == 0 {
		return 0, "", nil
	}
	path, err := s.archivePruned(old)
	if err != nil {
		return 0, "", err
	}
	prev := s.st.Rigs
	s.st.Rigs = withoutRigs(prev, old)
	if err := s.flush(); err != nil {
		s.st.Rigs = prev
		return 0, "", err
	}
	return len(old), path, nil
}

func (s *Store) staleRigs(cutoff time.Time) []Rig {
	var old []Rig
	for _, r := range s.st.Rigs {
		if r.Down && r.CreatedAt.Before(cutoff) {
			old = append(old, r.Clone())
		}
	}
	sort.Slice(old, func(i, j int) bool { return old[i].Name < old[j].Name })
	return old
}

func (s *Store) archivePruned(old []Rig) (string, error) {
	raw, err := json.MarshalIndent(old, "", "  ")
	if err != nil {
		return "", err
	}
	path := filepath.Join(s.dir, "snapshots", "_pruned-"+s.Now().UTC().Format("20060102T150405.000Z")+".json")
	if err := writeAtomic(path, raw, 0o600, s.Logf); err != nil {
		return "", err
	}
	return path, nil
}

func withoutRigs(rigs map[string]Rig, drop []Rig) map[string]Rig {
	kept := make(map[string]Rig, len(rigs))
	for name, r := range rigs {
		kept[name] = r
	}
	for _, r := range drop {
		delete(kept, r.Name)
	}
	return kept
}

func (s *Store) flush() error {
	raw, err := json.MarshalIndent(s.st, "", "  ")
	if err != nil {
		return err
	}
	return writeAtomic(filepath.Join(s.dir, "state.json"), raw, 0o600, s.Logf)
}

func writeAtomic(path string, data []byte, mode os.FileMode, logf func(string, ...any)) error {
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, ".tmp-*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	fail := func(err error) error {
		_ = tmp.Close()
		_ = os.Remove(name)
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		return fail(err)
	}
	if err := tmp.Chmod(mode); err != nil {
		return fail(err)
	}
	if err := tmp.Sync(); err != nil {
		return fail(err)
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(name)
		return err
	}
	if err := renameWithRetry(name, path, os.Rename, transientRename, time.Sleep); err != nil {
		_ = os.Remove(name)
		return err
	}
	d, err := os.Open(dir)
	if err == nil {
		err = syncDir(d)
		_ = d.Close()
	}
	if err != nil && logf != nil {
		logf("store: directory sync for %s failed: %v", filepath.Base(path), err)
	}
	return nil
}

var syncDir = syncDirOS
