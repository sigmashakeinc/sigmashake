package goengine

import "strings"

const psItemMax = 1024

const psItemEdits = 128

const psItemAddMax = 4096

const psEnvHomeMax = 128

const psChainMax = 2048

const psSubexprMax = 512

func psT13Texts(tool, cmd string) []string {
	var out []string
	cur := cmd
	for _, step := range [...]func(string) (string, bool){psEnvHomeText, psFoldLiterals, psJoinFormText, psPipeItemText} {
		next, ok := step(cur)
		if !ok || next == cur {
			continue
		}
		out = append(out, next)
		out = append(out, psAltTexts0(tool, next)...)
		cur = next
	}
	return out
}

func psIsQuote(c byte) bool { return c == '\'' || c == '"' }

func psQuoteStep(s string, i int, q byte) (int, byte) {
	switch {
	case s[i] == '`' && q == '"':
		return i + 1, q
	case s[i] == q:
		return i, 0
	}
	return i, q
}

func psPieceAt(s string, i int, seps string) (string, int) {
	c := s[i]
	if psIsQuote(c) {
		e := strings.IndexByte(s[i+1:], c)
		if e < 0 {
			return s[i+1:], len(s)
		}
		return s[i+1 : i+1+e], i + e + 2
	}
	if strings.IndexByte(seps, c) >= 0 {
		return "", i + 1
	}
	j := i
	for j < len(s) && strings.IndexByte(seps, s[j]) < 0 {
		j++
	}
	return s[i:j], j
}

func hasFold(s, sub string) bool {
	n := len(sub)
	for i := 0; i+n <= len(s); i++ {
		j := 0
		for ; j < n; j++ {
			c := s[i+j]
			if c >= 'A' && c <= 'Z' {
				c += 'a' - 'A'
			}
			if c != sub[j] {
				break
			}
		}
		if j == n {
			return true
		}
	}
	return false
}

const psEnvHomeRepl = "$HOME/.sigmashake"

const psEnvHomeKey = "env:sigmashake_home"

func psEnvHomeAt(s string, j int) (start, end int, ok bool) {
	end = j + len(psEnvHomeKey)
	switch {
	case j >= 1 && s[j-1] == '$' && (end >= len(s) || !isIdentChar(s[end])):
		return j - 1, end, true
	case j >= 2 && s[j-2] == '$' && s[j-1] == '{' && end < len(s) && s[end] == '}':
		return j - 2, end + 1, true
	}
	return 0, 0, false
}

func psEnvHomeText(s string) (string, bool) {
	if !hasFold(s, psEnvHomeKey) {
		return "", false
	}
	ls := asciiLower(s)
	var b strings.Builder
	last, places := 0, 0
	for from := 0; from < len(ls); {
		j := strings.Index(ls[from:], psEnvHomeKey)
		if j < 0 {
			break
		}
		j += from
		from = j + len(psEnvHomeKey)
		if start, end, ok := psEnvHomeAt(s, j); ok {
			if places++; places > psEnvHomeMax {
				return psSplatOpenPiece, true
			}
			b.WriteString(s[last:start])
			b.WriteString(psEnvHomeRepl)
			last = end
		}
	}
	if places == 0 {
		return "", false
	}
	b.WriteString(s[last:])
	return b.String(), true
}

func prevNonBlank(s string, i int) int {
	for i--; i >= 0; i-- {
		if s[i] != ' ' && s[i] != '\t' {
			return i
		}
	}
	return -1
}

func psPlusNearQuote(s string, i int) bool {
	if p := prevNonBlank(s, i); p >= 0 && psIsQuote(s[p]) {
		return true
	}
	n := skipSpaces(s, i+1)
	return n < len(s) && psIsQuote(s[n])
}

func psSubexprNearQuote(s string, i int) bool {
	if i+1 >= len(s) || s[i+1] != '(' {
		return false
	}
	n := skipSpaces(s, i+2)
	return n < len(s) && psIsQuote(s[n])
}

func psMayFold(s string) bool {
	for i := 0; i < len(s); i++ {
		if (s[i] == '+' && psPlusNearQuote(s, i)) || (s[i] == '$' && psSubexprNearQuote(s, i)) {
			return true
		}
	}
	return false
}

func psQuotedLiteral(s string, k, limit int) (body string, next int, ok bool) {
	if k >= limit || !psIsQuote(s[k]) {
		return "", 0, false
	}
	q := s[k]
	e := strings.IndexByte(s[k+1:limit], q)
	if e < 0 {
		return "", 0, false
	}
	body, next = s[k+1:k+1+e], k+2+e
	if strings.ContainsAny(body, "\"`$\r\n") || (next < len(s) && s[next] == q) {
		return "", 0, false
	}
	return body, next, true
}

func psLiteralSubexpr(s string, i int) (lit string, end int, ok bool) {
	limit := min(len(s), i+psSubexprMax)
	var b strings.Builder
	k := skipSpaces(s, i)
	for {
		body, next, ok := psQuotedLiteral(s, k, limit)
		if !ok {
			return "", 0, false
		}
		b.WriteString(body)
		k = skipSpaces(s, next)
		if k >= limit {
			return "", 0, false
		}
		switch s[k] {
		case ')':
			return b.String(), k + 1, true
		case '+':
			k = skipSpaces(s, k+1)
		default:
			return "", 0, false
		}
	}
}

func psPlusJoinable(out []byte, s string, i int) bool {
	p := len(out) - 1
	for p >= 0 && (out[p] == ' ' || out[p] == '\t') {
		p--
	}
	if p < 0 || strings.IndexByte("(,=;|{+[\n\r", out[p]) >= 0 {
		return false
	}
	n := skipSpaces(s, i+1)
	return n < len(s) && strings.IndexByte("),=;|}+]\n\r", s[n]) < 0
}

type psFold struct {
	s       string
	b       []byte
	q       byte
	changed bool
}

func (f *psFold) subexpr(i int, quoted bool) (int, bool) {
	if i+1 >= len(f.s) || f.s[i+1] != '(' {
		return 0, false
	}
	lit, end, ok := psLiteralSubexpr(f.s, i+2)
	if !ok {
		return 0, false
	}
	if quoted {
		f.b = append(append(append(f.b, '"'), lit...), '"')
	} else {
		f.b = append(f.b, lit...)
	}
	f.changed = true
	return end, true
}

func (f *psFold) inQuote(i int) int {
	c := f.s[i]
	switch {
	case c == '`' && f.q == '"' && i+1 < len(f.s):
		f.b = append(f.b, c, f.s[i+1])
		return i + 1
	case c == '$' && f.q == '"':
		if end, ok := f.subexpr(i, false); ok {
			return end - 1
		}
	case c == f.q:
		f.q = 0
	}
	f.b = append(f.b, c)
	return i
}

func (f *psFold) outside(i int) int {
	c := f.s[i]
	switch {
	case psIsQuote(c):
		f.q = c
	case c == '$':
		if end, ok := f.subexpr(i, true); ok {
			return end - 1
		}
	case c == '+' && psPlusJoinable(f.b, f.s, i):
		return f.plus(i)
	}
	f.b = append(f.b, c)
	return i
}

func (f *psFold) plus(i int) int {
	for len(f.b) > 0 && (f.b[len(f.b)-1] == ' ' || f.b[len(f.b)-1] == '\t') {
		f.b = f.b[:len(f.b)-1]
	}
	j := skipSpaces(f.s, i+1)
	f.changed = true
	k := len(f.b) - 1
	if end, ok := f.bareQuoted(k, j); ok {
		return end
	}
	if k < 0 || !psIsQuote(f.b[k]) || !psIsQuote(f.s[j]) {
		return j - 1
	}
	if f.s[j] == f.b[k] {
		f.b, f.q = f.b[:k], f.s[j]
		return j
	}
	if end, ok := f.mixedQuote(k, j); ok {
		return end
	}
	return j - 1
}

func (f *psFold) bareQuoted(k, j int) (int, bool) {
	if k < 0 || psIsQuote(f.b[k]) || !psIsQuote(f.s[j]) {
		return 0, false
	}
	body, next, ok := psQuotedLiteral(f.s, j, len(f.s))
	if !ok || (body != "" && isIdentChar(f.b[k]) && isIdentChar(body[0])) {
		return 0, false
	}
	f.b = append(f.b, body...)
	return next - 1, true
}

func (f *psFold) mixedQuote(k, j int) (int, bool) {
	e := strings.IndexByte(f.s[j+1:], f.s[j])
	if e < 0 {
		return 0, false
	}
	body, qa := f.s[j+1:j+1+e], f.b[k]
	if strings.IndexByte(body, qa) >= 0 || (qa == '"' && strings.ContainsAny(body, "$`")) {
		return 0, false
	}
	f.b = append(append(f.b[:k], body...), qa)
	return j + 1 + e, true
}

func psFoldLiterals(s string) (string, bool) {
	if !psMayFold(s) {
		return "", false
	}
	f := &psFold{s: s, b: make([]byte, 0, len(s))}
	for i := 0; i < len(s); i++ {
		if f.q != 0 {
			i = f.inQuote(i)
		} else {
			i = f.outside(i)
		}
	}
	if !f.changed {
		return "", false
	}
	return psUnparen(string(f.b)), true
}

type psParenFrame struct {
	pos int
	ok  bool
}

type psParens struct {
	st   []psParenFrame
	drop []int
}

func (p *psParens) markNotOK() {
	if n := len(p.st); n > 0 {
		p.st[n-1].ok = false
	}
}

func (p *psParens) open(s string, i int) {
	p.markNotOK()
	p.st = append(p.st, psParenFrame{i, i == 0 || strings.IndexByte(" \t=,|;{\n\r", s[i-1]) >= 0})
}

func (p *psParens) close(i int) {
	n := len(p.st)
	if n == 0 {
		return
	}
	f := p.st[n-1]
	p.st = p.st[:n-1]
	if f.ok && i > f.pos+1 {
		p.drop = append(p.drop, f.pos, i)
	}
}

func (p *psParens) step(s string, i int) byte {
	switch c := s[i]; c {
	case '\'', '"':
		return c
	case '(':
		p.open(s, i)
	case ' ', '\t', ',':
		p.markNotOK()
	case ')':
		p.close(i)
	}
	return 0
}

func psUnparen(s string) string {
	var p psParens
	var q byte
	for i := 0; i < len(s); i++ {
		if q != 0 {
			i, q = psQuoteStep(s, i, q)
			continue
		}
		q = p.step(s, i)
	}
	if len(p.drop) == 0 {
		return s
	}
	skip := make([]bool, len(s))
	for _, d := range p.drop {
		skip[d] = true
	}
	b := make([]byte, 0, len(s))
	for i := 0; i < len(s); i++ {
		if !skip[i] {
			b = append(b, s[i])
		}
	}
	return string(b)
}

type psPipeItemEdit struct {
	start, end int
	item       string
}

type psPipeFrame struct {
	end  int
	item string
}

func psMayPipeItem(s string) bool {
	if strings.IndexByte(s, '|') < 0 || (!strings.Contains(s, "$_") && !hasFold(s, "$psitem")) {
		return false
	}
	return strings.IndexByte(s, '%') >= 0 || hasFold(s, "foreach") || hasFold(s, "process")
}

func psBraceMatch(s string) []int {
	m := make([]int, len(s))
	var st []int
	var q byte
	for i := 0; i < len(s); i++ {
		if q != 0 {
			i, q = psQuoteStep(s, i, q)
			continue
		}
		switch c := s[i]; {
		case psIsQuote(c):
			q = c
		case c == '{':
			st = append(st, i)
		case c == '}' && len(st) > 0:
			m[st[len(st)-1]] = i
			st = st[:len(st)-1]
		}
	}
	return m
}

func psForeachVerbEnd(ls string, i int) int {
	switch {
	case strings.HasPrefix(ls[i:], "foreach-object"):
		return i + len("foreach-object")
	case strings.HasPrefix(ls[i:], "foreach"):
		e := i + len("foreach")
		if e < len(ls) && (isIdentChar(ls[e]) || ls[e] == '-') {
			return -1
		}
		return e
	case strings.HasPrefix(ls[i:], "%"):
		return i + 1
	}
	return -1
}

func psSkipFlagWord(ls string, i int) int {
	if i >= len(ls) || ls[i] != '-' {
		return i
	}
	for i < len(ls) && ls[i] != ' ' && ls[i] != '\t' && ls[i] != '{' {
		i++
	}
	return skipBlanksLines(ls, i)
}

func psForeachBlock(ls string, i int) int {
	i = skipBlanksLines(ls, i)
	if i < len(ls) && (ls[i] == '&' || ls[i] == '.') {
		if j := skipBlanksLines(ls, i+1); j < len(ls) && ls[j] == '{' {
			return j
		}
		return -1
	}
	i = psForeachVerbEnd(ls, i)
	if i < 0 {
		return -1
	}
	i = psSkipFlagWord(ls, skipBlanksLines(ls, i))
	if i < len(ls) && ls[i] == '{' {
		return i
	}
	return -1
}

func skipBlanksLines(s string, i int) int {
	for i < len(s) && (s[i] == ' ' || s[i] == '\t' || s[i] == '\n' || s[i] == '\r') {
		i++
	}
	return i
}

func psItemVarLen(ls string, i int) int {
	n := 0
	switch {
	case strings.HasPrefix(ls[i:], "$_"):
		n = 2
	case strings.HasPrefix(ls[i:], "$psitem"):
		n = 7
	default:
		return 0
	}
	if i+n < len(ls) && isIdentChar(ls[i+n]) {
		return 0
	}
	return n
}

const psChainSeps = " \t\r\n,()|;={}@'\""

type psJoiner struct {
	b     strings.Builder
	parts int
}

func (j *psJoiner) add(w string) {
	w = strings.Trim(w, "/\\")
	if w == "" || j.parts >= 64 {
		return
	}
	if j.parts > 0 {
		j.b.WriteByte('/')
	}
	j.b.WriteString(w)
	j.parts++
}

func psChainSkipWord(w string) bool {
	return (w[0] == '-' && len(w) > 1 && isLetter(w[1])) || strings.Contains(w, "::") || strings.EqualFold(w, "join-path")
}

func psChainPiece(chain string, i int) (string, int) {
	w, next := psPieceAt(chain, i, psChainSeps)
	if w != "" && !psIsQuote(chain[i]) && psChainSkipWord(w) {
		return "", next
	}
	return w, next
}

func psChainHasCall(chain string) bool {
	return hasFold(chain, "join-path") || hasFold(chain, "::combine(") || hasFold(chain, "::join(")
}

func psChainItem(chain string) (string, bool) {
	if !psChainHasCall(chain) {
		return "", false
	}
	var j psJoiner
	for i := 0; i < len(chain); {
		var w string
		w, i = psChainPiece(chain, i)
		j.add(w)
	}
	item := j.b.String()
	if len(item) > psItemMax {
		item = item[len(item)-psItemMax:]
	}
	if item == "" || !psNamesTarget(foldPath(item)) {
		return "", false
	}
	return item, true
}

type psPipeScan struct {
	s, ls    string
	match    []int
	st       []psPipeFrame
	edits    []psPipeItemEdit
	overflow bool
	stmt     int
	added    int
}

func (p *psPipeScan) record(i, n int) {
	for len(p.st) > 0 && p.st[len(p.st)-1].end < i {
		p.st = p.st[:len(p.st)-1]
	}
	if len(p.st) == 0 {
		return
	}
	item := p.st[len(p.st)-1].item
	if len(p.edits) >= psItemEdits || p.added+len(item) > psItemAddMax {
		p.overflow = true
		return
	}
	p.added += len(item)
	p.edits = append(p.edits, psPipeItemEdit{i, i + n, item})
}

func (p *psPipeScan) itemVar(i int) int {
	n := psItemVarLen(p.ls, i)
	if n == 0 {
		return i
	}
	p.record(i, n)
	return i + n - 1
}

func (p *psPipeScan) newline(i int) {
	if j := skipBlanksLines(p.s, i+1); j >= len(p.s) || p.s[j] != '|' {
		p.stmt = i + 1
	}
}

func (p *psPipeScan) pipe(i int) int {
	if i+1 < len(p.s) && p.s[i+1] == '|' {
		return i + 1
	}
	k := psForeachBlock(p.ls, i+1)
	if k < 0 {
		return i
	}
	item, ok := psChainItem(p.s[max(p.stmt, i-psChainMax):i])
	if !ok {
		return i
	}
	p.st = append(p.st, psPipeFrame{p.blocksEnd(k), item})
	return i
}

func (p *psPipeScan) blocksEnd(k int) int {
	end := len(p.s)
	for {
		m := p.match[k]
		if m <= 0 {
			return end
		}
		end = m
		j := skipBlanksLines(p.ls, m+1)
		if j < len(p.ls) && p.ls[j] == '-' {
			j = psSkipFlagWord(p.ls, j)
		}
		if j >= len(p.ls) || p.ls[j] != '{' || j <= k {
			return end
		}
		k = j
	}
}

func (p *psPipeScan) inQuote(i int, q byte) (int, byte) {
	if q == '"' && p.s[i] == '$' {
		if j := p.itemVar(i); j != i {
			return j, q
		}
	}
	return psQuoteStep(p.s, i, q)
}

func (p *psPipeScan) outside(i int) (int, byte) {
	switch c := p.s[i]; c {
	case '\'', '"':
		return i, c
	case ';':
		p.stmt = i + 1
	case '\n', '\r':
		p.newline(i)
	case '$':
		return p.itemVar(i), 0
	case '|':
		return p.pipe(i), 0
	}
	return i, 0
}

func (p *psPipeScan) result() (string, bool) {
	if len(p.edits) == 0 && !p.overflow {
		return "", false
	}
	if p.overflow {
		return psSplatOpenPiece, true
	}
	var b strings.Builder
	last := 0
	for _, e := range p.edits {
		b.WriteString(p.s[last:e.start])
		b.WriteString(e.item)
		last = e.end
	}
	b.WriteString(p.s[last:])
	return psUnparen(psFlattenBraces(b.String())), true
}

func psPipeItemText(s string) (string, bool) {
	if !psMayPipeItem(s) {
		return "", false
	}
	p := &psPipeScan{s: s, ls: asciiLower(s), match: psBraceMatch(s)}
	var q byte
	for i := 0; i < len(s) && !p.overflow; i++ {
		if q != 0 {
			i, q = p.inQuote(i, q)
		} else {
			i, q = p.outside(i)
		}
	}
	return p.result()
}

func psFlattenOpen(b []byte, i int, st []bool) []bool {
	keep := i > 0 && (b[i-1] == '@' || b[i-1] == '$')
	if !keep {
		b[i] = '\n'
	}
	return append(st, !keep)
}

func psFlattenClose(b []byte, i int, st []bool) []bool {
	n := len(st)
	if n == 0 {
		return st
	}
	if st[n-1] {
		b[i] = '\n'
	}
	return st[:n-1]
}

func psFlattenBraces(s string) string {
	if strings.IndexByte(s, '{') < 0 && strings.IndexByte(s, '}') < 0 {
		return s
	}
	b := []byte(s)
	var st []bool
	var q byte
	for i := 0; i < len(b); i++ {
		if q != 0 {
			i, q = psQuoteStep(s, i, q)
			continue
		}
		switch b[i] {
		case '\'', '"':
			q = b[i]
		case '{':
			st = psFlattenOpen(b, i, st)
		case '}':
			st = psFlattenClose(b, i, st)
		}
	}
	return string(b)
}
