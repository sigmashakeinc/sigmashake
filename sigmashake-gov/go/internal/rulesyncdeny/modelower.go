package rulesyncdeny

import (
	"strings"
	"sync"
)

const (
	modeEnd       = `([^A-Za-z0-9_./-]|$)`
	modeEndLoose  = ``
	modeProgLoose = rsProg
	modeProg      = `(^|[^A-Za-z0-9_-])` + rsProg
	modeAliasTail = rsSep + rsFlags + rsQw + `(off|soft|soft-mode|audit-mode|audit-only)`
	modeModeTail  = rsSep + rsFlags + rsQw + `mode` + rsQw + rsSep + rsFlags + rsQw +
		`([Oo][Ff][Ff]|[Ss][Oo][Ff][Tt]|[Aa][Uu][Dd][Ii][Tt])`
	levelTail = rsSep + rsFlags + rsQw + `level` + rsQw + rsSep + rsFlags + rsQw +
		`([Mm][Oo][Nn][Ii][Tt][Oo][Rr]|[Mm][Ii][Nn][Ii][Mm][Aa][Ll])`
	initHead        = rsSep + rsFlags + rsQw + `(init|setup)` + rsQw + rsSep + rsFlags
	initProfileTail = initHead + `--profile[ \t=]+` + rsQw + `observe`
	initHooksTail   = initHead + `--hooks[ \t=]+` + rsQw + `none`
	initNoTail      = initHead + `--(no-rules|no-self-protection|reset-db)`

	modeAliasFloor   = modeProg + modeAliasTail + modeEnd
	modeFloor        = modeProg + modeModeTail + modeEnd
	levelFloor       = modeProg + levelTail + modeEnd
	initProfileFloor = modeProg + initProfileTail + modeEnd
	initHooksFloor   = modeProg + initHooksTail + modeEnd
	initNoFloor      = modeProg + initNoTail + modeEnd
	auditFloor       = modeProg + rsSep + rsFlags + rsQw + `audit` + rsQw + rsSep + rsFlags + `--(for|reason)([^A-Za-z0-9_-]|$)`
	modeOkBanner     = excExemptProg + `banner[ \t]+(on|off|status)` + rsEnd
	modeAliasLoose   = modeProgLoose + modeAliasTail + modeEndLoose
	modeLoose        = modeProgLoose + modeModeTail + modeEndLoose
	levelLoose       = modeProgLoose + levelTail + modeEndLoose
	initProfileLoose = modeProgLoose + initProfileTail + modeEndLoose
	initHooksLoose   = modeProgLoose + initHooksTail + modeEndLoose
	initNoLoose      = modeProgLoose + initNoTail + modeEndLoose
	modeSedWord      = `(^|[^A-Za-z0-9_])([Mm][Ii][Nn][Ii])?[GgSs]?[Ss][Ee][Dd]([^A-Za-z0-9_]|$)`
)

const ModeLowerDenyMessage = "tamper protect: agents cannot lower the SSG eval mode, the guardrails level or the install posture " +
	"(ssg off, ssg soft, ssg audit-mode, ssg mode off|soft|audit, ssg audit --for, ssg level monitor|minimal, " +
	"ssg init|setup --profile observe, --hooks none, --no-rules, --no-self-protection, --reset-db). " +
	"A human must run this from a real terminal, or use the dashboard toggle. " +
	"Raising it (ssg on, ssg mode on, ssg level strict) is allowed. " +
	"If this line only mentions the words, split it into its own command."

var modeFloors = []string{
	modeAliasFloor, modeFloor, levelFloor, initProfileFloor, initHooksFloor, initNoFloor, auditFloor,
}

var modeLooseFloors = []string{
	modeAliasLoose, modeLoose, levelLoose, initProfileLoose, initHooksLoose, initNoLoose,
}

var modeClauses = func() []clause {
	var out []clause
	for i, floor := range modeFloors {
		for _, c := range familyClausesSkipping(floor, ruleSyncOkAudit, modeOkBanner) {
			c.group += i * 6
			out = append(out, c)
		}
	}
	for i, floor := range modeLooseFloors {
		base := (len(modeFloors) + i) * 6
		for _, c := range sedGated(familyClausesSkipping(floor, ruleSyncOkAudit, modeOkBanner, modeOkSedEcho)) {
			c.group += base
			out = append(out, c)
		}
	}
	return out
}()

var modeOkSedEcho = strings.TrimSuffix(ruleSyncOkSed, rsEnd) + `[ \t]*(&&|;)[ \t]*(echo|printf)[ \t]+` + rsPlain + `*` + rsEnd

func sedGated(cs []clause) []clause {
	out := make([]clause, 0, len(cs)+6)
	last := -1
	for _, c := range cs {
		if c.group != last {
			out = append(out, clause{group: c.group, pattern: modeSedWord})
			last = c.group
		}
		out = append(out, c)
	}
	return out
}

var modeLoad = sync.OnceValue(func() *compiled { return compileClauses(modeClauses) })

func ModeLoweringBlocks(cmd string) bool {
	if !hasLead(cmd) && !strings.ContainsAny(cmd, "'\"\\") {
		return false
	}
	if stripped, bodies, ok := stripTextHeredocs(cmd); ok && !keepsHeredocBodies(stripped, bodies) {
		cmd = stripped
	}
	if modeBlocksOne(cmd) {
		return true
	}
	return modeBlocksCopies(cmd)
}

func modeBlocksCopies(cmd string) bool {
	plain := stripWordQuotes(cmd)
	if plain != cmd && modeBlocksOne(plain) {
		return true
	}
	raw := stripWordQuotesRaw(cmd)
	return raw != cmd && raw != plain && modeBlocksOne(raw)
}

func modeBlocksOne(cmd string) bool {
	return hasLead(cmd) && blocksWith(modeLoad(), modeClauses, cmd)
}

func ModeConditions() []Condition {
	out := make([]Condition, 0, len(modeClauses))
	for _, c := range modeClauses {
		out = append(out, Condition{Group: c.group, Not: c.not, Pattern: decode(c.pattern)})
	}
	return out
}

type heredocOp struct {
	tag     string
	literal bool
	dash    bool
}

type shellCtx struct {
	depth int
	kind  byte
	subst bool
}

type heredocScan struct {
	stack []shellCtx
}

func newHeredocScan() *heredocScan {
	return &heredocScan{stack: []shellCtx{{}}}
}

type scanAction int

const (
	scanContinue scanAction = iota
	scanComment
	scanHeredoc
)

func (h *heredocScan) pop() {
	h.stack = h.stack[:len(h.stack)-1]
}

func (h *heredocScan) ops(line string) []heredocOp {
	var ops []heredocOp
	for i := 0; i < len(line); i++ {
		next, act := h.step(line, i)
		i = next
		switch act {
		case scanComment:
			return ops
		case scanHeredoc:
			op, end, ok := readHeredocOp(line, i)
			i = end
			if ok {
				ops = append(ops, op)
			}
		}
	}
	return ops
}

func (h *heredocScan) step(line string, i int) (int, scanAction) {
	top := &h.stack[len(h.stack)-1]
	switch top.kind {
	case '\'':
		if line[i] == '\'' {
			h.pop()
		}
		return i, scanContinue
	case '"':
		return h.inDoubleQuotes(line, i), scanContinue
	}
	return h.commandByte(line, i, top)
}

func (h *heredocScan) inDoubleQuotes(line string, i int) int {
	c := line[i]
	switch {
	case c == '\\':
		return i + 1
	case c == '"':
		h.pop()
	case c == '$' && i+1 < len(line) && line[i+1] == '(':
		h.stack = append(h.stack, shellCtx{subst: true})
		return i + 1
	}
	return i
}

func (h *heredocScan) commandByte(line string, i int, top *shellCtx) (int, scanAction) {
	switch c := line[i]; c {
	case '\\':
		return i + 1, scanContinue
	case '\'', '"':
		h.stack = append(h.stack, shellCtx{kind: c})
	case '(':
		top.depth++
	case ')':
		h.closeParen(top)
	case '#':
		if startsComment(line, i) {
			return i, scanComment
		}
	case '<':
		if startsHeredoc(line, i) {
			return i, scanHeredoc
		}
	}
	return i, scanContinue
}

func startsComment(line string, i int) bool {
	return i == 0 || strings.ContainsRune(" \t;|&()", rune(line[i-1]))
}

func startsHeredoc(line string, i int) bool {
	return i+1 < len(line) && line[i+1] == '<'
}

func (h *heredocScan) closeParen(top *shellCtx) {
	if top.depth > 0 {
		top.depth--
	} else if top.subst {
		h.pop()
	}
}

func readHeredocOp(line string, i int) (heredocOp, int, bool) {
	j := i + 2
	if j < len(line) && line[j] == '<' {
		return heredocOp{}, j, false
	}
	op := heredocOp{}
	if j < len(line) && line[j] == '-' {
		op.dash = true
		j++
	}
	for j < len(line) && (line[j] == ' ' || line[j] == '\t') {
		j++
	}
	if j >= len(line) {
		return op, i, false
	}
	tag, literal, last, ok := readHeredocTag(line, j)
	if !ok {
		return op, i, false
	}
	op.tag, op.literal = tag, literal
	return op, last, tag != ""
}

func readHeredocTag(line string, j int) (tag string, literal bool, last int, ok bool) {
	switch line[j] {
	case '\'', '"':
		k := strings.IndexByte(line[j+1:], line[j])
		if k < 0 {
			return "", false, 0, false
		}
		return line[j+1 : j+1+k], true, j + 1 + k, true
	case '\\':
		k := heredocTagEnd(line, j+1)
		return line[j+1 : k], true, k - 1, true
	}
	k := heredocTagEnd(line, j)
	return line[j:k], false, k - 1, true
}

func heredocTagEnd(line string, from int) int {
	k := from
	for k < len(line) && !strings.ContainsRune(" \t;|&<>()", rune(line[k])) {
		k++
	}
	return k
}

func stripTextHeredocs(cmd string) (string, []string, bool) {
	if !strings.Contains(cmd, "<<") {
		return cmd, nil, false
	}
	stripped, bodies := removeLiteralHeredocs(cmd)
	if len(bodies) == 0 || hasShellWordDequoted(stripped) {
		return cmd, nil, false
	}
	return stripped, bodies, true
}

func removeLiteralHeredocs(cmd string) (string, []string) {
	lines := strings.Split(cmd, "\n")
	out := make([]string, 0, len(lines))
	var bodies []string
	scan := newHeredocScan()
	for i := 0; i < len(lines); {
		line := lines[i]
		out = append(out, line)
		i++
		for _, op := range scan.ops(line) {
			end := heredocBodyEnd(lines, i, op)
			if op.literal {
				bodies = append(bodies, strings.Join(lines[i:end], "\n"))
			} else {
				out = append(out, lines[i:end]...)
			}
			i = end
		}
	}
	return strings.Join(out, "\n"), bodies
}

func heredocBodyEnd(lines []string, from int, op heredocOp) int {
	j := from
	for j < len(lines) {
		l := strings.TrimSuffix(lines[j], "\r")
		if op.dash {
			l = strings.TrimLeft(l, "\t")
		}
		if l == op.tag {
			break
		}
		j++
	}
	return min(j+1, len(lines))
}

var shellWords = []string{"bash", "sh", "zsh", "dash", "ksh", "ash", "fish", "csh", "tcsh", "pwsh", "powershell", "su", "eval", "source"}

func hasShellWord(s string) bool {
	for _, w := range shellWords {
		if hasWordOccurrence(s, w) {
			return true
		}
	}
	return false
}

func hasSedWordFold(s string) bool {
	s = strings.ToLower(s)
	for from := 0; ; {
		i := strings.Index(s[from:], "sed")
		if i < 0 {
			return false
		}
		i += from
		from = i + 1
		if i+3 < len(s) && isSedWordByte(s[i+3]) {
			continue
		}
		if sedLeftOK(s[:i]) {
			return true
		}
	}
}

var sedPrefixes = []string{"g", "s", "mini"}

func sedLeftOK(before string) bool {
	if before == "" || !isSedWordByte(before[len(before)-1]) {
		return true
	}
	for _, p := range sedPrefixes {
		if rest, ok := strings.CutSuffix(before, p); ok && (rest == "" || !isSedWordByte(rest[len(rest)-1])) {
			return true
		}
	}
	return false
}

func isSedWordByte(b byte) bool {
	return b == '_' || (b >= '0' && b <= '9') || (b >= 'a' && b <= 'z')
}

func isNameByte(b byte) bool {
	return b == '_' || b == '.' || (b >= '0' && b <= '9') || (b >= 'A' && b <= 'Z') || (b >= 'a' && b <= 'z')
}

func hasWordOccurrence(s, w string) bool {
	for from := 0; ; {
		i := strings.Index(s[from:], w)
		if i < 0 {
			return false
		}
		start := from + i
		from = start + 1
		if shellWordAt(s, w, start) {
			return true
		}
	}
}

func shellWordAt(s, w string, start int) bool {
	end := start + len(w)
	if start > 0 && isNameByte(s[start-1]) {
		return false
	}
	if end < len(s) && isNameByte(s[end]) {
		return false
	}
	return w != "eval" || !endsWithSsgWord(s[:start])
}

func endsWithSsgWord(before string) bool {
	before = strings.ToLower(strings.TrimRight(before, " \t"))
	return strings.HasSuffix(before, "ssg") || strings.HasSuffix(before, "hook")
}
