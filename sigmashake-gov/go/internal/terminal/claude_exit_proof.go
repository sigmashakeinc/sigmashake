package terminal

import (
	"log"
	"strings"
	"time"
)

const (
	claudePidEndWait        = 10 * time.Second
	claudePidEndPoll        = 250 * time.Millisecond
	claudeHeldAbsentRecheck = 5 * time.Second
	claudeProbeGap          = 500 * time.Millisecond

	claudeResumeHint      = "resume this session with"
	claudeResumeHintLines = 6
)

type claudeFgState int

const (
	claudeFgUnknown claudeFgState = iota
	claudeFgShell
	claudeFgJob
)

var (
	claudePtyForeground = platformPtyForeground
	claudePaneClaudePid = detectClaudePid
	claudePidAlive      = platformPidAlive
	claudeProbeGapSleep = time.Sleep
)

func claudeScreenShowsExit(screen string) bool {
	if !claudeScreenEndsAtShell(screen) {
		return false
	}
	lines := strings.Split(screen, "\n")
	last := len(lines) - 1
	for last >= 0 && strings.TrimSpace(lines[last]) == "" {
		last--
	}
	seen := 0
	for i := last - 1; i >= 0 && seen < claudeResumeHintLines; i-- {
		t := strings.TrimSpace(lines[i])
		if t == "" {
			continue
		}
		seen++
		if strings.Contains(strings.ToLower(t), claudeResumeHint) {
			return true
		}
	}
	return false
}

func claudeExitScreenProof(s *Session) bool {
	screen, ok := claudeScreenFresh(s)
	return ok && claudeScreenShowsExit(screen)
}

func (s *Session) noteClaudeExitPid() {
	pid := claudePaneClaudePid(s)
	s.snapshotMu.Lock()
	s.claudeFO.exitPid, s.claudeFO.exitPidGaveUp, s.claudeFO.exitAbsent = pid, false, false
	s.snapshotMu.Unlock()
}

func (s *Session) clearClaudeExitPid() {
	s.snapshotMu.Lock()
	s.claudeFO.exitPid, s.claudeFO.exitPidGaveUp, s.claudeFO.exitAbsent = 0, false, false
	s.snapshotMu.Unlock()
}

func (s *Session) claudeExitPidEnded() bool {
	s.snapshotMu.Lock()
	pid, gaveUp := s.claudeFO.exitPid, s.claudeFO.exitPidGaveUp
	s.snapshotMu.Unlock()
	if pid <= 0 {
		claudeProbeGapSleep(claudeProbeGap)
		return claudeLiveAgentFresh(s) != claudeAgentID
	}
	if !claudePidAlive(pid) {
		return true
	}
	if gaveUp {
		return false
	}
	for waited := time.Duration(0); waited < claudePidEndWait; waited += claudePidEndPoll {
		sleepFunc(claudePidEndPoll)
		if !claudePidAlive(pid) {
			return true
		}
	}
	s.snapshotMu.Lock()
	s.claudeFO.exitPidGaveUp = true
	s.snapshotMu.Unlock()
	log.Printf("[terminal/claude-failover] session %s: the process of claude (pid %d) still runs %s after the process probe lost it: the exit is not proven", s.ID, pid, claudePidEndWait)
	return false
}

func (s *Session) setClaudeExitAbsent(v bool) {
	s.snapshotMu.Lock()
	s.claudeFO.exitAbsent = v
	s.snapshotMu.Unlock()
}

func (s *Session) claudeExitAbsent() bool {
	s.snapshotMu.Lock()
	defer s.snapshotMu.Unlock()
	return s.claudeFO.exitAbsent
}

func (s *Session) claudeExitPidKnown() bool {
	s.snapshotMu.Lock()
	defer s.snapshotMu.Unlock()
	return s.claudeFO.exitPid > 0
}

func (s *Session) claudeKnownPidEnded() bool {
	s.snapshotMu.Lock()
	pid := s.claudeFO.exitPid
	s.snapshotMu.Unlock()
	return pid > 0 && !claudePidAlive(pid)
}

func (s *Session) setDraftOnShell(v bool) {
	s.snapshotMu.Lock()
	s.claudeFO.draftOnShell = v
	s.snapshotMu.Unlock()
}

func claudeAbsentNow(s *Session) bool {
	if claudeExitScreenProof(s) {
		return true
	}
	if claudeSessionStateFresh(s).status != claudeProbeAbsent {
		return false
	}
	return claudeScreenShowsShell(s) || claudePtyForeground(s) == claudeFgShell
}

func claudeScreenHasNoClaudeUI(s *Session) bool {
	screen, ok := claudeScreenFresh(s)
	if !ok || claudeInputBox(screen) != claudeInputNoBox || claudeBackgroundDialogShown(screen) {
		return false
	}
	return !claudeDialogOpen(s)
}

func claudeInputHasDraft(s *Session) bool {
	screen, ok := claudeScreenFresh(s)
	return ok && claudeInputBox(screen) == claudeInputDraft
}

func (s *Session) noteClaudeDeferral(what, reason string) {
	if reason == "" {
		return
	}
	s.snapshotMu.Lock()
	changed := s.claudeFO.lastDeferral != reason
	s.claudeFO.lastDeferral = reason
	s.snapshotMu.Unlock()
	if changed {
		log.Printf("[terminal/claude-failover] session %s: %s is deferred: %s", s.ID, what, reason)
	}
}
