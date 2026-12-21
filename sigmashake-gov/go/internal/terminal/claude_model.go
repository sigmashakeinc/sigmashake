package terminal

import "log"

func (s *Session) NoteClaudeModel(model string) {
	if !ValidClaudeModel(model) {
		return
	}
	s.snapshotMu.Lock()
	defer s.snapshotMu.Unlock()
	if s.Agent != claudeAgentID || s.agentModel == model {
		return
	}
	s.agentModel = model
	s.dirty = true
}

func (s *Session) ClaudeModelSnapshot() string {
	s.snapshotMu.Lock()
	defer s.snapshotMu.Unlock()
	return s.agentModel
}

func (s *Session) loadClaudeModel(sr sessionRecord) {
	if sr.AgentModel == "" {
		return
	}
	if sr.Agent != claudeAgentID || !ValidClaudeModel(sr.AgentModel) {
		log.Printf("[terminal/persist] session %s: stored model dropped (not valid for agent %q)", sr.ID, sr.Agent)
		return
	}
	s.agentModel = sr.AgentModel
}

func (s *Session) claudeAgentWithModel(ag Agent) Agent {
	s.snapshotMu.Lock()
	model, args := s.agentModel, s.agentArgs
	s.snapshotMu.Unlock()
	if model != "" && !claudeArgsHaveModel(args) {
		ag = ag.WithModel(model)
	}
	return s.claudeAgentWithUltracode(ag)
}

func claudeArgsHaveModel(args []string) bool {
	for _, tok := range args {
		if tok == claudeModelFlag {
			return true
		}
	}
	return false
}
