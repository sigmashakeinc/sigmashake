package terminal

import (
	"context"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/ccusage"
	"github.com/sigmashakeinc/ssg-go/internal/winhide"
)

const (
	staggerPeriod        = 5 * time.Hour
	staggerPeriodMinutes = 300
	staggerMinGapMinutes = 15
	staggerMinAccounts   = 2
	staggerSlack         = 2 * time.Minute
	staggerPrimeGuard    = staggerPeriod - 5*time.Minute
	staggerFailBackoff   = 15 * time.Minute
	staggerPrimeTimeout  = 90 * time.Second
	staggerInterval      = 60 * time.Second
	staggerScanStep      = time.Minute

	staggerPrimeDirName    = "stagger-prime"
	staggerDefaultPrimeDir = "default-prime"
)

var staggerPeriodMs = staggerPeriod.Milliseconds()

type ClaudeStaggerSettings struct {
	Enabled    *bool `json:"enabled"`
	GapMinutes int   `json:"gapMinutes"`
}

func (s ClaudeStaggerSettings) On() bool { return s.Enabled != nil && *s.Enabled }

func (s ClaudeStaggerSettings) normalized() ClaudeStaggerSettings {
	on := s.On()
	s.Enabled = &on
	return s
}

func validStaggerGap(g int) bool {
	return g == 0 || (g >= staggerMinGapMinutes && g <= staggerPeriodMinutes)
}

func staggerGapMinutes(setting, n int) int {
	if setting > 0 {
		return setting
	}
	return staggerPeriodMinutes / max(n, 1)
}

type StaggerAccount struct {
	ID                         string
	Order                      int
	Email                      string
	Enabled, SignedIn          bool
	UsageKnown                 bool
	LastResort                 bool
	ExhaustedUntil             int64
	ResetsAt                   int64
	LastPrimeAt, PrimeFailedAt int64
}

type StaggerPlan struct {
	N           int
	GapMinutes  int
	PrimeID     string
	NextPrimeAt map[string]int64
}

type staggerGroup struct {
	id                          string
	order                       int
	ids                         []string
	resetsAt, lastPrimeAt, fail int64
	lastResort                  bool
}

func staggerGroups(in []StaggerAccount, nowMs int64) []staggerGroup {
	sorted := append([]StaggerAccount(nil), in...)
	sortStaggerAccounts(sorted)
	idx := map[string]int{}
	var gs []staggerGroup
	for _, a := range sorted {
		if !staggerSlotUsable(a, nowMs) {
			continue
		}
		key := "id:" + a.ID
		if e := strings.ToLower(strings.TrimSpace(a.Email)); e != "" {
			key = "mail:" + e
		}
		i, ok := idx[key]
		if !ok {
			i = len(gs)
			idx[key] = i
			gs = append(gs, staggerGroup{id: a.ID, order: a.Order})
		}
		gs[i].addStaggerAccount(a)
	}
	return gs
}

func sortStaggerAccounts(sorted []StaggerAccount) {
	sort.Slice(sorted, func(i, j int) bool {
		if sorted[i].Order != sorted[j].Order {
			return sorted[i].Order < sorted[j].Order
		}
		return sorted[i].ID < sorted[j].ID
	})
}

func staggerSlotUsable(a StaggerAccount, nowMs int64) bool {
	return a.Enabled && a.SignedIn && a.UsageKnown && a.ExhaustedUntil <= nowMs
}

func (g *staggerGroup) addStaggerAccount(a StaggerAccount) {
	if g.id == DefaultClaudeAccountID && a.ID != DefaultClaudeAccountID {
		g.id, g.order = a.ID, a.Order
	}
	g.ids = append(g.ids, a.ID)
	g.resetsAt = max(g.resetsAt, a.ResetsAt)
	g.lastPrimeAt = max(g.lastPrimeAt, a.LastPrimeAt)
	g.fail = max(g.fail, a.PrimeFailedAt)
	g.lastResort = g.lastResort || a.LastResort
}

func staggerDist(a, b int64) int64 {
	d := a - b
	if d < 0 {
		d = -d
	}
	d %= staggerPeriodMs
	return min(d, staggerPeriodMs-d)
}

func staggerLargestGap(ring []int64) int64 {
	if len(ring) == 1 {
		return staggerPeriodMs
	}
	s := append([]int64(nil), ring...)
	sort.Slice(s, func(i, j int) bool { return s[i] < s[j] })
	largest := s[0] + staggerPeriodMs - s[len(s)-1]
	for i := 1; i < len(s); i++ {
		largest = max(largest, s[i]-s[i-1])
	}
	return largest
}

func staggerFits(ring []int64, tMs int64, gap time.Duration) bool {
	if len(ring) == 0 {
		return true
	}
	want := min(gap.Milliseconds(), staggerLargestGap(ring)/2) - staggerSlack.Milliseconds()
	c := tMs % staggerPeriodMs
	for _, r := range ring {
		if staggerDist(c, r) < want {
			return false
		}
	}
	return true
}

func staggerScan(ring []int64, startMs int64, gap time.Duration) int64 {
	for t := startMs; t <= startMs+staggerPeriodMs; t += staggerScanStep.Milliseconds() {
		if staggerFits(ring, t, gap) {
			return t
		}
	}
	return 0
}

func PlanStagger(in []StaggerAccount, gapMinutes int, now time.Time) StaggerPlan {
	nowMs := now.UnixMilli()
	gs := staggerGroups(in, nowMs)
	plan := StaggerPlan{
		N:           len(gs),
		GapMinutes:  staggerGapMinutes(gapMinutes, len(gs)),
		NextPrimeAt: map[string]int64{},
	}
	gap := time.Duration(plan.GapMinutes) * time.Minute
	if len(gs) < staggerMinAccounts {
		return plan
	}

	ring, idle := staggerRingAndIdle(gs, nowMs)
	sortStaggerIdle(idle)

	primed := pickStaggerPrime(idle, ring, nowMs, gap)
	if primed != nil {
		plan.PrimeID = primed.id
		ring = append(ring, nowMs%staggerPeriodMs)
	}
	fillStaggerNextPrime(&plan, idle, primed, ring, nowMs, gap)
	return plan
}

func staggerRingAndIdle(gs []staggerGroup, nowMs int64) (ring []int64, idle []*staggerGroup) {
	for i := range gs {
		g := &gs[i]
		reset := g.resetsAt
		if g.lastPrimeAt > 0 && nowMs-g.lastPrimeAt < staggerPrimeGuard.Milliseconds() {
			reset = max(reset, g.lastPrimeAt+staggerPeriodMs)
		}
		if reset > nowMs {
			ring = append(ring, reset%staggerPeriodMs)
			continue
		}
		if g.lastResort {
			continue
		}
		idle = append(idle, g)
	}
	return ring, idle
}

func sortStaggerIdle(idle []*staggerGroup) {
	sort.Slice(idle, func(i, j int) bool {
		if idle[i].order != idle[j].order {
			return idle[i].order < idle[j].order
		}
		return idle[i].id < idle[j].id
	})
}

func pickStaggerPrime(idle []*staggerGroup, ring []int64, nowMs int64, gap time.Duration) *staggerGroup {
	if !staggerFits(ring, nowMs, gap) {
		return nil
	}
	for _, g := range idle {
		if g.fail == 0 || nowMs-g.fail >= staggerFailBackoff.Milliseconds() {
			return g
		}
	}
	return nil
}

func fillStaggerNextPrime(plan *StaggerPlan, idle []*staggerGroup, primed *staggerGroup, ring []int64, nowMs int64, gap time.Duration) {
	for _, g := range idle {
		next := nowMs
		if g != primed {
			start := nowMs
			if g.fail > 0 {
				start = max(start, g.fail+staggerFailBackoff.Milliseconds())
			}
			next = staggerScan(ring, start, gap)
		}
		if next == 0 {
			continue
		}
		for _, id := range g.ids {
			plan.NextPrimeAt[id] = next
		}
	}
}

func (s *ClaudeAccountStore) staggerInputs(withUsage bool) ([]StaggerAccount, error) {
	accts, err := s.List()
	if err != nil {
		return nil, err
	}
	out := make([]StaggerAccount, 0, len(accts))
	for _, a := range accts {
		id := s.Identity(a)
		in := StaggerAccount{
			ID: a.ID, Order: a.Order, Email: id.Email,
			Enabled: a.Enabled, SignedIn: id.SignedIn, UsageKnown: true, LastResort: a.LastResort,
			ExhaustedUntil: a.ExhaustedUntil, LastPrimeAt: a.LastPrimeAt, PrimeFailedAt: a.PrimeFailedAt,
		}
		if withUsage && a.Enabled && id.SignedIn {
			d := s.Usage(a)
			in.UsageKnown, in.ResetsAt = d.Known, d.FiveHourResetsAt
		}
		out = append(out, in)
	}
	return out, nil
}

func (s *ClaudeAccountStore) StaggerPlan(now time.Time) (StaggerPlan, error) {
	st, err := s.Settings()
	if err != nil {
		return StaggerPlan{}, err
	}
	if !st.Stagger.On() {
		return StaggerPlan{NextPrimeAt: map[string]int64{}}, nil
	}
	in, err := s.staggerInputs(true)
	if err != nil {
		return StaggerPlan{}, err
	}
	return PlanStagger(in, st.Stagger.GapMinutes, now), nil
}

func (s *ClaudeAccountStore) StaggerGapMinutes(now time.Time) (int, error) {
	gap, _, err := s.StaggerSummary(now)
	return gap, err
}

func (s *ClaudeAccountStore) StaggerSummary(now time.Time) (gap, eligible int, err error) {
	st, err := s.Settings()
	if err != nil {
		return 0, 0, err
	}
	in, err := s.staggerInputs(false)
	if err != nil {
		return 0, 0, err
	}
	p := PlanStagger(in, st.Stagger.GapMinutes, now)
	return p.GapMinutes, p.N, nil
}

func (s *ClaudeAccountStore) RecordPrime(id string, at time.Time, ok bool) error {
	_, err := s.mutate(id, func(r *claudeAccountRecord) error {
		if ok {
			r.LastPrimeAt, r.PrimeFailedAt = at.UnixMilli(), 0
		} else {
			r.PrimeFailedAt = at.UnixMilli()
		}
		return nil
	})
	return err
}

type StaggerPrimeFunc func(ctx context.Context, configDir, workDir string) error

var staggerEnvDrop = []string{
	"CLAUDE_CONFIG_DIR", "CLAUDE_CODE_OAUTH_TOKEN", "ANTHROPIC_API_KEY", "ANTHROPIC_AUTH_TOKEN", "ANTHROPIC_BASE_URL",
	"CLAUDE_CODE_USE_BEDROCK", "CLAUDE_CODE_USE_VERTEX", "CLAUDE_CODE_USE_FOUNDRY",
	"ANTHROPIC_BEDROCK_BASE_URL", "ANTHROPIC_VERTEX_BASE_URL",
}

func staggerEnv(env []string, configDir string) []string {
	out := make([]string, 0, len(env)+1)
	for _, kv := range env {
		k, _, _ := strings.Cut(kv, "=")
		drop := false
		for _, d := range staggerEnvDrop {
			drop = drop || strings.EqualFold(k, d)
		}
		if !drop {
			out = append(out, kv)
		}
	}
	if configDir != "" {
		out = append(out, "CLAUDE_CONFIG_DIR="+configDir)
	}
	return out
}

func runStaggerPrime(ctx context.Context, configDir, workDir string) error {
	ag, _ := AgentByID(claudeAgentID)
	bin, err := lookPath(ag.Bin)
	if err != nil {
		return fmt.Errorf("claude binary not found: %w", err)
	}
	cmd := exec.CommandContext(ctx, bin, "-p", "ok", "--model", "haiku", "--no-session-persistence", "--tools", "")
	cmd.Dir = workDir
	cmd.Env = staggerEnv(os.Environ(), configDir)
	winhide.Hide(cmd)
	return cmd.Run()
}

type StaggerLoop struct {
	store    func() *ClaudeAccountStore
	now      func() time.Time
	prime    StaggerPrimeFunc
	interval time.Duration

	mu     sync.Mutex
	cancel context.CancelFunc
	wg     sync.WaitGroup
}

func NewStaggerLoop() *StaggerLoop {
	return &StaggerLoop{store: ActiveClaudeAccountStore, now: time.Now, prime: runStaggerPrime, interval: staggerInterval}
}

func (l *StaggerLoop) Start() {
	ctx, cancel := context.WithCancel(context.Background())
	l.mu.Lock()
	l.cancel = cancel
	l.mu.Unlock()
	l.wg.Add(1)
	go l.run(ctx)
}

func (l *StaggerLoop) Stop() {
	l.mu.Lock()
	if l.cancel != nil {
		l.cancel()
	}
	l.mu.Unlock()
	l.wg.Wait()
}

func (l *StaggerLoop) run(ctx context.Context) {
	defer l.wg.Done()
	t := time.NewTicker(l.interval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			l.safeRunOnce(ctx)
		}
	}
}

func (l *StaggerLoop) safeRunOnce(ctx context.Context) {
	defer func() {
		if r := recover(); r != nil {
			log.Printf("[terminal/claude-stagger] internal error: %v", r)
		}
	}()
	l.RunOnce(ctx)
}

func (l *StaggerLoop) RunOnce(ctx context.Context) {
	store := l.store()
	now := l.now()
	plan, err := store.StaggerPlan(now)
	if err != nil {
		log.Printf("[terminal/claude-stagger] cannot plan: %v", err)
		return
	}
	if plan.PrimeID == "" {
		return
	}
	id := plan.PrimeID
	result := "ok"
	dir, err := l.primeOne(ctx, store, id)
	if err != nil {
		result = "failed: " + err.Error()
	}
	if rerr := store.RecordPrime(id, now, err == nil); rerr != nil {
		log.Printf("[terminal/claude-stagger] account %s: cannot record the prime: %v", id, rerr)
	}
	if err == nil {
		ccusage.ForConfigDir(dir).Invalidate()
	}
	log.Printf("[terminal/claude-stagger] prime account=%s result=%s expectedReset=%s", id, result, now.Add(staggerPeriod).UTC().Format(time.RFC3339))
}

func (l *StaggerLoop) primeOne(ctx context.Context, store *ClaudeAccountStore, id string) (string, error) {
	a, err := store.Get(id)
	if err != nil {
		return "", err
	}
	dir, _ := store.accountDir(a)
	if err := store.VerifyGoverned(a); err != nil {
		return dir, err
	}
	work := filepath.Join(store.accountsRoot, staggerDefaultPrimeDir)
	if dir != "" {
		work = filepath.Join(dir, staggerPrimeDirName)
	}
	if err := os.MkdirAll(work, 0o700); err != nil {
		return dir, err
	}
	if err := os.Chmod(work, 0o700); err != nil {
		return dir, err
	}
	ctx, cancel := context.WithTimeout(ctx, staggerPrimeTimeout)
	defer cancel()
	return dir, l.prime(ctx, dir, work)
}
