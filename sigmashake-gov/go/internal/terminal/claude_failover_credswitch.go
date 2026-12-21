package terminal

import (
	"context"
	"log"
	"time"
)

const (
	credRefusalGrace     = 15 * time.Second
	credSwitchGap        = claudeAPIFallbackDwell
	credSwitchPerHour    = 3
	credRateLimitCount   = 3
	credRateLimitWindow  = 10 * time.Minute
	credSwitchHistoryAge = time.Hour
)

var credSwitchGo = func(f func()) { go f() }

var hookRefusalKinds = map[string]string{
	"authentication_failed": CredRefusalAuth,
	"billing_error":         CredRefusalCreditLow,
}

type credPending struct {
	id    string
	label string
	kind  string
	at    time.Time
}

type credSwitchState struct {
	pending       credPending
	restoredID    string
	restoredLabel string
	override      string
	lastAt        time.Time
	history       []time.Time
	budgetAt      time.Time
	spawnedAt     time.Time
	rlEvents      []time.Time
	switchAt      time.Time
	allRefusedAt  time.Time
	from          string
	to            string
	kind          string
	allRefused    bool
}

func (c *credSwitchState) fillInfo(info *ClaudeFailoverInfo) {
	if !c.switchAt.IsZero() {
		info.CredSwitchAt, info.CredFrom, info.CredTo, info.CredKind = c.switchAt, c.from, c.to, c.kind
	}
	if c.allRefused {
		info.CredAllRefused, info.CredAllRefusedAt = true, c.allRefusedAt
	}
	if c.pending.id != "" {
		info.CredWaitAt, info.CredWaitFrom, info.CredWaitKind = c.pending.at, c.pending.label, c.pending.kind
	}
}

func (s *Session) credOverrideSnapshot() string {
	s.snapshotMu.Lock()
	defer s.snapshotMu.Unlock()
	return s.credSw.override
}

func (s *Session) credGuardsOpenLocked(now time.Time) (recent []time.Time, open bool) {
	c := &s.credSw
	if s.dormant || s.Agent != claudeAgentID || s.claudeFO.running || s.apiFB.running || s.claudeFO.hold.target != "" {
		return nil, false
	}
	if !c.lastAt.IsZero() && now.Sub(c.lastAt) < credSwitchGap {
		return nil, false
	}
	recent = make([]time.Time, 0, len(c.history)+1)
	for _, at := range c.history {
		if now.Sub(at) < credSwitchHistoryAge {
			recent = append(recent, at)
		}
	}
	return recent, len(recent) < credSwitchPerHour
}

func (s *Session) claimCredSwitch(now time.Time) bool {
	s.snapshotMu.Lock()
	defer s.snapshotMu.Unlock()
	recent, open := s.credGuardsOpenLocked(now)
	if !open {
		return false
	}
	c := &s.credSw
	c.history = append(recent, now)
	c.lastAt = now
	s.claudeFO.running, s.apiFB.running = true, true
	return true
}

func (s *Session) endCredSwitchRun() {
	s.snapshotMu.Lock()
	s.claudeFO.running, s.apiFB.running = false, false
	s.snapshotMu.Unlock()
}

func (s *Session) pinnedBillingCredLocked(set InferenceSettings) (Credential, bool) {
	sh := s.shellInf
	if s.Agent != claudeAgentID || s.dormant || sh.unknown || sh.cred == "" {
		return Credential{}, false
	}
	for _, c := range set.effectiveCredentials() {
		if c.ID != sh.cred {
			continue
		}
		if c.Kind != CredKindAnthropic {
			return Credential{}, false
		}
		bills, known := s.billsAPIKeyForLocked(set)
		return c, bills && known
	}
	return Credential{}, false
}

func (s *Session) pinnedBillingCred() (Credential, InferenceSettings, bool) {
	set := LoadInferenceSettings()
	s.snapshotMu.Lock()
	defer s.snapshotMu.Unlock()
	c, bills := s.pinnedBillingCredLocked(set)
	return c, set, bills
}

func (s *Session) recordCredentialRefusal(provider, kind string, now time.Time) bool {
	cur, set, bills := s.pinnedBillingCred()
	if !bills || cur.Kind != provider {
		return false
	}
	return s.refuseCredential(set, cur, kind, now)
}

func (s *Session) refuseCredential(set InferenceSettings, cur Credential, kind string, now time.Time) bool {
	markCredRefused(cur, kind, now)
	return s.switchAwayFrom(set, cur, kind, now)
}

func (s *Session) switchAwayFrom(set InferenceSettings, cur Credential, kind string, now time.Time) bool {
	if !s.claimCredSwitch(now) {
		if s.notePendingCredSwitch(cur, kind, now) {
			log.Printf("[terminal/credswitch] session %s: credential %q (%s) was refused (%s); another run or a flap guard holds the pane, the switch waits", s.ID, cur.Label, cur.ID, kind)
		}
		return false
	}
	defer s.endCredSwitchRun()
	next, rejected := s.nextCredential(set, cur)
	if next == nil {
		s.clearCredPending(cur.ID)
		s.noteCredAllRefused(now)
		if rejected {
			s.noteAPIFallbackRefused(credSwitchKeyRejectedNotice, now)
		}
		log.Printf("[terminal/credswitch] session %s: credential %q (%s) was refused (%s) and no other credential is usable; the pane stays", s.ID, cur.Label, cur.ID, kind)
		return false
	}
	if s.runCredSwitch(cur, *next, kind, now) {
		return true
	}
	s.notePendingCredSwitch(cur, kind, now)
	return false
}

func (s *Session) notePendingCredSwitch(cur Credential, kind string, now time.Time) bool {
	s.snapshotMu.Lock()
	defer s.snapshotMu.Unlock()
	if s.credSw.pending.id == cur.ID {
		return false
	}
	s.credSw.pending = credPending{id: cur.ID, label: cur.Label, kind: kind, at: now}
	s.dirty = true
	return true
}

func (s *Session) clearCredPending(id string) {
	s.snapshotMu.Lock()
	defer s.snapshotMu.Unlock()
	if s.credSw.pending.id == "" || (id != "" && s.credSw.pending.id != id) {
		return
	}
	s.credSw.pending = credPending{}
	s.dirty = true
}

func (s *Session) credRetryDue(now time.Time) bool {
	s.snapshotMu.Lock()
	defer s.snapshotMu.Unlock()
	if s.credSw.pending.id == "" {
		return false
	}
	_, open := s.credGuardsOpenLocked(now)
	return open
}

func (s *Session) maybeRetryCredSwitch(now time.Time) {
	if !s.credRetryDue(now) {
		return
	}
	credSwitchGo(func() { s.retryCredSwitch(now) })
}

func (s *Session) retryCredSwitch(now time.Time) bool {
	s.snapshotMu.Lock()
	p := s.credSw.pending
	s.snapshotMu.Unlock()
	if p.id == "" {
		return false
	}
	cur, set, bills := s.pinnedBillingCred()
	if !bills || cur.ID != p.id {
		s.clearCredPending(p.id)
		return false
	}
	return s.switchAwayFrom(set, cur, p.kind, now)
}

func (s *Session) nextCredential(set InferenceSettings, cur Credential) (next *Credential, rejected bool) {
	gate := newBudgetGate(context.Background())
	store := ActiveClaudeAccountStore()
	account := s.ClaudeAccountSnapshot()
	if account == "" {
		account = DefaultClaudeAccountID
	}
	exclude := map[string]bool{cur.ID: true}
	for range len(set.effectiveCredentials()) {
		pick, _ := gate.selectWith(set, true, exclude)
		if pick == nil {
			return nil, rejected
		}
		if !s.claudeAPIKeyRejected(store, account, pick) {
			return pick, rejected
		}
		exclude[pick.ID], rejected = true, true
	}
	return nil, rejected
}

func (s *Session) noteCredAllRefused(now time.Time) {
	s.snapshotMu.Lock()
	s.credSw.allRefused, s.credSw.allRefusedAt = true, now
	s.dirty = true
	s.snapshotMu.Unlock()
}

func (s *Session) runCredSwitch(from, next Credential, kind string, now time.Time) bool {
	s.setClaudeSwitching(true)
	defer s.setClaudeSwitching(false)
	store := ActiveClaudeAccountStore()
	s.snapshotMu.Lock()
	account := s.effectiveClaudeAccountLocked()
	proved := s.claudeFO.limitProved
	s.snapshotMu.Unlock()
	stop, forced, _ := s.planClaudeLimitStop(store, account, account, proved, now)
	s.snapshotMu.Lock()
	prevOverride := s.credSw.override
	s.credSw.override = next.ID
	s.dirty = true
	s.snapshotMu.Unlock()
	err := s.respawnClaudeForInference(func() error {
		return claudeAPIFallbackExit(s, stop, forced, claudeExitLimit)
	})
	if err != nil {
		s.rollbackCredSwitch(prevOverride)
		log.Printf("[terminal/credswitch] session %s: switching from %q to %q did not run: %v", s.ID, from.Label, next.Label, err)
		return false
	}
	s.armClaudeLimitContinueInPlace(now)
	s.snapshotMu.Lock()
	to := next.Label
	if label := s.shellInf.label; label != "" {
		to = label
	}
	c := &s.credSw
	c.switchAt, c.from, c.to, c.kind = now, from.Label, to, kind
	c.allRefused = false
	c.pending = credPending{}
	s.dirty = true
	s.snapshotMu.Unlock()
	log.Printf("[terminal/credswitch] session %s: credential %q (%s) was refused (%s); relaunched on %q (%s), the same conversation resumes", s.ID, from.Label, from.ID, kind, to, next.ID)
	return true
}

func (s *Session) rollbackCredSwitch(prevOverride string) {
	s.snapshotMu.Lock()
	s.credSw.override = prevOverride
	s.dirty = true
	dormant := s.dormant
	owed := s.claudeFO.debtOwedLocked()
	s.snapshotMu.Unlock()
	if !dormant {
		return
	}
	if err := s.EnsureLiveFrom("inference respawn rollback"); err != nil {
		s.endClients()
		log.Printf("[terminal/credswitch] session %s: the pane could not be restarted after the credential switch failed: %v", s.ID, err)
		return
	}
	if owed {
		s.armClaudeLimitContinue(claudeFailoverNow())
	}
}

func (s *Session) noteCredRefusalText(tail, chunk []byte) {
	now := claudeFailoverNow()
	s.snapshotMu.Lock()
	live := s.Agent == claudeAgentID && !s.dormant && !s.shellInf.unknown && s.shellInf.cred != ""
	replay := !s.credSw.spawnedAt.IsZero() && now.Sub(s.credSw.spawnedAt) < credRefusalGrace
	provider := credKindOfBackend(s.shellInf.backend)
	s.snapshotMu.Unlock()
	if !live || replay || provider == "" {
		return
	}
	kind := detectRefusal(provider, tail, chunk)
	if kind == "" || !s.noteAPILimitFirstHit("cred:"+provider+":"+kind) {
		return
	}
	credSwitchGo(func() { s.recordCredentialRefusal(provider, kind, now) })
}

func credKindOfBackend(backend string) string {
	switch backend {
	case APIBackendAnthropic:
		return CredKindAnthropic
	}
	return ""
}

func (s *Session) noteCredHookEvent(ev ClaudeHookEvent) {
	if ev.Event != hookEvStop && ev.Event != hookEvStopFailure {
		return
	}
	cur, set, bills := s.pinnedBillingCred()
	if !bills {
		return
	}
	now := claudeFailoverNow()
	if ev.Event == hookEvStop {
		s.noteCredStop(cur.ID, now)
		return
	}
	kind := hookRefusalKinds[ev.Error]
	if ev.Error == "rate_limit" {
		kind = s.noteCredRateLimit(now)
	}
	if kind == "" {
		return
	}
	credSwitchGo(func() { s.refuseCredential(set, cur, kind, now) })
}

func (s *Session) noteCredStop(id string, now time.Time) {
	s.snapshotMu.Lock()
	s.credSw.rlEvents = nil
	s.credSw.allRefused = false
	if s.credSw.pending.id != "" {
		s.credSw.pending = credPending{}
		s.dirty = true
	}
	s.snapshotMu.Unlock()
	noteCredSuccess(id, now)
}

func (s *Session) noteCredRateLimit(now time.Time) string {
	s.snapshotMu.Lock()
	defer s.snapshotMu.Unlock()
	c := &s.credSw
	recent := make([]time.Time, 0, len(c.rlEvents)+1)
	for _, at := range c.rlEvents {
		if now.Sub(at) < credRateLimitWindow {
			recent = append(recent, at)
		}
	}
	recent = append(recent, now)
	if len(recent) < credRateLimitCount {
		c.rlEvents = recent
		return ""
	}
	c.rlEvents = nil
	return CredRefusalRateLimited
}

func (s *Session) credBudgetDue(now time.Time) bool {
	s.snapshotMu.Lock()
	defer s.snapshotMu.Unlock()
	sh := s.shellInf
	if s.Agent != claudeAgentID || s.dormant || sh.unknown || sh.cred == "" || sh.backend != APIBackendAnthropic {
		return false
	}
	return s.credSw.budgetAt.IsZero() || now.Sub(s.credSw.budgetAt) >= costCacheTTL
}

func (s *Session) maybeCredBudgetTick(now time.Time) {
	if !s.credBudgetDue(now) {
		return
	}
	credSwitchGo(func() { s.tickCredBudget(now) })
}

func (s *Session) tickCredBudget(now time.Time) bool {
	if !s.credBudgetDue(now) {
		return false
	}
	s.snapshotMu.Lock()
	if !s.credSw.budgetAt.IsZero() && now.Sub(s.credSw.budgetAt) < costCacheTTL {
		s.snapshotMu.Unlock()
		return false
	}
	s.credSw.budgetAt = now
	s.snapshotMu.Unlock()
	cur, set, bills := s.pinnedBillingCred()
	if !bills || cur.Kind != CredKindAnthropic || cur.BudgetMonthlyMicros <= 0 || cur.AdminKey == "" {
		return false
	}
	ctx, cancel := context.WithTimeout(context.Background(), costSpawnWait)
	defer cancel()
	if over, _ := BudgetState(cur.BudgetMonthlyMicros, CurrentSpend(ctx, cur.AdminKey)); !over {
		return false
	}
	return s.refuseCredential(set, cur, CredRefusalBudget, now)
}

const credSwitchKeyRejectedNotice = "The credential switch did not run. Claude Code in this account already answered No for the next API key, so the pane would stay on the subscription. Change that answer in Claude Code, or add another key."
