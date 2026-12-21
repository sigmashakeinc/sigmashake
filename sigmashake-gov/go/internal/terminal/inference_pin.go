package terminal

func (st inferenceState) sigFor(agentID string) string {
	if agentID == geminiAgentID {
		return st.sigForGemini()
	}
	return (inferenceState{settings: st.claudeKeyView(agentID), jwt: st.jwt, gateway: st.gateway}).sig()
}

func newInferenceShell(agentID string, st inferenceState) inferenceShell {
	sh := inferenceShell{agent: agentID, sig: st.sigFor(agentID), backend: ProviderSubscription}
	if agentID == geminiAgentID {
		if c := st.gemini; c != nil {
			sh.backend, sh.model, sh.cred, sh.label = APIBackendVertex, GeminiCredentialModel(*c), c.ID, c.Label
		}
		return sh
	}
	if st.settings.EffectiveProvider() != ProviderAPIKey {
		return sh
	}
	if c := st.credFor(agentID); c != nil {
		sh.cred, sh.label = c.ID, c.Label
	}
	sh.backend = APIBackendAnthropic
	return sh
}

func pinViewFor(set InferenceSettings, sh inferenceShell) (InferenceSettings, bool) {
	if sh.cred == "" || sh.unknown || sh.agent != claudeAgentID {
		return set, false
	}
	for _, c := range set.effectiveCredentials() {
		if c.ID != sh.cred {
			continue
		}
		if !c.Enabled || c.Kind != CredKindAnthropic {
			break
		}
		pinned := c
		return set.withPick(&pinned, &pinned), true
	}
	set.APIBackend = APIBackendAnthropic
	set.APIKey, set.AdminKey, set.BudgetMonthlyMicros = "", "", 0
	return set, true
}

func (st inferenceState) sigForShell(sh inferenceShell) string {
	if sh.cred != "" && !sh.unknown && sh.agent == claudeAgentID && st.settings.EffectiveProvider() == ProviderAPIKey {
		view, _ := pinViewFor(st.settings, sh)
		return (inferenceState{settings: view}).sigFor(sh.agent)
	}
	return st.sigFor(sh.agent)
}

func (s *Session) InferenceBackendSnapshot() (backend, model string) {
	if s.Agent == geminiAgentID {
		s.snapshotMu.Lock()
		defer s.snapshotMu.Unlock()
		if sh := s.shellInf; sh.agent == geminiAgentID && sh.backend == APIBackendVertex && !sh.unknown {
			return sh.backend, sh.model
		}
		return "", ""
	}
	if s.Agent != claudeAgentID {
		return "", ""
	}
	set := LoadInferenceSettings()
	s.snapshotMu.Lock()
	defer s.snapshotMu.Unlock()
	if sh := s.shellInf; sh.backend != "" && sh.backend != APIBackendVertex && !sh.unknown {
		return sh.backend, sh.model
	}
	if bills, known := s.billsAPIKeyForLocked(set); bills && known {
		return APIBackendAnthropic, ""
	}
	return ProviderSubscription, ""
}

func (st inferenceState) credFor(agentID string) *Credential {
	if agentID == claudeAgentID {
		return st.pick
	}
	return st.other
}

func (s *Session) InferenceCredentialSnapshot() (id, label string) {
	if s.Agent != claudeAgentID && s.Agent != geminiAgentID {
		return "", ""
	}
	s.snapshotMu.Lock()
	defer s.snapshotMu.Unlock()
	return s.inferenceCredRecordLocked()
}
