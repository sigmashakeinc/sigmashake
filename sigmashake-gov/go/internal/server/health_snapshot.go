package server

import (
	"context"
	"sync"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/configguard"
	"github.com/sigmashakeinc/ssg-go/internal/resourceguard"
)

var (
	healthSnapshotTTL = 2 * time.Second
	healthColdWait    = 40 * time.Millisecond
	healthDBTimeout   = 3 * time.Second
)

type healthProbe[T any] struct {
	mu       sync.Mutex
	val      T
	at       time.Time
	inflight bool
	ready    chan struct{}
	waited   bool
}

func newHealthProbe[T any]() *healthProbe[T] {
	return &healthProbe[T]{ready: make(chan struct{})}
}

func (p *healthProbe[T]) kick(fn func() T) {
	p.mu.Lock()
	stale := p.at.IsZero() || time.Since(p.at) >= healthSnapshotTTL
	start := stale && !p.inflight
	if start {
		p.inflight = true
	}
	p.mu.Unlock()
	if start {
		go p.fill(fn)
	}
}

func (p *healthProbe[T]) fill(fn func() T) {
	var v T
	ok := false
	defer func() {
		_ = recover()
		p.mu.Lock()
		if ok {
			p.val = v
			first := p.at.IsZero()
			p.at = time.Now()
			if first {
				close(p.ready)
			}
		}
		p.inflight = false
		p.mu.Unlock()
	}()
	v = fn()
	ok = true
}

func (p *healthProbe[T]) read(fn func() T, deadline time.Time) (T, time.Time) {
	p.kick(fn)
	p.mu.Lock()
	v, at := p.val, p.at
	p.mu.Unlock()
	if !at.IsZero() {
		return v, at
	}
	p.mu.Lock()
	wait := !p.waited
	p.waited = true
	p.mu.Unlock()
	if d := time.Until(deadline); wait && d > 0 {
		t := time.NewTimer(d)
		defer t.Stop()
		select {
		case <-p.ready:
		case <-t.C:
		}
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.val, p.at
}

type healthDBFacts struct {
	healthy bool
	rules   int
}

type healthSnapshot struct {
	once sync.Once
	db   *healthProbe[healthDBFacts]
	cg   *healthProbe[map[string]any]
	mg   *healthProbe[map[string]any]
	rg   *healthProbe[map[string]any]
}

type healthView struct {
	configGuard   map[string]any
	memoryGuard   map[string]any
	resourceGuard map[string]any
	rules         int
	ageMs         int64
	healthy       bool
	cold          bool
}

func (s *healthSnapshot) init() {
	s.once.Do(func() {
		s.db = newHealthProbe[healthDBFacts]()
		s.cg = newHealthProbe[map[string]any]()
		s.mg = newHealthProbe[map[string]any]()
		s.rg = newHealthProbe[map[string]any]()
	})
}

func healthReadRules(r *Router) healthDBFacts {
	if r.db == nil {
		return healthDBFacts{}
	}
	sqlDB := r.db.SQLDB()
	if sqlDB == nil {
		return healthDBFacts{}
	}
	ctx, cancel := context.WithTimeout(context.Background(), healthDBTimeout)
	defer cancel()
	var cnt int
	if err := sqlDB.QueryRowContext(ctx,
		"SELECT COUNT(*) FROM rules WHERE enabled = 1").Scan(&cnt); err != nil {
		return healthDBFacts{}
	}
	return healthDBFacts{healthy: true, rules: cnt}
}

func healthRGFallback() map[string]any {
	enabled := resourceguard.Defaults().Enabled
	mech := "armed"
	if !enabled {
		mech = "disabled"
	}
	return map[string]any{"enabled": enabled, "hot": false, "mechanism": mech, "degraded": true}
}

func (s *healthSnapshot) prime(r *Router) {
	s.init()
	s.db.kick(func() healthDBFacts { return healthReadRules(r) })
	s.cg.kick(func() map[string]any { return r.configGuard.HealthMap() })
	s.mg.kick(func() map[string]any { return r.memoryGuard.HealthMap() })
	s.rg.kick(resourceGuardHealthMap)
}

func (s *healthSnapshot) read(r *Router) healthView {
	s.init()
	deadline := time.Now().Add(healthColdWait)
	var v healthView
	var oldest time.Time
	note := func(at time.Time) {
		if at.IsZero() {
			v.cold = true
			return
		}
		if oldest.IsZero() || at.Before(oldest) {
			oldest = at
		}
	}

	dbf, at := s.db.read(func() healthDBFacts { return healthReadRules(r) }, deadline)
	note(at)
	v.healthy, v.rules = dbf.healthy, dbf.rules

	cg, at := s.cg.read(func() map[string]any { return r.configGuard.HealthMap() }, deadline)
	note(at)
	if at.IsZero() {
		cg = (*configguard.Watcher)(nil).HealthMap()
	}
	v.configGuard = cg

	mg, at := s.mg.read(func() map[string]any { return r.memoryGuard.HealthMap() }, deadline)
	note(at)
	if at.IsZero() {
		mg = (*configguard.Watcher)(nil).HealthMap()
	}
	v.memoryGuard = mg

	rg, at := s.rg.read(resourceGuardHealthMap, deadline)
	note(at)
	if at.IsZero() {
		rg = healthRGFallback()
	}
	v.resourceGuard = rg

	if !oldest.IsZero() {
		if age := time.Since(oldest); age > healthSnapshotTTL {
			v.ageMs = age.Milliseconds()
		}
	}
	return v
}
