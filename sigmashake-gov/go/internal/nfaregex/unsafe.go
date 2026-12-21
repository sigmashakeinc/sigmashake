package nfaregex

import "fmt"

func UnsafeReason(pattern string) string {
	if len(pattern) > maxPatternLen {
		return fmt.Sprintf("pattern is %d bytes, limit %d", len(pattern), maxPatternLen)
	}
	if isUnsafePattern(pattern) {
		return "pattern puts a quantifier (+ * {) on a group that contains a quantifier or an alternation (ReDoS shape)"
	}
	return ""
}

func Problem(pattern string) string {
	if r := UnsafeReason(pattern); r != "" {
		return r
	}
	if _, err := Compile(pattern); err != nil {
		return err.Error()
	}
	return ""
}

func isUnsafePattern(pattern string) bool {
	if len(pattern) > maxPatternLen {
		return true
	}
	i := 0
	for i < len(pattern) {
		if pattern[i] == '\\' {
			i += 2
			continue
		}
		if pattern[i] == '(' && isUnsafeGroupAt(pattern, i) {
			return true
		}
		i++
	}
	return false
}

func isUnsafeGroupAt(pattern string, i int) bool {
	g := unsafeGroupScan{depth: 1}
	j := skipGroupModifier(pattern, i+1)
	for j < len(pattern) && g.depth > 0 {
		if pattern[j] == '\\' {
			j += 2
			continue
		}
		if g.step(pattern[j]) {
			break
		}
		j++
	}
	if !g.closedWithHazard() || j+1 >= len(pattern) {
		return false
	}
	return isGroupRepeater(pattern[j+1])
}

func skipGroupModifier(pattern string, j int) int {
	if j < len(pattern) && pattern[j] == '?' {
		j++
		if j < len(pattern) && (pattern[j] == ':' || pattern[j] == '=' || pattern[j] == '!') {
			j++
		}
	}
	return j
}

type unsafeGroupScan struct {
	depth          int
	hasQuantifier  bool
	hasAlternation bool
}

func (g *unsafeGroupScan) step(c byte) bool {
	if c == '(' {
		g.depth++
	}
	if c == ')' {
		g.depth--
		if g.depth == 0 {
			return true
		}
	}
	if c == '|' && g.depth == 1 {
		g.hasAlternation = true
	}
	if isQuantifierByte(c) {
		g.hasQuantifier = true
	}
	return false
}

func (g *unsafeGroupScan) closedWithHazard() bool {
	return g.depth == 0 && (g.hasQuantifier || g.hasAlternation)
}

func isQuantifierByte(c byte) bool {
	return c == '+' || c == '*' || c == '?' || c == '{'
}

func isGroupRepeater(c byte) bool {
	return c == '+' || c == '*' || c == '{'
}
