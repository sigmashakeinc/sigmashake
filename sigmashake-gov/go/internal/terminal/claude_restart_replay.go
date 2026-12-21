package terminal

import "log"

type restartReplay struct {
	prompt, mode, sid string
}

func (s *Session) restartLaunchRecord(ag Agent, sid string) launchRecord {
	if ag.ID != claudeAgentID || sid == "" {
		return launchRecord{}
	}
	s.snapshotMu.Lock()
	defer s.snapshotMu.Unlock()
	if s.launchPrompt == "" || s.launchSID != sid || len(s.launchPrompt) > MaxLaunchPromptBytes {
		return launchRecord{}
	}
	return launchRecord{prompt: s.launchPrompt, mode: s.launchMode, sid: s.launchSID, replayed: s.launchReplayed}
}

func (s *Session) restartReplayFor(rec launchRecord, fresh bool, freshMode string) *restartReplay {
	if !fresh || rec.prompt == "" {
		return nil
	}
	if rec.replayed {
		log.Printf("[terminal] EnsureLive: session %s: serve replayed the launch prompt once already — plain launch", s.ID)
		return nil
	}
	sid, err := NewAgentSessionID()
	if err != nil {
		return nil
	}
	mode := rec.mode
	if mode == "" {
		mode = freshMode
	}
	return &restartReplay{prompt: rec.prompt, mode: mode, sid: sid}
}

func (s *Session) restartReplayLine(ag Agent, r *restartReplay) (string, bool) {
	if r == nil {
		return "", false
	}
	f, err := s.PromptShellFamily(r.prompt)
	if err != nil {
		log.Printf("[terminal] EnsureLive: session %s: serve cannot type the launch prompt on this shell (%v) — plain launch", s.ID, err)
		return "", false
	}
	d := newSessionDefaultsFor(ag)
	d.SkipPermissionsEnv = false
	line, ok := ag.BuildLaunchWithPromptModeWith(f, r.sid, r.prompt, r.mode, d)
	if !ok {
		log.Printf("[terminal] EnsureLive: session %s: the launch builder refused the launch prompt — plain launch", s.ID)
	}
	return line, ok
}

func (s *Session) spendRestartReplay() {
	s.snapshotMu.Lock()
	s.launchReplayed = true
	s.dirty = true
	s.snapshotMu.Unlock()
}

func (s *Session) commitRestartReplay(r *restartReplay) {
	if r == nil {
		return
	}
	s.snapshotMu.Lock()
	s.AgentSessionID = r.sid
	s.launchPrompt, s.launchMode, s.launchSID = r.prompt, r.mode, r.sid
	s.launchReplayed = true
	s.dirty = true
	s.snapshotMu.Unlock()
	log.Printf("[terminal] EnsureLive: session %s: no transcript — claude restarted with the launch prompt (once)", s.ID)
	s.flushManifestNow()
}
