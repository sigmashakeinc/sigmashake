package terminal

import (
	"log"
	"time"
)

func claudeAccountExhaustedNow(store *ClaudeAccountStore, a ClaudeAccount, now time.Time) (until time.Time, exhausted bool) {
	usage := store.UsageCached(a)
	if a.ExhaustedUntil > now.UnixMilli() && !claudeMarkStale(a, usage) {
		return time.UnixMilli(a.ExhaustedUntil), true
	}
	if gateUntil, gated := claudeUsageGate(usage, now); gated {
		return gateUntil, true
	}
	return time.Time{}, false
}

type claudeRestoreVerdict int

const (
	claudeRestoreOnBound claudeRestoreVerdict = iota
	claudeRestoreRebound
	claudeRestoreHold
)

func (s *Session) claudeRestoreAccountGate(caller string, holdWhenLimited bool) claudeRestoreVerdict {
	if s.revalidateAPIFallback() {
		return claudeRestoreOnBound
	}
	store, settings, bound, ok := s.claudeRestoreGateBound()
	if !ok {
		return claudeRestoreOnBound
	}
	acct, err := store.Get(bound)
	if err != nil {
		return claudeRestoreOnBound
	}
	now := claudeFailoverNow()
	until, exhausted := claudeAccountExhaustedNow(store, acct, now)
	if !exhausted {
		return claudeRestoreOnBound
	}
	cands, err := store.Candidates("")
	if err != nil {
		log.Printf("[terminal/claude-resume] session %s: restore via %s: cannot list accounts (%v); resuming on %q", s.ID, caller, err, bound)
		return claudeRestoreOnBound
	}
	var load map[string]int
	if s.hub != nil {
		load = s.hub.ClaudeAccountLoad()
	}
	next, _, ok := pickClaudeNext(store, cands, now, nil, bound, load, settings.Rebalance.PerAccountMax, nil)
	if !ok && !holdWhenLimited {
		s.reportClaudeAllExhausted(cands, now)
		log.Printf("[terminal/claude-resume] session %s: restore via %s: account %q is exhausted until %s and no other account is usable — resuming once on it; claude shows the limit and the limit flow continues", s.ID, caller, bound, until.Format(time.RFC3339))
		return claudeRestoreOnBound
	}
	if !ok {
		s.snapshotMu.Lock()
		s.claudeFO.restoreHeld = true
		s.snapshotMu.Unlock()
		s.reportClaudeAllExhausted(cands, now)
		log.Printf("[terminal/claude-resume] session %s: restore via %s held: account %q is exhausted until %s and no other account is usable; the resume is typed at the first reset", s.ID, caller, bound, until.Format(time.RFC3339))
		return claudeRestoreHold
	}
	s.commitClaudeSwitch(bound, next.ID, now, false, nil)
	log.Printf("[terminal/claude-resume] session %s: restore via %s: account %q is exhausted until %s — resuming on %q", s.ID, caller, bound, until.Format(time.RFC3339), next.ID)
	return claudeRestoreRebound
}

func (s *Session) claudeRestoreGateBound() (store *ClaudeAccountStore, settings ClaudeAccountSettings, bound string, ok bool) {
	store = ActiveClaudeAccountStore()
	settings, err := store.Settings()
	if err != nil || !settings.AutoSwitch {
		return nil, ClaudeAccountSettings{}, "", false
	}
	s.snapshotMu.Lock()
	bound = s.effectiveClaudeAccountLocked()
	ownDir := s.ClaudeAccount == "" && s.agentConfigDir != ""
	s.claudeFO.restoreHeld = false
	s.snapshotMu.Unlock()
	if ownDir {
		return nil, ClaudeAccountSettings{}, "", false
	}
	return store, settings, bound, true
}

func (s *Session) resumeHeldRestore(held bool, why string) {
	if !held {
		return
	}
	log.Printf("[terminal/claude-resume] session %s: %s — running the held restore", s.ID, why)
	s.goClaudeBg(func() { s.injectRestoreWithTrustWatch(heldRestoreCaller) })
}

func (s *Session) injectRestoreWithTrustWatch(caller string) {
	s.snapshotMu.Lock()
	from := s.effectiveClaudeAccountLocked()
	s.snapshotMu.Unlock()
	s.injectAgentRestoreFrom(caller)
	s.startTrustWatchIfRestoreRebound(from)
}

func (s *Session) startTrustWatchIfRestoreRebound(from string) {
	s.snapshotMu.Lock()
	to := s.effectiveClaudeAccountLocked()
	typed := s.agentResumed != nil && *s.agentResumed
	isClaude := s.Agent == claudeAgentID
	s.snapshotMu.Unlock()
	if !isClaude || !typed || to == from {
		return
	}
	s.startClaudeRelaunchTrustWatch(from, to)
}
