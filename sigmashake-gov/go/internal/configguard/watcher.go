package configguard

import (
	"context"
	"fmt"
	"os"
	"sync"
	"sync/atomic"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/config"
	"github.com/sigmashakeinc/ssg-go/internal/db"
)

const pruneInterval = 6 * time.Hour

var DefaultPollInterval = 5 * time.Second

const pollStatThrottle = 200 * time.Millisecond

type Broadcaster interface {
	Broadcast(event string, payload any)
}

type auditSink interface {
	logConfigGuard(ctx context.Context, path, oldHash, newHash string, dk DriftKind, sev Severity)
	logAction(ctx context.Context, action, path, oldHash, newHash string)
}

type Domain string

const (
	DomainConfig Domain = "config"
	DomainMemory Domain = "memory"
)

type Watcher struct {
	store   *store
	hub     Broadcaster
	audit   auditSink
	version string

	domain Domain

	catalogMu sync.Mutex
	catalog   []ProtectedPath

	autoDiscover bool

	mu        sync.Mutex
	baselines map[string]baseline

	enabled atomic.Bool

	modeMu       sync.Mutex
	mode         Mode
	onModeChange func(domain Domain, mode Mode)

	pollInterval time.Duration
	lastRediscNS atomic.Int64

	blobRoot string

	gitFimRoot string

	gitAvailable atomic.Bool
	gitInitOnce  sync.Once
	gitReady     atomic.Bool

	started     atomic.Bool
	stopOnce    sync.Once
	stopCh      chan struct{}
	doneCh      chan struct{}
	lastScanMs  atomic.Int64
	baselined   atomic.Bool
	scanCheckAt atomic.Int64

	policyMu sync.RWMutex
	policy   Policy

	sessionActive func() bool

	lastDriftMs map[string]int64

	lastPruneMs int64
}

func New(database *db.DB, hub Broadcaster, version string, catalog []ProtectedPath) *Watcher {
	return NewDomain(DomainConfig, database, hub, version, catalog)
}

func NewDomain(domain Domain, database *db.DB, hub Broadcaster, version string, catalog []ProtectedPath) *Watcher {
	if domain == "" {
		domain = DomainConfig
	}
	st := newStore(database, domain)
	w := &Watcher{
		store:        st,
		hub:          hub,
		audit:        newDBAuditSink(database),
		version:      version,
		domain:       domain,
		catalog:      catalog,
		baselines:    make(map[string]baseline),
		lastDriftMs:  make(map[string]int64),
		pollInterval: DefaultPollInterval,
		stopCh:       make(chan struct{}),
		doneCh:       make(chan struct{}),
		policy:       DefaultPolicy(domain),
	}
	w.enabled.Store(true)
	if p, err := LoadPolicy(domain, config.Home()); err == nil {
		w.policy = p
	}
	w.catalog = w.filterCatalog(w.catalog)
	return w
}

func NewLive(database *db.DB, hub Broadcaster, version string) *Watcher {
	w := New(database, hub, version, LiveConfigPaths())
	w.autoDiscover = true
	w.loadEnabledState()
	return w
}

func NewLiveDomain(domain Domain, database *db.DB, hub Broadcaster, version string, catalog []ProtectedPath) *Watcher {
	w := NewDomain(domain, database, hub, version, catalog)
	w.autoDiscover = true
	w.loadEnabledState()
	return w
}

func (w *Watcher) sseEvent() string {
	if w != nil && w.domain == DomainMemory {
		return "memory-integrity"
	}
	return "config-integrity"
}

func (w *Watcher) Domain() Domain {
	if w == nil || w.domain == "" {
		return DomainConfig
	}
	return w.domain
}

func (w *Watcher) SetPollInterval(d time.Duration) {
	if d < 50*time.Millisecond {
		d = 50 * time.Millisecond
	}
	w.pollInterval = d
}

func (w *Watcher) SetBlobRoot(dir string) { w.blobRoot = dir }

func (w *Watcher) SetPolicy(p Policy) {
	if w == nil {
		return
	}
	w.policyMu.Lock()
	w.policy = p
	w.policyMu.Unlock()
}

func (w *Watcher) GetPolicy() Policy {
	if w == nil {
		return DefaultPolicy(DomainConfig)
	}
	w.policyMu.RLock()
	p := w.policy
	w.policyMu.RUnlock()
	return p
}

func (w *Watcher) SetSessionActive(fn func() bool) {
	if w == nil {
		return
	}
	w.sessionActive = fn
}

func (w *Watcher) isSessionActive() bool {
	if w == nil || w.sessionActive == nil {
		return false
	}
	return w.sessionActive()
}

func (w *Watcher) filterCatalog(in []ProtectedPath) []ProtectedPath {
	w.policyMu.RLock()
	p := w.policy
	w.policyMu.RUnlock()

	out := make([]ProtectedPath, 0, len(in))
	for _, pp := range in {
		if p.ShouldWatch(pp.AbsPath, pp.Kind) {
			out = append(out, pp)
		}
	}
	return out
}

func worktreeKey(absPath, contentHash string, kind Kind) string {
	if contentHash == "" {
		return ""
	}
	if kind == KindMemory {
		return ""
	}
	base := absPath[lastSlash(absPath)+1:]
	return base + ":" + contentHash
}

func lastSlash(s string) int {
	for i := len(s) - 1; i >= 0; i-- {
		if s[i] == '/' {
			return i
		}
	}
	return -1
}

func (w *Watcher) domainDir() string {
	if w != nil && w.domain == DomainMemory {
		return "memoryguard"
	}
	return "configguard"
}

func (w *Watcher) blobDir() string {
	if w.blobRoot != "" {
		return w.blobRoot
	}
	return config.Path(w.domainDir(), "blobs")
}

func (w *Watcher) Baseline(ctx context.Context) int {
	persisted, _ := w.store.LoadBaselines(ctx)
	nowMs := time.Now().UnixMilli()

	w.ensureGitRepo()

	w.mu.Lock()
	defer w.mu.Unlock()

	present := make(map[string][]byte)

	rolledUpKeys := make(map[string]string)

	tracked := 0
	for _, pp := range w.catalog {
		snap := snapshotWithHash(pp.AbsPath)
		prev, hadPersisted := persisted[pp.AbsPath]

		b := baselineEntryFor(pp, snap, prev, hadPersisted, nowMs)

		w.baselineCapture(ctx, pp, b, present, rolledUpKeys)

		w.baselines[pp.AbsPath] = b
		tracked++
	}

	w.gitBaselineCommit(present)

	if tracked > 0 {
		w.baselined.Store(true)
	}
	w.lastScanMs.Store(nowMs)
	return tracked
}

func baselineEntryFor(pp ProtectedPath, snap fileSnapshot, prev baseline, hadPersisted bool, nowMs int64) baseline {
	b := baseline{
		Path:        pp.AbsPath,
		Kind:        pp.Kind,
		Harness:     pp.Harness,
		LastCheckAt: nowMs,
	}

	switch {
	case hadPersisted && persistedStillMatches(prev, snap):
		b = prev
		b.Kind = pp.Kind
		b.Harness = pp.Harness
		b.LastCheckAt = nowMs
		b.MTimeNS = snap.mtimeNS
		b.LastState = prev.State
	case hadPersisted && prev.State == statePresent && !persistedStillMatches(prev, snap):
		b = baselineEntryDrifted(pp, snap, prev, nowMs)
	case snap.exists:
		b.State = statePresent
		b.LastState = statePresent
		b.SHA256Baseline = snap.sha256
		b.SHA256Last = snap.sha256
		b.Size = snap.size
		b.Mode = snap.modeBits
		b.MTimeNS = snap.mtimeNS
		b.Status = statusOK
		b.CreatedAt = nowMs
	default:
		b.State = stateAbsent
		b.LastState = stateAbsent
		b.SHA256Baseline = ""
		b.SHA256Last = ""
		b.Status = statusOK
		b.CreatedAt = nowMs
	}
	return b
}

func baselineEntryDrifted(pp ProtectedPath, snap fileSnapshot, prev baseline, nowMs int64) baseline {
	b := prev
	b.Kind = pp.Kind
	b.Harness = pp.Harness
	b.LastCheckAt = nowMs
	b.Status = statusDrift
	if snap.exists {
		b.LastState = statePresent
		b.SHA256Last = snap.sha256
		b.Size = snap.size
		b.Mode = snap.modeBits
		b.MTimeNS = snap.mtimeNS
	} else {
		b.LastState = stateAbsent
		b.SHA256Last = ""
	}
	return b
}

func (w *Watcher) baselineCapture(ctx context.Context, pp ProtectedPath, b baseline, present map[string][]byte, rolledUpKeys map[string]string) {
	if b.State != statePresent || b.SHA256Baseline == "" {
		_ = w.store.UpsertBaseline(ctx, b)
		return
	}
	data, err := os.ReadFile(pp.AbsPath)
	if err != nil {
		_ = w.store.UpsertBaseline(ctx, b)
		return
	}
	if len(data) > hashMaxBytes {
		data = data[:hashMaxBytes]
	}
	wk := worktreeKey(pp.AbsPath, b.SHA256Baseline, pp.Kind)
	if wk != "" {
		if _, claimed := rolledUpKeys[wk]; claimed {
			return
		}
		rolledUpKeys[wk] = pp.AbsPath
	}
	w.writeBaselineBlob(b.SHA256Baseline, data)
	present[pp.AbsPath] = data
	_ = w.store.UpsertBaseline(ctx, b)
}

func persistedStillMatches(prev baseline, snap fileSnapshot) bool {
	if (prev.State == statePresent) != snap.exists {
		return false
	}
	if !snap.exists {
		return true
	}
	return prev.SHA256Baseline != "" && prev.SHA256Baseline == snap.sha256
}

func (w *Watcher) Start() {
	if !w.started.CompareAndSwap(false, true) {
		return
	}
	go w.loop()
}

func (w *Watcher) Stop() {
	if !w.started.Load() {
		return
	}
	w.stopOnce.Do(func() { close(w.stopCh) })
	<-w.doneCh
}

func (w *Watcher) loop() {
	defer close(w.doneCh)
	ticker := time.NewTicker(w.pollInterval)
	defer ticker.Stop()
	for {
		select {
		case <-w.stopCh:
			return
		case <-ticker.C:
			w.pollOnce()
		}
	}
}

func (w *Watcher) pollOnce() {
	defer func() {
		if r := recover(); r != nil {
			fmt.Fprintf(os.Stderr, "configguard: recovered panic in poll: %v\n", r)
		}
	}()
	ctx := context.Background()
	w.scanOnce(ctx)
	w.maybeRunPrune(ctx)
}

func (w *Watcher) maybeRunPrune(ctx context.Context) {
	nowMs := time.Now().UnixMilli()
	if w.lastPruneMs != 0 && nowMs-w.lastPruneMs < pruneInterval.Milliseconds() {
		return
	}
	w.lastPruneMs = nowMs

	w.policyMu.RLock()
	retDays := w.policy.RetentionDays
	w.policyMu.RUnlock()
	if retDays <= 0 {
		retDays = 90
	}

	cutoffMs := nowMs - int64(retDays)*86400_000
	n, err := w.store.PruneResolvedWarnings(ctx, cutoffMs)
	if err != nil {
		fmt.Fprintf(os.Stderr, "configguard: prune resolved warnings: %v\n", err)
		return
	}
	if n > 0 {
		fmt.Fprintf(os.Stderr, "configguard: pruned %d resolved warning rows older than %d days\n", n, retDays)
	}
}

func (w *Watcher) Scan(ctx context.Context) int {
	now := time.Now().UnixNano()
	last := w.scanCheckAt.Load()
	if now-last < int64(pollStatThrottle) {
		w.mu.Lock()
		n := len(w.baselines)
		w.mu.Unlock()
		return n
	}
	if !w.scanCheckAt.CompareAndSwap(last, now) {
		w.mu.Lock()
		n := len(w.baselines)
		w.mu.Unlock()
		return n
	}
	return w.scanOnce(ctx)
}

func (w *Watcher) scanOnce(ctx context.Context) int {
	if !w.enabled.Load() {
		return 0
	}

	nowMs := time.Now().UnixMilli()
	walked := 0

	if w.autoDiscover {
		w.rediscover()
	}

	w.catalogMu.Lock()
	catalog := make([]ProtectedPath, len(w.catalog))
	copy(catalog, w.catalog)
	w.catalogMu.Unlock()

	for _, pp := range catalog {
		walked++
		w.scanOncePath(ctx, pp, nowMs)
	}

	w.lastScanMs.Store(nowMs)
	return walked
}

func (w *Watcher) scanOncePath(ctx context.Context, pp ProtectedPath, nowMs int64) {
	w.mu.Lock()
	base, known := w.baselines[pp.AbsPath]
	w.mu.Unlock()
	if !known {
		w.scanOnceBaselineNew(ctx, pp, nowMs)
		return
	}

	stat := statPath(pp.AbsPath)
	change := w.detectChange(base, stat)
	if change == nil {
		return
	}
	if change.touchOnly {
		w.scanOnceTouchOnly(ctx, pp, change, nowMs)
		return
	}
	w.scanOnceRealChange(ctx, pp, base, change, nowMs)
}

func (w *Watcher) scanOnceBaselineNew(ctx context.Context, pp ProtectedPath, nowMs int64) {
	snap := snapshotWithHash(pp.AbsPath)
	b := w.freshBaseline(pp, snap, nowMs)
	if b.State == statePresent && b.SHA256Baseline != "" {
		if data, err := os.ReadFile(pp.AbsPath); err == nil {
			if len(data) > hashMaxBytes {
				data = data[:hashMaxBytes]
			}
			w.writeBaselineBlob(b.SHA256Baseline, data)
		}
	}
	w.mu.Lock()
	w.baselines[pp.AbsPath] = b
	w.mu.Unlock()
	_ = w.store.UpsertBaseline(ctx, b)
}

func (w *Watcher) scanOnceTouchOnly(ctx context.Context, pp ProtectedPath, change *changeResult, nowMs int64) {
	w.mu.Lock()
	b := w.baselines[pp.AbsPath]
	b.MTimeNS = change.newMTime
	b.Size = change.newSize
	b.LastState = change.newState
	if change.newHash != "" {
		b.SHA256Last = change.newHash
	} else if change.newState == stateAbsent {
		b.SHA256Last = ""
	}
	if change.returnedToKnownGood {
		b.Status = statusOK
	}
	w.baselines[pp.AbsPath] = b
	w.mu.Unlock()
	if change.returnedToKnownGood {
		if err := w.store.ResolveDrift(ctx, pp.AbsPath, nowMs); err != nil {
			fmt.Fprintf(os.Stderr, "configguard: resolve drift %q: %v\n", pp.AbsPath, err)
		}
	}
}

func (w *Watcher) scanOnceRealChange(ctx context.Context, pp ProtectedPath, base baseline, change *changeResult, nowMs int64) {
	w.policyMu.RLock()
	pol := w.policy
	w.policyMu.RUnlock()

	lvl := pol.LevelFor(pp.AbsPath, pp.Kind)
	disp := pol.Disposition(change.severity, lvl, w.isSessionActive())

	debounceMs := pol.DebounceMS
	if debounceMs <= 0 {
		debounceMs = 1500
	}

	if disp.AutoAdvance {
		w.scanOnceAutoAdvance(ctx, pp, base, change, disp, debounceMs, nowMs)
		return
	}
	w.recordDrift(ctx, pp, base, *change, nowMs)
}

func (w *Watcher) scanOnceAutoAdvance(ctx context.Context, pp ProtectedPath, base baseline, change *changeResult, disp Disposition, debounceMs, nowMs int64) {
	w.mu.Lock()
	lastDrift := w.lastDriftMs[pp.AbsPath]
	withinDebounce := lastDrift > 0 && nowMs-lastDrift < debounceMs
	if !withinDebounce {
		w.lastDriftMs[pp.AbsPath] = nowMs
	}
	w.mu.Unlock()
	eventID := newEventID()
	oldHash := base.SHA256Baseline

	emitNotify := !withinDebounce && !disp.Silent
	if err := w.store.AutoAdvanceBaseline(ctx, eventID, pp.AbsPath, change.kind, change.severity,
		oldHash, change.newHash, change.newState, nowMs, !emitNotify); err != nil {
		fmt.Fprintf(os.Stderr, "configguard: auto-advance %q: %v\n", pp.AbsPath, err)
	}
	w.scanOnceAutoAdvanceCapture(pp, change)
	if emitNotify {
		w.scanOnceAutoAdvanceNotify(ctx, pp, change, oldHash, nowMs)
	}
	w.scanOnceAutoAdvanceReanchor(pp, change, nowMs)
}

func (w *Watcher) scanOnceAutoAdvanceCapture(pp ProtectedPath, change *changeResult) {
	if change.newState == statePresent && change.newHash != "" {
		if data, err := os.ReadFile(pp.AbsPath); err == nil {
			if len(data) > hashMaxBytes {
				data = data[:hashMaxBytes]
			}
			w.writeBaselineBlob(change.newHash, data)
			if w.gitEnabled() {
				w.mu.Lock()
				w.gitDriftCommit(pp.AbsPath, change.kind, change.severity, data, false)
				w.mu.Unlock()
			}
		}
	}
}

func (w *Watcher) scanOnceAutoAdvanceNotify(ctx context.Context, pp ProtectedPath, change *changeResult, oldHash string, nowMs int64) {
	if w.audit != nil {
		w.audit.logConfigGuard(ctx, pp.AbsPath, oldHash, change.newHash, change.kind, change.severity)
	}
	if w.hub != nil {
		w.hub.Broadcast(w.sseEvent(), map[string]any{
			"path":        pp.AbsPath,
			"harness":     string(pp.Harness),
			"kind":        string(pp.Kind),
			"driftKind":   string(change.kind),
			"severity":    string(change.severity),
			"oldHash":     shortHash(oldHash),
			"newHash":     shortHash(change.newHash),
			"at":          nowMs,
			"autoAdvance": true,
		})
	}
	fmt.Fprintf(os.Stderr, "configguard: auto-advance %s (%s) on %s [versioned, baseline moved]\n",
		change.kind, change.severity, pp.AbsPath)
}

func (w *Watcher) scanOnceAutoAdvanceReanchor(pp ProtectedPath, change *changeResult, nowMs int64) {
	w.mu.Lock()
	b := w.baselines[pp.AbsPath]
	b.SHA256Baseline = change.newHash
	b.SHA256Last = change.newHash
	b.LastState = change.newState
	b.Size = change.newSize
	b.Mode = change.newMode
	b.MTimeNS = change.newMTime
	b.Status = statusOK
	b.TamperCount++
	b.LastCheckAt = nowMs
	b.CreatedAt = nowMs
	w.baselines[pp.AbsPath] = b
	w.mu.Unlock()
}

const rediscoverThrottle = 20 * time.Second

func (w *Watcher) rediscover() {
	last := w.lastRediscNS.Load()
	now := time.Now().UnixNano()
	if last != 0 && now-last < int64(rediscoverThrottle) {
		return
	}
	if !w.lastRediscNS.CompareAndSwap(last, now) {
		return
	}

	var fresh []ProtectedPath
	if w.domain == DomainMemory {
		fresh = LiveMemoryPaths()
	} else {
		fresh = LiveConfigPaths()
	}

	w.catalogMu.Lock()
	defer w.catalogMu.Unlock()
	have := make(map[string]struct{}, len(w.catalog))
	for _, p := range w.catalog {
		have[p.AbsPath] = struct{}{}
	}
	for _, p := range fresh {
		if _, ok := have[p.AbsPath]; ok {
			continue
		}
		if !w.shouldWatchPath(p.AbsPath, p.Kind) {
			continue
		}
		w.catalog = append(w.catalog, p)
		fmt.Fprintf(os.Stderr, "configguard: auto-discovered %s (%s/%s)\n", p.AbsPath, p.Harness, p.Kind)
	}
}

func (w *Watcher) shouldWatchPath(absPath string, kind Kind) bool {
	w.policyMu.RLock()
	ok := w.policy.ShouldWatch(absPath, kind)
	w.policyMu.RUnlock()
	return ok
}

type changeResult struct {
	kind                DriftKind
	newHash             string
	newState            string
	newSize             int64
	newMode             int64
	newMTime            int64
	severity            Severity
	touchOnly           bool
	returnedToKnownGood bool
}

func (w *Watcher) detectChange(base baseline, stat fileSnapshot) *changeResult {
	lastExists := observedExists(base)
	baselineExists := base.State == statePresent

	switch {
	case lastExists && !stat.exists:
		return detectChangeDisappeared(baselineExists)
	case !lastExists && stat.exists:
		return detectChangeAppeared(base, stat, baselineExists)
	case !lastExists && !stat.exists:
		return nil
	}
	return detectChangeBothPresent(base, stat)
}

func detectChangeDisappeared(baselineExists bool) *changeResult {
	if !baselineExists {
		return &changeResult{touchOnly: true, newHash: "", newState: stateAbsent, returnedToKnownGood: true}
	}
	return &changeResult{kind: DriftDeleted, newHash: "", newState: stateAbsent, severity: SeverityWarning}
}

func detectChangeAppeared(base baseline, stat fileSnapshot, baselineExists bool) *changeResult {
	newHash := hashPath(base.Path)
	if baselineExists && newHash != "" && newHash == base.SHA256Baseline {
		return &changeResult{touchOnly: true, newHash: newHash, newState: statePresent,
			newSize: stat.size, newMode: stat.modeBits, newMTime: stat.mtimeNS, returnedToKnownGood: true}
	}
	dk := DriftCreated
	if baselineExists {
		dk = DriftModified
	}
	sev := classifyContent(readForClassify(base.Path), base.Kind)
	return &changeResult{kind: dk, newHash: newHash, newState: statePresent,
		newSize: stat.size, newMode: stat.modeBits, newMTime: stat.mtimeNS, severity: sev}
}

func detectChangeMoved(base baseline, stat fileSnapshot) (moved, modeMoved bool) {
	mtimeMoved := base.MTimeNS == 0 || stat.mtimeNS != base.MTimeNS
	sizeMoved := stat.size != base.Size
	modeMoved = stat.modeBits != base.Mode
	return sizeMoved || mtimeMoved || modeMoved, modeMoved
}

func detectChangeBothPresent(base baseline, stat fileSnapshot) *changeResult {
	moved, modeMoved := detectChangeMoved(base, stat)
	if !moved {
		return nil
	}

	newHash := hashPath(base.Path)
	if newHash == "" {
		return &changeResult{touchOnly: true, newHash: base.SHA256Last,
			newState: statePresent, newSize: stat.size, newMode: stat.modeBits, newMTime: stat.mtimeNS}
	}

	if newHash == base.SHA256Last {
		if modeMoved {
			return &changeResult{kind: DriftPermission, newHash: newHash, newState: statePresent,
				newSize: stat.size, newMode: stat.modeBits, newMTime: stat.mtimeNS, severity: SeverityWarning}
		}
		return &changeResult{touchOnly: true, newHash: newHash, newState: statePresent,
			newSize: stat.size, newMode: stat.modeBits, newMTime: stat.mtimeNS}
	}

	if newHash == base.SHA256Baseline {
		return &changeResult{touchOnly: true, newHash: newHash, newState: statePresent,
			newSize: stat.size, newMode: stat.modeBits, newMTime: stat.mtimeNS, returnedToKnownGood: true}
	}
	sev := classifyContent(readForClassify(base.Path), base.Kind)
	return &changeResult{kind: DriftModified, newHash: newHash, newState: statePresent,
		newSize: stat.size, newMode: stat.modeBits, newMTime: stat.mtimeNS, severity: sev}
}

func observedExists(base baseline) bool {
	switch base.LastState {
	case statePresent:
		return true
	case stateAbsent:
		return false
	default:
		return base.State == statePresent
	}
}

func (w *Watcher) freshBaseline(pp ProtectedPath, snap fileSnapshot, nowMs int64) baseline {
	b := baseline{Path: pp.AbsPath, Kind: pp.Kind, Harness: pp.Harness,
		Status: statusOK, CreatedAt: nowMs, LastCheckAt: nowMs}
	if snap.exists {
		b.State = statePresent
		b.LastState = statePresent
		b.SHA256Baseline = snap.sha256
		b.SHA256Last = snap.sha256
		b.Size = snap.size
		b.Mode = snap.modeBits
		b.MTimeNS = snap.mtimeNS
	} else {
		b.State = stateAbsent
		b.LastState = stateAbsent
	}
	return b
}

func (w *Watcher) recordDrift(ctx context.Context, pp ProtectedPath, base baseline, ch changeResult, nowMs int64) {
	eventID := newEventID()
	oldHash := base.SHA256Baseline

	if err := w.store.MarkDrift(ctx, eventID, pp.AbsPath, ch.kind, ch.severity, oldHash, ch.newHash, ch.newState, nowMs); err != nil {
		fmt.Fprintf(os.Stderr, "configguard: persist drift %q: %v\n", pp.AbsPath, err)
	}

	var driftBytes []byte
	if ch.newState == statePresent && ch.newHash != "" {
		if data, err := os.ReadFile(pp.AbsPath); err == nil {
			if len(data) > hashMaxBytes {
				data = data[:hashMaxBytes]
			}
			w.writeBaselineBlob(ch.newHash, data)
			driftBytes = data
		}
	}

	deleted := ch.newState == stateAbsent
	if w.gitEnabled() {
		w.mu.Lock()
		w.gitDriftCommit(pp.AbsPath, ch.kind, ch.severity, driftBytes, deleted)
		w.mu.Unlock()
	}

	if w.audit != nil {
		w.audit.logConfigGuard(ctx, pp.AbsPath, oldHash, ch.newHash, ch.kind, ch.severity)
	}

	if w.hub != nil {
		w.hub.Broadcast(w.sseEvent(), map[string]any{
			"path":      pp.AbsPath,
			"harness":   string(pp.Harness),
			"kind":      string(pp.Kind),
			"driftKind": string(ch.kind),
			"severity":  string(ch.severity),
			"oldHash":   shortHash(oldHash),
			"newHash":   shortHash(ch.newHash),
			"at":        nowMs,
		})
	}

	fmt.Fprintf(os.Stderr, "configguard: drift %s (%s) on %s [tamper-evident]\n",
		ch.kind, ch.severity, pp.AbsPath)

	w.mu.Lock()
	b := w.baselines[pp.AbsPath]
	b.SHA256Last = ch.newHash
	b.LastState = ch.newState
	b.Size = ch.newSize
	b.Mode = ch.newMode
	b.MTimeNS = ch.newMTime
	b.Status = statusDrift
	b.TamperCount++
	b.LastCheckAt = nowMs
	w.baselines[pp.AbsPath] = b
	w.mu.Unlock()
}

func readForClassify(path string) string {
	data, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	if len(data) > hashMaxBytes {
		data = data[:hashMaxBytes]
	}
	return string(data)
}
