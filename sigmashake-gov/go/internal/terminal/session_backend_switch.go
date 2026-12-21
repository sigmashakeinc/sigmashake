package terminal

import (
	"context"
	"errors"
	"log"
)

const (
	BackendAnthropic = "anthropic"
	BackendVertex    = "vertex"

	BackendCodeGlobalOff       = "global_off"
	BackendCodeNoVertex        = "no_vertex"
	BackendCodeVertexNotReady  = "vertex_not_ready"
	BackendCodeGeminiMissing   = "gemini_missing"
	BackendCodeCancelled       = "cancelled"
	backendBusyMessage         = "This window is busy switching. Try again in a moment."
	backendNoVertexAPIKeyHint  = "The Vertex AI entry uses an API key. Gemini does not support an API key. Change it to a service-account key file or gcloud login in Terminal settings > Inference."
	backendCancelledMessage    = "API usage was turned off while the switch ran. The window stays on Claude."
	backendExitFailedMessage   = "Claude did not stop cleanly, so the window stays as it was."
	backendSpawnFailedMessage  = "Gemini did not start, so the window went back to Claude."
	backendCredentialChangeMsg = "The Vertex AI credential to use changed while the confirm was open. Nothing changed. Check the new credential and confirm again."
)

var errBackendSwitchCancelled = errors.New("the API usage was turned off while the backend switch ran")

type GeminiSwitchOpts struct {
	ExpectedCredential string
}

type GeminiSwitchResult struct {
	CredentialID    string
	CredentialLabel string
	Model           string
}

type backendSwitchSnapshot struct {
	fo          claudeFailoverState
	pending     credPending
	args        []string
	agent       string
	sessionID   string
	account     string
	configDir   string
	model       string
	origin      string
	bootID      string
	override    string
	apiGen      uint64
	ultracode   bool
	skipPerms   bool
	busy        bool
	apiUsage    bool
	fallback    bool
	keyAccepted bool
}

func (s *Session) takeAgentFreshOnce() bool {
	s.snapshotMu.Lock()
	defer s.snapshotMu.Unlock()
	fresh := s.agentFreshOnce
	s.agentFreshOnce = false
	return fresh
}

func (s *Session) backendSwitchBusyLocked() bool {
	return s.apiFB.running || s.claudeFO.running || s.claudeFO.hold.target != ""
}

func (s *Session) BackendSwitchBusy() bool {
	s.snapshotMu.Lock()
	defer s.snapshotMu.Unlock()
	return s.backendSwitchBusyLocked()
}

func (s *Session) claimBackendSwitch() (gen uint64, err error) {
	s.snapshotMu.Lock()
	defer s.snapshotMu.Unlock()
	if s.backendSwitchBusyLocked() {
		return 0, continueErr(ContinueCodeBusy, backendBusyMessage)
	}
	s.apiFB.running, s.claudeFO.running = true, true
	return s.apiFB.gen, nil
}

func (s *Session) endBackendSwitch() {
	s.snapshotMu.Lock()
	defer s.snapshotMu.Unlock()
	s.apiFB.running, s.claudeFO.running = false, false
}

func geminiSwitchPreflight(set InferenceSettings, opts GeminiSwitchOpts) (*Credential, error) {
	if !set.APIUsageEnabled() {
		return nil, continueErr(BackendCodeGlobalOff, "API usage is turned off in Terminal settings > Inference.")
	}
	if _, err := lookPath(geminiAgentID); err != nil {
		return nil, continueErr(BackendCodeGeminiMissing, "The Gemini CLI is not installed on this computer, so the window stays on Claude.")
	}
	pick := pickGeminiCredential(set)
	if pick == nil {
		msg := geminiCredentialNone().Error()
		for _, c := range set.effectiveCredentials() {
			if c.Enabled && c.UnsupportedAuth() {
				msg = backendNoVertexAPIKeyHint
				break
			}
		}
		return nil, continueErr(BackendCodeNoVertex, msg)
	}
	if opts.ExpectedCredential != "" && opts.ExpectedCredential != pick.ID {
		return nil, continueErr(ContinueCodeCredentialChange, backendCredentialChangeMsg)
	}
	if _, err := planGemini(pick, true); err != nil {
		return nil, continueErr(BackendCodeVertexNotReady, err.Error())
	}
	return pick, nil
}

func (s *Session) backendSwitchSnapshotLocked() backendSwitchSnapshot {
	return backendSwitchSnapshot{
		agent: s.Agent, sessionID: s.AgentSessionID, account: s.ClaudeAccount,
		args: append([]string(nil), s.agentArgs...), configDir: s.agentConfigDir,
		model: s.agentModel, ultracode: s.agentUltracode, skipPerms: s.agentSkipPermsEnv,
		origin: s.agentOrigin, busy: s.agentBusy, bootID: s.agentBootID,
		apiUsage: s.apiUsage, fallback: s.apiFB.active, override: s.credSw.override,
		pending: s.credSw.pending, apiGen: s.apiFB.gen, keyAccepted: s.apiKeyAccepted,
		fo: s.claudeFO,
	}
}

func (s *Session) commitGeminiSwitchLocked(gen uint64) error {
	if s.apiFB.gen != gen {
		return errBackendSwitchCancelled
	}
	s.Agent = geminiAgentID
	s.AgentSessionID = ""
	s.resetAPIKeyProofLocked(s.apiSpawnAt)
	s.apiLimitSeen = nil
	s.credSw.pending = credPending{}
	s.credSw.override = ""
	s.agentArgs, s.agentConfigDir, s.agentBusy, s.agentOrigin, s.agentBootID = nil, "", false, "", ""
	s.agentModel = ""
	s.agentUltracode = false
	s.agentSkipPermsEnv = false
	s.ClaudeAccount = ""
	s.claudeFO.clearAccountState()
	s.apiFB.active = false
	s.apiUsage = true
	s.apiKeyAccepted = false
	s.agentFreshOnce = true
	s.dirty = true
	return nil
}

func (s *Session) commitGeminiSwitch(gen uint64) error {
	s.snapshotMu.Lock()
	err := s.commitGeminiSwitchLocked(gen)
	s.snapshotMu.Unlock()
	if err == nil {
		s.flushManifestNow()
		s.publishSessionsRev()
	}
	return err
}

func (s *Session) publishSessionsRev() {
	if s.hub != nil {
		s.hub.bumpSessionsRev()
	}
}

func (s *Session) restoreBackendSwitch(snap backendSwitchSnapshot) {
	s.snapshotMu.Lock()
	s.Agent, s.AgentSessionID, s.ClaudeAccount = snap.agent, snap.sessionID, snap.account
	s.agentArgs, s.agentConfigDir = snap.args, snap.configDir
	s.agentModel, s.agentUltracode, s.agentSkipPermsEnv = snap.model, snap.ultracode, snap.skipPerms
	s.agentOrigin, s.agentBusy, s.agentBootID = snap.origin, snap.busy, snap.bootID
	if s.apiFB.gen == snap.apiGen {
		s.apiUsage = snap.apiUsage
		s.apiFB.active = snap.fallback
		s.apiKeyAccepted = snap.keyAccepted
	}
	s.credSw.override, s.credSw.pending = snap.override, snap.pending
	running := s.claudeFO.running
	s.claudeFO = snap.fo
	s.claudeFO.running = running
	s.agentFreshOnce = false
	s.dirty = true
	s.snapshotMu.Unlock()
	s.flushManifestNow()
	s.publishSessionsRev()
}

func (s *Session) SwitchToGemini(ctx context.Context, opts GeminiSwitchOpts) (res GeminiSwitchResult, err error) {
	if s.AgentSnapshot() != claudeAgentID {
		return res, continueErr(ContinueCodeNotClaude, "Only a Claude window can restart as Gemini.")
	}
	pick, err := geminiSwitchPreflight(LoadInferenceSettings(), opts)
	if err != nil {
		return res, err
	}
	gen, err := s.claimBackendSwitch()
	if err != nil {
		return res, err
	}
	defer s.endBackendSwitch()
	if s.AgentSnapshot() != claudeAgentID {
		return res, continueErr(ContinueCodeNotClaude, "Only a Claude window can restart as Gemini.")
	}
	s.setClaudeSwitching(true)
	defer s.setClaudeSwitching(false)

	snap, committed, err := s.swapToGemini(gen)
	if err != nil {
		return res, s.failBackendSwitch(snap, committed, err)
	}
	res = GeminiSwitchResult{CredentialID: pick.ID, CredentialLabel: pick.Label, Model: GeminiCredentialModel(*pick)}
	log.Printf("[terminal/backend-switch] session %s: restarted as gemini on vertex (credential %s)", s.ID, pick.ID)
	return res, nil
}

func (s *Session) swapToGemini(gen uint64) (snap backendSwitchSnapshot, committed bool, err error) {
	s.ensureLiveMu.Lock()
	defer s.ensureLiveMu.Unlock()
	s.snapshotMu.Lock()
	snap = s.backendSwitchSnapshotLocked()
	s.snapshotMu.Unlock()
	if s.isDormant() {
		if err = s.commitGeminiSwitch(gen); err != nil {
			return snap, false, err
		}
		return snap, true, s.ensureLiveHeld("gemini switch")
	}
	err = s.respawnClaudeForInferenceStepHeld(func() error {
		return claudeAPIFallbackExit(s, nil, false, claudeExitPlain)
	}, func() error {
		if e := s.commitGeminiSwitch(gen); e != nil {
			return e
		}
		committed = true
		return nil
	})
	return snap, committed, err
}

func (s *Session) failBackendSwitch(snap backendSwitchSnapshot, committed bool, cause error) error {
	if committed {
		s.restoreBackendSwitch(snap)
	}
	s.snapshotMu.Lock()
	dormant := s.dormant
	s.snapshotMu.Unlock()
	if dormant {
		if e := s.EnsureLiveFrom("gemini switch rollback"); e != nil {
			s.endClients()
			log.Printf("[terminal/backend-switch] session %s: the window could not be restarted after the switch failed: %v", s.ID, e)
		}
	}
	log.Printf("[terminal/backend-switch] session %s: the switch to gemini did not complete: %v", s.ID, cause)
	switch {
	case errors.Is(cause, errBackendSwitchCancelled):
		return continueErr(BackendCodeCancelled, backendCancelledMessage)
	case committed:
		return continueErr(ContinueCodeFailed, backendSpawnFailedMessage)
	}
	return continueErr(ContinueCodeFailed, backendExitFailedMessage)
}
