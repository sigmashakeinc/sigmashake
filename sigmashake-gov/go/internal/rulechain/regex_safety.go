package rulechain

import (
	"errors"
	"regexp/syntax"
	"strconv"
	"strings"

	"github.com/sigmashakeinc/ssg-go/internal/nfaregex"
)

func CatastrophicRegex(pattern string) bool {
	re, err := syntax.Parse(pattern, syntax.Perl)
	if err != nil {
		if _, cerr := nfaregex.Compile(pattern); cerr != nil {
			return true
		}
		return hasSourceLevelQuantifiedAlternation(pattern)
	}
	if hasQuantifiedAlternation(re) {
		return true
	}
	return hasSourceLevelQuantifiedAlternation(pattern)
}

func engineDialectError(pattern string) string {
	if _, err := nfaregex.Compile(pattern); err != nil && !errors.Is(err, nfaregex.ErrPatternTooComplex) {
		return err.Error()
	}
	return ""
}

func doubledQuantifierAt(pattern string) int {
	afterRepeat := false
	for i := 0; i < len(pattern); {
		var doubled bool
		i, afterRepeat, doubled = quantifierStep(pattern, i, afterRepeat)
		if doubled {
			return i
		}
	}
	return -1
}

func quantifierStep(pattern string, i int, afterRepeat bool) (next int, repeat, doubled bool) {
	switch pattern[i] {
	case '\\':
		return i + 2, false, false
	case '[':
		return skipCharClass(pattern, i), false, false
	case '{':
		next, repeat = braceRepeat(pattern, i)
		return next, repeat, false
	case '*', '+':
		if afterRepeat {
			return i, false, true
		}
		return i + 1, true, false
	case '?':
		return i + 1, !afterRepeat, false
	}
	return i + 1, false, false
}

func braceRepeat(pattern string, i int) (next int, repeat bool) {
	end := strings.IndexByte(pattern[i:], '}')
	if end > 0 {
		if valid, _ := parseRepeatBound(pattern[i+1 : i+end]); valid {
			return i + end + 1, true
		}
	}
	return i + 1, false
}

func hasQuantifiedAlternation(re *syntax.Regexp) bool {
	if re == nil {
		return false
	}
	switch re.Op {
	case syntax.OpStar, syntax.OpPlus, syntax.OpRepeat:
		if len(re.Sub) > 0 && containsAlternation(unwrapCapture(re.Sub[0])) {
			return true
		}
	}
	for _, sub := range re.Sub {
		if hasQuantifiedAlternation(sub) {
			return true
		}
	}
	return false
}

func unwrapCapture(re *syntax.Regexp) *syntax.Regexp {
	for re != nil && re.Op == syntax.OpCapture && len(re.Sub) == 1 {
		re = re.Sub[0]
	}
	return re
}

func containsAlternation(re *syntax.Regexp) bool {
	if re == nil {
		return false
	}
	if re.Op == syntax.OpAlternate {
		return true
	}
	for _, sub := range re.Sub {
		if containsAlternation(unwrapCapture(sub)) {
			return true
		}
	}
	return false
}

type groupScanFrame struct {
	hasAlternation bool
}

func hasSourceLevelQuantifiedAlternation(pattern string) bool {
	var stack []*groupScanFrame
	i := 0
	for i < len(pattern) {
		switch pattern[i] {
		case '\\':
			i += 2
		case '[':
			i = skipCharClass(pattern, i)
		case '(':
			stack = append(stack, &groupScanFrame{})
			i++
		case '|':
			markOpenGroupsAlternation(stack)
			i++
		case ')':
			var quantified bool
			stack, i, quantified = closeScanGroup(pattern, stack, i)
			if quantified {
				return true
			}
		default:
			i++
		}
	}
	return false
}

func markOpenGroupsAlternation(stack []*groupScanFrame) {
	for _, frame := range stack {
		frame.hasAlternation = true
	}
}

func closeScanGroup(pattern string, stack []*groupScanFrame, i int) ([]*groupScanFrame, int, bool) {
	if len(stack) == 0 {
		return stack, i + 1, false
	}
	top := stack[len(stack)-1]
	stack = stack[:len(stack)-1]
	next := i + 1
	return stack, next, top.hasAlternation && quantifierAfter(pattern, next)
}

func skipCharClass(pattern string, start int) int {
	i := start + 1
	if i < len(pattern) && pattern[i] == '^' {
		i++
	}
	if i < len(pattern) && pattern[i] == ']' {
		i++
	}
	for i < len(pattern) {
		switch pattern[i] {
		case '\\':
			i += 2
		case ']':
			return i + 1
		default:
			i++
		}
	}
	return i
}

func quantifierAfter(pattern string, pos int) bool {
	if pos >= len(pattern) {
		return false
	}
	switch pattern[pos] {
	case '*', '+':
		return true
	case '{':
		end := strings.IndexByte(pattern[pos:], '}')
		if end < 0 {
			return false
		}
		body := pattern[pos+1 : pos+end]
		_, allowsMoreThanOne := parseRepeatBound(body)
		return allowsMoreThanOne
	default:
		return false
	}
}

func parseRepeatBound(body string) (valid, allowsMoreThanOne bool) {
	comma := strings.IndexByte(body, ',')
	if comma < 0 {
		if !isDigits(body) {
			return false, false
		}
		n, err := strconv.Atoi(body)
		if err != nil {
			return false, false
		}
		return true, n > 1
	}
	lo, hi := body[:comma], body[comma+1:]
	if !isDigits(lo) {
		return false, false
	}
	if hi == "" {
		return true, true
	}
	if !isDigits(hi) {
		return false, false
	}
	hiN, err := strconv.Atoi(hi)
	if err != nil {
		return false, false
	}
	return true, hiN > 1
}

func isDigits(s string) bool {
	if s == "" {
		return false
	}
	for _, c := range s {
		if c < '0' || c > '9' {
			return false
		}
	}
	return true
}
