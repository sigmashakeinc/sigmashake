package ownedegress

import "strings"

const maxLoopLabels = 32

type loopForm struct {
	name   string
	labels []string
	body   string
}

func checkLoop(command, domain string) Result {
	for i := 0; i < len(command); i++ {
		if c := command[i]; (c < ' ' && c != '\n') || c > '~' {
			return refuse("the command has a control or a non-ASCII character")
		}
	}
	form, reason := parseLoop(command)
	if reason != "" {
		return refuse(reason)
	}
	start, end, reason := loopReference(form.body, form.name)
	if reason != "" {
		return refuse(reason)
	}
	for _, label := range form.labels {
		r := checkPlain(form.body[:start]+label+form.body[end:], domain)
		switch {
		case !r.OK:
			return refuse("the loop body for the label " + label + " is refused: " + r.Reason)
		case r.PipeShell:
			return refuse("a loop does not accept a pipe into a shell or an interpreter")
		}
	}
	return Result{OK: true}
}

const loopShape = "the loop does not have the form: for NAME in LABEL...; do COMMAND; done"

func parseLoop(s string) (loopForm, string) {
	name, rest, reason := parseLoopHeader(s)
	if reason != "" {
		return loopForm{}, reason
	}
	labels, rest := readLabels(rest)
	if labels == nil {
		return loopForm{}, "the loop labels are missing, are not plain words, or are too many"
	}
	body, reason := parseLoopTail(rest)
	if reason != "" {
		return loopForm{}, reason
	}
	return loopForm{name: name, labels: labels, body: body}, ""
}

func parseLoopHeader(s string) (name, rest, reason string) {
	rest, ok := strings.CutPrefix(s, "for ")
	if !ok {
		return "", "", loopShape
	}
	rest = strings.TrimLeft(rest, " ")
	end := strings.IndexByte(rest, ' ')
	if end < 0 || !isLoopName(rest[:end]) {
		return "", "", "the loop variable is not one of the allowed names"
	}
	name = rest[:end]
	rest, ok = strings.CutPrefix(strings.TrimLeft(rest[end:], " "), "in ")
	if !ok {
		return "", "", loopShape
	}
	return name, rest, ""
}

func parseLoopTail(rest string) (body, reason string) {
	rest, ok := strings.CutPrefix(strings.TrimLeft(rest, " \n"), "do")
	if !ok || rest == "" || (rest[0] != ' ' && rest[0] != '\n') {
		return "", loopShape
	}
	text, ok := strings.CutSuffix(rest, "done")
	core := strings.TrimRight(text, " \n;")
	if !ok || core == "" || !strings.ContainsAny(text[len(core):], ";\n") {
		return "", loopShape
	}
	return strings.Trim(core, " \n"), ""
}

func readLabels(s string) (labels []string, rest string) {
	for {
		s = strings.TrimLeft(s, " ")
		if s == "" {
			return nil, ""
		}
		if s[0] == ';' || s[0] == '\n' {
			break
		}
		i := strings.IndexAny(s, " ;\n")
		if i < 0 || !isLoopLabel(s[:i]) || len(labels) == maxLoopLabels {
			return nil, ""
		}
		labels = append(labels, s[:i])
		s = s[i:]
	}
	if len(labels) == 0 {
		return nil, ""
	}
	return labels, s[1:]
}

func loopReference(body, name string) (start, end int, reason string) {
	sc := loopScan{name: name}
	for i := 0; i < len(body); i++ {
		skip, reason := sc.step(body, i)
		if reason != "" {
			return 0, 0, reason
		}
		i += skip
	}
	if !sc.found {
		return 0, 0, "the loop body does not use the loop variable"
	}
	return sc.start, sc.end, ""
}

type loopScan struct {
	name       string
	quote      byte
	found      bool
	start, end int
}

func (sc *loopScan) step(body string, i int) (skip int, reason string) {
	c := body[i]
	switch {
	case sc.quote == '\'':
		if c == '\'' {
			sc.quote = 0
		} else if c == '$' {
			return 0, "the loop body has a $ in single quotes"
		}
	case c == '\'' && sc.quote == 0:
		sc.quote = c
	case c == '"':
		sc.quote ^= '"'
	case c == '$':
		return sc.reference(body, i)
	}
	return 0, ""
}

func (sc *loopScan) reference(body string, i int) (skip int, reason string) {
	ref, n := variableAt(body[i:])
	switch {
	case n == 0 || ref != sc.name:
		return 0, "the loop body has a $ that is not the loop variable"
	case sc.found:
		return 0, "the loop variable is used more than once"
	case !isHostLabelAt(body, i, i+n):
		return 0, "the loop variable is not one whole label of a URL host"
	}
	sc.found, sc.start, sc.end = true, i, i+n
	return n - 1, ""
}

func variableAt(s string) (name string, n int) {
	if len(s) > 1 && s[1] == '{' {
		j := strings.IndexByte(s, '}')
		if j < 0 || !isIdent(s[2:j]) {
			return "", 0
		}
		return s[2:j], j + 1
	}
	j := 1
	for j < len(s) && isIdentChar(s[j]) {
		j++
	}
	if j == 1 {
		return "", 0
	}
	return s[1:j], j
}

func isHostLabelAt(body string, s, e int) bool {
	if e >= len(body) || body[e] != '.' {
		return false
	}
	k := s
	for k > 0 && isHostChar(body[k-1]) {
		k--
	}
	return (k == s || body[s-1] == '.') && k >= 3 && body[k-3:k] == "://"
}

func isHostChar(c byte) bool {
	return isLabelChar(c) || c == '.' || (c >= 'A' && c <= 'Z')
}

var loopNames = map[string]bool{
	"h": true, "v": true, "x": true, "d": true, "s": true, "host": true,
	"sub": true, "label": true, "name": true, "svc": true, "site": true, "app": true,
}

func isLoopName(s string) bool { return loopNames[s] }

func isIdent(s string) bool {
	if s == "" || (s[0] >= '0' && s[0] <= '9') {
		return false
	}
	for i := 0; i < len(s); i++ {
		if !isIdentChar(s[i]) {
			return false
		}
	}
	return true
}

func isIdentChar(c byte) bool {
	return c == '_' || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9')
}

func isLoopLabel(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if !isLabelChar(s[i]) {
			return false
		}
	}
	return true
}
