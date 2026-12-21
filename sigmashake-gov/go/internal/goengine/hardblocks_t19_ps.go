package goengine

import "strings"

const (
	psJoinSpan     = 512
	psJoinOperands = 16
	psJoinMax      = 32
	psOperandSeps  = " \t\r\n,()|;={}'\"+"
)

func psOperandBare(w string) bool {
	return w != "" && !(w[0] == '-' && len(w) > 1 && isLetter(w[1]))
}

func psOperandEndingAt(s string, e, lo int) (string, int, bool) {
	if psIsQuote(s[e]) {
		st := strings.LastIndexByte(s[lo:e], s[e])
		if st < 0 {
			return "", 0, false
		}
		return s[lo+st+1 : e], lo + st, true
	}
	st := e
	for st >= lo && strings.IndexByte(psOperandSeps, s[st]) < 0 {
		st--
	}
	w := s[st+1 : e+1]
	return w, st + 1, psOperandBare(w)
}

func psOperandAt(s string, k, hi int) (string, int, bool) {
	if k >= hi {
		return "", 0, false
	}
	if psIsQuote(s[k]) {
		e := strings.IndexByte(s[k+1:hi], s[k])
		if e < 0 {
			return "", 0, false
		}
		return s[k+1 : k+1+e], k + e + 2, true
	}
	end := k
	for end < hi && strings.IndexByte(psOperandSeps, s[end]) < 0 {
		end++
	}
	w := s[k:end]
	return w, end, psOperandBare(w)
}

func psOperandsBefore(s string, i int) ([]string, int, bool) {
	if ops, start, ok := psOperandGroupBefore(s, i); ok {
		return ops, start, true
	}
	return psOperandListBefore(s, i)
}

func psOperandGroupBefore(s string, i int) ([]string, int, bool) {
	lo := max(0, i-psJoinSpan)
	e := prevNonBlank(s, i)
	if e < lo || s[e] != ')' {
		return nil, 0, false
	}
	open := psParenOpenBefore(s, e, lo)
	if open < 0 {
		return nil, 0, false
	}
	ops, end, ok := psOperandsAfter(s, open+1)
	if !ok || skipSpaces(s, end) != e {
		return nil, 0, false
	}
	return ops, open, true
}

func psParenOpenBefore(s string, e, lo int) int {
	depth := 0
	for k := e; k >= lo; k-- {
		switch s[k] {
		case ')':
			depth++
		case '(':
			if depth--; depth == 0 {
				return k
			}
		}
	}
	return -1
}

func psOperandListBefore(s string, i int) ([]string, int, bool) {
	lo := max(0, i-psJoinSpan)
	var rev []string
	start := i
	for e := prevNonBlank(s, i); len(rev) < psJoinOperands; {
		if e < lo {
			return nil, 0, false
		}
		w, st, ok := psOperandEndingAt(s, e, lo)
		if !ok {
			return nil, 0, false
		}
		rev, start = append(rev, w), st
		p := prevNonBlank(s, st)
		if p < lo || s[p] != ',' {
			break
		}
		e = prevNonBlank(s, p)
	}
	for l, r := 0, len(rev)-1; l < r; l, r = l+1, r-1 {
		rev[l], rev[r] = rev[r], rev[l]
	}
	return rev, start, len(rev) > 0
}

func psOperandsAfter(s string, k int) ([]string, int, bool) {
	hi := min(len(s), k+psJoinSpan)
	var out []string
	end := k
	for len(out) < psJoinOperands {
		w, next, ok := psOperandAt(s, skipSpaces(s, end), hi)
		if !ok {
			return nil, 0, false
		}
		out, end = append(out, w), next
		if c := skipSpaces(s, end); c < hi && s[c] == ',' {
			end = c + 1
			continue
		}
		break
	}
	return out, end, len(out) > 0
}

func psFormatText(format string, ops []string) string {
	var b strings.Builder
	for i := 0; i < len(format); i++ {
		if format[i] == '{' {
			if n, end, ok := psFormatIndex(format, i); ok && n < len(ops) {
				b.WriteString(ops[n])
				i = end
				continue
			}
		}
		b.WriteByte(format[i])
	}
	return b.String()
}

func psFormatIndex(format string, i int) (n, end int, ok bool) {
	j := i + 1
	for j < len(format) && j < i+4 && format[j] >= '0' && format[j] <= '9' {
		n = n*10 + int(format[j]-'0')
		j++
	}
	if j == i+1 || j >= len(format) || format[j] != '}' {
		return 0, 0, false
	}
	return n, j, true
}

func psJoinAt(s string, i int) (start, end int, text string, ok bool) {
	switch {
	case hasFoldPrefix(s[i:], "-join") && (i+5 >= len(s) || s[i+5] == ' ' || s[i+5] == '\t' || psIsQuote(s[i+5])):
		return psJoinSpanAt(s, i)
	case hasFoldPrefix(s[i:], "-f") && i+2 < len(s) && (s[i+2] == ' ' || s[i+2] == '\t'):
		return psFormatSpanAt(s, i)
	}
	return 0, 0, "", false
}

func psJoinSpanAt(s string, i int) (start, end int, text string, ok bool) {
	ops, start, ok := psOperandsBefore(s, i)
	if !ok {
		return 0, 0, "", false
	}
	sep, end, ok := psOperandAt(s, skipSpaces(s, i+5), min(len(s), i+5+psJoinSpan))
	if !ok {
		return 0, 0, "", false
	}
	return start, end, strings.Join(ops, sep), true
}

func psFormatSpanAt(s string, i int) (start, end int, text string, ok bool) {
	e := prevNonBlank(s, i)
	if e < 0 || !psIsQuote(s[e]) {
		return 0, 0, "", false
	}
	format, start, ok := psOperandEndingAt(s, e, max(0, i-psJoinSpan))
	if !ok {
		return 0, 0, "", false
	}
	ops, end, ok := psOperandsAfter(s, i+2)
	if !ok {
		return 0, 0, "", false
	}
	return start, end, psFormatText(format, ops), true
}

func psJoinSpanFor(s string, i, last int) (start, end int, text string, ok bool) {
	if s[i] != '-' || i == 0 || !psJoinLead(s[i-1]) {
		return 0, 0, "", false
	}
	for _, at := range [2]func(string, int) (int, int, string, bool){psJoinAt, psJoinUnaryAt} {
		start, end, text, ok = at(s, i)
		if ok && start >= last && psNamesTarget(foldPath(text)) {
			return start, end, text, true
		}
	}
	return 0, 0, "", false
}

func psJoinLead(c byte) bool {
	return c == ' ' || c == '\t' || c == '(' || c == ')' || psIsQuote(c)
}

func psJoinUnaryAt(s string, i int) (start, end int, text string, ok bool) {
	if !hasFoldPrefix(s[i:], "-join") {
		return 0, 0, "", false
	}
	k := skipSpaces(s, i+5)
	if k < len(s) && s[k] == '(' {
		ops, e, ok := psOperandsAfter(s, k+1)
		c := skipSpaces(s, e)
		if !ok || c >= len(s) || s[c] != ')' {
			return 0, 0, "", false
		}
		return i, c + 1, strings.Join(ops, ""), true
	}
	ops, e, ok := psOperandsAfter(s, k)
	return i, e, strings.Join(ops, ""), ok
}

func psJoinFormText(s string) (string, bool) {
	if !hasFold(s, "-join") && !hasFold(s, "-f") {
		return "", false
	}
	var b strings.Builder
	last, places := 0, 0
	var q byte
	for i := 0; i < len(s); i++ {
		if q != 0 {
			i, q = psQuoteStep(s, i, q)
			continue
		}
		if psIsQuote(s[i]) {
			q = s[i]
			continue
		}
		start, end, text, ok := psJoinSpanFor(s, i, last)
		if !ok {
			continue
		}
		if places++; places > psJoinMax {
			return psSplatOpenPiece, true
		}
		b.WriteString(s[last:start])
		b.WriteString(text)
		last, i = end, end-1
	}
	if places == 0 {
		return "", false
	}
	b.WriteString(s[last:])
	return psUnparen(b.String()), true
}
