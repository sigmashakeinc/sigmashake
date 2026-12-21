package daemon

import (
	"runtime"
	"slices"
	"sync"

	"github.com/sigmashakeinc/ssg-go/internal/mode"
	"github.com/sigmashakeinc/ssg-go/internal/wire"
)

var evalLatencyBucketBoundsMs = [12]float64{0.25, 0.5, 1, 2, 5, 10, 25, 50, 100, 250, 500, 1000}

const numLatencyBuckets = len(evalLatencyBucketBoundsMs) + 1

const maxTrackedRuleIDs = 256

const ruleOutcomeOverflowKey = "__other__"

type latencyDecisionAccum struct {
	count   uint64
	sumMs   float64
	buckets [numLatencyBuckets]uint64
}

type evalLatencyHistogram struct {
	mu   sync.Mutex
	data map[string]*latencyDecisionAccum
}

func (h *evalLatencyHistogram) observe(decision string, ms float64) {
	if ms < 0 {
		ms = 0
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.data == nil {
		h.data = make(map[string]*latencyDecisionAccum, 6)
	}
	a := h.data[decision]
	if a == nil {
		a = &latencyDecisionAccum{}
		h.data[decision] = a
	}
	a.count++
	a.sumMs += ms
	for i, bound := range evalLatencyBucketBoundsMs {
		if ms <= bound {
			a.buckets[i]++
			return
		}
	}
	a.buckets[numLatencyBuckets-1]++
}

type latencyDecisionSnapshot struct {
	Count   uint64
	SumMs   float64
	Buckets [numLatencyBuckets]uint64
}

func (h *evalLatencyHistogram) snapshot() map[string]latencyDecisionSnapshot {
	h.mu.Lock()
	defer h.mu.Unlock()
	out := make(map[string]latencyDecisionSnapshot, len(h.data))
	for decision, a := range h.data {
		out[decision] = latencyDecisionSnapshot{Count: a.count, SumMs: a.sumMs, Buckets: a.buckets}
	}
	return out
}

type ruleOutcomeCounter struct {
	mu        sync.Mutex
	counts    map[string]map[string]uint64
	realCount int
}

func (c *ruleOutcomeCounter) observe(ruleID, decision string) {
	if ruleID == "" || wire.IsBuiltinBlockID(ruleID) {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.counts == nil {
		c.counts = make(map[string]map[string]uint64)
	}
	key := ruleID
	if _, tracked := c.counts[key]; !tracked && key != ruleOutcomeOverflowKey && c.realCount >= maxTrackedRuleIDs {
		key = ruleOutcomeOverflowKey
	}
	m := c.counts[key]
	if m == nil {
		m = make(map[string]uint64, 6)
		c.counts[key] = m
		if key != ruleOutcomeOverflowKey {
			c.realCount++
		}
	}
	m[decision]++
}

func (c *ruleOutcomeCounter) snapshot() map[string]map[string]uint64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make(map[string]map[string]uint64, len(c.counts))
	for ruleID, decs := range c.counts {
		cp := make(map[string]uint64, len(decs))
		for decision, n := range decs {
			cp[decision] = n
		}
		out[ruleID] = cp
	}
	return out
}

func (d *Daemon) evalObservabilityJSON() map[string]any {
	latSnap := d.latencyHist.snapshot()
	byDecision := make(map[string]any, len(latSnap))
	for decision, s := range latSnap {
		counts := make([]int64, len(s.Buckets))
		for i, c := range s.Buckets {
			counts[i] = int64(c)
		}
		byDecision[decision] = map[string]any{
			"count":         int64(s.Count),
			"sum_ms":        s.SumMs,
			"bucket_counts": counts,
		}
	}

	ruleSnap := d.ruleOutcomes.snapshot()
	ruleOutcomes := make(map[string]any, len(ruleSnap))
	for ruleID, decs := range ruleSnap {
		byDec := make(map[string]int64, len(decs))
		for decision, n := range decs {
			byDec[decision] = int64(n)
		}
		ruleOutcomes[ruleID] = byDec
	}

	return map[string]any{
		"ok":                       true,
		"eval_latency_bounds_ms":   evalLatencyBucketBoundsMs[:],
		"eval_latency_by_decision": byDecision,
		"rule_outcomes":            ruleOutcomes,
	}
}

const latencyRingSize = 1024

type latencyRing struct {
	mu    sync.Mutex
	buf   [latencyRingSize]int64
	head  int
	count int
}

func (r *latencyRing) record(ns int64) {
	if ns < 0 {
		ns = 0
	}
	r.mu.Lock()
	r.buf[r.head] = ns
	r.head = (r.head + 1) % latencyRingSize
	if r.count < latencyRingSize {
		r.count++
	}
	r.mu.Unlock()
}

func (d *Daemon) recordEvalLatency(ns int64, govMode string) {
	d.evalLatency.record(ns)
	if d.eval != nil && govMode != mode.Off {
		d.nativeLatency.record(ns)
	}
}

type latencySummary struct {
	Samples int   `json:"samples"`
	P50Ns   int64 `json:"p50_ns"`
	P95Ns   int64 `json:"p95_ns"`
	P99Ns   int64 `json:"p99_ns"`
	MaxNs   int64 `json:"max_ns"`
}

func (r *latencyRing) summary() latencySummary {
	r.mu.Lock()
	n := r.count
	vals := make([]int64, n)
	copy(vals, r.buf[:n])
	r.mu.Unlock()
	if n == 0 {
		return latencySummary{}
	}
	slices.Sort(vals)
	rank := func(p int) int64 { return vals[(p*n+99)/100-1] }
	return latencySummary{Samples: n, P50Ns: rank(50), P95Ns: rank(95), P99Ns: rank(99), MaxNs: vals[n-1]}
}

func (d *Daemon) addSelfMetrics(snap map[string]any) {
	if ns, ok := processCPUTimeNs(); ok {
		snap["cpu_time_ns"] = ns
	}
	if rss, ok := processRSSBytes(); ok {
		snap["rss_bytes"] = rss
	}
	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)
	snap["heap_inuse_bytes"] = ms.HeapInuse
	snap["heap_sys_bytes"] = ms.HeapSys
	snap["num_gc"] = ms.NumGC
	snap["gc_pause_total_ns"] = ms.PauseTotalNs
	snap["gc_cpu_fraction"] = ms.GCCPUFraction
	snap["next_gc_bytes"] = ms.NextGC
	snap["latency"] = d.evalLatency.summary()
	snap["native_latency"] = d.nativeLatency.summary()
	snap["rules_loaded"] = d.rulesLoaded.Load()
	d.live.addTo(snap)
	d.addAuditMetrics(snap)
}

type auditCounterSource interface {
	AuditCounters() (dropped, persistFailed int64)
}

func (d *Daemon) addAuditMetrics(snap map[string]any) {
	src, ok := d.audit.(auditCounterSource)
	if !ok {
		return
	}
	dropped, failed := src.AuditCounters()
	snap["audit_dropped"] = dropped
	snap["audit_persist_failed"] = failed
}
