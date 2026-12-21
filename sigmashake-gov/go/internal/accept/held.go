package accept

import (
	"crypto/sha256"
	"encoding/hex"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/sigmashakeinc/ssg-go/internal/chatbridge"
	"github.com/sigmashakeinc/ssg-go/internal/terminal"
)

const (
	maxHeldExcerpt = 600
	maxHeldCommand = 600
)

type HeldOption struct {
	Digit       string `json:"digit"`
	Label       string `json:"label"`
	Persistent  bool   `json:"persistent"`
	Recommended bool   `json:"recommended"`

	plain bool
}

type HeldDialog struct {
	//goperf:ignore GP001 the JSON response keys are written in field order
	SessionID       string       `json:"sessionId"`
	StateKey        string       `json:"stateKey"`
	Reason          string       `json:"reason"`
	Options         []HeldOption `json:"options"`
	Excerpt         string       `json:"excerpt"`
	JudgeReason     *string      `json:"judgeReason"`
	Command         *string      `json:"command"`
	HeldAt          time.Time    `json:"heldAt"`
	DeclineOnly     bool         `json:"declineOnly"`
	ToolPrompt      bool         `json:"-"`
	Tool            string       `json:"-"`
	DialogID        string       `json:"dialogId"`
	RiskyPattern    string       `json:"riskyPattern,omitempty"`
	APIKeyPrompt    bool         `json:"apiKeyPrompt,omitempty"`
	APIFallback     bool         `json:"apiFallback,omitempty"`
	AskPath         string       `json:"askPath,omitempty"`
	BrainAnswerable bool         `json:"brainAnswerable"`
	ToolInput       string       `json:"toolInput,omitempty"`
	ToolInputCut    bool         `json:"toolInputCut,omitempty"`
	ToolName        string       `json:"toolName,omitempty"`
}

func dialogID(sig string) string {
	h := sha256.Sum256([]byte(sig))
	return hex.EncodeToString(h[:6])
}

func dialogIDRound(sig string, round int) string {
	if round == 0 {
		return dialogID(sig)
	}
	return dialogID(sig + "#" + strconv.Itoa(round))
}

type heldEntry struct {
	HeldDialog
	round       int
	sig         string
	tailHash    string
	declineOnly bool
	agentRaised bool
	rows        []string
}

type tombEntry struct {
	key   string
	sig   string
	until time.Time
}

type denyEntry struct {
	key    string
	sig    string
	reason string
	judge  bool
	until  time.Time
}

func judgeDenyReason(reason string) bool {
	return reason == SkipJudgeDeny || reason == SkipJudgeError
}

const maxDenyMemo = 1024

type heldSnap struct {
	options      []HeldOption
	excerpt      string
	command      string
	rows         []string
	sig          string
	tool         string
	tailHash     string
	toolPrompt   bool
	apiKeyPrompt bool
	agentRaised  bool
}

var toolNames = map[string]string{
	"bash command":  "Bash",
	"edit file":     "Edit",
	"create file":   "Create",
	"write file":    "Write",
	"read file":     "Read",
	"delete file":   "Delete",
	"fetch":         "Fetch",
	"tool use":      "Tool",
	"web search":    "WebSearch",
	"notebook edit": "NotebookEdit",
}

func toolNameOf(row string) string {
	return toolNames[strings.ToLower(strings.Join(strings.Fields(cleanRow(row)), " "))]
}

type snapEntry struct {
	key  string
	snap heldSnap
}

func holdableSkip(reason string) bool {
	if reason == SkipQuotaScreen {
		return false
	}
	return humanSkips[reason] || reason == SkipJudgeError
}

var (
	persistentRe  = regexp.MustCompile(`(?i)\b(always|don.?t ask again|do not ask again|allow all|session|auto-accept|auto accept|bypass|remember|permanent|permanently|from now on)\b`)
	ruleRowRe     = regexp.MustCompile(`^[\s│╭╮╰╯┌┐└┘╔╗╚╝─━═╌]*$`)
	bashHeaderRe  = regexp.MustCompile(`(?i)^[\s│]*bash command\s*$`)
	heldHookRowRe = regexp.MustCompile(`(?i)^[\s│]*Hook\b`)
)

func persistentLabel(label string) bool {
	f := foldLabel(label)
	return alwaysRe.MatchString(f) || persistentRe.MatchString(f)
}

func mathLetter(r rune) rune {
	k := (r - 0x1d400) % 52
	if k < 26 {
		return 'A' + k
	}
	return 'a' + k - 26
}

func foldLabel(s string) string {
	s = strings.Map(foldRune, chatbridge.StripANSI(s))
	s = strings.TrimLeftFunc(s, func(r rune) bool { return !unicode.IsLetter(r) })
	return strings.Join(strings.Fields(s), " ")
}

func foldRune(r rune) rune {
	switch {
	case r == '\n' || r == '\t' || r == '\r':
		return ' '
	case unicode.IsControl(r) || unicode.In(r, unicode.Cf, unicode.Other_Default_Ignorable_Code_Point, unicode.Variation_Selector):
		return -1
	case runeBetween(r, 0xff01, 0xff5e):
		return r - 0xfee0
	case runeBetween(r, 0x1d400, 0x1d6a3):
		return mathLetter(r)
	case runeBetween(r, 0x1d7ce, 0x1d7ff):
		return '0' + (r-0x1d7ce)%10
	case unicode.Is(unicode.Zs, r):
		return ' '
	}
	return r
}

func runeBetween(r, lo, hi rune) bool { return r >= lo && r <= hi }

func cleanText(s string) string {
	return strings.Map(func(r rune) rune {
		if r == '\n' || r == '\t' || !unicode.IsControl(r) {
			return r
		}
		return -1
	}, chatbridge.StripANSI(s))
}

func cleanRow(row string) string {
	return strings.Trim(cleanText(row), " \t│")
}

func tailRunes(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return "…" + string(r[len(r)-n+1:])
}

func footerTail(screen string) ([]string, string, bool) {
	rows := keptRows(screen)
	tail := rows[max(0, len(rows)-tailRows):]
	footer := strings.Join(tail[max(0, len(tail)-footerRows):], "\n")
	return tail, footer, footerRe.MatchString(footer)
}

func dialogBounds(lines []string, anchor, first, shape int) (top, sigAt int) {
	switch {
	case shape == dialogPermission:
		top = blockStart(lines, anchor)
		return top, sigFrom(anchor, top, true)
	case shape != dialogNone:
		return anchor, anchor
	case first > 0:
		return 0, first - 1
	}
	return 0, max(0, len(lines)-footerRows)
}

func (s *heldSnap) fillPermission(lines, tail []string, top, anchor int) {
	s.command = truncate(commandRows(lines[top:anchor]), maxHeldCommand)
	s.rows = append([]string(nil), lines[top:anchor+1]...)
	block := lines[top:anchor]
	at := rowDown(block, toolHeaderRe, anchor-top-1)
	s.toolPrompt = at >= 0 || hookAskRe.MatchString(strings.Join(tail, "\n"))
	if at >= 0 {
		s.tool = toolNameOf(block[at])
	}
}

func snapshotDialog(screen string) (heldSnap, bool) {
	if _, ok := parseAccountCopy(screen); ok {
		return heldSnap{}, false
	}
	tail, footer, ok := footerTail(screen)
	if !ok {
		return heldSnap{}, false
	}
	lines, src := splitRowsSrc(tail)
	if d, ok := parseAPIKeyDialog(lines); ok {
		return d.snapshot(lines), true
	}
	if masked, changed := maskAPIKeyRows(tail); changed {
		tail = masked
		lines, src = splitRowsSrc(masked)
	}
	anchor, shape := formShape(tail, lines, src, footer)
	opts, first, bad := parseOptions(lines, anchor)
	top, sigAt := dialogBounds(lines, anchor, first, shape)
	s := heldSnap{
		excerpt:     tailRunes(joinRows(lines[top:]), maxHeldExcerpt),
		sig:         signature(lines[sigAt:]),
		agentRaised: agentRaised(tail, lines, src, anchor, shape),
	}
	if shape == dialogPermission {
		s.fillPermission(lines, tail, top, anchor)
	}
	if bad == "" {
		s.options = heldOptions(opts)
	}
	return s, true
}

var legacyFormFootRe = regexp.MustCompile(`(?i)^[\s│]*Enter to select · (?:Tab/Arrow keys|↑/↓) to navigate · Esc to cancel[\s│]*$`)

var askFootRe = regexp.MustCompile(`(?i)^[\s│]*(?:↑/↓ to navigate · )?(?:←/→ to switch · )?(?:(?:enter to select|space to toggle) · )+esc to cancel[\s│]*$`)

func agentRaised(tail, lines []string, src []int, anchor, shape int) bool {
	if shape == dialogPermission && permissionBlock(lines, anchor) {
		return true
	}
	return menuBlock(tail, lines, src)
}

func trimFrame(row string) string {
	return strings.Trim(row, " \t│")
}

func permissionBlock(lines []string, anchor int) bool {
	if anchor < 0 || anchor >= len(lines) {
		return false
	}
	q := trimFrame(lines[anchor])
	if !strings.HasPrefix(q, "Do you want") {
		return false
	}
	ended := strings.HasSuffix(q, "?")
	for i := anchor + 1; i < len(lines); i++ {
		row := lines[i]
		switch {
		case optionRe.MatchString(row):
			return ended && yesOptionBelow(lines[i:])
		case trimFrame(row) == "":
			if !ended {
				return false
			}
		case ended || menuBreakRow(row):
			return false
		default:
			ended = strings.HasSuffix(trimFrame(row), "?")
		}
	}
	return false
}

func yesOptionBelow(rows []string) bool {
	for _, row := range rows {
		if m := optionRe.FindStringSubmatch(row); m != nil && strings.HasPrefix(strings.ToLower(m[4]), "yes") {
			return true
		}
	}
	return false
}

func menuBreakRow(row string) bool {
	return promptRow(row) || toolOutputMarkerRow(row) || solidBorderRe.MatchString(row) || borderRe.MatchString(row) ||
		agentBulletRow(trimFrame(row))
}

func menuFooterRow(lines []string) int {
	for i := len(lines) - 1; i >= max(0, len(lines)-footerRows); i-- {
		if footerRe.MatchString(lines[i]) {
			return i
		}
	}
	return -1
}

func menuHeadRow(lines []string, foot int) int {
	rule := -1
	for i := foot - 1; i >= 0; i-- {
		if frameRuleRe.MatchString(lines[i]) {
			rule = i
			break
		}
	}
	if rule < 0 {
		return -1
	}
	for i := rule + 1; i < foot; i++ {
		if trimFrame(lines[i]) != "" {
			return i
		}
	}
	return -1
}

func menuBlock(tail, lines []string, src []int) bool {
	foot := menuFooterRow(lines)
	if foot < 2 {
		return false
	}
	head := menuHeadRow(lines, foot)
	if head < 0 || !menuHeadKind(lines[head], lines[foot]) {
		return false
	}
	for _, row := range lines[head : foot+1] {
		if strings.Contains(row, "⎿") {
			return false
		}
	}
	for _, row := range lines[foot+1:] {
		if optionRe.MatchString(row) || strings.Contains(row, "⎿") {
			return false
		}
	}
	for _, row := range lines[head+1 : foot] {
		if !optionRe.MatchString(row) && (promptRow(row) || frameRuleRe.MatchString(row) || agentBulletRow(row)) {
			return false
		}
	}
	if oneHeaderRe.MatchString(lines[head]) && !pseudoRowBelow(lines[:foot], head) {
		return false
	}
	if _, _, bad := parseOptions(lines[:foot], head); bad != "" {
		return false
	}
	return !inToolOutput(tail, src[head]) && !footerInToolOutput(tail, src[head]) && !optionsInToolOutput(tail, lines[:foot], src, head)
}

func menuHeadKind(head, foot string) bool {
	switch {
	case liveOneHeadRe.MatchString(head) || liveTabBarRe.MatchString(head):
		return askFootRe.MatchString(foot)
	case oneHeaderRe.MatchString(head) || formBarRe.MatchString(head):
		return legacyFormFootRe.MatchString(foot)
	}
	return false
}

func (d apiKeyDialog) snapshot(lines []string) heldSnap {
	opts := make([]HeldOption, 0, len(d.labels))
	for i, label := range d.labels {
		opts = append(opts, HeldOption{
			Digit:       strconv.Itoa(i + 1),
			Label:       label,
			Recommended: strings.Contains(strings.ToLower(label), "(recommended)"),
			plain:       label == apiKeyYesLabel,
		})
	}
	return heldSnap{
		options:      opts,
		excerpt:      tailRunes(joinRows(d.shown(lines)), maxHeldExcerpt),
		sig:          d.sig(lines),
		apiKeyPrompt: true,
		tailHash:     d.tailHash,
	}
}

func joinRows(lines []string) string {
	var out []string
	for _, l := range lines {
		if ruleRowRe.MatchString(l) {
			continue
		}
		if c := cleanRow(l); c != "" {
			out = append(out, c)
		}
	}
	return strings.Join(out, "\n")
}

func commandRows(block []string) string {
	for i, l := range block {
		if !bashHeaderRe.MatchString(l) {
			continue
		}
		end := len(block)
		for j := i + 1; j < len(block); j++ {
			if heldHookRowRe.MatchString(block[j]) {
				end = j
				break
			}
		}
		return joinRows(block[i+1 : end])
	}
	return ""
}

func heldOptions(opts []option) []HeldOption {
	var out []HeldOption
	for _, o := range opts {
		if pseudoRe.MatchString(o.label) {
			continue
		}
		label := truncate(foldLabel(o.label), maxLabel)
		out = append(out, HeldOption{
			Digit:       strconv.Itoa(o.n),
			Label:       label,
			Persistent:  persistentLabel(o.label),
			Recommended: strings.Contains(strings.ToLower(label), "(recommended)"),
			plain:       o.label == "Yes" && !o.cut,
		})
	}
	return out
}

func (e *Engine) noteSnap(v terminal.AcceptView, dialog bool, screen string) {
	var snap heldSnap
	ok := false
	if dialog {
		snap, ok = snapshotDialog(screen)
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if !ok {
		delete(e.snaps, v.ID)
		e.nofoot[v.ID]++
		if e.nofoot[v.ID] >= 2 {
			delete(e.held, v.ID)
			delete(e.nofoot, v.ID)
		}
		return
	}
	delete(e.nofoot, v.ID)
	if h, held := e.held[v.ID]; held && h.StateKey == v.StateKey && h.sig != snap.sig {
		delete(e.held, v.ID)
	}
	e.snaps[v.ID] = snapEntry{key: v.StateKey, snap: snap}
}

func (e *Engine) setTomb(v terminal.AcceptView, sig string) {
	e.setTombUntil(v, sig, e.cfg.Now().Add(retryShort))
}

func (e *Engine) setTombUntil(v terminal.AcceptView, sig string, until time.Time) {
	e.mu.Lock()
	e.tomb[v.ID] = tombEntry{key: v.StateKey, sig: sig, until: until}
	e.mu.Unlock()
}

func (e *Engine) tombstonedLocked(id, key, sig string) bool {
	_, ok := e.tombUntilLocked(id, key, sig, e.cfg.Now())
	return ok
}

func (e *Engine) tombUntilLocked(id, key, sig string, now time.Time) (time.Time, bool) {
	t, ok := e.tomb[id]
	if !ok {
		return time.Time{}, false
	}
	if !now.Before(t.until) {
		delete(e.tomb, id)
		return time.Time{}, false
	}
	return t.until, t.key == key && t.sig == sig
}

func (e *Engine) tombstoneUntil(v terminal.AcceptView, now time.Time) (time.Time, bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	sn, ok := e.snaps[v.ID]
	if !ok || sn.key != v.StateKey {
		return time.Time{}, false
	}
	return e.tombUntilLocked(v.ID, v.StateKey, sn.snap.sig, now)
}

func (e *Engine) deniedLocked(id, key, sig string) (denyEntry, bool) {
	es := e.liveDenyLocked(id)
	for _, d := range es {
		if d.key == key && d.sig == sig {
			return d, true
		}
	}
	return denyEntry{}, false
}

func (e *Engine) liveDenyLocked(id string) []denyEntry {
	es, ok := e.deny[id]
	if !ok {
		return nil
	}
	now := e.cfg.Now()
	live := es[:0]
	for _, d := range es {
		if now.Before(d.until) {
			live = append(live, d)
		}
	}
	e.denyN -= len(es) - len(live)
	if len(live) == 0 {
		delete(e.deny, id)
		return nil
	}
	e.deny[id] = live
	return live
}

func (e *Engine) denyCountLocked() int {
	return e.denyN
}

func (e *Engine) dropDenyLocked(id string) {
	e.denyN -= len(e.deny[id])
	delete(e.deny, id)
}

func (e *Engine) noteDenyLocked(id, key, sig, reason string) {
	if d, ok := e.deniedLocked(id, key, sig); ok {
		reason = d.reason
	}
	judge := judgeDenyReason(reason)
	kept, derived := denyKept(e.liveDenyLocked(id), key, sig)
	kept = clampDeny(kept, judge, derived)
	e.dropDenyLocked(id)
	e.pruneDenyLocked(len(kept) + 1)
	e.deny[id] = append(kept, denyEntry{key: key, sig: sig, reason: reason, judge: judge, until: e.cfg.Now().Add(memoTTL)})
	e.denyN += len(kept) + 1
}

func denyKept(live []denyEntry, key, sig string) ([]denyEntry, int) {
	kept := make([]denyEntry, 0, maxStateJudgeCalls)
	derived := 0
	for _, d := range live {
		if d.key == key && d.sig != sig {
			kept = append(kept, d)
			if !d.judge {
				derived++
			}
		}
	}
	return kept, derived
}

func clampDeny(kept []denyEntry, judge bool, derived int) []denyEntry {
	if over := derived + 1 - maxStateJudgeCalls; !judge && over > 0 {
		kept, _ = dropOldestDeny(kept, over, false)
	}
	if over := len(kept) + 1 - maxDenyMemo; over > 0 {
		for _, dropJudge := range []bool{false, true} {
			kept, over = dropOldestDeny(kept, over, dropJudge)
		}
	}
	return kept
}

func dropOldestDeny(kept []denyEntry, over int, dropJudge bool) ([]denyEntry, int) {
	trimmed := kept[:0]
	for _, d := range kept {
		if d.judge == dropJudge && over > 0 {
			over--
			continue
		}
		trimmed = append(trimmed, d)
	}
	return trimmed, over
}

func (e *Engine) pruneExpiredDenyLocked() {
	for id := range e.deny {
		e.liveDenyLocked(id)
	}
}

func (e *Engine) pruneDenyLocked(add int) {
	e.pruneExpiredDenyLocked()
	for id := range e.deny {
		if e.denyN+add <= maxDenyMemo {
			return
		}
		e.dropDenyLocked(id)
	}
}

func (e *Engine) heldSnapLocked(v terminal.AcceptView) (snapEntry, bool) {
	sn, ok := e.snaps[v.ID]
	if !ok || sn.key != v.StateKey || e.tombstonedLocked(v.ID, v.StateKey, sn.snap.sig) {
		return snapEntry{}, false
	}
	return sn, true
}

func (e *Engine) heldBaseLocked(v terminal.AcceptView, sn snapEntry) heldEntry {
	h := e.held[v.ID]
	switch {
	case h.StateKey != v.StateKey:
		return heldEntry{HeldDialog: HeldDialog{SessionID: v.ID, StateKey: v.StateKey, HeldAt: e.cfg.Now()}}
	case h.sig != sn.snap.sig:
		return heldEntry{HeldDialog: HeldDialog{SessionID: v.ID, StateKey: v.StateKey, HeldAt: h.HeldAt}}
	}
	return h
}

func (h *heldEntry) absorb(v terminal.AcceptView, sn heldSnap, s skipInfo) {
	h.Options = append([]HeldOption(nil), sn.options...)
	h.Excerpt = sn.excerpt
	h.ToolPrompt = sn.toolPrompt
	h.Tool = sn.tool
	h.Command = nil
	if sn.command != "" {
		c := sn.command
		h.Command = &c
	}
	if r := heldJudgeReason(s); r != nil {
		h.JudgeReason = r
	}
	if s.riskyPattern != "" {
		h.RiskyPattern = s.riskyPattern
	}
	if s.path == AskPathHookRow || s.path == AskPathSSGText {
		h.AskPath = s.path
	}
	h.APIKeyPrompt = sn.apiKeyPrompt
	h.tailHash = sn.tailHash
	h.agentRaised = sn.agentRaised
	h.rows = sn.rows
	h.APIFallback = h.APIKeyPrompt && fallbackEngaged(v, h.tailHash)
	h.sig = sn.sig
}

func (e *Engine) recordHeld(v terminal.AcceptView, s skipInfo) {
	if !holdableSkip(s.reason) {
		return
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	sn, ok := e.heldSnapLocked(v)
	if !ok {
		return
	}
	h := e.heldBaseLocked(v, sn)
	e.recordHeldDecline(&h, v, sn, s)
	h.absorb(v, sn.snap, s)
	h.round = 0
	if h.APIKeyPrompt {
		h.round = e.rounds[v.ID]
	}
	e.held[v.ID] = h
}

func fallbackEngaged(v terminal.AcceptView, tailHash string) bool {
	return v.APIFallback && tailMatches(tailHash, v.APIKeyFingerprint)
}

func (e *Engine) followFallbackLocked(v terminal.AcceptView) {
	h, ok := e.held[v.ID]
	if !ok || !h.APIKeyPrompt || h.StateKey != v.StateKey {
		return
	}
	engaged := fallbackEngaged(v, h.tailHash)
	if h.APIFallback == engaged {
		return
	}
	h.APIFallback = engaged
	e.held[v.ID] = h
}

func (e *Engine) recordHeldDecline(h *heldEntry, v terminal.AcceptView, sn snapEntry, s skipInfo) {
	sticky := h.declineOnly
	if d, denied := e.deniedLocked(v.ID, v.StateKey, sn.snap.sig); denied && !sticky {
		sticky = true
		h.Reason = d.reason
	}
	fresh := declineOnlySkips[s.reason] || (s.reason == SkipJudgeError && s.contentErr)
	h.declineOnly = sticky || fresh
	if !sticky {
		h.Reason = s.reason
	}
	if h.declineOnly {
		e.noteDenyLocked(v.ID, v.StateKey, sn.snap.sig, h.Reason)
	}
}

func heldJudgeReason(s skipInfo) *string {
	if s.judge != nil && strings.TrimSpace(s.judge.Reason) != "" {
		r := truncate(cleanRow(s.judge.Reason), maxVerdictReason)
		return &r
	}
	return nil
}

func (e *Engine) dropStaleHeldLocked(id, key string) {
	if h, ok := e.held[id]; ok && h.StateKey != key {
		delete(e.held, id)
	}
}

func (e *Engine) dropHeld(id string) {
	e.mu.Lock()
	delete(e.held, id)
	e.mu.Unlock()
}

func (e *Engine) clearHeld() {
	e.mu.Lock()
	if len(e.held) > 0 {
		e.held = map[string]heldEntry{}
	}
	if len(e.snaps) > 0 {
		e.snaps = map[string]snapEntry{}
	}
	if len(e.tomb) > 0 {
		e.tomb = map[string]tombEntry{}
	}
	if len(e.nofoot) > 0 {
		e.nofoot = map[string]int{}
	}
	e.pruneExpiredDenyLocked()
	e.mu.Unlock()
}

func (e *Engine) heldFor(id string) (heldEntry, bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	h, ok := e.held[id]
	return h, ok
}

func (h heldEntry) dialog() HeldDialog {
	d := h.HeldDialog
	d.Options = append([]HeldOption{}, h.Options...)
	d.DeclineOnly = h.declineOnly
	d.DialogID = dialogIDRound(h.sig, h.round)
	d.BrainAnswerable = h.agentRaised || h.APIKeyPrompt && h.APIFallback
	return d
}

func (e *Engine) HeldEntry(id string) (HeldDialog, bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	h, ok := e.held[id]
	if !ok {
		return HeldDialog{}, false
	}
	return h.dialog(), true
}

func (e *Engine) Held() []HeldDialog {
	e.mu.Lock()
	out := make([]HeldDialog, 0, len(e.held))
	for _, h := range e.held {
		if e.intentHidesLocked(h.SessionID, h.sig) {
			continue
		}
		out = append(out, h.dialog())
	}
	e.mu.Unlock()
	sort.Slice(out, func(i, j int) bool {
		if !out[i].HeldAt.Equal(out[j].HeldAt) {
			return out[i].HeldAt.Before(out[j].HeldAt)
		}
		return out[i].SessionID < out[j].SessionID
	})
	return out
}

func (e *Engine) AutoAccept(id string) bool { return e.store.Effective(id) }
