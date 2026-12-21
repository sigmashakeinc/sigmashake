package goengine

import (
	"os"
	"strings"
	"sync"
)

func psShellTool(tool string) bool {
	switch strings.ToLower(tool) {
	case "powershell", "pwsh":
		return true
	}
	return false
}

func psUnescape(tool, cmd string) string {
	if strings.IndexByte(cmd, '`') < 0 || !psShellTool(tool) {
		return cmd
	}
	b := make([]byte, 0, len(cmd))
	for i := 0; i < len(cmd); i++ {
		if cmd[i] != '`' {
			b = append(b, cmd[i])
			continue
		}
		if i+1 >= len(cmd) {
			break
		}
		b, i = psEscaped(b, cmd, i+1)
	}
	return string(b)
}

func psEscaped(b []byte, cmd string, i int) ([]byte, int) {
	switch cmd[i] {
	case '\r':
		if i+1 < len(cmd) && cmd[i+1] == '\n' {
			i++
		}
		return append(b, ' '), i
	case '\n':
		return append(b, ' '), i
	case '`':
		return b, i
	}
	return append(b, cmd[i]), i
}

func cdCoarseBlocks(tool, cmd, cwd string) bool {
	if !isShellTool(tool) {
		return false
	}
	_, home := payloadCwdDataHomeRel(cwd)
	if !home && !coarseMayCd(cmd) {
		return false
	}
	ps := psShellTool(tool)
	for _, t := range coarseTexts(cmd, ps) {
		if coarseScan(coarseSplit(t, ps), home) {
			return true
		}
	}
	return false
}

func coarseSpentBlocks(s string, ps bool) bool {
	for _, t := range coarseTexts(s, ps) {
		cmds := coarseSplit(t, ps)
		if coarseAnyCmd(cmds, coarseCmd.spentVerb) && coarseAnyCmd(cmds, coarseCmd.spentTarget) {
			return true
		}
	}
	return false
}

func coarseAnyCmd(cmds []coarseCmd, test func(coarseCmd) bool) bool {
	for _, c := range cmds {
		if test(c) {
			return true
		}
	}
	return false
}

func (c coarseCmd) spentVerb() bool {
	if len(c.redirs) > 0 {
		return true
	}
	for _, w := range c.words {
		if w == "-delete" || coarseWriteVerb(progBase(w)) {
			return true
		}
	}
	return false
}

func (c coarseCmd) spentTarget() bool {
	for _, w := range c.words {
		if coarseSpentTarget(w) {
			return true
		}
	}
	for _, w := range c.redirs {
		if coarseSpentTarget(w) {
			return true
		}
	}
	return false
}

func coarseSpentTarget(w string) bool {
	return coarseOperand(w, coarseProtectedName) || coarseOperand(w, coarseBulkWord) ||
		coarseOperand(w, coarseNamesHome) || (strings.ContainsAny(w, "*?[") && coarseGlobHome(w))
}

func coarseMayCd(cmd string) bool {
	if coarseVerbLetters(cmd) || coarseChdirLetters(cmd) {
		return true
	}
	return strings.ContainsAny(cmd, "$`") && coarseVerbLetters(coarseStripAttached(cmd, false))
}

func coarseChdirLetters(s string) bool {
	l := strings.ToLower(s)
	if strings.IndexByte(l, '-') < 0 {
		return false
	}
	for _, p := range [...]string{"env", "sudo", "pwsh", "powershell", "start-process", "saps"} {
		if strings.Contains(l, p) {
			return true
		}
	}
	return false
}

func coarseVerbLetters(s string) bool {
	if strings.ContainsAny(s, "\\'\"`$") {
		s = strings.Map(func(r rune) rune {
			if r == '\\' || r == '\'' || r == '"' || r == '`' || r == '$' {
				return -1
			}
			return r
		}, s)
	}
	return cdVerbInText(s)
}

func coarseTexts(cmd string, ps bool) []string {
	cmd = coarseIFS(cmd)
	if strings.IndexByte(cmd, '=') >= 0 {
		cmd = resolveLineVarWords(cmd)
	}
	srcs := []string{cmd}
	if strings.ContainsAny(cmd, "$`") {
		if s := coarseStripAttached(cmd, ps); s != cmd {
			srcs = append(srcs, s)
		}
	}
	out := make([]string, 0, 2*len(srcs))
	for _, s := range srcs {
		a := coarseNorm(coarseDropQuotes(foldPath(s)))
		out = append(out, a)
		if ps {
			continue
		}
		if b := coarseNorm(foldPath(coarseDropQuotes(coarseDropEscapes(s)))); b != a {
			out = append(out, b)
		}
	}
	return out
}

func coarseIFS(s string) string {
	if strings.IndexByte(s, '$') < 0 {
		return s
	}
	var b []byte
	last := 0
	for i := 0; i < len(s); i++ {
		if s[i] != '$' {
			continue
		}
		n := coarseIFSLen(s[i:])
		if n == 0 {
			continue
		}
		b = append(append(b, s[last:i]...), ' ')
		last = i + n
		i = last - 1
	}
	if last == 0 {
		return s
	}
	return string(append(b, s[last:]...))
}

func coarseIFSLen(s string) int {
	if len(s) >= 6 && strings.EqualFold(s[:6], "${ifs}") {
		return 6
	}
	if len(s) >= 4 && strings.EqualFold(s[:4], "$ifs") && (len(s) == 4 || !isIdentChar(s[4])) {
		return 4
	}
	return 0
}

var coarsePwdForms = strings.NewReplacer("$(pwd)", "$pwd", "${pwd}", "$pwd", "`pwd`", "$pwd", "~+", "$pwd")

func coarseNorm(s string) string {
	if !strings.ContainsAny(s, "$`~") {
		return s
	}
	return coarsePwdForms.Replace(s)
}

func coarseStripAttached(s string, ps bool) string {
	var b []byte
	last := 0
	var m coarseMatches
	for i := 0; i < len(s); {
		var n int
		if s[i] == '$' && i+1 < len(s) && (s[i+1] == '(' || s[i+1] == '{') {
			n = m.span(s, i)
		} else {
			n = coarseExpansionLen(s[i:], ps)
		}
		if n == 0 {
			i++
			continue
		}
		if coarseTouches(s, i, i+n) {
			b = append(b, s[last:i]...)
			last = i + n
		}
		i += n
	}
	if last == 0 {
		return s
	}
	return string(append(b, s[last:]...))
}

func coarseTouches(s string, from, to int) bool {
	for from > 0 && (s[from-1] == '"' || s[from-1] == '\'') {
		from--
	}
	for to < len(s) && (s[to] == '"' || s[to] == '\'') {
		to++
	}
	return (from > 0 && !coarseBreakByte(s[from-1])) || (to < len(s) && !coarseBreakByte(s[to]))
}

func coarseBreakByte(c byte) bool {
	switch c {
	case ' ', '\t', '\r', '\n', ';', '&', '|', '(', ')', '<', '>':
		return true
	}
	return false
}

func coarseExpansionLen(s string, ps bool) int {
	if s[0] == '`' {
		if i := strings.IndexByte(s[1:], '`'); i >= 0 && !ps {
			return i + 2
		}
		return 0
	}
	if s[0] != '$' || len(s) < 2 {
		return 0
	}
	return coarseDollarLen(s)
}

func coarseDollarLen(s string) int {
	c := s[1]
	switch {
	case c == '{':
		return coarseBalanced(s, 1, '{', '}')
	case c == '(':
		return coarseBalanced(s, 1, '(', ')')
	case c >= '0' && c <= '9', c == '@', c == '*':
		return 2
	case !isIdentChar(c):
		return 0
	}
	n := 1
	for n < len(s) && isIdentChar(s[n]) {
		n++
	}
	return n
}

func coarseBalanced(s string, at int, open, closeB byte) int {
	depth := 0
	for i := at; i < len(s); i++ {
		switch s[i] {
		case open:
			depth++
		case closeB:
			if depth--; depth == 0 {
				return i + 1
			}
		}
	}
	return 0
}

func coarseDropQuotes(s string) string {
	if !strings.ContainsAny(s, `'"`) {
		return s
	}
	b := make([]byte, 0, len(s))
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c == '\'' || c == '"':
		case c == '$' && i+1 < len(s) && (s[i+1] == '\'' || s[i+1] == '"'):
		default:
			b = append(b, c)
		}
	}
	return string(b)
}

func coarseDropEscapes(s string) string {
	if strings.IndexByte(s, '\\') < 0 {
		return s
	}
	b := make([]byte, 0, len(s))
	for i := 0; i < len(s); i++ {
		if s[i] != '\\' || i+1 >= len(s) {
			b = append(b, s[i])
			continue
		}
		i++
		if s[i] != '\n' {
			b = append(b, s[i])
		}
	}
	return string(b)
}

type coarseCmd struct {
	words  []string
	redirs []string
	unres  bool
	piped  bool
}

func (c *coarseCmd) add(t string) {
	alts := []string{t}
	if strings.IndexByte(t, '{') >= 0 && strings.IndexByte(t, '}') >= 0 {
		var cut bool
		if alts, cut = expandBracesT(t, 0); cut {
			c.unres = true
		}
	}
	for _, a := range alts {
		c.words = append(c.words, a)
		if strings.IndexByte(a, ',') >= 0 {
			for part := range strings.SplitSeq(a, ",") {
				c.words = append(c.words, part)
			}
		}
	}
}

type coarseLexer struct {
	cmds  []coarseCmd
	cur   coarseCmd
	s     string
	ws    int
	we    int
	ps    bool
	last  byte
	redir bool
	pipe  bool
}

func coarseSplit(s string, ps bool) []coarseCmd {
	lx := coarseLexer{ps: ps, s: s}
	for i := 0; i < len(s); i++ {
		lx.step(i, s[i])
		lx.last = s[i]
	}
	lx.end()
	return lx.cmds
}

func (lx *coarseLexer) push(i int) {
	if lx.ws == lx.we {
		lx.ws = i
	}
	lx.we = i + 1
}

func (lx *coarseLexer) step(i int, c byte) {
	switch c {
	case ' ', '\t', '\r':
		lx.word()
	case '\n', ';', '&', ')':
		lx.end()
	case '|':
		lx.end()
		lx.pipe = lx.last != '|'
	case '>', '<':
		if lx.we > lx.ws && coarseDigits(lx.s[lx.ws:lx.we]) {
			lx.ws, lx.we = 0, 0
		}
		lx.word()
		lx.redir = true
	case '(':
		lx.open()
	case '`':
		if lx.ps {
			lx.push(i)
		} else {
			lx.open()
		}
	default:
		lx.push(i)
	}
}

func coarseDigits(b string) bool {
	for i := 0; i < len(b); i++ {
		if b[i] < '0' || b[i] > '9' {
			return false
		}
	}
	return true
}

func (lx *coarseLexer) word() {
	if lx.we == lx.ws {
		return
	}
	w := lx.s[lx.ws:lx.we]
	if lx.redir {
		lx.redir = false
		lx.cur.redirs = append(lx.cur.redirs, w)
	} else {
		lx.cur.add(w)
	}
	lx.ws, lx.we = 0, 0
}

func (lx *coarseLexer) end() {
	lx.word()
	lx.redir = false
	if len(lx.cur.words) > 0 || len(lx.cur.redirs) > 0 {
		lx.cur.piped = lx.pipe
		lx.pipe = false
		lx.cmds = append(lx.cmds, lx.cur)
	}
	lx.cur = coarseCmd{}
}

func (lx *coarseLexer) open() {
	if lx.we > lx.ws && lx.s[lx.we-1] == '$' {
		lx.we--
	}
	lx.word()
	if len(lx.cur.words) > 0 {
		lx.cur.unres = true
	}
	lx.end()
}

func coarseScan(cmds []coarseCmd, armed bool) bool {
	home := false
	for _, c := range cmds {
		opt := c.chdirOption()
		home = home || c.assignsRisk("home", "userprofile")
		if (armed || opt) && c.hitsProtected() {
			return true
		}
		armed = armed || opt || c.armsCd() || (home && c.cdReadsHome())
	}
	return false
}

func (c coarseCmd) cdReadsHome() bool {
	k := c.verbIndex()
	if k < 0 {
		return false
	}
	ops := 0
	for _, w := range c.words[k+1:] {
		if w != "-" && strings.HasPrefix(w, "-") {
			continue
		}
		if ops++; coarseHomeWord(w) {
			return true
		}
	}
	return ops == 0
}

func coarseHomeWord(w string) bool {
	head, _, _ := strings.Cut(w, "/")
	return inSet(head, "~", "$home", "${home}", "$env:home", "$env:userprofile")
}

func (c coarseCmd) verbIndex() int {
	i := 0
	for i < len(c.words) && isAssignment(c.words[i]) {
		i++
	}
	if i >= len(c.words) {
		return -1
	}
	if coarseCdWord(c.words[i]) {
		return i
	}
	if !coarseWrapper(progBase(c.words[i])) {
		return -1
	}
	for k := i + 1; k < len(c.words) && k < i+9; k++ {
		if coarseCdWord(c.words[k]) {
			return k
		}
	}
	return -1
}

func coarseCdWord(w string) bool { return isCdVerb(progBase(w)) }

func coarseWrapper(b string) bool {
	return isWrapper(b) || isShellProg(b) || isKeyword(b) || isBusyboxProg(b) || inSet(b, "ash", "hush") ||
		inSet(b, "&", ".", "eval", "iex", "invoke-expression", "invoke-command", "icm", "call")
}

func (c coarseCmd) armsCd() bool {
	if c.cdVariableArms() {
		return true
	}
	k := c.verbIndex()
	if k < 0 {
		return false
	}
	if c.unres {
		return true
	}
	for _, w := range c.words[k+1:] {
		if coarseOperand(w, coarseTargetRisk) {
			return true
		}
	}
	return false
}

func (c coarseCmd) cdVariableArms() bool { return c.assignsRisk("cdpath", "oldpwd") }

func (c coarseCmd) assignment(i int) (name, val string, ok bool) {
	w := c.words[i]
	if n, v, cut := strings.Cut(w, "="); cut {
		return strings.TrimSuffix(strings.TrimPrefix(n, "$env:"), "+"), v, true
	}
	if i+2 < len(c.words) && (c.words[i+1] == "=" || c.words[i+1] == "+=") {
		return strings.TrimPrefix(w, "$env:"), c.words[i+2], true
	}
	return "", "", false
}

func (c coarseCmd) assignsRisk(names ...string) bool {
	for i := range c.words {
		name, val, ok := c.assignment(i)
		if !ok || !inSet(name, names...) {
			continue
		}
		if coarseTargetRisk(val) {
			return true
		}
		for _, p := range strings.FieldsFunc(val, func(r rune) bool { return r == ':' || r == ';' }) {
			if coarseTargetRisk(p) {
				return true
			}
		}
	}
	return false
}

func (c coarseCmd) progCands() []int {
	var out []int
	i := 0
	for depth := 0; depth < 4; depth++ {
		for i < len(c.words) && isAssignment(c.words[i]) {
			i++
		}
		if i >= len(c.words) {
			break
		}
		out = append(out, i)
		b := progBase(c.words[i])
		if !coarseWrapper(b) {
			break
		}
		j, opt := c.skipOptions(i+1, b, &out)
		if opt && j < len(c.words) {
			out = append(out, j)
			j++
		}
		i = j
	}
	return out
}

func (c coarseCmd) skipOptions(i int, b string, cands *[]int) (int, bool) {
	opt := false
	for i < len(c.words) && c.words[i] != "" && (c.words[i][0] == '-' || isAssignment(c.words[i])) {
		w := c.words[i]
		opt = opt || w[0] == '-'
		i++
		if w[0] == '-' && coarseValueOption(b, w) && i < len(c.words) {
			*cands = append(*cands, i)
			i++
		}
	}
	return i, opt
}

func coarseValueOption(b, w string) bool {
	if len(w) < 2 || strings.IndexByte(w, '=') >= 0 {
		return false
	}
	switch b {
	case "env":
		return coarseGetoptValue(w, "uc", "chdir", "unset")
	case "sudo":
		return coarseGetoptValue(w, "cdghprtu", "chdir", "user", "group")
	case "pwsh", "powershell":
		_, _, ok := coarsePsChdir(w)
		return ok && !strings.Contains(w, ":")
	}
	return false
}

func coarseGetoptValue(w, letters string, long ...string) bool {
	if w[1] != '-' {
		return strings.IndexByte(letters, w[len(w)-1]) >= 0
	}
	for _, l := range long {
		if len(w) > 2 && strings.HasPrefix(l, w[2:]) {
			return true
		}
	}
	return false
}

func (c coarseCmd) chdirOption() bool {
	cands := c.progCands()
	if len(cands) == 0 {
		return false
	}
	last := cands[len(cands)-1]
	for _, k := range cands {
		b := progBase(c.words[k])
		if !inSet(b, "env", "sudo", "pwsh", "powershell", "start-process", "saps") {
			continue
		}
		end := min(len(c.words), k+coarseChdirSpan)
		if k < last {
			end = min(end, last)
		}
		for j := k + 1; j < end; j++ {
			if c.chdirValueRisk(j, b) {
				return true
			}
		}
	}
	return false
}

const coarseChdirSpan = 12

func (c coarseCmd) chdirValueRisk(j int, b string) bool {
	val, has, ok := coarseChdirOpt(b, c.words[j])
	switch {
	case !ok:
		return false
	case has:
		return coarseTargetRisk(val)
	}
	return j+1 < len(c.words) && coarseTargetRisk(c.words[j+1])
}

func coarseChdirOpt(b, w string) (val string, has, ok bool) {
	if len(w) < 2 || w[0] != '-' {
		return "", false, false
	}
	switch b {
	case "env", "sudo":
		return coarseGetoptChdir(b, w)
	}
	return coarsePsChdir(w)
}

func coarseGetoptChdir(b, w string) (string, bool, bool) {
	if w[1] == '-' {
		name, v, eq := strings.Cut(w[2:], "=")
		return v, eq && v != "", name != "" && strings.HasPrefix("chdir", name)
	}
	letter := "c"
	if b == "sudo" {
		letter = "d"
	}
	i := strings.Index(w[1:], letter)
	if i < 0 {
		return "", false, false
	}
	v := w[i+2:]
	return v, v != "", true
}

func coarsePsChdir(w string) (string, bool, bool) {
	name, v, colon := strings.Cut(w[1:], ":")
	ok := name == "wd" || (len(name) >= 3 && strings.HasPrefix("workingdirectory", name))
	return v, colon && v != "", ok
}

func coarseOperand(w string, test func(string) bool) bool {
	if len(w) > 1 && w[0] == '-' {
		if i := strings.IndexAny(w, ":="); i >= 0 {
			return i+1 < len(w) && test(w[i+1:])
		}
		return test(w)
	}
	if i := strings.IndexByte(w, '='); i > 0 && i+1 < len(w) && test(w[i+1:]) {
		return true
	}
	return test(w)
}

func coarseTargetRisk(w string) bool {
	return coarseUnresolved(w) || coarseNamesHome(w)
}

func coarseUnresolved(w string) bool {
	switch w {
	case "$true", "$false", "$null":
		return false
	}
	first, rest, _ := strings.Cut(w, "/")
	if homeLikeVar(first) || first == "$pwd" || first == "${pwd}" {
		w = rest
	}
	if strings.ContainsAny(w, "$`(){}") || strings.HasPrefix(w, "@") || strings.Count(w, "%") >= 2 {
		return true
	}
	return strings.ContainsAny(w, "*?[") && coarseGlobHome(w)
}

func coarseGlobHome(w string) bool {
	for seg := range strings.SplitSeq(w, "/") {
		if dirIsDataHomeWDotGlob(seg) {
			return true
		}
	}
	return cdGlobIsDataHome(w)
}

func coarseNamesHome(w string) bool {
	t := strings.TrimRight(w, "/")
	if coarseHomeText(t) {
		return true
	}
	return coarseHomeText(canonPath(t, false))
}

func coarseHomeText(t string) bool {
	for seg := range strings.SplitSeq(t, "/") {
		if seg == ".sigmashake" {
			return true
		}
	}
	if os.Getenv("SIGMASHAKE_HOME") == "" {
		return false
	}
	for _, a := range foldedDataHomeAnchors() {
		a = strings.TrimRight(a, "/")
		for _, f := range []string{t, winLocalDriveForm(t), drivePosixAbs(winLocalDriveForm(t))} {
			if f == a || strings.HasPrefix(f, a+"/") {
				return true
			}
		}
	}
	return false
}

func (c coarseCmd) hitsProtected() bool {
	for _, w := range c.words {
		if coarseOperand(w, coarseProtectedName) {
			return true
		}
	}
	for _, w := range c.redirs {
		if coarseOperand(w, coarseProtectedName) || coarseOperand(w, coarseBulkWord) {
			return true
		}
	}
	return c.writesBulk()
}

var coarseDelVerbs = []string{"rm", "unlink", "rmdir", "del", "erase", "rd", "ri", "remove-item", "shred"}

var coarseArchiveVerbs = []string{
	"tar", "zip", "7z", "7za", "7zr", "gzip", "bzip2", "xz", "cpio", "pax", "compress-archive", "jar", "dd",
}

func coarseWriteVerb(b string) bool {
	return inSet(b, coarseDelVerbs...) || isMoveVerb(b) || isCopyVerb(b) || inSet(b, coarseArchiveVerbs...)
}

func (c coarseCmd) writer(cands []int) int {
	for _, k := range cands {
		b := progBase(c.words[k])
		if coarseWriteVerb(b) || (b == "find" && c.findActs(k)) {
			return k
		}
	}
	return -1
}

func (c coarseCmd) writesBulk() bool {
	cands := c.progCands()
	k := c.writer(cands)
	if k < 0 {
		return false
	}
	b := progBase(c.words[k])
	if inSet(b, coarseDelVerbs...) && (c.unres || c.stdinFed(cands, k)) {
		return true
	}
	if b == "find" && c.findNoStart(k) {
		return true
	}
	return c.bulkOperand(k, b)
}

func (c coarseCmd) bulkOperand(k int, b string) bool {
	prev := ""
	for _, w := range c.words[k+1:] {
		if coarseOperand(w, coarseBulkWord) && !(b == "tar" && prev == "-c") {
			return true
		}
		prev = w
	}
	return false
}

func (c coarseCmd) stdinFed(cands []int, k int) bool {
	for _, i := range cands {
		if i < k && progBase(c.words[i]) == "xargs" {
			return true
		}
	}
	if !c.piped {
		return false
	}
	for _, w := range c.words[k+1:] {
		if !strings.HasPrefix(w, "-") {
			return false
		}
	}
	return true
}

func (c coarseCmd) findNoStart(k int) bool {
	for _, w := range c.words[k+1:] {
		if inSet(w, "-h", "-l", "-p") {
			continue
		}
		return w == "!" || strings.HasPrefix(w, "-")
	}
	return true
}

func (c coarseCmd) findActs(k int) bool {
	for i := k + 1; i < len(c.words); i++ {
		w := c.words[i]
		if w == "-delete" {
			return true
		}
		if inSet(w, "-exec", "-execdir", "-ok", "-okdir") && i+1 < len(c.words) {
			b := progBase(c.words[i+1])
			if coarseWriteVerb(b) || coarseWrapper(b) {
				return true
			}
		}
	}
	return false
}

var coarseNameList = sync.OnceValue(func() []string {
	var out []string
	add := func(n string) {
		out = append(out, n)
		if strings.HasSuffix(n, ".db") {
			out = append(out, n+"-wal", n+"-shm", n+"-journal")
		}
	}
	for _, n := range protectedBareNames() {
		add(n)
	}
	for _, n := range tokenSecretNames {
		add(n)
	}
	return out
})

func coarseProtectedName(w string) bool {
	return coarseExactName(w) || (strings.ContainsAny(w, ":$ .~") && coarseExactName(canonPath(w, false)))
}

func coarseExactName(w string) bool {
	t := cleanDotDot(coarseCwdFold(w), false)
	for {
		if r, ok := strings.CutPrefix(t, "./"); ok {
			t = r
		} else if r, ok := strings.CutPrefix(t, "../"); ok {
			t = r
		} else if r, ok := strings.CutPrefix(t, "$pwd/"); ok {
			t = r
		} else {
			break
		}
	}
	t = strings.TrimRight(t, "/")
	for _, n := range coarseNameList() {
		if t == n || (strings.HasPrefix(t, n) && len(t) > len(n) && t[len(n)] == '/') {
			return true
		}
	}
	return false
}

func coarseBulkWord(w string) bool {
	t := strings.TrimRight(cleanDotDot(coarseCwdFold(w), false), "/")
	for {
		r := strings.TrimSuffix(strings.TrimSuffix(t, "/*"), "/.")
		if r == t {
			break
		}
		t = strings.TrimRight(r, "/")
	}
	switch t {
	case ".", "..", "*", ".*", "~", "$pwd":
		return true
	}
	if !strings.HasPrefix(t, "../") {
		return coarseMatchAll(t)
	}
	for seg := range strings.SplitSeq(t, "/") {
		if seg != ".." {
			return false
		}
	}
	return true
}

func coarseMatchAll(t string) bool {
	for seg := range strings.SplitSeq(t, "/") {
		if seg != "." && !coarseAllGlob(seg) {
			return false
		}
	}
	return true
}

func coarseAllGlob(seg string) bool {
	return strings.IndexByte(seg, '*') >= 0 &&
		strings.IndexFunc(seg, func(r rune) bool { return !strings.ContainsRune("*?.[]!^", r) }) < 0
}

func coarseCwdFold(w string) string {
	if rest, ok := coarseCwdHead(w); ok {
		return "$pwd" + rest
	}
	return w
}

func coarseCwdHead(w string) (string, bool) {
	for _, head := range [...]func(string) (string, bool){coarseBraceHead, coarsePsHead, coarseProcHead, coarseOldHead} {
		if r, ok := head(w); ok {
			return r, true
		}
	}
	return "", false
}

func coarseBraceHead(w string) (string, bool) {
	i := strings.IndexByte(w, '}')
	if !strings.HasPrefix(w, "${pwd") || i < 0 || (w[5] != '}' && strings.IndexByte(":%#/^,@-+=?", w[5]) < 0) {
		return "", false
	}
	return coarseHeadEnd(w[i+1:])
}

func coarsePsHead(w string) (string, bool) {
	r, ok := strings.CutPrefix(w, "$pwd.")
	if !ok {
		return "", false
	}
	if t, cut := strings.CutPrefix(r, "providerpath"); cut {
		return coarseHeadEnd(t)
	}
	t, _ := strings.CutPrefix(r, "path")
	return coarseHeadEnd(t)
}

func coarseProcHead(w string) (string, bool) {
	rest, ok := strings.CutPrefix(w, "/proc/")
	id, after, cut := strings.Cut(rest, "/")
	if !ok || !cut || id == "" {
		return "", false
	}
	if t, task := strings.CutPrefix(after, "task/"); task {
		_, after, cut = strings.Cut(t, "/")
		if !cut {
			return "", false
		}
	}
	r, ok := strings.CutPrefix(after, "cwd")
	if !ok {
		return "", false
	}
	return coarseHeadEnd(r)
}

func coarseOldHead(w string) (string, bool) {
	for _, h := range [...]string{"~-", "$oldpwd", "${oldpwd}"} {
		if r, ok := strings.CutPrefix(w, h); ok {
			if r2, n := coarseHeadEnd(r); n {
				return r2, true
			}
		}
	}
	r, ok := coarseTildeStack(w)
	if !ok {
		return "", false
	}
	return coarseHeadEnd(r)
}

func coarseTildeStack(w string) (string, bool) {
	if len(w) < 2 || w[0] != '~' {
		return "", false
	}
	i := 1
	if w[i] == '+' || w[i] == '-' {
		i++
	}
	j := i
	for j < len(w) && w[j] >= '0' && w[j] <= '9' {
		j++
	}
	return w[j:], j > i
}

func coarseHeadEnd(r string) (string, bool) {
	return r, r == "" || r[0] == '/'
}
