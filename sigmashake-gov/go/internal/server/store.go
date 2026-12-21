package server

import (
	"encoding/json"
	"io"
	"net/http"
	"sync"
	"sync/atomic"
	"time"
)

const maxJSONBody = 4 << 20

type Decision string

const (
	DecisionAllow Decision = "allow"
	DecisionDeny  Decision = "deny"
)

type PendingApproval struct {
	ID        string         `json:"id"`
	Tool      string         `json:"tool"`
	Input     map[string]any `json:"input"`
	SessionID string         `json:"session_id,omitempty"`
	RuleID    string         `json:"rule_id,omitempty"`
	Message   string         `json:"message,omitempty"`
	Prompt    *string        `json:"prompt,omitempty"`
	CreatedAt int64          `json:"created_at"`
}

type decisionChan struct {
	ch        chan Decision
	createdAt int64
}

type Store struct {
	mu        sync.Mutex
	pending   map[string]*PendingApproval
	decisions map[string]*decisionChan

	pendingGen       atomic.Uint64
	pendingAnnounced atomic.Uint64

	lastEvalMs        atomic.Int64
	serveSessionStart int64
	daemonStatus      atomic.Value
	rulesDir          atomic.Value
	daemonMetrics     atomic.Value
}

func newStore() *Store {
	s := &Store{
		pending:           make(map[string]*PendingApproval),
		decisions:         make(map[string]*decisionChan),
		serveSessionStart: time.Now().Unix(),
	}
	s.daemonStatus.Store("starting")
	s.rulesDir.Store("")
	return s
}

func (s *Store) AddPending(p *PendingApproval) {
	s.mu.Lock()
	s.pending[p.ID] = p
	s.pendingGen.Add(1)
	s.mu.Unlock()
}

func (s *Store) GetPending(id string) (*PendingApproval, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, ok := s.pending[id]
	return p, ok
}

func (s *Store) RemovePending(id string) {
	s.mu.Lock()
	if _, ok := s.pending[id]; ok {
		delete(s.pending, id)
		s.pendingGen.Add(1)
	}
	s.mu.Unlock()
}

func (s *Store) ClaimPending(id string) (*PendingApproval, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, ok := s.pending[id]
	if !ok {
		return nil, false
	}
	delete(s.pending, id)
	s.pendingGen.Add(1)
	return p, true
}

func (s *Store) pendingGeneration() uint64 {
	return s.pendingGen.Load()
}

func (s *Store) claimPendingChange() bool {
	g := s.pendingGen.Load()
	for {
		a := s.pendingAnnounced.Load()
		if g <= a {
			return false
		}
		if s.pendingAnnounced.CompareAndSwap(a, g) {
			return true
		}
	}
}

func (s *Store) markPendingAnnounced(gen uint64) {
	for {
		a := s.pendingAnnounced.Load()
		if gen <= a || s.pendingAnnounced.CompareAndSwap(a, gen) {
			return
		}
	}
}

func (s *Store) ListPending() []*PendingApproval {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]*PendingApproval, 0, len(s.pending))
	for _, p := range s.pending {
		out = append(out, p)
	}
	return out
}

func (s *Store) PendingCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.pending)
}

const pendingApprovalTTL = time.Duration(approvalsPendingMaxAgeMs) * time.Millisecond

func (s *Store) SweepExpiredPending(ttl time.Duration) int {
	cutoff := time.Now().UnixMilli() - ttl.Milliseconds()
	s.mu.Lock()
	defer s.mu.Unlock()
	removed := 0
	for id, p := range s.pending {
		if p.CreatedAt >= cutoff {
			continue
		}
		delete(s.pending, id)
		s.pendingGen.Add(1)
		if e, ok := s.decisions[id]; ok {
			close(e.ch)
			delete(s.decisions, id)
		}
		removed++
	}
	return removed
}

func (s *Store) CreateDecisionChannel(id string) chan Decision {
	s.mu.Lock()
	defer s.mu.Unlock()
	ch := make(chan Decision, 1)
	s.decisions[id] = &decisionChan{ch: ch, createdAt: time.Now().UnixMilli()}
	return ch
}

func (s *Store) GetDecisionChannel(id string) (chan Decision, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	d, ok := s.decisions[id]
	if !ok {
		return nil, false
	}
	return d.ch, true
}

func (s *Store) SendDecision(id string, d Decision) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	e, ok := s.decisions[id]
	if !ok {
		return false
	}
	select {
	case e.ch <- d:
	default:
	}
	return true
}

func (s *Store) RemoveDecisionChannel(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if e, ok := s.decisions[id]; ok {
		close(e.ch)
		delete(s.decisions, id)
	}
}

func (s *Store) SweepOrphanedChannels(ttl time.Duration) int {
	cutoff := time.Now().UnixMilli() - ttl.Milliseconds()
	s.mu.Lock()
	defer s.mu.Unlock()
	removed := 0
	for id, e := range s.decisions {
		if e.createdAt < cutoff {
			close(e.ch)
			delete(s.decisions, id)
			removed++
		}
	}
	return removed
}

func (s *Store) UpdateLastEval() { s.lastEvalMs.Store(time.Now().UnixMilli()) }

func (s *Store) LastEvalMs() int64 { return s.lastEvalMs.Load() }

func (s *Store) ServeSessionStart() int64 { return s.serveSessionStart }

func (s *Store) SetDaemonStatus(status string) { s.daemonStatus.Store(status) }

func (s *Store) DaemonStatus() string {
	if v, ok := s.daemonStatus.Load().(string); ok && v != "" {
		return v
	}
	return "starting"
}

func (s *Store) SetRulesDir(dir string) { s.rulesDir.Store(dir) }

func (s *Store) RulesDir() string {
	v, _ := s.rulesDir.Load().(string)
	return v
}

func (s *Store) SetDaemonMetrics(snap *DaemonMetricsSnapshot) { s.daemonMetrics.Store(snap) }

func (s *Store) DaemonMetrics() *DaemonMetricsSnapshot {
	v, _ := s.daemonMetrics.Load().(*DaemonMetricsSnapshot)
	return v
}

func readJSONBody(req *http.Request, v any) error {
	defer func() { _ = req.Body.Close() }()
	dec := json.NewDecoder(io.LimitReader(req.Body, maxJSONBody))
	return dec.Decode(v)
}

func writeError(w http.ResponseWriter, code int, msg string) {
	writeJSON(w, code, map[string]any{"error": msg})
}
