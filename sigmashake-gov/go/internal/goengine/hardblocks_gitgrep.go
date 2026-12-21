package goengine

import "strings"

func gitGrepPathMask(words, stand []shWord) []bool {
	if len(stand) < 3 || len(words) != len(stand) || !gitGrepHead(stand) {
		return nil
	}
	skip, paths := searchCommandParse(stand[1:])
	if paths == nil {
		return nil
	}
	mask := make([]bool, len(stand))
	copy(mask[1:], paths)
	for j := 2; j < len(words); j++ {
		if !gitGrepWordOK(words[j], skip[j-1]) || !gitGrepLongOK(words[j]) {
			return nil
		}
		if j > 2 && gitGrepFileOption(words[j-1]) {
			mask[j] = true
		}
	}
	return mask
}

func gitGrepHead(words []shWord) bool {
	for i, name := range [...]string{"git", "grep"} {
		w := words[i]
		if w.rop != "" || w.fd || !literalWord(w) || w.text != name {
			return false
		}
	}
	return true
}

func gitGrepWordOK(w shWord, skipped bool) bool {
	if w.rop != "" || w.fd || literalWord(w) {
		return true
	}
	if strings.HasPrefix(dequoteShellWord(w.text), "-") {
		return false
	}
	return !skipped || (len(w.text) >= 2 && w.text[0] == '"' && wholeQuoted(w.text))
}

func gitGrepLongOK(w shWord) bool {
	u := dequoteShellWord(w.text)
	if len(u) < 3 || u[0] != '-' || u[1] != '-' {
		return true
	}
	name := u[2:]
	if i := strings.IndexByte(name, '='); i >= 0 {
		name = name[:i]
	}
	if strings.HasPrefix(name, "no-") {
		return true
	}
	switch name {
	case "after-context", "before-context", "max-count",
		"recursive", "ignore-case", "invert-match", "word-regexp", "count",
		"files-with-matches", "files-without-match", "only-matching", "quiet",
		"line-number", "null", "text", "perl-regexp", "extended-regexp",
		"fixed-strings", "basic-regexp", "color":
		return true
	}
	return false
}

func gitGrepFileOption(w shWord) bool {
	u := dequoteShellWord(w.text)
	return len(u) >= 2 && u[0] == '-' && u[1] != '-' && u[len(u)-1] == 'f'
}
