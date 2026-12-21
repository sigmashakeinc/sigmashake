package goengine

import (
	"os"
	"path"
	"runtime"
	"slices"
	"strconv"
	"strings"
)

type shWord struct {
	text   string
	op     string
	rop    string
	brk    bool
	dollar bool
	subst  bool
	glob   bool
	split  bool
	bslash bool
	fd     bool
}

func isShellBreak(c byte) bool {
	switch c {
	case ';', '|', '&', '(', ')', '\n':
		return true
	}
	return false
}

func shellSplit(s string, escapes bool) []shWord {
	p := shellSplitState{s: s, escapes: escapes, lastEnd: -1}
	for i := 0; i < len(s); {
		i = p.step(i)
	}
	p.flushOp()
	return p.out
}

type shellSplitState struct {
	s       string
	out     []shWord
	ropBuf  shellSmallBuf
	opBuf   shellSmallBuf
	lastEnd int
	escapes bool
	opOpen  bool
}

type shellSmallBuf struct {
	more    []byte
	n       int
	arr     [16]byte
	spilled bool
}

func (b *shellSmallBuf) add(c byte) {
	switch {
	case b.spilled:
		b.more = append(b.more, c)
	case b.n < len(b.arr):
		b.arr[b.n] = c
		b.n++
	default:
		b.more = append(append(b.more[:0], b.arr[:b.n]...), c)
		b.spilled = true
	}
}

func (b *shellSmallBuf) reset() {
	b.n = 0
	b.spilled = false
}

func (b *shellSmallBuf) bytes() []byte {
	if b.spilled {
		return b.more
	}
	return b.arr[:b.n]
}

const shellSplitFirstCap = 16

func (p *shellSplitState) push(w shWord) {
	if len(p.out) == cap(p.out) {
		grown := make([]shWord, len(p.out), max(shellSplitFirstCap, 2*cap(p.out)))
		copy(grown, p.out)
		p.out = grown
	}
	p.out = append(p.out, w)
}

func shellRopString(b []byte) string {
	switch string(b) {
	case "":
		return ""
	case ">":
		return ">"
	case "<":
		return "<"
	case ">>":
		return ">>"
	case "<<":
		return "<<"
	case "<<<":
		return "<<<"
	case ">|":
		return ">|"
	case "<>":
		return "<>"
	}
	return string(b)
}

func shellOpString(b []byte) string {
	switch len(b) {
	case 1:
		return shellOpString1(b)
	case 2:
		return shellOpString2(b)
	}
	return string(b)
}

func shellOpString1(b []byte) string {
	switch b[0] {
	case ';':
		return ";"
	case '|':
		return "|"
	case '&':
		return "&"
	case '\n':
		return "\n"
	case '(':
		return "("
	case ')':
		return ")"
	}
	return string(b)
}

func shellOpString2(b []byte) string {
	switch string(b) {
	case "&&":
		return "&&"
	case "||":
		return "||"
	case ";;":
		return ";;"
	case "|&":
		return "|&"
	}
	return string(b)
}

func (p *shellSplitState) flushOp() {
	if !p.opOpen {
		return
	}
	p.out[len(p.out)-1].op = shellOpString(p.opBuf.bytes())
	p.opOpen = false
}

func (p *shellSplitState) step(i int) int {
	c := p.s[i]
	if c == '<' || c == '>' {
		p.markFd(i)
		p.ropBuf.add(c)
		return i + 1
	}
	if shellSplitStepBlank(c) {
		return i + 1
	}
	if next, ok := p.amp(i, c); ok {
		return next
	}
	if next, ok := p.pipeBreak(i, c); ok {
		return next
	}
	return p.word(i)
}

func shellSplitStepBlank(c byte) bool {
	return c == ' ' || c == '\t' || c == '\r'
}

func (p *shellSplitState) markFd(i int) {
	if n := len(p.out); n > 0 && !p.out[n-1].brk && p.lastEnd == i && allDigits(p.out[n-1].text) {
		p.out[n-1].fd = true
	}
}

func (p *shellSplitState) amp(i int, c byte) (next int, ok bool) {
	if c != '&' {
		return i, false
	}
	s := p.s
	switch {
	case i > 0 && (s[i-1] == '>' || s[i-1] == '<'):
		next = shellSplitStepDescriptor(s, i+1)
		if next > i+1 {
			p.ropBuf.reset()
		}
		return next, true
	case i+1 < len(s) && s[i+1] == '>':
		return i + 1, true
	}
	return i, false
}

func shellSplitStepDescriptor(s string, i int) int {
	for i < len(s) && (s[i] == '-' || (s[i] >= '0' && s[i] <= '9')) {
		i++
	}
	return i
}

func (p *shellSplitState) pipeBreak(i int, c byte) (next int, ok bool) {
	if c == '|' && i > 0 && p.s[i-1] == '>' {
		p.ropBuf.add('|')
		return i + 1, true
	}
	if !isShellBreak(c) {
		return i, false
	}
	if n := len(p.out); n > 0 && p.out[n-1].brk {
		p.opBuf.add(c)
	} else {
		p.push(shWord{brk: true})
		p.opBuf.reset()
		p.opBuf.add(c)
		p.opOpen = true
	}
	p.ropBuf.reset()
	return i + 1, true
}

func (p *shellSplitState) word(i int) int {
	end, f := shellWordEnd(p.s, i, p.escapes)
	p.flushOp()
	p.push(shWord{text: p.s[i:end], dollar: f.dollar, subst: f.subst, glob: f.glob, split: f.split, bslash: f.bslash, rop: shellRopString(p.ropBuf.bytes())})
	p.ropBuf.reset()
	p.lastEnd = end
	return end
}

func commentLead(c byte) bool {
	switch c {
	case ' ', '\t', '\n', ';', '&', '|':
		return true
	}
	return false
}

func commentFreeText(s string) (string, bool) {
	if strings.IndexByte(s, '#') < 0 {
		return "", false
	}
	var g commentGate
	var b strings.Builder
	last, cut := 0, false
	for g.pos < len(s) {
		if start, end, ok := g.step(s); ok {
			b.WriteString(s[last:start])
			if lineStart(s, start) {
				b.WriteByte(':')
			}
			last, cut = end, true
		}
	}
	if !cut {
		return "", false
	}
	b.WriteString(s[last:])
	return b.String(), true
}

func lineStart(s string, i int) bool {
	k := i - 1
	for k >= 0 && (s[k] == ' ' || s[k] == '\t') {
		k--
	}
	return k < 0 || (s[k] == '\n' && (k == 0 || s[k-1] != '\\'))
}

type commentGate struct {
	pos                  int
	esc                  int
	brace, bracket, test int
	parens               []gateParen
	blocks, substs       int
	spos, sesc           int
	q                    byte
	tick                 bool
	lost                 bool
	sq                   byte
}

type gateParen struct {
	open int
	kind byte
	dq   bool
}

func (g *commentGate) step(s string) (start, end int, ok bool) {
	i := g.pos
	c := s[i]
	g.pos++
	switch {
	case g.tick:
		g.stepTick(s, c)
	case g.q == '"':
		g.stepDouble(s, c, i)
	case g.q != 0:
		g.stepSingle(s, c)
	case c == '#' && g.sure(s, i) && g.splitPlain(s, i):
		end = len(s)
		if k := strings.IndexByte(s[i:], '\n'); k >= 0 {
			end = i + k
		}
		g.pos, g.spos = end, end
		return i, end, true
	default:
		g.stepPlain(s, c, i)
	}
	return 0, 0, false
}

func (g *commentGate) peek(s string) byte {
	if g.pos < len(s) {
		return s[g.pos]
	}
	return 0
}

func (g *commentGate) skip(s string) {
	if g.pos < len(s) {
		g.pos++
		g.esc = g.pos
	}
}

func (g *commentGate) stepTick(s string, c byte) {
	switch c {
	case '\\':
		g.skip(s)
	case '`':
		g.tick = false
	}
}

func (g *commentGate) stepSingle(s string, c byte) {
	switch {
	case c == '\'':
		g.q = 0
	case c == '\\' && g.q == 'a':
		g.skip(s)
	}
}

func (g *commentGate) stepDouble(s string, c byte, i int) {
	switch c {
	case '"':
		g.q = 0
	case '\\':
		g.skip(s)
	case '`':
		g.tick = true
	case '$':
		switch g.peek(s) {
		case '{':
			g.pos++
			g.brace++
		case '(':
			g.pos++
			g.q = 0
			kind := byte('s')
			if g.peek(s) == '(' {
				g.pos++
				kind = 'd'
			}
			g.push(gateParen{open: i + 1, kind: kind, dq: true})
		}
	case '}':
		if g.brace > 0 {
			g.brace--
		}
	}
}

func (g *commentGate) stepPlain(s string, c byte, i int) {
	switch c {
	case '\\':
		g.skip(s)
	case '\'':
		g.q = '\''
	case '"':
		g.q = '"'
	case '`':
		g.tick = true
	case '$':
		g.stepDollar(s)
	case '(':
		g.stepOpen(s, i)
	case ')':
		g.stepClose(s)
	case '[', ']':
		g.stepBracket(s, c)
	case '{':
		if g.brace > 0 {
			g.brace++
		}
	case '}':
		if g.brace > 0 {
			g.brace--
		}
	case 'c':
		if len(g.parens) > 0 && caseWordAt(s, i) {
			g.lost = true
		}
	}
}

func caseWordAt(s string, i int) bool {
	return strings.HasPrefix(s[i:], "case") && (i == 0 || !isSegmentByte(s[i-1])) && (i+4 == len(s) || !isSegmentByte(s[i+4]))
}

func (g *commentGate) stepDollar(s string) {
	switch g.peek(s) {
	case '\'':
		g.pos++
		g.q = 'a'
	case '{':
		g.pos++
		g.brace++
	case '[':
		g.pos++
		g.bracket++
	}
}

func (g *commentGate) stepOpen(s string, i int) {
	kind := byte('o')
	switch {
	case g.peek(s) == '(':
		g.pos++
		kind = 'd'
	case i > 0 && strings.IndexByte("$<>", s[i-1]) >= 0:
		kind = 's'
	case subshellStart(s, i):
		kind = 'c'
	}
	g.push(gateParen{open: i, kind: kind})
}

func (g *commentGate) push(p gateParen) {
	g.parens = append(g.parens, p)
	g.count(p, 1)
}

func (g *commentGate) count(p gateParen, d int) {
	switch {
	case p.kind == 'o' || p.kind == 'd' || p.dq:
		g.blocks += d
	case p.kind == 's':
		g.substs += d
	}
}

func subshellStart(s string, i int) bool {
	k := i - 1
	for k >= 0 && (s[k] == ' ' || s[k] == '\t') {
		k--
	}
	if k < 0 {
		return true
	}
	switch s[k] {
	case '\n', '(', '|':
		return true
	case ';', '&':
		return k == 0 || s[k-1] != ';'
	}
	return false
}

func (g *commentGate) stepClose(s string) {
	n := len(g.parens)
	if n == 0 {
		return
	}
	top := g.parens[n-1]
	if top.kind == 'd' {
		if g.peek(s) != ')' {
			g.lost = true
			return
		}
		g.pos++
	}
	g.parens = g.parens[:n-1]
	g.count(top, -1)
	if top.dq {
		g.q = '"'
	}
}

func (g *commentGate) stepBracket(s string, c byte) {
	double := g.peek(s) == c
	switch {
	case c == '[' && double:
		g.pos++
		g.test++
	case c == ']' && double && g.test > 0:
		g.pos++
		g.test--
	case c == ']' && g.bracket > 0:
		g.bracket--
	}
}

func (g *commentGate) sure(s string, i int) bool {
	if g.lost || g.brace+g.bracket+g.test > 0 || (i > 0 && g.esc == i) {
		return false
	}
	if g.blocks > 0 {
		return false
	}
	subst := g.substs > 0
	if i == 0 {
		return true
	}
	if commentLead(s[i-1]) {
		return !subst || s[i-1] == ' ' || s[i-1] == '\t' || s[i-1] == '\n'
	}
	n := len(g.parens)
	if n == 0 || g.parens[n-1].open != i-1 {
		return false
	}
	top := g.parens[n-1].kind
	return top == 's' || (top == 'c' && !subst)
}

func (g *commentGate) splitPlain(s string, i int) bool {
	for ; g.spos < i; g.spos++ {
		c := s[g.spos]
		switch {
		case g.sq == '\'':
			if c == '\'' {
				g.sq = 0
			}
		case c == '\\':
			if g.spos+1 < len(s) {
				g.spos++
				g.sesc = g.spos + 1
			}
		case g.sq == '"':
			if c == '"' {
				g.sq = 0
			}
		case c == '\'' || c == '"':
			g.sq = c
		}
	}
	return g.sq == 0 && (i == 0 || g.sesc != i)
}

func allDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

type wordFlags struct {
	dollar, subst, glob, split, bslash bool
}

func shellWordEnd(s string, i int, escapes bool) (end int, f wordFlags) {
	var q byte
	for ; i < len(s); i++ {
		c := s[i]
		switch q {
		case '\'':
			if c == '\'' {
				q = 0
			}
		case '"':
			i, q = f.doubleQuoted(s, i, escapes)
		default:
			if isShellWordEnd(c) {
				return i, f
			}
			i, q = f.unquoted(s, i, escapes)
		}
	}
	return len(s), f
}

func isShellWordEnd(c byte) bool {
	switch c {
	case ' ', '\t', '\r', '\n', ';', '|', '&', '<', '>', '(', ')':
		return true
	}
	return false
}

func (f *wordFlags) doubleQuoted(s string, i int, escapes bool) (int, byte) {
	c := s[i]
	switch {
	case escapes && c == '\\' && i+1 < len(s):
		return i + 1, '"'
	case c == '"':
		return i, 0
	case c == '`':
		f.dollar, f.subst = true, true
	case c == '$':
		f.doubleDollar(s, i)
	}
	return i, '"'
}

func (f *wordFlags) doubleDollar(s string, i int) {
	if dollarIsText(s, i) {
		return
	}
	f.dollar = true
	if i+1 < len(s) && s[i+1] == '(' {
		f.subst = true
	}
}

func dollarIsText(s string, i int) bool {
	return i+1 < len(s) && (s[i+1] == '|' || s[i+1] == '"')
}

func (f *wordFlags) unquoted(s string, i int, escapes bool) (int, byte) {
	switch c := s[i]; c {
	case '\'', '"':
		return i, c
	case '\\':
		f.bslash = true
		if escapes && i+1 < len(s) {
			return i + 1, 0
		}
	case '`':
		f.dollar, f.subst, f.split = true, true, true
	case '$':
		f.dollar, f.split = true, true
	case '{', '*', '?', '[':
		f.glob = true
	}
	return i, 0
}

func equalShellSplit(a, b []shWord) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i].brk != b[i].brk || a[i].text != b[i].text {
			return false
		}
	}
	return true
}

func dequoteShellWord(w string) string {
	if !strings.ContainsAny(w, `'"\`) {
		return w
	}
	d := shellDequote{w: w}
	for i := 0; i < len(w); i++ {
		i = d.step(i)
	}
	return string(d.b)
}

type shellDequote struct {
	w string
	b []byte
	q byte
}

func (d *shellDequote) step(i int) int {
	c := d.w[i]
	switch {
	case d.q == '\'':
		if c == '\'' {
			d.q = 0
		} else {
			d.b = append(d.b, c)
		}
	case d.q == '"':
		return d.stepDouble(i)
	case c == '\'' || c == '"':
		d.q = c
	case c == '\\' && i+1 < len(d.w):
		i++
		d.b = append(d.b, d.w[i])
	default:
		d.b = append(d.b, c)
	}
	return i
}

func (d *shellDequote) stepDouble(i int) int {
	c := d.w[i]
	switch {
	case c == '"':
		d.q = 0
	case dequoteEscapes(d.w, i):
		i++
		d.b = append(d.b, d.w[i])
	default:
		d.b = append(d.b, c)
	}
	return i
}

func dequoteEscapes(w string, i int) bool {
	return w[i] == '\\' && i+1 < len(w) && strings.IndexByte("\"\\$`", w[i+1]) >= 0
}

type optKind int

const (
	optUnknown optKind = iota
	optFlag
	optValue
	optValueKeep
	optPattern
	optPatternFile
	optNoPattern
)

func rgShort(c byte) optKind {
	switch c {
	case 'A', 'B', 'C', 'E', 'M', 'T', 'd', 'g', 'j', 'm', 'r', 't':
		return optValue
	case 'e':
		return optPattern
	case 'f':
		return optPatternFile
	case 'h', 'V':
		return optNoPattern
	case 'F', 'H', 'I', 'L', 'N', 'P', 'S', 'U', 'a', 'b', 'c', 'i', 'l', 'n', 'o', 'p', 'q', 's', 'u', 'v', 'w', 'x', 'z', '0', '.':
		return optFlag
	}
	return optUnknown
}

func rgLong(name string) optKind {
	if strings.HasPrefix(name, "no-") {
		return optFlag
	}
	switch name {
	case "after-context", "before-context", "context", "max-count", "max-depth",
		"maxdepth", "max-filesize", "max-columns", "threads", "glob", "iglob",
		"type", "type-not", "type-add", "type-clear", "encoding", "replace",
		"sort", "sortr", "color", "colors", "engine", "path-separator",
		"context-separator", "field-context-separator", "field-match-separator",
		"dfa-size-limit", "regex-size-limit", "hyperlink-format":
		return optValue
	case "ignore-file", "pre", "pre-glob", "hostname-bin":
		return optValueKeep
	case "regexp":
		return optPattern
	case "file":
		return optPatternFile
	case "files", "type-list", "help", "version":
		return optNoPattern
	case "hidden", "unrestricted", "follow", "files-with-matches", "files-without-match",
		"count", "count-matches", "line-number", "heading", "with-filename",
		"column", "fixed-strings", "ignore-case", "case-sensitive", "smart-case",
		"word-regexp", "line-regexp", "invert-match", "only-matching", "quiet",
		"json", "vimgrep", "pretty", "trim", "stats", "text", "binary", "null",
		"null-data", "multiline", "multiline-dotall", "pcre2", "crlf", "unicode",
		"sort-files", "byte-offset", "passthru", "passthrough", "include-zero",
		"require-git", "search-zip", "auto-hybrid-regex", "block-buffered",
		"line-buffered", "mmap", "one-file-system", "debug", "trace",
		"glob-case-insensitive", "max-columns-preview",
		"messages", "ignore-messages", "ignore-vcs", "ignore", "ignore-dot",
		"ignore-global", "ignore-parent", "ignore-exclude", "ignore-files":
		return optFlag
	}
	return optUnknown
}

func grepShort(c byte) optKind {
	switch c {
	case 'A', 'B', 'm':
		return optValue
	case 'd', 'D':
		return optValueKeep
	case 'e':
		return optPattern
	case 'f':
		return optPatternFile
	case 'V':
		return optNoPattern
	case 'E', 'F', 'G', 'P', 'i', 'y', 'v', 'w', 'x', 'c', 'l', 'L', 'o', 'q', 's',
		'b', 'H', 'h', 'n', 'T', 'Z', 'z', 'a', 'I', 'U', 'r', 'R', 'u':
		return optFlag
	}
	return optUnknown
}

func grepLong(name string) optKind {
	if strings.HasPrefix(name, "no-") {
		return optFlag
	}
	switch name {
	case "after-context", "before-context", "max-count", "include", "exclude",
		"exclude-dir", "binary-files", "label", "group-separator":
		return optValue
	case "exclude-from", "devices", "directories":
		return optValueKeep
	case "regexp":
		return optPattern
	case "file":
		return optPatternFile
	case "help", "version":
		return optNoPattern
	case "recursive", "dereference-recursive", "ignore-case", "invert-match",
		"word-regexp", "line-regexp", "count", "files-with-matches",
		"files-without-match", "only-matching", "quiet", "silent",
		"byte-offset", "with-filename", "line-number", "initial-tab", "null",
		"null-data", "text", "binary", "unix-byte-offsets", "perl-regexp",
		"extended-regexp", "fixed-strings", "basic-regexp", "line-buffered",
		"color", "colour":
		return optFlag
	}
	return optUnknown
}

func literalWord(w shWord) bool {
	return !w.brk && !w.dollar && !w.subst && !w.glob && !w.split && !w.bslash
}

func escapedSpecial(w shWord) bool {
	return w.bslash && !w.brk && len(w.text) == 2 && w.text[0] == '\\' && strings.IndexByte("();|&<>{}!", w.text[1]) >= 0
}

func rawAssignment(w string) bool {
	r := rawAssignScan{w: w}
	for i := 0; i < len(w); i++ {
		next, done, result := r.step(i)
		if done {
			return result
		}
		i = next
	}
	return false
}

type rawAssignScan struct {
	w string
	q byte
	n int
}

func (r *rawAssignScan) step(i int) (next int, done, result bool) {
	c := r.w[i]
	switch {
	case r.q != 0:
		done, result = r.stepQuoted(c)
		return i, done, result
	case isShellQuoteByte(c):
		r.q = c
	case c == '\\':
		return r.stepBackslash(i)
	case rawAssignOpAt(r.w, i):
		return i, true, r.n > 0
	case isAssignNameByte(c):
		r.n++
	default:
		return i, true, false
	}
	return i, false, false
}

func (r *rawAssignScan) stepBackslash(i int) (next int, done, result bool) {
	if i+1 >= len(r.w) || !isIdentChar(r.w[i+1]) {
		return i, true, false
	}
	r.n++
	return i + 1, false, false
}

func rawAssignOpAt(w string, i int) bool {
	return w[i] == '=' || (w[i] == '+' && i+1 < len(w) && w[i+1] == '=')
}

func (r *rawAssignScan) stepQuoted(c byte) (done, result bool) {
	if c == r.q {
		r.q = 0
		return false, false
	}
	if !isIdentChar(c) {
		return true, false
	}
	r.n++
	return false, false
}

func isAssignNameByte(c byte) bool {
	return isIdentChar(c) || strings.IndexByte("${}`[]", c) >= 0
}

func isPlainCd(words []shWord) bool {
	if len(words) != 2 || words[0].text != "cd" || !literalWord(words[0]) || !literalWord(words[1]) {
		return false
	}
	return !strings.HasPrefix(words[1].text, "-")
}

var probeCommands = []string{"wc", "head", "tail", "ls"}

func isProbeCommand(words []shWord) bool {
	if len(words) == 0 || !slices.Contains(probeCommands, words[0].text) {
		return false
	}
	for _, w := range words {
		if !literalWord(w) {
			return false
		}
	}
	return true
}

func cutCommands(parsed []shWord) (cmds [][]shWord, ops []string, ok bool) {
	if len(parsed) == 0 {
		return nil, nil, false
	}
	breaks := 0
	for i := range parsed {
		if parsed[i].brk {
			breaks++
		}
	}
	cmds = make([][]shWord, 0, breaks+1)
	if breaks > 0 {
		ops = make([]string, 0, breaks)
	}
	start := 0
	for i := 0; i <= len(parsed); i++ {
		if i < len(parsed) && !parsed[i].brk {
			continue
		}
		if i == start {
			return nil, nil, false
		}
		cmds = append(cmds, parsed[start:i])
		if i < len(parsed) {
			ops = append(ops, parsed[i].op)
		}
		start = i + 1
	}
	return cmds, ops, true
}

func noAssignmentWord(parsed []shWord) bool {
	for _, w := range parsed {
		if !w.brk && rawAssignment(w.text) {
			return false
		}
	}
	return true
}

func searchLineShapeOK(parsed []shWord) bool {
	cmds, ops, ok := cutCommands(parsed)
	if !ok {
		return false
	}
	for k, op := range ops {
		switch {
		case op == "|":
		case op == "&&" && (k == 0 && isPlainCd(cmds[0]) || isProbeCommand(cmds[k])) && (k == 0 || ops[k-1] == "&&"):
		default:
			return false
		}
	}
	return noAssignmentWord(parsed)
}

func inertProgram(name string) bool {
	switch name {
	case "cd", "ls", "echo", "pwd", "true", "false", "test", "stat", "wc", "which",
		"date", "uname", "whoami", "sleep", "basename", "dirname", "realpath",
		"readlink", "head", "tail", "cat", "cut", "tr", "nl", "diff", "cmp", "du",
		"df", "jq", "rg", "grep", "egrep", "fgrep":
		return true
	}
	return false
}

func rgRunsProgram(words []shWord) bool {
	for _, w := range words[1:] {
		u := dequoteShellWord(w.text)
		if strings.HasPrefix(u, "--pre") || strings.HasPrefix(u, "--hostname-bin") {
			return true
		}
	}
	return false
}

func cdMovesUp(target string) bool {
	u := dequoteShellWord(target)
	return hasDotDotSegment(u) || (len(u) > 1 && u[0] == '~' && u[1] != '/')
}

func inertCd(words []shWord) bool {
	return isPlainCd(words) && !cdMovesUp(words[1].text)
}

func inertCommand(words []shWord) bool {
	if len(words) == 0 {
		return false
	}
	for _, w := range words {
		if w.brk || w.dollar || w.subst {
			return false
		}
	}
	if !inertProgram(words[0].text) {
		return false
	}
	switch words[0].text {
	case "cd":
		return inertCd(words)
	case "rg":
		return !rgRunsProgram(words)
	}
	return true
}

func seqOp(op string) bool {
	return op != "" && strings.Count(op, ";") <= 1 && strings.Trim(op, ";\n") == ""
}

func allButLastInert(parsed []shWord) bool {
	cmds, _, ok := cutCommands(trimStatementEnd(parsed))
	if !ok {
		return false
	}
	for _, c := range cmds[:len(cmds)-1] {
		if !inertCommand(c) {
			return false
		}
	}
	return true
}

func wideLineShapeOK(parsed []shWord) bool {
	parsed = trimStatementEnd(parsed)
	_, ops, ok := cutCommands(parsed)
	if !ok || !statementBreaksOK(ops) {
		return false
	}
	return allButLastInert(parsed) && noAssignmentWord(parsed)
}

func trimStatementEnd(parsed []shWord) []shWord {
	if n := len(parsed); n > 0 && parsed[n-1].brk && seqOp(parsed[n-1].op) {
		return parsed[:n-1]
	}
	return parsed
}

func statementBreaksOK(ops []string) bool {
	for _, op := range ops {
		if op != "|" && op != "&&" && !seqOp(op) {
			return false
		}
	}
	return true
}

func rgFiltersStdin(words []shWord, skip []bool) bool {
	if skip == nil || len(words) == 0 || words[0].text != "rg" {
		return false
	}
	for j := 1; j < len(words); j++ {
		if !skip[j] && !rgNoPathOption(dequoteShellWord(words[j].text)) {
			return false
		}
	}
	return true
}

func rgNoPathOption(u string) bool {
	return noPathOption(u, rgShort, rgLong)
}

func noPathOption(u string, short func(byte) optKind, long func(string) optKind) bool {
	if len(u) < 2 || u[0] != '-' || u == "--" {
		return false
	}
	if u[1] != '-' {
		return shortNoPath(u[1:], short)
	}
	name, _, _ := strings.Cut(u[2:], "=")
	k := long(name)
	return k == optFlag || k == optValue || k == optPattern
}

func shortNoPath(chars string, short func(byte) optKind) bool {
	for ci := 0; ci < len(chars); ci++ {
		k := short(chars[ci])
		if k != optFlag {
			return k == optValue || k == optPattern
		}
	}
	return true
}

func grepStdinShort(c byte) optKind {
	if c == 'r' || c == 'R' {
		return optUnknown
	}
	return grepShort(c)
}

func grepStdinLong(name string) optKind {
	if name == "recursive" || name == "dereference-recursive" {
		return optUnknown
	}
	return grepLong(name)
}

func grepFiltersStdin(words []shWord, skip []bool) bool {
	if skip == nil || len(words) == 0 {
		return false
	}
	switch words[0].text {
	case "grep", "egrep", "fgrep":
	default:
		return false
	}
	for j := 1; j < len(words); j++ {
		if !skip[j] && !noPathOption(dequoteShellWord(words[j].text), grepStdinShort, grepStdinLong) {
			return false
		}
	}
	return true
}

const filesFromOption = "--files0-from"

func plainOptionWord(w string) bool {
	return len(w) >= 2 && w[0] == '-' && isOptionWord(w) &&
		strings.IndexByte(w, '=') < 0 && !strings.HasPrefix(filesFromOption, w)
}

func plainNumber(w string) bool {
	if w != "" && (w[0] == '+' || w[0] == '-') {
		w = w[1:]
	}
	if w == "" {
		return false
	}
	for i := 0; i < len(w); i++ {
		if w[i] < '0' || w[i] > '9' {
			return false
		}
	}
	return true
}

func trSetWord(w string) bool {
	if w == "" {
		return false
	}
	for i := 0; i < len(w); i++ {
		if !isTrSetByte(w[i]) {
			return false
		}
	}
	return true
}

func isTrSetByte(c byte) bool {
	return c == '-' || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9')
}

func countOperand(prog, prev, w string) bool {
	return (prog == "head" || prog == "tail") && (prev == "-n" || prev == "-c") && plainNumber(w)
}

func textFilterWord(prog, prev string, w shWord) bool {
	if !literalWord(w) || strings.ContainsAny(w.text, `'"`) {
		return false
	}
	return plainOptionWord(w.text) || countOperand(prog, prev, w.text) || (prog == "tr" && trSetWord(w.text))
}

func textFilterArgsOK(words []shWord) bool {
	for i := 1; i < len(words); i++ {
		if !textFilterWord(words[0].text, words[i-1].text, words[i]) {
			return false
		}
	}
	return true
}

func filterSink(words []shWord) bool {
	if len(words) == 0 || !literalWord(words[0]) {
		return false
	}
	switch words[0].text {
	case "rg":
		return rgFiltersStdin(words, searchCommandSkips(words))
	case "grep", "egrep", "fgrep":
		return grepFiltersStdin(words, searchCommandSkips(words))
	case "head", "tail", "wc", "uniq", "cut", "tr", "nl", "rev", "fold", "column":
		return textFilterArgsOK(words)
	}
	return false
}

func pipeTailFilters(parsed []shWord, j int) bool {
	for j < len(parsed) && parsed[j].op == "|" {
		end := j + 1
		for end < len(parsed) && !parsed[end].brk {
			end++
		}
		if !filterSink(parsed[j+1 : end]) {
			return false
		}
		j = end
	}
	return true
}

func pipeStageFilters(parsed []shWord, i, j int, skip []bool) bool {
	return i > 0 && parsed[i-1].op == "|" && rgFiltersStdin(parsed[i:j], skip) && pipeTailFilters(parsed, j)
}

func globInOptionValue(w shWord) bool {
	if w.brk || !w.glob || w.dollar || w.subst || w.split || w.bslash {
		return false
	}
	name, _, hasValue := strings.Cut(w.text, "=")
	return hasValue && strings.HasPrefix(name, "--") && longOptionName(name[2:])
}

func longOptionName(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if c := s[i]; c != '-' && (c < 'a' || c > 'z') && (c < '0' || c > '9') {
			return false
		}
	}
	return true
}

func skippableWords(words []shWord) bool {
	for _, w := range words {
		if !literalWord(w) && !globInOptionValue(w) {
			return false
		}
	}
	return true
}

func filterStagePrograms() []string {
	return []string{"cut", "sort", "uniq", "head", "tail", "awk", "sed", "tr", "cat", "column", "nl", "tac", "rev", "fold", "paste"}
}

func isFilterStage(words []shWord) bool {
	if len(words) == 0 || !literalWord(words[0]) || !slices.Contains(filterStagePrograms(), words[0].text) {
		return false
	}
	for _, w := range words {
		if w.dollar || w.subst {
			return false
		}
	}
	return true
}

func isSearchHead(words []shWord) bool {
	if len(words) == 0 || !literalWord(words[0]) {
		return false
	}
	switch words[0].text {
	case "rg", "grep", "egrep", "fgrep":
		for _, w := range words {
			if w.dollar || w.subst {
				return false
			}
		}
		return true
	}
	return isProbeCommand(words)
}

func isPlainCdR(words []shWord) bool {
	rest := make([]shWord, 0, len(words))
	for _, w := range words {
		if w.rop == "" && !w.fd {
			rest = append(rest, w)
		}
	}
	return isPlainCd(rest)
}

func searchChainShapeOK(parsed []shWord) bool {
	cmds, ops, ok := searchChainShapeOKStepSplit(parsed)
	if !ok || !searchChainShapeOKStepPipes(cmds, ops) {
		return false
	}
	for _, w := range parsed {
		if !w.brk && rawAssignment(w.text) {
			return false
		}
	}
	return true
}

func searchChainShapeOKStepSplit(parsed []shWord) (cmds [][]shWord, ops []string, ok bool) {
	if len(parsed) == 0 {
		return nil, nil, false
	}
	start := 0
	for i := 0; i <= len(parsed); i++ {
		if i < len(parsed) && !parsed[i].brk {
			continue
		}
		if i == start {
			return nil, nil, false
		}
		cmds = append(cmds, parsed[start:i])
		if i < len(parsed) {
			ops = append(ops, parsed[i].op)
		}
		start = i + 1
	}
	return cmds, ops, true
}

func searchChainShapeOKStepPipes(cmds [][]shWord, ops []string) bool {
	for k := 0; k < len(cmds); {
		m := k
		for m < len(ops) && ops[m] == "|" {
			m++
		}
		if !searchChainShapeOKStepPipe(cmds[k:m+1], ops, m) {
			return false
		}
		k = m + 1
	}
	return true
}

func searchChainShapeOKStepPipe(pipe [][]shWord, ops []string, m int) bool {
	more := m < len(ops)
	if len(pipe) == 1 && isPlainCdR(pipe[0]) {
		return !(more && ops[m] != "&&")
	}
	if !isSearchHead(pipe[0]) {
		return false
	}
	for _, st := range pipe[1:] {
		if !isFilterStage(st) {
			return false
		}
	}
	return !(more && ops[m] != "&&" && ops[m] != ";")
}

func searchCommandSkips(words []shWord) []bool {
	skip, _ := searchCommandParse(words)
	return skip
}

func searchCommandParse(words []shWord) (skip, paths []bool) {
	if len(words) == 0 {
		return nil, nil
	}
	p := searchParseState{words: words, first: -1}
	if !p.tables(words[0].text) || !skippableWords(words) {
		return nil, nil
	}
	p.skip = make([]bool, len(words))
	p.paths = make([]bool, len(words))
	for j := 1; j < len(words); j++ {
		var ok bool
		if j, ok = p.word(j); !ok {
			return nil, nil
		}
	}
	return p.finish()
}

type searchParseState struct {
	words      []shWord
	short      func(byte) optKind
	long       func(string) optKind
	skip       []bool
	paths      []bool
	positional []int
	patGiven   bool
	endOpts    bool
	first      int
}

func (p *searchParseState) tables(prog string) bool {
	switch prog {
	case "rg":
		p.short, p.long = rgShort, rgLong
	case "grep", "egrep", "fgrep":
		p.short, p.long = grepShort, grepLong
	default:
		return false
	}
	return true
}

func (p *searchParseState) value(j int, k optKind) int {
	if j+1 >= len(p.words) {
		return j
	}
	j++
	switch k {
	case optValue, optPattern:
		p.skip[j] = true
	}
	return j
}

func (p *searchParseState) addPositional(j int) {
	p.positional = append(p.positional, j)
	if p.first < 0 {
		p.first = j
	}
}

func (p *searchParseState) word(j int) (next int, ok bool) {
	w := p.words[j]
	if w.rop != "" || w.fd {
		return j, true
	}
	u := dequoteShellWord(w.text)
	if p.endOpts || len(u) < 2 || u[0] != '-' {
		p.addPositional(j)
		return j, true
	}
	if u == "--" {
		p.endOpts = true
		return j, true
	}
	if u[1] == '-' {
		return p.longOption(j, u)
	}
	return p.shortOptions(j, u)
}

func (p *searchParseState) longOption(j int, u string) (next int, ok bool) {
	name, _, hasVal := strings.Cut(u[2:], "=")
	k := p.long(name)
	switch k {
	case optUnknown:
		return j, false
	case optPattern, optPatternFile, optNoPattern:
		p.patGiven = true
	}
	if !hasVal && k != optFlag && k != optNoPattern {
		j = p.value(j, k)
	}
	return j, true
}

func (p *searchParseState) shortOptions(j int, u string) (next int, ok bool) {
	for ci := 1; ci < len(u); ci++ {
		k := p.short(u[ci])
		if k == optUnknown {
			return j, false
		}
		if k == optFlag {
			continue
		}
		if k != optValue && k != optValueKeep {
			p.patGiven = true
		}
		if k != optNoPattern && ci == len(u)-1 {
			j = p.value(j, k)
		}
		break
	}
	return j, true
}

func (p *searchParseState) finish() (skip, paths []bool) {
	if !p.patGiven && p.first >= 0 {
		p.skip[p.first] = true
	}
	for _, j := range p.positional {
		p.paths[j] = !p.skip[j]
	}
	return p.skip, p.paths
}

type lineTrust struct {
	trusted bool
	weak    bool
	filter  bool
	chain   bool
}

func redirectWritesFile(s string) bool {
	var q byte
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case q != 0:
			if c == q {
				q = 0
			}
		case c == '\'' || c == '"':
			q = c
		case c == '>' && !harmlessRedirect(s, i):
			return true
		}
	}
	return false
}

func trustOf(s string, parsed []shWord, wide bool) lineTrust {
	return trustOfShape(s, parsed, wide, false)
}

func trustOfShape(s string, parsed []shWord, wide, chain bool) lineTrust {
	if !equalShellSplit(parsed, shellSplit(s, false)) {
		return lineTrust{}
	}
	quiet := wide && !redirectWritesFile(s)
	switch {
	case searchLineShapeOK(parsed):
		return lineTrust{trusted: true, filter: quiet && allButLastInert(parsed)}
	case quiet && wideLineShapeOK(parsed):
		return lineTrust{trusted: true, weak: true, filter: true}
	case chain && searchChainShapeOK(parsed):
		return lineTrust{trusted: true, chain: true}
	}
	return lineTrust{}
}

func plainNameWord(w shWord) bool {
	if !literalWord(w) || strings.ContainsAny(w.text, `'"`) {
		return false
	}
	if c := w.text[0]; c == '-' || c == '/' || c == '~' {
		return true
	}
	return !relativeWordNamesSecret("", w.text) && !relativeWordProtected(w.text)
}

func relativeWordProtected(w string) bool {
	for strings.HasPrefix(w, "./") {
		w = w[2:]
	}
	for _, name := range protectedSuffixes {
		if strings.HasPrefix(w, name) {
			return true
		}
	}
	return false
}

func filterLinePlain(parsed []shWord) bool {
	for i := 0; i <= len(parsed); {
		j := i
		for j < len(parsed) && !parsed[j].brk {
			j++
		}
		words := parsed[i:j]
		skip := searchCommandSkips(words)
		for k, w := range words {
			if (skip == nil || !skip[k]) && !plainNameWord(w) {
				return false
			}
		}
		i = j + 1
	}
	return true
}

func stdinFilterAllowed(s string, lt lineTrust, parsed []shWord) bool {
	return lt.filter && strings.IndexByte(s, '|') >= 0 && filterLinePlain(parsed)
}

func nameOnlySource(words []shWord) bool {
	if len(words) == 0 {
		return false
	}
	for _, w := range words {
		if w.brk || w.dollar || w.subst {
			return false
		}
	}
	switch words[0].text {
	case "ls", "stat", "pwd", "echo", "printf":
		return true
	}
	return false
}

type cmdFacts struct {
	words     []shWord
	skip      []bool
	paths     []bool
	trusted   bool
	stdinOnly bool
	weak      bool
	substOpen bool
	start     int
}

func forEachCommand(s string, wide bool, fn func(words []shWord, skip []bool, stdinOnly, weak bool)) {
	forEachCommandFacts(s, wide, true, func(c cmdFacts) { fn(c.words, c.skip, c.stdinOnly, c.weak) })
}

func forEachCommandFacts(s string, wide, chain bool, fn func(c cmdFacts)) {
	s = strings.TrimRight(s, " \t\r\n")
	parsed := shellSplit(s, true)
	lt := trustOfShape(s, parsed, wide, chain)
	canFilter := stdinFilterAllowed(s, lt, parsed)
	prevClean := false
	for i := 0; i <= len(parsed); {
		j := i
		for j < len(parsed) && !parsed[j].brk {
			j++
		}
		if words := parsed[i:j]; len(words) > 0 {
			skip, paths := forEachCommandFactsStepSkip(words, lt)
			stdinOnly := canFilter && prevClean && pipeStageFilters(parsed, i, j, skip)
			substOpen := forEachCommandFactsStepSubstOpen(parsed, words, j)
			fn(cmdFacts{words: words, skip: skip, paths: paths, trusted: lt.trusted, stdinOnly: stdinOnly, weak: lt.weak, substOpen: substOpen, start: i})
			prevClean = stdinOnly || nameOnlySource(words)
		}
		i = j + 1
	}
}

func forEachCommandFactsStepSkip(words []shWord, lt lineTrust) (skip, paths []bool) {
	if !lt.trusted {
		return nil, nil
	}
	skip, paths = searchCommandParse(words)
	if lt.chain {
		unskipHomeWords(words, skip)
	}
	return skip, paths
}

func forEachCommandFactsStepSubstOpen(parsed, words []shWord, j int) bool {
	return j < len(parsed) && strings.HasPrefix(parsed[j].op, "(") && strings.HasSuffix(words[len(words)-1].text, "$")
}

func unskipHomeWords(words []shWord, skip []bool) {
	for k, s := range skip {
		if !s {
			continue
		}
		var probe homeScan
		probe.tokens(strings.ToLower(dequoteShellWord(words[k].text)))
		if probe.home || probe.proc {
			skip[k] = false
		}
	}
}

func redactSearchPatterns(cmd string) string {
	removed := false
	var b strings.Builder
	forEachCommand(cmd, false, func(words []shWord, skip []bool, _, _ bool) {
		if b.Len() > 0 {
			b.WriteString(" ; ")
		}
		for k, w := range words {
			if skip != nil && skip[k] {
				removed = true
				continue
			}
			b.WriteString(w.text)
			b.WriteByte(' ')
		}
	})
	if !removed {
		return cmd
	}
	return b.String()
}

type cwdTracker struct {
	dirs         []string
	cdpath       []string
	cdpathOpaque bool
	vars         map[string]safeVar
}

func (t *cwdTracker) clone() cwdTracker {
	return cwdTracker{dirs: slices.Clone(t.dirs), cdpath: slices.Clone(t.cdpath), cdpathOpaque: t.cdpathOpaque}
}

func (t *cwdTracker) stateKey() string {
	if len(t.dirs) == 0 && len(t.cdpath) == 0 && !t.cdpathOpaque {
		return ""
	}
	var b strings.Builder
	for _, list := range [...][]string{t.dirs, t.cdpath} {
		b.WriteString(strconv.Itoa(len(list)))
		for _, d := range list {
			b.WriteByte(':')
			b.WriteString(strconv.Itoa(len(d)))
			b.WriteByte(':')
			b.WriteString(d)
		}
		b.WriteByte(';')
	}
	if t.cdpathOpaque {
		b.WriteByte('o')
	}
	return b.String()
}

const cwdMaxDirs = 32

func cwdInProc(d string) bool {
	return d == "/proc" || strings.HasPrefix(d, "/proc/")
}

func cwdInHome(d string) bool {
	return d != "" && d[0] == '/' && (tokenIsDataHomeOrAncestor(d) || tokenIsInDataHome(d))
}

func cwdDataHomeRoots() []string {
	var out []string
	for _, a := range foldedDataHomeAnchors() {
		if r := strings.TrimRight(a, "/"); r != "" && r[0] == '/' {
			out = append(out, r)
		}
	}
	return out
}

func cwdGlob(pattern, s string) bool {
	ok, err := bashMatch(pattern, s)
	return ok || err != nil
}

func bashMatch(pattern, s string) (bool, error) {
	return path.Match(bashGlobToGo(pattern), s)
}

func bashGlobToGo(p string) string {
	if strings.IndexByte(p, '[') < 0 {
		return p
	}
	var b strings.Builder
	n := len(p)
	for i := 0; i < n; {
		c := p[i]
		if c == '\\' && i+1 < n {
			b.WriteString(p[i : i+2])
			i += 2
			continue
		}
		if c != '[' {
			b.WriteByte(c)
			i++
			continue
		}
		next, closed := bashGlobToGoStepBracket(&b, p, i)
		if !closed {
			break
		}
		i = next
	}
	return b.String()
}

func bashGlobToGoStepBracket(b *strings.Builder, p string, i int) (next int, closed bool) {
	n := len(p)
	j := i + 1
	neg := false
	if j < n && (p[j] == '!' || p[j] == '^') {
		neg = true
		j++
	}
	body, class, j, closed := bashGlobToGoStepBody(p, j)
	if !closed {
		b.WriteString(p[i:])
		return 0, false
	}
	switch {
	case class:
		b.WriteByte('?')
	case neg:
		b.WriteString("[^" + body + "]")
	default:
		b.WriteString("[" + body + "]")
	}
	return j + 1, true
}

func bashGlobToGoStepBody(p string, j int) (body string, class bool, end int, closed bool) {
	n := len(p)
	start := j
	var sb strings.Builder
	for j < n {
		d := p[j]
		if d == ']' && j > start {
			return sb.String(), class, j, true
		}
		if d == ']' {
			sb.WriteString("\\]")
			j++
			continue
		}
		if next, ok := bashGlobToGoStepClass(p, j); ok {
			class = true
			j = next
			continue
		}
		if d == '\\' && j+1 < n {
			sb.WriteString(p[j : j+2])
			j += 2
			continue
		}
		sb.WriteByte(d)
		j++
	}
	return sb.String(), class, j, false
}

func bashGlobToGoStepClass(p string, j int) (next int, ok bool) {
	if p[j] != '[' || j+1 >= len(p) || strings.IndexByte(":=.", p[j+1]) < 0 {
		return j, false
	}
	k := strings.Index(p[j+2:], string(p[j+1])+"]")
	if k < 0 {
		return j, false
	}
	return j + 2 + k + 2, true
}

func (t *cwdTracker) seed(cwd string) {
	if env := os.Getenv("CDPATH"); env != "" {
		t.cdpath = append(t.cdpath, strings.Split(foldPath(env), ":")...)
	}
	if cwd == "" {
		return
	}
	if f := cwdPosixAbs(foldPath(cwd)); f != "" && f[0] == '/' {
		t.add(f)
	}
}

func cwdPosixAbs(f string) string {
	if !readsWindowsPaths {
		return f
	}
	return drivePosixAbs(winLocalDriveForm(f))
}

func winLocalDriveForm(f string) string {
	if !readsWindowsPaths || len(f) < 4 || f[0] != '/' {
		return f
	}
	if d, ok := winDriveOfPath(f[1:]); ok {
		return d
	}
	return f
}

func winDriveOfPath(s string) (string, bool) {
	first, rest, _ := strings.Cut(s, "/")
	switch first {
	case "cygdrive", "mnt":
		return winDrive(rest, "")
	case "?", ".":
		if next, tail, _ := strings.Cut(rest, "/"); next == "unc" {
			_, share, _ := strings.Cut(tail, "/")
			return winDrive(share, "$")
		}
		if d, ok := winDrive(rest, ":"); ok {
			return d, true
		}
		return winDrive(rest, "$")
	}
	if d, ok := winDrive(s, ":"); ok {
		return d, true
	}
	return winDrive(rest, "$")
}

func winDrive(s, mark string) (string, bool) {
	seg, tail, _ := strings.Cut(s, "/")
	if len(seg) != 1+len(mark) || seg[0] < 'a' || seg[0] > 'z' || seg[1:] != mark {
		return "", false
	}
	return seg[:1] + ":/" + tail, true
}

var readsWindowsPaths = runtime.GOOS == "windows"

func drivePosixAbs(f string) string {
	if len(f) >= 3 && f[1] == ':' && f[2] == '/' && f[0] >= 'a' && f[0] <= 'z' {
		return "/" + f[:1] + f[2:]
	}
	return f
}

func cwdBareDrive(f string) bool {
	return readsWindowsPaths && len(f) == 2 && f[1] == ':' && f[0] >= 'a' && f[0] <= 'z'
}

func (t *cwdTracker) needsScan(cmd string) bool {
	if len(t.dirs) == 0 {
		return false
	}
	if strings.Contains(cmd, "..") {
		return true
	}
	for _, d := range t.dirs {
		if cwdInProc(d) || cwdInHome(d) {
			return true
		}
	}
	return false
}

func (t *cwdTracker) add(d string) {
	d = path.Clean(cwdPosixAbs(d))
	if d[0] != '/' || slices.Contains(t.dirs, d) {
		return
	}
	if len(t.dirs) < cwdMaxDirs {
		t.dirs = append(t.dirs, d)
		return
	}
	for _, w := range append([]string{"/", "/proc", "/proc/self", "/proc/self/task/1"}, cwdDataHomeRoots()...) {
		if !slices.Contains(t.dirs, w) {
			t.dirs = append(t.dirs, w)
		}
	}
}

func (t *cwdTracker) addProc() {
	t.add("/proc")
	t.add("/proc/self")
	t.add("/proc/self/task/1")
}

func (t *cwdTracker) addHome() {
	for _, r := range cwdDataHomeRoots() {
		t.add(r)
	}
}

func (t *cwdTracker) unknown() {
	for _, d := range slices.Clone(t.dirs) {
		switch {
		case cwdInProc(d):
			t.addProc()
		case cwdInHome(d):
			t.addHome()
		}
	}
}

func (t *cwdTracker) inHome() bool {
	for _, d := range t.dirs {
		if cwdInHome(d) {
			return true
		}
	}
	return false
}

func (t *cwdTracker) atOrAboveHome() bool {
	for _, d := range t.dirs {
		if tokenIsDataHomeOrAncestor(d) {
			return true
		}
	}
	return false
}

func (t *cwdTracker) atProcRoot() bool {
	for _, d := range t.dirs {
		if procRootPath(d) {
			return true
		}
	}
	return false
}

func (t *cwdTracker) noteCdpath(words []shWord) {
	for _, w := range words {
		d := dequoteShellWord(w.text)
		switch {
		case strings.HasPrefix(d, "CDPATH=") || strings.HasPrefix(d, "CDPATH+="):
			if w.dollar {
				t.cdpathOpaque = true
			}
			v := d[strings.IndexByte(d, '=')+1:]
			t.cdpath = append(t.cdpath, strings.Split(foldPath(v), ":")...)
		case d == "CDPATH":
			t.cdpathOpaque = true
		}
	}
}

func cdWordName(w shWord, first bool) string {
	name := dequoteShellWord(w.text)
	if first {
		if k := strings.LastIndexByte(name, '/'); k >= 0 {
			name = name[k+1:]
		}
	}
	return name
}

func isCdVerb(name string) bool {
	switch strings.ToLower(name) {
	case "cd", "pushd", "chdir", "set-location", "sl", "push-location":
		return true
	}
	return false
}

func isPushVerb(name string) bool {
	switch strings.ToLower(name) {
	case "pushd", "push-location":
		return true
	}
	return false
}

func isPopVerb(name string) bool {
	switch strings.ToLower(name) {
	case "popd", "pop-location":
		return true
	}
	return false
}

func (t *cwdTracker) observe(words []shWord) {
	if len(words) == 0 {
		return
	}
	t.noteCdpath(words)
	for i, w := range words {
		name := cdWordName(w, i == 0)
		switch {
		case isCdVerb(name):
			if i > 0 {
				t.unknown()
			}
			t.cd(words[i+1:], isPushVerb(name))
		case isPopVerb(name):
			t.unknown()
		}
	}
	if !literalWord(words[0]) {
		t.unknown()
	}
}

func (t *cwdTracker) cd(args []shWord, pushd bool) {
	args = cdStepOperands(args)
	switch {
	case len(args) == 0 && !pushd:
		t.cdStepHome()
	case len(args) == 1:
		t.cdStepOne(args[0])
	default:
		t.cdStepMany(args)
	}
}

func cdStepOperands(args []shWord) []shWord {
	rest := make([]shWord, 0, len(args))
	for _, a := range args {
		if a.rop == "" && !a.fd {
			rest = append(rest, a)
		}
	}
	args = rest
	for len(args) > 0 {
		o := dequoteShellWord(args[0].text)
		if o == "--" {
			return args[1:]
		}
		if len(o) > 1 && o[0] == '-' {
			if _, ok := cdPathParamValue(o); ok {
				w := args[0]
				w.text = w.text[strings.IndexByte(w.text, ':')+1:]
				return []shWord{w}
			}
			args = args[1:]
			continue
		}
		break
	}
	return args
}

func (t *cwdTracker) cdStepHome() {
	if h := primaryHome(); h != "" {
		t.add(h)
	} else {
		t.unknown()
	}
}

func (t *cwdTracker) cdStepOne(a shWord) {
	if a.subst {
		t.unknown()
	}
	t.cdTarget(foldPath(dequoteShellWord(a.text)))
	for _, alt := range braceFirstAlts(a.text, t.vars) {
		t.cdTarget(foldPath(alt))
	}
	if braceFirstOpaque(a.text) {
		t.addProc()
		t.addHome()
	}
}

func (t *cwdTracker) cdStepMany(args []shWord) {
	t.unknown()
	for _, a := range args {
		t.cdTarget(foldPath(dequoteShellWord(a.text)))
	}
}

func (t *cwdTracker) cdTarget(text string) {
	t.target(text)
	if len(t.cdpath) == 0 && !t.cdpathOpaque {
		return
	}
	if cdTargetStepAnchored(text) {
		return
	}
	for _, e := range t.cdpath {
		if e != "" {
			t.target(strings.TrimRight(e, "/") + "/" + text)
		}
	}
	if t.cdpathOpaque {
		t.addProc()
		t.addHome()
	}
}

func cdTargetStepAnchored(text string) bool {
	abs := cwdPosixAbs(expandHomeToken(text))
	return abs == "" || abs[0] == '/' || abs == "." || abs == ".." || strings.HasPrefix(abs, "./") || strings.HasPrefix(abs, "../")
}

func (t *cwdTracker) target(text string) {
	text = expandHomeToken(text)
	if strings.IndexByte(text, '{') < 0 {
		t.targetOne(text)
		return
	}
	alts, truncated := expandBracesT(text, 0)
	for _, a := range alts {
		t.targetOne(expandHomeToken(a))
	}
	if truncated {
		t.unknown()
	}
}

func (t *cwdTracker) targetOne(a string) {
	if a == "" || a == "-" || a[0] == '~' || cwdBareDrive(a) {
		t.unknown()
		return
	}
	a = cwdPosixAbs(a)
	cut := strings.IndexAny(a, "$`")
	if cut >= 0 {
		t.unknown()
		if a = a[:cut]; a == "" {
			return
		}
	}
	for _, b := range t.targetOneStepBases(a) {
		t.targetOneStepReach(path.Clean(b), cut)
	}
}

func (t *cwdTracker) targetOneStepBases(a string) []string {
	if a[0] == '/' {
		return []string{a}
	}
	bases := make([]string, 0, len(t.dirs))
	for _, d := range t.dirs {
		bases = append(bases, path.Join(d, a))
	}
	return bases
}

func (t *cwdTracker) targetOneStepReach(b string, cut int) {
	switch {
	case cut >= 0:
		t.mayReach(b)
	case strings.ContainsAny(b, "*?["):
		t.globTarget(b)
	default:
		t.add(b)
	}
}

func (t *cwdTracker) mayReach(p string) {
	if strings.ContainsAny(p, "*?[") {
		t.globTarget(p)
		return
	}
	if p == "/proc" || strings.HasPrefix(p, "/proc/") || strings.HasPrefix("/proc", p) {
		t.addProc()
	}
	for _, r := range cwdDataHomeRoots() {
		if strings.HasPrefix(r, p) || strings.HasPrefix(p, r+"/") {
			t.addHome()
			return
		}
	}
}

func (t *cwdTracker) globTarget(b string) {
	t.add(b)
	segs := strings.Split(b[1:], "/")
	if cwdGlob(segs[0], "proc") {
		t.addProc()
	}
	for _, root := range cwdDataHomeRoots() {
		ts := strings.Split(root[1:], "/")
		n := min(len(segs), len(ts))
		match := true
		for i := 0; i < n && match; i++ {
			match = cwdGlob(segs[i], ts[i])
		}
		if !match {
			continue
		}
		if len(segs) <= len(ts) {
			t.add("/" + strings.Join(ts[:len(segs)], "/"))
			continue
		}
		t.add(root)
		if rel, ok := dataHomeRel(b); ok {
			t.add(path.Join(root, rel))
		}
	}
}

func (t *cwdTracker) resolve(w shWord) (out []string, opaque bool) {
	if len(t.dirs) == 0 {
		return nil, false
	}
	f, unreadable, known := t.resolveStepWord(w)
	if f == "" || strings.IndexByte("/~-", f[0]) >= 0 {
		return nil, false
	}
	if unreadable {
		return nil, t.inHome()
	}
	out, truncated := t.resolveStepJoin(f)
	if known && resolveStepInDataHome(out) {
		return nil, true
	}
	return out, truncated && t.truncatedMayReach(f)
}

func (t *cwdTracker) resolveStepWord(w shWord) (f string, unreadable, known bool) {
	f = foldPath(dequoteShellWord(w.text))
	unreadable = w.dollar || w.subst || (f != "" && f[0] == '$')
	if v, ok := t.resolveStepValue(w); ok {
		return v, false, true
	}
	return f, unreadable, false
}

func (t *cwdTracker) resolveStepValue(w shWord) (string, bool) {
	if !w.dollar || w.subst || t.vars == nil {
		return "", false
	}
	r, ok := expandWordVars(w.text, t.vars, false, true)
	if !ok || r.unresolved || r.val == "" {
		return "", false
	}
	return foldPath(r.val), true
}

func (t *cwdTracker) resolveStepJoin(f string) (out []string, truncated bool) {
	alts := []string{f}
	if strings.IndexByte(f, '{') >= 0 {
		alts, truncated = expandBracesT(f, 0)
	}
	for _, d := range t.dirs {
		for _, a := range alts {
			out = append(out, path.Join(d, a))
		}
	}
	return out, truncated
}

func resolveStepInDataHome(paths []string) bool {
	for _, p := range paths {
		if tokenIsInDataHome(p) {
			return true
		}
	}
	return false
}

func (t *cwdTracker) truncatedMayReach(f string) bool {
	if _, tame := braceTameTemplate(f); !tame {
		return t.inHome()
	}
	for _, d := range t.dirs {
		r, ok := braceTameReach(path.Join(d, f))
		switch {
		case !ok:
			return t.inHome()
		case r.home || r.proc:
			return true
		case r.unk && cwdInHome(d):
			return true
		}
	}
	return false
}

func globPidSeg(seg string) bool {
	return cwdGlob(seg, "self") || cwdGlob(seg, "thread-self") || globDigits(seg)
}

func globDigits(seg string) bool {
	for i := 0; i < len(seg); i++ {
		last, ok := globDigitsStepItem(seg, i)
		if !ok {
			return false
		}
		i = last
	}
	return true
}

func globDigitsStepItem(seg string, i int) (last int, ok bool) {
	switch c := seg[i]; {
	case c == '*' || c == '?':
		return i, true
	case c == '\\' && i+1 < len(seg):
		i++
		return i, seg[i] >= '0' && seg[i] <= '9'
	case c == '[':
		return globDigitsStepClass(seg, i)
	case c < '0' || c > '9':
		return i, false
	}
	return i, true
}

func globDigitsStepClass(seg string, i int) (last int, ok bool) {
	j := i + 2
	if j < len(seg) && (seg[i+1] == '!' || seg[i+1] == '^') {
		j++
	}
	if j > len(seg) {
		return i, false
	}
	k := strings.IndexByte(seg[j:], ']')
	if k < 0 {
		return i, false
	}
	if !globDigitsStepMatch(seg[i : j+k+1]) {
		return i, false
	}
	return j + k, true
}

func globDigitsStepMatch(class string) bool {
	found := false
	for d := byte('0'); d <= '9' && !found; d++ {
		found = cwdGlob(class, string(rune(d)))
	}
	return found
}

func globReadsEnviron(r string) bool {
	segs := strings.Split(strings.TrimPrefix(r, "/"), "/")
	if len(segs) < 3 || !cwdGlob(segs[0], "proc") || !cwdGlob(segs[len(segs)-1], "environ") {
		return false
	}
	mid := segs[1 : len(segs)-1]
	if !globPidSeg(mid[0]) {
		return false
	}
	switch len(mid) {
	case 1:
		return true
	case 3:
		return cwdGlob(mid[1], "task") && globDigits(mid[2])
	}
	return false
}

func cwdWordReadsEnviron(d string, w shWord) bool {
	f := foldPath(dequoteShellWord(w.text))
	if f == "" || f[0] == '-' {
		return false
	}
	if w.dollar || w.subst {
		return cwdInProc(d)
	}
	alts, hit := cwdWordReadsEnvironStepAlts(d, f)
	if hit {
		return true
	}
	for _, a := range alts {
		if cwdWordReadsEnvironStepAlt(d, a) {
			return true
		}
	}
	return false
}

func cwdWordReadsEnvironStepAlts(d, f string) (alts []string, hit bool) {
	alts = []string{f}
	if strings.IndexByte(f, '{') < 0 {
		return alts, false
	}
	alts, truncated := expandBracesT(f, 0)
	return alts, truncated && cwdInProc(d)
}

func cwdWordReadsEnvironStepAlt(d, a string) bool {
	if a == "" || a[0] == '/' || a[0] == '~' {
		return false
	}
	r := path.Join(d, a)
	if strings.ContainsAny(r, "*?[") {
		return globReadsEnviron(r)
	}
	return cwdInProc(r) && strings.Contains(r, "/proc/") && strings.Contains(r, "/environ")
}

func mentionsCd(cmd string) bool {
	s := strings.Map(func(r rune) rune {
		if r == '\'' || r == '"' || r == '\\' {
			return -1
		}
		return r
	}, cmd)
	return cdVerbInText(s)
}

func cdVerbInText(s string) bool {
	l := strings.ToLower(s)
	return strings.Contains(l, "cd") || strings.Contains(l, "pushd") || strings.Contains(l, "chdir") ||
		strings.Contains(l, "-location") || slWordInText(l)
}

func slWordInText(l string) bool {
	for i := 0; i < len(l); {
		k := strings.Index(l[i:], "sl")
		if k < 0 {
			return false
		}
		i += k + 2
		if i >= len(l) || !isIdentChar(l[i]) {
			return true
		}
		i--
	}
	return false
}

func shellCwdReadsProcEnviron(cmd string) bool {
	return shellCwdReadsProcEnvironFrom(cmd, "")
}

func shellCwdReadsProcEnvironFrom(cmd, payloadCwd string) bool {
	var cwd cwdTracker
	cwd.seed(payloadCwd)
	if !mentionsCd(cmd) && !cwd.needsScan(cmd) {
		return false
	}
	parsed := shellSplit(cmd, true)
	ts := &textScan{posix: true, cmds: splitCommands(parsed), vars: lineSafeVars(parsed)}
	return cwdEnvironLine(cmd, &cwd, 0, ts)
}

func cwdEnvironLine(cmd string, cwd *cwdTracker, depth int, ts *textScan) bool {
	hit := false
	forEachCommand(cmd, false, func(words []shWord, skip []bool, _, _ bool) {
		_, vars := ts.take(words)
		hit = hit || cwdEnvironLineStepWords(cwd, words, skip)
		cwd.vars = vars
		cwd.observe(words)
		cwd.vars = nil
		for _, b := range shellBodiesOf(words) {
			if hit {
				break
			}
			hit = cwdEnvironLineStepBody(cwd, b, depth)
		}
	})
	return hit
}

func cwdEnvironLineStepWords(cwd *cwdTracker, words []shWord, skip []bool) bool {
	for k := range words {
		if skip != nil && skip[k] {
			continue
		}
		for _, d := range cwd.dirs {
			if cwdWordReadsEnviron(d, words[k]) {
				return true
			}
		}
	}
	return false
}

func cwdEnvironLineStepBody(cwd *cwdTracker, b shellBody, depth int) bool {
	switch {
	case depth >= shellBodyMaxDepth || b.over:
		return true
	case b.opaque:
		return slices.ContainsFunc(cwd.dirs, cwdInProc)
	}
	inner := cwd.clone()
	return cwdEnvironLine(b.text, &inner, depth+1, nil)
}

const shellBodyMaxDepth = 3

type shellBody struct {
	text      string
	at        []int
	src       int
	opaque    bool
	candidate bool
	ansi      bool
	decoded   bool
	over      bool
}

func ansiCWord(w shWord) (string, bool) {
	t := w.text
	if len(t) < 3 || t[0] != '$' || t[1] != '\'' || ansiCEnd(t, 2) != len(t)-1 {
		return "", false
	}
	return ansiCDecode(t[2 : len(t)-1])
}

type wordText struct {
	text        string
	known, ansi bool
}

func shellWordTexts(w shWord) []wordText {
	old := wordText{text: dequoteShellWord(w.text), known: bodyWord(w)}
	if t, ok := ansiCWord(w); ok {
		return []wordText{old, {text: t, known: true}}
	}
	old.ansi = strings.Contains(w.text, "$'")
	return []wordText{old}
}

func ansiBodyHasReader(text string) bool {
	for _, tok := range strings.FieldsFunc(text, func(r rune) bool {
		return r >= 128 || !(isIdentChar(byte(r)) || r == '.' || r == '-')
	}) {
		if readerWordName(tok) {
			return true
		}
		switch tok {
		case "cat", "head", "tail", "less", "more", "sed", "awk", "cut", "sort", "tee", "dd", "mv", "base64", "xxd", "od", "strings", "nl", "tac":
			return true
		}
	}
	return false
}

func shellNames() []string {
	return []string{"sh", "bash", "zsh", "dash", "ksh", "mksh", "ash", "fish", "csh", "tcsh", "su"}
}

func bodyWord(w shWord) bool {
	return !w.dollar && !w.subst && !w.glob && !w.split
}

func shellBodiesOf(words []shWord) []shellBody {
	var out []shellBody
	hasShell := false
	var ev evalBodies
	for i, w := range words {
		name := cdWordName(w, true)
		switch {
		case name == "eval":
			out = ev.add(out, words, i)
		case slices.Contains(shellNames(), name):
			if !hasShell {
				out = append(out, shellCBodies(words, i+1)...)
			}
			hasShell = true
		}
	}
	if hasShell {
		out = append(out, shellBodiesOfStepHereStrings(words)...)
	}
	return withCommentFreeBodies(out)
}

func withCommentFreeBodies(bodies []shellBody) []shellBody {
	n := len(bodies)
	for k := 0; k < n; k++ {
		if b := bodies[k]; !b.opaque {
			if t, ok := commentFreeText(b.text); ok {
				bodies = append(bodies, shellBody{text: t, at: b.at, decoded: true, src: k + 1})
			}
		}
	}
	return bodies
}

type shellBodiesOfStepEvalArgs struct {
	parts, decParts                []string
	at                             []int
	opaque, ansi, decoded, decOpaq bool
}

func (e *shellBodiesOfStepEvalArgs) add(j int, a shWord) {
	rs := shellWordTexts(a)
	old, dec := rs[0], rs[len(rs)-1]
	e.opaque = e.opaque || !old.known
	e.ansi = e.ansi || old.ansi
	e.decoded = e.decoded || len(rs) > 1
	e.decOpaq = e.decOpaq || !dec.known
	e.parts = append(e.parts, old.text)
	e.decParts = append(e.decParts, dec.text)
	e.at = append(e.at, j)
}

func shellBodiesOfStepEval(words []shWord, i int) []shellBody {
	var e shellBodiesOfStepEvalArgs
	for j := i + 1; j < len(words); j++ {
		if a := words[j]; a.rop == "" && !a.fd {
			e.add(j, a)
		}
	}
	out := []shellBody{{text: strings.Join(e.parts, " "), opaque: e.opaque, at: e.at, ansi: e.ansi && e.opaque}}
	if e.decoded {
		out = append(out, shellBody{text: strings.Join(e.decParts, " "), opaque: e.decOpaq, at: e.at, decoded: true})
	}
	return out
}

func shellBodiesOfStepHereStrings(words []shWord) []shellBody {
	var out []shellBody
	for j, w := range words {
		if w.rop != "<<<" {
			continue
		}
		for n, r := range shellWordTexts(w) {
			out = append(out, shellBody{text: r.text, opaque: !r.known, at: []int{j}, ansi: r.ansi && !r.known, decoded: n > 0})
		}
	}
	return out
}

func shellCBodies(words []shWord, from int) []shellBody {
	if !shellCBodiesStepHasC(words, from) {
		return nil
	}
	var out []shellBody
	for j := from; j < len(words); j++ {
		if words[j].rop != "" || words[j].fd {
			continue
		}
		out = append(out, shellCBodiesStepWord(words[j], j)...)
	}
	return out
}

func shellCBodiesStepHasC(words []shWord, from int) bool {
	for j := from; j < len(words); j++ {
		if words[j].rop != "" || words[j].fd {
			continue
		}
		for _, r := range shellWordTexts(words[j]) {
			if shellCBodiesStepOptionHasC(r.text) {
				return true
			}
		}
	}
	return false
}

func shellCBodiesStepOptionHasC(o string) bool {
	return len(o) >= 2 && (o[0] == '-' || o[0] == '+') && o[1] != '-' && strings.IndexByte(o, 'c') > 0
}

func shellCBodiesStepWord(w shWord, j int) []shellBody {
	var out []shellBody
	for n, r := range shellWordTexts(w) {
		plain := plainShellText(r.text)
		if plain && r.known && (r.text[0] == '-' || r.text[0] == '+') {
			continue
		}
		out = append(out, shellBody{text: r.text, opaque: !r.known, at: []int{j}, candidate: plain, ansi: r.ansi && !r.known, decoded: n > 0})
	}
	return out
}

func plainShellText(t string) bool {
	return t != "" && !strings.ContainsAny(t, " \t\r\n;&|<>(){}`$'\"\\*?[#!=")
}

func readerWordName(t string) bool {
	if k := strings.LastIndexByte(t, '/'); k >= 0 {
		t = t[k+1:]
	}
	switch t {
	case "grep", "egrep", "fgrep", "cp", "find", "ln":
		return true
	}
	return slices.Contains(shellReaderWords, t)
}

func procRootPath(p string) bool {
	if p == "" || p[0] != '/' {
		return false
	}
	segs := strings.Split(strings.Trim(path.Clean(p), "/"), "/")
	if !cwdGlob(segs[0], "proc") {
		return false
	}
	if isGlobWord(segs[0]) {
		return true
	}
	return procRootPathStepSegs(segs)
}

func procRootPathStepSegs(segs []string) bool {
	switch len(segs) {
	case 1:
		return true
	case 2:
		return globPidSeg(segs[1])
	case 3:
		return globPidSeg(segs[1]) && procRootPathStepLink(segs[2])
	case 4:
		return procTaskSegs(segs)
	case 5:
		return procTaskSegs(segs) && (cwdGlob(segs[4], "cwd") || cwdGlob(segs[4], "root"))
	}
	return false
}

func procTaskSegs(segs []string) bool {
	return globPidSeg(segs[1]) && cwdGlob(segs[2], "task") && globDigits(segs[3])
}

func procRootPathStepLink(seg string) bool {
	return cwdGlob(seg, "task") || cwdGlob(seg, "root") || cwdGlob(seg, "cwd")
}

func shellGlobReadsProcEnviron(cmd string) bool {
	if !strings.Contains(cmd, "/") || isMetadataGlobCmd(foldPath(cmd)) {
		return false
	}
	return globLineReadsEnviron(cmd, 0)
}

func globLineReadsEnviron(cmd string, depth int) bool {
	hit := false
	forEachCommand(cmd, false, func(words []shWord, skip []bool, _, _ bool) {
		for k, w := range words {
			if hit || (skip != nil && skip[k]) {
				continue
			}
			hit = wordGlobReadsEnviron(w)
		}
		for _, b := range shellBodiesOf(words) {
			hit = hit || globLineStepBody(b, depth)
		}
	})
	return hit
}

func globLineStepBody(b shellBody, depth int) bool {
	switch {
	case b.over || (depth >= shellBodyMaxDepth && !b.opaque):
		return true
	case b.opaque:
		return false
	}
	return globLineReadsEnviron(b.text, depth+1)
}

func wordGlobReadsEnviron(w shWord) bool {
	f := foldPath(dequoteShellWord(w.text))
	if f == "" || f[0] != '/' || !strings.ContainsAny(f, "*?[{") || w.dollar {
		return false
	}
	alts := []string{f}
	if strings.IndexByte(f, '{') >= 0 {
		var truncated bool
		if alts, truncated = expandBracesT(f, 0); truncated {
			return wordGlobReadsEnvironStepTruncated(f)
		}
	}
	for _, a := range alts {
		if wordGlobReadsEnvironStepAlt(a) {
			return true
		}
	}
	return false
}

func wordGlobReadsEnvironStepTruncated(f string) bool {
	p := f[:strings.IndexByte(f, '{')]
	return strings.ContainsAny(p, "*?[") || strings.HasPrefix("/proc/", p) || strings.HasPrefix(p, "/proc")
}

func wordGlobReadsEnvironStepAlt(a string) bool {
	return a != "" && a[0] == '/' && globReadsEnviron(path.Clean(a))
}

type homeScan struct {
	splitRead                                               int
	splitAll                                                int
	splitCost                                               int
	budget                                                  *scanBudget
	bodyLeft                                                int
	seen                                                    map[bodyScanKey][]bodyRead
	vars                                                    map[string]safeVar
	taint                                                   *lineTaint
	closed                                                  *closedVarLine
	always, grep, cp, ln, find, rec, arch, sym, execw, home bool
	proc                                                    bool
	opaque                                                  bool
	tooLarge                                                bool
	dfArg                                                   bool
	dfEcho                                                  bool
	patternWord                                             bool
	posix                                                   bool
	homeKnown                                               bool
	pathWord                                                bool
	dollarAtText                                            bool
	openSubst                                               bool
}

var shellReaderWords = []string{"rg", "ripgrep", "rgrep", "ag", "ack", "tar", "bsdtar", "zip", "7z", "rsync", "xargs"}

func shellSearchesDataHome(cmd string) bool {
	return shellSearchesDataHomeFor(cmd, false)
}

type textScan struct {
	vars        []map[string]safeVar
	cmds        []listCommand
	next        int
	posix       bool
	ok          bool
	homeWritten bool
	searchOK    bool
	grepOK      bool
}

func bodyTextScan(text string) *textScan {
	if strings.Contains(text, "<<") {
		return nil
	}
	parsed := shellSplit(text, true)
	ts := &textScan{posix: true, cmds: splitCommands(parsed)}
	var written map[string]bool
	ts.vars, written = lineSafeVarsW(parsed)
	ts.homeWritten = written["HOME"]
	ts.searchOK = searchLineOK(parsed)
	return ts
}

func (ts *textScan) take(words []shWord) (prog string, vars map[string]safeVar) {
	if ts == nil || !ts.posix {
		return "", nil
	}
	idx := ts.next
	ts.next++
	prog = ts.program(words)
	if idx < len(ts.vars) && idx < len(ts.cmds) && sameWordTexts(ts.cmds[idx].words, words) {
		vars = ts.vars[idx]
	}
	return prog, vars
}

func (ts *textScan) program(words []shWord) string {
	if !ts.ok && !ts.grepOK {
		return ""
	}
	prog := textProgram(words)
	if !ts.ok && prog != "grep" {
		return ""
	}
	return prog
}

func (ts *textScan) viaSubstOnly(prog string) bool {
	return ts != nil && !ts.ok && ts.grepOK && prog == "grep"
}

func (ts *textScan) patternMarks(words []shWord, prog string) []bool {
	if !ts.viaSubstOnly(prog) {
		return nil
	}
	skip, _ := searchCommandParse(words)
	return skip
}

func sameWordTexts(a, b []shWord) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i].text != b[i].text {
			return false
		}
	}
	return true
}

func shellSearchesDataHomeFor(cmd string, posix bool) bool {
	return shellSearchesDataHomeForCwd(cmd, posix, "")
}

func shellSearchesDataHomeForCwd(cmd string, posix bool, payloadCwd string) bool {
	return shellSearchesDataHomeForCwdBudget(cmd, posix, payloadCwd, &scanBudget{})
}

type scanBudget struct {
	used int
	over bool
	hit  bool
}

func shellSearchesDataHomeForCwdBudget(cmd string, posix bool, payloadCwd string, b *scanBudget) bool {
	if shellSearchesDataHomeForms(cmd, posix, payloadCwd, b) {
		return true
	}
	return shellSearchesDataHomeBlanks(cmd, posix, payloadCwd, b)
}

func shellSearchesDataHomeForms(cmd string, posix bool, payloadCwd string, b *scanBudget) bool {
	if shellSearchesDataHomeLine(cmd, posix, payloadCwd, b) {
		return true
	}
	return posix && hasExtglobGroup(cmd) && shellSearchesDataHomeLine(extglobToStar(cmd), posix, payloadCwd, b)
}

func shellSearchesDataHomeLine(cmd string, posix bool, payloadCwd string, b *scanBudget) bool {
	if posix {
		if s, exact := continuationIsExact(cmd); exact {
			return scanExactContinuation(s, payloadCwd, b)
		}
		if rest, ok := heredocPairsRest(cmd); ok && scanExactContinuation(rest, payloadCwd, b) {
			return true
		}
		if c, ok := heredocCommitRest(cmd); ok && commitCwdPlain(payloadCwd) && heredocBodiesQuiet(cmd, payloadCwd, b) &&
			commitMessagesQuiet(c.msgs, payloadCwd, b) {
			return scanExactContinuation(c.rs, payloadCwd, b) || scanExactContinuation(c.rd, payloadCwd, b) ||
				shellSearchesDataHomeScan(pairsToBlanks(cmd), posix, payloadCwd, false, true, b) ||
				shellSearchesDataHomeScan(cmd, posix, payloadCwd, true, true, b) || textNamesProtected(stripLineContinuations(cmd))
		}
	}
	if shellSearchesDataHomeScan(cmd, posix, payloadCwd, false, true, b) {
		return true
	}
	if !posix || !strings.Contains(cmd, "\\\n") {
		return false
	}
	return shellSearchesDataHomeScan(cmd, posix, payloadCwd, true, true, b) || textNamesProtected(stripLineContinuations(cmd))
}

func scanExactContinuation(s, payloadCwd string, b *scanBudget) bool {
	return shellSearchesDataHomeScan(s, true, payloadCwd, false, true, b) || textNamesProtected(s)
}

const ScanTooLargeReason = "tamper protect: scan too large - a word of this command is too long for the " +
	"governance scan, so the command is blocked. Use shorter words or split the command into smaller commands."

func textNamesProtected(s string) bool {
	f0 := foldPath(s)
	f1 := canonPath(f0, true)
	return namesProtectedUnderSigmashake(f0) || namesProtectedUnderSigmashake(f1) || namesProtectedUnderSigmashake(cleanDotDot(f1, true))
}

func continuationIsExact(cmd string) (string, bool) {
	if !strings.Contains(cmd, "\\\n") || strings.ContainsAny(cmd, "#\r`") || strings.Contains(cmd, "<<") {
		return "", false
	}
	if strings.Contains(cmd, "'") && !pairsOutsideSingleQuotes(cmd) {
		return "", false
	}
	s := stripLineContinuations(cmd)
	if strings.Contains(s, "<<") {
		return "", false
	}
	return s, true
}

func pairsOutsideSingleQuotes(s string) bool {
	r := quoteReader{s: s}
	for i := 0; i < len(s); i++ {
		last, ok := r.step(i)
		if !ok {
			return false
		}
		i = last
	}
	return r.open == 0
}

type quoteReader struct {
	s    string
	open byte
}

func (r *quoteReader) step(i int) (last int, ok bool) {
	c := r.s[i]
	switch r.open {
	case '\'':
		if c == '\'' {
			r.open = 0
		}
		return i, c != '\\' || !pairAt(r.s, i)
	case '"':
		return r.stepDouble(i)
	}
	switch c {
	case '\\':
		return i + 1, true
	case '\'', '"':
		r.open = c
	case '$':
		return i, visibleAfter(r.s, i) != '\''
	}
	return i, true
}

func (r *quoteReader) stepDouble(i int) (last int, ok bool) {
	switch r.s[i] {
	case '\\':
		return i + 1, true
	case '"':
		r.open = 0
	case '$':
		next := visibleAfter(r.s, i)
		return i, next != '(' && next != '{' && next != '['
	}
	return i, true
}

func pairAt(s string, i int) bool {
	return s[i] == '\\' && i+1 < len(s) && s[i+1] == '\n'
}

func visibleAfter(s string, i int) byte {
	for j := i + 1; j < len(s); j++ {
		if pairAt(s, j) {
			j++
			continue
		}
		return s[j]
	}
	return 0
}

func shellSearchesDataHomeScan(cmd string, posix bool, payloadCwd string, strip, cut bool, b *scanBudget) bool {
	if b == nil {
		b = &scanBudget{}
	}
	var cwd cwdTracker
	cwd.seed(payloadCwd)
	if len(cmd) < 2 || (!strings.ContainsAny(cmd, "~$/\\") && !mentionsCd(cmd) && !cwd.needsScan(cmd)) {
		return false
	}
	sc := homeScan{budget: b}
	sc.posix = posix
	ts := &textScan{posix: posix}
	if posix {
		if cut {
			stripped, kept := stripDataHeredocsCwd(cmd, payloadCwd)
			if kept != "" && shellSearchesDataHomeScan(kept, posix, payloadCwd, strip, false, b) {
				return true
			}
			if stripped == cmd && heredocAltBlocks(cmd, kept, payloadCwd, strip, b) {
				return true
			}
			cmd = stripped
		}
		if strip {
			cmd = stripLineContinuations(cmd)
		}
		parsed := shellSplit(cmd, true)
		var written map[string]bool
		ts.cmds, ts.vars, written = lineVarsWithBodies(cmd, parsed)
		ts.homeWritten = written["HOME"]
		ts.ok = textLineOK(parsed)
		ts.searchOK = searchLineOK(parsed)
		ts.grepOK = ts.searchOK
	}
	df := dfExempt{cmd: cmd}
	sc.bodyLeft = bodyReadMax(cmd)
	scanHomeLine(&sc, &df, &cwd, ts, cmd, 0, false)
	found := (sc.home || sc.proc) && sc.reads()
	if sc.tooLarge && !sc.opaque && !found {
		b.hit = true
	}
	return sc.opaque || sc.tooLarge || found
}

func bodyReadMax(cmd string) int {
	return 32*len(cmd) + 4096
}

func scanHomeLine(sc *homeScan, df *dfExempt, cwd *cwdTracker, ts *textScan, cmd string, depth int, candidate bool) {
	posix := ts == nil || ts.posix
	outerTaint := sc.taint
	sc.taint = &lineTaint{text: cmd, parent: outerTaint}
	outerClosed := sc.closed
	sc.closed = &closedVarLine{text: cmd}
	defer func() { sc.taint, sc.closed = outerTaint, outerClosed }()
	forEachCommandFacts(cmd, posix, posix, func(cf cmdFacts) {
		scanHomeLineStepCommand(sc, df, cwd, ts, cf, depth, candidate)
	})
}

type scanHomeLineStepCmd struct {
	sc         *homeScan
	cwd        *cwdTracker
	ts         *textScan
	cf         cmdFacts
	c          scanCmd
	vars       map[string]safeVar
	bodies     []shellBody
	inBody     []bool
	quotePaths []bool
	depth      int
	splitStart []int
	lineOK     bool
	cdArgs     bool
	readerCmd  bool
	xargsPlain bool
	candidate  bool
}

func scanHomeLineStepCommand(sc *homeScan, df *dfExempt, cwd *cwdTracker, ts *textScan, cf cmdFacts, depth int, candidate bool) {
	h := newScanHomeLineStepCmd(sc, df, cwd, ts, cf, depth, candidate)
	for k, w := range cf.words {
		h.word(k, w)
	}
	cwd.vars = h.vars
	cwd.observe(cf.words)
	cwd.vars = nil
	h.markCwdReader()
	if len(h.bodies) > 0 {
		h.splitStart = make([]int, len(h.bodies))
	}
	for k, b := range h.bodies {
		h.body(k, b)
	}
}

func newScanHomeLineStepCmd(sc *homeScan, df *dfExempt, cwd *cwdTracker, ts *textScan, cf cmdFacts, depth int, candidate bool) *scanHomeLineStepCmd {
	words := cf.words
	h := &scanHomeLineStepCmd{sc: sc, cwd: cwd, ts: ts, cf: cf, depth: depth, candidate: candidate}
	h.c, h.vars = scanHomeLineStepScanCmd(df, cwd, ts, cf)
	h.bodies = scanHomeLineStepBodies(words, cf.skip)
	h.inBody = scanHomeLineStepInBody(len(words), h.bodies, depth)
	h.lineOK = ts != nil && ts.posix && ts.searchOK
	h.cdArgs = (cf.trusted || h.lineOK) && pureCd(words)
	h.readerCmd = commandHasReader(words)
	h.xargsPlain = h.readerCmd && !commandHasReaderBeyondXargs(words)
	h.quotePaths = quotedVarPathMask(words, cf.paths, cf.trusted, h.lineOK)
	return h
}

func scanHomeLineStepScanCmd(df *dfExempt, cwd *cwdTracker, ts *textScan, cf cmdFacts) (c scanCmd, vars map[string]safeVar) {
	words := cf.words
	dfArgs := df != nil && df.applies(words)
	prog, vars := ts.take(words)
	jqAt, awkAt := -1, -1
	if ts != nil && ts.posix && ts.ok {
		jqAt = jqProgramIndex(words)
		awkAt = awkProgramIndex(words)
	}
	if cwd.inHome() {
		prog, jqAt, awkAt = "", -1, -1
	}
	dfCmd, _ := dfStageName(words)
	c = scanCmd{words: words, skip: cf.skip, pat: ts.patternMarks(words, prog), substOnly: ts.viaSubstOnly(prog), prog: prog, stdinOnly: cf.stdinOnly, weak: cf.weak, dfArgs: dfArgs, dfCmd: dfCmd == "df", jqAt: jqAt, awkAt: awkAt}
	return c.withDroppedPatterns(), vars
}

func scanHomeLineStepBodies(words []shWord, skip []bool) []shellBody {
	if skip != nil {
		return nil
	}
	return shellBodiesOf(words)
}

func scanHomeLineStepInBody(n int, bodies []shellBody, depth int) []bool {
	inBody := make([]bool, n)
	if depth >= shellBodyMaxDepth {
		return inBody
	}
	for _, b := range bodies {
		if b.decoded {
			continue
		}
		for _, k := range b.at {
			inBody[k] = !b.opaque
		}
	}
	return inBody
}

func (h *scanHomeLineStepCmd) setVars() {
	h.sc.vars = h.vars
	h.sc.homeKnown = h.vars != nil && h.ts != nil && !h.ts.homeWritten
}

func (h *scanHomeLineStepCmd) pathWord(k int) bool {
	if k == 0 || !h.readerCmd {
		return false
	}
	if h.xargsPlain && h.closedVarOperand(k) {
		return false
	}
	return h.quotePaths == nil || (k < len(h.quotePaths) && h.quotePaths[k])
}

func (h *scanHomeLineStepCmd) word(k int, w shWord) {
	sc := h.sc
	sc.dollarAtText = h.dollarAtText(k, w)
	sc.openSubst = h.cf.substOpen && k == len(h.cf.words)-1
	if h.c.skipped(k) {
		h.setVars()
		sc.pathWord = false
		sc.scanSkipped(h.c, k)
		return
	}
	if h.inBody[k] || (h.cdArgs && k > 0 && bodyWord(w)) {
		return
	}
	h.setVars()
	sc.pathWord = h.pathWord(k)
	sc.scanCommandWord(h.c, k)
	if k > 0 {
		h.resolveWord(w)
	}
}

func (h *scanHomeLineStepCmd) dollarAtText(k int, w shWord) bool {
	if k == 0 || h.depth != 0 || !h.cf.trusted || !strings.Contains(w.text, "$@") || !onlyDollarAt(w) {
		return false
	}
	if textProgram(h.cf.words) != "grep" {
		return false
	}
	stand := slices.Clone(h.cf.words)
	for j, sw := range stand {
		if onlyDollarAt(sw) {
			stand[j] = shWord{text: "x", rop: sw.rop, fd: sw.fd}
		}
	}
	skip, _ := searchCommandParse(stand)
	return k < len(skip) && skip[k]
}

func onlyDollarAt(w shWord) bool {
	if !w.dollar || w.subst || w.split || w.glob || w.bslash {
		return false
	}
	if !wholeQuoted(w.text) || w.text[0] != '"' {
		return false
	}
	if strings.Trim(w.text[1:len(w.text)-1], "$@") == "" {
		return false
	}
	return dollarsAreAtOrText(w.text)
}

func dollarsAreAtOrText(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] == '$' && s[i+1:i+2] != "@" && !dollarIsText(s, i) {
			return false
		}
	}
	return true
}

func (h *scanHomeLineStepCmd) resolveWord(w shWord) {
	h.cwd.vars = h.vars
	paths, opaque := h.cwd.resolve(w)
	h.cwd.vars = nil
	if opaque {
		h.sc.home = true
	}
	for _, p := range paths {
		h.sc.markHome(p)
	}
}

func (h *scanHomeLineStepCmd) markCwdReader() {
	if h.cwdReaderExcused() {
		return
	}
	if h.cwd.atOrAboveHome() {
		h.sc.home = true
	}
	if h.cwd.atProcRoot() {
		h.sc.proc = true
	}
}

func (h *scanHomeLineStepCmd) cwdReaderExcused() bool {
	words := h.cf.words
	if h.idleWord() || h.assignOnly() {
		return true
	}
	hasPath := hasPathWord(readerPathMask(words, h.cf.paths, h.cf.trusted, h.lineOK, h.vars, h.cwd))
	return (h.cf.trusted && h.trustedExcused(hasPath)) || (h.lineOK && hasPath)
}

func (h *scanHomeLineStepCmd) idleWord() bool {
	words := h.cf.words
	return h.candidate && len(words) == 1 && !readerWordName(dequoteShellWord(words[0].text))
}

func (h *scanHomeLineStepCmd) assignOnly() bool {
	words := h.cf.words
	return h.lineOK && (assignmentsOnly(words) || pureCd(words))
}

func (h *scanHomeLineStepCmd) trustedExcused(hasPath bool) bool {
	words := h.cf.words
	return pureCd(words) || len(h.bodies) > 0 || hasPath || h.cf.stdinOnly || nonReaderStage(words)
}

func (h *scanHomeLineStepCmd) body(k int, b shellBody) {
	sc := h.sc
	start := sc.splitRead
	if b.src > 0 && b.src <= k {
		start = h.splitStart[b.src-1]
	}
	h.splitStart[k] = start
	switch {
	case h.depth >= shellBodyMaxDepth || b.over:
		sc.opaque = true
	case b.opaque:
		h.opaqueBody(b)
	default:
		end := sc.splitRead
		end = max(end, h.scanBody(b.text, b.candidate, start))
		if j := stripLineContinuations(b.text); j != b.text {
			end = max(end, h.scanBody(j, b.candidate, start))
		}
		sc.splitRead = end
	}
}

func (h *scanHomeLineStepCmd) scanBody(text string, candidate bool, start int) int {
	sc := h.sc
	sc.splitRead = start
	sc.vars = nil
	key := bodyScanKey{text: text, depth: h.depth + 1, candidate: candidate, cwd: h.cwd.stateKey(), state: sc.stateBits()}
	known := false
	for _, r := range sc.seen[key] {
		if sc.taint.answers(r.asks) {
			if sc.skipRead(start, r) {
				return sc.splitRead
			}
			known = true
			break
		}
	}
	if sc.bodyLeft -= len(text); sc.bodyLeft < 0 {
		sc.opaque = true
		return start
	}
	outer := sc.taint
	asks := []taintAsk{}
	sc.taint = &lineTaint{parent: outer, asks: &asks}
	inner := h.cwd.clone()
	cost := sc.splitCost
	scanHomeLine(sc, nil, &inner, bodyTextScan(text), text, h.depth+1, candidate)
	sc.taint = outer
	if sc.seen == nil {
		sc.seen = map[bodyScanKey][]bodyRead{}
	}
	if !known && len(sc.seen[key]) < bodySeenMax {
		sc.seen[key] = append(sc.seen[key], bodyRead{asks: asks, split: sc.splitRead - start, cost: sc.splitCost - cost})
	}
	return sc.splitRead
}

func (sc *homeScan) skipRead(start int, r bodyRead) bool {
	if sc.tooLarge {
		return true
	}
	if sc.budget == nil {
		sc.budget = &scanBudget{}
	}
	b := sc.budget
	switch {
	case r.cost == 0:
	case b.over:
		if b.used+r.cost > splitReadMax {
			return false
		}
		b.used += r.cost
	case start+r.split > splitReadFree:
		return false
	}
	sc.splitRead = start + r.split
	sc.splitCost += r.cost
	return true
}

const bodySeenMax = 4

type bodyRead struct {
	asks  []taintAsk
	split int
	cost  int
}

type bodyScanKey struct {
	text      string
	depth     int
	cwd       string
	candidate bool
	state     uint8
}

func (sc *homeScan) stateBits() uint8 {
	var bits uint8
	for i, f := range [...]bool{sc.posix, sc.homeKnown, sc.dfArg, sc.dfEcho, sc.patternWord, sc.pathWord, sc.openSubst} {
		if f {
			bits |= 1 << i
		}
	}
	return bits
}

func (h *scanHomeLineStepCmd) opaqueBody(b shellBody) {
	if h.cwd.atOrAboveHome() || slices.ContainsFunc(h.cwd.dirs, cwdInProc) {
		h.sc.opaque = true
	}
	if b.ansi && ansiBodyHasReader(b.text) {
		h.sc.opaque = true
	}
}

func assignmentsOnly(words []shWord) bool {
	if len(words) == 0 {
		return false
	}
	for _, w := range words {
		if !plainAssignment(w) || w.subst {
			return false
		}
	}
	return true
}

func commandHasReader(words []shWord) bool {
	for _, w := range words {
		if bodyWord(w) && readerWordName(dequoteShellWord(w.text)) {
			return true
		}
	}
	return false
}

func commandHasReaderBeyondXargs(words []shWord) bool {
	at, ok := xargsPlainChild(words)
	if !ok {
		return commandHasReader(words)
	}
	rest := slices.Clone(words)
	rest[at] = shWord{text: "x"}
	return commandHasReader(rest)
}

func xargsPlainChild(words []shWord) (xargsAt int, ok bool) {
	xargsAt = xargsIndex(words)
	if xargsAt < 0 {
		return 0, false
	}
	i, optsOK := xargsOptionsEnd(words, xargsAt+1)
	if !optsOK || i >= len(words) || !literalWord(words[i]) {
		return 0, false
	}
	return xargsAt, true
}

func xargsIndex(words []shWord) int {
	for k, w := range words {
		if bodyWord(w) && progBase(dequoteShellWord(w.text)) == "xargs" {
			return k
		}
	}
	return -1
}

func xargsOptionsEnd(words []shWord, i int) (int, bool) {
	for i < len(words) && literalWord(words[i]) && strings.HasPrefix(words[i].text, "-") && words[i].text != "-" {
		t := words[i].text
		if t == "--" {
			return i + 1, true
		}
		if strings.HasPrefix(t, "--") {
			return 0, false
		}
		next, optOK := xargsShortOption(words, i)
		if !optOK {
			return 0, false
		}
		i = next
	}
	return i, true
}

func xargsShortOption(words []shWord, i int) (next int, ok bool) {
	t := words[i].text
	for j := 1; j < len(t); j++ {
		switch t[j] {
		case 'a':
			return 0, false
		case 'n', 'I', 'P', 'd', 'L', 's', 'E':
			if j < len(t)-1 {
				return i + 1, true
			}
			if i+1 >= len(words) || !literalWord(words[i+1]) {
				return 0, false
			}
			return i + 2, true
		case 'i', 'l', 'e':
			return i + 1, true
		}
	}
	return i + 1, true
}

func quotedVarPathMask(words []shWord, paths []bool, trusted, lineOK bool) []bool {
	if paths != nil {
		return paths
	}
	if !trusted && !lineOK {
		return nil
	}
	stand := slices.Clone(words)
	for k, w := range stand {
		if !literalWord(w) {
			stand[k] = shWord{text: "x", rop: w.rop, fd: w.fd}
		}
	}
	_, p := searchCommandParse(stand)
	if p == nil {
		p = gitGrepPathMask(words, stand)
	}
	return p
}

func pureCd(words []shWord) bool {
	if len(words) == 0 {
		return false
	}
	switch cdWordName(words[0], true) {
	case "cd", "pushd", "popd":
	default:
		return false
	}
	for _, w := range words {
		if w.subst {
			return false
		}
	}
	return true
}

func tameBraceWord(w shWord) bool {
	if tameBraceWordStepFlags(w) || tameBraceWordStepText(w.text) {
		return false
	}
	tmpl, tame := braceTameTemplate(w.text)
	return tame && strings.Contains(tmpl, braceSlot)
}

func tameBraceWordStepFlags(w shWord) bool {
	return w.brk || w.dollar || w.subst || w.split || w.bslash
}

func tameBraceWordStepText(t string) bool {
	return t == "" || t[0] == '-' || t[0] == '{' || strings.ContainsAny(t, "*?[\\'\"`")
}

func braceTamePathMask(words []shWord, mask []bool, trusted bool) []bool {
	return readerPathMask(words, mask, trusted, false, nil, nil)
}

func readerPathMask(words []shWord, mask []bool, trusted, lineOK bool, vars map[string]safeVar, cwd *cwdTracker) []bool {
	if mask != nil || !(trusted || lineOK) {
		return mask
	}
	stand := slices.Clone(words)
	found := false
	for k := 1; k < len(words); k++ {
		if standInWord(words[k], vars, cwd) {
			stand[k] = shWord{text: "x", rop: words[k].rop, fd: words[k].fd}
			found = true
		}
	}
	if !found {
		return mask
	}
	_, paths := searchCommandParse(stand)
	return paths
}

func standInWord(w shWord, vars map[string]safeVar, cwd *cwdTracker) bool {
	if w.brk || literalWord(w) {
		return false
	}
	if tameBraceWord(w) {
		return true
	}
	text, known, ok := standInWordStepValue(w, vars)
	if !ok {
		return false
	}
	return standInWordStepText(text, known, cwd)
}

func standInWordStepValue(w shWord, vars map[string]safeVar) (text string, known, ok bool) {
	if w.dollar && !w.subst && vars != nil {
		r, rok := expandWordVars(w.text, vars, false, true)
		if !rok || r.unresolved || r.val == "" {
			return "", false, false
		}
		return r.val, true, true
	}
	if standInWordStepOpaque(w) {
		return "", false, false
	}
	return w.text, false, true
}

func standInWordStepOpaque(w shWord) bool {
	return w.dollar || w.subst || w.split || w.bslash || strings.ContainsAny(w.text, "'\"")
}

func standInWordStepText(text string, known bool, cwd *cwdTracker) bool {
	if text[0] == '-' {
		return false
	}
	if !strings.ContainsAny(text, "*?[{") {
		return known
	}
	if text[0] == '/' || text[0] == '~' {
		return false
	}
	if known && tameBraceWord(shWord{text: text}) {
		return true
	}
	if cwd == nil || !strings.ContainsAny(text, "*?[") {
		return false
	}
	return !globWordReaches(cwd.dirs, text)
}

func globWordReaches(dirs []string, text string) bool {
	alts, truncated := globWordReachesStepAlts(foldPath(text))
	if truncated || globWordReachesStepUnsafe(alts) {
		return true
	}
	for _, d := range dirs {
		for _, a := range alts {
			if globWordReachesStepPath(path.Join(d, a)) {
				return true
			}
		}
	}
	return false
}

func globWordReachesStepAlts(f string) (alts []string, truncated bool) {
	if strings.IndexByte(f, '{') < 0 {
		return []string{f}, false
	}
	return expandBracesT(f, 0)
}

func globWordReachesStepUnsafe(alts []string) bool {
	for _, a := range alts {
		if a == "" || strings.IndexByte("/~-$", a[0]) >= 0 || strings.Contains(a, "**") {
			return true
		}
		if slices.Contains(strings.Split(a, "/"), "..") {
			return true
		}
	}
	return false
}

func globWordReachesStepPath(p string) bool {
	if procRootPath(p) {
		return true
	}
	segs := strings.Split(p, "/")
	for _, anchor := range dataHomeAnchors() {
		if globWordReachesStepAnchor(segs, anchor) {
			return true
		}
	}
	return false
}

func globWordReachesStepAnchor(segs []string, anchor string) bool {
	target := strings.Split(strings.TrimRight(foldPath(anchor), "/"), "/")
	for n := 1; n <= len(target); n++ {
		if (len(segs) == n || n == len(target) && len(segs) > n) && segsStartTarget(segs[:n], "", target[:n]) {
			return true
		}
	}
	return false
}

func hasPathWord(mask []bool) bool {
	return slices.Contains(mask, true)
}

func nonReaderStage(words []shWord) bool {
	if len(words) == 0 || !literalWord(words[0]) {
		return false
	}
	if !slices.Contains(probeCommands, words[0].text) && !slices.Contains(filterStagePrograms(), words[0].text) {
		return false
	}
	for _, w := range words {
		if !literalWord(w) {
			return false
		}
	}
	return true
}

type scanCmd struct {
	words     []shWord
	skip      []bool
	pat       []bool
	prog      string
	jqAt      int
	awkAt     int
	dropped   []shWord
	substOnly bool
	stdinOnly bool
	weak      bool
	dfArgs    bool
	dfCmd     bool
}

func (c scanCmd) skipped(k int) bool {
	return c.skip != nil && c.skip[k]
}

func (sc *homeScan) scanCommandWord(c scanCmd, k int) {
	if dropped, ok := c.dropPatternEscapes(k); ok {
		sc.scanNamesDataHome(starEscapesPlain(c.words[k]))
		c = dropped
	}
	w := c.words[k]
	switch {
	case k == 0 && c.stdinOnly:
	case k == c.jqAt:
		sc.dfArg = false
		sc.scanJqProgram(w)
	case k == c.awkAt:
		sc.dfArg = false
		sc.scanAwkProgram(w)
	case sc.posix && escapedSpecial(w):
	case sc.scanTextArg(c, k):
	default:
		sc.dfArg = c.dfArgs && k > 0
		sc.dfEcho = c.dfCmd && k > 0
		sc.scanWord(w)
		sc.dfEcho = false
	}
}

func (sc *homeScan) scanTextArg(c scanCmd, k int) bool {
	return c.prog != "" && k > 0 && (c.escapedBackslashPattern(k) || (c.splitSafe(k) && sc.scanTextWord(c.prog, c.words[k])))
}

func (c scanCmd) splitSafe(k int) bool {
	return !c.substOnly || !strings.ContainsAny(dequoteShellWord(c.words[k].text), " \t\r\n")
}

func (c scanCmd) escapedBackslashPattern(k int) bool {
	return c.pat != nil && c.pat[k] && backslashOnlyWord(c.words[k])
}

func backslashOnlyWord(w shWord) bool {
	if !plainQuotedWord(w) {
		return false
	}
	v := dequoteShellWord(w.text)
	return v != "" && strings.Trim(v, `\`) == ""
}

func (sc *homeScan) scanSkipped(c scanCmd, k int) {
	if !c.weak {
		return
	}
	sc.patternWord, sc.dfArg = true, false
	if !sc.scanTextArg(c, k) {
		sc.scanWord(c.words[k])
	}
	sc.patternWord = false
}

func (sc *homeScan) markHome(tok string) {
	if procRootPath(tok) {
		sc.proc = true
	}
	switch {
	case sc.home:
	case sc.patternWord && strings.Trim(tok, "/") == "":
	case sc.dfArg:
		sc.home = tokenIsInDataHome(tok)
	default:
		sc.home = tokenIsDataHomeOrAncestor(tok) || globTokenReachesDataHome(tok) || (sc.dfEcho && tokenIsInDataHome(tok))
	}
}

func globTokenReachesDataHome(tok string) bool {
	tok = cwdPosixAbs(tok)
	if tok == "" || (tok[0] != '~' && tok[0] != '$' && tok[0] != '/') || !strings.ContainsAny(tok, "*?[") {
		return false
	}
	home, _ := headAltReaches(tok)
	return home
}

func (sc *homeScan) reads() bool {
	return sc.always || (sc.grep && sc.rec) || (sc.cp && (sc.rec || sc.arch)) || (sc.ln && sc.sym) || (sc.find && sc.execw)
}

func (sc *homeScan) forms(text string) {
	sc.formsOne(text)
	if d := dequoteShellWord(text); d != text {
		sc.formsOne(d)
	}
	if hasExtglobGroup(text) {
		sc.formsOne(extglobToStar(text))
	}
}

func (sc *homeScan) formsOne(text string) {
	f0 := foldPath(text)
	sc.tokens(f0)
	f1 := canonPath(f0, true)
	if f1 != f0 {
		sc.tokens(f1)
	}
	if f2 := cleanDotDot(f1, true); f2 != f1 {
		sc.tokens(f2)
	}
}

func (sc *homeScan) braceItems(f string) {
	alts, truncated := expandBracesT(f, 0)
	for _, a := range alts {
		sc.forms(a)
	}
	if truncated {
		home, proc := braceTruncatedHomeProc(f)
		sc.home = sc.home || home
		sc.proc = sc.proc || proc
	}
}

func (sc *homeScan) scanWord(w shWord) {
	w = sc.literalBackslashes(w)
	if w.dollar && !w.subst && sc.scanWordStepVars(w) {
		return
	}
	if w.dollar {
		sc.scanUnknownValue(w)
	}
	sc.forms(w.text)
	if strings.IndexByte(w.text, '{') >= 0 {
		sc.braceItems(foldPath(dequoteShellWord(w.text)))
	}
	if w.dollar && !sc.dollarAtText && multiExpansion(w.text) {
		sc.home = true
	}
	if w.split {
		sc.scanWordStepSplit(w.text)
	}
}

func (sc *homeScan) scanWordStepVars(w shWord) bool {
	if text, ok := sc.resolveVars(w.text); ok {
		sc.forms(text)
		if strings.IndexByte(text, '{') >= 0 {
			sc.braceItems(foldPath(text))
		}
		return true
	}
	for _, a := range braceFirstAltsHome(w.text, sc.vars, sc.homeKnown) {
		sc.forms(a)
	}
	if braceFirstOpaque(w.text) {
		sc.home = true
		sc.proc = true
	}
	return false
}

func (sc *homeScan) scanWordStepSplit(t string) {
	if sc.budget == nil {
		sc.budget = &scanBudget{}
	}
	if sc.tooLarge {
		return
	}
	b := sc.budget
	costly := 0
	for j := 1; j < len(t); j++ {
		if splitCostlyByte(t[j]) {
			costly++
		}
	}
	for i := 1; i < len(t); i++ {
		c := t[i]
		if c == '/' || c == '~' || c == '$' {
			n := len(t) - i
			cost := n + splitCostlyWeight*costly
			sc.splitRead += n
			sc.splitAll += n
			sc.splitCost += cost
			if sc.splitRead > splitReadFree || sc.splitAll > splitAllMax {
				b.over = true
			}
			if b.over {
				if b.used += cost; b.used > splitReadMax {
					sc.tooLarge = true
					return
				}
			}
			sc.formsOne(t[i:])
		}
		if splitCostlyByte(c) {
			costly--
		}
	}
}

func splitCostlyByte(c byte) bool {
	return c == '$' || c == '%' || tokenDelimiter(c)
}

const splitReadFree = 1 << 16

const splitCostlyWeight = 16

const splitReadMax = 1 << 22

const splitAllMax = 16 * splitReadFree

func (sc *homeScan) scanUnknownValue(w shWord) {
	r, quoted, ok := sc.scanUnknownValueStepRead(w)
	if !ok {
		return
	}
	switch {
	case r.unresolved:
		sc.forms(r.val)
		if r.lead {
			sc.scanUnknownValueStepLead(r, quoted)
		} else {
			home, proc := headReachesDataHome(r.val[:r.headAt])
			sc.home = sc.home || home
			sc.proc = sc.proc || proc
		}
	case r.opaque:
		sc.forms(r.val)
		if strings.IndexByte(r.val, '{') >= 0 {
			sc.braceItems(foldPath(r.val))
		}
	}
}

func (sc *homeScan) scanUnknownValueStepWanted(w shWord) bool {
	return w.text != "" && (w.text[0] == '~' || w.text[0] == '/' || sc.pathWord)
}

func (sc *homeScan) scanUnknownValueStepRead(w shWord) (r wordVars, quoted, ok bool) {
	if !sc.scanUnknownValueStepWanted(w) {
		return r, false, false
	}
	vars := sc.vars
	if vars == nil {
		vars = map[string]safeVar{}
	}
	r, ok = expandWordVarsOpts(w.text, vars, sc.homeKnown, true, wordVarsOpts{loose: true, openSubst: sc.openSubst})
	quoted = strings.ContainsAny(w.text, "'\"")
	if !ok || !(r.opaque || r.unresolved || quoted) {
		return r, quoted, false
	}
	return r, quoted, true
}

func (sc *homeScan) scanUnknownValueStepLead(r wordVars, quoted bool) {
	tail := r.val[r.tailAt:]
	if (quoted || r.opaque || tail != "") && leadTailReachesDataHome(tail) {
		sc.home = true
	}
	if r.unk == 1 && r.name != "" && r.val == "" && sc.taint.has(r.name) {
		sc.home = true
	}
}

type dfExempt struct {
	cmd         string
	known, safe bool
}

func (d *dfExempt) applies(words []shWord) bool {
	if !isDfCommand(words) {
		return false
	}
	if !d.known {
		d.safe, d.known = dfLineOK(d.cmd), true
	}
	return d.safe
}

func isDfCommand(words []shWord) bool {
	if len(words) == 0 || dequoteShellWord(words[0].text) != "df" {
		return false
	}
	for i, w := range words {
		if !literalWord(w) || (i > 0 && !dfWordSafe(dequoteShellWord(w.text))) {
			return false
		}
	}
	return true
}

func dfWordSafe(t string) bool {
	if strings.HasPrefix(t, "-") {
		return dfOptionSafe(t)
	}
	return dfPathWord(t)
}

func dfPathWord(t string) bool {
	if t != "" && t[0] == '~' && t != "~" && !strings.HasPrefix(t, "~/") {
		return false
	}
	for i := 0; i < len(t); i++ {
		if tokenDelimiter(t[i]) {
			return false
		}
	}
	for seg := range strings.SplitSeq(t, "/") {
		if seg == "." || seg == ".." {
			return false
		}
	}
	return true
}

const dfShortFlags = "aHhiklmP"

func dfLongFlags() []string {
	return []string{"--all", "--human-readable", "--si", "--inodes", "--kilobytes", "--local", "--portability", "--print-type", "--sync", "--no-sync", "--total"}
}

func dfOutputFields() []string {
	return []string{"source", "fstype", "itotal", "iused", "iavail", "ipcent", "size", "used", "avail", "pcent", "target"}
}

func dfOptionSafe(t string) bool {
	if dfOutputEchoesPath(t) {
		return false
	}
	if !strings.HasPrefix(t, "--") {
		return len(t) > 1 && strings.Trim(t[1:], dfShortFlags) == ""
	}
	name, list, hasList := strings.Cut(t, "=")
	if len(name) >= 3 && strings.HasPrefix("--output", name) {
		return hasList && dfFieldsSafe(list)
	}
	return !hasList && slices.Contains(dfLongFlags(), name)
}

func dfFieldsSafe(list string) bool {
	for f := range strings.SplitSeq(list, ",") {
		if !slices.Contains(dfOutputFields(), f) {
			return false
		}
	}
	return true
}

func dfOutputEchoesPath(w string) bool {
	name, list, hasList := strings.Cut(w, "=")
	if len(name) < 3 || !strings.HasPrefix("--output", name) {
		return false
	}
	if !hasList {
		return true
	}
	for f := range strings.SplitSeq(list, ",") {
		if strings.EqualFold(f, "file") {
			return true
		}
	}
	return false
}

func dfLineOK(cmd string) bool {
	if !redirectsAreHarmless(cmd) && !redirectsOutsideDfPipelines(cmd) {
		return false
	}
	parsed := shellSplit(strings.TrimRight(cmd, " \t\r\n"), true)
	atStart := true
	for _, w := range parsed {
		if w.brk {
			if strings.ContainsAny(w.op, "()") {
				return false
			}
			atStart = true
			continue
		}
		if (atStart && !literalWord(w)) || dfShadowWord(dequoteShellWord(w.text)) {
			return false
		}
		atStart = false
	}
	return !dfLineReplacesDf(parsed) && !dfLineFeedsArgs(cmd, parsed)
}

func progName(t string) string {
	b := strings.ToLower(t[strings.LastIndexAny(t, `/\`)+1:])
	return strings.TrimSuffix(b, ".exe")
}

func dfWriterNames() []string {
	return []string{"cp", "mv", "ln", "install", "tee", "dd", "rsync", "sponge", "curl", "wget"}
}

func dfLineReplacesDf(parsed []shWord) bool {
	start, writer := true, false
	for _, w := range parsed {
		if w.brk {
			start, writer = true, false
			continue
		}
		t := dequoteShellWord(w.text)
		if writer && !literalWord(w) {
			return true
		}
		if !(start && t == "df") && dfNamedPath(t) {
			return true
		}
		if slices.Contains(dfWriterNames(), progName(t)) {
			writer = true
		}
		start = false
	}
	return false
}

func dfLineFeedsArgs(cmd string, parsed []shWord) bool {
	if dfLineGroupsCommands(parsed) || dfPipeOverNewline(cmd, parsed) {
		return true
	}
	for _, c := range splitAtBreaks(parsed, false) {
		if dfCommandFeedsArgs(c) {
			return true
		}
	}
	return dfPipelinesFeedArgs(parsed)
}

func dfPipeOverNewline(cmd string, parsed []shWord) bool {
	if !strings.ContainsAny(strings.TrimRight(cmd, " \t\r\n"), "\r\n") {
		return false
	}
	for _, w := range parsed {
		if w.brk && strings.Contains(w.op, "|") && w.op != "||" {
			return true
		}
	}
	return false
}

func splitAtBreaks(parsed []shWord, pipelines bool) [][]shWord {
	var out [][]shWord
	start := 0
	for i := 0; i <= len(parsed); i++ {
		if i < len(parsed) && (!parsed[i].brk || (pipelines && (parsed[i].op == "|" || parsed[i].op == "|&"))) {
			continue
		}
		if i > start {
			out = append(out, parsed[start:i])
		}
		start = i + 1
	}
	return out
}

func dfArgsWords() []string {
	return []string{"xargs", "parallel", "read", "mapfile", "readarray", "busybox"}
}

func dfAwkNames() []string {
	return []string{"awk", "gawk", "mawk", "nawk"}
}

func dfCodeRunner(p string) bool {
	if strings.HasPrefix(p, "python") || strings.HasPrefix(p, "perl") {
		return true
	}
	return slices.Contains([]string{"sh", "bash", "rbash", "zsh", "dash", "ksh", "mksh", "yash", "fish", "csh", "tcsh",
		"ruby", "node", "nodejs", "php", "lua", "tclsh", "bun", "deno", "osascript", "pwsh", "powershell"}, p)
}

func dfCommandFeedsArgs(words []shWord) bool {
	for i, w := range words {
		if w.subst && strings.Contains(strings.ToLower(w.text), "df") {
			return true
		}
		p := progName(dequoteShellWord(w.text))
		switch {
		case slices.Contains(dfArgsWords(), p):
			return true
		case slices.Contains(dfAwkNames(), p):
			if !dfAwkSafe(words[i+1:]) {
				return true
			}
		case dfCodeRunner(p):
			if !dfRunsScriptFile(words[i+1:]) {
				return true
			}
		}
	}
	return false
}

func dfAwkSafe(rest []shWord) bool {
	value := false
	for _, w := range rest {
		if value {
			value = false
			continue
		}
		ok, takesValue := dfAwkWordSafe(dequoteShellWord(w.text))
		if !ok {
			return false
		}
		value = takesValue
	}
	return true
}

func dfAwkWordSafe(t string) (ok, takesValue bool) {
	if t == "-F" || t == "-v" {
		return true, true
	}
	if strings.HasPrefix(t, "-F") || strings.HasPrefix(t, "-v") || t == "--" {
		return true, false
	}
	if strings.HasPrefix(t, "-") || strings.ContainsAny(t, "|>@") {
		return false, false
	}
	return !strings.Contains(t, "system") && !strings.Contains(t, "getline"), false
}

func dfRunsScriptFile(rest []shWord) bool {
	for _, w := range rest {
		if w.rop != "" || w.fd {
			continue
		}
		t := dequoteShellWord(w.text)
		return literalWord(w) && t != "" && t[0] != '-' && t[0] != '+' &&
			t != "/dev/stdin" && !strings.HasPrefix(t, "/dev/fd/") && !strings.HasPrefix(t, "/proc/")
	}
	return false
}

func dfStageName(words []shWord) (string, []shWord) {
	for i, w := range words {
		if w.rop != "" || w.fd {
			continue
		}
		t := dequoteShellWord(w.text)
		if dfAssignWord(t) {
			continue
		}
		return progName(t), words[i+1:]
	}
	return "", nil
}

func dfAssignWord(t string) bool {
	name, _, ok := strings.Cut(t, "=")
	name = strings.TrimSuffix(name, "+")
	if !ok || name == "" || (name[0] >= '0' && name[0] <= '9') {
		return false
	}
	return strings.Trim(name, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789_") == ""
}

func dfPipelinesFeedArgs(parsed []shWord) bool {
	writes, other := false, false
	for _, p := range splitAtBreaks(parsed, true) {
		stages := splitAtBreaks(p, false)
		if !slices.ContainsFunc(stages, dfIsDfStage) {
			other = other || !dfQuietPipeline(stages)
			continue
		}
		ok, w := dfFilterPipeline(stages)
		if !ok {
			return true
		}
		writes = writes || w
	}
	return writes && other
}

func dfIsDfStage(s []shWord) bool {
	name, _ := dfStageName(s)
	return name == "df"
}

func dfQuietPipeline(stages [][]shWord) bool {
	for _, s := range stages {
		if !dfQuietCommand(s) {
			return false
		}
	}
	return true
}

func dfFilterPipeline(stages [][]shWord) (ok, writes bool) {
	for _, s := range stages {
		sok, w := dfFilterStage(s)
		if !sok {
			return false, false
		}
		writes = writes || w
	}
	return true, writes
}

func dfQuietCommand(s []shWord) bool {
	name, _ := dfStageName(s)
	return slices.Contains([]string{"", "cd", "echo", "printf", "date", "pwd", "true", ":"}, name)
}

func dfFilterStage(s []shWord) (ok, writes bool) {
	name, args := dfStageName(s)
	switch {
	case slices.Contains(dfPlainFilters(), name):
		return true, false
	case slices.Contains(dfAwkNames(), name):
		return dfAwkSafe(args), false
	case name == "rg":
		return !slices.ContainsFunc(args, dfPreWord), false
	case name == "sort":
		return dfSortStage(args)
	case name == "uniq":
		return true, dfUniqWrites(args)
	}
	return name == "tee", name == "tee"
}

func dfPlainFilters() []string {
	return []string{"df", "grep", "egrep", "fgrep", "cut", "head", "tail", "wc", "column", "tr", "cat", "nl"}
}

func dfPreWord(w shWord) bool {
	return strings.HasPrefix(dequoteShellWord(w.text), "--pre")
}

func dfSortStage(args []shWord) (ok, writes bool) {
	for _, w := range args {
		t := dequoteShellWord(w.text)
		if strings.HasPrefix(t, "--c") {
			return false, false
		}
		writes = writes || dfSortWritesWord(t)
	}
	return true, writes
}

func dfSortWritesWord(t string) bool {
	if strings.HasPrefix(t, "--") {
		return strings.HasPrefix(t, "--o")
	}
	return len(t) > 1 && t[0] == '-' && strings.Contains(t, "o")
}

func dfUniqWrites(args []shWord) bool {
	n := 0
	for _, w := range args {
		if w.rop == "" && !w.fd && !strings.HasPrefix(dequoteShellWord(w.text), "-") {
			n++
		}
	}
	return n >= 2
}

func dfShadowWords() []string {
	return []string{"alias", "unalias", "function", "eval", "source", ".", "builtin", "enable", "hash", "export", "declare", "typeset", "trap"}
}

func dfShadowWord(t string) bool {
	for _, p := range []string{"PATH=", "PATH+=", "path=", "path+=", "path["} {
		if strings.HasPrefix(t, p) {
			return true
		}
	}
	for _, s := range dfShadowWords() {
		if t == s {
			return true
		}
	}
	return false
}

func redirectsAreHarmless(cmd string) bool {
	for i := 0; i < len(cmd); i++ {
		if (cmd[i] == '<' || cmd[i] == '>') && !harmlessRedirect(cmd, i) {
			return false
		}
	}
	return true
}

func redirectsOutsideDfPipelines(cmd string) bool {
	if strings.IndexByte(cmd, '<') >= 0 {
		return false
	}
	cmd = strings.TrimRight(cmd, " \t\r\n")
	if strings.ContainsAny(cmd, "\r\n") {
		return false
	}
	parsed := shellSplit(cmd, true)
	if dfLineGroupsCommands(parsed) {
		return false
	}
	return rawFileOutputSigns(cmd) <= acceptedFileOutputSigns(parsed)
}

func dfLineGroupsCommands(parsed []shWord) bool {
	for _, w := range parsed {
		if w.brk {
			continue
		}
		switch dequoteShellWord(w.text) {
		case "exec", "{", "}", "do", "done", "then", "fi", "else", "elif", "esac", "for", "while", "until", "if", "case", "select", "coproc":
			return true
		}
	}
	return false
}

func rawFileOutputSigns(cmd string) int {
	n := 0
	for i := 0; i < len(cmd); i++ {
		if cmd[i] == '>' && !harmlessRedirect(cmd, i) {
			n++
		}
	}
	return n
}

func acceptedFileOutputSigns(parsed []shWord) int {
	total := 0
	for i := 0; i < len(parsed); {
		j := i
		for j < len(parsed) && (!parsed[j].brk || parsed[j].op == "|" || parsed[j].op == "|&") {
			j++
		}
		total += pipelineFileOutputSigns(parsed[i:j])
		i = j + 1
	}
	return total
}

func pipelineFileOutputSigns(pipe []shWord) int {
	signs := 0
	for _, w := range pipe {
		if w.brk {
			continue
		}
		if w.subst || dequoteShellWord(w.text) == "df" {
			return 0
		}
		if dequoteShellWord(w.text) != "/dev/null" && strings.Contains(w.rop, ">") {
			if dfNamedTarget(w) {
				return 0
			}
			signs += strings.Count(w.rop, ">")
		}
	}
	return signs
}

func dfNamedTarget(w shWord) bool {
	if w.glob || w.dollar || w.subst || w.bslash {
		return true
	}
	return dfNamedPath(dequoteShellWord(w.text))
}

func dfNamedPath(t string) bool {
	b := strings.ToLower(t[strings.LastIndexAny(t, `/\=:`)+1:])
	return b == "df" || strings.HasPrefix(b, "df.")
}

func harmlessRedirect(cmd string, i int) bool {
	if cmd[i] == '<' {
		return false
	}
	rest := cmd[i+1:]
	if strings.HasPrefix(rest, "&") {
		rest = rest[1:]
		n := 0
		for n < len(rest) && (rest[n] == '-' || (rest[n] >= '0' && rest[n] <= '9')) {
			n++
		}
		return n > 0 && redirectWordEnd(rest[n:])
	}
	rest = strings.TrimLeft(rest, " \t")
	return strings.HasPrefix(rest, "/dev/null") && redirectWordEnd(rest[len("/dev/null"):])
}

func redirectWordEnd(s string) bool {
	return s == "" || strings.IndexByte(" \t\r\n;|&)", s[0]) >= 0
}

func multiExpansion(w string) bool {
	var q byte
	for i := 0; i < len(w); i++ {
		c := w[i]
		if q == '\'' {
			if c == '\'' {
				q = 0
			}
			continue
		}
		switch c {
		case '\'':
			q = c
		case '\\':
			i++
		case '$':
			if multiDollarAt(w, i) {
				return true
			}
		case '[':
			if multiBracketAt(w, i) {
				return true
			}
		}
	}
	return false
}

func multiDollarAt(w string, i int) bool {
	if i+1 >= len(w) {
		return false
	}
	switch w[i+1] {
	case '@', '*', '=':
		return true
	case '{':
		return i+2 < len(w) && (w[i+2] == '=' || w[i+2] == '(')
	}
	return false
}

func multiBracketAt(w string, i int) bool {
	return i+2 < len(w) && (w[i+1] == '@' || w[i+1] == '*') && w[i+2] == ']'
}

func (sc *homeScan) tokens(s string) {
	start := -1
	var br bracketTracker
	for i := 0; i <= len(s); i++ {
		if i < len(s) && (!tokenDelimiter(s[i]) || (bracketKeeps(s[i]) && br.inside())) {
			br.feed(s, i)
			if start < 0 {
				start = i
			}
			continue
		}
		br.reset()
		if start < 0 {
			continue
		}
		tok := s[start:i]
		start = -1
		sc.tokensStepToken(tok)
	}
}

func (sc *homeScan) token(tok string) {
	if tok[0] == '-' {
		sc.optionToken(tok)
		return
	}
	sc.nameToken(tok)
	sc.markHome(tok)
}

func (sc *homeScan) optionToken(tok string) {
	if strings.HasPrefix(tok, "--") {
		switch tok {
		case "--recursive", "--dereference-recursive":
			sc.rec = true
		case "--archive":
			sc.arch = true
		case "--symbolic":
			sc.sym = true
		}
		return
	}
	for j := 1; j < len(tok); j++ {
		switch tok[j] {
		case 'r', 'R':
			sc.rec = true
		case 'a':
			sc.arch = true
		case 's':
			sc.sym = true
		}
	}
	switch tok {
	case "-exec", "-execdir", "-ok", "-okdir":
		sc.execw = true
	}
}

func (sc *homeScan) nameToken(tok string) {
	name := tok
	if k := strings.LastIndexByte(name, '/'); k >= 0 {
		name = name[k+1:]
	}
	switch name {
	case "recurse":
		sc.rec = true
	case "grep", "egrep", "fgrep":
		sc.grep = true
	case "cp":
		sc.cp = true
	case "ln":
		sc.ln = true
	case "find":
		sc.find = true
	default:
		for _, w := range shellReaderWords {
			if name == w {
				sc.always = true
			}
		}
	}
}

func (sc *homeScan) tokensStepToken(tok string) {
	if tok[0] == '-' {
		sc.tokensStepOption(tok)
		return
	}
	sc.tokensStepName(tok)
	sc.markHome(tok)
}

func (sc *homeScan) tokensStepOption(tok string) {
	if strings.HasPrefix(tok, "--") {
		switch tok {
		case "--recursive", "--dereference-recursive":
			sc.rec = true
		case "--archive":
			sc.arch = true
		case "--symbolic":
			sc.sym = true
		}
		return
	}
	for j := 1; j < len(tok); j++ {
		switch tok[j] {
		case 'r', 'R':
			sc.rec = true
		case 'a':
			sc.arch = true
		case 's':
			sc.sym = true
		}
	}
	switch tok {
	case "-exec", "-execdir", "-ok", "-okdir":
		sc.execw = true
	}
}

func (sc *homeScan) tokensStepName(tok string) {
	name := tok
	if k := strings.LastIndexByte(name, '/'); k >= 0 {
		name = name[k+1:]
	}
	switch name {
	case "recurse":
		sc.rec = true
	case "grep", "egrep", "fgrep":
		sc.grep = true
	case "cp":
		sc.cp = true
	case "ln":
		sc.ln = true
	case "find":
		sc.find = true
	default:
		if slices.Contains(shellReaderWords, name) {
			sc.always = true
		}
	}
}

func stripLineContinuations(s string) string {
	if !strings.Contains(s, "\\\n") {
		return s
	}
	out := make([]byte, 0, len(s))
	run := 0
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c == '\\' {
			run++
			out = append(out, c)
			continue
		}
		if c == '\n' && run%2 == 1 {
			out = out[:len(out)-1]
			run = 0
			continue
		}
		run = 0
		out = append(out, c)
	}
	return string(out)
}
