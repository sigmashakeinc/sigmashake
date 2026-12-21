package goengine

import "strings"

const maxCdTrackText = 1 << 16

func cdTrackProgram(w string) bool {
	switch w {
	case "cd", "pushd", "popd", "pwd", "echo", "printf", "true", "false",
		"rg", "grep", "egrep", "fgrep", "sed", "awk", "cat", "ls", "head", "tail", "wc",
		"sort", "uniq", "cut", "tr", "diff", "stat", "file", "du", "tree", "find",
		"git", "bun", "npm", "pnpm", "yarn", "go":
		return true
	}
	return false
}

func cdRunsOncePerOperand(s string, toks []shellTok) bool {
	if len(s) > maxCdTrackText {
		return false
	}
	j := strings.ReplaceAll(s, "\\\n", "")
	if !cdTrackBytesOK(j) {
		return false
	}
	atCmd, ok := cdTrackCommands(j)
	if !ok {
		return false
	}
	ops := 0
	for i := range toks {
		if toks[i].cdOperand {
			ops++
		}
	}
	return atCmd == ops && cdWordsInText(j) == ops
}

func cdTrackBytesOK(j string) bool {
	if strings.ContainsAny(j, "(){}`$!") || strings.Contains(j, "<<") {
		return false
	}
	for i := 0; i < len(j); i++ {
		if c := j[i]; (c < 0x20 && c != '\t' && c != '\n') || c == 0x7f {
			return false
		}
	}
	return true
}

func cdWordsInText(j string) int {
	n := 0
	for i := 0; i < len(j); {
		if !isCdWordByte(j[i]) {
			i++
			continue
		}
		k := i
		for k < len(j) && isCdWordByte(j[k]) {
			k++
		}
		if isCdVerb(j[i:k]) {
			n++
		}
		i = k
	}
	return n
}

func isCdWordByte(c byte) bool {
	return c == '-' || c == '_' || isASCIILetter(c) || (c >= '0' && c <= '9')
}

func cdTrackCommands(j string) (cds int, ok bool) {
	t := cdTrackScan{j: j, atCmd: true}
	for i := 0; i < len(j); {
		if i, ok = t.step(i); !ok {
			return 0, false
		}
	}
	return t.cds, true
}

type cdTrackScan struct {
	j     string
	cds   int
	atCmd bool
}

func (t *cdTrackScan) step(i int) (int, bool) {
	switch t.j[i] {
	case ' ', '\t':
		return i + 1, true
	case '\n', ';', '|':
		t.atCmd = true
		return i + 1, true
	case '&':
		if !cdRedirectAmp(t.j, i) {
			t.atCmd = true
		}
		return i + 1, true
	case '<', '>':
		return i + 1, !t.atCmd
	}
	return t.word(i)
}

func cdRedirectAmp(j string, i int) bool {
	return (i > 0 && (j[i-1] == '>' || j[i-1] == '<')) || (i+1 < len(j) && j[i+1] == '>')
}

func (t *cdTrackScan) word(i int) (int, bool) {
	if t.j[i] == '#' {
		return i, false
	}
	w, end, closed := cdTrackWord(t.j, i)
	if !closed {
		return i, false
	}
	if t.atCmd {
		if !cdTrackProgram(w) {
			return i, false
		}
		if isCdVerb(w) {
			t.cds++
		}
		t.atCmd = false
	}
	return end, true
}

func cdTrackWord(j string, i int) (w string, end int, closed bool) {
	var b strings.Builder
	for i < len(j) {
		if strings.IndexByte(" \t\n;|&<>", j[i]) >= 0 {
			return b.String(), i, true
		}
		var ok bool
		if i, ok = cdWordStep(&b, j, i); !ok {
			return "", i, false
		}
	}
	return b.String(), len(j), true
}

func cdWordStep(b *strings.Builder, j string, i int) (int, bool) {
	switch j[i] {
	case '\\':
		if i+1 < len(j) {
			b.WriteByte(j[i+1])
		}
		return i + 2, true
	case '\'':
		k := strings.IndexByte(j[i+1:], '\'')
		if k < 0 {
			return i, false
		}
		b.WriteString(j[i+1 : i+1+k])
		return i + k + 2, true
	case '"':
		return cdDoubleQuoted(b, j, i+1)
	}
	b.WriteByte(j[i])
	return i + 1, true
}

func cdDoubleQuoted(b *strings.Builder, j string, i int) (int, bool) {
	for ; i < len(j); i++ {
		if j[i] == '"' {
			return i + 1, true
		}
		if j[i] == '\\' && i+1 < len(j) {
			i++
		}
		b.WriteByte(j[i])
	}
	return i, false
}
