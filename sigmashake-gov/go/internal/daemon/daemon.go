package daemon

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/agentbudget"
	"github.com/sigmashakeinc/ssg-go/internal/config"
	"github.com/sigmashakeinc/ssg-go/internal/db"
	"github.com/sigmashakeinc/ssg-go/internal/debugframe"
	"github.com/sigmashakeinc/ssg-go/internal/engine"
	"github.com/sigmashakeinc/ssg-go/internal/errlog"
	"github.com/sigmashakeinc/ssg-go/internal/fleetmanage"
	"github.com/sigmashakeinc/ssg-go/internal/fleetpublish"
	"github.com/sigmashakeinc/ssg-go/internal/goengine"
	"github.com/sigmashakeinc/ssg-go/internal/guardrails"
	"github.com/sigmashakeinc/ssg-go/internal/hook"
	"github.com/sigmashakeinc/ssg-go/internal/jevassist"
	"github.com/sigmashakeinc/ssg-go/internal/lifecycle"
	"github.com/sigmashakeinc/ssg-go/internal/mode"
	"github.com/sigmashakeinc/ssg-go/internal/netallow"
	"github.com/sigmashakeinc/ssg-go/internal/resourcelimit"
	"github.com/sigmashakeinc/ssg-go/internal/rulewatch"
	"github.com/sigmashakeinc/ssg-go/internal/serialize"
	"github.com/sigmashakeinc/ssg-go/internal/wire"
)

const (
	maxConcurrentEvals = 64
	connDeadline       = 10 * time.Second
)

var osExitHook atomic.Pointer[func(int)]

var osExitFallback = os.Exit

func osExit(code int) {
	if p := osExitHook.Load(); p != nil {
		(*p)(code)
		return
	}
	osExitFallback(code)
}

func osExitSet(f func(int)) { osExitHook.Store(&f) }

func osExitSnapshot() *func(int) { return osExitHook.Load() }

func osExitRestore(p *func(int)) { osExitHook.Store(p) }

type evaluator interface {
	Eval(tool string, input json.RawMessage, pid int, rweEnable bool) (*wire.EvalResult, bool, error)
	Shutdown()
}

type cwdEvaluator interface {
	EvalCwd(tool string, input json.RawMessage, pid int, cwd string, rweEnable bool) (*wire.EvalResult, bool, error)
}

var _ cwdEvaluator = (*goengine.GoEvalAdapter)(nil)

var _ relaxEvaluator = (*goengine.GoEvalAdapter)(nil)

func evalWithCwd(ev evaluator, tool string, input json.RawMessage, pid int, cwd string, rweEnable bool) (*wire.EvalResult, bool, error) {
	if ce, ok := ev.(cwdEvaluator); ok {
		return ce.EvalCwd(tool, input, pid, cwd, rweEnable)
	}
	return ev.Eval(tool, input, pid, rweEnable)
}

type auditer interface {
	Write(entry engine.AuditEntry)
	Shutdown()
}

type ruleLoader interface {
	LoadRules(wireBytes []byte, strTableStart int, ruleMeta []engine.RuleMeta, coversAll bool) error
}

type Options struct {
	Version         string
	Handoff         bool
	FleetAutoEnroll FleetAutoEnrollFunc
	CommitUnix      int64
}

type Daemon struct {
	version    string
	commitUnix int64
	socketPath string
	pidPath    string
	startedAt  time.Time

	streamLiveFn func() bool

	image atomic.Pointer[imageWatch]

	eval     evaluator
	audit    auditer
	loader   ruleLoader
	database *db.DB

	askOnce sync.Once
	askSem  chan struct{}

	ln    net.Listener
	sem   chan struct{}
	owner *daemonOwnershipLease

	sockInfo     os.FileInfo
	sockInfoMu   sync.Mutex
	healMu       sync.Mutex
	healLns      []net.Listener
	ceding       atomic.Bool
	shutdownDone atomic.Bool

	admitMu      sync.Mutex
	shuttingDown bool
	connWG       sync.WaitGroup

	evals   atomic.Uint64
	blocked atomic.Uint64
	forced  atomic.Uint64

	latencyHist  evalLatencyHistogram
	ruleOutcomes ruleOutcomeCounter

	evalLatency   latencyRing
	nativeLatency latencyRing

	evalsToday atomic.Int64
	evalDay    atomic.Int64

	stopOnce atomic.Bool

	lastRequest atomic.Int64

	auditProtect atomic.Pointer[auditProtectLoop]
	deferredDone chan struct{}

	pendingDraining atomic.Bool

	sessionRules sessionOverlay

	netAllow atomic.Pointer[netallow.Store]

	reloadMu           sync.Mutex
	reloadCheckAt      atomic.Int64
	reloadInFlight     atomic.Bool
	reloadStartedAt    atomic.Int64
	reloadStalled      atomic.Bool
	streakFromTimeout  atomic.Bool
	timeoutStallNs     atomic.Int64
	armRetry           atomic.Bool
	loadBaseline       atomic.Pointer[baselineSnap]
	busyStallNs        atomic.Int64
	lastFailAt         atomic.Int64
	reloadWG           sync.WaitGroup
	fleetHBMu          sync.Mutex
	fleetHBCancel      context.CancelFunc
	fleetHBDone        chan struct{}
	reloadCheckBound   time.Duration
	reloadStallAfter   time.Duration
	injectListErr      func() error
	onListRules        func(ctx context.Context)
	onReloadCheck      func()
	dbDataVersion      atomic.Int64
	rulesFingerprint   atomic.Value
	lastReloadAttempt  atomic.Int64
	reloadRetryPending atomic.Bool

	degraded degradedLatch

	hasLKG atomic.Bool

	transientRetryStartedAt atomic.Int64

	lastQueueWarnAt atomic.Int64

	rulesLoaded  atomic.Int64
	rulesEnabled atomic.Int64

	live liveCounters

	rulesMtimePoller *rulewatch.MtimePoller
	rulesFSWatcher   *rulewatch.Watcher
	rulesApplyMu     sync.Mutex
	rulesApplyAt     atomic.Int64

	fleetMgrMu sync.Mutex
	fleetMgr   *fleetmanage.Manager

	fleetPubMu   sync.Mutex
	fleetPubStop func()
	fleetPubCfg  fleetmanage.PublisherConfig

	fleetEnrollFn     FleetAutoEnrollFunc
	fleetEnrollMu     sync.Mutex
	fleetEnrollCancel context.CancelFunc
	fleetEnrollDone   chan struct{}

	frames     *debugframe.Ring
	rca        rcaStore
	debugCache debugCache
}

type degradedLatch struct {
	mu     sync.Mutex
	value  bool
	reason string
}

func (l *degradedLatch) Store(v bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.value = v
	if !v {
		l.reason = ""
	}
}

func (l *degradedLatch) StoreReason(v bool, reason string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.value = v
	l.reason = reason
}

func (l *degradedLatch) Load() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.value
}

func (l *degradedLatch) Get() (bool, string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.value, l.reason
}

func Run(opts Options) error {
	config.ClaimStartupLockMarker()
	defer config.ReleaseHeldStartupLock()
	if err := refuseRunFromTestBinary(); err != nil {
		return err
	}

	startImage := recordStartImage()
	publishStartImage(startImage)

	go SelfBuildID()

	waitForPredecessor()

	armDebugFramesFromEnv()

	d := &Daemon{
		version:       opts.Version,
		commitUnix:    opts.CommitUnix,
		fleetEnrollFn: opts.FleetAutoEnroll,
		socketPath:    config.DaemonSocketPath(),
		pidPath:       config.DaemonPIDPath(),
		startedAt:     time.Now(),
		sem:           make(chan struct{}, maxConcurrentEvals),
		frames:        debugframe.NewRing(debugframe.RingMax),
	}

	d.image.Store(startImage)

	if err := config.EnsureDaemonSocketDir(d.socketPath); err != nil {
		return fmt.Errorf("daemon: socket dir: %w", err)
	}
	if err := os.MkdirAll(filepath.Dir(d.pidPath), 0o755); err != nil {
		return fmt.Errorf("daemon: mkdir pid dir: %w", err)
	}

	handoff := opts.Handoff && HandoffSupported()
	releaseHandoff, stop, err := d.runAcquireOwnership(handoff)
	if stop {
		return err
	}
	defer releaseHandoff()
	defer d.shutdown()

	applyResourceLimits()

	if halt, err := d.runStaleTakeover(handoff); halt {
		return err
	}

	database, err := db.Open(config.DBPath())
	if err != nil {
		return handoffAbort(handoff, fmt.Errorf("daemon: open db: %w", err))
	}
	d.database = database
	for _, herr := range database.HardenFiles() {
		errlog.Warn("db", "db_harden_skipped", "err", herr.Error())
	}

	adapter := goengine.NewConfiguredGoEvalAdapter()
	d.eval = adapter
	d.loader = adapter
	fmt.Fprintf(os.Stderr, "daemon: using pure-Go in-process eval engine\n")
	d.audit = newInprocAuditWriter(d.database)

	d.runLoadRules()

	sigCh := signalNotifyChan()

	ln, bindPath, err := d.runListen(handoff)
	if err != nil {
		return err
	}

	if err := d.runPublishEndpoint(handoff, bindPath, releaseHandoff); err != nil {
		return d.runPublishFailure(err)
	}
	d.installLegacySymlink()
	d.writeBuildSidecar()
	config.ReleaseStartupLockAtBind()
	go d.watchEndpoint()

	d.runStartWorkers(sigCh)

	fmt.Fprintf(os.Stderr, "daemon: listening on %s (ws=%s)\n", d.socketPath, config.WorkspaceHash())
	d.serve(ln)
	d.awaitShutdown()
	return nil
}

func refuseRunFromTestBinary() error {
	if config.RunningFromTestBinary() && os.Getenv("SSG_DAEMON_SOCKET") == "" {
		exe, _ := os.Executable()
		return fmt.Errorf("daemon: refusing to run from test binary (%s); set SSG_DAEMON_SOCKET to an isolated socket in tests", exe)
	}
	return nil
}

func (d *Daemon) runAcquireOwnership(handoff bool) (releaseHandoff func(), stop bool, err error) {
	releaseHandoff = func() {}
	if handoff {
		releaseMutex, ok := acquireHandoffMutex(d.socketPath)
		if !ok {
			fmt.Fprintln(os.Stderr, "daemon: another handoff is already in progress; exiting")
			return nil, true, ErrHandoffBusy
		}
		var releaseOnce sync.Once
		releaseHandoff = func() { releaseOnce.Do(releaseMutex) }
		if d.predecessorAbsent() {
			releaseHandoff()
			d.exitNoPredecessor()
			return nil, true, ErrHandoffNoPredecessor
		}
		return releaseHandoff, false, nil
	}
	owner, adopted, err := d.acquireOrAdopt()
	if err != nil {
		return nil, true, err
	}
	if adopted {
		return nil, true, nil
	}
	d.owner = owner
	return releaseHandoff, false, nil
}

func (d *Daemon) runStaleTakeover(handoff bool) (stop bool, err error) {
	if handoff {
		return false, nil
	}
	if stop, err := d.staleProbeVerdict(); stop {
		return true, err
	}
	return d.staleTakeoverCleanup()
}

func (d *Daemon) staleProbeVerdict() (stop bool, err error) {
	switch st, why := d.socketProbe(); st {
	case config.SocketLive:
		fmt.Fprintln(os.Stderr, "daemon: a daemon is already listening; exiting")
		return true, nil
	case config.SocketUnclear:
		return true, fmt.Errorf("daemon: the endpoint %s does not show that no daemon runs: %s; refusing to take over or remove it. Run: ssg daemon --status. If no ssg daemon of this user runs, stop the process that listens on %s (or remove the file) and retry", d.socketPath, why, d.socketPath)
	}
	return false, nil
}

func (d *Daemon) staleTakeoverCleanup() (stop bool, err error) {
	pidStatus := daemonPIDStatusFn(d)
	if pidStatus != daemonPIDStale {
		adopted, err := d.settleUnreachableEndpoint(pidStatus)
		if err != nil {
			return true, err
		}
		if adopted {
			return true, nil
		}
	}
	pidExists, pidErr := regularPathExists(d.pidPath)
	if pidErr != nil {
		return true, fmt.Errorf("daemon: inspect PID record: %w", pidErr)
	}
	if pidExists || d.owner.recoveredStaleOwner {
		if err := d.cleanupStaleEndpoint(); err != nil {
			return true, fmt.Errorf("daemon: ownership-bound stale cleanup: %w", err)
		}
	}
	return false, nil
}

func (d *Daemon) runLoadRules() {
	if d.database == nil || d.loader == nil {
		d.degraded.StoreReason(true, wire.ReasonRuleLoadFailed)
		fmt.Fprintf(os.Stderr, "daemon: DEGRADED — serving without governance rules (db=%v eval=%v); evals fall open\n",
			d.database != nil, d.loader != nil)
	} else {
		d.applyRulesFromDisk("startup")
		outcome := d.loadRulesIntoSidecar(true)
		d.reloadRetryPending.Store(outcome == ruleLoadTransient)
		if outcome == ruleLoadTransient {
			d.lastReloadAttempt.Store(time.Now().UnixNano())
		} else {
			d.stampReloadBaseline()
		}
		d.startRulesAutoApply()
	}
}

func (d *Daemon) runListen(handoff bool) (net.Listener, string, error) {
	bindPath := d.socketPath
	if handoff {
		bindPath = handoffTempPath(d.socketPath)
		_ = os.Remove(bindPath)
	}
	ln, err := net.Listen("unix", bindPath)
	if err != nil {
		return nil, bindPath, handoffAbort(handoff, fmt.Errorf("daemon: listen %s: %w", bindPath, err))
	}
	if unixListener, ok := ln.(*net.UnixListener); ok {
		unixListener.SetUnlinkOnClose(false)
	}
	_ = os.Chmod(bindPath, 0o600)
	d.ln = ln
	return ln, bindPath, nil
}

func (d *Daemon) runPublishEndpoint(handoff bool, bindPath string, releaseHandoff func()) error {
	if handoff {
		return d.runTakeOverEndpoint(bindPath, releaseHandoff)
	}
	d.sockInfo, _ = os.Stat(d.socketPath)
	if err := d.writePidFile(); err != nil {
		_ = d.ln.Close()
		d.ln = nil
		_ = d.cleanupUnpublishedEndpoint()
		return fmt.Errorf("daemon: mandatory PID publication: %w", err)
	}
	return nil
}

func (d *Daemon) runPublishFailure(err error) error {
	if errors.Is(err, errNoPredecessor) {
		d.exitNoPredecessor()
		return ErrHandoffNoPredecessor
	}
	return err
}

func (d *Daemon) runTakeOverEndpoint(bindPath string, releaseHandoff func()) error {
	err := d.takeOver(bindPath)
	if err != nil {
		_ = d.ln.Close()
		d.ln = nil
		_ = os.Remove(bindPath)
	}
	releaseHandoff()
	if err != nil {
		if errors.Is(err, errNoPredecessor) {
			return err
		}
		if errors.Is(err, ErrHandoffKept) {
			return err
		}
		return handoffAbort(!errors.Is(err, errPredecessorStopping), fmt.Errorf("daemon: handoff: %w", err))
	}
	fmt.Fprintf(os.Stderr, "daemon: took over %s\n", d.socketPath)
	return nil
}

func (d *Daemon) runStartWorkers(sigCh <-chan os.Signal) {
	d.deferredDone = make(chan struct{})
	deferredMigrations := func() {
		defer close(d.deferredDone)
		handoffSetupHook()
		if d.database != nil {
			_ = d.database.RunDeferredMigrations(context.Background())
		}
	}

	go d.handleSignals(sigCh)
	d.startIdleWatch()
	d.startBackgroundWatchers()
	d.startImageWatch()
	d.startFleetHooks()
	d.startFleetManage()
	d.startFleetHeartbeat()
	d.startFleetAutoEnroll()
	go func() {
		deferredMigrations()
		d.drainPendingAudit()
		d.startPendingRedrain()
	}()
}

func armDebugFramesFromEnv() {
	debugframe.SetEnabled(debugframe.EnabledFromEnv(os.Getenv))
	if debugframe.Enabled() {
		fmt.Fprintln(os.Stderr, "daemon: SSG_DEBUG_ENABLED=1 — emitting debug frames (ssg debug follow)")
	}
}

func applyResourceLimits() {
	if rlCfg, rlErr := resourcelimit.Load(); rlErr == nil {
		rlApplied := resourcelimit.Apply(rlCfg)
		if rlCfg.MemoryLimitMB > 0 || rlCfg.CPUPercent > 0 {
			fmt.Fprintf(os.Stderr,
				"daemon: resource limits applied — memoryLimitMB=%d (soft GC target) cpuPercent=%d effectiveGOMAXPROCS=%d/%d\n",
				rlApplied.MemoryLimitMB, rlApplied.CPUPercent,
				rlApplied.EffectiveGOMAXPROCS, rlApplied.NumCPU)
		}
	}
}

func (d *Daemon) serve(ln net.Listener) {
	for {
		conn, err := ln.Accept()
		if err != nil {
			if d.stopOnce.Load() {
				return
			}
			d.live.connectionErrors.Add(1)
			continue
		}
		d.touchRequest()

		d.admitMu.Lock()
		if d.shuttingDown {
			d.admitMu.Unlock()
			_ = conn.Close()
			continue
		}
		d.connWG.Add(1)
		d.admitMu.Unlock()

		if len(d.sem) >= cap(d.sem) {
			d.logQueueSaturation()
		}
		go func(c net.Conn) {
			defer d.connWG.Done()
			d.sem <- struct{}{}
			defer func() { <-d.sem }()
			defer func() {
				if r := recover(); r != nil {
					fmt.Fprintf(os.Stderr, "daemon: recovered panic in connection handler: %v\n", r)
					_ = c.Close()
				}
			}()
			d.handleConn(c)
		}(conn)
	}
}

const connQueueWarnThrottle = 5 * time.Second

func (d *Daemon) logQueueSaturation() {
	now := time.Now().UnixNano()
	last := d.lastQueueWarnAt.Load()
	if now-last < int64(connQueueWarnThrottle) {
		return
	}
	if !d.lastQueueWarnAt.CompareAndSwap(last, now) {
		return
	}
	fmt.Fprintf(os.Stderr,
		"daemon: eval concurrency pool saturated (%d/%d in flight) — new connections are queuing; sustained saturation risks kernel accept-backlog drops under further load\n",
		len(d.sem), cap(d.sem))
}

func (d *Daemon) handleConn(conn net.Conn) {
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(connDeadline))

	lr := &io.LimitedReader{R: conn, N: wire.MaxRequestBytes + 1}
	br := connReaderPool.Get().(*bufio.Reader)
	br.Reset(lr)
	line, err := br.ReadBytes('\n')
	br.Reset(nil)
	connReaderPool.Put(br)
	if err != nil && len(line) == 0 {
		d.live.countConnReadError(err)
		return
	}
	if len(line) > wire.MaxRequestBytes {
		d.respond(conn, &wire.EvalResult{Decision: wire.Block, Reason: "Input exceeds 1MB limit"})
		return
	}

	var req reqIn
	if json.Unmarshal(trimNL(line), &req) != nil {
		d.respond(conn, &wire.EvalResult{Decision: wire.Block, Reason: "malformed request"})
		return
	}

	if req.Cmd != "" {
		d.handleCmd(conn, &req)
		return
	}
	d.handleEval(conn, &req)
}

type ruleLoadOutcome int

const (
	ruleLoadSuccess ruleLoadOutcome = iota
	ruleLoadTransient
	ruleLoadPermanent
)

func isTransientDBError(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "database is locked") ||
		strings.Contains(msg, "sqlite_busy") ||
		strings.Contains(msg, "busy") ||
		strings.Contains(msg, "locked")
}

func (d *Daemon) loadRulesIntoSidecar(atStartup bool) ruleLoadOutcome {
	return d.loadRulesIntoSidecarCtx(context.Background(), atStartup)
}

func (d *Daemon) loadRulesIntoSidecarCtx(ctx context.Context, atStartup bool) ruleLoadOutcome {
	if d.database == nil || d.loader == nil {
		d.degraded.StoreReason(true, wire.ReasonRuleLoadFailed)
		return ruleLoadPermanent
	}
	verb := "reloaded"
	if atStartup {
		verb = "loaded"
	}
	dbRules, outcome, ok := d.loadRulesIntoSidecarList(ctx)
	if !ok {
		return outcome
	}
	dbRules = guardrails.ApplyToRules(dbRules)
	enabledRules := loadRulesCountEnabled(dbRules)
	d.rulesLoaded.Store(int64(len(dbRules)))
	d.rulesEnabled.Store(int64(enabledRules))

	push, loaded := d.loadRulesIntoSidecarPush(dbRules)
	if !loaded {
		return ruleLoadPermanent
	}
	d.live.recordLoad(atStartup, time.Now(), push.loadReport)
	return d.loadRulesIntoSidecarClassify(dbRules, enabledRules, verb, push)
}

func loadRulesCountEnabled(dbRules []db.Rule) int {
	enabledRules := 0
	for _, rule := range dbRules {
		if rule.Enabled != 0 {
			enabledRules++
		}
	}
	return enabledRules
}

func (d *Daemon) loadRulesIntoSidecarList(ctx context.Context) (dbRules []db.Rule, outcome ruleLoadOutcome, ok bool) {
	d.loadBaseline.Store(d.readBaselineSnap(ctx))
	if d.onListRules != nil {
		d.onListRules(ctx)
	}
	dbRules, err := d.database.ListRules(ctx)
	if err == nil && d.injectListErr != nil {
		err = d.injectListErr()
	}
	if err != nil {
		if isTransientDBError(err) || ctx.Err() != nil {
			return nil, d.noteTransientRuleLoad("list rules for load_rules", err, ctx.Err() != nil), false
		}
		d.resetTransientStreak()
		d.armRetry.Store(false)
		d.degraded.StoreReason(true, wire.ReasonRuleLoadFailed)
		fmt.Fprintf(os.Stderr, "daemon: DEGRADED — list rules for load_rules: %v (continuing without native rules)\n", err)
		return nil, ruleLoadPermanent, false
	}
	d.resetTransientStreak()
	d.armRetry.Store(false)
	return dropBuiltinIDRules(dbRules), ruleLoadSuccess, true
}

func dropBuiltinIDRules(rows []db.Rule) []db.Rule {
	n := 0
	for _, r := range rows {
		if wire.IsBuiltinBlockID(r.ID) {
			n++
		}
	}
	if n == 0 {
		return rows
	}
	kept := make([]db.Rule, 0, len(rows)-n)
	for _, r := range rows {
		if wire.IsBuiltinBlockID(r.ID) {
			fmt.Fprintf(os.Stderr, "daemon: ignoring rule %q: its id uses a reserved built-in block prefix\n", r.ID)
			continue
		}
		kept = append(kept, r)
	}
	return kept
}

type ruleLoadPush struct {
	serErr            error
	loadReport        *goengine.RuleLoadReport
	coversAll         bool
	serErrCoverageGap bool
	usingGoEngine     bool
}

func (d *Daemon) loadRulesIntoSidecarPush(dbRules []db.Rule) (push ruleLoadPush, loaded bool) {
	wireBytes, wireStrTableStart, ruleMeta, coversAll, serErr := serialize.BuildWire(dbRules)
	serErrCoverageGap := serErr != nil
	if serErr != nil {
		ruleMeta = make([]engine.RuleMeta, len(dbRules))
		wireBytes = nil
		wireStrTableStart = 0
		coversAll = true
	}
	push = ruleLoadPush{coversAll: coversAll, serErr: serErr, serErrCoverageGap: serErrCoverageGap}
	if goAdapter, ok := d.loader.(*goengine.GoEvalAdapter); ok {
		push.usingGoEngine = true
		rep, err := goAdapter.Engine().LoadRulesWithReport(dbRules, ruleMeta, coversAll)
		if err != nil {
			d.degraded.StoreReason(true, wire.ReasonRuleLoadFailed)
			fmt.Fprintf(os.Stderr, "daemon: DEGRADED — go engine load rules: %v\n", err)
			return push, false
		}
		push.loadReport = &rep
	} else {
		if err := d.loader.LoadRules(wireBytes, wireStrTableStart, ruleMeta, coversAll); err != nil {
			d.degraded.StoreReason(true, wire.ReasonRuleLoadFailed)
			fmt.Fprintf(os.Stderr, "daemon: DEGRADED — go engine load rules: %v\n", err)
			return push, false
		}
	}
	return push, true
}

func (d *Daemon) loadRulesIntoSidecarClassify(dbRules []db.Rule, enabledRules int, verb string, push ruleLoadPush) ruleLoadOutcome {
	incompleteCoverage := !push.usingGoEngine && (!push.coversAll || push.serErrCoverageGap)
	degraded := incompleteCoverage || enabledRules == 0
	d.loadRulesLatchDegraded(enabledRules, incompleteCoverage)
	d.loadRulesLogCoverage(dbRules, enabledRules, verb, incompleteCoverage, push)
	if degraded {
		return ruleLoadPermanent
	}
	d.hasLKG.Store(true)
	return ruleLoadSuccess
}

func (d *Daemon) loadRulesLatchDegraded(enabledRules int, incompleteCoverage bool) {
	switch {
	case enabledRules == 0:
		d.degraded.StoreReason(true, wire.ReasonZeroRules)
	case incompleteCoverage:
		d.degraded.StoreReason(true, wire.ReasonIncompleteCoverage)
	default:
		d.degraded.Store(false)
	}
}

func (d *Daemon) loadRulesLogCoverage(dbRules []db.Rule, enabledRules int, verb string, incompleteCoverage bool, push ruleLoadPush) {
	if enabledRules == 0 {
		fmt.Fprintf(os.Stderr, "daemon: DEGRADED — %s zero effective enabled rules into Go engine; evals fall open\n", verb)
	} else if incompleteCoverage {
		fmt.Fprintf(os.Stderr, "daemon: DEGRADED — %s rules with a BuildWire serialization gap (rule silently dropped): %v\n", verb, push.serErr)
	} else if push.usingGoEngine && (!push.coversAll || push.serErrCoverageGap) {
		excludedIDs := serialize.ExcludedRuleIDs(dbRules)
		fmt.Fprintf(os.Stderr, "daemon: informational — %s %d rule(s) with a wire-format (retired native-sidecar) compat gap; Go engine still enforces them directly (not degraded): %v\n",
			verb, len(excludedIDs), excludedIDs)
	}
	fmt.Fprintf(os.Stderr, "daemon: %s %d rules (%d enabled) into Go engine (covers_all=%v)\n",
		verb, len(dbRules), enabledRules, push.coversAll)
}

func (d *Daemon) noteTransientRuleLoad(what string, err error, timeout bool) ruleLoadOutcome {
	now := time.Now()
	if d.transientRetryStartedAt.Load() == 0 {
		d.transientRetryStartedAt.Store(now.UnixNano())
	}
	var streakElapsed time.Duration
	prevFail := d.lastFailAt.Swap(now.UnixNano())
	if timeout {
		d.timeoutStallNs.Add(int64(d.reloadCheckBoundOrDefault()))
	} else {
		var gap time.Duration
		if prevFail != 0 {
			gap = min(now.Sub(time.Unix(0, prevFail)), transientReloadRetryThrottle+d.reloadCheckBoundOrDefault())
		}
		d.busyStallNs.Add(int64(max(gap, 0)))
	}
	streakElapsed = time.Duration(d.timeoutStallNs.Load() + d.busyStallNs.Load())
	d.streakFromTimeout.Store(timeout)
	degraded, reason, budgetExhausted := classifyTransientRuleLoad(d.hasLKG.Load(), streakElapsed)
	if budgetExhausted {
		d.resetTransientStreak()
		d.armRetry.Store(true)
		d.degraded.StoreReason(degraded, reason)
		fmt.Fprintf(os.Stderr, "daemon: DEGRADED — rule load retry budget exhausted: %v\n", err)
		return ruleLoadPermanent
	}
	if degraded {
		d.degraded.StoreReason(degraded, reason)
	}
	fmt.Fprintf(os.Stderr, "daemon: transient — %s: %v (will retry)\n", what, err)
	return ruleLoadTransient
}

func (d *Daemon) resetTransientStreak() {
	d.transientRetryStartedAt.Store(0)
	d.timeoutStallNs.Store(0)
	d.busyStallNs.Store(0)
	d.lastFailAt.Store(0)
}

func dbFileMTime() int64 {
	fi, err := os.Stat(config.DBPath())
	if err != nil {
		return 0
	}
	return fi.ModTime().UnixNano()
}

const reloadStatThrottle = 200 * time.Millisecond

const transientReloadRetryThrottle = 3 * time.Second

const ruleLoadTransientRetryBudget = 10 * transientReloadRetryThrottle

func classifyTransientRuleLoad(hasLKG bool, streakElapsed time.Duration) (degraded bool, reason string, budgetExhausted bool) {
	if streakElapsed >= ruleLoadTransientRetryBudget {
		return true, wire.ReasonRuleLoadFailed, true
	}
	if hasLKG {
		return false, "", false
	}
	return true, wire.ReasonRuleLoadTransient, false
}

type baselineSnap struct {
	dv   int64
	fp   string
	dvOK bool
	fpOK bool
}

func (d *Daemon) readBaselineSnap(ctx context.Context) *baselineSnap {
	snap := &baselineSnap{}
	if dv, err := d.database.DataVersion(ctx); err == nil {
		snap.dv, snap.dvOK = dv, true
	}
	if fp, err := d.database.RulesFingerprint(ctx); err == nil {
		snap.fp, snap.fpOK = fp, true
	}
	return snap
}

func (d *Daemon) stampReloadBaseline() {
	d.stampReloadBaselineCtx(context.Background())
}

func (d *Daemon) stampReloadBaselineCtx(ctx context.Context) {
	if d.database == nil {
		return
	}
	if snap := d.loadBaseline.Swap(nil); snap != nil {
		if snap.dvOK {
			d.dbDataVersion.Store(snap.dv)
		}
		if snap.fpOK {
			d.rulesFingerprint.Store(snap.fp)
		}
		return
	}
	if dv, err := d.database.DataVersion(ctx); err == nil {
		d.dbDataVersion.Store(dv)
	}
	if fp, err := d.database.RulesFingerprint(ctx); err == nil {
		d.rulesFingerprint.Store(fp)
	}
}

func (d *Daemon) maybeReload() {
	now, ok := d.claimReloadCheck()
	if !ok {
		return
	}
	d.reloadCheck(now)
}

const reloadEvalWait = 100 * time.Millisecond

const reloadCheckTimeout = 5 * time.Second

const reloadStampTimeout = time.Second

func (d *Daemon) reloadCheckBoundOrDefault() time.Duration {
	if d.reloadCheckBound > 0 {
		return d.reloadCheckBound
	}
	return reloadCheckTimeout
}

func (d *Daemon) reloadStallAfterOrDefault() time.Duration {
	if d.reloadStallAfter > 0 {
		return d.reloadStallAfter
	}
	return ruleLoadTransientRetryBudget
}

func (d *Daemon) rulesCheckStalled() bool {
	started := d.reloadStartedAt.Load()
	return started != 0 && time.Since(time.Unix(0, started)) > d.reloadStallAfterOrDefault()
}

func (d *Daemon) maybeReloadBounded() {
	now, ok := d.claimReloadCheck()
	if !ok {
		return
	}
	if !d.reloadInFlight.CompareAndSwap(false, true) {
		return
	}
	d.reloadStartedAt.Store(time.Now().UnixNano())
	done := make(chan struct{})
	d.reloadWG.Add(1)
	go func() {
		defer d.reloadWG.Done()
		defer close(done)
		defer func() {
			d.reloadStartedAt.Store(0)
			d.reloadInFlight.Store(false)
		}()
		defer func() {
			if r := recover(); r != nil {
				fmt.Fprintf(os.Stderr, "daemon: recovered panic in rules check: %v\n", r)
			}
		}()
		if d.stopOnce.Load() {
			return
		}
		if d.onReloadCheck != nil {
			d.onReloadCheck()
		}
		d.reloadCheck(now)
	}()
	timer := time.NewTimer(reloadEvalWait)
	defer timer.Stop()
	select {
	case <-done:
	case <-timer.C:
	}
}

func (d *Daemon) waitReloadChecks() {
	done := make(chan struct{})
	go func() {
		d.reloadWG.Wait()
		close(done)
	}()
	timer := time.NewTimer(d.reloadCheckBoundOrDefault() + time.Second)
	defer timer.Stop()
	select {
	case <-done:
	case <-timer.C:
		fmt.Fprintf(os.Stderr, "daemon: shutdown: a rules check did not end within %v; closing the database under it\n", d.reloadCheckBoundOrDefault()+time.Second)
	}
}

func (d *Daemon) claimReloadCheck() (int64, bool) {
	if d.database == nil || d.loader == nil {
		return 0, false
	}
	now := time.Now().UnixNano()
	last := d.reloadCheckAt.Load()
	if now-last < int64(reloadStatThrottle) {
		return 0, false
	}
	if !d.reloadCheckAt.CompareAndSwap(last, now) {
		return 0, false
	}
	return now, true
}

func (d *Daemon) reloadCheck(now int64) {
	ctx, cancel := context.WithTimeout(context.Background(), d.reloadCheckBoundOrDefault())
	defer cancel()
	rc := &reloadCheckState{d: d, ctx: ctx}
	defer func() { d.reloadStalled.Store(rc.timedOut) }()

	dv, retryDue, skip := d.reloadCheckPrefilter(rc, now)
	if skip {
		return
	}

	d.reloadMu.Lock()
	defer d.reloadMu.Unlock()
	if d.stopOnce.Load() {
		return
	}

	if !retryDue && d.reloadCheckConfirm(rc, dv) {
		return
	}

	if retry, loadTimedOut := d.reloadCheckLoad(ctx); retry {
		rc.timedOut = loadTimedOut
		return
	}
	d.stampReloadBaselineCtx(ctx)
}

type reloadCheckState struct {
	d        *Daemon
	ctx      context.Context
	timedOut bool
}

func (rc *reloadCheckState) timeout(err error) bool {
	if err == nil || rc.ctx.Err() == nil {
		return false
	}
	rc.timedOut = true
	rc.d.noteReloadTimeout(err)
	return true
}

func (d *Daemon) reloadCheckPrefilter(rc *reloadCheckState, now int64) (dv int64, retryDue, skip bool) {
	dv, dvErr := d.database.DataVersion(rc.ctx)
	if dvErr == nil && d.streakFromTimeout.CompareAndSwap(true, false) {
		d.lastReloadAttempt.Store(0)
	}
	retryDue = d.reloadRetryPending.Load() &&
		now-d.lastReloadAttempt.Load() >= int64(transientReloadRetryThrottle)
	if !retryDue && dvErr == nil && dv == d.dbDataVersion.Load() {
		return dv, retryDue, true
	}
	if rc.timeout(dvErr) {
		return dv, retryDue, true
	}
	return dv, retryDue, false
}

func (d *Daemon) reloadCheckConfirm(rc *reloadCheckState, dv int64) bool {
	dv2, err2 := d.database.DataVersion(rc.ctx)
	if err2 == nil && dv2 == d.dbDataVersion.Load() {
		return true
	}
	if rc.timeout(err2) {
		return true
	}
	fp, err3 := d.database.RulesFingerprint(rc.ctx)
	if err3 == nil {
		if prev, _ := d.rulesFingerprint.Load().(string); fp == prev {
			d.dbDataVersion.Store(dv)
			return true
		}
	}
	return rc.timeout(err3)
}

func (d *Daemon) reloadCheckLoad(ctx context.Context) (retry, loadTimedOut bool) {
	d.lastReloadAttempt.Store(time.Now().UnixNano())
	outcome := d.loadRulesIntoSidecarCtx(ctx, false)
	loadTimedOut = outcome != ruleLoadSuccess && ctx.Err() != nil
	retry = d.armRetry.Swap(false) || outcome == ruleLoadTransient || loadTimedOut
	d.reloadRetryPending.Store(retry)
	return retry, loadTimedOut
}

func (d *Daemon) noteReloadTimeout(err error) {
	d.lastReloadAttempt.Store(time.Now().UnixNano())
	d.noteTransientRuleLoad("rules check", err, true)
	d.reloadRetryPending.Store(true)
}

func (d *Daemon) forceReload() bool {
	if d.database == nil || d.loader == nil {
		return false
	}
	d.reloadMu.Lock()
	defer d.reloadMu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), d.reloadCheckBoundOrDefault())
	defer cancel()
	d.lastReloadAttempt.Store(time.Now().UnixNano())
	outcome := d.loadRulesIntoSidecarCtx(ctx, false)
	loadTimedOut := outcome != ruleLoadSuccess && ctx.Err() != nil
	retry := d.armRetry.Swap(false) || outcome == ruleLoadTransient || loadTimedOut
	d.reloadRetryPending.Store(retry)
	if retry {
		return false
	}
	sctx, scancel := context.WithTimeout(context.Background(), reloadStampTimeout)
	defer scancel()
	d.stampReloadBaselineCtx(sctx)
	return true
}

func (d *Daemon) handleEval(conn net.Conn, req *reqIn) {
	if d.evalRejectRequest(conn, req) {
		return
	}

	input := req.Input
	if len(input) == 0 {
		input = json.RawMessage("{}")
	}

	tr := d.beginEvalTrace(req.Tool, input)
	tr.mark(debugframe.StageParse, debugframe.ResultOK)

	ac := req.agentContext()
	ac.StreamLive = d.streamLive()
	evalInput := wire.InjectAgentContext(input, ac)

	d.maybeReloadBounded()

	govMode := mode.Effective()

	if d.evalAgentBudget(conn, req, input, &tr) {
		return
	}

	start := time.Now()
	res := d.evalMatchStage(req, evalInput, govMode, &tr)
	if govMode != mode.Off {
		res = d.evalOverlayStage(req, input, evalInput, res)
	}
	mode.Apply(res, govMode)
	res.DurationNs = time.Since(start).Nanoseconds()
	res.Degraded, res.DegradedReason = d.isDegradedWithReason(req.Client)

	if govMode != mode.Off {
		d.evalCountToday()
	}

	if govMode != mode.Off {
		res = hook.RewriteInvisibleCharAsk(req.Tool, input, res)
	}

	tr.rule(res.RuleID)
	tr.mark(debugframe.StageDecide, debugframe.ResultOK)

	d.evalRecordCounters(res, govMode)

	d.evalWriteAudit(req, input, res, &tr)

	if res.Decision == wire.Ask {
		if d.recordAskApproval(req, res, input) {
			res.AskRecorded = true
		} else {
			res = withAskMarker(res)
		}
	}

	tr.mark(debugframe.StageRespond, debugframe.ResultOK)
	d.finishEvalTrace(&tr, res.Decision)

	d.respond(conn, res)
}

func (d *Daemon) evalRejectRequest(conn net.Conn, req *reqIn) bool {
	if req.ProtocolVersion != "" {
		if want := majorMinor(d.version); want != "" && req.ProtocolVersion != want {
			d.respond(conn, &wire.EvalResult{
				Decision: wire.Block,
				Reason:   fmt.Sprintf("ssg version mismatch: hook is %s, daemon is %s", req.ProtocolVersion, want),
			})
			return true
		}
	}
	if req.Tool == "" {
		d.respond(conn, &wire.EvalResult{Decision: wire.Block, Reason: "missing tool"})
		return true
	}
	return d.evalRefuseStale(conn)
}

func (d *Daemon) evalAgentBudget(conn net.Conn, req *reqIn, input json.RawMessage, tr *evalTrace) bool {
	deny, budgetReason := agentbudget.CheckWrite(req.Tool, input)
	if !deny {
		return false
	}
	res := &wire.EvalResult{
		Decision:   wire.Block,
		RuleID:     wire.RuleIDGuardAgentBudget,
		Reason:     budgetReason,
		SourceFile: "agent-budget (native guard)",
	}
	tr.rule("agent-budget")
	tr.mark(debugframe.StageDecide, debugframe.ResultOK)
	d.evals.Add(1)
	d.blocked.Add(1)
	if d.audit != nil {
		d.audit.Write(engine.AuditEntry{
			Tool:      req.Tool,
			Input:     input,
			RuleID:    wire.RuleIDGuardAgentBudget,
			Decision:  wire.Block,
			Reason:    budgetReason,
			Source:    "daemon",
			Client:    req.Client,
			SessionID: req.sessionID(),
			Adapter:   wire.AdapterOrigin(req.Adapter),
		})
	}
	tr.mark(debugframe.StageAudit, debugframe.ResultOK)
	tr.mark(debugframe.StageRespond, debugframe.ResultOK)
	d.finishEvalTrace(tr, wire.Block)
	d.respond(conn, res)
	return true
}

func (d *Daemon) evalMatchStage(req *reqIn, evalInput json.RawMessage, govMode string, tr *evalTrace) *wire.EvalResult {
	var res *wire.EvalResult
	if govMode != mode.Off && d.eval != nil {
		if r, matched, err := d.evalForRequest(req, evalInput); err != nil {
			fmt.Fprintf(os.Stderr, "daemon: eval error: %v\n", err)
			tr.fail(debugframe.StageMatch, "EvalError", err.Error())
			tr.mark(debugframe.StageMatch, debugframe.ResultError)
		} else if matched {
			res = r
			d.live.countGuardBlock(r)
			tr.rule(r.RuleID)
			tr.mark(debugframe.StageMatch, debugframe.ResultOK)
		} else {
			tr.mark(debugframe.StageMatch, debugframe.ResultSkip)
		}
	} else {
		tr.mark(debugframe.StageMatch, debugframe.ResultSkip)
	}
	if res == nil {
		res = &wire.EvalResult{Decision: wire.Allow}
	}
	return res
}

func (d *Daemon) evalOverlayStage(req *reqIn, input, evalInput json.RawMessage, res *wire.EvalResult) *wire.EvalResult {
	res = d.applySessionOverlay(req, evalInput, res)
	if res.Decision == wire.Allow && jevassist.Enabled() {
		res = jevassist.Apply(res, jevassist.ResolveKey(), req.Tool, input)
	}
	return res
}

func (d *Daemon) evalCountToday() {
	today := startOfLocalDay(time.Now())
	if d.evalDay.Load() != today {
		d.evalDay.Store(today)
		d.evalsToday.Store(0)
	}
	d.evalsToday.Add(1)
}

func (d *Daemon) evalRecordCounters(res *wire.EvalResult, govMode string) {
	d.evals.Add(1)
	switch res.Decision {
	case wire.Block:
		d.blocked.Add(1)
	case wire.Force:
		d.forced.Add(1)
	}

	d.latencyHist.observe(res.Decision, float64(res.DurationNs)/1e6)
	d.ruleOutcomes.observe(res.RuleID, res.Decision)
	d.recordEvalLatency(res.DurationNs, govMode)
}

func (d *Daemon) evalWriteAudit(req *reqIn, input json.RawMessage, res *wire.EvalResult, tr *evalTrace) {
	if d.audit != nil {
		d.audit.Write(engine.AuditEntry{
			Tool:       req.Tool,
			Input:      input,
			RuleID:     res.RuleID,
			Decision:   res.Decision,
			Reason:     res.Reason,
			DurationNs: res.DurationNs,
			Source:     "daemon",
			Client:     req.Client,
			SessionID:  req.sessionID(),
			Adapter:    wire.AdapterOrigin(req.Adapter),
		})
		tr.mark(debugframe.StageAudit, debugframe.ResultOK)
	} else {
		tr.mark(debugframe.StageAudit, debugframe.ResultSkip)
	}
}

func startOfLocalDay(t time.Time) int64 {
	y, m, d := t.Date()
	return time.Date(y, m, d, 0, 0, 0, 0, t.Location()).Unix()
}

func (d *Daemon) handleCmd(conn net.Conn, req *reqIn) {
	switch req.Cmd {
	case "metrics":
		d.handleCmdMetrics(conn)
	case "eval_observability":
		d.respondJSON(conn, d.evalObservabilityJSON())
	case "shutdown":
		d.handleCmdShutdown(conn, req)
	case "reload_rules":
		reloaded := d.forceReload()
		d.respondJSON(conn, map[string]any{
			"ok":            true,
			"reloaded":      reloaded,
			"rules_enabled": d.rulesEnabled.Load(),
		})
	case "handoff":
		d.handleHandoff(conn, req)
	case "debug":
		d.handleCmdDebug(conn, req)
	case "debug_uris":
		d.respondJSON(conn, map[string]any{"ok": true, "uris": listDebugURIs()})
	default:
		d.respondJSON(conn, map[string]any{"ok": true})
	}
}

func (d *Daemon) handleCmdMetrics(conn net.Conn) {
	degraded, degradedReason := d.isDegradedWithReason("")
	snap := map[string]any{
		"ok":              true,
		"version":         d.version,
		"ssg_version":     d.version,
		"build_id":        selfBuildIDIfReady(),
		"uptime_ms":       time.Since(d.startedAt).Milliseconds(),
		"pid":             os.Getpid(),
		"evals":           d.evals.Load(),
		"evals_total":     d.evals.Load(),
		"blocked":         d.blocked.Load(),
		"forced":          d.forced.Load(),
		"native":          d.eval != nil,
		"degraded":        degraded,
		"degraded_reason": degradedReason,
		"rules_enabled":   d.rulesEnabled.Load(),
	}
	d.addSelfMetrics(snap)
	d.addImageMetrics(snap)
	d.respondJSON(conn, snap)
}

func (d *Daemon) handleCmdShutdown(conn net.Conn, req *reqIn) {
	record, err := readDaemonPIDRecord(d.pidPath)
	if err != nil || d.owner == nil || !d.owner.verify() ||
		req.Nonce == "" || req.Nonce != d.owner.record.Nonce ||
		record.PID != os.Getpid() || record.Nonce != d.owner.record.Nonce {
		d.respondJSON(conn, map[string]any{"ok": false, "error": "unauthenticated shutdown"})
		return
	}
	d.respondJSON(conn, map[string]any{
		"ok": true, "stopping": true, "nonce": d.owner.record.Nonce, "pid": os.Getpid(),
	})
	go func() {
		time.Sleep(25 * time.Millisecond)
		d.shutdown()
	}()
}

func (d *Daemon) handleCmdDebug(conn net.Conn, req *reqIn) {
	if req.URI == "" {
		d.respondJSON(conn, debugErrorEnvelope{
			OK: false,
			Error: "debug: missing uri — expected {\"__cmd\":\"debug\",\"uri\":\"ssg://...\"}. " +
				"Known URIs: " + debugKnownURIHint(),
		})
		return
	}
	d.respondJSON(conn, d.resolveDebugURI(req.URI, debugResolveOpts{
		Since: req.Since, Lens: req.Lens, Limit: req.Limit,
	}))
}

func debugKnownURIHint() string {
	listing := listDebugURIs()
	parts := make([]string, 0, len(listing))
	for _, l := range listing {
		parts = append(parts, l.URI)
	}
	return strings.Join(parts, ", ")
}

func (d *Daemon) isDegraded() bool {
	degraded, _ := d.isDegradedWithReason("")
	return degraded
}

func (d *Daemon) isDegradedWithReason(client string) (bool, string) {
	if d.eval == nil {
		return true, wire.ReasonEvaluatorUnavailable
	}
	if dz, ok := d.eval.(interface{ Disabled() bool }); ok && dz.Disabled() {
		return true, wire.ReasonEvaluatorUnavailable
	}
	if strings.EqualFold(strings.TrimSpace(client), "codex") {
		return true, wire.ReasonSourceIncomplete
	}
	if degraded, reason := d.degraded.Get(); degraded {
		return degraded, reason
	}
	if d.rulesCheckStalled() {
		return true, wire.ReasonRuleLoadFailed
	}
	return false, ""
}

func (d *Daemon) respond(conn net.Conn, res *wire.EvalResult) {
	if res.Decision == "" {
		res.Decision = wire.Allow
	}
	build := res.DaemonBuild
	if build == nil {
		build = d.daemonBuild()
	}
	d.respondJSON(conn, struct {
		*wire.EvalResult
		Degraded    bool              `json:"degraded"`
		DaemonBuild *wire.DaemonBuild `json:"daemon_build,omitempty"`
	}{EvalResult: res, Degraded: res.Degraded, DaemonBuild: build})
}

const (
	connReaderSize    = 4096
	replyBufPoolLimit = 64 << 10
)

var connReaderPool = sync.Pool{
	New: func() any { return bufio.NewReaderSize(nil, connReaderSize) },
}

type replyEncoder struct {
	buf bytes.Buffer
	enc *json.Encoder
}

var replyEncoderPool = sync.Pool{
	New: func() any {
		r := &replyEncoder{}
		r.enc = json.NewEncoder(&r.buf)
		return r
	},
}

func (d *Daemon) respondJSON(conn net.Conn, v any) {
	r := replyEncoderPool.Get().(*replyEncoder)
	r.buf.Reset()
	if err := r.enc.Encode(v); err != nil {
		r.buf.Reset()
		replyEncoderPool.Put(r)
		return
	}
	_, _ = conn.Write(r.buf.Bytes())
	if r.buf.Cap() > replyBufPoolLimit {
		return
	}
	r.buf.Reset()
	replyEncoderPool.Put(r)
}

var daemonDialFn = config.DialDaemon

const socketProbeTimeout = 500 * time.Millisecond

func (d *Daemon) socketProbe() (config.SocketState, string) {
	return config.ProbeDialClassWith(daemonDialFn, d.socketPath, socketProbeTimeout)
}

func (d *Daemon) socketAlreadyLive() bool {
	st, _ := d.socketProbe()
	return st != config.SocketDead
}

func (d *Daemon) socketAccepts() bool {
	st, _ := d.socketProbe()
	return st == config.SocketLive
}

var (
	daemonSocketGraceWindow = 3 * time.Second
	daemonSocketGracePoll   = 150 * time.Millisecond
)

func (d *Daemon) socketStillLiveAfterGrace() bool {
	deadline := time.Now().Add(daemonSocketGraceWindow)
	for {
		if !d.socketAccepts() {
			return false
		}
		if !time.Now().Before(deadline) {
			return true
		}
		time.Sleep(daemonSocketGracePoll)
	}
}

func (d *Daemon) acquireOrAdopt() (*daemonOwnershipLease, bool, error) {
	owner, err := acquireDaemonOwnership(d.socketPath)
	if err == nil {
		return owner, false, nil
	}
	if d.socketStillLiveAfterGrace() {
		fmt.Fprintln(os.Stderr, "daemon: an owned daemon is already listening; exiting")
		return nil, true, nil
	}
	owner, err = acquireDaemonOwnership(d.socketPath)
	if err == nil {
		return owner, false, nil
	}
	var live *ownershipLiveOwnerError
	if !errors.As(err, &live) {
		return nil, false, fmt.Errorf("daemon: endpoint ownership unavailable: %w", err)
	}
	deadline := time.Now().Add(daemonSocketGraceWindow)
	for {
		if d.socketAccepts() {
			fmt.Fprintf(os.Stderr, "daemon: already running (pid %d) and answering on %s; exiting\n", live.pid, d.socketPath)
			return nil, true, nil
		}
		owner, err = acquireDaemonOwnership(d.socketPath)
		if err == nil {
			return owner, false, nil
		}
		if !errors.As(err, &live) {
			return nil, false, fmt.Errorf("daemon: endpoint ownership unavailable: %w", err)
		}
		if !time.Now().Before(deadline) {
			return nil, false, fmt.Errorf("daemon: endpoint ownership unavailable: %w; endpoint %s is not reachable", err, d.socketPath)
		}
		time.Sleep(daemonSocketGracePoll)
	}
}

type daemonPIDStatus uint8

const (
	daemonPIDStale daemonPIDStatus = iota
	daemonPIDLive
	daemonPIDUnknown
)

type daemonPIDRecord struct {
	PID        int
	Version    string
	Executable string
	Workspace  string
	Birth      string
	Nonce      string
	Cwd        string
}

func regularPathExists(path string) (bool, error) {
	_, err := os.Lstat(path)
	if err == nil {
		return true, nil
	}
	if os.IsNotExist(err) {
		return false, nil
	}
	return false, err
}

func readDaemonPIDRecord(path string) (daemonPIDRecord, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return daemonPIDRecord{}, err
	}
	lines := strings.Split(strings.TrimSpace(string(raw)), "\n")
	if len(lines) < 3 {
		return daemonPIDRecord{}, errors.New("incomplete daemon PID record")
	}
	pid, err := strconv.Atoi(strings.TrimSpace(lines[0]))
	if err != nil || pid <= 0 {
		return daemonPIDRecord{}, errors.New("invalid daemon PID")
	}
	record := daemonPIDRecord{
		PID:        pid,
		Version:    strings.TrimSpace(lines[1]),
		Executable: strings.TrimSpace(lines[2]),
	}
	if err := parseDaemonPIDMetadata(&record, lines[3:]); err != nil {
		return daemonPIDRecord{}, err
	}
	if !daemonPIDRecordComplete(record) {
		return daemonPIDRecord{}, errors.New("incomplete daemon PID identity")
	}
	return record, nil
}

func parseDaemonPIDMetadata(record *daemonPIDRecord, metadataLines []string) error {
	seen := map[string]bool{}
	for _, metadata := range metadataLines {
		key, value, ok := strings.Cut(metadata, "=")
		if !ok || key == "" || seen[key] {
			return errors.New("invalid or duplicate daemon PID metadata")
		}
		seen[key] = true
		switch key {
		case "workspace":
			record.Workspace = value
		case "birth":
			record.Birth = value
		case "nonce":
			record.Nonce = value
		case "cwd":
			record.Cwd = value
		case "startedMs":
		default:
			return fmt.Errorf("unknown daemon PID metadata %q", key)
		}
	}
	return nil
}

func daemonPIDRecordComplete(record daemonPIDRecord) bool {
	return record.Version != "" && record.Executable != "" && record.Workspace != "" &&
		record.Birth != "" && validOwnershipNonce(record.Nonce) && record.Cwd != ""
}

func (d *Daemon) pidFileDaemonStatus() daemonPIDStatus {
	record, err := readDaemonPIDRecord(d.pidPath)
	if err != nil {
		if os.IsNotExist(err) {
			return daemonPIDStale
		}
		return daemonPIDUnknown
	}
	if record.Workspace != config.WorkspaceHash() {
		return daemonPIDUnknown
	}
	return classifyProcessIdentity(record.PID, record.Birth, record.Workspace, record.Cwd, record.Executable)
}

func (d *Daemon) writePidFile() error {
	record, err := d.daemonPIDRecordForWrite()
	if err != nil {
		return err
	}
	content := fmt.Sprintf("%d\n%s\n%s\nworkspace=%s\nbirth=%s\nnonce=%s\ncwd=%s\n",
		record.PID, record.Version, record.Executable, record.Workspace, record.Birth, record.Nonce, record.Cwd)
	tmp, err := os.CreateTemp(filepath.Dir(d.pidPath), ".daemon-pid-*")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	defer os.Remove(tmpPath) //nolint:errcheck -- best-effort cleanup
	if err := fillDaemonPIDTemp(tmp, content); err != nil {
		return err
	}
	if err := daemonAtomicReplacePIDFile(tmpPath, d.pidPath); err != nil {
		return err
	}
	if err := syncOwnershipDirectory(filepath.Dir(d.pidPath)); err != nil {
		return err
	}
	published, err := readDaemonPIDRecord(d.pidPath)
	if err != nil || published != record {
		return errors.New("PID record verification failed after publication")
	}
	return nil
}

func (d *Daemon) daemonPIDRecordForWrite() (daemonPIDRecord, error) {
	if d.owner == nil || !d.owner.verify() {
		return daemonPIDRecord{}, errors.New("endpoint ownership is not held")
	}
	exe, err := os.Executable()
	if err != nil || exe == "" {
		return daemonPIDRecord{}, fmt.Errorf("resolve executable: %w", err)
	}
	birth, ok := processBirthToken(os.Getpid())
	if !ok || birth == "" {
		return daemonPIDRecord{}, errors.New("process birth token unavailable")
	}
	cwd, err := os.Getwd()
	if err != nil || cwd == "" {
		return daemonPIDRecord{}, fmt.Errorf("resolve cwd: %w", err)
	}
	return daemonPIDRecord{
		PID: os.Getpid(), Version: d.version, Executable: exe,
		Workspace: config.WorkspaceHash(), Birth: birth,
		Nonce: d.owner.record.Nonce, Cwd: cwd,
	}, nil
}

func fillDaemonPIDTemp(tmp *os.File, content string) error {
	if _, err := tmp.WriteString(content); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	return tmp.Close()
}

func (d *Daemon) cleanupStaleEndpoint() error {
	if err := d.cleanupStaleVerify(); err != nil {
		return err
	}
	if !d.owner.verify() {
		return errors.New("endpoint ownership changed before socket cleanup")
	}
	if err := removeIfPresent(d.socketPath); err != nil {
		return err
	}
	if !d.owner.verify() {
		return errors.New("endpoint ownership changed before PID cleanup")
	}
	return removeIfPresent(d.pidPath)
}

func (d *Daemon) cleanupStaleVerify() error {
	if d.owner == nil || !d.owner.verify() {
		return errors.New("endpoint ownership changed")
	}
	if exists, err := regularPathExists(d.pidPath); err != nil {
		return err
	} else if exists && d.pidFileDaemonStatus() != daemonPIDStale {
		return errors.New("PID identity is not verifiably stale")
	}
	return nil
}

func removeIfPresent(path string) error {
	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

func (d *Daemon) cleanupUnpublishedEndpoint() error {
	if d.owner == nil || !d.owner.verify() || d.ln != nil {
		return errors.New("cannot clean unpublished endpoint without closed listener ownership")
	}
	if d.pidRecordHasNonce(false) {
		return errors.New("PID record belongs to a different owner")
	}
	if err := removeIfPresent(d.socketPath); err != nil {
		return err
	}
	if !d.owner.verify() {
		return errors.New("endpoint ownership changed during unpublished cleanup")
	}
	if d.pidRecordHasNonce(true) {
		return removeIfPresent(d.pidPath)
	}
	return nil
}

func (d *Daemon) pidRecordHasNonce(same bool) bool {
	existing, err := readDaemonPIDRecord(d.pidPath)
	return err == nil && (existing.Nonce == d.owner.record.Nonce) == same
}

func (d *Daemon) installLegacySymlink() {
	legacy := config.LegacySocketPath()
	if legacy == d.socketPath {
		return
	}
	if config.SocketMayBeLive(legacy) {
		return
	}
	tmp := fmt.Sprintf("%s.tmp-%d-%d", legacy, os.Getpid(), legacySymlinkTmpSeq.Add(1))
	_ = os.Remove(tmp)
	if err := os.Symlink(d.socketPath, tmp); err != nil {
		return
	}
	if err := os.Rename(tmp, legacy); err != nil {
		_ = os.Remove(tmp)
	}
}

var legacySymlinkTmpSeq atomic.Uint64

var legacySymlinkReconcileInterval = 30 * time.Second

func (d *Daemon) watchLegacySymlink() {
	d.watchLegacySymlinkEvery(legacySymlinkReconcileInterval)
}

func (d *Daemon) watchLegacySymlinkEvery(interval time.Duration) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for range ticker.C {
		if d.stopOnce.Load() {
			return
		}
		d.installLegacySymlink()
	}
}

var signalNotifyChan = func() chan os.Signal {
	ch := make(chan os.Signal, 1)
	signal.Notify(ch, os.Interrupt, syscall.SIGTERM)
	return ch
}

func (d *Daemon) handleSignals(ch <-chan os.Signal) {
	<-ch
	d.onSignal()
}

func (d *Daemon) onSignal() {
	d.shutdown()
	d.awaitShutdown()
	osExit(0)
}

const parentServeWatchInterval = 500 * time.Millisecond

func (d *Daemon) watchParentServe() {
	if !config.IsMAS() {
		return
	}
	raw := os.Getenv("SSG_SERVE_PID")
	if raw == "" {
		return
	}
	servePID, err := strconv.Atoi(strings.TrimSpace(raw))
	if err != nil || servePID <= 0 {
		return
	}
	ticker := time.NewTicker(parentServeWatchInterval)
	defer ticker.Stop()
	for range ticker.C {
		if d.stopOnce.Load() {
			return
		}
		if procSignalable(servePID) {
			continue
		}
		if liveServePIDFromFile() > 0 {
			continue
		}
		fmt.Fprintln(os.Stderr, "daemon: parent ssg serve gone (MAS) — shutting down (App Review 2.4.5(iii))")
		d.onSignal()
		return
	}
}

func liveServePIDFromFile() int {
	data, err := os.ReadFile(config.ServePidPath())
	if err != nil {
		return 0
	}
	first := strings.SplitN(strings.TrimSpace(string(data)), "\n", 2)[0]
	pid, err := strconv.Atoi(strings.TrimSpace(first))
	if err != nil || pid <= 0 {
		return 0
	}
	if !procSignalable(pid) {
		return 0
	}
	return pid
}

func (d *Daemon) shutdown() {
	if !d.stopOnce.CompareAndSwap(false, true) {
		return
	}
	defer d.shutdownDone.Store(true)
	d.cancelFleetHeartbeat()
	d.cancelFleetAutoEnroll()
	d.shutdownCloseHealListeners()
	if d.ln != nil {
		_ = d.ln.Close()
		d.ln = nil
	}
	d.shutdownReleaseOwner()

	d.admitMu.Lock()
	d.shuttingDown = true
	d.admitMu.Unlock()
	d.connWG.Wait()
	d.waitReloadChecks()

	d.waitFleetAutoEnroll()
	d.waitFleetHeartbeat()
	d.stopFleetPublisher()
	d.stopFleetManage()
	d.stopRulesAutoApply()
	d.stopAuditProtect()

	d.shutdownCloseSubsystems()
}

func (d *Daemon) shutdownCloseHealListeners() {
	d.healMu.Lock()
	for _, hl := range d.healLns {
		_ = hl.Close()
	}
	d.healLns = nil
	d.healMu.Unlock()
}

func (d *Daemon) shutdownReleaseOwner() {
	if d.owner != nil && d.owner.verify() {
		d.shutdownRemoveOwnedArtifacts()
		d.shutdownRemoveLegacySymlink()
		_ = d.owner.release()
		d.owner = nil
	}
}

func (d *Daemon) shutdownRemoveOwnedArtifacts() {
	if record, err := readDaemonPIDRecord(d.pidPath); err == nil &&
		record.PID == os.Getpid() && record.Nonce == d.owner.record.Nonce {
		_ = os.Remove(d.socketPath)
		d.removeOwnBuildSidecar()
		if d.owner.verify() {
			_ = os.Remove(d.pidPath)
		}
	}
}

func (d *Daemon) shutdownRemoveLegacySymlink() {
	if legacy := config.LegacySocketPath(); legacy != d.socketPath {
		if target, err := os.Readlink(legacy); err == nil && target == d.socketPath {
			_ = os.Remove(legacy)
		}
	}
}

func (d *Daemon) shutdownCloseSubsystems() {
	if d.eval != nil {
		d.eval.Shutdown()
	}
	if d.audit != nil {
		d.audit.Shutdown()
	}
	if d.database != nil {
		_ = d.database.Close()
	}
}

type reqIn struct {
	Cmd               string          `json:"__cmd"`
	Nonce             string          `json:"nonce"`
	Tool              string          `json:"tool"`
	Input             json.RawMessage `json:"input"`
	PID               int             `json:"pid"`
	Client            string          `json:"client"`
	Adapter           string          `json:"adapter"`
	ProtocolVersion   string          `json:"protocol_version"`
	SessionID         string          `json:"session_id"`
	SessionIDCamel    string          `json:"sessionId"`
	AskMode           string          `json:"ask_mode"`
	TerminalSessionID string          `json:"terminal_session_id"`

	AgentID   string `json:"agent_id"`
	AgentType string `json:"agent_type"`
	SeatRole  string `json:"seat_role"`
	SeatID    string `json:"seat_id"`

	Cwd string `json:"cwd"`

	URI   string `json:"uri"`
	Since string `json:"since"`
	Lens  string `json:"lens"`
	Limit *int   `json:"limit"`
}

func (d *Daemon) streamLive() bool {
	if d.streamLiveFn != nil {
		return d.streamLiveFn()
	}
	return wire.StreamLive(filepath.Join(config.Dir(), wire.StreamLiveFile))
}

func (r *reqIn) agentContext() wire.AgentContext {
	return wire.AgentContext{AgentID: r.AgentID, AgentType: r.AgentType, SeatRole: r.SeatRole, SeatID: r.SeatID}
}

func (r *reqIn) sessionID() string {
	if r.SessionID != "" {
		return r.SessionID
	}
	return r.SessionIDCamel
}

func trimNL(b []byte) []byte {
	for len(b) > 0 && (b[len(b)-1] == '\n' || b[len(b)-1] == '\r') {
		b = b[:len(b)-1]
	}
	return b
}

func majorMinor(v string) string {
	parts := strings.SplitN(v, ".", 3)
	if len(parts) < 2 {
		return ""
	}
	return parts[0] + "." + parts[1]
}

func orStr(s, d string) string {
	if s != "" {
		return s
	}
	return d
}

var (
	fleetRestartInput     = lifecycle.CurrentRestartInput
	fleetRestartExitDelay = time.Second
	waitForPredecessorMax = 30 * time.Second
)

func (d *Daemon) startFleetHooks() {
	exe, _ := os.Executable()
	fleetmanage.SetHost(fleetmanage.HostInfo{Version: d.version, ExecPath: exe, StartedAt: d.startedAt})
	fleetmanage.SetRestartFunc(d.fleetRestart)
	d.startFleetPublisher()
}

func (d *Daemon) fleetRestart(_ context.Context) error {
	plan := lifecycle.PlanRestart(fleetRestartInput())
	switch plan.Action {
	case lifecycle.RestartExit:
		fleetHBLogf("restart: exit %d, the supervisor (%s) starts the new process", lifecycle.ExitRestart, plan.Supervisor)
		go func() {
			time.Sleep(fleetRestartExitDelay)
			d.shutdown()
			osExit(lifecycle.ExitRestart)
		}()
		return nil
	case lifecycle.RestartSuccessor:
		if err := lifecycle.StartSuccessor(plan); err != nil {
			return fmt.Errorf("start the successor: %w", err)
		}
		fleetHBLogf("restart: a successor started")
		if plan.ExitAfterSpawn {
			go func() {
				time.Sleep(fleetRestartExitDelay)
				d.shutdown()
				osExit(0)
			}()
		}
		return nil
	}
	return errors.New("restart_unsupported")
}

func (d *Daemon) startFleetPublisher() {
	cfg, err := fleetmanage.ReadFleetConfig(fleetmanage.DefaultStateDir())
	if err != nil {
		fleetHBLogf("warn: fleet.json ignored (the publisher stays off): %v", err)
		return
	}
	if !cfg.PublisherActive() {
		return
	}
	stop := fleetpublish.Start(context.Background(), fleetpublish.Options{
		Client:       d.fleetManager().Env().HTTP,
		Sources:      cfg.Publisher.Sources,
		RulesetID:    cfg.Publisher.RulesetID,
		Logf:         fleetHBLogf,
		SSGVersion:   d.version,
		Debounce:     fleetPublisherDebounce,
		PollInterval: fleetPublisherPoll,
	})
	d.fleetPubMu.Lock()
	old := d.fleetPubStop
	d.fleetPubStop = stop
	d.fleetPubCfg = *cfg.Publisher
	d.fleetPubMu.Unlock()
	if old != nil {
		old()
	}
}

func (d *Daemon) stopFleetPublisher() {
	d.fleetPubMu.Lock()
	stop := d.fleetPubStop
	d.fleetPubStop = nil
	d.fleetPubCfg = fleetmanage.PublisherConfig{}
	d.fleetPubMu.Unlock()
	if stop != nil {
		stop()
	}
}

func waitForPredecessor() {
	raw := strings.TrimSpace(os.Getenv(lifecycle.WaitPIDEnv))
	if raw == "" {
		return
	}
	_ = os.Unsetenv(lifecycle.WaitPIDEnv)
	pid, err := strconv.Atoi(raw)
	if err != nil || pid <= 0 || pid == os.Getpid() {
		return
	}
	deadline := time.Now().Add(waitForPredecessorMax)
	for procSignalable(pid) && time.Now().Before(deadline) {
		time.Sleep(100 * time.Millisecond)
	}
}
