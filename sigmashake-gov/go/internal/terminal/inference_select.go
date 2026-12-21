package terminal

import (
	"context"
	"strconv"
	"sync"
	"time"
)

var credHealthLookup func(id string) credHealth

func credHealthOf(in selectInputs, id string) credHealth {
	if in.Health != nil {
		return in.Health(id)
	}
	return credHealth{}
}

func credBudgetBlocks(c Credential, in selectInputs) bool {
	if c.Kind != CredKindAnthropic || c.BudgetMonthlyMicros <= 0 {
		return false
	}
	if in.BudgetBlocks != nil {
		return in.BudgetBlocks(c)
	}
	var sp SpendSnapshot
	if in.Spend != nil {
		sp = in.Spend(c.AdminKey)
	}
	_, blocks := BudgetState(c.BudgetMonthlyMicros, sp)
	return blocks
}

type agentClass int

const (
	agentClassClaude agentClass = iota
	agentClassGemini
	agentClassOther
)

func (in selectInputs) class() agentClass {
	if in.AgentIsClaude {
		return agentClassClaude
	}
	return agentClassOther
}

func credSkipFor(c Credential, in selectInputs) string {
	return credSkipForClass(c, in, in.class())
}

func credSkipForClass(c Credential, in selectInputs, class agentClass) string {
	switch {
	case (class == agentClassGemini) != (c.Kind == CredKindVertex):
		return credSkipAgent
	case !c.Enabled && !(c.LegacyShared && class == agentClassOther && c.Kind == CredKindAnthropic):
		return credSkipDisabled
	case !c.Ready():
		return credSkipNotReady
	case c.UnsupportedAuth():
		return credSkipUnsupportedAuth
	case in.Exclude[c.ID]:
		return credSkipExcluded
	case in.Now.Before(credHealthOf(in, c.ID).CooldownUntil):
		return credSkipCooling
	case credBudgetBlocks(c, in):
		return credSkipBudget
	}
	return ""
}

func selectCredential(list []Credential, in selectInputs) (*Credential, []credSkip) {
	return selectCredentialClass(list, in, in.class())
}

func selectCredentialClass(list []Credential, in selectInputs, class agentClass) (*Credential, []credSkip) {
	var skips []credSkip
	for _, c := range list {
		if reason := credSkipForClass(c, in, class); reason != "" {
			skips = append(skips, credSkip{ID: c.ID, Reason: reason})
			continue
		}
		pick := c
		return &pick, skips
	}
	return nil, skips
}

func spendCandidate(c Credential) bool {
	return c.Kind == CredKindAnthropic && c.BudgetMonthlyMicros > 0 && c.AdminKey != "" && c.Ready() && (c.Enabled || c.LegacyShared)
}

func resolveSpendsWithin(ctx context.Context, list []Credential, wait time.Duration) func(string) SpendSnapshot {
	seen := map[string]bool{}
	var keys []string
	for _, c := range list {
		if spendCandidate(c) && !seen[c.AdminKey] {
			seen[c.AdminKey] = true
			keys = append(keys, c.AdminKey)
		}
	}
	results := make(map[string]SpendSnapshot, len(keys))
	var mu sync.Mutex
	var wg sync.WaitGroup
	cctx, cancel := context.WithTimeout(ctx, wait)
	defer cancel()
	for _, k := range keys {
		wg.Add(1)
		go func() {
			defer wg.Done()
			sp := CurrentSpend(cctx, k)
			mu.Lock()
			results[k] = sp
			mu.Unlock()
		}()
	}
	wg.Wait()
	return func(adminKey string) SpendSnapshot { return results[adminKey] }
}

type budgetGate struct {
	mu     sync.Mutex
	parent context.Context
	ctx    context.Context
	cancel context.CancelFunc
	memo   map[string]bool
	warmed bool
	prefer string
}

func newBudgetGate(parent context.Context) *budgetGate {
	return &budgetGate{parent: parent, memo: map[string]bool{}}
}

func (g *budgetGate) deadlineLocked() context.Context {
	if g.ctx == nil {
		g.ctx, g.cancel = context.WithTimeout(g.parent, costSpawnWait)
	}
	return g.ctx
}

func (g *budgetGate) warm(list []Credential) {
	g.mu.Lock()
	if g.warmed {
		g.mu.Unlock()
		return
	}
	g.warmed = true
	ctx := g.deadlineLocked()
	g.mu.Unlock()
	distinct := map[string]bool{}
	for _, c := range list {
		if spendCandidate(c) {
			distinct[c.AdminKey] = true
		}
	}
	if len(distinct) > 1 {
		resolveSpendsWithin(ctx, list, costSpawnWait)
	}
}

func (g *budgetGate) blocks(c Credential) bool {
	key := c.ID + "\x00" + c.AdminKey + "\x00" + strconv.FormatInt(c.BudgetMonthlyMicros, 10)
	g.mu.Lock()
	if v, ok := g.memo[key]; ok {
		g.mu.Unlock()
		return v
	}
	ctx := g.deadlineLocked()
	g.mu.Unlock()
	v := spawnBudgetBlocks(ctx, c.budgetSettings())
	g.mu.Lock()
	g.memo[key] = v
	g.mu.Unlock()
	return v
}

func (g *budgetGate) selectFor(set InferenceSettings, claude bool) (*Credential, []credSkip) {
	return g.selectWith(set, claude, nil)
}

func (g *budgetGate) selectWith(set InferenceSettings, claude bool, exclude map[string]bool) (*Credential, []credSkip) {
	list := set.effectiveCredentials()
	g.warm(list)
	in := selectInputs{Now: claudeFailoverNow(), AgentIsClaude: claude, Health: healthLookupFn(), BudgetBlocks: g.blocks, Exclude: exclude}
	if claude && g.prefer != "" && !exclude[g.prefer] {
		for _, c := range list {
			if c.ID != g.prefer {
				continue
			}
			if pick, _ := selectCredential([]Credential{c}, in); pick != nil {
				return pick, nil
			}
		}
	}
	return selectCredential(list, in)
}

func credDynamicSkips(skips []credSkip) (budget, cooling int) {
	for _, sk := range skips {
		switch sk.Reason {
		case credSkipBudget:
			budget++
		case credSkipCooling:
			cooling++
		}
	}
	return budget, cooling
}

func (g *budgetGate) decideHybrid(set InferenceSettings, sessionOn bool) (bool, string) {
	switch {
	case !sessionOn:
		return false, ""
	case !set.APIUsageEnabled():
		return false, HybridReasonGlobalOff
	}
	pick, skips := g.selectFor(set, true)
	if pick != nil {
		return true, ""
	}
	budget, cooling := credDynamicSkips(skips)
	switch {
	case budget+cooling == 0:
		return false, HybridReasonNoAPIKey
	case budget == 1 && cooling == 0:
		return false, HybridReasonBudget
	}
	return false, HybridReasonAllRefused
}

func hybridDecisionCreds(ctx context.Context, s InferenceSettings, sessionOn bool) (bool, string) {
	return newBudgetGate(ctx).decideHybrid(s, sessionOn)
}

func (s InferenceSettings) withPick(pick, other *Credential) InferenceSettings {
	if pick != nil && pick.Kind == CredKindAnthropic {
		other = pick
	}
	if pick == nil && (other == nil || !other.LegacyShared || !s.hasEnabledVertex()) {
		other = nil
	}
	s.APIKey, s.AdminKey, s.BudgetMonthlyMicros = "", "", 0
	if other != nil {
		s.APIKey, s.AdminKey, s.BudgetMonthlyMicros = other.APIKey, other.AdminKey, other.BudgetMonthlyMicros
	}
	return s
}

func (s InferenceSettings) hasEnabledVertex() bool {
	for _, c := range s.Credentials {
		if c.Kind == CredKindVertex && c.Enabled {
			return true
		}
	}
	return false
}
