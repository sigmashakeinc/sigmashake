package server

import (
	"math"
	"net/http"
	"sync"
	"time"
)

const (
	devSpeedTTL     = 60 * time.Second
	devSpeedTimeout = 3 * time.Second
	devSpeedTrendN  = 24
	devSpeedBackoff = 5 * time.Second
)

var devSpeedGateOrder = []string{"build", "test", "push", "light"}

type devSpeedPctWire struct {
	P50 *float64 `json:"p50"`
	P95 *float64 `json:"p95"`
}

type devSpeedGateWire struct {
	Admissions *float64         `json:"admissions"`
	Wait       *devSpeedPctWire `json:"wait"`
	Hold       *devSpeedPctWire `json:"hold"`
	Timeouts   *float64         `json:"timeouts"`
	Failures   *float64         `json:"failures"`
}

type devSpeedWindowWire struct {
	Seconds *float64 `json:"seconds"`
}

type devSpeedWire struct {
	Latest *struct {
		TS         string              `json:"ts"`
		Window     *devSpeedWindowWire `json:"window"`
		Wait       *devSpeedPctWire    `json:"wait"`
		Hold       *devSpeedPctWire    `json:"hold"`
		Throughput *struct {
			PerHour *float64            `json:"perHour"`
			PerGate map[string]*float64 `json:"perGate"`
		} `json:"throughput"`
		Gates map[string]*devSpeedGateWire `json:"gates"`
	} `json:"latest"`
	Trend []devSpeedTrendWire `json:"trend"`
}

type devSpeedTrendWire struct {
	TS                string   `json:"ts"`
	WaitP95           *float64 `json:"waitP95"`
	HoldP95           *float64 `json:"holdP95"`
	ThroughputPerHour *float64 `json:"throughputPerHour"`
}

type devSpeedAll struct {
	Jobs    int      `json:"jobs"`
	WaitP50 *int     `json:"waitP50Ms"`
	WaitP95 *int     `json:"waitP95Ms"`
	RunP50  *int     `json:"runP50Ms"`
	RunP95  *int     `json:"runP95Ms"`
	PerHour *float64 `json:"perHour"`
}

type devSpeedGate struct {
	Gate     string   `json:"gate"`
	Jobs     int      `json:"jobs"`
	WaitP50  *int     `json:"waitP50Ms"`
	WaitP95  *int     `json:"waitP95Ms"`
	RunP50   *int     `json:"runP50Ms"`
	RunP95   *int     `json:"runP95Ms"`
	Failures int      `json:"failures"`
	Timeouts int      `json:"timeouts"`
	FailRate *float64 `json:"failRate"`
	PerHour  *float64 `json:"perHour"`
}

type devSpeedPoint struct {
	TS      string   `json:"ts"`
	WaitP95 *int     `json:"waitP95Ms"`
	RunP95  *int     `json:"runP95Ms"`
	PerHour *float64 `json:"perHour"`
}

//goperf:ignore GP001 wire key order
type devSpeedResp struct {
	Available   bool            `json:"available"`
	Reason      string          `json:"reason"`
	Stale       bool            `json:"stale"`
	AgeSec      int             `json:"ageSec"`
	GeneratedAt string          `json:"generatedAt"`
	WindowSec   int             `json:"windowSec"`
	All         devSpeedAll     `json:"all"`
	Gates       []devSpeedGate  `json:"gates"`
	Trend       []devSpeedPoint `json:"trend"`
}

func devSpeedInt(v *float64) *int {
	if v == nil || math.IsNaN(*v) || math.IsInf(*v, 0) {
		return nil
	}
	n := int(math.Round(*v))
	return &n
}

func devSpeedCount(v *float64) int {
	if n := devSpeedInt(v); n != nil && *n > 0 {
		return *n
	}
	return 0
}

func devSpeedPcts(p *devSpeedPctWire) (p50, p95 *int) {
	if p == nil {
		return nil, nil
	}
	return devSpeedInt(p.P50), devSpeedInt(p.P95)
}

func devSpeedEmpty(reason string) devSpeedResp {
	return devSpeedResp{Reason: reason, Gates: []devSpeedGate{}, Trend: []devSpeedPoint{}}
}

func devSpeedFromWire(w devSpeedWire) (devSpeedResp, bool) {
	l := w.Latest
	if l == nil {
		return devSpeedEmpty("traffic returned no data"), false
	}
	out := devSpeedEmpty("")
	out.Available = true
	out.GeneratedAt = l.TS
	if l.Window != nil {
		out.WindowSec = devSpeedCount(l.Window.Seconds)
	}
	out.All.WaitP50, out.All.WaitP95 = devSpeedPcts(l.Wait)
	out.All.RunP50, out.All.RunP95 = devSpeedPcts(l.Hold)
	if l.Throughput != nil {
		out.All.PerHour = l.Throughput.PerHour
	}
	for _, name := range devSpeedGateOrder {
		g, ok := l.Gates[name]
		if !ok || g == nil {
			continue
		}
		var perGate map[string]*float64
		if l.Throughput != nil {
			perGate = l.Throughput.PerGate
		}
		row := devSpeedGateRow(name, g, perGate)
		out.All.Jobs += row.Jobs
		out.Gates = append(out.Gates, row)
	}
	out.Trend = devSpeedTrendPoints(w.Trend)
	return out, true
}

func devSpeedGateRow(name string, g *devSpeedGateWire, perGate map[string]*float64) devSpeedGate {
	row := devSpeedGate{
		Gate:     name,
		Jobs:     devSpeedCount(g.Admissions),
		Failures: devSpeedCount(g.Failures),
		Timeouts: devSpeedCount(g.Timeouts),
		PerHour:  perGate[name],
	}
	row.WaitP50, row.WaitP95 = devSpeedPcts(g.Wait)
	row.RunP50, row.RunP95 = devSpeedPcts(g.Hold)
	if row.Jobs > 0 {
		rate := float64(row.Failures) / float64(row.Jobs)
		row.FailRate = &rate
	}
	return row
}

func devSpeedTrendPoints(trend []devSpeedTrendWire) []devSpeedPoint {
	if len(trend) > devSpeedTrendN {
		trend = trend[len(trend)-devSpeedTrendN:]
	}
	out := make([]devSpeedPoint, 0, len(trend))
	for _, p := range trend {
		out = append(out, devSpeedPoint{
			TS:      p.TS,
			WaitP95: devSpeedInt(p.WaitP95),
			RunP95:  devSpeedInt(p.HoldP95),
			PerHour: p.ThroughputPerHour,
		})
	}
	return out
}

type devSpeedCache struct {
	mu         sync.Mutex
	last       *devSpeedResp
	fetchedAt  time.Time
	failedAt   time.Time
	failReason string
}

var devSpeedFetch = func(url string, out any) string {
	return hostStatusFetchWith(factoryHTTPClient, devSpeedTimeout, url, out)
}

var devSpeedCaches sync.Map

func (c *devSpeedCache) get() devSpeedResp {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.last != nil && time.Since(c.fetchedAt) < devSpeedTTL {
		return *c.last
	}
	if !c.failedAt.IsZero() && time.Since(c.failedAt) < devSpeedBackoff {
		return c.fallback()
	}
	var w devSpeedWire
	if code := devSpeedFetch(hostStatusTrafficBase()+"/api/bench", &w); code != "" {
		return c.fail("traffic unavailable")
	}
	resp, ok := devSpeedFromWire(w)
	if !ok {
		return c.fail(resp.Reason)
	}
	c.failedAt = time.Time{}
	c.last, c.fetchedAt = &resp, time.Now()
	return resp
}

func (c *devSpeedCache) fail(reason string) devSpeedResp {
	c.failedAt, c.failReason = time.Now(), reason
	return c.fallback()
}

func (c *devSpeedCache) fallback() devSpeedResp {
	if c.last != nil {
		s := *c.last
		s.Stale = true
		s.AgeSec = int(time.Since(c.fetchedAt) / time.Second)
		return s
	}
	return devSpeedEmpty(c.failReason)
}

func (r *Router) handleTerminalDevSpeed(w http.ResponseWriter, _ *http.Request) {
	v, _ := devSpeedCaches.LoadOrStore(r, &devSpeedCache{})
	writeJSON(w, http.StatusOK, v.(*devSpeedCache).get())
}

func (r *Router) registerTerminalDevSpeed() {
	r.mux.HandleFunc("GET /api/terminal/dev-speed", r.handleTerminalDevSpeed)
}
