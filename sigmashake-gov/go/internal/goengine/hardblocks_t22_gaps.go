package goengine

import "strings"

func dynamicWord(text string) bool {
	return strings.ContainsAny(text, "$`")
}

func gluedBreak(before string) bool {
	return before != "" && strings.Trim(before, ")") == ""
}

func dynHeadWords(c listCommand, hi int, carry *bool) []shWord {
	if strings.ContainsAny(c.before, ";\n&|") {
		*carry = false
	}
	var out []shWord
	if *carry && gluedBreak(c.before) {
		out = c.words
	}
	if hi >= 0 && dynamicWord(c.words[hi].text) {
		out = append(out[:len(out):len(out)], c.words[hi+1:]...)
		if c.after == "(" {
			*carry = true
		}
	}
	return out
}

func (sc *lineSafeVarsWScan) dynHead(c listCommand, hi int) {
	words := dynHeadWords(c, hi, &sc.carry)
	if len(words) == 0 {
		return
	}
	if sc.dyn == nil {
		sc.dyn = map[string]bool{}
	}
	taintNameWords(words, sc.dyn)
}

func dataHomeOrAbove(v string) bool {
	f := foldPath(v)
	if tokenIsInDataHome(f) {
		return true
	}
	f = strings.TrimRight(expandHomeToken(stripProcRootPrefix(cwdPosixAbs(f))), "/")
	for _, anchor := range dataHomeAnchors() {
		if strings.HasPrefix(strings.TrimRight(foldPath(anchor), "/")+"/", f+"/") {
			return true
		}
	}
	return false
}

func (c *swCtx) cappedHit(rest []swWord) bool {
	if c.stateLists() {
		return true
	}
	t := strings.ToLower(joinText(rest))
	switch {
	case c.hookCfg:
		return containsHookNeedle(t)
	case c.exact:
		for _, n := range c.needles {
			if strings.Contains(t, n) {
				return true
			}
		}
		return false
	}
	return c.textNamesDataHome(t)
}

func (sc *lineTaintScan) dynHead(c listCommand, hi int) {
	taintNameWords(dynHeadWords(c, hi, &sc.carry), sc.t.names)
}
