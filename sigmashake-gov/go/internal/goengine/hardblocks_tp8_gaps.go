package goengine

import (
	"encoding/base64"
	"strings"
	"unicode/utf16"
)

const (
	psEncodedMax   = 65536
	psNestTextMax  = 32
	psNestBytesMax = 262144
	psNestDepth    = 3
	psCostTextCap  = 600
	psNestCostMax  = 3*(psCostTextCap*psCostTextCap+psCostTextCap) + 4*psCostTextCap
)

type psNest struct {
	texts, bytes int
	cost         int
	wordsRead    int
	overEnc      bool
	overCost     bool
}

type psText struct {
	text string
	ps   bool
}

func psCostlyByte(c byte) bool {
	return c == '/' || c == '~' || splitCostlyByte(c)
}

func psTextCost(text string) int {
	w := min(len(text), psCostTextCap)
	costly := 0
	for i := 0; i < len(text) && costly < psCostTextCap; i++ {
		if psCostlyByte(text[i]) {
			costly++
		}
	}
	return w*costly + w
}

func (s *psNest) charge(text string) bool {
	if c := psTextCost(text); s.cost+c <= psNestCostMax {
		s.cost += c
		return true
	}
	return false
}

type psOptKind int

const (
	psOptOther psOptKind = iota
	psOptCommand
	psOptEncoded
	psOptFile
)

func toLowerASCII(c byte) byte {
	if c >= 'A' && c <= 'Z' {
		return c + 'a' - 'A'
	}
	return c
}

func containsFoldASCII(s, sub string) bool {
	for i := 0; i+len(sub) <= len(s); i++ {
		j := 0
		for j < len(sub) && toLowerASCII(s[i+j]) == sub[j] {
			j++
		}
		if j == len(sub) {
			return true
		}
	}
	return false
}

func psMayNest(cmd string) bool {
	return containsFoldASCII(cmd, "pwsh") || containsFoldASCII(cmd, "powershell")
}

func isPsProgram(text string) bool {
	switch progBase(foldPath(text)) {
	case "pwsh", "pwsh-preview", "powershell", "powershell_ise":
		return true
	}
	return false
}

func psDashTrim(t string) (string, bool) {
	switch {
	case t == "":
		return "", false
	case t[0] == '-' || t[0] == '/':
		return t[1:], true
	case len(t) >= 3 && t[0] == 0xE2 && t[1] == 0x80 && t[2] >= 0x93 && t[2] <= 0x95:
		return t[3:], true
	}
	return "", false
}

func psOptionKind(t string) (kind psOptKind, val string, hasVal bool) {
	name, ok := psDashTrim(t)
	if !ok || name == "" {
		return psOptOther, "", false
	}
	if k := strings.IndexByte(name, ':'); k >= 0 {
		name, val, hasVal = name[:k], name[k+1:], true
	}
	return psNameKind(name), val, hasVal
}

func psNameKind(name string) psOptKind {
	if name == "" || len(name) > len("commandwithargs") {
		return psOptOther
	}
	l := make([]byte, len(name))
	for i := 0; i < len(name); i++ {
		l[i] = toLowerASCII(name[i])
	}
	n := string(l)
	switch {
	case n == "ec" || strings.HasPrefix("encodedcommand", n):
		return psOptEncoded
	case strings.HasPrefix("command", n):
		return psOptCommand
	case n == "cwa" || strings.HasPrefix("commandwithargs", n):
		return psOptCommand
	case strings.HasPrefix("file", n):
		return psOptFile
	}
	return psOptOther
}

func psDecodeEncoded(op string) (string, bool) {
	if strings.ContainsAny(op, " \t\r\n") {
		op = strings.Map(func(r rune) rune {
			if r == ' ' || r == '\t' || r == '\r' || r == '\n' {
				return -1
			}
			return r
		}, op)
	}
	raw, err := base64.StdEncoding.DecodeString(op)
	if err != nil {
		raw, err = base64.RawStdEncoding.DecodeString(strings.TrimRight(op, "="))
		if err != nil {
			return "", false
		}
	}
	odd := len(raw)%2 != 0
	u := make([]uint16, len(raw)/2, len(raw)/2+1)
	for i := range u {
		u[i] = uint16(raw[2*i]) | uint16(raw[2*i+1])<<8
	}
	if odd {
		u = append(u, 0xFFFD)
	}
	return string(utf16.Decode(u)), true
}

func (s *psNest) take(n int) bool {
	if s.texts >= psNestTextMax || s.bytes+n > psNestBytesMax {
		return false
	}
	s.texts++
	s.bytes += n
	return true
}

func (s *psNest) takeEncoded(n int) bool {
	if n > psEncodedMax || s.bytes+n > psNestBytesMax {
		return false
	}
	s.bytes += n
	return true
}

func psWordsAfter(words []swWord, i int) []swWord {
	var out []swWord
	for _, w := range words[i:] {
		if !w.redir {
			out = append(out, w)
		}
	}
	return out
}

func psCommandText(val string, rest []swWord) string {
	t, ok := decodedLine(rest)
	if !ok {
		t = joinText(rest)
	}
	if val != "" {
		t = val + " " + t
	}
	return strings.TrimSpace(t)
}

func (s *psNest) nestedTexts(tool, cmd string) (out []psText, failed bool) {
	for _, form := range psTextForms(tool, cmd) {
		earlier := len(out)
		for _, sc := range swTokenizeBounded(form) {
			o, f := s.commandTexts(sc.words)
			out = appendNewTexts(out, earlier, o)
			failed = failed || f
		}
	}
	return out, failed
}

func psTextForms(tool, cmd string) []string {
	forms := []string{cmd}
	if u := psUnescape(tool, cmd); u != cmd {
		forms = append(forms, u)
	}
	if j := psJoinContinuations(cmd); j != cmd {
		forms = append(forms, j)
	}
	return forms
}

func appendNewTexts(out []psText, earlier int, add []psText) []psText {
	for _, t := range add {
		if !psHasText(out[:earlier], t) {
			out = append(out, t)
		}
	}
	return out
}

func psHasText(list []psText, t psText) bool {
	for _, l := range list {
		if l == t {
			return true
		}
	}
	return false
}

func psJoinContinuations(s string) string {
	if !strings.Contains(s, "\\\n") && !strings.Contains(s, "\\\r\n") {
		return s
	}
	return strings.NewReplacer("\\\r\n", "", "\\\n", "").Replace(s)
}

func (s *psNest) commandTexts(words []swWord) (out []psText, failed bool) {
	start := psProgramIndex(words)
	if start < 0 {
		return s.wrapperText(words)
	}
	for i := start + 1; i < len(words); i++ {
		w := words[i]
		if w.redir {
			continue
		}
		kind, val, hasVal := psOptionKind(w.text)
		if kind == psOptFile {
			break
		}
		if kind == psOptCommand {
			text, ok := s.commandOptionText(val, words[i+1:])
			return psAppendText(out, text, ok, true), failed || !ok
		}
		if kind == psOptEncoded {
			var texts []string
			var ok bool
			texts, i, ok = s.encodedOptionTexts(words, i, val, hasVal)
			for _, t := range texts {
				out = psAppendText(out, t, true, true)
			}
			failed = failed || !ok
		}
	}
	return out, failed
}

func (s *psNest) wrapperText(words []swWord) (out []psText, failed bool) {
	for i, w := range words {
		isCmd, ok := shellWrapperProg(w)
		if !ok {
			continue
		}
		rest, found, checked := wrapperTextWords(words[i+1:], isCmd)
		s.wordsRead += checked
		if !found {
			return nil, false
		}
		text := psCommandText("", rest)
		if text == "" || !psMayNest(text) {
			return nil, false
		}
		taken := s.take(len(text))
		return psAppendText(nil, text, taken, false), !taken
	}
	return nil, false
}

func shellWrapperProg(w swWord) (isCmd, ok bool) {
	if w.redir {
		return false, false
	}
	prog := strings.ToLower(progBase(foldPath(w.text)))
	return prog == "cmd", prog == "cmd" || inSet(prog, "sh", "bash", "zsh", "dash", "ksh")
}

func wrapperTextWords(after []swWord, isCmd bool) (rest []swWord, found bool, checked int) {
	for j, w := range after {
		if w.redir || !isCodeFlag(strings.ToLower(w.text)) {
			continue
		}
		rest = psWordsAfter(after[j+1:], 0)
		if !isCmd && len(rest) > 1 {
			rest = rest[:1]
		}
		return rest, true, j + 1
	}
	return nil, false, len(after)
}

func psProgramIndex(words []swWord) int {
	for i, w := range words {
		if !w.redir && isPsProgram(w.text) {
			return i
		}
	}
	return -1
}

func psAppendText(out []psText, text string, ok, ps bool) []psText {
	if ok && text != "" {
		return append(out, psText{text: text, ps: ps})
	}
	return out
}

func (s *psNest) commandOptionText(val string, rest []swWord) (string, bool) {
	text := psCommandText(val, psWordsAfter(rest, 0))
	if text == "" {
		return "", true
	}
	return text, s.take(len(text))
}

func (s *psNest) encodedOptionTexts(words []swWord, i int, val string, hasVal bool) ([]string, int, bool) {
	forms := []string{val}
	if !hasVal || val == "" {
		if i+1 >= len(words) {
			return nil, i, false
		}
		i++
		forms = encodedForms(words[i])
	}
	texts := make([]string, 0, len(forms))
	for _, f := range forms {
		texts = append(texts, s.decode(f)...)
	}
	return texts, i, len(texts) > 0
}

func encodedForms(w swWord) []string {
	var out []string
	add := func(f string) {
		for _, o := range out {
			if o == f {
				return
			}
		}
		out = append(out, f)
	}
	for _, base := range [...]string{w.text, decodeShellWord(w.raw).text} {
		add(base)
		if strings.IndexByte(base, '\\') < 0 {
			continue
		}
		add(psJoinContinuations(base))
		add(strings.ReplaceAll(base, "\\", ""))
	}
	return out
}

func (s *psNest) decode(op string) []string {
	if !s.takeEncoded(len(op)) || s.texts >= psNestTextMax {
		s.overEnc = true
		return nil
	}
	text, ok := psDecodeEncoded(op)
	if !ok {
		return nil
	}
	if !s.take(len(text)) {
		s.overEnc = true
		return nil
	}
	if rest, found := strings.CutPrefix(text, "\ufeff"); found && rest != "" && s.take(len(rest)) {
		return []string{text, rest}
	}
	return []string{text}
}

func psLineNamesProtected(cmd, cwd string) bool {
	f := foldPath(cmd)
	return lineMentionsDataHome(cmd) || namesStateFile(f) || namesAgentConfigDir(f) || strings.Contains(f, ".rules") ||
		(cwd != "" && lineMentionsDataHome(cwd))
}

func psNestedVerdict(tool, cmd, path, cwd string, ruleWriteEnforcement bool, b *scanBudget, st *psNest, depth int) (HardBlockCode, bool, bool) {
	texts, failed := st.nestedTexts(tool, cmd)
	if depth >= psNestDepth {
		if len(texts) > 0 {
			return HardBlockTamperProtect, false, false
		}
		return HardBlockAllow, false, failed
	}
	for _, t := range texts {
		code, floorOnly, deep := psNestedTextVerdict(tool, t, path, cwd, ruleWriteEnforcement, b, st, depth)
		if code != HardBlockAllow {
			return code, floorOnly, failed
		}
		failed = failed || deep
	}
	return HardBlockAllow, false, failed
}

func psNestedTextVerdict(tool string, t psText, path, cwd string, ruleWriteEnforcement bool, b *scanBudget, st *psNest, depth int) (HardBlockCode, bool, bool) {
	tools := []string{tool}
	if t.ps && !psShellTool(tool) {
		tools = append(tools, "PowerShell")
	}
	deep := false
	for _, tl := range tools {
		if !st.charge(t.text) {
			st.overCost = true
			return HardBlockTamperProtect, false, false
		}
		code, floorOnly, d := psNestedLine(tl, t.text, path, cwd, ruleWriteEnforcement, b, st, depth+1)
		if code != HardBlockAllow {
			return code, floorOnly, false
		}
		deep = deep || d
	}
	return HardBlockAllow, false, deep
}

func psNestedLine(tool, text, path, cwd string, ruleWriteEnforcement bool, b *scanBudget, st *psNest, depth int) (HardBlockCode, bool, bool) {
	code, floorOnly := checkHardBlocksDetailFloor(tool, text, path, cwd, ruleWriteEnforcement, b)
	if code != HardBlockAllow || !isShellTool(tool) || !psMayNest(text) {
		return code, floorOnly, false
	}
	code, floorOnly, failed := psNestedVerdict(tool, text, path, cwd, ruleWriteEnforcement, b, st, depth)
	if code != HardBlockAllow {
		return code, floorOnly, false
	}
	if st.overEnc || st.overCost || (failed && psLineNamesProtected(text, cwd)) {
		return HardBlockTamperProtect, false, false
	}
	return HardBlockAllow, false, failed
}

func tmpdirMentioned(folded string) bool {
	return strings.Contains(folded, "tmpdir") || strings.Contains(folded, "env:tmp") || strings.Contains(folded, "env:temp")
}

type tmpdirPiece struct {
	read, printf, vflag bool
	psName              bool
	pending             bool
}

func pieceBreakWord(w string) bool { return w == ";" || w == "|" || w == "&" }

func tmpdirValueArms(v string, homeInLine bool) bool {
	return v != "" && (tmpdirValueNamesTarget(v) || (homeInLine && tmpdirValueIndirect(v)))
}

func psEnvTmpRest(t string) (rest string, ok bool) {
	brace := false
	switch {
	case strings.HasPrefix(t, "${env:"):
		t, brace = t[len("${env:"):], true
	case strings.HasPrefix(t, "$env:"):
		t = t[len("$env:"):]
	default:
		return "", false
	}
	for _, n := range [...]string{"tmpdir", "temp", "tmp"} {
		if !strings.HasPrefix(t, n) {
			continue
		}
		r := t[len(n):]
		if brace {
			if r == "" {
				return "", true
			}
			if !strings.HasPrefix(r, "}") {
				return "", false
			}
			return r[1:], true
		}
		if r == "" || !isIdentChar(r[0]) {
			return r, true
		}
		return "", false
	}
	return "", false
}

func psAssignOpLen(t string) int {
	switch {
	case strings.HasPrefix(t, "+="):
		return 2
	case strings.HasPrefix(t, "="):
		return 1
	}
	return 0
}

func (p *tmpdirPiece) step(raw, t string, homeInLine bool) bool {
	if pieceBreakWord(raw) {
		*p = tmpdirPiece{}
		return false
	}
	val := strings.TrimLeft(searchQuoteStripper.Replace(strings.Trim(raw, "()`;|&{}")), "<")
	if p.pending && tmpdirValueArms(val, homeInLine) {
		return true
	}
	if p.psName {
		p.psName = false
		if n := psAssignOpLen(val); n > 0 {
			p.pending = true
			return tmpdirValueArms(val[n:], homeInLine)
		}
	}
	return p.stepWord(t, homeInLine)
}

func (p *tmpdirPiece) stepWord(t string, homeInLine bool) bool {
	if p.vflag {
		p.vflag = false
		if t == "tmpdir" {
			p.pending = true
		}
		return false
	}
	switch prog := progBase(t); {
	case prog == "printf":
		p.printf = true
	case prog == "read":
		p.read = true
	case p.printf:
		p.printfOption(t)
	case p.read && t == "tmpdir":
		p.pending = true
		return homeInLine
	default:
		return p.stepEnv(t, homeInLine)
	}
	return false
}

func (p *tmpdirPiece) printfOption(t string) {
	switch t {
	case "-v":
		p.vflag = true
	case "-vtmpdir":
		p.pending = true
	}
}

func (p *tmpdirPiece) stepEnv(t string, homeInLine bool) bool {
	rest, ok := psEnvTmpRest(t)
	if !ok {
		return false
	}
	n := psAssignOpLen(rest)
	if n == 0 {
		p.psName = rest == ""
		return false
	}
	p.pending = true
	return tmpdirValueArms(rest[n:], homeInLine)
}

var shellHomePrefixes = [...]string{
	"~", "$HOME", "${HOME}", "$env:USERPROFILE", "${env:USERPROFILE}", "%USERPROFILE%",
	"$env:HOME", "${env:HOME}", "%HOME%",
}

func startsShellHome(s string) bool { return shellHomePrefixLen(s) > 0 }

func shellHomePrefixLen(s string) int {
	for _, f := range shellHomePrefixes {
		if len(s) > len(f) && strings.EqualFold(s[:len(f)], f) && (s[len(f)] == '\\' || s[len(f)] == '/') {
			return len(f) + 1
		}
	}
	return 0
}

func shellHomeRest(p string) (string, bool) {
	n := shellHomePrefixLen(p)
	if n == 0 {
		return "", false
	}
	return strings.ReplaceAll(p[n-1:], "\\", "/"), true
}

func newHomeFormEnd(s string, i, end int) int {
	w := s[i:end]
	if strings.HasPrefix(w, "~/") || strings.HasPrefix(w, "$HOME/") || strings.HasPrefix(w, "${HOME}/") {
		return end
	}
	n := shellHomePrefixLen(w)
	if n == 0 {
		return end
	}
	if k := strings.IndexAny(w[n:], "=:,{"); k >= 0 {
		return i + n + k
	}
	return end
}

func absFormShell(p string) (string, bool) {
	if a, ok := absForm(p); ok {
		return a, true
	}
	rest, ok := shellHomeRest(p)
	if !ok {
		return "", false
	}
	home := getHome()
	if home == "" {
		return "", false
	}
	return home + rest, true
}

const psVarNameMax = 64

func psVarRefAt(s string, i int) (name string, end int, ok bool) {
	j := i + 1
	if j < len(s) && s[j] == '{' {
		return psVarRefBrace(s, j)
	}
	if strings.HasPrefix(s[j:], "env:") {
		j += len("env:")
	} else {
		j += psScopeLen(s[j:])
	}
	k := j
	for k < len(s) && k-j <= psVarNameMax && isIdentChar(s[k]) {
		k++
	}
	if k == j || k-j > psVarNameMax {
		return "", 0, false
	}
	return s[j:k], k, true
}

func psScopeLen(s string) int {
	for _, p := range [...]string{"global:", "script:", "local:", "private:"} {
		if strings.HasPrefix(s, p) {
			return len(p)
		}
	}
	return 0
}

func psVarRefBrace(s string, j int) (name string, end int, ok bool) {
	k := strings.IndexByte(s[j+1:min(len(s), j+2+psVarNameMax+len("private:"))], '}')
	if k < 0 {
		return "", 0, false
	}
	inner := strings.TrimPrefix(s[j+1:j+1+k], "env:")
	inner = inner[psScopeLen(inner):]
	if inner == "" || !allIdent(inner) {
		return "", 0, false
	}
	return inner, j + 1 + k + 1, true
}

func allIdent(s string) bool {
	for i := 0; i < len(s); i++ {
		if !isIdentChar(s[i]) {
			return false
		}
	}
	return true
}

func psAssignTarget(s string, k int) (string, bool) {
	j, ok := psAssignSign(s, k)
	if !ok {
		return "", false
	}
	lo := max(0, j-(psVarNameMax+len("${private:}")+1))
	for i := j - 1; i >= lo; i-- {
		if s[i] != '$' {
			continue
		}
		if name, end, ok := psVarRefAt(s, i); ok && end == j {
			return name, true
		}
	}
	return "", false
}

func psSkipBack(s string, j int, set string) int {
	for j > 0 && strings.IndexByte(set, s[j-1]) >= 0 {
		j--
	}
	return j
}

func psAssignSign(s string, k int) (int, bool) {
	j := psSkipBack(s, k, " \t(")
	if j == 0 || s[j-1] != '=' {
		return 0, false
	}
	j--
	if j > 0 && strings.IndexByte("=!<>", s[j-1]) >= 0 {
		return 0, false
	}
	if j > 0 && s[j-1] == '+' {
		j--
	}
	return psSkipBack(s, j, " \t"), true
}

func replacePsLookupVars(s string) string {
	if !strings.Contains(s, ssgBinSentinel) || !strings.Contains(s, "$") {
		return s
	}
	names := psLookupAssignedNames(s)
	if len(names) == 0 {
		return s
	}
	return psSubstVarRefs(s, names)
}

func psLookupAssignedNames(s string) map[string]bool {
	var names map[string]bool
	for from := 0; ; {
		i := strings.Index(s[from:], ssgBinSentinel)
		if i < 0 {
			return names
		}
		k := from + i
		from = k + len(ssgBinSentinel)
		name, ok := psAssignTarget(s, k)
		if !ok {
			continue
		}
		if names == nil {
			names = map[string]bool{}
		}
		names[name] = true
	}
}

func psSubstVarRefs(s string, names map[string]bool) string {
	var b strings.Builder
	last := 0
	for i := 0; i < len(s); i++ {
		if s[i] != '$' {
			continue
		}
		name, end, ok := psVarRefAt(s, i)
		if !ok || !names[name] || psIsAssigned(s, end) {
			continue
		}
		b.WriteString(s[last:i])
		b.WriteString(ssgBinSentinel)
		last = end
		i = end - 1
	}
	if last == 0 {
		return s
	}
	b.WriteString(s[last:])
	return b.String()
}

func psIsAssigned(s string, end int) bool {
	j := skipSpaces(s, end)
	if strings.HasPrefix(s[j:], "+=") {
		return true
	}
	return strings.HasPrefix(s[j:], "=") && !strings.HasPrefix(s[j:], "==")
}
