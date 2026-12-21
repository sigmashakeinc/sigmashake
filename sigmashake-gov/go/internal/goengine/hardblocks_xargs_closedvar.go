package goengine

import "strings"

type closedVarLine struct {
	text  string
	built bool
	at    map[string]int
	until int
}

func (l *closedVarLine) allows(name string, start int) bool {
	if !l.built {
		l.build()
	}
	at, ok := l.at[name]
	return ok && at < start && start <= l.until
}

func (l *closedVarLine) build() {
	l.built = true
	l.at = map[string]int{}
	parsed := shellSplit(strings.TrimRight(l.text, " \t\r\n"), true)
	l.until = len(parsed)
	writes := map[string]int{}
	owner := map[int]bool{}
	pipe := false
	for i := 0; i < len(parsed); i++ {
		w := parsed[i]
		if !w.brk {
			if name, end, ok := closedAssignAt(parsed, i); ok && !pipe {
				writes[name]++
				l.at[name] = i
				owner[i] = true
				i = end
			}
			continue
		}
		switch w.op {
		case "&&":
		case "|":
			pipe = true
		default:
			l.until = i
			i = len(parsed)
		}
	}
	for n, c := range writes {
		if c != 1 {
			delete(l.at, n)
		}
	}
	l.dropWrittenElsewhere(parsed, owner)
}

func (l *closedVarLine) dropWrittenElsewhere(parsed []shWord, owner map[int]bool) {
	if len(l.at) == 0 {
		return
	}
	bad, stop := l.writtenElsewhere(parsed, owner)
	if stop || bad["PATH"] || bad["IFS"] || lineTaintOf(parsed, nil).all {
		l.at = nil
		return
	}
	for n := range bad {
		delete(l.at, n)
	}
}

func (l *closedVarLine) writtenElsewhere(parsed []shWord, owner map[int]bool) (bad map[string]bool, stop bool) {
	want := map[string]bool{"PATH": true, "IFS": true}
	for n := range l.at {
		want[n] = true
	}
	bad = map[string]bool{}
	for i, w := range parsed {
		if exactLineStops(w) {
			return nil, true
		}
		if owner[i] {
			continue
		}
		bareNames(w.text, want, bad)
		l.markDefaultAssign(w.text, bad)
	}
	return bad, false
}

func (l *closedVarLine) markDefaultAssign(text string, bad map[string]bool) {
	for n := range l.at {
		if strings.Contains(text, "${"+n+":=") || strings.Contains(text, "${"+n+"=") {
			bad[n] = true
		}
	}
}

func closedAssignAt(parsed []shWord, i int) (name string, end int, ok bool) {
	t := parsed[i].text
	if strings.HasSuffix(t, "=$") && i+1 < len(parsed) && parsed[i+1].brk && parsed[i+1].op == "(" {
		return closedParenAt(parsed, i)
	}
	return closedBacktickAt(parsed, i)
}

func collectPlainWords(parsed []shWord, from int) (parts []string, j int) {
	j = from
	for j < len(parsed) && !parsed[j].brk {
		parts = append(parts, parsed[j].text)
		j++
	}
	return parts, j
}

func closedParenAt(parsed []shWord, i int) (name string, end int, ok bool) {
	t := parsed[i].text
	name = t[:len(t)-2]
	parts, j := collectPlainWords(parsed, i+2)
	if j < len(parsed) && parsed[j].op == ")&&" && plainVarName(name) && closedSubstBody(parts) {
		return name, j, true
	}
	return "", 0, false
}

func closedBacktickAt(parsed []shWord, i int) (name string, end int, ok bool) {
	t := parsed[i].text
	eq := strings.Index(t, "=`")
	if eq < 1 || !plainVarName(t[:eq]) {
		return "", 0, false
	}
	parts, j := collectPlainWords(parsed, i)
	if j >= len(parsed) || parsed[j].op != "&&" {
		return "", 0, false
	}
	body, bodyOK := backtickBody(parts, eq)
	if !bodyOK || !closedSubstBody(body) {
		return "", 0, false
	}
	return t[:eq], j, true
}

func backtickBody(parts []string, eq int) ([]string, bool) {
	parts[0] = parts[0][eq+2:]
	last := len(parts) - 1
	if !strings.HasSuffix(parts[last], "`") {
		return nil, false
	}
	parts[last] = strings.TrimSuffix(parts[last], "`")
	if parts[0] == "" {
		parts = parts[1:]
	}
	if len(parts) > 0 && parts[len(parts)-1] == "" {
		parts = parts[:len(parts)-1]
	}
	return parts, true
}

func closedSubstBody(parts []string) bool {
	if len(parts) < 2 {
		return false
	}
	switch parts[0] {
	case "echo":
		for _, p := range parts[1:] {
			if !closedOutputToken(p) {
				return false
			}
		}
		return true
	case "git":
		return len(parts) == 3 && parts[1] == "rev-parse" && closedRevToken(parts[2])
	}
	return false
}

func closedOutputToken(p string) bool {
	if p == "" || p[0] == '-' {
		return false
	}
	for i := 0; i < len(p); i++ {
		if !isIdentChar(p[i]) && p[i] != '-' {
			return false
		}
	}
	return true
}

func closedRevToken(p string) bool {
	if closedOutputToken(p) {
		return true
	}
	rest, ok := strings.CutPrefix(p, "HEAD")
	if !ok || rest == "" {
		return false
	}
	for i := 0; i < len(rest); i++ {
		c := rest[i]
		if c != '~' && c != '^' && (c < '0' || c > '9') {
			return false
		}
	}
	return rest[0] == '~' || rest[0] == '^'
}

func soleVarRef(text string) (string, bool) {
	if len(text) >= 2 && text[0] == '"' && text[len(text)-1] == '"' {
		text = text[1 : len(text)-1]
	}
	if len(text) < 2 || text[0] != '$' {
		return "", false
	}
	name := text[1:]
	if len(name) >= 3 && name[0] == '{' && name[len(name)-1] == '}' {
		name = name[1 : len(name)-1]
	}
	return name, plainVarName(name)
}

func (h *scanHomeLineStepCmd) closedVarOperand(k int) bool {
	w := h.cf.words[k]
	if !w.dollar || w.subst || h.sc.closed == nil {
		return false
	}
	if h.cwd.inHome() || h.cwd.atOrAboveHome() || h.cwd.atProcRoot() {
		return false
	}
	name, ok := soleVarRef(w.text)
	return ok && h.sc.closed.allows(name, h.cf.start)
}
