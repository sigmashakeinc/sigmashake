package goengine

import (
	"strconv"
	"strings"
)

type MatchResult int

const (
	MatchFalse MatchResult = 0
	MatchTrue  MatchResult = 1
)

func MatchCondition(op uint8, haystack, needle string, negate bool, cache RegexCache) (MatchResult, uint64) {
	fsCount := uint64(0)
	raw, fs := matchRaw(op, haystack, needle, cache)
	if fs {
		fsCount = 1
	}
	if negate {
		if raw == MatchTrue {
			return MatchFalse, fsCount
		}
		return MatchTrue, fsCount
	}
	return raw, fsCount
}

func matchRaw(op uint8, haystack, needle string, cache RegexCache) (MatchResult, bool) {
	switch op {
	case OpContains, OpEquals, OpStartsWith, OpEndsWith, OpWord, OpLineContains:
		return boolResult(matchRawText(op, haystack, needle)), false
	case OpGlob:
		ok, safe := globMatch(needle, haystack)
		return boolResult(ok), !safe
	case OpRegex:
		r := cache.GetOrCompile(needle)
		fs := r.IsFailSecure()
		return boolResult(r.Matches(haystack)), fs
	case OpLineRegex:
		return matchRawLineRegex(haystack, needle, cache)
	case OpLengthGt, OpLengthLt, OpTokensGt, OpTokensLt:
		return matchRawSize(op, haystack, needle), false
	case OpThreatMatch:
		return boolResult(threatMatch(haystack, needle)), false
	case OpThreatMatchAsk:
		return boolResult(threatMatchAsk(haystack, needle)), false
	default:
		return matchOwned(op, haystack, needle)
	}
}

func matchRawText(op uint8, haystack, needle string) bool {
	switch op {
	case OpContains:
		return strings.Contains(haystack, needle)
	case OpEquals:
		return haystack == needle
	case OpStartsWith:
		return strings.HasPrefix(haystack, needle)
	case OpEndsWith:
		return strings.HasSuffix(haystack, needle)
	case OpWord:
		return wordMatch(haystack, needle)
	case OpLineContains:
		return lineContains(haystack, needle)
	}
	return false
}

func matchRawLineRegex(haystack, needle string, cache RegexCache) (MatchResult, bool) {
	r := cache.GetOrCompile(needle)
	fs := r.IsFailSecure()
	if fs {
		return MatchTrue, true
	}
	if pm, ok := r.(interface{ MayMatch(string) bool }); ok && !pm.MayMatch(haystack) {
		return MatchFalse, false
	}
	return boolResult(lineRegex(haystack, r)), false
}

func matchRawSize(op uint8, haystack, needle string) MatchResult {
	switch op {
	case OpLengthGt:
		return sizeCompare(haystack, needle, true, false)
	case OpLengthLt:
		return sizeCompare(haystack, needle, false, false)
	case OpTokensGt:
		return sizeCompare(haystack, needle, true, true)
	}
	return sizeCompare(haystack, needle, false, true)
}

func sizeCompare(haystack, needle string, gt, tokens bool) MatchResult {
	n, err := strconv.Atoi(strings.TrimSpace(needle))
	if err != nil {
		return MatchFalse
	}
	size := len(haystack)
	if tokens {
		size = size / 4
	}
	if gt {
		return boolResult(size > n)
	}
	return boolResult(size < n)
}

func boolResult(b bool) MatchResult {
	if b {
		return MatchTrue
	}
	return MatchFalse
}

func isWordChar(c byte) bool {
	return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') ||
		(c >= '0' && c <= '9') || c == '_'
}

func wordMatch(haystack, needle string) bool {
	if len(needle) == 0 || len(needle) > len(haystack) {
		return false
	}

	start := 0
	for start <= len(haystack)-len(needle) {
		idx := strings.Index(haystack[start:], needle)
		if idx < 0 {
			return false
		}
		absIdx := start + idx
		beforeOK := absIdx == 0 || !isWordChar(haystack[absIdx-1])
		afterIdx := absIdx + len(needle)
		afterOK := afterIdx >= len(haystack) || !isWordChar(haystack[afterIdx])
		if beforeOK && afterOK {
			return true
		}
		start = absIdx + 1
	}
	return false
}

func globMatch(pattern, text string) (bool, bool) {
	g := globState{starPx: -1, dstarPx: -1}

	for g.tx < len(text) {
		if !g.step(pattern, text) {
			return false, true
		}
	}

	px := g.px
	for px < len(pattern) && pattern[px] == '*' {
		px++
	}
	return px == len(pattern), true
}

type globState struct {
	px, tx           int
	starPx, starTx   int
	dstarPx, dstarTx int
}

func (g *globState) step(pattern, text string) bool {
	if g.px >= len(pattern) {
		return g.backtrack(pattern, text)
	}
	switch pc := pattern[g.px]; {
	case pc == '[':
		matched, newPx := matchCharClass(pattern, g.px, text[g.tx])
		if matched {
			g.px = newPx
			g.tx++
			return true
		}
		return g.backtrack(pattern, text)

	case pc == '?':
		if text[g.tx] != '/' {
			g.px++
			g.tx++
			return true
		}
		return g.backtrack(pattern, text)

	case pc == '*':
		g.starStep(pattern)
		return true

	case pc == text[g.tx]:
		g.px++
		g.tx++
		return true
	}
	return g.backtrack(pattern, text)
}

func (g *globState) starStep(pattern string) {
	if g.px+1 < len(pattern) && pattern[g.px+1] == '*' {
		g.dstarPx = g.px
		g.dstarTx = g.tx
		g.px += 2
		if g.px < len(pattern) && pattern[g.px] == '/' {
			g.px++
		}
		g.starPx = -1
		return
	}
	g.starPx = g.px
	g.starTx = g.tx
	g.px++
}

func (g *globState) backtrack(pattern, text string) bool {
	return globBacktrack(&g.px, &g.tx, &g.starPx, &g.starTx, &g.dstarPx, &g.dstarTx, text, pattern)
}

func globBacktrack(px, tx *int, starPx, starTx *int, dstarPx, dstarTx *int, text, pattern string) bool {
	if *starPx >= 0 {
		*starTx++
		if *starTx <= len(text) && text[*starTx-1] != '/' {
			*px = *starPx + 1
			*tx = *starTx
			return true
		}
		*starPx = -1
	}
	if *dstarPx >= 0 {
		*dstarTx++
		if *dstarTx <= len(text) {
			*px = *dstarPx + 2
			if *px < len(pattern) && pattern[*px] == '/' {
				(*px)++
			}
			*tx = *dstarTx
			*starPx = -1
			return true
		}
	}
	return false
}

func matchCharClass(pattern string, px int, ch byte) (bool, int) {
	i := px + 1
	if i >= len(pattern) {
		return false, px
	}

	negate := pattern[i] == '!' || pattern[i] == '^'
	if negate {
		i++
	}

	matched, i := charClassScan(pattern, i, ch)

	if i < len(pattern) && pattern[i] == ']' {
		newPx := i + 1
		if negate {
			return !matched, newPx
		}
		return matched, newPx
	}
	return false, px
}

func charClassScan(pattern string, i int, ch byte) (bool, int) {
	matched := false
	first := true
	for i < len(pattern) && (pattern[i] != ']' || first) {
		first = false
		hit, next := charClassItem(pattern, i, ch)
		if hit {
			matched = true
		}
		i = next
	}
	return matched, i
}

func charClassItem(pattern string, i int, ch byte) (bool, int) {
	if i+2 < len(pattern) && pattern[i+1] == '-' && pattern[i+2] != ']' {
		return ch >= pattern[i] && ch <= pattern[i+2], i + 3
	}
	return ch == pattern[i], i + 1
}

func hasDoubleSlash(s string) bool {
	for i := 0; i < len(s)-1; i++ {
		if s[i] == '/' && s[i+1] == '/' {
			return true
		}
	}
	return false
}

func stripLineComment(line string) string {
	if idx := strings.Index(line, "//"); idx >= 0 {
		return line[:idx]
	}
	return line
}

func lineContains(haystack, needle string) bool {
	if len(needle) == 0 {
		return false
	}
	if !hasDoubleSlash(haystack) {
		return strings.Contains(haystack, needle)
	}
	start := 0
	for start <= len(haystack) {
		lineEnd := strings.IndexByte(haystack[start:], '\n')
		var line string
		if lineEnd < 0 {
			line = haystack[start:]
			start = len(haystack) + 1
		} else {
			line = haystack[start : start+lineEnd]
			start += lineEnd + 1
		}
		stripped := stripLineComment(line)
		if strings.Contains(stripped, needle) {
			return true
		}
	}
	return false
}

func lineRegex(haystack string, r Regex) bool {
	start := 0
	for start <= len(haystack) {
		lineEnd := strings.IndexByte(haystack[start:], '\n')
		var line string
		if lineEnd < 0 {
			line = haystack[start:]
			start = len(haystack) + 1
		} else {
			line = haystack[start : start+lineEnd]
			start += lineEnd + 1
		}
		stripped := stripLineComment(line)
		if r.Matches(stripped) {
			return true
		}
	}
	return false
}
