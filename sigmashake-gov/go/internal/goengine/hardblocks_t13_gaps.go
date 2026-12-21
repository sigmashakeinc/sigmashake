package goengine

import "strings"

const rulesGapBodyDepth = 3

func isRulesGapShell(p string) bool {
	switch p {
	case "sh", "bash", "zsh", "dash", "ksh", "mksh", "ash", "hush", "yash", "rbash", "fish", "csh", "tcsh":
		return true
	}
	return false
}

func isCodeCluster(w string) bool {
	if len(w) < 2 || w[0] != '-' || w[1] == '-' {
		return false
	}
	hasC := false
	for i := 1; i < len(w); i++ {
		if w[i] < 'a' || w[i] > 'z' {
			return false
		}
		hasC = hasC || w[i] == 'c'
	}
	return hasC
}

func rulesGapShellBody(words []string, cwdIn bool, depth int) bool {
	for k, w := range words {
		if !isRulesGapShell(progBase(w)) {
			continue
		}
		body, ok := shellCodeBody(words[k+1:])
		if !ok {
			return false
		}
		if depth+1 >= rulesGapBodyDepth {
			return namesRulesPiece(body) || cwdIn
		}
		return rulesGapVerbsAt(body, cwdIn, depth+1)
	}
	return false
}

func shellCodeBody(words []string) (string, bool) {
	for j, w := range words {
		if !isCodeFlag(w) && !isCodeCluster(w) {
			continue
		}
		rest := words[j+1:]
		if len(rest) > 0 && rest[0] == "--" {
			rest = rest[1:]
		}
		return strings.Join(rest, " "), true
	}
	return "", false
}
