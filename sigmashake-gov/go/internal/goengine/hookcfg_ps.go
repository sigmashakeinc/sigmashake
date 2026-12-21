package goengine

import "strings"

const psTaintRounds = 3

const psValueMax = 2048

func psHookVarWrites(cmd string) bool {
	s := foldPath(cmd)
	if !mayNameHookConfig(stripQuotes(s)) {
		return false
	}
	tainted := psTainted(s)
	if len(tainted) == 0 {
		return false
	}
	for _, piece := range psPieces(s) {
		if psPieceWrites(piece, tainted) {
			return true
		}
	}
	return false
}

type psAssign struct{ name, value string }

func psNameByte(c byte) bool {
	return c == '_' || c == ':' || c == '?' || (c >= '0' && c <= '9') || (c >= 'a' && c <= 'z')
}

func psBracedName(s string, i, j int) (string, int, bool) {
	k := strings.IndexByte(s[j:min(len(s), j+129)], '}')
	if k < 2 || k > 128 {
		return "", i, false
	}
	return s[j+1 : j+k], j + k + 1, true
}

func psVarName(s string, i int) (name string, end int, ok bool) {
	j := i + 1
	if j >= len(s) {
		return "", i, false
	}
	if s[j] == '{' {
		return psBracedName(s, i, j)
	}
	k := j
	for k < len(s) && psNameByte(s[k]) {
		k++
	}
	if k == j || (s[j] >= '0' && s[j] <= '9') {
		return "", i, false
	}
	return s[j:k], k, true
}

func psBracketDelta(c byte) int {
	switch c {
	case '(', '{', '[':
		return 1
	case ')', '}', ']':
		return -1
	}
	return 0
}

func psValueEnd(s string, i int) (end int, capped bool) {
	depth := 0
	var q byte
	limit := min(len(s), i+psValueMax)
	for k := i; k < limit; k++ {
		if q != 0 {
			k, q = psQuoteStep(s, k, q)
			continue
		}
		switch c := s[k]; {
		case psIsQuote(c):
			q = c
		case depth == 0 && (c == ';' || c == '\n' || c == '\r'):
			return k, false
		default:
			depth = max(0, depth+psBracketDelta(c))
		}
	}
	return limit, limit < len(s)
}

func psAssignAt(s string, i int) (a psAssign, next int, cut, ok bool) {
	name, k, ok := psVarName(s, i)
	if !ok {
		return psAssign{}, 0, false, false
	}
	vs := psAssignStart(s, k)
	if vs < 0 {
		return psAssign{}, 0, false, false
	}
	end, cut := psValueEnd(s, vs)
	return psAssign{name: name, value: s[vs:end]}, k, cut, true
}

func markCapped(capped map[string]bool, name string) map[string]bool {
	if capped == nil {
		capped = map[string]bool{}
	}
	capped[name] = true
	return capped
}

func psAssignments(s string) (out []psAssign, capped map[string]bool) {
	var q byte
	for i := 0; i < len(s); i++ {
		if q != 0 {
			i, q = psQuoteStep(s, i, q)
			continue
		}
		if psIsQuote(s[i]) {
			q = s[i]
			continue
		}
		if s[i] != '$' {
			continue
		}
		a, next, cut, ok := psAssignAt(s, i)
		if !ok {
			if m, mnext, mok := psMultiAssignAt(s, i); mok {
				out, i = append(out, m), mnext-1
			}
			continue
		}
		out = append(out, a)
		if cut {
			capped = markCapped(capped, a.name)
		}
		i = next - 1
	}
	return append(out, psExtraAssigns(s)...), capped
}

func psExtraAssigns(s string) []psAssign {
	out := psForeachAssigns(s)
	if !strings.Contains(s, "variable") && !strings.Contains(s, "sv ") && !strings.Contains(s, "nv ") {
		return out
	}
	for _, piece := range psPieces(s) {
		if a, ok := psSetVariableAssign(psTokens(piece)); ok {
			out = append(out, a)
		}
	}
	return out
}

func psMemberAt(s string, k int) (next, valueAt int) {
	if s[k] == '[' {
		e := strings.IndexByte(s[k:min(len(s), k+129)], ']')
		if e < 0 || e > 128 {
			return -1, -1
		}
		return k + e + 1, -1
	}
	e := k + 1
	for e < len(s) && isIdentChar(s[e]) {
		e++
	}
	if e == k+1 {
		return -1, -1
	}
	if s[k+1:e] == "add" && e < len(s) && s[e] == '(' {
		return e + 1, e + 1
	}
	return e, -1
}

func psEqualsAfter(s string, k int) int {
	k = skipSpaces(s, k)
	if k < len(s) && s[k] == '+' {
		k++
	}
	if k >= len(s) || s[k] != '=' || (k+1 < len(s) && s[k+1] == '=') {
		return -1
	}
	return k + 1
}

func psAssignStart(s string, k int) int {
	for k < len(s) && (s[k] == '.' || s[k] == '[') {
		next, valueAt := psMemberAt(s, k)
		if next < 0 {
			return -1
		}
		if valueAt >= 0 {
			return valueAt
		}
		k = next
	}
	return psEqualsAfter(s, k)
}

func psReaderVerb(v string) bool {
	switch v {
	case "get-content", "gc", "cat", "type", "get-item", "gi", "select-string", "sls", "test-path", "convertfrom-json",
		"import-clixml", "import-csv", "get-childitem", "gci", "ls", "dir", "measure-object", "get-filehash", "get-acl",
		"get-itemproperty", "get-itempropertyvalue":
		return true
	}
	return false
}

func psValueIsRead(v string) bool {
	v = strings.TrimLeft(v, " \t(@$&")
	end := strings.IndexAny(v, " \t(")
	if end < 0 {
		end = len(v)
	}
	return psReaderVerb(v[:end])
}

const psValueSeps = " \t,(){};=@+|'\"\n\r"

func psNamesHookConfig(v string) bool {
	if hookValueHit(v) {
		return true
	}
	var slash, glue strings.Builder
	n := 0
	for i := 0; i < len(v); {
		var piece string
		piece, i = psPieceAt(v, i, psValueSeps)
		piece = strings.Trim(piece, "/")
		if piece == "" || piece[0] == '-' {
			continue
		}
		if n > 0 {
			slash.WriteByte('/')
		}
		slash.WriteString(piece)
		glue.WriteString(piece)
		n++
	}
	return n > 1 && (hookValueHit(slash.String()) || hookValueHit(glue.String()))
}

func hookValueHit(v string) bool {
	if containsHookNeedle(v) {
		return true
	}
	for _, d := range hookConfigDirNames {
		if strings.Contains(v, d) {
			return true
		}
	}
	return false
}

func psTaintRound(assigns []psAssign, tainted map[string]bool) bool {
	changed := false
	for _, a := range assigns {
		if tainted[a.name] || psValueIsRead(a.value) {
			continue
		}
		if psNamesHookConfig(a.value) || psUsesName(a.value, tainted) {
			tainted[a.name] = true
			changed = true
		}
	}
	return changed
}

func psTainted(s string) map[string]bool {
	assigns, capped := psAssignments(s)
	pipe := psPipeItemTaint(s)
	if len(assigns) == 0 && !pipe {
		return nil
	}
	tainted := map[string]bool{}
	if pipe {
		tainted["_"], tainted["psitem"] = true, true
	}
	for n := range capped {
		tainted[n] = true
	}
	psTaintSettle(assigns, tainted)
	if len(tainted) == 0 {
		return nil
	}
	return tainted
}

func psTaintSettle(assigns []psAssign, tainted map[string]bool) {
	for round := 0; round < psTaintRounds; round++ {
		if !psTaintRound(assigns, tainted) {
			return
		}
	}
	for _, a := range assigns {
		if !psValueIsRead(a.value) && psReadsAnyVar(a.value) {
			tainted[a.name] = true
		}
	}
}

func psReadsAnyVar(t string) bool {
	for i := 0; i < len(t); i++ {
		if t[i] != '$' && t[i] != '@' {
			continue
		}
		if _, _, ok := psVarName(t, i); ok {
			return true
		}
	}
	return false
}

func psUsesName(t string, names map[string]bool) bool {
	if len(names) == 0 {
		return false
	}
	for i := 0; i < len(t); i++ {
		if t[i] != '$' && t[i] != '@' {
			continue
		}
		if name, _, ok := psVarName(t, i); ok && names[name] {
			return true
		}
	}
	return false
}

func psBracedSkip(s string, i int) int {
	if s[i] != '{' || i == 0 || s[i-1] != '$' {
		return i
	}
	if e := strings.IndexByte(s[i:min(len(s), i+131)], '}'); e > 0 && e <= 130 {
		return i + e
	}
	return i
}

func psPieces(s string) []string {
	var out []string
	var q byte
	start := 0
	for i := 0; i < len(s); i++ {
		if q != 0 {
			i, q = psQuoteStep(s, i, q)
			continue
		}
		c := s[i]
		switch {
		case psIsQuote(c):
			q = c
		case psBracedSkip(s, i) != i:
			i = psBracedSkip(s, i)
		case strings.IndexByte(";|&{}\n\r", c) >= 0:
			if i > start {
				out = append(out, s[start:i])
			}
			start = i + 1
		}
	}
	if start < len(s) {
		out = append(out, s[start:])
	}
	return out
}

func psParenDelta(c byte) int {
	switch c {
	case '(', '[':
		return 1
	case ')', ']':
		return -1
	}
	return 0
}

func psTokens(p string) []string {
	var out []string
	var q byte
	depth, start := 0, -1
	for i := 0; i < len(p); i++ {
		if q != 0 {
			i, q = psQuoteStep(p, i, q)
			continue
		}
		c := p[i]
		if c == ' ' || c == '\t' {
			if depth == 0 && start >= 0 {
				out = append(out, p[start:i])
				start = -1
			}
			continue
		}
		if psIsQuote(c) {
			q = c
		}
		depth = max(0, depth+psParenDelta(c))
		if start < 0 {
			start = i
		}
	}
	if start >= 0 {
		out = append(out, p[start:])
	}
	return out
}

func psSetterVerb(v string) bool {
	switch v {
	case "set-content", "sc", "add-content", "ac", "out-file", "clear-content", "clc", "tee-object", "tee", "new-item", "ni",
		"remove-item", "ri", "rm", "rmdir", "rd", "del", "erase", "rename-item", "rni", "ren", "set-itemproperty", "sp",
		"set-item", "si", "export-csv", "export-clixml", "start-transcript", "set-acl", "new-itemproperty",
		"remove-itemproperty", "clear-item":
		return true
	}
	return false
}

func psCopyVerb(v string) (isCopy, moving bool) {
	switch v {
	case "copy-item", "cpi", "cp", "copy":
		return true, false
	case "move-item", "mi", "mv", "move":
		return true, true
	}
	return false, false
}

func psWebVerb(v string) bool {
	switch v {
	case "invoke-webrequest", "iwr", "invoke-restmethod", "irm", "wget", "curl":
		return true
	}
	return false
}

func psArchiveVerb(v string) bool { return v == "expand-archive" || v == "compress-archive" }

func psSwitch(v string) bool {
	switch v {
	case "force", "recurse", "passthru", "whatif", "confirm", "verbose", "container", "noclobber", "append", "nonewline",
		"usetransaction", "update", "debug":
		return true
	}
	return false
}

func psPieceWrites(piece string, tainted map[string]bool) bool {
	return psPieceWritesDepth(piece, tainted, 0)
}

func psPieceWritesDepth(piece string, tainted map[string]bool, depth int) bool {
	toks := psTokens(piece)
	if len(toks) == 0 {
		return false
	}
	if psRedirectsTo(toks, tainted) || psDotNetWrites(piece, tainted) || psCmdWrites(toks, tainted, depth) {
		return true
	}
	toks = psDropAssignTarget(toks)
	if len(toks) == 0 {
		return false
	}
	return psVerbWrites(strings.Trim(toks[0], "()$@"), toks[1:], tainted)
}

func psVerbWrites(verb string, args []string, tainted map[string]bool) bool {
	isCopy, moving := psCopyVerb(verb)
	switch {
	case psSetterVerb(verb):
		return psAnyUses(args, tainted)
	case isCopy:
		return psSplatUses(args, tainted) || psCopyWrites(args, moving, tainted)
	case psWebVerb(verb):
		return psSplatUses(args, tainted) || psFlagValueUses(args, "outfile", 2, tainted)
	case psArchiveVerb(verb):
		return psSplatUses(args, tainted) || psFlagValueUses(args, "destinationpath", 2, tainted) || psPositionalUses(args, 2, tainted)
	case psStartVerb(verb):
		return psStartWrites(args, tainted)
	}
	return false
}

func psAnyUses(args []string, tainted map[string]bool) bool {
	for _, a := range args {
		if psUsesName(a, tainted) {
			return true
		}
	}
	return false
}

func psSplatUses(args []string, tainted map[string]bool) bool {
	for _, a := range args {
		if len(a) > 1 && a[0] == '@' && psUsesName(a, tainted) {
			return true
		}
	}
	return false
}

func psDropAssignTarget(toks []string) []string {
	t0 := toks[0]
	if len(t0) == 0 || t0[0] != '$' {
		return toks
	}
	if i := strings.IndexByte(t0, '='); i > 0 {
		if rest := t0[i+1:]; rest != "" {
			return append([]string{rest}, toks[1:]...)
		}
		return toks[1:]
	}
	if len(toks) > 1 && (toks[1] == "=" || toks[1] == "+=") {
		return toks[2:]
	}
	return toks
}

func psRedirectsTo(toks []string, tainted map[string]bool) bool {
	for i, t := range toks {
		if t == "" || psIsQuote(t[0]) {
			continue
		}
		j := strings.LastIndexByte(t, '>')
		if j < 0 {
			continue
		}
		operand := t[j+1:]
		if operand == "" && i+1 < len(toks) {
			operand = toks[i+1]
		}
		if psUsesName(operand, tainted) {
			return true
		}
	}
	return false
}

func psDotNetRead(m string) bool {
	return strings.HasPrefix(m, "read") || strings.HasPrefix(m, "exists") || strings.HasPrefix(m, "get") || strings.HasPrefix(m, "openread")
}

func psDotNetWrites(piece string, tainted map[string]bool) bool {
	for _, key := range [...]string{"file]::", "streamwriter", "filestream"} {
		i := strings.Index(piece, key)
		if i < 0 || (key == "file]::" && psDotNetRead(piece[i+len(key):])) {
			continue
		}
		if psUsesName(piece[i:], tainted) {
			return true
		}
	}
	return false
}

func psFlagName(tok, full string, minLen int) (match bool, inline string, hasInline bool) {
	if len(tok) < 2 || tok[0] != '-' {
		return false, "", false
	}
	name := tok[1:]
	if i := strings.IndexByte(name, ':'); i >= 0 {
		inline, hasInline, name = name[i+1:], true, name[:i]
	}
	return len(name) >= minLen && strings.HasPrefix(full, name), inline, hasInline
}

func psFlagValueUses(args []string, full string, minLen int, tainted map[string]bool) bool {
	for i, a := range args {
		m, inline, has := psFlagName(a, full, minLen)
		if !m {
			continue
		}
		if has && psUsesName(inline, tainted) {
			return true
		}
		if !has && i+1 < len(args) && psUsesName(args[i+1], tainted) {
			return true
		}
	}
	return false
}

func psPositional(args []string) []string {
	var out []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		if len(a) < 2 || a[0] != '-' || (a[1] >= '0' && a[1] <= '9') {
			out = append(out, a)
			continue
		}
		if name := strings.ToLower(strings.TrimLeft(a, "-")); strings.IndexByte(name, ':') < 0 && !psSwitch(name) {
			i++
		}
	}
	return out
}

func psPositionalUses(args []string, n int, tainted map[string]bool) bool {
	pos := psPositional(args)
	return len(pos) >= n && psUsesName(pos[n-1], tainted)
}

func psCopyWrites(args []string, moving bool, tainted map[string]bool) bool {
	if psFlagValueUses(args, "destination", 4, tainted) || psPositionalUses(args, 2, tainted) {
		return true
	}
	return moving && (psPositionalUses(args, 1, tainted) || psFlagValueUses(args, "path", 1, tainted) || psFlagValueUses(args, "literalpath", 1, tainted))
}
