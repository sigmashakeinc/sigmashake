package goengine

import "strings"

func sedReadsExecDataHome(cmd string) bool {
	low := strings.ToLower(cmd)
	if !strings.Contains(low, "sed") || !mayNameStateWrite(low) {
		return false
	}
	c := newSwCtx(nil)
	c.sedExec = true
	return c.shellHit(low)
}

func (c *swCtx) sedReadsExecVerb(h string, rest []swWord) bool {
	return inSet(h, "sed", "gsed") && c.sedReadsExec(rest)
}

func (c *swCtx) sedReadsExec(rest []swWord) bool {
	for _, f := range sedRead(rest).files {
		if c.textNamesDataHome(f) {
			return true
		}
	}
	for _, script := range sedScriptTexts(rest) {
		if c.sedScriptReadsExec(script) {
			return true
		}
	}
	return false
}

func (c *swCtx) textNamesDataHome(t string) bool {
	for _, form := range [2]string{strings.ReplaceAll(t, `\`, ""), strings.ReplaceAll(t, `\`, "/")} {
		for _, w := range strings.FieldsFunc(form, sedTextBreak) {
			if c.sigmashakeSegment(w) {
				return true
			}
		}
	}
	return false
}

func sedTextBreak(r rune) bool {
	return strings.ContainsRune(" \t\r\n;{}\"'()`=,|&<>", r)
}

func (c *swCtx) sedScriptReadsExec(script string) bool {
	if !c.textNamesDataHome(script) {
		return false
	}
	for i := 0; i < len(script); i++ {
		hit, last := c.sedCommandAt(script, i)
		if hit {
			return true
		}
		i = last
	}
	return false
}

func (c *swCtx) sedCommandAt(script string, i int) (bool, int) {
	return c.sedCommandIn(script, i, false)
}

func (c *swCtx) sedCommandIn(script string, i int, forced bool) (bool, int) {
	if !forced && !sedCmdPos(script, i) {
		return false, i
	}
	switch script[i] {
	case 'r', 'R', 'e':
		end := sedLineEnd(script, i+1)
		text := strings.TrimSpace(script[i+1 : end])
		if script[i] == 'e' && text == "" {
			return true, end
		}
		return c.textNamesDataHome(text), end
	case 's':
		return c.sedSubstHit(script, i)
	case 'w', 'W':
		return false, sedLineEnd(script, i+1)
	case ':', 'b', 't', 'T':
		return c.sedAfterLabel(script, i)
	case '/', '\\':
		return false, sedAddressEnd(script, i)
	}
	return false, i
}

func sedAddressEnd(script string, i int) int {
	d := script[i]
	from := i + 1
	if d == '\\' {
		if i+1 >= len(script) {
			return i
		}
		d = script[i+1]
		from = i + 2
	}
	if end := sedDelimEnd(script, from, d); end >= 0 {
		return end
	}
	return i
}

func (c *swCtx) sedAfterLabel(script string, i int) (bool, int) {
	end := i + 1
	for end < len(script) && strings.IndexByte(" \t;}\n", script[end]) < 0 {
		end++
	}
	next := end
	for next < len(script) && strings.IndexByte(" \t;", script[next]) >= 0 {
		next++
	}
	if next >= len(script) {
		return false, len(script) - 1
	}
	return c.sedCommandIn(script, next, true)
}

func sedCmdPos(script string, i int) bool {
	j := i - 1
	for j >= 0 && (script[j] == ' ' || script[j] == '\t') {
		j--
	}
	if j > 0 && strings.IndexByte("IMim", script[j]) >= 0 && script[j-1] == '/' {
		return true
	}
	return j < 0 || strings.IndexByte(";{}\n!$/,", script[j]) >= 0 || (script[j] >= '0' && script[j] <= '9')
}

func sedLineEnd(script string, from int) int {
	if j := strings.IndexByte(script[from:], '\n'); j >= 0 {
		return from + j
	}
	return len(script)
}

func (c *swCtx) sedSubstHit(script string, i int) (bool, int) {
	if i+2 >= len(script) || strings.IndexByte(" \t\n\\", script[i+1]) >= 0 {
		return false, i
	}
	d := script[i+1]
	r := sedDelimEnd(script, i+2, d)
	if r < 0 {
		return false, i
	}
	e := sedDelimEnd(script, r+1, d)
	if e < 0 {
		return false, i
	}
	flags := sedSubstFlags(script[e+1:])
	last := e + len(flags)
	if strings.HasPrefix(script[last+1:], "w") {
		last = sedLineEnd(script, last+1)
	}
	if !strings.Contains(flags, "e") {
		return false, last
	}
	repl := script[r+1 : e]
	return sedStaticText(repl) == "" || c.textNamesDataHome(repl), last
}

func sedDelimEnd(script string, from int, d byte) int {
	for j := from; j < len(script); j++ {
		switch script[j] {
		case '\\':
			j++
		case d:
			return j
		}
	}
	return -1
}

func sedSubstFlags(rest string) string {
	end := strings.IndexAny(rest, ";} \t\n#w")
	if end < 0 {
		return rest
	}
	return rest[:end]
}

func sedStaticText(repl string) string {
	var b strings.Builder
	for i := 0; i < len(repl); i++ {
		switch {
		case repl[i] == '\\' && i+1 < len(repl) && repl[i+1] >= '0' && repl[i+1] <= '9':
			i++
		case repl[i] == '&':
		default:
			b.WriteByte(repl[i])
		}
	}
	return strings.TrimSpace(b.String())
}
