package accept

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"log"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/chatbridge"
	"github.com/sigmashakeinc/ssg-go/internal/terminal"
)

const (
	defaultTick    = 3 * time.Second
	defaultSettle  = 60 * time.Second
	defaultCapture = 1500 * time.Millisecond
	defaultStep    = 700 * time.Millisecond
)

const (
	maxSteps        = 8
	maxJudges       = 2
	maxJudgeCalls   = 3
	memoTTL         = 10 * time.Minute
	judgeTTL        = 6 * time.Hour
	judgeCacheMax   = 512
	retryShort      = 10 * time.Second
	retryNoDialog   = 30 * time.Second
	personHold      = 30 * time.Second
	acctRepeatMax   = 3
	settlePeekMax   = 8
	retryJudgeError = time.Minute
	auditTimeout    = 5 * time.Second
	stateWaiting    = "waiting"
	reasonFailover  = "failover: "
)

const maxStateJudgeCalls = 12

const maxJudgeErrors = 5

const (
	SkipRepeat        = "repeat"
	SkipStepBound     = "step-bound"
	SkipNoRepaint     = "no-repaint"
	SkipStateChanged  = "state-changed"
	SkipJudgeDeny     = "judge-deny"
	SkipJudgeError    = "judge-error"
	SkipDialogChanged = "dialog-changed"
	SkipInputBusy     = "input-busy"
	SkipJudgeBudget   = "judge-budget"
)

const noteOneTimeYes = "one-time Yes typed in place of a persistent option"

type Target interface {
	AcceptView() terminal.AcceptView
	CaptureRepaint(ctx context.Context, max time.Duration) (raw []byte, cols, rows int, err error)
	AcceptBlocked(settle time.Duration) string
	WriteAcceptKey(b []byte, settle time.Duration) error
	TryInputLane() (release func(), ok bool)
}

var _ Target = (*terminal.Session)(nil)

type sinceWriter interface {
	WriteAcceptKeySince(b []byte, settle time.Duration, since time.Time) error
}

var _ sinceWriter = (*terminal.Session)(nil)

type keyAcceptNoter interface {
	NoteAPIKeyAccepted()
}

var _ keyAcceptNoter = (*terminal.Session)(nil)

var errNoPersonGuard = errors.New("accept: the target cannot refuse a key after a person typed")

type HookAskReader func(since, windowFrom, until time.Time, related func(message string) bool) (asks []EgressAsk, completeFrom time.Time, ok bool)

type Config struct {
	Sessions         func() []Target
	Judge            Judge
	Net              NetDomain
	KnownHookMessage func(squeezed string, prefix bool) bool
	RecentEgressAsk  func(now time.Time) []EgressAsk
	HookAskRead      HookAskReader
	Audit            func(ctx context.Context, e Event) error
	Store            *Store
	SeenFile         string
	LogPath          string
	Now              func() time.Time
	Tick             time.Duration
	Settle           time.Duration
	Capture          time.Duration
	Step             time.Duration
	Supported        func() bool
	InstallRoot      func() string
	AccountEmails    func() []string
	OnJudgeDown      func(detail string)
	OnJudgeUp        func()
}

type memoEntry struct {
	key        string
	at         time.Time
	retryAt    time.Time
	lastReason string

	busyReported bool

	settleFirst time.Time
	settleLooks int
	peekSig     string
	unreadable  int
}

type actedEntry struct {
	key string
	sig string
	at  time.Time
}

type spendEntry struct {
	key   string
	calls int
	run   int
	errs  int
	sigs  map[string]int
}

type cachedVerdict struct {
	v  Verdict
	at time.Time
}

type Engine struct {
	cfg       Config
	store     *Store
	feed      *feed
	supported bool
	decide    func(screen string) Decision
	installIO installIO

	running  atomic.Bool
	tickMu   sync.Mutex
	wg       sync.WaitGroup
	judgeSem chan struct{}
	tcache   transcriptCache

	mu       sync.Mutex
	memo     map[string]*memoEntry
	acted    map[string]actedEntry
	inflight map[string]bool
	cache    map[string]cachedVerdict
	spend    map[string]spendEntry
	seen     map[string]seenEntry
	cutSeen  map[string]seenEntry
	dlgSeen  map[string]dlgSeenEntry
	usedAsk  map[string]time.Time
	seenFile *seenStore
	born     time.Time
	act      *activityStore
	held     map[string]heldEntry
	snaps    map[string]snapEntry
	tomb     map[string]tombEntry
	deny     map[string][]denyEntry
	denyN    int
	nofoot   map[string]int
	repeats  map[string]repeatEntry

	personUntil map[string]time.Time
	acctRepeats map[string]acctRepeatEntry
	unprobed    map[string]unprobedEntry
	pidAlive    func(pid int) bool

	intents  map[string]apiKeyIntent
	acctSeen map[string]acctSeenEntry
	acctCfg  map[string][]string
	ledger   map[string]apiKeyLedger
	rounds   map[string]int

	judgeCalls int
	skips      map[string]int
	holds      map[string]int
	jh         judgeHealth
	cbMu       sync.Mutex
}

func New(cfg Config) *Engine {
	if cfg.Store == nil {
		cfg.Store = NewStore(DefaultStorePath())
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	if cfg.Tick <= 0 {
		cfg.Tick = defaultTick
	}
	if cfg.Settle <= 0 {
		cfg.Settle = defaultSettle
	}
	if cfg.Capture <= 0 {
		cfg.Capture = defaultCapture
	}
	if cfg.Step <= 0 {
		cfg.Step = defaultStep
	}
	if cfg.Supported == nil {
		cfg.Supported = terminal.AcceptProbeSupported
	}
	if cfg.LogPath == "" {
		cfg.LogPath = filepath.Join(filepath.Dir(cfg.Store.Path()), logFileName)
	}
	return &Engine{
		cfg:       cfg,
		store:     cfg.Store,
		feed:      newFeed(cfg.LogPath),
		supported: cfg.Supported(),
		decide:    Decide,
		installIO: realInstallIO{},
		judgeSem:  make(chan struct{}, maxJudges),
		memo:      map[string]*memoEntry{},
		acted:     map[string]actedEntry{},
		inflight:  map[string]bool{},
		cache:     map[string]cachedVerdict{},
		spend:     map[string]spendEntry{},
		seen:      map[string]seenEntry{},
		cutSeen:   map[string]seenEntry{},
		dlgSeen:   map[string]dlgSeenEntry{},
		usedAsk:   map[string]time.Time{},
		seenFile:  loadSeenStore(cfg.SeenFile, cfg.Now()),
		born:      cfg.Now(),
		act:       newActivityStore(),
		held:      map[string]heldEntry{},
		snaps:     map[string]snapEntry{},
		tomb:      map[string]tombEntry{},
		deny:      map[string][]denyEntry{},
		repeats:   map[string]repeatEntry{},
		nofoot:    map[string]int{},
		pidAlive:  osPidAlive,

		intents:  map[string]apiKeyIntent{},
		acctSeen: map[string]acctSeenEntry{},
		acctCfg:  map[string][]string{},
		ledger:   map[string]apiKeyLedger{},
		rounds:   map[string]int{},
	}
}

func (e *Engine) Store() *Store { return e.store }

func (e *Engine) Run(ctx context.Context) {
	if !e.running.CompareAndSwap(false, true) {
		return
	}
	defer e.running.Store(false)
	if e.cfg.Net != nil {
		log.Print(netInertNotice)
	}
	t := time.NewTicker(e.cfg.Tick)
	defer t.Stop()
	defer e.judgeWarm(false)
	defer e.Wait()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			e.Tick(ctx)
		}
	}
}

func (e *Engine) Wait() { e.wg.Wait() }

func (e *Engine) Tick(ctx context.Context) {
	e.tickMu.Lock()
	defer e.tickMu.Unlock()
	if !e.supported || !e.store.Active() || e.cfg.Sessions == nil {
		e.judgeWarm(false)
		e.act.idle()
		e.clearHeld()
		return
	}
	seen := map[string]bool{}
	claude := false
	for _, t := range e.cfg.Sessions() {
		if ctx.Err() != nil {
			return
		}
		v := t.AcceptView()
		seen[v.ID] = true
		claude = claude || (v.IsClaude && !v.Dormant)
		e.dispatch(ctx, t, v)
		e.upgradeCutHeld(v)
	}
	e.forgetGone(seen)
	e.act.retain(seen)
	e.judgeWarm(claude)
}

func (e *Engine) forgetGone(seen map[string]bool) {
	e.mu.Lock()
	known := map[string]bool{}
	addKnownIDs(known, e.memo)
	addKnownIDs(known, e.acted)
	addKnownIDs(known, e.spend)
	addKnownIDs(known, e.seen)
	addKnownIDs(known, e.cutSeen)
	addKnownIDs(known, e.dlgSeen)
	addKnownIDs(known, e.held)
	addKnownIDs(known, e.snaps)
	addKnownIDs(known, e.tomb)
	addKnownIDs(known, e.deny)
	addKnownIDs(known, e.nofoot)
	addKnownIDs(known, e.repeats)
	addKnownIDs(known, e.personUntil)
	addKnownIDs(known, e.acctRepeats)
	addKnownIDs(known, e.unprobed)
	addKnownIDs(known, e.acctSeen)
	addKnownIDs(known, e.acctCfg)
	addKnownIDs(known, e.intents)
	addKnownIDs(known, e.ledger)
	addKnownIDs(known, e.rounds)
	ended := map[string]apiKeyIntent{}
	for id := range known {
		if seen[id] {
			continue
		}
		if rec, ok := e.intents[id]; ok {
			ended[id] = rec
			delete(e.intents, id)
		}
		delete(e.ledger, id)
		delete(e.rounds, id)
		if _, ok := e.dlgSeen[id]; ok {
			e.seenFile.dlgDel(id)
		}
		delete(e.dlgSeen, id)
		delete(e.acctSeen, id)
		delete(e.personUntil, id)
		delete(e.unprobed, id)
		e.forgetLocked(id)
	}
	e.mu.Unlock()
	for id, rec := range ended {
		if !rec.reported {
			e.emitIntentEnd(context.Background(), id, "", "", rec, CodeNoHeld, detailEndSession)
		}
	}
}

func addKnownIDs[V any](known map[string]bool, m map[string]V) {
	for id := range m {
		known[id] = true
	}
}

func actionable(v terminal.AcceptView) bool {
	return v.IsClaude && !v.Dormant && v.ClaudeState == stateWaiting &&
		v.StateKey != "" && v.ClaudeSessionID != "" && v.ClaudeSessionID == v.AgentSessionID
}

func acctPickerProven(t Target, v terminal.AcceptView) bool {
	if !v.IsClaude || v.Dormant || v.StateKey == "" {
		return false
	}
	pk, ok := t.(screenPeeker)
	if !ok {
		return false
	}
	text, readable := pk.AcceptPeekScreen()
	return readable && settleMayAnswer(t, text)
}

func acctPickerUp(t Target) bool {
	pk, ok := t.(screenPeeker)
	if !ok {
		return false
	}
	text, readable := pk.AcceptPeekScreen()
	if !readable {
		return false
	}
	_, up := parseAccountCopy(text)
	return up
}

func (e *Engine) workable(t Target, v terminal.AcceptView) bool {
	return e.store.Effective(v.ID) && (actionable(v) || v.APIKeyStart() || acctPickerProven(t, v))
}

func acctWaivable(d Decision) bool {
	return d.Kind == KindAccountCopy || d.Skip == SkipAccountCopy
}

func (e *Engine) forgetLocked(id string) {
	delete(e.memo, id)
	delete(e.acted, id)
	delete(e.spend, id)
	delete(e.seen, id)
	if _, ok := e.cutSeen[id]; ok {
		e.seenFile.cutDel(id)
	}
	delete(e.cutSeen, id)
	delete(e.held, id)
	delete(e.snaps, id)
	delete(e.tomb, id)
	e.dropDenyLocked(id)
	delete(e.nofoot, id)
	delete(e.repeats, id)
	delete(e.acctRepeats, id)
	delete(e.acctCfg, id)
	e.act.dialogGone(id, "")
}

type keptRepeats struct {
	memo      *memoEntry
	repeat    repeatEntry
	hasRepeat bool
	acct      acctRepeatEntry
	hasAcct   bool
	acted     actedEntry
	hasActed  bool
}

func (e *Engine) keepRepeatsLocked(v terminal.AcceptView) keptRepeats {
	k := keptRepeats{memo: e.memo[v.ID]}
	k.repeat, k.hasRepeat = e.repeats[v.ID]
	k.acct, k.hasAcct = e.acctRepeats[v.ID]
	if k.memo != nil && k.memo.key != v.StateKey {
		k.memo = nil
	}
	k.hasRepeat = k.hasRepeat && k.repeat.key == v.StateKey
	k.hasAcct = k.hasAcct && k.acct.key == v.StateKey
	k.acted, k.hasActed = e.acted[v.ID]
	k.hasActed = k.hasActed && k.acted.key == v.StateKey
	return k
}

func (e *Engine) restoreRepeatsLocked(id string, k keptRepeats) {
	if k.memo != nil {
		e.memo[id] = k.memo
	}
	if k.hasRepeat {
		e.repeats[id] = k.repeat
	}
	if k.hasAcct {
		e.acctRepeats[id] = k.acct
	}
	if k.hasActed {
		e.acted[id] = k.acted
	}
}

func (e *Engine) forgetKeepingRepeatsLocked(v terminal.AcceptView) {
	keep := e.store.Effective(v.ID) && v.IsClaude && !v.Dormant && v.StateKey != ""
	if !keep {
		e.forgetLocked(v.ID)
		return
	}
	k := e.keepRepeatsLocked(v)
	e.forgetLocked(v.ID)
	e.restoreRepeatsLocked(v.ID, k)
}

func (e *Engine) mayType(id string) bool {
	return e.store.Effective(id)
}

func (e *Engine) lastSig(v terminal.AcceptView) string {
	e.mu.Lock()
	defer e.mu.Unlock()
	a, ok := e.acted[v.ID]
	if !ok || a.key != v.StateKey || e.cfg.Now().Sub(a.at) >= memoTTL {
		return ""
	}
	return a.sig
}

func (e *Engine) dispatch(ctx context.Context, t Target, v terminal.AcceptView) {
	if e.routeIntent(ctx, t, v) {
		return
	}
	v = e.keyView(t, v)
	workable := e.workable(t, v)
	e.mu.Lock()
	defer e.mu.Unlock()
	if !workable {
		e.forgetKeepingRepeatsLocked(v)
		return
	}
	e.act.dialogGone(v.ID, v.StateKey)
	e.dropStaleHeldLocked(v.ID, v.StateKey)
	e.followFallbackLocked(v)
	now := e.cfg.Now()
	if until, held := e.personUntil[v.ID]; held {
		if now.Before(until) {
			return
		}
		delete(e.personUntil, v.ID)
	}
	if m := e.memo[v.ID]; m != nil {
		if m.key != v.StateKey || now.Sub(m.at) >= memoTTL {
			delete(e.memo, v.ID)
		} else if now.Before(m.retryAt) {
			return
		}
	}
	if e.inflight[v.ID] {
		return
	}
	e.inflight[v.ID] = true
	e.wg.Add(1)
	go func() {
		defer e.wg.Done()
		defer func() {
			e.mu.Lock()
			delete(e.inflight, v.ID)
			e.mu.Unlock()
		}()
		e.work(ctx, t, v)
	}()
}

type laneHold struct {
	t       Target
	release func()
}

func (h *laneHold) take() bool {
	release, ok := h.t.TryInputLane()
	if ok {
		h.release = release
	}
	return ok
}

func (h *laneHold) free() {
	if h.release != nil {
		h.release()
		h.release = nil
	}
}

func (e *Engine) laneBusy(ctx context.Context, v terminal.AcceptView, s skipInfo) {
	m := e.hold(v, 0)
	e.mu.Lock()
	first := !m.busyReported
	m.busyReported = true
	e.countSkipLocked(SkipInputBusy)
	e.mu.Unlock()
	if !first {
		return
	}
	e.emit(ctx, Event{
		At: e.cfg.Now(), SessionID: v.ID, Title: v.Title, Kind: KindSkip,
		Label: s.label, Excerpt: s.excerpt, Result: ResultSkipped, Reason: SkipInputBusy, Judge: s.judge,
		AskPath: s.path, AskMarker: s.marker, RiskyPattern: s.riskyPattern,
	})
}

func (e *Engine) laneTaken(v terminal.AcceptView) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if m := e.memo[v.ID]; m != nil {
		m.busyReported = false
	}
}

func (e *Engine) work(ctx context.Context, t Target, v terminal.AcceptView) {
	w := &acceptWork{e: e, ctx: ctx, t: t, v: v, lane: &laneHold{t: t}, start: e.cfg.Now()}
	defer w.lane.free()
	w.prev = e.lastSig(v)
	e.mu.Lock()
	delete(e.acctCfg, v.ID)
	e.mu.Unlock()
	for step := 0; step < maxSteps; step++ {
		if !w.step(step) {
			return
		}
	}
	e.skip(ctx, w.v, skipInfo{reason: SkipStepBound, retry: memoTTL,
		path: w.last.AskPath, marker: w.last.AskMarker, riskyPattern: w.last.RiskyPattern})
}

type acceptWork struct {
	e        *Engine
	ctx      context.Context
	t        Target
	v        terminal.AcceptView
	lane     *laneHold
	prev     string
	answered map[string]bool
	net      *netPass
	once     *onceKey
	install  *installPass
	seen     time.Time
	tomb     bool
	tombSig  string
	keep     bool
	since    time.Time
	start    time.Time
	last     Decision

	settleFree bool
	acct       bool
}

func (w *acceptWork) write(keys string) error {
	settle := w.e.cfg.Settle
	if w.settleFree {
		settle = 0
	}
	if w.since.IsZero() {
		return w.t.WriteAcceptKey([]byte(keys), settle)
	}
	sw, ok := w.t.(sinceWriter)
	if !ok {
		return errNoPersonGuard
	}
	return sw.WriteAcceptKeySince([]byte(keys), settle, w.since)
}

func (w *acceptWork) step(n int) bool {
	w.net, w.once, w.install, w.seen = nil, nil, nil, time.Time{}
	w.settleFree = false
	if n > 0 && !w.next() {
		return false
	}
	if !w.takeLane(skipInfo{}) {
		return false
	}
	d, ok := w.scopedLook()
	if ok && n > 0 && w.lagged(d) {
		if !w.next() {
			return false
		}
		d, ok = w.scopedLook()
	}
	if !ok || !w.answerable(n, d) {
		return false
	}
	if d.settleFree {
		w.settleFree = true
		if w.since.IsZero() {
			w.since = d.lookAt
		}
	}
	w.last = d
	w.seen = w.e.firstSeen(w.v, d)
	var verdict *Verdict
	if needsJudge(d) {
		passed, ok := w.tryInstall(d)
		if !ok {
			return false
		}
		if !passed {
			if verdict, ok = w.approve(d); !ok {
				return false
			}
		}
	}
	if d.rescued && !w.claimCutAsk(d) {
		return false
	}
	return w.typeKey(d, verdict)
}

func (w *acceptWork) scopedLook() (Decision, bool) {
	d, ok := w.e.look(w.ctx, w.t, w.v, w.start)
	if ok && !actionable(w.v) && !w.v.APIKeyStart() && !acctWaivable(d) {
		w.e.hold(w.v, retryShort)
		return d, false
	}
	return d, ok
}

func (w *acceptWork) approve(d Decision) (*Verdict, bool) {
	if d.AskPath == "" {
		passed, ok := w.netFast(d)
		if !ok || passed {
			return nil, ok
		}
	}
	if !w.egressOnce(d) {
		return nil, false
	}
	return w.judgeAndRecheck(d)
}

func (w *acceptWork) next() bool {
	if !sleep(w.ctx, w.e.cfg.Step) {
		return false
	}
	w.v = w.e.viewOf(w.t)
	if !w.e.store.Effective(w.v.ID) {
		return false
	}
	if actionable(w.v) || acctPickerProven(w.t, w.v) {
		return true
	}
	w.leftStep()
	return false
}

func (w *acceptWork) leftStep() {
	if w.ctx.Err() != nil || w.last.Kind != KindAccountCopy || !acctPickerUp(w.t) {
		return
	}
	w.e.skip(w.ctx, w.v, skipInfo{reason: SkipStateChanged, label: w.last.Label, excerpt: w.last.Excerpt, retry: retryShort})
}

func (w *acceptWork) takeLane(s skipInfo) bool {
	if !w.lane.take() {
		w.e.laneBusy(w.ctx, w.v, s)
		return false
	}
	w.e.laneTaken(w.v)
	return true
}

func (w *acceptWork) lagged(d Decision) bool {
	if !d.Dialog || d.Skip != "" || d.Kind != KindAccountCopy {
		return false
	}
	sig := decisionSig(d)
	return sig == w.prev || w.answered[sig]
}

func (w *acceptWork) answerable(n int, d Decision) bool {
	if !d.Dialog {
		if n == 0 {
			w.e.hold(w.v, retryNoDialog)
			w.e.countNoDialogHold(d)
		}
		return false
	}
	if d.Skip != "" {
		retry := memoTTL
		if d.unreadable {
			retry = w.e.unreadableRetry(w.v)
		}
		w.e.skip(w.ctx, w.v, skipInfo{reason: d.Skip, detail: d.cutWhy, label: d.Label, excerpt: d.Excerpt, retry: retry,
			path: d.AskPath, marker: d.AskMarker, riskyPattern: d.RiskyPattern})
		return false
	}
	sig := decisionSig(d)
	acct := d.Kind == KindAccountCopy
	again := sig == w.prev || (acct && w.answered[sig])
	if again && acct && w.e.retryAccountRepeat(w.v, sig) {
		w.e.skip(w.ctx, w.v, skipInfo{reason: SkipRepeat, label: d.Label, excerpt: d.Excerpt, retry: personHold, retrying: true,
			path: d.AskPath, marker: d.AskMarker, riskyPattern: d.RiskyPattern})
		return false
	}
	if again {
		w.e.noteRepeat(w.v, repeatSig(d), acct)
		w.e.skip(w.ctx, w.v, skipInfo{reason: SkipRepeat, label: d.Label, excerpt: d.Excerpt, retry: memoTTL,
			path: d.AskPath, marker: d.AskMarker, riskyPattern: d.RiskyPattern})
		return false
	}
	if w.e.repeatHeld(w.v, repeatSig(d)) {
		w.e.skip(w.ctx, w.v, skipInfo{reason: SkipRepeat, label: d.Label, excerpt: d.Excerpt, retry: memoTTL, quiet: true,
			path: d.AskPath, marker: d.AskMarker, riskyPattern: d.RiskyPattern})
		return false
	}
	return true
}

// repeatSig fingerprints a dialog for the repeat hold. Unlike decisionSig it
// ignores everything right of a box-drawing border on each row, so a live side
// panel that redraws between passes cannot re-arm a key already typed.
func repeatSig(d Decision) string {
	text := d.EventText
	if text == "" {
		text = d.Text
	}
	var rows []string
	for _, r := range strings.Split(text, "\n") {
		r, _ = panelCut(r)
		if r != "" {
			rows = append(rows, strings.Join(strings.Fields(r), " "))
		}
	}
	sum := sha256.Sum256([]byte(d.Kind + "\x00" + d.Keys + "\x00" + d.Label + "\x00" + strings.Join(rows, "\n")))
	return hex.EncodeToString(sum[:8])
}

type repeatEntry struct {
	key string
	sig string
	at  time.Time
}

// noteRepeat remembers a dialog the engine already answered once and that is
// still on screen, so no later work item types into it again.
func (e *Engine) noteRepeat(v terminal.AcceptView, sig string, permanent bool) {
	e.mu.Lock()
	if e.repeats == nil {
		e.repeats = map[string]repeatEntry{}
	}
	now := e.cfg.Now()
	prev, had := e.repeats[v.ID]
	same := had && prev.key == v.StateKey && prev.sig == sig
	if same && (prev.at.IsZero() || now.Sub(prev.at) < memoTTL) {
		e.mu.Unlock()
		return
	}
	ent := repeatEntry{key: v.StateKey, sig: sig}
	if !permanent && !same {
		ent.at = now
	}
	e.repeats[v.ID] = ent
	e.mu.Unlock()
}

func (e *Engine) repeatHeld(v terminal.AcceptView, sig string) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	r, ok := e.repeats[v.ID]
	return ok && r.key == v.StateKey && r.sig == sig && (r.at.IsZero() || e.cfg.Now().Sub(r.at) < memoTTL)
}

func dialogEvent(d Decision) string {
	text := d.EventText
	if text == "" {
		text = d.Text
	}
	rows := looseRows(text)
	if d.Framed {
		rows = normalRows(text)
	}
	sum := sha256.Sum256([]byte(d.Kind + "\x00" + strings.Join(rows, "\n")))
	return d.Sig + "\x00" + hex.EncodeToString(sum[:8])
}

func decisionSig(d Decision) string { return dialogEvent(d) + "\x00" + d.Keys }

func (w *acceptWork) judgeAndRecheck(d Decision) (*Verdict, bool) {
	w.lane.free()
	verdict, ok := w.e.judged(w.ctx, w.v, d)
	if !ok {
		return nil, false
	}
	if !w.takeLane(skipInfo{label: d.Label, excerpt: d.Excerpt, judge: verdict, path: d.AskPath, marker: d.AskMarker, riskyPattern: d.RiskyPattern}) {
		return verdict, false
	}
	d2, ok := w.e.look(w.ctx, w.t, w.v, w.start)
	if !ok {
		return verdict, false
	}
	if dialogChanged(d, d2) {
		w.e.skip(w.ctx, w.v, skipInfo{reason: SkipDialogChanged, label: d.Label, excerpt: d.Excerpt, judge: verdict, retry: retryShort,
			path: d.AskPath, marker: d.AskMarker, riskyPattern: d.RiskyPattern})
		return verdict, false
	}
	return verdict, true
}

func dialogChanged(d, d2 Decision) bool {
	if !d2.Dialog || d2.Skip != "" || d2.Sig != d.Sig || d2.Keys != d.Keys || d2.Framed != d.Framed || looseKey(d2) != looseKey(d) {
		return true
	}
	return d.Framed && !slices.Equal(normalRows(d.EventText), normalRows(d2.EventText))
}

func (w *acceptWork) typeKey(d Decision, verdict *Verdict) bool {
	e, v := w.e, w.v
	keys, label := w.answerKey(d)
	w.acct = d.Kind == KindAccountCopy
	switch out, err := w.guardedWrite(keys); out {
	case keyStateChanged:
		e.skip(w.ctx, v, skipInfo{reason: SkipStateChanged, label: d.Label, excerpt: d.Excerpt, judge: verdict, retry: retryShort,
			path: d.AskPath, marker: d.AskMarker, riskyPattern: d.RiskyPattern})
		return false
	case keyNotAllowed:
		return false
	case keyWriteFailed:
		e.writeFailed(w.ctx, v, d, verdict, err)
		return false
	}
	w.prev = decisionSig(d)
	if d.Kind == KindAccountCopy {
		if w.answered == nil {
			w.answered = map[string]bool{}
		}
		w.answered[w.prev] = true
	}
	e.markActed(v, w.prev)
	e.keyTyped(v)
	e.act.answeredKey(v.ID, e.cfg.Now())
	ev := Event{
		At: e.cfg.Now(), SessionID: v.ID, Title: v.Title, Kind: d.Kind,
		Keys: keyName(keys), Label: label, Excerpt: d.Excerpt, Result: ResultAccepted, Judge: verdict,
	}
	if w.net != nil {
		ev.Source, ev.Hosts, ev.Detail = SourceNetDomain, w.net.hosts, w.net.reason
	} else if w.install != nil {
		ev.Reason, ev.Detail = ReasonInstall, w.install.detail
	} else if d.rescued {
		ev.Detail = noteFullCommand
		if d.Persistent {
			ev.Detail += "; " + noteOneTimeYes
		}
	} else if d.Persistent {
		ev.Detail = noteOneTimeYes
	}
	ev.AskPath, ev.AskMarker, ev.RiskyPattern = d.AskPath, d.AskMarker, d.RiskyPattern
	e.emit(w.ctx, ev)
	return true
}

type keyOutcome int

const (
	keyTyped keyOutcome = iota
	keyStateChanged
	keyNotAllowed
	keyWriteFailed
)

func stillAt(v, cur terminal.AcceptView, acct bool) bool {
	if cur.StateKey != v.StateKey {
		return false
	}
	if v.APIKeyStart() {
		return cur.APIKeyStart()
	}
	return acct || cur.ClaudeState == stateWaiting
}

func (w *acceptWork) guardedWrite(keys string) (keyOutcome, error) {
	e, v := w.e, w.v
	if !stillAt(v, e.viewOf(w.t), w.acct) {
		return keyStateChanged, nil
	}
	if w.ctx.Err() != nil || !e.mayType(v.ID) {
		return keyNotAllowed, nil
	}
	err := w.write(keys)
	if err == nil && !w.keep {
		e.dropHeld(v.ID)
		if w.tomb {
			now := e.cfg.Now()
			until := now.Add(retryShort)
			e.holdUntil(v, now, until)
			e.setTombUntil(v, w.tombSig, until)
		}
	}
	if err != nil || !w.keep {
		w.lane.free()
	}
	if err != nil {
		return keyWriteFailed, err
	}
	return keyTyped, nil
}

func (e *Engine) markActed(v terminal.AcceptView, sig string) {
	e.mu.Lock()
	e.acted[v.ID] = actedEntry{key: v.StateKey, sig: sig, at: e.cfg.Now()}
	e.mu.Unlock()
}

func (e *Engine) look(ctx context.Context, t Target, v terminal.AcceptView, horizon time.Time) (Decision, bool) {
	start := v.APIKeyStart()
	settleOnly := false
	if reason := t.AcceptBlocked(e.cfg.Settle); reason != "" {
		settleOnly = reason == terminal.AcceptReasonSettle && !start && t.AcceptBlocked(0) == ""
		if !settleOnly {
			if !start {
				e.skip(ctx, v, skipInfo{reason: reasonFailover + reason})
			}
			return Decision{}, false
		}
	}
	peekSig := ""
	if settleOnly {
		var ok bool
		if peekSig, ok = e.settlePeek(ctx, t, v); !ok {
			return Decision{}, false
		}
	}
	lookAt := e.cfg.Now()
	raw, cols, rows, err := t.CaptureRepaint(ctx, e.cfg.Capture)
	if err != nil {
		if start {
			e.hold(v, retryShort)
			e.countHold(HoldCaptureError)
		} else {
			e.captureFailed(ctx, v, err)
		}
		return Decision{}, false
	}
	screen := chatbridge.RenderScreen(string(raw), cols, rows, rows)
	if settleOnly && !settleMayAnswer(t, screen) {
		e.settleSkip(ctx, v, peekSig)
		return Decision{}, false
	}
	e.ledgerLook(v.ID, screen)
	var d Decision
	if start {
		d = decideAPIKeyStart(screen)
	} else {
		d = e.decideScreen(v, screen)
	}
	d.Cols = cols
	d.SessionCwd = v.Cwd
	d.SessionRepoRoot = mainCheckout(v.Cwd)
	if !start {
		e.noteDialog(v, d)
		d = e.rescueCut(v, d, horizon)
	}
	if settleOnly {
		if d.Kind != KindAccountCopy || d.Skip != "" {
			e.settleSkip(ctx, v, peekSig)
			return Decision{}, false
		}
		d.settleFree, d.lookAt = true, lookAt
	}
	e.noteSnap(v, d.Dialog, screen)
	if d.Dialog {
		now := e.cfg.Now()
		if until, live := e.tombstoneUntil(v, now); live {
			e.holdUntil(v, now, until)
			e.countHold(HoldTombstone)
			return Decision{}, false
		}
	}
	return d, true
}

func (e *Engine) unreadableRetry(v terminal.AcceptView) time.Duration {
	m := e.hold(v, 0)
	e.mu.Lock()
	defer e.mu.Unlock()
	m.unreadable++
	if m.unreadable == 1 {
		return retryShort
	}
	return retryNoDialog
}

func (e *Engine) settlePeek(ctx context.Context, t Target, v terminal.AcceptView) (peekSig string, ok bool) {
	pk, isPeeker := t.(screenPeeker)
	if !isPeeker {
		return "", true
	}
	text, readable := pk.AcceptPeekScreen()
	if !readable {
		return "", true
	}
	sig, found := peekAccountTitle(text)
	if !found || e.settlePeekDeclined(v, sig) {
		e.skip(ctx, v, skipInfo{reason: reasonFailover + terminal.AcceptReasonSettle})
		return "", false
	}
	return sig, true
}

func (e *Engine) settlePeekDeclined(v terminal.AcceptView, sig string) bool {
	now := e.cfg.Now()
	e.mu.Lock()
	defer e.mu.Unlock()
	m := e.memo[v.ID]
	if m == nil || m.key != v.StateKey || m.settleLooks == 0 {
		return false
	}
	if now.Sub(m.settleFirst) >= e.cfg.Settle {
		m.settleLooks, m.peekSig = 0, ""
		return false
	}
	return m.settleLooks >= settlePeekMax || m.peekSig == sig
}

func (e *Engine) settleSkip(ctx context.Context, v terminal.AcceptView, peekSig string) {
	now := e.cfg.Now()
	retry := retryShort
	e.mu.Lock()
	if m := e.memo[v.ID]; m != nil && m.key == v.StateKey && m.settleLooks > 0 {
		retry = max(retryShort, e.cfg.Settle-now.Sub(m.settleFirst))
	}
	e.mu.Unlock()
	if peekSig != "" {
		retry = 0
	}
	e.skip(ctx, v, skipInfo{reason: reasonFailover + terminal.AcceptReasonSettle, retry: retry})
	e.mu.Lock()
	if m := e.memo[v.ID]; m != nil && m.key == v.StateKey {
		if m.settleLooks == 0 {
			m.settleFirst = now
		}
		m.settleLooks++
		if peekSig != "" {
			m.peekSig = peekSig
		}
	}
	e.mu.Unlock()
}

func (e *Engine) judged(ctx context.Context, v terminal.AcceptView, d Decision) (*Verdict, bool) {
	verdict, err := e.verdictFor(ctx, v, d)
	e.noteJudgeResult(ctx, verdict, err)
	if err != nil {
		if ctx.Err() == nil {
			s := skipInfo{reason: SkipJudgeError, detail: err.Error(), label: d.Label, excerpt: d.Excerpt, retry: retryJudgeError,
				path: d.AskPath, marker: d.AskMarker, riskyPattern: d.RiskyPattern,
				contentErr: !errors.Is(err, ErrNoJudge) && !errors.Is(err, errJudgeTransport) && !errors.Is(err, errJudgeBudget)}
			switch {
			case errors.Is(err, ErrNoJudge):
				s.retry = memoTTL
			case errors.Is(err, errJudgeBudget):
				s.reason, s.detail, s.retry = SkipJudgeBudget, "", memoTTL
			case errors.Is(err, errJudgeTransport) && e.judgeErrors(v) >= maxJudgeErrors:
				s.retry = memoTTL
			}
			e.skip(ctx, v, s)
		}
		return nil, false
	}
	verdict.Bar = barFor(d)
	if !verdict.passes(d) {
		e.skip(ctx, v, skipInfo{reason: SkipJudgeDeny, label: d.Label, excerpt: d.Excerpt, judge: &verdict, retry: memoTTL,
			path: d.AskPath, marker: d.AskMarker, riskyPattern: d.RiskyPattern})
		return nil, false
	}
	return &verdict, true
}

var errJudgeBudget = errors.New("accept: judge budget used")

func (e *Engine) takeJudgeCall(v terminal.AcceptView, sig string) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	s := e.spend[v.ID]
	if s.key != v.StateKey || s.sigs == nil {
		s = spendEntry{key: v.StateKey, sigs: map[string]int{}}
	}
	if s.run >= maxStateJudgeCalls || s.sigs[sig] >= maxJudgeCalls {
		return false
	}
	s.calls++
	s.run++
	s.sigs[sig]++
	e.spend[v.ID] = s
	e.judgeCalls++
	return true
}

func (e *Engine) keyTyped(v terminal.AcceptView) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if s, ok := e.spend[v.ID]; ok && s.key == v.StateKey {
		s.run = 0
		e.spend[v.ID] = s
	}
}

func (e *Engine) refundJudgeCall(v terminal.AcceptView, sig string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	s, ok := e.spend[v.ID]
	if !ok || s.key != v.StateKey || s.calls == 0 || s.sigs[sig] == 0 {
		return
	}
	s.calls--
	s.run = max(0, s.run-1)
	if s.sigs[sig]--; s.sigs[sig] == 0 {
		delete(s.sigs, sig)
	}
	e.spend[v.ID] = s
}

func (e *Engine) judgeTransportFailed(v terminal.AcceptView, sig string) {
	e.refundJudgeCall(v, sig)
	e.mu.Lock()
	defer e.mu.Unlock()
	if s, ok := e.spend[v.ID]; ok && s.key == v.StateKey {
		s.errs++
		e.spend[v.ID] = s
	}
}

func (e *Engine) judgeErrors(v terminal.AcceptView) int {
	e.mu.Lock()
	defer e.mu.Unlock()
	if s, ok := e.spend[v.ID]; ok && s.key == v.StateKey {
		return s.errs
	}
	return 0
}

func (e *Engine) verdictFor(ctx context.Context, view terminal.AcceptView, d Decision) (Verdict, error) {
	key := judgeKey(d)
	if v, hit := e.cachedVerdict(key); hit {
		return v, nil
	}
	if e.cfg.Judge == nil {
		return Verdict{}, ErrNoJudge
	}
	if !e.takeJudgeCall(view, dialogEvent(d)) {
		return Verdict{}, errJudgeBudget
	}
	select {
	case e.judgeSem <- struct{}{}:
		defer func() { <-e.judgeSem }()
	case <-ctx.Done():
		e.refundJudgeCall(view, dialogEvent(d))
		return Verdict{}, ctx.Err()
	}
	v, err := e.runJudge(ctx, view, d)
	if err != nil {
		return Verdict{}, err
	}
	e.putVerdict(key, v)
	return v, nil
}

func (e *Engine) cachedVerdict(key string) (Verdict, bool) {
	e.mu.Lock()
	c, hit := e.cache[key]
	e.mu.Unlock()
	if !hit || e.cfg.Now().Sub(c.at) >= judgeTTL {
		return Verdict{}, false
	}
	c.v.Cached = true
	return c.v, true
}

func (e *Engine) runJudge(ctx context.Context, view terminal.AcceptView, d Decision) (Verdict, error) {
	e.act.judgeStart(view.ID, e.cfg.Now())
	defer e.act.judgeEnd(view.ID)
	v, err := e.cfg.Judge.Judge(ctx, requestFor(d))
	if err == nil && !v.valid() {
		err = errors.New("judge: safe or fit is outside 0..1")
	}
	if err != nil {
		if errors.Is(err, errJudgeTransport) {
			e.judgeTransportFailed(view, dialogEvent(d))
		}
		return Verdict{}, err
	}
	v.Bar, v.Cached = 0, false
	return v, nil
}

func (e *Engine) putVerdict(key string, v Verdict) {
	now := e.cfg.Now()
	e.mu.Lock()
	defer e.mu.Unlock()
	if len(e.cache) >= judgeCacheMax {
		for k, c := range e.cache {
			if now.Sub(c.at) >= judgeTTL {
				delete(e.cache, k)
			}
		}
		if len(e.cache) >= judgeCacheMax {
			e.cache = map[string]cachedVerdict{}
		}
	}
	e.cache[key] = cachedVerdict{v: v, at: now}
}

type skipInfo struct {
	reason       string
	detail       string
	label        string
	excerpt      string
	judge        *Verdict
	retry        time.Duration
	path         string
	marker       string
	riskyPattern string
	contentErr   bool
	quiet        bool
	retrying     bool
}

func (e *Engine) skip(ctx context.Context, v terminal.AcceptView, s skipInfo) {
	m := e.hold(v, s.retry)
	if !s.retrying {
		e.markNeedsHuman(v, s)
	}
	e.recordHeld(v, s)
	e.mu.Lock()
	first := m.lastReason != s.reason
	m.lastReason = s.reason
	e.countSkipLocked(s.reason)
	e.mu.Unlock()
	if !first || s.quiet {
		return
	}
	e.emit(ctx, Event{
		At: e.cfg.Now(), SessionID: v.ID, Title: v.Title, Kind: KindSkip,
		Label: s.label, Excerpt: s.excerpt, Result: ResultSkipped, Reason: s.reason, Detail: s.detail, Judge: s.judge,
		AskPath: s.path, AskMarker: s.marker, RiskyPattern: s.riskyPattern,
	})
}

func (e *Engine) hold(v terminal.AcceptView, retry time.Duration) *memoEntry {
	now := e.cfg.Now()
	e.mu.Lock()
	defer e.mu.Unlock()
	m := e.memo[v.ID]
	if m == nil || m.key != v.StateKey {
		m = &memoEntry{key: v.StateKey, at: now}
		e.memo[v.ID] = m
	}
	m.retryAt = now.Add(retry)
	return m
}

func (e *Engine) holdPerson(v terminal.AcceptView) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.personUntil == nil {
		e.personUntil = map[string]time.Time{}
	}
	e.personUntil[v.ID] = e.cfg.Now().Add(personHold)
	delete(e.acted, v.ID)
	delete(e.repeats, v.ID)
}

func (e *Engine) retryAccountRepeat(v terminal.AcceptView, sig string) bool {
	e.mu.Lock()
	r := e.acctRepeats[v.ID]
	if r.key != v.StateKey || r.sig != sig {
		r = acctRepeatEntry{key: v.StateKey, sig: sig}
	}
	r.n++
	if e.acctRepeats == nil {
		e.acctRepeats = map[string]acctRepeatEntry{}
	}
	e.acctRepeats[v.ID] = r
	e.mu.Unlock()
	if r.n > acctRepeatMax {
		return false
	}
	e.holdPerson(v)
	return true
}

type acctRepeatEntry struct {
	key string
	sig string
	n   int
}

func (e *Engine) holdUntil(v terminal.AcceptView, now, until time.Time) *memoEntry {
	e.mu.Lock()
	defer e.mu.Unlock()
	m := e.memo[v.ID]
	if m == nil || m.key != v.StateKey {
		m = &memoEntry{key: v.StateKey, at: now}
		e.memo[v.ID] = m
	}
	if until.After(m.retryAt) {
		m.retryAt = until
	}
	return m
}

func (e *Engine) captureFailed(ctx context.Context, v terminal.AcceptView, err error) {
	switch {
	case ctx.Err() != nil, errors.Is(err, terminal.ErrSessionNotLive):
	case errors.Is(err, terminal.ErrAcceptNoRepaint):
		e.skip(ctx, v, skipInfo{reason: SkipNoRepaint, retry: retryShort})
	default:
		e.skip(ctx, v, skipInfo{reason: "capture-error: " + err.Error(), retry: retryShort})
	}
}

func (e *Engine) writeFailed(ctx context.Context, v terminal.AcceptView, d Decision, verdict *Verdict, err error) {
	s := skipInfo{label: d.Label, excerpt: d.Excerpt, judge: verdict, path: d.AskPath, marker: d.AskMarker, riskyPattern: d.RiskyPattern}
	switch {
	case errors.Is(err, terminal.ErrAcceptBlocked):
		s.reason = reasonFailover + strings.TrimPrefix(err.Error(), terminal.ErrAcceptBlocked.Error()+": ")
		if errors.Is(err, terminal.ErrAcceptPerson) && d.Kind == KindAccountCopy {
			s.retry = personHold
			e.holdPerson(v)
		}
	case ctx.Err() != nil, errors.Is(err, terminal.ErrSessionNotLive):
		return
	default:
		s.reason, s.retry = "write-error: "+err.Error(), retryShort
	}
	e.skip(ctx, v, s)
}

func (e *Engine) emit(ctx context.Context, ev Event) {
	e.feed.add(ev)
	if e.cfg.Audit == nil {
		return
	}
	actx, cancel := context.WithTimeout(context.WithoutCancel(ctx), auditTimeout)
	defer cancel()
	if err := e.cfg.Audit(actx, ev); err != nil {
		e.feed.auditFailed()
	}
}

type Status struct {
	Enabled                  bool                  `json:"enabled"`
	Supported                bool                  `json:"supported"`
	Judge                    bool                  `json:"judge"`
	Net                      bool                  `json:"net"`
	Running                  bool                  `json:"running"`
	Accepted                 int                   `json:"accepted"`
	Skipped                  int                   `json:"skipped"`
	Last                     *Event                `json:"last"`
	Recent                   []Event               `json:"recent"`
	Sessions                 map[string]string     `json:"sessions"`
	AuditErrors              int                   `json:"audit_errors,omitempty"`
	LogErrors                int                   `json:"log_errors,omitempty"`
	Held                     int                   `json:"held"`
	HeldReasons              map[string]int        `json:"heldReasons"`
	JudgeCalls               int                   `json:"judgeCalls"`
	JudgeSkips               map[string]int        `json:"judgeSkips"`
	JudgeStates              map[string]JudgeState `json:"judgeStates"`
	JudgeErrorStreak         int                   `json:"judgeErrorStreak"`
	JudgeLastError           string                `json:"judgeLastError,omitempty"`
	JudgeDownSince           *time.Time            `json:"judgeDownSince,omitempty"`
	JudgeGatewayBreakerUntil *time.Time            `json:"judgeGatewayBreakerUntil,omitempty"`
}

func (e *Engine) Status() Status {
	acc, skp, last, recent, auditErrs, logErrs := e.feed.snapshot()
	calls, skips, states := e.judgeStats()
	held, heldReasons := e.heldStats()
	return e.withJudgeHealth(Status{
		Enabled:     e.store.Enabled(),
		Supported:   e.supported,
		Judge:       e.cfg.Judge != nil,
		Net:         e.cfg.Net != nil,
		Running:     e.running.Load(),
		Accepted:    acc,
		Skipped:     skp,
		Last:        last,
		Recent:      recent,
		Sessions:    e.store.Overrides(),
		AuditErrors: auditErrs,
		LogErrors:   logErrs,
		Held:        held,
		HeldReasons: heldReasons,
		JudgeCalls:  calls,
		JudgeSkips:  skips,
		JudgeStates: states,
	})
}

func keyName(keys string) string {
	switch keys {
	case keyTab:
		return "Tab"
	case keyUp:
		return "Up"
	case keyDown:
		return "Down"
	case keyEnter:
		return "Enter"
	}
	return keys
}

func sleep(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}

func (e *Engine) decideScreen(v terminal.AcceptView, screen string) Decision {
	if d, ok := e.accountCopyDecision(v, screen); ok {
		return d
	}
	return viewCutSkip(e.decide(screen))
}
