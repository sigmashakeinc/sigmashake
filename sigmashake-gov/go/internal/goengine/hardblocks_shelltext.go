package goengine

import "strings"

const swScriptDepth = 3

const swNestedTextMax = 64

func (c *swCtx) nestedStop(depth int) bool {
	if !c.nestedCap && depth > 0 {
		c.nested++
		c.nestedCap = c.nested > swNestedTextMax
	}
	return c.nestedCap
}

func (c *swCtx) stateLists() bool {
	return !c.hookCfg && !c.exact && !c.sedExec
}

func (lx *swLexer) openParen(i int) {
	var outer []swWord
	if i > 0 && strings.IndexByte("$<>", lx.s[i-1]) >= 0 {
		outer = lx.cur
	} else if lx.cdWordBefore() {
		lx.cur = append(lx.cur, swWord{text: "$", raw: "$"})
	}
	lx.opens = append(lx.opens, outer)
}

func (lx *swLexer) cdWordBefore() bool {
	for _, w := range lx.cur {
		if isCdVerb(w.text) {
			return true
		}
	}
	return false
}

func backticksToSubst(s string) string {
	out, _ := rewriteBackticks(s, false)
	return out
}

func backticksToSubstBlank(s string) (string, bool) {
	return rewriteBackticks(s, true)
}

func rewriteBackticks(s string, blank bool) (string, bool) {
	if strings.IndexByte(s, '`') < 0 {
		return s, false
	}
	r := backtickRewriter{blank: blank}
	for i := 0; i < len(s); i++ {
		r.feed(s[i])
	}
	if r.open {
		r.b.WriteByte(')')
	}
	return r.b.String(), r.saw
}

type backtickRewriter struct {
	b                         strings.Builder
	q                         byte
	open                      bool
	blank, lead, comment, saw bool
}

func (r *backtickRewriter) feed(c byte) {
	switch {
	case r.open && c == '`':
		r.open, r.comment = false, false
		r.b.WriteByte(')')
		r.reopenQuote()
	case r.open:
		r.b.WriteByte(r.body(c))
	case c == '`' && r.q != '\'':
		r.open, r.lead, r.comment = true, true, false
		r.reopenQuote()
		r.b.WriteString("$(")
	default:
		r.q = nextQuote(r.q, c)
		r.b.WriteByte(c)
	}
}

func (r *backtickRewriter) body(c byte) byte {
	if !r.blank {
		return c
	}
	switch {
	case r.comment && c == '\n':
		r.comment = false
	case r.comment && (c == '\'' || c == '"'):
		return ' '
	case !r.comment && c == '#' && r.lead:
		r.comment, r.saw = true, true
	}
	r.lead = commentLead(c)
	return c
}

func (r *backtickRewriter) reopenQuote() {
	if r.q == '"' {
		r.b.WriteByte('"')
	}
}

func (lx *swLexer) closeParen() {
	n := len(lx.opens)
	if n == 0 {
		return
	}
	outer := lx.opens[n-1]
	lx.opens = lx.opens[:n-1]
	if len(outer) > 0 {
		lx.cur, lx.merged = outer, len(outer)
	}
}

func (c *swCtx) scanScripts(args []swWord, idx, depth int, in string) bool {
	if depth < swScriptDepth {
		return c.scanScriptText(args, idx, depth, in)
	}
	return c.stateLists() && runsShell(args[idx:]) && c.lineHit()
}

func runsShell(args []swWord) bool {
	for _, w := range args {
		if b := progBase(w.text); isShellProg(b) || b == "eval" {
			return true
		}
	}
	return false
}

const swTextBudget = 8

func (c *swCtx) overBudget(rest []swWord, depth int) bool {
	if c.stateLists() && c.lineHit() {
		return true
	}
	return c.scan(joinText(rest), depth+1)
}

func (c *swCtx) scanShellAlone(rest []swWord, depth int) bool {
	if c.texts >= swTextBudget {
		return c.stateLists() && c.lineHit()
	}
	return c.scanShellText(rest, depth)
}

type codeMemo struct {
	j        int
	flagFrom int
	flagAt   int
	xargsAt  int
	execs    int
	mk       makeEvalMemo
	left     [4]uint8
	xargs    bool
	flagOK   bool
	xargsOK  bool
}

func (m *codeMemo) codeFlagFrom(args []swWord, from int) int {
	if m.flagOK && from >= m.flagFrom && (m.flagAt < 0 || from <= m.flagAt) {
		return m.flagAt
	}
	m.flagOK, m.flagFrom, m.flagAt = true, from, -1
	for j := from; j < len(args); j++ {
		if isCodeFlag(args[j].text) {
			m.flagAt = j
			break
		}
	}
	return m.flagAt
}

func (m *codeMemo) xargsBefore(args []swWord, k int) bool {
	if !m.xargsOK {
		m.xargsOK, m.xargsAt = true, len(args)
		for i, w := range args {
			if progBase(w.text) == "xargs" {
				m.xargsAt = i
				break
			}
		}
	}
	return m.xargsAt < k
}

func (m *codeMemo) known(j int, xargs bool, c *swCtx) (int, bool) {
	if m.j != j || m.xargs != xargs || len(c.madeLinks) > 0 || c.cwd < 0 || c.cwd >= len(m.left) || m.left[c.cwd] == 0 {
		return 0, false
	}
	return int(m.left[c.cwd]) - 1, true
}

func (m *codeMemo) keep(j int, xargs bool, entry int, c *swCtx) {
	if len(c.madeLinks) > 0 || entry < 0 || entry >= len(m.left) || c.cwd < 0 || c.cwd >= len(m.left) {
		return
	}
	if m.j != j || m.xargs != xargs {
		*m = codeMemo{j: j, xargs: xargs, flagOK: m.flagOK, flagFrom: m.flagFrom, flagAt: m.flagAt, xargsOK: m.xargsOK, xargsAt: m.xargsAt, execs: m.execs, mk: m.mk}
	}
	m.left[entry] = uint8(c.cwd) + 1
}

func (c *swCtx) scanShellText(rest []swWord, depth int) bool {
	if c.nestedStop(depth) {
		return c.cappedHit(rest)
	}
	if c.texts++; c.texts > swTextBudget {
		return c.overBudget(rest, depth)
	}
	cwd := c.cwd
	if c.scanShellTextAdded(rest, depth) {
		return true
	}
	c.cwd = cwd
	return c.scan(joinText(rest), depth+1)
}

func (c *swCtx) scanShellTextAdded(rest []swWord, depth int) bool {
	state := c.stateLists()
	if state && ansiEscapeText(rest) && c.ansiTextHit() {
		return true
	}
	text, ok := decodedLine(rest)
	if ok && (c.plainQuotes || !state) {
		return text != joinText(rest) && c.scan(text, depth+1)
	}
	return state && c.lineHit()
}

func ansiEscapeText(rest []swWord) bool {
	for _, w := range rest {
		i := strings.Index(w.raw, "$'")
		for ; i >= 0 && i+1 < len(w.raw); i++ {
			if w.raw[i] == '/' && strings.IndexByte(ansiEscapeStarts, w.raw[i+1]) >= 0 {
				return true
			}
		}
	}
	return false
}

const ansiEscapeStarts = "abcefnrtvxu01234567"

func (c *swCtx) ansiTextHit() bool {
	if c.lineHit() {
		return true
	}
	line, hit := c.line, false
	for _, wide := range []bool{false, true} {
		c.line = numericEscapes(line, wide)
		hit = hit || c.lineHit()
	}
	c.line = line
	return hit
}

func numericEscapes(s string, wide bool) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] != '/' || i+1 >= len(s) || strings.IndexByte("xu01234567", s[i+1]) < 0 {
			b.WriteByte(s[i])
			continue
		}
		t := s
		if wide && s[i+1] == 'u' {
			t = s[:i+1] + "U" + s[i+2:]
		}
		i, _ = ansiCDecodeEscape(&b, t, i+1)
	}
	return b.String()
}

func (c *swCtx) xargsLineWrites(h string) bool {
	return c.stateLists() && stdinWriter(h) && c.lineHit()
}

func stdinWriter(h string) bool {
	return isMoveVerb(h) || isCopyVerb(h) || isPlainWriter(h) || isInterpreter(h) ||
		hasOutputFlags(h) || inSet(h, "dd", "mklink", "xattr", "tar", "codesign", "certutil", "git", "find")
}

func decodedLine(ws []swWord) (string, bool) {
	parts := make([]string, len(ws))
	for i, w := range ws {
		parts[i] = decodeShellWord(w.raw).text
	}
	t := strings.Join(parts, " ")
	return t, quotesClosed(t)
}

func quotesClosed(s string) bool {
	var st byte
	for i := 0; i < len(s); {
		next, n := quoteStep(s, i, st)
		st = next
		i += max(n, 1)
	}
	return st == 0
}
