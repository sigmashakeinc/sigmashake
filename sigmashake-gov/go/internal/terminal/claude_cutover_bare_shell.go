package terminal

import (
	"errors"
	"log"
)

var ErrClaudeNotForeground = errors.New("terminal: claude is stopped or runs in the background of this pane, so the switch cannot launch claude; bring claude back to the foreground or stop it, then switch the account")

var ErrClaudeStateUnknown = errors.New("terminal: could not read the processes of the pane; try again")

func (s *Session) claudeNotForeground() bool {
	if claudePtyForeground(s) != claudeFgShell {
		return false
	}
	if pid := claudePaneClaudePid(s); pid > 0 && pid == claudePtyChildPid(s) {
		return false
	}
	return true
}

func (s *Session) claudeShellProvenAlone() bool {
	return s.claudeNotForeground() && s.claudeBareShellView() == claudeViewGone
}

type claudeView int

const (
	claudeViewUnknown claudeView = iota
	claudeViewGone
	claudeViewListed
)

func (s *Session) claudeBareShellView() claudeView {
	if claudeLiveAgentFresh(s) == claudeAgentID || claudePaneClaudePid(s) > 0 {
		return claudeViewListed
	}
	if claudeSessionStateFresh(s).status == claudeProbeAbsent {
		return claudeViewGone
	}
	return claudeViewUnknown
}

func (s *Session) claudeExitKeysGuard(manual bool) (skip bool, err error) {
	if !s.claudeNotForeground() {
		return false, nil
	}
	view := s.claudeBareShellView()
	if view == claudeViewGone {
		return true, nil
	}
	if manual {
		if view == claudeViewUnknown {
			return false, ErrClaudeStateUnknown
		}
		return false, ErrClaudeNotForeground
	}
	if view == claudeViewUnknown {
		return false, claudeBusyError{reason: "the process tree cannot be read, so the code cannot tell if claude is stopped in the pane"}
	}
	return false, claudeBusyError{reason: "claude is not the foreground job of the pane"}
}

func (s *Session) claudeExitKeysHeld() bool {
	return s.claudeExitAbsent() || s.claudeNotForeground()
}

func (s *Session) claudeEnterBlocked() bool {
	return claudeDialogOpen(s) || s.claudeNotForeground()
}

func (s *Session) SwitchClaudeAccountChecked(accountID string) (ClaudeSwitchResult, error) {
	if s.apiFallbackRunning() {
		return ClaudeSwitchResult{}, ErrClaudeSwitchBusy
	}
	if s.claudeSwitchHeld() || s.claudeSwitchInvalid(accountID) {
		return s.SwitchClaudeAccount(accountID)
	}
	if _, err := s.claudeExitKeysGuard(true); err != nil {
		s.snapshotMu.Lock()
		from := s.effectiveClaudeAccountLocked()
		s.snapshotMu.Unlock()
		log.Printf("[terminal/claude-failover] session %s: manual switch %s -> %s refused (%v): no exit key was sent and no launch was typed", s.ID, from, accountID, err)
		return ClaudeSwitchResult{}, err
	}
	return s.SwitchClaudeAccount(accountID)
}

func (s *Session) claudeSwitchHeld() bool {
	s.snapshotMu.Lock()
	defer s.snapshotMu.Unlock()
	return s.claudeFO.hold.target != ""
}

func (s *Session) claudeSwitchInvalid(accountID string) bool {
	_, _, current, err := s.claudeSwitchSnapshot(accountID)
	if err == nil {
		_, _, err = validateClaudeSwitchTarget(accountID, current)
	}
	return err != nil
}
