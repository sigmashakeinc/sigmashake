package terminal

import (
	"log"
	"time"
)

func (s *Session) NoteAgentLaunchPrompt(prompt, mode string) {
	s.snapshotMu.Lock()
	defer s.snapshotMu.Unlock()
	if s.Agent == claudeAgentID {
		s.launchPrompt, s.launchMode, s.launchSID = prompt, mode, s.AgentSessionID
		s.launchReplayed = false
		s.dirty = true
	}
}

type launchRecord struct {
	prompt, mode, sid string
	replayed          bool
}

func launchRecordUsable(agent, prompt, sid, current string) bool {
	return agent == claudeAgentID && prompt != "" && len(prompt) <= MaxLaunchPromptBytes && sid != "" && sid == current
}

func (s *Session) launchRecordLocked() launchRecord {
	if !launchRecordUsable(s.Agent, s.launchPrompt, s.launchSID, s.AgentSessionID) {
		return launchRecord{}
	}
	return launchRecord{prompt: s.launchPrompt, mode: s.launchMode, sid: s.launchSID, replayed: s.launchReplayed}
}

func (s *Session) loadLaunchRecord(sr sessionRecord) {
	if !launchRecordUsable(sr.Agent, sr.LaunchPrompt, sr.LaunchSID, sr.AgentSessionID) {
		return
	}
	s.snapshotMu.Lock()
	s.launchPrompt, s.launchMode, s.launchSID = sr.LaunchPrompt, sr.LaunchMode, sr.LaunchSID
	s.launchReplayed = sr.LaunchReplayed
	s.snapshotMu.Unlock()
}

func (s *Session) clearLaunchFieldsLocked() {
	if s.launchPrompt == "" && s.launchMode == "" && s.launchSID == "" && !s.launchReplayed {
		return
	}
	s.launchPrompt, s.launchMode, s.launchSID, s.launchReplayed = "", "", "", false
	s.dirty = true
}

func (s *Session) AgentLaunchPromptSnapshot() string {
	s.snapshotMu.Lock()
	defer s.snapshotMu.Unlock()
	return s.launchPrompt
}

func claudeTranscriptHomes() []string {
	store := ActiveClaudeAccountStore()
	homes := []string{store.claudeHome}
	if accts, err := store.List(); err == nil {
		for _, a := range accts {
			if a.ConfigDir != "" {
				homes = append(homes, a.ConfigDir)
			}
		}
	}
	return homes
}

func (s *Session) claudeNoWorkLaunchPrompt(sid string) (string, bool) {
	s.snapshotMu.Lock()
	prompt, launchSID := s.launchPrompt, s.launchSID
	s.snapshotMu.Unlock()
	if prompt == "" || sid != launchSID || claudeHookStopSeen(s.ID) {
		return "", false
	}
	for _, home := range claudeTranscriptHomes() {
		if _, path, ok := claudeTranscriptStamp(home, sid); ok {
			replied, complete := claudeTranscriptReplyAfter(home, sid, path, time.Time{})
			return prompt, complete && !replied
		}
	}
	return "", false
}

func claudeHookStopSeen(pane string) bool {
	hs, known := claudeHookLookup(pane)
	return known && (hs.events[hookEvStop] > 0 || !hs.lastStopAt.IsZero())
}

func (s *Session) claudeFreshLaunch(next ClaudeAccount, sid string) (line, newSID string, ok bool) {
	prompt, noWork := s.claudeNoWorkLaunchPrompt(sid)
	if !noWork {
		return "", "", false
	}
	f, err := s.PromptShellFamily(prompt)
	if err != nil {
		return "", "", false
	}
	if newSID, err = NewAgentSessionID(); err != nil {
		return "", "", false
	}
	s.snapshotMu.Lock()
	mode := s.launchMode
	s.snapshotMu.Unlock()
	if mode == "" {
		mode = s.claudeResumeMode(s.defaultClaudeDir(), sid)
	}
	line, ok = s.claudeFreshLaunchLine(f, next, newSID, prompt, mode)
	return line, newSID, ok
}

func (s *Session) claudeFreshLaunchLine(f ShellFamily, next ClaudeAccount, newSID, prompt, mode string) (string, bool) {
	ag, _ := AgentByID(claudeAgentID)
	ag = s.claudeAgentWithModel(ag)
	d := newSessionDefaultsFor(ag)
	d.SkipPermissionsEnv = d.SkipPermissionsEnv || s.ClaudeSkipPermissionsEnvSnapshot()
	launch, ok := ag.BuildLaunchWithPromptModeWith(f, newSID, prompt, mode, d)
	if !ok {
		return "", false
	}
	return ActiveClaudeAccountStore().ClaudeLaunchCommandWindow(f, next, launch, s.WindowAgentBudget()), true
}

func (s *Session) freshLaunchLines(route claudeExitRoute, next ClaudeAccount, sid string, lines claudeResumeLines, withPrompt bool) (claudeResumeLines, bool, string) {
	if route != claudeExitLimit {
		return lines, withPrompt, ""
	}
	line, id, ok := s.claudeFreshLaunch(next, sid)
	if !ok {
		return lines, withPrompt, ""
	}
	log.Printf("[terminal/claude-failover] session %s: the limit came before any real turn; claude starts fresh on %s with the launch prompt", s.ID, next.ID)
	return claudeResumeLines{plain: line}, true, id
}

func (s *Session) adoptFreshLaunchSID(id string) {
	if id == "" {
		return
	}
	s.snapshotMu.Lock()
	defer s.snapshotMu.Unlock()
	s.AgentSessionID, s.launchSID, s.dirty = id, id, true
}
