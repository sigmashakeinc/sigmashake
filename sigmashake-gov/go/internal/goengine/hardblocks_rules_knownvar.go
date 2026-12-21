package goengine

import "strings"

const (
	knownVarTextsMax       = 8
	knownVarTargetValueMax = 4096
	knownVarWorkMax        = 64 * 1024
	knownVarUnknown        = "/x"
)

type knownVarSet struct {
	vals    map[string][]string
	nonlit  map[string]bool
	all     bool
	maxVals int
}

func (s knownVarSet) isNonLit(name string) bool {
	return s.all || s.nonlit[name]
}

type knownVarReader struct {
	cmd     string
	raw     map[string][]string
	names   []string
	nonlit  map[string]bool
	all     bool
	segs    [][2]int
	work    int
	aliases [][2]string
}

func knownVarBoundary(c byte) bool {
	switch c {
	case ' ', '\t', '\n', '\r', ';', '&', '|', '(', ')', '{', '}', '"', '\'', '`':
		return true
	}
	return false
}

func knownVarStmtEnd(c byte) bool {
	switch c {
	case ';', '&', '|', '<', '>', '(', ')', '\n', '\r', '`':
		return true
	}
	return false
}

func isKnownVarNameStart(c byte) bool {
	return c == '_' || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
}

func readKnownVars(cmd string) knownVarSet {
	r := knownVarReader{cmd: cmd, raw: map[string][]string{}, nonlit: map[string]bool{}}
	r.segs = append(r.segs, [2]int{0, len(cmd)})
	for k := 0; k < len(r.segs); k++ {
		r.scanSeg(r.segs[k][0], r.segs[k][1])
	}
	for _, a := range r.aliases {
		for _, v := range r.raw[a[0]] {
			r.add(a[1], v, false)
		}
		r.nonlit[a[1]] = true
	}
	return r.resolve()
}

func (r *knownVarReader) queue(lo, hi int) {
	if hi <= lo {
		return
	}
	if r.work+(hi-lo) > knownVarWorkMax {
		r.all = true
		return
	}
	r.work += hi - lo
	r.segs = append(r.segs, [2]int{lo, hi})
}

func (r *knownVarReader) scanSeg(lo, hi int) {
	s := r.cmd
	lookEnd := lo
	for i := lo; i < hi; i++ {
		if !isKnownVarNameStart(s[i]) {
			continue
		}
		if i > lo && !knownVarBoundary(s[i-1]) {
			for i+1 < hi && isIdentChar(s[i+1]) {
				i++
			}
			continue
		}
		j := i
		for j < hi && isIdentChar(s[j]) {
			j++
		}
		nameEnd := j
		if j < hi && s[j] == '[' {
			j = knownVarIndexEnd(s, j, hi)
		}
		appendOp := j < hi && s[j] == '+'
		if appendOp {
			j++
		}
		if j >= hi || s[j] != '=' || (j+1 < hi && s[j+1] == '=') {
			if !appendOp && i >= lookEnd {
				if e := r.keyword(s[i:nameEnd], nameEnd, hi); e > lookEnd {
					lookEnd = e
				}
			}
			i = nameEnd - 1
			continue
		}
		val, end := r.scanValue(j+1, hi)
		r.add(s[i:nameEnd], val, appendOp)
		i = end - 1
	}
}

func (r *knownVarReader) keyword(w string, from, hi int) int {
	var kind byte
	switch w {
	case "read", "mapfile", "readarray":
		kind = 'r'
	case "printf":
		kind = 'p'
	case "declare", "typeset", "local":
		kind = 'd'
	case "for", "select":
		kind = 'f'
	default:
		return 0
	}
	s := r.cmd
	end := from
	for end < hi && !knownVarStmtEnd(s[end]) {
		end++
	}
	nameref, afterV, first := false, false, true
	var declNames []string
	var declTargets [][2]string
	for k := from; k < end; {
		for k < end && (s[k] == ' ' || s[k] == '\t') {
			k++
		}
		ws := k
		for k < end && s[k] != ' ' && s[k] != '\t' {
			k++
		}
		if ws == k {
			break
		}
		word := s[ws:k]
		flag := word[0] == '-' && !strings.HasPrefix(word, "--")
		switch kind {
		case 'r':
			if w := strings.Trim(word, `"'`); !flag && w != "" && knownVarIdentPrefix(w) == w {
				r.nonlit[w] = true
			}
		case 'p':
			switch {
			case afterV:
				if n := knownVarIdentPrefix(strings.TrimLeft(word, `"'`)); n != "" {
					r.nonlit[n] = true
				}
				afterV = false
			case word == "-v":
				afterV = true
			case strings.HasPrefix(word, "-v"):
				if n := knownVarIdentPrefix(word[2:]); n != "" {
					r.nonlit[n] = true
				}
			}
		case 'd':
			if flag && strings.IndexByte(word, 'n') >= 0 {
				nameref = true
			} else if !flag {
				if n := knownVarIdentPrefix(word); n != "" {
					declNames = append(declNames, n)
					if eq := strings.IndexByte(word, '='); eq == len(n) {
						declTargets = append(declTargets, [2]string{n, knownVarIdentPrefix(strings.Trim(word[eq+1:], `"'`))})
					}
				}
			}
		case 'f':
			if w := strings.Trim(word, `"'`); first && w != "" && knownVarIdentPrefix(w) == w {
				r.nonlit[w] = true
			}
		}
		first = false
	}
	if nameref {
		for _, n := range declNames {
			r.nonlit[n] = true
		}
		for _, a := range declTargets {
			if a[1] != "" && len(r.aliases) < knownVarTextsMax {
				r.aliases = append(r.aliases, a)
				r.nonlit[a[1]] = true
			} else if a[1] != "" {
				r.all = true
			}
		}
	}
	return end
}

const knownVarIndexMax = 256

func knownVarIndexEnd(s string, j, hi int) int {
	for k := j + 1; k < hi && k <= j+knownVarIndexMax; k++ {
		switch s[k] {
		case ']':
			return k + 1
		case ' ', '\t', '\n', '\r', ';', '&', '|', '<', '>', '(', ')', '[':
			return j
		}
	}
	return j
}

func knownVarIdentPrefix(w string) string {
	if w == "" || !isKnownVarNameStart(w[0]) {
		return ""
	}
	k := 1
	for k < len(w) && isIdentChar(w[k]) {
		k++
	}
	return w[:k]
}

func (r *knownVarReader) add(name, val string, appendOp bool) {
	vs, seen := r.raw[name]
	if !seen {
		r.names = append(r.names, name)
	}
	var next []string
	switch {
	case !appendOp:
		next = append(next, val)
	case len(vs) == 0:
		r.nonlit[name] = true
		next = append(next, knownVarUnknown+val)
	case r.all:
		r.nonlit[name] = true
	default:
		limit := knownVarValueLimit(knownVarSpan(r.cmd))
		for _, v := range vs {
			size := len(v) + len(val)
			if size > limit {
				r.nonlit[name] = true
				continue
			}
			if r.work+size > knownVarWorkMax {
				r.nonlit[name] = true
				r.all = true
				break
			}
			r.work += size
			next = append(next, v+val)
		}
	}
	next = append(next, vs...)
	if len(next) > knownVarTextsMax {
		r.nonlit[name] = true
		next = next[:knownVarTextsMax]
	}
	r.raw[name] = next
}

func knownVarSpan(cmd string) int {
	refs := strings.Count(cmd, "$HOME") + strings.Count(cmd, "${HOME")
	if refs == 0 {
		return len(cmd)
	}
	return len(cmd) + refs*len(primaryHome())
}

func knownVarValueLimit(n int) int {
	if n < knownVarTargetValueMax {
		return n
	}
	return knownVarTargetValueMax
}

func (r *knownVarReader) scanValue(i, hi int) (string, int) {
	s := r.cmd
	if i < hi && s[i] == '(' {
		end, closed := matchParen(s, i, hi)
		innerEnd := hi
		if closed {
			innerEnd = end - 1
		}
		r.queue(i+1, innerEnd)
		return stripSubst(s[i+1 : innerEnd]), end
	}
	var b strings.Builder
	for i < hi {
		c := s[i]
		switch {
		case c == '$' && i+1 < hi && s[i+1] == '(':
			end, closed := matchParen(s, i+1, hi)
			if closed {
				r.queue(i+2, end-1)
			} else {
				r.queue(i+2, hi)
			}
			i = end
			b.WriteByte(0)
		case c == '`':
			j := strings.IndexByte(s[i+1:hi], '`')
			if j < 0 {
				r.queue(i+1, hi)
				b.WriteByte(0)
				return b.String(), hi
			}
			r.queue(i+1, i+1+j)
			i += j + 2
			b.WriteByte(0)
		case c == '"' || c == '\'':
			j := strings.IndexByte(s[i+1:hi], c)
			if j < 0 {
				return b.String(), i
			}
			r.queue(i+1, i+1+j)
			b.WriteString(stripSubst(s[i+1 : i+1+j]))
			i += j + 2
		case c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == ';' || c == '&' ||
			c == '|' || c == ')' || c == '<' || c == '>':
			return b.String(), i
		default:
			b.WriteByte(c)
			i++
		}
	}
	return b.String(), hi
}

func matchParen(s string, open, hi int) (int, bool) {
	depth := 0
	for k := open; k < hi; k++ {
		switch s[k] {
		case '(':
			depth++
		case ')':
			depth--
			if depth == 0 {
				return k + 1, true
			}
		}
	}
	return hi, false
}

func stripSubst(s string) string {
	if !strings.Contains(s, "$(") && strings.IndexByte(s, '`') < 0 {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); {
		switch {
		case s[i] == '$' && i+1 < len(s) && s[i+1] == '(':
			i, _ = matchParen(s, i+1, len(s))
			b.WriteByte(0)
		case s[i] == '`':
			j := strings.IndexByte(s[i+1:], '`')
			if j < 0 {
				i = len(s)
			} else {
				i += j + 2
			}
			b.WriteByte(0)
		default:
			b.WriteByte(s[i])
			i++
		}
	}
	return b.String()
}

func (r *knownVarReader) resolve() knownVarSet {
	set := knownVarSet{vals: map[string][]string{}, nonlit: r.nonlit, all: r.all}
	limit := knownVarValueLimit(knownVarSpan(r.cmd))
	for _, name := range r.names {
		out := make([]string, 0, len(r.raw[name]))
		for _, v := range r.raw[name] {
			if strings.IndexByte(v, 0) >= 0 {
				set.nonlit[name] = true
				v = strings.ReplaceAll(v, "\x00", knownVarUnknown)
			}
			if len(v) > limit {
				set.nonlit[name] = true
				v = knownVarUnknown
			}
			out = append(out, v)
		}
		set.vals[name] = out
	}
	growth := 0
rounds:
	for round := 0; round < 3; round++ {
		changed := false
		for _, name := range r.names {
			vs := set.vals[name]
			for idx, v := range vs {
				if strings.IndexByte(v, '$') < 0 {
					continue
				}
				nv, unknown, ok := substKnownRefs(v, set.vals, idx, name, true, limit)
				if !ok {
					unknown = true
					nv = knownVarUnknown
				}
				if unknown {
					set.nonlit[name] = true
				}
				if nv != v {
					changed = true
				}
				if len(nv) > len(v) {
					growth += len(nv) - len(v)
				}
				vs[idx] = nv
				if growth > knownVarWorkMax {
					set.all = true
					break rounds
				}
			}
		}
		if !changed {
			break
		}
	}
	for _, name := range r.names {
		vs := set.vals[name]
		for idx, v := range vs {
			if strings.IndexByte(v, '$') < 0 {
				continue
			}
			if nv, left := blankKnownRefs(v, set.vals); left {
				set.nonlit[name] = true
				vs[idx] = nv
			}
		}
		if len(vs) > set.maxVals {
			set.maxVals = len(vs)
		}
	}
	return set
}

func blankKnownRefs(s string, vals map[string][]string) (string, bool) {
	var b strings.Builder
	cf := closeFinder{}
	left := false
	for i := 0; i < len(s); i++ {
		if s[i] != '$' {
			b.WriteByte(s[i])
			continue
		}
		name, end, _ := knownVarRef(s, i, &cf)
		if name == "" || len(vals[name]) == 0 {
			b.WriteByte('$')
			continue
		}
		left = true
		b.WriteString(knownVarUnknown)
		i = end - 1
	}
	return b.String(), left
}

func substKnownRefs(s string, vals map[string][]string, k int, self string, strict bool, limit int) (string, bool, bool) {
	if strings.IndexByte(s, '$') < 0 {
		return s, false, true
	}
	var b strings.Builder
	cf := closeFinder{}
	unknown := false
	for i := 0; i < len(s); i++ {
		if b.Len() > limit {
			return "", unknown, false
		}
		if s[i] != '$' {
			b.WriteByte(s[i])
			continue
		}
		name, end, _ := knownVarRef(s, i, &cf)
		if name == "" {
			b.WriteByte('$')
			continue
		}
		if self != "" && name == self {
			unknown = true
			b.WriteString(literalKnownValue(vals[name], k))
			i = end - 1
			continue
		}
		if vs := vals[name]; len(vs) > 0 {
			idx := k
			if idx >= len(vs) {
				idx = len(vs) - 1
			}
			b.WriteString(vs[idx])
			i = end - 1
			continue
		}
		if !strict {
			b.WriteByte('$')
			continue
		}
		if name == "HOME" {
			b.WriteString(primaryHome())
		} else {
			b.WriteString(knownVarUnknown)
			unknown = true
		}
		i = end - 1
	}
	if b.Len() > limit {
		return "", unknown, false
	}
	return b.String(), unknown, true
}

func literalKnownValue(vs []string, k int) string {
	if k >= len(vs) {
		k = len(vs) - 1
	}
	for j := k; j >= 0; j-- {
		if strings.IndexByte(vs[j], '$') < 0 {
			return vs[j]
		}
	}
	for j := k + 1; j < len(vs); j++ {
		if strings.IndexByte(vs[j], '$') < 0 {
			return vs[j]
		}
	}
	return knownVarUnknown
}

type closeFinder struct {
	m     []int32
	built bool
}

func (c *closeFinder) match(s string, open int) int {
	if !c.built {
		c.built = true
		c.m = make([]int32, len(s))
		var stack []int32
		for k := 0; k < len(s); k++ {
			switch s[k] {
			case '{':
				c.m[k] = -1
				stack = append(stack, int32(k))
			case '}':
				if n := len(stack); n > 0 {
					c.m[stack[n-1]] = int32(k)
					stack = stack[:n-1]
				}
			}
		}
	}
	return int(c.m[open])
}

func knownVarRef(s string, i int, cf *closeFinder) (string, int, bool) {
	j := i + 1
	brace := j < len(s) && s[j] == '{'
	if brace {
		j++
		if j < len(s) && (s[j] == '!' || s[j] == '$') {
			if c := cf.match(s, i+1); c >= 0 {
				return "", c + 1, true
			}
			return "", len(s), true
		}
	}
	k := j
	for k < len(s) && isIdentChar(s[k]) {
		k++
	}
	if k == j || (s[j] >= '0' && s[j] <= '9') {
		return "", 0, false
	}
	if !brace {
		return s[j:k], k, false
	}
	if c := cf.match(s, i+1); c >= 0 {
		return s[j:k], c + 1, false
	}
	return s[j:k], len(s), false
}

func knownVarTexts(cmd string) ([]string, knownVarSet) {
	if strings.IndexByte(cmd, '$') < 0 {
		return nil, knownVarSet{}
	}
	set := readKnownVars(cmd)
	if len(set.vals) == 0 {
		return nil, set
	}
	var out []string
	seen := map[string]bool{cmd: true}
	for k := 0; k < set.maxVals; k++ {
		t, _, ok := substKnownRefs(cmd, set.vals, k, "", false, len(cmd)+knownVarWorkMax)
		if !ok {
			set.all = true
			break
		}
		if seen[t] {
			continue
		}
		seen[t] = true
		out = append(out, t)
	}
	return out, set
}

func checkHardBlocksCoreKnownVarRules(cmd, plain string) bool {
	return checkHardBlocksCoreKnownVarRulesF(cmd, checkHardBlocksCoreForms{plainCmd: plain})
}

func checkHardBlocksCoreKnownVarRulesF(cmd string, form checkHardBlocksCoreForms) bool {
	plain := form.plainCmd
	if plain != "" && (plainWritesRules(cmd, plain) || shellWritesRulesGlob(plain)) {
		return true
	}
	texts, set := form.knownVars(cmd)
	for _, t := range texts {
		f := checkHardBlocksCoreMakeForms("", t)
		if checkHardBlocksCoreAny3(f.foldedCmd, f.canonCmd, f.cleanCmd, shellWritesRules) ||
			checkHardBlocksCoreAny3(f.foldedCmd, f.canonCmd, f.cleanCmd, shellWritesRulesGlob) {
			return true
		}
		if f.plainCmd != "" && (plainWritesRules(t, f.plainCmd) || shellWritesRulesGlob(f.plainCmd)) {
			return true
		}
	}
	return nonLiteralRulesTarget(cmd, set)
}

func nonLiteralRulesTarget(cmd string, set knownVarSet) bool {
	if !set.all && len(set.nonlit) == 0 && !strings.Contains(cmd, "${!") && !strings.Contains(cmd, "${$") {
		return false
	}
	if strings.IndexByte(cmd, '$') < 0 || !lineMayWrite(foldPath(cmd)) {
		return false
	}
	cf := closeFinder{}
	wordFrom, wordEnd, lastGlob := -1, -1, -1
	for i := 0; i < len(cmd); i++ {
		if cmd[i] != '$' {
			continue
		}
		name, end, indirect := knownVarRef(cmd, i, &cf)
		if !indirect && (name == "" || !set.isNonLit(name)) {
			continue
		}
		if wordFrom < 0 || end < wordFrom || end > wordEnd {
			j, lg := end, -1
			for j < len(cmd) && !knownVarWordSep(cmd[j]) {
				if j == wordFrom {
					lg = max(lg, lastGlob)
					j = wordEnd
					break
				}
				if isKnownVarGlobByte(cmd[j]) {
					lg = j
				}
				j++
			}
			wordFrom, wordEnd, lastGlob = end, j, lg
		}
		tail := cmd[end:wordEnd]
		if endsWithRulesExt(tail) {
			return true
		}
		if set.all && (lastGlob >= end || strings.Trim(tail, `"'`) == "") {
			return true
		}
	}
	return false
}

func isKnownVarGlobByte(c byte) bool {
	return c == '*' || c == '?' || c == '[' || c == ']'
}

func knownVarWordSep(c byte) bool {
	switch c {
	case ' ', '\t', '\n', '\r', ';', '&', '|', '<', '>', '(', ')':
		return true
	}
	return false
}

func endsWithRulesExt(w string) bool {
	w = strings.TrimRight(w, `"'`)
	n := len(rulesExtension)
	return len(w) >= n && strings.EqualFold(w[len(w)-n:], rulesExtension)
}

func lineMayWrite(folded string) bool {
	if strings.IndexByte(folded, '>') >= 0 || containsSedInPlace(folded) || shellWritesRulesVerb(folded) {
		return true
	}
	for _, w := range [...]string{"tee", "dd ", "install", "truncate", "perl", "awk", "python", "sponge", "ruby"} {
		if strings.Contains(folded, w) {
			return true
		}
	}
	return false
}
