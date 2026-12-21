package goengine

import (
	"strings"

	"github.com/sigmashakeinc/ssg-go/internal/wire"
)

const quoteNormMaxScan = wire.MaxRequestBytes

const (
	qnDouble    = 'q'
	qnSubst     = '('
	qnBackquote = '`'
	qnExpand    = 'x'
)

type qnFrame struct {
	parens       int
	caseParens   []int
	kind         byte
	segStart     bool
	dataSeg      bool
	open, closer byte
}

type qnScan struct {
	cmd       string
	pos       int
	out       []byte
	stack     []qnFrame
	bqOpen    int
	hd        [2]qnHeredoc
	nhd       int
	more      []qnHeredoc
	wordStart bool
	segStart  bool
	dataSeg   bool
	feeds     feedsState
	rescan    bool
}

type feedsState uint8

const (
	feedsUnknown feedsState = iota
	feedsNo
	feedsYes
)

func quoteNormalize(cmd string) string {
	return quoteNormalizeMode(cmd, false)
}

func quoteNormalizeMode(cmd string, rescan bool) string {
	if len(cmd) > quoteNormMaxScan || strings.IndexAny(cmd, `'"\$`) < 0 {
		return ""
	}
	s := &qnScan{cmd: cmd, wordStart: true, segStart: true, rescan: rescan}
	for s.pos < len(cmd) {
		if n := len(s.stack); n > 0 && s.stack[n-1].kind == qnDouble {
			s.stepDouble()
		} else {
			s.stepShell()
		}
	}
	if s.out == nil || string(s.out) == cmd {
		return ""
	}
	return string(s.out)
}

func (s *qnScan) keep(n int) {
	if s.out != nil {
		s.out = append(s.out, s.cmd[s.pos:s.pos+n]...)
	}
	s.pos += n
}

func (s *qnScan) replace(text string, n int) {
	if s.out == nil {
		s.out = make([]byte, 0, len(s.cmd))
		s.out = append(s.out, s.cmd[:s.pos]...)
	}
	s.out = append(s.out, text...)
	s.pos += n
}

func (s *qnScan) push(kind byte) {
	if s.stack == nil {
		s.stack = make([]qnFrame, 0, 8)
	}
	s.stack = append(s.stack, qnFrame{kind: kind, segStart: s.segStart, dataSeg: s.dataSeg})
	if kind == qnBackquote {
		s.bqOpen++
	}
}

func (s *qnScan) pop() {
	n := len(s.stack) - 1
	s.segStart, s.dataSeg = s.stack[n].segStart, s.stack[n].dataSeg
	if s.stack[n].kind == qnBackquote {
		s.bqOpen--
	}
	s.stack = s.stack[:n]
	s.wordStart = false
}

func (s *qnScan) newCommand() {
	s.segStart, s.dataSeg, s.wordStart = true, false, true
}

func (s *qnScan) top() *qnFrame {
	if n := len(s.stack); n > 0 {
		return &s.stack[n-1]
	}
	return nil
}

func (s *qnScan) stepShell() {
	c := s.cmd[s.pos]
	if s.stepExpansion(c) {
		return
	}
	s.noteFirstWord(c)
	switch c {
	case '\'':
		s.single(s.pos, s.pos)
	case '"':
		s.double(s.pos, s.pos)
	case '\\':
		s.backslash()
	case '$':
		s.dollar()
	case '#':
		s.hash()
	case '`':
		s.backquote()
	case '(', ')':
		s.paren(c)
	default:
		s.plain(c)
	}
}

func (s *qnScan) noteFirstWord(c byte) {
	if s.segStart && s.wordStart && !isBlankOrOperator(c) {
		s.dataSeg = startsDataCommand(s.cmd, s.pos)
		s.segStart = startsReservedWord(s.cmd, s.pos)
		s.noteCaseKeyword()
	}
}

func (s *qnScan) hash() {
	if s.wordStart {
		s.comment()
		return
	}
	s.plain('#')
}

func (s *qnScan) stepDouble() {
	switch s.cmd[s.pos] {
	case '\\':
		s.keep(min(2, len(s.cmd)-s.pos))
	case '"':
		s.keep(1)
		s.pop()
	case '$':
		if s.pos+1 < len(s.cmd) && s.cmd[s.pos+1] == '(' {
			s.openParenExpansion()
			return
		}
		s.keep(1)
	case '`':
		s.keep(1)
		s.toggleBackquote()
	default:
		rest := s.cmd[s.pos:]
		n := strings.IndexAny(rest, "\\\"$`")
		if n <= 0 {
			n = len(rest)
		}
		s.keep(n)
	}
}

func (s *qnScan) plain(c byte) {
	if c == '<' {
		s.noteHeredoc()
	}
	s.keep(1)
	switch {
	case c == '\n':
		s.newCommand()
		s.heredocBodies()
	case c == ';' || c == '&' || c == '|':
		s.newCommand()
	case isBlankOrOperator(c):
		s.wordStart = true
	default:
		s.wordStart = false
	}
}

func (s *qnScan) comment() {
	rest := s.cmd[s.pos:]
	end := strings.IndexByte(rest, '\n')
	if end < 0 {
		end = len(rest)
	}
	if s.bqOpen > 0 {
		end = unescapedBackquote(rest[:end])
	}
	s.keep(end)
}

func unescapedBackquote(text string) int {
	for k := 0; k < len(text); k++ {
		switch text[k] {
		case '\\':
			k++
		case '`':
			return k
		}
	}
	return len(text)
}

func (s *qnScan) paren(c byte) {
	if c == '(' && s.arithCommandStart() {
		s.keep(2)
		s.pushExpand('(', ')', 1)
		return
	}
	if c == '(' && s.processSubstitution() {
		s.keep(1)
		s.push(qnSubst)
		s.newCommand()
		return
	}
	s.keep(1)
	if t := s.top(); t != nil && t.kind == qnSubst {
		switch {
		case c == '(':
			t.parens++
		case t.inCasePattern():
		case t.parens > 0:
			t.parens--
		default:
			s.pop()
			return
		}
	}
	s.newCommand()
}

func (s *qnScan) processSubstitution() bool {
	t := s.top()
	return s.pos > 0 && (s.cmd[s.pos-1] == '<' || s.cmd[s.pos-1] == '>') &&
		(t == nil || t.kind != qnExpand)
}

func (s *qnScan) backquote() {
	s.keep(1)
	s.toggleBackquote()
}

func (s *qnScan) toggleBackquote() {
	if s.bqOpen == 0 {
		s.push(qnBackquote)
		s.newCommand()
		return
	}
	for len(s.stack) > 0 {
		kind := s.top().kind
		s.pop()
		if kind == qnBackquote {
			return
		}
	}
}

func (s *qnScan) dollar() {
	if s.pos+1 >= len(s.cmd) {
		s.plain('$')
		return
	}
	switch s.cmd[s.pos+1] {
	case '\'':
		s.single(s.pos, s.pos+1)
	case '"':
		s.double(s.pos, s.pos+1)
	case '(':
		s.openParenExpansion()
	case '[':
		s.keep(2)
		s.pushExpand('[', ']', 0)
	case '{':
		s.keep(2)
		s.pushExpand(0, '}', 0)
	default:
		s.plain('$')
	}
}

func (s *qnScan) openParenExpansion() {
	if s.pos+2 < len(s.cmd) && s.cmd[s.pos+2] == '(' {
		s.keep(3)
		s.pushExpand('(', ')', 1)
		return
	}
	s.keep(2)
	s.push(qnSubst)
	s.newCommand()
}

func (s *qnScan) pushExpand(open, closer byte, depth int) {
	s.push(qnExpand)
	t := s.top()
	t.open, t.closer, t.parens = open, closer, depth
	s.segStart, s.dataSeg, s.wordStart = false, false, true
}

func (s *qnScan) arithCommandStart() bool {
	return s.segStart && s.wordStart && s.pos+1 < len(s.cmd) && s.cmd[s.pos+1] == '('
}

func (s *qnScan) stepExpansion(c byte) bool {
	t := s.top()
	if t == nil || t.kind != qnExpand {
		return false
	}
	switch {
	case t.open != 0 && c == t.open:
		t.parens++
	case c == t.closer:
		s.keep(1)
		if t.parens > 0 {
			t.parens--
			return true
		}
		s.pop()
		return true
	}
	return false
}

func (s *qnScan) single(start, q int) {
	s.wordStart = false
	end := closingSingle(s.cmd, q, q > start)
	if end < 0 {
		s.keep(q + 1 - start)
		return
	}
	body := s.cmd[q+1 : end]
	if neutralSingleBody(body) && !heredocOperand(s.cmd, start) && !s.inertData(start, q, end) {
		s.replace(body, end+1-start)
		return
	}
	s.keep(end + 1 - start)
}

func (s *qnScan) inertData(start, q, end int) bool {
	return s.dataSeg && q == start && len(s.stack) == 0 &&
		dataArgument(s.cmd, start, end) && !s.feedsCmd()
}

func (s *qnScan) feedsCmd() bool {
	if s.rescan {
		return feedsCommand(s.cmd)
	}
	if s.feeds == feedsUnknown {
		s.feeds = feedsNo
		if feedsCommand(s.cmd) {
			s.feeds = feedsYes
		}
	}
	return s.feeds == feedsYes
}

func feedsCommand(text string) bool {
	for i := 0; i < len(text); i++ {
		switch {
		case text[i] == '|' && i+1 < len(text) && text[i+1] == '|':
			i++
		case text[i] == '|':
			return true
		case text[i] == '>' && i+1 < len(text) && text[i+1] == '(':
			return true
		}
	}
	return false
}

func (s *qnScan) double(start, q int) {
	s.wordStart = false
	if end := neutralDoubleEnd(s.cmd, q); end >= 0 && !heredocOperand(s.cmd, start) {
		s.replace(s.cmd[q+1:end], end+1-start)
		return
	}
	rest := s.cmd[q+1:]
	if i := strings.IndexAny(rest, "\\\"$`"); i >= 0 && rest[i] == '"' {
		s.keep(q + 1 + i + 1 - start)
		return
	}
	s.keep(q + 1 - start)
	s.push(qnDouble)
}

func (s *qnScan) backslash() {
	if s.pos+1 >= len(s.cmd) {
		s.keep(1)
		s.wordStart = false
		return
	}
	next := s.cmd[s.pos+1]
	switch {
	case next == '\n':
		s.replace("", 2)
		return
	case ordinaryEscaped(next) && !heredocOperand(s.cmd, s.pos):
		s.replace(s.cmd[s.pos+1:s.pos+2], 2)
	default:
		s.keep(2)
	}
	s.wordStart = false
}

func isBlankOrOperator(c byte) bool {
	return strings.IndexByte(" \t\n;&|()<>", c) >= 0
}

func startsDataCommand(cmd string, i int) bool {
	for _, name := range [...]string{"printf", "echo"} {
		if strings.HasPrefix(cmd[i:], name) && i+len(name) < len(cmd) && (cmd[i+len(name)] == ' ' || cmd[i+len(name)] == '\t') {
			return true
		}
	}
	return false
}

func dataArgument(cmd string, start, end int) bool {
	blankBefore := start > 0 && (cmd[start-1] == ' ' || cmd[start-1] == '\t')
	endsWord := end+1 >= len(cmd) || strings.IndexByte(" \t\n;&|()<>", cmd[end+1]) >= 0
	return blankBefore && endsWord && !redirectOperand(cmd, start)
}

func redirectOperand(cmd string, i int) bool {
	j := i - 1
	for j >= 0 && (cmd[j] == ' ' || cmd[j] == '\t') {
		j--
	}
	return j >= 0 && (cmd[j] == '<' || cmd[j] == '>')
}

func heredocOperand(cmd string, i int) bool {
	j := i - 1
	for j >= 0 && (cmd[j] == ' ' || cmd[j] == '\t') {
		j--
	}
	if j >= 0 && cmd[j] == '-' {
		j--
	}
	return j >= 1 && cmd[j] == '<' && cmd[j-1] == '<'
}

func closingSingle(cmd string, q int, dollar bool) int {
	if !dollar {
		j := strings.IndexByte(cmd[q+1:], '\'')
		if j < 0 {
			return -1
		}
		return q + 1 + j
	}
	for k := q + 1; k < len(cmd); k++ {
		switch cmd[k] {
		case '\\':
			k++
		case '\'':
			return k
		}
	}
	return -1
}

func neutralSingleBody(body string) bool {
	for i := 0; i < len(body); i++ {
		if !neutralWordByte(body[i]) {
			return false
		}
	}
	return true
}

func neutralDoubleEnd(cmd string, q int) int {
	braces := 0
	for k := q + 1; k < len(cmd); k++ {
		b := cmd[k]
		switch {
		case b == '"':
			if braces == 0 {
				return k
			}
			return -1
		case neutralWordByte(b) || b == '$':
		case b == '{' && cmd[k-1] == '$':
			braces++
		case b == '}' && braces > 0:
			braces--
		default:
			return -1
		}
	}
	return -1
}

func neutralWordByte(b byte) bool {
	switch {
	case b >= 'a' && b <= 'z', b >= 'A' && b <= 'Z', b >= '0' && b <= '9', b >= 0x80:
		return true
	}
	return strings.IndexByte("_./:@+=,-%", b) >= 0
}

func ordinaryEscaped(b byte) bool {
	return b < 0x80 && neutralWordByte(b)
}
