package goengine

import "strings"

func sedScriptSpans(s string) [][2]int {
	var spans [][2]int
	for i := 0; i+3 < len(s); i++ {
		if s[i] != 's' || s[i+1] != 'e' || s[i+2] != 'd' || (s[i+3] != ' ' && s[i+3] != '\t') || !sedProgramStart(s, i) {
			continue
		}
		spans = sedScriptSpansArgs(spans, s, i+3)
	}
	return spans
}

func sedProgramStart(s string, i int) bool {
	j := i - 1
	for j >= 0 && (s[j] == ' ' || s[j] == '\t') {
		j--
	}
	return j < 0 || strings.IndexByte(";&|(\n", s[j]) >= 0
}

type sedArg struct {
	start, end int
	flags      wordFlags
}

func sedScriptSpansArgs(spans [][2]int, s string, j int) [][2]int {
	args, words := sedCommandArgs(s, j)
	for _, k := range sedScriptWordIndexes(words) {
		if a := args[k]; sedScriptWord(s[a.start:a.end], a.flags) {
			spans = append(spans, [2]int{a.start, a.end})
		}
	}
	return spans
}

func sedCommandArgs(s string, j int) ([]sedArg, []swWord) {
	var args []sedArg
	var words []swWord
	redirect := false
	for j < len(s) {
		c := s[j]
		switch {
		case c == ' ' || c == '\t' || c == '\r':
			j++
		case c == '<' || c == '>':
			redirect = true
			j++
		case isShellBreak(c):
			return args, words
		default:
			end, f := shellWordEnd(s, j, true)
			if end <= j {
				return args, words
			}
			if !redirect {
				args = append(args, sedArg{start: j, end: end, flags: f})
				words = append(words, swWord{text: dequoteShellWord(s[j:end]), raw: s[j:end]})
			}
			redirect = false
			j = end
		}
	}
	return args, words
}

func sedScriptWord(raw string, f wordFlags) bool {
	if f.dollar || f.subst || f.glob || f.split || f.bslash || !wholeQuoted(raw) {
		return false
	}
	return sedSubstShape(dequoteShellWord(raw))
}

func sedScriptSpansIf(s string, withRel bool) [][2]int {
	if !withRel {
		return nil
	}
	return sedScriptSpans(s)
}

func relInSedScript(t shellTok, spans [][2]int, i int) bool {
	return t.kind == tokRel && inSedScript(spans, i)
}

func inSedScript(spans [][2]int, i int) bool {
	for _, sp := range spans {
		if i >= sp[0] && i < sp[1] {
			return true
		}
	}
	return false
}
