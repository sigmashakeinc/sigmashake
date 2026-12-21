package goengine

import (
	"sort"
	"strings"
	"sync/atomic"
)

func asciiLower(s string) string {
	for i := 0; i < len(s); i++ {
		if c := s[i]; c >= 'A' && c <= 'Z' {
			b := []byte(s)
			for ; i < len(b); i++ {
				if c := b[i]; c >= 'A' && c <= 'Z' {
					b[i] = c + 'a' - 'A'
				}
			}
			return string(b)
		}
	}
	return s
}

func checkHardBlocksPsAlt(tool, cmd, path, cwd string, ruleWriteEnforcement bool, b *scanBudget) (HardBlockCode, bool) {
	texts := psAltTexts(tool, cmd)
	if u := psUnescape(tool, cmd); u != cmd {
		texts = append(texts, psAltTexts(tool, u)...)
	}
	for _, t := range texts {
		if code, floorOnly := checkHardBlocksDetailText(tool, t, path, cwd, ruleWriteEnforcement, b); code != HardBlockAllow {
			return code, floorOnly
		}
	}
	return HardBlockAllow, false
}

func psAltTexts(tool, cmd string) []string {
	if !isShellTool(tool) {
		return nil
	}
	return append(psAltTexts0(tool, cmd), psT13Texts(tool, cmd)...)
}

func psAltTexts0(tool, cmd string) []string {
	if (!psPathMayHaveCall(cmd) && strings.IndexByte(cmd, '@') < 0) || !isShellTool(tool) {
		return nil
	}
	out, bases := psPathReadings(cmd)
	for i, b := range bases {
		if i == 1 && b == bases[0] {
			break
		}
		if t, ok := psSplatText(b); ok {
			out = append(out, t)
		}
	}
	return out
}

func psPathReadings(cmd string) ([]string, [2]string) {
	var out []string
	bases := [2]string{cmd, cmd}
	if t, ok := psPathTextPlain(cmd); ok {
		out = append(out, t)
		bases = [2]string{t, t}
	}
	if t, ok := psPathText(cmd); ok {
		if t != bases[0] {
			out = append(out, t)
		}
		bases[1] = t
	}
	return out, bases
}

var psCombineMarkers = []string{
	"[io.path]::combine(", "[system.io.path]::combine(", "[io.path]::join(", "[system.io.path]::join(",
}

type pcFrame struct {
	open     int
	prodEnd  int
	blankEnd int
	nbAt     int
	start    int
	prevPath int
	kind     byte
	silent   bool
	prod     bool
	pend     bool
	any      bool
	dollar   bool
}

type pcState struct {
	s, ls          string
	out            []byte
	st             []pcFrame
	strip          []int
	curPath        int
	rewrites       int
	steps          int
	pipeMissAt     int
	pfLen, pfE     int
	pvE, pvWs, pvK int
	pvSet, pvOK    bool
	dq             bool
}

const psPipeWordMax = 1024

var psPathStepsTotal atomic.Int64

func psPathText(s string) (string, bool) {
	r, ok, _ := psPathTextRun(s)
	return r, ok
}

func psPathTextRun(s string) (string, bool, int) { return psPathTextMode(s, true) }

func psPathTextPlain(s string) (string, bool) {
	r, ok, _ := psPathTextMode(s, false)
	return r, ok
}

func psPathTextMode(s string, dq bool) (string, bool, int) {
	if !psPathMayHaveCall(s) {
		return s, false, 0
	}
	ls := asciiLower(s)
	p := pcState{s: s, ls: ls, dq: dq, out: make([]byte, 0, len(s)), curPath: -1, pfLen: -1}
	for i := 0; i < len(s); {
		n := p.step(i)
		p.steps += n - i + 1
		i = n
	}
	for len(p.st) > 0 {
		p.pop()
	}
	p.steps += len(p.out)
	psPathStepsTotal.Add(int64(p.steps))
	if p.rewrites == 0 {
		return s, false, p.steps
	}
	if len(p.strip) == 0 {
		return string(p.out), true, p.steps
	}
	sort.Ints(p.strip)
	res := make([]byte, 0, len(p.out))
	k := 0
	for i, c := range p.out {
		if k < len(p.strip) && p.strip[k] == i {
			k++
			continue
		}
		res = append(res, c)
	}
	return string(res), true, p.steps
}

func psPathMayHaveCall(s string) bool {
	for i := 0; i < len(s); i++ {
		switch s[i] | 0x20 {
		case 'j':
			if hasFoldPrefix(s[i:], "join(") || hasFoldPrefix(s[i:], "join-path") {
				return true
			}
		case 'c':
			if hasFoldPrefix(s[i:], "combine(") {
				return true
			}
		}
	}
	return false
}

func hasFoldPrefix(s, p string) bool {
	if len(s) < len(p) {
		return false
	}
	for i := 0; i < len(p); i++ {
		if c := s[i]; c != p[i] && (c < 'A' || c > 'Z' || c+'a'-'A' != p[i]) {
			return false
		}
	}
	return true
}

func (p *pcState) top() byte {
	if len(p.st) == 0 {
		return 0
	}
	return p.st[len(p.st)-1].kind
}

func (p *pcState) pathKind() byte {
	if p.curPath < 0 {
		return 0
	}
	return p.st[p.curPath].kind
}

func (p *pcState) sep() {
	if len(p.st) == 0 {
		return
	}
	f := &p.st[len(p.st)-1]
	if f.kind != 'j' {
		return
	}
	if f.pend && f.any {
		p.out = append(p.out, '/')
	}
	f.pend, f.any = false, true
}

func (p *pcState) pop() {
	f := p.st[len(p.st)-1]
	p.st = p.st[:len(p.st)-1]
	if f.kind == 'p' || f.kind == 'd' {
		return
	}
	p.curPath = f.prevPath
	p.rewrites++
	p.child(f.start)
}

func (p *pcState) child(cs int) {
	if len(p.st) == 0 {
		return
	}
	g := &p.st[len(p.st)-1]
	if g.kind != 'p' || g.silent {
		return
	}
	g.prod = p.blankPrefix(g, cs)
	g.prodEnd = len(p.out)
}

func (p *pcState) blankPrefix(g *pcFrame, cs int) bool {
	if g.nbAt >= 0 && g.nbAt < cs {
		return false
	}
	if cs <= g.blankEnd {
		return true
	}
	for k := g.blankEnd; k < cs; k++ {
		p.steps++
		if c := p.out[k]; c != ' ' && c != '\t' {
			g.nbAt, g.blankEnd = k, k
			return false
		}
	}
	g.blankEnd = cs
	return true
}

func onlyBlanks(b []byte) bool {
	for _, c := range b {
		if c != ' ' && c != '\t' {
			return false
		}
	}
	return true
}

func psQuoteEnd(s string, i int) int {
	q := s[i]
	for k := i + 1; k < len(s); k++ {
		switch {
		case q == '"' && s[k] == '`':
			k++
		case s[k] == q:
			return k
		}
	}
	return -1
}

func (p *pcState) step(i int) int {
	if p.top() == 'd' {
		return p.dqStep(i)
	}
	c := p.s[i]
	if n, ok := p.stepStructure(i, c); ok {
		return n
	}
	if n, ok := p.stepSeparator(i, c); ok {
		return n
	}
	if n, ok := p.stepMark(i, c); ok {
		return n
	}
	p.sep()
	p.out = append(p.out, c)
	return i + 1
}

func (p *pcState) stepStructure(i int, c byte) (int, bool) {
	switch c {
	case '\'', '"':
		return p.quoted(i), true
	case '[':
		return p.combineAt(i)
	case '(':
		return p.openGroup(i), true
	case ')':
		return p.close(i), true
	}
	return 0, false
}

func (p *pcState) stepSeparator(i int, c byte) (int, bool) {
	switch c {
	case ',':
		return p.comma(i)
	case ';', '|', '&', '\n', '\r', '}':
		return p.terminator(i, c)
	case ' ', '\t':
		return p.blank(i)
	}
	return 0, false
}

func (p *pcState) stepMark(i int, c byte) (int, bool) {
	switch c {
	case '+':
		return i + 1, p.pathKind() != 0
	case 'j', 'J':
		return i + len("join-path"), p.joinPathAt(i)
	case '-':
		n := p.optionEnd(i)
		return n, n > i
	}
	return 0, false
}

func (p *pcState) combineAt(i int) (int, bool) {
	for _, m := range psCombineMarkers {
		if strings.HasPrefix(p.ls[i:], m) {
			p.sep()
			p.st = append(p.st, pcFrame{kind: 'c', start: len(p.out), prevPath: p.curPath})
			p.curPath = len(p.st) - 1
			return i + len(m), true
		}
	}
	return 0, false
}

func (p *pcState) openGroup(i int) int {
	p.sep()
	if p.pathKind() != 0 {
		p.st = append(p.st, pcFrame{kind: 'p', open: len(p.out), silent: true, nbAt: -1})
		return i + 1
	}
	p.st = append(p.st, pcFrame{kind: 'p', open: len(p.out), blankEnd: len(p.out) + 1, nbAt: -1})
	p.out = append(p.out, '(')
	return i + 1
}

func (p *pcState) comma(i int) (int, bool) {
	switch p.top() {
	case 'c':
		p.out = append(p.out, '/')
		return i + 1, true
	case 'j':
		p.st[len(p.st)-1].pend = true
		return i + 1, true
	}
	return 0, false
}

func (p *pcState) terminator(i int, c byte) (int, bool) {
	if p.top() != 'j' {
		return 0, false
	}
	if c == '|' && p.pipeMissAt != i+1 {
		if n, ok := p.pipedJoinAt(i); ok {
			return n, true
		}
		p.pipeMissAt = i + 1
	}
	p.pop()
	return i, true
}

func (p *pcState) blank(i int) (int, bool) {
	switch {
	case p.pathKind() == 'c':
		return i + 1, true
	case p.pathKind() == 'j' && p.top() == 'j':
		p.st[len(p.st)-1].pend = true
		return i + 1, true
	}
	return 0, false
}

func (p *pcState) quoted(i int) int {
	s := p.s
	if p.dq && s[i] == '"' && p.pathKind() == 0 {
		p.st = append(p.st, pcFrame{kind: 'd'})
		p.out = append(p.out, '"')
		return i + 1
	}
	e := psQuoteEnd(s, i)
	if p.pathKind() == 0 {
		if e < 0 {
			e = len(s) - 1
		}
		p.out = append(p.out, s[i:e+1]...)
		return e + 1
	}
	p.sep()
	if e < 0 {
		p.out = append(p.out, s[i+1:]...)
		return len(s)
	}
	p.out = append(p.out, s[i+1:e]...)
	return e + 1
}

func (p *pcState) dqStep(i int) int {
	s := p.s
	for k := i; k < len(s); k++ {
		switch {
		case s[k] == '`':
			k++
		case s[k] == '"':
			p.out = append(p.out, s[i:k+1]...)
			p.st = p.st[:len(p.st)-1]
			return k + 1
		case s[k] == '$' && k+1 < len(s) && s[k+1] == '(':
			p.out = append(p.out, s[i:k+2]...)
			p.st = append(p.st, pcFrame{kind: 'p', open: len(p.out) - 1, blankEnd: len(p.out), nbAt: -1, dollar: true})
			return k + 2
		}
	}
	p.out = append(p.out, s[i:]...)
	return len(s)
}

func (p *pcState) joinPathAt(i int) bool {
	const w = "join-path"
	if !strings.HasPrefix(p.ls[i:], w) || i+len(w) >= len(p.s) || (p.s[i+len(w)] != ' ' && p.s[i+len(w)] != '\t') {
		return false
	}
	if i > 0 {
		switch b := p.ls[i-1]; {
		case isIdentChar(b), b == '-', b == '.', b == '$', b == ':':
			return false
		}
	}
	p.sep()
	start, piped := p.pipeFed()
	p.st = append(p.st, pcFrame{kind: 'j', start: start, prevPath: p.curPath, pend: piped, any: piped})
	p.curPath = len(p.st) - 1
	return true
}

func (p *pcState) pipeFed() (int, bool) {
	o := p.out
	ws, k, ok := p.pipeValue()
	if !ok || ws < p.outFloor() {
		return len(o), false
	}
	p.steps += k - ws
	p.out = o[:dropQuotes(o, ws, k)]
	p.pfLen, p.pvSet = -1, false
	if n := len(p.st); n > 0 {
		if g := &p.st[n-1]; g.kind == 'p' {
			if g.blankEnd > ws {
				g.blankEnd = ws
			}
			if g.nbAt >= ws {
				g.nbAt = -1
			}
		}
	}
	return ws, true
}

func (p *pcState) blankRunStart() int {
	o := p.out
	e := p.pfE
	switch {
	case p.pfLen == len(o):
	case p.pfLen >= 0 && p.pfLen < len(o) && onlyBlanks(o[p.pfLen:]):
		p.steps += len(o) - p.pfLen
	default:
		e = blanksBack(o, len(o))
		p.steps += len(o) - e
	}
	p.pfLen, p.pfE = len(o), e
	return e
}

func (p *pcState) pipeValue() (ws, k int, ok bool) {
	e := p.blankRunStart()
	if p.pvSet && p.pvE == e {
		return p.pvWs, p.pvK, p.pvOK
	}
	p.pvSet, p.pvE, p.pvWs, p.pvK, p.pvOK = true, e, 0, 0, false
	o := p.out
	if e == 0 || o[e-1] != '|' {
		return 0, 0, false
	}
	k = blanksBack(o, e-1)
	p.steps += e - 1 - k
	ws = k
	for ws > 0 && k-ws <= psPipeWordMax && !pipeWordStop(o[ws-1]) {
		ws--
		p.steps++
	}
	if ws == k || k-ws > psPipeWordMax {
		return 0, 0, false
	}
	p.pvWs, p.pvK, p.pvOK = ws, k, true
	return ws, k, true
}

func pipeWordStop(c byte) bool {
	switch c {
	case ' ', '\t', '(', ';', '&', '\n', '\r', '}':
		return true
	}
	return false
}

func blanksBack(o []byte, k int) int {
	for k > 0 && (o[k-1] == ' ' || o[k-1] == '\t') {
		k--
	}
	return k
}

func dropQuotes(o []byte, from, to int) int {
	n := from
	for _, c := range o[from:to] {
		if c != '\'' && c != '"' {
			o[n] = c
			n++
		}
	}
	return n
}

func (p *pcState) outFloor() int {
	n := len(p.st)
	if n == 0 {
		return 0
	}
	f := p.st[n-1]
	switch {
	case f.kind != 'p':
		return f.start
	case f.silent:
		return f.open
	}
	return f.open + 1
}

func (p *pcState) pipedJoinAt(i int) (int, bool) {
	const w = "join-path"
	q := skipSpaces(p.ls, i+1)
	p.steps += q - i
	if !strings.HasPrefix(p.ls[q:], w) || q+len(w) >= len(p.s) || (p.s[q+len(w)] != ' ' && p.s[q+len(w)] != '\t') {
		return 0, false
	}
	p.st[len(p.st)-1].pend = true
	return q + len(w), true
}

func (p *pcState) optionEnd(i int) int {
	if p.top() != 'j' {
		return i
	}
	f := p.st[len(p.st)-1]
	if f.any && !f.pend {
		return i
	}
	s := p.s
	k := i + 1
	for k < len(s) && isLetter(s[k]) {
		k++
	}
	if k == i+1 {
		return i
	}
	if k < len(s) && s[k] == ':' {
		k++
	}
	return k
}

func isLetter(c byte) bool { return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') }

func (p *pcState) close(i int) int {
	for len(p.st) > 0 {
		f := &p.st[len(p.st)-1]
		switch f.kind {
		case 'c':
			p.pop()
			return i + 1
		case 'j':
			p.pop()
		default:
			g := *f
			p.st = p.st[:len(p.st)-1]
			if g.silent {
				return i + 1
			}
			if g.prod && onlyBlanks(p.out[g.prodEnd:]) {
				p.strip = append(p.strip, g.open)
				if g.dollar {
					p.strip = append(p.strip, g.open-1)
				}
				p.child(g.open)
				p.rewrites++
				return i + 1
			}
			p.out = append(p.out, ')')
			return i + 1
		}
	}
	p.out = append(p.out, ')')
	return i + 1
}

func psSplatVerb(w string) bool {
	name, _ := psRulesParam(progBase(strings.TrimLeft(w, "(&.")))
	return name != ""
}

func psSplatWord(w string) bool {
	if len(w) < 2 || w[0] != '@' {
		return false
	}
	c := w[1]
	return c == '_' || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
}

func psSplatsDownload(f string) bool {
	for _, p := range splitPipePieces(f) {
		verb := false
		for _, w := range pieceWords(f[p.start:p.end]) {
			if verb && psSplatWord(w) {
				return true
			}
			verb = verb || psSplatVerb(w)
		}
	}
	return false
}

type psKV struct {
	kind int
	val  string
	open bool
}

func psOutputKeyKind(name string) int {
	if len(name) < 4 {
		return 0
	}
	switch {
	case strings.HasPrefix("outfile", name):
		return 1
	case strings.HasPrefix("destination", name), strings.HasPrefix("destinationpath", name):
		return 2
	}
	return 0
}

func psKeyValueOpen(f string, j int) (string, int, bool, bool) {
	k := j
	for k < len(f) && strings.IndexByte("'\"] \t", f[k]) >= 0 {
		k++
	}
	if k >= len(f) || (f[k] != '=' && f[k] != ',') {
		return "", 0, false, false
	}
	k = skipSpaces(f, k+1)
	if k >= len(f) {
		return "", 0, false, false
	}
	switch f[k] {
	case '\'', '"':
		v, end, ok := psQuotedValue(f, k)
		return v, end, ok, psQuotedOpen(f, k, v, end)
	case '(':
		v, end, ok := psParenValue(f, k)
		return v, end, ok, true
	}
	v, end, ok := psBareValue(f, k)
	return v, end, ok, true
}

func psQuotedOpen(f string, k int, v string, end int) bool {
	if f[k] == '"' && strings.ContainsAny(v, "$`") {
		return true
	}
	if end >= len(f) {
		return false
	}
	n := skipSpaces(f, end)
	return n < len(f) && strings.IndexByte(";,)}|&#\r\n", f[n]) < 0
}

func psQuotedValue(f string, k int) (string, int, bool) {
	e := strings.IndexByte(f[k+1:], f[k])
	if e < 0 {
		return f[k+1:], len(f), len(f[k+1:]) > 0
	}
	return f[k+1 : k+1+e], k + 2 + e, e > 0
}

func psParenValue(f string, k int) (string, int, bool) {
	depth := 0
	for e := k; e < len(f); e++ {
		switch f[e] {
		case '(':
			depth++
		case ')':
			if depth--; depth == 0 {
				return f[k : e+1], e + 1, true
			}
		}
	}
	return f[k:], len(f), true
}

func psBareValue(f string, k int) (string, int, bool) {
	e := k
	for e < len(f) && strings.IndexByte(" \t\r\n;}|),", f[e]) < 0 {
		e++
	}
	return f[k:e], e, e > k
}

func psPathKeyOpen(f string) bool {
	if !strings.Contains(f, "path") {
		return false
	}
	for i := 0; i < len(f); {
		name, j := psKeyWordAt(f, i)
		if name == "path" && psValueOpenAt(f, j) {
			return true
		}
		i = j
	}
	return false
}

func psKeyWordAt(f string, i int) (string, int) {
	if c := f[i]; c < 'a' || c > 'z' || (i > 0 && isIdentChar(f[i-1])) {
		return "", i + 1
	}
	j := i
	for j < len(f) && isIdentChar(f[j]) {
		j++
	}
	return f[i:j], j
}

func psValueOpenAt(f string, j int) bool {
	_, _, ok, open := psKeyValueOpen(f, j)
	return ok && open
}

func psOutputKeyValues(f string) []psKV {
	var out []psKV
	for i := 0; i < len(f); {
		c := f[i]
		if c < 'a' || c > 'z' || (i > 0 && isIdentChar(f[i-1])) {
			i++
			continue
		}
		j := i
		for j < len(f) && isIdentChar(f[j]) {
			j++
		}
		kind := psOutputKeyKind(f[i:j])
		if kind == 0 {
			i = j
			continue
		}
		v, end, ok, open := psKeyValueOpen(f, j)
		if !ok {
			i = j
			continue
		}
		out = append(out, psKV{kind, v, open})
		i = end
	}
	return out
}

func psSplatQuote(v string) string {
	if !strings.ContainsAny(v, " \t;&|<>()") {
		return v
	}
	return "\"" + strings.ReplaceAll(v, "\"", "'") + "\""
}

func psSplatText(s string) (string, bool) {
	if strings.IndexByte(s, '@') < 0 {
		return "", false
	}
	f := foldPath(s)
	if !psSplatKeyMayApply(f) || !psSplatsDownload(f) {
		return "", false
	}
	kvs := psOutputKeyValues(f)
	pathOpen := psPathKeyOpen(f)
	if len(kvs) == 0 && !pathOpen {
		return "", false
	}
	body := psSplatBody(f, kvs, pathOpen)
	return body, body != ""
}

func psSplatBody(f string, kvs []psKV, pathOpen bool) string {
	var b strings.Builder
	open := psSplatPieces(&b, kvs) || pathOpen
	if open && psNamesTarget(f) {
		b.WriteString(psSplatOpenPiece)
	}
	return b.String()
}

func psSplatKeyMayApply(f string) bool {
	return strings.Contains(f, "outf") || strings.Contains(f, "dest") || strings.Contains(f, "path")
}

func psNamesTarget(f string) bool {
	if psNamesTargetForm(f) {
		return true
	}
	c := canonPath(f, true)
	return c != f && psNamesTargetForm(c)
}

func psNamesTargetForm(f string) bool {
	return dataHomeNameIndex(f) >= 0 || namesRulesPiece(f) || psGlobNamesTarget(f)
}

func psGlobNamesTarget(f string) bool {
	if !strings.ContainsAny(f, "*?[") {
		return false
	}
	words := strings.FieldsFunc(f, func(r rune) bool {
		return r < ' ' || strings.ContainsRune(" \"'=;,(){}@|&<>`", r)
	})
	for _, w := range words {
		if isGlobWord(w) && sortTempGlobHit(w) {
			return true
		}
	}
	return false
}

func psSplatPieces(b *strings.Builder, kvs []psKV) bool {
	open := false
	for _, kv := range kvs {
		open = open || kv.open
		q := psSplatQuote(kv.val)
		switch kv.kind {
		case 1:
			b.WriteString("iwr -OutFile " + q + "\n")
		case 2:
			b.WriteString("sbt -Destination " + q + "\nexpand-archive -DestinationPath " + q + "\n")
		}
	}
	return open
}

const psSplatOpenPiece = "iwr -OutFile .sigmashake/rules/a.rules\n"
