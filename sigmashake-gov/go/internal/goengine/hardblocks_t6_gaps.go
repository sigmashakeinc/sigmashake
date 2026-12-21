package goengine

import "strings"

func searchPiece(text string) bool {
	if namesSearchRunner(text) {
		return false
	}
	f := strings.Fields(text)
	wrapped := false
	for i, w := range f {
		w = dequoteShellWord(w)
		switch {
		case isAssignment(w):
			if strings.ContainsAny(f[i], "\"'/\\") {
				return false
			}
		case isWrapper(progBase(w)):
			wrapped = true
		case wrapped && strings.HasPrefix(w, "-"):
			return false
		default:
			return searchProgram(f, i, w)
		}
	}
	return false
}

func searchProgram(f []string, i int, w string) bool {
	if strings.Contains(w, "/") && !strings.HasPrefix(w, "/usr/bin/") && !strings.HasPrefix(w, "/bin/") &&
		!strings.HasPrefix(w, "/usr/local/bin/") && !strings.HasPrefix(w, "/opt/homebrew/bin/") {
		return false
	}
	switch progBase(w) {
	case "rg", "grep", "egrep", "fgrep", "zgrep", "ag", "ack":
		return true
	case "git":
		return i+1 < len(f) && inSet(f[i+1], "log", "show", "diff", "blame", "shortlog")
	}
	return false
}

var searchRunsProgram = []string{"--pre", "--hostname", "pager", "--pag", "external_diff", "--ext-diff", "git_config", "ripgrep_config", "ack_options", "ackrc", "--output", "grep="}

func namesSearchRunner(text string) bool {
	if namesOutputOption(text) {
		return true
	}
	bare := bareOptionText(text)
	for _, t := range searchRunsProgram {
		if strings.Contains(text, t) || strings.Contains(bare, t) {
			return true
		}
	}
	return false
}

func bareOptionText(text string) string {
	return strings.Map(func(r rune) rune {
		if r == '\'' || r == '"' || r == '\\' || r == '/' {
			return -1
		}
		return r
	}, text)
}

func gitWritesOutput(text string) bool {
	if !strings.Contains(text, "git") || !(strings.Contains(bareOptionText(text), "--output") || namesOutputOption(text)) {
		return false
	}
	git, verb := false, false
	for w := range strings.FieldsSeq(text) {
		w = dequoteShellWord(w)
		git = git || progBase(w) == "git"
		verb = verb || inSet(w, "log", "show", "diff", "blame", "shortlog")
	}
	return git && verb
}

func crontabWrites(text string) bool {
	if !containsAtWordStart(text, "crontab ") {
		return false
	}
	for w := range strings.FieldsSeq(text) {
		if w == "-l" {
			return false
		}
	}
	return true
}

func dynamicPiece(text string) bool {
	return strings.ContainsAny(text, "$`*?[{")
}

func plainWritesRules(raw, plain string) bool {
	if plain == "" {
		return false
	}
	exempt := searchExemptRaw(raw)
	if !exempt && shellWritesRulesPlain(plain) {
		return true
	}
	marked := plainKeptPieces(raw, true)
	if len(marked) > 0 && shellWritesRulesPlain(strings.Join(marked, " ; ")) {
		return true
	}
	kept := marked
	if !exempt {
		kept = plainKeptPieces(raw, false)
	}
	return plainPiecesRunTrigger(kept)
}

func plainKeptPieces(raw string, exempt bool) []string {
	var kept []string
	for _, p := range splitPipePieces(raw) {
		piece := raw[p.start:p.end]
		text := plainCommandText(piece)
		if text == "" {
			text = foldPath(piece)
		}
		if exempt && searchPiece(foldPath(piece)) && !strings.Contains(text, ">") {
			if strings.Contains(text, rulesDirSuffix) || namesRulesDirBare(text) {
				kept = append(kept, rulesDirSuffix)
			}
			continue
		}
		kept = append(kept, text)
	}
	return kept
}

func plainPiecesRunTrigger(pieces []string) bool {
	all := strings.Join(pieces, " ; ")
	hasDir := strings.Contains(all, rulesDirSuffix)
	if (!hasDir && !namesRulesDirBare(all)) || !mayRunTrigger(all) {
		return false
	}
	seen := false
	for _, text := range pieces {
		seen = seen || strings.Contains(text, rulesDirSuffix) || namesRulesDirBare(text)
		if pieceRunsTrigger(text, hasDir, seen) {
			return true
		}
	}
	return false
}

func rulesRunTriggers(f string, strictDir bool) bool {
	if !mayRunTrigger(f) {
		return false
	}
	seen, exempt := false, searchExemptLine(f)
	for _, p := range splitPipePieces(f) {
		text := f[p.start:p.end]
		seen = seen || strings.Contains(text, rulesDirSuffix) || namesRulesDirBare(text)
		if exempt && searchPiece(text) {
			continue
		}
		if pieceRunsTrigger(text, strictDir, seen) {
			return true
		}
	}
	return false
}

func mayRunTrigger(f string) bool {
	return strings.Contains(f, "perl") || strings.Contains(f, "ruby") || strings.Contains(f, "crontab") ||
		strings.Contains(f, "--o") || codeDeletes(f)
}

func pieceRunsTrigger(text string, strictDir, seen bool) bool {
	return crontabWrites(text) || (strictDir && codeDeletes(text)) ||
		((containsPerlInPlace(text) || gitWritesOutput(text)) && (seen || dynamicPiece(text)))
}

func heredocSubstitutions(body string) string {
	if !strings.Contains(body, "$(") && strings.IndexByte(body, '`') < 0 {
		return ""
	}
	var b strings.Builder
	for i := 0; i < len(body); i++ {
		switch {
		case body[i] == '$' && i+1 < len(body) && body[i+1] == '(':
			i = dollarParenSubst(&b, body, i)
		case body[i] == '`':
			i = backtickSubst(&b, body, i)
		}
	}
	return b.String()
}

func dollarParenSubst(b *strings.Builder, body string, i int) int {
	depth, j := 1, i+2
	for ; j < len(body) && depth > 0; j++ {
		switch body[j] {
		case '(':
			depth++
		case ')':
			depth--
		}
	}
	end := j
	if depth == 0 {
		end--
	}
	b.WriteString(body[i+2 : end])
	b.WriteByte('\n')
	return j - 1
}

func backtickSubst(b *strings.Builder, body string, i int) int {
	j := strings.IndexByte(body[i+1:], '`')
	end := len(body)
	if j >= 0 {
		end = i + 1 + j
	}
	b.WriteString(body[i+1 : end])
	b.WriteByte('\n')
	return end
}

func (c *swCtx) scanHeredocSubst(body string, depth int) bool {
	text := heredocSubstitutions(body)
	if text == "" {
		return false
	}
	if depth >= swScriptDepth {
		return c.stateLists() && c.lineHit()
	}
	cwd := c.cwd
	hit := c.scan(text, depth+1)
	c.cwd = cwd
	return hit
}

func stdinSink(words []swWord) string {
	wrapped, opt := false, false
	for _, w := range words {
		if w.redir {
			continue
		}
		t := w.text
		switch {
		case skipsForSink(t):
		case isWrapper(t):
			wrapped, opt = true, false
		case wrapped && strings.HasPrefix(t, "-"):
			opt = true
		case inSet(progBase(t), "crontab", "make", "gmake", "bmake"):
			return progBase(t)
		case wrapped && opt:
			opt = false
		default:
			return ""
		}
	}
	return ""
}

func skipsForSink(t string) bool {
	return isAssignment(t) || isKeyword(t)
}

func hereStringSink(words []swWord) bool {
	return stdinSink(words) != ""
}
