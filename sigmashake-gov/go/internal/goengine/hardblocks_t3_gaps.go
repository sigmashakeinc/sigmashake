package goengine

import "strings"

func (c *swCtx) scanSkipped(cmd swCmd) bool {
	s := cmd.skipped
	if s == "" || !strings.ContainsAny(s, "( ;\t\n") {
		return false
	}
	return (c.bare && codeDeletesDataHome(s)) || (c.textHit(s) && codeWrites(s))
}

const pathWordLimit = 512

func pathEscapesAsBlanks(s string) string {
	if strings.IndexByte(s, '\\') < 0 {
		return ""
	}
	var sc pathEscapeScan
	b := []byte(s)
	changed := false
	for i := 1; i+1 < len(b); i++ {
		if isBlankEscape(b, i) && b[i-1] != '\\' && sc.followsPath(b, i) {
			b[i], b[i+1] = ' ', ' '
			changed = true
			i++
		}
	}
	if !changed {
		return ""
	}
	return string(b)
}

type pathEscapeScan struct{ anchors []string }

func (sc *pathEscapeScan) followsPath(b []byte, i int) bool {
	w := wordBefore(b, i)
	switch {
	case w == "":
		return false
	case len(w) >= pathWordLimit:
		return true
	case !strings.ContainsAny(w[:1], "/~$") && !strings.Contains(w, ".sigmashake") &&
		!strings.ContainsAny(w, "*?[") && !strings.Contains(w, ".."):
		return false
	}
	if sc.anchors == nil {
		sc.anchors = foldedDataHomeAnchors()
	}
	return wordNearDataHome(w, sc.anchors)
}

func wordBefore(b []byte, i int) string {
	start := i
	for start > 0 && i-start < pathWordLimit && !strings.ContainsRune(" \t\r\n'\"`\\;|&()<>=", rune(b[start-1])) {
		start--
	}
	return string(b[start:i])
}

func wordNearDataHome(w string, anchors []string) bool {
	if strings.Contains(w, ".sigmashake") || strings.ContainsAny(w, "$*?[") || strings.Contains(w, "..") {
		return true
	}
	f := strings.TrimRight(foldPath(w), "/")
	if strings.HasPrefix(f, "~") {
		f = primaryHome() + f[1:]
	}
	if f == "" {
		return w[0] == '/'
	}
	for _, a := range anchors {
		a = strings.TrimRight(a, "/")
		if f == a || strings.HasPrefix(a, f+"/") || strings.HasPrefix(f, a+"/") {
			return true
		}
	}
	return false
}

func shellSearchesDataHomeBlanks(cmd string, posix bool, payloadCwd string, b *scanBudget) bool {
	e := pathEscapesAsBlanks(cmd)
	if e == "" {
		return false
	}
	own := &scanBudget{}
	hit := shellSearchesDataHomeForms(e, posix, payloadCwd, own)
	if hit && own.hit {
		b.hit = true
	}
	return hit
}

func sortTempValues(args []string) []string {
	var out []string
	for i := 0; i < len(args); i++ {
		a := searchQuoteStripper.Replace(args[i])
		if a == "--" {
			break
		}
		val, found, needNext := sortTempOption(a)
		if !found {
			continue
		}
		if needNext {
			if i+1 >= len(args) {
				break
			}
			val = searchQuoteStripper.Replace(args[i+1])
		}
		out = append(out, val)
	}
	return out
}

func sortTempOption(a string) (val string, found, needNext bool) {
	switch {
	case len(a) < 2 || a[0] != '-':
		return "", false, false
	case a[1] == '-':
		name, v, has := strings.Cut(a[2:], "=")
		if name == "" || !strings.HasPrefix("temporary-directory", name) {
			return "", false, false
		}
		return v, true, !has
	}
	j := strings.IndexAny(a, "tT")
	if j < 0 {
		return "", false, false
	}
	return a[j+1:], true, j+1 == len(a)
}

func sortTempNamesTarget(args []string, cwdIn bool) bool {
	for _, v := range sortTempValues(args) {
		v = strings.TrimPrefix(v, "=")
		if namesRulesPiece(v) || dataHomeNameIndex(v) >= 0 || sortTempGlobHit(v) {
			return true
		}
		if cwdIn && !strings.HasPrefix(v, "/") && !strings.HasPrefix(v, "~") {
			return true
		}
	}
	return false
}

func sortWritesRules(args []string, cwdIn bool) bool {
	return searchArgsWrite(args) || sortTempNamesTarget(args, cwdIn)
}

func isSortProgram(h string) bool { return h == "sort" || h == "gsort" }

func (c *swCtx) sortTempHit(h string, rest []swWord) bool {
	if !isSortProgram(h) {
		return false
	}
	words := make([]string, len(rest))
	for i, w := range rest {
		words[i] = w.text
	}
	for _, v := range sortTempValues(words) {
		if c.target(v) || c.target(strings.TrimPrefix(v, "=")) {
			return true
		}
	}
	return sortTempNamesTarget(words, c.cwdInRules())
}

func (c *swCtx) cwdInRules() bool {
	rel, ok := c.stateRel(c.cwd)
	return ok && (rel == "rules" || strings.HasPrefix(rel, "rules/"))
}

func (c *swCtx) mayReadScript(words []swWord) bool {
	args := words
	for _, w := range words {
		if w.redir {
			args = nonRedirWords(words)
			break
		}
	}
	idx := swCommandIndex(args)
	if idx >= len(args) {
		return false
	}
	h := progBase(args[idx].text)
	if sink := stdinSink(args); sink != "" {
		h = sink
	}
	return c.readsShellStdin(h) || isInterpreter(h)
}

func nonRedirWords(words []swWord) []swWord {
	out := make([]swWord, 0, len(words))
	for _, w := range words {
		if !w.redir {
			out = append(out, w)
		}
	}
	return out
}

func writeJoinedText(b *strings.Builder, ws []swWord) {
	for i, w := range ws {
		if i > 0 {
			b.WriteByte(' ')
		}
		b.WriteString(w.text)
	}
}
