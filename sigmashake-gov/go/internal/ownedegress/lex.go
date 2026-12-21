package ownedegress

import "strings"

type word struct {
	text   string
	quoted bool
}

var redirects = []string{"2>&1", "2>/dev/null", "1>/dev/null", "&>/dev/null", ">/dev/null"}

func redirectLen(s string) int {
	for _, r := range redirects {
		if !strings.HasPrefix(s, r) {
			continue
		}
		if len(s) == len(r) || s[len(r)] == ' ' || s[len(r)] == '|' {
			return len(r)
		}
	}
	return 0
}

type lexer struct {
	cmd    string
	pos    int
	sb     strings.Builder
	inWord bool
	quoted bool
	cur    []word
	segs   [][]word
	ops    []string
}

func lex(cmd string) (segs [][]word, ops []string, reason string) {
	l := &lexer{cmd: cmd}
	for l.pos < len(l.cmd) {
		if reason = l.step(); reason != "" {
			return nil, nil, reason
		}
	}
	l.endWord()
	if len(l.cur) == 0 {
		return nil, nil, "the command is empty or ends with an operator"
	}
	l.segs = append(l.segs, l.cur)
	return l.segs, l.ops, ""
}

func (l *lexer) step() string {
	if !l.inWord {
		if n := redirectLen(l.cmd[l.pos:]); n > 0 {
			l.pos += n
			return ""
		}
	}
	switch c := l.cmd[l.pos]; c {
	case ' ':
		l.endWord()
		l.pos++
	case '\'':
		return l.single()
	case '"':
		return l.double()
	default:
		return l.operatorOrChar(c)
	}
	return ""
}

func (l *lexer) operatorOrChar(c byte) string {
	switch c {
	case '|':
		return l.pipe()
	case '&':
		return l.amp()
	case '$':
		return l.dollar()
	case '#':
		if !l.inWord {
			return "the command has a comment"
		}
	case ';', '<', '>', '(', ')', '`', '\\', '{', '}':
		return "the command has the shell syntax " + string(c)
	}
	l.add(c)
	return ""
}

func (l *lexer) add(c byte) {
	l.sb.WriteByte(c)
	l.inWord = true
	l.pos++
}

func (l *lexer) endWord() {
	if l.inWord {
		l.cur = append(l.cur, word{text: l.sb.String(), quoted: l.quoted})
	}
	l.sb.Reset()
	l.inWord = false
	l.quoted = false
}

func (l *lexer) sep(op string) string {
	l.endWord()
	if len(l.cur) == 0 {
		return "the command has an empty part before " + op
	}
	l.segs = append(l.segs, l.cur)
	l.cur = nil
	l.ops = append(l.ops, op)
	return ""
}

func (l *lexer) single() string {
	end := strings.IndexByte(l.cmd[l.pos+1:], '\'')
	if end < 0 {
		return "the command has a quote that does not close"
	}
	l.sb.WriteString(l.cmd[l.pos+1 : l.pos+1+end])
	l.inWord, l.quoted = true, true
	l.pos += end + 2
	return ""
}

func (l *lexer) double() string {
	for i := l.pos + 1; i < len(l.cmd); i++ {
		c := l.cmd[i]
		switch {
		case c == '"':
			l.inWord, l.quoted = true, true
			l.pos = i + 1
			return ""
		case c == '\\' || c == '`':
			return "the command has a backslash or a backtick in a double quote"
		case c == '$' && i+1 < len(l.cmd) && l.cmd[i+1] == '(':
			return "the command has a command substitution"
		}
		l.sb.WriteByte(c)
	}
	return "the command has a quote that does not close"
}

func (l *lexer) pipe() string {
	if l.pos+1 < len(l.cmd) && l.cmd[l.pos+1] == '|' {
		return "the command has ||"
	}
	l.pos++
	return l.sep("|")
}

func (l *lexer) amp() string {
	if l.pos+1 >= len(l.cmd) || l.cmd[l.pos+1] != '&' {
		return "the command has a background job"
	}
	l.pos += 2
	return l.sep("&&")
}

func (l *lexer) dollar() string {
	if l.pos+1 < len(l.cmd) {
		switch l.cmd[l.pos+1] {
		case '(', '\'', '"':
			return "the command has a command substitution or an ANSI-C quote"
		}
	}
	l.add('$')
	return ""
}
