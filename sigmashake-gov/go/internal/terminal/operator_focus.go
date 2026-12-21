package terminal

import (
	"strings"
	"time"
)

const operatorHealSettle = time.Second

const operatorBusySettle = 5 * time.Second

func claudeScreenBoxFocus(screen string) bool {
	if claudeRateLimitMenuOpen(screen) {
		return false
	}
	switch claudeInputBox(screen) {
	case claudeInputEmpty, claudeInputDraft:
		return !claudeScreenDialogLive(screen)
	}
	return false
}

func claudeScreenDialogLive(screen string) bool {
	f := analyzeScreen(screen)
	if f.Trust == "" && f.Dialog == "" {
		return false
	}
	return claudeScreenDialogBlock(screen)
}

func claudeScreenDialogBlock(screen string) bool {
	lines := strings.Split(screen, "\n")
	top := wdBoxTop(lines)
	_, idx := wdTail(lines, len(lines), watchdogDialogLines)
	for _, i := range idx {
		rest, prompt := claudePromptText(lines[i])
		if !prompt || !claudeMenuOption().MatchString(rest) {
			continue
		}
		if top >= 0 && i < top {
			continue
		}
		if i > 0 && isClaudeRule(lines[i-1]) {
			continue
		}
		if claudeOptionNeighbour(lines, i) {
			return true
		}
	}
	return false
}

func claudeOptionNeighbour(lines []string, i int) bool {
	j := i - 1
	for j >= 0 && claudeMenuContinuation(lines[j]) {
		j--
	}
	if j >= 0 && claudeMenuOption().MatchString(claudeBoxText(lines[j])) {
		return true
	}
	j = i + 1
	for j < len(lines) && claudeMenuContinuation(lines[j]) {
		j++
	}
	return j < len(lines) && claudeMenuOption().MatchString(claudeBoxText(lines[j]))
}

func (s *Session) operatorBoxFocused() bool {
	s.snapshotMu.Lock()
	agent := s.Agent
	s.snapshotMu.Unlock()
	if agent != claudeAgentID {
		return true
	}
	screen, ok := claudeScreenFresh(s)
	return !ok || claudeScreenBoxFocus(screen)
}

func (h *Hub) AddInputHoldSessionForTest(id string, since time.Time) {
	s := newDormantSession(id, "held", 80, 24, "", time.Now(), "")
	s.dormant = false
	s.claudeFO.info.WaitState = claudeWaitStateText(claudeWaitReasonInputBox)
	s.claudeFO.info.WaitReason, s.claudeFO.info.WaitSince = claudeWaitReasonInputBox, since
	h.mu.Lock()
	h.sessions[id] = s
	h.mu.Unlock()
}

func operatorFrameSettled(ref, last, at time.Time) bool {
	if !last.After(ref) {
		return false
	}
	return last.After(ref.Add(operatorBusySettle)) || at.Sub(last) >= operatorHealSettle
}

func (s *Session) healOperatorText() {
	if !s.OperatorTextPending() {
		return
	}
	if s.clientInputHeld() {
		return
	}
	st, pending := s.operatorHealStateRead()
	if !pending || !operatorFrameSettled(st.ref(), st.last, now()) || !s.claudeBoxShownEmpty() {
		return
	}
	s.operatorDraftClearIf(st)
}

type operatorHealState struct {
	textAt, keyAt, last time.Time
}

func (st operatorHealState) ref() time.Time {
	if st.keyAt.After(st.textAt) {
		return st.keyAt
	}
	return st.textAt
}

func (s *Session) operatorHealStateRead() (st operatorHealState, pending bool) {
	s.snapshotMu.Lock()
	defer s.snapshotMu.Unlock()
	st = operatorHealState{textAt: s.operatorTextAt, keyAt: s.operatorKeyAt, last: s.lastOutput}
	return st, s.operatorDraftPending && s.Agent == claudeAgentID
}

func (s *Session) claudeBoxShownEmpty() bool {
	screen, ok := claudeScreenFresh(s)
	return ok && claudeInputBox(screen) == claudeInputEmpty && !claudeScreenDialogLive(screen)
}

func (s *Session) operatorDraftClearIf(st operatorHealState) {
	s.snapshotMu.Lock()
	defer s.snapshotMu.Unlock()
	if s.operatorDraftPending && s.operatorTextAt.Equal(st.textAt) && s.operatorKeyAt.Equal(st.keyAt) {
		s.operatorDraftPending = false
	}
}
