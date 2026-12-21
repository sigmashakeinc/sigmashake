package goengine

import (
	"path"
	"runtime"
	"slices"
	"strings"
)

func posixShellTool(tool string) bool {
	var buf [toolNameBufLen]byte
	lower, ok := lowerASCIIName(&buf, tool)
	if !ok {
		lower = []byte(strings.ToLower(tool))
	}
	switch string(lower) {
	case "bash":
		return true
	case "powershell", "pwsh":
		return false
	}
	return runtime.GOOS != "windows" && isShellTool(tool)
}

func dataHeredocConsumer(segment string) bool {
	f := strings.Fields(segment)
	if len(f) == 0 {
		return false
	}
	switch f[0] {
	case "cat", "tee":
		return true
	}
	return false
}

func quotedHeredocTag(s string, i int) (tag string, next int, dash, ok bool) {
	i, dash = heredocTagStart(s, i)
	if i >= len(s) || !isShellQuoteByte(s[i]) {
		return "", 0, false, false
	}
	q := s[i]
	j := i + 1
	for j < len(s) && isIdentChar(s[j]) {
		j++
	}
	if j == i+1 || j >= len(s) || s[j] != q {
		return "", 0, false, false
	}
	if heredocTagContinues(s, j) {
		return "", 0, false, false
	}
	return s[i+1 : j], j + 1, dash, true
}

func heredocTagStart(s string, i int) (int, bool) {
	dash := false
	if i < len(s) && s[i] == '-' {
		dash = true
		i++
	}
	for i < len(s) && (s[i] == ' ' || s[i] == '\t') {
		i++
	}
	return i, dash
}

func heredocTagContinues(s string, j int) bool {
	return j+1 < len(s) && strings.IndexByte(" \t;&|<>\n", s[j+1]) < 0
}

type pendingHeredoc struct {
	tag      string
	dash     bool
	joined   bool
	unquoted bool
}

func heredocCutRest(cmd string) (string, bool) {
	cut, ok := heredocCuts(cmd)
	if !ok {
		return cmd, false
	}
	return heredocCutText(cmd, cut), true
}

func heredocCuts(cmd string) ([][2]int, bool) {
	if !strings.Contains(cmd, "<<") || strings.Contains(cmd, "$'") {
		return nil, false
	}
	h := heredocScan{cmd: cmd}
	for i := 0; i < len(cmd); i++ {
		next, fail := h.step(i)
		if fail {
			return nil, false
		}
		i = next
	}
	if h.q != 0 || len(h.pending) > 0 || len(h.cut) == 0 {
		return nil, false
	}
	return h.cut, true
}

func heredocLooseCuts(cmd string) [][2]int {
	if !strings.Contains(cmd, "<<") {
		return nil
	}
	return heredocLooseScan(cmd, false, false)
}

func heredocLooseScan(cmd string, noJoin, pairEnd bool) [][2]int {
	return heredocLooseRun(cmd, noJoin, pairEnd).cut
}

func heredocLooseRun(cmd string, noJoin, pairEnd bool) *heredocScan {
	h := &heredocScan{cmd: cmd, loose: true, noJoin: noJoin, pairEnd: pairEnd}
	for i := 0; i < len(cmd); i++ {
		next, _ := h.step(i)
		i = next
	}
	return h
}

func heredocLooseRestUnjoined(cmd string) string {
	return heredocLooseRestMode(cmd, true, false)
}

func heredocLooseRestPairEnd(cmd string) string {
	return heredocLooseRestMode(cmd, false, true)
}

func heredocLooseRestMode(cmd string, noJoin, pairEnd bool) string {
	if !strings.Contains(cmd, "\\\n") || !strings.Contains(cmd, "<<") {
		return ""
	}
	cut := heredocLooseScan(cmd, noJoin, pairEnd)
	if len(cut) == 0 {
		return ""
	}
	return heredocCutText(cmd, cut)
}

func lineVarsWithBodies(cmd string, parsed []shWord) ([]listCommand, []map[string]safeVar, map[string]bool) {
	cmds := splitCommands(parsed)
	vars, written := lineSafeVarsW(parsed)
	if vars != nil || !strings.ContainsAny(cmd, "()") {
		return cmds, vars, written
	}
	if bc, bv, bw, ok := lineVarsBlanked(cmd, cmds); ok {
		return bc, bv, bw
	}
	if nc, nv, nw, ok := lineVarsNeutralHeredoc(cmd); ok {
		return nc, nv, nw
	}
	if pv, pw, ok := lineVarsParens(cmd, parsed); ok {
		return cmds, pv, pw
	}
	return cmds, vars, written
}

func lineVarsNeutralHeredoc(cmd string) ([]listCommand, []map[string]safeVar, map[string]bool, bool) {
	cut, ok := heredocCuts(cmd)
	if !ok {
		return nil, nil, nil, false
	}
	neutral, body := heredocNeutralText(cmd, cut)
	if neutral == cmd || bodyWritesNames(body) {
		return nil, nil, nil, false
	}
	np := shellSplit(neutral, true)
	nv, nw := lineSafeVarsW(np)
	if nv == nil {
		return nil, nil, nil, false
	}
	dropBodyHeldNames(nv, nw, body)
	return splitCommands(np), nv, nw, true
}

func dropBodyHeldNames(nv []map[string]safeVar, nw map[string]bool, body string) {
	for _, m := range nv {
		for name := range m {
			if bodyHoldsName(body, name) {
				delete(m, name)
				nw[name] = true
			}
		}
	}
}

func blankQuotedHeredocBodies(cmd string) string {
	out, _ := blankHeredocBodies(cmd, false)
	return out
}

func blankHeredocBodies(cmd string, keepCmds bool) (string, bool) {
	if !strings.Contains(cmd, "<<") {
		return cmd, false
	}
	cut, ok := heredocCuts(cmd)
	if !ok {
		return cmd, false
	}
	if !heredocBodiesInert(heredocCutText(cmd, cut)) {
		return cmd, false
	}
	var out strings.Builder
	prev := 0
	for _, r := range cut {
		bodyEnd := r[0]
		if r[1] > r[0] {
			if nl := strings.LastIndexByte(cmd[r[0]:r[1]-1], '\n'); nl >= 0 {
				bodyEnd = r[0] + nl + 1
			}
		}
		out.WriteString(cmd[prev:r[0]])
		if keepCmds {
			n := len(splitCommands(shellSplit(cmd[r[0]:bodyEnd], true)))
			out.WriteString(strings.Repeat(":\n", n))
		}
		prev = bodyEnd
	}
	out.WriteString(cmd[prev:])
	return out.String(), true
}

func lineVarsBlanked(cmd string, full []listCommand) ([]listCommand, []map[string]safeVar, map[string]bool, bool) {
	text, blanked := blankHeredocBodies(cmd, true)
	if !blanked {
		return nil, nil, nil, false
	}
	np := shellSplit(text, true)
	nc := splitCommands(np)
	if len(nc) != len(full) {
		return nil, nil, nil, false
	}
	for i, c := range nc {
		if !(len(c.words) == 1 && c.words[0].text == ":") && !sameWordTexts(c.words, full[i].words) {
			return nil, nil, nil, false
		}
	}
	nv, nw := lineSafeVarsW(np)
	if nv == nil {
		return nil, nil, nil, false
	}
	return nc, nv, nw, true
}

func heredocBodiesInert(rest string) bool {
	if heredocInertPreUnsure(rest) {
		return false
	}
	parsed := shellSplit(rest, true)
	if runsLaterWords(parsed) {
		return false
	}
	neutralizeInertWords(parsed)
	vars, _ := lineSafeVarsW(parsed)
	for i, c := range splitCommands(parsed) {
		if commandLookup(c) {
			continue
		}
		if !heredocInertCommand(c, knownVarsOf(vars, i)) {
			return false
		}
	}
	return true
}

func heredocInertPreUnsure(rest string) bool {
	return restSplitUnsure(rest) || heredocBarredWord(rest) || arithContextUnsure(rest) || zshGlobExecText(rest)
}

func heredocBarredWord(rest string) bool {
	for f := range strings.FieldsSeq(rest) {
		switch f {
		case "alias", "unalias", "function", "eval", "source", ".", "hash", "enable", "builtin":
			return true
		}
	}
	return false
}

func neutralizeInertWords(parsed []shWord) {
	for i, w := range parsed {
		if w.rop != "" && !w.brk && !w.subst && w.text != "-" && w.text != "!" {
			parsed[i] = shWord{text: "x", rop: w.rop}
			continue
		}
		parsed[i] = unquoteLoneVar(w)
	}
}

func knownVarsOf(vars []map[string]safeVar, i int) map[string]safeVar {
	if i < len(vars) {
		return vars[i]
	}
	return nil
}

func heredocInertCommand(c listCommand, known map[string]safeVar) bool {
	return !testEvaluates(c.words) && readOnlyCommand(inertArgs(c), known)
}

func arithContextUnsure(rest string) bool {
	for i := 0; i+1 < len(rest); i++ {
		if rest[i] == '$' && arithDollarUnsure(rest, i) {
			return true
		}
	}
	return false
}

func arithDollarUnsure(rest string, i int) bool {
	switch rest[i+1] {
	case '[':
		return true
	case '(':
		return i+2 < len(rest) && rest[i+2] == '('
	case '{':
		return bracedNameUnsure(rest, i+2)
	}
	return false
}

func bracedNameUnsure(rest string, start int) bool {
	j := start
	for j < len(rest) && isIdentChar(rest[j]) {
		j++
	}
	return j == start || j >= len(rest) || rest[j] != '}'
}

func zshGlobExecText(s string) bool {
	for i := 0; i+1 < len(s); i++ {
		if s[i] != '$' {
			continue
		}
		switch s[i+1] {
		case '~':
			return true
		case '{':
			if i+2 < len(s) && (s[i+2] == '~' || s[i+2] == '(') {
				return true
			}
		}
	}
	return false
}

func zshQualifierText(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] == '(' && zshQualifierAfter(s, i+1) {
			return true
		}
	}
	return false
}

func zshQualifierAfter(s string, from int) bool {
	for j := from; j < len(s); j++ {
		c := s[j]
		if c == '+' {
			return true
		}
		if c == 'e' && zshEvalOpener(s, j) {
			return true
		}
		if !zshQualifierLetter(c) {
			return false
		}
	}
	return false
}

func zshEvalOpener(s string, j int) bool {
	return j+1 < len(s) && !isIdentChar(s[j+1]) && s[j+1] != ')' && s[j+1] != ' '
}

func zshQualifierLetter(c byte) bool {
	return (isIdentChar(c) && c != '_') || strings.IndexByte(".^,#-", c) >= 0
}

func zshGlobExecWord(w shWord) bool {
	return !w.brk && zshGlobExecText(w.text)
}

func inertArgs(c listCommand) listCommand {
	k := leadRedirectSkip(c.words)
	if k >= len(c.words) || !literalWord(c.words[k]) || !inertArgsProgram(c.words[k].text) {
		return c
	}
	words := append([]shWord(nil), c.words...)
	for j := k + 1; j < len(words); j++ {
		if w := words[j]; inertWordFlattens(w) {
			words[j] = shWord{text: "x", rop: w.rop, fd: w.fd}
		}
	}
	return listCommand{words: words, before: c.before, after: c.after}
}

func leadRedirectSkip(words []shWord) int {
	k := 0
	for k < len(words) && (words[k].rop != "" || words[k].fd) {
		k++
	}
	return k
}

func inertArgsProgram(name string) bool {
	switch name {
	case "cat", "ls", "wc", "head", "tail", "echo", "diff", "cmp", "true", "mkdir", "cd", "pwd", "tee":
		return true
	}
	return false
}

func inertWordFlattens(w shWord) bool {
	return !w.brk && !w.subst && !literalWord(w) && !zshGlobExecWord(w)
}

func unquoteLoneVar(w shWord) shWord {
	if w.brk || w.subst || w.bslash || !isDoubleQuotedText(w.text) {
		return w
	}
	in := w.text[1 : len(w.text)-1]
	if !plainVarName(loneVarName(in)) {
		return w
	}
	w.text = in
	return w
}

func isDoubleQuotedText(t string) bool {
	return len(t) >= 4 && t[0] == '"' && t[len(t)-1] == '"'
}

func loneVarName(in string) string {
	switch {
	case strings.HasPrefix(in, "${") && strings.HasSuffix(in, "}"):
		return in[2 : len(in)-1]
	case strings.HasPrefix(in, "$"):
		return in[1:]
	}
	return ""
}

func commandLookup(c listCommand) bool {
	if len(c.words) < 3 || c.words[0].text != "command" || (c.words[1].text != "-v" && c.words[1].text != "-V") {
		return false
	}
	for _, w := range c.words {
		if !literalWord(w) || w.rop != "" || w.fd {
			return false
		}
	}
	return true
}

func heredocNeutralText(cmd string, cut [][2]int) (string, string) {
	b := []byte(cmd)
	var body strings.Builder
	for _, r := range cut {
		body.WriteString(cmd[r[0]:r[1]])
		for i := r[0]; i < r[1]; i++ {
			if b[i] == '(' || b[i] == ')' {
				b[i] = ' '
			}
		}
	}
	return string(b), body.String()
}

func bodyWritesNames(body string) bool {
	if strings.ContainsAny(body, "$`") || bodyHoldsName(body, "IFS") || bodyHoldsName(body, "HOME") {
		return true
	}
	for w := range strings.FieldsSeq(body) {
		if w == "." {
			return true
		}
	}
	for _, w := range strings.FieldsFunc(body, func(r rune) bool { return !isIdentChar(byte(r)) && r < 128 }) {
		switch w {
		case "eval", "declare", "typeset", "local", "export", "readonly", "unset", "read", "mapfile", "readarray",
			"printf", "let", "getopts", "source", "alias", "command", "builtin", "exec", "set", "shopt":
			return true
		}
	}
	return false
}

func bodyHoldsName(body, name string) bool {
	for from := 0; from < len(body); {
		i := strings.Index(body[from:], name)
		if i < 0 {
			return false
		}
		at := from + i
		end := at + len(name)
		if (at == 0 || !isIdentChar(body[at-1])) && (end == len(body) || !isIdentChar(body[end])) {
			return true
		}
		from = at + 1
	}
	return false
}

type heredocScan struct {
	cmd                   string
	cut                   [][2]int
	pending               []pendingHeredoc
	segStart              int
	subst                 []int
	logical, logicalTrim  map[string][][2]int
	ops                   [][2]int
	opSeg, opDepth        []int
	pipeFrom              int
	lines, trimmed        map[string]int
	pairs                 []int
	starts, trimmedStarts map[string][]int
	q                     byte
	loose                 bool
	noJoin                bool
	pairEnd               bool
	unended               bool
}

func (h *heredocScan) step(i int) (int, bool) {
	if h.q != 0 {
		return h.stepQuoted(i), false
	}
	c := h.cmd[i]
	switch c {
	case '\\':
		return h.stepBackslash(i)
	case '\'', '"':
		h.q = c
	case '$':
		if h.loose && i+1 < len(h.cmd) && h.cmd[i+1] == '\'' {
			h.q = '$'
			return i + 1, false
		}
	case '#':
		return h.skipComment(i), false
	case '(', ')', '`':
		if h.loose {
			h.stepParen(c)
		}
		return i, !h.loose
	case ';', '&', '|':
		h.segStart = i + 1
	case '\n':
		return h.stepNewline(i)
	case '<':
		return h.stepHeredocOp(i)
	}
	return i, false
}

func (h *heredocScan) stepQuoted(i int) int {
	switch h.q {
	case '\'':
		if h.cmd[i] == '\'' {
			h.q = 0
		}
		return i
	case '$':
		switch h.cmd[i] {
		case '\\':
			i++
		case '\'':
			h.q = 0
		}
		return i
	}
	return h.stepDouble(i)
}

func (h *heredocScan) stepDouble(i int) int {
	switch h.cmd[i] {
	case '\\':
		i++
	case '"':
		h.q = 0
	case '$', '`':
		if h.loose {
			return h.startSubst(i)
		}
	}
	return i
}

func (h *heredocScan) startSubst(i int) int {
	switch {
	case h.cmd[i] == '`':
		h.subst = append(h.subst, 0)
	case i+1 < len(h.cmd) && h.cmd[i+1] == '(':
		h.subst = append(h.subst, 1)
		i++
	default:
		return i
	}
	h.q = 0
	return i
}

func (h *heredocScan) stepParen(c byte) {
	n := len(h.subst)
	if n == 0 {
		return
	}
	switch top := &h.subst[n-1]; {
	case c == '(' && *top > 0:
		*top++
	case c == ')' && *top > 0:
		*top--
		if *top == 0 {
			h.subst, h.q = h.subst[:n-1], '"'
		}
	case c == '`' && *top == 0:
		h.subst, h.q = h.subst[:n-1], '"'
	}
}

func (h *heredocScan) stepBackslash(i int) (int, bool) {
	if !h.loose && i+1 < len(h.cmd) && h.cmd[i+1] == '\n' && len(h.pending) > 0 {
		return i, true
	}
	return i + 1, false
}

func (h *heredocScan) skipComment(i int) int {
	if i != 0 && strings.IndexByte(" \t\n;&|()<>", h.cmd[i-1]) < 0 {
		return i
	}
	nl := strings.IndexByte(h.cmd[i:], '\n')
	if nl < 0 {
		return len(h.cmd)
	}
	return i + nl - 1
}

func (h *heredocScan) stepNewline(i int) (int, bool) {
	h.segStart = i + 1
	for _, p := range h.pending {
		end, ok := h.bodyEnd(i+1, p)
		if !ok {
			if h.loose {
				h.unended = true
				continue
			}
			return i, true
		}
		h.cut = append(h.cut, [2]int{i + 1, end})
		i = end - 1
		h.segStart = end
	}
	h.pending = h.pending[:0]
	return i, false
}

func (h *heredocScan) bodyEnd(from int, p pendingHeredoc) (int, bool) {
	if !h.loose {
		return heredocBodyEnd(h.cmd, from, p)
	}
	if h.pairEnd && p.unquoted {
		return h.logicalBodyEnd(from, p)
	}
	idx := &h.lines
	if p.dash {
		idx = &h.trimmed
	}
	if *idx == nil {
		*idx = lastLines(h.cmd, p.dash)
	}
	last, ok := (*idx)[p.tag]
	if !ok || last < from {
		return 0, false
	}
	if p.joined && h.pairBefore(from, h.firstLine(from, p)) {
		return 0, false
	}
	return heredocBodyEnd(h.cmd, from, p)
}

func (h *heredocScan) logicalBodyEnd(from int, p pendingHeredoc) (int, bool) {
	idx := &h.logical
	if p.dash {
		idx = &h.logicalTrim
	}
	if *idx == nil {
		*idx = logicalLines(h.cmd, p.dash)
	}
	s := (*idx)[p.tag]
	n, _ := slices.BinarySearchFunc(s, from, func(l [2]int, target int) int { return l[0] - target })
	if n < len(s) {
		return s[n][1], true
	}
	return 0, false
}

func logicalLines(cmd string, trim bool) map[string][][2]int {
	m := make(map[string][][2]int)
	for pos := 0; pos <= len(cmd); {
		start := pos
		var joined []byte
		var text string
		for {
			line, next := cmd[pos:], len(cmd)+1
			if nl := strings.IndexByte(line, '\n'); nl >= 0 {
				line, next = line[:nl], pos+nl+1
			}
			pos = next
			if next <= len(cmd) && strings.HasSuffix(line, "\\") {
				joined = append(joined, line[:len(line)-1]...)
				continue
			}
			text = line
			if joined != nil {
				text = string(append(joined, line...))
			}
			break
		}
		if trim {
			text = strings.TrimLeft(text, "\t")
		}
		m[text] = append(m[text], [2]int{start, min(pos, len(cmd))})
	}
	return m
}

func (h *heredocScan) firstLine(from int, p pendingHeredoc) int {
	idx := &h.starts
	if p.dash {
		idx = &h.trimmedStarts
	}
	if *idx == nil {
		*idx = lineStarts(h.cmd, p.dash)
	}
	s := (*idx)[p.tag]
	if n, _ := slices.BinarySearch(s, from); n < len(s) {
		return s[n]
	}
	return len(h.cmd)
}

func lineStarts(cmd string, trim bool) map[string][]int {
	m := make(map[string][]int)
	for pos := 0; pos <= len(cmd); {
		line, next := cmd[pos:], len(cmd)+1
		if nl := strings.IndexByte(line, '\n'); nl >= 0 {
			line, next = line[:nl], pos+nl+1
		}
		if trim {
			line = strings.TrimLeft(line, "\t")
		}
		m[line] = append(m[line], pos)
		pos = next
	}
	return m
}

func (h *heredocScan) pairBefore(from, to int) bool {
	if h.pairs == nil {
		h.pairs = []int{}
		for pos := 0; ; {
			k := strings.Index(h.cmd[pos:], "\\\n")
			if k < 0 {
				break
			}
			h.pairs = append(h.pairs, pos+k)
			pos += k + 2
		}
	}
	n, _ := slices.BinarySearch(h.pairs, from)
	return n < len(h.pairs) && h.pairs[n] < to
}

func lastLines(cmd string, trim bool) map[string]int {
	m := make(map[string]int)
	for pos := 0; pos <= len(cmd); {
		line, next := cmd[pos:], len(cmd)+1
		if nl := strings.IndexByte(line, '\n'); nl >= 0 {
			line, next = line[:nl], pos+nl+1
		}
		if trim {
			line = strings.TrimLeft(line, "\t")
		}
		m[line] = pos
		pos = next
	}
	return m
}

func (h *heredocScan) stepHeredocOp(i int) (int, bool) {
	cmd := h.cmd
	if i+1 >= len(cmd) || cmd[i+1] != '<' {
		return i, false
	}
	if i+2 < len(cmd) && cmd[i+2] == '<' {
		return i + 2, false
	}
	if h.loose {
		return h.stepLooseOp(i)
	}
	tag, next, dash, ok := quotedHeredocTag(cmd, i+2)
	if !ok || !dataHeredocConsumer(cmd[h.segStart:i]) {
		return i, true
	}
	if restOfLineUnsafe(cmd, next) {
		if h.pipeFrom == 0 {
			h.pipeFrom = next
		}
		return i, true
	}
	h.pending = append(h.pending, pendingHeredoc{tag: tag, dash: dash})
	return next - 1, false
}

func (h *heredocScan) stepLooseOp(i int) (int, bool) {
	j, dash := heredocTagStart(h.cmd, i+2)
	end, _ := shellWordEnd(h.cmd, j, true)
	if end == j {
		return i, false
	}
	h.ops = append(h.ops, [2]int{i, end})
	h.opSeg = append(h.opSeg, h.segStart)
	h.opDepth = append(h.opDepth, len(h.subst))
	word := h.cmd[j:end]
	if h.noJoin && strings.Contains(word, "\\\n") {
		h.pending = append(h.pending, pendingHeredoc{tag: heredocTagUnjoined(word), dash: dash})
		return end - 1, false
	}
	h.pending = append(h.pending, pendingHeredoc{
		tag: heredocTagText(word), dash: dash, joined: strings.Contains(word, "\\\n"),
		unquoted: !strings.ContainsAny(strings.ReplaceAll(word, "\\\n", ""), "'\"\\"),
	})
	return end - 1, false
}

func heredocTagText(word string) string {
	if !strings.HasPrefix(word, "\\\n") {
		word = joinTagContinuations(word)
	}
	return heredocTagUnjoined(word)
}

func heredocTagUnjoined(word string) string {
	if strings.HasPrefix(word, "$'") || strings.HasPrefix(word, `$"`) {
		word = word[1:]
	}
	return dequoteShellWord(word)
}

func heredocCutText(cmd string, cut [][2]int) string {
	var b strings.Builder
	prev := 0
	for _, r := range cut {
		b.WriteString(cmd[prev:r[0]])
		prev = r[1]
	}
	b.WriteString(cmd[prev:])
	return b.String()
}

func heredocRestReadOnly(rest string) (parsed []shWord, ok bool) {
	if restSplitUnsure(rest) || arithContextUnsure(rest) || zshGlobExecText(rest) {
		return nil, false
	}
	for f := range strings.FieldsSeq(rest) {
		switch f {
		case "alias", "unalias", "function", "eval", "source", ".", "hash", "enable", "builtin", "command":
			return nil, false
		}
	}
	parsed = shellSplit(rest, true)
	if runsLaterWords(parsed) {
		return nil, false
	}
	vars, _ := lineSafeVarsW(parsed)
	return parsed, readOnlyLine(parsed, vars)
}

func restSplitUnsure(rest string) bool {
	for i := 0; i < len(rest); i++ {
		switch rest[i] {
		case '\r':
			return true
		case '<':
			if zshNumGlobAt(rest, i+1) {
				return true
			}
		case '&':
			if i > 0 && (rest[i-1] == '<' || rest[i-1] == '>') && copySignUnsureAt(rest, i+1) {
				return true
			}
		}
	}
	return false
}

func zshNumGlobAt(s string, i int) bool {
	i = skipASCIIDigits(s, i)
	if i >= len(s) || s[i] != '-' {
		return false
	}
	i = skipASCIIDigits(s, i+1)
	return i < len(s) && s[i] == '>'
}

func skipASCIIDigits(s string, i int) int {
	for i < len(s) && s[i] >= '0' && s[i] <= '9' {
		i++
	}
	return i
}

func copySignUnsureAt(s string, i int) bool {
	if i < len(s) && s[i] == '|' {
		return true
	}
	j := shellSplitStepDescriptor(s, i)
	return j > i && j < len(s) && !isShellWordEnd(s[j])
}

func readOnlyHead(h string) bool {
	switch h {
	case "cd", "pwd", "ls", "rg", "grep", "egrep", "fgrep", "wc", "head", "tail", "echo", "printf",
		"mkdir", "diff", "cmp", "test", "true", "cat", "tee":
		return true
	}
	return false
}

func readOnlyLine(parsed []shWord, vars []map[string]safeVar) bool {
	for i, c := range splitCommands(parsed) {
		var known map[string]safeVar
		if i < len(vars) {
			known = vars[i]
		}
		if !readOnlyCommand(c, known) {
			return false
		}
	}
	return true
}

func readOnlyVarArg(w shWord, known map[string]safeVar) bool {
	if w.brk || w.subst || w.bslash || zshGlobExecWord(w) {
		return false
	}
	name := readOnlyVarName(w)
	if name == "" || !plainVarName(name) || shellSetsName(name) {
		return false
	}
	v, ok := known[name]
	return ok && readOnlyVarValue(v)
}

func readOnlyVarName(w shWord) string {
	switch {
	case strings.HasPrefix(w.text, "${") && strings.HasSuffix(w.text, "}"):
		return w.text[2 : len(w.text)-1]
	case strings.HasPrefix(w.text, "$") && !w.glob:
		return w.text[1:]
	}
	return ""
}

func readOnlyVarValue(v safeVar) bool {
	return !v.loop && v.val != "" && v.val[0] != '-' && !zshQualifierText(v.val)
}

func shellSetsName(name string) bool {
	switch name {
	case "_", "PWD", "OLDPWD", "CDPATH", "DIRSTACK", "REPLY", "OPTARG", "OPTIND", "OPTERR",
		"RANDOM", "SRANDOM", "SECONDS", "LINENO", "HISTCMD", "PPID", "UID", "EUID", "GID",
		"EGID", "GROUPS", "USERNAME", "EPOCHSECONDS", "EPOCHREALTIME", "PIPESTATUS",
		"FUNCNAME", "COLUMNS", "LINES", "COPROC", "MAPFILE", "SHLVL", "SHELLOPTS",
		"HOSTNAME", "HOSTTYPE", "MACHTYPE", "OSTYPE", "CPUTYPE", "VENDOR", "HOST", "TTY",
		"TTYIDLE", "ARGC", "ERRNO", "MATCH", "MBEGIN", "MEND", "TRY_BLOCK_ERROR",
		"TRY_BLOCK_INTERRUPT", "IFS", "PS0", "PS1", "PS2", "PS3", "PS4", "PROMPT",
		"PROMPT2", "PROMPT3", "PROMPT4", "RPROMPT", "RPS1", "PROMPT_COMMAND", "ENV",
		"PATH", "SHELL",
		"HISTSIZE", "SAVEHIST", "LISTMAX", "KEYTIMEOUT", "MAILCHECK", "PERIOD", "TMOUT",
		"DIRSTACKSIZE", "LOGCHECK", "FUNCNEST", "ZLE_RPROMPT_INDENT", "BAUD",
		"FPATH", "MANPATH", "MAILPATH", "MODULE_PATH", "PSVAR", "FIGNORE", "WATCH":
		return true
	case "langinfo", "argv", "status", "pipestatus", "match", "mbegin", "mend", "reply", "path",
		"cdpath", "fpath", "manpath", "mailpath", "module_path", "psvar", "fignore",
		"watch", "histchars", "dirstack", "funcstack", "funcfiletrace", "funcsourcetrace",
		"functrace", "epochtime", "signals", "aliases", "galiases", "saliases", "builtins",
		"commands", "functions", "functions_source", "history", "historywords", "jobdirs",
		"jobstates", "jobtexts", "modules", "nameddirs", "options", "parameters",
		"patchars", "reswords", "userdirs", "usergroups", "widgets", "keymaps",
		"sysparams", "errnos", "terminfo", "termcap", "mapfile":
		return true
	}
	for _, p := range []string{"BASH", "ZSH_", "zsh_", "COMP_", "READLINE_", "LD_", "DYLD_", "dis_"} {
		if strings.HasPrefix(name, p) {
			return true
		}
	}
	return false
}

func readOnlyCommand(c listCommand, known map[string]safeVar) bool {
	if !readOnlyWordsOK(c.words, known) {
		return false
	}
	if plainAssignment(c.words[0]) {
		return readOnlyAssignments(c.words)
	}
	if !readOnlyProgramOK(c.words) {
		return false
	}
	return redirectFirstReadOnly(c, known)
}

func readOnlyWordsOK(words []shWord, known map[string]safeVar) bool {
	for k, w := range words {
		if !literalWord(w) && (k == 0 || !readOnlyVarArg(w, known)) {
			return false
		}
	}
	return true
}

func readOnlyProgramOK(words []shWord) bool {
	head := words[0].text
	if !readOnlyHead(head) {
		return false
	}
	if head == "rg" && textProgram(words) == "" {
		return false
	}
	if head == "printf" && printfWritesVar(words[1:]) {
		return false
	}
	return !testEvaluates(words)
}

func testEvaluates(words []shWord) bool {
	k := leadRedirectSkip(words)
	if k >= len(words) || !testProgramWord(words[k].text) {
		return false
	}
	for _, w := range words[k+1:] {
		if testWordEvaluates(w) {
			return true
		}
	}
	return false
}

func testProgramWord(t string) bool {
	return t == "test" || t == "[" || t == "[["
}

func testWordEvaluates(w shWord) bool {
	if w.rop != "" || w.fd {
		return false
	}
	return w.text == "-v" || w.text == "-R" || strings.Contains(w.text, "[")
}

func redirectFirstReadOnly(c listCommand, known map[string]safeVar) bool {
	if c.words[0].rop == "" && !c.words[0].fd {
		return true
	}
	for k, w := range c.words {
		if w.rop == "" && !w.fd {
			return readOnlyCommand(listCommand{words: c.words[k:], before: c.before, after: c.after}, known)
		}
		if w.text == "-" || w.text == "!" {
			return false
		}
	}
	return true
}

func readOnlyAssignments(words []shWord) bool {
	for _, w := range words {
		n, _, _ := strings.Cut(w.text, "=")
		if !plainAssignment(w) || readOnlyUnsafeName(strings.ToUpper(n)) {
			return false
		}
	}
	return true
}

func readOnlyUnsafeName(u string) bool {
	switch u {
	case "PATH", "SHELL", "IFS", "ENV", "BASH_ENV":
		return true
	case "RIPGREP_CONFIG_PATH", "GREP_OPTIONS", "LESSOPEN", "LESSCLOSE", "PAGER",
		"MANPAGER", "BAT_PAGER", "BAT_CONFIG_PATH":
		return true
	}
	return strings.HasPrefix(u, "LD_") || strings.HasPrefix(u, "DYLD_") || strings.HasPrefix(u, "GIT_")
}

func printfWritesVar(args []shWord) bool {
	for _, w := range args {
		if strings.HasPrefix(dequoteShellWord(w.text), "-v") {
			return true
		}
	}
	return false
}

func restOfLineUnsafe(cmd string, from int) bool {
	end := strings.IndexByte(cmd[from:], '\n')
	line := cmd[from:]
	if end >= 0 {
		line = cmd[from : from+end]
	}
	return strings.ContainsAny(line, "|`") || strings.Contains(line, "$(") ||
		strings.Contains(line, ">(") || strings.Contains(line, "<(")
}

func heredocBodyEnd(cmd string, from int, h pendingHeredoc) (int, bool) {
	for pos := from; pos <= len(cmd); {
		nl := strings.IndexByte(cmd[pos:], '\n')
		line, next := cmd[pos:], len(cmd)+1
		if nl >= 0 {
			line, next = cmd[pos:pos+nl], pos+nl+1
		}
		if h.dash {
			line = strings.TrimLeft(line, "\t")
		}
		if line == h.tag {
			if next > len(cmd) {
				next = len(cmd)
			}
			return next, true
		}
		if nl < 0 {
			return 0, false
		}
		pos = next
	}
	return 0, false
}

func textProgram(words []shWord) string {
	if len(words) == 0 || !literalWord(words[0]) {
		return ""
	}
	prog := ""
	switch words[0].text {
	case "rg", "grep", "egrep", "fgrep":
		prog = "grep"
	case "sed":
		prog = "sed"
	default:
		return ""
	}
	for _, w := range words[1:] {
		u := dequoteShellWord(w.text)
		if strings.HasPrefix(u, "--pre") || strings.HasPrefix(u, "--hostname-bin") {
			return ""
		}
	}
	return prog
}

func wholeQuoted(w string) bool {
	if len(w) < 2 || !isShellQuoteByte(w[0]) || w[len(w)-1] != w[0] {
		return false
	}
	q := w[0]
	if !wholeQuotedBody(w, q) {
		return false
	}
	return q != '"' || wholeQuotedTailEven(w)
}

func wholeQuotedBody(w string, q byte) bool {
	for i := 1; i < len(w)-1; i++ {
		switch {
		case q == '"' && w[i] == '\\':
			i++
		case w[i] == q:
			return false
		}
	}
	return true
}

func wholeQuotedTailEven(w string) bool {
	n := 0
	for i := len(w) - 2; i >= 1 && w[i] == '\\'; i-- {
		n++
	}
	return n%2 == 0
}

func sedSubstShape(v string) bool {
	for n := 0; n < sedSubstMaxCmds; n++ {
		rest, ok := sedSubstOne(v)
		if !ok {
			return false
		}
		next, done, ok := sedSubstNext(rest)
		if !ok {
			return false
		}
		if done {
			return true
		}
		v = next
	}
	return false
}

func sedSubstOne(v string) (string, bool) {
	v = v[sedAddressLen(v):]
	if len(v) < 4 || v[0] != 's' || !sedDelimiterOK(v[1]) {
		return "", false
	}
	d := v[1]
	i := 2
	for part := 0; part < 2; part++ {
		i = sedPartEnd(v, i, d)
		if i >= len(v) {
			return "", false
		}
		i++
	}
	for i < len(v) && strings.IndexByte("gIiMmp0123456789", v[i]) >= 0 {
		i++
	}
	return v[i:], true
}

func sedSubstNext(rest string) (next string, done, ok bool) {
	v := strings.TrimLeft(rest, " \t")
	if v == "" {
		return "", true, true
	}
	if v[0] != ';' && v[0] != '\n' {
		return "", false, false
	}
	v = strings.TrimLeft(v[1:], " \t")
	return v, v == "", true
}

const sedSubstMaxCmds = 64

func sedAddressLen(v string) int {
	i := sedAddressPart(v, 0)
	if i == 0 || i >= len(v) || v[i] != ',' || v[0] == '$' {
		return i
	}
	if j := sedAddressPart(v, i+1); j > i+1 {
		return j
	}
	return 0
}

func sedAddressPart(v string, i int) int {
	if i < len(v) && v[i] == '$' {
		return i + 1
	}
	j := i
	for j < len(v) && v[j] >= '0' && v[j] <= '9' {
		j++
	}
	if j == i {
		return 0
	}
	return j
}

func sedDelimiterOK(d byte) bool {
	return !(d == '\\' || d == ' ' || d == '\t' || d == '\n' || isIdentChar(d))
}

func sedPartEnd(v string, i int, d byte) int {
	for i < len(v) && v[i] != d {
		if v[i] == '\\' {
			i++
		}
		i++
	}
	return i
}

func (sc *homeScan) scanTextWord(prog string, w shWord) bool {
	if !plainQuotedWord(w) {
		return false
	}
	v := dequoteShellWord(w.text)
	switch {
	case v == "":
		return true
	case prog == "sed":
		if !sedSubstShape(v) {
			return false
		}
	case v[0] == '-':
		return false
	}
	sc.scanTextForms(sc.literalBackslashText(v))
	return true
}

func (sc *homeScan) literalBackslashes(w shWord) shWord {
	if !plainQuotedWord(w) {
		return w
	}
	w.text = sc.literalBackslashText(w.text)
	return w
}

func (sc *homeScan) literalBackslashText(s string) string {
	if !sc.posix || readsWindowsPaths || strings.IndexByte(s, '\\') < 0 || strings.Contains(s, "..") {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+1 < len(s) && regexClassEscape(s[i+1]) && !classEscapeInPath(s, i) {
			continue
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

func regexClassEscape(c byte) bool {
	return strings.IndexByte("bBdDsSwWntr", c) >= 0
}

func classEscapeInPath(s string, i int) bool {
	if i == 0 || i+2 >= len(s) {
		return false
	}
	p := s[i-1]
	if !isIdentChar(p) && strings.IndexByte(".-:", p) < 0 {
		return false
	}
	return isIdentChar(s[i+2])
}

func plainQuotedWord(w shWord) bool {
	return !w.dollar && !w.subst && !w.split && !w.glob && !w.bslash && wholeQuoted(w.text)
}

const regexEscapable = "().|<>"

const regexEscapableStar = regexEscapable + "*"

func (c scanCmd) patternEscapeText(k int) (string, bool) {
	if c.pat == nil || !c.pat[k] || !plainQuotedWord(c.words[k]) {
		return "", false
	}
	t := c.words[k].text
	set := regexEscapable
	if strings.IndexByte(t, '*') >= 0 {
		if !onlyEscapedStars(t) {
			return "", false
		}
		set = regexEscapableStar
	} else if strings.ContainsAny(t, "?[") {
		return "", false
	}
	text, n := dropEscapesIn(t, set)
	if set == regexEscapableStar {
		text = literalStarsInTildePrefix(text)
	}
	return text, n > 0
}

func literalStarsInTildePrefix(text string) string {
	if len(text) < 4 || text[0] != '\'' || text[1] != '~' || strings.IndexByte("()|", text[2]) < 0 {
		return text
	}
	end := strings.IndexByte(text[2:], '/')
	if end < 0 {
		end = len(text) - 1
	} else {
		end += 2
	}
	prefix := text[2:end]
	if strings.IndexByte(prefix, '*') < 0 {
		return text
	}
	return text[:2] + strings.ReplaceAll(prefix, "*", "x") + text[end:]
}

func onlyEscapedStars(word string) bool {
	if len(word) < 2 || word[0] != '\'' {
		return false
	}
	stars := 0
	for i := 0; i < len(word); i++ {
		switch word[i] {
		case '\\':
			if i+1 < len(word) && word[i+1] == '*' {
				stars++
			}
			i++
		case '*':
			return false
		}
	}
	return stars > 0
}

func starEscapesPlain(w shWord) shWord {
	if !onlyEscapedStars(w.text) {
		return w
	}
	b := []byte(w.text)
	for i := 0; i < len(b); i++ {
		if b[i] == '\\' && i+1 < len(b) {
			i++
			if b[i] == '*' {
				b[i] = 'x'
			}
		}
	}
	w.text = string(b)
	return w
}

func (c scanCmd) withDroppedPatterns() scanCmd {
	for k := range c.words {
		text, ok := c.patternEscapeText(k)
		if !ok {
			continue
		}
		if c.dropped == nil {
			c.dropped = slices.Clone(c.words)
		}
		c.dropped[k].text = text
	}
	return c
}

func (c scanCmd) dropPatternEscapes(k int) (scanCmd, bool) {
	if c.dropped == nil || c.dropped[k].text == c.words[k].text {
		return c, false
	}
	c.words = c.dropped
	return c, true
}

func (sc *homeScan) scanNamesDataHome(w shWord) {
	prev := sc.dfArg
	sc.dfArg = true
	sc.scanWord(w)
	sc.dfArg = prev
}

func dropRegexEscapes(s string) (string, int) {
	return dropEscapesIn(s, regexEscapable)
}

func dropEscapesIn(s, set string) (string, int) {
	if strings.IndexByte(s, '\\') < 0 {
		return s, 0
	}
	var b strings.Builder
	b.Grow(len(s))
	n := 0
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+1 < len(s) {
			i++
			if strings.IndexByte(set, s[i]) >= 0 {
				n++
			} else {
				b.WriteByte('\\')
			}
		}
		b.WriteByte(s[i])
	}
	return b.String(), n
}

func (sc *homeScan) scanTextForms(v string) {
	f0 := foldPath(v)
	for _, f := range [...]string{f0, canonPath(f0, true), cleanDotDot(canonPath(f0, true), true)} {
		if f != "" {
			sc.markHome(f)
		}
	}
}

var jqPlainOptions = [...]string{
	"--tab", "--seq", "--stream", "--stream-errors", "--slurp", "--raw-input",
	"--null-input", "--compact-output", "--raw-output", "--raw-output0",
	"--join-output", "--ascii-output", "--sort-keys", "--color-output",
	"--monochrome-output", "--unbuffered", "--exit-status", "--binary",
	"--args", "--jsonargs", "--help", "--version",
}

func jqProgramIndex(words []shWord) int {
	if len(words) < 2 || !literalWord(words[0]) || words[0].text != "jq" {
		return -1
	}
	for i := 1; i < len(words); i++ {
		if !literalWord(words[i]) {
			return -1
		}
		next, done := jqWord(words, i, dequoteShellWord(words[i].text))
		if done {
			return next
		}
		i = next
		if i >= len(words) {
			return -1
		}
	}
	return -1
}

func jqWord(words []shWord, i int, u string) (int, bool) {
	switch {
	case u == "--":
		if i+1 < len(words) {
			return i + 1, true
		}
		return -1, true
	case strings.HasPrefix(u, "--"):
		return jqLongOption(i, u)
	case len(u) < 2:
		return -1, true
	case u[0] == '-':
		return jqShortOptions(i, u)
	}
	return i, true
}

func jqLongOption(i int, u string) (int, bool) {
	switch {
	case u == "--arg" || u == "--argjson" || u == "--slurpfile" || u == "--rawfile":
		return i + 2, false
	case u == "--indent" || u == "--library-path":
		return i + 1, false
	case slices.Contains(jqPlainOptions[:], u):
		return i, false
	}
	return -1, true
}

func jqShortOptions(i int, u string) (int, bool) {
	for j := 1; j < len(u); j++ {
		c := u[j]
		if c == 'L' {
			if j == len(u)-1 {
				i++
			}
			break
		}
		if !strings.ContainsRune("nrjcsRaSCMeVhb", rune(c)) {
			return -1, true
		}
	}
	return i, false
}

func jqSyntaxBlank(text string) string {
	b := []byte(text)
	for i := 0; i < len(text); i++ {
		switch {
		case jqInterpolationAt(text, i):
			b[i] = ' '
		case jqAlternativeAt(text, i):
			b[i], b[i+1] = ' ', ' '
		}
	}
	return string(b)
}

func jqInterpolationAt(text string, i int) bool {
	return text[i] == '\\' && i+1 < len(text) && text[i+1] == '('
}

func jqAlternativeAt(text string, i int) bool {
	return text[i] == '/' && i > 0 && i+2 < len(text) && text[i+1] == '/' && isJqSpace(text[i-1]) && isJqSpace(text[i+2])
}

func isJqSpace(c byte) bool {
	return c == ' ' || c == '\t' || c == '\n' || c == '\r'
}

func (sc *homeScan) scanJqProgram(w shWord) {
	if w.dollar || w.subst || w.split || w.glob || w.bslash || !wholeQuoted(w.text) {
		sc.scanWord(w)
		return
	}
	w.text = jqSyntaxBlank(w.text)
	sc.scanWord(w)
}

func awkProgramIndex(words []shWord) int {
	if len(words) < 2 || !literalWord(words[0]) {
		return -1
	}
	switch words[0].text {
	case "awk", "gawk", "mawk", "nawk":
	default:
		return -1
	}
	for i := 1; i < len(words); i++ {
		if !literalWord(words[i]) {
			return -1
		}
		next, done := awkWord(words, i, dequoteShellWord(words[i].text))
		if done {
			return next
		}
		i = next
	}
	return -1
}

func awkWord(words []shWord, i int, u string) (int, bool) {
	switch {
	case u == "--":
		if i+1 < len(words) {
			return i + 1, true
		}
		return -1, true
	case len(u) < 2:
		return -1, true
	case u == "-F" || u == "-v":
		return awkSeparateValue(words, i)
	case awkAttachedValue(u):
		return i, false
	case u[0] == '-':
		return -1, true
	}
	return i, true
}

func awkSeparateValue(words []shWord, i int) (int, bool) {
	i++
	if i >= len(words) || !literalWord(words[i]) {
		return -1, true
	}
	return i, false
}

func awkAttachedValue(u string) bool {
	return strings.HasPrefix(u, "-F") || strings.HasPrefix(u, "-v")
}

func awkProgramPure(prog string) bool {
	p := strings.ToLower(prog)
	for _, bad := range [...]string{"system", "getline", "close", "fflush", "|&", "@"} {
		if strings.Contains(p, bad) {
			return false
		}
	}
	if strings.Contains(p, "print") && strings.Contains(p, "|") {
		return false
	}
	return !awkPipeBeforeQuote(p)
}

func awkPipeBeforeQuote(p string) bool {
	for i := 0; i < len(p); i++ {
		if p[i] != '|' {
			continue
		}
		j := i + 1
		for j < len(p) && isJqSpace(p[j]) {
			j++
		}
		if j < len(p) && isShellQuoteByte(p[j]) {
			return true
		}
	}
	return false
}

func awkSyntaxBlank(text string) string {
	open := awkOpenMask(text)
	b := []byte(text)
	start := -1
	for i := 0; i <= len(text); i++ {
		if i < len(text) && !tokenDelimiter(text[i]) {
			if start < 0 {
				start = i
			}
			continue
		}
		if start >= 0 && i-start == 1 && text[start] == '/' && open[start] {
			b[start] = ' '
		}
		start = -1
	}
	return string(b)
}

func awkOpenMask(text string) []bool {
	open := make([]bool, len(text))
	var a awkScan
	for i := 0; i < len(text); i++ {
		next, stop := a.step(text, i, open)
		if stop {
			break
		}
		i = next
	}
	return open
}

type awkScan struct {
	inStr, sawSlash bool
}

func (a *awkScan) step(text string, i int, open []bool) (int, bool) {
	c := text[i]
	switch {
	case a.inStr:
		switch c {
		case '\\':
			return i + 1, false
		case '"':
			a.inStr = false
		}
	case c == '"':
		if a.sawSlash {
			return i, true
		}
		a.inStr = true
	case c == '#' || awkEscapedQuoteAt(text, i):
		return i, true
	default:
		open[i] = true
		if c == '/' {
			a.sawSlash = true
		}
	}
	return i, false
}

func awkEscapedQuoteAt(text string, i int) bool {
	return text[i] == '\\' && i+1 < len(text) && text[i+1] == '"'
}

func (sc *homeScan) scanAwkProgram(w shWord) {
	if w.dollar || w.subst || w.split || w.glob || w.bslash || !wholeQuoted(w.text) || w.text[0] != '\'' ||
		!awkProgramPure(w.text[1:len(w.text)-1]) {
		sc.scanWord(w)
		return
	}
	w.text = awkOperatorBlank(awkSyntaxBlank(w.text))
	sc.scanWord(w)
}

func awkOperatorBlank(text string) string {
	open := awkOpenMask(text)
	b := []byte(text)
	forEachAwkToken(text, func(start, end int) {
		lo, hi := awkTokenCore(text, start, end)
		if open[lo] && awkOperatorToken(text[lo:hi]) {
			for j := lo; j < hi; j++ {
				b[j] = ' '
			}
		}
	})
	return string(b)
}

func forEachAwkToken(text string, fn func(start, end int)) {
	start := -1
	for i := 0; i <= len(text); i++ {
		if i < len(text) && !tokenDelimiter(text[i]) {
			if start < 0 {
				start = i
			}
			continue
		}
		if start >= 0 {
			fn(start, i)
		}
		start = -1
	}
}

func awkTokenCore(text string, lo, hi int) (int, int) {
	if hi == len(text) && hi-lo > 1 && text[hi-1] == '\'' {
		hi--
	}
	if lo == 0 && hi-lo > 1 && text[lo] == '\'' {
		lo++
	}
	return lo, hi
}

func awkOperatorToken(tok string) bool {
	if tok == "~" {
		return true
	}
	return strings.IndexByte(tok, '/') >= 0 && strings.Trim(tok, "/") != "" && strings.Trim(tok, `/\.`) == ""
}

func textLineOK(parsed []shWord) bool {
	for i, w := range parsed {
		if w.brk && i > 0 && !parsed[i-1].brk && strings.HasPrefix(w.op, "(") {
			return false
		}
	}
	return noRedefiningHead(parsed)
}

func searchLineOK(parsed []shWord) bool {
	for i, w := range parsed {
		if w.brk && i > 0 && !parsed[i-1].brk && strings.HasPrefix(w.op, "(") && !strings.HasSuffix(parsed[i-1].text, "$") {
			return false
		}
	}
	return noRedefiningHead(parsed)
}

func noRedefiningHead(parsed []shWord) bool {
	for _, cmd := range splitCommands(parsed) {
		switch commandHead(cmd.words) {
		case "alias", "unalias", "function", "eval", "source", ".", "hash", "enable", "builtin", "command":
			return false
		}
	}
	return true
}

type listCommand struct {
	words         []shWord
	before, after string
}

func splitCommands(parsed []shWord) []listCommand {
	n, inCmd := 0, false
	for i := range parsed {
		if parsed[i].brk {
			inCmd = false
		} else if !inCmd {
			inCmd = true
			n++
		}
	}
	if n == 0 {
		return nil
	}
	out := make([]listCommand, 0, n)
	before := ""
	for i := 0; i <= len(parsed); {
		j := i
		for j < len(parsed) && !parsed[j].brk {
			j++
		}
		after := ""
		if j < len(parsed) {
			after = parsed[j].op
		}
		if j > i {
			out = append(out, listCommand{words: parsed[i:j], before: before, after: after})
		}
		before = after
		i = j + 1
	}
	return out
}

func shellKeyword(t string) bool {
	switch t {
	case "do", "then", "else", "elif", "if", "while", "until", "!", "{", "time":
		return true
	}
	return false
}

func commandHead(words []shWord) string {
	for _, w := range words {
		if shellKeyword(w.text) || plainAssignment(w) {
			continue
		}
		return w.text
	}
	return ""
}

func plainAssignment(w shWord) bool {
	i := strings.IndexByte(w.text, '=')
	if w.brk || i < 1 || (w.text[0] >= '0' && w.text[0] <= '9') {
		return false
	}
	for k := 0; k < i; k++ {
		if !isIdentChar(w.text[k]) {
			return false
		}
	}
	return true
}

func wrapperWord(name string) bool {
	switch name {
	case "command", "builtin", "exec", "env", "nohup", "time":
		return true
	}
	return false
}

func effHeadAt(words []shWord) int {
	for i := 0; i < len(words); i++ {
		w := words[i]
		if w.brk || plainAssignment(w) {
			continue
		}
		name := dequoteShellWord(w.text)
		if name != "time" && shellKeyword(w.text) {
			continue
		}
		if !wrapperWord(name) {
			return i
		}
		i = effHeadAtSkipOpts(words, i, name)
	}
	return -1
}

func effHeadAtSkipOpts(words []shWord, i int, name string) int {
	for i+1 < len(words) && !words[i+1].brk {
		o := dequoteShellWord(words[i+1].text)
		if len(o) < 2 || o[0] != '-' {
			break
		}
		i++
		if effHeadAtOptTakesValue(name, o) {
			i++
		}
	}
	return i
}

func effHeadAtOptTakesValue(name, o string) bool {
	switch name {
	case "exec":
		return o == "-a"
	case "env":
		return o == "-u" || o == "-C" || o == "-S" || o == "-P"
	}
	return false
}

func writtenNames(head string, args []shWord) (names []string, unreadable bool) {
	var raws []string
	switch head {
	case "read", "mapfile", "readarray":
		raws = writtenNamesReadWords(head, args)
	case "getopts":
		if len(args) >= 2 {
			raws = []string{args[1].text}
		}
	case "printf":
		raws = writtenNamesPrintfWords(args)
	}
	for _, raw := range raws {
		n, bad := writtenNamesWord(raw)
		if bad {
			unreadable = true
		} else if n != "" {
			names = append(names, n)
		}
	}
	return names, unreadable
}

func nameListHead(head string) bool {
	switch head {
	case "unset", "export", "readonly", "declare", "typeset", "local", "let":
		return true
	}
	return false
}

func unreadableNameWords(args []shWord) bool {
	for _, w := range args {
		name, _, _ := strings.Cut(w.text, "=")
		if strings.ContainsAny(name, "{}*?[$`\\") {
			return true
		}
	}
	return false
}

func writtenNamesWord(raw string) (name string, bad bool) {
	d := dequoteShellWord(raw)
	if strings.ContainsAny(d, "$`\\") {
		return "", true
	}
	if n := varNameOf(d); n != "" && (n[0] < '0' || n[0] > '9') {
		return n, false
	}
	return "", false
}

func writtenNamesReadWords(head string, args []shWord) []string {
	valueOpts := "dinNptu"
	if head != "read" {
		valueOpts = "dnOsuCc"
	}
	var raws []string
	for j := 0; j < len(args); j++ {
		w := args[j]
		if w.brk || w.rop != "" || w.fd {
			continue
		}
		if o := dequoteShellWord(w.text); len(o) > 1 && o[0] == '-' {
			if o != "--" && strings.IndexByte(valueOpts, o[len(o)-1]) >= 0 {
				j++
			}
			continue
		}
		raws = append(raws, w.text)
	}
	return raws
}

func writtenNamesPrintfWords(args []shWord) []string {
	var raws []string
	for j := 0; j < len(args); j++ {
		o := dequoteShellWord(args[j].text)
		switch {
		case o == "-v" && j+1 < len(args):
			raws = append(raws, args[j+1].text)
			j++
		case len(o) > 2 && strings.HasPrefix(o, "-v"):
			raws = append(raws, o[2:])
		}
	}
	return raws
}

type safeVar struct {
	val  string
	loop bool
}

func plainRelName(t string) bool {
	if t == "" || !isIdentChar(t[0]) {
		return false
	}
	for i := 0; i < len(t); i++ {
		if !isIdentChar(t[i]) && t[i] != '.' && t[i] != '-' {
			return false
		}
	}
	return true
}

const knownVarValueMax = 4096

func expandKnownVars(text string, vars map[string]safeVar, homeKnown, allowLoop bool) (string, bool) {
	var b strings.Builder
	for i := 0; i < len(text); i++ {
		if b.Len() > knownVarValueMax {
			return "", false
		}
		if text[i] != '$' {
			b.WriteByte(text[i])
			continue
		}
		name, end, ok := expandKnownVarsRef(text, i)
		if !ok {
			return "", false
		}
		val, ok := expandKnownVarsValue(name, vars, homeKnown, i != 0 || !allowLoop)
		if !ok {
			return "", false
		}
		b.WriteString(val)
		i = end - 1
	}
	return b.String(), b.Len() <= knownVarValueMax
}

func expandKnownVarsRef(text string, i int) (name string, end int, ok bool) {
	j, k, brace := expandKnownVarsBounds(text, i)
	if !expandKnownVarsWellFormed(text, j, k, brace) {
		return "", 0, false
	}
	name, end = text[j:k], k
	if brace {
		end++
	}
	if end < len(text) && text[end] == '{' {
		return "", 0, false
	}
	return name, end, true
}

func expandKnownVarsBounds(text string, i int) (j, k int, brace bool) {
	j = i + 1
	if j < len(text) && text[j] == '{' {
		brace = true
		j++
	}
	k = j
	for k < len(text) && isIdentChar(text[k]) {
		k++
	}
	return j, k, brace
}

func expandKnownVarsWellFormed(text string, j, k int, brace bool) bool {
	if k == j || (text[j] >= '0' && text[j] <= '9') {
		return false
	}
	if brace {
		return k < len(text) && text[k] == '}'
	}
	return k >= len(text) || (text[k] != ':' && text[k] != '[')
}

func expandKnownVarsValue(name string, vars map[string]safeVar, homeKnown, loopBlocked bool) (string, bool) {
	v, ok := vars[name]
	switch {
	case ok && v.loop && loopBlocked:
		return "", false
	case ok:
		return v.val, true
	case name == "HOME" && homeKnown:
		return primaryHome(), true
	}
	return "", false
}

func lineSafeVars(parsed []shWord) []map[string]safeVar {
	out, _ := lineSafeVarsW(parsed)
	return out
}

func lineSafeVarsWB(parsed []shWord, budget *safeVarBudget) ([]map[string]safeVar, map[string]bool) {
	return lineSafeVarsWParens(parsed, budget, false)
}

func lineSafeVarsWParens(parsed []shWord, budget *safeVarBudget, parens bool) ([]map[string]safeVar, map[string]bool) {
	cmds := splitCommands(parsed)
	marks, ok := lineParenGate(parsed, cmds, parens)
	if !ok {
		return nil, nil
	}
	sc := &lineSafeVarsWScan{taint: map[string]bool{}, written: map[string]bool{}, absOK: noDotDotWord(parsed)}
	infos := make([]lineSafeVarsWInfo, len(cmds))
	for i, c := range cmds {
		info, ok := sc.step(c, parens && (marks.inSubst[i] || marks.opens[i]))
		if !ok {
			return nil, nil
		}
		infos[i] = info
	}
	for n := range sc.taint {
		sc.written[n] = true
	}
	for n := range sc.dyn {
		sc.written[n] = true
	}
	if sc.written["IFS"] {
		return nil, sc.written
	}
	return lineSafeVarsWFollow(cmds, infos, sc.taint, sc.dyn, budget), sc.written
}

type lineSafeVarsWInfo struct {
	depth     int
	loopName  string
	always    bool
	allAssign bool
}

type lineSafeVarsWScan struct {
	taint   map[string]bool
	written map[string]bool
	dyn     map[string]bool
	depth   int
	absOK   bool
	carry   bool
}

func (sc *lineSafeVarsWScan) step(c listCommand, subst bool) (lineSafeVarsWInfo, bool) {
	head, hi, ok := sc.headNames(c)
	if !ok {
		return lineSafeVarsWInfo{}, false
	}
	first := c.words[0].text
	sc.taintEmptyHead(c.words, hi)
	sc.dynHead(c, hi)
	depth := sc.blockRun(c.words)
	info := lineSafeVarsWInfo{depth: depth, always: lineSafeVarsWAlways(c, first, depth) && !subst}
	switch head {
	case "eval", "source", ".", "trap":
		return info, false
	case "read", "mapfile", "readarray", "getopts", "select", "declare", "typeset", "local",
		"export", "readonly", "unset", "let", "printf", "set", "shift":
		sc.taintWords(c.words)
	case "for":
		info.loopName = sc.forLoop(c, first, hi)
	}
	info.allAssign, ok = sc.assignWords(c)
	if !ok {
		return info, false
	}
	if info.allAssign && !info.always {
		sc.taintAssigned(c.words)
	}
	return info, true
}

func (sc *lineSafeVarsWScan) blockRun(words []shWord) int {
	at := sc.depth
	for _, w := range words {
		switch w.text {
		case "done", "fi", "esac", "}":
			if sc.depth > 0 {
				sc.depth--
			}
			return sc.depth
		case "for", "case", "select":
			at = sc.depth
			sc.depth++
			return at
		case "while", "until", "if", "{":
			at = sc.depth
			sc.depth++
		case "do", "then", "else", "elif", "!", "time":
		default:
			return at
		}
	}
	return at
}

func (sc *lineSafeVarsWScan) taintAssigned(words []shWord) {
	for _, w := range words {
		n, _, _ := strings.Cut(w.text, "=")
		sc.taint[n] = true
	}
}

func (sc *lineSafeVarsWScan) headNames(c listCommand) (head string, hi int, ok bool) {
	hi = effHeadAt(c.words)
	if hi < 0 {
		return "", hi, true
	}
	head = dequoteShellWord(c.words[hi].text)
	names, unreadable := writtenNames(head, c.words[hi+1:])
	if nameListHead(head) && unreadableNameWords(c.words[hi+1:]) {
		unreadable = true
	}
	if unreadable {
		return "", hi, false
	}
	for _, n := range names {
		sc.taint[n] = true
	}
	return head, hi, true
}

func lineSafeVarsWAlways(c listCommand, first string, depth int) bool {
	return depth == 0 && !shellKeyword(first) &&
		(c.before == "" || strings.Trim(c.before, ";\n") == "") &&
		c.after != "&" && !strings.Contains(c.after, "|")
}

func (sc *lineSafeVarsWScan) taintWords(words []shWord) {
	taintNameWords(words, sc.taint)
}

func taintNameWords(words []shWord, m map[string]bool) {
	for _, w := range words {
		d := dequoteShellWord(w.text)
		n, _, _ := strings.Cut(d, "=")
		if n == "" {
			continue
		}
		m[n] = true
		m[varNameOf(n)] = true
		if strings.HasPrefix(n, "-v") {
			m[varNameOf(n[2:])] = true
		}
	}
}

func lineSafeVarsWPlainFor(c listCommand, first string, absOK bool) bool {
	plain := first == "for" && len(c.words) >= 4 && c.words[2].text == "in"
	for _, w := range c.words[min(3, len(c.words)):] {
		if !literalWord(w) || !(plainRelName(w.text) || (absOK && plainAbsPath(w.text))) {
			plain = false
		}
	}
	return plain
}

func noDotDotWord(parsed []shWord) bool {
	for _, w := range parsed {
		if strings.Contains(w.text, "..") {
			return false
		}
	}
	return true
}

func plainAbsPath(t string) bool {
	if len(t) < 2 || t[0] != '/' || strings.Contains(t, "//") || !plainPathBytes(t[1:]) {
		return false
	}
	if first, _, _ := strings.Cut(t[1:], "/"); first == "proc" || first == "dev" || first == "sys" {
		return false
	}
	f := foldPath(t)
	return !procRootPath(f) && !tokenIsDataHomeOrAncestor(f) && !tokenIsInDataHome(f)
}

func plainPathBytes(t string) bool {
	for i := 0; i < len(t); i++ {
		if !isIdentChar(t[i]) && t[i] != '.' && t[i] != '-' && t[i] != '/' {
			return false
		}
	}
	return true
}

func (sc *lineSafeVarsWScan) forLoop(c listCommand, first string, hi int) string {
	if lineSafeVarsWPlainFor(c, first, sc.absOK) {
		sc.written[c.words[1].text] = true
		return c.words[1].text
	}
	if len(c.words) >= 2 {
		sc.taint[c.words[1].text] = true
		if hi >= 0 && hi+1 < len(c.words) {
			sc.taint[dequoteShellWord(c.words[hi+1].text)] = true
		}
	}
	return ""
}

func lineSafeVarsWAssignName(text string) (n string, bad bool) {
	n, _, _ = strings.Cut(text, "=")
	n = strings.TrimSuffix(n, "+")
	return n, n == "" || !plainRelName(n) || strings.ContainsAny(n, ".-")
}

func (sc *lineSafeVarsWScan) assignWords(c listCommand) (allAssign, ok bool) {
	allAssign = true
	for _, w := range c.words {
		plain, good := sc.assignWord(w)
		if !good {
			return false, false
		}
		if !plain {
			allAssign = false
		}
	}
	return allAssign, true
}

func (sc *lineSafeVarsWScan) assignWord(w shWord) (plain, ok bool) {
	plain = plainAssignment(w)
	if w.brk || !rawAssignment(w.text) {
		return plain, true
	}
	n, bad := lineSafeVarsWAssignName(w.text)
	if bad {
		sc.written["HOME"] = true
	} else {
		sc.written[n] = true
	}
	if plain {
		return true, true
	}
	if bad {
		return false, false
	}
	sc.taint[n] = true
	return false, true
}

type lineSafeVarsWLoop struct {
	name  string
	depth int
}

func lineSafeVarsWFollow(cmds []listCommand, infos []lineSafeVarsWInfo, taint, dyn map[string]bool, budget *safeVarBudget) []map[string]safeVar {
	cur := map[string]safeVar{}
	var loops []lineSafeVarsWLoop
	out := make([]map[string]safeVar, len(cmds))
	budget = budget.start()
	for i, c := range cmds {
		info := infos[i]
		for len(loops) > 0 && info.depth <= loops[len(loops)-1].depth {
			delete(cur, loops[len(loops)-1].name)
			loops = loops[:len(loops)-1]
		}
		snap := make(map[string]safeVar, len(cur))
		for k, v := range cur {
			snap[k] = v
		}
		out[i] = snap
		if info.loopName != "" && !taint[info.loopName] && !dyn[info.loopName] {
			cur[info.loopName] = safeVar{val: "x", loop: true}
			loops = append(loops, lineSafeVarsWLoop{info.loopName, info.depth})
		}
		if info.allAssign && info.always {
			lineSafeVarsWApply(cur, c.words, taint, dyn, budget)
		}
	}
	return out
}

func lineSafeVarsWApply(cur map[string]safeVar, words []shWord, taint, dyn map[string]bool, budget *safeVarBudget) {
	for _, w := range words {
		name, raw, _ := strings.Cut(w.text, "=")
		if taint[name] {
			continue
		}
		if !budget.fits(name, raw, cur) {
			delete(cur, name)
			continue
		}
		if val, ok := literalAssignValue(raw, cur); ok && (!dyn[name] || dataHomeOrAbove(val)) {
			cur[name] = safeVar{val: val}
		} else {
			delete(cur, name)
		}
	}
}

func literalAssignValue(raw string, vars map[string]safeVar) (string, bool) {
	if strings.ContainsAny(raw, "'\\`") {
		return "", false
	}
	if strings.Contains(raw, `"`) {
		if len(raw) < 2 || raw[0] != '"' || raw[len(raw)-1] != '"' || strings.Contains(raw[1:len(raw)-1], `"`) {
			return "", false
		}
		raw = raw[1 : len(raw)-1]
	}
	if strings.ContainsAny(raw, " \t\r\n*?[]{}") {
		return "", false
	}
	val, ok := expandKnownVars(raw, vars, true, false)
	if !ok || strings.ContainsAny(val, " \t\r\n*?[]{}") {
		return "", false
	}
	return val, true
}

type wordVars struct {
	val        string
	subs       int
	headAt     int
	tailAt     int
	overs      int
	unk        int
	name       string
	unresolved bool
	lead       bool
	opaque     bool
	over       bool
	overDots   bool
}

type wordVarsOpts struct {
	loose     bool
	openSubst bool
}

func closeBrace(text string, from int) int {
	depth := 1
	for i := from; i < len(text); i++ {
		switch text[i] {
		case '\\':
			i++
		case '{':
			depth++
		case '}':
			depth--
			if depth == 0 {
				return i
			}
		}
	}
	return -1
}

func closeParen(text string, open int) int {
	depth := 0
	for i := open; i < len(text); i++ {
		switch text[i] {
		case '\\':
			i++
		case '(':
			depth++
		case ')':
			depth--
			if depth == 0 {
				return i
			}
		}
	}
	return -1
}

func ansiCEnd(text string, from int) int {
	for i := from; i < len(text); i++ {
		switch text[i] {
		case '\\':
			i++
		case '\'':
			return i
		}
	}
	return -1
}

func hexRun(s string, limit int) (n uint64, w int) {
	for w < limit && w < len(s) {
		c := s[w]
		var d byte
		switch {
		case c >= '0' && c <= '9':
			d = c - '0'
		case c >= 'a' && c <= 'f':
			d = c - 'a' + 10
		case c >= 'A' && c <= 'F':
			d = c - 'A' + 10
		default:
			return n, w
		}
		n = n<<4 | uint64(d)
		w++
	}
	return n, w
}

func ansiCDecode(s string) (string, bool) {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] != '\\' {
			b.WriteByte(s[i])
			continue
		}
		i++
		if i >= len(s) {
			return "", false
		}
		next, ok := ansiCDecodeEscape(&b, s, i)
		if !ok {
			return "", false
		}
		i = next
	}
	out := b.String()
	if z := strings.IndexByte(out, 0); z >= 0 {
		out = out[:z]
	}
	return out, true
}

const ansiCDecodeSimplePairs = "a\a" + "b\b" + "e\x1b" + "E\x1b" + "f\f" +
	"n\n" + "r\r" + "t\t" + "v\v" + "\\\\" + "''" + "\"\"" + "??"

func ansiCDecodeSimple(e byte) (byte, bool) {
	for i := 0; i+1 < len(ansiCDecodeSimplePairs); i += 2 {
		if ansiCDecodeSimplePairs[i] == e {
			return ansiCDecodeSimplePairs[i+1], true
		}
	}
	return 0, false
}

func ansiCDecodeEscape(b *strings.Builder, s string, i int) (int, bool) {
	e := s[i]
	if v, ok := ansiCDecodeSimple(e); ok {
		b.WriteByte(v)
		return i, true
	}
	switch e {
	case 'x':
		return ansiCDecodeHex(b, s, i), true
	case 'u', 'U':
		return ansiCDecodeUnicode(b, s, i), true
	case 'c':
		if i+1 >= len(s) {
			return i, false
		}
		b.WriteByte(s[i+1] & 0x1f)
		return i + 1, true
	}
	if e >= '0' && e <= '7' {
		return ansiCDecodeOctal(b, s, i), true
	}
	b.WriteByte('\\')
	b.WriteByte(e)
	return i, true
}

func ansiCDecodeHex(b *strings.Builder, s string, i int) int {
	n, w := hexRun(s[i+1:], 2)
	if w == 0 {
		b.WriteString(`\x`)
		return i
	}
	b.WriteByte(byte(n))
	return i + w
}

func ansiCDecodeUnicode(b *strings.Builder, s string, i int) int {
	limit := 4
	if s[i] == 'U' {
		limit = 8
	}
	n, w := hexRun(s[i+1:], limit)
	if w == 0 {
		b.WriteByte('\\')
		b.WriteByte(s[i])
		return i
	}
	b.WriteRune(rune(n))
	return i + w
}

func ansiCDecodeOctal(b *strings.Builder, s string, i int) int {
	n, w := int(s[i]-'0'), 1
	for w < 3 && i+w < len(s) && s[i+w] >= '0' && s[i+w] <= '7' {
		n = n*8 + int(s[i+w]-'0')
		w++
	}
	b.WriteByte(byte(n))
	return i + w - 1
}

func decodeAnsiCWords(cmd string) (string, bool) {
	if !strings.Contains(cmd, "$'") || !strings.Contains(cmd, `\`) {
		return "", false
	}
	var b strings.Builder
	changed := false
	var q byte
	for i := 0; i < len(cmd); i++ {
		c := cmd[i]
		if c == '\\' && q != '\'' {
			i = decodeAnsiCWordsEscape(&b, cmd, i)
			continue
		}
		if end, ok := decodeAnsiCWordsText(&b, cmd, i, q); ok {
			changed = true
			i = end
			continue
		}
		q = decodeAnsiCWordsQuote(q, c)
		b.WriteByte(c)
	}
	if !changed {
		return "", false
	}
	return b.String(), true
}

func decodeAnsiCWordsEscape(b *strings.Builder, cmd string, i int) int {
	b.WriteByte(cmd[i])
	if i+1 < len(cmd) {
		i++
		b.WriteByte(cmd[i])
	}
	return i
}

func decodeAnsiCWordsQuote(q, c byte) byte {
	switch {
	case q != 0:
		if c == q {
			return 0
		}
		return q
	case c == '\'' || c == '"':
		return c
	}
	return 0
}

func decodeAnsiCWordsText(b *strings.Builder, cmd string, i int, q byte) (end int, ok bool) {
	if q != 0 || cmd[i] != '$' || i+1 >= len(cmd) || cmd[i+1] != '\'' {
		return 0, false
	}
	e := ansiCEnd(cmd, i+2)
	if e < 0 || !strings.Contains(cmd[i+2:e], `\`) {
		return 0, false
	}
	s, ok := ansiCDecode(cmd[i+2 : e])
	if !ok {
		return 0, false
	}
	b.WriteString(ansiCPlainWord(s))
	return e, true
}

func ansiCPlainWord(s string) string {
	plain := s != ""
	for i := 0; i < len(s) && plain; i++ {
		c := s[i]
		plain = c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || strings.IndexByte("._/-+,@%", c) >= 0
	}
	if plain {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

func leadTailReachesDataHome(tail string) bool {
	if tail == "" || tail[0] != '/' || strings.ContainsAny(tail, "*?[{") {
		return true
	}
	segs, dotdot := leadTailReachesDataHomeSegs(tail)
	if dotdot || len(segs) == 0 {
		return true
	}
	for _, anchor := range dataHomeAnchors() {
		if leadTailReachesDataHomeAnchor(segs, anchor) {
			return true
		}
	}
	return false
}

func leadTailReachesDataHomeSegs(tail string) (segs []string, dotdot bool) {
	for s := range strings.SplitSeq(foldPath(tail), "/") {
		switch s {
		case "", ".":
		case "..":
			return nil, true
		default:
			segs = append(segs, s)
		}
	}
	return segs, false
}

func leadTailReachesDataHomeAnchor(segs []string, anchor string) bool {
	var dir []string
	for s := range strings.SplitSeq(foldPath(anchor), "/") {
		if s != "" && s != "." {
			dir = append(dir, s)
		}
	}
	for m := len(segs); m <= len(dir); m++ {
		if slices.Equal(dir[m-len(segs):m], segs) {
			return true
		}
	}
	return false
}

func headReachesDataHome(head string) (home, proc bool) {
	h := foldPath(head)
	if h == "" {
		return false, false
	}
	alts := []string{h}
	if strings.IndexByte(h, '{') >= 0 {
		var truncated bool
		alts, truncated = expandBracesT(h, 0)
		if truncated {
			home, proc = braceTruncatedHomeProc(h)
		}
	}
	for _, a := range alts {
		ah, ap := headAltReaches(a)
		home = home || ah
		proc = proc || ap
	}
	return home, proc
}

func headAltReaches(h string) (home, proc bool) {
	x := expandHomeToken(h)
	if x == "" {
		return false, false
	}
	if x[0] == '~' {
		return true, true
	}
	if !absFolded(x) {
		return false, false
	}
	x = cleanAbsFolded(x)
	if strings.HasSuffix(h, "/") && !strings.HasSuffix(x, "/") {
		x += "/"
	}
	segs := strings.Split(x, "/")
	full, last := segs[:len(segs)-1], segs[len(segs)-1]
	return headAltReachesHome(full, last), x[0] == '/' && headAltReachesProc(full, last)
}

func headAltReachesHome(full []string, last string) bool {
	for _, anchor := range dataHomeAnchors() {
		target := strings.Split(strings.TrimRight(foldPath(anchor), "/"), "/")
		for n := 1; n <= len(target); n++ {
			if segsStartTarget(full, last, target[:n]) {
				return true
			}
		}
	}
	return false
}

func headAltReachesProc(full []string, last string) bool {
	if len(full) >= 2 {
		return cwdGlob(full[1], "proc")
	}
	return cwdGlob(last+"*", "proc")
}

func segsStartTarget(full []string, last string, target []string) bool {
	m, n := len(full), len(target)
	if m > n {
		return false
	}
	for i := 0; i < m; i++ {
		if !cwdGlob(full[i], target[i]) {
			return false
		}
	}
	if m == n {
		return last == ""
	}
	return cwdGlob(last+"*", target[m])
}

func expandWordVars(text string, vars map[string]safeVar, homeKnown, allowLoop bool) (wordVars, bool) {
	return expandWordVarsOpts(text, vars, homeKnown, allowLoop, wordVarsOpts{})
}

func expandWordVarsOpts(text string, vars map[string]safeVar, homeKnown, allowLoop bool, o wordVarsOpts) (wordVars, bool) {
	sc := &expandWordVarsScan{text: text, vars: vars, homeKnown: homeKnown, allowLoop: allowLoop, o: o}
	for sc.i = 0; sc.i < len(text); sc.i++ {
		if !sc.step() {
			return wordVars{}, false
		}
	}
	if sc.q != 0 {
		return wordVars{}, false
	}
	sc.r.val = sc.b.String()
	return sc.r, true
}

type expandWordVarsScan struct {
	text      string
	vars      map[string]safeVar
	homeKnown bool
	allowLoop bool
	o         wordVarsOpts
	r         wordVars
	b         strings.Builder
	q         byte
	i         int
	overSeen  map[string]bool
}

func (sc *expandWordVarsScan) unknown(subst bool) {
	if !sc.r.unresolved {
		sc.r.headAt = sc.b.Len()
	}
	sc.r.unk++
	sc.r.name = ""
	sc.r.unresolved = true
	sc.r.lead = sc.r.lead || (sc.b.Len() == 0 && !subst)
	sc.r.tailAt = sc.b.Len()
}

func (sc *expandWordVarsScan) opaqueUnknown(subst bool) {
	sc.unknown(subst)
	sc.r.opaque = true
}

func (sc *expandWordVarsScan) unclosed() {
	sc.opaqueUnknown(false)
	sc.q = 0
	sc.i = len(sc.text)
}

func (sc *expandWordVarsScan) looseUnknown(i int) bool {
	if !sc.o.loose {
		return false
	}
	sc.opaqueUnknown(false)
	sc.i = i
	return true
}

func (sc *expandWordVarsScan) braceUnknown(j int) bool {
	if !sc.o.loose {
		return false
	}
	end := closeBrace(sc.text, j)
	if end < 0 {
		sc.unclosed()
		return true
	}
	sc.opaqueUnknown(false)
	sc.i = end
	return true
}

func (sc *expandWordVarsScan) step() bool {
	c := sc.text[sc.i]
	switch {
	case sc.q == '\'':
		if c == '\'' {
			sc.q = 0
		} else {
			sc.b.WriteByte(c)
		}
		return true
	case c == '\\':
		return sc.backslash()
	case c == '`':
		return sc.backtick()
	case c == '\'' && sc.q == 0:
		sc.q = '\''
		return true
	case c == '"':
		sc.toggleDouble()
		return true
	case c != '$':
		sc.b.WriteByte(c)
		return true
	}
	return sc.dollar()
}

func (sc *expandWordVarsScan) toggleDouble() {
	if sc.q == '"' {
		sc.q = 0
	} else {
		sc.q = '"'
	}
}

func (sc *expandWordVarsScan) backslash() bool {
	if !sc.o.loose || sc.i+1 >= len(sc.text) {
		return false
	}
	sc.r.opaque = true
	n := sc.text[sc.i+1]
	if sc.q == '"' && strings.IndexByte("$`\"\\", n) < 0 {
		sc.b.WriteByte('\\')
		return true
	}
	sc.b.WriteByte(n)
	sc.i++
	return true
}

func (sc *expandWordVarsScan) backtick() bool {
	if !sc.o.loose {
		return false
	}
	if end := strings.IndexByte(sc.text[sc.i+1:], '`'); end >= 0 {
		sc.i += 1 + end
	} else {
		sc.i = len(sc.text)
	}
	sc.opaqueUnknown(true)
	return true
}

func (sc *expandWordVarsScan) dollar() bool {
	j, k, brace := expandKnownVarsBounds(sc.text, sc.i)
	switch {
	case k == j:
		return sc.dollarNoName(j, brace)
	case sc.text[j] >= '0' && sc.text[j] <= '9':
		return sc.dollarDigit(j, brace)
	}
	return sc.dollarName(j, k, brace)
}

func (sc *expandWordVarsScan) dollarNoName(j int, brace bool) bool {
	if brace {
		return sc.braceUnknown(j)
	}
	if j < len(sc.text) {
		return sc.dollarSpecial(j)
	}
	if sc.o.openSubst {
		sc.opaqueUnknown(true)
		return true
	}
	sc.b.WriteByte('$')
	return true
}

func (sc *expandWordVarsScan) dollarSpecial(j int) bool {
	d := sc.text[j]
	switch {
	case d == '\'' && sc.q == 0:
		return sc.dollarSingle(j)
	case d == '"' && sc.q == 0:
		sc.dollarDouble(j)
		return true
	case strings.IndexByte("({@*#?!-$", d) >= 0:
		return sc.dollarParam(j, d)
	}
	sc.b.WriteByte('$')
	return true
}

func (sc *expandWordVarsScan) dollarSingle(j int) bool {
	text := sc.text
	end := strings.IndexByte(text[j+1:], '\'')
	if end >= 0 && strings.IndexByte(text[j+1:j+1+end], '\\') < 0 {
		sc.b.WriteString(text[j+1 : j+1+end])
		sc.i = j + 1 + end
		return true
	}
	if !sc.o.loose {
		return false
	}
	e := ansiCEnd(text, j+1)
	if e < 0 {
		return false
	}
	sc.r.opaque = true
	if s, ok := ansiCDecode(text[j+1 : e]); ok {
		sc.b.WriteString(s)
	} else {
		sc.unknown(false)
	}
	sc.i = e
	return true
}

func (sc *expandWordVarsScan) dollarDouble(j int) {
	if !sc.o.loose {
		return
	}
	e := j + 1
	for e < len(sc.text) && sc.text[e] != '"' {
		if sc.text[e] == '\\' {
			e++
		}
		e++
	}
	sc.opaqueUnknown(false)
	sc.i = min(e, len(sc.text))
}

func (sc *expandWordVarsScan) dollarParam(j int, d byte) bool {
	if !sc.o.loose {
		return false
	}
	if d == '(' {
		end := closeParen(sc.text, j)
		if end < 0 {
			end = len(sc.text) - 1
		}
		sc.opaqueUnknown(true)
		sc.i = end
		return true
	}
	sc.opaqueUnknown(false)
	sc.i = j
	return true
}

func (sc *expandWordVarsScan) dollarDigit(j int, brace bool) bool {
	if !sc.o.loose {
		return false
	}
	if brace {
		return sc.braceUnknown(j)
	}
	sc.i = j
	sc.opaqueUnknown(false)
	return true
}

func expandWordVarsZshModified(text string, k int, brace bool) bool {
	return !brace && k < len(text) && (text[k] == ':' || text[k] == '[')
}

func (sc *expandWordVarsScan) dollarName(j, k int, brace bool) bool {
	text := sc.text
	if expandWordVarsZshModified(text, k, brace) {
		return sc.looseUnknown(k - 1)
	}
	name := text[j:k]
	if brace {
		if k >= len(text) || text[k] != '}' {
			return sc.braceUnknown(j)
		}
		k++
	}
	if k < len(text) && text[k] == '{' {
		return sc.looseUnknown(k - 1)
	}
	sc.dollarValue(name)
	sc.i = k - 1
	return true
}

func (sc *expandWordVarsScan) dollarValue(name string) {
	v, ok := sc.vars[name]
	switch {
	case ok && v.loop && (sc.b.Len() != 0 || !sc.allowLoop):
		sc.unknown(false)
		sc.r.name = name
	case ok && sc.b.Len()+len(v.val) > knownVarValueMax:
		sc.unknown(false)
		sc.r.over = true
		sc.r.overs++
		sc.r.name = name
		sc.overValue(name, v.val)
	case ok:
		sc.b.WriteString(v.val)
		sc.r.subs++
	case name == "HOME" && sc.homeKnown && !strings.ContainsAny(primaryHome(), " \t\r\n*?[]{}"):
		sc.b.WriteString(primaryHome())
		sc.r.subs++
	default:
		sc.unknown(false)
		sc.r.name = name
	}
}

func (sc *expandWordVarsScan) overValue(name, val string) {
	if sc.r.overDots {
		return
	}
	if kept := sc.b.String(); val != "" && val[0] == '.' && kept != "" && kept[len(kept)-1] == '.' {
		sc.r.overDots = true
		return
	}
	if sc.overSeen[name] {
		return
	}
	if sc.overSeen == nil {
		sc.overSeen = map[string]bool{}
	}
	sc.overSeen[name] = true
	sc.r.overDots = strings.Contains(val, "..") || strings.HasSuffix(val, ".")
}

func maskSingleQuoted(text string) string {
	if strings.IndexByte(text, '\'') < 0 {
		return text
	}
	var b strings.Builder
	var q byte
	for i := 0; i < len(text); i++ {
		c := text[i]
		switch {
		case q == '\'':
			if c == '\'' {
				q = 0
			}
		case c == '\'' && q == 0:
			q = '\''
			b.WriteByte(0)
		case c == '"':
			if q == '"' {
				q = 0
			} else {
				q = '"'
			}
			b.WriteByte(c)
		default:
			b.WriteByte(c)
		}
	}
	return b.String()
}

func (sc *homeScan) resolveVars(text string) (string, bool) {
	if !strings.Contains(text, "$") || strings.Contains(text, `$"`) {
		return "", false
	}
	r, ok := expandWordVars(text, sc.vars, sc.homeKnown, true)
	if ok && r.over {
		sc.scanOverflowWord(r)
		if r.overs == r.unk {
			return r.val, true
		}
		sc.forms(r.val)
	}
	if !ok || r.unresolved || (r.subs == 0 && !strings.Contains(text, "$'")) {
		return "", false
	}
	return r.val, true
}

func (sc *homeScan) scanOverflowWord(r wordVars) {
	head := r.val[:r.headAt]
	home, proc := headReachesDataHome(head)
	sc.home = sc.home || home || tokenIsInDataHome(foldPath(head)) || r.overDots || strings.Contains(r.val, "..")
	sc.proc = sc.proc || proc
}

func bareVarBeforeBrace(text string) string {
	var b strings.Builder
	for i := 0; i < len(text); i++ {
		if j, ok := bareVarBeforeBraceAt(text, i); ok {
			b.WriteByte('$')
			b.WriteString(text[i+2 : j])
			i = j
			continue
		}
		b.WriteByte(text[i])
	}
	return b.String()
}

func bareVarBeforeBraceAt(text string, i int) (int, bool) {
	if text[i] != '$' || i+1 >= len(text) || text[i+1] != '{' {
		return 0, false
	}
	j := i + 2
	for j < len(text) && isIdentChar(text[j]) {
		j++
	}
	closed := j+1 < len(text) && text[j] == '}' && text[j+1] == '{'
	return j, j > i+2 && closed
}

func varBeforeBrace(text string) bool {
	s := bareVarBeforeBrace(text)
	for i := 0; i < len(s); i++ {
		if s[i] != '$' {
			continue
		}
		j := i + 1
		for j < len(s) && isIdentChar(s[j]) {
			j++
		}
		if j > i+1 && j < len(s) && s[j] == '{' {
			return true
		}
	}
	return false
}

func braceFirstOpaque(text string) bool {
	if strings.ContainsAny(text, "\\`") {
		return false
	}
	s := maskSingleQuoted(text)
	if !strings.Contains(s, "$") || !varBeforeBrace(s) {
		return false
	}
	_, t1 := expandBracesT(s, 0)
	_, t2 := expandBracesT(bareVarBeforeBrace(s), 0)
	return t1 || t2
}

func braceFirstAlts(text string, vars map[string]safeVar) []string {
	return braceFirstAltsHome(text, vars, false)
}

func braceFirstAltsHome(text string, vars map[string]safeVar, homeKnown bool) []string {
	if len(vars) == 0 || strings.ContainsAny(text, "\\`") || !strings.Contains(text, "{") || !strings.Contains(maskSingleQuoted(text), "$") {
		return nil
	}
	var out []string
	readings := []string{text}
	if bare := bareVarBeforeBrace(text); bare != text {
		readings = append(readings, bare)
	}
	for _, s := range readings {
		alts, _ := expandBracesT(s, 0)
		for _, a := range alts {
			if r, ok := expandWordVars(a, vars, homeKnown, true); ok && !r.unresolved {
				out = append(out, r.val)
			}
		}
	}
	return out
}

func resolveLineVarWords(cmd string) string {
	if !strings.Contains(cmd, "$") || strings.Contains(cmd, "<<") {
		return cmd
	}
	parsed := shellSplit(cmd, true)
	cmds := splitCommands(parsed)
	vars := lineSafeVars(parsed)
	if len(vars) != len(cmds) {
		return cmd
	}
	var b strings.Builder
	cur, changed := 0, false
	for ci, c := range cmds {
		for _, w := range c.words {
			at := strings.Index(cmd[cur:], w.text)
			if !resolveLineVarWordsGapOK(cmd[cur:], at) {
				return cmd
			}
			b.WriteString(cmd[cur : cur+at])
			cur += at + len(w.text)
			if val, ok := resolveLineVarWordsValue(w, vars[ci]); ok {
				b.WriteString(val)
				changed = true
				continue
			}
			b.WriteString(w.text)
		}
	}
	if !changed {
		return cmd
	}
	b.WriteString(cmd[cur:])
	return b.String()
}

func resolveLineVarWordsGapOK(rest string, at int) bool {
	return at >= 0 && strings.Trim(rest[:at], " \t\r\n;|&<>()0123456789-") == ""
}

func resolveLineVarWordsValue(w shWord, vars map[string]safeVar) (string, bool) {
	if !w.dollar || w.subst || len(vars) == 0 {
		return "", false
	}
	r, ok := expandWordVars(w.text, vars, false, true)
	if ok && r.over && isGlobWord(r.val) {
		return overflowGlobWord(), true
	}
	if !ok || r.unresolved || r.subs == 0 {
		return "", false
	}
	return r.val, true
}

func overflowGlobWord() string {
	return strings.Join(dataHomeAnchors(), "* ") + "*"
}

type varTaint struct {
	names map[string]bool
	all   bool
	hard  bool
	exact map[string]string
}

const scriptBelowKey = "\x00scriptbelow"

func (t varTaint) has(name string) bool { return t.all || t.names[name] }

func (t varTaint) named(name string) bool { return t.hard || t.names[name] }

type lineTaint struct {
	text   string
	parent *lineTaint
	done   bool
	set    varTaint
	asks   *[]taintAsk
	asked  map[string]bool
}

type taintAsk struct {
	name string
	has  bool
}

func (l *lineTaint) answers(asks []taintAsk) bool {
	for _, a := range asks {
		if l.has(a.name) != a.has {
			return false
		}
	}
	return true
}

func (l *lineTaint) has(name string) bool {
	if name == scriptBelowKey {
		return l != nil
	}
	for t := l; t != nil; t = t.parent {
		if t.asks != nil {
			if v, ok := t.asked[name]; ok {
				return v
			}
			v := t.parent.has(name)
			*t.asks = append(*t.asks, taintAsk{name: name, has: v})
			if t.asked == nil {
				t.asked = map[string]bool{}
			}
			t.asked[name] = v
			return v
		}
		if !t.done {
			t.set = lineTaintOf(shellSplit(blankQuotedHeredocBodies(t.text), true), t.parent.has)
			t.done = true
		}
		if t.set.has(name) {
			return true
		}
	}
	return false
}

func plainVarName(n string) bool {
	if n == "" || (n[0] >= '0' && n[0] <= '9') {
		return false
	}
	for i := 0; i < len(n); i++ {
		if !isIdentChar(n[i]) {
			return false
		}
	}
	return true
}

func varNameOf(w string) string {
	k := 0
	for k < len(w) && isIdentChar(w[k]) {
		k++
	}
	return w[:k]
}

func defaultAssignNames(text string, names map[string]bool) {
	for i := 0; i+2 < len(text); i++ {
		if text[i] != '$' || text[i+1] != '{' {
			continue
		}
		if name, ok := defaultAssignNamesAt(text, i+2); ok {
			names[name] = true
		}
	}
}

func defaultAssignNamesAt(text string, j int) (string, bool) {
	k := j
	for k < len(text) && isIdentChar(text[k]) {
		k++
	}
	if k == j || k >= len(text) {
		return "", false
	}
	if text[k] == '=' || (text[k] == ':' && k+1 < len(text) && text[k+1] == '=') {
		return text[j:k], true
	}
	return "", false
}

func lineTaintOf(parsed []shWord, outer func(string) bool) varTaint {
	sc := &lineTaintScan{t: varTaint{names: map[string]bool{}}}
	cmds := splitCommands(parsed)
	sc.below = outer != nil && outer(scriptBelowKey)
	safe, capped := lineSafeVarsCapped(parsed)
	if len(safe) != len(cmds) {
		safe = nil
	}
	for n := range capped {
		sc.t.names[n] = true
	}
	for ci, c := range cmds {
		var known map[string]safeVar
		if safe != nil {
			known = safe[ci]
		}
		sc.command(c, known)
	}
	sc.closeCopies(outer)
	sc.exactNames(cmds, safe)
	return sc.t
}

func lineKnownGuard(cmds []listCommand, want map[string]bool) (stable bool, bad map[string]bool) {
	bad = map[string]bool{}
	writes := map[string]int{}
	for _, c := range cmds {
		hi := guardHeadAt(c.words)
		if hi >= 0 && !noWriteHead(c.words[hi:]) {
			return false, nil
		}
		for i, w := range c.words {
			if exactLineStops(w) || writeExpansion(w.text) {
				return false, nil
			}
			text := w.text
			if name, rest, ok := guardWrite(c.words, hi, i); ok {
				writes[name]++
				if writes[name] > 1 && want[name] {
					bad[name] = true
				}
				text = rest
			}
			bareNames(text, want, bad)
		}
	}
	for n := range want {
		if shellWrittenName(n) {
			bad[n] = true
		}
	}
	return true, bad
}

func guardWrite(words []shWord, hi, i int) (name, rest string, ok bool) {
	w := words[i]
	if (hi < 0 || i < hi) && plainAssignment(w) {
		name, rest, _ = strings.Cut(w.text, "=")
		return name, rest, true
	}
	if hi >= 0 && i == hi+1 && dequoteShellWord(words[hi].text) == "for" && plainVarName(w.text) {
		return w.text, "", true
	}
	return "", "", false
}

func bareNames(text string, want, bad map[string]bool) {
	for i := 0; i < len(text); {
		c := text[i]
		if c == '$' {
			i++
			if i < len(text) && text[i] == '{' {
				i++
			}
			for i < len(text) && isIdentChar(text[i]) {
				i++
			}
			continue
		}
		if !isIdentChar(c) {
			i++
			continue
		}
		j := i
		for j < len(text) && isIdentChar(text[j]) {
			j++
		}
		if want[text[i:j]] {
			bad[text[i:j]] = true
		}
		i = j
	}
}

func noWriteHead(words []shWord) bool {
	head := dequoteShellWord(words[0].text)
	if head == "" || strings.ContainsAny(head, "$`\\") {
		return false
	}
	if strings.IndexByte(head, '/') >= 0 {
		return true
	}
	switch head {
	case "set":
		for _, w := range words[1:] {
			if !literalWord(w) || (len(w.text) > 1 && (w.text[0] == '-' || w.text[0] == '+') && strings.IndexByte(w.text, 'A') >= 0) {
				return false
			}
		}
		return true
	case "for", "case", "done", "fi", "esac", "}",
		"cd", "pushd", "popd", "dirs", "echo", "pwd", "true", "false", ":", "test", "[",
		"rg", "grep", "egrep", "fgrep", "jq", "cat", "head", "tail", "wc", "ls", "sort", "uniq",
		"cut", "tr", "sed", "awk", "find", "file", "du", "diff", "tree", "basename", "dirname",
		"realpath", "readlink", "git", "cp", "mv", "mkdir", "touch", "rm", "ln", "chmod":
		return true
	}
	return false
}

func shellWrittenName(n string) bool {
	switch n {
	case "REPLY", "MAPFILE", "OPTARG", "OPTIND", "_", "PWD", "OLDPWD", "BASH_REMATCH",
		"DIRSTACK", "COPROC", "BASH_ARGV0", "reply", "match", "MATCH", "MBEGIN", "MEND",
		"mbegin", "mend", "argv", "dirstack",
		"PATH", "path", "CDPATH", "cdpath", "FPATH", "fpath", "MANPATH", "manpath",
		"MAILPATH", "mailpath", "MODULE_PATH", "module_path", "PSVAR", "psvar", "FIGNORE", "fignore",
		"RANDOM", "SRANDOM", "SECONDS", "LINENO", "EPOCHSECONDS", "EPOCHREALTIME", "BASHPID",
		"HISTCMD", "PIPESTATUS", "pipestatus", "LINES", "COLUMNS":
		return true
	}
	return false
}

func writeExpansion(text string) bool {
	for i := 0; i+1 < len(text); i++ {
		if text[i] != '$' {
			continue
		}
		switch c := text[i+1]; {
		case c == '(':
			if i+2 < len(text) && text[i+2] == '(' {
				return true
			}
		case c == '[':
			return true
		case c == '{':
			j := i + 2
			for j < len(text) && isIdentChar(text[j]) {
				j++
			}
			if j == i+2 || j >= len(text) || text[j] != '}' {
				return true
			}
			i = j
		case isIdentChar(c):
			j := i + 1
			for j < len(text) && isIdentChar(text[j]) {
				j++
			}
			if j < len(text) && text[j] == '[' {
				return true
			}
			i = j - 1
		}
	}
	return false
}

func guardHeadAt(words []shWord) int {
	base := 0
	for {
		hi := effHeadAt(words[base:])
		if hi < 0 {
			return -1
		}
		if w := words[base+hi]; w.rop == "" && !w.fd {
			return base + hi
		}
		base += hi + 1
	}
}

type lineTaintCopy struct {
	name string
	refs []string
}

type lineTaintScan struct {
	t       varTaint
	copies  []lineTaintCopy
	homeLit map[string]string
	below   bool
	carry   bool
}

func (sc *lineTaintScan) homeLitWrite(name, raw string, plus bool, known map[string]safeVar) {
	if plus {
		return
	}
	if v, ok := literalAssignValue(raw, known); ok && len(v) <= exactValueMax && tokenIsInDataHome(foldPath(v)) && plainPathValue(v) && exactTildeValue(raw, v) {
		if sc.homeLit == nil {
			sc.homeLit = map[string]string{}
		}
		sc.homeLit[name] = v
	}
}

func exactTildeValue(raw, v string) bool {
	switch strings.Count(v, "~") {
	case 0:
		return true
	case 1:
		return strings.HasPrefix(raw, "~/") && strings.HasPrefix(v, "~/")
	}
	return false
}

func plainPathValue(v string) bool {
	for i := 0; i < len(v); i++ {
		if !isIdentChar(v[i]) && strings.IndexByte("./-~+:@%=", v[i]) < 0 {
			return false
		}
	}
	return true
}

const (
	exactNamesMax = 16
	exactValueMax = 512
)

func (sc *lineTaintScan) exactNames(cmds []listCommand, safe []map[string]safeVar) {
	if safe == nil || sc.t.all || sc.below || len(sc.homeLit) == 0 || len(sc.homeLit) > exactNamesMax {
		return
	}
	want := make(map[string]bool, len(sc.homeLit))
	for n := range sc.homeLit {
		want[n] = true
	}
	stable, bad := lineKnownGuard(cmds, want)
	if !stable {
		return
	}
	for ci, c := range cmds {
		for _, w := range c.words {
			if strings.IndexByte(w.text, '$') >= 0 {
				sc.exactWord(w, safe[ci], bad)
			}
		}
	}
	homeKnown := true
	for _, v := range sc.homeLit {
		if strings.HasPrefix(v, "~") {
			homeKnown = !lineNamesHome(cmds)
			break
		}
	}
	for name, v := range sc.homeLit {
		if bad[name] {
			continue
		}
		v, ok := exactValue(v, homeKnown)
		if !ok {
			continue
		}
		if sc.t.exact == nil {
			sc.t.exact = map[string]string{}
		}
		sc.t.exact[name] = v
	}
}

func exactValue(v string, homeKnown bool) (string, bool) {
	if !strings.HasPrefix(v, "~") {
		return v, true
	}
	home := primaryHome()
	if !homeKnown || home == "" {
		return "", false
	}
	v = expandTilde(v, home)
	if strings.IndexByte(v, '~') >= 0 || !plainPathValue(v) {
		return "", false
	}
	return v, true
}

func lineNamesHome(cmds []listCommand) bool {
	for _, c := range cmds {
		for _, w := range c.words {
			if bodyHoldsName(w.text, "HOME") {
				return true
			}
		}
	}
	return false
}

func exactLineStops(w shWord) bool {
	if w.rop == "<<" || w.rop == "<<-" {
		return true
	}
	if len(w.text) > 24 {
		return false
	}
	switch dequoteShellWord(w.text) {
	case "function", "alias", "enable":
		return true
	}
	return false
}

func (sc *lineTaintScan) exactWord(w shWord, known map[string]safeVar, bad map[string]bool) {
	refs := homeLitRefs(w.text, sc.homeLit)
	if len(refs) == 0 {
		return
	}
	read := w.dollar && !w.subst
	var r wordVars
	if read {
		r, read = expandWordVars(w.text, known, false, true)
		read = read && !r.unresolved
	}
	for _, n := range refs {
		k, ok := known[n]
		if !read || !ok || k.loop || k.val != sc.homeLit[n] {
			bad[n] = true
		}
	}
	if read {
		for _, n := range homeLitRefs(r.val, sc.homeLit) {
			bad[n] = true
		}
	}
}

func homeLitRefs(text string, want map[string]string) []string {
	var out []string
	for i := 0; i < len(text); i++ {
		if text[i] != '$' {
			continue
		}
		j := i + 1
		if j < len(text) && text[j] == '{' {
			j++
			if j < len(text) && text[j] == '!' {
				j++
			}
		}
		k := j
		for k < len(text) && isIdentChar(text[k]) {
			k++
		}
		if _, ok := want[text[j:k]]; ok && k > j && !slices.Contains(out, text[j:k]) {
			out = append(out, text[j:k])
		}
	}
	return out
}

func (sc *lineTaintScan) assign(name, raw string, plus bool, known map[string]safeVar) {
	if !plus && readableAssign(raw, known) {
		return
	}
	if knownRefsTooLong(raw, known) {
		sc.t.names[name] = true
		return
	}
	sc.homeLitWrite(name, raw, plus, known)
	if refs, ok := copyValueRefs(raw); ok && !plus {
		sc.copies = append(sc.copies, lineTaintCopy{name, refs})
		return
	}
	sc.t.names[name] = true
}

func knownRefsTooLong(raw string, known map[string]safeVar) bool {
	if len(known) == 0 || strings.IndexByte(raw, '$') < 0 {
		return false
	}
	if len(raw) >= 2 && raw[0] == '"' && raw[len(raw)-1] == '"' {
		raw = raw[1 : len(raw)-1]
	}
	return knownRefsLen(raw, known, knownVarValueMax) > knownVarValueMax
}

func knownRefsLen(text string, known map[string]safeVar, limit int) int {
	n := 0
	for i := 0; i < len(text) && n <= limit; i++ {
		if text[i] != '$' {
			n++
			continue
		}
		name, end, ok := expandKnownVarsRef(text, i)
		if !ok {
			continue
		}
		n += len(known[name].val)
		i = end - 1
	}
	return n
}

func (sc *lineTaintScan) setNames(head string, args []shWord) {
	names, unreadable := writtenNames(head, args)
	if unreadable {
		sc.t.all, sc.t.hard = true, true
	}
	for _, n := range names {
		sc.t.names[n] = true
	}
}

func (sc *lineTaintScan) command(c listCommand, known map[string]safeVar) {
	head := ""
	var args []shWord
	hi := effHeadAt(c.words)
	if hi >= 0 {
		head = dequoteShellWord(c.words[hi].text)
		args = c.words[hi+1:]
	}
	sc.dynHead(c, hi)
	sc.headCase(head, args, known)
	for _, w := range c.words {
		sc.wordAssign(w, known)
	}
}

func (sc *lineTaintScan) headCase(head string, args []shWord, known map[string]safeVar) {
	switch head {
	case "eval":
		sc.t.all, sc.t.hard = true, true
	case "source", ".", "trap":
		sc.t.all = true
	case "read", "mapfile", "readarray", "getopts":
		sc.t.names["REPLY"] = true
		sc.t.names["MAPFILE"] = true
		sc.setNames(head, args)
	case "printf":
		sc.setNames(head, args)
	case "declare", "typeset", "local", "export", "readonly", "let":
		if head == "let" && unreadableNameWords(args) {
			sc.t.all, sc.t.hard = true, true
		}
		for _, w := range args {
			sc.declareWord(head, w, known)
		}
	case "for", "select":
		sc.forArgs(args)
	}
}

func lineTaintNameref(head, o string) bool {
	return o[1] != '-' && strings.Contains(o, "n") && (head == "declare" || head == "typeset" || head == "local")
}

func (sc *lineTaintScan) declareWord(head string, w shWord, known map[string]safeVar) {
	if w.brk || w.rop != "" || w.fd {
		return
	}
	o := dequoteShellWord(w.text)
	if len(o) > 1 && o[0] == '-' {
		if lineTaintNameref(head, o) {
			sc.t.all, sc.t.hard = true, true
		}
		return
	}
	if rawAssignment(w.text) {
		return
	}
	sc.quotedAssign(o, known)
}

func (sc *lineTaintScan) quotedAssign(o string, known map[string]safeVar) {
	n := varNameOf(o)
	if n == "" || (n[0] >= '0' && n[0] <= '9') {
		if strings.ContainsAny(o, "$`") && strings.Contains(o, "=") {
			sc.t.all, sc.t.hard = true, true
		}
		return
	}
	rest := o[len(n):]
	switch {
	case strings.HasPrefix(rest, "+="):
		sc.assign(n, rest[2:], true, known)
	case strings.HasPrefix(rest, "="):
		sc.assign(n, rest[1:], false, known)
	}
}

func (sc *lineTaintScan) forArgs(args []shWord) {
	if len(args) < 1 {
		return
	}
	plain := len(args) >= 3 && dequoteShellWord(args[1].text) == "in"
	for _, w := range args[min(2, len(args)):] {
		if !(literalWord(w) && plainRelName(w.text)) && !relGlobWord(w) {
			plain = false
		}
	}
	if !plain {
		sc.setNames("read", args[:1])
	}
}

func (sc *lineTaintScan) wordAssign(w shWord, known map[string]safeVar) {
	if w.brk {
		return
	}
	defaultAssignNames(w.text, sc.t.names)
	if !rawAssignment(w.text) {
		return
	}
	name, raw, _ := strings.Cut(w.text, "=")
	plus := strings.HasSuffix(name, "+")
	name = strings.TrimSuffix(name, "+")
	if !plainVarName(name) {
		sc.t.all, sc.t.hard = true, true
		return
	}
	if name == "IFS" {
		sc.t.all, sc.t.hard = true, true
	}
	sc.assign(name, raw, plus, known)
}

func (sc *lineTaintScan) closeCopies(outer func(string) bool) {
	isTainted := func(n string) bool { return sc.t.all || sc.t.names[n] || (outer != nil && outer(n)) }
	for changed := true; changed; {
		changed = false
		for _, cp := range sc.copies {
			if sc.t.names[cp.name] {
				continue
			}
			if lineTaintAnyRef(cp.refs, isTainted) {
				sc.t.names[cp.name] = true
				changed = true
			}
		}
	}
}

func lineTaintAnyRef(refs []string, tainted func(string) bool) bool {
	for _, r := range refs {
		if tainted(r) {
			return true
		}
	}
	return false
}

func copyValueRefs(raw string) ([]string, bool) {
	raw, ok := copyValueRefsUnquote(raw)
	if !ok {
		return nil, false
	}
	refs, head, tail, ok := copyValueRefsScan(raw)
	if !ok || len(refs) == 0 {
		return nil, false
	}
	if copyValueRefsReachesHome(head, tail) {
		return nil, false
	}
	return refs, true
}

func copyValueRefsUnquote(raw string) (string, bool) {
	if !strings.Contains(raw, `"`) {
		return raw, true
	}
	if len(raw) < 2 || raw[0] != '"' || raw[len(raw)-1] != '"' || strings.Contains(raw[1:len(raw)-1], `"`) {
		return "", false
	}
	return raw[1 : len(raw)-1], true
}

func copyValueRefsScan(raw string) (refs []string, head, tail string, ok bool) {
	var lit strings.Builder
	for i := 0; i < len(raw); i++ {
		c := raw[i]
		switch {
		case c == '$':
			name, last, good := copyValueRefsName(raw, i)
			if !good {
				return nil, "", "", false
			}
			if len(refs) == 0 {
				head = lit.String()
			}
			lit.Reset()
			refs = append(refs, name)
			i = last
		case strings.IndexByte("'\\` \t\r\n*?[]{}()<>|&;!#", c) >= 0:
			return nil, "", "", false
		default:
			lit.WriteByte(c)
		}
	}
	return refs, head, lit.String(), true
}

func copyValueRefsName(raw string, i int) (name string, last int, ok bool) {
	j, k, brace := expandKnownVarsBounds(raw, i)
	if k == j || (raw[j] >= '0' && raw[j] <= '9') || (brace && (k >= len(raw) || raw[k] != '}')) {
		return "", 0, false
	}
	if brace {
		return raw[j:k], k, true
	}
	return raw[j:k], k - 1, true
}

func copyValueRefsReachesHome(head, tail string) bool {
	if head != "" {
		home, proc := headReachesDataHome(head)
		return home || proc
	}
	return tail != "" && leadTailReachesDataHome(tail)
}

func relGlobWord(w shWord) bool {
	t := w.text
	if relGlobWordFlagged(w) || t == "" || t[0] == '/' || t[0] == '~' {
		return false
	}
	return relGlobWordChars(t) && !relGlobWordDotDot(t)
}

func relGlobWordFlagged(w shWord) bool {
	return w.brk || w.dollar || w.subst || w.bslash
}

func relGlobWordChars(t string) bool {
	for i := 0; i < len(t); i++ {
		c := t[i]
		if !(isIdentChar(c) || strings.IndexByte("./-*?[]:!^=+,@%", c) >= 0) {
			return false
		}
	}
	return true
}

func relGlobWordDotDot(t string) bool {
	for seg := range strings.SplitSeq(t, "/") {
		if seg == ".." {
			return true
		}
	}
	return false
}

func readableAssign(raw string, known map[string]safeVar) bool {
	if v, ok := literalAssignValue(raw, known); ok {
		return !valueNamesDataHome(v)
	}
	if len(raw) < 2 || raw[0] != '\'' || raw[len(raw)-1] != '\'' || strings.Contains(raw[1:len(raw)-1], "'") {
		return false
	}
	v, ok := literalAssignValue(raw[1:len(raw)-1], nil)
	if !ok {
		return false
	}
	if v == "" {
		return true
	}
	f := foldPath(v)
	return !tokenIsInDataHome(f) && !tokenIsDataHomeOrAncestor(f)
}

func valueNamesDataHome(v string) bool {
	if v == "" {
		return false
	}
	f := foldPath(v)
	if tokenIsInDataHome(f) {
		return true
	}
	for _, a := range dataHomeAnchors() {
		base := strings.TrimRight(foldPath(a), "/")
		base = base[strings.LastIndexByte(base, '/')+1:]
		if base == "" {
			continue
		}
		for seg := range strings.SplitSeq(f, "/") {
			if seg == base {
				return true
			}
		}
	}
	return false
}

func deepTaint(text string, depth int, outer func(string) bool) varTaint {
	parsed := shellSplit(blankQuotedHeredocBodies(text), true)
	t := lineTaintOf(parsed, outer)
	if depth >= shellBodyMaxDepth {
		return t
	}
	own := varTaint{names: map[string]bool{}, all: t.all, hard: t.hard}
	for n := range t.names {
		own.names[n] = true
	}
	inner := func(n string) bool { return n == scriptBelowKey || own.has(n) || (outer != nil && outer(n)) }
	for _, c := range splitCommands(parsed) {
		deepTaintBodies(&t, c.words, depth, inner)
	}
	return t
}

func deepTaintBodies(t *varTaint, words []shWord, depth int, inner func(string) bool) {
	for _, b := range shellBodiesOf(words) {
		if b.over {
			t.all, t.hard = true, true
			continue
		}
		if b.opaque || b.text == "" {
			continue
		}
		bt := deepTaint(b.text, depth+1, inner)
		t.all, t.hard = t.all || bt.all, t.hard || bt.hard
		for n := range bt.names {
			t.names[n] = true
		}
	}
}

func substTaintedTails(cmd string) (string, bool) {
	t := exactFits(cmd, deepTaint(cmd, 0, nil))
	if !t.all && len(t.names) == 0 {
		return "", false
	}
	return substTainted(cmd, t, taintedCdRisk(cmd, t, false, 0), "", false)
}

func substTaintedCdDirs(cmd string) []string {
	t := exactFits(cmd, deepTaint(cmd, 0, nil))
	if (!t.all && len(t.names) == 0) || !taintedCdRisk(cmd, t, false, 0) {
		return nil
	}
	var out []string
	for _, dir := range dataHomeAncestors() {
		if sub, ok := substTainted(cmd, t, true, dir, true); ok {
			out = append(out, sub)
		}
	}
	return out
}

func dataHomeAncestors() []string {
	seen := map[string]bool{}
	var out []string
	for _, a := range dataHomeAnchors() {
		f := foldPath(a)
		if !strings.HasPrefix(f, "/") {
			continue
		}
		segs := strings.Split(strings.Trim(f, "/"), "/")
		for m := len(segs) - 1; m >= 0; m-- {
			d := "/" + strings.Join(segs[:m], "/")
			if !seen[d] {
				seen[d] = true
				out = append(out, d)
			}
		}
	}
	return out
}

func substTainted(cmd string, t varTaint, cdRisk bool, cdDir string, cdOnly bool) (string, bool) {
	anchors := dataHomeAnchors()
	if len(anchors) == 0 {
		return "", false
	}
	home := strings.TrimRight(anchors[0], `/\`)
	if home == "" {
		return "", false
	}
	if cdDir == "" {
		cdDir = home
	}
	sc := &substTaintedScan{cmd: cmd, t: t, cdRisk: cdRisk, cdDir: cdDir, cdOnly: cdOnly, home: home}
	for i := 0; i < len(cmd); i++ {
		i = sc.step(i)
	}
	if !sc.changed {
		return "", false
	}
	return string(sc.b), true
}

type substTaintedScan struct {
	cmd     string
	t       varTaint
	cdDir   string
	home    string
	b       []byte
	cw      cdWordMemo
	cdRisk  bool
	cdOnly  bool
	changed bool
	lex     quoteLex
	drop    byte
}

type cdWordMemo struct {
	start, end   int
	tailAt       int
	set, tailSet bool
	tail         bool
}

func exactTextMax(cmd string) int {
	return 4*len(cmd) + 4096
}

func exactFits(cmd string, t varTaint) varTaint {
	if len(t.exact) == 0 {
		return t
	}
	home := ""
	if anchors := dataHomeAnchors(); len(anchors) > 0 {
		home = strings.TrimRight(anchors[0], `/\`)
	}
	left := exactTextMax(cmd)
	for i := 0; i < len(cmd); i++ {
		if cmd[i] != '$' {
			continue
		}
		j, _, _ := taintVarAtXOpen(cmd, i)
		k := j
		for k < len(cmd) && isIdentChar(cmd[k]) {
			k++
		}
		if v, ok := t.exact[cmd[j:k]]; ok && len(v) > len(home) {
			if left -= len(v) - len(home); left < 0 {
				t.exact = nil
				return t
			}
		}
		i = k - 1
	}
	return t
}

const cdWordBreaks = " \t\n\r;|&(){`\"'"

func (sc *substTaintedScan) cdArg(wordAt int) bool {
	cmd, m := sc.cmd, &sc.cw
	p := wordAt
	for p > 0 && (cmd[p-1] == ' ' || cmd[p-1] == '\t') {
		p--
	}
	q := p
	if m.set && m.end <= p && !strings.ContainsAny(cmd[m.end:p], cdWordBreaks) {
		q = m.start
	} else {
		for q > 0 && strings.IndexByte(cdWordBreaks, cmd[q-1]) < 0 {
			q--
		}
	}
	m.set, m.start, m.end = true, q, p
	w := cmd[q:p]
	if len(w) <= 64 && cdArgumentName(w) {
		return true
	}
	if len(w) < 2 || w[0] != '-' {
		return false
	}
	if !m.tailSet || m.tailAt != q {
		m.tailSet, m.tailAt, m.tail = true, q, cdArgumentFrom(cmd, q, 7)
	}
	return m.tail
}

func (sc *substTaintedScan) step(i int) int {
	c := sc.cmd[i]
	if c == '\\' && sc.lex.q != '\'' {
		return sc.escape(i)
	}
	if closed := sc.lex.feed(c); closed && sc.drop == c {
		sc.drop = 0
		return i
	}
	if c != '$' {
		sc.b = append(sc.b, c)
		return i
	}
	return sc.variable(i)
}

func (sc *substTaintedScan) escape(i int) int {
	sc.b = append(sc.b, sc.cmd[i])
	if i+1 < len(sc.cmd) {
		i++
		sc.b = append(sc.b, sc.cmd[i])
	}
	return i
}

func (sc *substTaintedScan) tainted(name string, indirect bool) bool {
	return sc.t.has(name) || (indirect && (sc.t.all || len(sc.t.names) > 0))
}

func (sc *substTaintedScan) bareQuoted(quote byte, after int) bool {
	return quote == '"' && len(sc.b) > 0 && sc.b[len(sc.b)-1] == '"' && after < len(sc.cmd) && sc.cmd[after] == '"'
}

func (sc *substTaintedScan) variable(i int) int {
	name, end, indirect := taintVarAtX(sc.cmd, i)
	if name == "" || !sc.tainted(name, indirect) {
		sc.b = append(sc.b, '$')
		return i
	}
	after, wordAt, quote := end, i, sc.lex.eff()
	bare := sc.bareQuoted(quote, after)
	if bare {
		after++
		wordAt, quote = i-1, sc.lex.below()
	}
	isCd := sc.cdArg(wordAt)
	exactVal, exact := sc.t.exact[name]
	exact = exact && plainVarRef(sc.cmd, i, end, name)
	if sc.stays(isCd, exact) {
		sc.b = append(sc.b, '$')
		return i
	}
	if exact {
		return sc.exactRef(i, end, exactVal, isCd, after, quote)
	}
	rh := sc.home
	if isCd {
		rh = sc.cdDir
	}
	rep, ok := sc.replacement(name, indirect, isCd, rh, after, quote)
	if !ok {
		sc.b = append(sc.b, '$')
		return i
	}
	if bare {
		sc.b = sc.b[:len(sc.b)-1]
		sc.lex.pop()
		end = after
	}
	end, rep = sc.dropQuote(after, quote, end, rep, rh)
	sc.b = append(sc.b, rep...)
	sc.changed = true
	return end - 1
}

func (sc *substTaintedScan) exactRef(i, end int, val string, isCd bool, after int, quote byte) int {
	if !isCd && taintTailKind(sc.cmd, after, quote) == tailNone {
		sc.b = append(sc.b, '$')
		return i
	}
	sc.b = append(sc.b, val...)
	sc.changed = true
	return end - 1
}

func plainVarRef(cmd string, i, end int, name string) bool {
	return end-i == len(name)+1 || (end-i == len(name)+3 && cmd[i+1] == '{' && cmd[end-1] == '}')
}

func (sc *substTaintedScan) stays(isCd, exact bool) bool {
	return (isCd && !exact && !sc.cdRisk) || (sc.cdOnly && !isCd)
}

func (sc *substTaintedScan) replacement(name string, indirect, isCd bool, rh string, after int, quote byte) (string, bool) {
	switch taintTailKind(sc.cmd, after, quote) {
	case tailSlash:
		return rh, true
	case tailOther:
		return rh + "/", true
	}
	if !(sc.t.named(name) || indirect) || !isCd {
		return "", false
	}
	return rh, true
}

func (sc *substTaintedScan) dropQuote(after int, quote byte, end int, rep, rh string) (int, string) {
	cmd := sc.cmd
	if after < len(cmd) && (cmd[after] == '"' || cmd[after] == '\'') && cmd[after] != quote && sc.lex.opens(cmd[after]) {
		sc.drop = cmd[after]
		sc.lex.feed(sc.drop)
		end = after + 1
		if end < len(cmd) && cmd[end] == '/' {
			rep = rh
		}
	}
	return end, rep
}

type quoteLex struct {
	q, inner byte
}

func (l *quoteLex) eff() byte {
	if l.inner != 0 {
		return l.inner
	}
	return l.q
}

func (l *quoteLex) below() byte {
	if l.inner != 0 {
		return l.q
	}
	return 0
}

func (l *quoteLex) pop() {
	if l.inner != 0 {
		l.inner = 0
	} else {
		l.q = 0
	}
}

func (l *quoteLex) opens(c byte) bool {
	switch {
	case l.q == 0:
		return true
	case l.q == '\'':
		return l.inner == 0 && c == '"'
	}
	return false
}

func (l *quoteLex) feed(c byte) bool {
	if c != '"' && c != '\'' {
		return false
	}
	switch {
	case l.q == 0:
		l.q = c
	case l.q == '"':
		if c == '"' {
			l.q = 0
			return true
		}
	case l.inner != 0:
		if c == l.inner {
			l.inner = 0
			return true
		}
	case c == '"':
		l.inner = '"'
	default:
		l.q = 0
		return true
	}
	return false
}

func taintVarAtX(cmd string, i int) (string, int, bool) {
	j, brace, indirect := taintVarAtXOpen(cmd, i)
	k := j
	for k < len(cmd) && isIdentChar(cmd[k]) {
		k++
	}
	if k == j || (brace && k >= len(cmd)) {
		return "", i, false
	}
	if brace && cmd[k] != '}' {
		end := taintVarAtXModEnd(cmd, k)
		if end < 0 {
			return "", i, false
		}
		return cmd[j:k], end, indirect
	}
	if brace {
		return cmd[j:k], k + 1, indirect
	}
	return cmd[j:k], k, false
}

func taintVarAtXOpen(cmd string, i int) (j int, brace, indirect bool) {
	j = i + 1
	if j < len(cmd) && cmd[j] == '{' {
		brace = true
		j++
		if j < len(cmd) && cmd[j] == '!' {
			indirect = true
			j++
		}
	}
	return j, brace, indirect
}

func taintVarAtXModEnd(cmd string, k int) int {
	depth := 1
	for e := k; e < len(cmd); e++ {
		switch cmd[e] {
		case '\\':
			e++
		case '{':
			depth++
		case '}':
			depth--
			if depth == 0 {
				return e + 1
			}
		}
	}
	return -1
}

const (
	tailNone = iota
	tailSlash
	tailOther
)

func taintTailKind(cmd string, at int, quote byte) int {
	if at >= len(cmd) {
		return tailNone
	}
	switch c := cmd[at]; c {
	case '/':
		return tailSlash
	case ' ', '\t', '\n', '\r', ';', '|', '&', '<', '>', '(', ')', '`', '}':
		return tailNone
	case '"', '\'':
		if c == quote {
			return tailNone
		}
		if at+1 < len(cmd) && cmd[at+1] == '/' {
			return tailSlash
		}
	}
	return tailOther
}

func cdArgument(cmd string, wordAt int) bool {
	return cdArgumentFrom(cmd, wordAt, 8)
}

func cdArgumentFrom(cmd string, p, n int) bool {
	for ; n > 0; n-- {
		var q int
		q, p = cdArgumentPrevWord(cmd, p)
		w := cmd[q:p]
		if cdArgumentName(w) {
			return true
		}
		if len(w) < 2 || w[0] != '-' {
			return false
		}
		p = q
	}
	return false
}

func cdArgumentPrevWord(cmd string, p int) (start, end int) {
	for p > 0 && (cmd[p-1] == ' ' || cmd[p-1] == '\t') {
		p--
	}
	q := p
	for q > 0 && !strings.ContainsRune(" \t\n\r;|&(){`\"'", rune(cmd[q-1])) {
		q--
	}
	return q, p
}

func cdArgumentName(w string) bool {
	return isCdVerb(w)
}

func taintedCdRisk(text string, t varTaint, unknown bool, depth int) bool {
	parsed := shellSplit(text, true)
	for _, c := range splitCommands(parsed) {
		hi := effHeadAt(c.words)
		if hi < 0 {
			continue
		}
		head := dequoteShellWord(c.words[hi].text)
		if unknown && cdRelWordsReach(c.words[hi:]) {
			return true
		}
		if depth < shellBodyMaxDepth && taintedCdRiskBodies(c.words, t, unknown, depth) {
			return true
		}
		if cdArgumentName(head) && cdTargetTainted(c.words[hi+1:], t) {
			unknown = true
		}
	}
	return false
}

func taintedCdRiskBodies(words []shWord, t varTaint, unknown bool, depth int) bool {
	for _, b := range shellBodiesOf(words) {
		if b.over {
			return true
		}
		if b.text == "" {
			continue
		}
		if taintedCdRisk(b.text, t, unknown, depth+1) {
			return true
		}
	}
	return false
}

func cdTargetTainted(args []shWord, t varTaint) bool {
	for _, w := range args {
		if w.brk || w.rop != "" || w.fd {
			continue
		}
		if o := dequoteShellWord(w.text); len(o) > 1 && o[0] == '-' {
			continue
		}
		return cdTargetWordTainted(w.text, t)
	}
	return false
}

func cdTargetWordTainted(raw string, t varTaint) bool {
	if len(raw) >= 2 && raw[0] == '"' && raw[len(raw)-1] == '"' {
		raw = raw[1 : len(raw)-1]
	}
	for i := 0; i < len(raw); i++ {
		if raw[i] != '$' {
			continue
		}
		name, end, indirect := taintVarAtX(raw, i)
		if name == "" {
			continue
		}
		if cdTargetNameTainted(t, name, i == 0 && end == len(raw), indirect) {
			return true
		}
		i = end - 1
	}
	return false
}

func cdTargetNameTainted(t varTaint, name string, bare, indirect bool) bool {
	if _, exact := t.exact[name]; exact {
		return false
	}
	if t.has(name) && (!bare || t.named(name)) {
		return true
	}
	return indirect && (t.all || len(t.names) > 0)
}

func cdListingHead(head string) bool {
	switch head {
	case "ls", "stat", "du", "pwd", "echo", "cd", "pushd", "popd", "chdir":
		return true
	}
	return false
}

func recursiveReader(words []shWord) bool {
	var probe homeScan
	for _, w := range words {
		if !w.brk {
			probe.tokens(strings.ToLower(dequoteShellWord(w.text)))
		}
	}
	return probe.reads()
}

func cdRelWordsReach(words []shWord) bool {
	if len(words) == 0 || cdListingHead(dequoteShellWord(words[0].text)) {
		return false
	}
	reader := recursiveReader(words)
	skip, paths := searchCommandParse(words)
	for k := 1; k < len(words); k++ {
		if cdRelWordsReachWord(words, k, skip, reader) {
			return true
		}
	}
	if skip != nil && reader {
		return !cdRelWordsReachAnyPath(paths)
	}
	return false
}

func cdRelWordsReachWord(words []shWord, k int, skip []bool, reader bool) bool {
	w := words[k]
	if cdRelWordsReachSkipped(w, k, skip) {
		return false
	}
	rel := dequoteShellWord(w.text)
	if cdRelWordsReachAbsolute(rel, w.rop) {
		return false
	}
	return relWordReaches(rel, reader)
}

func cdRelWordsReachSkipped(w shWord, k int, skip []bool) bool {
	return w.brk || w.fd || w.dollar || w.subst || (skip != nil && skip[k])
}

func cdRelWordsReachAbsolute(rel, rop string) bool {
	return rel != "" && (rel[0] == '/' || rel[0] == '~' || (rel[0] == '-' && rop == ""))
}

func cdRelWordsReachAnyPath(paths []bool) bool {
	for _, p := range paths {
		if p {
			return true
		}
	}
	return false
}

func relWordReaches(rel string, reader bool) bool {
	c := path.Clean(rel)
	if c == "." || c == ".." || strings.HasPrefix(c, "../") {
		return reader
	}
	if relativeWordNamesSecret("", rel) {
		return true
	}
	if !reader {
		return false
	}
	f := foldPath(rel)
	for _, anchor := range dataHomeAnchors() {
		segs := strings.Split(strings.Trim(foldPath(anchor), "/"), "/")
		for m := 0; m < len(segs); m++ {
			joined := path.Clean("/" + strings.Join(segs[:m], "/") + "/" + f)
			if tokenIsDataHomeOrAncestor(joined) || globTokenReachesDataHome(joined) {
				return true
			}
		}
	}
	return false
}
