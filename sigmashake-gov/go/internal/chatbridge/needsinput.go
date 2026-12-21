package chatbridge

import (
	"regexp"
	"strings"
	"unicode/utf8"
)

const (
	inputKindMenu     = "menu"
	inputKindYesNo    = "yesno"
	inputKindEnter    = "enter"
	inputKindPassword = "password"
)

const (
	excerptLines      = 12
	excerptLineRunes  = 160
	fingerprintHexLen = 12
	contextLines      = 8
	secretWindow      = 3
)

type inputPrompt struct {
	Kind        string
	Question    string
	Options     []promptOption
	YesWord     string
	NoWord      string
	Menu        menuPrompt
	Fingerprint string
}

func (p inputPrompt) secret() bool { return p.Kind == inputKindPassword }

var (
	selectionFooterRe = lazyRe(`(?i)\besc(?:ape)?\s+to\s+(?:cancel|go\s+back)\b|\benter\s+to\s+(?:select|confirm|submit|choose)\b|(?:↑\s*/?\s*↓|↓\s*/?\s*↑)\s+to\s+(?:navigate|select|move|choose)\b|\bpress\s+enter\s+to\s+(?:confirm|continue|select|submit)\b`)
	trustQuestionRe   = lazyRe(`(?i)^do you trust\b`)
	footerHintRe      = lazyRe(`(?i)\b(?:esc|escape|enter|return|tab|ctrl|shift|alt|cancel|amend|select|confirm|navigate|choose|submit|space|toggle)\b|[↑↓←→]`)

	yesNoRe    = lazyRe(`(?i)[\[(]\s*(y(?:es)?|n(?:o)?)\s*/\s*(y(?:es)?|n(?:o)?)(?:\s*/\s*\[fingerprint\])?\s*[\])]\s*[?:]?$`)
	enterRe    = lazyRe(`(?i)^\W*(?:\w[\w'’.-]*,?\s+){0,3}(?:press|hit)\s+(?:enter|return|any\s+key)\b(?:\s+(?:to|for)\b[^:]{0,40}?)?(?:\s*\.){0,3}\s*[:>…]?\s*[\])]?$`)
	continueRe = lazyRe(`(?i)^\W*(?:\w[\w'’]*\s+){0,6}(?:continue|proceed)\s*\?\s*(?:[\[(][^\])]{0,12}[\])])?\s*:?$`)
	sureRe     = lazyRe(`(?i)^\W*are you sure\b[^?]{0,80}\?\s*(?:[\[(][^\])]{0,12}[\])])?\s*:?$`)

	secretKeywordRe = lazyRe(`(?i)\b(?:pass(?:word|phrase|code|wd)|pin|otp|api[ _-]?key|access[ _-]?key|secret|token|credentials?|private key|one[- ]time (?:code|password|passcode)|(?:verification|auth(?:entication)?|security|confirmation|login|sign[- ]?in) code|authenticator|\d+[- ]digit (?:code|pin|number)|2fa|mfa)\b`)
	usernameForRe   = lazyRe(`(?i)^(?:username|user name|login) for\b`)
	promptShapeRe   = lazyRe(`(?i)[:>?)\]]\s*$|\b(?:press|hit)\s+(?:enter|return)\b|\benter\b`)

	shellInputRe     = lazyRe(`^\s*(?:\S+\s+){0,2}\S*[$#❯➜]\s+\S`)
	shellPromptEndRe = lazyRe(`[$#❯➜]\s*$`)

	boxOnlyRe    = lazyRe(`^[\s╭╮╰╯─━│┃╌┄┈|]*$`)
	frameLeadRe  = lazyRe(`^(\s*)[│┃]`)
	frameTrailRe = lazyRe(`\s*[│┃]\s*$`)
	pointerOptRe = lazyRe(`^(\s*)(?:([❯›▶▸»➜→>])\s*)?(\d{1,2})[.)](\s+\S.*)$`)
)

var inputPromptRules = append(append([]promptRule{}, promptRules...),
	promptRule{kind: "permission", question: trustQuestionRe},
	promptRule{kind: "menu", footer: selectionFooterRe},
)

func normalizeInputLine(ln string) string {
	if ruleRe().MatchString(ln) {
		return strings.TrimRight(ln, " \t")
	}
	if boxOnlyRe().MatchString(ln) {
		return ""
	}
	ln = frameLeadRe().ReplaceAllString(ln, "$1 ")
	ln = strings.TrimRight(frameTrailRe().ReplaceAllString(ln, ""), " \t")
	if m := pointerOptRe().FindStringSubmatch(ln); m != nil {
		if m[2] != "" {
			return m[1] + "❯ " + m[3] + "." + m[4]
		}
		return m[1] + m[3] + "." + m[4]
	}
	return ln
}

func normalizeInputScreen(screen string) string {
	lines := strings.Split(screen, "\n")
	for i, ln := range lines {
		lines[i] = normalizeInputLine(ln)
	}
	return strings.Join(lines, "\n")
}

var headlineRe = lazyRe(`(?i)^(?:do you want to|would you like to|do you trust|allow (?:this |the )?(?:command|tool|edit|change|request))\b.{0,200}\?$`)

const headlineLines = 30

func headline(screen, question string) string {
	if headlineRe().MatchString(question) {
		return question
	}
	lines := strings.Split(screen, "\n")
	for i, seen := len(lines)-1, 0; i >= 0 && seen < headlineLines; i-- {
		t := strings.TrimSpace(lines[i])
		if t == "" {
			continue
		}
		seen++
		if headlineRe().MatchString(t) {
			return clipRunes(t, 200)
		}
	}
	return question
}

func lastNonEmptyLines(screen string, n int) []string {
	lines := strings.Split(screen, "\n")
	var out []string
	for i := len(lines) - 1; i >= 0 && len(out) < n; i-- {
		if s := strings.TrimSpace(lines[i]); s != "" {
			out = append([]string{s}, out...)
		}
	}
	return out
}

func menuIsLive(norm string, m menuPrompt) bool {
	lines := strings.Split(norm, "\n")
	last := menuLastOptionLine(lines, len(m.Options))
	if last < 0 {
		return false
	}
	return menuTailIsFooter(lines[last+1:])
}

func menuLastOptionLine(lines []string, n int) int {
	last := -1
	for i, ln := range lines {
		pl := parseScreenLine(ln)
		if pl.opt && pl.num == n {
			last = i
		}
	}
	return last
}

func menuTailIsFooter(tail []string) bool {
	for _, ln := range tail {
		t := strings.TrimSpace(ln)
		if t == "" || ruleRe().MatchString(t) {
			continue
		}
		if shellInputRe().MatchString(t) || shellPromptEndRe().MatchString(t) || !footerHintRe().MatchString(t) {
			return false
		}
	}
	return true
}

func secretPrompt(lines []string) bool {
	if len(lines) == 0 {
		return false
	}
	last := lines[len(lines)-1]
	if usernameForRe().MatchString(last) {
		return true
	}
	if !promptShapeRe().MatchString(last) {
		return false
	}
	for _, ln := range lines {
		if secretKeywordRe().MatchString(ln) {
			return true
		}
	}
	return false
}

func detectNeedsInput(sessionID, screen string) (inputPrompt, bool) {
	norm := normalizeInputScreen(screen)
	if m, ok := detectMenu(norm, inputPromptRules); ok && menuIsLive(norm, m) {
		p := inputPrompt{Kind: inputKindMenu, Question: headline(norm, m.Question), Options: m.Options, Menu: m}
		p.Fingerprint = inputFingerprint(sessionID, p.Kind, m.fpText)
		return p, true
	}
	window := lastNonEmptyLines(norm, secretWindow)
	if len(window) == 0 {
		return inputPrompt{}, false
	}
	last := window[len(window)-1]
	ctxRows := lastNonEmptyLines(norm, contextLines)
	masked := maskSecrets(nil, ctxRows)
	p := inputPrompt{Question: clipRunes(masked[len(masked)-1], 200)}
	switch {
	case secretPrompt(window):
		p.Kind = inputKindPassword
	case shellInputRe().MatchString(last) || shellPromptEndRe().MatchString(last):
		return inputPrompt{}, false
	case yesNoRe().MatchString(last):
		p.Kind = inputKindYesNo
		p.YesWord, p.NoWord = yesNoWords(last)
	case enterRe().MatchString(last):
		p.Kind = inputKindEnter
	case continueRe().MatchString(last), sureRe().MatchString(last):
		p.Kind = inputKindYesNo
		p.YesWord, p.NoWord = "y", "n"
	default:
		return inputPrompt{}, false
	}
	ctx := strings.Join(strings.Fields(strings.Join(ctxRows, "\n")), " ")
	p.Fingerprint = inputFingerprint(sessionID, p.Kind, ctx)
	return p, true
}

func yesNoWords(line string) (yes, no string) {
	m := yesNoRe().FindStringSubmatch(line)
	yes, no = "y", "n"
	if m == nil {
		return
	}
	for _, w := range m[1:3] {
		switch lw := strings.ToLower(w); {
		case strings.HasPrefix(lw, "y"):
			yes = lw
		case strings.HasPrefix(lw, "n"):
			no = lw
		}
	}
	return
}

type secretRule struct {
	re    func() *regexp.Regexp
	pred  func(string) bool
	spans func(string) [][2]int
}

const assignPrefix = `(?i)[A-Za-z0-9_.-]*(?:pass(?:word|wd|phrase|code)?|secret|token|api[_-]?key|private[_-]?key|credential|otp)[A-Za-z0-9_.-]*(?:\\*["'])?\s*[=:]\s*`

const dbPassCmd = `(?:^|[^A-Za-z0-9_.-])(?i:mysql[a-z]*|mariadb(?:-[a-z]+)?|mycli|sshpass)(?:\.exe)?[ \t](?:[^|;&]{0,400}?\s)??`

const dbPassPrefix = dbPassCmd + `-p[ \t]*`

const opensslPassPrefix = `(?:^|\s)-pass(?:in|out)?(?:\s+|=)`

func htpasswdSpans(m string) [][2]int {
	toks := htpasswdTokens(m)
	pos, batch, noFile := htpasswdArgs(m, toks)
	idx := 2
	if noFile {
		idx = 1
	}
	if !batch || idx >= len(pos) {
		return nil
	}
	return [][2]int{pos[idx]}
}

func htpasswdTokens(m string) [][2]int {
	var toks [][2]int
	for i := 0; i < len(m); {
		if m[i] == ' ' || m[i] == '\t' {
			i++
			continue
		}
		a := i
		i = htpasswdTokenEnd(m, i)
		toks = append(toks, [2]int{a, i})
	}
	return toks
}

func htpasswdTokenEnd(m string, i int) int {
	var q byte
	for ; i < len(m); i++ {
		c := m[i]
		if q != 0 {
			if c == q {
				q = 0
			}
		} else if c == '"' || c == '\'' {
			q = c
		} else if c == ' ' || c == '\t' {
			break
		}
	}
	return i
}

var htpasswdSeps = map[string]bool{"|": true, "||": true, "&&": true, ";": true, "&": true, "│": true, "┃": true, "║": true}

func htpasswdArgs(m string, toks [][2]int) (pos [][2]int, batch, noFile bool) {
	skip := false
scan:
	for _, t := range toks[1:] {
		s := m[t[0]:t[1]]
		switch {
		case htpasswdSeps[s]:
			break scan
		case skip:
			skip = false
		case s == "--batch":
			batch = true
		case strings.HasPrefix(s, "--"):
		case len(s) > 1 && s[0] == '-':
			batch, noFile, skip = htpasswdShortOpt(s, batch, noFile)
		default:
			pos = append(pos, t)
		}
	}
	return pos, batch, noFile
}

func htpasswdShortOpt(s string, batch, noFile bool) (bool, bool, bool) {
	batch = batch || strings.Contains(s, "b")
	noFile = noFile || strings.Contains(s, "n")
	return batch, noFile, s == "-C"
}

var baseSecretRules = []secretRule{
	{re: lazyRe(`\b(?:sk|pk|rk)-[A-Za-z0-9_-]{16,}`)},
	{re: lazyRe(`\b(?:sk|pk|rk)_(?:live|test)_[A-Za-z0-9]{8,}`)},
	{re: lazyRe(`\bgh[pousr]_[A-Za-z0-9]{20,}`)},
	{re: lazyRe(`\bgithub_pat_[A-Za-z0-9_]{20,}`)},
	{re: lazyRe(`\bglpat-[A-Za-z0-9_-]{16,}`)},
	{re: lazyRe(`(?i)discord(?:app)?\.com/api(?:/v\d+)?/webhooks/(?P<v>\d+/[A-Za-z0-9_-]+)`)},
	{re: lazyRe(`(?i)hooks\.slack\.com/services/(?P<v>[A-Za-z0-9/_-]+)`)},
	{re: lazyRe(`\b(?:AKIA|ASIA|AIDA|AROA|AGPA|AIPA|ANPA|ANVA|ASCA)[0-9A-Z]{16}\b`)},
	{re: lazyRe(`\bAIza[0-9A-Za-z_-]{30,}`)},
	{re: lazyRe(`\beyJ[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]{4,}`)},
	{re: lazyRe(`(?i)\bbearer\s+(?P<v>[A-Za-z0-9._~+/=-]{8,})`)},
	{re: lazyRe(`(?i)\bbasic\s+(?P<v>[A-Za-z0-9+/]{16,}={0,2})`)},
	{re: lazyRe(`(?i)\bauthorization:\s*\w+\s+(?P<v>\S+)`)},
	{re: lazyRe(`\b[A-Fa-f0-9]{32,}\b`)},
	{re: lazyRe(`[A-Za-z][A-Za-z0-9+.-]*://(?P<v>[^/\s:@]*:[^/\s@]+)@`)},
	{re: lazyRe(`(?:^|\s)(?:-u|--user)\s+(?P<v>\S+:\S+)`)},
	{re: lazyRe(`(?i)(?:^|\s)--?[a-z-]*(?:pass(?:word|wd)?|secret|token|key)[a-z-]*(?:\s+|=)(?P<v>[^\s-]\S*)`)},
	{re: lazyRe(assignPrefix + `\\+"(?P<v>(?:[^\\"]|\\[^"])+)`)},
	{re: lazyRe(assignPrefix + `"(?P<v>(?:[^"\\]|\\.)+)`)},
	{re: lazyRe(assignPrefix + `\\*'(?P<v>(?:[^'\\]|\\.)+)`)},
	{re: lazyRe(assignPrefix + `(?P<v>[^\s"']\S*)`)},
	{re: lazyRe(dbPassPrefix + `(?P<v>[^\s"'|\-│┃║][^\s"']*)`)},
	{re: lazyRe(dbPassPrefix + `"(?P<v>(?:[^"\\]|\\.)+)`)},
	{re: lazyRe(dbPassPrefix + `'(?P<v>(?:[^'\\]|\\.)+)`)},
	{re: lazyRe(dbPassCmd + `-p(?P<v>-[^\s"']+)`)},
	{re: lazyRe(opensslPassPrefix + `pass:(?P<v>[^\s"']+)`)},
	{re: lazyRe(opensslPassPrefix + `["']pass:(?P<v>[^"']+)`)},
	{re: lazyRe(`(?i)\bhtpasswd(?:\.exe)?[ \t]+[^\n]*`), spans: htpasswdSpans},
	{re: lazyRe(`(?i)\bcode\s*[:=]?\s*(?P<v>[A-Z0-9]{4}-[A-Z0-9]{4})\b`)},
}

var opaqueRunRe = lazyRe(`[A-Za-z0-9_+/=.\\-]{16,}`)

var secretRules = append(append([]secretRule(nil), baseSecretRules...), secretRule{re: opaqueRunRe, spans: opaqueSpans})

var nameCardRe = lazyRe(`\b(?:\d[\s./\x{3002}\x{FF61}\x{30FB}\x{FF65}\x{30FC}\x{FF70}-]{0,3}){12,18}\d\b`)

var nameSeedRe = lazyRe(`\b(?:[A-Za-z2-7]{4}\s+){3,}[A-Za-z2-7]{4}\b`)

func holdsDigit(s string) bool { return hasDigits(s, 1) }

var nameSecretRules = append(append([]secretRule(nil), baseSecretRules...),
	secretRule{re: nameCardRe},
	secretRule{re: nameSeedRe, pred: holdsDigit},
	secretRule{re: opaqueRunRe, spans: nameOpaqueSpans})

const minOpaqueRun = 16

var readableExt = map[string]bool{
	"md": true, "go": true, "ts": true, "tsx": true, "js": true, "jsx": true, "mjs": true,
	"json": true, "yaml": true, "yml": true, "toml": true, "sql": true, "sh": true,
	"txt": true, "html": true, "css": true, "rs": true, "py": true, "zig": true,
	"c": true, "h": true, "lock": true, "log": true, "cfg": true, "conf": true,
	"ini": true, "mod": true, "sum": true, "png": true, "jpg": true, "jpeg": true,
	"svg": true, "pdf": true, "gz": true, "tgz": true, "zip": true, "so": true,
	"dylib": true, "dll": true, "exe": true, "bin": true,
}

var readableCaps = map[string]bool{
	"README": true, "TODO": true, "HTTP": true, "HTTPS": true, "JSON": true,
	"YAML": true, "LICENSE": true, "CLAUDE": true, "AGENTS": true, "MIGRATION": true,
	"CHANGELOG": true, "CONTRIBUTING": true, "SECURITY": true, "STRUCTURE": true,
	"HANDOFF": true, "STATE": true, "MEMORY": true, "NOTICE": true, "AUTHORS": true,
	"SKILL": true,
}

var vowelless = map[string]bool{
	"ssg": true, "mcp": true, "cmd": true, "srv": true, "cfg": true, "ctx": true,
	"msg": true, "pkg": true, "src": true, "std": true, "tmp": true, "url": true,
	"xml": true, "svg": true, "png": true, "jpg": true, "css": true, "dns": true,
	"tls": true, "ssh": true, "gpu": true, "cpu": true, "sql": true, "http": true,
	"html": true, "pnpm": true, "csrf": true, "grp": true, "db": true, "js": true,
	"ts": true,
}

var camelUnits = lazyRe(`[A-Z][a-z]+|[a-z]+|[A-Z][0-9]{1,2}|[0-9]+`)

var camelRe = lazyRe(`^(?:[a-z]{2,15}|[A-Z][a-z]{1,14}|[A-Z][0-9]{1,2})(?:[A-Z][a-z]{1,14}|[A-Z][0-9]{1,2})*[0-9]{0,2}$`)

var nameRe = lazyRe(`^-{0,2}[A-Za-z_][A-Za-z0-9_.-]{0,63}$`)

var envNameRe = lazyRe(`^[A-Z][A-Z0-9]*(?:_[A-Z0-9]+)+$`)

func isSepRune(r rune) bool {
	return r == '-' || r == '_' || r == '.' || r == '/' || r == '\\'
}

func isAllDigits(s string) bool {
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return s != ""
}

func isAlnum(s string) bool {
	for _, r := range s {
		if !(r >= '0' && r <= '9' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z') {
			return false
		}
	}
	return s != ""
}

func isYear(s string) bool {
	return len(s) == 4 && isAllDigits(s) && (strings.HasPrefix(s, "19") || strings.HasPrefix(s, "20"))
}

func numberOK(parts []string, i int) bool {
	p := parts[i]
	if numberBeforeWord(parts, i) {
		return true
	}
	if len(p) > 4 {
		return numberLongOK(p)
	}
	if i == len(parts)-1 || isYear(p) {
		return true
	}
	if numberAfterPrefix(parts, i) {
		return true
	}
	return numberNextToDigits(parts, i)
}

func numberBeforeWord(parts []string, i int) bool {
	p := parts[i]
	return i == 0 && len(p) <= 4 && i+1 < len(parts) && !isAllDigits(parts[i+1]) && isWordPart(parts[i+1])
}

func numberLongOK(p string) bool {
	return len(p) == 8 && (strings.HasPrefix(p, "19") || strings.HasPrefix(p, "20"))
}

func numberAfterPrefix(parts []string, i int) bool {
	p := parts[i]
	return i > 0 && len(p) <= 2 && len(parts[i-1]) <= 3 && !isAllDigits(parts[i-1]) && isAlnum(parts[i-1])
}

func numberNextToDigits(parts []string, i int) bool {
	return (i > 0 && isAllDigits(parts[i-1])) || (i+1 < len(parts) && isAllDigits(parts[i+1]))
}

func nameNumberOK(parts []string, i int) bool {
	if numberOK(parts, i) {
		return true
	}
	return i > 0 && i+1 < len(parts) && len(parts[i]) <= 4 &&
		nameWordPart(parts[i-1]) && nameWordPart(parts[i+1])
}

func nameWordPart(p string) bool { return readableCaps[p] || isWordPart(p) }

func isWordPart(p string) bool {
	if !camelRe().MatchString(p) {
		return false
	}
	for _, u := range camelUnits().FindAllString(p, -1) {
		if wordUnitBad(u) {
			return false
		}
	}
	return true
}

func wordUnitBad(u string) bool {
	if u[0] >= '0' && u[0] <= '9' {
		return false
	}
	if u[0] >= 'A' && u[0] <= 'Z' && len(u) > 1 && u[1] >= '0' && u[1] <= '9' {
		return false
	}
	lu := strings.ToLower(u)
	return !strings.ContainsAny(lu, "aeiouy") && !vowelless[lu]
}

func partsReadable(s string) bool { return partsReadableBy(s, numberOK) }

func partsReadableBy(s string, numOK func(parts []string, i int) bool) bool {
	if strings.ContainsAny(s, `/\`) {
		return segmentsReadable(s, numOK)
	}
	s = trimReadableExt(s)
	parts := strings.FieldsFunc(s, isSepRune)
	if codeShape(s, parts) {
		return false
	}
	same := map[int]int{}
	for i := range parts {
		if !partReadable(parts, i, same, numOK) {
			return false
		}
	}
	return true
}

func segmentsReadable(s string, numOK func(parts []string, i int) bool) bool {
	for _, seg := range strings.FieldsFunc(s, func(r rune) bool { return r == '/' || r == '\\' }) {
		if !partsReadableBy(seg, numOK) {
			return false
		}
	}
	return true
}

func trimReadableExt(s string) string {
	if i := strings.LastIndex(s, "."); i > 0 && readableExt[strings.ToLower(s[i+1:])] {
		return s[:i]
	}
	return s
}

func partReadable(parts []string, i int, same map[int]int, numOK func(parts []string, i int) bool) bool {
	p := parts[i]
	switch {
	case isAllDigits(p):
		return numOK(parts, i)
	case len(p) <= 3:
		return isAlnum(p)
	case readableCaps[p] || isWordPart(p):
		same[len(p)]++
		return len(p) < 3 || same[len(p)] < 4
	}
	return false
}

var (
	dateRe    = lazyRe(`^(?:\d{4}-\d{2}-\d{2}|\d{8})`)
	versionRe = lazyRe(`^v?\d+(?:\.\d+)+`)
)

func codeShape(s string, parts []string) bool {
	if dateRe().MatchString(s) || versionRe().MatchString(s) {
		return false
	}
	n := 0
	for _, p := range parts {
		if len(p) > 4 {
			continue
		}
		up, lo, dg := charClasses(p)
		if dg && (!(up || lo) || isAlnum(p)) {
			n++
		}
	}
	return n >= 4
}

func charClasses(p string) (up, lo, dg bool) {
	for _, r := range p {
		switch {
		case r >= '0' && r <= '9':
			dg = true
		case r >= 'a' && r <= 'z':
			lo = true
		case r >= 'A' && r <= 'Z':
			up = true
		}
	}
	return up, lo, dg
}

var (
	lowerWordsRe = lazyRe(`^[a-z]+(?:-[a-z]+)*$`)
	tldRe        = lazyRe(`^[a-z]{2,6}$`)
)

func hostReadable(s string) bool {
	labels := strings.Split(s, ".")
	if len(labels) < 2 || !tldRe().MatchString(labels[len(labels)-1]) {
		return false
	}
	for _, l := range labels {
		if l == "" || !(lowerWordsRe().MatchString(l) || (isAlnum(strings.ReplaceAll(l, "-", "")) && partsReadable(l))) {
			return false
		}
	}
	return true
}

func isPath(m string) bool {
	if strings.Contains(m, "+") || strings.HasSuffix(m, "=") {
		return false
	}
	for _, pre := range []string{"/", "./", "~/", "../"} {
		if strings.HasPrefix(m, pre) {
			return true
		}
	}
	if strings.Count(m, "/") >= 2 {
		lower := 0
		for _, r := range m {
			if r >= 'a' && r <= 'z' {
				lower++
			}
		}
		return float64(lower) >= 0.6*float64(len(m))
	}
	return false
}

func opaqueSegment(seg string) bool {
	return len(seg) >= minOpaqueRun && !hostReadable(seg) && !partsReadable(seg)
}

func looksSecret(m string) bool {
	return len(opaqueSpans(m)) > 0
}

func opaqueSpans(m string) [][2]int { return opaqueSpansFrom(m, minOpaqueRun) }

func opaqueSpansFrom(m string, floor int) [][2]int {
	if i, ok := opaqueAssignIndex(m); ok {
		return opaqueAssignSpans(m, i, floor)
	}
	if len(m) < floor {
		return nil
	}
	if !isPath(m) {
		if hostReadable(m) || partsReadable(m) {
			return nil
		}
		return [][2]int{{0, len(m)}}
	}
	return opaquePathSpans(m)
}

func opaqueAssignIndex(m string) (int, bool) {
	i := strings.Index(m, "=")
	ok := i > 0 && i < len(m)-1 && strings.Trim(m[i+1:], "=") != "" && nameRe().MatchString(m[:i])
	return i, ok
}

func opaqueAssignSpans(m string, i, floor int) [][2]int {
	var spans [][2]int
	if floor > 0 && len(m[:i]) >= floor && !envNameRe().MatchString(m[:i]) {
		spans = opaqueSpansFrom(m[:i], floor)
	}
	for _, sp := range opaqueSpansFrom(m[i+1:], 0) {
		spans = append(spans, [2]int{sp[0] + i + 1, sp[1] + i + 1})
	}
	return spans
}

func opaquePathSpans(m string) [][2]int {
	var out [][2]int
	start := 0
	for i := 0; i <= len(m); i++ {
		if i == len(m) || m[i] == '/' || m[i] == '\\' {
			if i > start && opaqueSegment(m[start:i]) {
				out = append(out, [2]int{start, i})
			}
			start = i + 1
		}
	}
	return out
}

func hasLower(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= 'a' && s[i] <= 'z' {
			return true
		}
	}
	return false
}

func upperWordsReadable(m string) bool {
	if !strings.ContainsAny(m, "-_") || hasLower(m) {
		return false
	}
	low := strings.ToLower(m)
	return partsReadableBy(low, nameNumberOK) && !wordNumberCode(low)
}

func wordNumberCode(s string) bool {
	for _, seg := range strings.FieldsFunc(s, func(r rune) bool { return r == '/' || r == '\\' }) {
		if segmentWordNumberCode(strings.FieldsFunc(trimReadableExt(seg), isSepRune)) {
			return true
		}
	}
	return false
}

func segmentWordNumberCode(parts []string) bool {
	numbers, between := 0, 0
	for i, p := range parts {
		if !isAllDigits(p) {
			continue
		}
		numbers++
		if !numberOK(parts, i) && nameNumberOK(parts, i) {
			between++
		}
	}
	return numbers >= 2 && between > 0
}

func nameOpaqueSpans(m string) [][2]int {
	if upperWordsReadable(m) {
		return nil
	}
	return opaqueSpans(m)
}

const redactedMark = "[redacted]"

func rowMasks(bus *EventBus, rows []string, rules []secretRule, glue func(i int) string) [][]bool {
	flat, starts, ends := flattenRows(rows, glue)
	mask := make([]bool, len(flat))
	for _, sp := range bus.matchSpans(flat) {
		markMask(mask, sp[0], sp[1])
	}
	for _, rule := range rules {
		markRule(mask, flat, rule)
	}
	out := make([][]bool, len(rows))
	for i := range rows {
		out[i] = mask[starts[i]:ends[i]]
	}
	return out
}

func flattenRows(rows []string, glue func(i int) string) (flat string, starts, ends []int) {
	var sb strings.Builder
	starts = make([]int, len(rows))
	ends = make([]int, len(rows))
	for i, r := range rows {
		if i > 0 {
			sb.WriteString(glue(i))
		}
		starts[i] = sb.Len()
		sb.WriteString(r)
		ends[i] = sb.Len()
	}
	return sb.String(), starts, ends
}

func markMask(mask []bool, a, b int) {
	for i := a; i < b && i < len(mask); i++ {
		mask[i] = true
	}
}

func markRule(mask []bool, flat string, rule secretRule) {
	vi := rule.re().SubexpIndex("v")
	for _, m := range rule.re().FindAllStringSubmatchIndex(flat, -1) {
		a, b := m[0], m[1]
		if vi >= 0 && m[2*vi] >= 0 {
			a, b = m[2*vi], m[2*vi+1]
		}
		if rule.pred != nil && !rule.pred(flat[a:b]) {
			continue
		}
		if rule.spans != nil {
			for _, sp := range rule.spans(flat[a:b]) {
				markMask(mask, a+sp[0], a+sp[1])
			}
			continue
		}
		markMask(mask, a, b)
	}
}

func maskSecrets(bus *EventBus, rows []string) []string {
	return maskRows(bus, rows, secretRules)
}

func maskName(bus *EventBus, rows []string) []string {
	return maskRows(bus, rows, nameSecretRules)
}

func maskRows(bus *EventBus, rows []string, rules []secretRule) []string {
	if len(rows) == 0 {
		return nil
	}
	width := widestRow(rows)
	nl := rowMasks(bus, rows, rules, func(int) string { return "\n" })
	glued := nl
	if len(rows) > 1 {
		glued = rowMasks(bus, rows, rules, func(i int) string {
			if prev := rows[i-1]; width >= 20 && utf8.RuneCountInString(prev) >= width-1 && !ruleRe().MatchString(prev) {
				return ""
			}
			return "\n"
		})
	}
	out := make([]string, len(rows))
	for i, r := range rows {
		out[i] = markRow(r, nl[i], glued[i])
	}
	return out
}

func widestRow(rows []string) int {
	width := 0
	for _, r := range rows {
		if n := utf8.RuneCountInString(r); n > width {
			width = n
		}
	}
	return width
}

func markRow(r string, nl, glued []bool) string {
	var rb strings.Builder
	in := false
	for j := 0; j < len(r); j++ {
		if nl[j] || glued[j] {
			if !in {
				rb.WriteString(redactedMark)
				in = true
			}
			continue
		}
		in = false
		rb.WriteByte(r[j])
	}
	return rb.String()
}

func redactNeedsInput(bus *EventBus, s string) string {
	return maskSecrets(bus, []string{s})[0]
}

func screenExcerpt(bus *EventBus, screen string) string {
	var keep []string
	for _, ln := range strings.Split(screen, "\n") {
		if strings.TrimSpace(ln) != "" {
			keep = append(keep, ln)
		}
	}
	if len(keep) > excerptLines {
		keep = keep[len(keep)-excerptLines:]
	}
	keep = maskSecrets(bus, keep)
	for i := range keep {
		keep[i] = clipExact(strings.TrimRight(keep[i], " \t"), excerptLineRunes)
	}
	return strings.ReplaceAll(strings.Join(keep, "\n"), "```", "'''")
}
