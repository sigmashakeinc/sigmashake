package goengine

import "strings"

func psOutputParam(h string) (name string, minLen int) {
	switch h {
	case "iwr", "irm", "invoke-webrequest", "invoke-restmethod", "curl", "wget":
		return "outfile", 4
	case "start-bitstransfer", "sbt":
		return "destination", 4
	}
	return "", 0
}

func psParamName(t string) (name, val string, has, ok bool) {
	if len(t) < 2 || t[0] != '-' || t[1] == '-' {
		return "", "", false, false
	}
	body := t[1:]
	if k := strings.IndexAny(body, ":="); k >= 0 {
		return body[:k], body[k+1:], true, true
	}
	return body, "", false, true
}

func psOutputValue(h, t, next string, hasNext bool) (string, bool) {
	name, minLen := psOutputParam(h)
	if name == "" {
		return "", false
	}
	return psParamValue(name, minLen, t, next, hasNext)
}

func psParamValue(name string, minLen int, t, next string, hasNext bool) (string, bool) {
	pn, val, has, ok := psParamName(t)
	if !ok || len(pn) < minLen || !strings.HasPrefix(name, pn) {
		return "", false
	}
	if has && val != "" {
		return val, true
	}
	if hasNext {
		return next, true
	}
	return "", false
}

func (c *swCtx) psOutputHit(h string, rest []swWord) bool {
	if name, _ := psOutputParam(h); name == "" {
		return false
	}
	for i, w := range rest {
		if t := w.text; len(t) < 2 || t[0] != '-' {
			continue
		}
		next, hasNext := "", i+1 < len(rest)
		if hasNext {
			next = rest[i+1].text
		}
		if v, ok := psOutputValue(h, w.text, next, hasNext); ok && c.target(v) {
			return true
		}
	}
	return psBitsProgram(h) && c.psBitsOperandHit(rest)
}

func psBitsProgram(h string) bool { return h == "start-bitstransfer" || h == "sbt" }

var psBitsValueParams = []string{
	"source", "description", "displayname", "authentication", "priority",
	"proxyauthentication", "proxylist", "proxyusage", "retryinterval",
	"retrytimeout", "transfertype", "customheaders", "httpmethod", "notifyflags", "notifycmdline",
	"maxdownloadtime", "securityflags", "certstorelocation", "certstorename", "certsubjectname",
	"certhash",
}

func psBitsSkipsNext(t string) (opt, skip bool) {
	pn, _, has, ok := psParamName(t)
	if !ok {
		return false, false
	}
	if has || strings.HasPrefix("destination", pn) {
		return true, false
	}
	for _, n := range psBitsValueParams {
		if strings.HasPrefix(n, pn) {
			return true, true
		}
	}
	return true, false
}

func psBitsOperands(words []string, fn func(string) bool) bool {
	skip := false
	for _, t := range words {
		if skip {
			skip = false
			continue
		}
		opt, sk := psBitsSkipsNext(t)
		if opt {
			skip = sk
			continue
		}
		if fn(t) {
			return true
		}
	}
	return false
}

func (c *swCtx) psBitsOperandHit(rest []swWord) bool {
	words := make([]string, len(rest))
	for i, w := range rest {
		words[i] = w.text
	}
	return psBitsOperands(words, c.target)
}

func psRulesFileVerb(prog string) bool {
	name, _ := psRulesParam(prog)
	return name != ""
}

func psRulesParam(prog string) (name string, minLen int) {
	if name, minLen = psOutputParam(prog); name != "" {
		return name, minLen
	}
	if prog == "expand-archive" || prog == "compress-archive" {
		return "destinationpath", 4
	}
	return "", 0
}

func psRulesOutput(prog string, args []string, cwdIn bool) bool {
	name, minLen := psRulesParam(prog)
	if name == "" {
		return false
	}
	for i := range args {
		if v, ok := psArgValue(name, minLen, args, i); ok && psValueNamesRules(v, cwdIn) {
			return true
		}
	}
	return psBitsProgram(prog) && psBitsOperands(args, func(v string) bool { return psValueNamesRules(v, cwdIn) })
}

func psArgValue(name string, minLen int, args []string, i int) (string, bool) {
	a := args[i]
	if len(a) < 2 || a[0] != '-' {
		return "", false
	}
	next, hasNext := "", i+1 < len(args)
	if hasNext {
		next = args[i+1]
	}
	return psParamValue(name, minLen, a, next, hasNext)
}

func psValueNamesRules(v string, cwdIn bool) bool {
	return namesRulesPiece(v) || (cwdIn && !strings.HasPrefix(v, "/") && !strings.HasPrefix(v, "~"))
}

func rulesGapDownload(prog string, args []string, cwdIn bool) bool {
	return (prog == "curl" && curlWritesFile(args)) || psRulesOutput(prog, args, cwdIn)
}

func sortTempLineBlocks(tool, cmd, folded string, tainted bool) bool {
	return sortGlobBlocks(tool, cmd, folded, tainted) || sortTmpdirLineBlocks(tool, cmd, folded, tainted) ||
		sortTmpdirHereBlocks(tool, cmd, folded, tainted)
}

func cdStepTextStart(s cdStep) int {
	if s.t.kind == cdKindOldSet {
		return s.start
	}
	return s.end
}

func cdDataHomeHit(cwd *rulesCwd, f string, steps []cdStep, k int, bare bool) bool {
	home := cwd.inDataHome()
	unknown := !home && cwd.inUnknownDir()
	if !home && !unknown {
		return false
	}
	end := len(f)
	if k+1 < len(steps) {
		end = steps[k+1].start
	}
	from := cdStepTextStart(steps[k])
	if end <= from {
		return false
	}
	seg := f[from:end]
	return rulesRelHitMode(seg, home) || (unknown && bare && rulesUnknownHit(seg))
}

var psLookupVerbs = []string{"get-command", "gcm", "where.exe", "where"}

func psLookupEnd(s string, i int) (int, bool) {
	j, ok := psLookupVerbEnd(s, skipSpaces(s, i))
	if !ok {
		return 0, false
	}
	end := strings.IndexAny(s[j:], "()")
	if end < 0 || s[j+end] != ')' {
		return 0, false
	}
	end += j
	if !psLookupOneCommand(s[j:end]) || !psLookupNamesSsg(s[j:end]) {
		return 0, false
	}
	return psLookupPropertyEnd(s, end+1), true
}

func psLookupVerbEnd(s string, i int) (int, bool) {
	for _, v := range psLookupVerbs {
		if !strings.HasPrefix(s[i:], v) {
			continue
		}
		j := i + len(v)
		return j, j < len(s) && (s[j] == ' ' || s[j] == '\t')
	}
	return 0, false
}

func psLookupOneCommand(text string) bool {
	if strings.ContainsAny(text, "`;&\n\r") {
		return false
	}
	for k := 0; k < len(text); k++ {
		if text[k] == '|' && !strings.HasPrefix(text[skipSpaces(text, k+1):], "select-object") {
			return false
		}
	}
	return true
}

func psLookupAt(s string, i int) (int, bool) {
	switch {
	case s[i] == '`':
		return ssgLookupEnd(s, i+1, true)
	case s[i] == '$' && i+1 < len(s) && s[i+1] == '(':
		if end, ok := ssgLookupEnd(s, i+2, false); ok {
			return end, true
		}
		return psLookupEnd(s, i+2)
	case s[i] == '(':
		return psLookupEnd(s, i+1)
	}
	return 0, false
}

func replacePsSsgLookup(s string) string {
	if !strings.Contains(s, "ssg") {
		return s
	}
	var b strings.Builder
	last := 0
	for i := 0; i < len(s); i++ {
		end, ok := psLookupAt(s, i)
		if !ok {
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

func psLookupNamesSsg(text string) bool {
	for _, w := range strings.FieldsFunc(text, func(r rune) bool { return r == ' ' || r == '\t' || r == ',' }) {
		w = searchQuoteStripper.Replace(w)
		w = strings.TrimSuffix(w, ".exe")
		if w == "ssg" || w == "ssg-hook-fast" {
			return true
		}
	}
	return false
}

func psLookupPropertyEnd(s string, i int) int {
	if i < len(s) && s[i] == '[' {
		if k := strings.IndexByte(s[i:min(i+5, len(s))], ']'); k >= 0 {
			i += k + 1
		}
	}
	for _, p := range []string{".source", ".path", ".definition"} {
		if strings.HasPrefix(s[i:], p) {
			return i + len(p)
		}
	}
	return i
}

func sortTmpdirLineBlocks(tool, cmd, folded string, tainted bool) bool {
	if tainted || !isShellTool(tool) {
		return false
	}
	if sortTmpdirLineHit(folded) {
		return true
	}
	if !strings.ContainsAny(cmd, "'\"\\") {
		return false
	}
	return sortTmpdirLineHit(foldPath(unquoteWordText(cmd)))
}

func sortTmpdirLineHit(folded string) bool {
	if !strings.Contains(folded, "sort") || !tmpdirMentioned(folded) {
		return false
	}
	homeInLine := dataHomeNameIndex(folded) >= 0
	armed := false
	var piece tmpdirPiece
	words := splitPieceWords(folded)
	for i := range words {
		t := tmpdirScanWord(words, i)
		if armed {
			if isSortProgram(progBase(t)) {
				return true
			}
			continue
		}
		if v, ok := tmpdirAssignedValue(t); ok {
			armed = tmpdirValueNamesTarget(v) || (homeInLine && tmpdirValueIndirect(v))
		}
		if piece.step(words[i], t, homeInLine) {
			armed = true
		}
	}
	return false
}

func tmpdirScanWord(words []string, i int) string {
	t := searchQuoteStripper.Replace(strings.Trim(words[i], "()`;|&{}"))
	if (t == "tmpdir=" || t == "tmpdir+=") && i+1 < len(words) && words[i+1] == "`" {
		t += "`"
	}
	if k := strings.IndexAny(t, "<>"); k >= 0 {
		t = t[:k]
	}
	return t
}

func tmpdirAssignedValue(t string) (string, bool) {
	switch {
	case len(t) > 7 && strings.EqualFold(t[:7], "tmpdir="):
		return t[7:], true
	case len(t) > 8 && strings.EqualFold(t[:8], "tmpdir+="):
		return t[8:], true
	}
	return "", false
}

func tmpdirValueIndirect(v string) bool {
	return strings.ContainsAny(v, "$`") || strings.HasPrefix(v, ".")
}

func tmpdirValueNamesTarget(v string) bool {
	v = strings.TrimPrefix(v, "=")
	return namesRulesPiece(v) || dataHomeNameIndex(v) >= 0 || sortTempGlobHit(v)
}

func relRulesBefore(s string, p int) bool {
	if p == 0 {
		return true
	}
	switch c := s[p-1]; {
	case c == '/':
		return p >= 2 && s[p-2] == '.' && (p == 2 || relRulesWordStartByte(s[p-3]))
	default:
		return relRulesWordStartByte(c)
	}
}

func relRulesWordStartByte(c byte) bool {
	switch c {
	case ' ', '\t', '\n', '\r', '"', '\'', '`', '(', '{', '=', '<', '>', ';', '|', '&', ',':
		return true
	}
	return false
}

func relRulesAfter(s string, end int) bool {
	if end >= len(s) {
		return true
	}
	switch s[end] {
	case '/', ' ', '\t', '\n', '\r', '"', '\'', '`', ';', '|', '&', ')', '}', ',':
		return true
	}
	return false
}

func rulesRelText(s string) string {
	if !strings.Contains(s, "rules") {
		return s
	}
	var b strings.Builder
	last, changed := 0, false
	for from := 0; from < len(s); {
		i := strings.Index(s[from:], "rules")
		if i < 0 {
			break
		}
		p := from + i
		from = p + len("rules")
		if !relRulesBefore(s, p) || !relRulesAfter(s, from) {
			continue
		}
		b.WriteString(s[last:p])
		b.WriteString(".sigmashake/")
		last, changed = p, true
	}
	if !changed {
		return s
	}
	b.WriteString(s[last:])
	return b.String()
}

const relRulesGlobMax = 24

func rulesRelGlobText(s string) string {
	if strings.IndexAny(s, "?*[") < 0 {
		return s
	}
	var b strings.Builder
	last, changed := 0, false
	for i := 0; i < len(s); i++ {
		if !relRulesBefore(s, i) {
			continue
		}
		j := relRulesSegEnd(s, i)
		if j <= i || strings.IndexAny(s[i:j], "?*[") < 0 {
			continue
		}
		if ok, err := bashMatch(s[i:j], "rules"); err != nil || !ok {
			continue
		}
		b.WriteString(s[last:i])
		b.WriteString(".sigmashake/")
		last, changed = i, true
		i = j - 1
	}
	if !changed {
		return s
	}
	b.WriteString(s[last:])
	return b.String()
}

func relRulesSegEnd(s string, i int) int {
	for k := i; k <= len(s) && k-i <= relRulesGlobMax; k++ {
		if relRulesAfter(s, k) {
			return k
		}
	}
	return -1
}

func rulesRelHit(seg string) bool { return rulesRelHitMode(seg, true) }

func rulesRelHitMode(seg string, glob bool) bool {
	t := rulesRelText(seg)
	if glob {
		t = rulesRelGlobText(t)
	}
	if t == seg {
		return false
	}
	if shellWritesRulesNoCd(t) || rulesGapVerbs(t, false) || shellWritesRulesGlob(t) {
		return true
	}
	linked, _ := linkBlocksCall("Bash", t)
	return linked
}

func (c *rulesCwd) inDataHome() bool {
	n := len(c.segs)
	return !c.open && n >= 1 && winSegTrim(c.segs[n-1]) == ".sigmashake"
}

func (c *swCtx) relRulesCodeWrites(text, raw string) bool {
	return c.bare && c.cwd == 1 && rulesRelText(text) != text && (codeWrites(raw) || codeDeletes(text))
}
