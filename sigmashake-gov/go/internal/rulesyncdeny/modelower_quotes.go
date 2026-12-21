package rulesyncdeny

import (
	"path"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
)

const maxQuoteDepth = 6

func stripWordQuotes(s string) string {
	return stripWordQuotesDepth(s, 0, true)
}

func stripWordQuotesRaw(s string) string {
	return stripWordQuotesDepth(s, 0, false)
}

func qIsSpace(c byte) bool { return c == ' ' || c == '\t' || c == '\n' || c == '\r' }

func qIsBreak(c byte) bool {
	return qIsSpace(c) || c == ';' || c == '|' || c == '&' || c == '(' || c == ')' || c == '<' || c == '>'
}

func qHasSpace(s string) bool {
	return strings.ContainsAny(s, " \t\n\r")
}

type qPiece struct {
	text   string
	kind   byte
	quoted bool
}

func stripWordQuotesDepth(s string, depth int, comments bool) string {
	if depth > maxQuoteDepth || !strings.ContainsAny(s, "'\"\\") {
		return s
	}
	n := len(s)
	var out strings.Builder
	out.Grow(n)
	for i := 0; i < n; {
		c := s[i]
		switch {
		case qIsBreak(c):
			out.WriteByte(c)
			i++
		case comments && c == '#' && commentStarts(s, i):
			j := strings.IndexByte(s[i:], '\n')
			if j < 0 {
				out.WriteString(s[i:])
				i = n
			} else {
				out.WriteString(s[i : i+j])
				i += j
			}
		default:
			i = stripOneWord(s, i, depth, comments, &out)
		}
	}
	return out.String()
}

func commentStarts(s string, i int) bool {
	return i == 0 || strings.IndexByte(" \t\n;|&(<>", s[i-1]) >= 0
}

func stripOneWord(s string, start, depth int, comments bool, out *strings.Builder) int {
	pieces, j := scanWord(s, start)
	if j == start {
		out.WriteByte(s[start])
		return start + 1
	}
	first := firstQuoted(pieces)
	if first < 0 {
		writePieces(out, pieces)
		return j
	}
	if standsAlone(s, start, pieces) {
		out.WriteString(s[start:j])
		return j
	}
	prefix, rest, unit := splitPieces(pieces, first)
	out.WriteString(prefix)
	if !unit {
		out.WriteString(rest)
		return j
	}
	norm := stripWordQuotesDepth(rest, depth+1, comments)
	q := requote(pieces[first].kind, norm)
	out.WriteByte(q)
	out.WriteString(norm)
	out.WriteByte(q)
	return j
}

type wordScan struct {
	s      string
	pieces []qPiece
	plain  strings.Builder
}

func (w *wordScan) flush() {
	if w.plain.Len() > 0 {
		w.pieces = append(w.pieces, qPiece{text: w.plain.String()})
		w.plain.Reset()
	}
}

func (w *wordScan) addQuoted(text string, kind byte) {
	w.flush()
	w.pieces = append(w.pieces, qPiece{text: text, kind: kind, quoted: true})
}

func scanWord(s string, start int) ([]qPiece, int) {
	return scanWordUntil(s, start, false)
}

func scanWordUntil(s string, start int, tick bool) ([]qPiece, int) {
	w := wordScan{s: s}
	j := start
	for j < len(s) && !qIsBreak(s[j]) && !(tick && s[j] == '`') {
		j = w.next(j)
	}
	w.flush()
	return w.pieces, j
}

func (w *wordScan) next(j int) int {
	switch c := w.s[j]; c {
	case '\\':
		return w.backslash(j)
	case '$':
		return w.dollar(j)
	case '\'':
		return w.single(j)
	case '"':
		return w.double(j)
	default:
		w.plain.WriteByte(c)
		return j + 1
	}
}

func (w *wordScan) backslash(j int) int {
	if j+1 >= len(w.s) {
		w.plain.WriteByte('\\')
		return j + 1
	}
	switch d := w.s[j+1]; d {
	case '\n':
	case ' ', '\t', '\r':
		w.plain.WriteByte('\\')
		w.plain.WriteByte(d)
	default:
		w.plain.WriteByte(d)
	}
	return j + 2
}

func (w *wordScan) dollar(j int) int {
	if j+1 < len(w.s) {
		switch w.s[j+1] {
		case '\'':
			end, decoded, ok := ansiCString(w.s, j+2)
			if ok {
				w.addQuoted(decoded, '$')
				return end
			}
		case '"':
			return j + 1
		}
	}
	w.plain.WriteByte('$')
	return j + 1
}

func (w *wordScan) single(j int) int {
	k := strings.IndexByte(w.s[j+1:], '\'')
	if k < 0 {
		w.plain.WriteByte('\'')
		return j + 1
	}
	w.addQuoted(w.s[j+1:j+1+k], '\'')
	return j + k + 2
}

func (w *wordScan) double(j int) int {
	end, content, ok := doubleQuoted(w.s, j+1)
	if !ok {
		w.plain.WriteByte('"')
		return j + 1
	}
	w.addQuoted(content, '"')
	return end
}

func firstQuoted(pieces []qPiece) int {
	for i, p := range pieces {
		if p.quoted {
			return i
		}
	}
	return -1
}

func writePieces(out *strings.Builder, pieces []qPiece) {
	for _, p := range pieces {
		out.WriteString(p.text)
	}
}

func standsAlone(s string, start int, pieces []qPiece) bool {
	return len(pieces) == 1 && (pieces[0].kind == '\'' || pieces[0].kind == '"') &&
		!qHasSpace(pieces[0].text) && s[start] == pieces[0].kind
}

func splitPieces(pieces []qPiece, first int) (prefix, rest string, unit bool) {
	var pre, post strings.Builder
	for i, p := range pieces {
		if i < first {
			pre.WriteString(p.text)
			continue
		}
		post.WriteString(p.text)
		if p.quoted && qHasSpace(p.text) {
			unit = true
		}
	}
	return pre.String(), post.String(), unit
}

func requote(kind byte, norm string) byte {
	q := kind
	if q == '$' {
		q = '\''
	}
	if strings.IndexByte(norm, q) >= 0 {
		if q == '\'' && !strings.ContainsAny(norm, "\"\\$`") {
			q = '"'
		} else if q == '"' {
			q = '\''
		}
	}
	return q
}

func doubleQuoted(s string, from int) (end int, content string, ok bool) {
	var b strings.Builder
	for i := from; i < len(s); i++ {
		switch c := s[i]; {
		case c == '"':
			return i + 1, b.String(), true
		case c == '\\' && i+1 < len(s):
			switch d := s[i+1]; d {
			case '"', '\\', '$', '`':
				b.WriteByte(d)
				i++
			case '\n':
				i++
			default:
				b.WriteByte(c)
			}
		default:
			b.WriteByte(c)
		}
	}
	return 0, "", false
}

var ansiSimple = map[byte]byte{
	'a': 7, 'b': 8, 'e': 27, 'E': 27, 'f': 12, 'n': '\n', 'r': '\r', 't': '\t', 'v': 11,
	'\\': '\\', '\'': '\'', '"': '"', '?': '?',
}

func ansiCString(s string, from int) (end int, decoded string, ok bool) {
	var b strings.Builder
	for i := from; i < len(s); i++ {
		c := s[i]
		if c == '\'' {
			return i + 1, b.String(), true
		}
		if c != '\\' || i+1 >= len(s) {
			b.WriteByte(c)
			continue
		}
		i = ansiEscape(&b, s, i+1)
	}
	return 0, "", false
}

func ansiEscape(b *strings.Builder, s string, i int) int {
	d := s[i]
	if v, ok := ansiSimple[d]; ok {
		b.WriteByte(v)
		return i
	}
	switch {
	case d >= '0' && d <= '7':
		return ansiOctal(b, s, i)
	case d == 'x' || d == 'u' || d == 'U':
		return ansiHex(b, s, i)
	}
	b.WriteByte('\\')
	b.WriteByte(d)
	return i
}

func ansiOctal(b *strings.Builder, s string, i int) int {
	v, k := int(s[i]-'0'), 1
	for k < 3 && i+1 < len(s) && s[i+1] >= '0' && s[i+1] <= '7' {
		i++
		v = v*8 + int(s[i]-'0')
		k++
	}
	b.WriteByte(byte(v))
	return i
}

func ansiHex(b *strings.Builder, s string, i int) int {
	d := s[i]
	width := map[byte]int{'x': 2, 'u': 4, 'U': 8}[d]
	k := 0
	for k < width && i+1+k < len(s) && isHexByte(s[i+1+k]) {
		k++
	}
	if k == 0 {
		b.WriteByte('\\')
		b.WriteByte(d)
		return i
	}
	v, _ := strconv.ParseUint(s[i+1:i+1+k], 16, 32)
	if d == 'x' {
		b.WriteByte(byte(v))
	} else if utf8.ValidRune(rune(v)) {
		b.WriteRune(rune(v))
	}
	return i + k
}

func isHexByte(c byte) bool {
	return (c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')
}

func keepsHeredocBodies(stripped string, bodies []string) bool {
	return hasSedWordDequoted(stripped) || writesThenRuns(stripped, bodies)
}

func anyDequoted(s string, pred func(string) bool) bool {
	if pred(s) {
		return true
	}
	for _, c := range [...]string{stripWordQuotes(s), stripWordQuotesRaw(s)} {
		if c != s && pred(c) {
			return true
		}
	}
	return false
}

func hasSedWordDequoted(s string) bool {
	return anyDequoted(s, hasSedWordFold)
}

func hasShellWordDequoted(s string) bool {
	return anyDequoted(s, hasShellWord)
}

type shTok struct {
	text string
	op   bool
}

func shellTokens(s string) []shTok {
	return shellTokensDepth(s, 0)
}

func shellTokensDepth(s string, depth int) []shTok {
	var toks, nested []shTok
	for i := 0; i < len(s); {
		c := s[i]
		if c == ' ' || c == '\t' || c == '\r' {
			i++
			continue
		}
		if c == '`' || c == '\n' || qIsBreak(c) {
			n := operatorLen(s, i)
			toks = append(toks, shTok{text: s[i : i+n], op: true})
			i += n
			continue
		}
		var w []shTok
		var sub []shTok
		w, sub, i = wordTokens(s, i, depth)
		toks = append(toks, w...)
		nested = append(nested, sub...)
	}
	if len(nested) > 0 {
		sep := shTok{text: ";", op: true}
		toks = append(toks, sep)
		toks = append(toks, nested...)
		toks = append(toks, sep)
	}
	return toks
}

func wordTokens(s string, i, depth int) (word, nested []shTok, next int) {
	pieces, j := scanWordUntil(s, i, true)
	var b strings.Builder
	writePieces(&b, pieces)
	if w := b.String(); w != "$" || j >= len(s) || s[j] != '(' {
		word = []shTok{{text: w}}
	}
	if depth < maxQuoteDepth {
		nested = substTokens(pieces, depth)
	}
	return word, nested, max(j, i+1)
}

func substTokens(pieces []qPiece, depth int) []shTok {
	var out []shTok
	for _, p := range pieces {
		if p.kind != '"' || !(strings.Contains(p.text, "$(") || strings.Contains(p.text, "`")) {
			continue
		}
		sep := shTok{text: ";", op: true}
		group := shellTokensDepth(p.text, depth+1)
		markArgOpener(group)
		out = append(out, sep)
		out = append(out, group...)
		out = append(out, sep)
	}
	return out
}

const argOpenMark = "\x00"

func markArgOpener(group []shTok) {
	for k := range group {
		if group[k].op && (group[k].text == "(" || group[k].text == "`") {
			group[k].text = argOpenMark + group[k].text
			return
		}
	}
}

var shellOps = []string{
	"<<<", "<<-", "&>>", ">>", ">|", ">&", "&>", "&&", "||", "|&", "<<",
	";", "\n", "(", ")", "&", "|", ">", "<", "`",
}

func operatorLen(s string, i int) int {
	for _, op := range shellOps {
		if strings.HasPrefix(s[i:], op) {
			return len(op)
		}
	}
	return 1
}

func redirKind(op string) byte {
	switch {
	case strings.HasPrefix(op, ">") || strings.HasPrefix(op, "&>"):
		return 'w'
	case op == "<":
		return 'r'
	case strings.HasPrefix(op, "<"):
		return 'h'
	}
	return 0
}

func isSepOp(op string) bool {
	switch op {
	case ";", "\n", "(", ")", "&", "&&", "|", "||", "|&", "`":
		return true
	}
	return false
}

func pathBase(p string) string {
	return p[strings.LastIndexByte(p, '/')+1:]
}

func fileKey(p string) string {
	return strings.ToLower(pathBase(p))
}

type simpleCmd struct {
	words []string
	reads []string
	sep   string
	subst bool
}

func splitCommands(toks []shTok) (cmds []simpleCmd, written []string) {
	var cur simpleCmd
	redir := byte(0)
	for _, t := range toks {
		switch {
		case t.op:
			op, isArg := strings.CutPrefix(t.text, argOpenMark)
			if isSepOp(op) {
				next := simpleCmd{subst: opensCommandSubst(op, isArg, cur, redir)}
				cur.sep = op
				cmds, cur = append(cmds, cur), next
			}
			redir = redirKind(op)
		case redir == 'w':
			written, redir = append(written, fileKey(t.text)), 0
		case redir == 'r':
			cur.reads, redir = append(cur.reads, t.text), 0
		case redir == 'h':
			redir = 0
		default:
			cur.words = append(cur.words, t.text)
		}
	}
	return append(cmds, cur), written
}

func opensCommandSubst(op string, isArg bool, cur simpleCmd, redir byte) bool {
	if isArg || (op != "(" && op != "`") {
		return false
	}
	return redir == 'r' || commandStart(cur.words) >= len(cur.words)
}

var teeWords = map[string]bool{"tee": true, "sponge": true}

func teeTargets(cmd []string) []string {
	var out []string
	for k, w := range cmd {
		if of, ok := strings.CutPrefix(w, "of="); ok {
			out = append(out, fileKey(of))
		}
		if !teeWords[pathBase(w)] {
			continue
		}
		for _, a := range cmd[k+1:] {
			if !strings.HasPrefix(a, "-") {
				out = append(out, fileKey(a))
			}
		}
	}
	return out
}

var runnerWords = map[string]bool{
	".": true, "source": true, "exec": true, "sudo": true, "doas": true, "env": true,
	"nohup": true, "command": true, "builtin": true, "time": true, "nice": true,
	"setsid": true, "xargs": true, "timeout": true, "stdbuf": true, "busybox": true,
	"watch": true, "taskset": true, "strace": true, "ltrace": true, "flock": true,
	"script": true, "coproc": true, "ionice": true, "chrt": true, "unbuffer": true,
	"firejail": true, "systemd-run": true, "chroot": true, "runuser": true,
	"setpriv": true, "prlimit": true, "valgrind": true, "parallel": true,
}

var readOnlyWords = map[string]bool{
	"cat": true, "less": true, "more": true, "head": true, "tail": true, "ls": true,
	"stat": true, "file": true, "wc": true, "grep": true, "rg": true, "diff": true,
	"chmod": true, "chown": true, "rm": true, "git": true, "echo": true, "printf": true,
	"test": true, "[": true, "[[": true, "tee": true, "cp": true, "mv": true, "ln": true,
	"install": true, "touch": true, "cd": true, "sponge": true,
}

var gitSafeSubcommands = map[string]bool{
	"add": true, "status": true, "diff": true, "log": true, "show": true, "commit": true,
	"rm": true, "mv": true, "ls-files": true, "blame": true,
}

func readOnlyCmd(words []string) bool {
	head := pathBase(words[0])
	switch {
	case !readOnlyWords[head]:
		return false
	case head == "git":
		return gitReadOnly(words[1:])
	case head == "rg":
		return rgReadOnly(words[1:])
	}
	return true
}

func rgReadOnly(args []string) bool {
	for _, a := range args {
		if strings.HasPrefix(a, "--pre") || strings.HasPrefix(a, "--hostname-bin") {
			return false
		}
	}
	return true
}

func gitReadOnly(args []string) bool {
	sub := ""
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "-c" || strings.HasPrefix(a, "--config-env"):
			return false
		case a == "-C":
			i++
		case sub == "" && !strings.HasPrefix(a, "-"):
			sub = a
		}
	}
	return gitSafeSubcommands[sub]
}

var copyWords = map[string]bool{"cp": true, "mv": true, "ln": true, "install": true}

var reservedWords = map[string]bool{
	"if": true, "then": true, "elif": true, "else": true, "do": true, "while": true,
	"until": true, "!": true, "{": true, "}": true, "time": true, "coproc": true,
}

const maxNestedWords = 4

const assignNameChars = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789_"

func isAssignWord(w string) bool {
	k := strings.IndexByte(w, '=')
	return k > 0 && !strings.ContainsRune("0123456789", rune(w[0])) &&
		strings.Trim(w[:k], assignNameChars) == ""
}

func commandStart(cmd []string) int {
	for i, w := range cmd {
		if !isAssignWord(w) && !reservedWords[w] {
			return i
		}
	}
	return len(cmd)
}

func isDynamicWord(w string) bool {
	return strings.ContainsAny(w, "$*?[`")
}

const globBudget = 4096

type fileSet struct {
	names  map[string]bool
	budget int
}

func (f *fileSet) exact(w string) bool {
	return f.names[fileKey(w)]
}

func (f *fileSet) glob(pattern, name string) bool {
	f.budget--
	if f.budget < 0 {
		return true
	}
	ok, err := path.Match(pattern, name)
	return ok || err != nil
}

func (f *fileSet) matches(w string) bool {
	b := fileKey(w)
	if b == "" {
		return false
	}
	if f.names[b] {
		return true
	}
	if !strings.ContainsAny(b, "*?[") {
		return false
	}
	for t := range f.names {
		if f.glob(b, t) {
			return true
		}
	}
	return false
}

func runsFile(c simpleCmd, set *fileSet, depth int) bool {
	h := commandStart(c.words)
	if h >= len(c.words) {
		return c.subst && slices.ContainsFunc(c.reads, set.matches)
	}
	if headNamesFile(c.words, h, set) {
		return true
	}
	if !c.subst && readOnlyCmd(c.words[h:]) {
		return false
	}
	return runsWords(c, h, set, depth)
}

func headNamesFile(words []string, h int, set *fileSet) bool {
	return set.exact(words[h]) || slices.ContainsFunc(words[:h], func(w string) bool {
		return isAssignWord(w) && slices.ContainsFunc(strings.Fields(w[strings.IndexByte(w, '=')+1:]), set.matches)
	})
}

func runsWords(c simpleCmd, h int, set *fileSet, depth int) bool {
	head := pathBase(c.words[h])
	runner := runnerWords[head] || slices.Contains(shellWords, head)
	for i, w := range c.words[h:] {
		if runsWord(w, set, depth, i == 0 || runner) {
			return true
		}
	}
	return slices.ContainsFunc(c.reads, func(w string) bool {
		return runsWord(w, set, depth, runner)
	})
}

func runsWord(w string, set *fileSet, depth int, dynamic bool) bool {
	if set.matches(w) || (dynamic && isDynamicWord(w)) {
		return true
	}
	if depth >= maxNestedWords || !qHasSpace(w) {
		return false
	}
	cmds, _ := splitCommands(shellTokens(w))
	for _, c := range cmds {
		if runsFile(c, set, depth+1) {
			return true
		}
	}
	return false
}

func hasRunnableCommand(c simpleCmd) bool {
	h := commandStart(c.words)
	return h < len(c.words) && (c.subst || !readOnlyCmd(c.words[h:]))
}

func pipesFile(cmds []simpleCmd, i int, set *fileSet) bool {
	c := cmds[i]
	h := commandStart(c.words)
	if (c.sep != "|" && c.sep != "|&") || h >= len(c.words) || !readOnlyCmd(c.words[h:]) {
		return false
	}
	named := func(w string) bool { return set.matches(w) || isDynamicWord(w) }
	if !slices.ContainsFunc(c.words[h:], named) && !slices.ContainsFunc(c.reads, named) {
		return false
	}
	for _, n := range cmds[i+1:] {
		if commandStart(n.words) < len(n.words) {
			return hasRunnableCommand(n)
		}
	}
	return false
}

func nonFlagWords(words []string) []string {
	var out []string
	for _, w := range words {
		if !strings.HasPrefix(w, "-") || w == "-" {
			out = append(out, w)
		}
	}
	return out
}

func copyArgs(cmd []string) (srcs []string, dest string) {
	h := commandStart(cmd)
	if h >= len(cmd) || !copyWords[pathBase(cmd[h])] {
		return nil, ""
	}
	args := nonFlagWords(cmd[h+1:])
	if len(args) < 2 || strings.HasSuffix(args[len(args)-1], "/") {
		return nil, ""
	}
	dest = fileKey(args[len(args)-1])
	if dest == "." || dest == ".." {
		return nil, ""
	}
	return args[:len(args)-1], dest
}

type globEdge struct{ pattern, dest string }

type copyGraph struct {
	exact  map[string][]string
	globs  []globEdge
	always []string
}

func (g *copyGraph) addEdge(src, dest string) {
	k := fileKey(src)
	switch {
	case strings.ContainsAny(k, "$`"):
		g.always = append(g.always, dest)
	case strings.ContainsAny(k, "*?["):
		g.globs = append(g.globs, globEdge{k, dest})
	default:
		g.exact[k] = append(g.exact[k], dest)
	}
}

func buildCopyGraph(cmds []simpleCmd) *copyGraph {
	g := &copyGraph{exact: map[string][]string{}}
	for _, c := range cmds {
		srcs, dest := copyArgs(c.words)
		for _, s := range srcs {
			g.addEdge(s, dest)
		}
	}
	return g
}

func addCopies(cmds []simpleCmd, set *fileSet) {
	g := buildCopyGraph(cmds)
	queue := make([]string, 0, len(set.names))
	for t := range set.names {
		queue = append(queue, t)
	}
	add := func(d string) {
		if !set.names[d] {
			set.names[d] = true
			queue = append(queue, d)
		}
	}
	for _, d := range g.always {
		add(d)
	}
	for len(queue) > 0 {
		t := queue[len(queue)-1]
		queue = queue[:len(queue)-1]
		for _, d := range g.exact[t] {
			add(d)
		}
		g.addGlobCopies(t, set, add)
	}
}

func (g *copyGraph) addGlobCopies(t string, set *fileSet, add func(string)) {
	for _, e := range g.globs {
		if set.glob(e.pattern, t) {
			add(e.dest)
		}
	}
	if set.budget < 0 {
		for _, e := range g.globs {
			add(e.dest)
		}
		g.globs = nil
	}
}

var stdinSources = []string{"/dev/stdin", "/dev/fd/0", "/proc/self/fd/0", "-"}

func stdinCopyTargets(cmd []string) []string {
	srcs, dest := copyArgs(cmd)
	if dest != "" && slices.ContainsFunc(srcs, func(s string) bool { return slices.Contains(stdinSources, s) }) {
		return []string{dest}
	}
	return nil
}

func writesThenRuns(text string, bodies []string) bool {
	cmds, written := splitCommands(shellTokens(text))
	for _, c := range cmds {
		written = append(written, teeTargets(c.words)...)
		written = append(written, stdinCopyTargets(c.words)...)
	}
	set, dynamic := newWrittenSet(written)
	if len(set.names) == 0 {
		return false
	}
	if dynamic && slices.ContainsFunc(cmds, hasRunnableCommand) {
		return true
	}
	for _, b := range bodies {
		bodyCmds, _ := splitCommands(shellTokens(b))
		cmds = append(cmds, bodyCmds...)
	}
	addCopies(cmds, set)
	for i, c := range cmds {
		if runsFile(c, set, 0) || pipesFile(cmds, i, set) {
			return true
		}
	}
	return false
}

func newWrittenSet(written []string) (set *fileSet, dynamic bool) {
	set = &fileSet{names: make(map[string]bool, len(written)), budget: globBudget}
	for _, w := range written {
		dynamic = dynamic || isDynamicWord(w)
		if w != "" && w != "." && w != ".." {
			set.names[w] = true
		}
	}
	return set, dynamic
}
