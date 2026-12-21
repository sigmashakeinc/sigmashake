package terminal

import (
	"fmt"
	"log"
	"os"
	"strings"
	"time"
	"unicode/utf8"
)

const EnvClaudeLimitForceAfter = "SSG_TERMINAL_CLAUDE_LIMIT_FORCE_AFTER"

const claudeLimitForceDefault = 15 * time.Second

var (
	claudeLimitForceEnv   = os.Getenv
	claudeLimitShellGrace = 60 * time.Second
)

func claudeLimitForceAfter() time.Duration {
	v := strings.TrimSpace(claudeLimitForceEnv(EnvClaudeLimitForceAfter))
	if v == "" {
		return claudeLimitForceDefault
	}
	d, err := time.ParseDuration(v)
	if err != nil {
		return claudeLimitForceDefault
	}
	return max(d, 0)
}

func claudeKindsAreShells(kinds []string) bool {
	for _, k := range kinds {
		k = strings.ToLower(k)
		if !strings.Contains(k, "shell") && !strings.Contains(k, "bash") {
			return false
		}
	}
	return true
}

func claudeShellOnlyWait(reason string, hs claudeHookPane, known bool) bool {
	if reason != claudeWaitReasonBgTasks && reason != claudeWaitReasonForegroundTool {
		return false
	}
	if claudeShellOnlyWaitDoubt(hs, known) {
		return false
	}
	if len(hs.bgKinds) == 0 {
		return hs.bgTasks == 0
	}
	return claudeKindsAreShells(hs.bgKinds) || claudeAgentsAndShellsOnly(hs)
}

func claudeShellOnlyWaitDoubt(hs claudeHookPane, known bool) bool {
	if !known || !hs.turnKnown || !hs.sessionEndAt.IsZero() {
		return true
	}
	return hs.restored || hs.subagentsPruned || claudeLiveSubagentCount(hs) > 0
}

func claudeAgentsAndShellsOnly(hs claudeHookPane) bool {
	agents, shells := false, 0
	for _, k := range hs.bgKinds {
		switch k = strings.ToLower(k); {
		case k == "local_agent" || k == "agent":
			agents = true
		case claudeKindsAreShells([]string{k}):
			shells++
		default:
			return false
		}
	}
	return agents && hs.bgTasks >= len(hs.bgKinds) && hs.bgTasks-shells == hs.bgSubagents
}

func (s *Session) claudeLimitForceDue(now time.Time) (age time.Duration, reason string, due bool) {
	grace := claudeLimitForceAfter()
	hs, known := s.claudeLimitForceDueHooks()
	s.snapshotMu.Lock()
	info, retry, asked := s.claudeFO.info, s.claudeFO.forceRetry, s.claudeFO.forceNow
	shell := claudeShellOnlyWait(info.WaitReason, hs, known)
	shellSince := s.claudeLimitForceDueShellSinceLocked(now, shell)
	s.snapshotMu.Unlock()
	if grace <= 0 && !asked {
		return 0, "", false
	}
	if retry != "" {
		return 0, retry, true
	}
	if !claudeLimitForceDueWaiting(info) {
		return 0, "", false
	}
	age = now.Sub(info.WaitSince)
	if asked || shell && now.Sub(shellSince) >= claudeLimitShellGrace {
		return age, info.WaitReason, true
	}
	return age, info.WaitReason, age >= grace
}

func (s *Session) claudeLimitForceDueHooks() (hs claudeHookPane, known bool) {
	hs, known = claudeHookLookup(s.ID)
	if known {
		if p := claudeSessionStateFresh(s); hs.sessionID != "" && p.sessionID != "" && hs.sessionID != p.sessionID {
			known = false
		}
	}
	return hs, known
}

func (s *Session) claudeLimitForceDueShellSinceLocked(now time.Time, shell bool) time.Time {
	switch {
	case !shell:
		s.claudeFO.info.shellOnlySince = time.Time{}
	case s.claudeFO.info.shellOnlySince.IsZero():
		s.claudeFO.info.shellOnlySince = now
	}
	return s.claudeFO.info.shellOnlySince
}

func claudeLimitForceDueWaiting(info ClaudeFailoverInfo) bool {
	if info.WaitState == "" || info.WaitSince.IsZero() || !info.LimitConfirmed {
		return false
	}
	switch info.WaitReason {
	case claudeWaitReasonBgTasks, claudeWaitReasonForegroundTool, claudeWaitReasonBusy:
		return true
	case claudeWaitReasonDialog, claudeWaitReasonInputBox, claudeWaitReasonOSUnverified:
		return !info.WaitRelaunch
	}
	return false
}

func (s *Session) claudeForceHoldBack() string {
	if claudeQueuedMessageNow(s) {
		return claudeWaitReasonQueuedMessage
	}
	if claudeBackgroundDialogOpen(s) {
		return ""
	}
	if claudeRateLimitMenuNow(s) {
		if s.claudeMenuMayHideDraft() {
			return claudeWaitReasonInputBox
		}
		return ""
	}
	if p := claudeSessionStateFresh(s); (p.status == claudeProbeFound && p.state == "waiting") ||
		claudeDialogOpen(s) || claudeHookDialogOpen(s) {
		return claudeWaitReasonDialog
	}
	if s.claudeInputDeferredStop() {
		return claudeWaitReasonInputBox
	}
	return ""
}

func (i ClaudeFailoverInfo) HeldByDraft() bool {
	return i.WaitState != "" && !i.WaitSince.IsZero() && i.LimitConfirmed && !i.WaitHeld &&
		i.WaitReason == claudeWaitReasonInputBox
}

const claudeWaitHintInputBox = "A draft of yours may sit in the input box, also under the rate-limit menu. " +
	"Close the menu, then send the draft or clear it. Do not press Enter while the menu is open: it picks the highlighted row."

func claudeWaitHint(reason, state string) string {
	if reason == claudeWaitReasonInputBox && state != "" {
		return claudeWaitHintInputBox
	}
	return ""
}

func (s *Session) ClaudeInputHoldSince() (since time.Time, held bool) {
	s.snapshotMu.Lock()
	defer s.snapshotMu.Unlock()
	info := &s.claudeFO.info
	if info.WaitState == "" || info.WaitReason != claudeWaitReasonInputBox {
		return time.Time{}, false
	}
	return info.WaitSince, true
}

func claudeWaitStateText(reason string) string {
	switch reason {
	case claudeWaitReasonBgTasks:
		return claudeWaitBackground
	case claudeWaitReasonForegroundTool:
		return "waiting: background shell task"
	case claudeWaitReasonDialog:
		return "waiting: dialog"
	case claudeWaitReasonInputBox:
		return "waiting: input box"
	case claudeWaitReasonOSUnverified:
		return "waiting: idle state not proven on this OS"
	case claudeWaitReasonUnconfirmed:
		return "waiting: limit not confirmed"
	}
	return "waiting: claude is working"
}

func (f *claudeFailoverState) resetLogMemory() {
	f.capSkipSeen, f.exitPathWhy, f.noTargetLogged, f.inputBoxClass = nil, "", false, ""
}

const EnvClaudeLimitKeepsWork = "SSG_TERMINAL_CLAUDE_LIMIT_KEEPS_WORK"

var claudeLimitKeepsWorkEnv = os.Getenv

func claudeLimitKeepsWork() bool {
	switch strings.ToLower(strings.TrimSpace(claudeLimitKeepsWorkEnv(EnvClaudeLimitKeepsWork))) {
	case "0", "false", "off":
		return false
	}
	return true
}

const (
	claudeWaitReasonBgTasks        = "bg-tasks"
	claudeWaitReasonForegroundTool = "foreground-tool"
	claudeWaitReasonDialog         = "dialog"
	claudeWaitReasonInputBox       = "input-box"
	claudeWaitReasonQueuedMessage  = "queued-message"
	claudeWaitReasonOSUnverified   = "os-unverified"
	claudeWaitReasonBusy           = "busy"
)

func (s *Session) capSkipLogger() capSkipFunc {
	return func(account string, load, limit int) {
		text := fmt.Sprintf("%d/%d", load, limit)
		s.snapshotMu.Lock()
		if s.claudeFO.capSkipSeen == nil {
			s.claudeFO.capSkipSeen = map[string]string{}
		}
		seen := s.claudeFO.capSkipSeen[account] == text
		s.claudeFO.capSkipSeen[account] = text
		s.snapshotMu.Unlock()
		if !seen {
			log.Printf("[terminal/claude-failover] account %q skipped: %d sessions, cap %d", account, load, limit)
		}
	}
}

func (s *Session) logClaudeExitPath(why string) {
	s.snapshotMu.Lock()
	seen := s.claudeFO.exitPathWhy == why
	s.claudeFO.exitPathWhy = why
	s.snapshotMu.Unlock()
	if !seen {
		log.Printf("[terminal/claude-failover] session %s: exit path=keystrokes (%s)", s.ID, why)
	}
}

const (
	claudeBoxClassPrefill      = "prefill"
	claudeBoxClassDraft        = "draft"
	claudeBoxClassMenu         = "menu"
	claudeBoxClassMenuDraft    = "menu-draft"
	claudeBoxClassQueued       = "queued"
	claudeBoxClassNoBox        = "nobox"
	claudeBoxClassFaintPending = "faint-pending"
)

func (s *Session) claudeInputBoxClass() (class string, n int) {
	screen, ok := claudeScreenFresh(s)
	return s.claudeInputBoxClassOf(screen, ok)
}

func (s *Session) claudeInputBoxClassOf(screen string, ok bool) (class string, n int) {
	if !ok {
		return claudeBoxClassNoBox, 0
	}
	switch {
	case claudeRateLimitMenuOpen(screen):
		if s.OperatorTextPending() {
			return claudeBoxClassMenuDraft, 0
		}
		return claudeBoxClassMenu, 0
	case claudeInputBox(screen) == claudeInputNoBox:
		return claudeBoxClassNoBox, 0
	case claudeInputBox(screen) == claudeInputEmpty:
		if s.claudeEmptyBoxHidesFaintText() {
			return claudeBoxClassFaintPending, 0
		}
		return "", 0
	}
	n = utf8.RuneCountInString(strings.TrimSpace(analyzeScreen(screen).Draft))
	switch {
	case s.claudeLimitPrefillOnly(screen):
		return claudeBoxClassPrefill, n
	case claudeTurnShown(screen):
		return claudeBoxClassQueued, n
	}
	return claudeBoxClassDraft, n
}

const claudeBoxMemoRecheckEmpty = "recheck-empty"

func (s *Session) logClaudeInputBox(reason string, waitStarted bool) {
	class, n := "", 0
	inputBox := reason == claudeWaitReasonInputBox
	if inputBox {
		class, n = s.claudeInputBoxClass()
	}
	s.snapshotMu.Lock()
	seen, first := s.noteClaudeInputBoxLocked(inputBox, class, waitStarted)
	s.snapshotMu.Unlock()
	if class != "" && !seen {
		log.Printf("[terminal/claude-failover] session %s: input box %s len=%d", s.ID, class, n)
	}
	if inputBox && !seen {
		s.logClaudeInputBoxShape(class, first)
	}
}

func (s *Session) noteClaudeInputBoxLocked(inputBox bool, class string, waitStarted bool) (seen bool, first string) {
	memo := class
	if inputBox && class == "" {
		memo = claudeBoxMemoRecheckEmpty
	}
	if inputBox {
		first = s.claudeFO.inputBoxFirstRead
	}
	seen = !waitStarted && s.claudeFO.inputBoxClass == memo
	s.claudeFO.inputBoxClass = memo
	if inputBox && s.claudeFO.info.WaitReason == claudeWaitReasonInputBox {
		s.claudeFO.info.InputBoxClass = class
	}
	return seen, first
}

func claudeHookBgCount(hs claudeHookPane) int {
	live := claudeLiveSubagentCount(hs)
	n := hs.bgTasks
	if claudeLimitDiscountsSubagents(hs) {
		n = live
	}
	return max(n, live)
}

func claudeLimitDiscountsSubagents(hs claudeHookPane) bool {
	return !hs.limitHitAt.IsZero() && claudeOSVerifiesState &&
		hs.limitKind != ClaudeLimitKindModel && !claudeLimitNamesOneModel(hs.limitText)
}

var claudeLimitNamedPattern = lazyRe(`you've (?:hit|reached) your ([a-z0-9][a-z0-9 .'-]{0,30}) limit`)

var claudeLimitSwitchPhrases = [...]string{
	"/model to switch models",
	"switch models",
	"switch to another model",
	"requires usage credits",
	"experiencing high load",
	"required for 1m context",
}

var claudeLimitSuffixPattern = lazyRe(`your ([a-z0-9][a-z0-9 .'-]{0,30}) limit resets`)

func claudeLimitTextNamesModel(n string) bool {
	if claudeLimitSwitchModelText(n) {
		return true
	}
	for _, m := range claudeLimitSuffixPattern().FindAllStringSubmatch(n, -1) {
		if !claudeLimitNameIsGeneral(m[1]) {
			return true
		}
	}
	return false
}

func claudeLimitSwitchModelText(n string) bool {
	for _, p := range claudeLimitSwitchPhrases {
		if strings.Contains(n, p) {
			return true
		}
	}
	return false
}

const (
	ClaudeLimitKindGeneral = "general"
	ClaudeLimitKindModel   = "model"
	ClaudeLimitKindUnknown = "unknown"
)

func claudeLimitNameIsGeneral(name string) bool {
	switch strings.TrimSpace(name) {
	case "session", "5-hour", "weekly", "usage", "usage credit", "monthly spend", "monthly",
		"individual spend", "individual usage",
		"org's monthly spend", "org's monthly usage", "channel's monthly spend", "channel's monthly usage":
		return true
	}
	return false
}

func claudeLimitNamesOneModel(text string) bool {
	n := strings.ToLower(strings.ReplaceAll(text, "’", "'"))
	if claudeLimitTextNamesModel(n) {
		return true
	}
	for _, m := range claudeLimitNamedPattern().FindAllStringSubmatch(n, -1) {
		if !claudeLimitNameIsGeneral(m[1]) {
			return true
		}
	}
	return false
}

func ClaudeLimitKind(text string) string {
	n := strings.ToLower(strings.ReplaceAll(strings.TrimSpace(text), "’", "'"))
	if claudeLimitTextNamesModel(n) {
		return ClaudeLimitKindModel
	}
	m := claudeLimitNamedPattern().FindStringSubmatchIndex(n)
	if m == nil || m[0] != 0 {
		return ClaudeLimitKindUnknown
	}
	if claudeLimitNameIsGeneral(n[m[2]:m[3]]) {
		return ClaudeLimitKindGeneral
	}
	return ClaudeLimitKindModel
}

func cleanClaudeLimitKind(k string) string {
	switch k {
	case ClaudeLimitKindGeneral, ClaudeLimitKindModel:
		return k
	}
	return ClaudeLimitKindUnknown
}

func claudeLiveSubagentCount(hs claudeHookPane) int {
	if !claudeLimitDiscountsSubagents(hs) {
		return len(hs.liveSubagents)
	}
	live := 0
	for _, started := range hs.liveSubagents {
		if started.After(hs.limitSeenAt) {
			live++
		}
	}
	return live
}

func claudeHookBgWork(s *Session) int {
	hs, ok := claudeHookUsable(s)
	if !ok && !claudeOSVerifiesState {
		var fresh bool
		hs, fresh = claudeHookState(s.ID)
		ok = fresh && hs.sessionEndAt.IsZero()
	}
	if !ok {
		return 0
	}
	return claudeHookBgCount(hs)
}

func claudeLimitBgWork(s *Session) int {
	if n := claudeHookBgWork(s); n > 0 {
		return n
	}
	if claudeToolBusyFresh(s) {
		return 1
	}
	return 0
}

func claudeTurnShown(screen string) bool {
	lines := strings.Split(screen, "\n")
	seen := 0
	for i := len(lines) - 1; i >= 0 && seen < claudeScreenStatusLines; i-- {
		t := strings.TrimSpace(lines[i])
		if t == "" {
			continue
		}
		seen++
		if strings.Contains(strings.ToLower(t), "esc to interrupt") {
			return true
		}
	}
	return false
}

func (s *Session) claudeUnverifiedIdleProof() string {
	return s.claudeUnverifiedIdleProofFor(true)
}

func (s *Session) claudeUnverifiedIdleProofFor(bgHolds bool) string {
	screen, readable := claudeScreenFresh(s)
	if !readable {
		return claudeWaitReasonInputBox
	}
	hs, fresh := claudeHookState(s.ID)
	hooks := claudeHooksProveTurn(hs, fresh)
	switch {
	case s.claudeUnverifiedDialog(screen):
		return claudeWaitReasonDialog
	case claudeInputBox(screen) != claudeInputEmpty && !s.claudeLimitPrefillOnly(screen):
		return claudeWaitReasonInputBox
	case claudeUnverifiedBgHolds(bgHolds, hooks, hs):
		return claudeWaitReasonBgTasks
	case claudeUnverifiedTurnRuns(screen, hooks, hs):
		return claudeWaitReasonBusy
	case !hooks || hs.limitHitAt.IsZero():
		return claudeWaitReasonOSUnverified
	}
	return ""
}

func claudeUnverifiedBgHolds(bgHolds, hooks bool, hs claudeHookPane) bool {
	return bgHolds && hooks && claudeHookBgCount(hs) > 0
}

func claudeHooksProveTurn(hs claudeHookPane, fresh bool) bool {
	return fresh && hs.sessionEndAt.IsZero() && hs.turnKnown
}

func (s *Session) claudeUnverifiedDialog(screen string) bool {
	return claudeBackgroundDialogShown(screen) || claudeHookDialogShown(screen) || claudeDialogOpen(s)
}

func claudeUnverifiedTurnRuns(screen string, hooks bool, hs claudeHookPane) bool {
	return claudeTurnShown(screen) || (hooks && hs.busy)
}

func (s *Session) claudeWaitFacts() (reason string, bg int) {
	menu := claudeRateLimitMenuNow(s)
	if !claudeOSVerifiesState {
		return s.claudeWaitFactsUnverified(menu)
	}
	p := claudeSessionStateFresh(s)
	switch {
	case !menu && s.claudeWaitFactsDialogOpen(p):
		return claudeWaitReasonDialog, claudeHookBgWork(s)
	case s.claudeWaitFactsInputHold():
		return claudeWaitReasonInputBox, claudeHookBgWork(s)
	case p.status == claudeProbeFound && p.state == "shell":
		return claudeWaitReasonForegroundTool, claudeHookBgWork(s)
	}
	if bg = claudeLimitBgWork(s); bg > 0 {
		return claudeWaitReasonBgTasks, bg
	}
	return claudeWaitReasonBusy, 0
}

func (s *Session) claudeWaitFactsInputHold() bool {
	class := ""
	hold := s.claudeInputDeferredStopRead(&class)
	s.snapshotMu.Lock()
	s.claudeFO.inputBoxFirstRead = class
	s.snapshotMu.Unlock()
	return hold
}

func (s *Session) claudeWaitFactsUnverified(menu bool) (reason string, bg int) {
	reason, bg = s.claudeUnverifiedIdleProof(), claudeHookBgWork(s)
	exempt := menu && !s.claudeMenuMayHideDraft()
	if screen, ok := claudeScreenFresh(s); ok && !exempt {
		exempt = s.claudeLimitPrefillOnly(screen)
	}
	switch {
	case reason == "":
		reason = claudeWaitReasonOSUnverified
	case exempt && (reason == claudeWaitReasonInputBox || reason == claudeWaitReasonDialog):
		if reason = claudeWaitReasonBusy; bg > 0 {
			reason = claudeWaitReasonBgTasks
		}
	}
	return reason, bg
}

func (s *Session) claudeWaitFactsDialogOpen(p claudeProbe) bool {
	return p.status == claudeProbeFound && p.state == "waiting" ||
		claudeHookDialogOpen(s) || claudeBackgroundDialogOpen(s) || claudeDialogOpen(s)
}

func (s *Session) exitClaudeUnverified() error {
	before, _ := claudeHookState(s.ID)
	for i := 0; i < claudeBlindInterrupts; i++ {
		if i > 0 && s.claudeUnverifiedExitProven(before) {
			return nil
		}
		if err := s.sendCtrlC(); err != nil {
			return err
		}
		if i < claudeBlindInterrupts-1 {
			sleepFunc(claudeInterruptSpacing)
		}
	}
	if s.claudeUnverifiedExitWait(before) {
		return nil
	}
	if claudeBackgroundDialogOpen(s) {
		if err := s.sendEsc(); err != nil {
			return err
		}
	}
	return claudeBusyError{keysSent: true, reason: "the screen does not show that claude exited"}
}

func (s *Session) claudeUnverifiedExitWait(before claudeHookPane) bool {
	if !claudeTreeVisible {
		sleepFunc(claudeBlindWait)
		return s.claudeUnverifiedExitProven(before)
	}
	for waited := time.Duration(0); waited < claudeSigtermTimeout; waited += claudeSigtermPoll {
		if s.claudeUnverifiedExitProven(before) {
			return true
		}
		sleepFunc(claudeSigtermPoll)
	}
	return s.claudeUnverifiedExitProven(before)
}

func (s *Session) claudeUnverifiedExitProven(before claudeHookPane) bool {
	if claudeAbsentNow(s) {
		return true
	}
	if claudeScreenHasNoClaudeUI(s) {
		after, _ := claudeHookState(s.ID)
		return after.sessionEndAt.After(before.sessionEndAt) || claudeScreenShowsShell(s)
	}
	return false
}

func (s *Session) exitClaudeForcedUnverified(stop *claudeLimitStop) error {
	before, _ := claudeHookState(s.ID)
	for i := 0; i < claudeBlindInterrupts; i++ {
		if claudeBackgroundDialogOpen(s) {
			return s.answerBackgroundDialogUnverified(stop, before)
		}
		if err := s.sendCtrlC(); err != nil {
			return err
		}
		sleepFunc(claudeInterruptSpacing)
		if s.claudeUnverifiedExitProven(before) {
			return nil
		}
	}
	if claudeBackgroundDialogOpen(s) {
		return s.answerBackgroundDialogUnverified(stop, before)
	}
	if s.claudeUnverifiedExitWait(before) {
		return nil
	}
	return claudeBusyError{keysSent: true, reason: "the screen does not show that claude exited"}
}

func (s *Session) answerBackgroundDialogUnverified(stop *claudeLimitStop, before claudeHookPane) error {
	if done, err := s.digitBackgroundDialogUnverified(stop, before); done {
		return err
	}
	return s.enterBackgroundDialogUnverified(before)
}

const claudeNoExitAnswer = "claude did not exit after the answer \"Exit and stop tasks\""

func (s *Session) failBackgroundDialogUnverified(why string) error {
	if err := s.sendEsc(); err != nil {
		return err
	}
	return claudeBusyError{keysSent: true, reason: why}
}

func (s *Session) digitBackgroundDialogUnverified(stop *claudeLimitStop, before claudeHookPane) (done bool, err error) {
	screen, ok := claudeScreenFresh(s)
	if !ok {
		return true, s.failBackgroundDialogUnverified("the dialog cannot be read")
	}
	opt, found := readClaudeExitOption(screen)
	if !found {
		return true, s.failBackgroundDialogUnverified("the dialog has no option \"Exit and stop tasks\"")
	}
	stop.stopped = true
	if _, err := s.Write([]byte{byte('0' + opt.n)}); err != nil {
		return true, err
	}
	sleepFunc(claudeBlindWait)
	return s.claudeUnverifiedExitProven(before), nil
}

func (s *Session) enterBackgroundDialogUnverified(before claudeHookPane) error {
	screen, ok := claudeScreenFresh(s)
	if !ok || !claudeBackgroundDialogShown(screen) {
		return claudeBusyError{keysSent: true, reason: claudeNoExitAnswer}
	}
	if o, found := readClaudeExitOption(screen); !found || !o.focused {
		return s.failBackgroundDialogUnverified("the digit did not mark \"Exit and stop tasks\"")
	}
	if _, err := s.Write([]byte{'\r'}); err != nil {
		return err
	}
	sleepFunc(claudeBlindWait)
	if s.claudeUnverifiedExitProven(before) {
		return nil
	}
	return claudeBusyError{keysSent: true, reason: claudeNoExitAnswer}
}
