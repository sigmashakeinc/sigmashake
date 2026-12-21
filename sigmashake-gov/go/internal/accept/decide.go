package accept

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/sigmashakeinc/ssg-go/internal/terminal"
)

const (
	KindPermission = "permission"
	KindFormSingle = "form-single"
	KindFormMulti  = "form-multi"
	KindFormSubmit = "form-submit"
	KindSkip       = "skip"
)

const (
	SkipNoFooter       = "no-footer"
	SkipQuotaScreen    = "quota-screen"
	SkipPowerDeny      = "power-deny"
	SkipNotAllowlisted = "not-allowlisted"
	SkipUnknown        = "unknown"
	SkipBadOptions     = "bad-options"
	SkipNoYesOption    = "no-yes-option"
	SkipDestructive    = "destructive"
	SkipNoRecommended  = "no-recommended"
	SkipDialogCut      = "dialog-cut"
	SkipHumanInput     = "human-input"
	SkipSSGAsk         = "ssg-governance-ask"
	SkipBuiltinYesNo   = "builtin-yes-no"
	SkipPersistent     = "persistent-only"
	SkipRisky          = "risky-command"
	SkipAPIKeyPrompt   = "api-key-prompt"
)

const (
	tailRows   = 45
	footerRows = 6
	quotaRows  = 15
	maxExcerpt = 240
	maxLabel   = 120
	sigContext = 4

	oneFormTail = 4
	oneFormGap  = 3

	maxJudgeText = 4096
)

const (
	keyTab   = "\t"
	keyUp    = "\x1b[A"
	keyDown  = "\x1b[B"
	keyEnter = "\r"
)

type Decision struct {
	//goperf:ignore GP001 the field order of the exported type is fixed so no consumer is affected
	Options         []string
	Chosen          []string
	Kind            string
	Keys            string
	Label           string
	Excerpt         string
	SessionCwd      string
	SessionRepoRoot string
	Skip            string
	Sig             string
	Text            string
	EventText       string
	RiskyPattern    string
	AskPath         string
	AskMarker       string
	Cols            int
	Framed          bool
	Dialog          bool
	Truncated       bool
	Risky           bool
	Persistent      bool

	acct    bool
	cutPre  *Decision
	cutWhy  string
	vis     []string
	rescued bool
	hookAsk *EgressAsk

	settleFree bool
	lookAt     time.Time
	unreadable bool
}

type option struct {
	n       int
	label   string
	box     bool
	cut     bool
	checked bool
	cursor  bool
	row     int
}

var (
	footerRe       = regexp.MustCompile(`(?i)Esc to cancel|Enter to select|Submit answers|Tab/Arrow keys`)
	formBarRe      = regexp.MustCompile(`←.*Submit`)
	mergedRe       = regexp.MustCompile(` {2,}(\d+)\. `)
	optionRe       = regexp.MustCompile(`^[\s│]*(❯\s*)?(\d+)\.\s+(?:(\[[ x✔✓×]\])\s*)?(.*?)[\s│]*$`)
	borderRe       = regexp.MustCompile(`^[\s│]*[╭┌╔]?[─━═╌]{8,}`)
	solidBorderRe  = regexp.MustCompile(`^[\s│]*[╭┌╔]?[─━═]{8,}`)
	frameRuleRe    = regexp.MustCompile(`^[╭┌╔]?[─━═]{8,}`)
	frameDashRe    = regexp.MustCompile(`^[╭┌╔]?[─━═╌]{8,}`)
	toolHeaderRe   = regexp.MustCompile(`(?i)^[\s│]*(bash command|(edit|create|write|read|delete) file|fetch|tool use|web search|notebook edit)\s*$`)
	alwaysRe       = regexp.MustCompile(`(?i)^Yes\b.*(\balways\b|don.t ask again|\ballow all\b|\bsession\b)`)
	ssgGovRe       = regexp.MustCompile(`(?i)\bSSG governance\b|\bneeds a decision\b|\bApproval required\b`)
	editQuestionRe = regexp.MustCompile(`^[\s│]*Do you want to (?:make this edit to|create|overwrite|write(?: to)?)\s+\S`)
	footerRowRe    = regexp.MustCompile(`(?i)^[\s│]*(?:Esc to cancel\b|tab to amend · ctrl\+x r to report unwanted prompt · esc to cancel\b)`)
	hookAskRe      = regexp.MustCompile(`(?i)\bHook[\s│]+\w+:\S+[\s│]+requires[\s│]+confirmation\b`)
	yesLabelRe     = regexp.MustCompile(`(?i)^yes\b`)
	ownHeaderRe    = regexp.MustCompile(`^ {0,2}This will modify\s`)
	noLabelRe      = regexp.MustCompile(`(?i)^no\b`)
	oneHeaderRe    = regexp.MustCompile(`^[\s│]*☐ `)
	liveOneHeadRe  = regexp.MustCompile(`^[\s│]*Ask · \S`)
	liveTabBarRe   = regexp.MustCompile(`^[\s│]*Ask(?: {2,}\S+(?: \S+)*)+ {2,}(?:\S )?Submit[\s│]*$`)
	liveOneFootRe  = regexp.MustCompile(`(?i)^[\s│]*↑/↓ to navigate · enter to select · esc to cancel[\s│]*$`)
	liveTabFootRe  = regexp.MustCompile(`(?i)^[\s│]*(?:↑/↓ to navigate · )?←/→ to switch · enter to select · esc to cancel[\s│]*$`)
	typeRowRe      = regexp.MustCompile(`^[\s│]*(?:❯\s*)?\d+\.\s+Type something\b`)
	chatRowRe      = regexp.MustCompile(`^[\s│]*(?:❯\s*)?\d+\.\s+Chat about this\b`)
	pseudoRe       = regexp.MustCompile(`(?i)^(Type something|Chat about this|Other)\b`)
	destructiveRe  = regexp.MustCompile(`(?i)\b(exit|stop|kill|delete|discard|remove|reset|quit|abort)\b`)
	spaceRe        = regexp.MustCompile(`\s+`)
	apiKeyTitleRe  = regexp.MustCompile(`^[\s│]*Detected a custom API key in your environment[\s│]*$`)
	apiKeyRowRe    = regexp.MustCompile(`^[\s│]*ANTHROPIC_API_KEY:[ \t]*\S.*$`)
	apiKeyShownRe  = regexp.MustCompile(`^[\s│]*ANTHROPIC_API_KEY:[ \t]*sk-ant-\.\.\.([^\s│]+)[\s│]*$`)
	apiKeyMaskRe   = regexp.MustCompile(`^[\s│]*ANTHROPIC_API_KEY:[ \t]*sk-ant-`)
	apiKeyAskRe    = regexp.MustCompile(`^[\s│]*Do you want to use this API key\?[\s│]*$`)
	apiKeyYesRe    = regexp.MustCompile(`^[\s│]*(❯)?[ \t]*Yes[\s│]*$`)
	apiKeyNoRe     = regexp.MustCompile(`^[\s│]*(❯)?[ \t]*No \(recommended\)[\s│]*$`)
	apiKeyFooterRe = regexp.MustCompile(`(?i)^[\s│]*Enter to confirm\s+·\s+Esc to cancel[\s│]*$`)
)

var denyRes = []*regexp.Regexp{
	regexp.MustCompile(`nvidia-smi[^\n]*(-pl|--power-limit|-rgc|--reset-gpu-clocks|-pm[=\s]*0|--persistence-mode[=\s]*0)`),
	regexp.MustCompile(`scaling_max_freq`),
	regexp.MustCompile(`cpufreq/boost`),
	regexp.MustCompile(`cpu_power_limit\.sh[^\n]*--reset`),
	regexp.MustCompile(`systemctl\b[^\n]*\b(stop|disable|mask)\b[^\n]*(gpu-powercap|cpu-power-limit)`),
	regexp.MustCompile(`systemctl\b[^\n]*\b(start|restart)\b[^\n]*(sigmashake-ollama|sigmashake-navi-tts)`),
}

func Decide(screen string) Decision {
	if d, _, ok := decideAccountCopy(screen, nil, ""); ok {
		return d
	}
	rows, gaps := keptRowsGap(screen)
	tail := rows[max(0, len(rows)-tailRows):]
	footer := strings.Join(tail[max(0, len(tail)-footerRows):], "\n")
	if !footerRe.MatchString(footer) {
		if d, ok := unreadableAccountDialog(rows); ok {
			return d
		}
		return Decision{Kind: KindSkip, Skip: SkipNoFooter}
	}
	lines, src := splitRowsSrc(tail)
	api, isAPIKey := parseAPIKeyDialog(lines)
	if masked, changed := maskAPIKeyRows(tail); changed {
		tail = masked
		lines, src = splitRowsSrc(masked)
	}
	if terminal.ClassifyProviderQuota(strings.Join(rows[max(0, len(rows)-quotaRows):], "\n")) != terminal.QuotaNone {
		return skip(SkipQuotaScreen, genericExcerpt(lines))
	}
	if hit := deniedText(tail); hit != "" {
		return skip(SkipPowerDeny, hit)
	}
	if isAPIKey {
		return api.decision(lines)
	}
	anchor, shape := formShape(tail, lines, src, footer)
	if shape == dialogNone {
		return skip(SkipNotAllowlisted, genericExcerpt(lines))
	}
	ev := topEvidence{tailCut: len(rows) > tailRows, frameAbove: frameAboveTail(rows, len(rows)-len(tail)), blankAbove: blankAbove(gaps[len(rows)-len(tail):], src, len(rows) <= tailRows)}
	d := decideDialog(lines, anchor, shape, ev)
	if path, marker := ssgAskSign(lines, tail, anchor, shape); path != "" {
		d.AskPath, d.AskMarker = path, marker
	}
	return d
}

func ssgAskSign(lines, tail []string, anchor, shape int) (path, marker string) {
	whole := strings.Join(tail, "\n")
	if m := hookAskRe.FindString(whole); m != "" {
		return AskPathHookRow, markerOf(m)
	}
	block := whole
	if shape == dialogPermission {
		block = strings.Join(lines[blockStart(lines, anchor):], "\n")
	}
	if m := ssgGovMatch(block); m != "" {
		return AskPathSSGText, markerOf(m)
	}
	return "", ""
}

var manualBeforeRe = regexp.MustCompile(`(?i)\bmanual[\s│]*$`)

func ssgGovMatch(block string) string {
	for _, loc := range ssgGovRe.FindAllStringIndex(block, -1) {
		m := block[loc[0]:loc[1]]
		if strings.EqualFold(m, "approval required") && manualBeforeRe.MatchString(block[:loc[0]]) {
			continue
		}
		return m
	}
	return ""
}

const (
	AskPathHookRow = "hook-row"
	AskPathSSGText = "ssg-text"
	AskPathBuiltin = "builtin"
)

const maxMarker = 60

func markerOf(s string) string {
	s = strings.Trim(spaceRe.ReplaceAllString(strings.ReplaceAll(s, "│", " "), " "), " ")
	return truncate(s, maxMarker)
}

func questionRows(lines []string) (permRow, formRow int) {
	permRow, formRow = -1, -1
	for i, l := range lines {
		if strings.Contains(l, "Do you want") {
			permRow = i
		}
		if formBarRe.MatchString(l) || liveTabBar(lines, i) {
			formRow = i
		}
	}
	return permRow, formRow
}

func liveTabBar(lines []string, i int) bool {
	last := len(lines) - 1
	return i > 0 && i < last && liveTabBarRe.MatchString(lines[i]) && solidBorderRe.MatchString(lines[i-1]) &&
		liveTabFootRe.MatchString(lines[last]) && !hasRowMatching(lines[i+1:last], solidBorderRe)
}

func hasRowMatching(rows []string, re *regexp.Regexp) bool {
	for _, l := range rows {
		if re.MatchString(l) {
			return true
		}
	}
	return false
}

func dialogShape(lines []string, footer string) (anchor, shape int) {
	permRow, formRow := questionRows(lines)
	oneRow := oneQuestionRow(lines)
	oneForm := oneRow >= 0 && oneRow > formRow
	switch {
	case isPermission(lines, footer, permRow, formRow, oneForm):
		return permRow, dialogPermission
	case oneForm:
		return oneRow, dialogOneQuestion
	case formRow >= 0:
		return formRow, dialogForm
	}
	return -1, dialogNone
}

func isTabForm(lines []string, permRow, formRow int) bool {
	return formRow >= 0 && permRow > formRow && pseudoRowBelow(lines, permRow)
}

func isPermission(lines []string, footer string, permRow, formRow int, oneForm bool) bool {
	return permRow >= 0 && permRow > formRow && !oneForm && !isTabForm(lines, permRow, formRow) &&
		strings.Contains(strings.ToLower(footer), "esc to cancel")
}

func pseudoRowBelow(lines []string, from int) bool {
	for _, l := range lines[from+1:] {
		if typeRowRe.MatchString(l) || chatRowRe.MatchString(l) {
			return true
		}
	}
	return false
}

func oneQuestionRow(lines []string) int {
	if at := legacyOneQuestionRow(lines); at >= 0 {
		return at
	}
	return liveOneQuestionRow(lines)
}

func liveOneQuestionRow(lines []string) int {
	last := len(lines) - 1
	if last < 2 || !liveOneFootRe.MatchString(lines[last]) {
		return -1
	}
	typ := rowUp(lines, typeRowRe, last-1, last-oneFormTail)
	if typ < 0 || hasOptionRow(lines[typ+1:last]) {
		return -1
	}
	for i := typ - 1; i > 0; i-- {
		if solidBorderRe.MatchString(lines[i]) {
			return -1
		}
		if liveOneHeadRe.MatchString(lines[i]) && solidBorderRe.MatchString(lines[i-1]) {
			return i
		}
	}
	return -1
}

func legacyOneQuestionRow(lines []string) int {
	chat := rowUp(lines, chatRowRe, len(lines)-1, len(lines)-1-oneFormTail)
	if chat < 0 {
		return -1
	}
	if hasOptionRow(lines[chat+1:]) {
		return -1
	}
	typ := rowUp(lines, typeRowRe, chat-1, chat-oneFormGap)
	return headerAbove(lines, typ)
}

func formShape(tail, lines []string, src []int, footer string) (anchor, shape int) {
	anchor, shape = dialogShape(lines, footer)
	if shape == dialogForm && !formBarIsHead(lines, anchor, len(tail) >= tailRows) {
		return -1, dialogNone
	}
	if shape != dialogNone && (inToolOutput(tail, src[anchor]) || optionsInToolOutput(tail, lines, src, anchor) || footerInToolOutput(tail, src[anchor])) {
		return -1, dialogNone
	}
	return anchor, shape
}

func formBarIsHead(lines []string, anchor int, tailFull bool) bool {
	if liveTabBar(lines, anchor) {
		return true
	}
	foot := menuFooterRow(lines)
	if foot < 0 {
		foot = len(lines)
	}
	if !hasRowMatching(lines[:foot], frameRuleRe) {
		return !proseFormBar(lines, anchor, tailFull) && !menuBreakBelow(lines[anchor+1:foot])
	}
	return menuHeadRow(lines, foot) == anchor
}

func proseFormBar(lines []string, anchor int, tailFull bool) bool {
	if proseOrPromptRow(lines[anchor]) {
		return true
	}
	for i := anchor - 1; i >= 0; i-- {
		if strings.TrimSpace(lines[i]) == "" || colZeroQuestionRow(lines[i]) {
			continue
		}
		return true
	}
	return tailFull
}

func colZeroQuestionRow(row string) bool {
	r, _ := utf8.DecodeRuneInString(row)
	return unicode.IsLetter(r) && strings.HasSuffix(strings.TrimRight(row, " \t"), "?")
}

func agentBulletRow(row string) bool {
	return strings.HasPrefix(row, "●") || strings.HasPrefix(row, "⏺")
}

func proseOrPromptRow(row string) bool {
	return agentBulletRow(row) || strings.HasPrefix(row, "❯")
}

func menuBreakBelow(rows []string) bool {
	for _, row := range rows {
		if !optionRe.MatchString(row) && (strings.HasPrefix(row, "❯ /") || agentBulletRow(row)) {
			return true
		}
	}
	return false
}

func footerInToolOutput(tail []string, anchorRow int) bool {
	for i := len(tail) - 1; i >= max(0, len(tail)-footerRows); i-- {
		if !footerRe.MatchString(tail[i]) {
			continue
		}
		for j := anchorRow + 1; j <= i; j++ {
			if toolOutputMarkerAt(tail, j) {
				return true
			}
		}
		return inToolOutput(tail, i)
	}
	return false
}

func optionsInToolOutput(tail, lines []string, src []int, anchor int) bool {
	opts, first, _ := parseOptions(lines, anchor)
	for _, o := range opts {
		if inToolOutput(tail, src[o.row]) {
			return true
		}
	}
	for i := src[anchor] + 1; first >= 0 && i <= src[first]; i++ {
		if toolOutputMarkerAt(tail, i) {
			return true
		}
	}
	return false
}

func toolOutputMarkerRow(row string) bool {
	return strings.HasPrefix(strings.TrimLeftFunc(row, unicode.IsSpace), "⎿")
}

func gutterMarkerRow(row string) bool {
	if !startsWithSpace(row) {
		return false
	}
	rest := strings.TrimLeftFunc(row, func(r rune) bool { return unicode.IsSpace(r) || r == '│' })
	return strings.HasPrefix(rest, "⎿")
}

func toolOutputMarkerAt(lines []string, i int) bool {
	return toolOutputMarkerRow(lines[i]) || gutterMarkerRow(lines[i]) && !underFrameRule(lines, i)
}

func underFrameRule(lines []string, i int) bool {
	for j := i - 1; j >= 0; j-- {
		l := lines[j]
		if leadingSpace(l) <= 2 && toolHeaderRe.MatchString(l) {
			return true
		}
		if l != "" && !startsWithSpace(l) {
			return frameDashRe.MatchString(l)
		}
	}
	return false
}

func promptRow(row string) bool {
	return strings.HasPrefix(row, "❯")
}

func startsWithSpace(s string) bool {
	r, _ := utf8.DecodeRuneInString(s)
	return unicode.IsSpace(r)
}

func inToolOutput(lines []string, row int) bool {
	if toolOutputMarkerAt(lines, row) {
		return true
	}
	for i := row - 1; i >= 0; i-- {
		if toolOutputMarkerAt(lines, i) {
			return true
		}
		if l := lines[i]; l != "" && !startsWithSpace(l) && !promptRow(l) {
			return false
		}
	}
	return false
}

func rowUp(lines []string, re *regexp.Regexp, from, low int) int {
	for i := from; i >= 0 && i >= low; i-- {
		if re.MatchString(lines[i]) {
			return i
		}
	}
	return -1
}

func hasOptionRow(rows []string) bool {
	for _, l := range rows {
		if optionRe.MatchString(l) {
			return true
		}
	}
	return false
}

func headerAbove(lines []string, from int) int {
	for i := from - 1; i >= 0; i-- {
		if oneHeaderRe.MatchString(lines[i]) {
			return i
		}
	}
	return -1
}

func genericExcerpt(lines []string) string {
	idx := len(lines) - 1
	for i, l := range lines {
		if optionRe.MatchString(l) {
			idx = i
			break
		}
	}
	return excerptBefore(lines, idx)
}

func skip(reason, excerpt string) Decision {
	return Decision{Dialog: true, Kind: KindSkip, Skip: reason, Excerpt: truncate(excerpt, maxExcerpt)}
}

const (
	dialogPermission = iota
	dialogForm
	dialogOneQuestion
	dialogNone = -1
)

type topEvidence struct {
	tailCut    bool
	frameAbove bool
	blankAbove []bool
}

func decideDialog(lines []string, anchor int, shape int, ev topEvidence) Decision {
	perm := shape == dialogPermission
	opts, first, reason := parseOptions(lines, anchor)
	excerpt := questionExcerpt(lines, anchor, first, perm)
	if reason != "" {
		return skip(reason, excerpt)
	}
	d := pickOption(opts, shape)
	d.Dialog = true
	d.Excerpt = truncate(excerpt, maxExcerpt)
	d.Label = truncate(d.Label, maxLabel)
	top := blockStart(lines, anchor)
	d.Sig = signature(lines[sigFrom(anchor, top, perm):])
	if !perm && d.Skip == "" && humanTyping(lines, opts) {
		d.Skip = SkipHumanInput
	}
	if d.Skip != "" {
		d.Kind = KindSkip
		d.Keys = ""
		return d
	}
	return withJudgeText(d, lines, top, anchor, opts, perm, ev)
}

func pickOption(opts []option, shape int) Decision {
	if shape == dialogPermission {
		return pickPermission(opts)
	}
	return pickForm(opts, shape == dialogOneQuestion)
}

func withJudgeText(d Decision, lines []string, top, anchor int, opts []option, perm bool, ev topEvidence) Decision {
	from := anchor
	if perm {
		from = top
	}
	whole := strings.Join(lines[from:], "\n")
	text, cut := boundText(whole, maxJudgeText)
	if perm {
		d.vis = append([]string(nil), lines[top:anchor+1]...)
		var skip bool
		if text, cut, skip = permJudgeText(lines, top, anchor, text, cut, ev); skip {
			d.cutWhy = fmt.Sprintf("top=%d len=%d cut=%t topVisible=%t frameAbove=%t", top, len(whole), cut, dialogTopVisible(lines[:anchor], ev.blankAbove, ev.tailCut), ev.frameAbove)
			pre := onceForJudge(withJudgeOptions(d, opts))
			d.Kind, d.Keys, d.Skip = KindSkip, "", SkipDialogCut
			d.cutPre = &pre
			return d
		}
	}
	if name, hard := riskyScan(whole, classOf(lines, top, anchor, perm)); name != "" {
		d.Risky, d.RiskyPattern = true, name
		if hard {
			d.Kind, d.Keys, d.Skip = KindSkip, "", SkipRisky
			return d
		}
	}
	d.Text, d.Truncated = text, cut
	d.EventText = text
	if perm {
		from, framed := eventStart(lines, top, anchor)
		d.EventText, d.Framed = strings.Join(lines[from:], "\n"), framed
	}
	d = withJudgeOptions(d, opts)
	if perm {
		d = onceForJudge(d)
	}
	return d
}

func viewCutSkip(d Decision) Decision {
	if !d.Dialog || d.Kind != KindPermission || d.Framed {
		return d
	}
	d.cutWhy = "view-cut: the dialog frame is not on the screen"
	pre := d
	d.Kind, d.Keys, d.Skip = KindSkip, "", SkipDialogCut
	d.cutPre = &pre
	return d
}

func permJudgeText(lines []string, top, anchor int, text string, cut bool, ev topEvidence) (string, bool, bool) {
	topVisible := !ev.frameAbove && dialogTopVisible(lines[:anchor], ev.blankAbove, ev.tailCut)
	switch {
	case topVisible && editQuestionRe.MatchString(lines[anchor]):
		start, rejected := ownFrameStart(lines, top, anchor)
		text, cut = boundText(strings.Join(lines[start:], "\n"), maxJudgeText)
		return text, cut, rejected && cut
	case cut || !topVisible:
		return text, cut, true
	}
	return text, cut, false
}

func classOf(lines []string, top, anchor int, perm bool) riskyClass {
	if !perm {
		return riskyOther
	}
	if editQuestionRe.MatchString(lines[anchor]) {
		return riskyFile
	}
	return bashClass(lines[top:anchor+1], anchor-top)
}

func bashClass(rows []string, q int) riskyClass {
	header, start, sub, ok := findHeader(rows, q)
	if !ok || !shellHeaderRe.MatchString(header) {
		return riskyOther
	}
	end, ok := hookRowEnd(rows, start, q)
	if !ok {
		return riskyOther
	}
	if _, ok := bodyRows(rows, bodyRowIdx(rows, start, end, sub)); !ok {
		return riskyOther
	}
	if end == q {
		return riskyBash
	}
	if fullBox(rows[start]) {
		return riskyBash
	}
	if !messageAtHeaderColumn(rows, start, end, q) {
		return riskyOther
	}
	return riskyBashSSG
}

func fullBox(headerRow string) bool {
	return strings.HasPrefix(strings.TrimLeft(headerRow, " \t"), "│")
}

func messageAtHeaderColumn(rows []string, start, end, q int) bool {
	for _, r := range rows[end+1 : q] {
		if trimBorder(r) != "" && !realHookCol(rows[start], r) {
			return false
		}
	}
	return true
}

func withJudgeOptions(d Decision, opts []option) Decision {
	for _, o := range opts {
		d.Options = append(d.Options, truncate(o.label, maxLabel))
	}
	if len(d.Chosen) == 0 {
		d.Chosen = []string{d.Label}
	}
	return d
}

func ownFrameStart(lines []string, top, anchor int) (start int, rejected bool) {
	for i := anchor - 1; i > top; i-- {
		if !footerRowRe.MatchString(lines[i]) || !staleFooter(lines, top, i) {
			continue
		}
		if !staleCutSafe(lines, top, i, anchor) {
			rejected = true
			continue
		}
		return i + 1, rejected
	}
	return top, rejected
}

func staleCutSafe(lines []string, top, i, anchor int) bool {
	end := anchor
	if end-1 > i && frameDashRe.MatchString(lines[end-1]) {
		end--
	}
	if end <= i+1 {
		return false
	}
	if !framePairAbove(lines, top, i) {
		return true
	}
	for _, r := range lines[i+1 : end] {
		if frameRuleRe.MatchString(r) || frameHeader(r) || ownHeaderRe.MatchString(r) {
			return true
		}
	}
	return false
}

func framePairAbove(lines []string, top, i int) bool {
	for j := top; j < i; j++ {
		if framePairAt(lines, j) {
			return true
		}
	}
	return false
}

const staleQuestionRows = 8

func staleFooter(lines []string, top, i int) bool {
	m := optionRe.FindStringSubmatch(lines[i-1])
	if m == nil || !noLabelRe.MatchString(m[4]) {
		return false
	}
	for q := i - 2; q > 0 && q >= max(top, i-staleQuestionRows); q-- {
		if !editQuestionRe.MatchString(lines[q]) {
			continue
		}
		first := optionRe.FindStringSubmatch(lines[q+1])
		framed := frameDashRe.MatchString(lines[q-1]) || (i+1 < len(lines) && frameDashRe.MatchString(lines[i+1]))
		return framed && first != nil && first[2] == "1" && frameLevel(lines[q])
	}
	return false
}

func frameLevel(row string) bool {
	if leadingSpace(row) > 1 {
		return false
	}
	return !strings.HasPrefix(strings.TrimLeft(strings.TrimPrefix(row, "│"), " \t"), "│")
}

const neverTyped = " [never selected by the engine]"

func onceForJudge(d Decision) Decision {
	_, label, ok := plainYes(d)
	if !ok {
		return d
	}
	d.Chosen = []string{label}
	for i, o := range d.Options {
		if alwaysRe.MatchString(o) {
			d.Options[i] = o + neverTyped
		}
	}
	return d
}

func blockStart(lines []string, anchor int) int {
	border := rowDown(lines, solidBorderRe, anchor-1)
	header := rowDown(lines, toolHeaderRe, anchor-1)
	if header > 0 && solidBorderRe.MatchString(lines[header-1]) {
		header--
	}
	start := -1
	for _, i := range []int{border, header} {
		if i >= 0 && (start < 0 || i < start) {
			start = i
		}
	}
	return max(0, start)
}

func eventStart(lines []string, top, anchor int) (int, bool) {
	start := -1
	for i := anchor - 1; i >= top; i-- {
		if solidBorderRe.MatchString(lines[i]) {
			start = i
			break
		}
		if toolHeaderRe.MatchString(lines[i]) {
			start = i
			if i > top && solidBorderRe.MatchString(lines[i-1]) {
				start = i - 1
			}
			break
		}
	}
	if start < top {
		return top, false
	}
	return start, true
}

func rowDown(lines []string, re *regexp.Regexp, to int) int {
	for i := 0; i <= to && i < len(lines); i++ {
		if re.MatchString(lines[i]) {
			return i
		}
	}
	return -1
}

func dialogTopVisible(rows []string, blankAbove []bool, tailCut bool) bool {
	dashed, marked := false, false
	for i, r := range rows {
		if frameRuleRe.MatchString(r) && i < len(blankAbove) && blankAbove[i] {
			return true
		}
		dashed = dashed || frameDashRe.MatchString(r)
		marked = marked || solidBorderRe.MatchString(r) || toolHeaderRe.MatchString(r)
	}
	return dashed && !marked && !tailCut
}

func framePairAt(rows []string, i int) bool {
	return frameRuleRe.MatchString(rows[i]) && i+1 < len(rows) && frameHeader(rows[i+1])
}

// frameHeader reports whether row can be the dialog's own tool header: at most
// one leading space, and a "│" only in column 0 (the old full-box style). A
// "│" after leading whitespace is a body gutter, so that row is body content.
func frameHeader(row string) bool {
	if !toolHeaderRe.MatchString(row) || leadingSpace(row) > 1 {
		return false
	}
	return !strings.Contains(strings.TrimLeft(strings.TrimPrefix(row, "│"), " \t"), "│")
}

func leadingSpace(row string) int {
	row = strings.TrimPrefix(row, "│")
	return len(row) - len(strings.TrimLeft(row, " \t"))
}

func frameAboveTail(rows []string, tailStart int) bool {
	for i := 0; i < tailStart && i < len(rows); i++ {
		if framePairAt(rows, i) {
			return true
		}
	}
	return false
}

func humanTyping(lines []string, opts []option) bool {
	lastReal := 0
	for _, o := range opts {
		if pseudoRe.MatchString(o.label) {
			if o.cursor {
				return true
			}
			continue
		}
		lastReal = o.row
	}
	for _, l := range lines[lastReal+1:] {
		if strings.Contains(l, "❯") {
			return true
		}
	}
	return false
}

func boundText(s string, limit int) (string, bool) {
	if len(s) <= limit {
		return s, false
	}
	cut := len(s) - limit
	for cut < len(s) && !utf8.RuneStart(s[cut]) {
		cut++
	}
	return s[cut:], true
}

func keptRows(screen string) []string {
	out, _ := keptRowsGap(screen)
	return out
}

func keptRowsGap(screen string) (out []string, gap []bool) {
	dropped := false
	for _, l := range strings.Split(screen, "\n") {
		if strings.Trim(l, " \t\r●") == "" {
			dropped = dropped || strings.Trim(l, " \t\r") == ""
			continue
		}
		out = append(out, strings.TrimRight(l, " \t\r"))
		gap = append(gap, dropped)
		dropped = false
	}
	return out, gap
}

func blankAbove(gaps []bool, src []int, uncut bool) []bool {
	out := make([]bool, len(src))
	for i, n := range src {
		out[i] = n < len(gaps) && gaps[n] || uncut && n == 0
	}
	return out
}

func deniedText(rows []string) string {
	text := strings.Join(rows, "\n")
	oneLine := spaceRe.ReplaceAllString(text, " ")
	for _, re := range denyRes {
		if hit := re.FindString(text); hit != "" {
			return hit
		}
		if hit := re.FindString(oneLine); hit != "" {
			return hit
		}
	}
	return ""
}

func splitRows(rows []string) []string {
	out, _ := splitRowsSrc(rows)
	return out
}

// splitRowsSrc is splitRows that also returns, for each split row, the index of
// the source row it came from.
func splitRowsSrc(rows []string) (out []string, src []int) {
	for n, row := range rows {
		row = strings.ReplaceAll(row, "❯", "\n❯")
		row = mergedRe.ReplaceAllString(row, "\n${1}. ")
		for _, l := range strings.Split(row, "\n") {
			if strings.TrimSpace(l) != "" {
				out = append(out, l)
				src = append(src, n)
			}
		}
	}
	return out, src
}

// panelCut trims an option label at the first box-drawing rune (U+2500-U+257F):
// a right-side panel glued onto the row must not leak into the label.
func panelCut(label string) (string, bool) {
	i := strings.IndexFunc(label, func(r rune) bool { return r >= 0x2500 && r <= 0x257f })
	if i < 0 {
		return strings.TrimSpace(label), false
	}
	return strings.TrimSpace(label[:i]), true
}

func parseOptions(lines []string, from int) (opts []option, first int, reason string) {
	first = -1
	for i := from + 1; i < len(lines); i++ {
		m := optionRe.FindStringSubmatch(lines[i])
		if m == nil {
			continue
		}
		n, err := strconv.Atoi(m[2])
		if err != nil || n != len(opts)+1 {
			return nil, first, SkipBadOptions
		}
		if first < 0 {
			first = i
		}
		label, cut := panelCut(m[4])
		opts = append(opts, option{
			n: n, label: label, cut: cut, box: m[3] != "", checked: m[3] != "" && m[3] != "[ ]",
			cursor: m[1] != "", row: i,
		})
	}
	if len(opts) == 0 {
		return nil, first, SkipUnknown
	}
	return opts, first, ""
}

func pickPermission(opts []option) Decision {
	persistent := false
	for _, o := range opts {
		if o.label == "Yes" && !o.cut {
			d := Decision{Kind: KindPermission, Keys: strconv.Itoa(o.n), Label: o.label}
			if isYesNoOnly(opts) {
				d.AskPath, d.AskMarker = AskPathBuiltin, yesNoMarker(opts)
			}
			return d
		}
		persistent = persistent || alwaysRe.MatchString(o.label)
	}
	if persistent {
		return Decision{Skip: SkipPersistent}
	}
	return Decision{Skip: SkipNoYesOption}
}

func yesNoMarker(opts []option) string {
	labels := make([]string, 0, len(opts))
	for _, o := range opts {
		labels = append(labels, o.label)
	}
	return markerOf("yes/no only: " + strings.Join(labels, " / "))
}

func isYesNoOnly(opts []option) bool {
	if len(opts) != 2 {
		return false
	}
	a, b := opts[0].label, opts[1].label
	return (yesLabelRe.MatchString(a) && noLabelRe.MatchString(b)) || (noLabelRe.MatchString(a) && yesLabelRe.MatchString(b))
}

func pickForm(opts []option, oneQ bool) Decision {
	if d, ok := submitOption(opts, oneQ); ok {
		return d
	}
	cands, recs, multi := formCandidates(opts)
	switch {
	case len(cands) == 0:
		return Decision{Skip: SkipNoRecommended}
	case multi && oneQ:
		return Decision{Skip: SkipUnknown}
	case multi:
		return pickMulti(cands, recs)
	}
	return pickSingle(cands, recs)
}

func submitOption(opts []option, oneQ bool) (Decision, bool) {
	for _, o := range opts {
		if !oneQ && strings.HasPrefix(strings.ToLower(o.label), "submit answer") {
			return Decision{Kind: KindFormSubmit, Keys: strconv.Itoa(o.n), Label: o.label}, true
		}
	}
	return Decision{}, false
}

func formCandidates(opts []option) (cands, recs []option, multi bool) {
	for _, o := range opts {
		if pseudoRe.MatchString(o.label) {
			continue
		}
		cands = append(cands, o)
		multi = multi || o.box
		if strings.Contains(strings.ToLower(o.label), "(recommended)") {
			recs = append(recs, o)
		}
	}
	return cands, recs, multi
}

func pickMulti(cands, recs []option) Decision {
	want := recs
	if len(want) == 0 {
		if destructiveRe.MatchString(cands[0].label) {
			return Decision{Skip: SkipDestructive, Label: cands[0].label}
		}
		want = cands[:1]
	}
	wanted := make([]string, 0, len(want))
	for _, o := range want {
		wanted = append(wanted, truncate(o.label, maxLabel))
	}
	for _, o := range want {
		if !o.checked {
			return Decision{Kind: KindFormMulti, Keys: strconv.Itoa(o.n), Label: o.label, Chosen: wanted}
		}
	}
	return Decision{Kind: KindFormMulti, Keys: keyTab, Label: "next tab", Chosen: wanted}
}

func pickSingle(cands, recs []option) Decision {
	if len(recs) > 0 {
		return Decision{Kind: KindFormSingle, Keys: strconv.Itoa(recs[0].n), Label: recs[0].label}
	}
	if destructiveRe.MatchString(cands[0].label) {
		return Decision{Skip: SkipDestructive, Label: cands[0].label}
	}
	return Decision{Kind: KindFormSingle, Keys: strconv.Itoa(cands[0].n), Label: cands[0].label}
}

func questionExcerpt(lines []string, anchor, first int, perm bool) string {
	if perm {
		q := strings.TrimSpace(lines[anchor])
		var ctx []string
		for i := max(0, anchor-3); i < anchor; i++ {
			ctx = append(ctx, strings.TrimSpace(lines[i]))
		}
		if len(ctx) == 0 {
			return q
		}
		return q + " | " + strings.Join(ctx, " / ")
	}
	end := first
	if end < 0 {
		end = len(lines)
	}
	for i := anchor + 1; i < end; i++ {
		if t := strings.TrimSpace(lines[i]); t != "" {
			return t
		}
	}
	return strings.TrimSpace(lines[anchor])
}

func excerptBefore(lines []string, idx int) string {
	for i := min(idx, len(lines)) - 1; i >= 0; i-- {
		if optionRe.MatchString(lines[i]) {
			continue
		}
		if t := strings.TrimSpace(lines[i]); t != "" {
			return t
		}
	}
	return ""
}

func sigFrom(anchor, top int, perm bool) int {
	if perm {
		return max(top, anchor-sigContext)
	}
	return anchor
}

func signature(rows []string) string {
	sum := sha256.Sum256([]byte(strings.Join(rows, "\n")))
	return hex.EncodeToString(sum[:8])
}

func truncate(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n-1]) + "…"
}

const (
	apiKeyRows      = 6
	maskedAPIKeyRow = "ANTHROPIC_API_KEY: [masked]"
	apiKeyYesLabel  = "Yes"
	apiKeyNoLabel   = "No (recommended)"
)

type apiKeyDialog struct {
	top      int
	labels   [2]string
	cursor   int
	tailHash string
}

func shownTailHash(row string) string {
	m := apiKeyShownRe.FindStringSubmatch(row)
	if m == nil {
		return ""
	}
	return terminal.APIKeyTailFingerprint(m[1])
}

func tailMatches(shownHash, expected string) bool {
	return shownHash != "" && expected != "" && subtle.ConstantTimeCompare([]byte(shownHash), []byte(expected)) == 1
}

func toolBlock(rows []string) bool {
	for _, r := range rows {
		if toolHeaderRe.MatchString(r) || heldHookRowRe.MatchString(r) || hookAskRe.MatchString(r) {
			return true
		}
	}
	return false
}

func maskAPIKeyRows(rows []string) ([]string, bool) {
	var out []string
	block := 0
	for i, row := range rows {
		switch {
		case borderRe.MatchString(row):
			block = i + 1
		case apiKeyMaskRe.MatchString(row) && !toolBlock(rows[block:i]):
			if out == nil {
				out = append([]string(nil), rows...)
			}
			out[i] = maskedAPIKeyRow
		}
	}
	if out == nil {
		return rows, false
	}
	return out, true
}

func apiKeyFrame(rows []string) bool {
	return apiKeyTitleRe.MatchString(rows[0]) && apiKeyRowRe.MatchString(rows[1]) &&
		apiKeyAskRe.MatchString(rows[2]) && apiKeyFooterRe.MatchString(rows[5])
}

func (d *apiKeyDialog) readOptions(rows []string) bool {
	for i, row := range rows {
		label, cursor, ok := apiKeyOption(row)
		if !ok || (cursor && d.cursor >= 0) {
			return false
		}
		if cursor {
			d.cursor = i
		}
		d.labels[i] = label
	}
	return d.labels[0] != d.labels[1]
}

func parseAPIKeyDialog(lines []string) (apiKeyDialog, bool) {
	top := len(lines) - apiKeyRows
	if top < 0 {
		return apiKeyDialog{}, false
	}
	rows := lines[top:]
	if !apiKeyFrame(rows) {
		return apiKeyDialog{}, false
	}
	d := apiKeyDialog{top: top, cursor: -1, tailHash: shownTailHash(rows[1])}
	if !d.readOptions(rows[3:5]) || toolBlock(lines[:top]) {
		return apiKeyDialog{}, false
	}
	return d, true
}

func decideAPIKeyStart(screen string) Decision {
	rows := keptRows(screen)
	tail := rows[max(0, len(rows)-tailRows):]
	footer := strings.Join(tail[max(0, len(tail)-footerRows):], "\n")
	if !footerRe.MatchString(footer) {
		return Decision{}
	}
	lines := splitRows(tail)
	d, ok := parseAPIKeyDialog(lines)
	if !ok {
		return Decision{}
	}
	return d.decision(lines)
}

func apiKeyOption(row string) (label string, cursor, ok bool) {
	if m := apiKeyYesRe.FindStringSubmatch(row); m != nil {
		return apiKeyYesLabel, m[1] != "", true
	}
	if m := apiKeyNoRe.FindStringSubmatch(row); m != nil {
		return apiKeyNoLabel, m[1] != "", true
	}
	return "", false, false
}

func (d apiKeyDialog) yesRow() int {
	if d.labels[0] == apiKeyYesLabel {
		return 0
	}
	return 1
}

func (d apiKeyDialog) shown(lines []string) []string {
	rows := append([]string(nil), lines[d.top:]...)
	rows[1] = maskedAPIKeyRow
	return rows
}

func (d apiKeyDialog) sig(lines []string) string {
	rows := d.shown(lines)
	return signature([]string{cleanRow(rows[0]), rows[1], cleanRow(rows[2]), d.labels[0], d.labels[1], d.tailHash})
}

func (d apiKeyDialog) decision(lines []string) Decision {
	rows := d.shown(lines)
	excerpt := cleanRow(rows[2]) + " | " + cleanRow(rows[0]) + " / " + rows[1]
	return Decision{Dialog: true, Kind: KindSkip, Skip: SkipAPIKeyPrompt, Excerpt: truncate(excerpt, maxExcerpt), Sig: d.sig(lines)}
}

func apiKeyNextKey(screen string) (string, bool) {
	rows := keptRows(screen)
	d, ok := parseAPIKeyDialog(splitRows(rows[max(0, len(rows)-tailRows):]))
	if !ok || d.cursor < 0 {
		return "", false
	}
	switch yes := d.yesRow(); {
	case d.cursor == yes:
		return keyEnter, true
	case d.cursor > yes:
		return keyUp, true
	}
	return keyDown, true
}
