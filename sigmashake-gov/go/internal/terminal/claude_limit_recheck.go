package terminal

import (
	"log"
	"time"
)

func (h *Hub) recheckClaudeLimitsAfterStart() {
	h.mu.RLock()
	sessions := make([]*Session, 0, len(h.sessions))
	for _, s := range h.sessions {
		sessions = append(sessions, s)
	}
	h.mu.RUnlock()
	now := claudeFailoverNow()
	for _, s := range sessions {
		s.recheckClaudeLimit(now)
	}
}

func (s *Session) recheckClaudeLimit(now time.Time) {
	s.snapshotMu.Lock()
	fo := &s.claudeFO
	if fo.limitRechecked || s.dormant || s.Agent != claudeAgentID {
		s.snapshotMu.Unlock()
		return
	}
	fo.limitRechecked = true
	s.snapshotMu.Unlock()
	s.recheckClaudeLimitFor(now, "start recheck")
}

func (s *Session) armClaudeLimitRecheckLocked(at time.Time, why string) {
	fo := &s.claudeFO
	if fo.limitRecheckAt.IsZero() || at.Before(fo.limitRecheckAt) {
		fo.limitRecheckAt, fo.limitRecheckWhy = at, why
	}
}

func (s *Session) armClaudeCooldownRecheck() {
	s.snapshotMu.Lock()
	defer s.snapshotMu.Unlock()
	fo := &s.claudeFO
	end := fo.cooldownUntil
	if !fo.lastSwitchAt.IsZero() {
		if switched := fo.lastSwitchAt.Add(claudeFailoverCooldown); switched.After(end) {
			end = switched
		}
	}
	s.armClaudeLimitRecheckLocked(end, "cooldown recheck")
}

func (s *Session) runDueClaudeLimitRecheck(now time.Time) {
	s.snapshotMu.Lock()
	fo := &s.claudeFO
	due := !fo.limitRecheckAt.IsZero() && !now.Before(fo.limitRecheckAt) && !s.dormant && s.Agent == claudeAgentID
	why := fo.limitRecheckWhy
	if due {
		fo.limitRecheckAt, fo.limitRecheckWhy = time.Time{}, ""
	}
	s.snapshotMu.Unlock()
	if due {
		s.recheckClaudeLimitFor(now, why)
	}
}

type claudeRecheckState struct {
	bound                          string
	latched, running, ownDir, bill bool
}

func (s *Session) claudeRecheckStateSnapshot() claudeRecheckState {
	set := LoadInferenceSettings()
	s.snapshotMu.Lock()
	defer s.snapshotMu.Unlock()
	return claudeRecheckState{
		bound:   s.effectiveClaudeAccountLocked(),
		latched: s.quotaKind != QuotaNone,
		running: s.claudeFO.running,
		ownDir:  s.ClaudeAccount == "" && s.agentConfigDir != "",
		bill:    s.billsAPIKeyNowForLocked(set),
	}
}

func (s *Session) claudeRecheckSkipped(why string, st claudeRecheckState) bool {
	switch {
	case st.bill:
		log.Printf("[terminal/claude-failover] session %s: %s: skipped, the pane bills the API key and no subscription limit applies to it", s.ID, why)
	case st.latched || st.running:
		log.Printf("[terminal/claude-failover] session %s: %s: a limit or a switch is already in hand for account %q", s.ID, why, st.bound)
	case st.ownDir:
		log.Printf("[terminal/claude-failover] session %s: %s: skipped, the pane runs on its own config dir that no account owns", s.ID, why)
	default:
		return false
	}
	return true
}

func (s *Session) latchRecheckExhausted(now time.Time) bool {
	set := LoadInferenceSettings()
	s.snapshotMu.Lock()
	defer s.snapshotMu.Unlock()
	if s.quotaKind != QuotaNone || s.claudeFO.running || s.billsAPIKeyNowForLocked(set) {
		return false
	}
	s.quotaKind, s.quotaLatchedAt = QuotaTokensExhausted, now
	s.quotaFromClaude = true
	s.claudeFO.resetRetryBudgetLocked()
	s.claudeFO.retryable, s.claudeFO.refusedWhy = false, ""
	s.claudeFO.openLimitEpisodeLocked(now)
	s.claudeFO.lastLatchAt = now
	return true
}

func (s *Session) recheckClaudeLimitFor(now time.Time, why string) {
	st := s.claudeRecheckStateSnapshot()
	bound := st.bound
	if s.claudeRecheckSkipped(why, st) {
		return
	}
	until, exhausted := s.recheckClaudeAccountLimit(ActiveClaudeAccountStore(), bound, why, now)
	if !exhausted {
		return
	}
	if !s.latchRecheckExhausted(now) {
		return
	}
	log.Printf("[terminal/claude-failover] session %s: %s: account %q is exhausted until %s and no latch was set — starting the failover", s.ID, why, bound, until.Format(time.RFC3339))
	s.maybeStartClaudeFailover()
}

func (s *Session) recheckClaudeAccountLimit(store *ClaudeAccountStore, bound, why string, now time.Time) (until time.Time, exhausted bool) {
	if settings, err := store.Settings(); err != nil || !settings.AutoSwitch {
		log.Printf("[terminal/claude-failover] session %s: %s: skipped, auto-switch is off", s.ID, why)
		return time.Time{}, false
	}
	acct, err := store.Get(bound)
	if err != nil {
		log.Printf("[terminal/claude-failover] session %s: %s: account %q is not registered", s.ID, why, bound)
		return time.Time{}, false
	}
	until, exhausted = claudeAccountExhaustedNow(store, acct, now)
	if !exhausted {
		log.Printf("[terminal/claude-failover] session %s: %s: account %q has no active limit", s.ID, why, bound)
	}
	return until, exhausted
}
