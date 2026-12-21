package server

import (
	"context"
	"math"
	"sync"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/config"
)

const metricsHistorySize = 60

const runtimeTickHeartbeat = 10 * time.Second

const metricsUnclearHold = 15 * time.Second

type DaemonMetricsSnapshot struct { //goperf:ignore GP001 wire key order
	UptimeMs         int64 `json:"uptime_ms"`
	StartedAt        int64 `json:"started_at"`
	LastEvalAt       int64 `json:"last_eval_at"`
	LastRuleReloadAt int64 `json:"last_rule_reload_at"`

	EvalsTotal int64                  `json:"evals_total"`
	Decisions  DaemonMetricsDecisions `json:"decisions"`

	LoopGuardBlocks  int64 `json:"loop_guard_blocks"`
	RateLimitTrips   int64 `json:"rate_limit_trips"`
	RuleReloads      int64 `json:"rule_reloads"`
	ConnectionErrors int64 `json:"connection_errors"`
	BurstOverflows   int64 `json:"burst_overflows"`

	AuditDropped       *int64 `json:"audit_dropped"`
	AuditPersistFailed *int64 `json:"audit_persist_failed"`

	Engine       DaemonMetricsEngine       `json:"engine"`
	NativeEngine DaemonMetricsNativeEngine `json:"native_engine"`

	Latency       DaemonMetricsLatency `json:"latency"`
	NativeLatency DaemonMetricsLatency `json:"native_latency"`

	MemoryRSSMB float64 `json:"memory_rss_mb"`
	HeapUsedMB  float64 `json:"heap_used_mb"`
	HeapTotalMB float64 `json:"heap_total_mb"`
	CPUPct      float64 `json:"cpu_pct"`
	PID         int     `json:"pid"`
	SSGVersion  string  `json:"ssg_version"`

	Degraded bool `json:"degraded"`

	History DaemonMetricsHistory `json:"history"`

	cpuTimeNs  int64
	hasCPUTime bool
	daemonPID  int
}

type DaemonMetricsDecisions struct {
	Allow  int64 `json:"allow"`
	Block  int64 `json:"block"`
	Log    int64 `json:"log"`
	Ask    int64 `json:"ask"`
	Force  int64 `json:"force"`
	Shadow int64 `json:"shadow"`
}

type DaemonMetricsEngine struct {
	NativeEvals int64 `json:"native_evals"`
	TSEvals     int64 `json:"ts_evals"`
	NativePct   int   `json:"native_pct"`
}

type DaemonMetricsNativeEngine struct {
	LibLoaded    bool  `json:"lib_loaded"`
	RulesLoaded  int64 `json:"rules_loaded"`
	RulesSkipped int64 `json:"rules_skipped"`
	CoveragePct  int   `json:"coverage_pct"`
	LastLoadAt   int64 `json:"last_load_at"`
}

type DaemonMetricsLatency struct {
	Samples int64 `json:"samples"`
	P50Ns   int64 `json:"p50_ns"`
	P95Ns   int64 `json:"p95_ns"`
	P99Ns   int64 `json:"p99_ns"`
	MaxNs   int64 `json:"max_ns"`
}

type DaemonMetricsHistory struct {
	CPUPct      []float64 `json:"cpu_pct"`
	MemoryRSSMB []float64 `json:"memory_rss_mb"`
}

type metricsPoller struct {
	router   *Router
	stopCh   chan struct{}
	stopOnce sync.Once
	wg       sync.WaitGroup

	base        cpuBaseline
	cpuHist     []float64
	memHist     []float64
	cpuBreached bool
	memBreached bool
	now         func() time.Time
	lastTickAt  time.Time

	unclearSince time.Time
}

type cpuBaseline struct {
	valid    bool
	pid      int
	uptimeMs int64
	cpuNs    int64
}

func newMetricsPoller(r *Router) *metricsPoller {
	return &metricsPoller{router: r, stopCh: make(chan struct{})}
}

func (p *metricsPoller) Start() {
	p.wg.Add(1)
	go p.loop()
}

func (p *metricsPoller) Stop() {
	p.stopOnce.Do(func() { close(p.stopCh) })
	p.wg.Wait()
}

func (p *metricsPoller) loop() {
	defer p.wg.Done()
	p.tick()
	ticker := time.NewTicker(1 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-p.stopCh:
			return
		case <-ticker.C:
			p.tick()
		}
	}
}

func (p *metricsPoller) tick() {
	reply, state, _ := queryDaemonMetricsState()
	if reply == nil && state == config.SocketUnclear && p.holdUnclear() {
		return
	}
	if state != config.SocketUnclear {
		p.unclearSince = time.Time{}
	}
	p.apply(reply)
}

func (p *metricsPoller) holdUnclear() bool {
	now := time.Now()
	if p.now != nil {
		now = p.now()
	}
	if p.unclearSince.IsZero() {
		p.unclearSince = now
	}
	return now.Sub(p.unclearSince) < metricsUnclearHold
}

func (p *metricsPoller) apply(reply map[string]any) {
	r := p.router
	prev := r.store.DaemonMetrics()
	next := buildDaemonMetricsFromReply(r, reply)
	if next != nil {
		p.sample(next)
	}
	r.store.SetDaemonMetrics(next)

	wasUp := prev != nil
	isUp := next != nil
	stateChanged := wasUp != isUp
	totalChanged := isUp && wasUp && next.EvalsTotal != prev.EvalsTotal
	now := time.Now()
	if p.now != nil {
		now = p.now()
	}
	heartbeatDue := isUp && now.Sub(p.lastTickAt) >= runtimeTickHeartbeat
	if stateChanged || totalChanged || heartbeatDue {
		p.lastTickAt = now
		r.hub.Broadcast("runtime-tick", nil)
	}
	if isUp {
		p.checkLimits(next)
	}
}

func (p *metricsPoller) checkLimits(snap *DaemonMetricsSnapshot) {
	cpu, mem := statsLimitBreaches(statsLoadLimitsConfig(), snap)
	if cpu == p.cpuBreached && mem == p.memBreached {
		return
	}
	p.cpuBreached, p.memBreached = cpu, mem
	p.router.hub.Broadcast("limits-breach", struct{}{})
}

func (p *metricsPoller) sample(next *DaemonMetricsSnapshot) {
	if !next.hasCPUTime {
		return
	}
	cpu := 0.0
	b := p.base
	if b.valid && b.pid == next.daemonPID && next.UptimeMs > b.uptimeMs && next.cpuTimeNs >= b.cpuNs {
		wallNs := float64(next.UptimeMs-b.uptimeMs) * 1e6
		cpu = math.Round(float64(next.cpuTimeNs-b.cpuNs)/wallNs*1000) / 10
	}
	p.base = cpuBaseline{valid: true, pid: next.daemonPID, uptimeMs: next.UptimeMs, cpuNs: next.cpuTimeNs}
	next.CPUPct = cpu

	p.cpuHist = pushBounded(p.cpuHist, cpu)
	p.memHist = pushBounded(p.memHist, next.MemoryRSSMB)
	next.History = DaemonMetricsHistory{
		CPUPct:      append([]float64(nil), p.cpuHist...),
		MemoryRSSMB: append([]float64(nil), p.memHist...),
	}
}

func pushBounded(h []float64, v float64) []float64 {
	if len(h) >= metricsHistorySize {
		copy(h, h[len(h)-metricsHistorySize+1:])
		h = h[:metricsHistorySize-1]
	}
	return append(h, v)
}

func replyNum(m map[string]any, key string) (float64, bool) {
	v, ok := m[key].(float64)
	return v, ok
}

func replyInt(m map[string]any, key string) int64 {
	v, _ := replyNum(m, key)
	return int64(v)
}

func replyIntOpt(m map[string]any, key string) *int64 {
	v, ok := replyNum(m, key)
	if !ok {
		return nil
	}
	n := int64(v)
	return &n
}

func replyMB(m map[string]any, key string) float64 {
	v, _ := replyNum(m, key)
	return math.Round(v/1_048_576*100) / 100
}

func replyLatency(m map[string]any, key string) DaemonMetricsLatency {
	o, _ := m[key].(map[string]any)
	n := func(k string) int64 { v, _ := replyNum(o, k); return int64(v) }
	return DaemonMetricsLatency{Samples: n("samples"), P50Ns: n("p50_ns"), P95Ns: n("p95_ns"), P99Ns: n("p99_ns"), MaxNs: n("max_ns")}
}

func buildDaemonMetricsFromReply(r *Router, snap map[string]any) *DaemonMetricsSnapshot {
	if snap == nil {
		return nil
	}
	uptimeMsF, _ := snap["uptime_ms"].(float64)
	uptimeMs := int64(uptimeMsF)
	version, _ := snap["version"].(string)
	native, _ := snap["native"].(bool)
	degraded, _ := snap["degraded"].(bool)

	cpuTimeF, hasCPUTime := replyNum(snap, "cpu_time_ns")
	rulesLoadedF, _ := replyNum(snap, "rules_loaded")
	replyPIDF, _ := replyNum(snap, "pid")

	nowMs := time.Now().UnixMilli()
	startedAtMs := nowMs - uptimeMs
	sinceSec := startedAtMs / 1000

	decisions := statsDecisionZero()
	if r.db != nil && r.db.SQLDB() != nil {
		decisions = r.statsAuditStatsRecent(context.Background(), sinceSec)
	}
	var evalsTotal int64
	for _, v := range decisions {
		evalsTotal += v
	}

	pid := 0
	if p, alive := statsPidAlive(config.DaemonPIDPath()); alive && p != nil {
		pid = *p
	}

	var nativeEvals, tsEvals int64
	nativePct := 0
	if native {
		nativePct = 100
		nativeEvals = evalsTotal
	} else {
		tsEvals = evalsTotal
	}

	return &DaemonMetricsSnapshot{
		UptimeMs:         uptimeMs,
		StartedAt:        startedAtMs,
		LastEvalAt:       r.store.LastEvalMs(),
		LastRuleReloadAt: replyInt(snap, "last_rule_reload_at"),

		EvalsTotal: evalsTotal,
		Decisions: DaemonMetricsDecisions{
			Allow: decisions["allow"], Block: decisions["block"], Log: decisions["log"],
			Ask: decisions["ask"], Force: decisions["force"], Shadow: decisions["shadow"],
		},

		LoopGuardBlocks:    replyInt(snap, "loop_guard_blocks"),
		RateLimitTrips:     replyInt(snap, "rate_limit_trips"),
		RuleReloads:        replyInt(snap, "rule_reloads"),
		ConnectionErrors:   replyInt(snap, "connection_errors"),
		AuditDropped:       replyIntOpt(snap, "audit_dropped"),
		AuditPersistFailed: replyIntOpt(snap, "audit_persist_failed"),
		BurstOverflows:     0,

		Engine: DaemonMetricsEngine{
			NativeEvals: nativeEvals,
			TSEvals:     tsEvals,
			NativePct:   nativePct,
		},
		NativeEngine: DaemonMetricsNativeEngine{
			LibLoaded:    native,
			RulesLoaded:  int64(rulesLoadedF),
			RulesSkipped: replyInt(snap, "rules_skipped"),
			CoveragePct:  int(replyInt(snap, "coverage_pct")),
			LastLoadAt:   replyInt(snap, "last_load_at"),
		},

		Latency:       replyLatency(snap, "latency"),
		NativeLatency: replyLatency(snap, "native_latency"),

		MemoryRSSMB: replyMB(snap, "rss_bytes"),
		HeapUsedMB:  replyMB(snap, "heap_inuse_bytes"),
		HeapTotalMB: replyMB(snap, "heap_sys_bytes"),
		CPUPct:      0,
		PID:         pid,
		SSGVersion:  version,

		Degraded: degraded,

		History: DaemonMetricsHistory{CPUPct: []float64{}, MemoryRSSMB: []float64{}},

		cpuTimeNs:  int64(cpuTimeF),
		hasCPUTime: hasCPUTime,
		daemonPID:  int(replyPIDF),
	}
}
