package terminal

import (
	"hash/fnv"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

type PaneVerdict string

const (
	VerdictWorking             PaneVerdict = "working"
	VerdictIdle                PaneVerdict = "idle"
	VerdictIdleLong            PaneVerdict = "idle-long"
	VerdictLimitStuck          PaneVerdict = "limit-stuck"
	VerdictWaitingForReset     PaneVerdict = "waiting-for-reset"
	VerdictErrorStalled        PaneVerdict = "error-stalled"
	VerdictExited              PaneVerdict = "exited"
	VerdictDormantShouldBeLive PaneVerdict = "dormant-should-be-live"
	VerdictWaitingForOperator  PaneVerdict = "waiting-for-operator"
	VerdictTrustDialog         PaneVerdict = "trust-dialog"
	VerdictNeedsOperator       PaneVerdict = "needs-operator"
)

func (v PaneVerdict) isOK() bool { return v == VerdictWorking || v == VerdictIdle }

func (v PaneVerdict) needsOperator() bool {
	switch v {
	case VerdictNeedsOperator, VerdictTrustDialog, VerdictWaitingForOperator:
		return true
	}
	return false
}

type watchdogAction string

const (
	actionNone    watchdogAction = ""
	actionRecheck watchdogAction = "recheck"
	actionResume  watchdogAction = "resume"
)

const (
	watchdogPeriod        = 60 * time.Second
	watchdogWorkingWindow = 2 * time.Minute
	watchdogIdleLong      = 6 * time.Hour
	watchdogLimitHold     = 3 * time.Minute
	watchdogErrorQuiet    = 10 * time.Minute
	watchdogOperatorQuiet = 10 * time.Minute
	watchdogResetGrace    = 2 * time.Minute
	watchdogHoldSweeps    = 2
	watchdogClassWindow   = 10 * time.Minute
	watchdogHourWindow    = time.Hour
	watchdogHourBudget    = 3
	watchdogDayWindow     = 24 * time.Hour
	watchdogDayBudget     = 8
	watchdogRegionLines   = 8
	watchdogDialogLines   = 16
	watchdogSettle        = 60 * time.Second
	watchdogContinue      = "continue"
)

type wdMarker struct {
	name     string
	all      []string
	re       func() *regexp.Regexp
	anywhere bool
}

func (m wdMarker) match(norm string) bool {
	if m.re != nil {
		return m.re().MatchString(norm)
	}
	for _, f := range m.all {
		if !strings.Contains(norm, f) {
			return false
		}
	}
	return len(m.all) > 0
}

func wdNorm(s string) string { return strings.ToLower(matchForm([]byte(s))) }

const wdAgentTerminated = "agentterminatedearlyduetoanapierror"

var (
	wdLimitMarkers = []wdMarker{
		{name: "limit-banner", re: lazyRe(`you'?vehityour[a-z0-9]*limit`)},
		{name: "usage-credits", all: []string{wdNorm("/usage-credits to finish what you're working on.")}, anywhere: true},
		{name: "usage-limit", all: []string{"usagelimit"}},
		{name: "resets-at", re: lazyRe(`resets\d{1,2}(:\d{2})?(am|pm)`)},
	}
	wdErrorMarkers = []wdMarker{
		{name: "agent-terminated", all: []string{wdAgentTerminated}, anywhere: true},
		{name: "api-error", all: []string{"apierror"}},
		{name: "request-timed-out", all: []string{"requesttimedout"}},
		{name: "overloaded", all: []string{"overloaded"}},
	}
	wdDialogMarkers = []wdMarker{
		{name: "proceed", all: []string{"doyouwanttoproceed?"}},
		{name: "amend", all: []string{"esctocancel", "tabtoamend"}},
		{name: "edit", all: []string{"doyouwanttomakethisedit"}},
		{name: "fetch", all: []string{"doyouwanttoallowclaudetofetchthiscontent?"}},
		{name: "command-confirm", all: []string{"requiresconfirmationforthiscommand"}},
		{name: "restart-settings", all: []string{"restartwiththesesettings?"}},
		{name: "account-copy-other", all: []string{wdNorm("This session belongs to another account"), wdNorm("enter to confirm")}},
		{name: "account-copy-to", all: []string{wdNorm("Copy this session to "), wdNorm("enter to confirm")}},
	}
	wdTrustMarkers = []wdMarker{
		{name: "trust", all: []string{"quicksafetycheck", "no,exit"}},
	}
)

func firstMarker(ms []wdMarker, norm string) string {
	for _, m := range ms {
		if m.match(norm) {
			return m.name
		}
	}
	return ""
}

type screenFacts struct {
	Box                         claudeInputState
	Draft                       string
	Limit, Error, Dialog, Trust string
	ErrorKey                    string
	LimitKey                    string
	Shell                       bool
	ConvKey                     string
}

func nonBlank(lines []string) []int {
	var idx []int
	for i, l := range lines {
		if strings.TrimSpace(l) != "" {
			idx = append(idx, i)
		}
	}
	return idx
}

func wdBoxTop(lines []string) int {
	for i := len(lines) - 1; i >= 1; i-- {
		if _, prompt := claudePromptText(lines[i]); prompt && isClaudeRule(lines[i-1]) {
			return i - 1
		}
	}
	return -1
}

func wdTail(lines []string, end, n int) (text string, idx []int) {
	all := nonBlank(lines[:end])
	if len(all) > n {
		all = all[len(all)-n:]
	}
	var b strings.Builder
	for _, i := range all {
		b.WriteString(lines[i])
		b.WriteByte('\n')
	}
	return b.String(), all
}

const watchdogConvChars = 300

func wdConvKey(lines []string, end int) string {
	text, _ := wdTail(lines, end, 4*watchdogRegionLines)
	n := wdNorm(text)
	if n == "" {
		return ""
	}
	if len(n) > watchdogConvChars {
		n = n[len(n)-watchdogConvChars:]
	}
	h := fnv.New64a()
	_, _ = h.Write([]byte(n))
	return strconv.FormatUint(h.Sum64(), 16)
}

func claudeLimitTextKey(screen string) string {
	lines := strings.Split(screen, "\n")
	end := len(lines)
	if top := wdBoxTop(lines); top >= 0 {
		end = top
	}
	_, idx := wdTail(lines, end, 4*watchdogRegionLines)
	var raw strings.Builder
	banner := false
	for _, i := range idx {
		if _, prompt := claudeUserPromptText(lines[i]); !prompt {
			raw.WriteString(lines[i])
			banner = banner || claudeLimitBannerRowRe().MatchString(wdNorm(lines[i]))
		}
	}
	if !banner && analyzeScreen(screen).Limit == "" && !claudeRateLimitMenuOpen(screen) {
		return ""
	}
	return claudeNewestResetKey(matchForm([]byte(raw.String())), claudeFailoverNow())
}

func claudeNewestResetKey(text string, now time.Time) string {
	all := claudeBannerResetRe().FindAllStringIndex(text, -1)
	if len(all) == 0 {
		return ""
	}
	w, ok := claudeBannerWindowOf(text[all[len(all)-1][0]:], now)
	if !ok {
		return ""
	}
	return w.key()
}

func claudeUserPromptText(row string) (string, bool) {
	if rest, ok := strings.CutPrefix(strings.TrimSpace(row), "❯ "); ok && strings.TrimSpace(rest) != "" {
		return rest, true
	}
	return "", false
}

var claudeLimitBannerRowRe = lazyRe(`you'?vehityour`)

func claudeUserPromptRows(screen string) (rows map[string]int, ok bool) {
	lines := strings.Split(screen, "\n")
	top := wdBoxTop(lines)
	if top < 0 {
		return nil, false
	}
	_, idx := wdTail(lines, top, claudeUserPromptRowLines)
	rows = map[string]int{}
	banner := -1
	for k, i := range idx {
		if claudeLimitBannerRow(lines[i]) {
			banner = k
		}
	}
	if banner < 0 {
		return rows, true
	}
	for _, i := range idx[banner+1:] {
		if text, prompt := claudeUserPromptText(lines[i]); prompt {
			n := wdNorm(text)
			if len(n) > 120 {
				n = n[:120]
			}
			h := fnv.New64a()
			_, _ = h.Write([]byte(n))
			rows[strconv.FormatUint(h.Sum64(), 16)]++
		}
	}
	return rows, true
}

var claudeLimitBannerRowStart = lazyRe(`^you'?vehityour`)

const claudeBannerLeadGlyphs = "⎿⏺●○│┃•·"

func claudeLimitBannerRow(row string) bool {
	return claudeLimitBannerRowStart().MatchString(strings.TrimLeft(wdNorm(row), claudeBannerLeadGlyphs))
}

const claudeBannerAnchorLines = 200

func claudeBelowNewestBanner(screen string, n int) string {
	text, _ := claudeBelowNewestBannerFound(screen, n)
	return text
}

func claudeBelowNewestBannerFound(screen string, n int) (text string, found bool) {
	lines := strings.Split(screen, "\n")
	_, narrow := wdTail(lines, len(lines), n)
	_, wide := wdTail(lines, len(lines), claudeBannerAnchorLines)
	banner := -1
	for k, i := range wide {
		if claudeLimitBannerRow(lines[i]) {
			banner = k
		}
	}
	if banner < 0 {
		return "", false
	}
	from := 0
	if len(narrow) > 0 {
		from = narrow[0]
	}
	var b strings.Builder
	for _, i := range wide[banner+1:] {
		if i >= from {
			b.WriteString(wdNorm(lines[i]))
		}
	}
	return b.String(), true
}

const claudeUserPromptRowLines = 60

func analyzeScreen(screen string) screenFacts {
	lines := strings.Split(screen, "\n")
	f := screenFacts{Box: claudeInputBox(screen), Shell: claudeScreenEndsAtShell(screen)}
	if f.Box == claudeInputDraft {
		f.Draft = wdDraftText(lines)
	}

	end := len(lines)
	top := wdBoxTop(lines)
	if top >= 0 {
		end = top
	}
	region, idx := wdTail(lines, end, watchdogRegionLines)
	norm := wdNorm(region)
	if top >= 0 {
		f.ConvKey = wdConvKey(lines, end)
	}
	candLimit := firstMarker(wdLimitMarkers, norm)
	candError := ""
	if candLimit == "" {
		candError = firstMarker(wdErrorMarkers, norm)
	}
	if candLimit != "" || candError != "" {
		liveLimit, liveError := wdLiveMarkers(wdBlocks(lines, idx))
		if candLimit != "" {
			f.Limit = liveLimit
			if f.Limit != "" {
				f.LimitKey = wdMarkerKey(lines, idx, wdLimitMarkers, false)
			}
		} else {
			f.Error = liveError
			if f.Error != "" {
				f.ErrorKey = wdMarkerKey(lines, idx, wdErrorMarkers, true)
			}
		}
	}

	bottom, _ := wdTail(lines, len(lines), watchdogDialogLines)
	bn := wdNorm(bottom)
	f.Trust = firstMarker(wdTrustMarkers, bn)
	f.Dialog = firstMarker(wdDialogMarkers, bn)
	return f
}

type wdBlock struct {
	glyph rune
	first string
	norm  string
}

func wdRowGlyph(row string) (glyph rune, body string) {
	t := strings.TrimSpace(row)
	r, size := utf8.DecodeRuneInString(t)
	switch r {
	case '⎿', '⏺', '●':
		return r, strings.TrimSpace(t[size:])
	}
	return 0, t
}

func wdAPIErrorShape(body string) bool {
	s := matchForm([]byte(body))
	return strings.HasPrefix(s, "APIError:") || strings.HasPrefix(s, "APIError(")
}

var wdLimitShapeRe = lazyRe(`^(you'?ve(hit|reached)your|(claude)?usagelimitreached|(5-?hour|weekly|session|opus|sonnet)limitreached|limitreached)`)

func wdLimitShape(body string) bool { return wdLimitShapeRe().MatchString(wdNorm(body)) }

func wdBlocks(lines []string, idx []int) []wdBlock {
	var blocks []wdBlock
	for _, i := range idx {
		glyph, body := wdRowGlyph(lines[i])
		n := wdNorm(lines[i])
		if glyph != 0 || len(blocks) == 0 || wdAPIErrorShape(body) || wdLimitShape(body) {
			blocks = append(blocks, wdBlock{glyph: glyph, first: body, norm: n})
			continue
		}
		blocks[len(blocks)-1].norm += n
	}
	return blocks
}

func (b wdBlock) qualified(limit bool) bool {
	switch {
	case b.glyph == '⎿', strings.Contains(b.norm, wdAgentTerminated):
		return true
	case limit:
		return b.glyph == 0 && wdLimitShape(b.first)
	}
	return wdAPIErrorShape(b.first)
}

func (b wdBlock) marker(ms []wdMarker, limit bool) string {
	for _, m := range ms {
		if m.match(b.norm) && (m.anywhere || b.qualified(limit)) {
			return m.name
		}
	}
	return ""
}

func wdLiveMarkers(blocks []wdBlock) (limit, errName string) {
	lastAnswer := -1
	for i, b := range blocks {
		if (b.glyph == '⏺' || b.glyph == '●') && b.marker(wdLimitMarkers, true) == "" && b.marker(wdErrorMarkers, false) == "" {
			lastAnswer = i
		}
	}
	live := blocks[lastAnswer+1:]
	return wdLiveMarker(wdLimitMarkers, live, true), wdLiveMarker(wdErrorMarkers, live, false)
}

func wdLiveMarker(ms []wdMarker, live []wdBlock, limit bool) string {
	for _, m := range ms {
		for _, b := range live {
			if m.match(b.norm) && (m.anywhere || b.qualified(limit)) {
				return m.name
			}
		}
	}
	return ""
}

func wdDraftText(lines []string) string {
	return strings.TrimSpace(strings.Join(wdDraftRows(lines), "\n"))
}

func wdDraftRows(lines []string) []string {
	raw := wdDraftRawRows(lines)
	if raw == nil {
		return nil
	}
	parts := make([]string, len(raw))
	for i, r := range raw {
		parts[i] = r.text
	}
	return parts
}

type wdDraftRow struct {
	text  string
	width int
}

func wdDraftRawRows(lines []string) []wdDraftRow {
	rowOf := func(l, text string) wdDraftRow {
		w := strings.TrimRight(strings.TrimRight(l, " \t"), "│")
		return wdDraftRow{text: text, width: utf8.RuneCountInString(strings.TrimRight(w, " \t"))}
	}
	for i := len(lines) - 1; i >= 1; i-- {
		rest, prompt := claudePromptText(lines[i])
		if !prompt || !isClaudeRule(lines[i-1]) {
			continue
		}
		parts := []wdDraftRow{rowOf(lines[i], rest)}
		for _, l := range lines[i+1:] {
			if isClaudeRule(l) {
				break
			}
			if t := claudeBoxText(l); t != "" {
				parts = append(parts, rowOf(l, t))
			}
		}
		return parts
	}
	return nil
}

func wdMarkerKey(lines []string, regionIdx []int, ms []wdMarker, place bool) string {
	line, from := "", 0
	for k := len(regionIdx) - 1; k >= 0; k-- {
		n := wdNorm(lines[regionIdx[k]])
		if firstMarker(ms, n) != "" {
			line, from = n, len(regionIdx)-1-k
			break
		}
	}
	if line == "" {
		var b strings.Builder
		for _, i := range regionIdx {
			b.WriteString(wdNorm(lines[i]))
		}
		line = b.String()
	}
	h := fnv.New64a()
	_, _ = h.Write([]byte(line))
	key := strconv.FormatUint(h.Sum64(), 16)
	if place {
		key += "@" + strconv.Itoa(from)
	}
	return key
}

type paneSnap struct {
	LastOutput                                               time.Time
	OperatorInputAt                                          time.Time
	HookErrorAt                                              time.Time
	BoundUntil, EarliestReset                                time.Time
	BoundResetAt                                             time.Time
	ID, Title, Agent                                         string
	ExitedReason                                             string
	Screen                                                   string
	ProbeState                                               string
	HookErrorKey                                             string
	AcceptBlock                                              string
	BoundAccount                                             string
	Claude                                                   bool
	Dormant, DormantRestorable                               bool
	Exited                                                   bool
	ScreenOK                                                 bool
	ToolBusy                                                 bool
	HookUsable, HookBusy, HookError, HookExited              bool
	HookConvKnown, HookConvMoved                             bool
	Latched, SwitchRunning, HoldActive, WaitActive, Cooldown bool
	AccountsKnown, UsableOther, AllExhausted                 bool
}

func (p paneSnap) busyNow() bool {
	if p.HookUsable {
		return p.HookBusy
	}
	return p.ProbeState == "busy" || p.ToolBusy
}

type paneVerdict struct {
	Verdict PaneVerdict
	Reason  string
	Marker  string
	Key     string
	Action  watchdogAction
	MinHold time.Duration
}

func quietFor(now, at time.Time) time.Duration {
	if at.IsZero() {
		return 1<<62 - 1
	}
	return now.Sub(at)
}

func classifyPane(p paneSnap, now time.Time) paneVerdict {
	var f screenFacts
	if p.ScreenOK {
		f = analyzeScreen(p.Screen)
	}
	if v, ok := classifyPaneState(p, f); ok {
		return v
	}
	if q := quietFor(now, p.LastOutput); q < watchdogWorkingWindow {
		return paneVerdict{Verdict: VerdictWorking, Reason: "output in the last 2 minutes"}
	}
	if p.busyNow() {
		return paneVerdict{Verdict: VerdictWorking, Reason: "claude is busy"}
	}
	if v, ok := classifyClaudeScreen(p, f, now); ok {
		return v
	}
	if quietFor(now, p.LastOutput) >= watchdogIdleLong && !p.LastOutput.IsZero() {
		return paneVerdict{Verdict: VerdictIdleLong, Reason: "no output for 6 hours"}
	}
	return paneVerdict{Verdict: VerdictIdle, Reason: "the pane waits at its prompt"}
}

func classifyPaneState(p paneSnap, f screenFacts) (v paneVerdict, ok bool) {
	if v, ok := classifyPaneRun(p); ok {
		return v, true
	}
	return classifyPaneScreenState(p, f)
}

func classifyPaneRun(p paneSnap) (v paneVerdict, ok bool) {
	switch {
	case p.Dormant:
		if p.DormantRestorable {
			return paneVerdict{Verdict: VerdictDormantShouldBeLive, Reason: "the pane has no PTY and the restore policy is on"}, true
		}
		return paneVerdict{Verdict: VerdictIdle, Reason: "the pane has no PTY and the restore policy is off"}, true
	case p.SwitchRunning:
		return paneVerdict{Verdict: VerdictWorking, Reason: "an account switch is running"}, true
	case p.Exited:
		reason := "the agent exited and a shell shows"
		if p.ExitedReason != "" {
			reason += ": " + p.ExitedReason
		}
		return paneVerdict{Verdict: VerdictExited, Reason: reason}, true
	}
	return paneVerdict{}, false
}

func classifyPaneScreenState(p paneSnap, f screenFacts) (v paneVerdict, ok bool) {
	switch {
	case p.HookExited:
		return paneVerdict{Verdict: VerdictExited, Reason: "SessionEnd was reported and no claude process runs", Marker: "hook-session-end"}, true
	case p.ScreenOK && f.Shell:
		return paneVerdict{Verdict: VerdictExited, Reason: "a shell prompt is the last line of the screen", Marker: "shell-prompt"}, true
	case f.Trust != "":
		return paneVerdict{Verdict: VerdictTrustDialog, Reason: "the folder trust dialog is open", Marker: f.Trust}, true
	case f.Dialog != "":
		return paneVerdict{Verdict: VerdictWaitingForOperator, Reason: "a dialog waits for an answer", Marker: f.Dialog}, true
	case p.ProbeState == "waiting":
		return paneVerdict{Verdict: VerdictWaitingForOperator, Reason: "the session file of claude says waiting", Marker: "session-file"}, true
	}
	return paneVerdict{}, false
}

func classifyClaudeScreen(p paneSnap, f screenFacts, now time.Time) (v paneVerdict, ok bool) {
	if !p.Claude || !p.ScreenOK {
		return paneVerdict{}, false
	}
	if f.Limit != "" {
		return classifyLimit(p, f, now), true
	}
	errMarker, errKey := f.Error, f.ErrorKey
	if p.hookErrorStands(f) {
		errMarker, errKey = "hook-stop-failure", p.HookErrorKey
	}
	if errMarker == "" {
		return paneVerdict{}, false
	}
	if quietFor(now, p.LastOutput) >= watchdogErrorQuiet && quietFor(now, p.OperatorInputAt) >= watchdogErrorQuiet {
		return paneVerdict{Verdict: VerdictErrorStalled, Reason: "an API error is the last message and the pane is quiet",
			Marker: errMarker, Key: errKey, Action: actionResume}, true
	}
	return paneVerdict{Verdict: VerdictIdle, Reason: "an error text shows; the watchdog waits for 10 quiet minutes", Marker: errMarker}, true
}

const claudeHookErrorRedrawMargin = time.Minute

func (p paneSnap) hookErrorStands(f screenFacts) bool {
	if !p.HookError {
		return false
	}
	if f.Error != "" {
		return true
	}
	if p.HookConvKnown {
		return !p.HookConvMoved
	}
	return !p.LastOutput.After(p.HookErrorAt.Add(claudeHookErrorRedrawMargin))
}

func classifyLimit(p paneSnap, f screenFacts, now time.Time) paneVerdict {
	v := paneVerdict{Verdict: VerdictLimitStuck, Marker: f.Limit}
	resetNote := ""
	if !p.EarliestReset.IsZero() {
		resetNote = "; earliest reset " + p.EarliestReset.Format(time.RFC3339)
	}
	switch {
	case p.AllExhausted:
		v.Verdict, v.Reason = VerdictWaitingForReset, "every account is out of quota"+resetNote
	case p.failoverHasLimit():
		v.Reason = "the failover machine has the limit in hand (" + wdHandReason(p) + ")"
	case !p.AccountsKnown:
		v.Reason = "limit text shows; the account registry cannot answer"
	case wdBoundActive(p, now) && p.UsableOther:
		v.Reason, v.Action, v.MinHold = "limit text shows and another account can take the pane", actionRecheck, watchdogLimitHold
	case wdBoundActive(p, now):
		v.Verdict = VerdictWaitingForReset
		v.Reason = "no other account can take the pane" + resetNote
		if p.EarliestReset.IsZero() && !p.BoundUntil.IsZero() {
			v.Reason += "; the bound account resets " + p.BoundUntil.Format(time.RFC3339)
		}
	default:
		v.Reason, v.Action, v.MinHold = "the limit window ended and the pane still shows the limit", actionResume, watchdogLimitHold
		v.Key = f.LimitKey + "@" + wdResetKey(p.BoundResetAt)
	}
	return v
}

func (p paneSnap) failoverHasLimit() bool {
	return p.Latched || p.WaitActive || p.HoldActive || p.Cooldown
}

func wdResetKey(t time.Time) string {
	if t.IsZero() {
		return "0"
	}
	return strconv.FormatInt(t.Unix(), 10)
}

func wdBoundActive(p paneSnap, now time.Time) bool {
	return !p.BoundUntil.IsZero() && now.Before(p.BoundUntil.Add(watchdogResetGrace))
}

func wdHandReason(p paneSnap) string {
	switch {
	case p.SwitchRunning:
		return "switch running"
	case p.HoldActive:
		return "manual switch held"
	case p.WaitActive:
		return "waiting for an idle claude"
	case p.Cooldown:
		return "cooldown"
	}
	return "latch set"
}

type guardResult struct {
	Block         string
	NeedsOperator bool
}

func watchdogGuard(p paneSnap, v paneVerdict, now time.Time) guardResult {
	if v.Action == actionNone {
		return guardResult{}
	}
	if block := watchdogMachineBlock(p); block != "" {
		return guardResult{Block: block}
	}
	if v.Action == actionRecheck {
		return guardResult{}
	}
	return watchdogResumeGuard(p, now)
}

func watchdogMachineBlock(p paneSnap) string {
	switch {
	case p.SwitchRunning:
		return "an account switch is running"
	case p.HoldActive:
		return "a manual switch is held"
	case p.WaitActive:
		return "the failover waits for an idle claude"
	case p.Cooldown:
		return "the switch cooldown is active"
	case p.Latched:
		return "the limit latch is set"
	}
	return ""
}

func watchdogResumeGuard(p paneSnap, now time.Time) guardResult {
	f := analyzeScreen(p.Screen)
	switch {
	case !p.ScreenOK:
		return guardResult{Block: "the screen cannot be read"}
	case p.AcceptBlock != "":
		return guardResult{Block: "typing is blocked: " + p.AcceptBlock}
	case quietFor(now, p.LastOutput) < watchdogWorkingWindow || p.busyNow():
		return guardResult{Block: "the pane is working"}
	case quietFor(now, p.OperatorInputAt) < watchdogOperatorQuiet:
		return guardResult{Block: "the operator typed in the last 10 minutes"}
	}
	return watchdogBoxGuard(f)
}

func watchdogBoxGuard(f screenFacts) guardResult {
	switch {
	case f.Box == claudeInputDraft && f.Draft != watchdogContinue:
		return guardResult{Block: "the input box holds a draft", NeedsOperator: true}
	case f.Box != claudeInputEmpty && f.Box != claudeInputDraft:
		return guardResult{Block: "the input box is not provably there"}
	}
	return guardResult{}
}
