package terminal

func (s *Session) SetAPIUsage(on bool) {
	s.snapshotMu.Lock()
	defer s.snapshotMu.Unlock()
	if !on {
		s.apiKeyAccepted = false
		s.apiFB.gen++
		if s.apiFB.active {
			s.apiFB.active = false
			s.dirty = true
		}
	}
	if s.apiUsage == on {
		return
	}
	s.apiKeyAccepted = false
	s.apiUsage = on
	s.dirty = true
}

func (s *Session) APIUsageSnapshot() bool {
	s.snapshotMu.Lock()
	defer s.snapshotMu.Unlock()
	return s.apiUsage
}

func (s *Session) loadAPIUsage(sr sessionRecord) {
	s.apiUsage = sr.APIUsage
	s.apiFB.active = sr.APIUsage && sr.APIFallback
	s.apiKeyAccepted = sr.APIKeyAccepted && sr.APIKeyPid != 0 && (sr.APIUsage || s.apiFB.active)
	if s.apiKeyAccepted {
		s.apiKeyPid = sr.APIKeyPid
	}
}

func (s *Session) loadInferenceCred(sr sessionRecord) {
	s.credSw.restoredID, s.credSw.restoredLabel = sr.InferenceCred, sr.InferenceLabel
}

func (s *Session) inferenceCredRecordLocked() (id, label string) {
	sh := s.shellInf
	switch {
	case sh == (inferenceShell{}):
		return s.credSw.restoredID, s.credSw.restoredLabel
	case sh.unknown:
		return "", ""
	}
	return sh.cred, sh.label
}
