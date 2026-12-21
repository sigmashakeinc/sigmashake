package goengine

import "strings"

type cdsDir struct {
	inHome   bool
	rel, abs string
}

func (sc *shellCdsModeScan) dir() cdsDir {
	return cdsDir{inHome: sc.inHome, rel: sc.rel, abs: sc.abs}
}

func (sc *shellCdsModeScan) setDir(d cdsDir) {
	sc.inHome, sc.rel, sc.abs = d.inHome, d.rel, d.abs
}

func (sc *shellCdsModeScan) keepOld(prev cdsDir) {
	sc.old = prev
	if isPushVerb(sc.verb) {
		sc.stack = append(sc.stack, prev)
	}
}

func (sc *shellCdsModeScan) pop() {
	n := len(sc.stack)
	if n == 0 {
		return
	}
	back := sc.stack[n-1]
	for _, d := range sc.stack {
		if d.inHome && !back.inHome {
			back = d
		}
	}
	sc.stack = sc.stack[:n-1]
	sc.old = sc.dir()
	sc.setDir(back)
}

func isCdOptionWord(tok string) bool {
	return strings.HasPrefix(tok, "-") && tok != "-"
}

func (sc *shellCdsModeScan) cdWordSpecial(tok string, end int) bool {
	switch {
	case cdBackWord(tok):
		sc.setDir(sc.old)
	case sc.unresolvedTarget(tok, end):
		sc.inHome, sc.rel, sc.abs = true, "", ""
	default:
		return false
	}
	sc.rest = end
	return true
}

func (sc *shellCdsModeScan) noTarget(end int) bool {
	i := end
	for i < len(sc.s) && (sc.s[i] == ' ' || sc.s[i] == '\t') {
		i++
	}
	return i >= len(sc.s) || strings.IndexByte(";&|\n)", sc.s[i]) >= 0
}

func (sc *shellCdsModeScan) bareCd() {
	prev := sc.dir()
	if isPushVerb(sc.verb) {
		if n := len(sc.stack); n > 0 {
			top := sc.stack[n-1]
			if top.inHome || !prev.inHome {
				sc.setDir(top)
			}
			sc.stack[n-1] = prev
			sc.old = prev
		}
		return
	}
	sc.inHome, sc.rel, sc.abs = false, "", ""
	sc.old = prev
}

func (sc *shellCdsModeScan) unresolvedTarget(tok string, end int) bool {
	start := end - len(tok)
	if sc.afterOpenParen(start) {
		return true
	}
	switch {
	case tok == "$":
		return sc.dollarParen(end)
	case tok != "" && tok[0] == '$':
		return psEnvTarget(sc.s[start:]) || sc.varAssigned(tok)
	}
	return false
}

const psAssignedScanLimit = 8

func (sc *shellCdsModeScan) varAssigned(tok string) bool {
	if len(tok) < 2 {
		return false
	}
	if !sc.assignedDone {
		sc.assigned, sc.assignedDone = psAssignedSet(sc.s), true
	}
	if _, ok := sc.assigned[tok]; ok {
		return true
	}
	if psPlainVar(tok) {
		return false
	}
	if sc.assignedScans++; sc.assignedScans > psAssignedScanLimit {
		return true
	}
	return psAssigned(sc.s, tok)
}

func psPlainVar(tok string) bool {
	if len(tok) < 2 || tok[0] != '$' {
		return false
	}
	body := tok[1:]
	if body[0] == '{' {
		if len(body) < 3 || body[len(body)-1] != '}' {
			return false
		}
		body = body[1 : len(body)-1]
	}
	for i := 0; i < len(body); i++ {
		if !isIdentChar(body[i]) {
			return false
		}
	}
	return true
}

func psAssignedSet(s string) map[string]struct{} {
	var set map[string]struct{}
	for i := 0; i < len(s); i++ {
		if s[i] != '$' {
			continue
		}
		j, ok := psVarEnd(s, i)
		if !ok || !psAssignOp(s[j:]) {
			continue
		}
		if set == nil {
			set = make(map[string]struct{})
		}
		set[s[i:j]] = struct{}{}
	}
	return set
}

func psVarEnd(s string, i int) (int, bool) {
	j := i + 1
	brace := j < len(s) && s[j] == '{'
	if brace {
		j++
	}
	names := j
	for j < len(s) && isIdentChar(s[j]) {
		j++
	}
	switch {
	case j == names:
		return 0, false
	case !brace:
		return j, true
	case j < len(s) && s[j] == '}':
		return j + 1, true
	}
	return 0, false
}

func psAssignOp(t string) bool {
	return t != "" && (t[0] == '=' || strings.HasPrefix(t, " ="))
}

func (sc *shellCdsModeScan) afterOpenParen(start int) bool {
	i := start - 1
	for i >= 0 && (sc.s[i] == ' ' || sc.s[i] == '\t') {
		i--
	}
	return i >= 0 && sc.s[i] == '('
}

func (sc *shellCdsModeScan) dollarParen(end int) bool {
	return end < len(sc.s) && sc.s[end] == '(' && psCdVerb(sc.verb)
}

func psCdVerb(v string) bool {
	switch strings.ToLower(v) {
	case "set-location", "sl", "push-location":
		return true
	}
	return false
}

func psAssigned(s, v string) bool {
	if len(v) < 2 {
		return false
	}
	return strings.Contains(s, v+" =") || strings.Contains(s, v+"=")
}

func psEnvTarget(t string) bool {
	rest, ok := strings.CutPrefix(t, "${env:")
	if !ok {
		rest, ok = strings.CutPrefix(t, "$env:")
	}
	if !ok {
		return false
	}
	n := 0
	for n < len(rest) && isIdentChar(rest[n]) {
		n++
	}
	return !homeLikeVar("$env:" + rest[:n])
}
