package goengine

import "strings"

const searchLineBanned = "$`(){}[];&<>\n\\"

var searchLinePrograms = []string{"rg", "grep", "egrep", "fgrep", "zgrep", "git"}

var searchSystemDirs = []string{"/usr/bin/", "/bin/", "/usr/local/bin/", "/opt/homebrew/bin/"}

var searchLineFilters = []string{"head", "tail", "wc", "sort", "uniq", "cut", "less", "cat"}

func searchExemptLine(f string) bool {
	if strings.ContainsAny(f, "#\n") {
		return false
	}
	pieces, ok := searchLinePieces(f)
	if !ok {
		return false
	}
	for i, piece := range pieces {
		words := strings.Fields(piece)
		if len(words) == 0 {
			return false
		}
		if i == 0 && !searchLineProgram(words[0]) {
			return false
		}
		if i > 0 && !searchLineFilter(words[0], words[1:]) {
			return false
		}
	}
	return true
}

func searchLinePieces(f string) ([]string, bool) {
	s := searchLineScan{f: f}
	for i := 0; i < len(f); i++ {
		if !s.step(i) {
			return nil, false
		}
	}
	return append(s.out, f[s.start:]), s.q == 0
}

type searchLineScan struct {
	f     string
	out   []string
	start int
	q     byte
}

func (s *searchLineScan) step(i int) bool {
	c := s.f[i]
	switch {
	case s.q != 0:
		if !searchQuotedByteOK(c, s.q) {
			return false
		}
		if c == s.q {
			s.q = 0
		}
	case c == '\'' || c == '"':
		s.q = c
		return i == 0 || s.f[i-1] != '/'
	case c == '|':
		if !s.pipeOK(i) {
			return false
		}
		s.out = append(s.out, s.f[s.start:i])
		s.start = i + 1
	case strings.IndexByte(searchLineBanned, c) >= 0:
		return false
	}
	return true
}

func (s *searchLineScan) pipeOK(i int) bool {
	return i > 0 && s.f[i-1] != '/' && (i+1 >= len(s.f) || s.f[i+1] != '|')
}

func searchQuotedByteOK(c, q byte) bool {
	return q == '\'' || (c != '$' && c != '`' && c != '\\')
}

func searchLineProgram(w string) bool {
	if strings.Contains(w, "/") {
		rest, ok := cutSearchSystemDir(w)
		if !ok || strings.Contains(rest, "/") {
			return false
		}
		w = rest
	}
	return inSet(w, searchLinePrograms...)
}

func cutSearchSystemDir(w string) (string, bool) {
	for _, d := range searchSystemDirs {
		if strings.HasPrefix(w, d) {
			return w[len(d):], true
		}
	}
	return w, false
}

func searchLineFilter(prog string, args []string) bool {
	if !inSet(prog, searchLineFilters...) {
		return false
	}
	switch prog {
	case "cat":
		return len(args) == 0
	case "sort":
		return !searchArgsWrite(args) && !sortTempNamesTarget(args, false)
	case "less":
		return !searchArgsWrite(args)
	case "uniq":
		return searchArgsOptionsOnly(args)
	}
	return true
}

var searchQuoteStripper = strings.NewReplacer("'", "", "\"", "")

func searchArgsWrite(args []string) bool {
	for _, a := range args {
		a = searchQuoteStripper.Replace(a)
		switch {
		case strings.HasPrefix(a, "+"):
			return true
		case strings.HasPrefix(a, "--"):
			if strings.HasPrefix(a, "--o") || strings.HasPrefix(a, "--c") || strings.HasPrefix(a, "--l") {
				return true
			}
		case strings.HasPrefix(a, "-") && strings.Contains(a, "o"):
			return true
		}
	}
	return false
}

func searchArgsOptionsOnly(args []string) bool {
	for _, a := range args {
		if !allDigits(a) && !uniqOptionWord(a) {
			return false
		}
	}
	return true
}

func uniqOptionWord(a string) bool {
	if strings.HasPrefix(a, "--") {
		name, val, _ := strings.Cut(a[2:], "=")
		return name != "" && strings.Trim(name, "abcdefghijklmnopqrstuvwxyz-") == "" && (val == "" || allDigits(val))
	}
	return len(a) > 1 && a[0] == '-' && strings.Trim(a[1:], "cdfiuswz0123456789") == ""
}
