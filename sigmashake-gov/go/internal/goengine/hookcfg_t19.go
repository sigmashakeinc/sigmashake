package goengine

import "strings"

const psCmdDepth = 3

func psVarVerb(v string) bool {
	switch v {
	case "set-variable", "sv", "new-variable", "nv":
		return true
	}
	return false
}

func psStartVerb(v string) bool { return v == "start-process" || v == "saps" || v == "start" }

func psUnquoteName(w string) string {
	return strings.TrimLeft(strings.Trim(w, `'"`), "$")
}

func psSetVariableAssign(toks []string) (psAssign, bool) {
	if len(toks) < 2 || !psVarVerb(strings.Trim(toks[0], "()$@")) {
		return psAssign{}, false
	}
	args := toks[1:]
	pos := psPositional(args)
	name, value := "", ""
	if len(pos) > 0 {
		name = pos[0]
	}
	if len(pos) > 1 {
		value = pos[1]
	}
	for i, a := range args {
		if m, in, has := psFlagName(a, "name", 1); m {
			name = psFlagOperand(args, i, in, has, name)
		}
		if m, in, has := psFlagName(a, "value", 2); m {
			value = psFlagOperand(args, i, in, has, value)
		}
	}
	name = psUnquoteName(name)
	return psAssign{name: name, value: value}, name != "" && value != ""
}

func psFlagOperand(args []string, i int, inline string, hasInline bool, other string) string {
	if hasInline {
		return inline
	}
	if i+1 < len(args) {
		return args[i+1]
	}
	return other
}

func psForeachAssign(s string, i int) (psAssign, bool) {
	name, k, ok := psForeachHead(s, i)
	if !ok || !psKeywordIn(s, k) {
		return psAssign{}, false
	}
	end, _ := psGroupEnd(s, k+2)
	return psAssign{name: name, value: s[k+2 : end]}, true
}

func psForeachHead(s string, i int) (string, int, bool) {
	j := skipBlanksLines(s, i+len("foreach"))
	if j >= len(s) || s[j] != '(' {
		return "", 0, false
	}
	j = skipBlanksLines(s, j+1)
	if j >= len(s) || s[j] != '$' {
		return "", 0, false
	}
	name, k, ok := psVarName(s, j)
	return name, skipBlanksLines(s, k), ok
}

func psKeywordIn(s string, k int) bool {
	return strings.HasPrefix(s[k:], "in") && k+2 < len(s) && strings.IndexByte(" \t(@", s[k+2]) >= 0
}

func psGroupEnd(s string, i int) (int, bool) {
	depth := 1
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
		case c == '(':
			depth++
		case c == ')':
			if depth--; depth == 0 {
				return k, true
			}
		}
	}
	return limit, false
}

func psForeachAssigns(s string) []psAssign {
	var out []psAssign
	for from := 0; ; {
		i := strings.Index(s[from:], "foreach")
		if i < 0 {
			return out
		}
		i += from
		from = i + len("foreach")
		if i > 0 && (isIdentChar(s[i-1]) || s[i-1] == '-') {
			continue
		}
		if a, ok := psForeachAssign(s, i); ok {
			out = append(out, a)
		}
	}
}

func psCommaTargets(s string, k int) (end int, ok bool) {
	n := 0
	for k = skipSpaces(s, k); k < len(s) && s[k] == ',' && n < psJoinOperands; n++ {
		k = skipSpaces(s, k+1)
		if k >= len(s) || s[k] != '$' {
			return 0, false
		}
		_, e, named := psVarName(s, k)
		if !named {
			return 0, false
		}
		k = skipSpaces(s, e)
	}
	return k, n > 0 && psEqualsAfter(s, k) >= 0
}

func psMultiAssignAt(s string, i int) (a psAssign, next int, ok bool) {
	name, k, named := psVarName(s, i)
	if !named {
		return psAssign{}, 0, false
	}
	end, ok := psCommaTargets(s, k)
	if !ok {
		return psAssign{}, 0, false
	}
	vs := psEqualsAfter(s, end)
	ve, _ := psValueEnd(s, vs)
	return psAssign{name: name, value: s[vs:ve]}, k, true
}

func psPipeItemTaint(s string) bool {
	if strings.IndexByte(s, '|') < 0 {
		return false
	}
	stmt := 0
	var q byte
	for i := 0; i < len(s); i++ {
		if q != 0 {
			i, q = psQuoteStep(s, i, q)
			continue
		}
		switch c := s[i]; {
		case psIsQuote(c):
			q = c
		case strings.IndexByte(";\n\r{", c) >= 0:
			stmt = i + 1
		case c == '|' && psForeachBlock(s, i+1) >= 0 && psChainTaints(s[max(stmt, i-psChainMax):i]):
			return true
		}
	}
	return false
}

func psContentVerb(v string) bool {
	switch v {
	case "get-content", "gc", "cat", "type", "select-string", "sls", "convertfrom-json", "import-clixml", "import-csv",
		"measure-object", "get-filehash":
		return true
	}
	return false
}

func psChainTaints(chain string) bool {
	if !psNamesHookConfig(chain) {
		return false
	}
	for stage := range strings.SplitSeq(chain, "|") {
		w := strings.TrimLeft(stage, " \t\n\r(@$&.")
		if end := strings.IndexAny(w, " \t(\n\r"); end >= 0 {
			w = w[:end]
		}
		if psContentVerb(w) {
			return false
		}
	}
	return true
}

func psCmdInner(toks []string) (string, bool) {
	if len(toks) < 3 {
		return "", false
	}
	if v := strings.Trim(toks[0], "()$@"); v != "cmd" && v != "cmd.exe" {
		return "", false
	}
	for i, t := range toks[1:] {
		if t == "/c" || t == "/k" {
			return strings.Join(toks[i+2:], " "), true
		}
	}
	return "", false
}

func psCmdWrites(toks []string, tainted map[string]bool, depth int) bool {
	inner, ok := psCmdInner(toks)
	if !ok {
		return false
	}
	if depth >= psCmdDepth {
		return psUsesName(inner, tainted)
	}
	for _, piece := range psPieces(strings.Trim(inner, `"'`)) {
		if psPieceWritesDepth(piece, tainted, depth+1) {
			return true
		}
	}
	return false
}

func psStartWrites(args []string, tainted map[string]bool) bool {
	return psFlagValueUses(args, "argumentlist", 3, tainted) || psPositionalUses(args, 2, tainted)
}

var npmRootPrefixes = []string{"$(npm root", "$(npm -g root", "$(npm --global root", "`npm root", "`npm -g root", "`npm --global root"}

const npmRootRepl = "/usr/lib/node_modules"

func npmRootEnd(ls string, i int) (int, bool) {
	closer := byte(')')
	if ls[i] == '`' {
		closer = '`'
	}
	limit := min(len(ls), i+64)
	if e := strings.IndexByte(ls[i+1:limit], closer); e >= 0 {
		return i + 2 + e, true
	}
	return 0, false
}

func npmRootText(cmd string) (string, bool) {
	if !hasFold(cmd, "npm") {
		return "", false
	}
	ls := asciiLower(cmd)
	var b strings.Builder
	last, found := 0, false
	for i := 0; i < len(ls); i++ {
		if ls[i] != '$' && ls[i] != '`' {
			continue
		}
		for _, p := range npmRootPrefixes {
			if !strings.HasPrefix(ls[i:], p) {
				continue
			}
			if end, ok := npmRootEnd(ls, i); ok {
				b.WriteString(cmd[last:i])
				b.WriteString(npmRootRepl)
				last, i, found = end, end-1, true
			}
			break
		}
	}
	if !found {
		return "", false
	}
	b.WriteString(cmd[last:])
	return b.String(), true
}
