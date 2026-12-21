package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/config"
	"github.com/sigmashakeinc/ssg-go/internal/db"
	"github.com/sigmashakeinc/ssg-go/internal/engine"
	"github.com/sigmashakeinc/ssg-go/internal/goengine"
	"github.com/sigmashakeinc/ssg-go/internal/guardrails"
	gmode "github.com/sigmashakeinc/ssg-go/internal/mode"
	"github.com/sigmashakeinc/ssg-go/internal/serialize"
	"github.com/sigmashakeinc/ssg-go/internal/wire"
)

const tokenomicsWindowSec = int64(86400)

type tokenomicsDaemonInfo struct {
	Up          bool   `json:"up"`
	RulesLoaded int    `json:"rulesLoaded"`
	Source      string `json:"source"`
}

type tokenomicsProbe struct {
	Tool   string          `json:"tool"`
	Input  json.RawMessage `json:"input"`
	Actual string          `json:"actual"`
	RuleID *string         `json:"ruleId"`
	Pass   bool            `json:"pass"`
	MS     float64         `json:"ms"`
	Error  *string         `json:"error"`
}

type tokenomicsLive struct {
	Count    int64  `json:"count"`
	LastSeen *int64 `json:"lastSeen"`
}

type tokenomicsTechnique struct {
	ID       string          `json:"id"`
	Label    string          `json:"label"`
	RuleID   string          `json:"ruleId"`
	Expected string          `json:"expected"`
	Probe    tokenomicsProbe `json:"probe"`
	Live     tokenomicsLive  `json:"live"`
}

type tokenomicsHarnessInfo struct {
	ID           string `json:"id"`
	Observed     bool   `json:"observed"`
	Sessions     int64  `json:"sessions"`
	PreToolHook  string `json:"preToolHook"`
	PostToolHook string `json:"postToolHook"`
	State        string `json:"state"`
	Note         string `json:"note,omitempty"`
}

type tokenomicsSummary struct {
	ProbesPassed      int `json:"probesPassed"`
	ProbesTotal       int `json:"probesTotal"`
	RulesWithLiveHits int `json:"rulesWithLiveHits"`
	ObservedHarnesses int `json:"observedHarnesses"`
	WiredHarnesses    int `json:"wiredHarnesses"`
}

type tokenomicsResponse struct {
	GeneratedAt int64                   `json:"generatedAt"`
	WindowSec   int64                   `json:"windowSec"`
	Daemon      tokenomicsDaemonInfo    `json:"daemon"`
	Verdict     string                  `json:"verdict"`
	Reasons     []string                `json:"reasons"`
	Techniques  []tokenomicsTechnique   `json:"techniques"`
	Harnesses   []tokenomicsHarnessInfo `json:"harnesses"`
	Summary     tokenomicsSummary       `json:"summary"`

	pending bool
}

type tokenomicsCatalogEntry struct {
	id       string
	label    string
	ruleID   string
	expected string
	tool     string
	input    map[string]any
	advisory bool
}

var tokenomicsAlternateRuleIDs = map[string][]string{
	"docs-over-fetch": {"enforce-docs-over-fetch-plain"},
}

func (e tokenomicsCatalogEntry) accepts(actual string) bool {
	if actual == "" {
		return false
	}
	if actual == e.ruleID {
		return true
	}
	for _, alt := range tokenomicsAlternateRuleIDs[e.id] {
		if actual == alt {
			return true
		}
	}
	return false
}

func (e tokenomicsCatalogEntry) wantRuleText() string {
	text := fmt.Sprintf("%q", e.ruleID)
	for _, alt := range tokenomicsAlternateRuleIDs[e.id] {
		text += fmt.Sprintf(" or %q", alt)
	}
	return text
}

var tokenomicsCatalog = []tokenomicsCatalogEntry{
	{"stk", "STK token-reducer FORCE for bare git status/diff/log", "force-stk-bare-git-status-diff-log", "force", "Bash",
		map[string]any{"command": "git status"}, false},
	{"stk-nudge", "STK token-reducer LOG nudge for non-bare forms (git show, installs, docker)", "prefer-stk-token-reducer", "log", "Bash",
		map[string]any{"command": "git show HEAD"}, false},
	{"headroom", "Headroom reversible-compression nudge (cat/curl/kubectl/jq/terraform/wget)", "prefer-headroom-compress", "log", "Bash",
		map[string]any{"command": "cat big.json"}, false},
	{"graphify-shell", "graphify over recursive shell search (grep -r)", "prefer-graphify-over-recursive-search", "log", "Bash",
		map[string]any{"command": "grep -r foo src/"}, false},
	{"graphify-tool", "Grep tool nudged to graphify", "force-grep-tool-to-graphify", "log", "Grep",
		map[string]any{"pattern": "handleRequest", "path": "sigmashake-gov/src"}, false},
	{"oracle-symbol", "oracle over the Grep tool for TS symbol lookups", "enforce-oracle-over-grep-tool", "force", "Grep",
		map[string]any{"pattern": "function analyzeTokenomics", "glob": "*.ts"}, false},
	{"oracle-file", "oracle file lookup over find for TS files", "enforce-oracle-for-ts-files", "force", "Bash",
		map[string]any{"command": `find . -name "*.ts"`}, true},
	{"no-find", "Glob/oracle over find for file discovery", "no-find-command", "force", "Bash",
		map[string]any{"command": `find . -name "*.ts"`}, false},
	{"quiet-reporter", "session-economics quiet-reporter (bare vitest run/bun test/git log/git diff)", "session-economics-quiet-reporter", "force", "Bash",
		map[string]any{"command": "vitest run"}, false},
	{"docs-over-browser", "docs tool over opening npmjs.com", "enforce-docs-over-browser", "force", "Bash",
		map[string]any{"command": "open https://npmjs.com/package/left-pad"}, false},
	{"docs-over-fetch", "docs tool over curl-ing the npm registry", "enforce-docs-over-fetch", "ask", "Bash",
		map[string]any{"command": "curl https://registry.npmjs.org/left-pad"}, false},
	{"lsp", "LSP diagnostics before editing a .rules file", "prefer-lsp-before-rules-edit", "log", "Edit",
		map[string]any{"file_path": "rulesets/rules-demo/tokenomics-probe.rules", "content": "x"}, false},
	{"ponytail-new-file", "decision-ladder nudge before a new source file", "decision-ladder-new-source-file", "log", "Write",
		map[string]any{"file_path": "sigmashake-tokens/src/brand-new-file.ts", "content": "x"}, false},
	{"ponytail-dep-guard", "ask before adding a new JS/TS package", "ask-js-package-add", "ask", "Bash",
		map[string]any{"command": "pnpm add left-pad"}, false},
	{"agent-md-budget", "ask before writing an oversized agent definition", "agent-md-token-budget", "ask", "Write",
		map[string]any{"file_path": ".claude/agents/x-principal-engineer.md", "content": "x"}, false},
	{"rtk-banned", "rtk reinstall is permanently denied", "feedback_rtk_removed_do_not_reintroduce", "deny", "Bash",
		map[string]any{"command": "./rtk-rewrite --enable"}, false},
}

func tokenomicsNormalizeExpected(expected string) string {
	if expected == "deny" {
		return wire.Block
	}
	return expected
}

func (r *Router) registerTokenomics() {
	r.mux.HandleFunc("GET /api/json/tokenomics/enforcement", r.handleTokenomicsEnforcement)
	r.registerTokenomicsUsage()
	r.registerTokenomicsTools()
}

func (r *Router) handleTokenomicsEnforcement(w http.ResponseWriter, req *http.Request) {
	resp := r.tokenomicsCached(req.Context())
	if resp.GeneratedAt == 0 && r.tokenomicsClosed() {
		hpWriteStopping(w)
		return
	}
	body, err := json.Marshal(resp)
	if err != nil {
		http.Error(w, "Internal Server Error", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Cache-Control", "private, no-cache")
	writeConditionalBody(w, req, body, tokenomicsTagBody(body))
}

var (
	tokenomicsGeneratedAtRE = lazyRe(`"generatedAt":(\d+)`)
	tokenomicsProbeMsRE     = lazyRe(`"ms":[-+0-9.eE]+`)
)

func tokenomicsTagBody(body []byte) []byte {
	tag := tokenomicsGeneratedAtRE().ReplaceAllFunc(body, func(m []byte) []byte {
		digits := m[len(`"generatedAt":`):]
		if len(digits) > 18 {
			return m
		}
		sec, _ := strconv.ParseInt(string(digits), 10, 64)
		return strconv.AppendInt([]byte(`"generatedAt":`), sec-sec%60, 10)
	})
	return tokenomicsProbeMsRE().ReplaceAll(tag, []byte(`"ms":0`))
}

var (
	tokenomicsCacheMu sync.Mutex
	tokenomicsCacheBy = map[*Router]tokenomicsCacheEntry{}
)

type tokenomicsCacheEntry struct {
	at      time.Time
	payload tokenomicsResponse
}

const tokenomicsCacheTTL = 10 * time.Second

var tokenomicsPendingTTL = time.Second

var tokenomicsSnapshotReadyFn = func(r *Router) bool {
	_, ok := r.hpCache.peek(hpCanonicalRoot(""))
	return ok
}

func (r *Router) tokenomicsPendingUsable() bool {
	tokenomicsCacheMu.Lock()
	entry, have := tokenomicsCacheBy[r]
	young := have && entry.payload.pending && time.Since(entry.at) < tokenomicsPendingTTL
	tokenomicsCacheMu.Unlock()
	return young && !tokenomicsSnapshotReadyFn(r)
}

const tokenomicsStaleMax = 5 * time.Minute

var tokenomicsHPWait = 50 * time.Millisecond

const tokenomicsStopWait = 5 * time.Second

const tokenomicsBuildTimeout = 30 * time.Second

type tokenomicsFlight struct {
	done    chan struct{}
	payload tokenomicsResponse
	failed  bool
}

var tokenomicsFlightBy = map[*Router]*tokenomicsFlight{}

type tokenomicsLife struct {
	ctx    context.Context
	cancel context.CancelFunc
	wg     sync.WaitGroup
	closed bool
}

func (r *Router) tokenomicsLifeLocked() *tokenomicsLife {
	if r.tokLife == nil {
		life := &tokenomicsLife{}
		life.ctx, life.cancel = context.WithCancel(context.Background())
		r.tokLife = life
	}
	return r.tokLife
}

func (r *Router) tokenomicsEnter() (*tokenomicsLife, bool) {
	tokenomicsCacheMu.Lock()
	defer tokenomicsCacheMu.Unlock()
	life := r.tokenomicsLifeLocked()
	if life.closed {
		return nil, false
	}
	life.wg.Add(1)
	return life, true
}

func (r *Router) tokenomicsClosed() bool {
	tokenomicsCacheMu.Lock()
	defer tokenomicsCacheMu.Unlock()
	return r.tokenomicsLifeLocked().closed
}

func (r *Router) tokenomicsCtx() context.Context {
	tokenomicsCacheMu.Lock()
	defer tokenomicsCacheMu.Unlock()
	return r.tokenomicsLifeLocked().ctx
}

func (r *Router) tokenomicsGo(fn func(ctx context.Context)) bool {
	life, ok := r.tokenomicsEnter()
	if !ok {
		return false
	}
	go func() {
		defer life.wg.Done()
		defer func() { _ = recover() }()
		fn(life.ctx)
	}()
	return true
}

func (r *Router) stopTokenomics(wait time.Duration) bool {
	tokenomicsCacheMu.Lock()
	life := r.tokenomicsLifeLocked()
	life.closed = true
	tokenomicsCacheMu.Unlock()
	life.cancel()
	done := make(chan struct{})
	go func() { life.wg.Wait(); close(done) }()
	select {
	case <-done:
		return true
	case <-time.After(wait):
		return false
	}
}

func (r *Router) tokenomicsEntryLocked(usePending bool) (tokenomicsCacheEntry, bool) {
	entry, have := tokenomicsCacheBy[r]
	if have && entry.payload.pending && !usePending {
		return entry, false
	}
	return entry, have
}

func (r *Router) tokenomicsStartRefreshLocked(life *tokenomicsLife) {
	bg := &tokenomicsFlight{done: make(chan struct{})}
	tokenomicsFlightBy[r] = bg
	life.wg.Add(1)
	go r.tokenomicsRunFlight(life, bg, true)
}

func (r *Router) tokenomicsWaitFlight(ctx context.Context, fl *tokenomicsFlight) tokenomicsResponse {
	select {
	case <-fl.done:
		if fl.failed {
			return r.tokenomicsCached(ctx)
		}
		return fl.payload
	case <-ctx.Done():
		return tokenomicsResponse{}
	}
}

func (r *Router) tokenomicsCached(ctx context.Context) tokenomicsResponse {
	usePending := r.tokenomicsPendingUsable()
	tokenomicsCacheMu.Lock()
	entry, have := r.tokenomicsEntryLocked(usePending)
	age := time.Since(entry.at)
	if have && age < tokenomicsCacheTTL {
		tokenomicsCacheMu.Unlock()
		return entry.payload
	}
	life := r.tokenomicsLifeLocked()
	fl, running := tokenomicsFlightBy[r]
	if have && age < tokenomicsStaleMax {
		if !running && !life.closed {
			r.tokenomicsStartRefreshLocked(life)
		}
		tokenomicsCacheMu.Unlock()
		return entry.payload
	}
	if running {
		tokenomicsCacheMu.Unlock()
		return r.tokenomicsWaitFlight(ctx, fl)
	}
	if life.closed {
		tokenomicsCacheMu.Unlock()
		return entry.payload
	}
	fl = &tokenomicsFlight{done: make(chan struct{})}
	tokenomicsFlightBy[r] = fl
	life.wg.Add(1)
	tokenomicsCacheMu.Unlock()
	return r.tokenomicsRunFlight(life, fl, false)
}

var tokenomicsBuildFn = (*Router).tokenomicsBuild

func (r *Router) tokenomicsRunFlight(life *tokenomicsLife, fl *tokenomicsFlight, background bool) tokenomicsResponse {
	defer life.wg.Done()
	bctx, cancel := context.WithTimeout(life.ctx, tokenomicsBuildTimeout)
	defer cancel()
	buildOK := false
	finished := false
	defer func() {
		tokenomicsCacheMu.Lock()
		fl.failed = !finished
		prev, had := tokenomicsCacheBy[r]
		keepPrev := fl.payload.pending && had && !prev.payload.pending
		if buildOK && !keepPrev {
			tokenomicsCacheBy[r] = tokenomicsCacheEntry{at: time.Now(), payload: fl.payload}
		}
		delete(tokenomicsFlightBy, r)
		tokenomicsCacheMu.Unlock()
		close(fl.done)
		if background {
			_ = recover()
		}
	}()

	fl.payload = tokenomicsBuildFn(r, bctx)
	finished = true
	buildOK = bctx.Err() == nil
	return fl.payload
}

func (r *Router) startTokenomicsWarmOutsideTests() {
	if testing.Testing() {
		return
	}
	r.tokenomicsWarmStart()
}

var tokenomicsWarmFn = func(r *Router, ctx context.Context) {
	if ctx.Err() != nil {
		return
	}
	_, _ = r.hpSnapshot("", false)
	if ctx.Err() != nil {
		return
	}
	_ = r.tokenomicsCached(ctx)
}

func (r *Router) tokenomicsWarmStart() {
	r.tokenomicsGo(func(ctx context.Context) { tokenomicsWarmFn(r, ctx) })
}

func (r *Router) tokenomicsBuild(ctx context.Context) tokenomicsResponse {
	now := time.Now()
	generatedAt := now.Unix()
	sinceSec := generatedAt - tokenomicsWindowSec

	resp := tokenomicsResponse{
		GeneratedAt: generatedAt,
		WindowSec:   tokenomicsWindowSec,
		Reasons:     []string{},
		Techniques:  make([]tokenomicsTechnique, 0, len(tokenomicsCatalog)),
		Harnesses:   make([]tokenomicsHarnessInfo, 0, len(hpHarnessOrder)),
	}

	daemonUp, daemonUnclear, rules := r.tokenomicsDaemonPhase(ctx, &resp)

	tally := tokenomicsRunProbes(ctx, r.db, rules, sinceSec, &resp)

	observedHarnesses, wiredHarnesses := r.tokenomicsHarnessPhase(ctx, sinceSec, &resp)

	verdict := tokenomicsVerdict(daemonUp, daemonUnclear, tally, wiredHarnesses, observedHarnesses)
	if verdict != "enforced" && tally.rulesWithLiveHits == 0 {
		resp.Reasons = append(resp.Reasons, "zero tokenomics-technique rules have live audit hits in the current window")
	}
	resp.Verdict = verdict

	resp.Summary = tokenomicsSummary{
		ProbesPassed: tally.probesPassed, ProbesTotal: len(tokenomicsCatalog),
		RulesWithLiveHits: tally.rulesWithLiveHits, ObservedHarnesses: observedHarnesses, WiredHarnesses: wiredHarnesses,
	}
	return resp
}

func tokenomicsVerdict(daemonUp, daemonUnclear bool, t tokenomicsTally, wired, observed int) string {
	switch {
	case (!daemonUp && !daemonUnclear) || t.forceFailure:
		return "not_enforced"
	case daemonUnclear || t.logFailure || t.rulesWithLiveHits == 0 || wired < observed:
		return "degraded"
	}
	return "enforced"
}

func (r *Router) tokenomicsDaemonPhase(ctx context.Context, resp *tokenomicsResponse) (bool, bool, []db.Rule) {
	reply, state, why := queryDaemonMetricsState()
	daemonUp := reply != nil
	daemonUnclear := !daemonUp && state == config.SocketUnclear
	var rules []db.Rule
	if r.db != nil {
		if loaded, err := r.db.ListRules(ctx); err == nil {
			rules = loaded
		}
	}
	source := "unreachable"
	switch {
	case daemonUp:
		source = "daemon"
	case daemonUnclear:
		source = "unclear"
	case r.db != nil:
		source = "serve-local"
	}
	resp.Daemon = tokenomicsDaemonInfo{Up: daemonUp, RulesLoaded: len(rules), Source: source}
	switch {
	case daemonUnclear:
		resp.Reasons = append(resp.Reasons, "eval daemon socket state is unclear ("+why+") — the daemon is not shown down, but enforcement cannot be proven live")
	case !daemonUp:
		resp.Reasons = append(resp.Reasons, "eval daemon unreachable over evald.sock — enforcement cannot be proven live")
	}
	return daemonUp, daemonUnclear, rules
}

type tokenomicsTally struct {
	probesPassed      int
	rulesWithLiveHits int
	forceFailure      bool
	logFailure        bool
}

func (t *tokenomicsTally) note(entry tokenomicsCatalogEntry, probe tokenomicsProbe, reasons *[]string) {
	if probe.Error == nil {
		t.probesPassed++
		return
	}
	*reasons = append(*reasons, *probe.Error)
	switch {
	case entry.advisory:
	case entry.expected == "log":
		t.logFailure = true
	default:
		t.forceFailure = true
	}
}

func tokenomicsRunProbes(ctx context.Context, database *db.DB, rules []db.Rule, sinceSec int64, resp *tokenomicsResponse) tokenomicsTally {
	liveCounts, liveLastSeen := tokenomicsQueryLiveHits(ctx, database, sinceSec)

	var tally tokenomicsTally
	ev := tokenomicsEvaluatorFor(rules)
	ev.warm()

	for _, entry := range tokenomicsCatalog {
		probe := tokenomicsRunOneProbe(ev, entry)
		tally.note(entry, probe, &resp.Reasons)

		live := tokenomicsLiveFor(entry, liveCounts, liveLastSeen)
		if live.Count > 0 {
			tally.rulesWithLiveHits++
		}

		resp.Techniques = append(resp.Techniques, tokenomicsTechnique{
			ID: entry.id, Label: entry.label, RuleID: entry.ruleID, Expected: entry.expected,
			Probe: probe,
			Live:  live,
		})
	}
	return tally
}

func tokenomicsRunOneProbe(ev *tokenomicsEvaluator, entry tokenomicsCatalogEntry) tokenomicsProbe {
	inputBytes, merr := json.Marshal(entry.input)
	if merr != nil {
		inputBytes = []byte("{}")
	}

	t0 := time.Now()
	decision, actualRuleID, _ := ev.evaluate(entry.tool, inputBytes)
	ms := float64(time.Since(t0)) / float64(time.Millisecond)

	var ruleIDPtr *string
	if actualRuleID != "" {
		id := actualRuleID
		ruleIDPtr = &id
	}

	expectedDecision := tokenomicsNormalizeExpected(entry.expected)
	pass := entry.accepts(actualRuleID) && decision == expectedDecision

	var errPtr *string
	if !pass {
		msg := fmt.Sprintf("%s: expected rule %s to fire %s (decision %q); evaluator returned decision=%q ruleId=%q",
			entry.id, entry.wantRuleText(), entry.expected, expectedDecision, decision, actualRuleID)
		msg += tokenomicsLoadErrorNote(ev, decision)
		if entry.advisory {
			msg += " (advisory: permanently shadowed by a higher-priority rule in this ruleset — not verdict-gating)"
		}
		errPtr = &msg
	}
	return tokenomicsProbe{
		Tool: entry.tool, Input: json.RawMessage(inputBytes),
		Actual: decision, RuleID: ruleIDPtr, Pass: pass, MS: ms, Error: errPtr,
	}
}

func tokenomicsLiveFor(entry tokenomicsCatalogEntry, liveCounts, liveLastSeen map[string]int64) tokenomicsLive {
	count := liveCounts[entry.ruleID]
	var lastSeenPtr *int64
	if ls, ok := liveLastSeen[entry.ruleID]; ok {
		v := ls
		lastSeenPtr = &v
	}
	return tokenomicsLive{Count: count, LastSeen: lastSeenPtr}
}

func (r *Router) tokenomicsHarnessPhase(ctx context.Context, sinceSec int64, resp *tokenomicsResponse) (observedHarnesses, wiredHarnesses int) {
	snap := r.tokenomicsSnapshot(ctx, resp)
	preResults := tokenomicsCapabilityResults(snap, "pre-tool-hook")
	postResults := tokenomicsCapabilityResults(snap, "post-tool-hook")
	observedByClient := tokenomicsQueryObservedHarnesses(ctx, r.db, sinceSec)

	for _, hid := range hpHarnessOrder {
		row, wired := tokenomicsHarnessRow(resp, hid, observedByClient, preResults, postResults)
		if row.Observed {
			observedHarnesses++
		}
		if wired {
			wiredHarnesses++
		}
		resp.Harnesses = append(resp.Harnesses, row)
	}
	return observedHarnesses, wiredHarnesses
}

func (r *Router) tokenomicsSnapshot(ctx context.Context, resp *tokenomicsResponse) hpResponse {
	if ctx.Err() != nil {
		return hpResponse{}
	}
	snap, ready := r.hpSnapshotWithin(tokenomicsHPWait)
	if !ready {
		resp.pending = true
		resp.Reasons = append(resp.Reasons, "harness hook probes are still running: the hook states show as unknown for now")
	}
	return snap
}

func tokenomicsHarnessNote(clientKey, hid string) string {
	switch {
	case clientKey == "":
		return "no distinct audit_log `client` id is assigned to this harness — attribution unavailable, treated as unobserved"
	case clientKey != hid:
		return fmt.Sprintf("audit_log attribution uses client id %q for harness %q", clientKey, hid)
	}
	return ""
}

func tokenomicsHarnessRow(resp *tokenomicsResponse, hid string, observedByClient map[string]int64, preResults, postResults map[string]*hpResult) (row tokenomicsHarnessInfo, wired bool) {
	clientKey := tokenomicsHarnessClientKey(hid)
	sessions := int64(0)
	if clientKey != "" {
		sessions = observedByClient[clientKey]
	}
	pre := tokenomicsHookWireState(tokenomicsResultStatus(preResults, hid))
	post := tokenomicsHookWireState(tokenomicsResultStatus(postResults, hid))
	row = tokenomicsHarnessInfo{
		ID: hid, Observed: sessions > 0, Sessions: sessions,
		PreToolHook: pre, PostToolHook: post, State: "n/a", Note: tokenomicsHarnessNote(clientKey, hid),
	}
	switch {
	case !row.Observed:
		if row.Note == "" {
			row.Note = "not observed in the last windowSec of audit_log — excluded from the verdict"
		}
	case resp.pending:
		row.Note = "hook probes are still running"
	case pre == "wired" && post == "wired":
		row.State = "wired"
		wired = true
	default:
		row.State = "unwired"
		reason := fmt.Sprintf("harness %s observed (%d sessions in window) but not fully wired: preToolHook=%s postToolHook=%s", hid, sessions, pre, post)
		resp.Reasons = append(resp.Reasons, reason)
	}
	return row, wired
}

func tokenomicsEvaluate(rules []db.Rule, tool string, input json.RawMessage) (decision, ruleID, sourceFile string) {
	return tokenomicsEvaluatorFor(rules).evaluate(tool, input)
}

const tokenomicsLoadErrorDecision = "error"

var tokenomicsLoadEngine = func(rules []db.Rule) (*goengine.Engine, error) {
	rules = guardrails.ApplyToRules(rules)

	_, _, ruleMeta, _, serErr := serialize.BuildWire(rules)
	if serErr != nil {
		ruleMeta = make([]engine.RuleMeta, len(rules))
	}
	eng := goengine.NewConfigured()
	if loadErr := eng.LoadRules(rules, ruleMeta, true); loadErr != nil {
		return nil, loadErr
	}
	return eng, nil
}

type tokenomicsEvaluator struct {
	rules   []db.Rule
	once    sync.Once
	eng     *goengine.Engine
	loadErr error
}

func tokenomicsEvaluatorFor(rules []db.Rule) *tokenomicsEvaluator {
	return &tokenomicsEvaluator{rules: rules}
}

func (e *tokenomicsEvaluator) load() {
	e.once.Do(func() {
		eng, err := tokenomicsLoadEngine(e.rules)
		if err != nil {
			fmt.Fprintf(os.Stderr, "[ssg] tokenomics: rules failed to load: %v\n", err)
		}
		e.eng, e.loadErr = eng, err
	})
}

func (e *tokenomicsEvaluator) warm() {
	if len(e.rules) > 0 && gmode.Effective() != gmode.Off {
		e.load()
	}
}

func (e *tokenomicsEvaluator) loadError() error {
	e.load()
	return e.loadErr
}

func tokenomicsLoadErrorNote(ev *tokenomicsEvaluator, decision string) string {
	if decision != tokenomicsLoadErrorDecision {
		return ""
	}
	if loadErr := ev.loadError(); loadErr != nil {
		return "; rule load error: " + loadErr.Error()
	}
	return ""
}

func (e *tokenomicsEvaluator) evaluate(tool string, input json.RawMessage) (decision, ruleID, sourceFile string) {
	m := gmode.Effective()
	if m == gmode.Off || len(e.rules) == 0 {
		return wire.Allow, "", ""
	}
	e.load()
	if e.eng == nil {
		return tokenomicsLoadErrorDecision, "", ""
	}
	e.eng.ResetGuards()
	resp := e.eng.Evaluate(goengine.EvalRequest{
		Tool:                 tool,
		Input:                input,
		PID:                  os.Getpid(),
		RuleWriteEnforcement: true,
	})
	if !resp.Matched || resp.Result == nil {
		return wire.Allow, "", ""
	}
	gmode.Apply(resp.Result, m)
	return resp.Result.Decision, resp.Result.RuleID, resp.Result.SourceFile
}

func tokenomicsQueryLiveHits(ctx context.Context, database *db.DB, sinceSec int64) (counts map[string]int64, lastSeen map[string]int64) {
	counts = map[string]int64{}
	lastSeen = map[string]int64{}
	if database == nil || database.SQLDB() == nil {
		return
	}
	rows, err := database.SQLDB().QueryContext(ctx, db.AuditTokenomicsLiveHitsSQL, sinceSec)
	if err != nil {
		return
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var ruleID string
		var count, last int64
		if rows.Scan(&ruleID, &count, &last) != nil {
			continue
		}
		counts[ruleID] = count
		lastSeen[ruleID] = last
	}
	return
}

func tokenomicsQueryObservedHarnesses(ctx context.Context, database *db.DB, sinceSec int64) map[string]int64 {
	out := map[string]int64{}
	if database == nil || database.SQLDB() == nil {
		return out
	}
	rows, err := database.SQLDB().QueryContext(ctx,
		`SELECT client, COUNT(*) AS count
		 FROM audit_log
		 WHERE client IS NOT NULL AND client != '' AND timestamp >= ?
		 GROUP BY client`, sinceSec)
	if err != nil {
		return out
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var client string
		var count int64
		if rows.Scan(&client, &count) != nil {
			continue
		}
		out[client] = count
	}
	return out
}

func tokenomicsHarnessClientKey(harnessID string) string {
	switch harnessID {
	case "agy":
		return "antigravity"
	case "generic-mcp":
		return ""
	case "grok":
		return "grok"
	default:
		return harnessID
	}
}

func tokenomicsCapabilityResults(snap hpResponse, capID string) map[string]*hpResult {
	for _, c := range snap.Capabilities {
		if c.ID == capID {
			return c.Results
		}
	}
	return nil
}

func tokenomicsResultStatus(results map[string]*hpResult, harnessID string) string {
	res, ok := results[harnessID]
	if !ok || res == nil {
		return ""
	}
	return res.Status
}

func tokenomicsHookWireState(status string) string {
	switch status {
	case "full", "partial":
		return "wired"
	case "none", "planned":
		return "unwired"
	default:
		return "unknown"
	}
}
