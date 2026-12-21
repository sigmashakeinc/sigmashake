package terminal

func NewSessionDefaultsFor(agentID string) ClaudeNewSessionDefaults {
	return newSessionDefaultsFor(Agent{ID: agentID})
}

func (s *Session) NoteClaudeSkipPermissionsEnv(on bool) {
	s.snapshotMu.Lock()
	defer s.snapshotMu.Unlock()
	if s.Agent != claudeAgentID || s.agentSkipPermsEnv == on {
		return
	}
	s.agentSkipPermsEnv = on
	s.dirty = true
}

func (s *Session) dropSkipEnvForMode(mode string) (prev bool) {
	prev = s.ClaudeSkipPermissionsEnvSnapshot()
	if mode != "bypassPermissions" {
		s.NoteClaudeSkipPermissionsEnv(false)
	}
	return prev
}

func (s *Session) ClaudeSkipPermissionsEnvSnapshot() bool {
	s.snapshotMu.Lock()
	defer s.snapshotMu.Unlock()
	return s.agentSkipPermsEnv
}

func (s *Session) loadClaudeSkipPermissionsEnv(sr sessionRecord) {
	s.agentSkipPermsEnv = sr.AgentSkipPermissionsEnv && sr.Agent == claudeAgentID
}

func (s *Session) claudeRecordedEnvCommand(f ShellFamily, cmd string) string {
	s.snapshotMu.Lock()
	on := s.agentSkipPermsEnv && s.Agent == claudeAgentID
	s.snapshotMu.Unlock()
	if !on {
		return cmd
	}
	return claudeScopedEnvCommand(f, claudeSkipPermissionsEnv, "1", cmd)
}
