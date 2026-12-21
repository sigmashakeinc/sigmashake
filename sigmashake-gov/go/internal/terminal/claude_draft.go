package terminal

import (
	"log"
	"regexp"
	"strings"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/chatbridge"
)

const (
	claudeScreenPeekBytes = 64 << 10
	claudeScreenMinRows   = 24
)

var claudeScreenFresh = readClaudeScreen

func readClaudeScreen(s *Session) (screen string, ok bool) {
	screen, _, ok = readClaudeScreenFaint(s)
	return screen, ok
}

var claudeScreenFaintFresh = readClaudeScreenFaint

func readClaudeScreenFaint(s *Session) (screen string, faint []int, ok bool) {
	tail, _ := s.Peek(claudeScreenPeekBytes)
	if len(tail) == 0 {
		return "", nil, false
	}
	cols, rows := s.Size()
	screen, faint = renderClaudeScreenFaint(string(tail), int(cols), int(rows))
	return screen, faint, true
}

func renderClaudeScreen(raw string, cols, rows int) string {
	screen, _ := renderClaudeScreenFaint(raw, cols, rows)
	return screen
}

func renderClaudeScreenFaint(raw string, cols, rows int) (screen string, faint []int) {
	return chatbridge.RenderScreenInputKeepFaint(raw, cols, rows, max(rows, claudeScreenMinRows), claudeIsQueuedHint)
}

func claudeIsQueuedHint(text string) bool {
	return squashSpaces(strings.ToLower(text)) == claudeQueuedHint
}

type claudeInputState int

const (
	claudeInputNoBox claudeInputState = iota
	claudeInputEmpty
	claudeInputDraft
)

func claudeInputBox(screen string) claudeInputState {
	lines := strings.Split(screen, "\n")
	i := claudeLastBoxPrompt(lines)
	if i < 0 {
		return claudeInputNoBox
	}
	rest, _ := claudePromptText(lines[i])
	return claudeInputBoxAt(lines, i, rest)
}

func claudeLastBoxPrompt(lines []string) int {
	for i := len(lines) - 1; i >= 1; i-- {
		if _, isPrompt := claudePromptText(lines[i]); isPrompt && isClaudeRule(lines[i-1]) {
			return i
		}
	}
	return -1
}

func claudeInputBoxAt(lines []string, i int, rest string) claudeInputState {
	if claudeRuleClosesBoxAbove(lines, i-1) {
		return claudeInputNoBox
	}
	if !claudeBelowBoxIsFooter(lines[i+1:]) {
		return claudeInputNoBox
	}
	if rest != "" {
		return claudeInputDraft
	}
	for _, l := range lines[i+1:] {
		if isClaudeRule(l) {
			break
		}
		if claudeBoxText(l) != "" {
			return claudeInputDraft
		}
	}
	return claudeInputEmpty
}

func claudeRuleClosesBoxAbove(lines []string, r int) bool {
	for k := r - 1; k >= 0; k-- {
		if !isClaudeRule(lines[k]) {
			continue
		}
		if k+1 >= r {
			return false
		}
		_, prompt := claudePromptText(lines[k+1])
		return prompt
	}
	return false
}

func claudeBelowBoxIsFooter(below []string) bool {
	k := 0
	for k < len(below) && !isClaudeRule(below[k]) {
		k++
	}
	if k == len(below) {
		return true
	}
	for _, l := range below[k+1:] {
		if isClaudeRule(l) || claudeDialogShapeLine(l) {
			return false
		}
	}
	return true
}

const claudeQueuedHint = "press up to edit queued messages"

func claudeQueuedMessage(screen string) bool {
	lines := strings.Split(screen, "\n")
	return claudeQueuedHintShown(lines) || claudeQueuedRows(lines)
}

func claudeQueuedHintShown(lines []string) bool {
	if claudeBoxHintOnly(lines) {
		return true
	}
	seen := 0
	for i := claudeLastBoxPrompt(lines); i >= 0 && i < len(lines) && seen < claudeScreenStatusLines; i++ {
		t := squashSpaces(strings.ToLower(lines[i]))
		if t == "" {
			continue
		}
		seen++
		if strings.Contains(t, claudeQueuedHint) {
			return true
		}
	}
	return false
}

func claudeBoxHintOnly(lines []string) bool {
	var parts []string
	for _, r := range wdDraftRawRows(lines) {
		if r.text != "" {
			parts = append(parts, r.text)
		}
	}
	if len(parts) < 2 {
		return false
	}
	return claudeIsQueuedHint(strings.Join(parts, " ")) || claudeIsQueuedHint(strings.Join(parts, ""))
}

var claudeTurnSpinner = lazyRe(`^[✻✶✳✢✽✺✹·*]\s*\S.*…`)

func claudeTurnLine(t string) bool {
	return strings.Contains(strings.ToLower(t), "esc to interrupt") || claudeTurnSpinner().MatchString(t)
}

func claudeQueuedGlyphRow(t string) bool {
	if _, prompt := claudePromptText(t); prompt {
		return true
	}
	return strings.HasPrefix(t, "!")
}

func claudeQueuedRows(lines []string) bool {
	msgs, _ := claudeQueuedRowTexts(lines)
	return len(msgs) > 0
}

func claudeQueuedRowTexts(lines []string) (msgs []string, ok bool) {
	rule := -1
	if p := claudeLastBoxPrompt(lines); p >= 0 {
		rule = p - 1
	}
	var rev []string
	turn := false
	for j := rule - 1; j >= 0 && !turn; j-- {
		var ok bool
		rev, j, turn, ok = claudeQueuedStep(lines, j, rev)
		if !ok {
			return nil, false
		}
	}
	if !turn || len(rev) == 0 {
		return nil, false
	}
	for i := len(rev) - 1; i >= 0; i-- {
		msgs = append(msgs, rev[i])
	}
	return msgs, true
}

func claudeQueuedStep(lines []string, j int, rev []string) (out []string, next int, turn, ok bool) {
	t := claudeBoxText(lines[j])
	switch {
	case t == "":
		return rev, j, false, true
	case claudeQueuedGlyphRow(t):
		return append(rev, claudeQueuedMessageText(lines[j:j+1])), j, false, true
	case claudeTurnLine(t):
		return rev, j, true, true
	}
	if g := claudeContinuationGlyph(lines, j); g >= 0 {
		return append(rev, claudeQueuedMessageText(lines[g:j+1])), g, false, true
	}
	tail, joined := claudeTurnTail(lines, j)
	return rev, j, joined, tail
}

func claudeTurnTail(lines []string, j int) (tail, joined bool) {
	if j < 1 {
		return false, false
	}
	prev, t := claudeBoxText(lines[j-1]), claudeBoxText(lines[j])
	if prev == "" || t == "" {
		return false, false
	}
	if strings.LastIndex(prev, "(") <= strings.LastIndex(prev, ")") || !strings.Contains(t, ")") {
		return false, false
	}
	if claudeTurnLine(prev) {
		return true, false
	}
	if claudeTurnLine(prev+" "+t) || claudeTurnLine(prev+t) {
		return true, true
	}
	return false, false
}

func claudeQueuedMessageText(rows []string) string {
	parts := make([]string, 0, len(rows))
	for i, r := range rows {
		t := claudeBoxText(r)
		if i == 0 {
			if rest, prompt := claudePromptText(t); prompt {
				t = rest
			}
		}
		if t != "" {
			parts = append(parts, t)
		}
	}
	return strings.Join(parts, " ")
}

func claudeQueuedText(screen string) string {
	msgs, ok := claudeQueuedRowTexts(strings.Split(screen, "\n"))
	if !ok {
		return ""
	}
	text := strings.TrimSpace(strings.Join(msgs, "\n"))
	if claudeDraftPlaceholderRe().MatchString(text) {
		return ""
	}
	return text
}

func claudeContinuationGlyph(lines []string, j int) int {
	for g := j - 1; g >= 0; g-- {
		u := claudeBoxText(lines[g])
		if claudeQueuedGlyphRow(u) {
			return g
		}
		if u == "" || claudeTurnLine(u) {
			return -1
		}
	}
	return -1
}

func claudeQueuedMessageNow(s *Session) bool {
	screen, ok := claudeScreenFresh(s)
	return ok && claudeQueuedMessage(screen)
}

var claudeFooterTokens = []string{
	"for shortcuts", "esc to interrupt", "shift+tab", "to cycle", "ctrl+", "ctrl-",
	"context left", "auto-compact", "for bash mode", "for newline", "accept edits",
	"plan mode", "bypass permissions", "auto-update", "tokens",
}

func claudeDialogShapeLine(line string) bool {
	t := claudeBoxText(line)
	if t == "" {
		return false
	}
	_, prompt := claudePromptText(t)
	return prompt || strings.HasPrefix(t, "!") || claudeMenuOption().MatchString(t)
}

var claudeMenuOption = lazyRe(`^\d+[.)]\s`)

func claudeBoxText(line string) string {
	t := strings.TrimSpace(line)
	t = strings.TrimSpace(strings.TrimPrefix(t, "│"))
	return strings.TrimSpace(strings.TrimSuffix(t, "│"))
}

func isClaudeRule(line string) bool {
	t := strings.TrimSpace(line)
	for _, g := range []string{"─", "━", "╭", "╰"} {
		if strings.HasPrefix(t, g) {
			return true
		}
	}
	return false
}

func claudePromptText(line string) (rest string, ok bool) {
	t := claudeBoxText(line)
	for _, g := range []string{"❯", "›", ">"} {
		if after, found := strings.CutPrefix(t, g); found {
			after = strings.TrimSpace(after)
			if claudeIsQueuedHint(after) {
				after = ""
			}
			return after, true
		}
	}
	return "", false
}

func ClaudeScreen(s *Session) (screen string, ok bool) { return claudeScreenFresh(s) }

func ClaudePromptEmpty(screen string) bool { return claudeInputBox(screen) == claudeInputEmpty }

func claudeInputDeferred(s *Session) bool {
	screen, ok := claudeScreenFresh(s)
	return !ok || claudeInputBox(screen) != claudeInputEmpty
}

func claudeInputDeferredFor(s *Session, stop *claudeLimitStop) bool {
	return claudeInputDeferredForRoute(s, stop, claudeExitPlain)
}

type claudeExitRoute int

const (
	claudeExitPlain claudeExitRoute = iota
	claudeExitLimit
)

func claudeInputDeferredForRoute(s *Session, stop *claudeLimitStop, route claudeExitRoute) bool {
	if stop == nil {
		if route == claudeExitLimit {
			if screen, ok := claudeScreenFresh(s); ok && s.claudeLimitPrefillOnly(screen) {
				return false
			}
		}
		return claudeInputDeferred(s)
	}
	return s.claudeInputDeferredStop()
}

func (s *Session) claudeInputDeferredStop() bool { return s.claudeInputDeferredStopRead(nil) }

func (s *Session) claudeInputDeferredStopRead(class *string) bool {
	screen, ok := claudeScreenFresh(s)
	if class != nil {
		*class, _ = s.claudeInputBoxClassOf(screen, ok)
	}
	if ok && claudeRateLimitMenuOpen(screen) {
		return s.claudeMenuMayHideDraft()
	}
	if ok && s.claudeLimitPrefillOnly(screen) {
		return false
	}
	if !ok || claudeInputBox(screen) != claudeInputEmpty {
		return true
	}
	return s.claudeEmptyBoxHidesFaintText()
}

const claudeFaintGuardWindow = operatorBusySettle + snapshotInterval

func (s *Session) claudeEmptyBoxHidesFaintText() bool {
	return s.claudeFaintGuardHold() > 0
}

func (s *Session) claudeFaintGuardHold() time.Duration {
	screen, faint, ok := claudeScreenFaintFresh(s)
	return s.claudeFaintGuardHoldOf(screen, faint, ok)
}

func (s *Session) claudeFaintGuardHoldOf(screen string, faint []int, ok bool) time.Duration {
	rem := s.operatorTextGuardLeft()
	if rem <= 0 || !ok || !claudeInputBoxShapeOf(screen, faint).droppedFaint() {
		return 0
	}
	return rem
}

func (s *Session) operatorTextRecent() bool { return s.operatorTextGuardLeft() > 0 }

func (s *Session) operatorTextGuardLeft() time.Duration {
	s.snapshotMu.Lock()
	defer s.snapshotMu.Unlock()
	if !s.operatorDraftPending {
		return 0
	}
	last := s.operatorTextAt
	if s.operatorKeyAt.After(last) {
		last = s.operatorKeyAt
	}
	if last.IsZero() {
		return 0
	}
	return min(claudeFaintGuardWindow-now().Sub(last), claudeFaintGuardWindow)
}

func (s *Session) claudeMenuMayHideDraft() bool {
	return s.OperatorTextPending()
}

const claudeAutoContinuePrefill = "continue"

var claudeAutoContinueHintRe = lazyRe(`press.{0,6}tocontinueafterreset`)

func claudeAutoContinueHint(screen string) bool {
	return claudeAutoContinueHintRe().MatchString(claudeBelowNewestBanner(screen, claudeBannerAnchorLines))
}

var (
	claudeSelfResumeArmedRe = lazyRe(`continuingautomatically.{0,60}esctocancel|continuingshortly.{0,60}esctocancel|willcontinueautomatically.{0,200}pressesctocancelthewait`)
	claudeSelfResumeEndedRe = lazyRe(`automaticcontinue(?:.{0,40}?cancell?ed|wasturnedoff|stopped|didnotrun)|yourusagelimithasreset|usagelimithasreset.{0,4}pressentertocontinue`)
)

var (
	claudeSelfResumeFiredRe = lazyRe(`usagelimitreset.{0,4}continuingautomatically|usagelimitavailableagain.{0,4}continuingnow`)
	claudeSelfResumeStaleRe = lazyRe(`yourusagelimithasreset|usagelimithasreset.{0,4}pressentertocontinue`)
)

func claudeSelfResumeFired(screen string) bool {
	return claudeSelfResumeFiredRe().MatchString(claudeBelowNewestBanner(screen, claudeBannerAnchorLines))
}

func claudeSelfResumeStale(screen string) bool {
	return claudeSelfResumeStaleRe().MatchString(claudeBelowNewestBanner(screen, claudeBannerAnchorLines))
}

const claudeSelfResumeLines = 24

func claudeSelfResumeArmed(screen string) bool {
	n, found := claudeBelowNewestBannerFound(screen, claudeBannerAnchorLines)
	if !found {
		n = claudeLimitRegionWhole(screen)
	}
	return claudeSelfResumeArmedIn(n)
}

func claudeSelfResumeArmedIn(n string) bool {
	armed := claudeSelfResumeArmedRe().FindAllStringIndex(n, -1)
	if len(armed) == 0 {
		return false
	}
	last := armed[len(armed)-1][0]
	for _, re := range [...]func() *regexp.Regexp{claudeSelfResumeEndedRe, claudeSelfResumeFiredRe} {
		if ended := re().FindAllStringIndex(n, -1); len(ended) > 0 && ended[len(ended)-1][0] > last {
			return false
		}
	}
	return true
}

func (s *Session) claudeLimitPrefillOnly(screen string) bool {
	if claudeInputBox(screen) != claudeInputDraft || strings.TrimSpace(analyzeScreen(screen).Draft) != claudeAutoContinuePrefill {
		return false
	}
	visible := claudeAutoContinueHint(screen) || claudeSelfResumeStale(screen)
	s.snapshotMu.Lock()
	defer s.snapshotMu.Unlock()
	fo := &s.claudeFO
	if !visible && !(fo.limitTextsLatchedLocked() && (fo.contHintSeen || fo.contStaleSeen)) {
		return false
	}
	base := fo.limitEpisodeAt
	return !base.IsZero() && !s.operatorKeyAt.After(base)
}

func (fo *claudeFailoverState) episodeAnchorLocked() time.Time { return fo.limitEpisodeAt }

func (fo *claudeFailoverState) episodeOpenLocked() bool { return !fo.limitEpisodeAt.IsZero() }

func (fo *claudeFailoverState) openLimitEpisodeLocked(now time.Time) {
	if !fo.limitEpisodeAt.IsZero() || now.IsZero() {
		return
	}
	fo.limitEpisodeAt = now
	fo.clearLimitTextsLocked()
}

func (s *Session) reanchorOnNewLimit(store *ClaudeAccountStore, now time.Time, fromRun bool) {
	claudeReanchorLook(s, fromRun)
	fo := &s.claudeFO
	if !s.reanchorOnNewLimitPending() {
		return
	}
	hs, hooked := claudeHookLookup(s.ID)
	sid := s.reanchorOnNewLimitSessionID()
	var tr claudeTranscriptStampOf
	trPath, trOK := "", false
	if !hooked {
		tr, trPath, trOK = claudeTranscriptStamp(store.claudeHome, sid)
	}
	base := claudeLookStamp{hookTs: hs.lastTsMs, hooked: hooked, transcript: tr, transcriptOK: trOK, sid: sid}
	snap := s.reanchorOnNewLimitSnapshot(now, fromRun, base)
	if snap.skip() {
		return
	}
	claudeReanchorLooked(s)
	newKey, screenOK := reanchorOnNewLimitBanner(s, now)
	scan, turnInTranscript := reanchorOnNewLimitTranscript(store, snap, base, trPath)
	why := s.reanchorOnNewLimitProof(store, now, snap, newKey, turnInTranscript)
	s.snapshotMu.Lock()
	defer s.snapshotMu.Unlock()
	if scan.valid {
		fo.turnScan = scan
	}
	if reanchorOnNewLimitStaleLocked(fo, snap, fromRun) {
		return
	}
	if screenOK {
		fo.lookStamp, fo.lookAt = snap.stamp, now
	}
	claudeReanchorCommitted(s)
	if why == "" {
		reanchorOnNewLimitNoProofLocked(fo, newKey)
		return
	}
	s.reanchorOnNewLimitRestartLocked(snap, newKey, why)
}

type claudeReanchorSnap struct {
	anchor, latchAt, completed time.Time
	epKey, acct                string
	idle, same                 bool
	stamp                      claudeLookStamp
	cached                     claudeTurnScan
}

func (c claudeReanchorSnap) skip() bool {
	return c.anchor.IsZero() || !c.idle || !c.latchAt.After(c.anchor) || c.same
}

func (s *Session) reanchorOnNewLimitPending() bool {
	s.snapshotMu.Lock()
	fo := &s.claudeFO
	pending := !fo.limitEpisodeAt.IsZero() && fo.lastLatchAt.After(fo.limitEpisodeAt)
	s.snapshotMu.Unlock()
	return pending
}

func (s *Session) reanchorOnNewLimitSessionID() string {
	s.snapshotMu.Lock()
	sid := s.AgentSessionID
	s.snapshotMu.Unlock()
	return sid
}

func (s *Session) reanchorOnNewLimitSnapshot(now time.Time, fromRun bool, base claudeLookStamp) claudeReanchorSnap {
	s.snapshotMu.Lock()
	defer s.snapshotMu.Unlock()
	fo := &s.claudeFO
	var c claudeReanchorSnap
	var resetAt time.Time
	c.anchor, c.latchAt, c.epKey, resetAt = fo.limitEpisodeAt, fo.lastLatchAt, fo.episodeBannerKey, fo.episodeResetAt
	c.idle = !fo.debtOwedLocked() && fo.info.WaitState == "" && (fromRun || !fo.running)
	c.acct, c.completed = s.effectiveClaudeAccountLocked(), fo.turnCompletedAt
	c.stamp = base
	c.stamp.anchor, c.stamp.latchAt, c.stamp.turnSeen, c.stamp.turnDone = c.anchor, c.latchAt, fo.turnSeenAt, c.completed
	c.stamp.resetPassed = !resetAt.IsZero() && now.After(resetAt)
	c.stamp.output = s.lastOutput
	quiet := c.stamp
	quiet.output = fo.lookStamp.output
	c.same = !fromRun && (fo.lookStamp == c.stamp || (fo.lookStamp == quiet && now.Sub(fo.lookAt) < claudeOutputLookEvery))
	c.cached = fo.turnScan
	return c
}

func reanchorOnNewLimitBanner(s *Session, now time.Time) (newKey string, screenOK bool) {
	screen, screenOK := claudeScreenFresh(s)
	if screenOK {
		newKey = claudeBannerWindowKey(screen, now)
	}
	return newKey, screenOK
}

func reanchorOnNewLimitTranscript(store *ClaudeAccountStore, snap claudeReanchorSnap, base claudeLookStamp, trPath string) (scan claudeTurnScan, turnInTranscript bool) {
	sid, tr, anchor, cached := base.sid, base.transcript, snap.anchor, snap.cached
	scan = claudeTurnScan{anchor: anchor, sid: sid, stamp: tr}
	if !base.hooked && base.transcriptOK {
		if cached.valid && cached.anchor.Equal(anchor) && cached.sid == sid && cached.stamp == tr {
			turnInTranscript = cached.found
		} else {
			found, complete := claudeTranscriptTurnAfterPath(store.claudeHome, sid, trPath, anchor)
			turnInTranscript = found && complete
			scan.found, scan.valid = turnInTranscript, complete
		}
	}
	return scan, turnInTranscript
}

func (s *Session) reanchorOnNewLimitProof(store *ClaudeAccountStore, now time.Time, snap claudeReanchorSnap, newKey string, turnInTranscript bool) string {
	switch {
	case newKey != "" && snap.epKey != "" && claudeBannerWindowsDiffer(newKey, snap.epKey):
		return claudeReanchorP1
	case s.reanchorOnNewLimitTurnEnded(snap, turnInTranscript):
		return claudeReanchorP2
	case snap.stamp.resetPassed && claudeAccountAvailableNow(store, snap.acct, now):
		return claudeReanchorP3
	}
	return ""
}

func (s *Session) reanchorOnNewLimitTurnEnded(snap claudeReanchorSnap, turnInTranscript bool) bool {
	hooked := snap.stamp.hooked
	return snap.completed.After(snap.anchor) ||
		(hooked && claudeHookTurnEndedAfter(s.ID, snap.anchor, claudeSessionStateFresh(s))) ||
		(!hooked && turnInTranscript)
}

func reanchorOnNewLimitStaleLocked(fo *claudeFailoverState, snap claudeReanchorSnap, fromRun bool) bool {
	if !fo.limitEpisodeAt.Equal(snap.anchor) || !fo.lastLatchAt.Equal(snap.latchAt) || fo.episodeBannerKey != snap.epKey {
		return true
	}
	return fo.debtOwedLocked() || fo.info.WaitState != "" || (!fromRun && fo.running)
}

func reanchorOnNewLimitNoProofLocked(fo *claudeFailoverState, newKey string) {
	if fo.episodeBannerKey == "" && newKey != "" {
		fo.episodeBannerKey = newKey
	}
}

func (s *Session) reanchorOnNewLimitRestartLocked(snap claudeReanchorSnap, newKey, why string) {
	fo := &s.claudeFO
	latchAt, epKey := snap.latchAt, snap.epKey
	keepNotice := why == claudeReanchorP3 && !fo.waitNoticeAt.IsZero() && !claudeBannerWindowsDiffer(epKey, newKey)
	keepTexts := fo.limitTextsLatchedLocked() && why == claudeReanchorP1 && claudeBannerWindowsSame(fo.contTextKey, newKey)
	saved := *fo
	fo.endLimitEpisodeLocked()
	fo.openLimitEpisodeLocked(latchAt)
	fo.lastLatchAt, fo.episodeBannerKey, fo.confirmedAt = latchAt, newKey, time.Time{}
	if keepTexts {
		fo.contTextBase, fo.contTextKey = latchAt, saved.contTextKey
		fo.contBannerSeen, fo.contHintSeen, fo.contStaleSeen = saved.contBannerSeen, saved.contHintSeen, saved.contStaleSeen
		fo.contFiredSeen, fo.contArmedSeen, fo.contEndedSeen = saved.contFiredSeen, saved.contArmedSeen, saved.contEndedSeen
	}
	if keepNotice {
		fo.waitNoticeAt, fo.waitNoticeIdleSeen = saved.waitNoticeAt, saved.waitNoticeIdleSeen
		fo.waitNoticeScan, fo.waitNoticeScanned = saved.waitNoticeScan, saved.waitNoticeScanned
	}
	log.Printf("[terminal/claude-failover] session %s: a new limit episode at the latch of %s: %s", s.ID, latchAt.Format(time.RFC3339), why)
}

const (
	claudeReanchorP1 = "the banner names another reset (another limit window)"
	claudeReanchorP2 = "a turn began after the limit began and ran to its end"
	claudeReanchorP3 = "the reset of the limit passed and the account is available"
)

type claudeLookStamp struct {
	anchor, latchAt, turnSeen, turnDone, output time.Time
	hookTs                                      int64
	hooked, resetPassed, transcriptOK           bool
	transcript                                  claudeTranscriptStampOf
	sid                                         string
}

const claudeOutputLookEvery = 30 * time.Second

type claudeTurnScan struct {
	anchor       time.Time
	sid          string
	stamp        claudeTranscriptStampOf
	found, valid bool
}

var claudeReanchorCommitted = func(*Session) {}

var claudeReanchorLook = func(*Session, bool) {}

var claudeReanchorLooked = func(*Session) {}

func claudeAccountAvailableNow(store *ClaudeAccountStore, id string, now time.Time) bool {
	a, err := store.Get(id)
	if err != nil {
		return false
	}
	_, out := claudeAccountExhaustedNow(store, a, now)
	return !out
}

func (fo *claudeFailoverState) debtOwedLocked() bool {
	return !fo.contBase.IsZero() || fo.contHandedOff
}

func (fo *claudeFailoverState) clearDebtLocked() {
	fo.contBase, fo.contClearedAt, fo.contHandedBase = time.Time{}, time.Time{}, time.Time{}
	fo.contHandedOff, fo.contInPlace, fo.contTries, fo.contGivenBack = false, false, 0, false
	fo.info.ContinueHeld, fo.info.ContinueHeldSince, fo.info.ContinueHeldReason = false, time.Time{}, ""
}

func (fo *claudeFailoverState) endLimitEpisodeLocked() {
	fo.limitEpisodeAt = time.Time{}
	fo.clearDebtLocked()
	fo.clearLimitTextsLocked()
	fo.clearContWait()
	fo.waitNoticeAt, fo.waitNoticeIdleSeen = time.Time{}, false
	fo.lastLatchAt, fo.episodeBannerKey, fo.episodeResetAt = time.Time{}, "", time.Time{}
	fo.lookStamp, fo.waitNoticeScan, fo.waitNoticeScanned = claudeLookStamp{}, claudeTranscriptStampOf{}, false
	fo.turnScan = claudeTurnScan{}
}

func (s *Session) settleLimitEpisodeLocked() {
	fo := &s.claudeFO
	if fo.contHandedOff && !fo.running && s.quotaKind != QuotaTokensExhausted {
		fo.contBase, fo.contClearedAt, fo.contInPlace = fo.limitEpisodeAt, time.Time{}, true
		fo.contHandedOff, fo.contHandedBase = false, time.Time{}
	}
	if fo.limitEpisodeAt.IsZero() || fo.debtOwedLocked() || s.quotaKind == QuotaTokensExhausted || fo.info.WaitState != "" ||
		!fo.waitNoticeAt.IsZero() {
		return
	}
	fo.endLimitEpisodeLocked()
}

func (s *Session) restartLimitEpisodeLocked(now time.Time) {
	s.claudeFO.endLimitEpisodeLocked()
	if s.quotaKind == QuotaTokensExhausted {
		s.claudeFO.openLimitEpisodeLocked(now)
	}
}

func (s *Session) notePaneRespawnLocked(now time.Time) {
	s.restartLimitEpisodeLocked(now)
}

func (fo *claudeFailoverState) armedLatchedLocked() bool {
	return fo.limitTextsLatchedLocked() && fo.contArmedSeen && !fo.contEndedSeen && !fo.contFiredSeen
}

func (fo *claudeFailoverState) limitTextsLatchedLocked() bool {
	anchor := fo.episodeAnchorLocked()
	return fo.episodeOpenLocked() && !anchor.IsZero() && fo.contTextBase.Equal(anchor)
}

func (fo *claudeFailoverState) dropStaleLimitTextsLocked() {
	if fo.contTextBase.IsZero() {
		return
	}
	if !fo.episodeOpenLocked() || !fo.contTextBase.Equal(fo.episodeAnchorLocked()) {
		fo.clearLimitTextsLocked()
	}
}

func (fo *claudeFailoverState) clearLimitTextsLocked() {
	fo.contTextBase, fo.contTextKey = time.Time{}, ""
	fo.contBannerSeen, fo.contHintSeen, fo.contStaleSeen = false, false, false
	fo.contFiredSeen, fo.contArmedSeen, fo.contEndedSeen = false, false, false
}

func claudeLimitRegionWhole(screen string) string {
	lines := strings.Split(screen, "\n")
	text, _ := wdTail(lines, len(lines), claudeBannerAnchorLines)
	return wdNorm(text)
}

func (s *Session) noteLimitTexts() {
	s.snapshotMu.Lock()
	anchor, open := s.claudeFO.episodeAnchorLocked(), s.claudeFO.episodeOpenLocked()
	s.snapshotMu.Unlock()
	if anchor.IsZero() || !open {
		return
	}
	screen, ok := claudeScreenFresh(s)
	if !ok {
		return
	}
	below, found := claudeBelowNewestBannerFound(screen, claudeBannerAnchorLines)
	windowKey := claudeBannerWindowKey(screen, claudeFailoverNow())
	armed := claudeSelfResumeArmed(screen)
	s.snapshotMu.Lock()
	defer s.snapshotMu.Unlock()
	fo := &s.claudeFO
	if !fo.episodeAnchorLocked().Equal(anchor) {
		return
	}
	if !fo.contTextBase.Equal(anchor) {
		fo.clearLimitTextsLocked()
		fo.contTextBase = anchor
	}
	noteLimitTextsKeyLocked(fo, anchor, windowKey)
	below = noteLimitTextsRegionLocked(fo, screen, below, found)
	noteLimitTextsFlagsLocked(fo, below, armed)
}

func noteLimitTextsKeyLocked(fo *claudeFailoverState, anchor time.Time, windowKey string) {
	if windowKey != "" && fo.episodeBannerKey == "" {
		fo.episodeBannerKey = windowKey
	}
	if windowKey != "" && claudeBannerWindowsDiffer(fo.contTextKey, windowKey) {
		fo.clearLimitTextsLocked()
		fo.contTextBase = anchor
	}
	if windowKey != "" && claudeBannerKeyNoWorse(windowKey, fo.contTextKey) {
		fo.contTextKey = windowKey
	}
}

func noteLimitTextsRegionLocked(fo *claudeFailoverState, screen, below string, found bool) string {
	if found {
		fo.contBannerSeen = true
	} else if fo.contBannerSeen {
		below = claudeLimitRegionWhole(screen)
	} else {
		below = ""
	}
	return below
}

func noteLimitTextsFlagsLocked(fo *claudeFailoverState, below string, armed bool) {
	fo.contHintSeen = fo.contHintSeen || claudeAutoContinueHintRe().MatchString(below)
	fo.contStaleSeen = fo.contStaleSeen || claudeSelfResumeStaleRe().MatchString(below)
	fo.contFiredSeen = fo.contFiredSeen || claudeSelfResumeFiredRe().MatchString(below)
	if armed {
		fo.contEndedSeen = false
	} else {
		fo.contEndedSeen = fo.contEndedSeen || claudeSelfResumeEndedRe().MatchString(below)
	}
	fo.contArmedSeen = fo.contArmedSeen || armed
}

func (s *Session) claudeFiredSeen(screen string, screenOK bool) bool {
	if screenOK && claudeSelfResumeFired(screen) {
		return true
	}
	s.snapshotMu.Lock()
	defer s.snapshotMu.Unlock()
	return s.claudeFO.limitTextsLatchedLocked() && s.claudeFO.contFiredSeen
}

func (s *Session) claudeArmedGone() bool {
	s.snapshotMu.Lock()
	defer s.snapshotMu.Unlock()
	fo := &s.claudeFO
	return fo.armedLatchedLocked()
}

var claudeLimitBannerNorm = lazyRe(`you'?vehityour[a-z0-9]*limit`)

const claudeRateLimitMenuTitle = "whatdoyouwanttodo?"

func claudeRateLimitMenuOpen(screen string) bool {
	if claudeInputBox(screen) != claudeInputNoBox {
		return false
	}
	lines := strings.Split(screen, "\n")
	text, idx := wdTail(lines, len(lines), watchdogDialogLines)
	title := -1
	for k, i := range idx {
		if wdNorm(lines[i]) == claudeRateLimitMenuTitle {
			title = k
		}
	}
	if title < 0 || !claudeMenuRowsReachFocus(lines, idx[title+1:]) {
		return false
	}
	n := wdNorm(text)
	return strings.Contains(n, "limittoreset") || claudeLimitBannerNorm().MatchString(n)
}

func claudeMenuRowsReachFocus(lines []string, idx []int) bool {
	rows := 0
	for k, i := range idx {
		t := claudeBoxText(lines[i])
		if glyph, rest, found := claudeMenuFocus(t); found {
			if !claudeMenuOption().MatchString(strings.TrimSpace(rest)) {
				return false
			}
			if glyph == "❯" || rows > 0 {
				return true
			}
			return k+1 < len(idx) && claudeMenuOption().MatchString(claudeBoxText(lines[idx[k+1]]))
		}
		switch {
		case claudeMenuOption().MatchString(t):
			rows++
		case rows > 0 && claudeMenuContinuation(lines[i]):
		default:
			return false
		}
	}
	return false
}

func claudeMenuFocus(t string) (glyph, rest string, found bool) {
	for _, g := range [...]string{"❯", "›", ">"} {
		if after, ok := strings.CutPrefix(t, g); ok {
			return g, after, true
		}
	}
	return "", "", false
}

func claudeMenuContinuation(line string) bool {
	if !strings.HasPrefix(line, "  ") {
		return false
	}
	t := claudeBoxText(line)
	if t == "" || isClaudeRule(t) || claudeMenuOption().MatchString(t) {
		return false
	}
	_, prompt := claudePromptText(t)
	return !prompt
}

func claudeRateLimitMenuNow(s *Session) bool {
	screen, ok := claudeScreenFresh(s)
	return ok && claudeRateLimitMenuOpen(screen)
}

const claudeShellRegionLines = 8

var claudeShellRegionTokens = append(append([]string(nil), claudeFooterTokens...),
	"⏵", "auto-accept", "esc to ", "tab to ", "to expand", "to undo", "? for ")

var (
	claudeShellUserHost = lazyRe(
		`^(?:\([^)\s]*\) )?[\w.-]+@[\w.-]+(:| )(\S+?) ?([$#%>❯])$`)
	claudeShellPathOnly   = lazyRe(`^(?:[~/]|[A-Za-z]:\\)\S*? ?[$#%>❯]$`)
	claudeShellName       = lazyRe(`^(?:ba|z|fi|da|k|c|tc)?sh-[\d.]+[$#]$`)
	claudeShellPowerShell = lazyRe(`^PS \S+>$`)
	claudeShellMeter      = lazyRe(`\d%$`)
	claudeShellPathStart  = lazyRe(`^(?:[~/.]|[A-Za-z]:\\)`)
)

func claudeShellPromptLine(line string) bool {
	t := strings.TrimSpace(line)
	if claudeShellLineRejected(t) {
		return false
	}
	if claudeShellFixedPrompt(t) {
		return true
	}
	m := claudeShellUserHost().FindStringSubmatch(t)
	if m == nil {
		return false
	}
	sep, path, char := m[1], m[2], m[3]
	if claudeShellPathStart().MatchString(path) {
		return true
	}
	return sep == " " && (char == "%" || char == "#")
}

func claudeShellLineRejected(t string) bool {
	return t == "" || len(t) > 200 || strings.Contains(t, " | ") || strings.Contains(t, "│") ||
		strings.Contains(t, "\t") || claudeShellMeter().MatchString(t)
}

func claudeShellFixedPrompt(t string) bool {
	return t == "$" || t == "#" || t == "%" ||
		claudeShellName().MatchString(t) || claudeShellPowerShell().MatchString(t) || claudeShellPathOnly().MatchString(t)
}

func claudeShellBottomClear(lines []string, last int) bool {
	if claudeHasFooterToken(lines[last]) {
		return false
	}
	seen := 0
	for i := last - 1; i >= 0 && seen < claudeShellRegionLines; i-- {
		t := strings.TrimSpace(lines[i])
		if t == "" {
			continue
		}
		seen++
		if claudeShellLineIsUI(t) {
			return false
		}
	}
	return true
}

func claudeShellLineIsUI(t string) bool {
	if isClaudeRule(t) || strings.Contains(t, "───") || strings.Contains(t, "━━━") ||
		strings.HasPrefix(t, "│") || claudeHasFooterToken(t) {
		return true
	}
	_, prompt := claudePromptText(t)
	return prompt
}

func claudeHasFooterToken(line string) bool {
	low := strings.ToLower(line)
	for _, tok := range claudeShellRegionTokens {
		if strings.Contains(low, tok) {
			return true
		}
	}
	return false
}

func claudeScreenEndsAtShell(screen string) bool {
	lines := strings.Split(screen, "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		t := strings.TrimSpace(lines[i])
		if t == "" {
			continue
		}
		for _, g := range []string{"!", "│", "❯", "›", ">", "─", "━", "╭", "╰", "⏺", "✻", "●", "⎿", "✗", "?"} {
			if strings.HasPrefix(t, g) {
				return false
			}
		}
		return claudeShellPromptLine(t) && claudeShellBottomClear(lines, i)
	}
	return false
}

func claudeScreenShowsShell(s *Session) bool {
	screen, ok := claudeScreenFresh(s)
	return ok && claudeScreenEndsAtShell(screen)
}

func claudeDialogOpen(s *Session) bool {
	screen, ok := claudeScreenFresh(s)
	if !ok {
		return false
	}
	f := analyzeScreen(screen)
	if f.Trust == "" && f.Dialog == "" {
		return false
	}
	if strings.HasPrefix(f.Dialog, "account-copy") {
		return claudeAccountCopyLive(screen)
	}
	return claudeScreenHasLiveMenu(screen)
}

func claudeAccountCopyLive(screen string) bool {
	lines := strings.Split(screen, "\n")
	_, last := wdTail(lines, len(lines), 2)
	footer := false
	for _, i := range last {
		footer = footer || strings.HasPrefix(wdNorm(lines[i]), wdNorm("enter to confirm"))
	}
	if !footer {
		return false
	}
	_, idx := wdTail(lines, len(lines), watchdogDialogLines)
	for _, i := range idx {
		if _, prompt := claudePromptText(lines[i]); prompt {
			return true
		}
	}
	return false
}

func claudeScreenHasLiveMenu(screen string) bool {
	lines := strings.Split(screen, "\n")
	_, idx := wdTail(lines, len(lines), watchdogDialogLines)
	for _, i := range idx {
		if rest, prompt := claudePromptText(lines[i]); prompt && claudeMenuOption().MatchString(rest) {
			return true
		}
	}
	return false
}
