package goengine

import "strings"

func cdRedirectWord(w string) (pure, takesNext bool) {
	i := 0
	for i < len(w) && w[i] >= '0' && w[i] <= '9' {
		i++
	}
	switch {
	case strings.HasPrefix(w[i:], ">>"), strings.HasPrefix(w[i:], ">&"), strings.HasPrefix(w[i:], "&>"):
		i += 2
	case strings.HasPrefix(w[i:], ">"), strings.HasPrefix(w[i:], "<"):
		i++
	default:
		return false, false
	}
	if i == len(w) {
		return true, true
	}
	return cdRedirectTarget(w[i:]), false
}

func cdRedirectTarget(t string) bool {
	if t == "$null" {
		return true
	}
	for k := 0; k < len(t); k++ {
		if c := t[k]; c != '/' && c != '~' && !cdNameByte(c) {
			return false
		}
	}
	return t != ""
}

func cdPieceWords(text string) []string {
	raw := strings.Fields(text)
	var q byte
	cont := false
	slash := false
	for i, w := range raw {
		open := q != 0 || cont
		d := dequoteShellWord(w)
		if pure, _ := cdRedirectWord(d); pure && (open || slash || strings.ContainsAny(w, `'"\`)) {
			d = `"` + d
		}
		q, cont = cdQuoteEnd(w, q)
		slash = strings.HasSuffix(w, "/")
		raw[i] = d
	}
	return raw
}

func cdQuoteEnd(w string, q byte) (byte, bool) {
	for i := 0; i < len(w); i++ {
		switch c := w[i]; {
		case q == '\'':
			if c == '\'' {
				q = 0
			}
		case c == '\\':
			if i++; i == len(w) {
				return q, true
			}
		case q == '"':
			if c == '"' {
				q = 0
			}
		case c == '\'' || c == '"':
			q = c
		}
	}
	return q, false
}

func cdMoreAfter(ws []string, n int) bool {
	for k := n; k < len(ws); k++ {
		pure, next := cdRedirectWord(ws[k])
		if !pure {
			return true
		}
		if !next {
			continue
		}
		if k++; k < len(ws) && !cdRedirectTarget(ws[k]) {
			return true
		}
	}
	return false
}

var cdOldPwdWriters = []string{"export", "declare", "typeset", "readonly", "local", "read", "unset", "printf", "mapfile",
	"readarray", "getopts", "eval", "let", "set"}

func cdNamesOldpwd(w string) bool {
	w = strings.Trim(w, "\"'(){};")
	w = strings.TrimPrefix(w, "$env:")
	return w == "oldpwd" || strings.HasPrefix(w, "oldpwd=") || strings.HasPrefix(w, "oldpwd+=")
}

func cdOldPwdPiece(words []string, i int) (cdTarget, bool) {
	args := words
	if i < len(words) {
		if prog := strings.TrimLeft(words[i], "("); !(strings.HasPrefix(prog, "$env:") && cdNamesOldpwd(prog)) &&
			!inSet(progBase(prog), cdOldPwdWriters...) {
			return cdTarget{}, false
		}
		args = words[i:]
	}
	for _, w := range args {
		if cdNamesOldpwd(w) {
			return cdTarget{kind: cdKindOldSet}, true
		}
	}
	return cdTarget{}, false
}

func (c *rulesCwd) backUnsafe() bool {
	return c.isStart() || c.open || c.inUnknownDir() || c.inDataHome() || c.inRulesDir()
}

func cdDataHomeSeg(seg string) bool {
	return strings.EqualFold(strings.TrimRight(seg, ". :"), ".sigmashake")
}

var cdUnquote = strings.NewReplacer("\\", "", "\"", "", "'", "")

func cdNamesDataHome(op string) bool {
	if dataHomeNameIndex(op) >= 0 || cdHomeSegment(op, true) {
		return true
	}
	plain := cdUnquote.Replace(op)
	return plain != op && cdHomeSegment(plain, false)
}

func cdHomeSegment(s string, bs bool) bool {
	for _, t := range strings.FieldsFunc(s, func(r rune) bool {
		return r == '\\' && bs || strings.ContainsRune(" \t/()${}\"';|&<>=,`", r)
	}) {
		if cdDataHomeSeg(t) {
			return true
		}
	}
	return false
}

func cdSubstText(op string) string {
	var out []string
	d, b := -2, -2
	for pos := 0; pos < len(op); {
		d = cdNextPlace(op, pos, d, func(s string) int { return strings.Index(s, "$(") })
		b = cdNextPlace(op, pos, b, func(s string) int { return strings.IndexByte(s, '`') })
		switch {
		case d >= 0 && (b < 0 || d < b):
			inner := op[d+2:]
			e := strings.LastIndexByte(inner, ')')
			if e < 0 {
				e = len(inner)
			}
			out = append(out, inner[:e])
			pos = d + 2 + e + 1
		case b >= 0:
			inner := op[b+1:]
			e := strings.IndexByte(inner, '`')
			if e < 0 {
				e = len(inner)
			}
			out = append(out, inner[:e])
			pos = b + 1 + e + 1
		default:
			return strings.Join(out, " ")
		}
	}
	return strings.Join(out, " ")
}

func cdNextPlace(op string, pos, last int, find func(string) int) int {
	if last == -1 || last >= pos {
		return last
	}
	if i := find(op[pos:]); i >= 0 {
		return pos + i
	}
	return -1
}

func (c *rulesCwd) cdExpanded(op string, more bool) {
	open := c.open
	c.set(false, "?")
	c.open = open
	if cdNamesDataHome(cdSubstText(op)) {
		c.unk, c.dh = true, true
		c.walk(cdSubstTail(op))
		return
	}
	if _, ok := cdPlainLast(op); ok && !more {
		c.plain = true
		return
	}
	c.unk, c.up = true, more || cdGoesUp(op)
}

func cdSubstTail(op string) string {
	end := strings.LastIndexByte(op, ')')
	if b := strings.LastIndexByte(op, '`'); b > end {
		end = b
	}
	return cdTailQuotes.Replace(op[end+1:])
}

var cdTailQuotes = strings.NewReplacer("\"", "", "'", "", "\\", "/")

func cdGoesUp(op string) bool {
	s := op
	if i := max(strings.LastIndexByte(op, ')'), strings.LastIndexByte(op, '`')); i >= 0 {
		s = op[i+1:]
	} else if j := strings.IndexAny(op, "/\\"); j >= 0 {
		s = op[j+1:]
	} else {
		return false
	}
	depth := 0
	for _, seg := range strings.FieldsFunc(s, func(r rune) bool { return r == '/' || r == '\\' }) {
		switch seg {
		case ".":
		case "..":
			if depth--; depth < 0 {
				return true
			}
		default:
			depth++
		}
	}
	return false
}

func rulesUpText(s string) string {
	if !strings.Contains(s, "../rules") {
		return s
	}
	var b strings.Builder
	last, changed := 0, false
	for from := 0; from < len(s); {
		i := strings.Index(s[from:], "rules")
		if i < 0 {
			break
		}
		p := from + i
		from = p + len("rules")
		if !relRulesAfter(s, from) || !rulesUpBefore(s, p) {
			continue
		}
		b.WriteString(s[last:p])
		b.WriteString(".sigmashake/")
		last, changed = p, true
	}
	if !changed {
		return s
	}
	b.WriteString(s[last:])
	return b.String()
}

func rulesUpBefore(s string, p int) bool {
	k := p
	for k >= 3 && s[k-3:k] == "../" {
		k -= 3
	}
	if k == p {
		return false
	}
	if k >= 2 && s[k-2:k] == "./" {
		k -= 2
	}
	return k == 0 || relRulesWordStartByte(s[k-1])
}

func rulesTextHit(t string) bool {
	if shellWritesRulesNoCd(t) || rulesGapVerbs(t, false) {
		return true
	}
	linked, _ := linkBlocksCall("Bash", t)
	return linked
}

func rulesUnknownHit(seg string) bool {
	if rulesUnknownText(seg) {
		return true
	}
	u := unquoteWordText(seg)
	return u != seg && rulesUnknownText(u)
}

func rulesUnknownText(s string) bool {
	if t := rulesBareText(s); t != s && rulesTextHit(t) {
		return true
	}
	t := rulesUpText(s)
	return t != s && rulesTextHit(t)
}

func rulesBareLinkHit(rest string) bool {
	t := rulesBareText(rest)
	if t == rest {
		return false
	}
	linked, _ := linkBlocksCall("Bash", t)
	return linked
}

func rulesOneOperandLinkHit(rest string) bool {
	if !strings.Contains(rest, "ln") {
		return false
	}
	for _, p := range splitPipePieces(rest) {
		words := pieceWords(rest[p.start:p.end])
		cands, _ := commandCandidates(words)
		for _, k := range cands {
			if args, ok := lnArgsAt(words, k); ok {
				if hit, _ := lnOneRulesOperand(args); hit {
					return true
				}
			}
		}
	}
	return false
}

func lnArgsAt(words []string, k int) ([]string, bool) {
	if progBase(strings.TrimLeft(words[k], "(")) == "ln" {
		return words[k+1:], true
	}
	if !isBusyboxProg(progBase(strings.TrimLeft(words[k], "("))) || (k > 0 && isBusyboxProg(progBase(words[k-1]))) {
		return nil, false
	}
	a := k + 1
	for a < len(words) && isBusyboxProg(progBase(words[a])) {
		a++
	}
	if a < len(words) && progBase(words[a]) == "ln" {
		return words[a+1:], true
	}
	return nil, false
}

const lnScanCap = 64

func lnOneRulesOperand(args []string) (hit bool, read int) {
	op, n, opts := "", 0, true
	for i := 0; i < len(args); i++ {
		if read++; read > lnScanCap {
			return true, read
		}
		a := strings.TrimRight(args[i], ")")
		kind := lnWordKind(a, opts)
		if kind == lnSkipNext {
			i++
		}
		switch kind {
		case lnEndOpts:
			opts = false
		case lnTargetDir:
			return false, read
		case lnOperand:
			if n++; n == 2 {
				return false, read
			}
			op = a
		}
	}
	return n == 1 && lnNameIsRules(op), read
}

const (
	lnSkip = iota
	lnSkipNext
	lnEndOpts
	lnTargetDir
	lnOperand
)

func lnWordKind(a string, opts bool) int {
	if a == "" {
		return lnSkip
	}
	if a == "-S" || a == "--suffix" {
		return lnSkipNext
	}
	if pure, next := cdRedirectWord(a); pure && next {
		return lnSkipNext
	} else if pure {
		return lnSkip
	}
	if !opts {
		return lnOperand
	}
	return lnOptionKind(a)
}

func lnOptionKind(a string) int {
	switch {
	case a == "--":
		return lnEndOpts
	case a == "-t" || strings.HasPrefix(a, "--target-directory"):
		return lnTargetDir
	case len(a) > 1 && a[0] == '-':
		return lnSkip
	}
	return lnOperand
}

func lnNameIsRules(op string) bool {
	op = strings.TrimRight(op, "/")
	return strings.HasSuffix(winSegTrim(op[strings.LastIndexByte(op, '/')+1:]), ".rules")
}

func rulesLinkInCwd(folded, canon string) bool {
	if rulesBareLinkHit(folded) || rulesOneOperandLinkHit(folded) {
		return true
	}
	return canon != folded && (rulesBareLinkHit(canon) || rulesOneOperandLinkHit(canon))
}

func rulesDirRestWrites(rest string, bare bool) bool {
	return shellWritesRulesNoCd(rulesDirSuffix+rest) || rulesGapVerbs(rest, true) ||
		(bare && rulesBareLinkHit(rest)) || rulesOneOperandLinkHit(rest)
}

func quotedRulesName(f string, bare bool) bool {
	return bare && strings.ContainsAny(f, "\"'") && strings.Contains(unquoteWordText(f), "rules")
}

func posixEscapedRulesChain(cmd string) bool {
	if strings.IndexByte(cmd, '\\') < 0 {
		return false
	}
	u := unescapeRulesExt(cmd)
	return u != cmd && rulesCdChainWrites(foldPath(u))
}

func unescapeRulesExt(s string) string {
	b := make([]byte, 0, len(s))
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+1 < len(s) && escapesRulesExt(s, i) {
			continue
		}
		b = append(b, s[i])
	}
	return string(b)
}

func escapesRulesExt(s string, i int) bool {
	if s[i+1] == '.' {
		return true
	}
	const ext = ".rules"
	for k := 1; k < len(ext); k++ {
		if k <= i && len(s)-i-1 >= len(ext)-k &&
			strings.EqualFold(s[i-k:i], ext[:k]) && strings.EqualFold(s[i+1:i+1+len(ext)-k], ext[k:]) {
			return true
		}
	}
	return false
}
