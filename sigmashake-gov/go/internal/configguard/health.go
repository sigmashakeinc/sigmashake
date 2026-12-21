package configguard

import (
	"context"
	"sync"
	"time"
)

type HealthStatus string

const (
	StatusProtected HealthStatus = "protected"
	StatusAttention HealthStatus = "attention"
	StatusTamper    HealthStatus = "tamper"
	StatusStale     HealthStatus = "stale"
	StatusDisabled  HealthStatus = "disabled"
)

type Health struct {
	Enabled            bool         `json:"enabled"`
	ProtectedFileCount int          `json:"protectedFileCount"`
	LastScanAt         int64        `json:"lastScanAt"`
	Status             HealthStatus `json:"status"`
	DriftOpenCount     int          `json:"driftOpenCount"`
	DriftCriticalOpen  int          `json:"driftCriticalOpen"`
	DriftLast24h       int          `json:"driftLast24h"`
	LastEventAt        int64        `json:"lastEventAt"`
}

var staleAfter = 30 * time.Second

var healthCacheTTL = 2 * time.Second

var healthNow = time.Now

type healthCache struct {
	mu    sync.Mutex
	gen   uint64
	valid bool
	at    time.Time
	val   healthCounts
}

func (c *healthCache) invalidate() {
	if c == nil {
		return
	}
	c.mu.Lock()
	c.gen++
	c.valid = false
	c.mu.Unlock()
}

func (c *healthCache) get(load func() healthCounts) healthCounts {
	c.mu.Lock()
	if c.valid && healthNow().Sub(c.at) < healthCacheTTL {
		v := c.val
		c.mu.Unlock()
		return v
	}
	gen := c.gen
	c.mu.Unlock()

	v := load()

	c.mu.Lock()
	if c.gen == gen {
		c.val, c.at, c.valid = v, healthNow(), true
	}
	c.mu.Unlock()
	return v
}

func (s *store) cachedHealthCounts(ctx context.Context) healthCounts {
	if s == nil {
		return healthCounts{}
	}
	return s.hc.get(func() healthCounts { return s.HealthCounts(ctx) })
}

func DisabledHealth() Health {
	return Health{Enabled: false, Status: StatusDisabled}
}

func (w *Watcher) Health() Health {
	if w == nil {
		return DisabledHealth()
	}

	w.mu.Lock()
	tracked := len(w.baselines)
	w.mu.Unlock()

	baselined := w.baselined.Load() && tracked > 0
	toggledOn := w.enabled.Load()
	enabled := w.started.Load() && baselined && toggledOn
	lastScan := w.lastScanMs.Load()

	hc := w.store.cachedHealthCounts(context.Background())

	h := Health{
		Enabled:            enabled,
		ProtectedFileCount: tracked,
		LastScanAt:         lastScan,
		DriftOpenCount:     hc.driftOpen,
		DriftCriticalOpen:  hc.driftCriticalOpen,
		DriftLast24h:       hc.driftLast24h,
		LastEventAt:        hc.lastEventMs,
	}

	h.Status = healthStatusFor(toggledOn, baselined, enabled, hc, lastScan)

	return h
}

func (w *Watcher) HealthMap() map[string]any {
	h := w.Health()
	return map[string]any{
		"protectionEnabled":  h.Enabled,
		"protectedFileCount": h.ProtectedFileCount,
		"lastScanAt":         h.LastScanAt,
		"status":             string(h.Status),
		"driftOpenCount":     h.DriftOpenCount,
		"driftCriticalOpen":  h.DriftCriticalOpen,
		"lastEventAt":        h.LastEventAt,
		"threatsDetected": map[string]any{
			"open":     h.DriftOpenCount,
			"critical": h.DriftCriticalOpen,
			"last24h":  h.DriftLast24h,
		},
		"supported": true,
	}
}

func healthStatusFor(toggledOn, baselined, enabled bool, hc healthCounts, lastScan int64) HealthStatus {
	switch {
	case !toggledOn:
		return StatusDisabled
	case baselined && hc.driftCriticalOpen > 0:
		return StatusTamper
	case baselined && hc.driftOpen > 0:
		return StatusAttention
	case !enabled:
		return StatusDisabled
	case lastScan == 0 || time.Since(time.UnixMilli(lastScan)) > staleAfter:
		return StatusStale
	}
	return StatusProtected
}
