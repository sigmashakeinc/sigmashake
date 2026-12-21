package accept

import (
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/chatmd"
	"github.com/sigmashakeinc/ssg-go/internal/terminal"
)

const (
	acctUnreadableWhy = "account dialog not recognised"
	acctPeekTitle1    = "This session belongs to another account"
	acctPeekTitle2    = "Copy this session to "

	KindAccountCopy = "account-copy"
	SkipAccountCopy = "account-copy"

	acctWindow     = 5 * time.Minute
	acctTailRows   = 16
	acctFrameMax   = 14
	acctStage1Rows = 7
	acctCursor     = "❯"
	acctEmailExpr  = `[A-Za-z0-9._%+\-]+@[A-Za-z0-9\-]+(?:\.[A-Za-z0-9\-]+)*\.[A-Za-z]{2,}`
	acctOrgExpr    = `(?:\s+\([^()]*\))?`
)

var (
	acctFooter1Re  = regexp.MustCompile(`(?i)^enter to confirm\s+·\s+esc to exit$`)
	acctFooter2Re  = regexp.MustCompile(`(?i)^enter to confirm\s+·\s+esc to cancel$`)
	acctTitleAnyRe = regexp.MustCompile(`^(?:This session belongs to another account|Copy this session to )`)
	acctTrailRe    = regexp.MustCompile(`^─* \S.* ─$`)
	acctTopRe      = regexp.MustCompile(`^─{8,}$`)
	acctTitle1Re   = regexp.MustCompile(`^This session belongs to another account$`)
	acctStartedRe  = regexp.MustCompile(`^Started as\s+\S.*$`)
	acctLoggedRe   = regexp.MustCompile(`^Logged in as\s+(` + acctEmailExpr + `)` + acctOrgExpr + `$`)
	acctCopyRe     = regexp.MustCompile(`^Copy to (` + acctEmailExpr + `)` + acctOrgExpr + ` and continue$`)
	acctTitle2Re   = regexp.MustCompile(`^Copy this session to (` + acctEmailExpr + `)` + acctOrgExpr + `\?$`)
	acctExitRe     = regexp.MustCompile(`^Exit Claude Code$`)
	acctLoginRe    = regexp.MustCompile(`^Change login$`)
	acctContinueRe = regexp.MustCompile(`^Continue$`)
	acctBackRe     = regexp.MustCompile(`^Go Back$`)
	acctAnyEmailRe = regexp.MustCompile(acctEmailExpr)
)

type acctRow struct {
	text   string
	cursor bool
}

type acctDialog struct {
	stage  int
	email  string
	cursor int
	target int
	label  string
	rows   []string
	bad    string
}

type acctSeenEntry struct {
	email string
	at    time.Time
}

func readAcctRow(raw string) acctRow {
	t := strings.Trim(raw, " \t\r│")
	if strings.HasPrefix(t, acctCursor) {
		return acctRow{text: strings.TrimSpace(strings.TrimPrefix(t, acctCursor)), cursor: true}
	}
	return acctRow{text: t}
}

func plainASCII(s string) bool {
	for _, r := range s {
		if r < 0x20 || r > 0x7e {
			return false
		}
	}
	return true
}

func acctTrimTrail(rows []string) ([]string, bool) {
	n := len(rows)
	if n < 2 || !acctTrailRe.MatchString(rows[n-1]) {
		return rows, false
	}
	above := readAcctRow(rows[n-2])
	if above.cursor || !(acctFooter1Re.MatchString(above.text) || acctFooter2Re.MatchString(above.text)) {
		return rows, false
	}
	return rows[:n-1], true
}

func parseAccountCopy(screen string) (acctDialog, bool) {
	kept := keptRows(screen)
	all, trimmed := acctTrimTrail(kept)
	tail := all[max(0, len(all)-acctTailRows):]
	if len(tail) == 0 {
		return acctDialog{}, false
	}
	rows := make([]acctRow, len(tail))
	for i, r := range tail {
		rows[i] = readAcctRow(r)
	}
	last := rows[len(rows)-1]
	var stage int
	switch {
	case last.cursor:
		return acctDialog{}, false
	case acctFooter1Re.MatchString(last.text):
		stage = 1
	case acctFooter2Re.MatchString(last.text):
		stage = 2
	default:
		return acctDialog{}, false
	}
	title := acctTitleRow(rows, stage)
	if title < 0 {
		if acctMarkerRows(rows[:len(rows)-1]) {
			return acctDialog{bad: "dialog cut"}, true
		}
		return acctDialog{}, false
	}
	frame := rows[title:]
	a := acctDialog{stage: stage, cursor: -1, target: -1}
	top := len(all) - len(tail) + title - 1
	switch {
	case top < 0 || !acctTopRe.MatchString(all[top]):
		a.bad = "dialog top border not found"
	case trimmed && chatmd.Width(kept[len(kept)-1]) != chatmd.Width(all[top]):
		a.bad = "session-name row not as wide as the dialog border"
	case toolBlock(tail[:title]) || toolBlock(tail[title+1:len(tail)-1]):
		a.bad = "tool output above or inside the dialog"
	case len(frame) > acctFrameMax:
		a.bad = "dialog layout not as expected"
	case stage == 1:
		a.readStage1(frame)
	default:
		a.readStage2(frame)
	}
	if a.bad != "" {
		return acctDialog{bad: a.bad}, true
	}
	return a, true
}

func unreadableAccountDialog(rows []string) (Decision, bool) {
	for i := len(rows) - 1; i >= max(1, len(rows)-acctTailRows); i-- {
		title := readAcctRow(rows[i])
		if title.cursor || !acctTitleAnyRe.MatchString(title.text) || !acctTopRe.MatchString(rows[i-1]) {
			continue
		}
		after := rows[i+1:]
		if len(after) > acctFrameMax {
			return Decision{}, false
		}
		for _, r := range after {
			if acctTopRe.MatchString(r) {
				return Decision{}, false
			}
		}
		a := acctDialog{cursor: -1, target: -1}
		for _, r := range rows[i:] {
			row := readAcctRow(r)
			prefix := "  "
			if row.cursor {
				prefix = acctCursor + " "
			}
			a.rows = append(a.rows, prefix+row.text)
		}
		d := a.hold(acctUnreadableWhy)
		d.unreadable = true
		return d, true
	}
	return Decision{}, false
}

func acctTitleRow(rows []acctRow, stage int) int {
	prefix := "This session belongs to"
	if stage == 2 {
		prefix = "Copy this session to"
	}
	for i := len(rows) - 2; i >= 0; i-- {
		if strings.HasPrefix(rows[i].text, prefix) {
			return i
		}
	}
	return -1
}

func acctMarkerRows(rows []acctRow) bool {
	var cont, back bool
	for _, r := range rows {
		switch {
		case strings.HasPrefix(r.text, "Logged in as "):
			return true
		case strings.HasPrefix(r.text, "Copy to ") && strings.HasSuffix(r.text, " and continue"):
			return true
		case acctContinueRe.MatchString(r.text):
			cont = true
		case acctBackRe.MatchString(r.text):
			back = true
		}
	}
	return cont && back
}

func (a *acctDialog) readStage1(frame []acctRow) {
	if len(frame) != acctStage1Rows {
		a.bad = "dialog layout not as expected"
		return
	}
	opts := frame[3:6]
	logged := acctLoggedRe.FindStringSubmatch(frame[2].text)
	if !acctTitle1Re.MatchString(frame[0].text) || !acctStartedRe.MatchString(frame[1].text) || logged == nil {
		a.bad = "dialog layout not as expected"
		return
	}
	var exits, logins, copies int
	copyEmail := ""
	for i, o := range opts {
		switch m := acctCopyRe.FindStringSubmatch(o.text); {
		case acctExitRe.MatchString(o.text):
			exits++
		case acctLoginRe.MatchString(o.text):
			logins++
		case m != nil:
			copies++
			copyEmail, a.target, a.label = m[1], i, o.text
		}
	}
	if exits != 1 || logins != 1 || copies != 1 {
		a.bad = "option rows not as expected"
		return
	}
	if !a.readCursor(frame, 3, 6) || !a.readEmail(frame[:6], logged[1], 1, 2, 3+a.target) {
		return
	}
	if asciiLower(logged[1]) != asciiLower(copyEmail) {
		a.bad = "two different emails on screen"
	}
}

func (a *acctDialog) readStage2(frame []acctRow) {
	n := len(frame)
	if n < 5 {
		a.bad = "dialog layout not as expected"
		return
	}
	title := acctTitle2Re.FindStringSubmatch(frame[0].text)
	if title == nil {
		a.bad = "dialog layout not as expected"
		return
	}
	opts := frame[n-3 : n-1]
	for _, r := range frame[1 : n-3] {
		if r.cursor || acctOptionText(r.text) || acctFooter1Re.MatchString(r.text) || acctFooter2Re.MatchString(r.text) {
			a.bad = "dialog layout not as expected"
			return
		}
	}
	var conts, backs int
	for i, o := range opts {
		switch {
		case acctContinueRe.MatchString(o.text):
			conts++
			a.target, a.label = i, o.text
		case acctBackRe.MatchString(o.text):
			backs++
		}
	}
	if conts != 1 || backs != 1 {
		a.bad = "option rows not as expected"
		return
	}
	a.readCursor(frame, n-3, n-1)
	if a.bad == "" {
		a.readEmail(frame[:n-1], title[1], 0)
	}
}

func acctOptionText(text string) bool {
	return acctExitRe.MatchString(text) || acctLoginRe.MatchString(text) || acctContinueRe.MatchString(text) ||
		acctBackRe.MatchString(text) || acctCopyRe.MatchString(text)
}

func asciiLower(s string) string {
	b := []byte(s)
	for i, c := range b {
		if c >= 'A' && c <= 'Z' {
			b[i] = c + ('a' - 'A')
		}
	}
	return string(b)
}

func (a *acctDialog) readCursor(frame []acctRow, from, to int) bool {
	count := 0
	for i, r := range frame[:len(frame)-1] {
		if !r.cursor {
			continue
		}
		if i < from || i >= to {
			a.bad = "cursor not on an option row"
			return false
		}
		a.cursor = i - from
		count++
	}
	if count != 1 {
		a.bad = "cursor not readable"
		return false
	}
	return true
}

func (a *acctDialog) readEmail(frame []acctRow, email string, plainRows ...int) bool {
	for _, i := range plainRows {
		if !plainASCII(frame[i].text) {
			a.bad = "hidden or non-ASCII characters in an email row"
			return false
		}
	}
	for _, r := range frame {
		for _, found := range acctAnyEmailRe.FindAllString(r.text, -1) {
			if asciiLower(found) != asciiLower(email) {
				a.bad = "two different emails on screen"
				return false
			}
		}
	}
	a.email = asciiLower(email)
	for _, r := range frame {
		prefix := "  "
		if r.cursor {
			prefix = acctCursor + " "
		}
		a.rows = append(a.rows, prefix+r.text)
	}
	return true
}

func acctListed(configured []string, email string) bool {
	if email == "" {
		return false
	}
	for _, c := range configured {
		if asciiLower(strings.TrimSpace(c)) == email {
			return true
		}
	}
	return false
}

func (a acctDialog) hold(why string) Decision {
	sig := signature([]string{KindAccountCopy, strconv.Itoa(a.stage), a.email, strconv.Itoa(a.cursor), a.bad, why})
	return Decision{
		Dialog: true, Kind: KindSkip, Skip: SkipAccountCopy, Label: truncate(a.email, maxLabel),
		Excerpt: truncate("account-copy: "+why, maxExcerpt), Sig: sig, Text: strings.Join(a.rows, "\n"),
	}
}

func (a acctDialog) decision(configured []string, prior string) Decision {
	switch {
	case a.bad != "":
		return a.hold(a.bad)
	case !acctListed(configured, a.email):
		return a.hold(a.email + " not a configured account")
	case a.stage == 2 && prior != "" && asciiLower(strings.TrimSpace(prior)) != a.email:
		return a.hold("dialog 2 email " + a.email + " differs from dialog 1 email " + prior)
	}
	d := Decision{
		Dialog: true, Kind: KindAccountCopy, Label: truncate(a.label, maxLabel), acct: true,
		Sig:     signature([]string{KindAccountCopy, strconv.Itoa(a.stage), a.email, strconv.Itoa(a.cursor)}),
		Text:    strings.Join(a.rows, "\n"),
		Excerpt: truncate("account-copy: "+strings.Join(strings.Fields(strings.Join(a.rows, " / ")), " "), maxExcerpt),
	}
	switch {
	case a.cursor < a.target:
		d.Keys = keyDown
	case a.cursor > a.target:
		d.Keys = keyUp
	default:
		d.Keys = keyEnter
	}
	return d
}

func decideAccountCopy(screen string, configured []string, prior string) (Decision, acctDialog, bool) {
	a, ok := parseAccountCopy(screen)
	if !ok {
		return Decision{}, acctDialog{}, false
	}
	return a.decision(configured, prior), a, true
}

func (e *Engine) accountCopyDecision(v terminal.AcceptView, screen string) (Decision, bool) {
	a, ok := parseAccountCopy(screen)
	if !ok {
		return Decision{}, false
	}
	var configured []string
	if a.bad == "" {
		configured = e.acctConfigured(v.ID)
	}
	d := a.decision(configured, e.acctPrior(v.ID))
	if d.Skip == "" && a.stage == 1 {
		e.mu.Lock()
		e.acctSeen[v.ID] = acctSeenEntry{email: a.email, at: e.cfg.Now()}
		e.mu.Unlock()
	}
	return d, true
}

func (e *Engine) acctPrior(id string) string {
	e.mu.Lock()
	defer e.mu.Unlock()
	s, ok := e.acctSeen[id]
	if !ok {
		return ""
	}
	if e.cfg.Now().Sub(s.at) >= acctWindow {
		delete(e.acctSeen, id)
		return ""
	}
	return s.email
}

func (e *Engine) acctConfigured(id string) []string {
	e.mu.Lock()
	list, ok := e.acctCfg[id]
	e.mu.Unlock()
	if ok {
		return list
	}
	if e.cfg.AccountEmails != nil {
		list = e.cfg.AccountEmails()
	}
	e.mu.Lock()
	e.acctCfg[id] = list
	e.mu.Unlock()
	return list
}

type accountEmailer interface {
	AcceptAccountEmail() string
}

var _ accountEmailer = (*terminal.Session)(nil)

func settleMayAnswer(t Target, screen string) bool {
	a, ok := parseAccountCopy(screen)
	if !ok || a.bad != "" {
		return false
	}
	src, ok := t.(accountEmailer)
	if !ok {
		return false
	}
	current := asciiLower(strings.TrimSpace(src.AcceptAccountEmail()))
	return current != "" && current == a.email
}

type screenPeeker interface {
	AcceptPeekScreen() (string, bool)
}

var _ screenPeeker = (*terminal.Session)(nil)

func peekAccountTitle(text string) (sig string, found bool) {
	rows := keptRows(text)
	rows = rows[max(0, len(rows)-acctTailRows):]
	for i := len(rows) - 1; i >= 0; i-- {
		row := readAcctRow(rows[i]).text
		if !strings.Contains(row, acctPeekTitle1) && !strings.Contains(row, acctPeekTitle2) {
			continue
		}
		frame := make([]string, 0, acctFrameMax)
		for _, r := range rows[i:min(len(rows), i+acctFrameMax)] {
			frame = append(frame, readAcctRow(r).text)
		}
		return strings.Join(frame, "\n"), true
	}
	return "", false
}
