package goengine

import "strings"

func commentCanRun(s string) bool {
	return strings.ContainsAny(s, ";&|`<>") || strings.Contains(s, "$(")
}

func escapedBlankBefore(s string, i int) bool {
	if i < 2 || (s[i-1] != ' ' && s[i-1] != '\t') {
		return false
	}
	if s[i-2] == '/' {
		return true
	}
	n := 0
	for k := i - 2; k >= 0 && s[k] == '\\'; k-- {
		n++
	}
	return n%2 == 1
}

func (lx *swLexer) markRun(i, end int) {
	if lx.runFrom < 0 && escapedBlankBefore(lx.s, i) && commentCanRun(lx.s[i:end]) {
		lx.runFrom = i
	}
}

func (c *swCtx) scanComments(cmd swCmd, depth int) bool {
	return c.scanSkipped(cmd) || c.scanSkippedLine(cmd, depth)
}

func (c *swCtx) scanSkippedLine(cmd swCmd, depth int) bool {
	if cmd.afterSkip == "" {
		return false
	}
	cwd, old, stack := c.cwd, c.oldCwd, append([]int(nil), c.stack...)
	hit := c.scan(strings.ReplaceAll(cmd.afterSkip, "#", " "), depth+1)
	c.cwd, c.oldCwd, c.stack = cwd, old, stack
	return hit
}

func blankEscapeLen(s string, i int) int {
	if s[i] != '\\' || i+1 >= len(s) {
		return 0
	}
	switch s[i+1] {
	case 'n', 't', 'r':
		return letterEscapeLen(s, i)
	case 'x':
		return hexEscapeLen(s, i)
	case 'u':
		return unicodeEscapeLen(s, i)
	case '0', '1':
		return octalEscapeLen(s, i)
	case 'U':
		return longUnicodeEscapeLen(s, i)
	case 'N':
		return namedEscapeLen(s, i)
	}
	return 0
}

func letterEscapeLen(s string, i int) int {
	if i+2 >= len(s) || !isSegmentByte(s[i+2]) || slashWordBefore(s, i) || programWordAfter(s, i+2) && !windowsWordBefore(s, i) {
		return 2
	}
	return 0
}

func programWordAfter(s string, from int) bool {
	if !isIdentChar(s[from]) {
		return false
	}
	k := from
	for k < len(s) && k-from < pathWordLimit && isSegmentByte(s[k]) {
		k++
	}
	return k < len(s) && (s[k] == ' ' || s[k] == '\t')
}

func windowsWordBefore(s string, i int) bool {
	sig, win := scanWordBefore(s, i)
	return win || sig && !commandWordAfter(s, i+2)
}

func scanWordBefore(s string, i int) (sig, win bool) {
	for k := i - 1; k >= 0 && i-k <= pathWordLimit; k-- {
		switch {
		case windowsByteAt(s, k, i):
			return sig, true
		case strings.IndexByte(" \t\r\n'\"`;|&()<>=", s[k]) >= 0:
			return sig, false
		case dotSigEndsAt(s, k):
			sig = true
		}
	}
	return sig, false
}

func windowsByteAt(s string, k, i int) bool {
	if s[k] == ':' {
		return true
	}
	return s[k] == '\\' && !(k+1 < i && strings.IndexByte("ntr", s[k+1]) >= 0)
}

func dotSigEndsAt(s string, k int) bool {
	return (s[k] == 'g' || s[k] == 'G') && k >= 3 && strings.EqualFold(s[k-3:k+1], ".sig")
}

const escapeCommandWords = " rm rg ln cp mv cat sh bash zsh ls tee sed grep find python python3 node echo " +
	"chmod touch dd tar perl ruby sort head tail xargs env sudo cd tr awk curl wget git " +
	"unlink truncate shred rsync install mkdir rmdir chattr mktemp "

func commandWordAfter(s string, from int) bool {
	k := from
	for k < len(s) && k-from < 9 && isSegmentByte(s[k]) {
		k++
	}
	return k > from && k-from <= 8 && strings.Contains(escapeCommandWords, " "+strings.ToLower(s[from:k])+" ")
}

func hexEscapeLen(s string, i int) int {
	if hexIsBlank(s, i+2) {
		return 4
	}
	return 0
}

func unicodeEscapeLen(s string, i int) int {
	if i+5 < len(s) && s[i+2] == '0' && s[i+3] == '0' && hexIsBlank(s, i+4) {
		return 6
	}
	return 0
}

func octalEscapeLen(s string, i int) int {
	if s[i+1] == '1' {
		return shortOctalLen(s, i)
	}
	if i+3 < len(s) && s[i+2] == '1' && octalBlankDigit(s[i+3]) {
		return 4
	}
	if i+4 < len(s) && s[i+2] == '0' && s[i+3] == '1' && octalBlankDigit(s[i+4]) {
		return 5
	}
	return 0
}

func shortOctalLen(s string, i int) int {
	if i+2 >= len(s) || !octalBlankDigit(s[i+2]) {
		return 0
	}
	if i+3 < len(s) && s[i+3] >= '0' && s[i+3] <= '7' {
		return 0
	}
	return 3
}

func octalBlankDigit(c byte) bool {
	return c == '2' || c == '1' || c == '5'
}

func longUnicodeEscapeLen(s string, i int) int {
	if i+9 < len(s) && s[i+2:i+8] == "000000" && hexIsBlank(s, i+8) {
		return 10
	}
	return 0
}

var namedEscapeNames = []string{"LINE FEED", "CARRIAGE RETURN", "CHARACTER TABULATION", "NEW LINE"}

func namedEscapeLen(s string, i int) int {
	if i+2 >= len(s) || s[i+2] != '{' {
		return 0
	}
	for _, n := range namedEscapeNames {
		end := i + 3 + len(n)
		if end < len(s) && s[end] == '}' && strings.EqualFold(s[i+3:end], n) {
			return end + 1 - i
		}
	}
	return 0
}

func slashWordBefore(s string, i int) bool {
	for k := i - 1; k >= 0 && i-k <= pathWordLimit; k-- {
		switch {
		case s[k] == '/':
			return true
		case strings.IndexByte(" \t\r\n'\"`;|&()<>=", s[k]) >= 0:
			return false
		}
	}
	return false
}

func hexIsBlank(s string, i int) bool {
	if i+1 >= len(s) || s[i] != '0' {
		return false
	}
	switch s[i+1] {
	case 'a', 'A', 'd', 'D', '9':
		return true
	}
	return false
}

func checkHardBlocksWideEscapes(tool, cmd, path, cwd string, ruleWriteEnforcement bool, b *scanBudget) (HardBlockCode, bool, bool) {
	alt, ok := wideEscapeBlankText(cmd)
	if !ok || !lineMentionsDataHome(cmd) {
		return HardBlockAllow, false, false
	}
	own := &scanBudget{}
	code, floorOnly := checkHardBlocksCore(tool, alt, path, cwd, ruleWriteEnforcement, false, own)
	if code == HardBlockAllow {
		return code, false, false
	}
	if own.hit {
		b.hit = true
	}
	return code, floorOnly, true
}

func lineMentionsDataHome(raw string) bool {
	f := foldPath(raw)
	if strings.Contains(f, ".sig") {
		return true
	}
	if strings.ContainsAny(f, "*?[") && hasDotGlobWord(f) {
		return true
	}
	for _, a := range foldedDataHomeAnchors() {
		if a = strings.TrimRight(a, "/"); a != "" && strings.Contains(f, a) {
			return true
		}
	}
	return false
}

func hasDotGlobWord(f string) bool {
	for w := range strings.FieldsSeq(f) {
		if dotGlobWord(searchQuoteStripper.Replace(w)) {
			return true
		}
	}
	return false
}

func dotGlobWord(w string) bool {
	if !strings.ContainsAny(w, "*?[") {
		return false
	}
	if w[0] == '~' || w[0] == '$' {
		return true
	}
	if strings.ContainsAny(w, "()<>|&;=,$`") {
		return false
	}
	for seg := range strings.SplitSeq(w, "/") {
		if len(seg) > 1 && seg[0] == '.' && seg[1] != '.' && strings.ContainsAny(seg, "*?[") {
			return true
		}
	}
	return false
}

func wideEscapeBlankText(s string) (string, bool) {
	if strings.IndexByte(s, '\\') < 0 {
		return "", false
	}
	var b []byte
	for i := 0; i < len(s); i++ {
		n := blankEscapeLen(s, i)
		if n == 0 {
			continue
		}
		if b == nil {
			b = []byte(s)
		}
		for k := 0; k < n; k++ {
			b[i+k] = ' '
		}
		i += n - 1
	}
	if b == nil {
		return "", false
	}
	return string(b), true
}

func sortOutputValues(args []string) []string {
	var out []string
	for i := 0; i < len(args); i++ {
		a := searchQuoteStripper.Replace(args[i])
		if a == "--" {
			break
		}
		val, found, needNext := sortOutputOption(a)
		if !found {
			continue
		}
		if needNext {
			if i+1 >= len(args) {
				break
			}
			val = searchQuoteStripper.Replace(args[i+1])
		}
		out = append(out, val)
	}
	return out
}

func sortOutputOption(a string) (val string, found, needNext bool) {
	switch {
	case len(a) < 2 || a[0] != '-':
		return "", false, false
	case a[1] == '-':
		name, v, has := strings.Cut(a[2:], "=")
		if name == "" || !strings.HasPrefix("output", name) {
			return "", false, false
		}
		return v, true, !has
	}
	j := strings.IndexAny(a, "oO")
	if j < 0 {
		return "", false, false
	}
	return a[j+1:], true, j+1 == len(a)
}

func (c *swCtx) sortOutputHit(h string, rest []swWord) bool {
	if !isSortProgram(h) {
		return false
	}
	words := make([]string, len(rest))
	for i, w := range rest {
		words[i] = w.text
	}
	for _, v := range sortOutputValues(words) {
		if c.target(v) || c.target(strings.TrimPrefix(v, "=")) {
			return true
		}
	}
	return false
}

func tmpdirAssignValues(words []string) []string {
	var out []string
	for _, w := range words {
		w = searchQuoteStripper.Replace(w)
		if len(w) > 7 && strings.EqualFold(w[:7], "tmpdir=") {
			out = append(out, w[7:])
		}
	}
	return out
}

func sortTmpdirNamesTarget(prefix []string, cwdIn bool) bool {
	for _, v := range tmpdirAssignValues(prefix) {
		if sortTempNamesTarget([]string{"-T", v}, cwdIn) {
			return true
		}
	}
	return false
}

func (c *swCtx) sortTmpdirHit(h string, prefix []swWord) bool {
	if !isSortProgram(h) {
		return false
	}
	words := make([]string, len(prefix))
	for i, w := range prefix {
		words[i] = w.text
	}
	for _, v := range tmpdirAssignValues(words) {
		if c.target(v) || c.target(strings.TrimPrefix(v, "=")) {
			return true
		}
	}
	return sortTmpdirNamesTarget(words, c.cwdInRules())
}

func sortGlobBlocks(tool, cmd, folded string, tainted bool) bool {
	if tainted || !isShellTool(tool) {
		return false
	}
	if sortGlobLineHit(folded) {
		return true
	}
	if !strings.ContainsAny(cmd, "*?[") || !strings.ContainsAny(cmd, "'\"\\") {
		return false
	}
	return sortGlobLineHit(foldPath(unquoteWordText(cmd)))
}

func unquoteWordText(s string) string {
	if !strings.ContainsAny(s, "'\"\\") {
		return s
	}
	b := make([]byte, 0, len(s))
	for i := 0; i < len(s); i++ {
		switch c := s[i]; {
		case c == '\'' || c == '"':
		case c == '\\' && i+1 < len(s) && s[i+1] != ' ' && s[i+1] != '\t' && s[i+1] != '\n':
		default:
			b = append(b, c)
		}
	}
	return string(b)
}

func rulesGapTmpdir(prog string, before []string, here, cwdIn bool) bool {
	return here && isSortProgram(prog) && sortTmpdirNamesTarget(before, cwdIn)
}

func sortGlobLineHit(folded string) bool {
	if !strings.Contains(folded, "sort") || !strings.ContainsAny(folded, "*?[") {
		return false
	}
	s := sortGlobScan{words: splitPieceWords(folded), first: true}
	for i := range s.words {
		if s.word(i) {
			return true
		}
	}
	return false
}

func splitPieceWords(s string) []string {
	if strings.IndexAny(s, ";|&()`") < 0 {
		return strings.Fields(s)
	}
	b := make([]byte, 0, len(s)*3)
	for i := 0; i < len(s); i++ {
		if strings.IndexByte(";|&()`", s[i]) >= 0 {
			b = append(b, ' ', s[i], ' ')
			continue
		}
		b = append(b, s[i])
	}
	return strings.Fields(string(b))
}

type sortGlobScan struct {
	words  []string
	first  bool
	sorted bool
	piece  bool
}

func pieceEnds(w string) (start, end bool) {
	return strings.IndexByte(";|&(){}`", w[0]) >= 0, strings.IndexByte(";|&()`", w[len(w)-1]) >= 0
}

func (s *sortGlobScan) word(i int) bool {
	w := s.words[i]
	start, end := pieceEnds(w)
	if start {
		s.piece, s.sorted = false, false
	}
	hit := s.read(i, searchQuoteStripper.Replace(strings.Trim(w, "()`;|&{}")))
	if end {
		s.piece, s.sorted = false, false
	}
	return hit
}

func (s *sortGlobScan) read(i int, t string) bool {
	if len(t) > 7 && strings.EqualFold(t[:7], "tmpdir=") {
		s.piece = s.piece || sortTempGlobHit(t[7:])
		return false
	}
	if !isSortProgram(progBase(t)) {
		return false
	}
	if s.first {
		s.first = false
		if sortFirstWordHit(s.words, i) {
			return true
		}
	}
	if !s.sorted {
		s.sorted = true
		if s.pieceHit(i) {
			return true
		}
	}
	return s.piece
}

func (s *sortGlobScan) pieceHit(i int) bool {
	end := i + 1
	if _, e := pieceEnds(s.words[i]); !e {
		for end < len(s.words) {
			start, e := pieceEnds(s.words[end])
			if start {
				break
			}
			end++
			if e {
				break
			}
		}
	}
	for _, v := range sortTempValues(s.words[i+1 : end]) {
		if sortTempGlobHit(strings.TrimPrefix(v, "=")) {
			return true
		}
	}
	return false
}

func sortFirstWordHit(words []string, i int) bool {
	for _, v := range sortTempValues(words[i+1:]) {
		if sortTempGlobHit(strings.TrimPrefix(v, "=")) {
			return true
		}
	}
	for _, v := range tmpdirAssignValues(words[:i]) {
		if sortTempGlobHit(v) {
			return true
		}
	}
	return false
}

func sortTempGlobHit(v string) bool {
	if !isGlobWord(v) {
		return false
	}
	f := strings.TrimRight(foldPath(v), "/")
	if f == "" {
		return false
	}
	if cdGlobIsDataHome(f) || globDirIsAnchor(f) {
		return true
	}
	_, ok := rulesDirGlobWord(f, foldedDataHomeAnchors())
	return ok
}
