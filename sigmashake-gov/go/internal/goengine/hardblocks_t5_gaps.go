package goengine

import "strings"

type pipePiece struct {
	start, end int
	pipeNext   bool
}

func splitPipePieces(cmd string) []pipePiece {
	s := pipeSplitter{cmd: cmd}
	for i := 0; i < len(cmd); i++ {
		i = s.step(i)
	}
	return append(s.out, pipePiece{start: s.start, end: len(cmd)})
}

type pipeSplitter struct {
	cmd   string
	out   []pipePiece
	start int
	q     byte
}

func (s *pipeSplitter) cut(end int, pipe bool, next int) int {
	s.out = append(s.out, pipePiece{start: s.start, end: end, pipeNext: pipe})
	s.start = next
	return next - 1
}

func (s *pipeSplitter) step(i int) int {
	c := s.cmd[i]
	switch {
	case s.q == '\'':
		if c == '\'' {
			s.q = 0
		}
	case c == '\\' && i+1 < len(s.cmd):
		return i + 1
	case s.q == '"':
		if c == '"' {
			s.q = 0
		}
	case c == '\'' || c == '"':
		s.q = c
	default:
		return s.stepOperator(i)
	}
	return i
}

func (s *pipeSplitter) stepOperator(i int) int {
	cmd, c := s.cmd, s.cmd[i]
	switch {
	case c == '|' && i+1 < len(cmd) && cmd[i+1] == '|':
		return s.cut(i, false, i+2)
	case c == '|':
		next := i + 1
		if next < len(cmd) && cmd[next] == '&' {
			next++
		}
		return s.cut(i, true, next)
	case c == ';' || c == '&' || c == '\n':
		return s.cut(i, false, i+1)
	}
	return i
}

func pieceProgram(text string) string {
	skipOpts := false
	for f := range strings.FieldsSeq(text) {
		w := dequoteShellWord(f)
		switch {
		case isAssignment(f):
		case isWrapper(progBase(w)):
			skipOpts = true
		case skipOpts && strings.HasPrefix(w, "-"):
		default:
			return progBase(w)
		}
	}
	return ""
}

func pipedSink(name string) bool {
	return isShellProg(name) || inSet(name, "crontab", "make", "gmake")
}

func pipedFeeds(cmd string, pieces []pipePiece, i int) bool {
	for j := i + 1; j < len(pieces) && pieces[j-1].pipeNext; j++ {
		name := pieceProgram(cmd[pieces[j].start:pieces[j].end])
		if pipedSink(name) {
			return true
		}
		if !inSet(name, "tee", "cat") {
			return false
		}
	}
	return false
}

func decodeTextEscapes(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] != '\\' || i+1 >= len(s) {
			b.WriteByte(s[i])
			continue
		}
		i = ansiCEscape(&b, s, i+1)
	}
	return b.String()
}

func mayHavePipedEscapes(cmd string) bool {
	return strings.IndexByte(cmd, '|') >= 0 && strings.IndexByte(cmd, '\\') >= 0 &&
		(strings.Contains(cmd, "printf") || strings.Contains(cmd, "echo"))
}

func pipedEscapeText(cmd string) (string, bool) {
	if !mayHavePipedEscapes(cmd) {
		return "", false
	}
	pieces := splitPipePieces(cmd)
	var b strings.Builder
	prev, changed := 0, false
	for i, p := range pieces {
		if !p.pipeNext {
			continue
		}
		text := cmd[p.start:p.end]
		if !inSet(pieceProgram(text), "printf", "echo") || !pipedFeeds(cmd, pieces, i) {
			continue
		}
		if dec := decodeTextEscapes(text); dec != text {
			b.WriteString(cmd[prev:p.start])
			b.WriteString(dec)
			prev, changed = p.end, true
		}
	}
	if !changed {
		return "", false
	}
	b.WriteString(cmd[prev:])
	return b.String(), true
}

func (c *swCtx) scanMakeEval(args []swWord, from, depth int, memo *makeEvalMemo) bool {
	for j := memo.next(args, from); j >= 0; j = memo.next(args, j+1) {
		if memo.texts++; memo.texts > swMakeEvalLimit {
			return true
		}
		w := args[j]
		if w.text == "--eval" {
			if c.scanShellText(args[j+1:j+2], depth) {
				return true
			}
			continue
		}
		v := swWord{text: w.text[len("--eval="):], raw: strings.TrimPrefix(w.raw, "--eval=")}
		if c.scanShellText([]swWord{v}, depth) {
			return true
		}
	}
	return false
}

func containsPerlInPlace(cmd string) bool {
	for _, prog := range [2]string{"perl", "ruby"} {
		for idx := 0; ; {
			i := strings.Index(cmd[idx:], prog)
			if i < 0 {
				break
			}
			pos := idx + i
			idx = pos + len(prog)
			if pos > 0 && isIdentChar(cmd[pos-1]) {
				continue
			}
			if inPlaceOptions(cmd[idx:]) {
				return true
			}
		}
	}
	return false
}

func inPlaceOptions(s string) bool {
	fields := strings.Fields(s)
	for k := 0; k < len(fields) && k < 16; k++ {
		w := fields[k]
		if len(w) < 2 || w[0] != '-' || w[1] == '-' {
			return false
		}
		for j := 1; j < len(w); j++ {
			switch w[j] {
			case 'i':
				return true
			case 'e', 'E':
				k++
				j = len(w)
			case 'M', 'm', 'I', 'x', 'd', 'D':
				j = len(w)
			}
		}
	}
	return false
}

var codeDeleteTokens = []string{
	"rmtree", "rmsync", "rmdirsync", "rmdir(", "unlink(", "unlinksync", "os.remove", "fs.rm", "remove_tree", "removedirs",
	"file.delete", "fileutils.rm",
}

func codeDeletes(code string) bool {
	for _, t := range codeDeleteTokens {
		if strings.Contains(code, t) {
			return true
		}
	}
	return false
}

func codeDeletesDataHome(code string) bool {
	return (codeDeletes(code) || codeRunsShellDelete(code)) && dataHomeNameIndex(code) >= 0
}

func xargsReplaceText(cmd string) bool {
	if !strings.Contains(cmd, "xargs") {
		return false
	}
	fields := strings.Fields(cmd)
	for k := 0; k < len(fields); k++ {
		if progBase(dequoteShellWord(fields[k])) != "xargs" {
			continue
		}
		for j := k + 1; j < len(fields) && strings.HasPrefix(fields[j], "-"); j++ {
			o := fields[j]
			switch {
			case strings.HasPrefix(o, "-I"), strings.HasPrefix(o, "-i"), strings.HasPrefix(o, "-J"), strings.HasPrefix(o, "--replace"):
				return true
			case inSet(o, "-n", "-P", "-L", "-s", "-d", "-E", "-a"):
				j++
			}
		}
	}
	return false
}

func hookConfigXargsBlocks(tool, cmd string) bool {
	return isShellTool(tool) && xargsReplaceText(cmd) && hookConfigWrites(tool, cmd)
}
