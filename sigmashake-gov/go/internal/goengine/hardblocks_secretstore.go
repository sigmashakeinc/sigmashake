package goengine

import (
	"slices"
	"strings"
)

const SecretStoreReason = "tamper protect: the SigmaShake keychain and secret store (security and secret-tool) hold the dashboard token and the hook keys and are operator only. " +
	"An agent must not read, list, export or change them. " +
	"Allowed forms: find-identity, list-keychains, cms -D and help. " +
	"Use SigmaShake Desktop or a terminal that SSG does not govern. " +
	"If this line only mentions the tool, put the mention in its own command, with no shell, interpreter or xargs on the line. " +
	"A variable program word ($X) on a line that has secu or secr, and a word with 5 or more brace lists (such as a compact JSON array), are denied too: spell the program literally, or pass the JSON from a file."

func secretNoise(c byte) bool {
	switch c {
	case '\'', '"', '\\', '`', '$', '{', '}', ',', '\n', '(', ')', '|':
		return true
	}
	return false
}

func secretGlobParen(s string, i int) bool {
	if i <= 0 || i+1 >= len(s) || s[i] != '(' || s[i+1] == ')' {
		return false
	}
	switch s[i-1] {
	case ' ', '\t', '\n', '\r', '$', '<', '>', '&', '|', ';', '(', '=', '`', '{', '\\':
		return false
	}
	return true
}

func secretHasGlobParen(s string) bool {
	for from := 0; from < len(s); {
		k := strings.IndexByte(s[from:], '(')
		if k < 0 {
			return false
		}
		if secretGlobParen(s, from+k) {
			return true
		}
		from += k + 1
	}
	return false
}

func secretGlobGroupsText(text string) string {
	if !secretHasGlobParen(text) {
		return ""
	}
	buf := make([]byte, 0, len(text))
	var q byte
	var groups secretGroups
	changed := false
	for i := 0; i < len(text); i++ {
		c := text[i]
		switch {
		case q == '\'':
			if c == '\'' {
				q = 0
			}
		case c == '\\' && i+1 < len(text):
			buf = append(buf, c)
			i++
			c = text[i]
		case c == '\'' && q == 0:
			q = '\''
		case c == '"':
			if q == '"' {
				q = 0
			} else {
				q = '"'
			}
		case c == '$' && q == 0 && i+1 < len(text) && text[i+1] == '(':
			buf = append(buf, c)
			i++
			c = '('
		case c == '(' && q == 0 && secretGlobParen(text, i):
			if e := groups.end(text, i); e >= 0 {
				if n := len(buf); n > 0 && strings.IndexByte("@?*+!", buf[n-1]) >= 0 {
					buf = buf[:n-1]
				}
				buf = append(buf, '*')
				i = e
				changed = true
				continue
			}
		}
		buf = append(buf, c)
	}
	if !changed {
		return ""
	}
	return string(buf)
}

func secretSkipQuote(s string, k int) int {
	if e := strings.IndexByte(s[k+1:], s[k]); e >= 0 {
		return k + e + 1
	}
	return k
}

func secretGroupEnd(s string, i int) int {
	depth := 0
	for k := i; k < len(s); k++ {
		switch s[k] {
		case '\\':
			k++
		case '\'', '"':
			k = secretSkipQuote(s, k)
		case '(':
			depth++
		case ')':
			depth--
			if depth == 0 {
				return k
			}
		}
	}
	return -1
}

type secretGroups struct {
	n    int
	open []int32
}

func (g *secretGroups) end(s string, i int) int {
	if i < 0 || i >= len(s) || s[i] != '(' {
		return secretGroupEnd(s, i)
	}
	if g.open == nil || g.n != len(s) {
		g.build(s)
	}
	return int(g.at(i + 1))
}

func (g *secretGroups) at(k int) int32 {
	if k >= g.n {
		return -1
	}
	return g.open[k]
}

func (g *secretGroups) build(s string) {
	g.n = len(s)
	g.open = make([]int32, len(s))
	var next [2]int
	next[0], next[1] = -1, -1
	for k := len(s) - 1; k >= 0; k-- {
		g.open[k] = g.step(s, k, next)
		switch s[k] {
		case '\'':
			next[0] = k
		case '"':
			next[1] = k
		}
	}
}

func (g *secretGroups) step(s string, k int, next [2]int) int32 {
	switch c := s[k]; c {
	case '\\':
		return g.at(k + 2)
	case '\'', '"':
		end := next[0]
		if c == '"' {
			end = next[1]
		}
		if end < 0 {
			end = k
		}
		return g.at(end + 1)
	case '(':
		if e := g.at(k + 1); e >= 0 {
			return g.at(int(e) + 1)
		}
		return -1
	case ')':
		return int32(k)
	}
	return g.at(k + 1)
}

func secretSkipDollar(s string, j int) int {
	n := j + 1
	if n >= len(s) {
		return n
	}
	c := s[n]
	switch {
	case c == '(':
		if e := closeParen(s, n); e >= 0 {
			return e + 1
		}
	case c == '{':
		if e := strings.IndexByte(s[n:], '}'); e >= 0 {
			return n + e + 1
		}
	case c == '_' || (c|0x20 >= 'a' && c|0x20 <= 'z'):
		for n < len(s) && isIdentChar(s[n]) {
			n++
		}
		return n
	case c >= '0' && c <= '9', strings.IndexByte("@*#?!$-", c) >= 0:
		return n + 1
	}
	return j + 1
}

func secretDefaultStart(s string, j int) int {
	if j+2 >= len(s) || s[j+1] != '{' {
		return -1
	}
	k := j + 2
	if s[k] == '(' {
		e := strings.IndexByte(s[k:], ')')
		if e < 0 {
			return -1
		}
		k += e + 1
	}
	if k >= len(s) {
		return -1
	}
	if strings.IndexByte("@*!#?$-", s[k]) >= 0 {
		if w := secretDefaultOp(s, k+1); w >= 0 {
			return w
		}
	}
	if w := secretDefaultOp(s, k); w >= 0 {
		return w
	}
	n := k
	for n < len(s) && isIdentChar(s[n]) {
		n++
	}
	if n == k {
		return -1
	}
	if n < len(s) && s[n] == '[' {
		depth, end := 0, -1
		for e := n; e < len(s) && end < 0; e++ {
			switch s[e] {
			case '[':
				depth++
			case ']':
				if depth--; depth == 0 {
					end = e + 1
				}
			}
		}
		if end < 0 {
			return -1
		}
		n = end
	}
	return secretDefaultOp(s, n)
}

func secretDefaultOp(s string, k int) int {
	if k < len(s) && s[k] == ':' {
		k++
	}
	if k < len(s) && (s[k] == '-' || s[k] == '=' || s[k] == '+') {
		return k + 1
	}
	return -1
}

func secretDefaultsOnce(text string) string {
	if !strings.Contains(text, "${") {
		return ""
	}
	var b strings.Builder
	var q byte
	changed := false
	for i := 0; i < len(text); i++ {
		c := text[i]
		switch {
		case q == '\'':
			if c == '\'' {
				q = 0
			}
		case c == '\'' && q == 0:
			q = '\''
		case c == '"':
			if q == '"' {
				q = 0
			} else {
				q = '"'
			}
		case c == '$':
			if ws := secretDefaultStart(text, i); ws >= 0 {
				depth := 1
				for e := ws; e < len(text); e++ {
					if text[e] == '{' {
						depth++
					} else if text[e] == '}' {
						depth--
					}
					if depth == 0 {
						b.WriteString(text[ws:e])
						i = e
						changed = true
						break
					}
				}
				if depth == 0 {
					continue
				}
			}
		}
		b.WriteByte(c)
	}
	if !changed {
		return ""
	}
	return b.String()
}

func secretDefaultsText(text string) string {
	out := ""
	for n := 0; n < 4; n++ {
		t := secretDefaultsOnce(text)
		if t == "" {
			break
		}
		out, text = t, t
	}
	return out
}

func secretFragAt(s string, i int, frag string) bool {
	budget := 32
	return secretFragFrom(s, i, frag, 0, &budget)
}

func secretFragFrom(s string, j int, frag string, k int, budget *int) bool {
	for ; k < len(frag); k++ {
		for j < len(s) {
			c := s[j]
			if c == '$' {
				if ws := secretDefaultStart(s, j); ws >= 0 && *budget > 0 {
					*budget--
					if secretFragFrom(s, ws, frag, k, budget) {
						return true
					}
				}
				j = secretSkipDollar(s, j)
				continue
			}
			if c == '`' {
				if e := strings.IndexByte(s[j+1:], '`'); e >= 0 {
					if *budget <= 0 {
						return true
					}
					*budget--
					if secretFragFrom(s, j+e+2, frag, k, budget) {
						return true
					}
				}
				j++
				continue
			}
			if !secretNoise(c) {
				break
			}
			j++
		}
		if j >= len(s) || s[j]|0x20 != frag[k] {
			return false
		}
		j++
	}
	return true
}

func secretLeadScan(s string) bool {
	for i := 0; i < len(s); i++ {
		switch s[i] | 0x20 {
		case 's':
			if secretFragAt(s, i, "secu") || secretFragAt(s, i, "secr") {
				return true
			}
		case 'u':
			if secretFragAt(s, i, "urity") {
				return true
			}
		case 't':
			if secretFragAt(s, i, "t-tool") {
				return true
			}
		}
	}
	return false
}

func secretLead(cmd, _ string) bool {
	if secretLeadScan(cmd) {
		return true
	}
	if strings.Contains(cmd, "$'") {
		if d, ok := decodeAnsiCWords(cmd); ok && secretLeadScan(d) {
			return true
		}
	}
	if strings.ContainsAny(cmd, "*?[") {
		return true
	}
	if i := strings.IndexByte(cmd, '{'); i >= 0 && strings.Contains(cmd[i:], "..") {
		return true
	}
	if secretHasGlobParen(cmd) {
		return true
	}
	return secretHasBraceList(cmd)
}

func secretHasBraceList(s string) bool {
	for from := 0; from < len(s); {
		k := strings.IndexByte(s[from:], '{')
		if k < 0 {
			return false
		}
		k += from
		from = k + 1
		if k > 0 && s[k-1] == '$' {
			continue
		}
		comma := false
		for e := k + 1; e < len(s) && e < k+64; e++ {
			c := s[e]
			if c == ' ' || c == '\t' || c == '\n' {
				break
			}
			if c == ',' {
				comma = true
			} else if c == '}' {
				if comma {
					return true
				}
				break
			}
		}
	}
	return false
}

func secretStoreRuns(tool, cmd, cwd string) bool {
	if !isShellTool(tool) || !secretLead(cmd, cwd) {
		return false
	}
	c := secretCtx{tool: tool, cwd: cwd, esc: !psShellTool(tool)}
	for _, r := range secretReadings(tool, cmd) {
		if c.blocks(r, 0) {
			return true
		}
	}
	return false
}

func secretReadings(tool, cmd string) []string {
	out := []string{cmd}
	add := func(s string) {
		if s != "" && !slices.Contains(out, s) {
			out = append(out, s)
		}
	}
	add(stripLineContinuations(cmd))
	add(psUnescape(tool, cmd))
	if d, ok := decodeAnsiCWords(cmd); ok {
		add(d)
	}
	if posixShellTool(tool) {
		add(backticksToSubst(cmd))
	}
	add(resolveLineVarWords(cmd))
	if t, ok := commentFreeText(cmd); ok {
		add(t)
	}
	add(secretSkeletonText(cmd, posixShellTool(tool)))
	if t := secretDefaultsText(cmd); t != "" {
		add(t)
		add(secretSkeletonText(t, posixShellTool(tool)))
	}
	for _, r := range slices.Clone(out) {
		add(secretGlobGroupsText(r))
	}
	return out
}

func secretSkeletonText(text string, posix bool) string {
	if !strings.ContainsAny(text, "$`") {
		return ""
	}
	var b strings.Builder
	var q byte
	changed := false
	for i := 0; i < len(text); i++ {
		c := text[i]
		switch {
		case q == '\'':
			if c == '\'' {
				q = 0
			}
			b.WriteByte(c)
		case c == '\\' && posix && i+1 < len(text):
			b.WriteByte(c)
			i++
			b.WriteByte(text[i])
		case c == '\'' && q == 0:
			q = '\''
			b.WriteByte(c)
		case c == '"':
			if q == '"' {
				q = 0
			} else {
				q = '"'
			}
			b.WriteByte(c)
		case c == '$' && q == 0 && i+1 < len(text) && text[i+1] == '\'':
			end := ansiCEnd(text, i+2)
			if end < 0 {
				end = len(text) - 1
			}
			b.WriteString(text[i : end+1])
			i = end
		case c == '$':
			if j := secretSkipDollar(text, i); j > i+1 {
				changed = true
				i = j - 1
			} else {
				b.WriteByte(c)
			}
		case c == '`' && posix:
			if e := strings.IndexByte(text[i+1:], '`'); e >= 0 {
				changed = true
				i += e + 1
			} else {
				b.WriteByte(c)
			}
		default:
			b.WriteByte(c)
		}
	}
	if !changed {
		return ""
	}
	return b.String()
}

type secretCtx struct {
	tool, cwd string
	esc       bool
}

func (c *secretCtx) blocks(text string, depth int) bool {
	return textFloorBlocksWith(func(s string) bool { return c.line(s, depth) }, text, c.cwd, false)
}

func (c *secretCtx) line(text string, depth int) bool {
	if depth > shellBodyMaxDepth {
		return secretHasToken(text)
	}
	full := shellSplit(text, c.esc)
	fullCmds := splitCommands(full)
	taint := secretPathTaint(fullCmds)
	for _, cm := range fullCmds {
		if c.ruleA(cm, taint) || c.substBodies(cm, depth) {
			return true
		}
	}
	kept, bodyMention, bodyText := text, false, strings.Contains(text, "<<")
	if bodyText && !strings.Contains(text, "((") && !strings.Contains(text, "$'") {
		if cuts := heredocLooseCuts(text); len(cuts) > 0 {
			kept = heredocCutText(text, cuts)
			bodyText = false
			for _, r := range cuts {
				if r[0] >= 0 && r[0] <= r[1] && r[1] <= len(text) && secretHasToken(text[r[0]:r[1]]) {
					bodyMention = true
					break
				}
			}
		}
	}
	keptParsed, keptCmds := full, fullCmds
	if kept != text {
		keptParsed = shellSplit(kept, c.esc)
		keptCmds = splitCommands(keptParsed)
	}
	return c.rulesBCD(kept, keptParsed, keptCmds, bodyMention, bodyText, taint, depth)
}

func secretHeadIdx(words []shWord) int {
	for i, w := range words {
		if w.brk || w.rop != "" || w.fd || shellKeyword(w.text) || plainAssignment(w) || rawAssignment(w.text) {
			continue
		}
		return i
	}
	return -1
}

func secretTokenOf(name string) string {
	switch name {
	case "security", "secret-tool":
		return name
	}
	return ""
}

func secretLetters(s string) int {
	n := 0
	for i := 0; i < len(s); i++ {
		if c := s[i] | 0x20; (c >= 'a' && c <= 'z') || s[i] == '-' {
			n++
		}
	}
	return n
}

func secretNameHit(a string, minLetters int) string {
	b := strings.ToLower(progBase(a))
	if tok := secretTokenOf(b); tok != "" {
		return tok
	}
	if strings.ContainsAny(b, "*?[") && secretLetters(b) >= minLetters {
		for _, tok := range [2]string{"security", "secret-tool"} {
			if ok, _ := bashMatch(b, tok); ok {
				return tok
			}
		}
	}
	return ""
}

func secretAnyAlt(d string, minLetters int) string {
	if !strings.ContainsAny(d, "{*?[") {
		return secretNameHit(d, minLetters)
	}
	alts, truncated := expandBracesT(d, 0)
	for _, a := range alts {
		if tok := secretNameHit(a, minLetters); tok != "" {
			return tok
		}
	}
	if truncated && secretTruncHit(d, minLetters) {
		return "security"
	}
	return ""
}

func secretTruncHit(d string, minLetters int) bool {
	if !secretBraceLetters(d) {
		return false
	}
	var b strings.Builder
	depth, groups := 0, 0
	for i := 0; i < len(d); i++ {
		c := d[i]
		switch {
		case c == '\\' && i+1 < len(d):
			if depth == 0 {
				b.WriteByte(c)
				b.WriteByte(d[i+1])
			}
			i++
		case c == '{':
			groups++
			if depth == 0 {
				b.WriteByte('*')
			}
			depth++
		case c == '}' && depth > 0:
			depth--
		case depth == 0:
			b.WriteByte(c)
		}
	}
	return groups >= 5 || secretNameHit(b.String(), minLetters) != ""
}

func secretBraceLetters(d string) bool {
	depth := 0
	for i := 0; i < len(d); i++ {
		switch c := d[i]; {
		case c == '\\':
			i++
		case c == '{':
			depth++
		case c == '}':
			if depth > 0 {
				depth--
			}
		case depth > 0 && c|0x20 >= 'a' && c|0x20 <= 'z':
			return true
		}
	}
	return false
}

func secretProgToken(w shWord) string {
	d := strings.TrimPrefix(dequoteShellWord(plainDollarQuotes(w.text)), "=")
	if tok := secretAnyAltWord(w, d, 1); tok != "" {
		return tok
	}
	if sk := secretSkeleton(d); sk != d {
		if tok := secretAnyAltWord(w, sk, 1); tok != "" {
			return tok
		}
	}
	return secretTokenThenExpansion(d)
}

func secretAnyAltWord(w shWord, d string, minLetters int) string {
	if w.glob || secretBraceExpands(d) {
		return secretAnyAlt(d, minLetters)
	}
	return secretNameHit(d, minLetters)
}

func secretBraceExpands(d string) bool {
	if ok, closed := secretBraceScan(d, true); closed {
		return ok
	}
	ok, _ := secretBraceScan(d, false)
	return ok
}

func secretBraceScan(d string, shell bool) (found, closed bool) {
	s := secretBraceState{d: d, shell: shell}
	for i := 0; i < len(d); i++ {
		i = s.step(i)
	}
	return s.found, s.q == 0
}

type secretBraceState struct {
	d     string
	comma []bool
	shell bool
	q     byte
	found bool
}

func (s *secretBraceState) step(i int) int {
	c := s.d[i]
	if c == '\\' {
		return i + 1
	}
	if !s.shell || !s.shellByte(c) {
		s.group(i, c)
	}
	return i
}

func (s *secretBraceState) shellByte(c byte) bool {
	if s.q != 0 {
		if c == s.q {
			s.q = 0
		}
		return true
	}
	switch c {
	case '\'', '"':
		s.q = c
		return true
	case ' ', '\t', '\n', '\r', ';', '&', '|', '<', '>', '(', ')':
		s.comma = s.comma[:0]
		return true
	}
	return false
}

func (s *secretBraceState) group(i int, c byte) {
	n := len(s.comma)
	switch c {
	case '{':
		s.comma = append(s.comma, false)
	case ',':
		if n > 0 {
			s.comma[n-1] = true
		}
	case '.':
		if n > 0 && i+1 < len(s.d) && s.d[i+1] == '.' {
			s.comma[n-1] = true
		}
	case '}':
		s.closeGroup()
	}
}

func (s *secretBraceState) closeGroup() {
	if n := len(s.comma); n > 0 {
		s.found = s.found || s.comma[n-1]
		s.comma = s.comma[:n-1]
	}
}

func secretSkeleton(d string) string {
	if !strings.ContainsAny(d, "$`") {
		return d
	}
	var b strings.Builder
	for i := 0; i < len(d); i++ {
		switch d[i] {
		case '$':
			i = secretSkipDollar(d, i) - 1
		case '`':
			if e := strings.IndexByte(d[i+1:], '`'); e >= 0 {
				i += e + 1
			}
		default:
			b.WriteByte(d[i])
		}
	}
	return b.String()
}

func secretTokenThenExpansion(d string) string {
	if !strings.ContainsAny(d, "$`") {
		return ""
	}
	pre := strings.ToLower(d[:strings.IndexAny(d, "$`")])
	if i := strings.LastIndexByte(pre, '/'); i >= 0 {
		pre = pre[i+1:]
	}
	return secretTokenOf(pre)
}

func (c *secretCtx) ruleA(cm listCommand, taint bool) bool {
	h := secretHeadIdx(cm.words)
	if h < 0 {
		return false
	}
	tok := secretProgToken(cm.words[h])
	if tok == "" {
		return false
	}
	return taint || !secretAllowRow(cm.words, h, tok)
}

func secretPathTaint(cmds []listCommand) bool {
	for _, cm := range cmds {
		if strings.HasPrefix(cm.after, "()") {
			return true
		}
		h := secretHeadIdx(cm.words)
		for i, w := range cm.words {
			if w.brk {
				continue
			}
			d := dequoteShellWord(plainDollarQuotes(w.text))
			if d == "PATH" || strings.HasPrefix(d, "PATH=") || strings.HasPrefix(d, "PATH+=") {
				return true
			}
			if i == h {
				switch secretHeadName(w) {
				case "hash", "alias", "unalias", "enable", "function":
					return true
				}
				continue
			}
			if secretTokenOf(strings.ToLower(progBase(d))) != "" {
				return true
			}
		}
	}
	return false
}

func secretLit(w shWord) bool {
	return !w.dollar && !w.subst && !w.glob && !w.split && !w.bslash &&
		!strings.ContainsAny(w.text, "'\"`$\\*?[]{}~")
}

func secretFileOp(w shWord) bool {
	if w.dollar || w.subst || w.glob || w.split || w.bslash {
		return false
	}
	d := dequoteShellWord(w.text)
	return d != "" && d[0] != '-'
}

func secretAllowRow(words []shWord, h int, tok string) bool {
	var args []shWord
	for i, w := range words {
		if w.rop != "" && strings.Trim(w.rop, ">") != "" {
			return false
		}
		switch {
		case i < h:
			if !(w.rop != "" || w.fd || shellKeyword(w.text)) {
				return false
			}
			if w.rop != "" && !secretFileOp(w) {
				return false
			}
		case i == h:
		case w.fd:
		case w.rop != "":
			if !secretFileOp(w) {
				return false
			}
		default:
			args = append(args, w)
		}
	}
	head := words[h].text
	if tok == "secret-tool" {
		if head != "secret-tool" && head != "/usr/bin/secret-tool" {
			return false
		}
		switch len(args) {
		case 0:
			return true
		case 1:
			switch args[0].text {
			case "--help", "-h", "--version":
				return secretLit(args[0])
			}
		}
		return false
	}
	if (head != "security" && head != "/usr/bin/security") || len(args) == 0 || !secretLit(args[0]) {
		return false
	}
	switch args[0].text {
	case "help", "-h":
		return len(args) == 1
	case "find-identity":
		return secretRowFind(args[1:])
	case "list-keychains":
		return len(args) == 1 || (len(args) == 3 && args[1].text == "-d" && secretLit(args[1]) && secretLit(args[2]) && secretKeychainDomain(args[2].text))
	case "cms":
		return secretRowCms(args[1:])
	}
	return false
}

func secretKeychainDomain(s string) bool {
	switch s {
	case "user", "system", "common", "dynamic":
		return true
	}
	return false
}

func secretPolicy(s string) bool {
	switch s {
	case "codesigning", "basic", "macappstore":
		return true
	}
	return false
}

func secretRowFind(rest []shWord) bool {
	seenV, seenP := false, false
	for i := 0; i < len(rest); i++ {
		if !secretLit(rest[i]) {
			return false
		}
		switch {
		case rest[i].text == "-v" && !seenV:
			seenV = true
		case rest[i].text == "-p" && !seenP && i+1 < len(rest) && secretLit(rest[i+1]) && secretPolicy(rest[i+1].text):
			seenP = true
			i++
		default:
			return false
		}
	}
	return true
}

func secretRowCms(rest []shWord) bool {
	seenD, seenI := false, false
	for i := 0; i < len(rest); i++ {
		if !secretLit(rest[i]) {
			return false
		}
		switch rest[i].text {
		case "-D":
			seenD = true
		case "-i", "-o":
			if i+1 >= len(rest) || !secretFileOp(rest[i+1]) {
				return false
			}
			if rest[i].text == "-i" {
				seenI = true
			}
			i++
		default:
			return false
		}
	}
	return seenD && seenI
}

func (c *secretCtx) substBodies(cm listCommand, depth int) bool {
	for _, w := range cm.words {
		if w.subst && strings.Contains(w.text, "$(") && c.substInWord(w.text, depth) {
			return true
		}
	}
	return false
}

func (c *secretCtx) substInWord(t string, depth int) bool {
	var q byte
	for i := 0; i < len(t); i++ {
		ch := t[i]
		switch {
		case q == '\'':
			if ch == '\'' {
				q = 0
			}
		case ch == '\\':
			i++
		case ch == '\'' && q == 0:
			q = '\''
		case ch == '"':
			if q == '"' {
				q = 0
			} else {
				q = '"'
			}
		case ch == '$' && i+1 < len(t) && t[i+1] == '(':
			j := closeParen(t, i+1)
			if j < 0 {
				return c.blocks(t[i+2:], depth+1)
			}
			if c.blocks(t[i+2:j], depth+1) {
				return true
			}
			i = j
		}
	}
	return false
}

func secretNonLitHeadLead(cmds []listCommand, heads []int, kept string) bool {
	for ci, cm := range cmds {
		if h := heads[ci]; h >= 0 && secretNonLit(cm.words[h]) {
			return secretLeadScan(kept)
		}
	}
	return false
}

func (c *secretCtx) rulesBCD(kept string, parsed []shWord, cmds []listCommand, bodyMention, bodyText, taint bool, depth int) bool {
	mention, loose := bodyMention, false
	heads := make([]int, len(cmds))
	written := secretWritten(cmds)
	for ci, cm := range cmds {
		h := secretHeadIdx(cm.words)
		heads[ci] = h
		allowedHead := false
		if h >= 0 {
			if secretLookupRuns(cm.words, h) {
				return true
			}
			if tok := secretProgToken(cm.words[h]); tok != "" {
				allowedHead = !taint && secretAllowRow(cm.words, h, tok)
			}
		}
		skip, blocked := c.scanBodies(cm.words, depth)
		if blocked {
			return true
		}
		safe := h >= 0 && !allowedHead && secretMentionSafe(cm.words, h)
		for i, w := range cm.words {
			if skip != nil && skip[i] {
				continue
			}
			if (plainAssignment(w) || rawAssignment(w.text)) && secretAssignHolds(w.text) {
				return true
			}
			if i == h && allowedHead {
				continue
			}
			switch secretMentionKindOf(cm.words, i, h, bodyText) {
			case secretMentionLive:
				mention = true
			case secretMentionLoose:
				loose = true
			}
			if h < 0 || allowedHead || safe || i == h || i < h || w.rop != "" || w.fd {
				continue
			}
			if secretWordRuns(w) {
				return true
			}
		}
	}
	if secretNonLitHeadLead(cmds, heads, kept) {
		return true
	}
	if !mention {
		return loose && secretLooseBlocks(parsed, cmds, heads, written)
	}
	for ci, cm := range cmds {
		if h := heads[ci]; h >= 0 && secretRunner(cm.words, h, cm.before, written) {
			return true
		}
	}
	return runsLaterWords(parsed)
}

func (c *secretCtx) scanBodies(words []shWord, depth int) (skip []bool, blocked bool) {
	for _, b := range shellBodiesOf(words) {
		if b.over {
			return skip, true
		}
		if b.opaque {
			continue
		}
		if skip == nil {
			skip = make([]bool, len(words))
		}
		for _, i := range b.at {
			if i >= 0 && i < len(skip) {
				skip[i] = true
			}
		}
		if c.blocks(b.text, depth+1) {
			return skip, true
		}
	}
	return skip, false
}

const (
	secretMentionNone = iota
	secretMentionLoose
	secretMentionLive
)

func secretMentionKindOf(words []shWord, i, h int, bodyText bool) int {
	w := words[i]
	if !secretWordMentionsAs(w, secretHasToken) {
		return secretMentionNone
	}
	pathWord := !bodyText && secretPathWord(w) && !secretProgTextWord(words, i)
	dirArg := i > h && h >= 0 && secretDirMoveHead(words[h])
	if !pathWord || (!dirArg && secretWordMentionsAs(w, secretHasLiveToken)) {
		return secretMentionLive
	}
	return secretMentionLoose
}

func secretLooseBlocks(parsed []shWord, cmds []listCommand, heads []int, written []string) bool {
	redir := secretOutRedirect(parsed)
	for ci, cm := range cmds {
		h := heads[ci]
		if h < 0 {
			continue
		}
		if secretStrongRunner(cm.words, h, cm.before, written) || (redir && secretRunner(cm.words, h, cm.before, written)) {
			return true
		}
		if secretRunner(cm.words, h, cm.before, written) && !secretSinksRead(cmds, heads, ci) {
			return true
		}
	}
	if !redir && secretAllMentionSafe(cmds, heads) {
		return false
	}
	return runsLaterWordsIn(runsLaterSeen{noBin: true}, parsed)
}

func secretAllMentionSafe(cmds []listCommand, heads []int) bool {
	for ci, cm := range cmds {
		h := heads[ci]
		if h < 0 || !secretMentionSafe(cm.words, h) {
			return false
		}
		name := secretHeadName(cm.words[h])
		piped := cm.before == "|" || cm.before == "|&"
		if !secretSearchName(name) && !(piped && secretReadSink(name)) {
			return false
		}
		if name == "uniq" && secretUniqMayWrite(cm.words[h+1:]) {
			return false
		}
	}
	return len(cmds) > 0
}

func secretSearchName(name string) bool {
	switch name {
	case "grep", "egrep", "fgrep", "rg", "ag", "ack", "cd":
		return true
	}
	return false
}

func secretNameByte(c byte) bool {
	return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '_' || c == '.' || c == '-'
}

func secretBoundary(s string, k, end int) bool {
	return (k == 0 || !secretNameByte(s[k-1])) && (end == len(s) || !secretNameByte(s[end]))
}

func secretHasToken(s string) bool {
	if len(s) < 8 {
		return false
	}
	low := strings.ToLower(s)
	return strings.Contains(low, "security") || strings.Contains(low, "secret-tool")
}

func secretAssignHolds(text string) bool {
	i := strings.IndexByte(text, '=')
	return i >= 0 && secretHasToken(text[i+1:])
}

func secretWordMentionsAs(w shWord, has func(string) bool) bool {
	if has(w.text) {
		return true
	}
	d := dequoteShellWord(plainDollarQuotes(w.text))
	if d != w.text && has(d) {
		return true
	}
	return strings.ContainsAny(d, "*?[{") && secretAnyAlt(d, 2) != ""
}

func secretSinksRead(cmds []listCommand, heads []int, ci int) bool {
	for k := ci; k < len(cmds); k++ {
		if cmds[k].after != "|" && cmds[k].after != "|&" {
			continue
		}
		if k+1 >= len(cmds) {
			return false
		}
		h := heads[k+1]
		if h < 0 || !secretReadSink(secretHeadName(cmds[k+1].words[h])) || secretOutRedirect(cmds[k+1].words) {
			return false
		}
		if secretHeadName(cmds[k+1].words[h]) == "uniq" && secretUniqMayWrite(cmds[k+1].words[h+1:]) {
			return false
		}
	}
	return true
}

func secretUniqMayWrite(args []shWord) bool {
	operand, optsEnded, optValue := false, false, false
	for _, w := range args {
		if w.rop != "" || w.fd {
			continue
		}
		if operand || secretNonLit(w) || strings.ContainsAny(w.text, "{*?[$`") {
			return true
		}
		a := dequoteShellWord(w.text)
		switch {
		case optValue:
			optValue = false
		case optsEnded || a == "-" || !strings.HasPrefix(a, "-"):
			operand = true
		case a == "--":
			optsEnded = true
		default:
			optValue = inSet(a, "-f", "-s", "-w", "--skip-fields", "--skip-chars", "--check-chars")
		}
	}
	return false
}

func secretOutRedirect(words []shWord) bool {
	for _, w := range words {
		if strings.Contains(w.rop, ">") {
			return true
		}
	}
	return false
}

func secretReadSink(name string) bool {
	switch name {
	case "cat", "head", "tail", "cut", "wc", "uniq", "tr", "nl", "column", "fold", "rev", "tac",
		"grep", "egrep", "fgrep", "expand", "unexpand", "paste", "fmt":
		return true
	}
	return false
}

func secretPathWord(w shWord) bool {
	if w.rop != "" && strings.Contains(w.rop, "<<") {
		return false
	}
	for _, s := range [2]string{w.text, dequoteShellWord(plainDollarQuotes(w.text))} {
		if s == "" || s[0] == '-' || strings.ContainsAny(s, " \t\r\n$`;&|<>(){}!%=") {
			return false
		}
	}
	return true
}

func secretProgTextWord(words []shWord, i int) bool {
	for j := i - 1; j >= 0; j-- {
		if words[j].rop != "" || words[j].fd {
			continue
		}
		return secretAnyArg(words[j:j+1], secretInlineOpt)
	}
	return false
}

func secretHasLiveToken(s string) bool {
	if len(s) < 8 {
		return false
	}
	low := strings.ToLower(s)
	for _, tok := range [2]string{"security", "secret-tool"} {
		for from := 0; from < len(low); {
			k := strings.Index(low[from:], tok)
			if k < 0 {
				break
			}
			k += from
			from = k + 1
			if !secretInertAt(s, k, k+len(tok)) {
				return true
			}
		}
	}
	return false
}

func secretInertAt(s string, k, end int) bool {
	if secretInertAfter(s, end) {
		return true
	}
	if k == 0 || !secretAlnum(s[k-1]) {
		return false
	}
	j := k
	for j > 0 && secretAlnum(s[j-1]) {
		j--
	}
	if j > 0 && secretEscapeRun(s, j, k) {
		return false
	}
	return !secretPrintfSpec(s[:k])
}

func secretInertAfter(s string, end int) bool {
	if end >= len(s) {
		return false
	}
	return s[end] == '/' || (s[end] == '.' && end+1 < len(s) && secretAlnum(s[end+1]))
}

func secretEscapeRun(s string, j, k int) bool {
	if (s[j-1] == '\\' || s[j-1] == '%') && k-j <= 4 {
		return true
	}
	return s[j-1] == '\\' && secretUniEscape(s[j:k])
}

func secretUniEscape(run string) bool {
	if len(run) < 2 || (run[0] != 'u' && run[0] != 'U') {
		return false
	}
	max := 4
	if run[0] == 'U' {
		max = 8
	}
	if len(run)-1 > max {
		return false
	}
	for i := 1; i < len(run); i++ {
		if !isHexDigit(run[i]) {
			return false
		}
	}
	return true
}

func secretPrintfSpec(s string) bool {
	i := len(s) - 1
	if i < 1 || !isASCIILetter(s[i]) {
		return false
	}
	for i--; i >= 0; i-- {
		switch c := s[i]; {
		case c == '%':
			return true
		case secretPrintfFlag(c):
		default:
			return false
		}
	}
	return false
}

func secretPrintfFlag(c byte) bool {
	return strings.IndexByte("-+ #'.*", c) >= 0 || (c >= '0' && c <= '9')
}

func secretDirMoveHead(hw shWord) bool {
	if secretNonLit(hw) {
		return false
	}
	switch secretHeadName(hw) {
	case "cd", "pushd", "popd":
		return true
	}
	return false
}

func secretAlnum(c byte) bool {
	return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9')
}

func secretWordRuns(w shWord) bool {
	d := dequoteShellWord(plainDollarQuotes(w.text))
	if secretFormRuns(d) || secretTokenThenExpansion(d) != "" {
		return true
	}
	sk := secretSkeleton(d)
	return sk != d && secretFormRuns(sk)
}

func secretFormRuns(d string) bool {
	if secretAnyAlt(d, 2) != "" {
		return true
	}
	if strings.ContainsAny(d, "=:") {
		for _, seg := range strings.FieldsFunc(d, func(r rune) bool { return r == '=' || r == ':' }) {
			if secretAnyAlt(seg, 2) != "" {
				return true
			}
		}
	}
	return secretCmdShaped(d)
}

func secretCmdShaped(d string) bool {
	if len(d) < 10 {
		return false
	}
	low := strings.ToLower(d)
	for _, tok := range [2]string{"security", "secret-tool"} {
		for from := 0; from < len(low); {
			k := strings.Index(low[from:], tok)
			if k < 0 {
				break
			}
			k += from
			from = k + 1
			end := k + len(tok)
			if !secretBoundary(low, k, end) || end >= len(low) || (low[end] != ' ' && low[end] != '\t') || strings.TrimSpace(low[end:]) == "" {
				continue
			}
			j := k
			for j > 0 && (low[j-1] == ' ' || low[j-1] == '\t') {
				j--
			}
			if j == 0 || strings.IndexByte(";|&(\n`{!='\"", low[j-1]) >= 0 {
				return true
			}
		}
	}
	return false
}

func secretNonLit(w shWord) bool {
	if w.text == "[" || w.text == "[[" {
		return false
	}
	return w.dollar || w.subst || w.glob || w.split
}

func secretHeadName(w shWord) string {
	return strings.ToLower(progBase(strings.TrimPrefix(dequoteShellWord(plainDollarQuotes(w.text)), "=")))
}

func secretAlts(w shWord) []string {
	d := dequoteShellWord(plainDollarQuotes(w.text))
	if !strings.Contains(d, "{") {
		return []string{d}
	}
	alts, _ := expandBracesT(d, 0)
	if len(alts) == 0 {
		return []string{d}
	}
	return alts
}

func secretAnyArg(args []shWord, pred func(string) bool) bool {
	for _, w := range args {
		if w.rop != "" || w.fd {
			continue
		}
		for _, a := range secretAlts(w) {
			if pred(a) {
				return true
			}
		}
	}
	return false
}

func secretFirstAlts(args []shWord, skipOpts bool) []string {
	for _, w := range args {
		if w.rop != "" || w.fd {
			continue
		}
		alts := secretAlts(w)
		if !skipOpts {
			return alts
		}
		var out []string
		for _, a := range alts {
			if a != "" && !strings.HasPrefix(a, "-") {
				out = append(out, a)
			}
		}
		if len(out) > 0 {
			return out
		}
	}
	return nil
}

func secretAllIn(items []string, set func(string) bool) bool {
	for _, a := range items {
		if !set(a) {
			return false
		}
	}
	return len(items) > 0
}

func secretLongOpt(a, full string, min int) bool {
	if i := strings.IndexByte(a, '='); i >= 0 {
		a = a[:i]
	}
	return len(a) >= min && strings.HasPrefix(full, a)
}

func secretBundleHas(a string, want byte) bool {
	if len(a) < 2 || a[0] != '-' || a[1] == '-' {
		return false
	}
	for i := 1; i < len(a) && a[i]|0x20 >= 'a' && a[i]|0x20 <= 'z'; i++ {
		if a[i] == want {
			return true
		}
	}
	return false
}

func secretGitRunOpt(a string) bool {
	return secretBundleHas(a, 'O') ||
		strings.HasPrefix(a, "--config-env") || strings.HasPrefix(a, "--exec-path") ||
		(strings.HasPrefix(a, "--") && (secretLongOpt(a, "--upload-pack", 4) || secretLongOpt(a, "--receive-pack", 4) ||
			secretLongOpt(a, "--exec", 4) || secretLongOpt(a, "--open-files-in-pager", 4) || secretLongOpt(a, "--exec-path", 4) ||
			secretLongOpt(a, "--config-env", 4)))
}

func secretGit(args []shWord) (subs []string, risky bool) {
	for _, w := range args {
		if w.rop != "" || w.fd {
			continue
		}
		for _, a := range secretAlts(w) {
			if secretGitRunOpt(a) {
				risky = true
			}
		}
	}
	for i := 0; i < len(args); i++ {
		if args[i].rop != "" || args[i].fd {
			continue
		}
		more, skip := false, false
		for _, a := range secretAlts(args[i]) {
			switch {
			case a == "":
				more = true
			case a == "-C", a == "--git-dir", a == "--work-tree", a == "--namespace", a == "--super-prefix":
				more, skip = true, true
			case strings.HasPrefix(a, "-c"):
				risky, more = true, true
			case strings.HasPrefix(a, "-"):
				more = true
			default:
				subs = append(subs, a)
			}
		}
		if skip {
			i++
		}
		if !more {
			break
		}
	}
	return subs, risky
}

func secretGitSub(sub string) bool {
	switch sub {
	case "log", "show", "status", "diff", "add", "commit", "push", "blame", "branch", "tag", "grep",
		"rev-parse", "ls-files", "shortlog", "describe", "reflog":
		return true
	}
	return false
}

func secretHasArg(args []shWord, opts ...string) bool {
	return secretAnyArg(args, func(a string) bool { return slices.Contains(opts, a) })
}

func secretFindRuns(args []shWord) bool {
	if secretHasArg(args, "-exec", "-execdir", "-ok", "-okdir") {
		return true
	}
	for _, w := range args {
		if w.rop == "" && !w.fd && w.split {
			return true
		}
	}
	return false
}

func secretRgRuns(words []shWord) bool {
	if rgRunsProgram(words) {
		return true
	}
	for i := 1; i < len(words); i++ {
		if words[i].rop != "" || words[i].fd {
			continue
		}
		alts := secretAlts(words[i])
		if len(alts) == 1 && alts[0] == words[i].text {
			continue
		}
		for _, a := range alts {
			cp := slices.Clone(words)
			cp[i].text = a
			if rgRunsProgram(cp) {
				return true
			}
		}
	}
	return false
}

func secretLookupRuns(words []shWord, h int) bool {
	switch secretHeadName(words[h]) {
	case "compgen", "whence", "gcm", "get-command":
	default:
		return false
	}
	return secretAnyArg(words[h+1:], func(a string) bool {
		a = strings.ToLower(a)
		if len(a) < 3 || a[0] == '-' {
			return false
		}
		return strings.HasPrefix("security", a) || strings.HasPrefix("secret-tool", a) || secretNameHit(a, 2) != ""
	})
}

func secretWritten(cmds []listCommand) []string {
	var out []string
	add := func(t string) {
		d := dequoteShellWord(plainDollarQuotes(t))
		if d == "" || strings.HasPrefix(d, "/dev/") {
			return
		}
		out = append(out, strings.ToLower(progBase(d)))
	}
	for _, cm := range cmds {
		for _, w := range cm.words {
			if w.rop != "" && strings.Contains(w.rop, ">") {
				add(w.text)
			}
		}
		h := secretHeadIdx(cm.words)
		if h < 0 {
			continue
		}
		h = secretUnwrapHead(cm.words, h)
		if h < 0 {
			continue
		}
		ops := secretOperandWords(cm.words[h+1:])
		for _, v := range secretOutputOpts(cm.words[h+1:]) {
			add(v)
		}
		switch secretHeadName(cm.words[h]) {
		case "tee", "sponge":
			for _, w := range ops {
				add(w.text)
			}
		case "cp", "mv", "install", "ln", "rsync", "ditto", "scp", "gcp", "link":
			if len(ops) > 0 {
				add(ops[len(ops)-1].text)
			}
		case "dd":
			for _, w := range ops {
				if strings.HasPrefix(w.text, "of=") {
					add(w.text[3:])
				}
			}
		}
	}
	return out
}

func secretOutputOpts(args []shWord) []string {
	var out []string
	for i, w := range args {
		if w.rop != "" || w.fd {
			continue
		}
		vals, next := secretOutputOptValue(secretPlainWord(w.text))
		for _, val := range vals {
			if val != "" {
				out = append(out, val)
			}
		}
		if next && i+1 < len(args) && args[i+1].rop == "" && !args[i+1].fd {
			out = append(out, secretPlainWord(args[i+1].text))
		}
	}
	return out
}

func secretPlainWord(w string) string {
	return dequoteShellWord(plainDollarQuotes(w))
}

var secretLongOutputOpts = []string{"output", "output-document", "outfile", "out-file"}

func secretLongOutputOpt(name string) bool {
	if len(name) < 5 {
		return false
	}
	for _, o := range secretLongOutputOpts {
		if strings.HasPrefix(o, name) {
			return true
		}
	}
	return false
}

func secretOutputOptValue(a string) (vals []string, next bool) {
	if len(a) < 2 || a[0] != '-' {
		return nil, false
	}
	if a[1] == '-' {
		name, v, hasValue := strings.Cut(a[2:], "=")
		if name == "o" || secretLongOutputOpt(name) {
			return []string{v}, !hasValue
		}
		return nil, false
	}
	if a[1] == 'o' || a[1] == 'O' {
		return secretLetterValues(a[1], a[2:], len(a) == 2)
	}
	return secretBundleOptValue(a)
}

func secretLetterValues(letter byte, rest string, lone bool) (vals []string, next bool) {
	next = lone || secretLoneRemoteName(letter, rest)
	vals = []string{rest}
	if strings.HasPrefix(rest, "=") {
		vals = append(vals, rest[1:])
	}
	if letter == 'O' && rest != "" {
		more, moreNext := secretOutputOptValue("-" + rest)
		vals = append(vals, more...)
		next = next || moreNext
	}
	return vals, next
}

func secretLoneRemoteName(letter byte, rest string) bool {
	return letter == 'O' && rest != "" && !strings.Contains(rest, "/")
}

const secretOptBundleChars = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789#"

func secretBundleOptValue(a string) (vals []string, next bool) {
	i := strings.IndexAny(a[1:], "oO")
	if i <= 0 || strings.Trim(a[1:1+i], secretOptBundleChars) != "" {
		return nil, false
	}
	if 2+i == len(a) {
		return nil, true
	}
	return secretLetterValues(a[1+i], a[2+i:], false)
}

func secretOperandWords(args []shWord) []shWord {
	var ops []shWord
	for _, w := range args {
		if w.rop == "" && !w.fd && !strings.HasPrefix(w.text, "-") {
			ops = append(ops, w)
		}
	}
	return ops
}

func secretUnwrapHead(words []shWord, h int) int {
	for h >= 0 && secretWrapper(secretHeadName(words[h])) {
		next := -1
		for k := h + 1; k < len(words); k++ {
			if secretProgramCandidate(words[k]) {
				next = k
				break
			}
		}
		h = next
	}
	return h
}

func secretProgramCandidate(w shWord) bool {
	return w.rop == "" && !w.fd && !strings.HasPrefix(w.text, "-") && !plainAssignment(w) &&
		!rawAssignment(w.text) && (w.text == "" || w.text[0] < '0' || w.text[0] > '9')
}

func secretWrittenHas(written []string, w shWord) bool {
	if len(written) == 0 {
		return false
	}
	d := dequoteShellWord(plainDollarQuotes(w.text))
	return d != "" && slices.Contains(written, strings.ToLower(progBase(d)))
}

func secretMentionSafe(words []shWord, h int) bool {
	hw := words[h]
	if secretNonLit(hw) {
		return false
	}
	args := words[h+1:]
	switch secretHeadName(hw) {
	case "rg":
		return !secretRgRuns(words[h:])
	case "grep", "egrep", "fgrep",
		"echo", "cat", "head", "tail", "wc", "uniq", "cut", "tr", "nl", "column", "fold", "rev", "jq",
		"diff", "cmp", "ls", "cd", "pwd", "stat", "file", "readlink", "realpath", "basename", "dirname", "du", "mkdir", "touch",
		":", "true", "false",
		"apropos", "whatis", "tldr", "which", "whereis", "type",
		"otool", "nm", "strings", "shasum", "sha256sum", "md5", "md5sum":
		return true
	case "ag", "ack":
		return !secretAnyArg(args, func(a string) bool { return secretLongOpt(a, "--pager", 4) })
	case "less", "more":
		return !secretAnyArg(args, func(a string) bool { return strings.HasPrefix(a, "+") })
	case "man", "info":
		return !secretAnyArg(args, secretPagerOpt)
	case "printf":
		return !secretAnyArg(args, func(a string) bool { return strings.HasPrefix(a, "-v") })
	case "test", "[":
		return !secretAnyArg(args, secretTestEvalOpt)
	case "git":
		subs, risky := secretGit(args)
		return !risky && (len(subs) == 0 || secretAllIn(subs, secretGitSub))
	case "command":
		return secretAllIn(secretFirstAlts(args, false), func(a string) bool { return a == "-v" || a == "-V" })
	case "codesign":
		return secretAnyArg(args, func(a string) bool {
			return len(a) > 1 && a[0] == '-' && a[1] != '-' && strings.ContainsAny(a[1:], "dv")
		})
	case "find":
		return !secretFindRuns(args)
	case "ssg":
		return secretAllIn(secretFirstAlts(args, true), func(a string) bool {
			switch a {
			case "recall", "probe", "audit", "help", "explain", "status", "rule":
				return true
			}
			return false
		})
	case "scion":
		return secretAllIn(secretFirstAlts(args, true), func(a string) bool {
			switch a {
			case "change", "land", "show", "status", "log":
				return true
			}
			return false
		})
	case "gh":
		return secretAllIn(secretFirstAlts(args, true), func(a string) bool {
			switch a {
			case "pr", "issue", "label", "search", "release", "repo", "run", "api":
				return true
			}
			return false
		})
	}
	return false
}

func secretPagerOpt(a string) bool {
	if strings.HasPrefix(a, "--") {
		return secretLongOpt(a, "--pager", 3) || secretLongOpt(a, "--html", 3)
	}
	if len(a) > 1 && a[0] == '-' {
		return strings.ContainsAny(a[1:], "PH")
	}
	return false
}

func secretTestEvalOpt(a string) bool {
	switch a {
	case "-v", "-R", "-eq", "-ne", "-lt", "-le", "-gt", "-ge":
		return true
	}
	return false
}

func secretInterp(name string) bool {
	name = strings.TrimRight(name, "0123456789.")
	switch name {
	case "perl", "ruby", "node", "nodejs", "bun", "deno", "php", "tclsh", "wish", "expect", "rscript", "swift", "sqlite3",
		"gdb", "lldb", "vim", "vi", "nvim", "ex", "ed", "dc":
		return true
	}
	return strings.HasPrefix(name, "python") || strings.HasPrefix(name, "pypy") || strings.HasPrefix(name, "lua")
}

func secretInlineOpt(a string) bool {
	if len(a) < 2 || a[0] != '-' {
		return false
	}
	if a[1] == '-' {
		name := a
		if i := strings.IndexByte(name, '='); i >= 0 {
			name = name[:i]
		}
		switch name {
		case "--eval", "--print", "--command":
			return true
		}
		return false
	}
	for i := 1; i < len(a); i++ {
		c := a[i]
		if c|0x20 < 'a' || c|0x20 > 'z' {
			break
		}
		switch c {
		case 'c', 'e', 'E', 'p', 'r', 'x':
			return true
		}
	}
	return false
}

func secretEnvSplit(args []shWord) bool {
	return secretAnyArg(args, func(a string) bool {
		if len(a) > 1 && a[0] == '-' && a[1] != '-' {
			for i := 1; i < len(a); i++ {
				c := a[i]
				if c|0x20 < 'a' || c|0x20 > 'z' {
					break
				}
				if c == 'S' {
					return true
				}
			}
			return false
		}
		return strings.HasPrefix(a, "--") && secretLongOpt(a, "--split-string", 3)
	})
}

func secretReadsStdin(words []shWord, h int, before string) bool {
	if before == "|" || before == "|&" {
		return true
	}
	operand := false
	for i, w := range words {
		if w.rop != "" && strings.Contains(w.rop, "<") {
			return true
		}
		if i <= h || w.rop != "" || w.fd {
			continue
		}
		a := dequoteShellWord(w.text)
		if a == "-" {
			return true
		}
		if !strings.HasPrefix(a, "-") {
			operand = true
		}
	}
	return !operand
}

func secretWrapper(name string) bool {
	if wrapperWord(name) || isWrapper(name) {
		return true
	}
	switch name {
	case "timeout", "gtimeout", "stdbuf", "caffeinate", "arch", "setsid", "unbuffer", "flock", "ionice", "chrt", "taskset", "script", "coproc":
		return true
	}
	return false
}

func secretRunner(words []shWord, h int, before string, written []string) bool {
	return secretRunnerAs(words, h, before, written, false)
}

func secretStrongRunner(words []shWord, h int, before string, written []string) bool {
	return secretRunnerAs(words, h, before, written, true)
}

func secretRunnerAs(words []shWord, h int, before string, written []string, strong bool) bool {
	hw := words[h]
	if secretNonLit(hw) || secretWrittenHas(written, hw) {
		return true
	}
	name := secretHeadName(hw)
	if slices.Contains(shellNames(), name) {
		return true
	}
	if runs, known := secretRunnerByName(words, h, name, strong); known {
		return runs
	}
	if name == "env" && secretEnvSplit(words[h+1:]) {
		return true
	}
	if secretInterp(name) {
		return secretInterpRuns(words, h, before, written)
	}
	return secretWrapper(name) && secretWrapperRuns(words, h, before, written, strong)
}

func secretRunnerByName(words []shWord, h int, name string, strong bool) (runs, known bool) {
	args := words[h+1:]
	switch name {
	case "sed", "gsed":
		return !(strong && (secretSedReadOnly(args) || secretSedInPlaceSubst(args)) && !secretOutRedirect(words)), true
	case "awk", "gawk", "mawk", "nawk":
		return true, true
	case "pwsh", "powershell", "cmd", "busybox", "osascript",
		"eval", "source", ".", "alias", "hash", "trap", "xargs", "parallel", "watch", "at", "batch", "tmux", "screen", "ssh",
		"script", "socat",
		"iex", "invoke-expression", "invoke-command", "icm":
		return true, true
	case "find":
		return secretFindRuns(args), true
	case "git":
		_, risky := secretGit(args)
		return risky, true
	case "rg":
		return secretRgRuns(words[h:]), true
	}
	return false, false
}

func secretInterpRuns(words []shWord, h int, before string, written []string) bool {
	for _, w := range words[h+1:] {
		if w.rop != "" || w.fd {
			continue
		}
		if secretWrittenHas(written, w) || secretAnyArg([]shWord{w}, secretInlineOpt) {
			return true
		}
	}
	return secretReadsStdin(words, h, before)
}

func secretWrapperRuns(words []shWord, h int, before string, written []string, strong bool) bool {
	afterWriter, optValue := false, false
	for k := h + 1; k < len(words); k++ {
		if words[k].rop != "" || words[k].fd {
			continue
		}
		if afterWriter {
			if secretNonLit(words[k]) {
				return true
			}
			continue
		}
		if secretRunnerAs(words, k, before, written, strong) {
			return true
		}
		hn := secretHeadName(words[k])
		afterWriter = !optValue && secretWriterName(hn)
		optValue = inSet(hn, "-u", "-g", "-c", "-p", "-h", "-r", "-t", "-d", "-n")
	}
	return false
}

func secretWriterName(name string) bool {
	switch name {
	case "tee", "sponge", "cp", "mv", "install", "ln", "rsync", "ditto", "scp", "gcp", "link", "dd":
		return true
	}
	return false
}

func secretSedReadOnly(args []shWord) bool {
	script := false
	for _, w := range args {
		if w.rop != "" || w.fd {
			continue
		}
		var ok bool
		if script, ok = secretSedWord(w, script); !ok {
			return false
		}
	}
	return script
}

func secretSedWord(w shWord, script bool) (bool, bool) {
	if secretMayMakeOption(w) {
		return script, false
	}
	a := dequoteShellWord(w.text)
	if script {
		return true, !strings.HasPrefix(a, "-")
	}
	switch {
	case a == "--quiet" || a == "--silent", secretSedOptions(a):
		return false, true
	case secretSedScript(a):
		return true, true
	}
	return false, false
}

func secretMayMakeOption(w shWord) bool {
	return w.dollar || w.subst || w.bslash || (w.glob && w.text != "" && strings.ContainsRune("*?[{", rune(w.text[0])))
}

func secretSedOptions(a string) bool {
	return len(a) > 1 && a[0] == '-' && a[1] != '-' && strings.Trim(a[1:], "nErsz") == ""
}

func secretSedScript(a string) bool {
	for cmd := range strings.SplitSeq(a, ";") {
		i := 0
		for i < len(cmd) && (cmd[i] >= '0' && cmd[i] <= '9' || cmd[i] == ',' || cmd[i] == '$') {
			i++
		}
		if i == 0 || len(cmd)-i != 1 || !strings.ContainsRune("pPdq=", rune(cmd[i])) {
			return false
		}
	}
	return true
}
