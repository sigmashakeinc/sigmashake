package goengine

import "strings"

var psPipeStages = []string{
	"select-object", "select", "sort-object", "sort", "where-object", "where", "foreach-object",
	"foreach", "%", "?",
}

func psPipeStageAt(t string) bool {
	for _, st := range psPipeStages {
		if !strings.HasPrefix(t, st) {
			continue
		}
		if n := len(st); n == len(t) || t[n] == ' ' || t[n] == '\t' || t[n] == '{' {
			return true
		}
	}
	return false
}

func psWideOneCommand(text string) bool {
	if strings.ContainsAny(text, "`;&\n\r") {
		return false
	}
	for k := 0; k < len(text); k++ {
		if text[k] == '|' && !psPipeStageAt(text[skipSpaces(text, k+1):]) {
			return false
		}
	}
	return true
}

const psWideNameMax = 24

func psWideNamesSsg(text string) bool {
	for _, w := range strings.FieldsFunc(text, psWideWordSep) {
		if psWideWordIsSsg(searchQuoteStripper.Replace(w)) {
			return true
		}
	}
	return false
}

func psWideWordSep(r rune) bool { return strings.ContainsRune(" \t,|:=", r) }

var psSsgNames = [...]string{"ssg", "ssg.exe", "ssg-hook-fast"}

func psWideWordIsSsg(w string) bool {
	if n := strings.TrimSuffix(w, ".exe"); n == "ssg" || n == "ssg-hook-fast" {
		return true
	}
	if len(w) > psWideNameMax || !strings.ContainsAny(w, "*?[") {
		return false
	}
	for _, name := range psSsgNames {
		if ok, err := bashMatch(w, name); err != nil || ok {
			return true
		}
	}
	return false
}

func psWideLookupEnd(s string, i int) (int, bool) {
	j, ok := psLookupVerbEnd(s, skipSpaces(s, i))
	if !ok {
		return 0, false
	}
	end := strings.IndexAny(s[j:], "()")
	if end < 0 || s[j+end] != ')' {
		return 0, false
	}
	end += j
	if !psWideOneCommand(s[j:end]) || !psWideNamesSsg(s[j:end]) {
		return 0, false
	}
	return psLookupPropertyEnd(s, end+1), true
}

func psWideLookupAt(s string, i int) (int, bool) {
	switch {
	case s[i] == '`':
		return ssgLookupEnd(s, i+1, true)
	case s[i] == '$' && i+1 < len(s) && s[i+1] == '(':
		if end, ok := ssgLookupEnd(s, i+2, false); ok {
			return end, true
		}
		return psWideLookupEnd(s, i+2)
	case s[i] == '(':
		return psWideLookupEnd(s, i+1)
	case s[i] == '@' && i+1 < len(s) && s[i+1] == '(':
		return psWideLookupEnd(s, i+2)
	}
	return 0, false
}

func psWrapStart(s string, last, start, end int) (int, int, bool) {
	w, ok := psWrapOpener(s, last, start)
	if !ok {
		return 0, 0, false
	}
	q := skipSpaces(s, end)
	if q >= len(s) || s[q] != ')' {
		return 0, 0, false
	}
	return w, psLookupPropertyEnd(s, q+1), true
}

func psWrapOpener(s string, last, start int) (int, bool) {
	k := start
	for k > last && (s[k-1] == ' ' || s[k-1] == '\t') {
		k--
	}
	if k <= last || s[k-1] != '(' {
		return 0, false
	}
	w := k - 1
	if w > last && (s[w-1] == '$' || s[w-1] == '@') {
		w--
	}
	return w, true
}

func replacePsSsgLookupWide(s string) string {
	if !strings.Contains(s, "ssg") && !strings.ContainsAny(s, "*?[") {
		return s
	}
	var b strings.Builder
	last := 0
	for i := 0; i < len(s); i++ {
		end, ok := psWideLookupAt(s, i)
		if !ok {
			continue
		}
		start := i
		for {
			w, e, wrapped := psWrapStart(s, last, start, end)
			if !wrapped {
				break
			}
			start, end = w, e
		}
		b.WriteString(s[last:start])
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

func mayNameLinkPsGlobLookup(folded string) bool {
	return strings.ContainsAny(folded, "*?[") && strings.IndexByte(folded, '(') >= 0 && mayNameLinkPsLookup(folded)
}

func (c *rulesCwd) inUnknownDir() bool {
	return !c.open && !c.plain && (c.unk || (!c.rooted && len(c.segs) == 1 && c.segs[0] == "?"))
}

var findOutputFlags = []string{"-fprint", "-fprint0", "-fprintf", "-fls"}

func findWritesRules(args []string, cwdIn bool) bool {
	for i, a := range args {
		a = strings.TrimRight(a, ")")
		if a == "-delete" {
			return true
		}
		if !inSet(a, findOutputFlags...) || i+1 >= len(args) {
			continue
		}
		o := strings.TrimRight(args[i+1], ")")
		if namesRulesPiece(o) || (cwdIn && !strings.HasPrefix(o, "/") && !strings.HasPrefix(o, "~")) {
			return true
		}
	}
	return false
}

func rulesGapCommandOther(prog string, args []string, cwdIn bool) bool {
	switch prog {
	case "find", "gfind":
		return findWritesRules(args, cwdIn)
	case "uniq":
		ops := uniqOperands(args)
		return len(ops) >= 2 && (cwdIn || namesRulesPiece(strings.Join(ops[1:], " ")))
	}
	return false
}

func sortTmpdirHereBlocks(tool, cmd, folded string, tainted bool) bool {
	if tainted || strings.IndexByte(cmd, '<') < 0 || !isShellTool(tool) {
		return false
	}
	if tmpdirHereStringHit(folded) {
		return true
	}
	if !strings.ContainsAny(cmd, "'\"\\") {
		return false
	}
	return tmpdirHereStringHit(foldPath(unquoteWordText(cmd)))
}

func tmpdirHereStringHit(folded string) bool {
	if !tmpdirHereMayApply(folded) {
		return false
	}
	h := hereScan{homeInLine: dataHomeNameIndex(folded) >= 0}
	words := splitPieceWords(folded)
	for i := range words {
		if h.word(words, i) {
			return true
		}
	}
	return false
}

func tmpdirHereMayApply(folded string) bool {
	return strings.Contains(folded, "<") && strings.Contains(folded, "tmpdir") &&
		(strings.Contains(folded, "read") || strings.Contains(folded, "mapfile")) && strings.Contains(folded, "sort")
}

type hereScan struct {
	homeInLine                                  bool
	readSeen, varSeen, hereSeen, hereHit, armed bool
}

func (h *hereScan) word(words []string, i int) bool {
	raw := words[i]
	if raw == ";" || raw == "|" || raw == "&" {
		h.readSeen, h.varSeen, h.hereSeen, h.hereHit = false, false, false, false
		return false
	}
	h.hereSeen = h.hereSeen || processSubstAt(words, i)
	t := searchQuoteStripper.Replace(strings.Trim(raw, "()`;|&{}"))
	if h.armed && isSortProgram(progBase(t)) {
		return true
	}
	h.mark(t)
	h.value(t)
	h.armed = h.armed || (h.readSeen && h.varSeen && h.hereHit)
	return false
}

func processSubstAt(words []string, i int) bool {
	return words[i] == "<" && i+1 < len(words) && words[i+1] == "("
}

func (h *hereScan) mark(t string) {
	switch {
	case inSet(progBase(t), "read", "mapfile", "readarray"):
		h.readSeen = true
	case h.readSeen && strings.EqualFold(t, "tmpdir"):
		h.varSeen = true
	}
}

func (h *hereScan) value(t string) {
	v := ""
	if strings.HasPrefix(t, "<<") {
		h.hereSeen, v = true, strings.TrimLeft(t, "<")
	} else if h.hereSeen {
		v = t
	}
	if v != "" && (tmpdirValueNamesTarget(v) || (h.homeInLine && tmpdirValueIndirect(v))) {
		h.hereHit = true
	}
}
