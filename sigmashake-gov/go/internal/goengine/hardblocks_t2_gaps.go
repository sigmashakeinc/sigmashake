package goengine

import "strings"

var rulesWriterPrograms = []string{
	"unlink", "shred", "touch", "install", "ginstall", "rsync", "dd", "patch",
	"mkfifo", "sponge", "ditto", "unzip", "wget",
}

var rulesXargsWriters = []string{
	"rm", "unlink", "shred", "truncate", "mv", "cp", "tee", "touch", "chmod", "chown", "install",
	"rsync", "patch", "dd", "sponge", "sed", "gsed", "perl", "ruby",
}

var gitTreeWriters = []string{"checkout", "restore", "clean", "stash", "apply"}

func namesRulesPiece(text string) bool {
	return strings.Contains(text, rulesDirSuffix) || namesRulesDirBare(text)
}

func pieceWords(text string) []string {
	f := strings.Fields(text)
	for i := range f {
		f[i] = dequoteShellWord(f[i])
	}
	return f
}

func commandCandidates(words []string) ([]int, bool) {
	i := 0
	for i < len(words) && (isAssignment(words[i]) || isKeyword(words[i])) {
		i++
	}
	if i >= len(words) {
		return nil, false
	}
	if !isWrapper(progBase(words[i])) {
		return []int{i}, false
	}
	var out []int
	xargs := false
	for k := i; k < len(words); k++ {
		out = append(out, k)
		xargs = xargs || progBase(words[k]) == "xargs"
	}
	return out, xargs
}

func rulesGapVerbs(f string, cwdIn bool) bool { return rulesGapVerbsAt(f, cwdIn, 0) }

func rulesGapVerbsAt(f string, cwdIn bool, depth int) bool {
	if !cwdIn && !strings.Contains(f, "rules") {
		return false
	}
	fed := false
	for _, p := range splitPipePieces(f) {
		text := f[p.start:p.end]
		here := cwdIn || namesRulesPiece(text)
		if rulesGapPieceAt(text, here, fed, cwdIn, depth) {
			return true
		}
		fed = p.pipeNext && (fed || here)
	}
	return false
}

func rulesGapPiece(text string, here, fed, cwdIn bool) bool {
	return rulesGapPieceAt(text, here, fed, cwdIn, 0)
}

func rulesGapPieceAt(text string, here, fed, cwdIn bool, depth int) bool {
	if !here && !fed {
		return false
	}
	words := pieceWords(text)
	if rulesGapShellBody(words, cwdIn, depth) {
		return true
	}
	return rulesGapPieceWords(words, here, fed, cwdIn)
}

func rulesGapPieceWords(words []string, here, fed, cwdIn bool) bool {
	cands, viaXargs := commandCandidates(words)
	xargsFed := viaXargs && fed
	if rulesGapTooMany(words, cands) {
		return here || xargsFed
	}
	for _, k := range cands {
		prog := progBase(words[k])
		if rulesGapCandidate(prog, words[k+1:], here, xargsFed, cwdIn) || rulesGapTmpdir(prog, words[:k], here, cwdIn) ||
			rulesGapApplet(words, k, here, xargsFed, cwdIn) {
			return true
		}
	}
	return false
}

func rulesGapCandidate(prog string, args []string, here, xargsFed, cwdIn bool) bool {
	return (here && rulesGapCommand(prog, args, cwdIn)) || (xargsFed && rulesXargsWriter(prog, args))
}

func rulesGapTooMany(words []string, cands []int) bool {
	n := 0
	for _, k := range cands {
		if rulesGapReadsArgs(progBase(words[k])) {
			if n++; n > rulesGapScanLimit {
				return true
			}
		}
	}
	return false
}

const rulesGapScanLimit = 16

func rulesGapReadsArgs(prog string) bool {
	return inSet(prog, "awk", "gawk", "mawk", "nawk", "sort", "gsort", "tar", "curl", "uniq", "git", "sed", "gsed", "perl", "ruby", "find", "gfind", "busybox", "toybox") ||
		psRulesFileVerb(prog)
}

func rulesGapCommand(prog string, args []string, cwdIn bool) bool {
	switch {
	case inSet(prog, rulesWriterPrograms...):
		return true
	case inSet(prog, "awk", "gawk", "mawk", "nawk"):
		return anyWordHas(args, "inplace")
	case isSortProgram(prog):
		return sortWritesRules(args, cwdIn)
	case prog == "tar":
		return tarExtracts(textWords(args))
	case psRulesFileVerb(prog):
		return rulesGapDownload(prog, args, cwdIn)
	case prog == "git":
		return gitTreeWrites(args)
	default:
		return rulesGapCommandOther(prog, args, cwdIn)
	}
}

func rulesXargsWriter(prog string, args []string) bool {
	if !inSet(prog, rulesXargsWriters...) {
		return false
	}
	switch prog {
	case "sed", "gsed":
		return sedArgsInPlace(args)
	case "perl", "ruby":
		return inPlaceOptions(strings.Join(args, " "))
	}
	return true
}

func sedArgsInPlace(args []string) bool {
	for _, a := range args {
		if strings.HasPrefix(a, "--in") || (strings.HasPrefix(a, "-") && !strings.HasPrefix(a, "--") && strings.Contains(a, "i")) {
			return true
		}
	}
	return false
}

func anyWordHas(words []string, text string) bool {
	for _, w := range words {
		if strings.Contains(w, text) {
			return true
		}
	}
	return false
}

func textWords(words []string) []swWord {
	out := make([]swWord, len(words))
	for i, w := range words {
		out[i] = swWord{text: w, raw: w}
	}
	return out
}

func curlWritesFile(args []string) bool {
	for _, a := range args {
		switch {
		case strings.HasPrefix(a, "--"):
			if strings.HasPrefix(a, "--o") {
				return true
			}
		case strings.HasPrefix(a, "-") && strings.Contains(a, "o"):
			return true
		}
	}
	return false
}

func gitTreeWrites(args []string) bool {
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "" || a[0] != '-' {
			return inSet(a, gitTreeWriters...)
		}
		if inSet(a, "-c", "--git-dir", "--work-tree", "--namespace") {
			i++
		}
	}
	return false
}

func uniqOperands(args []string) []string {
	var ops []string
	opts := true
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case opts && a == "--":
			opts = false
		case opts && len(a) > 1 && a[0] == '-':
			if inSet(a, "-f", "-s", "-w", "--skip-fields", "--skip-chars", "--check-chars") {
				i++
			}
		default:
			ops = append(ops, a)
		}
	}
	return ops
}

func mayChangeDirLine(f string) bool {
	return strings.Contains(f, "cd") || strings.Contains(f, "pushd") || strings.Contains(f, "popd") ||
		strings.Contains(f, "location") || strings.Contains(f, "chdir") ||
		strings.Contains(f, "sl ") || strings.Contains(f, "sl\t") || strings.Contains(f, "sl\n")
}

func rulesCdChainWrites(f string) bool { return rulesCdChainWritesBare(f, true) }

func rulesCdChainWritesBare(f string, bare bool) bool {
	if (!strings.Contains(f, "rules") && strings.IndexAny(f, "?*[") < 0 && !quotedRulesName(f, bare)) || !mayChangeDirLine(f) {
		return false
	}
	return rulesCdChainScan(f, cdReadFirstWord, bare) || rulesCdChainScan(f, cdReadWide, bare) ||
		(psCdNameInLine(f) && rulesCdChainScan(f, cdReadWidePs, bare)) ||
		(strings.ContainsAny(f, "<>") && (rulesCdChainScan(f, cdReadWideRedir, bare) ||
			(psCdNameInLine(f) && rulesCdChainScan(f, cdReadWidePsRedir, bare))))
}

func cdOperandOf(words []string) (string, bool) {
	op, _, ok := cdOperandMore(words)
	return op, ok
}

func cdOperandMore(words []string) (op string, more, ok bool) {
	i := 0
	for i < len(words) && isAssignment(words[i]) {
		i++
	}
	if i >= len(words) || !inSet(progBase(words[i]), "cd", "pushd") {
		return "", false, false
	}
	for k, w := range words[i+1:] {
		if w == "-" || !strings.HasPrefix(w, "-") {
			rest := words[i+1+k:]
			op, n := cdJoinSubstN(rest)
			return op, cdMoreAfter(rest, n), true
		}
	}
	return "~", false, true
}

func cdJoinSubst(ws []string) string {
	op, _ := cdJoinSubstN(ws)
	return op
}

func cdJoinSubstN(ws []string) (string, int) {
	if !strings.ContainsAny(ws[0], "$`") {
		return ws[0], 1
	}
	depth, tick := 0, false
	end := 0
	for end < len(ws) {
		for k := 0; k < len(ws[end]); k++ {
			switch ws[end][k] {
			case '(':
				depth++
			case ')':
				depth--
			case '`':
				tick = !tick
			}
		}
		end++
		if depth <= 0 && !tick {
			break
		}
	}
	if end == 1 {
		return ws[0], 1
	}
	return strings.Join(ws[:end], " "), end
}

const rulesCwdWindow = 256

type rulesCwd struct {
	segs   []string
	rooted bool
	lost   bool
	open   bool
	unk    bool
	plain  bool
	dh     bool
	up     bool
}

func (c *rulesCwd) cd(op string) {
	c.cdMore(op, false)
}

func (c *rulesCwd) cdMore(op string, more bool) {
	switch {
	case op == "-" || op == "~":
		c.set(false, "~")
	case c.cdTildeOldCur(op, more):
	case strings.ContainsAny(op, "$`*?[{"):
		c.cdExpanded(op, more)
	case strings.HasPrefix(op, "~") || strings.HasPrefix(op, "/"):
		c.set(op[0] == '/', "")
		c.walk(op)
		c.moreUnknown(more)
	default:
		c.walk(op)
		c.moreUnknown(more)
	}
}

func cdPlainLast(op string) (string, bool) {
	op = strings.TrimRight(op, "/\\\"'")
	i := strings.LastIndexAny(op, "/\\")
	last := op[i+1:]
	bash := strings.ReplaceAll(op[strings.LastIndexByte(op, '/')+1:], "\\", "")
	if !cdNameOnly(last) || cdSubstOpen(op[:i+1]) || cdDataHomeSeg(last) || cdDataHomeSeg(bash) ||
		strings.EqualFold(winSegTrim(last), "rules") || strings.EqualFold(winSegTrim(bash), "rules") {
		return "", false
	}
	return last, true
}

func cdNameOnly(seg string) bool {
	switch seg {
	case "", ".", "..":
		return false
	}
	for k := 0; k < len(seg); k++ {
		if !cdNameByte(seg[k]) {
			return false
		}
	}
	return true
}

func cdSubstOpen(text string) bool {
	depth, tick := 0, false
	for k := 0; k < len(text); k++ {
		switch text[k] {
		case '(', '{':
			depth++
		case ')', '}':
			depth--
		case '`':
			tick = !tick
		}
	}
	return depth != 0 || tick
}

func cdNameByte(c byte) bool {
	switch {
	case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9', c >= 0x80:
		return true
	}
	switch c {
	case '.', '_', '-', '+', '@', '%', ',', '=', ':':
		return true
	}
	return false
}

func (c *rulesCwd) set(rooted bool, first string) {
	c.segs, c.rooted, c.lost, c.open, c.unk, c.plain, c.dh, c.up = c.segs[:0], rooted, false, false, false, false, false, false
	if first != "" {
		c.segs = append(c.segs, first)
	}
}

func (c *rulesCwd) walk(op string) {
	for op != "" {
		seg := op
		if i := strings.IndexByte(op, '/'); i >= 0 {
			seg, op = op[:i], op[i+1:]
		} else {
			op = ""
		}
		switch seg {
		case "", ".":
		case "..":
			c.pop()
		default:
			c.plain = false
			c.unk = c.dh || c.up
			c.push(seg)
		}
	}
}

func (c *rulesCwd) push(seg string) {
	c.segs = append(c.segs, seg)
	if n := len(c.segs); n > 2*rulesCwdWindow {
		copy(c.segs, c.segs[n-rulesCwdWindow:])
		c.segs, c.lost = c.segs[:rulesCwdWindow], true
	}
}

func (c *rulesCwd) pop() {
	c.plain = false
	n := len(c.segs)
	switch {
	case n > 0 && c.segs[n-1] != "..":
		if n == 1 && c.segs[0] == "?" {
			c.unk = true
		}
		c.segs = c.segs[:n-1]
	case n == 0 && c.lost:
		c.set(false, "?")
		c.open = true
	case !c.rooted:
		c.push("..")
		c.unk = true
	}
}

func (c *rulesCwd) inRulesDir() bool {
	n := len(c.segs)
	if c.open || n >= 2 && winSegTrim(c.segs[n-1]) == "rules" && winSegTrim(c.segs[n-2]) == ".sigmashake" {
		return true
	}
	if c.dh {
		for k := 0; k < n; k++ {
			if winSegTrim(c.segs[k]) == "rules" {
				return true
			}
		}
	}
	return false
}

func namesOutputOption(text string) bool {
	for w := range strings.FieldsSeq(text) {
		head, _, _ := strings.Cut(bareOptionText(w), "=")
		if len(head) >= 3 && strings.HasPrefix("--output", head) {
			return true
		}
	}
	return false
}

func searchExemptRaw(raw string) bool {
	return !strings.ContainsAny(raw, "#\n") && searchExemptLine(foldPath(raw)) && searchRawPrograms(raw)
}

func searchRawPrograms(raw string) bool {
	segments := strings.Split(raw, "|")
	first := strings.Fields(segments[0])
	if len(first) == 0 || !searchLineProgram(first[0]) {
		return false
	}
	for _, s := range segments[1:] {
		if w := strings.Fields(s); len(w) > 0 && w[0] != strings.ToLower(w[0]) {
			return false
		}
	}
	return true
}

func searchCaseSplit(raw, folded string) bool {
	return hasUpperASCII(raw) && strings.Contains(folded, "rules") && searchExemptLine(folded) && !searchExemptRaw(raw)
}

func rulesCaseSplitBlocks(raw string, f checkHardBlocksCoreForms) bool {
	return searchCaseSplit(raw, f.foldedCmd) &&
		checkHardBlocksCoreAny3(f.foldedCmd, f.canonCmd, f.cleanCmd, shellWritesRulesNoExempt)
}

func rulesWriterTriggers(f string, hasDir bool) bool {
	return rulesRunTriggers(f, hasDir) || rulesGapVerbs(f, false)
}

func hasUpperASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= 'A' && s[i] <= 'Z' {
			return true
		}
	}
	return false
}

const noSearchPrefix = "x ; "

func shellWritesRulesNoExempt(folded string) bool {
	return shellWritesRules(noSearchPrefix + folded)
}

var codeRunners = []string{"system", "popen", "exec", "spawn", "subprocess", "shell_exec", "passthru", "`"}

var codeShellDeleteVerbs = []string{"rm ", "rm,", "rmdir", "unlink", "shred", "mv ", "-delete"}

func codeRunsShellDelete(code string) bool {
	runs := false
	for _, r := range codeRunners {
		if strings.Contains(code, r) {
			runs = true
			break
		}
	}
	if !runs {
		return false
	}
	for _, v := range codeShellDeleteVerbs {
		if containsAtWordStart(code, v) {
			return true
		}
	}
	return false
}

func escapesAsBlanks(s string) string {
	if strings.IndexByte(s, '\\') < 0 {
		return ""
	}
	b := []byte(s)
	changed := false
	for i := 0; i+1 < len(b); i++ {
		if isBlankEscape(b, i) {
			b[i], b[i+1] = ' ', ' '
			changed = true
			i++
		}
	}
	if !changed {
		return ""
	}
	return string(b)
}

func isBlankEscape(s []byte, i int) bool {
	return s[i] == '\\' && (s[i+1] == 'n' || s[i+1] == 't' || s[i+1] == 'r') && (i+2 >= len(s) || !isSegmentByte(s[i+2]))
}

func escapeBlankForms(raw string) []string {
	b := escapesAsBlanks(raw)
	if b == "" {
		return nil
	}
	bf := foldPath(b)
	return []string{bf, cleanDotDot(canonPath(bf, true), true)}
}

func isAwkProgram(h string) bool {
	return inSet(h, "awk", "gawk", "mawk", "nawk")
}
