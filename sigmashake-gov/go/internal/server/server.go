package server

import (
	"context"
	"crypto/tls"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/config"
	"github.com/sigmashakeinc/ssg-go/internal/configguard"
	"github.com/sigmashakeinc/ssg-go/internal/db"
	"github.com/sigmashakeinc/ssg-go/internal/operators"
	"github.com/sigmashakeinc/ssg-go/internal/originwatch"
	"github.com/sigmashakeinc/ssg-go/internal/otelexport"
	"github.com/sigmashakeinc/ssg-go/internal/releasewatch"
	"github.com/sigmashakeinc/ssg-go/internal/rulesync"
	"github.com/sigmashakeinc/ssg-go/internal/spaota"
	"github.com/sigmashakeinc/ssg-go/internal/terminal"
)

const (
	defaultPort = 5599
	defaultBind = "127.0.0.1"

	shutdownTimeout = 10 * time.Second

	pendingSweepInterval = 1 * time.Minute
)

var servePortActual atomic.Int32

type Options struct {
	Port         int
	Bind         string
	Token        string
	Version      string
	Commit       string
	CommitUnix   int64
	TLSCertFile  string
	TLSKeyFile   string
	Ready        chan struct{}
	OriginWatch  *originwatch.Config
	ReleaseWatch *releasewatch.Config
}

type Server struct {
	opts             Options
	router           *Router
	hub              *SSEHub
	mu               sync.Mutex
	stopped          bool
	httpSv           *http.Server
	remoteSv         *http.Server
	remoteMu         sync.Mutex
	remoteStop       chan struct{}
	remoteDone       chan struct{}
	remoteDown       bool
	listener         net.Listener
	serveBootID      string
	metricsPoller    *metricsPoller
	auditChange      *auditChangePoller
	gateState        *gateStatePoller
	pendingSweeper   *pendingSweeper
	auditKeys        *auditKeyringLoop
	otelExporter     *otelexport.Exporter
	spaOTAPoller     *spaOTAPoller
	staggerLoop      *terminal.StaggerLoop
	rebalanceLoop    *terminal.RebalanceLoop
	usageWarm        *terminal.UsageWarmLoop
	originWatchStop  func()
	releaseWatchStop func()
	reexecGap        time.Duration
	bootSteps        string
	reexecFlushed    chan struct{}
	guardsDone       chan struct{}
	acceptStop       func()
	diskStop         func()
	scanStop         func()
	tokenRot         *tokenRotator
	keyFiles         *keyFileWriter
	post             postAcceptState
	discordPending   atomic.Bool
	connTrack        connTracker
	connTrace        reexecConnTrace
}

func startMemoryPathsScan() chan []configguard.ProtectedPath {
	ch := make(chan []configguard.ProtectedPath, 1)
	go func() { ch <- liveMemoryPathsFn() }()
	return ch
}

func startMemoryGuardBuild(dbh *db.DB, hub *SSEHub, version string, paths <-chan []configguard.ProtectedPath) chan *configguard.Watcher {
	ch := make(chan *configguard.Watcher, 1)
	go func() {
		ch <- configguard.NewLiveDomain(configguard.DomainMemory, dbh, hub, version, <-paths)
	}()
	return ch
}

func (r *Router) guardSessionActive(policy func() configguard.Policy) func() bool {
	return func() bool {
		lastEval := r.store.LastEvalMs()
		if lastEval == 0 {
			return false
		}
		pol := policy()
		windowMs := pol.SessionWindowMS
		if windowMs <= 0 {
			windowMs = 30000
		}
		return time.Now().UnixMilli()-lastEval < windowMs
	}
}

func ensureGuardIndexes(wg *sync.WaitGroup, dbh *db.DB) {
	if dbh == nil {
		return
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		if err := ensureConfigIntegrityIndexesFn(context.Background(), dbh); err != nil {
			fmt.Fprintf(os.Stderr, "server: configguard index ensure: %v (continuing)\n", err)
		}
	}()
}

func (s *Server) afterRulesWatch(r *Router) {
	s.afterAccept("new-tail", func(closed func() bool) func() {
		if closed() {
			return nil
		}
		rulesWatchStartFn(r)
		return r.stopRulesFSWatch
	}, nil)
}

var auditMaxRowIDFn = routerAuditMaxRowID

var openServerDBFn = openServerDB

var (
	newLiveConfigGuardFn           = configguard.NewLive
	liveMemoryPathsFn              = configguard.LiveMemoryPaths
	ensureConfigIntegrityIndexesFn = func(ctx context.Context, d *db.DB) error {
		return d.EnsureConfigIntegrityIndexes(ctx)
	}
	rulesWatchStartFn = (*Router).startRulesFSWatch
)

type bootClock struct {
	last  time.Time
	steps []string
}

func newBootClock() *bootClock { return &bootClock{last: time.Now()} }

func (b *bootClock) String() string { return strings.Join(b.steps, " ") }

func (b *bootClock) step(name string) {
	now := time.Now()
	b.steps = append(b.steps, fmt.Sprintf("%s=%.1fms", name, float64(now.Sub(b.last).Microseconds())/1000))
	b.last = now
}

type pendingSweeper struct {
	store    *Store
	interval time.Duration
	stopCh   chan struct{}
	stopOnce sync.Once
}

func newPendingSweeper(s *Store, interval time.Duration) *pendingSweeper {
	return &pendingSweeper{store: s, interval: interval, stopCh: make(chan struct{})}
}

func (p *pendingSweeper) Start() { go p.loop() }

func (p *pendingSweeper) Stop() { p.stopOnce.Do(func() { close(p.stopCh) }) }

func (p *pendingSweeper) loop() {
	ticker := time.NewTicker(p.interval)
	defer ticker.Stop()
	for {
		select {
		case <-p.stopCh:
			return
		case <-ticker.C:
			p.store.SweepExpiredPending(pendingApprovalTTL)
			p.store.SweepOrphanedChannels(pendingApprovalTTL)
		}
	}
}

var seedPluginsFn = seedAllPlugins

var reassertGuardModesFn = (*Router).reassertGuardModeRules

func seedAllPlugins(root string) {
	seedCorePlugins(root)
	seedFactoryPlugin(root)
	seedWorkspacePlugin(root)
	removeSeededAgentWorldPlugin(root)
	seedDiscordPlugin(root)
	seedAgentOSPlugin(root)
	seedAgenticPlugins(root)
}

func New(opts Options) *Server {
	serverNewDefaults(&opts)
	opStore := openOperatorsFn()
	tokenSupplied := opts.Token != ""
	tokenFromEnv := !tokenSupplied && ownerTokenFromEnv() != ""
	if opts.Token == "" {
		opts.Token = loadDashboardTokenWith(opStore)
	}
	boot := newBootClock()
	seedRoot := pluginsRoot()
	seedDone := make(chan struct{})
	go func() {
		defer close(seedDone)
		seedPluginsFn(seedRoot)
	}()
	hub := newSSEHub()
	memPathsCh := startMemoryPathsScan()
	routerCh := make(chan *Router, 1)
	go func() { routerCh <- newRouter(opts.Token, opts.Version, hub) }()

	dbh := openServerDBFn()
	boot.step("db")

	mgCh := startMemoryGuardBuild(dbh, hub, opts.Version, memPathsCh)

	cgw := newLiveConfigGuardFn(dbh, hub, opts.Version)
	boot.step("configguard-new")
	mgw := <-mgCh
	boot.step("memoryguard-new")

	r := <-routerCh
	r.commit, r.commitUnix = opts.Commit, opts.CommitUnix
	r.attachOperatorStore(opStore)
	r.pluginSeed = seedDone
	r.seedOwnerOrigin(detectTokenOrigin(tokenSupplied, tokenFromEnv, opts.Token))
	tokenHome := filepath.Dir(config.DashboardTokenPath())
	tokenRot := newTokenRotator(r.tokens, tokenHome)
	r.tokenRot = tokenRot
	r.sessions.handoffDir = sessionHandoffDirOf(tokenHome)
	r.sessions.expiry = config.DashboardSessionExpiry()
	r.restoreSessionHandoffAtBoot()
	keyFiles := startKeyFiles(r.tokens, tokenHome)
	boot.step("router+terminal")
	r.instance = dashboardTokenInstance(config.DashboardTokenPath())
	r.db = dbh
	r.startRBACAudit(dbh)
	r.approvalsRestorePending()
	r.store.SetRulesDir(resolveServerRulesDir())

	rulesWatchAfterAccept := rulesFSWatchAutoStartAllowed()
	boot.step("rules-dir+watch")

	r.configGuard = cgw
	r.configGuard.SetSessionActive(r.guardSessionActive(func() configguard.Policy { return r.configGuard.GetPolicy() }))
	r.memoryGuard = mgw
	r.memoryGuard.SetSessionActive(r.guardSessionActive(func() configguard.Policy { return r.memoryGuard.GetPolicy() }))
	r.wireGuardModeHooks()
	guardsDone := make(chan struct{})
	var guardsWG sync.WaitGroup
	guardsWG.Add(1)
	go func() {
		defer guardsWG.Done()
		reassertGuardModesFn(r, context.Background())
	}()
	ensureGuardIndexes(&guardsWG, dbh)
	startGuardBaselines(&guardsWG, r.configGuard, r.memoryGuard)
	go func() {
		guardsWG.Wait()
		close(guardsDone)
	}()
	boot.step("guards-start")

	mp := newMetricsPoller(r)
	mp.Start()
	boot.step("metrics-poller")

	acp := newAuditChangePoller(hub, auditMaxRowIDFn(r), auditChangeInterval)
	acp.newBursts = routerAuditNewBursts(r)
	r.auditSnap.enable()
	acp.onChange = func() {
		r.auditSnap.invalidate()
		r.ruleInboxValueNudge()
	}
	acp.pendingChanged = r.store.claimPendingChange
	r.startRuleInboxAutoOutsideTests()
	acp.Start()
	boot.step("audit-poller")

	r.startAnomalySamplerOutsideTests()
	boot.step("anomaly-sampler")

	r.startTokenomicsWarmOutsideTests()

	r.startTerminalHomeWarmOutsideTests()

	r.startHubWarmOutsideTests()

	r.startTerminalBundleWarmOutsideTests()

	r.startRulesWarmOutsideTests()

	r.startHostStatusWarmOutsideTests()

	r.startVoiceWarmOutsideTests()

	gsp := newGateStatePoller(hub, r.gateFeed(), gateStateInterval)
	gsp.Start()
	boot.step("gate-state")

	r.startEmergencyLoopOutsideTests()

	r.startPushOutsideTests()

	otelExp := otelexport.NewFromEnv(opts.Version, func() otelexport.Metrics {
		m := otelMetricsFromSnapshot(r.store.DaemonMetrics())
		if m.Ok {
			m.LatencyBoundsMs, m.LatencyByDecision, m.RuleOutcomes = otelEvalObservability()
		}
		return m
	})
	otelExp.Start()
	boot.step("otel")

	ps := newPendingSweeper(r.store, pendingSweepInterval)
	ps.Start()
	boot.step("pending-sweeper")

	sl, rl, uw := startClaudeLoopsOutsideTests(r.termHub, boot)

	originStop := startOriginWatch(hub, opts.OriginWatch)
	releaseStop := startReleaseWatch(hub, opts.ReleaseWatch)

	stopAccept := r.startAcceptEngine()
	boot.step("accept-engine")
	stopDisk := r.startDiskCleanup()
	boot.step("disk-cleanup")
	stopScan := r.startAutoScan()
	boot.step("auto-scan")
	bootID := resolveServeBootID()
	r.serveBootID = bootID
	r.reattach = newReattachLedger(r.termHub, bootID)
	r.healthSnap.prime(r)
	boot.step("boot-id+health")
	var auditKeys *auditKeyringLoop
	if !testing.Testing() {
		auditKeys = startServeAuditKeyring(func() { r.approvalsRestorePending() })
	}
	BootMark("new-end")
	srv := &Server{
		opts:           opts,
		router:         r,
		hub:            hub,
		serveBootID:    bootID,
		reexecFlushed:  make(chan struct{}, 1),
		guardsDone:     guardsDone,
		metricsPoller:  mp,
		auditChange:    acp,
		gateState:      gsp,
		pendingSweeper: ps,
		auditKeys:      auditKeys,
		otelExporter:   otelExp,
		staggerLoop:    sl,
		rebalanceLoop:  rl,
		usageWarm:      uw,
		acceptStop:     stopAccept,
		diskStop:       stopDisk,
		scanStop:       stopScan,
		tokenRot:       tokenRot,
		keyFiles:       keyFiles,

		originWatchStop:  originStop,
		releaseWatchStop: releaseStop,
	}

	if rulesWatchAfterAccept {
		srv.afterRulesWatch(r)
	}

	srv.bootSteps = boot.String()
	serverNewWireLifecycle(srv, r)

	if spaota.Enabled() {
		srv.spaOTAPoller = newSpaOTAPoller(hub)
		srv.spaOTAPoller.Start()
	}

	return srv
}

func serverNewDefaults(opts *Options) {
	if opts.Port == 0 {
		opts.Port = defaultPort
	}
	if opts.Bind == "" {
		opts.Bind = defaultBind
	}
}

func startClaudeLoopsOutsideTests(termHub *terminal.Hub, boot *bootClock) (*terminal.StaggerLoop, *terminal.RebalanceLoop, *terminal.UsageWarmLoop) {
	var sl *terminal.StaggerLoop
	if !testing.Testing() {
		sl = terminal.NewStaggerLoop()
		sl.Start()
	}
	boot.step("stagger")

	var rl *terminal.RebalanceLoop
	if !testing.Testing() {
		rl = terminal.NewRebalanceLoop(termHub)
		rl.Start()
	}
	boot.step("rebalance")

	var uw *terminal.UsageWarmLoop
	if !testing.Testing() {
		uw = terminal.NewUsageWarmLoop()
		uw.Start()
	}
	boot.step("usage-warm")
	return sl, rl, uw
}

func startGuardBaselines(wg *sync.WaitGroup, guards ...*configguard.Watcher) {
	for _, g := range guards {
		wg.Add(1)
		go func(g *configguard.Watcher) {
			defer wg.Done()
			g.Baseline(context.Background())
			g.Start()
		}(g)
	}
}

func serverNewWireLifecycle(srv *Server, r *Router) {
	r.shutdownFn = func() {
		go func() {
			time.Sleep(shutdownResponseFlushGrace)
			_ = srv.Shutdown()
			shutdownProcessExit(shutdownExitCode)
		}()
	}

	r.reexecFn = func(binaryPath string) {
		go func() {
			select {
			case <-srv.reexecFlushed:
			case <-time.After(shutdownResponseFlushGrace):
			}
			srv.runReexec(binaryPath)
		}()
	}
}

const originMainPushedEvent = "origin-main-pushed"

type originMainPushedPayload struct {
	SHA        string `json:"sha"`
	PrevSHA    string `json:"prevSha"`
	Source     string `json:"source"`
	DetectedAt string `json:"detectedAt"`
}

func originPushBroadcaster(hub *SSEHub) func(originwatch.Push) {
	return func(p originwatch.Push) {
		hub.Broadcast(originMainPushedEvent, originMainPushedPayload{
			SHA:        p.SHA,
			PrevSHA:    p.PrevSHA,
			Source:     string(p.Source),
			DetectedAt: p.DetectedAt.UTC().Format(time.RFC3339),
		})
	}
}

const releasePublishedEvent = "release-published"

type releasePublishedPayload struct {
	Product     string `json:"product"`
	Platform    string `json:"platform"`
	Version     string `json:"version"`
	PrevVersion string `json:"prevVersion"`
	DetectedAt  string `json:"detectedAt"`
}

func releaseBroadcaster(hub *SSEHub) func(releasewatch.Release) {
	return func(r releasewatch.Release) {
		hub.Broadcast(releasePublishedEvent, releasePublishedPayload{
			Product:     r.Product,
			Platform:    r.Platform,
			Version:     r.Version,
			PrevVersion: r.PrevVersion,
			DetectedAt:  r.DetectedAt.UTC().Format(time.RFC3339),
		})
	}
}

func releaseWatchOptedOut() bool {
	return os.Getenv("SSG_NO_UPDATE_CHECK") != "" || os.Getenv("SSG_MAS") == "1"
}

func startReleaseWatch(hub *SSEHub, cfg *releasewatch.Config) func() {
	var c releasewatch.Config
	if cfg != nil {
		c = *cfg
	} else {
		if testing.Testing() || releaseWatchOptedOut() {
			return nil
		}
		c.Sources = releasewatch.DefaultSources()
		c.StatePath = filepath.Join(rulesSigmashakeHome(), "release-watch.json")
	}
	c.OnRelease = releaseBroadcaster(hub)
	w, err := releasewatch.New(c)
	if err != nil {
		fmt.Fprintf(os.Stderr, "[serve] release watcher off: %v\n", err)
		return nil
	}
	return w.Start(context.Background())
}

func startOriginWatch(hub *SSEHub, cfg *originwatch.Config) func() {
	var c originwatch.Config
	if cfg != nil {
		c = *cfg
	} else {
		if testing.Testing() {
			return nil
		}
		root := ppb7FindMonorepoRoot()
		if root == "" {
			fmt.Fprintln(os.Stderr, "[serve] origin watcher off: monorepo root not found")
			return nil
		}
		c.Repo = root
	}
	c.OnPush = originPushBroadcaster(hub)
	w, err := originwatch.New(c)
	if err != nil {
		fmt.Fprintf(os.Stderr, "[serve] origin watcher off: %v\n", err)
		return nil
	}
	return w.Start(context.Background())
}

func (s *Server) runReexec(binaryPath string) {
	if s.router != nil {
		s.router.perf.cancelActive()
	}
	err := s.performReexec(binaryPath)
	if err == nil {
		return
	}
	fmt.Fprintf(os.Stderr, "[serve] reexec failed (continuing with current binary): %v\n", err)
	if s.router != nil {
		s.router.releaseReexecClaim()
	}
}

const shutdownResponseFlushGrace = 150 * time.Millisecond

const reexecPath = "/api/internal/reexec"

func (s *Server) flushSignal(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		next.ServeHTTP(w, req)
		if req.URL.Path != reexecPath {
			return
		}
		if f, ok := w.(http.Flusher); ok {
			f.Flush()
		}
		s.connTrack.release(connFromContext(req.Context()))
		select {
		case s.reexecFlushed <- struct{}{}:
		default:
		}
	})
}

var shutdownProcessExit = os.Exit

func (s *Server) Hub() *SSEHub { return s.hub }

func (s *Server) Store() *Store { return s.router.store }

func (s *Server) DB() *db.DB { return s.router.db }

func (s *Server) Token() string {
	if s.router != nil && s.router.tokens != nil {
		return s.router.ownerToken()
	}
	return s.opts.Token
}

var serveReadTimeout = 30 * time.Second

func (s *Server) Start() error {
	BootMark("start-entry")
	tlsCfg, err := LoadTLSConfig(s.opts.TLSCertFile, s.opts.TLSKeyFile)
	if err != nil {
		return err
	}
	bindHost := strings.TrimSuffix(strings.TrimPrefix(s.opts.Bind, "["), "]")
	addr := net.JoinHostPort(bindHost, strconv.Itoa(s.opts.Port))
	ln, err := adoptOrListen(addr)
	if err != nil {
		return fmt.Errorf("server: listen %s: %w", addr, err)
	}
	go adoptReexecWS()
	httpSv := &http.Server{
		Handler:      errlogMiddleware(s.flushSignal(s.connTrace.wrap(s.router, s.router.mux))),
		ReadTimeout:  serveReadTimeout,
		WriteTimeout: 0,
		IdleTimeout:  120 * time.Second,
		ErrorLog:     newHTTPErrorLogger(),
	}
	s.connTrack.attach(httpSv)
	if tlsCfg != nil {
		httpSv.TLSNextProto = map[string]func(*http.Server, *tls.Conn, http.Handler){}
	}
	if !s.publishListener(ln, httpSv) {
		return nil
	}
	servePortActual.Store(boundPort(ln, s.opts.Port))

	s.tokenRot.start()

	if privateBuild && !testing.Testing() {
		s.router.startAttestSocket()
	}

	_ = os.Unsetenv(envServeReexec)

	markReady()
	acceptAt := time.Now()
	s.connTrace.open(reexecBeginPeek, s.serveBootID, acceptAt)
	s.noteReexecGap(acceptAt)
	logBootSegments(acceptAt)
	ready := s.opts.Ready
	if ready != nil {
		close(ready)
	}
	s.beginPostAccept(acceptAt)

	go warmEmbeddedAssets()

	go wsrunRecoverJobs()

	serveLn := ln
	if tlsCfg != nil {
		serveLn = tls.NewListener(ln, tlsCfg)
	}
	if err := httpSv.Serve(serveLn); err != nil && err != http.ErrServerClosed {
		return fmt.Errorf("server: serve: %w", err)
	}
	return nil
}

func LoadTLSConfig(certFile, keyFile string) (*tls.Config, error) {
	if certFile == "" && keyFile == "" {
		return nil, nil
	}
	if certFile == "" || keyFile == "" {
		return nil, fmt.Errorf("server: tls: give both the certificate and the key file (got cert %q, key %q)", certFile, keyFile)
	}
	cert, err := tls.LoadX509KeyPair(certFile, keyFile)
	if err != nil {
		return nil, fmt.Errorf("server: tls: cannot load the certificate %q and key %q: %w", certFile, keyFile, err)
	}
	return &tls.Config{
		Certificates: []tls.Certificate{cert},
		MinVersion:   tls.VersionTLS13,
		NextProtos:   []string{"http/1.1"},
	}, nil
}

func (s *Server) publishListener(ln net.Listener, httpSv *http.Server) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.stopped {
		_ = ln.Close()
		return false
	}
	s.listener = ln
	s.httpSv = httpSv
	return true
}

func boundPort(ln net.Listener, fallback int) int32 {
	if ta, ok := ln.Addr().(*net.TCPAddr); ok && ta != nil && ta.Port > 0 {
		return int32(ta.Port)
	}
	return int32(fallback)
}

func (s *Server) noteReexecGap(acceptAt time.Time) {
	gap, ok := takeReexecGap(acceptAt)
	if !ok {
		return
	}
	s.reexecGap = gap
	fmt.Fprintf(os.Stderr, "serve: accepting after %d ms (reexec)\n", gap.Milliseconds())
	fmt.Fprintf(os.Stderr, "serve: New steps: %s\n", s.bootSteps)
}

func (r *Router) startAcceptEngine() func() {
	if testing.Testing() {
		return nil
	}
	return r.startAccept(nil)
}

func (s *Server) stopAcceptEngine() {
	if s.acceptStop != nil {
		s.acceptStop()
	}
}

func (s *Server) stopDiskCleanup() {
	if s.diskStop != nil {
		s.diskStop()
	}
}

func (s *Server) stopAutoScan() {
	if s.scanStop != nil {
		s.scanStop()
	}
}

func (s *Server) stopBackgroundPollers() {
	s.router.stopPush()
	s.router.stopAnomalySampler()
	s.router.stopRuleInboxAuto()
	if s.metricsPoller != nil {
		s.metricsPoller.Stop()
	}
	if s.auditChange != nil {
		s.auditChange.Stop()
	}
	if s.gateState != nil {
		s.gateState.Stop()
	}
	s.router.stopEmergencyLoop()
	if s.spaOTAPoller != nil {
		s.spaOTAPoller.Stop()
	}
	if s.staggerLoop != nil {
		s.staggerLoop.Stop()
	}
	if s.rebalanceLoop != nil {
		s.rebalanceLoop.Stop()
	}
	if s.usageWarm != nil {
		s.usageWarm.Stop()
	}
	if s.originWatchStop != nil {
		s.originWatchStop()
	}
	if s.releaseWatchStop != nil {
		s.releaseWatchStop()
	}
}

const snapshotStopWait = 3 * time.Second

func (s *Server) persistTerminalHub() {
	hub := s.router.termHub
	if hub == nil {
		return
	}
	if !hub.StopSnapshotLoopAndWait(snapshotStopWait) {
		fmt.Fprintln(os.Stderr, "server: terminal snapshot tick still running at shutdown (continuing)")
	}
	hub.HaltPreviews()
	hub.PersistAll()
	hub.StopPaneScopes()
}

func (s *Server) Shutdown() error {
	s.mu.Lock()
	s.stopped = true
	httpSv := s.httpSv
	s.closePostAccept()
	s.mu.Unlock()
	s.router.stopAttestSocket()
	s.router.stopAuthFlood()
	s.tokenRot.stop()
	s.keyFiles.stop()
	if s.router != nil {
		s.router.perf.close()
		s.router.termWS.closeForShutdown(terminalWSRestartWait.Get())
		s.router.reattach.flush(reattachFlushWait)
		drainTerminalLaunches(terminalLaunchDrainWait)
	}
	s.connTrace.closeNow(reattachFlushWait)
	s.hub.closeAll()
	wsrunKillAllJobs()
	s.stopPostAccept()
	s.clearDiscordPending()
	s.stopBackgroundPollers()
	s.stopAcceptEngine()
	s.stopDiskCleanup()
	s.stopAutoScan()
	if s.router != nil && s.router.pluginSeed != nil {
		<-s.router.pluginSeed
	}
	if s.pendingSweeper != nil {
		s.pendingSweeper.Stop()
	}
	s.auditKeys.Stop()
	if s.otelExporter != nil {
		s.otelExporter.Close()
	}
	if s.router != nil {
		s.shutdownRouterParts()
	}
	s.shutdownRemote()
	if httpSv == nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
	defer cancel()
	return httpSv.Shutdown(ctx)
}

func (s *Server) shutdownRouterParts() {
	if s.guardsDone != nil {
		<-s.guardsDone
	}
	if s.router.configGuard != nil {
		s.router.configGuard.Stop()
	}
	if s.router.memoryGuard != nil {
		s.router.memoryGuard.Stop()
	}
	s.router.stopRulesFSWatch()
	s.router.stopTokenomics(tokenomicsStopWait)
	s.router.shutdownEvalClient()
	s.router.chatbridge.shutdown()
	s.persistTerminalHub()
	s.router.stopLiveWatch()
	s.router.stopRBACAudit()
	if s.router.db != nil {
		_ = s.router.db.Close()
	}
}

func loadDashboardToken() string {
	return loadDashboardTokenWith(nil)
}

func ownerTokenFromEnv() string {
	env := os.Getenv("SSG_DASHBOARD_TOKEN")
	if env == "disable" {
		return ""
	}
	return env
}

func loadDashboardTokenWith(ops *operators.Store) string {
	env := os.Getenv("SSG_DASHBOARD_TOKEN")
	if env != "" && env != "disable" {
		return env
	}
	testMode := os.Getenv("BUN_TEST") != "" || os.Getenv("NODE_ENV") == "test"
	if env == "disable" || testMode {
		reason := authOffReason(ops, time.Now())
		if reason == "" {
			return ""
		}
		logAuthOffRefused(reason)
	}
	return loadOrGenerateToken(config.DashboardTokenPath())
}

func loadOrGenerateToken(tokenPath string) string {
	rec, _ := config.DashTokenAt(tokenPath).LoadOrGenerate()
	return rec.Token
}

type dashboardTokenFile = config.DashTokenRecord

func writeDashboardTokenFile(tokenPath string, file dashboardTokenFile) error {
	return config.DashTokenAt(tokenPath).Write(file)
}

func dashboardTokenInstance(tokenPath string) string {
	rec, err := config.DashTokenAt(tokenPath).Read()
	if err != nil {
		return ""
	}
	return rec.Instance
}

func tokenParentDir(p string) string {
	d := filepath.Dir(p)
	if d == "" {
		return "."
	}
	return d
}

func openServerDB() *db.DB {
	d, err := db.Open(config.DBPath())
	if err != nil {
		return nil
	}
	if !testing.Testing() {
		d.EnsureAuditRuleIndexesAsync()
		d.EnsureWALMaintenanceAsync()
	}
	return d
}

func otelMetricsFromSnapshot(snap *DaemonMetricsSnapshot) otelexport.Metrics {
	if snap == nil {
		return otelexport.Metrics{Ok: false}
	}
	return otelexport.Metrics{
		Ok:       true,
		Version:  snap.SSGVersion,
		UptimeMs: snap.UptimeMs,
		Evals:    snap.EvalsTotal,
		Blocked:  snap.Decisions.Block,
		Forced:   snap.Decisions.Force,
		Native:   snap.NativeEngine.LibLoaded,
		Degraded: snap.Degraded,
	}
}

func otelEvalObservability() ([]float64, map[string]otelexport.LatencyHistogram, map[string]map[string]int64) {
	snap := queryDaemonEvalObservability()
	if snap == nil {
		return nil, nil, nil
	}

	bounds := otelFloat64Slice(snap["eval_latency_bounds_ms"])
	byDecision := otelLatencyByDecision(snap["eval_latency_by_decision"])
	ruleOutcomes := otelRuleOutcomes(snap["rule_outcomes"])

	return bounds, byDecision, ruleOutcomes
}

func otelLatencyByDecision(v any) map[string]otelexport.LatencyHistogram {
	raw, ok := v.(map[string]any)
	if !ok {
		return nil
	}
	var byDecision map[string]otelexport.LatencyHistogram
	for decision, v := range raw {
		obj, ok := v.(map[string]any)
		if !ok {
			continue
		}
		count, _ := obj["count"].(float64)
		sumMs, _ := obj["sum_ms"].(float64)
		if byDecision == nil {
			byDecision = make(map[string]otelexport.LatencyHistogram, len(raw))
		}
		byDecision[decision] = otelexport.LatencyHistogram{
			Count:   int64(count),
			SumMs:   sumMs,
			Buckets: otelInt64Slice(obj["bucket_counts"]),
		}
	}
	return byDecision
}

func otelRuleOutcomes(v any) map[string]map[string]int64 {
	raw, ok := v.(map[string]any)
	if !ok {
		return nil
	}
	var ruleOutcomes map[string]map[string]int64
	for ruleID, v := range raw {
		decs, ok := v.(map[string]any)
		if !ok {
			continue
		}
		byDec := make(map[string]int64, len(decs))
		for decision, n := range decs {
			nf, _ := n.(float64)
			byDec[decision] = int64(nf)
		}
		if ruleOutcomes == nil {
			ruleOutcomes = make(map[string]map[string]int64, len(raw))
		}
		ruleOutcomes[ruleID] = byDec
	}
	return ruleOutcomes
}

func otelFloat64Slice(v any) []float64 {
	arr, ok := v.([]any)
	if !ok {
		return nil
	}
	out := make([]float64, 0, len(arr))
	for _, x := range arr {
		f, ok := x.(float64)
		if !ok {
			return nil
		}
		out = append(out, f)
	}
	return out
}

func otelInt64Slice(v any) []int64 {
	arr, ok := v.([]any)
	if !ok {
		return nil
	}
	out := make([]int64, 0, len(arr))
	for _, x := range arr {
		f, ok := x.(float64)
		if !ok {
			return nil
		}
		out = append(out, int64(f))
	}
	return out
}

func resolveServerRulesDir() string {
	dir := rulesync.ProjectRulesDir()
	if rulesync.TouchesFleetRootResolved(dir) {
		rulesDirFleetWarnOnce(dir)
		return config.Path("rules")
	}
	return dir
}

var rulesDirFleetWarned sync.Map

func rulesDirFleetWarnOnce(dir string) {
	if _, seen := rulesDirFleetWarned.LoadOrStore(dir, true); seen {
		return
	}
	fmt.Fprintf(os.Stderr, "server: rules dir %s is the fleet rules root, inside it, or a parent of it; using the home rules dir\n", dir)
}
