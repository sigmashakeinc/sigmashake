package terminal

import (
	"context"
	"errors"
	"log"
	"time"
)

const (
	ContinueCodeNoBackend        = "no_backend"
	ContinueCodeBudgetBlocked    = "budget_blocked"
	ContinueCodeBusy             = "busy"
	ContinueCodeNotClaude        = "not_claude"
	ContinueCodeConfigChanged    = "config_changed"
	ContinueCodeConfigUnreadable = "config_unreadable"
	ContinueCodeNotRunning       = "not_running"
	ContinueCodeNoConversation   = "no_conversation"
	ContinueCodeFailed           = "respawn_failed"
	ContinueCodeKeyDeclined      = "key_declined"
	ContinueCodeCredentialChange = "credential_changed"

	BillingPending = "pending"
	BillingProven  = "proven"
)

type ContinueOnAPIError struct {
	Code string
	Msg  string
}

func (e *ContinueOnAPIError) Error() string { return e.Msg }

func continueErr(code, msg string) error { return &ContinueOnAPIError{Code: code, Msg: msg} }

type ContinueOpts struct {
	ApproveDeclinedKey bool
	ExpectedCredential string
}

type ContinueOnAPIResult struct {
	Backend             string `json:"backend"`
	ApprovedDeclinedKey bool   `json:"approvedDeclinedKey"`
	Billing             string `json:"billing"`
	Reason              string `json:"reason"`
	CredentialID        string `json:"credentialId,omitempty"`
	CredentialLabel     string `json:"credentialLabel,omitempty"`
}

func (s *Session) SubscriptionLimited() bool {
	s.snapshotMu.Lock()
	defer s.snapshotMu.Unlock()
	return s.subscriptionLimitedLocked()
}

func (s *Session) subscriptionLimitedLocked() bool {
	return s.Agent == claudeAgentID && !s.apiFB.active && (s.quotaKind != QuotaNone || s.claudeFO.info.AllExhausted)
}

func continueOnAPIPick(ctx context.Context, set InferenceSettings) (*Credential, error) {
	if (set.Provider != ProviderHybrid && set.Provider != ProviderAPIKey) || !set.APIUsageEnabled() {
		return nil, continueErr(ContinueCodeNoBackend, "No paid API backend is turned on in Terminal settings > Inference.")
	}
	pick, skips := newBudgetGate(ctx).selectFor(set, true)
	if pick != nil {
		return pick, nil
	}
	switch budget, cooling := credDynamicSkips(skips); {
	case budget == 1 && cooling == 0:
		return nil, continueErr(ContinueCodeBudgetBlocked, "The monthly API budget is reached.")
	case budget+cooling > 0:
		return nil, continueErr(ContinueCodeBudgetBlocked, "Every paid credential is refused or over its budget.")
	}
	return nil, continueErr(ContinueCodeNoBackend, "No Anthropic API key is ready for a new pane.")
}

func (s *Session) claimContinueOnAPI() (limited bool, err error) {
	s.snapshotMu.Lock()
	defer s.snapshotMu.Unlock()
	switch {
	case s.dormant:
		return false, continueErr(ContinueCodeNotRunning, "The pane has no running Claude.")
	case s.apiFB.running || s.claudeFO.running || s.apiFB.active || s.claudeFO.hold.target != "":
		return false, continueErr(ContinueCodeBusy, "This pane is busy switching. Try again in a moment.")
	}
	s.apiFB.running, s.claudeFO.running = true, true
	return s.subscriptionLimitedLocked() || s.claudeFO.debtOwedLocked(), nil
}

func (s *Session) endContinueOnAPI(success bool) {
	s.snapshotMu.Lock()
	defer s.snapshotMu.Unlock()
	s.apiFB.running = false
	if success {
		s.endClaudeFailoverLocked(true)
		return
	}
	s.claudeFO.running = false
}

func (s *Session) ContinueOnAPI(ctx context.Context, opts ContinueOpts) (res ContinueOnAPIResult, err error) {
	if s.AgentSnapshot() != claudeAgentID {
		return res, continueErr(ContinueCodeNotClaude, "Only a Claude pane can continue on the API.")
	}
	s.snapshotMu.Lock()
	hasConversation := ValidAgentSessionID(s.AgentSessionID)
	s.snapshotMu.Unlock()
	if !hasConversation {
		return res, continueErr(ContinueCodeNoConversation, "This pane has no Claude conversation to resume yet.")
	}
	set := LoadInferenceSettings()
	pick, err := continueOnAPIPick(ctx, set)
	if err != nil {
		return res, err
	}
	if opts.ExpectedCredential != "" && opts.ExpectedCredential != pick.ID {
		return res, continueErr(ContinueCodeCredentialChange, "The credential to use changed while the confirm was open. Nothing was written. Check the new credential and confirm again.")
	}
	backend := pick.Kind
	store := ActiveClaudeAccountStore()
	account := s.ClaudeAccountSnapshot()
	if account == "" {
		account = DefaultClaudeAccountID
	}
	path, declined := "", false
	if pick.Kind == CredKindAnthropic {
		path = s.claudeAnswersPath(store, account)
		if declined, err = claudeKeyDeclinedAt(path, pick.APIKey); err != nil {
			return res, continueErr(ContinueCodeConfigUnreadable, "The Claude account config cannot be read, so the key answer was not changed.")
		}
		if declined && !opts.ApproveDeclinedKey {
			return res, continueErr(ContinueCodeKeyDeclined, "Claude Code declined this API key for the account. Use Continue on API to approve it.")
		}
	}
	limited, err := s.claimContinueOnAPI()
	if err != nil {
		return res, err
	}
	success := false
	defer func() { s.endContinueOnAPI(success) }()

	s.setClaudeSwitching(true)
	defer s.setClaudeSwitching(false)
	now := claudeFailoverNow()
	s.snapshotMu.Lock()
	proved := s.claudeFO.limitProved
	s.snapshotMu.Unlock()
	stop, forced, _ := s.planClaudeLimitStop(store, account, account, proved, now)
	s.snapshotMu.Lock()
	prior, gen := s.apiUsage, s.apiFB.gen
	s.apiUsage = true
	s.credSw.override = pick.ID
	if set.Provider == ProviderHybrid {
		s.apiFB.active = true
		s.apiFB.engagedAt = now
		s.apiFB.backAt, s.apiFB.backAccount = time.Time{}, ""
	}
	s.dirty = true
	s.snapshotMu.Unlock()

	approved := false
	err = s.respawnClaudeForInferenceStep(func() error {
		return claudeAPIFallbackExit(s, stop, forced, claudeExitLimit)
	}, func() error {
		if !declined {
			return nil
		}
		moved, aerr := approveDeclinedClaudeKeyAt(path, pick.APIKey)
		approved = moved
		return aerr
	})
	if err != nil {
		s.rollbackAPIFallback(prior, gen)
		return res, continueFailure(s, err)
	}
	if limited {
		s.armClaudeLimitContinueInPlace(now)
	}
	success = true
	res = ContinueOnAPIResult{Backend: backend, ApprovedDeclinedKey: approved, Billing: BillingPending}
	res.Reason = "Claude restarted on the Anthropic API; the billing shows as proven once Claude Code confirms it."
	s.snapshotMu.Lock()
	landed := s.shellInf
	s.snapshotMu.Unlock()
	res.CredentialID, res.CredentialLabel = landed.cred, landed.label
	if landed.cred != pick.ID {
		res.Backend, res.Billing = landed.backend, BillingPending
		res.Reason = "Claude restarted on " + landedName(landed) + ", not on the credential " + pick.Label + " that was confirmed, because that credential was no longer usable."
		log.Printf("[terminal/claude-failover] session %s: continue on the API confirmed %q (%s) but the respawn landed on %q (%s)", s.ID, pick.Label, pick.ID, landed.label, landed.cred)
	}
	log.Printf("[terminal/claude-failover] session %s: continued on the %s backend by the operator (declined key approved: %v)", s.ID, backend, approved)
	return res, nil
}

func continueFailure(s *Session, err error) error {
	switch {
	case errors.Is(err, errClaudeConfigChanged):
		return continueErr(ContinueCodeConfigChanged, "The Claude account config changed while the key answer was prepared. Nothing was written; try again.")
	case errors.Is(err, errClaudeConfigUnreadable):
		return continueErr(ContinueCodeConfigUnreadable, "The Claude account config cannot be read, so the key answer was not changed.")
	}
	log.Printf("[terminal/claude-failover] session %s: continue on the API did not run: %v", s.ID, err)
	return continueErr(ContinueCodeFailed, "Claude did not stop cleanly, so the pane stays as it was.")
}

func (s *Session) InferenceBillingSnapshot() string {
	if s.AgentSnapshot() != claudeAgentID {
		return ""
	}
	set := LoadInferenceSettings()
	s.snapshotMu.Lock()
	defer s.snapshotMu.Unlock()
	if !s.apiKeyEngagedLocked(set) {
		return ""
	}
	if s.apiKeyAccepted {
		return BillingProven
	}
	return BillingPending
}

func landedName(sh inferenceShell) string {
	if sh.label == "" {
		return "no paid credential"
	}
	return sh.label
}
