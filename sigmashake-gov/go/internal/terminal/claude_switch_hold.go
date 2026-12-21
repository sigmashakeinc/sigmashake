package terminal

import (
	"errors"
	"fmt"
	"log"
	"time"
)

const claudeWaitSwitchWhenIdle = "waiting: switch when idle"

type claudeSwitchHold struct {
	since       time.Time
	nextAt      time.Time
	absentAt    time.Time
	forceAt     time.Time
	planAt      time.Time
	target      string
	keyFails    int
	pid         int
	manual      bool
	stoppedWork bool
	goneSeen    bool
	again       bool
}

var ErrClaudeSwitchNotHeld = errors.New("terminal: no account switch is waiting for an idle claude in this session")

func claudeTurnInFlight(s *Session) bool {
	p := claudeSessionStateFresh(s)
	return p.status == claudeProbeFound && (p.state == "busy" || p.state == "shell")
}

func (s *Session) holdManualSwitch(from, to string) ClaudeSwitchResult {
	now := claudeFailoverNow()
	pid := claudePaneClaudePid(s)
	forceAt := s.heldForceDeadline(from, to, now)
	s.snapshotMu.Lock()
	s.claudeFO.hold = claudeSwitchHold{target: to, since: now, manual: true, pid: pid, forceAt: forceAt}
	s.claudeFO.hold.scheduleAfter(now, claudeFailoverWaitRecheck)
	if !forceAt.IsZero() && !forceAt.After(now) {
		s.claudeFO.hold.nextAt = now
	}
	s.claudeFO.lastDeferral = ""
	s.armHeldForceTimerLocked(now)
	s.snapshotMu.Unlock()
	log.Printf("[terminal/claude-failover] session %s: manual switch %s -> %s: claude did not exit; the switch waits for an idle claude (check every %s) and no /exit is left in its input", s.ID, from, to, claudeFailoverWaitRecheck)
	if !forceAt.IsZero() {
		log.Printf("[terminal/claude-failover] session %s: the account %s is at a proven limit: the held switch is forced at %s", s.ID, from, forceAt.UTC().Format(time.RFC3339))
	}
	return ClaudeSwitchResult{FromAccount: from, ToAccount: to, Held: true}
}

func (s *Session) heldForceDeadline(from, to string, now time.Time) time.Time {
	grace := claudeLimitForceAfter()
	if grace <= 0 || s.claudeLimitStopFor(from, to) == nil {
		return time.Time{}
	}
	at := now.Add(grace)
	s.snapshotMu.Lock()
	info := s.claudeFO.info
	s.snapshotMu.Unlock()
	if info.LimitConfirmed && info.ForceProvable {
		if wait, _ := claudeForceAt(info); !wait.IsZero() && wait.Before(at) {
			at = wait
		}
	}
	return at
}

func earlierTime(a, b time.Time) time.Time {
	if b.Before(a) {
		return b
	}
	return a
}

func (h *claudeSwitchHold) scheduleAfter(now time.Time, d time.Duration) {
	h.nextAt = now.Add(d)
	if h.forceAt.After(now) && h.forceAt.Before(h.nextAt) {
		h.nextAt = h.forceAt
	}
}

func (s *Session) armHeldForceTimerLocked(now time.Time) {
	fo := &s.claudeFO
	at := fo.hold.forceAt
	if at.IsZero() || !at.After(now) {
		return
	}
	if fo.forceStop != nil && fo.forceTimerAt.After(now) && !at.Before(fo.forceTimerAt) {
		return
	}
	s.armClaudeTimerAtLocked(at, now)
	if fo.forceStop != nil {
		fo.forceTimerHold = true
	}
}

func (s *Session) heldForcePlan(target string, manual bool, now time.Time) (proven, forced bool) {
	s.snapshotMu.Lock()
	current := s.effectiveClaudeAccountLocked()
	s.snapshotMu.Unlock()
	proven = s.claudeLimitStopFor(current, target) != nil
	grace := claudeLimitForceAfter()
	s.snapshotMu.Lock()
	defer s.snapshotMu.Unlock()
	h := &s.claudeFO.hold
	if h.target != target {
		return proven, false
	}
	h.planAt = now
	if !proven || grace <= 0 {
		h.forceAt = time.Time{}
		s.claudeFO.stopHeldForceTimerLocked()
		return proven, false
	}
	if h.forceAt.IsZero() {
		h.forceAt = now.Add(grace)
		h.nextAt = earlierTime(h.nextAt, h.forceAt)
		s.armHeldForceTimerLocked(now)
	}
	return proven, manual && !now.Before(h.forceAt)
}

func (s *Session) holdTargetOfManualClick(current, accountID string) (res ClaudeSwitchResult, held bool) {
	s.snapshotMu.Lock()
	h := &s.claudeFO.hold
	old := h.target
	if old == "" || s.claudeFO.running {
		s.snapshotMu.Unlock()
		return ClaudeSwitchResult{}, false
	}
	h.target = accountID
	h.manual = true
	if old != accountID {
		s.claudeFO.lastDeferral = ""
		h.keyFails = 0
	}
	s.snapshotMu.Unlock()
	if old == accountID {
		log.Printf("[terminal/claude-failover] session %s: manual switch %s -> %s: the switch is already held; no key is sent", s.ID, current, accountID)
	} else {
		log.Printf("[terminal/claude-failover] session %s: held switch to %s is now a switch to %s; no key is sent", s.ID, old, accountID)
	}
	return ClaudeSwitchResult{FromAccount: current, ToAccount: accountID, Held: true}, true
}

func (s *Session) CancelClaudeSwitchHold() error {
	s.snapshotMu.Lock()
	fo := &s.claudeFO
	target := fo.hold.target
	switch {
	case target == "":
		s.snapshotMu.Unlock()
		return ErrClaudeSwitchNotHeld
	case fo.running:
		s.snapshotMu.Unlock()
		return ErrClaudeSwitchBusy
	}
	fo.stopHeldForceTimerLocked()
	fo.hold = claudeSwitchHold{}
	fo.lastDeferral = ""
	s.snapshotMu.Unlock()
	log.Printf("[terminal/claude-failover] session %s: the held switch to %s is cancelled; the pane keeps its account", s.ID, target)
	return nil
}

func (s *Session) runDueSwitchHold(now time.Time) {
	s.pullHeldSwitchForward(now)
	s.snapshotMu.Lock()
	fo := &s.claudeFO
	due := fo.hold.target != "" && !fo.running && !now.Before(fo.hold.nextAt)
	if due {
		fo.running = true
	}
	s.snapshotMu.Unlock()
	if !due {
		return
	}
	s.goClaudeBg(func() {
		defer func() {
			if r := recover(); r != nil {
				log.Printf("[terminal/claude-failover] session %s: internal error in the held switch: %v", s.ID, r)
				s.endSwitchHold("an internal error")
			}
			s.snapshotMu.Lock()
			s.claudeFO.running = false
			s.snapshotMu.Unlock()
		}()
		for {
			s.attemptHeldSwitch()
			if !s.takeHeldAttemptAgain() {
				return
			}
		}
	})
}

func (s *Session) takeHeldAttemptAgain() bool {
	s.snapshotMu.Lock()
	defer s.snapshotMu.Unlock()
	h := &s.claudeFO.hold
	again := h.target != "" && h.again && !h.nextAt.After(claudeFailoverNow())
	h.again = false
	return again
}

func (s *Session) pullHeldSwitchForward(now time.Time) {
	s.snapshotMu.Lock()
	h := s.claudeFO.hold
	skip := h.target == "" || s.claudeFO.running || !now.Before(h.nextAt)
	s.snapshotMu.Unlock()
	if skip {
		return
	}
	absent := claudeAbsentNow(s)
	s.snapshotMu.Lock()
	defer s.snapshotMu.Unlock()
	cur := &s.claudeFO.hold
	if cur.target != h.target {
		return
	}
	if !absent {
		cur.absentAt = time.Time{}
		return
	}
	cur.goneSeen = true
	if cur.absentAt.IsZero() {
		cur.absentAt = now
	}
	if at := cur.absentAt.Add(claudeHeldAbsentRecheck); at.Before(cur.nextAt) {
		cur.nextAt = at
	}
}

func (s *Session) noteHoldPidIfUnknown(target string) {
	s.snapshotMu.Lock()
	known := s.claudeFO.hold.target != target || s.claudeFO.hold.pid > 0 || s.claudeFO.hold.goneSeen
	s.snapshotMu.Unlock()
	if known {
		return
	}
	pid := claudePaneClaudePid(s)
	if pid <= 0 {
		return
	}
	s.snapshotMu.Lock()
	if h := &s.claudeFO.hold; h.target == target && h.pid == 0 {
		h.pid = pid
	}
	s.snapshotMu.Unlock()
}

func (s *Session) noteHoldGoneSeen(target string) {
	s.snapshotMu.Lock()
	if h := &s.claudeFO.hold; h.target == target {
		h.goneSeen = true
	}
	s.snapshotMu.Unlock()
}

func (s *Session) noteHoldStoppedWork(target string) {
	s.snapshotMu.Lock()
	if h := &s.claudeFO.hold; h.target == target {
		h.stoppedWork = true
	}
	s.snapshotMu.Unlock()
}

func (s *Session) endSwitchHold(why string) {
	s.snapshotMu.Lock()
	target := s.claudeFO.hold.target
	s.claudeFO.stopHeldForceTimerLocked()
	s.claudeFO.hold = claudeSwitchHold{}
	s.claudeFO.forceDraft = ""
	s.claudeFO.lastDeferral = ""
	s.snapshotMu.Unlock()
	if target != "" {
		log.Printf("[terminal/claude-failover] session %s: the held switch to %s ended without a switch: %s", s.ID, target, why)
	}
}

func (s *Session) attemptHeldSwitch() {
	s.snapshotMu.Lock()
	target, manual, stoppedWork := s.claudeFO.hold.target, s.claudeFO.hold.manual, s.claudeFO.hold.stoppedWork
	s.snapshotMu.Unlock()
	if target == "" {
		return
	}
	s.noteHoldPidIfUnknown(target)
	proven, forced := s.heldForcePlan(target, manual, claudeFailoverNow())
	if !forced && s.heldDraftDefers(target, manual) {
		return
	}
	sid, shellPref, current, err := s.claudeSwitchSnapshot(target)
	if err != nil {
		s.endSwitchHold(err.Error())
		return
	}
	if s.isDormant() {
		s.endSwitchHold("the pane is closed")
		return
	}
	acct, settings, err := validateClaudeSwitchTarget(target, current)
	if err != nil {
		s.endSwitchHold(err.Error())
		return
	}
	stop, prompt := s.heldSwitchStop(current, target, settings.ContinuePrompt, manual, stoppedWork, proven, forced)
	started := time.Now()
	err = s.execClaudeSwitchFor(acct, sid, shellPref, prompt, manual, stop)
	if err != nil {
		s.keepClaudeForcedDraft(stop, err)
	}
	s.noteHeldSwitchStopped(stop, target)
	s.noteHeldSwitchResult(err, current, target, manual, claudeFailoverNow())
	s.noteSwitchOutcome("held", current, target, claudeSwitchResultClass(ClaudeSwitchResult{}, err), time.Since(started))
	if err == nil {
		s.armClaudeDraftBack(stop)
	}
}

func (s *Session) heldDraftDefers(target string, manual bool) bool {
	if !manual || !claudeInputHasDraft(s) {
		return false
	}
	s.noteHeldSwitchBusy(target, false, "the input box holds a draft", false, claudeFailoverNow())
	return true
}

func (s *Session) heldSwitchStop(current, target, prompt string, manual, stoppedWork, proven, forced bool) (*claudeLimitStop, string) {
	switch {
	case forced:
		log.Printf("[terminal/claude-failover] session %s: held switch %s -> %s forced (the countdown of the proven limit ended)", s.ID, current, target)
		return &claudeLimitStop{from: current, to: target, manual: true, forced: true, overHold: true, stopped: stoppedWork}, claudeLimitPrompt(prompt)
	case proven:
		return &claudeLimitStop{from: current, to: target}, claudeLimitPrompt(prompt)
	case manual:
		return &claudeLimitStop{from: current, to: target, manual: true, stopped: stoppedWork}, prompt
	}
	return nil, prompt
}

func (s *Session) noteHeldSwitchStopped(stop *claudeLimitStop, target string) {
	if stop != nil && stop.manual && stop.stopped {
		s.noteHoldStoppedWork(target)
	}
}

func (s *Session) noteHeldSwitchResult(err error, current, target string, manual bool, now time.Time) {
	var busy claudeBusyError
	var notExited claudeNotExitedError
	switch {
	case err == nil:
		s.commitClaudeSwitch(current, target, now, true, nil)
	case errors.As(err, &busy):
		s.noteHeldSwitchBusy(target, busy.keysSent, busy.reason, false, now)
	case manual && errors.As(err, &notExited):
		s.noteHeldSwitchBusy(target, true, notExited.reason, notExited.absent, now)
	case manual && errors.Is(err, ErrClaudeNotExited):
		s.noteHeldSwitchBusy(target, true, "claude did not exit after the exit keys", false, now)
	default:
		s.logClaudeManualSwitchFailure(current, target, err)
		s.endSwitchHold(err.Error())
	}
}

func (s *Session) noteHeldSwitchBusy(target string, keysSent bool, reason string, absent bool, now time.Time) {
	s.snapshotMu.Lock()
	h := &s.claudeFO.hold
	if h.target != target {
		s.snapshotMu.Unlock()
		return
	}
	if keysSent {
		h.keyFails++
	}
	if h.keyFails >= claudeFailoverMaxRetries {
		countdown := !h.forceAt.IsZero()
		s.snapshotMu.Unlock()
		why := fmt.Sprintf("claude did not exit after %d attempts that sent keys", claudeFailoverMaxRetries)
		if countdown {
			why += " (the forced attempts of the countdown count as well; the automatic switch can take over while the limit stands, but not when it was cancelled)"
		}
		s.endSwitchHold(why)
		return
	}
	h.scheduleAfter(now, claudeFailoverWaitRecheck)
	if absent {
		h.scheduleAfter(now, claudeHeldAbsentRecheck)
		h.goneSeen = true
	}
	if h.manual && !h.forceAt.IsZero() && !h.forceAt.After(now) && h.forceAt.After(h.planAt) {
		h.nextAt = now
		h.again = true
	}
	s.snapshotMu.Unlock()
	s.noteClaudeDeferral("the switch to "+target, reason)
}

func (s *Session) logClaudeManualSwitchFailure(from, to string, err error) {
	log.Printf("[terminal/claude-failover] session %s: manual switch %s -> %s failed: %v", s.ID, from, to, err)
}
