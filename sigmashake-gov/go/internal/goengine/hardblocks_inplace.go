package goengine

import "strings"

const inPlaceSafe = "|#,@!"

type shellWord struct {
	text string
	q    []byte
}

func decodeShellWord(raw string) shellWord {
	b := make([]byte, 0, len(raw))
	q := make([]byte, 0, len(raw))
	var st byte
	for i := 0; i < len(raw); {
		next, n := quoteStep(raw, i, st)
		if n == 0 {
			b = append(b, raw[i])
			q = append(q, st)
			i++
			continue
		}
		st = next
		i += n
	}
	return shellWord{text: string(b), q: q}
}

func quoteStep(raw string, i int, st byte) (byte, int) {
	ch := raw[i]
	switch {
	case st != 0:
		if ch == quoteEnd(st) {
			return 0, 1
		}
		return st, 0
	case ch == '\'' || ch == '"':
		return ch, 1
	case ch == '$' && i+1 < len(raw) && (raw[i+1] == '\'' || raw[i+1] == '"'):
		return ansiOrLocale(raw[i+1]), 2
	}
	return 0, 0
}

func ansiOrLocale(c byte) byte {
	if c == '\'' {
		return '$'
	}
	return '"'
}

func quoteEnd(st byte) byte {
	if st == '$' {
		return '\''
	}
	return st
}

func (sw shellWord) safeAt(j int) bool {
	return j < len(sw.text) && (sw.q[j] == '\'' || sw.q[j] == '"') &&
		strings.IndexByte(inPlaceSafe, sw.text[j]) >= 0
}

func (sw shellWord) mayExpand() bool {
	if len(sw.text) > 0 && sw.q[0] == 0 && strings.IndexByte("{*?[", sw.text[0]) >= 0 {
		return true
	}
	for i := 0; i < len(sw.text); i++ {
		if (sw.text[i] == '$' || sw.text[i] == '`') && (sw.q[i] == 0 || sw.q[i] == '"') {
			return true
		}
	}
	return false
}

func unsafeMatch(sw shellWord, text, n string, safe bool) bool {
	if n == "" {
		return false
	}
	if strings.Count(text, n) > strings.Count(sw.text, n) {
		return true
	}
	for off := 0; ; {
		i := strings.Index(sw.text[off:], n)
		if i < 0 {
			return false
		}
		if !safe || !sw.safeAt(off+i+len(n)) {
			return true
		}
		off += i + 1
	}
}

const perlSubstDelims = "|#,@!/:;%^~=+."

func perlPlainSubst(t string) bool {
	return plainSubst(t, "$@{", func(f byte) bool { return f >= 'a' && f <= 'z' && f != 'e' })
}

func sedPlainSubst(t string) bool {
	return plainSubst(t, "", func(f byte) bool {
		return strings.IndexByte("gpiImM0123456789", f) >= 0
	})
}

func plainSubst(t, code string, flagOK func(byte) bool) bool {
	if len(t) < 4 || t[0] != 's' || strings.IndexByte(perlSubstDelims, t[1]) < 0 {
		return false
	}
	parts := strings.Split(t[2:], t[1:2])
	if len(parts) != 3 || strings.ContainsAny(parts[0]+parts[1], code) || strings.Contains(t, "\n") {
		return false
	}
	for i := 0; i < len(parts[2]); i++ {
		if !flagOK(parts[2][i]) {
			return false
		}
	}
	return true
}

func plainQuotes(cmd string) bool {
	for i := 0; i+1 < len(cmd); i++ {
		if (cmd[i] == '\\' || cmd[i] == '`') && (cmd[i+1] == '\'' || cmd[i+1] == '"') {
			return false
		}
	}
	return true
}

func inPlaceCapable(h string) bool {
	return inSet(h, "sed", "gsed", "perl", "ruby")
}

func inPlaceFlag(h string, rest []swWord) bool {
	long := h == "sed" || h == "gsed"
	for _, w := range rest {
		if inPlaceOptWord(w.raw, long) {
			return true
		}
	}
	return false
}

func inPlaceOptWord(raw string, long bool) bool {
	sw := decodeShellWord(raw)
	if sw.mayExpand() {
		return true
	}
	t := strings.TrimLeft(sw.text, "/")
	if len(t) > 1 && t[0] == '-' && t[1] != '-' {
		return strings.IndexByte(t, 'i') > 0
	}
	name, _, _ := strings.Cut(t, "=")
	return long && len(name) > 2 && strings.HasPrefix(name, "--") && strings.HasPrefix("in-place", name[2:])
}

func (c *swCtx) inPlaceEdit(h string, rest []swWord) bool {
	return inPlaceCapable(h) && inPlaceFlag(h, rest) && c.inPlaceHit(h, rest, oneScript(h, rest))
}

func (c *swCtx) inPlaceWrites(h string, args []swWord, k int, underXargs bool) bool {
	if c.sedExec || !inPlaceCapable(h) {
		return false
	}
	if underXargs && c.lineHit() {
		return true
	}
	return inPlaceFlag(h, args[k+1:]) && c.inPlaceHit(h, args[:k], oneScript(h, args[k+1:]))
}

func hasXargs(ws []swWord) bool {
	for _, w := range ws {
		if progBase(w.text) == "xargs" {
			return true
		}
	}
	return false
}

type lineHitMemo struct {
	line string
	by   [cwdSubBase + cwdSubMax]uint8
}

func (c *swCtx) lineHit() bool {
	if len(c.madeLinks) > 0 || c.cwd < 0 || c.cwd >= len(c.lineMemo.by) {
		return c.lineHitScan()
	}
	m := &c.lineMemo
	if m.line != c.line {
		*m = lineHitMemo{line: c.line}
	}
	if v := m.by[c.cwd]; v != 0 {
		return v == 2
	}
	hit := c.lineHitScan()
	m.by[c.cwd] = 1
	if hit {
		m.by[c.cwd] = 2
	}
	return hit
}

func (c *swCtx) lineCmds() []swCmd {
	if c.toks == nil || c.toksFor != c.line {
		c.toks, c.toksFor = swTokenizeBounded(c.line), c.line
	}
	return c.toks
}

func (c *swCtx) textCmds(s string) []swCmd {
	if s == c.line {
		return c.lineCmds()
	}
	return swTokenizeBounded(s)
}

func (c *swCtx) lineHitScan() bool {
	if c.fileHit(c.line) {
		return true
	}
	for _, n := range c.cwdNames() {
		if strings.Contains(c.line, n) {
			return true
		}
	}
	for _, cmd := range c.lineCmds() {
		if c.anyHit(cmd.words) {
			return true
		}
	}
	return false
}

func (c *swCtx) inPlaceHit(h string, args []swWord, one bool) bool {
	for _, w := range args {
		if c.inPlaceWordHit(h, w, one) {
			return true
		}
	}
	return false
}

func oneScript(h string, rest []swWord) bool {
	n := 0
	for _, w := range rest {
		sw := decodeShellWord(w.raw)
		if sw.mayExpand() {
			return false
		}
		src, file := scriptOpt(h, strings.TrimLeft(sw.text, "/"))
		if file {
			return false
		}
		n += src
	}
	return n <= 1
}

func scriptOpt(h, t string) (src int, file bool) {
	switch {
	case len(t) < 2 || t[0] != '-':
		return 0, false
	case t[1] == '-':
		return scriptLong(h, t[2:])
	}
	return scriptShort(h, t[1:])
}

func scriptLong(h, t string) (src int, file bool) {
	name, _, _ := strings.Cut(t, "=")
	if h == "perl" || name == "" {
		return 0, false
	}
	if strings.HasPrefix("expression", name) {
		src = 1
	}
	return src, strings.HasPrefix("file", name)
}

func scriptShort(h, t string) (src int, file bool) {
	stop := "il"
	if h == "perl" {
		stop = "imxcdvf"
	}
	for i := 0; i < len(t); i++ {
		switch {
		case t[i] == 'e':
			return 1, false
		case t[i] == 'f' && h != "perl":
			return 0, true
		case strings.IndexByte(stop, t[i]) >= 0:
			return 0, false
		}
	}
	return 0, false
}

func (c *swCtx) inPlaceWordHit(h string, w swWord, one bool) bool {
	if c.hookCfg || c.exact {
		return c.hit(w.text)
	}
	if len(c.madeLinks) > 0 && c.throughMadeLink(w.text) {
		return true
	}
	sw := decodeShellWord(w.raw)
	return c.anyUnsafeMatch(sw, w.text, c.plainQuotes && one && inPlaceTextWord(h, sw.text))
}

func inPlaceTextWord(h, t string) bool {
	if h == "sed" || h == "gsed" {
		t = strings.TrimPrefix(strings.TrimPrefix(t, "--expression="), "-e")
		return sedPlainSubst(t)
	}
	return h == "perl" && perlPlainSubst(t)
}

func (c *swCtx) anyUnsafeMatch(sw shellWord, text string, safe bool) bool {
	for _, n := range c.needles {
		if unsafeMatch(sw, text, n, safe) {
			return true
		}
	}
	for _, n := range c.cwdNames() {
		if unsafeMatch(sw, text, n, safe) {
			return true
		}
	}
	return false
}

func (c *swCtx) cwdNames() []string {
	dir, ok := c.cwdDir()
	if !ok {
		return nil
	}
	var out []string
	for _, n := range c.names {
		if rest, in := strings.CutPrefix(n, dir); in && rest != "" {
			out = append(out, rest)
		}
	}
	return out
}
