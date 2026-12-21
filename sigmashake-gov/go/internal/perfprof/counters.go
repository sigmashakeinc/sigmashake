package perfprof

import (
	"math"
	"sort"
	"sync"
	"sync/atomic"
	"time"
)

const maxRoutes = 1024

const otherRoute = "(other)"

var latencyBounds = [...]time.Duration{
	250 * time.Microsecond,
	500 * time.Microsecond,
	time.Millisecond,
	2 * time.Millisecond,
	5 * time.Millisecond,
	10 * time.Millisecond,
	20 * time.Millisecond,
	50 * time.Millisecond,
	100 * time.Millisecond,
	200 * time.Millisecond,
	500 * time.Millisecond,
	time.Second,
	2 * time.Second,
	5 * time.Second,
}

const bucketCount = len(latencyBounds) + 1

type routeStat struct {
	count   atomic.Uint64
	totalNs atomic.Int64
	maxNs   atomic.Int64
	bytes   atomic.Int64
	buckets [bucketCount]atomic.Uint64
	callers [callerCount]atomic.Uint64
}

type RouteStat struct {
	Route    string            `json:"route"`
	Count    uint64            `json:"count"`
	TotalMs  float64           `json:"total_ms"`
	MaxMs    float64           `json:"max_ms"`
	P95Ms    float64           `json:"p95_ms"`
	Bytes    int64             `json:"bytes"`
	ByCaller map[string]uint64 `json:"by_caller,omitempty"`
}

type RoutesReport struct {
	SinceMs int64       `json:"since_ms"`
	Routes  []RouteStat `json:"routes"`
}

type Counters struct {
	routes  atomic.Pointer[map[string]*routeStat]
	mu      sync.Mutex
	sinceMs int64
}

func NewCounters() *Counters {
	c := &Counters{sinceMs: time.Now().UnixMilli()}
	empty := map[string]*routeStat{}
	c.routes.Store(&empty)
	return c
}

func (c *Counters) SinceMs() int64 { return c.sinceMs }

func bucketIndex(d time.Duration) int {
	for i, b := range latencyBounds {
		if d <= b {
			return i
		}
	}
	return len(latencyBounds)
}

func (c *Counters) Record(route string, d time.Duration, bytes int64) {
	c.RecordCaller(route, noCaller, d, bytes)
}

func (c *Counters) RecordCaller(route string, class int, d time.Duration, bytes int64) {
	if d < 0 {
		d = 0
	}
	st := c.lookup(route)
	st.count.Add(1)
	if class >= 0 && class < callerCount {
		st.callers[class].Add(1)
	}
	st.totalNs.Add(int64(d))
	if bytes > 0 {
		st.bytes.Add(bytes)
	}
	for {
		cur := st.maxNs.Load()
		if int64(d) <= cur || st.maxNs.CompareAndSwap(cur, int64(d)) {
			break
		}
	}
	st.buckets[bucketIndex(d)].Add(1)
}

func (c *Counters) lookup(route string) *routeStat {
	if m := c.routes.Load(); m != nil {
		if st, ok := (*m)[route]; ok {
			return st
		}
	}
	return c.insert(route)
}

func (c *Counters) insert(route string) *routeStat {
	c.mu.Lock()
	defer c.mu.Unlock()
	old := *c.routes.Load()
	if st, ok := old[route]; ok {
		return st
	}
	if len(old) >= maxRoutes {
		route = otherRoute
		if st, ok := old[route]; ok {
			return st
		}
	}
	next := make(map[string]*routeStat, len(old)+1)
	for k, v := range old {
		next[k] = v
	}
	st := &routeStat{}
	next[route] = st
	c.routes.Store(&next)
	return st
}

func (c *Counters) Snapshot() []RouteStat {
	m := *c.routes.Load()
	out := make([]RouteStat, 0, len(m))
	for route, st := range m {
		var counts [bucketCount]uint64
		var n uint64
		for i := range counts {
			counts[i] = st.buckets[i].Load()
			n += counts[i]
		}
		if n == 0 {
			continue
		}
		maxNs := st.maxNs.Load()
		out = append(out, RouteStat{
			Route:    route,
			Count:    n,
			TotalMs:  roundMs(time.Duration(st.totalNs.Load())),
			MaxMs:    roundMs(time.Duration(maxNs)),
			P95Ms:    roundMs(bucketP95(counts[:], n, time.Duration(maxNs))),
			Bytes:    st.bytes.Load(),
			ByCaller: st.byCaller(),
		})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].TotalMs != out[j].TotalMs {
			return out[i].TotalMs > out[j].TotalMs
		}
		return out[i].Route < out[j].Route
	})
	return out
}

func (st *routeStat) byCaller() map[string]uint64 {
	var out map[string]uint64
	for i := range st.callers {
		if n := st.callers[i].Load(); n > 0 {
			if out == nil {
				out = make(map[string]uint64, callerCount)
			}
			out[callerNames[i]] = n
		}
	}
	return out
}

func (c *Counters) Report() RoutesReport {
	return RoutesReport{SinceMs: c.sinceMs, Routes: c.Snapshot()}
}

func bucketP95(counts []uint64, n uint64, maxD time.Duration) time.Duration {
	target := uint64(math.Ceil(float64(n) * 0.95))
	var cum uint64
	for i, k := range counts {
		cum += k
		if cum < target {
			continue
		}
		if i >= len(latencyBounds) || latencyBounds[i] > maxD {
			return maxD
		}
		return latencyBounds[i]
	}
	return maxD
}

func roundMs(d time.Duration) float64 {
	return math.Round(float64(d)/float64(time.Millisecond)*100) / 100
}
