package terminal

import (
	"log"
	"strconv"
	"strings"
	"time"
)

type claudeLimitStop struct {
	from, to  string
	logged    bool
	manual    bool
	forced    bool
	stopped   bool
	subagents bool
	overHold  bool
	draft     string
}

func (s *Session) claudeLimitStopFor(current, target string) *claudeLimitStop {
	s.snapshotMu.Lock()
	latched := s.quotaKind == QuotaTokensExhausted
	sid, latchAt := s.AgentSessionID, s.quotaLatchedAt
	s.snapshotMu.Unlock()
	if !latched {
		return nil
	}
	store, now := ActiveClaudeAccountStore(), claudeFailoverNow()
	if !claudeLimitWindowRecorded(store, current, now) {
		return nil
	}
	if !s.claudeLimitProvedNow(store, current, sid, latchAt, now) {
		return nil
	}
	return &claudeLimitStop{from: current, to: target}
}

func (s *Session) claudeLimitProvedNow(store *ClaudeAccountStore, current, sid string, latchAt, now time.Time) bool {
	usage, getErr := s.readClaudeUsage(store, current)
	if getErr != nil {
		return false
	}
	if _, exhausted := ClaudeUsageExhausted(usage); exhausted {
		return true
	}
	if claudeUsageBelowLimit(usage) {
		return false
	}
	anchor := latchAt
	s.snapshotMu.Lock()
	if at := s.claudeFO.confirmedAt; !at.IsZero() {
		anchor = at
	}
	s.snapshotMu.Unlock()
	if anchor.IsZero() {
		anchor = now
	}
	if _, ok := claudeSubagentConfirm(store, sid, anchor, s.claudeSubagentFloor()); ok {
		return true
	}
	if _, ok := claudeTranscriptConfirm(store, sid, anchor); ok {
		return true
	}
	_, ok := claudeLimitOnScreenNow(s)
	return ok
}

func claudeLimitWindowRecorded(store *ClaudeAccountStore, account string, now time.Time) bool {
	a, err := store.Get(account)
	return err == nil && a.ExhaustedUntil > now.UnixMilli()
}

func claudeLimitPrompt(configured string) string {
	if strings.TrimSpace(configured) == defaultClaudeContinuePrompt {
		return claudeLimitContinuePrompt
	}
	return configured
}

func claudeLimitResetPrompt(configured string) string {
	if t := strings.TrimSpace(configured); t == "" || t == defaultClaudeContinuePrompt {
		return claudeLimitResetContinuePrompt
	}
	return configured
}

func claudeSwitchStopPrompt(configured string) string {
	if strings.TrimSpace(configured) == defaultClaudeContinuePrompt {
		return claudeSwitchStopContinuePrompt
	}
	return configured
}

func claudeBackgroundWorkNow(s *Session) bool {
	if st, fresh := claudeHookState(s.ID); fresh && (st.bgTasks > 0 || len(st.liveSubagents) > 0) {
		return true
	}
	if claudeToolBusyFresh(s) {
		return true
	}
	if p := claudeSessionStateFresh(s); p.status == claudeProbeFound && p.state == "shell" {
		return true
	}
	screen, ok := claudeScreenFresh(s)
	return ok && (claudeBackgroundDialogShown(screen) || claudeWaitsForBackgroundAgents(screen))
}

const claudeExitOptionLabel = "exit and stop tasks"

var claudeExitOptionPattern = lazyRe(`(?i)(?:^|\s)(\d+)[.)]\s*` + claudeExitOptionLabel)

const claudeFocusMarks = "❯›>"

const (
	claudeDialogBottomLines    = 50
	claudeDialogRowsBelowTitle = 40
)

type claudeExitOption struct {
	n       int
	focused bool
}

func findClaudeBgDialog(lines []string) (title int, ok bool) {
	seen := 0
	for i := len(lines) - 1; i >= 0 && seen < claudeDialogBottomLines; i-- {
		t := claudeBoxText(lines[i])
		if t == "" {
			continue
		}
		seen++
		if strings.EqualFold(t, claudeBackgroundDialogTitle) && claudeDialogIsBottom(lines[i+1:]) {
			return i, true
		}
	}
	return 0, false
}

func claudeDialogIsBottom(below []string) bool {
	for _, l := range below {
		if isClaudeRule(l) {
			return false
		}
		if rest, prompt := claudePromptText(l); prompt && !claudeMenuOption().MatchString(rest) {
			return false
		}
	}
	return true
}

const claudeBackgroundDialogTitle = "Background work is running"

func readClaudeExitOption(screen string) (opt claudeExitOption, found bool) {
	lines := strings.Split(screen, "\n")
	title, ok := findClaudeBgDialog(lines)
	if !ok {
		return claudeExitOption{}, false
	}
	for i := title + 1; i < len(lines) && i <= title+claudeDialogRowsBelowTitle; i++ {
		row := claudeBoxText(lines[i])
		m := claudeExitOptionPattern().FindStringSubmatchIndex(row)
		if m == nil {
			continue
		}
		n, err := strconv.Atoi(row[m[2]:m[3]])
		if err != nil || n < 1 || n > 9 {
			return claudeExitOption{}, false
		}
		before := strings.TrimSpace(row[:m[2]])
		focused := before != "" && strings.ContainsRune(claudeFocusMarks, []rune(before)[len([]rune(before))-1])
		return claudeExitOption{n: n, focused: focused}, true
	}
	return claudeExitOption{}, false
}

func claudeBackgroundDialogShown(screen string) bool {
	_, ok := findClaudeBgDialog(strings.Split(screen, "\n"))
	return ok
}

func (s *Session) stopClaudeBackgroundWork(stop *claudeLimitStop) (gone bool, err error) {
	if stop == nil {
		return false, nil
	}
	screen, ok := claudeScreenFresh(s)
	if !ok || !claudeBackgroundDialogShown(screen) {
		return false, nil
	}
	opt, found := readClaudeExitOption(screen)
	if !found || opt.n > 9 {
		return s.leaveClaudeBackgroundDialog(stop, "the dialog has no option \"Exit and stop tasks\"")
	}
	if claudeTUIGone(s) {
		return true, nil
	}
	s.logClaudeBackgroundStop(stop)
	if _, err := s.Write([]byte(strconv.Itoa(opt.n))); err != nil {
		return false, err
	}
	stop.stopped = true
	if claudeWaitForExit(s, claudeExitRechecks) {
		return true, nil
	}
	return s.confirmClaudeBackgroundStop(stop)
}

func (s *Session) logClaudeBackgroundStop(stop *claudeLimitStop) {
	if stop.logged {
		return
	}
	stop.logged = true
	if stop.manual {
		log.Printf("[terminal/claude-failover] session %s: manual switch %s -> %s: stopping background work", s.ID, stop.from, stop.to)
	} else {
		log.Printf("[terminal/claude-failover] session %s: switch %s -> %s: limit confirmed, stopping background work", s.ID, stop.from, stop.to)
	}
}

func (s *Session) confirmClaudeBackgroundStop(stop *claudeLimitStop) (gone bool, err error) {
	screen, ok := claudeScreenFresh(s)
	if !ok || !claudeBackgroundDialogShown(screen) {
		return false, nil
	}
	if o, found := readClaudeExitOption(screen); !found || !o.focused {
		return s.leaveClaudeBackgroundDialog(stop, "the digit did not mark \"Exit and stop tasks\"")
	}
	if claudeTUIGone(s) {
		return true, nil
	}
	if _, err := s.Write([]byte{'\r'}); err != nil {
		return false, err
	}
	if claudeWaitForExit(s, claudeSlowExitRechecks) {
		return true, nil
	}
	return false, claudeBusyError{keysSent: true, reason: "claude did not exit after the answer \"Exit and stop tasks\""}
}

func (s *Session) leaveClaudeBackgroundDialog(stop *claudeLimitStop, why string) (gone bool, err error) {
	log.Printf("[terminal/claude-failover] session %s: switch %s -> %s: %s; no answer sent, the dialog stays open (Esc)", s.ID, stop.from, stop.to, why)
	if err := s.sendEsc(); err != nil {
		return false, err
	}
	sleepFunc(claudeInterruptSpacing)
	if claudeTUIGone(s) {
		return true, nil
	}
	return false, claudeBusyError{keysSent: true, reason: why}
}

func claudeWaitForExit(s *Session, n int) bool {
	for i := 0; i < n; i++ {
		sleepFunc(claudeInterruptSpacing)
		if claudeTUIGone(s) {
			return true
		}
	}
	return false
}

var claudeWaitingAgentsPattern = lazyRe(`(?i)^\s*[✻✶✳✢✽✺✹·*]\s*waiting for \d+ background agents? to finish`)

func claudeWaitsForBackgroundAgents(screen string) bool {
	lines := strings.Split(screen, "\n")
	nonBlank := 0
	for i := len(lines) - 1; i >= 0 && nonBlank < claudeScreenStatusLines; i-- {
		if strings.TrimSpace(lines[i]) == "" {
			continue
		}
		nonBlank++
		if claudeWaitingAgentsPattern().MatchString(lines[i]) {
			return true
		}
	}
	return false
}

const claudeScreenStatusLines = 12

func claudeLimitOnScreen(screen string) (text string, ok bool) {
	lines := strings.Split(screen, "\n")
	newest, text := claudeNewestResultLine(lines)
	if newest < 0 || !claudeStartsWithLimit(text) {
		return "", false
	}
	first := claudeLimitRunStart(lines, newest)
	if claudeWaitStatusBelow(lines, first) {
		return text, true
	}
	return "", false
}

func claudeLimitPausedOnScreen(screen string) (text string, ok bool) {
	lines := strings.Split(screen, "\n")
	end := claudeInputBoxRuleLine(lines)
	seen, spinner := 0, false
	for i := len(lines) - 1; i >= 0 && seen < claudeScreenStatusLines; i-- {
		t := strings.TrimSpace(lines[i])
		if t == "" {
			continue
		}
		seen++
		if i >= end {
			continue
		}
		row, kind := claudeClassifyStatusRow(t, spinner)
		switch kind {
		case claudeRowSpinner:
			spinner = true
		case claudeRowPaused:
			return row, true
		default:
			return "", false
		}
	}
	return "", false
}

const (
	claudeRowOther = iota
	claudeRowSpinner
	claudeRowPaused
)

func claudeInputBoxRuleLine(lines []string) int {
	for i := len(lines) - 1; i >= 1; i-- {
		if _, prompt := claudePromptText(lines[i]); prompt && isClaudeRule(lines[i-1]) {
			return i - 1
		}
	}
	return len(lines)
}

func claudeClassifyStatusRow(t string, spinnerSeen bool) (row string, kind int) {
	if strings.HasPrefix(t, "●") || strings.HasPrefix(t, "⏺") {
		return "", claudeRowOther
	}
	if !spinnerSeen && claudeProgressRow(t) {
		return "", claudeRowSpinner
	}
	if row = strings.TrimLeft(t, claudeStatusGlyphs); claudePausedLimitRow(row) {
		return row, claudeRowPaused
	}
	return "", claudeRowOther
}

func claudeProgressRow(t string) bool {
	if strings.HasPrefix(t, "⎿") {
		return false
	}
	return claudeSpinnerLine().MatchString(t) || strings.Contains(strings.ToLower(t), "esc to interrupt")
}

func (s *Session) claudePausedFresh(screen string) (text string, ok bool) {
	text, ok = claudeLimitPausedOnScreen(screen)
	if !ok {
		return "", false
	}
	s.snapshotMu.Lock()
	ref := s.claudeFO.episodeAnchorLocked()
	if ref.IsZero() {
		ref = s.quotaLatchedAt
	}
	s.snapshotMu.Unlock()
	now := claudeFailoverNow()
	if ref.IsZero() {
		ref = now
	}
	if reset := parseClaudeResetHint(text, ref); !reset.IsZero() && !reset.After(now) {
		return "", false
	}
	return text, true
}

const claudeStatusGlyphs = " \t⎿●⏺✻✶✳✢✽✺✹·*•"

func claudePausedLimitRow(row string) bool {
	n := strings.ToLower(strings.ReplaceAll(row, "’", "'"))
	switch {
	case strings.HasPrefix(n, "usage limit reached"):
		return strings.Contains(n, "workflow paused")
	case claudePausedGoalRow(row):
		return strings.Contains(n, "usage limit reached")
	}
	return false
}

func claudePausedGoalRow(row string) bool {
	return strings.HasPrefix(strings.ToLower(row), "goal paused")
}

func claudeNewestResultLine(lines []string) (newest int, text string) {
	for i := len(lines) - 1; i >= 0; i-- {
		if _, after, found := strings.Cut(lines[i], "⎿"); found {
			return i, strings.TrimSpace(after)
		}
	}
	return -1, ""
}

func claudeLimitRunStart(lines []string, newest int) int {
	first := newest
	for i := newest - 1; i >= 0; i-- {
		_, after, found := strings.Cut(lines[i], "⎿")
		if !found {
			continue
		}
		if !claudeStartsWithLimit(strings.TrimSpace(after)) {
			break
		}
		first = i
	}
	return first
}

func claudeWaitStatusBelow(lines []string, first int) bool {
	nonBlank := 0
	for i := len(lines) - 1; i > first && nonBlank < claudeScreenStatusLines; i-- {
		if strings.TrimSpace(lines[i]) == "" {
			continue
		}
		nonBlank++
		if claudeWaitingAgentsPattern().MatchString(lines[i]) {
			return true
		}
	}
	return false
}

func claudeStartsWithLimit(text string) bool {
	n := strings.ToLower(strings.ReplaceAll(text, "\u2019", "'"))
	for _, phrase := range tokensExhaustedPhrases {
		if strings.HasPrefix(n, phrase) {
			return true
		}
	}
	if loc := modelLimitPattern().FindStringIndex(n); loc != nil && loc[0] == 0 {
		return true
	}
	loc := modelCreditsPattern().FindStringIndex(n)
	return loc != nil && loc[0] == 0
}

func claudeLimitOnScreenNow(s *Session) (text string, ok bool) {
	screen, readable := claudeScreenFresh(s)
	if !readable {
		return "", false
	}
	if _, paused := claudeLimitPausedOnScreen(screen); paused {
		return s.claudePausedFresh(screen)
	}
	return claudeLimitOnScreen(screen)
}

func claudeAutoBusyFor(s *Session, stop *claudeLimitStop) bool {
	busy, _ := claudeAutoBusyDetailFor(s, stop)
	return busy
}

func claudeAutoBusyDetailFor(s *Session, stop *claudeLimitStop) (busy, waiting bool) {
	if stop == nil {
		return claudeAutoBusyDetail(s)
	}
	menu := claudeRateLimitMenuNow(s)
	if claudeLimitKeepsWork() && claudeLimitBgWork(s) > 0 {
		_, waiting = claudeAutoBusyDetailScreen(s)
		return true, waiting && !menu
	}
	if menu {
		return claudeMenuTurnRuns(s), false
	}
	busy, waiting = claudeStopBusyRead(s)
	if busy && claudeBusyOnlyWaitingForAgents(s) {
		return false, false
	}
	return busy, waiting
}

func claudeMenuTurnRuns(s *Session) bool {
	hs, ok := claudeHookUsable(s)
	if !ok || !claudeHookKnowsTurn(hs) || !hs.busy {
		return false
	}
	if hs.bgTasks == 0 && claudeLiveSubagentCount(hs) == 0 {
		p := claudeSessionStateFresh(s)
		if p.status == claudeProbeFound && (p.state == "idle" || p.state == "waiting") && claudeHookIdleOverrules(s) {
			return false
		}
	}
	return true
}

func claudeStopBusyRead(s *Session) (busy, waiting bool) {
	if hs, ok := claudeHookUsable(s); ok && claudeHookKnowsTurn(hs) && !hs.busy && !claudeForegroundToolNow(s) {
		return claudeHookIdleDetail(s)
	}
	return claudeAutoBusyDetailScreen(s)
}

func claudeBusyOnlyWaitingForAgents(s *Session) bool {
	if p := claudeSessionStateFresh(s); p.status != claudeProbeFound || p.state != "busy" {
		return false
	}
	screen, ok := claudeScreenFresh(s)
	if !ok {
		return false
	}
	_, paused := s.claudePausedFresh(screen)
	return paused || claudeIdleWhileWaitingForAgents(screen)
}

func claudeIdleWhileWaitingForAgents(screen string) bool {
	if !claudeWaitsForBackgroundAgents(screen) {
		return false
	}
	if claudeWaitStatusAboveBox(strings.Split(screen, "\n")) {
		return true
	}
	_, ok := claudeLimitOnScreen(screen)
	return ok
}

func claudeWaitStatusAboveBox(lines []string) bool {
	for i := len(lines) - 1; i >= 1; i-- {
		if _, prompt := claudePromptText(lines[i]); !prompt || !isClaudeRule(lines[i-1]) {
			continue
		}
		for j := i - 2; j >= 0; j-- {
			if strings.TrimSpace(lines[j]) == "" {
				continue
			}
			return claudeWaitingAgentsPattern().MatchString(lines[j])
		}
		return false
	}
	return false
}

func claudeForegroundToolNow(s *Session) bool {
	if claudeToolBusyFresh(s) {
		return true
	}
	p := claudeSessionStateFresh(s)
	return p.status == claudeProbeFound && p.state == "shell"
}
