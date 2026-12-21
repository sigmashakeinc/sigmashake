package accept

import (
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/terminal"
)

const (
	maxToolInput      = 32768
	toolShownMinRunes = 12
	toolWriteSlack    = 2 * time.Second
)

const (
	formEdit  = "edit"
	formWrite = "write"
	formBash  = "bash"
)

var (
	diffRowRe       = regexp.MustCompile(`^(\d+)\s(.*)$`)
	editQuestRe     = regexp.MustCompile(`^Do you want to make this edit to\s+(\S.*?)\??$`)
	writeQuestRe    = regexp.MustCompile(`^Do you want to (?:create|overwrite|write(?: to)?)\s+(\S.*?)\??$`)
	proceedQuestRe  = regexp.MustCompile(`^Do you want to proceed\??$`)
	bashNoticeRe    = regexp.MustCompile(`^Compound command contains cd with write operation\b`)
	formToolNames   = map[string][]string{formEdit: {"Edit", "MultiEdit"}, formWrite: {"Write"}, formBash: {"Bash"}}
	toolInputBlocks = []*regexp.Regexp{borderRe, solidBorderRe, toolHeaderRe, moreLinesRe}
)

func capToolInput(s string) (string, bool) {
	r := []rune(s)
	if len(r) <= maxToolInput {
		return s, false
	}
	return string(r[:maxToolInput]), true
}

func stripControl(s string) string {
	return strings.Map(func(r rune) rune {
		if r == '\n' || r == '\t' {
			return r
		}
		if r < 0x20 || r == 0x7f || (r >= 0x80 && r <= 0x9f) {
			return -1
		}
		return r
	}, s)
}

type builtinForm struct {
	kind  string
	shown string
	body  []string
}

func formOf(rows []string) (builtinForm, bool) {
	if len(rows) < 2 {
		return builtinForm{}, false
	}
	q := trimBorder(rows[len(rows)-1])
	f := builtinForm{body: rows[:len(rows)-1]}
	switch {
	case editQuestRe.MatchString(q):
		f.kind, f.shown = formEdit, editQuestRe.FindStringSubmatch(q)[1]
	case writeQuestRe.MatchString(q):
		f.kind, f.shown = formWrite, writeQuestRe.FindStringSubmatch(q)[1]
	case proceedQuestRe.MatchString(q):
		f.kind = formBash
	default:
		return builtinForm{}, false
	}
	return f, true
}

type heldCut struct {
	rows   []string
	heldAt time.Time
}

func (e *Engine) heldViewOf(id string) (terminal.AcceptView, bool) {
	for _, t := range e.cfg.Sessions() {
		if view := t.AcceptView(); view.ID == id {
			return view, true
		}
	}
	return terminal.AcceptView{}, false
}

func (e *Engine) heldCutOf(d HeldDialog) (heldCut, bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	h, ok := e.held[d.SessionID]
	if !ok || h.StateKey != d.StateKey || h.Reason != SkipDialogCut || len(h.rows) == 0 || dialogIDRound(h.sig, h.round) != d.DialogID {
		return heldCut{}, false
	}
	return heldCut{rows: h.rows, heldAt: h.HeldAt}, true
}

type boundCall struct {
	name string
	text string
	form string
}

func (e *Engine) bindHeld(d HeldDialog, view terminal.AcceptView) (boundCall, bool) {
	if d.Reason != SkipDialogCut || d.AskPath == AskPathHookRow || d.AskPath == AskPathSSGText {
		return boundCall{}, false
	}
	cut, ok := e.heldCutOf(d)
	if !ok || view.ClaudeSessionID == "" || view.StateKey != d.StateKey {
		return boundCall{}, false
	}
	return e.boundCallOf(view, cut)
}

func (call boundCall) hold() (reason, pattern string, hard bool) {
	if deniedText(strings.Split(call.text, "\n")) != "" {
		return SkipPowerDeny, "", true
	}
	class := riskyFile
	if call.form == formBash {
		class = riskyBash
	}
	name, hard := riskyScan(call.text, class)
	if hard {
		return SkipRisky, name, true
	}
	return "", name, false
}

func (e *Engine) upgradeCutHeld(v terminal.AcceptView) {
	d, ok := e.HeldEntry(v.ID)
	if !ok {
		return
	}
	call, ok := e.bindHeld(d, v)
	if !ok {
		return
	}
	if reason, pattern, hard := call.hold(); hard {
		e.holdDeclineOnly(d, reason, pattern)
	}
}

func (e *Engine) WithToolInput(d HeldDialog) HeldDialog {
	if d.Reason != SkipDialogCut || d.AskPath == AskPathHookRow || d.AskPath == AskPathSSGText || e.cfg.Sessions == nil {
		return d
	}
	d.ToolInput, d.ToolInputCut, d.ToolName = "", false, ""
	view, ok := e.heldViewOf(d.SessionID)
	if !ok {
		return d
	}
	call, ok := e.bindHeld(d, view)
	if !ok {
		return d
	}
	_, pattern, hard := call.hold()
	if hard {
		return d
	}
	if pattern != "" {
		d.RiskyPattern = pattern
	}
	d.ToolInput, d.ToolInputCut = capToolInput(stripControl(call.text))
	d.ToolName = call.name
	return d
}

func (e *Engine) holdDeclineOnly(d HeldDialog, reason, pattern string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	h, ok := e.held[d.SessionID]
	if !ok || h.StateKey != d.StateKey || h.Reason != SkipDialogCut || dialogIDRound(h.sig, h.round) != d.DialogID {
		return
	}
	h.declineOnly = true
	h.Reason = reason
	if pattern != "" {
		h.RiskyPattern = pattern
	}
	e.held[d.SessionID] = h
	e.noteDenyLocked(h.SessionID, h.StateKey, h.sig, reason)
}

func (e *Engine) boundCallOf(v terminal.AcceptView, c heldCut) (boundCall, bool) {
	form, ok := formOf(c.rows)
	if !ok {
		return boundCall{}, false
	}
	calls, ok := e.pendingCalls(v)
	if !ok {
		return boundCall{}, false
	}
	open, ok := openCallsFor(form, calls, c.heldAt)
	if !ok || len(open) != 1 || !callOpensItsTurn(open[0]) {
		return boundCall{}, false
	}
	text, ok := consistentText(form, open[0])
	if !ok || !usableToolText(text) {
		return boundCall{}, false
	}
	return boundCall{name: open[0].name, text: text, form: form.kind}, true
}

func openCallsFor(form builtinForm, calls []pendingCall, heldAt time.Time) ([]pendingCall, bool) {
	var open []pendingCall
	for _, call := range calls {
		if !toolNameIn(call.name, formToolNames[form.kind]) {
			continue
		}
		if call.stale {
			return nil, false
		}
		if !call.at.After(heldAt.Add(toolWriteSlack)) {
			open = append(open, call)
		}
	}
	return open, true
}

func usableToolText(text string) bool {
	return strings.TrimSpace(text) != "" && !rescueHidden(text) && !judgeCannotSee(text)
}

func callOpensItsTurn(c pendingCall) bool {
	return !c.side && !c.at.IsZero() && !c.turnStart.IsZero() && !c.at.Before(c.turnStart)
}

func toolNameIn(name string, names []string) bool {
	for _, n := range names {
		if n == name {
			return true
		}
	}
	return false
}

func consistentText(f builtinForm, c pendingCall) (string, bool) {
	if c.input == nil {
		return "", false
	}
	if f.kind == formBash {
		return bashInputText(f, c.input)
	}
	return fileInputText(f, c.name, c.input)
}

func bashInputText(f builtinForm, in map[string]any) (string, bool) {
	cmd, _ := in["command"].(string)
	desc, _ := in["description"].(string)
	if strings.TrimSpace(cmd) == "" {
		return "", false
	}
	matched, ok := bashBodyMatched(f.body, SqueezeSpace(cmd), SqueezeSpace(desc))
	if !ok || matched < toolShownMinRunes {
		return "", false
	}
	if strings.TrimSpace(desc) != "" {
		return cmd + "\ndescription: " + desc, true
	}
	return cmd, true
}

func bashBodyMatched(body []string, cmdSq, descSq string) (int, bool) {
	matched := 0
	inNotice := false
	for _, raw := range body {
		t := trimBorder(raw)
		if t == "" {
			inNotice = false
			continue
		}
		if bashNoticeRe.MatchString(t) {
			inNotice = true
			continue
		}
		if inNotice || rowIsFrame(raw) {
			continue
		}
		code := SqueezeSpace(t)
		if !codeInBash(code, cmdSq, descSq) {
			return 0, false
		}
		matched += runeLen(code)
	}
	return matched, true
}

func codeInBash(code, cmdSq, descSq string) bool {
	return strings.Contains(cmdSq, code) || (descSq != "" && strings.Contains(descSq, code))
}

func rowIsFrame(raw string) bool {
	for _, re := range toolInputBlocks {
		if re.MatchString(raw) {
			return true
		}
	}
	return false
}

type fileParts struct {
	rows []string
	olds []string
	news []string
}

func fileInputText(f builtinForm, tool string, in map[string]any) (string, bool) {
	path, _ := in["file_path"].(string)
	if path == "" || !pathShown(path, f.shown) {
		return "", false
	}
	parts, ok := filePartsOf(tool, in)
	if !ok {
		return "", false
	}
	if !diffRowsShown(f.body, tool == "Write", parts.olds, parts.news) {
		return "", false
	}
	return strings.Join(append([]string{path}, parts.rows...), "\n"), true
}

func filePartsOf(tool string, in map[string]any) (fileParts, bool) {
	switch tool {
	case "Edit":
		return editParts(in)
	case "MultiEdit":
		return multiEditParts(in)
	case "Write":
		return writeParts(in)
	}
	return fileParts{}, false
}

func editParts(in map[string]any) (fileParts, bool) {
	oldS, ok1 := in["old_string"].(string)
	newS, ok2 := in["new_string"].(string)
	if !ok1 || !ok2 {
		return fileParts{}, false
	}
	p := fileParts{rows: []string{"old_string:", oldS, "new_string:", newS}, olds: []string{oldS}, news: []string{newS}}
	if all, _ := in["replace_all"].(bool); all {
		p.rows = append(p.rows, "replace_all: true")
	}
	return p, true
}

func multiEditParts(in map[string]any) (fileParts, bool) {
	edits, ok := in["edits"].([]any)
	if !ok || len(edits) == 0 {
		return fileParts{}, false
	}
	var p fileParts
	for i, raw := range edits {
		one, _ := raw.(map[string]any)
		oldS, ok1 := one["old_string"].(string)
		newS, ok2 := one["new_string"].(string)
		if !ok1 || !ok2 {
			return fileParts{}, false
		}
		n := "edit " + strconv.Itoa(i+1)
		p.rows = append(p.rows, n+" old_string:", oldS, n+" new_string:", newS)
		p.olds, p.news = append(p.olds, oldS), append(p.news, newS)
	}
	return p, true
}

func writeParts(in map[string]any) (fileParts, bool) {
	content, ok := in["content"].(string)
	if !ok {
		return fileParts{}, false
	}
	return fileParts{rows: []string{content}, news: []string{content}}, true
}

type squeezedSide struct {
	whole string
	lines []string
}

func squeezeSide(texts []string) squeezedSide {
	s := squeezedSide{whole: SqueezeSpace(strings.Join(texts, "\n"))}
	for _, t := range texts {
		for _, line := range strings.Split(t, "\n") {
			if l := SqueezeSpace(line); runeLen(l) >= toolShownMinRunes {
				s.lines = append(s.lines, l)
			}
		}
	}
	return s
}

func (s squeezedSide) fits(code string) bool {
	if strings.Contains(s.whole, code) {
		return true
	}
	for _, l := range s.lines {
		if strings.Contains(code, l) {
			return true
		}
	}
	return false
}

func diffRowsShown(body []string, write bool, olds, news []string) bool {
	oldSide, newSide := squeezeSide(olds), squeezeSide(news)
	matched := 0
	for _, raw := range body {
		marker, code, ok := diffRowCode(raw)
		if !ok {
			continue
		}
		side, ok := diffSideFor(marker, write, oldSide, newSide)
		if !ok {
			continue
		}
		if !side.fits(code) {
			return false
		}
		matched += runeLen(code)
	}
	return matched >= toolShownMinRunes
}

func diffRowCode(raw string) (byte, string, bool) {
	m := diffRowRe.FindStringSubmatch(trimBorder(raw))
	if m == nil {
		return 0, "", false
	}
	rest := m[2]
	marker := byte(0)
	if rest != "" && (rest[0] == '+' || rest[0] == '-') {
		marker, rest = rest[0], rest[1:]
	}
	code := SqueezeSpace(rest)
	return marker, code, code != ""
}

func diffSideFor(marker byte, write bool, oldSide, newSide squeezedSide) (squeezedSide, bool) {
	switch {
	case marker == '-' && write:
		return squeezedSide{}, false
	case marker == '-':
		return oldSide, true
	case marker == 0 && !write:
		return squeezedSide{}, false
	}
	return newSide, true
}

func pathShown(path, shown string) bool {
	shown = strings.TrimPrefix(strings.TrimPrefix(shown, "./"), "~/")
	if strings.Trim(shown, "…") == "" {
		return false
	}
	parts := strings.Split(shown, "…")
	if len(parts) == 1 {
		return path == shown || strings.HasSuffix(path, "/"+shown)
	}
	return ellipsisPathMatches(path, parts)
}

func ellipsisPathMatches(path string, parts []string) bool {
	at := 0
	for i, part := range parts {
		if part == "" {
			if i != 0 && i != len(parts)-1 {
				return false
			}
			continue
		}
		next := strings.Index(path[at:], part)
		if next < 0 {
			return false
		}
		at += next + len(part)
	}
	last := parts[len(parts)-1]
	return last == "" || strings.HasSuffix(path, last)
}
