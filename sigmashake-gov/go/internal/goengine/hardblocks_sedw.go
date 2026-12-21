package goengine

import "strings"

func (c *swCtx) sedWrites(rest []swWord) bool {
	return sedScriptsWrite(rest, c.hit)
}

func sedWritesRules(folded string) bool {
	if !strings.Contains(folded, "sed") {
		return false
	}
	inRules := func(name string) bool { return strings.Contains(name, rulesDirSuffix) }
	cmds := swTokenizeBounded(folded)
	spent := false
	for _, cmd := range cmds {
		spent = spent || cmd.spent
		for k, w := range cmd.words {
			if !inSet(progBase(w.text), "sed", "gsed") {
				continue
			}
			rest := cmd.words[k+1:]
			if sedScriptsWriteContains(rest, inRules) || (sedOptionValueUnknown(rest) && anyWordWritesTo(rest, inRules)) {
				return true
			}
		}
	}
	if !spent {
		return false
	}
	var flat []swWord
	for _, cmd := range cmds {
		if !cmd.merged {
			flat = append(flat, cmd.words...)
		}
	}
	for k, w := range flat {
		if inSet(progBase(w.text), "sed", "gsed") {
			return anyWordWritesTo(flat[k+1:], inRules)
		}
	}
	return false
}

func sedOptionValueUnknown(rest []swWord) bool {
	for _, w := range rest {
		if strings.Contains(w.text, "$") {
			return true
		}
	}
	return false
}

func anyWordWritesTo(words []swWord, hit func(string) bool) bool {
	for _, w := range words {
		if sedScriptWritesContains(w.text, hit) {
			return true
		}
	}
	return false
}

func sedScriptsWriteContains(rest []swWord, hit func(string) bool) bool {
	for _, script := range sedScriptTexts(rest) {
		if sedScriptWritesContains(script, hit) {
			return true
		}
	}
	return false
}

func sedScriptWritesContains(script string, hit func(string) bool) bool {
	for len(script) > 0 {
		line, rest := script, ""
		if j := strings.IndexByte(script, '\n'); j >= 0 {
			line, rest = script[:j], script[j+1:]
		}
		if i := strings.IndexAny(line, "wW"); i >= 0 {
			if name := strings.TrimLeft(line[i+1:], " \t"); name != "" && hit(name) {
				return true
			}
		}
		script = rest
	}
	return false
}

func sedScriptsWrite(rest []swWord, hit func(string) bool) bool {
	for _, script := range sedScriptTexts(rest) {
		if sedScriptWrites(script, hit) {
			return true
		}
	}
	return false
}

func sedScriptWrites(script string, hit func(string) bool) bool {
	for i := 0; i < len(script); i++ {
		if script[i] != 'w' && script[i] != 'W' {
			continue
		}
		name := strings.TrimLeft(script[i+1:], " \t")
		if j := strings.IndexByte(name, '\n'); j >= 0 {
			name = name[:j]
		}
		if name != "" && hit(name) {
			return true
		}
	}
	return false
}

func sedScriptTexts(rest []swWord) []string {
	s := sedRead(rest)
	scripts := s.scripts
	if s.fallback >= 0 {
		scripts = append(scripts, rest[s.fallback].text)
	}
	return scripts
}

func sedScriptWordIndexes(rest []swWord) []int {
	s := sedRead(rest)
	at := s.at
	if s.fallback >= 0 {
		at = append(at, s.fallback)
	}
	return at
}

func sedRead(rest []swWord) sedScan {
	s := sedScan{first: -1, fallback: -1, dd: -1}
	for i := 0; i < len(rest); i++ {
		if rest[i].text == "--" {
			s.dd = i
			break
		}
		i = s.word(rest, i)
	}
	if !s.haveScript && !s.haveFile {
		s.fallback = s.first
		if s.first < 0 && s.dd >= 0 && s.dd+1 < len(rest) {
			s.fallback = s.dd + 1
		}
	}
	s.readTail(rest)
	return s
}

func (s *sedScan) readTail(rest []swWord) {
	if s.dd < 0 {
		return
	}
	t := sedScan{first: -1, fallback: -1, dd: -1}
	for i := s.dd + 1; i < len(rest); i++ {
		i = t.word(rest, i)
	}
	s.scripts = append(s.scripts, t.scripts...)
	s.files = append(s.files, t.files...)
}

type sedScan struct {
	scripts    []string
	files      []string
	at         []int
	haveScript bool
	haveFile   bool
	first      int
	fallback   int
	dd         int
}

func (s *sedScan) word(rest []swWord, i int) int {
	t := rest[i].text
	if strings.ContainsAny(t, " \t\n;") {
		s.scripts = append(s.scripts, t)
	}
	val, kind, last := sedOption(rest, i)
	switch kind {
	case 'e':
		s.haveScript = true
		s.scripts = append(s.scripts, val)
		if last > i {
			s.at = append(s.at, last)
		}
	case 'f':
		s.haveFile = true
		s.files = append(s.files, val)
	case 0:
		if s.first < 0 && t != "" && t[0] != '-' {
			s.first = i
		}
	}
	return last
}

func sedOption(rest []swWord, i int) (val string, kind byte, last int) {
	t := rest[i].text
	switch {
	case len(t) > 2 && t[0] == '-' && t[1] == '-':
		return sedLongOption(rest, i)
	case len(t) > 1 && t[0] == '-' && t[1] != '-':
		return sedShortOption(rest, i)
	}
	return "", 0, i
}

func sedLongOption(rest []swWord, i int) (string, byte, int) {
	name, val, hasValue := strings.Cut(rest[i].text[2:], "=")
	kind := byte(1)
	switch {
	case name != "" && strings.HasPrefix("expression", name):
		kind = 'e'
	case len(name) >= 2 && strings.HasPrefix("file", name):
		kind = 'f'
	case name != "" && strings.HasPrefix("line-length", name):
		kind = 2
	default:
		return "", 1, i
	}
	if hasValue {
		return val, sedValueKind(kind), i
	}
	v, _, last := sedNextWord(rest, i, kind)
	if kind == 2 && !allDigits(v) {
		return "", 1, i
	}
	return v, sedValueKind(kind), last
}

func sedValueKind(kind byte) byte {
	if kind == 2 {
		return 1
	}
	return kind
}

func sedNextWord(rest []swWord, i int, kind byte) (string, byte, int) {
	if i+1 < len(rest) {
		return rest[i+1].text, kind, i + 1
	}
	return "", kind, i
}

func sedShortOption(rest []swWord, i int) (string, byte, int) {
	t := rest[i].text
	for k := 1; k < len(t); k++ {
		switch t[k] {
		case 'e', 'f':
			kind := t[k]
			if k+1 < len(t) {
				return t[k+1:], kind, i
			}
			return sedNextWord(rest, i, kind)
		case 'l':
			if v, _, last := sedNextWord(rest, i, 1); k+1 == len(t) && allDigits(v) {
				return "", 1, last
			}
			return "", 1, i
		case 'i':
			return "", 1, i
		}
	}
	return "", 1, i
}
