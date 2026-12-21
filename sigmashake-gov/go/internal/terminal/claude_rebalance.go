package terminal

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log"
	"math"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	rebalanceDefaultWindowMinutes = 60
	rebalanceMinWindowMinutes     = 15
	rebalanceMaxWindowMinutes     = 240
	rebalanceDefaultMinLeftPct    = 30
	rebalanceMinLeftPct           = 10
	rebalanceMaxLeftPct           = 90

	rebalanceDefaultSpreadAbovePct = 70
	rebalanceMinSpreadAbovePct     = 50
	rebalanceMaxSpreadAbovePct     = 95
	rebalanceSpreadQuietAfter      = 10 * time.Minute
	rebalanceSpreadMovesPerPass    = 3

	rebalanceMinAccounts           = 2
	rebalanceInterval              = 5 * time.Minute
	rebalanceIdleAfter             = 60 * time.Second
	rebalanceMoveGap               = 30 * time.Minute
	rebalanceNoReturn              = 2 * time.Hour
	rebalanceExhaustedMovesPerPass = 6
	rebalanceMaxPerAccount         = 64
	claudeCacheColdAfter           = 60 * time.Minute
)

var rebalanceDrainInterval = time.Minute

type ClaudeRebalanceSettings struct {
	Enabled        *bool `json:"enabled"`
	WindowMinutes  int   `json:"windowMinutes"`
	MinLeftPct     int   `json:"minLeftPct"`
	SpreadAbovePct int   `json:"spreadAbovePct"`
	PerAccountMax  int   `json:"perAccountMax"`
}

func (r ClaudeRebalanceSettings) On() bool { return r.Enabled == nil || *r.Enabled }

func (r ClaudeRebalanceSettings) normalized() ClaudeRebalanceSettings {
	on := r.On()
	r.Enabled = &on
	if r.WindowMinutes < rebalanceMinWindowMinutes || r.WindowMinutes > rebalanceMaxWindowMinutes {
		r.WindowMinutes = rebalanceDefaultWindowMinutes
	}
	if r.MinLeftPct < rebalanceMinLeftPct || r.MinLeftPct > rebalanceMaxLeftPct {
		r.MinLeftPct = rebalanceDefaultMinLeftPct
	}
	if r.SpreadAbovePct < rebalanceMinSpreadAbovePct || r.SpreadAbovePct > rebalanceMaxSpreadAbovePct {
		r.SpreadAbovePct = rebalanceDefaultSpreadAbovePct
	}
	if r.PerAccountMax < 0 || r.PerAccountMax > rebalanceMaxPerAccount {
		r.PerAccountMax = 0
	}
	return r
}

func (r ClaudeRebalanceSettings) validate() error {
	if rebalanceSetOutOfRange(r.WindowMinutes, rebalanceMinWindowMinutes, rebalanceMaxWindowMinutes) {
		return fmt.Errorf("%w: rebalance windowMinutes must be %d-%d", ErrClaudeAccountInvalid, rebalanceMinWindowMinutes, rebalanceMaxWindowMinutes)
	}
	if rebalanceSetOutOfRange(r.MinLeftPct, rebalanceMinLeftPct, rebalanceMaxLeftPct) {
		return fmt.Errorf("%w: rebalance minLeftPct must be %d-%d", ErrClaudeAccountInvalid, rebalanceMinLeftPct, rebalanceMaxLeftPct)
	}
	if rebalanceSetOutOfRange(r.SpreadAbovePct, rebalanceMinSpreadAbovePct, rebalanceMaxSpreadAbovePct) {
		return fmt.Errorf("%w: rebalance spreadAbovePct must be %d-%d", ErrClaudeAccountInvalid, rebalanceMinSpreadAbovePct, rebalanceMaxSpreadAbovePct)
	}
	if r.PerAccountMax < 0 || r.PerAccountMax > rebalanceMaxPerAccount {
		return fmt.Errorf("%w: rebalance perAccountMax must be 0 (auto) or 1-%d", ErrClaudeAccountInvalid, rebalanceMaxPerAccount)
	}
	return nil
}

func rebalanceSetOutOfRange(v, lo, hi int) bool {
	return v != 0 && (v < lo || v > hi)
}

type RebalanceAccount struct {
	ID                                     string
	Email                                  string
	Order                                  int
	Util                                   float64
	ResetsAt                               int64
	Util5h                                 float64
	WeeklyMin                              int64
	Enabled, SignedIn, Governed, Exhausted bool
	UsageKnown                             bool
	LastResort                             bool
	Known5h                                bool
	Usable                                 bool
	Pick                                   bool
}

func (a RebalanceAccount) eligible() bool {
	return a.Enabled && a.SignedIn && a.Governed && !a.Exhausted
}

func (a RebalanceAccount) needsDrain() bool {
	return a.Enabled && a.SignedIn && a.Exhausted
}

type RebalanceSession struct {
	LastMovedAt             time.Time
	ID                      string
	Account                 string
	LeftAccount             string
	IdleFor                 time.Duration
	OutputQuiet, InputQuiet time.Duration
	Idle                    bool
	LimitCut                bool
}

type RebalanceMove struct {
	SessionID      string
	From, To       string
	TargetResetsAt time.Time
	LeftPct        float64
	FromExhausted  bool
	Spread         bool
	Weekly         bool
}

type RebalancePlan struct {
	Move     *RebalanceMove
	Targets  map[string]bool
	Eligible int
}

type capSkipFunc func(account string, load, limit int)

func claudeSessionCap(live, usable, override int) int {
	switch {
	case override > 0:
		return override
	case usable <= 0:
		return 0
	}
	return (live+usable-1)/usable + 1
}

func claudeHeadroom(leftPct float64, load int) float64 {
	return leftPct / float64(load+1)
}

func claudeHeadroomCmp(aLast bool, aHead float64, bLast bool, bHead float64) int {
	if aLast != bLast {
		if aLast {
			return 1
		}
		return -1
	}
	return cmp.Compare(bHead, aHead)
}

type rebalanceLoad struct {
	by     map[*rebalanceGroup]int
	cap    int
	onSkip capSkipFunc
}

func newRebalanceLoad(gs []*rebalanceGroup, byID map[string]*rebalanceGroup, load map[string]int, override int) *rebalanceLoad {
	usable := 0
	for _, g := range gs {
		if g.rep != nil {
			usable++
		}
	}
	l := &rebalanceLoad{by: map[*rebalanceGroup]int{}}
	live := 0
	for id, n := range load {
		if g := byID[id]; g != nil {
			l.by[g] += n
			live += n
		}
	}
	l.cap = claudeSessionCap(live, usable, override)
	return l
}

func (l *rebalanceLoad) full(g *rebalanceGroup) bool {
	if l.by[g] < l.cap {
		return false
	}
	if l.onSkip != nil {
		l.onSkip(g.rep.ID, l.by[g], l.cap)
	}
	return true
}

type rebalanceGroup struct {
	ids        []string
	rep        *RebalanceAccount
	util       float64
	resets     int64
	util5h     float64
	weeklyMin  int64
	known      bool
	known5h    bool
	lastResort bool
	usable     bool
	pick       bool
}

func rebalanceGroups(in []RebalanceAccount) ([]*rebalanceGroup, map[string]*rebalanceGroup) {
	sorted := append([]RebalanceAccount(nil), in...)
	sortRebalanceAccounts(sorted)
	idx := map[string]*rebalanceGroup{}
	byID := map[string]*rebalanceGroup{}
	var gs []*rebalanceGroup
	for i := range sorted {
		a := &sorted[i]
		key := "id:" + a.ID
		if e := strings.ToLower(strings.TrimSpace(a.Email)); e != "" {
			key = "mail:" + e
		}
		g, ok := idx[key]
		if !ok {
			g = &rebalanceGroup{}
			idx[key] = g
			gs = append(gs, g)
		}
		g.ids = append(g.ids, a.ID)
		byID[a.ID] = g
		g.addAccount(a)
	}
	return gs, byID
}

func sortRebalanceAccounts(sorted []RebalanceAccount) {
	sort.Slice(sorted, func(i, j int) bool {
		if sorted[i].Order != sorted[j].Order {
			return sorted[i].Order < sorted[j].Order
		}
		return sorted[i].ID < sorted[j].ID
	})
}

func (g *rebalanceGroup) addAccount(a *RebalanceAccount) {
	g.lastResort = g.lastResort || a.LastResort
	g.usable, g.pick = g.usable || a.Usable, g.pick || a.Pick
	if a.WeeklyMin > 0 && (g.weeklyMin == 0 || a.WeeklyMin < g.weeklyMin) {
		g.weeklyMin = a.WeeklyMin
	}
	if a.UsageKnown {
		g.addUsage(a)
	}
	if a.eligible() && g.takesRep(a) {
		g.rep = a
	}
}

func (g *rebalanceGroup) addUsage(a *RebalanceAccount) {
	g.known = true
	g.util = math.Max(g.util, a.Util)
	g.resets = max(g.resets, a.ResetsAt)
	if a.Known5h {
		g.known5h = true
		g.util5h = math.Max(g.util5h, a.Util5h)
	}
}

func (g *rebalanceGroup) takesRep(a *RebalanceAccount) bool {
	return g.rep == nil || (g.rep.ID == DefaultClaudeAccountID && a.ID != DefaultClaudeAccountID)
}

func PlanRebalance(accts []RebalanceAccount, sessions []RebalanceSession, set ClaudeRebalanceSettings, now time.Time) RebalancePlan {
	return PlanRebalanceLive(accts, sessions, nil, set, now, nil)
}

func planRebalance(accts []RebalanceAccount, sessions []RebalanceSession, set ClaudeRebalanceSettings, now time.Time, allowSpread bool) RebalancePlan {
	return planRebalanceLive(accts, sessions, nil, set, now, nil, allowSpread)
}

func PlanRebalanceLive(accts []RebalanceAccount, sessions []RebalanceSession, live map[string]int, set ClaudeRebalanceSettings, now time.Time, onSkip capSkipFunc) RebalancePlan {
	return planRebalanceLive(accts, sessions, live, set, now, onSkip, true)
}

func planRebalanceLive(accts []RebalanceAccount, sessions []RebalanceSession, live map[string]int, set ClaudeRebalanceSettings, now time.Time, onSkip capSkipFunc, allowSpread bool) RebalancePlan {
	plan := RebalancePlan{Targets: map[string]bool{}}
	if !set.On() {
		return plan
	}
	set = set.normalized()
	gs, byID := rebalanceGroups(accts)
	plan.Eligible = countEligibleGroups(gs)
	ld := newRebalanceLoad(gs, byID, rebalanceLoadByID(sessions, live), set.PerAccountMax)
	ld.onSkip = onSkip
	w := newRebalanceWindow(now, set)
	targets := rebalanceTargets(gs, plan.Eligible, set, w)
	for _, t := range targets {
		for _, id := range t.ids {
			plan.Targets[id] = true
		}
	}
	if len(sessions) == 0 {
		return plan
	}
	plan.Move = planFirstMove(accts, gs, byID, targets, sessions, set, w, ld, plan.Eligible, allowSpread)
	return plan
}

func planFirstMove(accts []RebalanceAccount, gs []*rebalanceGroup, byID map[string]*rebalanceGroup, targets []*rebalanceGroup, sessions []RebalanceSession, set ClaudeRebalanceSettings, w rebalanceWindow, ld *rebalanceLoad, eligible int, allowSpread bool) *RebalanceMove {
	if m := planExhaustedMove(accts, gs, byID, sessions, set, w, ld); m != nil {
		return m
	}
	if allowSpread && eligible >= rebalanceMinAccounts {
		if m := planSpreadMove(gs, byID, sessions, set, w, ld); m != nil {
			return m
		}
	}
	if m := planNormalMove(targets, byID, sessions, w, ld); m != nil || eligible < rebalanceMinAccounts {
		return m
	}
	return planWeeklyMove(gs, byID, sessions, set, w, ld)
}

type rebalanceWindow struct {
	now    time.Time
	nowMs  int64
	soonMs int64
}

func newRebalanceWindow(now time.Time, set ClaudeRebalanceSettings) rebalanceWindow {
	soon := now.Add(time.Duration(set.WindowMinutes) * time.Minute)
	return rebalanceWindow{now: now, nowMs: now.UnixMilli(), soonMs: soon.UnixMilli()}
}

func (w rebalanceWindow) endsSoon(resets int64) bool {
	return resets > w.nowMs && resets <= w.soonMs
}

func (g *rebalanceGroup) hasQuota(set ClaudeRebalanceSettings) bool {
	return g.rep != nil && g.known && g.util <= float64(100-set.MinLeftPct)
}

func countEligibleGroups(gs []*rebalanceGroup) int {
	n := 0
	for _, g := range gs {
		if g.rep != nil {
			n++
		}
	}
	return n
}

func rebalanceLoadByID(sessions []RebalanceSession, live map[string]int) map[string]int {
	if live != nil {
		return live
	}
	perID := map[string]int{}
	for _, s := range sessions {
		perID[s.Account]++
	}
	return perID
}

func rebalanceTargets(gs []*rebalanceGroup, eligible int, set ClaudeRebalanceSettings, w rebalanceWindow) []*rebalanceGroup {
	if eligible < rebalanceMinAccounts {
		return nil
	}
	var targets []*rebalanceGroup
	for _, g := range gs {
		if !g.lastResort && g.hasQuota(set) && w.endsSoon(g.resets) {
			targets = append(targets, g)
		}
	}
	return targets
}

func planNormalMove(targets []*rebalanceGroup, byID map[string]*rebalanceGroup, sessions []RebalanceSession, w rebalanceWindow, ld *rebalanceLoad) *RebalanceMove {
	sort.SliceStable(targets, func(i, j int) bool { return targetBefore(targets[i], targets[j]) })
	for _, t := range targets {
		if ld.full(t) {
			continue
		}
		if best := bestMoveSession(t, byID, sessions, w); best != nil {
			return &RebalanceMove{
				SessionID: best.ID, From: best.Account, To: t.rep.ID,
				TargetResetsAt: time.UnixMilli(t.resets), LeftPct: 100 - t.util,
			}
		}
	}
	return nil
}

const rebalanceWeeklyGapMin = 60

func weeklyGain(t, src *rebalanceGroup) bool {
	return src != t && t.weeklyMin > 0 && src.weeklyMin > 0 && src.weeklyMin-t.weeklyMin >= rebalanceWeeklyGapMin
}

func weeklyTarget(gs []*rebalanceGroup, set ClaudeRebalanceSettings, nowMs int64) *rebalanceGroup {
	for _, g := range gs {
		if g.pick && g.usable && g.rep != nil && !g.lastResort && g.weeklyMin > 0 &&
			g.util5hNow(nowMs) <= float64(100-set.MinLeftPct) && !g.spreadHot(set, nowMs) {
			return g
		}
	}
	return nil
}

func rebalanceWeeklyWork(gs []*rebalanceGroup, set ClaudeRebalanceSettings, nowMs int64) bool {
	t := weeklyTarget(gs, set, nowMs)
	if t == nil {
		return false
	}
	for _, g := range gs {
		if weeklyGain(t, g) {
			return true
		}
	}
	return false
}

func planWeeklyMove(gs []*rebalanceGroup, byID map[string]*rebalanceGroup, sessions []RebalanceSession, set ClaudeRebalanceSettings, w rebalanceWindow, ld *rebalanceLoad) *RebalanceMove {
	t := weeklyTarget(gs, set, w.nowMs)
	if t == nil || ld.full(t) {
		return nil
	}
	best := bestWeeklySession(t, byID, sessions, w)
	if best == nil {
		return nil
	}
	return &RebalanceMove{
		SessionID: best.ID, From: best.Account, To: t.rep.ID,
		TargetResetsAt: time.UnixMilli(t.weeklyMin * 60000), LeftPct: 100 - t.util, Weekly: true,
	}
}

func bestWeeklySession(t *rebalanceGroup, byID map[string]*rebalanceGroup, sessions []RebalanceSession, w rebalanceWindow) *RebalanceSession {
	var best *RebalanceSession
	var bestMin int64
	for i := range sessions {
		s := &sessions[i]
		src := byID[s.Account]
		if !weeklyCandidate(s, src, t, byID, w) {
			continue
		}
		if best == nil || src.weeklyMin > bestMin || (src.weeklyMin == bestMin && s.ID < best.ID) {
			best, bestMin = s, src.weeklyMin
		}
	}
	return best
}

func weeklyCandidate(s *RebalanceSession, src, t *rebalanceGroup, byID map[string]*rebalanceGroup, w rebalanceWindow) bool {
	if !s.Idle || src == nil || !weeklyGain(t, src) {
		return false
	}
	return !w.endsSoon(src.resets) && !movedTooRecently(s, t, byID, w.now)
}

func targetBefore(a, b *rebalanceGroup) bool {
	if a.resets != b.resets {
		return a.resets < b.resets
	}
	return usageBefore(a, b)
}

func usageBefore(a, b *rebalanceGroup) bool {
	if a.util != b.util {
		return a.util < b.util
	}
	return claudeAccountLess(ClaudeAccount{ID: a.rep.ID, Order: a.rep.Order}, ClaudeAccount{ID: b.rep.ID, Order: b.rep.Order})
}

type moveKey struct {
	reset int64
	util  float64
}

func (a moveKey) before(aID string, b moveKey, bID string) bool {
	switch {
	case a.reset != b.reset:
		return a.reset > b.reset
	case a.util != b.util:
		return a.util < b.util
	}
	return aID < bID
}

func bestMoveSession(t *rebalanceGroup, byID map[string]*rebalanceGroup, sessions []RebalanceSession, w rebalanceWindow) *RebalanceSession {
	var best *RebalanceSession
	var bestKey moveKey
	for i := range sessions {
		s := &sessions[i]
		key, ok := moveCandidate(s, t, byID, w)
		if ok && (best == nil || key.before(s.ID, bestKey, best.ID)) {
			best, bestKey = s, key
		}
	}
	return best
}

func moveCandidate(s *RebalanceSession, t *rebalanceGroup, byID map[string]*rebalanceGroup, w rebalanceWindow) (key moveKey, ok bool) {
	src := byID[s.Account]
	if !s.Idle || src == nil || src == t || !src.known {
		return moveKey{}, false
	}
	if w.endsSoon(src.resets) || movedTooRecently(s, t, byID, w.now) {
		return moveKey{}, false
	}
	key = moveKey{reset: math.MaxInt64, util: src.util}
	if src.resets > w.nowMs {
		key.reset = src.resets
	}
	return key, true
}

func movedTooRecently(s *RebalanceSession, t *rebalanceGroup, byID map[string]*rebalanceGroup, now time.Time) bool {
	if s.LastMovedAt.IsZero() {
		return false
	}
	since := now.Sub(s.LastMovedAt)
	if since < rebalanceMoveGap {
		return true
	}
	return since < rebalanceNoReturn && s.LeftAccount != "" && (s.LeftAccount == t.rep.ID || byID[s.LeftAccount] == t)
}

func planExhaustedMove(accts []RebalanceAccount, gs []*rebalanceGroup, byID map[string]*rebalanceGroup, sessions []RebalanceSession, set ClaudeRebalanceSettings, w rebalanceWindow, ld *rebalanceLoad) *RebalanceMove {
	exhausted := map[string]bool{}
	for _, a := range accts {
		if a.needsDrain() {
			exhausted[a.ID] = true
		}
	}
	if len(exhausted) == 0 {
		return nil
	}
	healthy := healthyRebalanceGroups(gs, set)
	sort.SliceStable(healthy, func(i, j int) bool { return drainTargetBefore(healthy[i], healthy[j], ld.by, w) })
	ordered := append([]RebalanceSession(nil), sessions...)
	sortDrainSessions(ordered)
	for _, s := range ordered {
		if !s.Idle || !exhausted[s.Account] {
			continue
		}
		t := pickDrainTarget(healthy, byID[s.Account], ld)
		if t == nil {
			continue
		}
		return drainMove(s, t)
	}
	return nil
}

func healthyRebalanceGroups(gs []*rebalanceGroup, set ClaudeRebalanceSettings) []*rebalanceGroup {
	var healthy []*rebalanceGroup
	for _, g := range gs {
		if g.hasQuota(set) {
			healthy = append(healthy, g)
		}
	}
	return healthy
}

func sortDrainSessions(ordered []RebalanceSession) {
	sort.Slice(ordered, func(i, j int) bool {
		if ri, rj := drainRank(ordered[i]), drainRank(ordered[j]); ri != rj {
			return ri < rj
		}
		return ordered[i].ID < ordered[j].ID
	})
}

func drainMove(s RebalanceSession, t *rebalanceGroup) *RebalanceMove {
	m := &RebalanceMove{SessionID: s.ID, From: s.Account, To: t.rep.ID, LeftPct: 100 - t.util, FromExhausted: true}
	if t.resets > 0 {
		m.TargetResetsAt = time.UnixMilli(t.resets)
	}
	return m
}

func (g *rebalanceGroup) spreadHot(set ClaudeRebalanceSettings, nowMs int64) bool {
	return g != nil && g.known5h && g.resets > nowMs && g.util5h > float64(set.SpreadAbovePct)
}

func (g *rebalanceGroup) util5hNow(nowMs int64) float64 {
	if !g.known5h || g.resets <= nowMs {
		return 0
	}
	return g.util5h
}

func rebalanceAnySpreadHot(gs []*rebalanceGroup, set ClaudeRebalanceSettings, nowMs int64) bool {
	for _, g := range gs {
		if g.spreadHot(set, nowMs) {
			return true
		}
	}
	return false
}

func planSpreadMove(gs []*rebalanceGroup, byID map[string]*rebalanceGroup, sessions []RebalanceSession, set ClaudeRebalanceSettings, w rebalanceWindow, ld *rebalanceLoad) *RebalanceMove {
	if !rebalanceAnySpreadHot(gs, set, w.nowMs) {
		return nil
	}
	targets := spreadTargets(gs, set, w.nowMs, ld.by)
	for _, s := range spreadSources(sessions, byID) {
		src := byID[s.Account]
		if !spreadSessionReady(s, src, set, w.nowMs) {
			continue
		}
		if m := spreadMoveFor(s, src, targets, byID, w, ld); m != nil {
			return m
		}
	}
	return nil
}

func spreadTargets(gs []*rebalanceGroup, set ClaudeRebalanceSettings, nowMs int64, load map[*rebalanceGroup]int) []*rebalanceGroup {
	thr := float64(set.SpreadAbovePct)
	var targets []*rebalanceGroup
	for _, g := range gs {
		if spreadTargetOK(g, set, nowMs, thr) {
			targets = append(targets, g)
		}
	}
	sortSpreadTargets(targets, nowMs, load)
	return targets
}

func spreadTargetOK(g *rebalanceGroup, set ClaudeRebalanceSettings, nowMs int64, thr float64) bool {
	if g.rep == nil || !g.known || !g.known5h || g.lastResort {
		return false
	}
	if g.util > float64(100-set.MinLeftPct) || g.util5hNow(nowMs) > float64(100-set.MinLeftPct) || g.util5hNow(nowMs) >= thr {
		return false
	}
	return true
}

func sortSpreadTargets(targets []*rebalanceGroup, nowMs int64, load map[*rebalanceGroup]int) {
	sort.SliceStable(targets, func(i, j int) bool {
		a, b := targets[i], targets[j]
		if ua, ub := a.util5hNow(nowMs), b.util5hNow(nowMs); ua != ub {
			return ua < ub
		}
		if load[a] != load[b] {
			return load[a] < load[b]
		}
		return claudeAccountLess(ClaudeAccount{ID: a.rep.ID, Order: a.rep.Order}, ClaudeAccount{ID: b.rep.ID, Order: b.rep.Order})
	})
}

func spreadSources(sessions []RebalanceSession, byID map[string]*rebalanceGroup) []RebalanceSession {
	ordered := append([]RebalanceSession(nil), sessions...)
	use := func(s RebalanceSession) float64 {
		if g := byID[s.Account]; g != nil {
			return g.util5h
		}
		return 0
	}
	sort.SliceStable(ordered, func(i, j int) bool {
		if ui, uj := use(ordered[i]), use(ordered[j]); ui != uj {
			return ui > uj
		}
		return ordered[i].ID < ordered[j].ID
	})
	return ordered
}

func spreadSessionReady(s RebalanceSession, src *rebalanceGroup, set ClaudeRebalanceSettings, nowMs int64) bool {
	if !s.Idle || !src.spreadHot(set, nowMs) {
		return false
	}
	return s.OutputQuiet >= rebalanceSpreadQuietAfter && s.InputQuiet >= rebalanceSpreadQuietAfter
}

func spreadMoveFor(s RebalanceSession, src *rebalanceGroup, targets []*rebalanceGroup, byID map[string]*rebalanceGroup, w rebalanceWindow, ld *rebalanceLoad) *RebalanceMove {
	for _, t := range targets {
		if t == src || movedTooRecently(&s, t, byID, w.now) || ld.full(t) {
			continue
		}
		m := &RebalanceMove{SessionID: s.ID, From: s.Account, To: t.rep.ID, LeftPct: 100 - t.util5hNow(w.nowMs), Spread: true}
		if t.resets > 0 {
			m.TargetResetsAt = time.UnixMilli(t.resets)
		}
		return m
	}
	return nil
}

func drainTargetBefore(a, b *rebalanceGroup, load map[*rebalanceGroup]int, w rebalanceWindow) bool {
	if a.lastResort != b.lastResort {
		return !a.lastResort
	}
	if load[a] != load[b] {
		return load[a] < load[b]
	}
	soonA, soonB := w.endsSoon(a.resets), w.endsSoon(b.resets)
	if soonA != soonB {
		return soonA
	}
	if soonA && a.resets != b.resets {
		return a.resets < b.resets
	}
	return usageBefore(a, b)
}

func drainRank(s RebalanceSession) int {
	switch {
	case s.LimitCut:
		return 0
	case s.IdleFor >= claudeCacheColdAfter:
		return 1
	}
	return 2
}

func pickDrainTarget(healthy []*rebalanceGroup, from *rebalanceGroup, ld *rebalanceLoad) *rebalanceGroup {
	var others []*rebalanceGroup
	for _, t := range healthy {
		if t == from {
			continue
		}
		if !ld.full(t) {
			return t
		}
		others = append(others, t)
	}
	sort.SliceStable(others, func(i, j int) bool {
		a, b := others[i], others[j]
		return claudeHeadroomCmp(a.lastResort, claudeHeadroom(100-a.util, ld.by[a]), b.lastResort, claudeHeadroom(100-b.util, ld.by[b])) < 0
	})
	if len(others) == 0 {
		return nil
	}
	return others[0]
}

func (s *ClaudeAccountStore) rebalanceInputs(now time.Time) ([]RebalanceAccount, error) {
	cands, err := s.Candidates("")
	if err != nil {
		return nil, err
	}
	return s.rebalanceAccounts(cands, now), nil
}

func (s *ClaudeAccountStore) rebalanceAccounts(cands []ClaudeAccountCandidate, now time.Time) []RebalanceAccount {
	out := make([]RebalanceAccount, 0, len(cands))
	pick, hasPick := selectClaudeAccount(cands, now, nil, "", nil)
	for _, c := range cands {
		a := c.Account
		in := RebalanceAccount{ID: a.ID, Order: a.Order, Email: c.Email, Enabled: a.Enabled, SignedIn: c.SignedIn, LastResort: a.LastResort}
		if a.Enabled && c.SignedIn {
			in.Governed = s.VerifyGoverned(a) == nil
			_, gated := claudeUsageGate(c.Usage, now)
			in.Exhausted = gated || a.ExhaustedUntil > now.UnixMilli()
			in.Util, in.UsageKnown = claudeUsageScore(c.Usage)
			in.ResetsAt = c.Usage.FiveHourResetsAt
			in.WeeklyMin = claudeWeeklyResetMin(c.Usage, now)
			in.Usable = claudeKeyOf(c, now).tier == claudeTierUsable
			in.Pick = pick.ID == a.ID && hasPick
			if c.Usage.Known && c.Usage.FiveHourUtil != nil {
				in.Util5h, in.Known5h = *c.Usage.FiveHourUtil, true
			}
		}
		out = append(out, in)
	}
	return out
}

func (s *ClaudeAccountStore) SessionCap(load map[string]int, now time.Time) (int, error) {
	st, err := s.Settings()
	if err != nil {
		return 0, err
	}
	in, err := s.rebalanceInputs(now)
	if err != nil {
		return 0, err
	}
	gs, byID := rebalanceGroups(in)
	return newRebalanceLoad(gs, byID, load, st.Rebalance.PerAccountMax).cap, nil
}

func (s *ClaudeAccountStore) RebalanceTargets(now time.Time) (map[string]bool, error) {
	st, err := s.Settings()
	if err != nil {
		return nil, err
	}
	if !st.Rebalance.On() {
		return map[string]bool{}, nil
	}
	in, err := s.rebalanceInputs(now)
	if err != nil {
		return nil, err
	}
	return PlanRebalance(in, nil, st.Rebalance, now).Targets, nil
}

func (s *Session) rebalanceSnapshot(now time.Time) (RebalanceSession, bool) {
	out, sid, ok := s.rebalanceSnapshotState(now)
	if !ok {
		return RebalanceSession{}, false
	}
	if claudeTranscriptTail(ActiveClaudeAccountStore().claudeHome, sid) == nil {
		return RebalanceSession{}, false
	}
	if fn := rebalanceLastInputAt; fn != nil {
		if at, ok := fn(s); ok && !at.IsZero() {
			out.InputQuiet = now.Sub(at)
		}
	}
	s.rebalanceCheckIdle(&out)
	return out, true
}

var rebalanceLastInputAt = func(s *Session) (at time.Time, ok bool) {
	at = s.OperatorInputAt()
	return at, !at.IsZero()
}

func (s *Session) rebalanceSnapshotState(now time.Time) (out RebalanceSession, sid string, ok bool) {
	s.snapshotMu.Lock()
	defer s.snapshotMu.Unlock()
	if s.dormant || s.claudeFO.running || s.claudeFailoverBlockLocked() != "" {
		return RebalanceSession{}, "", false
	}
	fo := &s.claudeFO
	silentSince := s.lastOutput
	if silentSince.IsZero() {
		if fo.idleSeenAt.IsZero() {
			fo.idleSeenAt = now
		}
		silentSince = fo.idleSeenAt
	} else {
		fo.idleSeenAt = time.Time{}
	}
	out = RebalanceSession{
		ID: s.ID, Account: s.effectiveClaudeAccountLocked(),
		Idle:    now.Sub(silentSince) >= rebalanceIdleAfter,
		IdleFor: now.Sub(silentSince), LimitCut: s.quotaKind != QuotaNone,
		LastMovedAt: fo.lastSwitchAt, LeftAccount: fo.info.FromAccount,
		OutputQuiet: now.Sub(silentSince),
	}
	out.InputQuiet = out.OutputQuiet
	if fo.rebalancedAt.After(out.LastMovedAt) {
		out.LastMovedAt, out.LeftAccount = fo.rebalancedAt, fo.rebalancedFrom
	}
	if fo.info.WaitState != "" {
		out.Idle = false
	}
	return out, s.AgentSessionID, true
}

func (s *Session) rebalanceCheckIdle(out *RebalanceSession) {
	if out.Idle && claudeLiveAgentFresh(s) != claudeAgentID {
		out.Idle = false
		log.Printf("[terminal/claude-rebalance] session %s: skipped — agent process not verifiable", s.ID)
	}
	if out.Idle {
		busy := claudeAutoBusy(s)
		if busy {
			out.Idle = false
		}
		s.noteRebalanceBusy(busy)
		deferred := !busy && (claudeInputDeferred(s) || claudeDialogOpen(s))
		if deferred {
			out.Idle = false
		}
		s.noteRebalanceDraft(deferred)
	}
}

func (s *Session) noteRebalanceDraft(deferred bool) {
	s.snapshotMu.Lock()
	logIt := deferred && !s.claudeFO.draftSkipLogged
	s.claudeFO.draftSkipLogged = deferred
	s.snapshotMu.Unlock()
	if logIt {
		log.Printf("[terminal/claude-rebalance] session %s: skipped — input box not empty or not readable", s.ID)
	}
}

func (s *Session) noteRebalanceBusy(busy bool) {
	s.snapshotMu.Lock()
	logIt := busy && !s.claudeFO.busySkipLogged
	s.claudeFO.busySkipLogged = busy
	s.snapshotMu.Unlock()
	if logIt {
		log.Printf("[terminal/claude-rebalance] session %s: skipped — tool running", s.ID)
	}
}

func (s *Session) recordRebalance(from string, at time.Time) {
	s.snapshotMu.Lock()
	s.claudeFO.rebalancedAt, s.claudeFO.rebalancedFrom = at, from
	s.snapshotMu.Unlock()
}

type RebalanceLoop struct {
	store    func() *ClaudeAccountStore
	now      func() time.Time
	sessions func(now time.Time) []RebalanceSession
	load     func() map[string]int
	move     func(sessionID, to string, now time.Time) (from string, err error)
	interval time.Duration
	drain    atomic.Bool

	backoffMu sync.Mutex
	backoff   map[string]time.Time

	refused        map[string]string
	refusalCleared func(id, was string) bool

	mu     sync.Mutex
	cancel context.CancelFunc
	wg     sync.WaitGroup
}

func NewRebalanceLoop(h *Hub) *RebalanceLoop {
	return &RebalanceLoop{
		store: ActiveClaudeAccountStore, now: time.Now, interval: rebalanceInterval,
		load: h.ClaudeAccountLoad,
		refusalCleared: func(id, was string) bool {
			s := h.Get(id)
			if s == nil {
				return true
			}
			err := s.claudeRelaunchPreflight()
			return err == nil || err.Error() != was
		},
		sessions: func(now time.Time) []RebalanceSession {
			var out []RebalanceSession
			for _, s := range h.List() {
				if rs, ok := s.rebalanceSnapshot(now); ok {
					out = append(out, rs)
				}
			}
			return out
		},
		move: func(id, to string, now time.Time) (string, error) {
			s := h.Get(id)
			if s == nil {
				return "", errors.New("session is gone")
			}
			res, err := s.SwitchClaudeAccountAuto(to)
			if err != nil {
				return "", err
			}
			s.recordRebalance(res.FromAccount, now)
			return res.FromAccount, nil
		},
	}
}

func (l *RebalanceLoop) Start() {
	ctx, cancel := context.WithCancel(context.Background())
	l.mu.Lock()
	l.cancel = cancel
	l.mu.Unlock()
	l.wg.Add(1)
	go l.run(ctx)
}

func (l *RebalanceLoop) Stop() {
	l.mu.Lock()
	if l.cancel != nil {
		l.cancel()
	}
	l.mu.Unlock()
	l.wg.Wait()
}

func (l *RebalanceLoop) run(ctx context.Context) {
	defer l.wg.Done()
	t := time.NewTimer(l.nextWait())
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			l.safeRunOnce()
			t.Reset(l.nextWait())
		}
	}
}

func (l *RebalanceLoop) nextWait() time.Duration {
	if l.drain.Load() && rebalanceDrainInterval < l.interval {
		return rebalanceDrainInterval
	}
	return l.interval
}

func (l *RebalanceLoop) safeRunOnce() {
	defer func() {
		if r := recover(); r != nil {
			log.Printf("[terminal/claude-rebalance] internal error: %v", r)
		}
	}()
	l.RunOnce()
}

func (l *RebalanceLoop) setBackoff(id string, now time.Time) {
	l.backoffMu.Lock()
	defer l.backoffMu.Unlock()
	if l.backoff == nil {
		l.backoff = map[string]time.Time{}
	}
	l.backoff[id] = now.Add(rebalanceMoveGap)
}

func (l *RebalanceLoop) backedOff(id string, now time.Time) bool {
	l.backoffMu.Lock()
	defer l.backoffMu.Unlock()
	for k, until := range l.backoff {
		if !now.Before(until) {
			delete(l.backoff, k)
		}
	}
	_, ok := l.backoff[id]
	return ok
}

func (l *RebalanceLoop) setRefused(id, why string) bool {
	l.backoffMu.Lock()
	defer l.backoffMu.Unlock()
	if l.refused == nil {
		l.refused = map[string]string{}
	}
	prev, had := l.refused[id]
	l.refused[id] = why
	return !had || prev != why
}

func (l *RebalanceLoop) refusedNow(id string) bool {
	l.backoffMu.Lock()
	was, ok := l.refused[id]
	check := l.refusalCleared
	l.backoffMu.Unlock()
	if !ok {
		return false
	}
	if check != nil && check(id, was) {
		l.backoffMu.Lock()
		if l.refused[id] == was {
			delete(l.refused, id)
		}
		l.backoffMu.Unlock()
		return false
	}
	return true
}

func (l *RebalanceLoop) RunOnce() {
	l.drain.Store(false)
	store := l.store()
	now := l.now()
	st, err := store.Settings()
	if err != nil {
		log.Printf("[terminal/claude-rebalance] cannot read settings: %v", err)
		return
	}
	if !st.Rebalance.On() {
		return
	}
	accts, err := store.rebalanceInputs(now)
	if err != nil {
		log.Printf("[terminal/claude-rebalance] cannot plan: %v", err)
		return
	}
	if !rebalanceHasWork(accts, st.Rebalance, now) {
		return
	}
	l.runMoves(accts, st.Rebalance, now)
}

func (l *RebalanceLoop) runMoves(accts []RebalanceAccount, set ClaudeRebalanceSettings, now time.Time) {
	moved := map[string]string{}
	exMoves, spreadMoves := 0, 0
	logSkip := newCapSkipLogger()
	defer func() { l.drain.Store(exMoves >= rebalanceExhaustedMovesPerPass) }()
	for exMoves < rebalanceExhaustedMovesPerPass {
		m := l.planMove(accts, set, now, moved, logSkip, spreadMoves < rebalanceSpreadMovesPerPass)
		if m == nil {
			return
		}
		if spreadMoves > 0 && !m.FromExhausted && !m.Spread {
			return
		}
		moved[m.SessionID] = ""
		from, err := l.move(m.SessionID, m.To, now)
		if err != nil {
			if l.noteMoveError(m, err, now) {
				continue
			}
			return
		}
		moved[m.SessionID] = m.To
		logRebalanceMove(m, from)
		if m.Spread {
			spreadMoves++
			continue
		}
		if !m.FromExhausted {
			return
		}
		exMoves++
	}
}

func logRebalanceMove(m *RebalanceMove, from string) {
	if m.Spread {
		log.Printf("[terminal/claude-rebalance] session %s: %s -> %s (early spread, target has %.0f%% of its 5-hour window left)",
			m.SessionID, from, m.To, m.LeftPct)
		return
	}
	if m.Weekly {
		log.Printf("[terminal/claude-rebalance] session %s: %s -> %s (weekly reset of the target is sooner: %s)",
			m.SessionID, from, m.To, m.TargetResetsAt.Format("Mon 15:04"))
		return
	}
	log.Printf("[terminal/claude-rebalance] session %s: %s -> %s (target resets %s, %.0f%% left)",
		m.SessionID, from, m.To, m.TargetResetsAt.Format("15:04"), m.LeftPct)
}

func rebalanceHasWork(accts []RebalanceAccount, set ClaudeRebalanceSettings, now time.Time) bool {
	for _, a := range accts {
		if a.needsDrain() {
			return true
		}
	}
	if len(PlanRebalance(accts, nil, set, now).Targets) != 0 {
		return true
	}
	gs, _ := rebalanceGroups(accts)
	ns := set.normalized()
	return rebalanceAnySpreadHot(gs, ns, now.UnixMilli()) || rebalanceWeeklyWork(gs, ns, now.UnixMilli())
}

func newCapSkipLogger() capSkipFunc {
	seen := map[string]bool{}
	return func(account string, load, limit int) {
		if seen[account] {
			return
		}
		seen[account] = true
		log.Printf("[terminal/claude-rebalance] account %s skipped: %d sessions, cap %d", account, load, limit)
	}
}

func (l *RebalanceLoop) planMove(accts []RebalanceAccount, set ClaudeRebalanceSettings, now time.Time, moved map[string]string, onSkip capSkipFunc, allowSpread bool) *RebalanceMove {
	sess := l.passSessions(now, moved)
	var live map[string]int
	if l.load != nil {
		live = l.load()
	}
	return planRebalanceLive(accts, sess, live, set, now, onSkip, allowSpread).Move
}

func (l *RebalanceLoop) passSessions(now time.Time, moved map[string]string) []RebalanceSession {
	sess := append([]RebalanceSession(nil), l.sessions(now)...)
	for i := range sess {
		to, wasMoved := moved[sess[i].ID]
		if wasMoved || l.backedOff(sess[i].ID, now) || l.refusedNow(sess[i].ID) {
			sess[i].Idle = false
		}
		if to != "" {
			sess[i].Account = to
		}
	}
	return sess
}

func (l *RebalanceLoop) noteMoveError(m *RebalanceMove, err error, now time.Time) bool {
	if isLaunchPreflightRefusal(err) {
		if l.setRefused(m.SessionID, err.Error()) {
			log.Printf("[terminal/claude-rebalance] session %s: move %s -> %s refused: %v; the session is skipped until its shell changes", m.SessionID, m.From, m.To, err)
		}
		return true
	}
	if !errors.Is(err, ErrClaudeBusy) {
		log.Printf("[terminal/claude-rebalance] session %s: move %s -> %s failed: %v", m.SessionID, m.From, m.To, err)
		return false
	}
	var be claudeBusyError
	keysSent := errors.As(err, &be) && be.keysSent
	if keysSent {
		l.setBackoff(m.SessionID, now)
	}
	log.Printf("[terminal/claude-rebalance] session %s: move %s -> %s skipped: %v (keys sent: %t); trying the next session", m.SessionID, m.From, m.To, err, keysSent)
	return true
}
