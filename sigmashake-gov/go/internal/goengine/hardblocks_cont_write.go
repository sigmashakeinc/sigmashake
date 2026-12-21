package goengine

import (
	"slices"
	"strings"
)

func heredocPairsRest(cmd string) (string, bool) {
	if !strings.Contains(cmd, "\\\n") || !strings.Contains(cmd, "<<") ||
		strings.Contains(cmd, "((") || strings.Contains(cmd, "$[") {
		return "", false
	}
	h := heredocLooseRun(cmd, false, false)
	if h.unended || len(h.pending) > 0 || len(h.cut) == 0 {
		return "", false
	}
	for _, r := range h.ops {
		if !heredocWordPlain(cmd[r[0]:r[1]]) {
			return "", false
		}
	}
	cuts := append(slices.Clone(h.ops), h.cut...)
	slices.SortFunc(cuts, func(a, b [2]int) int { return a[0] - b[0] })
	var rest strings.Builder
	prev := 0
	for _, r := range cuts {
		if r[0] < prev || strings.Contains(cmd[r[0]:r[1]], "\\\n") {
			return "", false
		}
		rest.WriteString(cmd[prev:r[0]])
		prev = r[1]
	}
	for _, r := range h.cut {
		if !textExpandsSimply(cmd[r[0]:r[1]], false) {
			return "", false
		}
	}
	rest.WriteString(cmd[prev:])
	text, exact := continuationIsExact(rest.String())
	if !exact || !textExpandsSimply(text, true) {
		return "", false
	}
	return text, true
}

func textExpandsSimply(s string, subst bool) bool {
	if strings.IndexByte(s, '`') >= 0 {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] != '$' {
			continue
		}
		t := s[i+1:]
		switch {
		case subst && strings.HasPrefix(t, "("):
		case strings.HasPrefix(t, "{HOME}"):
		case strings.HasPrefix(t, "HOME") && (len(t) == 4 || !isIdentChar(t[4])):
		default:
			return false
		}
	}
	return true
}

const heredocBodyLinesMax = 32

func heredocBodiesQuiet(cmd, payloadCwd string, b *scanBudget) bool {
	n := 0
	return !heredocBodyLinesBlock(cmd, func(text string) bool {
		if n++; n > heredocBodyLinesMax {
			return true
		}
		return quietCheckBlocks(text, payloadCwd, b)
	})
}

func quietCheckBlocks(text, payloadCwd string, b *scanBudget) bool {
	if b == nil {
		b = &scanBudget{}
	}
	hit := b.hit
	code, _ := checkHardBlocksDetailCwdBudget("Bash", text, "", payloadCwd, true, b)
	b.hit = hit
	return code != HardBlockAllow
}

func heredocWordPlain(op string) bool {
	word := strings.TrimLeft(strings.TrimPrefix(op[2:], "-"), " \t")
	if n := len(word); n >= 2 && (word[0] == '\'' || word[0] == '"') && word[n-1] == word[0] {
		word = word[1 : n-1]
	}
	if word == "" {
		return false
	}
	for i := 0; i < len(word); i++ {
		c := word[i]
		if !isIdentChar(c) && c != '-' && c != '.' {
			return false
		}
	}
	return true
}

type commitRest struct {
	rs, rd string
	msgs   []string
}

func heredocCommitRest(cmd string) (commitRest, bool) {
	if !strings.Contains(cmd, "\\\n") || !strings.Contains(cmd, "<<") ||
		strings.Contains(cmd, "((") || strings.Contains(cmd, "$[") {
		return commitRest{}, false
	}
	h := heredocLooseRun(cmd, false, false)
	if h.unended || len(h.pending) > 0 || len(h.cut) == 0 || len(h.ops) != len(h.cut) {
		return commitRest{}, false
	}
	var s, d strings.Builder
	var msgs []string
	prev := 0
	for k := range h.ops {
		start, end, msg, ok := commitHolder(cmd, h, k)
		if !ok || start < prev {
			return commitRest{}, false
		}
		s.WriteString(cmd[prev:start])
		s.WriteString("'M'")
		d.WriteString(stripLineContinuations(cmd[prev:start]))
		d.WriteString(shellSingleQuote(msg))
		msgs = append(msgs, msg)
		prev = end
	}
	s.WriteString(cmd[prev:])
	d.WriteString(stripLineContinuations(cmd[prev:]))
	text, exact := continuationIsExact(s.String())
	if !exact || !textExpandsSimply(text, false) || !commitRestPlain(text) {
		return commitRest{}, false
	}
	return commitRest{rs: text, rd: d.String(), msgs: msgs}, true
}

func commitHolder(cmd string, h *heredocScan, k int) (start, end int, msg string, ok bool) {
	op, cut := h.ops[k], h.cut[k]
	seg := h.opSeg[k]
	if h.opDepth[k] != 1 || seg > op[0] || cut[0] <= op[1] || op[0]+2 >= op[1] || cmd[op[0]+2] == '-' ||
		!heredocWordPlain(cmd[op[0]:op[1]]) {
		return 0, 0, "", false
	}
	head := cmd[seg:op[0]]
	q := strings.LastIndex(head, "\"$(")
	if q < 1 || (head[q-1] != ' ' && head[q-1] != '\t') || strings.Trim(head[q+3:], " \t") != "cat" ||
		!commitHolderWords(head[:q]) || strings.TrimLeft(cmd[op[1]:cut[0]], " \t") != "\n" {
		return 0, 0, "", false
	}
	word := strings.TrimLeft(cmd[op[0]+2:op[1]], " \t")
	tag, quoted := word, word[0] == '\'' || word[0] == '"'
	if quoted {
		tag = word[1 : len(word)-1]
	}
	block := strings.TrimSuffix(cmd[cut[0]:cut[1]], "\n")
	nl := strings.LastIndexByte(block, '\n')
	body := block[:nl+1]
	if block[nl+1:] != tag || !textExpandsSimply(body, false) || (!quoted && strings.ContainsAny(body, "$`\\")) {
		return 0, 0, "", false
	}
	for line := range strings.SplitSeq(body, "\n") {
		if strings.HasPrefix(line, tag) {
			return 0, 0, "", false
		}
	}
	start, end = seg+q, cut[1]+2
	if !strings.HasPrefix(cmd[cut[1]:], ")\"") || (end < len(cmd) && strings.IndexByte(" \t\n;&|", cmd[end]) < 0) ||
		strings.Contains(cmd[start:end], "\\\n") {
		return 0, 0, "", false
	}
	return start, end, strings.TrimRight(body, "\n"), true
}

func commitHolderWords(s string) bool {
	f := strings.FieldsFunc(s, func(r rune) bool { return r == ' ' || r == '\t' })
	n := len(f)
	if n < 3 || f[0] != "git" || f[1] != "commit" {
		return false
	}
	for _, w := range f[2 : n-1] {
		if !slices.Contains(commitFlags, w) {
			return false
		}
	}
	m := f[n-1]
	if m == "-m" || m == "--message" {
		return true
	}
	if len(m) < 3 || m[0] != '-' || m[len(m)-1] != 'm' {
		return false
	}
	for i := 1; i < len(m)-1; i++ {
		if !slices.Contains(commitFlags, "-"+m[i:i+1]) {
			return false
		}
	}
	return true
}

var commitFlags = []string{
	"-q", "--quiet", "-a", "--all", "-s", "--signoff", "-n", "--no-verify", "-v", "--verbose",
	"--amend", "--allow-empty",
}

func commitRestPlain(text string) bool {
	var words []string
	start := -1
	for i := 0; i <= len(text); i++ {
		c := byte('\n')
		if i < len(text) {
			c = text[i]
		}
		switch {
		case c == '\'' || c == '"':
			j := strings.IndexByte(text[i+1:], c)
			if j < 0 || (c == '"' && strings.IndexByte(text[i+1:i+1+j], '\\') >= 0) {
				return false
			}
			if start < 0 {
				start = i
			}
			i += j + 1
		case c == ' ' || c == '\t' || c == ';' || c == '&' || c == '\n':
			if start >= 0 {
				words = append(words, text[start:i])
				start = -1
			}
			if c != ' ' && c != '\t' {
				if !commitRestCommand(words) {
					return false
				}
				words = words[:0]
			}
		case c < ' ' || c >= 0x7f || strings.IndexByte("|<>(){}`*?[]!#\\", c) >= 0:
			return false
		default:
			if start < 0 {
				start = i
			}
		}
	}
	return true
}

func commitRestCommand(w []string) bool {
	if len(w) == 0 {
		return true
	}
	for _, x := range w {
		if !commitRestWord(dequoteShellWord(x)) {
			return false
		}
	}
	switch w[0] {
	case "rg", "grep", "ls":
		return true
	case "git":
		return len(w) >= 2 && (w[1] == "add" || w[1] == "commit" || w[1] == "status")
	}
	return false
}

func commitRestWord(x string) bool {
	if strings.HasPrefix(x, "--pre") || strings.HasPrefix(x, "--pa") || strings.ContainsAny(x, "~$") ||
		strings.Contains(x, "..") || strings.HasPrefix(x, "/") || (strings.HasPrefix(x, "-") && strings.Contains(x, "/")) {
		return false
	}
	low := strings.ToLower(x)
	return !strings.Contains(low, ".sigmashake") && !strings.Contains(low, ".claude")
}

func commitCwdPlain(payloadCwd string) bool {
	if payloadCwd == "" {
		return true
	}
	cwd := strings.TrimRight(payloadCwd, `/\`)
	low := strings.ToLower(cwd)
	if cwd == "" || strings.Contains(low, ".sigmashake") || strings.Contains(low, ".claude") {
		return false
	}
	under := func(p, dir string) bool { return strings.HasPrefix(p, dir+"/") || strings.HasPrefix(p, dir+`\`) }
	if home := strings.TrimRight(getHome(), `/\`); home != "" && (cwd == home || under(home, cwd)) {
		return false
	}
	for _, a := range dataHomeAnchors() {
		if a = strings.TrimRight(a, `/\`); a != "" && (cwd == a || under(cwd, a) || under(a, cwd)) {
			return false
		}
	}
	return true
}

func commitMessagesQuiet(msgs []string, payloadCwd string, b *scanBudget) bool {
	for _, m := range msgs {
		if textNamesProtected(m) || strings.Contains(strings.ToLower(m), ".sigmashake") {
			return false
		}
		joined := strings.ReplaceAll(m, "\n", "")
		for _, a := range dataHomeAnchors() {
			if a = strings.TrimRight(a, `/\`); a != "" && (strings.Contains(m, a) || strings.Contains(joined, a)) {
				return false
			}
		}
		var probe strings.Builder
		probe.WriteString("rg -uu a")
		for _, line := range append(strings.Split(m, "\n"), joined) {
			probe.WriteByte(' ')
			probe.WriteString(shellSingleQuote(line))
			for w := range strings.FieldsSeq(line) {
				probe.WriteByte(' ')
				probe.WriteString(messageWordProbe(w))
			}
		}
		if quietCheckBlocks(probe.String(), payloadCwd, b) {
			return false
		}
	}
	return true
}

func messageWordProbe(w string) string {
	w = strings.Trim(w, "()[]<>`'\",.;:!?")
	for _, p := range []string{"~", "$HOME", "${HOME}"} {
		if w == p {
			return "$HOME"
		}
		if strings.HasPrefix(w, p+"/") {
			return "$HOME/" + shellSingleQuote(w[len(p)+1:])
		}
	}
	return shellSingleQuote(w)
}

func shellSingleQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'"'"'`) + "'"
}

func pairsToBlanks(cmd string) string {
	if !strings.Contains(cmd, "\\\n") {
		return cmd
	}
	out := make([]byte, 0, len(cmd))
	run := 0
	for i := 0; i < len(cmd); i++ {
		c := cmd[i]
		if c == '\n' && run%2 == 1 {
			out[len(out)-1] = ' '
			run = 0
			continue
		}
		if c == '\\' {
			run++
		} else {
			run = 0
		}
		out = append(out, c)
	}
	return string(out)
}

func checkHardBlocksCoreStepJoined(tool, cmd, path, cwd string, tainted bool) bool {
	if !strings.Contains(cmd, "\\\n") || !posixShellTool(tool) {
		return false
	}
	one := stripLineContinuations(cmd)
	all := dropLineContinuations(cmd)
	if (one != cmd && joinedWriteBlocks(tool, one, path, cwd, tainted)) ||
		(all != cmd && all != one && joinedWriteBlocks(tool, all, path, cwd, tainted)) {
		return true
	}
	rest, ok := heredocPairsRest(cmd)
	return ok && joinedWriteBlocks(tool, rest, path, cwd, tainted)
}

func joinedWriteBlocks(tool, text, path, cwd string, tainted bool) bool {
	f := checkHardBlocksCoreForms{foldedCmd: foldPath(text)}
	return checkHardBlocksCoreStepWrite(tool, text, path, f, tainted) || stateWriteBlocksCwd(tool, text, cwd)
}

func dropLineContinuations(s string) string {
	if !strings.Contains(s, "\\\n") {
		return s
	}
	var b strings.Builder
	b.Grow(len(s))
	for {
		nl := strings.IndexByte(s, '\n')
		if nl < 0 {
			break
		}
		line := s[:nl]
		if kept := strings.TrimRight(line, "\\"); kept != line {
			b.WriteString(kept)
		} else {
			b.WriteString(line)
			b.WriteByte('\n')
		}
		s = s[nl+1:]
	}
	b.WriteString(s)
	return b.String()
}

func joinTagContinuations(w string) string {
	if !strings.Contains(w, "\\\n") {
		return w
	}
	b := make([]byte, 0, len(w))
	var q byte
	dollar := false
	for i := 0; i < len(w); i++ {
		c := w[i]
		wasDollar := dollar
		dollar = false
		switch {
		case q == '\'':
			if c == '\'' {
				q = 0
			}
		case q == '$':
			if c == '\\' && i+1 < len(w) {
				b = append(b, c)
				i++
				c = w[i]
			} else if c == '\'' {
				q = 0
			}
		case c == '\\' && i+1 < len(w):
			if w[i+1] == '\n' {
				dollar = wasDollar
				i++
				continue
			}
			b = append(b, c)
			i++
			c = w[i]
		case q == '"':
			if c == '"' {
				q = 0
			}
		case c == '"':
			q = '"'
		case c == '\'':
			q = '\''
			if wasDollar {
				q = '$'
			}
		case c == '$':
			dollar = true
		}
		b = append(b, c)
	}
	return string(b)
}
