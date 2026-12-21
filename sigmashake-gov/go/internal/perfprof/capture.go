package perfprof

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"runtime/pprof"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	MinSeconds     = 1
	MaxSeconds     = 30
	DefaultSeconds = 10
	MinTop         = 1
	MaxTop         = 50
	DefaultTop     = 10
	SpanCap        = 20000
	ClientGrace    = 2 * time.Second
	knownCaptures  = 32
)

var (
	ErrBusy     = errors.New("perfprof: a capture is already running")
	ErrUnknown  = errors.New("perfprof: unknown capture")
	ErrClosed   = errors.New("perfprof: capture is closed")
	ErrTooMany  = errors.New("perfprof: too many client posts")
	ErrCanceled = errors.New("perfprof: capture canceled")
)

type Span struct {
	Route   string
	StartUs int64
	Dur     time.Duration
	Status  int
	Bytes   int64
}

type capture struct {
	id      string
	started time.Time
	seconds int
	cancel  context.CancelFunc

	mu       sync.Mutex
	sealed   bool
	closed   bool
	spans    []Span
	dropped  int
	clients  []ClientTracks
	posts    int
	postedCh chan struct{}
}

func (c *capture) addSpan(sp Span) {
	c.mu.Lock()
	if !c.sealed {
		if len(c.spans) < SpanCap {
			c.spans = append(c.spans, sp)
		} else {
			c.dropped++
		}
	}
	c.mu.Unlock()
}

type Manager struct {
	Counters *Counters
	Store    *Store
	Notify   func(id string, untilMs int64)
	Expected func() int

	startCPU func(io.Writer) error
	stopCPU  func()
	now      func() time.Time
	grace    time.Duration
	timer    func(d time.Duration) (<-chan time.Time, func())

	mu     sync.Mutex
	active *capture
	known  map[string]*capture
	order  []string

	live atomic.Pointer[capture]

	base   context.Context
	cancel context.CancelFunc
}

func NewManager(store *Store) *Manager {
	base, cancel := context.WithCancel(context.Background())
	return &Manager{
		Counters: NewCounters(),
		Store:    store,
		startCPU: pprof.StartCPUProfile,
		stopCPU:  pprof.StopCPUProfile,
		now:      time.Now,
		grace:    ClientGrace,
		timer:    realTimer,
		known:    map[string]*capture{},
		base:     base,
		cancel:   cancel,
	}
}

func realTimer(d time.Duration) (<-chan time.Time, func()) {
	t := time.NewTimer(d)
	return t.C, func() { t.Stop() }
}

func (m *Manager) Close() {
	if m == nil {
		return
	}
	m.cancel()
}

func (m *Manager) CancelActive() {
	if m == nil {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.active != nil && m.active.cancel != nil {
		m.active.cancel()
	}
}

func (m *Manager) Record(route string, start time.Time, d time.Duration, status int, bytes int64) {
	m.record(route, noCaller, start, d, status, bytes)
}

func (m *Manager) RecordCaller(route, ua string, start time.Time, d time.Duration, status int, bytes int64) {
	m.record(route, CallerClass(ua), start, d, status, bytes)
}

func (m *Manager) record(route string, class int, start time.Time, d time.Duration, status int, bytes int64) {
	if isDebugRoute(route) {
		return
	}
	m.Counters.RecordCaller(route, class, d, bytes)
	cp := m.live.Load()
	if cp == nil {
		return
	}
	cp.addSpan(Span{Route: route, StartUs: start.UnixMicro(), Dur: d, Status: status, Bytes: bytes})
}

func isDebugRoute(route string) bool {
	if i := strings.IndexByte(route, ' '); i >= 0 {
		route = route[i+1:]
	}
	return strings.HasPrefix(route, "/api/debug/")
}

func newID(now time.Time) string {
	var r [3]byte
	if _, err := rand.Read(r[:]); err != nil {
		n := now.UnixNano()
		r = [3]byte{byte(n), byte(n >> 8), byte(n >> 16)}
	}
	return "p-" + now.UTC().Format("20060102T150405") + "-" + hex.EncodeToString(r[:])
}

func (m *Manager) Run(ctx context.Context, seconds, top int) (*Summary, error) {
	if err := checkWindow(seconds, top); err != nil {
		return nil, err
	}
	cctx, cancel := context.WithCancel(ctx)
	defer cancel()
	cp, err := m.begin(cancel, seconds)
	if err != nil {
		return nil, err
	}
	defer m.release(cp)

	var cpuBuf bytes.Buffer
	stop, cpuErr := m.beginCPU(&cpuBuf)
	defer stop()
	m.live.Store(cp)
	defer m.live.CompareAndSwap(cp, nil)
	m.notifyStart(cp.id, cp.started, seconds)
	err = m.wait(cctx, time.Duration(seconds)*time.Second)
	m.live.Store(nil)
	cp.seal()
	stop()
	if err != nil {
		return nil, err
	}
	if err := m.waitClients(cctx, cp); err != nil {
		return nil, err
	}
	spans, clients, dropped := cp.drain()
	return m.finish(cp, top, spans, clients, dropped, cpuBuf.Bytes(), cpuErr)
}

func checkWindow(seconds, top int) error {
	if seconds < MinSeconds || seconds > MaxSeconds || top < MinTop || top > MaxTop {
		return fmt.Errorf("%w: seconds must be %d..%d and top %d..%d", ErrInvalid,
			MinSeconds, MaxSeconds, MinTop, MaxTop)
	}
	return nil
}

func (m *Manager) begin(cancel context.CancelFunc, seconds int) (*capture, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.base.Err() != nil {
		return nil, ErrCanceled
	}
	if m.active != nil {
		return nil, ErrBusy
	}
	if err := m.Store.Preflight(); err != nil {
		return nil, err
	}
	started := m.now()
	cp := &capture{
		id:       newID(started),
		started:  started,
		seconds:  seconds,
		cancel:   cancel,
		postedCh: make(chan struct{}, 1),
	}
	m.active = cp
	m.known[cp.id] = cp
	m.order = append(m.order, cp.id)
	for len(m.order) > knownCaptures {
		delete(m.known, m.order[0])
		m.order = m.order[1:]
	}
	return cp, nil
}

func (m *Manager) release(cp *capture) {
	cp.mu.Lock()
	cp.closed = true
	cp.mu.Unlock()
	m.mu.Lock()
	m.active = nil
	m.mu.Unlock()
}

func (m *Manager) beginCPU(w io.Writer) (func(), error) {
	if err := m.startCPU(w); err != nil {
		return func() {}, err
	}
	var once sync.Once
	return func() { once.Do(m.stopCPU) }, nil
}

func (m *Manager) notifyStart(id string, started time.Time, seconds int) {
	if m.Notify != nil {
		m.Notify(id, started.Add(time.Duration(seconds)*time.Second).UnixMilli())
	}
}

func (c *capture) seal() {
	c.mu.Lock()
	c.sealed = true
	c.mu.Unlock()
}

func (c *capture) drain() ([]Span, []ClientTracks, int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.closed = true
	spans := append([]Span(nil), c.spans...)
	clients := append([]ClientTracks(nil), c.clients...)
	c.spans, c.clients = nil, nil
	return spans, clients, c.dropped
}

func (m *Manager) wait(ctx context.Context, d time.Duration) error {
	fired, stop := m.timer(d)
	defer stop()
	select {
	case <-fired:
		return nil
	case <-ctx.Done():
		return ErrCanceled
	case <-m.base.Done():
		return ErrCanceled
	}
}

func (m *Manager) waitClients(ctx context.Context, cp *capture) error {
	if m.Expected != nil && m.Expected() <= 0 {
		return nil
	}
	fired, stop := m.timer(m.grace)
	defer stop()
	for {
		cp.mu.Lock()
		posts := cp.posts
		cp.mu.Unlock()
		if m.Expected != nil && posts >= m.Expected() {
			return nil
		}
		select {
		case <-fired:
			return nil
		case <-cp.postedCh:
		case <-ctx.Done():
			return ErrCanceled
		case <-m.base.Done():
			return ErrCanceled
		}
	}
}

func (m *Manager) finish(cp *capture, top int, spans []Span, clients []ClientTracks, dropped int,
	cpuRaw []byte, cpuErr error) (*Summary, error) {
	var truncated []string
	if dropped > 0 {
		truncated = append(truncated, fmt.Sprintf("request spans capped at %d: %d more not recorded", SpanCap, dropped))
	}
	var cpu *cpuAnalysis
	switch {
	case cpuErr != nil:
		truncated = append(truncated, "go cpu profile not available: "+cpuErr.Error())
	default:
		prof, err := decodeProfile(cpuRaw)
		if err != nil {
			truncated = append(truncated, "go cpu profile decode failed: "+err.Error())
		} else {
			cpu = analyzeCPU(prof)
		}
	}

	trace, traceTrunc, err := buildTrace(traceInput{
		ID: cp.id, Start: cp.started, Spans: spans, Clients: clients, CPU: cpu,
		Window: time.Duration(cp.seconds) * time.Second,
	})
	if err != nil {
		return nil, err
	}
	truncated = append(truncated, traceTrunc...)

	sum := buildSummary(summaryInput{
		ID:        cp.id,
		Started:   cp.started,
		Seconds:   cp.seconds,
		Top:       top,
		TracePath: m.Store.TracePath(cp.id),
		Spans:     spans,
		Clients:   clients,
		CPU:       cpu,
		Truncated: truncated,
	})
	body, err := fitSummary(sum, top)
	if err != nil {
		return nil, err
	}
	if err := m.Store.Save(cp.id, trace, body); err != nil {
		return nil, err
	}
	return sum, nil
}

func (m *Manager) AddClient(id string, ct ClientTracks) error {
	m.mu.Lock()
	cp := m.known[id]
	m.mu.Unlock()
	if cp == nil {
		if m.Store.Has(id) {
			return ErrClosed
		}
		return ErrUnknown
	}
	clean, err := ct.sanitize()
	cp.mu.Lock()
	defer cp.mu.Unlock()
	if cp.closed {
		return ErrClosed
	}
	if cp.posts >= MaxClientPosts {
		return ErrTooMany
	}
	if err != nil {
		return err
	}
	cp.posts++
	replaced := false
	for i := range cp.clients {
		if cp.clients[i].Client == clean.Client {
			cp.clients[i] = clean
			replaced = true
			break
		}
	}
	if !replaced {
		cp.clients = append(cp.clients, clean)
	}
	select {
	case cp.postedCh <- struct{}{}:
	default:
	}
	return nil
}
