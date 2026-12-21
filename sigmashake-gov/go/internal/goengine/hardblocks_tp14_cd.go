package goengine

import "strings"

func cdTildeForm(w string) (t cdTarget, back, ok bool) {
	switch {
	case w == "~-":
		return cdTarget{kind: cdKindBack}, true, true
	case strings.HasPrefix(w, "~-/"):
		return cdTarget{kind: cdKindUnknown}, false, true
	case w == "~+" || strings.HasPrefix(w, "~+/"):
		return cdTarget{op: w}, false, true
	}
	return cdTarget{}, false, false
}

func shellWritesRulesPlain(plain string) bool {
	return rulesCdChainWritesBare(plain, false) || shellWritesRulesNoCd(plain)
}

func (c *rulesCwd) cdTildeOldCur(op string, more bool) bool {
	if strings.ContainsAny(op, "$`*?[{") {
		return false
	}
	switch {
	case op == "~-" || strings.HasPrefix(op, "~-/"):
		c.set(false, "~")
		c.walk(op[2:])
	case (op == "~+" || strings.HasPrefix(op, "~+/")) && !c.isStart():
		c.walk("." + op[2:])
	default:
		return false
	}
	c.moreUnknown(more)
	return true
}

func (c *rulesCwd) moreUnknown(more bool) {
	if more {
		c.unk, c.plain = true, false
	}
}

func rulesBareText(s string) string {
	t, _ := rulesBareScan(s)
	return t
}

func rulesBareScan(s string) (string, int) {
	const ext = ".rules"
	if !strings.Contains(s, ext) {
		return s, 0
	}
	var b strings.Builder
	var scan bareScan
	last, changed, steps := 0, false, 0
	for from := 0; from < len(s); {
		i := strings.Index(s[from:], ext)
		if i < 0 {
			break
		}
		p := from + i
		from = p + len(ext)
		if !bareRulesAfter(s, from) {
			continue
		}
		start, n := scan.nameStart(s, p)
		steps += n
		if start >= p || !relRulesBefore(s, start) || (changed && start == last) {
			continue
		}
		b.WriteString(s[last:start])
		b.WriteString(".sigmashake/rules/")
		last, changed = start, true
	}
	if !changed {
		return s, steps
	}
	b.WriteString(s[last:])
	return b.String(), steps
}

type bareScan struct{ p, start int }

func (r *bareScan) nameStart(s string, p int) (start, steps int) {
	start = p
	for start > r.p && !relRulesWordStartByte(s[start-1]) && s[start-1] != '/' && s[start-1] != '\\' {
		start--
	}
	steps = p - start
	if start == r.p {
		start = r.start
	}
	r.p, r.start = p, start
	return start, steps
}

func cdWordTarget(ws []string) cdTarget {
	if t, _, ok := cdTildeForm(ws[0]); ok {
		t.more = cdMoreAfter(ws, 1)
		return t
	}
	op, n := cdJoinSubstN(ws)
	return cdTarget{op: strings.TrimRight(op, ")"), more: cdMoreAfter(ws, n)}
}

func pushdWordTarget(ws []string) cdTarget {
	if t, back, ok := cdTildeForm(ws[0]); ok {
		if back {
			t.kind = cdKindUnknown
		} else if t.kind == cdKindCd {
			t.kind = cdKindPush
		}
		t.more = cdMoreAfter(ws, 1)
		return t
	}
	op, n := cdJoinSubstN(ws)
	return cdTarget{op: strings.TrimRight(op, ")"), kind: cdKindPush, more: cdMoreAfter(ws, n)}
}

func pushdStackWord(w string) bool {
	if w == "-n" || w == "-" || strings.HasPrefix(w, "+") {
		return true
	}
	return len(w) > 1 && w[0] == '-' && w[1] >= '0' && w[1] <= '9'
}

func bareRulesAfter(s string, end int) bool {
	return relRulesAfter(s, end) || s[end] == '*' || s[end] == '{'
}
