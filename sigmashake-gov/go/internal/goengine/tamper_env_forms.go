package goengine

import (
	"path"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/sigmashakeinc/ssg-go/internal/config"
)

var tamperEnvKeywords = []string{"export", "declare", "typeset", "readonly", "read", "env"}

var tamperEnvCmdKeywords = []string{"for", "select", "getopts", "mapfile", "readarray", "local", "coproc"}

func tamperEnvHit(cmd string) bool {
	if tamperEnvHitText(cmd) {
		return true
	}
	if !hasContinuation(cmd) {
		return false
	}
	return tamperEnvHitText(joinContinuations(cmd, "")) || tamperEnvHitText(joinContinuations(cmd, " "))
}

func tamperEnvHitText(cmd string) bool {
	if anyEnvAssignment(cmd) {
		return true
	}
	if plain := removeQuotesAndBackslashes(cmd); plain != cmd && anyEnvAssignment(plain) {
		return true
	}
	if envFormsHit(cmd) {
		return true
	}
	noBackslash := strings.ReplaceAll(cmd, "\\", "")
	return noBackslash != cmd && envFormsHit(noBackslash)
}

func anyEnvAssignment(s string) bool {
	for _, envVar := range tamperEnvPatterns {
		if containsEnvAssignment(s, envVar) {
			return true
		}
	}
	return anyIndexAssignment(s)
}

func envFormsHit(s string) bool {
	return keywordNamesTamperEnv(s) || envClearedSsgRuns(s)
}

func envClearedSsgRuns(cmd string) bool {
	if !mayClearEnvForGuard(strings.ToLower(removeQuotesAndBackslashes(cmd))) {
		return false
	}
	spent := false
	for _, c := range swTokenizeBounded(cmd) {
		spent = spent || c.spent
		if envCmdClearsForSsg(c.words) {
			return true
		}
	}
	return spent && spentEnvClearScan(cmd)
}

var spentTextSplitter = strings.NewReplacer("<(", " $ ; ", ">(", " $ ; ", ";", " ; ", "|", " ; ", "&", " ; ",
	"\n", " ; ", "(", " ; ", ")", " ; ", "`", " ` ; ")

func spentEnvClearScan(cmd string) bool {
	words := strings.Fields(spentTextSplitter.Replace(removeQuotesAndBackslashes(cmd)))
	s := spentScan{cmdPos: true}
	for i, w := range words {
		if w == ";" {
			s.breakCommand()
			continue
		}
		if s.cleared && isSpentBlockWord(w) {
			return true
		}
		if s.cmdPos || s.wrapped {
			s.programWord(words, i)
		}
	}
	return false
}

type spentScan struct {
	cmdPos  bool
	wrapped bool
	scanned bool
	cleared bool

	skipTo int
}

func (s *spentScan) breakCommand() {
	s.cmdPos, s.wrapped, s.scanned, s.skipTo = true, false, false, 0
}

func isSpentBlockWord(w string) bool {
	return isUnresolvedText(w) || strings.EqualFold(w, "terminal") || strings.EqualFold(w, "disk")
}

func (s *spentScan) programWord(words []string, i int) {
	if i < s.skipTo {
		return
	}
	if n := cmdSkipLen(words, i); n > 0 {
		s.skipTo = i + n
		return
	}
	prog := progBase(strings.ToLower(strings.TrimLeft(words[i], "({")))
	switch {
	case prog == "env" || prog == "exec":
		if !s.scanned {
			s.scanned = true
			s.cleared = s.cleared || spentSegmentClears(words[i+1:])
		}
		s.wrapped = true
	case isEnvWrapper(prog):
		s.wrapped = true
	default:
		s.cmdPos = false
	}
}

func isUnresolvedText(w string) bool {
	return strings.ContainsAny(w, "$`{*?[")
}

func spentSegmentClears(words []string) bool {
	for _, w := range words {
		switch {
		case w == ";":
			return false
		case isUnresolvedText(w), w == "-", isClearLongOpt(w):
			return true
		case strings.HasPrefix(w, "-") && !strings.HasPrefix(w, "--") && strings.ContainsAny(w, "iSc"):
			return true
		}
	}
	return false
}

func hasContinuation(cmd string) bool {
	return strings.Contains(cmd, "\\\n") || strings.Contains(cmd, "\\\r\n")
}

func joinContinuations(cmd, repl string) string {
	return strings.ReplaceAll(strings.ReplaceAll(cmd, "\\\r\n", repl), "\\\n", repl)
}

func mayClearEnvForGuard(low string) bool {
	if !strings.Contains(low, "env") && !strings.Contains(low, "exec") {
		return false
	}
	if !strings.Contains(low, "-") {
		return false
	}
	return strings.Contains(low, "terminal") || strings.Contains(low, "disk") || strings.ContainsAny(low, "$`{*?[")
}

func envCmdClearsForSsg(words []swWord) bool {
	texts := textsOf(words)
	for i := 0; i < len(words); {
		if n := cmdSkipLen(texts, i); n > 0 {
			i += n
			continue
		}
		prog := progBase(strings.ToLower(strings.TrimLeft(texts[i], "({")))
		switch {
		case prog == "env" || prog == "exec":
			hit, n := clearsEnvThenSsg(prog, words[i+1:])
			if hit {
				return true
			}
			i += 1 + n
		case isEnvWrapper(prog):
			i += 1 + wrapperPrefixLen(prog, words[i+1:])
		default:
			return false
		}
	}
	return false
}

func wrapperPrefixLen(prog string, words []swWord) int {
	i := 0
	for i < len(words) {
		t := words[i].text
		switch {
		case isAssignment(t), isDurationWord(t), strings.HasPrefix(t, "--") && len(t) > 2:
			i++
		case strings.HasPrefix(t, "-") && len(t) > 1:
			i += 1 + shortOptArgWords(prog, t)
		default:
			return min(i, len(words))
		}
	}
	return min(i, len(words))
}

func shortOptArgWords(prog, t string) int {
	for k, r := range t[1:] {
		if strings.ContainsRune(wrapperArgOpts(prog), r) {
			if t[1+k+1:] == "" {
				return 1
			}
			return 0
		}
	}
	return 0
}

const maxEnvSplits = 4

func wrapperArgOpts(prog string) string {
	switch prog {
	case "env":
		return "uCSPa"
	case "exec":
		return "a"
	case "timeout":
		return "ks"
	case "nice":
		return "n"
	case "stdbuf":
		return "ioe"
	case "sudo":
		return "ugh"
	case "doas":
		return "uC"
	case "xargs":
		return "nIPdLsEa"
	}
	return ""
}

func isEnvWrapper(prog string) bool {
	return isWrapper(prog) || inSet(prog, "timeout", "setsid", "stdbuf", "nohup", "nice", "time", "command", "env", "exec")
}

func isDurationWord(t string) bool {
	t = strings.TrimRight(t, "smhd")
	if t == "" {
		return false
	}
	for _, r := range t {
		if (r < '0' || r > '9') && r != '.' {
			return false
		}
	}
	return true
}

func splitWords(s string) []swWord {
	var out []swWord
	for f := range strings.FieldsSeq(s) {
		out = append(out, swWord{text: f, raw: f})
	}
	return out
}

func clearsEnvThenSsg(prog string, words []swWord) (bool, int) {
	s := &envScan{prog: prog, words: words, total: len(words)}
	for i := 0; i < len(s.words); i++ {
		switch s.word(i) {
		case scanRestart:
			i = -1
		case scanHit:
			return s.stop(true, i)
		case scanMiss:
			return s.stop(false, i)
		}
	}
	return s.stop(false, len(s.words))
}

const (
	scanNext = iota
	scanRestart
	scanHit
	scanMiss
)

type envScan struct {
	prog                 string
	words                []swWord
	total                int
	splits               int
	cleared, skip, split bool
	valueHit             bool
}

func (s *envScan) stop(hit bool, i int) (bool, int) {
	if s.splits > 0 {
		return hit, s.total
	}
	return hit, i
}

func (s *envScan) word(i int) int {
	t := s.words[i].text
	switch {
	case s.skip:
		s.skip = false
		return scanNext
	case s.split:
		s.split = false
		return s.doSplit(i, t)
	}
	if s.prog == "env" {
		if r, ok := s.envWord(i, t); ok {
			return r
		}
	}
	if r, ok := s.optionWord(i, t); ok {
		return r
	}
	return s.commandWord(i, t)
}

func (s *envScan) optionWord(i int, t string) (result int, ok bool) {
	switch {
	case strings.HasPrefix(t, "--") && len(t) > 2:
		s.skip = longOptTakesWord(s.prog, t)
		return scanNext, true
	case strings.HasPrefix(t, "-") && len(t) > 1:
		return s.shortGroup(i, t), true
	case s.prog == "env" && strings.Contains(t, "="):
		s.noteValue(t)
		return scanNext, true
	}
	return scanNext, false
}

func longOptTakesWord(prog, t string) bool {
	if prog == "env" {
		return !strings.Contains(t, "=") && (longOptIs(t, "unset") || longOptIs(t, "chdir") || longOptIs(t, "argv0"))
	}
	return t == "--unset" || t == "--chdir"
}

func (s *envScan) envWord(i int, t string) (result int, ok bool) {
	switch {
	case t == "-" || longOptIs(t, "ignore-environment"):
		s.cleared = true
		return scanNext, true
	case longOptIs(t, "split-string"):
		if eq := strings.IndexByte(t, '='); eq >= 0 {
			if eq+1 < len(t) {
				return s.doSplit(i, t[eq+1:]), true
			}
			return scanNext, true
		}
		s.split = true
		return scanNext, true
	}
	return scanNext, false
}

func longOptIs(t, full string) bool {
	if len(t) < 3 || t[:2] != "--" {
		return false
	}
	name := strings.ToLower(t[2:])
	if eq := strings.IndexByte(name, '='); eq >= 0 {
		name = name[:eq]
	}
	return name != "" && strings.HasPrefix(full, name)
}

func isClearLongOpt(t string) bool {
	return longOptIs(t, "ignore-environment") || longOptIs(t, "split-string")
}

func (s *envScan) doSplit(i int, str string) int {
	s.splits++
	if s.splits > maxEnvSplits {
		return scanHit
	}
	s.words = append(splitWords(str), s.words[i+1:]...)
	return scanRestart
}

func (s *envScan) shortGroup(i int, t string) int {
	for k, r := range t[1:] {
		if clearsEnvOpt(s.prog, r) {
			s.cleared = true
		}
		if strings.ContainsRune(wrapperArgOpts(s.prog), r) {
			return s.argOpt(i, r, t[1+k+1:])
		}
	}
	return scanNext
}

func clearsEnvOpt(prog string, r rune) bool {
	return (prog == "env" && r == 'i') || (prog == "exec" && r == 'c')
}

func (s *envScan) argOpt(i int, r rune, rest string) int {
	switch {
	case s.prog == "env" && r == 'S' && rest != "":
		return s.doSplit(i, rest)
	case s.prog == "env" && r == 'S':
		s.split = true
	case rest == "":
		s.skip = true
	}
	return scanNext
}

func namesGuardedSubcmd(rest []swWord) bool {
	var g guardState
	for j, w := range rest {
		u := isUnresolvedWord(w)
		if g.hit(w.text, u) || (j == 1 && u && isUnresolvedWord(rest[0])) || hasUnquotedExpansion(w.raw) {
			return true
		}
		g.note(w.text, u)
	}
	return false
}

func isUnresolvedWord(w swWord) bool {
	return strings.ContainsAny(w.raw, "$`") || hasUnquotedExpansion(w.raw)
}

func hasUnquotedExpansion(raw string) bool {
	var q byte
	for i := 0; i < len(raw); i++ {
		c := raw[i]
		if c == '\\' && q != '\'' {
			i++
			continue
		}
		if q == 0 && strings.IndexByte("$`{*?[", c) >= 0 {
			return true
		}
		q = nextQuote(q, c)
	}
	return false
}

type guardState struct{ terminal, disk, unres bool }

func (g *guardState) note(t string, u bool) {
	g.terminal = g.terminal || t == "terminal"
	g.disk = g.disk || t == "disk"
	g.unres = g.unres || u
}

func (g guardState) hit(t string, u bool) bool {
	if g.terminal && (t == "accept" || u) {
		return true
	}
	if g.disk && (isDiskVerb(t) || u) {
		return true
	}
	return g.unres && (t == "accept" || isDiskVerb(t))
}

func isDiskVerb(t string) bool { return t == "run" || t == "auto" }

func guardedResult(rest []swWord) int {
	if namesGuardedSubcmd(rest) {
		return scanHit
	}
	return scanMiss
}

func (s *envScan) commandWord(i int, t string) int {
	prog := progBase(strings.ToLower(t))
	switch {
	case !s.cleared:
		return scanMiss
	case s.valueHit:
		return scanHit
	case prog == "ssg", strings.ContainsAny(s.words[i].raw, "$`"):
		return guardedResult(s.words[i+1:])
	case isEnvWrapper(prog):
		s.prog = prog
	case s.prog != "env" && s.prog != "exec" && isDurationWord(t):
	default:
		return afterProgramResult(prog, s.words[i+1:])
	}
	return scanNext
}

func removeQuotesAndBackslashes(s string) string {
	if !strings.ContainsAny(s, "'\"\\") {
		return s
	}
	return strings.Map(func(r rune) rune {
		if r == '\'' || r == '"' || r == '\\' {
			return -1
		}
		return r
	}, s)
}

func keywordNamesTamperEnv(cmd string) bool {
	cmds := swTokenizeBounded(cmd)
	spent := false
	for _, c := range cmds {
		if c.spent {
			spent = true
			break
		}
	}
	var armed armState
	for _, c := range cmds {
		if !spent {
			armed = 0
		}
		var hit bool
		if armed, hit = wordsNameTamperEnv(c.words, armed); hit {
			return true
		}
	}
	return false
}

func wordsNameTamperEnv(words []swWord, armed armState) (armState, bool) {
	prog := -1
	for i, w := range words {
		switch {
		case inSet(strings.ToLower(w.text), tamperEnvKeywords...), isPrintfV(words, i),
			atCmdKeyword(words, i, &prog):
			armed |= armAll
		case strings.EqualFold(w.text, unsetKeyword):
			armed |= armUnset
		case armed&armAll != 0 && isTamperEnvWord(w.text), armed&armUnset != 0 && strings.EqualFold(w.text, guardFlagName):
			return armed, true
		}
	}
	return armed, false
}

func isPrintfV(words []swWord, i int) bool {
	return words[i].text == "-v" && i > 0 && strings.EqualFold(words[i-1].text, "printf")
}

func isTamperEnvWord(t string) bool {
	if IsTamperEnvName(t) {
		return true
	}
	if len(t) > 2 && strings.HasPrefix(t, "-u") && IsTamperEnvName(t[2:]) {
		return true
	}
	if eq := strings.IndexByte(t, '='); eq > 0 && longOptIs(t, "unset") {
		return IsTamperEnvName(t[eq+1:])
	}
	return false
}

const DaemonEnvReason = "tamper protect: SSG_DB_PATH, or SSG_DAEMON_SOCKET set to the live endpoint, on `ssg daemon` or `ssg serve` " +
	"would put another rule database on the governance daemon of this session. " +
	"A scratch daemon needs its own SIGMASHAKE_HOME (and so its own endpoint)."

var daemonEnvNames = []string{"SSG_DB_PATH", "SIGMASHAKE_HOME", "SIGMASHAKE_TEST_DIR", "SSG_DAEMON_SOCKET"}

func daemonEnvTakeover(tool, cmd string) bool {
	if !isShellTool(tool) || !mentionsDaemonOrServe(cmd) {
		return false
	}
	plain := strings.ReplaceAll(cmd, "\\", "")
	if !runsSsgDaemonOrServe(plain) {
		return false
	}
	vals := daemonEnvValues(plain)
	if len(vals) == 0 {
		return false
	}
	return daemonEnvKeepsEndpoint(vals)
}

func mentionsDaemonOrServe(cmd string) bool {
	low := strings.ToLower(cmd)
	return strings.Contains(low, "ssg") && (strings.Contains(low, "daemon") || strings.Contains(low, "serve"))
}

func daemonEnvValues(plain string) map[string]envValue {
	vals := map[string]envValue{}
	for _, c := range swTokenizeBounded(plain) {
		if c.merged {
			continue
		}
		for _, w := range c.words {
			recordDaemonEnv(vals, w)
		}
	}
	return vals
}

func recordDaemonEnv(vals map[string]envValue, w swWord) {
	if !isAssignment(w.text) {
		return
	}
	eq := strings.IndexByte(w.text, '=')
	for _, name := range daemonEnvNames {
		if strings.EqualFold(w.text[:eq], name) {
			vals[name] = envValue{text: w.text[eq+1:], unresolved: strings.ContainsAny(w.raw, "$`")}
		}
	}
}

func daemonEnvKeepsEndpoint(vals map[string]envValue) bool {
	return daemonEnvKeepsEndpointOf(vals, config.Dir(), config.DaemonSocketPath(), runtime.GOOS == "windows")
}

func daemonEnvKeepsEndpointOf(vals map[string]envValue, realDir, realSock string, win bool) bool {
	moved := daemonHomeMoved(vals, realDir, win)
	if v, ok := vals["SSG_DAEMON_SOCKET"]; ok {
		if !v.resolvedPath(win) || samePathText(v.text, realSock, win) {
			return true
		}
		moved = true
	}
	_, hasDB := vals["SSG_DB_PATH"]
	return hasDB && !moved
}

func daemonHomeMoved(vals map[string]envValue, realDir string, win bool) bool {
	if v, ok := vals["SIGMASHAKE_HOME"]; ok && v.resolvedPath(win) && !samePathText(v.text, realDir, win) {
		return true
	}
	v, ok := vals["SIGMASHAKE_TEST_DIR"]
	return ok && v.resolvedPath(win) && !samePathText(v.text+"/.sigmashake", realDir, win)
}

func samePathText(a, b string, win bool) bool {
	if !win {
		return filepath.Clean(a) == filepath.Clean(b)
	}
	ka, kb := winPathKey(a), winPathKey(b)
	return ka == kb || ka == driveLess(kb) || driveLess(ka) == kb
}

func winPathKey(p string) string {
	return path.Clean(drivePosixAbs(foldPath(p)))
}

func driveLess(key string) string {
	if len(key) > 3 && key[0] == '/' && isASCIILetter(key[1]) && key[2] == '/' {
		return key[2:]
	}
	return key
}

type envValue struct {
	text       string
	unresolved bool
}

func (v envValue) resolvedPath(win bool) bool {
	if v.unresolved || strings.ContainsAny(v.text, "$`~") {
		return false
	}
	if !win {
		return filepath.IsAbs(v.text)
	}
	if len(v.text) >= 2 && isPathSepByte(v.text[0]) && isPathSepByte(v.text[1]) {
		return false
	}
	return startsDriveWord(v.text, 0) || msysDriveWord(v.text)
}

func msysDriveWord(s string) bool {
	return len(s) >= 2 && s[0] == '/' && isASCIILetter(s[1]) && (len(s) == 2 || s[2] == '/')
}

func runsSsgDaemonOrServe(s string) bool {
	low := strings.ToLower(s)
	for from := 0; ; {
		i := strings.Index(low[from:], "ssg")
		if i < 0 {
			return false
		}
		start := from + i
		from = start + 1
		if ssgIsProgramWord(low, start) && daemonWordFollows(low[start+3:]) {
			return true
		}
	}
}

func isLowerAlnum(b byte) bool {
	return (b >= '0' && b <= '9') || (b >= 'a' && b <= 'z')
}

func ssgIsProgramWord(low string, start int) bool {
	if start > 0 {
		if p := low[start-1]; p == '_' || p == '-' || isLowerAlnum(p) {
			return false
		}
	}
	if start+3 < len(low) {
		if n := low[start+3]; n == '_' || isLowerAlnum(n) {
			return false
		}
	}
	return true
}

func daemonWordFollows(rest string) bool {
	if j := strings.IndexAny(rest, ";&|\n"); j >= 0 {
		rest = rest[:j]
	}
	for _, f := range strings.FieldsFunc(rest, func(r rune) bool {
		return r == ' ' || r == '\t' || r == '\'' || r == '"' || r == '(' || r == ')'
	}) {
		if f == "daemon" || f == "serve" {
			return true
		}
	}
	return false
}
