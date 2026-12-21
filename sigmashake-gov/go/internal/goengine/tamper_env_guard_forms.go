package goengine

import "strings"

type armState uint8

const (
	armAll armState = 1 << iota
	armUnset
)

const guardFlagName = "SSG_GUARD_ENABLED"

const unsetKeyword = "unset"

const indexWindow = 256

func anyIndexAssignment(s string) bool {
	if !strings.Contains(s, "]=") && !strings.Contains(s, "]+=") {
		return false
	}
	for _, name := range tamperEnvPatterns {
		if containsIndexAssignment(s, name) {
			return true
		}
	}
	return false
}

func containsIndexAssignment(s, name string) bool {
	n := len(name)
	for i := 0; i+n < len(s); i++ {
		if s[i+n] == '[' && strings.EqualFold(s[i:i+n], name) && (i == 0 || !isIdentChar(s[i-1])) &&
			indexAssignAt(s, i+n+1) {
			return true
		}
	}
	return false
}

func indexAssignAt(s string, start int) bool {
	end := min(len(s), start+indexWindow)
	j := strings.IndexByte(s[start:end], ']')
	if j < 0 {
		return end < len(s)
	}
	k := start + j + 1
	return k < len(s) && (s[k] == '=' || (s[k] == '+' && k+1 < len(s) && s[k+1] == '='))
}

func skipsCommandWord(t string) bool {
	return t == "" || isKeyword(t) || isAssignment(t)
}

func cmdSkipLen(texts []string, i int) int {
	t := strings.TrimLeft(texts[i], "({")
	n := fixedSkipLen(t)
	if n == 0 {
		n = prefixSkipLen(texts, i, t)
	}
	if n == 0 {
		n = redirectLen(t)
	}
	for k := 1; k < n; k++ {
		if i+k >= len(texts) || texts[i+k] == ";" {
			return k
		}
	}
	return n
}

func fixedSkipLen(t string) int {
	switch {
	case skipsCommandWord(t), t == "builtin":
		return 1
	case t == "function":
		return 2
	}
	return 0
}

func prefixSkipLen(texts []string, i int, t string) int {
	switch t {
	case "coproc":
		if i+2 < len(texts) && strings.HasPrefix(texts[i+2], "{") {
			return 2
		}
		return 1
	case "time":
		return 1 + optionRun(texts, i+1, "p")
	case "command":
		return 1 + optionRun(texts, i+1, "pvV")
	}
	return 0
}

func optionRun(texts []string, j int, letters string) int {
	n := 0
	for j+n < len(texts) {
		w := texts[j+n]
		if len(w) < 2 || w[0] != '-' || strings.Trim(w[1:], letters) != "" {
			break
		}
		n++
	}
	return n
}

var redirectOps = [...]string{"<<<", "<<", "<&", "<>", "<", ">>", ">&", ">|", "&>>", "&>", ">"}

func redirectLen(t string) int {
	if t == redirMark {
		return 1
	}
	s := strings.TrimLeft(t, "0123456789")
	for _, op := range redirectOps {
		if strings.HasPrefix(s, op) {
			if s == op {
				return 2
			}
			return 1
		}
	}
	return 0
}

const redirMark = "\x00redir"

func textsOf(words []swWord) []string {
	out := make([]string, len(words))
	for i, w := range words {
		out[i] = w.text
		if w.redir {
			out[i] = redirMark
		}
	}
	return out
}

func programIndex(texts []string) int {
	i := 0
	for i < len(texts) {
		n := cmdSkipLen(texts, i)
		if n == 0 {
			return i
		}
		i += n
	}
	return len(texts)
}

func atCmdKeyword(words []swWord, i int, prog *int) bool {
	if !inSet(strings.ToLower(words[i].text), tamperEnvCmdKeywords...) {
		return false
	}
	if *prog < 0 {
		*prog = programIndex(textsOf(words))
	}
	return i <= *prog
}

func (s *envScan) noteValue(t string) {
	if eq := strings.IndexByte(t, '='); eq >= 0 && !s.valueHit {
		s.valueHit = textRunsGuardedSsg(t[eq+1:])
	}
}

func isDataProgram(prog string) bool {
	switch prog {
	case "echo", "printf", "grep", "egrep", "fgrep", "rg", "ag", "cat", "head", "tail",
		"wc", "diff", "cmp", "ls", "stat", "file", "jq", "tr", "cut", "uniq":
		return true
	}
	return false
}

func afterProgramResult(prog string, rest []swWord) int {
	if isDataProgram(prog) {
		return scanMiss
	}
	return laterSsgResult(rest)
}

func laterSsgResult(words []swWord) int {
	var s laterScan
	for k := range words {
		if s.hit(words, k) {
			return scanHit
		}
	}
	return scanMiss
}

type laterScan struct{ plain, unres bool }

func (s *laterScan) hit(words []swWord, k int) bool {
	w := words[k]
	firstSsg := !s.plain && progBase(strings.ToLower(w.text)) == "ssg"
	firstUnres := !s.unres && strings.ContainsAny(w.raw, "$`")
	s.plain, s.unres = s.plain || firstSsg, s.unres || firstUnres
	switch {
	case firstSsg && namesGuardedSubcmd(words[k+1:]):
		return true
	case firstUnres && guardPairHit(words[k+1:]):
		return true
	}
	return strings.ContainsAny(w.text, " \t\n;&|()`") && textRunsGuardedSsg(w.text)
}

func guardPairHit(words []swWord) bool {
	var g guardState
	for _, w := range words {
		if (g.terminal && w.text == "accept") || (g.disk && isDiskVerb(w.text)) {
			return true
		}
		g.note(w.text, false)
	}
	return false
}

func textRunsGuardedSsg(text string) bool {
	fields := splitWords(spentTextSplitter.Replace(strings.ReplaceAll(removeQuotesAndBackslashes(text), "=", " ")))
	for k, f := range fields {
		if progBase(strings.ToLower(f.text)) == "ssg" {
			return namesGuardedSubcmd(fields[k+1:])
		}
	}
	return false
}
