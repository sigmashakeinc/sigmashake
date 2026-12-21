package goengine

import "strings"

type qnHeredoc struct {
	delim string
	strip bool
}

func (s *qnScan) addHeredoc(h qnHeredoc) {
	if s.nhd < len(s.hd) {
		s.hd[s.nhd] = h
		s.nhd++
		return
	}
	s.more = append(s.more, h)
}

func (s *qnScan) noteHeredoc() {
	i := s.pos
	if !s.heredocHere() {
		return
	}
	j := i + 2
	strip := j < len(s.cmd) && s.cmd[j] == '-'
	if strip {
		j++
	}
	for j < len(s.cmd) && (s.cmd[j] == ' ' || s.cmd[j] == '\t') {
		j++
	}
	if delim := heredocWord(s.cmd, j); delim != "" {
		s.addHeredoc(qnHeredoc{delim: delim, strip: strip})
	}
}

func (s *qnScan) heredocHere() bool {
	if t := s.top(); t != nil && t.kind == qnExpand {
		return false
	}
	return heredocOperator(s.cmd, s.pos)
}

func heredocOperator(cmd string, i int) bool {
	if i+2 >= len(cmd) || cmd[i+1] != '<' || cmd[i+2] == '<' {
		return false
	}
	return i == 0 || cmd[i-1] != '<'
}

func (s *qnScan) heredocBodies() {
	defer func() { s.nhd, s.more = 0, nil }()
	for i := 0; i < s.nhd; i++ {
		if s.skipHeredoc(s.hd[i]) {
			return
		}
	}
	for _, h := range s.more {
		if s.skipHeredoc(h) {
			return
		}
	}
}

func (s *qnScan) skipHeredoc(h qnHeredoc) (stop bool) {
	for s.pos < len(s.cmd) {
		rest := s.cmd[s.pos:]
		n := len(rest)
		if nl := strings.IndexByte(rest, '\n'); nl >= 0 {
			n = nl + 1
		}
		text := strings.TrimSuffix(rest[:n], "\n")
		line := text
		if s.bqOpen > 0 {
			line = text[:unescapedBackquote(text)]
		}
		cut := len(line) < len(text)
		lead := 0
		if h.strip {
			lead = len(line) - len(strings.TrimLeft(line, "\t"))
		}
		switch word := line[lead:]; {
		case word == h.delim:
			s.keep(len(line))
			if !cut {
				s.keep(n - len(text))
			}
			return cut
		case delimParen(word, h.delim) && s.inSubst():
			s.keep(lead + len(h.delim))
			return true
		case cut:
			s.keep(len(line))
			return true
		}
		s.keep(n)
	}
	return false
}

func delimParen(word, delim string) bool {
	return len(word) == len(delim)+1 && word[len(delim)] == ')' && strings.HasPrefix(word, delim)
}

func (s *qnScan) inSubst() bool {
	t := s.top()
	return t != nil && t.kind == qnSubst
}

func heredocWord(cmd string, j int) string {
	w := cmd[j:heredocWordEnd(cmd, j)]
	if strings.IndexAny(w, `'"\`) < 0 {
		return w
	}
	if inner, ok := wholeQuotedWord(w); ok {
		return inner
	}
	return unquoteHeredocWord(w)
}

func heredocWordEnd(cmd string, k int) int {
	for k < len(cmd) && !isBlankOrOperator(cmd[k]) {
		switch c := cmd[k]; c {
		case '\'', '"':
			e := strings.IndexByte(cmd[k+1:], c)
			if e < 0 {
				return len(cmd)
			}
			k += e + 2
		case '\\':
			k += 2
		default:
			k++
		}
	}
	return min(k, len(cmd))
}

func wholeQuotedWord(w string) (string, bool) {
	n := len(w)
	if n >= 2 && (w[0] == '\'' || w[0] == '"') && w[n-1] == w[0] && strings.IndexAny(w[1:n-1], `'"\`) < 0 {
		return w[1 : n-1], true
	}
	if n >= 2 && w[0] == '\\' && strings.IndexAny(w[1:], `'"\`) < 0 {
		return w[1:], true
	}
	return "", false
}

func unquoteHeredocWord(w string) string {
	var b strings.Builder
	for i := 0; i < len(w); i++ {
		switch c := w[i]; c {
		case '\'', '"':
			e := strings.IndexByte(w[i+1:], c)
			if e < 0 {
				b.WriteString(w[i+1:])
				return b.String()
			}
			b.WriteString(w[i+1 : i+1+e])
			i += e + 1
		case '\\':
			if i+1 < len(w) {
				i++
				b.WriteByte(w[i])
			}
		default:
			b.WriteByte(c)
		}
	}
	return b.String()
}

func (s *qnScan) noteCaseKeyword() {
	t := s.top()
	if t == nil || t.kind != qnSubst {
		return
	}
	switch {
	case caseKeyword(s.cmd, s.pos):
		t.caseParens = append(t.caseParens, t.parens)
	case len(t.caseParens) > 0 && commandWord(s.cmd, s.pos, "esac"):
		t.caseParens = t.caseParens[:len(t.caseParens)-1]
	}
}

func (f *qnFrame) inCasePattern() bool {
	n := len(f.caseParens)
	return n > 0 && f.caseParens[n-1] == f.parens
}

func caseKeyword(cmd string, i int) bool {
	e := i + 4
	return strings.HasPrefix(cmd[i:], "case") && e < len(cmd) && strings.IndexByte(" \t\n", cmd[e]) >= 0
}

func startsReservedWord(cmd string, i int) bool {
	for _, w := range [...]string{"if", "then", "else", "elif", "while", "until", "do", "time", "!", "{"} {
		if commandWord(cmd, i, w) {
			return true
		}
	}
	return false
}

func commandWord(cmd string, i int, w string) bool {
	e := i + len(w)
	return strings.HasPrefix(cmd[i:], w) && (e >= len(cmd) || strings.IndexByte(" \t\n;&|()", cmd[e]) >= 0)
}
