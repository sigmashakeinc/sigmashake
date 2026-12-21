package terminal

import (
	"errors"
	"log"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	claudeForceActionSwitch  = "switch"
	claudeForceActionRecheck = "recheck"
)

const claudeWaitReasonUnconfirmed = "unconfirmed"

const claudeSubagentsStoppedSentence = "Subagents were stopped by the account switch; re-dispatch the unfinished ones."

const (
	claudeDraftBackWindow = 2 * time.Minute
	claudeDraftBackSettle = 3 * time.Second
)

var ErrClaudeNoAutoWait = errors.New("terminal: no automatic account switch is waiting in this session")

func claudeForceAt(info ClaudeFailoverInfo) (at time.Time, action string) {
	grace := claudeLimitForceAfter()
	if info.WaitHeld {
		return claudeHeldForceAt(info, grace)
	}
	if !claudeCountdownRuns(info, grace) {
		return time.Time{}, ""
	}
	at = info.WaitSince.Add(grace)
	if info.WaitReason == claudeWaitReasonUnconfirmed {
		return at, claudeForceActionRecheck
	}
	if !info.LimitConfirmed || !info.ForceProvable {
		return time.Time{}, ""
	}
	return claudeShellGraceEnd(info, at), claudeForceActionSwitch
}

func claudeHeldForceAt(info ClaudeFailoverInfo, grace time.Duration) (time.Time, string) {
	if grace <= 0 || info.heldForceAt.IsZero() {
		return time.Time{}, ""
	}
	return info.heldForceAt, claudeForceActionSwitch
}

func claudeCountdownRuns(info ClaudeFailoverInfo, grace time.Duration) bool {
	return grace > 0 && info.WaitState != "" && !info.WaitSince.IsZero() && !info.WaitHeld && !info.WaitRelaunch
}

func claudeShellGraceEnd(info ClaudeFailoverInfo, at time.Time) time.Time {
	if info.shellOnlySince.IsZero() {
		return at
	}
	if shell := info.shellOnlySince.Add(claudeLimitShellGrace); shell.Before(at) {
		return shell
	}
	return at
}

func claudeNextCheckAt(info ClaudeFailoverInfo, now time.Time) time.Time {
	next := now.Add(claudeFailoverWaitRecheck)
	if at, _ := claudeForceAt(info); at.After(now) && at.Before(next) {
		next = at
	}
	return next
}

func (fo *claudeFailoverState) autoCancelledLocked(kind QuotaKind) bool {
	return kind != QuotaNone && !fo.limitEpisodeAt.IsZero() && fo.cancelledEpisode.Equal(fo.limitEpisodeAt)
}

func (s *Session) autoWaitLocked() bool {
	fo := &s.claudeFO
	return fo.info.WaitState != "" && fo.hold.target == "" && !fo.contWaiting && !fo.info.WaitRelaunch &&
		s.quotaKind == QuotaTokensExhausted
}

func (s *Session) CancelClaudeAutoWait() error {
	s.snapshotMu.Lock()
	fo := &s.claudeFO
	switch {
	case !s.autoWaitLocked():
		s.snapshotMu.Unlock()
		return ErrClaudeNoAutoWait
	case fo.running:
		s.snapshotMu.Unlock()
		return ErrClaudeSwitchBusy
	case fo.limitEpisodeAt.IsZero():
		s.snapshotMu.Unlock()
		return ErrClaudeNoAutoWait
	}
	fo.cancelledEpisode = fo.limitEpisodeAt
	fo.stopForceTimerLocked()
	fo.info.clearWait()
	fo.resetLogMemory()
	fo.clearForceRetry()
	fo.forceNow = false
	fo.retryable = false
	s.snapshotMu.Unlock()
	log.Printf("[terminal/claude-failover] session %s: the operator cancelled the automatic switch for this limit; the countdown ended and the pane keeps its account", s.ID)
	return nil
}

func (s *Session) SwitchClaudeNow() error {
	s.snapshotMu.Lock()
	fo := &s.claudeFO
	switch {
	case !s.autoWaitLocked() || s.claudeFailoverBlockLocked() != "" || fo.autoCancelledLocked(s.quotaKind) || !fo.switchNowPossibleLocked():
		s.snapshotMu.Unlock()
		return ErrClaudeNoAutoWait
	case fo.running:
		s.snapshotMu.Unlock()
		return ErrClaudeSwitchBusy
	}
	fo.running, fo.forceNow = true, true
	s.snapshotMu.Unlock()
	log.Printf("[terminal/claude-failover] session %s: the operator asked to switch now; the countdown ends", s.ID)
	claudeFailoverStart(s)
	return nil
}

func (fo *claudeFailoverState) switchNowPossibleLocked() bool {
	return fo.info.WaitReason == claudeWaitReasonUnconfirmed || fo.info.ForceProvable
}

func (s *Session) noteClaudeUnprovenLocked(now time.Time, current string) (started, ended bool) {
	fo := &s.claudeFO
	if fo.info.WaitState != "" && fo.info.WaitReason == claudeWaitReasonUnconfirmed {
		if at, _ := claudeForceAt(fo.info); now.Before(at) && !fo.forceNow {
			return false, false
		}
		fo.stopForceTimerLocked()
		fo.info.clearWait()
		fo.resetLogMemory()
		return false, true
	}
	fo.openLimitEpisodeLocked(now)
	if claudeLimitForceAfter() <= 0 || fo.info.WaitState != "" || fo.contWaiting || fo.hold.target != "" ||
		fo.recheckEpisode.Equal(fo.limitEpisodeAt) {
		return false, false
	}
	fo.recheckEpisode = fo.limitEpisodeAt
	fo.info.WaitState = claudeWaitStateText(claudeWaitReasonUnconfirmed)
	fo.info.WaitSince = now
	fo.info.WaitTarget, fo.info.WaitFrom = "", current
	fo.info.WaitReason, fo.info.WaitBgTasks, fo.info.LimitConfirmed, fo.info.WaitRelaunch = claudeWaitReasonUnconfirmed, 0, false, false
	fo.info.WaitNextAt = claudeNextCheckAt(fo.info, now)
	s.armClaudeForceTimerLocked(now)
	return true, false
}

func (fo *claudeFailoverState) promoteClaudeUnprovenLocked() {
	if fo.info.WaitState != "" && fo.info.WaitReason == claudeWaitReasonUnconfirmed {
		fo.info.LimitConfirmed, fo.info.WaitReason = true, claudeWaitReasonBusy
		fo.info.WaitState = claudeWaitStateText(claudeWaitReasonBusy)
	}
}

func (s *Session) logClaudeCountdown(current, target, action string, forceAt time.Time) {
	to := "no target"
	if target != "" {
		to = "target " + target
	} else if action == claudeForceActionRecheck {
		to = "no switch is planned yet because the limit is not confirmed"
	}
	log.Printf("[terminal/claude-failover] session %s: countdown started on account %s (%s): action %s at %s", s.ID, current, to, action, forceAt.UTC().Format(time.RFC3339))
}

var claudeHoldPhrases = map[string]string{
	claudeWaitReasonBgTasks:        "background work",
	claudeWaitReasonForegroundTool: "a background shell task",
	claudeWaitReasonDialog:         "a dialog",
	claudeWaitReasonInputBox:       "the input box",
	claudeWaitReasonOSUnverified:   "an idle state that this OS can not prove",
	claudeWaitReasonQueuedMessage:  "a queued message",
}

func claudeHoldPhrase(reason string) string {
	if p, ok := claudeHoldPhrases[reason]; ok {
		return p
	}
	return "a state that holds the switch"
}

type claudeDraftBack struct {
	text  string
	at    time.Time
	since time.Time
}

func (s *Session) claudeForceDraft() string {
	screen, ok := claudeScreenFresh(s)
	var parts []string
	if ok {
		if q := claudeQueuedText(screen); q != "" {
			parts = append(parts, q)
		} else if claudeQueuedMessage(screen) {
			log.Printf("[terminal/claude-failover] session %s: a queued message could not be kept: its text is not on the screen (or it holds a placeholder of Claude Code for pasted text or an image); the forced switch goes on", s.ID)
		}
	}
	class, _ := s.claudeInputBoxClassOf(screen, ok)
	if class == claudeBoxClassDraft || class == claudeBoxClassQueued {
		cols, _ := s.Size()
		text := claudeDraftText(screen, int(cols))
		if text == "" && !claudeBoxHintOnly(strings.Split(screen, "\n")) && strings.TrimSpace(analyzeScreen(screen).Draft) != "" {
			log.Printf("[terminal/claude-failover] session %s: a draft could not be kept: it holds a placeholder of Claude Code for pasted text or an image; the forced switch goes on", s.ID)
		}
		if text != "" {
			parts = append(parts, text)
		}
	}
	return strings.Join(parts, "\n")
}

var claudeDraftPlaceholderRe = lazyRe(`\[(?:Pasted text|Image) #\d+`)

const claudeDraftWrapSlack = 3

func claudeDraftText(screen string, cols int) string {
	lines := strings.Split(screen, "\n")
	if claudeBoxHintOnly(lines) {
		return ""
	}
	rows := wdDraftRawRows(lines)
	var b strings.Builder
	for i, r := range rows {
		if i > 0 {
			word := r.text
			if f := strings.Fields(r.text); len(f) > 0 {
				word = f[0]
			}
			if cols > 0 && rows[i-1].width+1+utf8.RuneCountInString(word) > cols-claudeDraftWrapSlack {
				b.WriteByte(' ')
			} else {
				b.WriteByte('\n')
			}
		}
		b.WriteString(r.text)
	}
	text := strings.TrimSpace(b.String())
	if claudeDraftPlaceholderRe().MatchString(text) {
		return ""
	}
	return text
}

func (s *Session) claudeForceHidesDraft(hold string) bool {
	return hold == claudeWaitReasonInputBox && claudeRateLimitMenuNow(s)
}

func (s *Session) claudeForceKeepDraft(hold string) string {
	if s.claudeForceHidesDraft(hold) {
		if err := s.sendEsc(); err == nil {
			sleepFunc(claudeInterruptSpacing)
		}
	}
	if draft := s.claudeForceDraft(); draft != "" {
		return draft
	}
	switch class, _ := s.claudeInputBoxClass(); class {
	case claudeBoxClassNoBox, claudeBoxClassMenu, claudeBoxClassMenuDraft, claudeBoxClassFaintPending:
		if hold == claudeWaitReasonInputBox || s.OperatorTextPending() {
			log.Printf("[terminal/claude-failover] session %s: a draft could not be kept: the input box cannot be read (class %s); the forced switch goes on", s.ID, class)
		}
	}
	return ""
}

func (s *Session) armClaudeDraftBack(stop *claudeLimitStop) {
	s.snapshotMu.Lock()
	s.claudeFO.forceDraft = ""
	if stop == nil || stop.draft == "" {
		s.snapshotMu.Unlock()
		return
	}
	s.claudeFO.draftBack = claudeDraftBack{text: stop.draft, at: claudeFailoverNow(), since: time.Now()}
	s.snapshotMu.Unlock()
}

func claudeDraftPayload(text string) []byte {
	text = strings.Map(func(r rune) rune {
		if r == '\n' || (r >= 0x20 && r != 0x7f && (r < 0x80 || r > 0x9f)) {
			return r
		}
		return -1
	}, text)
	out := append([]byte(nil), bracketedPasteStart...)
	out = append(out, text...)
	return append(out, bracketedPasteEnd...)
}

func (s *Session) restoreClaudeDraft(now time.Time) {
	s.snapshotMu.Lock()
	d, busy := s.claudeFO.draftBack, s.claudeFO.running
	s.snapshotMu.Unlock()
	if d.text == "" || busy {
		return
	}
	if now.Sub(d.at) > claudeDraftBackWindow {
		s.endClaudeDraftBack(d, "the resumed claude showed no empty input box in time; the draft is not put back")
		return
	}
	screen, ok := claudeScreenFresh(s)
	if !ok {
		return
	}
	if claudeInputBox(screen) != claudeInputEmpty {
		if cols, _ := s.Size(); claudeBoxHoldsOtherDraft(s, screen, int(cols), d.text) {
			s.endClaudeDraftBack(d, "a person typed after the switch; the draft is not put back")
		}
		return
	}
	err := s.WriteAcceptKeySince(claudeDraftPayload(d.text), claudeDraftBackSettle, d.since)
	switch {
	case acceptPersonBlocked(err):
		s.endClaudeDraftBack(d, "a person typed after the switch; the draft is not put back")
	case errors.Is(err, ErrAcceptBlocked):
	case err != nil:
		s.endClaudeDraftBack(d, "the write failed; the draft is not put back")
	default:
		s.markRestoredDraft()
		s.endClaudeDraftBack(d, "the draft of the person was put back into the input box (no Enter)")
	}
}

func (s *Session) markRestoredDraft() {
	s.snapshotMu.Lock()
	s.noteOperatorBytesLocked(now(), true, false)
	s.snapshotMu.Unlock()
}

func claudeBoxHoldsOtherDraft(s *Session, screen string, cols int, kept string) bool {
	class, _ := s.claudeInputBoxClassOf(screen, true)
	return class == claudeBoxClassDraft && !claudeSameDraftWords(claudeDraftText(screen, cols), kept)
}

func claudeSameDraftWords(a, b string) bool {
	return strings.Join(strings.Fields(a), " ") == strings.Join(strings.Fields(b), " ")
}

func (s *Session) endClaudeDraftBack(d claudeDraftBack, why string) {
	s.snapshotMu.Lock()
	if s.claudeFO.draftBack == d {
		s.claudeFO.draftBack = claudeDraftBack{}
	}
	s.snapshotMu.Unlock()
	log.Printf("[terminal/claude-failover] session %s: %s", s.ID, why)
}

func claudeSubagentsNow(s *Session) bool {
	if hs, ok := claudeHookLookup(s.ID); ok && len(hs.liveSubagents) > 0 {
		return true
	}
	screen, ok := claudeScreenFresh(s)
	if !ok {
		return false
	}
	row, paused := claudeLimitPausedOnScreen(screen)
	return (paused && !claudePausedGoalRow(row)) || claudeWaitsForBackgroundAgents(screen)
}

type claudeResumeLines struct {
	plain, stopped, sub, stoppedSub string
}

func (l claudeResumeLines) typed(stop *claudeLimitStop) string {
	if stop == nil {
		return l.plain
	}
	stopped := stop.manual && stop.stopped
	switch {
	case stop.subagents && stopped && l.stoppedSub != "":
		return l.stoppedSub
	case stop.subagents && l.sub != "":
		return l.sub
	case stopped && l.stopped != "":
		return l.stopped
	}
	return l.plain
}

var claudeAfterFunc = func(d time.Duration, f func()) (stop func()) {
	t := time.AfterFunc(d, f)
	return func() { t.Stop() }
}

func (s *Session) armClaudeForceTimerLocked(now time.Time) {
	at, _ := claudeForceAt(s.claudeFO.info)
	s.armClaudeTimerAtLocked(at, now)
	if fo := &s.claudeFO; fo.forceStop != nil && fo.forceTimerAt.Equal(at) {
		fo.forceTimerHold = false
	}
}

func (s *Session) armClaudeTimerAtLocked(at, now time.Time) {
	fo := &s.claudeFO
	if fo.forceStop != nil && at.Equal(fo.forceTimerAt) {
		return
	}
	fo.stopForceTimerLocked()
	if d := at.Sub(now); !at.IsZero() && d > 0 {
		fo.forceTimerAt = at
		fo.forceStop = claudeAfterFunc(d, s.claudeForceTimerFired)
	}
}

func (s *Session) claudeForceTimerFired() {
	if s.claudePaneClosed() {
		return
	}
	s.noteLimitTexts()
	now := claudeFailoverNow()
	s.runDueSwitchHold(now)
	s.retryClaudeFailover(now)
	s.rearmHeldForceTimerAfterFire(now)
}

func (s *Session) rearmHeldForceTimerAfterFire(now time.Time) {
	s.snapshotMu.Lock()
	defer s.snapshotMu.Unlock()
	if s.claudeFO.hold.target != "" {
		s.armHeldForceTimerLocked(now)
	}
}

func (s *Session) claudePaneClosed() bool {
	s.mu.Lock()
	killed, hub := s.killed, s.hub
	s.mu.Unlock()
	return killed || (hub != nil && hub.Get(s.ID) != s)
}

func (fo *claudeFailoverState) stopForceTimerLocked() {
	if fo.forceStop != nil {
		fo.forceStop()
	}
	fo.forceStop, fo.forceTimerAt, fo.forceTimerHold = nil, time.Time{}, false
}

func (fo *claudeFailoverState) stopHeldForceTimerLocked() {
	if fo.forceTimerHold {
		fo.stopForceTimerLocked()
	}
}

func SetClaudeFailoverStartForTest(fn func(*Session)) (restore func()) {
	prev := claudeFailoverStart
	claudeFailoverStart = fn
	return func() { claudeFailoverStart = prev }
}
