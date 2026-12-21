package daemon

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"sync/atomic"
	"time"

	"github.com/sigmashakeinc/sigmashake-vitals/internal/enforce"
	"github.com/sigmashakeinc/sigmashake-vitals/internal/forkattr"
	"github.com/sigmashakeinc/sigmashake-vitals/internal/otelexport"
	"github.com/sigmashakeinc/sigmashake-vitals/internal/risk"
	"github.com/sigmashakeinc/sigmashake-vitals/internal/store"
	"github.com/sigmashakeinc/sigmashake-vitals/internal/vmodel"
	"github.com/sigmashakeinc/sigmashake-vitals/internal/vmodel/pscache"
	"github.com/sigmashakeinc/sigmashake-vitals/internal/winvm"
)

type HostSampler interface {
	Sample() (vmodel.Host, error)
}

type ProcScanner interface {
	Scan() ([]vmodel.Proc, error)
}

type SessionFinder interface {
	Find(procs []vmodel.Proc) ([]vmodel.Session, error)
}

type GateReader interface {
	Read() []vmodel.Gate
	Present() bool
	Note() string
}

type Telemetry interface {
	Append(vmodel.Snapshot) error
	Recent(n int) []store.Row
}

type Beater interface {
	Heartbeat()
}

const Version = "0.1.0"

const (
	cpuSustainedThresholdPct = 80.0
	cpuSustainedDuration     = 10 * time.Minute

	cpuSustainedCooloff = 2 * time.Minute

	forkStormBreakerConsecutiveTicks = 3
)

type Config struct {
	TickInterval time.Duration
	GateInterval time.Duration
}

func (c Config) withDefaults() Config {
	if c.TickInterval <= 0 {
		c.TickInterval = 2 * time.Second
	}
	if c.TickInterval < time.Second {
		c.TickInterval = time.Second
	}
	if c.GateInterval <= 0 {
		c.GateInterval = 5 * time.Second
	}
	if c.GateInterval < time.Second {
		c.GateInterval = time.Second
	}
	return c
}

type Daemon struct {
	cfg     Config
	sampler HostSampler
	scanner ProcScanner
	finder  SessionFinder
	gates   GateReader
	tel     Telemetry
	beater  Beater

	vmProber *winvm.Prober

	mu      sync.RWMutex
	health  vmodel.Health
	startAt time.Time

	pubHealth atomic.Pointer[vmodel.Health]

	pubSnap atomic.Pointer[vmodel.Snapshot]

	lastHost     vmodel.Host
	lastProcs    []vmodel.Proc
	lastSessions []vmodel.Session

	cachedGates       []vmodel.Gate
	cachedGatePresent bool
	cachedGateNote    string

	enforcer *enforce.Enforcer

	procCwdWarnLogged bool

	lastStaleCheck  time.Time
	cachedStaleness stalenessResult

	forkStormActive bool

	forkAttr                    *forkattr.Attributor
	forkSampleAccum             forkattr.Sample
	forkStormConsecutiveTicks   int
	forkBreakerLastNote         string
	forkBreakerLastLoggedReason string
	forkBreaker                 *enforce.ForkBreaker

	cpuHighSince   time.Time
	cpuHighAlerted bool
	cpuCoolSince   time.Time

	hub *sseHub

	otel             *otelexport.Exporter
	otelLastForkBand vmodel.ForkBand

	slowStage time.Duration

	staleLogged map[string]time.Time
}

func (d *Daemon) SetOtelExporter(e *otelexport.Exporter) {
	d.mu.Lock()
	d.otel = e
	d.mu.Unlock()
}

func (d *Daemon) SetEnforcer(e *enforce.Enforcer) {
	d.mu.Lock()
	d.enforcer = e
	d.mu.Unlock()
}

func (d *Daemon) SetForkAttributor(a *forkattr.Attributor) {
	d.mu.Lock()
	d.forkAttr = a
	d.forkSampleAccum = forkattr.Sample{}
	d.forkStormConsecutiveTicks = 0
	d.mu.Unlock()
}

func (d *Daemon) SetForkBreaker(fb *enforce.ForkBreaker) {
	d.mu.Lock()
	d.forkBreaker = fb
	d.mu.Unlock()
}

func New(cfg Config, sampler HostSampler, scanner ProcScanner, finder SessionFinder,
	gates GateReader, tel Telemetry, beater Beater) *Daemon {
	cfg = cfg.withDefaults()
	d := &Daemon{
		cfg:         cfg,
		sampler:     sampler,
		scanner:     scanner,
		finder:      finder,
		gates:       gates,
		tel:         tel,
		beater:      beater,
		vmProber:    winvm.NewAutoProber(),
		slowStage:   defaultSlowStage,
		startAt:     time.Now(),
		hub:         newSSEHub(),
		forkAttr:    forkattr.New(),
		forkBreaker: enforce.NewForkBreaker(),
		health:      vmodel.Health{Version: Version, ProcCwdReadable: true},
	}
	initial := d.health
	d.pubHealth.Store(&initial)
	if gates != nil {
		d.cachedGatePresent = gates.Present()
		d.cachedGateNote = gates.Note()
	}
	return d
}

func (d *Daemon) Run(ctx context.Context) error {
	go d.runGatePoller(ctx)

	if vmProbeSupported() {
		d.vmProber.Start(ctx)
	}

	ticker := time.NewTicker(d.cfg.TickInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
			d.tick()
		}
	}
}

func (d *Daemon) runGatePoller(ctx context.Context) {
	if d.gates == nil {
		return
	}
	first := time.NewTimer(0)
	defer first.Stop()
	ticker := time.NewTicker(d.cfg.GateInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-first.C:
			d.refreshGates()
		case <-ticker.C:
			d.refreshGates()
		}
	}
}

func (d *Daemon) refreshGates() {
	gates := d.gates.Read()
	present := d.gates.Present()
	note := d.gates.Note()
	d.mu.Lock()
	d.cachedGates = gates
	d.cachedGatePresent = present
	d.cachedGateNote = note
	d.mu.Unlock()
}

func (d *Daemon) tick() {
	now := time.Now()

	in := d.readInputs()

	d.mu.Lock()
	defer d.mu.Unlock()

	collected := d.applyInputs(in)
	scored, alerts := d.scoreRisk()
	d.selfHeal(alerts)
	d.shedVMOnMemWarn()
	alerts = d.staleBinaryAlerts(now, alerts)
	alerts = d.forkStormAlerts(alerts)
	alerts = d.sustainedCPUAlerts(now, alerts)

	snap := d.buildSnapshot(now, scored, alerts)
	d.updateTickHealth(now, !collected)
	d.pubSnap.Store(&snap)

	appendStart := time.Now()
	if err := d.tel.Append(snap); err != nil {
		log.Printf("daemon: store append error: %v", err)
	}
	d.logSlowStage("store-append", appendStart)

	d.hub.broadcast(snap)

	if d.beater != nil {
		d.beater.Heartbeat()
	}
}

type inputs struct {
	host        vmodel.Host
	hostErr     error
	sampleStart time.Time
	sampleEnd   time.Time

	procs    []vmodel.Proc
	procsErr error

	sessions    []vmodel.Session
	sessionsErr error
}

func (d *Daemon) readInputs() inputs {
	var in inputs
	in.sampleStart = time.Now()
	in.host, in.hostErr = d.sampler.Sample()
	in.sampleEnd = time.Now()
	d.logSlowStage("sample", in.sampleStart)

	scanStart := time.Now()
	in.procs, in.procsErr = d.scanner.Scan()
	d.logSlowStage("scan", scanStart)
	procs := in.procs
	if in.procsErr != nil && !staleUsable(in.procsErr) {
		d.mu.RLock()
		procs = d.lastProcs
		d.mu.RUnlock()
	}
	findStart := time.Now()
	in.sessions, in.sessionsErr = d.finder.Find(procs)
	d.logSlowStage("sessions", findStart)
	return in
}

const defaultSlowStage = time.Second

func (d *Daemon) logSlowStage(stage string, start time.Time) {
	if el := time.Since(start); el >= d.slowStage {
		log.Printf("daemon: slow stage %s took %v", stage, el.Round(time.Millisecond))
	}
}

func (d *Daemon) applyInputs(in inputs) bool {
	ok := d.storeHost(in)
	ok = d.storeProcs(in) && ok
	d.checkProcCwd()
	return d.storeSessions(in) && ok
}

const maxStaleAge = 30 * time.Second

const staleLogEvery = time.Minute

func staleUsable(err error) bool {
	var es *pscache.ErrStale
	return errors.As(err, &es) && es.Age <= maxStaleAge
}

func (d *Daemon) stageFailed(stage string, err error) bool {
	if err == nil {
		return false
	}
	if !staleUsable(err) {
		return true
	}
	now := time.Now()
	if last, ok := d.staleLogged[stage]; !ok || now.Sub(last) >= staleLogEvery {
		var es *pscache.ErrStale
		_ = errors.As(err, &es)
		if d.staleLogged == nil {
			d.staleLogged = make(map[string]time.Time)
		}
		d.staleLogged[stage] = now
		log.Printf("daemon: %s using stale ps rows (%v old): %v", stage, es.Age.Round(time.Millisecond), es.Err)
	}
	return false
}

func (d *Daemon) storeHost(in inputs) bool {
	d.otel.RecordSampleSweepSpan(in.sampleStart, in.sampleEnd, in.hostErr == nil)
	d.otel.IncSamplesCollected()
	if d.stageFailed("sampler", in.hostErr) {
		log.Printf("daemon: sampler error (using last-known-good): %v", in.hostErr)
		return false
	}
	d.lastHost = in.host
	return true
}

func (d *Daemon) storeProcs(in inputs) bool {
	if d.stageFailed("scanner", in.procsErr) {
		log.Printf("daemon: scanner error (using last-known-good): %v", in.procsErr)
		return false
	}
	d.lastProcs = in.procs
	return true
}

func (d *Daemon) storeSessions(in inputs) bool {
	if in.sessionsErr != nil {
		log.Printf("daemon: sessions error (using last-known-good): %v", in.sessionsErr)
		return false
	}
	d.lastSessions = in.sessions
	return true
}

func (d *Daemon) checkProcCwd() {
	cwdReadable := procCwdReadable(d.lastProcs) || !procCwdMeasurable()
	d.health.ProcCwdReadable = cwdReadable
	if cwdReadable {
		d.procCwdWarnLogged = false
		return
	}
	if d.procCwdWarnLogged {
		return
	}
	log.Printf("daemon: WARN — proc cwd reads returning empty for all %d processes; "+
		"session↔process matching degraded — check unit mount-namespace sandboxing "+
		"(ProtectSystem/ProtectHome/PrivateTmp remount /proc, making readlink "+
		"/proc/<pid>/cwd return \"\"); see /api/health proc_cwd_readable",
		len(d.lastProcs))
	d.procCwdWarnLogged = true
}

func (d *Daemon) scoreRisk() ([]vmodel.Session, []vmodel.Alert) {
	riskStart := time.Now()
	scored, alerts := risk.ScoreAll(d.lastHost, d.lastSessions, d.cachedGates, d.lastProcs)
	d.otel.RecordRiskScoringSpan(riskStart, time.Now(), len(scored), string(topSessionBand(scored)))
	d.otel.IncRiskEvaluations()
	return scored, alerts
}

func (d *Daemon) selfHeal(alerts []vmodel.Alert) {
	if d.enforcer == nil {
		return
	}
	if _, err := d.enforcer.Reload(); err != nil {
		log.Printf("daemon: enforcer Reload: %v", err)
	}
	on, _ := d.enforcer.Posture()
	d.health.EnforceOn = on

	idx := criticalHostAlertIndex(alerts)
	if idx < 0 {
		if _, err := d.enforcer.RevertHost(); err != nil {
			log.Printf("daemon: enforcer RevertHost: %v", err)
		}
		return
	}
	best := topNonSessionConsumer(alerts[idx].Consumers)
	if best == nil {
		return
	}
	t := enforce.HealTarget{PID: best.PID, Comm: best.Comm, RSSMB: best.RSSMB, CPUPct: best.CPUPct}
	acts, err := d.enforcer.HealHost(t)
	if err != nil {
		log.Printf("daemon: enforcer HealHost: %v", err)
		return
	}
	if len(acts) == 0 {
		return
	}
	_, dryRun := d.enforcer.Posture()
	alerts[idx].Actions = append(alerts[idx].Actions, selfHealNote(dryRun, best))
}

func criticalHostAlertIndex(alerts []vmodel.Alert) int {
	for i, a := range alerts {
		if a.SessionID == "" && a.Level == vmodel.BandCritical {
			return i
		}
	}
	return -1
}

func topNonSessionConsumer(consumers []vmodel.Consumer) *vmodel.Consumer {
	var best *vmodel.Consumer
	for i := range consumers {
		c := &consumers[i]
		if c.Session {
			continue
		}
		if best == nil || c.CPUPct > best.CPUPct ||
			(c.CPUPct == best.CPUPct && c.RSSMB > best.RSSMB) {
			best = c
		}
	}
	return best
}

func selfHealNote(dryRun bool, c *vmodel.Consumer) string {
	if dryRun {
		return fmt.Sprintf("self-heal (dry-run): would renice PID %d (%s) — does NOT free memory, never kills", c.PID, c.Comm)
	}
	return fmt.Sprintf("self-heal: reniced PID %d (%s) to +10 (`sigmashake-vitals enforce --off` stops it; restore needs RLIMIT_NICE >= 20)", c.PID, c.Comm)
}

func (d *Daemon) shedVMOnMemWarn() {
	if d.enforcer == nil || !risk.HostMemWarnTriggered(d.lastHost) {
		return
	}
	on, _ := d.enforcer.Posture()
	if !on || !d.enforcer.GetVMShedConfig().Enabled {
		return
	}
	act, err := d.enforcer.ShedVM()
	if err != nil {
		log.Printf("daemon: ShedVM error: %v", err)
		return
	}
	if act.Kind != "" {
		log.Printf("daemon: ShedVM: %s", act.Detail)
	}
}

func (d *Daemon) staleBinaryAlerts(now time.Time, alerts []vmodel.Alert) []vmodel.Alert {
	if d.lastStaleCheck.IsZero() || now.Sub(d.lastStaleCheck) >= 30*time.Second {
		d.cachedStaleness = d.refreshStaleness()
		d.lastStaleCheck = now
	}
	if !d.cachedStaleness.buildStale {
		return alerts
	}
	return append(alerts, vmodel.Alert{
		Level:  vmodel.BandWatch,
		Title:  "Stale binary",
		Detail: "running daemon binary is older than ./go source — rebuild + restart to pick up the latest code",
		Actions: []string{
			"bun run vitals:build",
			"systemctl --user restart sigmashake-vitals",
		},
	})
}

func (d *Daemon) forkStormAlerts(alerts []vmodel.Alert) []vmodel.Alert {
	forkBand := d.lastHost.ForkBand
	d.recordForkBandTransition(forkBand)
	d.accumulateForkEvidence(forkBand)
	if forkBand != vmodel.ForkStorm {
		d.forkStormActive = false
		d.forkStormConsecutiveTicks = 0
		d.forkBreakerLastNote = ""
		d.forkBreakerLastLoggedReason = ""
		return alerts
	}
	d.forkStormConsecutiveTicks++
	if !d.forkStormActive {
		d.forkStormActive = true
		log.Printf("daemon: ALERT fork storm — rate=%.0f/s", d.lastHost.ForkRate)
	}
	if d.forkStormConsecutiveTicks >= forkStormBreakerConsecutiveTicks {
		d.evaluateForkBreaker()
	}
	return append(alerts, d.forkStormAlert())
}

func (d *Daemon) recordForkBandTransition(forkBand vmodel.ForkBand) {
	if d.otelLastForkBand != "" && d.otelLastForkBand != forkBand {
		transStart := time.Now()
		d.otel.RecordBandTransitionSpan(transStart, transStart, "fork", string(d.otelLastForkBand), string(forkBand))
		d.otel.IncBandTransition()
	}
	d.otelLastForkBand = forkBand
}

func (d *Daemon) accumulateForkEvidence(forkBand vmodel.ForkBand) {
	if forkBand != vmodel.ForkWatch && forkBand != vmodel.ForkStorm {
		d.forkSampleAccum = forkattr.Sample{}
		d.forkStormConsecutiveTicks = 0
		return
	}
	if d.forkAttr == nil {
		return
	}
	s, err := d.forkAttr.Sample()
	if err != nil {
		log.Printf("daemon: fork attribution sample error (continuing without): %v", err)
		return
	}
	mergeForkSample(&d.forkSampleAccum, s)
}

func (d *Daemon) evaluateForkBreaker() {
	dec := forkattr.Decide(d.forkSampleAccum, forkattr.DefaultMinShare, forkattr.DefaultMinEvents)
	res := enforce.ForkBreakResult{Skipped: true, Reason: "no fork breaker wired"}
	if d.forkBreaker != nil {
		res = d.forkBreaker.Act(dec)
	}
	d.forkBreakerLastNote = res.Reason
	if res.Acted {
		log.Printf("daemon: fork-storm breaker FIRED on cgroup %q (%.0f%% of %d attributed, %d TERM / %d KILL)",
			res.Target, res.Share*100, res.Total, len(res.PIDsSignalled), len(res.PIDsKilled))
		d.forkBreakerLastLoggedReason = res.Reason
		return
	}
	if res.Reason != d.forkBreakerLastLoggedReason {
		log.Printf("daemon: fork-storm breaker took no action — %s", res.Reason)
		d.forkBreakerLastLoggedReason = res.Reason
	}
}

func (d *Daemon) forkStormAlert() vmodel.Alert {
	detail := fmt.Sprintf("sustained fork rate %.0f/s — PSU co-spike risk", d.lastHost.ForkRate)
	if d.forkBreakerLastNote != "" {
		detail += " · breaker: " + d.forkBreakerLastNote
	}
	return vmodel.Alert{
		Level:  vmodel.BandCritical,
		Title:  "Fork storm",
		Detail: detail,
		Actions: []string{
			"identify the process tree forking rapidly (ps --forest / pstree)",
			"never lift the GPU/CPU power caps to compensate",
			"the auto-kill breaker is default-on; SIGMASHAKE_VITALS_FORK_BREAKER=off disables it, SIGMASHAKE_VITALS_FORK_BREAKER_DRYRUN=1 forces dry-run",
		},
	}
}

func (d *Daemon) sustainedCPUAlerts(now time.Time, alerts []vmodel.Alert) []vmodel.Alert {
	cpuPct := d.lastHost.CPU.TotalPct
	if cpuPct > cpuSustainedThresholdPct {
		return d.cpuHighAlerts(now, cpuPct, alerts)
	}
	if d.cpuCoolSince.IsZero() {
		d.cpuCoolSince = now
	}
	if now.Sub(d.cpuCoolSince) >= cpuSustainedCooloff {
		d.cpuHighSince = time.Time{}
		d.cpuHighAlerted = false
	}
	return alerts
}

func (d *Daemon) cpuHighAlerts(now time.Time, cpuPct float64, alerts []vmodel.Alert) []vmodel.Alert {
	if d.cpuHighSince.IsZero() {
		d.cpuHighSince = now
	}
	d.cpuCoolSince = time.Time{}
	if now.Sub(d.cpuHighSince) < cpuSustainedDuration {
		return alerts
	}
	if !d.cpuHighAlerted {
		d.cpuHighAlerted = true
		log.Printf("daemon: ALERT sustained high CPU — %.1f%% for %s", cpuPct, now.Sub(d.cpuHighSince))
	}
	return append(alerts, vmodel.Alert{
		Level:  vmodel.BandCritical,
		Title:  "Sustained high CPU",
		Detail: fmt.Sprintf("CPU above %.0f%% continuously for over %s — PSU risk", cpuSustainedThresholdPct, cpuSustainedDuration),
		Actions: []string{
			"identify the top CPU consumer (top / htop)",
			"never lift the CPU boost/scaling_max_freq cap to compensate",
		},
	})
}

func (d *Daemon) buildSnapshot(now time.Time, scored []vmodel.Session, alerts []vmodel.Alert) vmodel.Snapshot {
	snap := vmodel.Snapshot{
		Host:        d.lastHost,
		Sessions:    scored,
		Gates:       d.cachedGates,
		Alerts:      alerts,
		GeneratedAt: now,
		GatePresent: d.cachedGatePresent,
		GateNote:    d.cachedGateNote,
	}

	d.markUnsupported(&snap.Host)

	if vmProbeSupported() {
		vmSt := d.vmProber.Probe()
		snap.Host.VM = &vmSt
	}
	return snap
}

func (d *Daemon) updateTickHealth(now time.Time, tickErr bool) {
	if tickErr {
		d.health.TicksErr++
	} else {
		d.health.TicksOK++
	}
	d.health.LastTick = now
	d.health.Uptime = now.Sub(d.startAt).Seconds()
	d.health.SelfRSSMB = selfRSSMB()
	d.health.GateHealthy = gateHealthyKnown(d.cachedGatePresent, d.cachedGates)
	d.health.OS = runtime.GOOS
	d.health.GatePresent = d.cachedGatePresent
	d.health.BuildStale = d.cachedStaleness.buildStale
	d.health.SourceTreePresent = d.cachedStaleness.sourceTreePresent
	d.health.BinaryMTime = d.cachedStaleness.binaryMTime
	d.health.NewestSourceMTime = d.cachedStaleness.newestSourceMTime
	d.updateStatus()
	published := d.health
	d.pubHealth.Store(&published)
}

func (d *Daemon) updateStatus() {
	total := d.health.TicksOK + d.health.TicksErr
	errRatio := 0.0
	if total > 0 {
		errRatio = float64(d.health.TicksErr) / float64(total)
	}

	switch {
	case errRatio >= 0.5:
		d.health.Status = "degraded"
		d.health.Reason = "high error ratio"
	case d.health.BuildStale:
		d.health.Status = "degraded"
		d.health.Reason = "running binary is stale — rebuild + restart"
	default:
		d.health.Status = "ok"
		d.health.Reason = ""
	}
}

func (d *Daemon) Snapshot() vmodel.Snapshot {
	if p := d.pubSnap.Load(); p != nil {
		return *p
	}
	return vmodel.Snapshot{}
}

const startupGrace = 30 * time.Second

func (d *Daemon) staleLimit() time.Duration {
	limit := startupGrace
	if g := 5 * d.cfg.TickInterval; g > limit {
		limit = g
	}
	return limit
}

func (d *Daemon) Health() vmodel.Health {
	return d.healthNow(time.Now())
}

func (d *Daemon) healthNow(now time.Time) vmodel.Health {
	return healthFrom(*d.pubHealth.Load(), d.startAt, now, d.staleLimit())
}

func (d *Daemon) healthAt(now time.Time) vmodel.Health {
	return healthFrom(d.health, d.startAt, now, d.staleLimit())
}

func healthFrom(h vmodel.Health, startAt, now time.Time, limit time.Duration) vmodel.Health {
	if h.TicksOK+h.TicksErr > 0 {
		age := now.Sub(h.LastTick)
		if age <= limit {
			return h
		}
		h.Uptime = now.Sub(startAt).Seconds()
		h.Status = "wedged"
		h.Reason = fmt.Sprintf("no tick in %.0fs", age.Seconds())
		return h
	}
	up := now.Sub(startAt)
	h.Uptime = up.Seconds()
	if up >= limit {
		h.Status = "wedged"
		h.Reason = fmt.Sprintf("no tick in %.0fs since start (grace %.0fs)", up.Seconds(), limit.Seconds())
	} else {
		h.Status = "starting"
		h.Reason = fmt.Sprintf("first tick pending (%.0fs of %.0fs start window)", up.Seconds(), limit.Seconds())
	}
	return h
}

func (d *Daemon) Recent(n int) []store.Row {
	return d.tel.Recent(n)
}

func (d *Daemon) Subscribe() (<-chan vmodel.Snapshot, func()) {
	return d.hub.subscribe()
}

func (d *Daemon) refreshStaleness() stalenessResult {
	exe, err := os.Executable()
	if err != nil {
		return stalenessResult{}
	}
	cwd, err := os.Getwd()
	if err != nil {
		return stalenessResult{}
	}
	return computeStaleness(exe, filepath.Join(cwd, "go"))
}

type sseHub struct {
	mu      sync.Mutex
	clients map[chan vmodel.Snapshot]struct{}
}

func newSSEHub() *sseHub {
	return &sseHub{clients: make(map[chan vmodel.Snapshot]struct{})}
}

func (h *sseHub) subscribe() (<-chan vmodel.Snapshot, func()) {
	ch := make(chan vmodel.Snapshot, 4)
	h.mu.Lock()
	h.clients[ch] = struct{}{}
	h.mu.Unlock()
	return ch, func() {
		h.mu.Lock()
		delete(h.clients, ch)
		h.mu.Unlock()
	}
}

func (h *sseHub) broadcast(snap vmodel.Snapshot) {
	h.mu.Lock()
	defer h.mu.Unlock()
	var slow []chan vmodel.Snapshot
	for ch := range h.clients {
		select {
		case ch <- snap:
		default:
			slow = append(slow, ch)
		}
	}
	for _, ch := range slow {
		delete(h.clients, ch)
	}
}

var procCwdMeasurable = func() bool { return runtime.GOOS == "linux" }

func vmProbeSupported() bool { return runtime.GOOS == "linux" }

func goRuntimeMB() int64 {
	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)
	return int64(ms.Sys / (1024 * 1024))
}

func selfRSSMB() int64 {
	var statm struct{ pages, rss int64 }
	f, err := openProcFile("/proc/self/statm")
	if err != nil {
		if runtime.GOOS != "linux" {
			return goRuntimeMB()
		}
		return 0
	}
	defer f.Close()
	_, _ = readStatm(f, &statm.pages, &statm.rss)
	pageSize := int64(4096)
	if ps := int64(syscallPageSize()); ps > 0 {
		pageSize = ps
	}
	return (statm.rss * pageSize) / (1024 * 1024)
}

func mergeForkSample(dst *forkattr.Sample, src forkattr.Sample) {
	if src.Total == 0 && len(src.Cgroups) == 0 {
		return
	}
	if dst.Cgroups == nil {
		dst.Cgroups = make(map[string]*forkattr.CgroupStats, len(src.Cgroups))
	}
	for path, cs := range src.Cgroups {
		if cs == nil {
			continue
		}
		agg, ok := dst.Cgroups[path]
		if !ok {
			agg = &forkattr.CgroupStats{Path: path}
			dst.Cgroups[path] = agg
		}
		agg.Count += cs.Count
		if len(cs.PIDs) > 0 {
			agg.PIDs = cs.PIDs
		}
		if cs.Comm != "" {
			agg.Comm = cs.Comm
		}
	}
	dst.Total += src.Total
}

func topSessionBand(scored []vmodel.Session) vmodel.Band {
	top := vmodel.BandOK
	rank := func(b vmodel.Band) int {
		switch b {
		case vmodel.BandCritical:
			return 3
		case vmodel.BandRisk:
			return 2
		case vmodel.BandWatch:
			return 1
		default:
			return 0
		}
	}
	for _, s := range scored {
		if rank(s.Risk.Band) > rank(top) {
			top = s.Risk.Band
		}
	}
	return top
}

func gateHealthyKnown(present bool, gates []vmodel.Gate) bool {
	return present && len(gates) > 0 && gateHealthy(gates)
}

func gateHealthy(gates []vmodel.Gate) bool {
	for _, g := range gates {
		if !g.Healthy {
			return false
		}
	}
	return true
}

func procCwdReadable(procs []vmodel.Proc) bool {
	if len(procs) == 0 {
		return true
	}
	for _, p := range procs {
		if p.Cwd != "" {
			return true
		}
	}
	return false
}

func openProcFile(path string) (interface{ Close() error }, error) {
	return _openFile(path)
}

func readStatm(f interface{ Close() error }, total, rss *int64) (int, error) {
	return _readStatm(f, total, rss)
}

func syscallPageSize() int {
	return _syscallPageSize()
}

var (
	_openFile = func(path string) (interface{ Close() error }, error) {
		return openOSFile(path)
	}
	_readStatm = func(f interface{ Close() error }, total, rss *int64) (int, error) {
		return scanStatm(f, total, rss)
	}
	_syscallPageSize = func() int {
		return runtime.GOMAXPROCS(0)
	}
)
