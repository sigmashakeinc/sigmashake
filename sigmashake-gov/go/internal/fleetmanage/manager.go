package fleetmanage

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"sort"
	"sync"
	"sync/atomic"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/db"
	"github.com/sigmashakeinc/ssg-go/internal/fleetsig"
)

const (
	ProtocolVersion  = 1
	MinPoll          = 15 * time.Second
	MaxPoll          = 300 * time.Second
	keyCheckEvery    = 6 * time.Hour
	reconcileTimeout = 3 * time.Minute
)

type Env struct {
	HTTP     *Client
	Trust    *fleetsig.TrustSet
	AgentID  string
	OrgID    string
	DB       *db.DB
	ApplyMu  *sync.Mutex
	Reload   func()
	Logf     func(string, ...any)
	StateDir string
	Probe    func() error

	idMu *sync.RWMutex
}

func (e *Env) Identity() (agentID, orgID string) {
	if e.idMu == nil {
		return e.AgentID, e.OrgID
	}
	e.idMu.RLock()
	defer e.idMu.RUnlock()
	return e.AgentID, e.OrgID
}

func (e *Env) setIdentity(agentID, orgID string) {
	e.idMu.Lock()
	e.AgentID, e.OrgID = agentID, orgID
	e.idMu.Unlock()
}

func (e *Env) logf(format string, args ...any) {
	if e != nil && e.Logf != nil {
		e.Logf(format, args...)
	}
}

type Reconciler interface {
	Kind() string
	Reconcile(ctx context.Context, env *Env, desired json.RawMessage) error
	Report() json.RawMessage
}

type Starter interface {
	Start(ctx context.Context, env *Env)
}

var registry struct {
	mu   sync.Mutex
	recs map[string]Reconciler
}

func Register(r Reconciler) {
	if r == nil {
		return
	}
	registry.mu.Lock()
	defer registry.mu.Unlock()
	if registry.recs == nil {
		registry.recs = map[string]Reconciler{}
	}
	registry.recs[r.Kind()] = r
}

func registered() []Reconciler {
	registry.mu.Lock()
	defer registry.mu.Unlock()
	out := make([]Reconciler, 0, len(registry.recs))
	for _, r := range registry.recs {
		out = append(out, r)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Kind() < out[j].Kind() })
	return out
}

func capabilityOf(kind string) string {
	switch kind {
	case "update":
		return "self_update.v1"
	default:
		return kind + ".v1"
	}
}

type Manager struct {
	env  *Env
	recs []Reconciler

	mu             sync.Mutex
	trustOrg       string
	trustSrc       fleetsig.Source
	trustMismatch  bool
	trustLogged    string
	keysCheckedAt  time.Time
	lastSavedState []byte

	startOnce sync.Once
	cancel    context.CancelFunc
}

var current atomic.Pointer[Manager]

func Current() *Manager { return current.Load() }

func NewManager(env Env, recs ...Reconciler) *Manager {
	if env.StateDir == "" {
		env.StateDir = DefaultStateDir()
	}
	env.idMu = &sync.RWMutex{}
	if len(recs) == 0 {
		recs = registered()
	}
	sorted := append([]Reconciler(nil), recs...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].Kind() < sorted[j].Kind() })
	return &Manager{env: &env, recs: sorted}
}

func (m *Manager) Env() *Env { return m.env }

func (m *Manager) Start(ctx context.Context) {
	m.startOnce.Do(func() {
		cctx, cancel := context.WithCancel(ctx)
		m.cancel = cancel
		current.Store(m)
		for _, r := range m.recs {
			if s, ok := r.(Starter); ok {
				m.safely(r.Kind()+" start", func() { s.Start(cctx, m.env) })
			}
		}
	})
}

func (m *Manager) Stop() {
	if m == nil {
		return
	}
	if m.cancel != nil {
		m.cancel()
	}
	current.CompareAndSwap(m, nil)
}

func (m *Manager) safely(what string, fn func()) {
	defer func() {
		if p := recover(); p != nil {
			m.env.logf("manage: %s panicked: %v", what, p)
		}
	}()
	fn()
}

func (m *Manager) ForceRulesetResync(ctx context.Context) (appliedHash string, version int, err error) {
	for _, r := range m.recs {
		if f, ok := r.(interface {
			ForceResync(ctx context.Context, env *Env) (string, int, error)
		}); ok && r.Kind() == "ruleset" {
			return f.ForceResync(ctx, m.env)
		}
	}
	return "", 0, errors.New("no_ruleset_reconciler")
}

func (m *Manager) keyringPath() string {
	return filepath.Join(m.env.StateDir, KeyringFileName)
}

func (m *Manager) fleetURL() string {
	if m.env.HTTP == nil || m.env.HTTP.BaseURL == nil {
		return ""
	}
	return m.env.HTTP.BaseURL()
}

func (m *Manager) ensureTrust(ctx context.Context, orgID string, allowFetch bool) {
	if m.env.Trust != nil && len(m.env.Trust.Kids()) > 0 && m.trustOrg == orgID {
		return
	}
	var fetch func() ([]fleetsig.Key, error)
	if allowFetch {
		fetch = func() ([]fleetsig.Key, error) { return m.fetchSigningKeys(ctx, "active", "next") }
	}
	ts, src, err := fleetsig.LoadTrustSetFor(m.keyringPath(), m.fleetURL(), orgID, fetch)
	m.trustOrg = orgID
	m.trustSrc = src
	m.trustMismatch = errors.Is(err, fleetsig.ErrKeyringMismatch)
	m.env.Trust = ts
	if err != nil {
		if msg := err.Error(); msg != m.trustLogged {
			m.trustLogged = msg
			m.env.logf("manage: no trust anchor: %v", err)
		}
		return
	}
	m.trustLogged = ""
	if src != fleetsig.SourceNone {
		m.env.logf("manage: trust anchor ready (source=%s, keys=%d)", src, len(ts.Kids()))
	}
}

func (m *Manager) fetchSigningKeys(ctx context.Context, statuses ...string) ([]fleetsig.Key, error) {
	if m.env.HTTP == nil {
		return nil, errors.New("no client")
	}
	status, body, _, err := m.env.HTTP.GetJSON(ctx, "/api/v1/agents/signing-keys", "")
	if err != nil {
		return nil, err
	}
	if status != 200 {
		return nil, fmt.Errorf("signing key list answered HTTP %d", status)
	}
	var doc struct {
		Keys []struct {
			Kid     string `json:"kid"`
			Alg     string `json:"alg"`
			SPKIHex string `json:"spki_hex"`
			Status  string `json:"status"`
		} `json:"keys"`
	}
	if err := json.Unmarshal(body, &doc); err != nil {
		return nil, errors.New("signing key list is not valid JSON")
	}
	var keys []fleetsig.Key
	for _, k := range doc.Keys {
		if k.Alg != "ed25519" {
			continue
		}
		for _, s := range statuses {
			if k.Status == s {
				keys = append(keys, fleetsig.Key{Kid: k.Kid, SPKIHex: k.SPKIHex})
				break
			}
		}
	}
	return keys, nil
}

func (m *Manager) observeServerKeys(ctx context.Context) {
	if m.env.Trust == nil || len(m.env.Trust.Kids()) == 0 {
		return
	}
	if !m.keysCheckedAt.IsZero() && time.Since(m.keysCheckedAt) < keyCheckEvery {
		return
	}
	m.keysCheckedAt = time.Now()
	keys, err := m.fetchSigningKeys(ctx, "active")
	if err != nil {
		return
	}
	if m.env.Trust.ObserveServerKeys(keys) {
		m.env.logf("manage: the server signing key differs from the pinned trust set. Fleet changes stay refused until an operator resets the pin")
	}
}

func (m *Manager) trustBlock() map[string]any {
	kids := []string{}
	src := fleetsig.SourceNone
	state := fleetsig.StateNoTrustAnchor
	if t := m.env.Trust; t != nil && len(t.Kids()) > 0 {
		kids = t.Kids()
		src = t.Source()
		state = t.State()
	} else if m.trustMismatch {
		state = fleetsig.StateKeyringMismatch
	}
	return map[string]any{"source": string(src), "state": state, "kids": kids}
}

func (m *Manager) Snapshot(agentID, orgID string) json.RawMessage {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.env.setIdentity(agentID, orgID)
	if orgID != "" {
		m.ensureTrust(context.Background(), orgID, false)
	}
	caps := make([]string, 0, len(m.recs))
	for _, r := range m.recs {
		caps = append(caps, capabilityOf(r.Kind()))
	}
	block := map[string]any{
		"protocol":     ProtocolVersion,
		"capabilities": caps,
		"trust":        m.trustBlock(),
	}
	for _, r := range m.recs {
		var rep json.RawMessage
		m.safely(r.Kind()+" report", func() { rep = r.Report() })
		if len(rep) > 0 && string(rep) != "null" {
			block[r.Kind()] = rep
		}
	}
	raw, err := json.Marshal(block)
	if err != nil {
		m.env.logf("manage: cannot encode the request block: %v", err)
		return nil
	}
	return raw
}

func (m *Manager) Reconcile(ctx context.Context, agentID, orgID string, manage json.RawMessage) time.Duration {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.env.setIdentity(agentID, orgID)
	var doc map[string]json.RawMessage
	if err := json.Unmarshal(manage, &doc); err != nil || doc == nil {
		m.env.logf("manage: the response block is not a JSON object, ignored")
		return 0
	}
	if orgID == "" || agentID == "" {
		m.env.logf("manage: the agent identity is unknown, response block ignored")
		return 0
	}
	m.ensureTrust(ctx, orgID, true)
	m.observeServerKeys(ctx)

	ran := false
	for _, r := range m.recs {
		raw, present := doc[r.Kind()]
		if !present {
			continue
		}
		ran = true
		kind := r.Kind()
		rctx, cancel := context.WithTimeout(ctx, reconcileTimeout)
		m.safely(kind+" reconcile", func() {
			if err := r.Reconcile(rctx, m.env, raw); err != nil {
				m.env.logf("manage: %s: %v", kind, err)
			}
		})
		cancel()
	}
	if ran {
		m.saveState()
	}
	return parsePoll(doc["poll_after_s"])
}

func (m *Manager) ProbePublisher(ctx context.Context, agentID, orgID string) {
	if m == nil {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if orgID == "" || agentID == "" {
		return
	}
	m.env.setIdentity(agentID, orgID)
	for _, r := range m.recs {
		if pr, ok := r.(*policyReconciler); ok {
			m.safely("publisher signal", func() { pr.ProbePublisher(ctx, m.env) })
		}
	}
}

func (m *Manager) saveState() {
	st := State{Version: stateVersion, Reports: map[string]json.RawMessage{}}
	for _, r := range m.recs {
		var rep json.RawMessage
		m.safely(r.Kind()+" report", func() { rep = r.Report() })
		if len(rep) > 0 && string(rep) != "null" {
			st.Reports[r.Kind()] = rep
		}
	}
	cmp, err := json.Marshal(st.Reports)
	if err == nil && string(cmp) == string(m.lastSavedState) {
		return
	}
	st.SavedAt = time.Now().UnixMilli()
	if err := SaveState(m.env.StateDir, st); err != nil {
		m.env.logf("manage: cannot save the state file: %v", err)
		return
	}
	m.lastSavedState = cmp
}

func parsePoll(raw json.RawMessage) time.Duration {
	if len(raw) == 0 {
		return 0
	}
	var secs float64
	if json.Unmarshal(raw, &secs) != nil || secs <= 0 {
		return 0
	}
	d := time.Duration(secs * float64(time.Second))
	if d < MinPoll {
		d = MinPoll
	}
	if d > MaxPoll {
		d = MaxPoll
	}
	return d
}
