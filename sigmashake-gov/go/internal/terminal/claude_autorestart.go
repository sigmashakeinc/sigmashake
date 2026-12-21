package terminal

import (
	"bytes"
	"fmt"
	"log"
	"strings"
	"time"
)

const (
	claudeAutoRestartMax        = 3
	claudeAutoRestartPeriod     = time.Hour
	claudeAutoRestartStopWindow = 10 * time.Second
	claudeExitCommand           = "/exit"
)

type claudeAutoRestartState struct {
	stopKeyAt time.Time
	starts    []time.Time
	decidedAt time.Time
	nextTryAt time.Time
	typedTail string
	capRounds int
	capDelay  time.Duration
	skipped   bool
	running   bool
}

func (s *Session) noteClientStopKeys(b []byte) {
	if len(b) == 0 {
		return
	}
	stop := bytes.IndexByte(b, 0x03) >= 0 || bytes.IndexByte(b, 0x04) >= 0
	s.snapshotMu.Lock()
	defer s.snapshotMu.Unlock()
	ar := &s.claudeAR
	text := ar.typedTail + string(b)
	if strings.Contains(text, claudeExitCommand) {
		stop = true
	}
	if keep := len(claudeExitCommand) - 1; len(text) > keep {
		text = text[len(text)-keep:]
	}
	ar.typedTail = text
	if stop {
		ar.stopKeyAt = claudeFailoverNow()
	}
}

func (h *Hub) autoRestartClaudeExited() {
	if h.adoptHalt.Load() {
		return
	}
	h.mu.RLock()
	sessions := make([]*Session, 0, len(h.sessions))
	for _, s := range h.sessions {
		sessions = append(sessions, s)
	}
	h.mu.RUnlock()
	now := claudeFailoverNow()
	for _, s := range sessions {
		s.maybeAutoRestartClaude(now)
	}
}

func (s *Session) maybeAutoRestartClaude(now time.Time) {
	if s.hub == nil {
		return
	}
	ex, due := s.claudeAutoRestartDue(now)
	if !due {
		return
	}
	if err := s.hub.liveCapRefusal(s.ID); err != nil {
		s.claudeAutoRestartWaitCap(now, ex, err)
		return
	}
	s.snapshotMu.Lock()
	s.claudeAR.running = true
	s.snapshotMu.Unlock()
	s.hub.goBackground(func() { s.runClaudeAutoRestart(ex) })
}

func (s *Session) claudeAutoRestartDue(now time.Time) (ex *claudeExitedRecord, due bool) {
	s.snapshotMu.Lock()
	ar := &s.claudeAR
	ex = s.claudeExited
	if ex == nil || s.dormant || ar.running || s.claudeFO.running {
		s.snapshotMu.Unlock()
		return nil, false
	}
	reason := ""
	if !ar.decidedAt.Equal(ex.at) {
		ar.decidedAt, ar.skipped = ex.at, false
		ar.capRounds, ar.capDelay, ar.nextTryAt = 0, 0, time.Time{}
		reason = ar.skipReasonLocked(now)
		if reason != "" {
			ar.skipped = true
			ex.reason = reason
			s.dirty = true
		}
	}
	due = !ar.skipped && !now.Before(ar.nextTryAt)
	s.snapshotMu.Unlock()
	if reason != "" {
		logClaudeAutoRestartSkip(s.ID, reason)
	}
	return ex, due
}

func (ar *claudeAutoRestartState) skipReasonLocked(now time.Time) string {
	window := claudeAutoRestartStopWindow + time.Duration(claudeClearAfterAbsentTicks)*snapshotInterval
	if !ar.stopKeyAt.IsZero() && now.Sub(ar.stopKeyAt) <= window {
		return "you typed /exit, Ctrl-C or Ctrl-D in this pane just before claude stopped"
	}
	kept := ar.starts[:0]
	for _, at := range ar.starts {
		if now.Sub(at) < claudeAutoRestartPeriod {
			kept = append(kept, at)
		}
	}
	ar.starts = kept
	if len(ar.starts) >= claudeAutoRestartMax {
		return fmt.Sprintf("claude was already restarted %d times in the last hour", claudeAutoRestartMax)
	}
	return ""
}

func (s *Session) claudeAutoRestartWaitCap(now time.Time, ex *claudeExitedRecord, capErr error) {
	s.snapshotMu.Lock()
	ar := &s.claudeAR
	if s.claudeExited != ex {
		s.snapshotMu.Unlock()
		return
	}
	ar.capRounds++
	giveUp := ar.capRounds > restoreRetryMaxRounds
	if giveUp {
		ar.skipped = true
		s.dirty = true
		ex.reason = "the live-session cap refused every try: " + capErr.Error()
	} else {
		ar.capDelay = min(max(ar.capDelay*2, restoreRetryDelay), restoreRetryMaxDelay)
		ar.nextTryAt = now.Add(ar.capDelay)
		ex.reason = "waiting for a free live-session slot: " + capErr.Error()
	}
	delay, round, reason := ar.capDelay, ar.capRounds, ex.reason
	s.snapshotMu.Unlock()
	if giveUp {
		logClaudeAutoRestartSkip(s.ID, reason)
		return
	}
	log.Printf("[terminal/claude-resume] session %s: claude exited — automatic restart waits (round %d): %s; next try in %s", s.ID, round, capErr, delay)
}

func (s *Session) runClaudeAutoRestart(ex *claudeExitedRecord) {
	defer func() {
		s.snapshotMu.Lock()
		s.claudeAR.running = false
		s.snapshotMu.Unlock()
	}()
	s.snapshotMu.Lock()
	n := len(s.claudeAR.starts) + 1
	from := s.effectiveClaudeAccountLocked()
	s.snapshotMu.Unlock()
	log.Printf("[terminal/claude-resume] session %s: claude exited — restarting it automatically (restart %d of %d in the last hour)", s.ID, n, claudeAutoRestartMax)
	err := s.resumeClaudeExitedMode("automatic restart", true)
	r := s.AgentResumed()
	resumed := r != nil && *r
	now := claudeFailoverNow()

	s.snapshotMu.Lock()
	held := s.claudeFO.restoreHeld
	to := s.effectiveClaudeAccountLocked()
	s.noteClaudeAutoRestartOutcomeLocked(ex, err, resumed, held, now)
	reason := ex.reason
	s.snapshotMu.Unlock()
	s.logClaudeAutoRestartOutcome(err, resumed, held, from, to, reason)
}

func (s *Session) noteClaudeAutoRestartOutcomeLocked(ex *claudeExitedRecord, err error, resumed, held bool, now time.Time) {
	switch {
	case err == nil && resumed:
		s.claudeAR.starts = append(s.claudeAR.starts, now)
		s.dirty = true
	case held:
	case err != nil:
		if s.claudeExited == nil && !s.dormant {
			s.claudeExited = ex
		}
		s.claudeAR.skipped = true
		s.dirty = true
		ex.reason = "the resume line was not typed (see the serve log)"
	}
}

func (s *Session) logClaudeAutoRestartOutcome(err error, resumed, held bool, from, to, reason string) {
	switch {
	case err == nil && resumed:
		log.Printf("[terminal/claude-resume] session %s: automatic restart typed the resume line", s.ID)
		if to != from {
			s.startClaudeRelaunchTrustWatch(from, to)
		}
	case held:
		log.Printf("[terminal/claude-resume] session %s: automatic restart held: every account is limited; the resume is typed at the first reset", s.ID)
	case err != nil:
		logClaudeAutoRestartSkip(s.ID, reason+": "+err.Error())
	}
}

func logClaudeAutoRestartSkip(id, reason string) {
	log.Printf("[terminal/claude-resume] session %s: claude exited — no automatic restart: %s; the pane stays at the shell and Restore resumes it", id, reason)
}

type claudeAutoRestartRecord struct {
	Starts         []time.Time `json:"starts,omitempty"`
	ExitedAt       time.Time   `json:"exitedAt,omitzero"`
	ConversationID string      `json:"conversationId,omitempty"`
	Reason         string      `json:"reason,omitempty"`
}

func (s *Session) autoRestartRecordLocked(now time.Time) *claudeAutoRestartRecord {
	rec := claudeAutoRestartRecord{Starts: recentAutoRestarts(s.claudeAR.starts, now)}
	rec.ExitedAt, rec.ConversationID, rec.Reason = s.keptAutoRestartDecisionLocked()
	if len(rec.Starts) == 0 && rec.ExitedAt.IsZero() {
		return nil
	}
	return &rec
}

func recentAutoRestarts(starts []time.Time, now time.Time) []time.Time {
	var out []time.Time
	for _, at := range starts {
		if now.Sub(at) < claudeAutoRestartPeriod {
			out = append(out, at)
		}
	}
	return out
}

func (s *Session) keptAutoRestartDecisionLocked() (time.Time, string, string) {
	ex := s.claudeExited
	if ex != nil {
		if !s.dormant && s.claudeAR.skipped && s.claudeAR.decidedAt.Equal(ex.at) {
			return ex.at, ex.conversationID, ex.reason
		}
		return time.Time{}, "", ""
	}
	if saved := s.claudeARSaved; saved != nil && (s.dormant || s.claudeARSavedLive) {
		return saved.ExitedAt, saved.ConversationID, saved.Reason
	}
	return time.Time{}, "", ""
}

func (s *Session) loadClaudeAutoRestart(sr sessionRecord) {
	rec := sr.ClaudeAutoRestart
	if rec == nil {
		return
	}
	now := claudeFailoverNow()
	for _, at := range rec.Starts {
		if now.Sub(at) < claudeAutoRestartPeriod {
			s.claudeAR.starts = append(s.claudeAR.starts, at)
		}
	}
	if n := len(s.claudeAR.starts); n > claudeAutoRestartMax {
		s.claudeAR.starts = s.claudeAR.starts[n-claudeAutoRestartMax:]
	}
	if !rec.ExitedAt.IsZero() {
		saved := *rec
		saved.Starts = nil
		s.claudeARSaved = &saved
	}
}

func (s *Session) takeSavedClaudeExitLocked() string {
	saved, live := s.claudeARSaved, s.claudeARSavedLive
	s.claudeARSaved, s.claudeARSavedLive = nil, false
	ex := s.claudeExited
	if saved == nil || !live || ex == nil || saved.ExitedAt.IsZero() || saved.ConversationID != ex.conversationID {
		return ""
	}
	ex.at, ex.reason = saved.ExitedAt, saved.Reason
	s.claudeAR.decidedAt, s.claudeAR.skipped = saved.ExitedAt, true
	return saved.Reason
}
