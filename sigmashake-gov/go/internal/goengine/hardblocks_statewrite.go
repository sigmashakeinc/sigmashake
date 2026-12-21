package goengine

import (
	"os"
	"path"
	"strings"
)

var stateWriteNames = []string{
	"mode-state.json",
	"bin/ssg",
}

var netAllowWriteNames = []string{
	"terminal/network-allow-all.json",
}

var switchWriteNames = []string{
	"terminal/switches.json",
	"terminal/accept.json",
	"terminal/disk-cleanup.json",
}

var streamLiveWriteNames = []string{
	"stream-live.json",
}

var protectedWriteNames = protectedBareNames()

func protectedBareNames() []string {
	out := make([]string, 0, len(protectedSuffixes))
	for _, s := range protectedSuffixes {
		out = append(out, strings.TrimSuffix(s, "/"))
	}
	return out
}

const StreamLiveWriteReason = "tamper protect: stream-live.json is write-protected; " +
	"only sigmashake-pitstop writes it"

const StateWriteReason = "tamper protect: mode-state.json and bin/ssg are write-protected; " +
	"change the mode with `ssg mode <on|soft|audit>`, update with `ssg update`"

const NetAllowWriteReason = "tamper protect: terminal/network-allow-all.json is write-protected; " +
	"turn the switch on or off with the Allow all domains control of the SS Terminal pane in the dashboard"

const SwitchWriteReason = "tamper protect: Only the human operator may change SS Terminal switches. " +
	"Use the SS Terminal dashboard."

type swCtx struct {
	names       []string
	needles     []string
	anchors     []string
	cwd         int
	subs        []string
	oldCwd      int
	stack       []int
	bare        bool
	links       bool
	hookCfg     bool
	link        bool
	exact       bool
	sedExec     bool
	plainQuotes bool
	line        string
	raw         string
	madeLinks   []string
	lineMemo    lineHitMemo
	texts       int
	nested      int
	nestedCap   bool
	toks        []swCmd
	toksFor     string
	cmdMemo     cmdMemo
	tool        string
}

func newSwCtx(names []string) *swCtx {
	return newSwCtxAnchors(names, foldedDataHomeAnchors())
}

func newSwCtxAnchors(names, folded []string) *swCtx {
	const stateDir = ".sigmashake/"
	c := &swCtx{names: names}
	all := swCtxNeedleText(names, folded, stateDir)
	c.needles = make([]string, 0, len(names)*(1+len(folded)))
	off := 0
	for _, n := range names {
		end := off + len(stateDir) + len(n)
		c.needles = append(c.needles, all[off:end])
		off = end
	}
	if len(folded) > 0 {
		c.anchors = make([]string, 0, len(folded))
	}
	for _, a := range folded {
		for _, n := range names {
			end := off + len(a) + len(n)
			c.needles = append(c.needles, all[off:end])
			off = end
		}
		c.anchors = append(c.anchors, strings.TrimRight(a, "/"))
	}
	return c
}

func swCtxNeedleTotal(names, folded []string, stateDir string) int {
	total := 0
	for _, n := range names {
		total += len(stateDir) + len(n)
	}
	for _, a := range folded {
		for _, n := range names {
			total += len(a) + len(n)
		}
	}
	return total
}

func swCtxNeedleText(names, folded []string, stateDir string) string {
	var text strings.Builder
	text.Grow(swCtxNeedleTotal(names, folded, stateDir))
	for _, n := range names {
		text.WriteString(stateDir)
		text.WriteString(n)
	}
	for _, a := range folded {
		for _, n := range names {
			text.WriteString(a)
			text.WriteString(n)
		}
	}
	return text.String()
}

func newSwCtxBare(names, folded []string) *swCtx {
	c := &swCtx{names: names, bare: true}
	if len(folded) > 0 {
		c.anchors = make([]string, 0, len(folded))
	}
	for _, a := range folded {
		c.anchors = append(c.anchors, strings.TrimRight(a, "/"))
	}
	return c
}

func mayNameStateWrite(folded string) bool {
	return mayNameStateWriteText(folded) || os.Getenv("SIGMASHAKE_HOME") != ""
}

func mayNameBareWrite(folded, raw string) bool {
	if strings.ContainsAny(raw, `\'"`) {
		u := foldPath(stripShellEscapes(raw))
		if cdVerbInText(u) && (mayNameStateWriteText(u) || strings.ContainsAny(u, bareSpecialBytes)) {
			return true
		}
	}
	return strings.ContainsAny(folded, bareSpecialBytes) && cdVerbInText(folded)
}

const bareSpecialBytes = "$`*?[("

func stripShellEscapes(s string) string {
	return strings.Map(func(r rune) rune {
		if r == '\'' || r == '"' || r == '\\' {
			return -1
		}
		return r
	}, s)
}

func unescapeBackslashes(s string) string {
	if strings.IndexByte(s, '\\') < 0 {
		return ""
	}
	b := make([]byte, 0, len(s))
	var q byte
	for i := 0; i < len(s); i++ {
		c := s[i]
		if q == 0 && c == '\\' && i+1 < len(s) && isEscapedNameByte(s[i+1]) {
			continue
		}
		q = nextQuote(q, c)
		b = append(b, c)
	}
	if len(b) == len(s) {
		return ""
	}
	return string(b)
}

func isEscapedNameByte(b byte) bool { return isNameByte(b) || b == '.' }

func nextQuote(q, c byte) byte {
	switch {
	case q != 0 && c == q:
		return 0
	case q == 0 && (c == '\'' || c == '"'):
		return c
	}
	return q
}

func mayNameStateWriteText(folded string) bool {
	return strings.Contains(folded, "mode-state.json") || strings.Contains(folded, "bin/ssg") ||
		strings.Contains(folded, "network-allow-all.json") || strings.Contains(folded, "stream-live.json") ||
		strings.Contains(folded, "switches.json") || strings.Contains(folded, "accept.json") ||
		strings.Contains(folded, "disk-cleanup.json") || strings.Contains(folded, ".sigmashake")
}

func newSwCtxExact(names []string) *swCtx {
	c := newSwCtx(names)
	c.exact = true
	return c
}

func (c *swCtx) fileHit(t string) bool {
	if c.hookCfg {
		return hookFileHit(t)
	}
	for _, n := range c.needles {
		if c.exact {
			if exactHit(t, n) {
				return true
			}
		} else if strings.Contains(t, n) {
			return true
		}
	}
	return false
}

func dirEnds(t, suffix string) bool {
	t = strings.TrimRight(t, "/")
	if !strings.HasSuffix(t, suffix) {
		return false
	}
	pre := t[:len(t)-len(suffix)]
	return pre == "" || strings.HasSuffix(pre, "/") || strings.HasSuffix(pre, "~") || strings.HasSuffix(pre, ":")
}

func (c *swCtx) homeDir(t string) bool {
	if dirEnds(t, ".sigmashake") {
		return true
	}
	t = strings.TrimRight(t, "/")
	for _, a := range c.anchors {
		if t == a {
			return true
		}
	}
	return false
}

func (c *swCtx) binDir(t string) bool {
	if dirEnds(t, ".sigmashake/bin") {
		return true
	}
	t = strings.TrimRight(t, "/")
	for _, a := range c.anchors {
		if t == a+"/bin" {
			return true
		}
	}
	return false
}

func (c *swCtx) termDir(t string) bool {
	if dirEnds(t, ".sigmashake/terminal") {
		return true
	}
	t = strings.TrimRight(t, "/")
	for _, a := range c.anchors {
		if t == a+"/terminal" {
			return true
		}
	}
	return false
}

func stripDotSlash(t string) string {
	for strings.HasPrefix(t, "./") {
		t = t[2:]
	}
	return t
}

var swCwdDirs = [...]string{1: "", 2: "bin/", 3: "terminal/"}

func (c *swCtx) hit(t string) bool {
	if c.fileHit(t) {
		return true
	}
	if len(c.madeLinks) > 0 && c.throughMadeLink(t) {
		return true
	}
	if c.hookCfg {
		return c.hookBareHit(t)
	}
	return c.hitCwd(t)
}

const cwdMaybeHome = 5

const cwdSubBase = 6

const cwdSubMax = 16

func (c *swCtx) cwdDir() (dir string, ok bool) {
	switch {
	case c.cwd == cwdMaybeHome:
		return "", true
	case c.cwd >= 1 && c.cwd < len(swCwdDirs):
		return swCwdDirs[c.cwd], true
	case c.cwd >= cwdSubBase && c.cwd-cwdSubBase < len(c.subs):
		return c.subs[c.cwd-cwdSubBase] + "/", true
	}
	return "", false
}

func (c *swCtx) stateRel(state int) (rel string, ok bool) {
	switch {
	case state >= 1 && state < len(swCwdDirs):
		return strings.TrimSuffix(swCwdDirs[state], "/"), true
	case state >= cwdSubBase && state-cwdSubBase < len(c.subs):
		return c.subs[state-cwdSubBase], true
	}
	return "", false
}

func (c *swCtx) relState(rel string) int {
	switch rel {
	case "":
		return 1
	case "bin":
		return 2
	case "terminal":
		return 3
	}
	for i, s := range c.subs {
		if s == rel {
			return cwdSubBase + i
		}
	}
	if len(c.subs) >= cwdSubMax {
		return 1
	}
	c.subs = append(c.subs, rel)
	return cwdSubBase + len(c.subs) - 1
}

func bareRel(rel, w string) (p string, ok bool) {
	w = stripDotSlash(w)
	if w == "" {
		w = "."
	}
	if w[0] == '$' || cdWordAbsolute(w) {
		return "", false
	}
	p = path.Join(rel, w)
	switch {
	case p == "." || p == "":
		return "", true
	case p == ".." || strings.HasPrefix(p, "../"):
		return "", false
	}
	return p, true
}

func bareWords(t string) (out []string, truncated bool) {
	out = []string{t}
	if t != "" && t[0] == '-' {
		if i := strings.IndexByte(t, ':'); i > 1 && i+1 < len(t) {
			out = append(out, t[i+1:])
		}
	}
	for _, w := range out[:len(out):len(out)] {
		if strings.IndexByte(w, '{') < 0 {
			continue
		}
		alts, tr := expandBracesT(w, 0)
		out = append(out, alts...)
		truncated = truncated || tr
	}
	return out, truncated
}

func (c *swCtx) hitCwd(t string) bool {
	dir, ok := c.cwdDir()
	if !ok {
		return false
	}
	rel := strings.TrimSuffix(dir, "/")
	words, truncated := bareWords(t)
	for _, w := range words {
		if p, in := bareRel(rel, w); in && c.protectedRel(p) {
			return true
		}
	}
	return truncated && c.cwd != cwdMaybeHome && braceTruncatedNamesProtected(t, true)
}

func (c *swCtx) protectedRel(p string) bool {
	maybe := c.cwd == cwdMaybeHome
	for _, n := range c.names {
		if !strings.HasPrefix(p, n) {
			continue
		}
		if maybe {
			if n != cwdMaybeSkipName && nameEnds(p, len(n)) {
				return true
			}
		} else if !c.exact || nameEnds(p, len(n)) {
			return true
		}
	}
	return false
}

const cwdMaybeSkipName = "plan.json"

func (c *swCtx) protectsDir(p string) bool {
	for _, n := range c.names {
		if strings.HasPrefix(n, p) {
			return true
		}
	}
	return false
}

func (c *swCtx) dirHit(t string) bool {
	if c.hookCfg {
		return c.hookDirHit(t)
	}
	if c.exact {
		return false
	}
	if c.homeDir(t) || c.binDir(t) || (c.termDir(t) && c.protectsDir("terminal/")) {
		return true
	}
	return c.cwd != cwdMaybeHome && c.cwdDirHit(t)
}

func (c *swCtx) cwdDirHit(t string) bool {
	rel, ok := c.stateRel(c.cwd)
	if !ok {
		return false
	}
	p, in := bareRel(rel, strings.TrimRight(t, "/"))
	if !in {
		return false
	}
	return p == "" || p == "bin" || (p == "terminal" && c.protectsDir("terminal/"))
}

func (c *swCtx) target(t string) bool { return c.hit(t) || c.dirHit(t) }

func (c *swCtx) anyTarget(rest []swWord) bool {
	for _, w := range rest {
		if c.target(w.text) {
			return true
		}
	}
	return false
}

func (c *swCtx) anyHit(rest []swWord) bool {
	for _, w := range rest {
		if c.hit(w.text) {
			return true
		}
	}
	return false
}

type swWord struct {
	text  string
	raw   string
	redir bool
}

func stripQuotes(s string) string {
	if !strings.ContainsAny(s, `'"`) {
		return s
	}
	return strings.Map(func(r rune) rune {
		if r == '\'' || r == '"' {
			return -1
		}
		return r
	}, s)
}

type swCmd struct {
	words           []swWord
	heredoc         string
	expand, herestr string
	skipped         string
	afterSkip       string
	pipeBefore      bool
	merged          bool
	over            bool
	spent           bool
}

const swMergeBudget = 8192

const swMergedKeep = 32

func cutMerged(ws []swWord, merged int) []swWord {
	if merged <= 2*swMergedKeep {
		return ws
	}
	out := make([]swWord, 0, 2*swMergedKeep+len(ws)-merged)
	out = append(out, ws[:swMergedKeep]...)
	out = append(out, ws[merged-swMergedKeep:]...)
	return out
}

func heredocBody(s string, i int, tag string) (string, int) {
	start := i
	for i < len(s) {
		j := strings.IndexByte(s[i:], '\n')
		line := s[i:]
		next := len(s)
		if j >= 0 {
			line = s[i : i+j]
			next = i + j + 1
		}
		if strings.TrimSpace(line) == tag {
			return s[start:i], next
		}
		i = next
	}
	return s[start:], len(s)
}

func swTokenize(s string) []swCmd { return swTokenizeLimit(s, 0) }

func swTokenizeBounded(s string) []swCmd { return swTokenizeLimit(s, swMergeBudget) }

func swTokenizeLimit(s string, budget int) []swCmd {
	s = backticksToSubst(s)
	lx := swLexer{s: s, wordStart: true, budget: budget, runFrom: -1}
	for i := 0; i < len(s); {
		i = lx.step(i)
	}
	lx.flush()
	lx.keepSkipped()
	return lx.cmds
}

func (lx *swLexer) keepSkipped() {
	if len(lx.skips) == 0 {
		return
	}
	text := strings.Join(lx.skips, "\n")
	after := ""
	if lx.runFrom >= 0 {
		after = lx.s[lx.runFrom:]
	}
	if n := len(lx.cmds); n > 0 {
		lx.cmds[n-1].skipped, lx.cmds[n-1].afterSkip = text, after
		return
	}
	lx.cmds = append(lx.cmds, swCmd{skipped: text, afterSkip: after})
}

type swPendingHeredoc struct {
	tag    string
	idx    int
	pair   bool
	quoted bool
}

type swLexer struct {
	s                   string
	cmds                []swCmd
	cur                 []swWord
	pending             []swPendingHeredoc
	opens               [][]swWord
	merged              int
	budget, mergedWords int
	hs                  string
	skips               []string
	runFrom             int
	pipe                bool
	redirNext           bool
	skipNext            bool
	wordStart           bool
}

func (lx *swLexer) overBudget() bool {
	lx.mergedWords += len(lx.cur)
	return lx.budget > 0 && lx.mergedWords > lx.budget
}

func (lx *swLexer) flush() {
	if len(lx.cur) > lx.merged {
		cmd := swCmd{words: lx.cur[:len(lx.cur):len(lx.cur)], pipeBefore: lx.pipe, merged: lx.merged > 0, herestr: lx.hs}
		if lx.merged > 0 && lx.overBudget() {
			cmd.words = cutMerged(cmd.words, lx.merged)
			cmd.over = lx.merged > 2*swMergedKeep
			cmd.spent = true
		}
		lx.cmds = append(lx.cmds, cmd)
		if lx.merged > 0 {
			for k := range lx.pending {
				lx.pending[k].pair = lx.pending[k].pair || lx.pending[k].idx == len(lx.cmds)-1
			}
			lx.cmds = append(lx.cmds, swCmd{words: lx.cur[lx.merged:len(lx.cur):len(lx.cur)], pipeBefore: lx.pipe, herestr: lx.hs})
		}
	}
	lx.cur, lx.merged, lx.hs = nil, 0, ""
}

func (lx *swLexer) step(i int) int {
	s := lx.s
	c := s[i]
	switch {
	case isSwSpace(c):
		lx.wordStart = true
		return i + 1
	case swOrOrAt(s, i):
		lx.breakCommand(false)
		return i + 2
	case isSwBreak(c):
		return lx.stepBreak(i)
	case c == '&':
		return lx.stepAmp(i)
	case c == '#' && lx.wordStart:
		end := swSkipComment(s, i)
		lx.markRun(i, end)
		lx.skips = append(lx.skips, s[i:end])
		return end
	case c == '<' || c == '>':
		return lx.stepRedir(i)
	}
	return lx.stepWord(i)
}

func (lx *swLexer) stepBreak(i int) int {
	c := lx.s[i]
	if c == '(' {
		lx.openParen(i)
	}
	lx.breakCommand(c == '|')
	if c == ')' {
		lx.closeParen()
	}
	i++
	if c == '\n' && len(lx.pending) > 0 {
		i = lx.readHeredocBodies(i)
	}
	return i
}

func isSwSpace(c byte) bool { return c == ' ' || c == '\t' || c == '\r' }

func isSwBreak(c byte) bool {
	return c == '\n' || c == ';' || c == '|' || c == '(' || c == ')'
}

func isSwWordBreak(c byte) bool {
	return isSwSpace(c) || c == '\n' || c == ';' || c == '|' || c == '&' || c == '(' || c == ')' || c == '<' || c == '>'
}

func swOrOrAt(s string, i int) bool {
	return s[i] == '|' && i+1 < len(s) && s[i+1] == '|'
}

func (lx *swLexer) breakCommand(pipe bool) {
	lx.flush()
	lx.pipe = pipe
	lx.redirNext, lx.skipNext = false, false
	lx.wordStart = true
}

func (lx *swLexer) readHeredocBodies(i int) int {
	for _, p := range lx.pending {
		var body string
		body, i = heredocBody(lx.s, i, p.tag)
		if p.idx < len(lx.cmds) {
			lx.cmds[p.idx].heredoc += body + "\n"
			if !p.quoted {
				lx.cmds[p.idx].expand += body + "\n"
			}
		}
		if p.pair && p.idx+1 < len(lx.cmds) {
			lx.cmds[p.idx+1].heredoc += body + "\n"
			if !p.quoted {
				lx.cmds[p.idx+1].expand += body + "\n"
			}
		}
	}
	lx.pending = nil
	return i
}

func (lx *swLexer) stepAmp(i int) int {
	if i+1 < len(lx.s) && lx.s[i+1] == '>' {
		return i + 1
	}
	lx.flush()
	lx.pipe = false
	lx.wordStart = true
	return i + 1
}

func swSkipComment(s string, i int) int {
	for i < len(s) && s[i] != '\n' {
		i++
	}
	return i
}

func (lx *swLexer) stepRedir(i int) int {
	s := lx.s
	if s[i] == '>' {
		return lx.stepRedirOut(i)
	}
	if strings.HasPrefix(s[i:], "<<") && !strings.HasPrefix(s[i:], "<<<") {
		return lx.stepHeredocTag(i)
	}
	return lx.stepRedirIn(i)
}

func (lx *swLexer) stepHeredocTag(i int) int {
	s := lx.s
	i += 2
	if i < len(s) && s[i] == '-' {
		i++
	}
	for i < len(s) && (s[i] == ' ' || s[i] == '\t') {
		i++
	}
	j := swWordEnd(s, i)
	tag := s[i:j]
	lx.pending = append(lx.pending, swPendingHeredoc{tag: stripQuotes(tag), idx: len(lx.cmds), quoted: strings.ContainsAny(tag, "'\"\\")})
	lx.wordStart = false
	return j
}

func swWordEnd(s string, j int) int {
	var q byte
	for j < len(s) {
		d := s[j]
		switch {
		case q != 0:
			if d == q {
				q = 0
			}
		case d == '\'' || d == '"':
			q = d
		case isSwWordBreak(d):
			return j
		}
		j++
	}
	return j
}

func (lx *swLexer) stepRedirIn(i int) int {
	s := lx.s
	i++
	here := false
	for i < len(s) && s[i] == '<' {
		i++
		here = true
	}
	if here {
		k := i
		for k < len(s) && (s[k] == ' ' || s[k] == '\t') {
			k++
		}
		lx.hs += stripQuotes(s[k:swWordEnd(s, k)]) + "\n"
	}
	lx.wordStart = true
	if i < len(s) && s[i] == '>' {
		return i
	}
	lx.skipNext = true
	return i
}

func (lx *swLexer) stepRedirOut(i int) int {
	s := lx.s
	i++
	for i < len(s) && (s[i] == '>' || s[i] == '|') {
		i++
	}
	if i < len(s) && s[i] == '&' {
		i++
	}
	lx.redirNext = true
	lx.wordStart = true
	return i
}

func (lx *swLexer) stepWord(i int) int {
	end := swWordEnd(lx.s, i)
	raw := lx.s[i:end]
	lx.wordStart = false
	if lx.skipNext {
		lx.skipNext = false
		return end
	}
	if swFdBeforeRedir(lx.s, end, raw) {
		return end
	}
	if cap(lx.cur) == 0 {
		const firstCap = 4
		lx.cur = make([]swWord, 0, firstCap)
	}
	lx.cur = append(lx.cur, swWord{text: stripQuotes(raw), raw: raw, redir: lx.redirNext})
	lx.redirNext = false
	return end
}

func swFdBeforeRedir(s string, end int, raw string) bool {
	return end < len(s) && (s[end] == '>' || s[end] == '<') && allDigits(raw)
}

func inSet(s string, set ...string) bool {
	for _, v := range set {
		if s == v {
			return true
		}
	}
	return false
}

func progBase(t string) string {
	if i := strings.LastIndexByte(t, '/'); i >= 0 {
		t = t[i+1:]
	}
	return strings.TrimSuffix(t, ".exe")
}

func isWrapper(w string) bool {
	return inSet(w, "sudo", "exec", "command", "nohup", "env", "time", "nice", "doas", "builtin", "xargs")
}

func isKeyword(w string) bool {
	return inSet(w, "do", "then", "else", "elif", "if", "while", "until", "!", "{", "}")
}

func isAssignment(w string) bool {
	i := strings.IndexByte(w, '=')
	return i >= 1 && !strings.ContainsAny(w[:i], "/.$%:")
}

func isShellProg(b string) bool {
	return inSet(b, "sh", "bash", "zsh", "dash", "ksh", "fish", "pwsh", "powershell", "cmd")
}

func isCodeFlag(w string) bool {
	if inSet(w, "-command", "/c", "/k") {
		return true
	}
	if len(w) < 2 || w[0] != '-' || w[1] == '-' || w[len(w)-1] != 'c' {
		return false
	}
	for i := 1; i < len(w); i++ {
		if w[i] < 'a' || w[i] > 'z' {
			return false
		}
	}
	return true
}

func isMoveVerb(h string) bool {
	return inSet(h, "mv", "gmv", "move", "move-item", "mi", "rename", "ren", "rename-item", "rni")
}

func isCopyVerb(h string) bool {
	return inSet(h, "cp", "gcp", "scp", "install", "rsync", "ditto", "copy", "xcopy", "copy-item", "cpi", "robocopy", "ln", "link")
}

func isPlainWriter(h string) bool {
	return inSet(h, "rm", "unlink", "rmdir", "del", "erase", "rd", "ri", "remove-item", "truncate", "chmod", "chown",
		"chgrp", "shred", "touch", "tee", "sponge", "patch", "mkfifo", "set-content", "add-content", "clear-content", "out-file",
		"new-item", "set-itemproperty", "set-item", "clear-item", "sc", "ac", "clc", "si", "sp", "ni", "cli")
}

func isReader(h string) bool {
	return inSet(h, "echo", "printf", "cat", "rg", "grep", "egrep", "fgrep", "ag", "ack", "head", "tail", "less", "more",
		"ls", "stat", "file", "jq", "wc", "diff", "cmp", "test", "[", "scion", "ssg", "type", "get-content", "gc",
		"select-string", "sls", "findstr", "shasum", "sha256sum", "md5", "md5sum", "bat", "hexdump", "xxd", "strings",
		"readlink", "realpath", "basename", "dirname", "which", "test-path", "get-item", "get-childitem", "dir")
}

func outputFlags(h string) []string {
	switch {
	case h == "curl":
		return []string{"-o", "--output", "--output-dir"}
	case h == "wget":
		return []string{"-o", "--output-document", "-p", "--directory-prefix"}
	case inSet(h, "iwr", "irm", "invoke-webrequest", "invoke-restmethod"):
		return []string{"-outfile"}
	case h == "start-bitstransfer", h == "sbt":
		return []string{"-destination", "-dest"}
	case h == "unzip":
		return []string{"-d"}
	case h == "git":
		return []string{"--output", "--outpu", "--outp", "--out", "--ou", "--o"}
	case inSet(h, "go", "cc", "gcc", "g++", "clang", "clang++", "rustc", "zig", "bun", "deno"):
		return []string{"-o", "--outfile", "-out", "--output"}
	}
	return nil
}

func hasOutputFlags(h string) bool {
	switch {
	case h == "curl", h == "wget", h == "start-bitstransfer", h == "sbt", h == "unzip", h == "git":
		return true
	case inSet(h, "iwr", "irm", "invoke-webrequest", "invoke-restmethod"):
		return true
	case inSet(h, "go", "cc", "gcc", "g++", "clang", "clang++", "rustc", "zig", "bun", "deno"):
		return true
	}
	return false
}

func tarExtracts(rest []swWord) bool {
	for i, w := range rest {
		t := w.text
		if t == "--extract" || t == "--get" {
			return true
		}
		if t == "" {
			continue
		}
		if tarClusterExtracts(t) || (i == 0 && tarBundleExtracts(t)) {
			return true
		}
	}
	return false
}

func tarClusterExtracts(t string) bool {
	return t[0] == '-' && len(t) > 1 && t[1] != '-' && strings.IndexByte(t, 'x') > 0
}

func tarBundleExtracts(t string) bool {
	return t[0] != '-' && !strings.ContainsAny(t, "/.") && strings.IndexByte(t, 'x') >= 0
}

func tarArchiveValues(rest []swWord) []string {
	var out []string
	for i, w := range rest {
		t := w.text
		switch {
		case t == "--file" && i+1 < len(rest):
			out = append(out, rest[i+1].text)
		case strings.HasPrefix(t, "--file="):
			out = append(out, t[len("--file="):])
		case len(t) > 1 && t[0] == '-' && t[1] != '-' && t[len(t)-1] == 'f' && i+1 < len(rest):
			out = append(out, rest[i+1].text)
		}
	}
	return out
}

func isInterpreter(h string) bool {
	return strings.HasPrefix(h, "python") || inSet(h, "perl", "ruby", "node", "nodejs", "deno", "php", "osascript", "lua", "bun")
}

var codeWriteTokens = []string{
	"write", "'w", "\"w", "'a'", "\"a\"", "'x'", "wb'", "ab'", "rename", "replace", "copy", "move",
	"unlink", "remove", "truncate", "dump(", "symlink", "link", "chmod", "mkdir", "touch", "system", "popen",
	"subprocess", "exec", "spawn", "fwrite", "file_put", "fopen", "append", "save", "tofile",
	"rmtree", "rmsync", "rmdir",
}

func codeWrites(raw string) bool {
	for _, t := range codeWriteTokens {
		if strings.Contains(raw, t) {
			return true
		}
	}
	return false
}

func flagValues(rest []swWord, names ...string) []string {
	if len(names) == 0 {
		return nil
	}
	dash := true
	for _, n := range names {
		dash = dash && n != "" && n[0] == '-'
	}
	var out []string
	for i := range rest {
		if t := rest[i].text; dash && (t == "" || t[0] != '-') {
			continue
		}
		for _, n := range names {
			if v, ok := flagValueAt(rest, i, n); ok {
				out = append(out, v)
			}
		}
	}
	return out
}

func flagValueAt(rest []swWord, i int, n string) (string, bool) {
	t := rest[i].text
	switch {
	case t == n && i+1 < len(rest):
		return rest[i+1].text, true
	case len(t) > len(n) && t[len(n)] == '=' && strings.HasPrefix(t, n):
		return t[len(n)+1:], true
	case len(n) == 2 && !strings.HasPrefix(t, "--") && strings.HasPrefix(t, n) && len(t) > 2:
		return t[2:], true
	}
	return "", false
}

func operands(rest []swWord) []string {
	var out []string
	for _, w := range rest {
		if t := w.text; isOperandWord(t) {
			out = append(out, t)
		}
	}
	return out
}

func isOperandWord(t string) bool {
	return t != "" && t[0] != '-' && !(t[0] == '/' && len(t) <= 3)
}

func cdOperands(rest []swWord) []string {
	var out []string
	for _, w := range rest {
		t := w.text
		if v, ok := cdPathParamValue(t); ok {
			out = append(out, v)
		} else if t == "-" || isOperandWord(t) {
			out = append(out, t)
		}
	}
	return out
}

func cdPathParamValue(t string) (string, bool) {
	i := strings.IndexByte(t, ':')
	if len(t) < 4 || t[0] != '-' || i < 2 || i+1 >= len(t) {
		return "", false
	}
	n := strings.ToLower(t[1:i])
	if n == "lp" {
		return t[i+1:], true
	}
	for _, p := range [...]string{"path", "literalpath", "pspath"} {
		if strings.HasPrefix(p, n) {
			return t[i+1:], true
		}
	}
	return "", false
}

func hasFlag(rest []swWord, letter byte, long string) bool {
	for _, w := range rest {
		t := w.text
		if long != "" && (t == long || strings.HasPrefix(t, long+"=")) {
			return true
		}
		if letter != 0 && len(t) > 1 && t[0] == '-' && t[1] != '-' && strings.IndexByte(t, letter) > 0 {
			return true
		}
	}
	return false
}

func (c *swCtx) dotNetFileWrite(s string) bool {
	if !strings.Contains(s, "io.file]::") || !c.fileHit(s) {
		return false
	}
	return dotNetWriteMethod(s)
}

func (c *swCtx) spentBlocks(cmds []swCmd, s string) bool {
	if !c.stateLists() {
		return false
	}
	for _, cmd := range cmds {
		if cmd.spent {
			return coarseSpentBlocks(s, psShellTool(c.tool))
		}
	}
	return false
}

func (c *swCtx) cutLineHit(cmd swCmd) bool {
	return cmd.over && c.lineHit()
}

func (c *swCtx) scan(s string, depth int) bool {
	if c.dotNetFileWrite(s) {
		return true
	}
	cmds := c.textCmds(s)
	if c.spentBlocks(cmds, s) {
		return true
	}
	for i, cmd := range cmds {
		if c.cutLineHit(cmd) {
			return true
		}
		cwd := c.cwd
		in := ""
		if c.mayReadScript(cmd.words) {
			in = scriptInputOf(cmds, i)
		}
		if c.scanCommand(cmd.words, depth, in) || c.scanExpandBodies(cmd, depth) || c.scanComments(cmd, depth) {
			return true
		}
		if cmd.merged {
			c.cwd = cwd
		}
	}
	return false
}

func scriptInputOf(cmds []swCmd, i int) string {
	cmd := cmds[i]
	var in strings.Builder
	in.WriteString(cmd.heredoc)
	if cmd.herestr != "" && hereStringSink(cmd.words) {
		in.WriteString("\n")
		in.WriteString(cmd.herestr)
	}
	for j, more := i-1, cmd.pipeBefore; more && j >= 0 && len(cmds[j].words) > 0; j-- {
		prev := cmds[j]
		in.WriteString("\n")
		writeJoinedText(&in, prev.words[1:])
		in.WriteString("\n")
		in.WriteString(prev.heredoc)
		more = prev.pipeBefore && inSet(progBase(prev.words[0].text), "tee", "cat")
	}
	return in.String()
}

func (c *swCtx) scanExpandBodies(cmd swCmd, depth int) bool {
	return cmd.expand != "" && c.scanHeredocSubst(cmd.expand, depth)
}

func joinText(ws []swWord) string {
	parts := make([]string, 0, len(ws))
	for _, w := range ws {
		parts = append(parts, w.text)
	}
	return strings.Join(parts, " ")
}

func (c *swCtx) applyCd(h string, rest []swWord) {
	prev := c.cwd
	ops := cdOperands(rest)
	switch {
	case len(ops) == 1 && cdBackWord(ops[0]):
		c.cwd = c.oldCwd
	case len(ops) == 0 && isPushVerb(h):
		if n := len(c.stack); n > 0 {
			c.cwd = riskierCwd(prev, c.stack[n-1])
			c.stack[n-1] = prev
		}
	default:
		c.cwd = 0
		c.setCdTarget(ops, prev)
	}
	if isPushVerb(h) && len(ops) > 0 {
		c.stack = append(c.stack, prev)
	}
	c.oldCwd = prev
}

func cdBackWord(t string) bool {
	return t == "-" || t == "~-" || t == "$oldpwd" || t == "${oldpwd}"
}

func riskierCwd(a, b int) int {
	if a == 0 {
		return b
	}
	if b == 0 {
		return a
	}
	return min(a, b)
}

func (c *swCtx) popCwd() {
	n := len(c.stack)
	if n == 0 {
		return
	}
	back := 0
	for _, s := range c.stack {
		back = riskierCwd(back, s)
	}
	c.stack = c.stack[:n-1]
	c.oldCwd = c.cwd
	c.cwd = back
}

func (c *swCtx) setCdTarget(ops []string, prev int) {
	if len(ops) == 0 {
		return
	}
	d := dropDotSegments(ops[0])
	switch {
	case c.cdHomeState(d):
	case c.homeSubDir(d) || c.relativeCd(prev, d):
		c.cdLinks(ops)
	case c.bare && unresolvedCdTarget(d):
		c.cwd = cwdMaybeHome
	default:
		c.cdLinks(ops)
	}
}

func (c *swCtx) cdHomeState(d string) bool {
	switch {
	case c.homeDir(d) || cdGlobIsDataHome(d):
		c.cwd = 1
	case c.binDir(d):
		c.cwd = 2
	case c.termDir(d):
		c.cwd = 3
	default:
		return false
	}
	return true
}

func (c *swCtx) cdLinks(ops []string) {
	if c.links || c.hookCfg {
		c.applyCdLinks(ops)
	}
}

func cdWordAbsolute(d string) bool {
	return d[0] == '/' || d[0] == '~' || (readsWindowsPaths && len(d) > 1 && d[1] == ':')
}

func (c *swCtx) relativeCd(prev int, d string) bool {
	rel, ok := c.stateRel(prev)
	if !ok || d == "" || cdWordAbsolute(d) {
		return false
	}
	first, _, _ := strings.Cut(d, "/")
	if homeLikeVar(first) {
		return false
	}
	if strings.ContainsAny(d, "$`*?[{") {
		c.cwd = 1
		return true
	}
	p, in := bareRel(rel, d)
	if !in {
		c.cwd = 0
		return true
	}
	c.cwd = c.relState(p)
	return true
}

func (c *swCtx) homeSubDir(d string) bool {
	rel, ok := c.homeRel(strings.TrimRight(d, "/"))
	if !ok {
		return false
	}
	p := path.Clean(rel)
	if p == "." || p == ".." || strings.HasPrefix(p, "../") || strings.ContainsAny(p, "$`*?[{") {
		return false
	}
	c.cwd = c.relState(p)
	return true
}

func (c *swCtx) homeRel(d string) (string, bool) {
	for _, a := range c.anchors {
		if r, ok := strings.CutPrefix(d, a+"/"); ok {
			return r, true
		}
	}
	i := strings.LastIndex(d, ".sigmashake/")
	if i < 0 || (i > 0 && !strings.ContainsRune("/~:", rune(d[i-1]))) {
		return "", false
	}
	return d[i+len(".sigmashake/"):], true
}

func homeLikeVar(w string) bool {
	switch w {
	case "$home", "${home}", "$env:userprofile", "$env:home", "$env:homepath", "$env:temp", "$env:tmp":
		return true
	}
	return false
}

func cdGlobIsDataHome(d string) bool {
	d = strings.TrimRight(d, "/")
	seg := d[strings.LastIndexByte(d, '/')+1:]
	if !isGlobWord(seg) {
		return false
	}
	return dirIsDataHomeWDotGlob(seg) || (seg[0] != '.' && globDirIsAnchor(d))
}

func unresolvedCdTarget(d string) bool {
	d = strings.TrimRight(d, "/")
	if strings.IndexByte(d, '/') >= 0 || !strings.ContainsAny(d, "$`") {
		return false
	}
	return !homeLikeVar(d) && d != "$pwd" && d != "${pwd}"
}

func dropDotSegments(t string) string {
	if !strings.Contains(t, "/.") && !strings.HasPrefix(t, "./") {
		return t
	}
	segs := strings.Split(t, "/")
	out := segs[:0]
	for _, s := range segs {
		if s != "." {
			out = append(out, s)
		}
	}
	switch r := strings.Join(out, "/"); {
	case r != "":
		return r
	case t != "" && t[0] == '/':
		return "/"
	}
	return "."
}

func (c *swCtx) scanCommand(words []swWord, depth int, in string) bool {
	args, hit := c.commandArgs(words)
	if hit {
		return true
	}
	idx := swCommandIndex(args)
	if idx >= len(args) {
		return false
	}
	h := progBase(args[idx].text)
	rest := args[idx+1:]

	if c.scanScripts(args, idx, depth, in) {
		return true
	}

	if isCdVerb(h) {
		c.applyCd(h, rest)
		return false
	}
	if isPopVerb(h) {
		c.popCwd()
		return false
	}
	if isReader(h) {
		return false
	}
	if c.sortTmpdirHit(h, args[:idx]) {
		return true
	}
	xargs := hasXargs(args[:idx])
	prev := c.cmdMemo
	c.cmdMemo = cmdMemo{args: args}
	defer func() { c.cmdMemo = prev }()
	for k := idx; k < len(args); k++ {
		if c.wordWrites(progBase(args[k].text), args, k, &xargs) {
			return true
		}
	}
	return false
}

func (c *swCtx) wordWrites(h string, args []swWord, k int, xargs *bool) bool {
	if c.restOverBudget(h, args, k) {
		return true
	}
	was := *xargs
	*xargs = was || h == "xargs"
	return c.inPlaceWrites(h, args, k, was) || (was && c.xargsLineWrites(h)) || c.verbWrites(h, args[k+1:])
}

func (c *swCtx) commandArgs(words []swWord) ([]swWord, bool) {
	var args []swWord
	for _, w := range words {
		if w.redir {
			if c.hit(w.text) {
				return nil, true
			}
			continue
		}
		args = append(args, w)
	}
	return args, false
}

func swCommandIndex(args []swWord) int {
	idx := 0
	for idx < len(args) {
		t := args[idx].text
		if isWrapper(t) {
			idx++
			for idx < len(args) && args[idx].text != "" && args[idx].text[0] == '-' {
				idx++
			}
			continue
		}
		if isAssignment(t) || isKeyword(t) {
			idx++
			continue
		}
		break
	}
	return idx
}

func (c *swCtx) scanScriptText(args []swWord, idx, depth int, in string) bool {
	var memo codeMemo
	for k := idx; k < len(args); k++ {
		if c.scanScriptWord(args, idx, k, depth, &memo) {
			return true
		}
	}
	h := progBase(args[idx].text)
	if sink := stdinSink(args); sink != "" {
		h = sink
	}
	return c.scanScriptInput(h, in, depth)
}

func (c *swCtx) scanScriptWord(args []swWord, idx, k, depth int, memo *codeMemo) bool {
	t := args[k].text
	if isShellProg(progBase(t)) && c.scanCodeFlag(args, k, depth, memo) {
		return true
	}
	if k == idx && t == "eval" && c.scanShellText(args[idx+1:], depth) {
		return true
	}
	return c.scanRunWord(args, k, depth, memo)
}

const swExecLimit = 8

func (c *swCtx) scanRunWord(args []swWord, k, depth int, memo *codeMemo) bool {
	t := args[k].text
	if c.stateLists() && inSet(progBase(t), "make", "gmake") && c.scanMakeEval(args, k+1, depth, &memo.mk) {
		return true
	}
	if !inSet(t, "-exec", "-execdir", "-ok", "-okdir") || k+1 >= len(args) {
		return false
	}
	if memo.execs++; memo.execs > swExecLimit {
		return true
	}
	return c.scanCommand(args[k+1:], depth+1, "")
}

func (c *swCtx) scanCodeFlag(args []swWord, k, depth int, memo *codeMemo) bool {
	j := memo.codeFlagFrom(args, k+1)
	if j < 0 {
		return false
	}
	xargs := c.stateLists() && memo.xargsBefore(args, k)
	if left, ok := memo.known(j, xargs, c); ok {
		c.cwd = left
		return false
	}
	entry := c.cwd
	if c.scanCodeText(args, j, xargs, depth) {
		return true
	}
	memo.keep(j, xargs, entry, c)
	return false
}

func (c *swCtx) scanCodeText(args []swWord, j int, xargs bool, depth int) bool {
	s := j + 1
	for s < len(args) && strings.HasPrefix(args[s].text, "-") {
		s++
	}
	cwd := c.cwd
	if (xargs && c.lineHit()) || c.scanShellText(args[j+1:], depth) {
		return true
	}
	after := c.cwd
	c.cwd = cwd
	hit := s+1 < len(args) && c.scanShellAlone(args[s:s+1], depth)
	c.cwd = after
	return hit
}

func (c *swCtx) scanScriptInput(h, in string, depth int) bool {
	if strings.TrimSpace(in) == "" {
		return false
	}
	if c.readsShellStdin(h) && c.scan(in, depth+1) {
		return true
	}
	return isInterpreter(h) && c.interpreterInputWrites(in)
}

func (c *swCtx) readsShellStdin(h string) bool {
	return isShellProg(h) || (c.stateLists() && inSet(h, "crontab", "make", "gmake", "bmake"))
}

func (c *swCtx) interpreterInputWrites(in string) bool {
	return (c.bare && codeDeletesDataHome(in)) || (c.textHit(in) && codeWrites(in)) || c.relRulesCodeWrites(in, in)
}

func (c *swCtx) verbWrites(h string, rest []swWord) bool {
	if c.sedExec {
		return c.sedReadsExecVerb(h, rest)
	}
	if c.inPlaceEdit(h, rest) {
		return true
	}
	if c.verbWritesPsLink(h, rest) {
		return true
	}
	if c.hookCfg && (isMoveVerb(h) || isCopyVerb(h)) {
		return c.hookMoveCopy(rest, isMoveVerb(h))
	}
	return c.verbWritesTargets(h, rest)
}

func (c *swCtx) verbWritesPsLink(h string, rest []swWord) bool {
	if !c.links {
		return false
	}
	if link, _ := psLinkKind(h, rest); link && c.linkBlocks(h, rest, false) {
		c.link = true
		return true
	}
	return false
}

func (c *swCtx) verbWritesTargets(h string, rest []swWord) bool {
	if c.outFileHit(rest) {
		return true
	}
	if c.fileVerbWrites(h, rest) || c.toolVerbWrites(h, rest) {
		return true
	}
	if c.anyValueTarget(flagValues(rest, outputFlags(h)...)) || c.sortTempHit(h, rest) || c.sortOutputHit(h, rest) {
		return true
	}
	if c.psOutputHit(h, rest) {
		return true
	}
	if isAwkProgram(h) {
		return c.awkCodeDeletes(rest)
	}
	return isInterpreter(h) && c.interpreterWrites(h, rest)
}

func (c *swCtx) awkCodeDeletes(rest []swWord) bool {
	for _, w := range rest {
		if c.bare && strings.ContainsAny(w.text, "( ;") && codeDeletesDataHome(w.text) {
			return true
		}
	}
	return false
}

type cmdMemo struct {
	args      []swWord
	cwd       int
	links     int
	done      bool
	outHit    []bool
	restScans int
}

const swCandidateLimit = 16

func readsRest(h string) bool {
	return h == "git" || h == "uniq" || h == "crontab" || isAwkProgram(h) || isSortProgram(h) || inPlaceCapable(h) || stdinWriter(h)
}

func (c *swCtx) restOverBudget(h string, args []swWord, k int) bool {
	if !readsRest(h) {
		return false
	}
	m := &c.cmdMemo
	if k+1 >= len(args) || len(m.args) != len(args) || &m.args[0] != &args[0] {
		return false
	}
	m.restScans++
	return m.restScans > swCandidateLimit
}

func (c *swCtx) outFileHit(rest []swWord) bool {
	names := [...]string{"-outfile", "-destinationpath"}
	m := &c.cmdMemo
	n := len(m.args) - len(rest)
	if len(rest) == 0 || n < 0 || &m.args[n] != &rest[0] {
		return c.anyValueTarget(flagValues(rest, names[:]...))
	}
	if !m.done || m.cwd != c.cwd || m.links != len(c.madeLinks) {
		m.done, m.cwd, m.links = true, c.cwd, len(c.madeLinks)
		m.outHit = c.outHitFrom(m.args, names[:])
	}
	return m.outHit[n]
}

func (c *swCtx) outHitFrom(args []swWord, names []string) []bool {
	hit := make([]bool, len(args)+1)
	for i := len(args) - 1; i >= 0; i-- {
		hit[i] = hit[i+1]
		for _, name := range names {
			if v, ok := flagValueAt(args, i, name); ok && !hit[i] {
				hit[i] = c.target(v)
			}
		}
	}
	return hit
}

func (c *swCtx) anyValueTarget(vals []string) bool {
	for _, v := range vals {
		if c.target(v) {
			return true
		}
	}
	return false
}

func (c *swCtx) fileVerbWrites(h string, rest []swWord) bool {
	switch {
	case isMoveVerb(h), isPlainWriter(h), c.installsFile(h):
		return c.anyTarget(rest)
	case isCopyVerb(h):
		return c.copyWrites(h, rest) || c.copyLinkWrites(h, rest)
	case h == "mklink" && c.links:
		return c.mklinkWrites(rest)
	case h == "git" && c.exact:
		return c.gitWrites(rest)
	case h == "dd":
		return c.ddWrites(rest)
	case h == "find":
		return c.findWrites(rest)
	}
	return false
}

func (c *swCtx) installsFile(h string) bool {
	return h == "crontab" && c.stateLists()
}

func (c *swCtx) copyLinkWrites(h string, rest []swWord) bool {
	if c.links && isLinkVerb(h, rest) && c.linkBlocks(h, rest, false) {
		c.link = true
		return true
	}
	return false
}

func (c *swCtx) mklinkWrites(rest []swWord) bool {
	if c.linkBlocks("mklink", rest, true) {
		c.link = true
		return true
	}
	return false
}

func (c *swCtx) toolVerbWrites(h string, rest []swWord) bool {
	switch {
	case inSet(h, "sed", "gsed"):
		return c.sedWrites(rest)
	case h == "codesign":
		return hasFlag(rest, 'f', "--force") && c.anyHit(rest)
	case h == "xattr":
		return c.xattrWrites(rest)
	case h == "tar":
		return c.tarWrites(rest)
	case h == "uniq":
		return c.uniqWrites(rest)
	case h == "certutil":
		ops := operands(rest)
		return len(ops) > 0 && c.target(ops[len(ops)-1])
	}
	return false
}

func (c *swCtx) gitWrites(rest []swWord) bool {
	sub, after := gitSubcommand(rest)
	if (sub == "checkout" || sub == "restore") && c.anyHit(after) {
		return true
	}
	return inSet(sub, gitTreeWriters...) && (c.anyTarget(after) || c.anyValueTarget(flagValues(rest, "-c", "--work-tree", "--directory")))
}

func (c *swCtx) uniqWrites(rest []swWord) bool {
	words := make([]string, len(rest))
	for i, w := range rest {
		words[i] = w.text
	}
	ops := uniqOperands(words)
	return len(ops) >= 2 && c.target(ops[1])
}

func (c *swCtx) ddWrites(rest []swWord) bool {
	for _, w := range rest {
		if strings.HasPrefix(w.text, "of=") && c.target(w.text[3:]) {
			return true
		}
	}
	return false
}

func (c *swCtx) findWrites(rest []swWord) bool {
	if hasFlag(rest, 0, "-delete") && c.anyTarget(rest) {
		return true
	}
	for k, w := range rest {
		if inSet(w.text, "-exec", "-execdir", "-ok", "-okdir") && k+1 < len(rest) {
			if isFindExecWriter(progBase(rest[k+1].text)) && c.anyTarget(rest[:k]) {
				return true
			}
		}
	}
	return false
}

func gitSubcommand(rest []swWord) (string, []swWord) {
	for i := 0; i < len(rest); i++ {
		t := rest[i].text
		if t == "" || t[0] != '-' {
			return t, rest[i+1:]
		}
		if inSet(t, "-c", "--git-dir", "--work-tree", "--namespace") {
			i++
		}
	}
	return "", nil
}

func isFindExecWriter(sh string) bool {
	return isMoveVerb(sh) || isPlainWriter(sh) || isCopyVerb(sh) || inSet(sh, "sed", "gsed", "dd")
}

func (c *swCtx) xattrWrites(rest []swWord) bool {
	return (hasFlag(rest, 'c', "") || hasFlag(rest, 'd', "") || hasFlag(rest, 'w', "")) && c.anyHit(rest)
}

func (c *swCtx) tarWrites(rest []swWord) bool {
	var vals []string
	if tarExtracts(rest) {
		vals = flagValues(rest, "-c", "--directory")
	} else {
		vals = tarArchiveValues(rest)
	}
	return c.anyValueTarget(vals)
}

func (c *swCtx) interpreterWrites(h string, rest []swWord) bool {
	for _, w := range rest {
		if c.textHit(w.text) && strings.ContainsAny(w.text, "( ;") && codeWrites(w.raw) {
			return true
		}
		if c.bare && strings.ContainsAny(w.text, "( ;") && codeDeletesDataHome(w.text) {
			return true
		}
		if strings.ContainsAny(w.text, "( ;") && c.relRulesCodeWrites(w.text, w.raw) {
			return true
		}
	}
	return false
}

func (c *swCtx) copyWrites(h string, rest []swWord) bool {
	for _, v := range flagValues(rest, "-t", "--target-directory", "-destination", "-dest") {
		if c.target(v) {
			return true
		}
	}
	ops := operands(rest)
	if len(ops) == 0 {
		return false
	}
	if c.target(ops[len(ops)-1]) {
		return true
	}
	return inSet(h, "robocopy", "xcopy", "copy") && len(ops) >= 2 && c.target(ops[1])
}

func stateWriteBlocks(tool, cmd, path string) bool {
	k, ok := newSwCall(tool, cmd, path)
	if !ok {
		return false
	}
	return (k.named && (k.blocks(stateWriteNames) || k.blocks(netAllowWriteNames) || k.blocks(switchWriteNames) || k.blocks(streamLiveWriteNames))) ||
		k.blocksBare(protectedWriteNames)
}

func stateWriteBlocksIn(names []string, tool, cmd, path string) bool {
	k, ok := newSwCall(tool, cmd, path)
	return ok && k.named && k.blocks(names)
}

type swCall struct {
	tool         string
	fp, fc       string
	anchors      []string
	cmd          string
	write, shell bool
	plainQuotes  bool
	named        bool
}

func newSwCall(tool, cmd, path string) (swCall, bool) {
	k := swCall{write: isWriteTool(tool), shell: isShellTool(tool), tool: tool}
	if !k.write && !k.shell {
		return k, false
	}
	k.fp, k.fc = foldPath(path), foldPath(cmd)
	k.named = mayNameStateWriteText(k.fp) || mayNameStateWriteText(k.fc) || os.Getenv("SIGMASHAKE_HOME") != ""
	if !k.named && !(k.shell && mayNameBareWrite(k.fc, cmd)) {
		return k, false
	}
	k.cmd = cmd
	k.anchors = foldedDataHomeAnchors()
	k.plainQuotes = plainQuotes(cmd)
	return k, true
}

func (k swCall) blocks(names []string) bool {
	return k.blocksCtx(newSwCtxAnchors(names, k.anchors))
}

func (k swCall) blocksBare(names []string) bool {
	return k.blocksCtx(newSwCtxBare(names, k.anchors))
}

func (k swCall) blocksCtx(c *swCtx) bool {
	c.plainQuotes = k.plainQuotes
	c.raw = k.cmd
	c.tool = k.tool
	return (k.write && c.writeToolHit(k.fp)) || (k.shell && c.shellHit(k.fc))
}

func (c *swCtx) writeToolHit(fp string) bool {
	cp := canonPath(fp, false)
	for _, p := range []string{fp, cp, cleanDotDot(cp, false)} {
		if c.fileHit(p) {
			return true
		}
	}
	return false
}

func (c *swCtx) shellHit(fc string) bool {
	return c.shellHitFrom(fc, 0)
}

func (c *swCtx) shellHitFrom(fc string, seed int) bool {
	cc := canonPath(fc, true)
	forms := []string{fc, cc, cleanDotDot(cc, true)}
	if c.bare {
		if u := unescapeBackslashes(c.raw); u != "" {
			uf := foldPath(u)
			forms = append(forms, uf, cleanDotDot(canonPath(uf, true), true))
		}
	}
	forms = append(forms, escapeBlankForms(c.raw)...)
	for i, s := range forms {
		if i > 0 && s == forms[i-1] {
			continue
		}
		if c.scanLineFrom(s, seed) {
			return true
		}
		if c.links && c.scanLookupForms(s) {
			return true
		}
	}
	return false
}

func (c *swCtx) scanLookupForms(s string) bool {
	if w := replacePsSsgLookupWide(s); w != s && c.scanLineFrom(w, 0) {
		return true
	}
	t := replaceSsgLookup(s)
	if t != s && c.scanLineFrom(t, 0) {
		return true
	}
	u := replacePsSsgLookup(s)
	if u != s && u != t && c.scanLineFrom(u, 0) {
		return true
	}
	w := replacePsLookupVars(u)
	return w != u && w != t && c.scanLineFrom(w, 0)
}

func (c *swCtx) scanLineFrom(s string, seed int) bool {
	c.cwd, c.oldCwd, c.stack = seed, 0, nil
	c.madeLinks = nil
	c.cmdMemo = cmdMemo{}
	c.texts, c.nested, c.nestedCap = 0, 0, false
	if c.bare {
		s = resolveLineVarWords(s)
	}
	c.line = s
	return c.scan(s, 0)
}

type hbCall struct{ cmd, path string }

func stateWriteBlockedAny(tool, cmd, path string, values []string) bool {
	return stateWriteBlockedAnyCwd(tool, cmd, path, values, "")
}

func stateWriteBlockedAnyCwd(tool, cmd, path string, values []string, cwd string) bool {
	return blockedAnyInCwd(stateWriteNames, tool, cmd, path, values, cwd)
}

func netAllowWriteBlockedAny(tool, cmd, path string, values []string) bool {
	return netAllowWriteBlockedAnyCwd(tool, cmd, path, values, "")
}

func netAllowWriteBlockedAnyCwd(tool, cmd, path string, values []string, cwd string) bool {
	return blockedAnyInCwd(netAllowWriteNames, tool, cmd, path, values, cwd)
}

func switchWriteBlockedAnyCwd(tool, cmd, path string, values []string, cwd string) bool {
	return blockedAnyInCwd(switchWriteNames, tool, cmd, path, values, cwd)
}

func streamLiveWriteBlockedAnyCwd(tool, cmd, path string, values []string, cwd string) bool {
	return blockedAnyInCwd(streamLiveWriteNames, tool, cmd, path, values, cwd)
}

func blockedAnyIn(names []string, tool, cmd, path string, values []string) bool {
	if stateWriteBlocksIn(names, tool, cmd, path) {
		return true
	}
	for _, v := range values {
		if stateWriteBlocksIn(names, tool, cmd, v) {
			return true
		}
	}
	return false
}

func blockedAnyInCwd(names []string, tool, cmd, path string, values []string, cwd string) bool {
	return blockedAnyIn(names, tool, cmd, path, values) || stateWriteBlocksCwdIn(names, tool, cmd, cwd, false)
}

func stateWriteBlocksCwd(tool, cmd, cwd string) bool {
	return stateWriteBlocksCwdIn(stateWriteNames, tool, cmd, cwd, true) ||
		stateWriteBlocksCwdIn(netAllowWriteNames, tool, cmd, cwd, false) ||
		stateWriteBlocksCwdIn(switchWriteNames, tool, cmd, cwd, false) ||
		stateWriteBlocksCwdIn(streamLiveWriteNames, tool, cmd, cwd, false) ||
		protectedWriteBlocksCwd(tool, cmd, cwd)
}

func stateWriteBlocksCwdIn(names []string, tool, cmd, cwd string, links bool) bool {
	if cwd == "" || !isShellTool(tool) {
		return false
	}
	f := payloadCwdAbs(cwd)
	if f == "" {
		return false
	}
	c := newSwCtx(names)
	c.tool = tool
	return c.blocksFromCwd(cmd, f, links)
}

func protectedWriteBlocksCwd(tool, cmd, cwd string) bool {
	if cwd == "" || !isShellTool(tool) {
		return false
	}
	f := payloadCwdAbs(cwd)
	if f == "" || (!mayNameStateWriteText(f) && os.Getenv("SIGMASHAKE_HOME") == "") {
		return false
	}
	c := newSwCtxBare(protectedWriteNames, foldedDataHomeAnchors())
	c.tool = tool
	return c.blocksFromCwd(cmd, f, false)
}

func (c *swCtx) blocksFromCwd(cmd, f string, links bool) bool {
	c.plainQuotes = plainQuotes(cmd)
	c.raw = cmd
	c.links = links
	seed := 0
	switch {
	case c.homeDir(f):
		seed = 1
	case c.binDir(f):
		seed = 2
	case c.termDir(f):
		seed = 3
	default:
		return false
	}
	return c.shellHitFrom(foldPath(cmd), seed)
}
