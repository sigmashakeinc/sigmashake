package goengine

import "strings"

var dotNetWriteMethods = []string{
	"::write", "::append", "::copy", "::move", "::delete", "::create", "::replace", "::openwrite", "::setattributes",
}

func dotNetWriteMethod(s string) bool {
	for _, m := range dotNetWriteMethods {
		if strings.Contains(s, m) {
			return true
		}
	}
	return false
}

func dotNetRulesWrite(f string) bool {
	if !strings.Contains(f, "io.file]::") || !dotNetWriteMethod(f) {
		return false
	}
	seen := false
	for _, p := range splitPipePieces(f) {
		text := f[p.start:p.end]
		here := dotNetNamesRules(text)
		if (here || (seen && strings.IndexByte(text, '$') >= 0)) && strings.Contains(text, "io.file]::") && dotNetWriteMethod(text) {
			return true
		}
		seen = seen || here
	}
	return false
}

func dotNetNamesRules(text string) bool {
	if namesRulesPiece(text) {
		return true
	}
	for from := 0; from < len(text); {
		i := strings.Index(text[from:], rulesDirName)
		if i < 0 {
			return false
		}
		end := from + i + len(rulesDirName)
		if end == len(text) || !isSegmentByte(text[end]) {
			return true
		}
		from += i + 1
	}
	return false
}

func isBusyboxProg(prog string) bool { return prog == "busybox" || prog == "toybox" }

func busyboxApplet(words []string, k int) (int, bool) {
	if !isBusyboxProg(progBase(words[k])) || (k > 0 && isBusyboxProg(progBase(words[k-1]))) {
		return 0, false
	}
	a := k + 1
	for a < len(words) && isBusyboxProg(progBase(words[a])) {
		a++
	}
	return a, a < len(words)
}

func rulesGapApplet(words []string, k int, here, xargsFed, cwdIn bool) bool {
	a, ok := busyboxApplet(words, k)
	return ok && rulesGapCandidate(progBase(words[a]), words[a+1:], here, xargsFed, cwdIn)
}

func winSegTrim(seg string) string {
	if t := strings.TrimRight(seg, ". "); t != "" {
		return t
	}
	return seg
}
