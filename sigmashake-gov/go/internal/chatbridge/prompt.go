package chatbridge

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/agentthreads"
)

const (
	promptLookback       = 12
	promptTailLines      = 4
	maxPromptDetailLines = 10
	maxPromptDetailRunes = 900
	maxPromptOptionRunes = 100
	maxPromptOptions     = 9
)

type promptOption struct {
	Num  int
	Text string
}

type menuPrompt struct {
	Kind     string
	Question string
	Detail   string
	Options  []promptOption
	Hash     string
	fpText   string
}

type promptRule struct {
	kind     string
	question func() *regexp.Regexp
	footer   func() *regexp.Regexp
}

var promptRules = []promptRule{
	{kind: "permission", question: lazyRe(`(?i)^(do you want|would you like|allow )`)},
	{kind: "question", footer: lazyRe(`(?i)enter to select`)},
	{kind: "menu", footer: lazyRe(`(?i)esc to cancel`)},
}

var (
	optionRe = lazyRe(`^(\s*)(❯\s*)?(\d{1,2})\.\s+(\S.*)$`)
	borderRe = lazyRe(`^\s*─{20,}\s*$`)
	ruleRe   = lazyRe(`^\s*[─╌┄┈━-]{3,}\s*$`)
)

type screenLine struct {
	text   string
	indent int
	opt    bool
	cursor bool
	num    int
	body   string
}

func parseScreenLine(s string) screenLine {
	l := screenLine{text: strings.TrimSpace(s), indent: len(s) - len(strings.TrimLeft(s, " "))}
	if m := optionRe().FindStringSubmatch(s); m != nil {
		n, _ := strconv.Atoi(m[3])
		l.opt, l.cursor, l.num, l.body = true, m[2] != "", n, strings.TrimSpace(m[4])
	}
	return l
}

func (l screenLine) continuation() bool {
	return !l.opt && (l.text == "" || ruleRe().MatchString(l.text) || l.indent >= 4)
}

func detectPrompt(screen string) (menuPrompt, bool) {
	return detectMenu(screen, promptRules)
}

func detectMenu(screen string, rules []promptRule) (menuPrompt, bool) {
	lines := strings.Split(screen, "\n")
	ls, cursor := parseScreen(lines)
	if cursor < 0 {
		return menuPrompt{}, false
	}
	q := questionLine(ls, cursor)
	if q < 0 {
		return menuPrompt{}, false
	}
	opts, last := collectOptions(ls, q, cursor)
	if len(opts) < 2 || !numberedFromOne(opts) {
		return menuPrompt{}, false
	}
	if nonBlankCount(ls[last+1:]) > promptTailLines {
		return menuPrompt{}, false
	}
	question := ls[q].text
	kind := promptKind(question, strings.Join(lines[cursor+1:], "\n"), rules)
	if kind == "" {
		return menuPrompt{}, false
	}
	return buildPrompt(kind, lines, ls, q, cursor, opts), true
}

func buildPrompt(kind string, lines []string, ls []screenLine, q, cursor int, opts []promptOption) menuPrompt {
	lsM := parseScreenLines(maskSecrets(nil, lines))
	shown, _ := collectOptions(lsM, q, cursor)
	if len(shown) != len(opts) {
		shown = make([]promptOption, len(opts))
		for i, o := range opts {
			shown[i] = promptOption{Num: o.Num, Text: redactNeedsInput(nil, o.Text)}
		}
	}
	var fp strings.Builder
	fp.WriteString(ls[q].text + "\n" + promptDetail(ls, q))
	for i, o := range opts {
		fp.WriteString("\n" + strconv.Itoa(o.Num) + "." + o.Text)
		shown[i].Text = clipRunes(shown[i].Text, maxPromptOptionRunes)
	}
	p := menuPrompt{Kind: kind, Question: clipRunes(lsM[q].text, 200), Detail: promptDetail(lsM, q), Options: shown, fpText: fp.String()}
	p.Hash = promptIdentity(kind, fp.String())
	return p
}

func parseScreen(lines []string) ([]screenLine, int) {
	ls := parseScreenLines(lines)
	cursor := -1
	for i := range ls {
		if ls[i].cursor {
			cursor = i
		}
	}
	return ls, cursor
}

func parseScreenLines(lines []string) []screenLine {
	ls := make([]screenLine, len(lines))
	for i, ln := range lines {
		ls[i] = parseScreenLine(ln)
	}
	return ls
}

func questionLine(ls []screenLine, cursor int) int {
	q := cursor - 1
	for q >= 0 && (ls[q].opt || ls[q].continuation()) {
		q--
	}
	return q
}

func collectOptions(ls []screenLine, q, cursor int) ([]promptOption, int) {
	var opts []promptOption
	last := cursor
	for k := q + 1; k < len(ls); k++ {
		if ls[k].opt {
			opts = append(opts, promptOption{Num: ls[k].num, Text: ls[k].body})
			last = k
			continue
		}
		if !ls[k].continuation() {
			break
		}
		appendDescription(opts, ls[k])
	}
	return opts, last
}

func appendDescription(opts []promptOption, l screenLine) {
	if n := len(opts); n > 0 && l.text != "" && !ruleRe().MatchString(l.text) {
		opts[n-1].Text += " " + l.text
	}
}

func numberedFromOne(opts []promptOption) bool {
	for i, o := range opts {
		if o.Num != i+1 {
			return false
		}
	}
	return true
}

func nonBlankCount(ls []screenLine) int {
	n := 0
	for _, l := range ls {
		if l.text != "" {
			n++
		}
	}
	return n
}

func promptKind(question, below string, rules []promptRule) string {
	for _, r := range rules {
		if (r.question == nil || r.question().MatchString(question)) && (r.footer == nil || r.footer().MatchString(below)) {
			return r.kind
		}
	}
	return ""
}

func promptDetail(ls []screenLine, q int) string {
	var keep []string
	for i := q - 1; i >= 0 && q-i <= promptLookback; i-- {
		if borderRe().MatchString(ls[i].text) {
			break
		}
		if ls[i].text == "" || ruleRe().MatchString(ls[i].text) {
			continue
		}
		keep = append([]string{strings.TrimRight(ls[i].text, " ")}, keep...)
	}
	return truncateBlock(strings.Join(keep, "\n"), maxPromptDetailLines, maxPromptDetailRunes)
}

func promptIdentity(kind, text string) string {
	m := hmac.New(sha256.New, fingerprintKey())
	m.Write([]byte("menu-identity\x00" + kind + "\x00" + text))
	return hex.EncodeToString(m.Sum(nil)[:8])
}

func clipRunes(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n]) + "…"
	}
	return s
}

func optionList(p menuPrompt) string {
	var sb strings.Builder
	for i, o := range p.Options {
		if i >= maxPromptOptions {
			break
		}
		sb.WriteString(strconv.Itoa(o.Num) + ". " + o.Text + "\n")
	}
	return strings.TrimRight(sb.String(), "\n")
}

func promptHowTo(n int) string {
	return "reply 1-" + strconv.Itoa(min(n, maxPromptOptions)) + " or esc"
}

const escKey = "\x1b"

func isEscWord(s string) bool {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "esc", "escape", "cancel":
		return true
	}
	return false
}

func formatPrompt(who string, p menuPrompt) string {
	var sb strings.Builder
	sb.WriteString(markAsk + who + " asks: " + p.Question + "\n")
	if p.Detail != "" {
		sb.WriteString("> " + strings.ReplaceAll(p.Detail, "\n", "\n> ") + "\n")
	}
	sb.WriteString(optionList(p) + "\n" + promptHowTo(len(p.Options)))
	return sb.String()
}

func askerName(b Binding) string {
	if agentOrDefault(b.Agent) == agentthreads.DefaultSessionAgent {
		return "Claude"
	}
	return b.Agent
}

var (
	yesRe = lazyRe(`(?i)^yes\b`)
	noRe  = lazyRe(`(?i)^no\b`)
)

func chooseOption(p menuPrompt, reply string) (opt promptOption, ok, answer bool) {
	s := strings.ToLower(strings.TrimSpace(reply))
	switch s {
	case "yes", "y":
		answer = true
		opt, ok = firstOptionMatching(p, yesRe())
	case "no", "n":
		answer = true
		opt, ok = firstOptionMatching(p, noRe())
	default:
		n, isNum := parseOptionNumber(s)
		if !isNum {
			return promptOption{}, false, false
		}
		answer = true
		opt, ok = optionByNumber(p, n)
	}
	if ok && (opt.Num < 1 || opt.Num > 9) {
		ok = false
	}
	return opt, ok, answer
}

func firstOptionMatching(p menuPrompt, re *regexp.Regexp) (promptOption, bool) {
	for _, o := range p.Options {
		if re.MatchString(o.Text) {
			return o, true
		}
	}
	return promptOption{}, false
}

func parseOptionNumber(s string) (int, bool) {
	n, err := strconv.Atoi(s)
	if err != nil || n < 0 || len(s) > 3 {
		return 0, false
	}
	return n, true
}

func optionByNumber(p menuPrompt, n int) (opt promptOption, ok bool) {
	for _, o := range p.Options {
		if o.Num == n {
			opt, ok = o, true
		}
	}
	return opt, ok
}

type promptState struct {
	prompt menuPrompt
	busy   bool
}

func (r *Router) promptEvent(b Binding, state, text string) {
	r.pub(Event{Kind: EvSessionPrompt, Provider: b.Provider, ChannelID: b.ChannelID, ThreadID: b.ThreadID,
		SessionID: b.SessionID, Agent: b.Agent, Project: b.Project, Account: b.Account, State: state, Text: text})
}

func (r *Router) currentPrompt(sessionID string) (menuPrompt, bool, error) {
	scr, err := r.sp.Screen(sessionID, redactWindowLines)
	if err != nil {
		r.forgetPromptMemo(sessionID)
		return menuPrompt{}, false, err
	}
	gen := r.bus.secretGen()
	if p, ok, hit := r.memoPrompt(sessionID, scr, gen); hit {
		return p, ok, nil
	}
	p, ok := r.findPrompt(scr)
	r.storePromptMemo(sessionID, scr, gen, p, ok)
	return p, ok, nil
}

func (r *Router) findPrompt(scr string) (menuPrompt, bool) {
	p, ok := detectPrompt(lastScreenRows(r.bus.Redact(scr)))
	if !ok {
		return menuPrompt{}, false
	}
	m, ok := detectPrompt(lastScreenRows(redactScreen(r.bus, scr)))
	if !ok || len(m.Options) != len(p.Options) {
		return menuPrompt{}, false
	}
	p.Question, p.Detail, p.Options = m.Question, m.Detail, m.Options
	return p, true
}

const promptMemoMax = 256

type promptMemo struct {
	screen string
	gen    uint64
	prompt menuPrompt
	ok     bool
}

func (r *Router) memoPrompt(sessionID, screen string, gen uint64) (menuPrompt, bool, bool) {
	r.memoMu.Lock()
	defer r.memoMu.Unlock()
	m, found := r.promptMemos[sessionID]
	if !found || m.gen != gen || m.screen != screen {
		return menuPrompt{}, false, false
	}
	p := m.prompt
	p.Options = append([]promptOption(nil), p.Options...)
	return p, m.ok, true
}

func (r *Router) forgetPromptMemo(sessionID string) {
	r.memoMu.Lock()
	delete(r.promptMemos, sessionID)
	r.memoMu.Unlock()
}

func (r *Router) storePromptMemo(sessionID, screen string, gen uint64, p menuPrompt, ok bool) {
	p.Options = append([]promptOption(nil), p.Options...)
	r.memoMu.Lock()
	defer r.memoMu.Unlock()
	if r.promptMemos == nil || len(r.promptMemos) >= promptMemoMax {
		if _, held := r.promptMemos[sessionID]; !held {
			r.promptMemos = make(map[string]promptMemo)
		}
	}
	r.promptMemos[sessionID] = promptMemo{screen: screen, gen: gen, prompt: p, ok: ok}
}

func lastScreenRows(screen string) string {
	rows := strings.Split(screen, "\n")
	if len(rows) > screenLines {
		rows = rows[len(rows)-screenLines:]
	}
	return strings.Join(rows, "\n")
}

func (r *Router) announcePrompt(ctx context.Context, b Binding, p menuPrompt) {
	r.promptEvent(b, "waiting", p.Question)
	if !r.mirrorPostable(b) {
		return
	}
	if r.needsInputOwnsPrompt(b, time.Time{}) {
		r.withholdMenu(b.SessionID, p, r.now())
		return
	}
	r.postMenu(ctx, b, p)
}

func (r *Router) watchPrompt(ctx context.Context, b Binding, idle time.Duration) {
	if idle < r.promptIdle {
		return
	}
	if r.promptBusy(b.SessionID) {
		return
	}
	p, ok, err := r.currentPrompt(b.SessionID)
	if err != nil {
		return
	}
	since, withheld := r.withheldSince(b.SessionID)
	closed, announce := r.reconcilePrompt(b.SessionID, p, ok)
	if closed {
		r.announceClosed(ctx, b, withheld)
	}
	switch {
	case announce:
		r.announcePrompt(ctx, b, p)
	case withheld && ok && !closed:
		r.releaseMenu(ctx, b, p, since)
	}
}

func (r *Router) promptBusy(sessionID string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	st := r.prompts[sessionID]
	return st != nil && st.busy
}

func (r *Router) reconcilePrompt(sessionID string, p menuPrompt, ok bool) (closed, announce bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	st := r.prompts[sessionID]
	switch {
	case st != nil && st.busy:
	case !ok && st != nil:
		r.dropPromptLocked(sessionID)
		closed = true
	case !ok || (st != nil && st.prompt.Hash == p.Hash):
	default:
		r.prompts[sessionID] = &promptState{prompt: p}
		announce = true
	}
	return closed, announce
}

func (r *Router) cmdPrompt(ctx context.Context, t Transport, m Inbound, b Binding) {
	if !r.sp.Alive(b.SessionID) {
		r.say(ctx, t, m, markWarn+"session ended")
		return
	}
	if r.withheld(m, t.Name(), b) {
		return
	}
	r.mu.Lock()
	st := r.prompts[b.SessionID]
	var p menuPrompt
	if st != nil {
		p = st.prompt
	}
	r.mu.Unlock()
	if st == nil {
		found, ok, err := r.currentPrompt(b.SessionID)
		if err != nil {
			r.say(ctx, t, m, markWarn+"screen unavailable: "+r.reason(err))
			return
		}
		if !ok {
			r.say(ctx, t, m, markInfo+"no prompt is waiting")
			return
		}
		p = found
		r.mu.Lock()
		if r.prompts[b.SessionID] == nil {
			r.prompts[b.SessionID] = &promptState{prompt: p}
		}
		r.mu.Unlock()
		r.promptEvent(b, "waiting", p.Question)
	}
	r.post(ctx, t, m.ChannelID, m.ThreadID, formatPrompt(askerName(b), p), false, b)
}

func (r *Router) claimPrompt(sessionID string) (menuPrompt, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	st := r.prompts[sessionID]
	if st == nil || st.busy {
		return menuPrompt{}, false
	}
	st.busy = true
	return st.prompt, true
}

func (r *Router) settlePrompt(sessionID string, next *menuPrompt) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if next == nil {
		r.dropPromptLocked(sessionID)
		return
	}
	r.prompts[sessionID] = &promptState{prompt: *next}
}

func (r *Router) answerPrompt(ctx context.Context, t Transport, m Inbound, b Binding, text string) bool {
	if b.State != BindingActive || !r.sp.Alive(b.SessionID) {
		return false
	}
	if !r.iw.tryClaim(b.SessionID) {
		r.say(ctx, t, m, "another input for this session is in flight; try again")
		return true
	}
	defer r.iw.release(b.SessionID)
	cur, ok := r.claimPrompt(b.SessionID)
	if !ok {
		return false
	}
	next := &cur
	defer func() { r.settlePrompt(b.SessionID, next) }()
	line := sanitizeInput(text)
	shaped, wantEsc := replyShape(cur, line)

	nx, done, handled := r.recheckPrompt(ctx, t, m, b, cur, shaped)
	if done {
		next = nx
		return handled
	}
	if wantEsc {
		next = r.cancelMenu(ctx, t, m, b, cur)
		return true
	}
	opt, picked, _ := chooseOption(cur, line)
	if !picked {
		r.say(ctx, t, m, markWarn+noOptionReply(cur, shaped))
		return true
	}
	next = r.pickOption(ctx, t, m, b, cur, opt)
	return true
}

func replyShape(cur menuPrompt, line string) (shaped, wantEsc bool) {
	_, _, shaped = chooseOption(cur, line)
	wantEsc = isEscWord(line)
	return shaped || wantEsc, wantEsc
}

func (r *Router) recheckPrompt(ctx context.Context, t Transport, m Inbound, b Binding, cur menuPrompt, shaped bool) (next *menuPrompt, done, handled bool) {
	fresh, ok, err := r.currentPrompt(b.SessionID)
	switch {
	case err != nil:
		r.say(ctx, t, m, markWarn+"screen unavailable: "+r.reason(err))
		return &cur, true, true
	case !ok:
		r.promptEvent(b, "closed", "prompt closed")
		if !shaped {
			return nil, true, false
		}
		r.say(ctx, t, m, markWarn+"prompt closed: your reply was not sent")
		return nil, true, true
	case fresh.Hash != cur.Hash:
		r.say(ctx, t, m, markWarn+"the prompt changed: your reply was not sent")
		r.announcePrompt(ctx, b, fresh)
		return &fresh, true, true
	}
	return &cur, false, false
}

func noOptionReply(cur menuPrompt, shaped bool) string {
	if shaped {
		return "no such option. valid options:\n" + optionList(cur)
	}
	return "a prompt is waiting: reply with an option number, or `esc` to cancel\n" + optionList(cur)
}

func (r *Router) pickOption(ctx context.Context, t Transport, m Inbound, b Binding, cur menuPrompt, opt promptOption) *menuPrompt {
	key := strconv.Itoa(opt.Num)
	if !r.sendKey(ctx, t, m, b, key, "menu option "+key) {
		return &cur
	}
	_ = r.sleep(ctx, r.verifyDelay)
	after, still, err := r.currentPrompt(b.SessionID)
	switch {
	case err == nil && still && after.Hash == cur.Hash:
		r.say(ctx, t, m, markWarn+"the prompt is still open: option "+key+" was not taken. Current options:\n"+optionList(cur))
		return &cur
	case err == nil && still:
		r.promptEvent(b, "answered", opt.Text)
		r.say(ctx, t, m, markOK+"selected: "+opt.Text)
		r.announcePrompt(ctx, b, after)
		return &after
	}
	r.promptEvent(b, "answered", opt.Text)
	r.say(ctx, t, m, markOK+"selected: "+opt.Text)
	return nil
}

func (r *Router) sendKey(ctx context.Context, t Transport, m Inbound, b Binding, key, label string) bool {
	if !r.writeKey(ctx, t, m, b, key, label) {
		return false
	}
	r.auditThread(t.Name(), m.UserID, AccessActionThreadKey, b.SessionID)
	return true
}

func (r *Router) writeKey(ctx context.Context, t Transport, m Inbound, b Binding, key, label string) bool {
	if err := r.writeAnswer(b.SessionID, key); err != nil {
		r.pub(Event{Kind: EvError, Provider: t.Name(), SessionID: b.SessionID, Text: "write: " + err.Error()})
		r.say(ctx, t, m, markWarn+"could not send the key to the session: "+r.reason(err))
		return false
	}
	r.markInput(b.SessionID)
	r.pub(Event{Kind: EvSessionInput, Provider: t.Name(), ChannelID: b.ChannelID, ThreadID: b.ThreadID, User: m.UserID,
		SessionID: b.SessionID, Agent: b.Agent, Project: b.Project, Account: b.Account, Text: label})
	return true
}

func (r *Router) sendEsc(ctx context.Context, t Transport, m Inbound, b Binding) bool {
	return r.sendKey(ctx, t, m, b, escKey, "key Escape")
}

func (r *Router) cancelMenu(ctx context.Context, t Transport, m Inbound, b Binding, cur menuPrompt) *menuPrompt {
	if !r.sendEsc(ctx, t, m, b) {
		return &cur
	}
	_ = r.sleep(ctx, r.verifyDelay)
	after, still, err := r.currentPrompt(b.SessionID)
	switch {
	case err == nil && still:
		r.say(ctx, t, m, markWarn+"the prompt is still open: Escape did not close it. Current options:\n"+optionList(after))
		return &after
	case err != nil:
		return &cur
	}
	r.promptEvent(b, "cancelled", cur.Question)
	r.say(ctx, t, m, markOK+"cancelled")
	return nil
}

func (r *Router) cmdEsc(ctx context.Context, t Transport, m Inbound, b Binding) {
	if !r.sp.Alive(b.SessionID) {
		r.say(ctx, t, m, markWarn+"session ended")
		return
	}
	if !r.iw.tryClaim(b.SessionID) {
		r.say(ctx, t, m, "another input for this session is in flight; try again")
		return
	}
	defer r.iw.release(b.SessionID)
	cur, pending := r.claimPrompt(b.SessionID)
	if pending {
		next := &cur
		defer func() { r.settlePrompt(b.SessionID, next) }()
		next = r.cancelMenu(ctx, t, m, b, cur)
		return
	}
	if r.sendEsc(ctx, t, m, b) {
		r.say(ctx, t, m, markOK+"sent Escape")
	}
}
