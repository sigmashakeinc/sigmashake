package server

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
)

type hpFormEnv struct {
	Home string
	Root string
}

func hpFormTokenLen(s string, mcp bool) int {
	if mcp {
		if strings.HasPrefix(s, "${userHome}") {
			return len("${userHome}")
		}
		return 0
	}
	if strings.HasPrefix(s, "${HOME}") {
		return len("${HOME}")
	}
	if strings.HasPrefix(s, "$HOME") {
		rest := s[len("$HOME"):]
		if rest == "" || !hpIsIdentByte(rest[0]) {
			return len("$HOME")
		}
	}
	return 0
}

func hpIsASCIILetter(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
}

func hpIsIdentByte(c byte) bool {
	return c == '_' || c >= '0' && c <= '9' || hpIsASCIILetter(c)
}

var hpShellExpandOS = runtime.GOOS

func hpExpandForms(cmd, home string, mcp bool) string {
	if home == "" || strings.ContainsAny(home, "\"'\\`") {
		return cmd
	}
	if !mcp && hpShellExpandOS == "windows" {
		return cmd
	}
	x := &hpFormExpander{cmd: cmd, home: home, mcp: mcp, spaced: strings.ContainsAny(home, " \t\n")}
	for i := 0; i < len(cmd); i++ {
		i = x.step(i)
	}
	return x.b.String()
}

type hpFormExpander struct {
	cmd, home string
	mcp       bool
	spaced    bool
	b         strings.Builder
	quote     byte
}

func (x *hpFormExpander) step(i int) int {
	ch := x.cmd[i]
	if x.isEscape(ch, i) {
		x.b.WriteByte(ch)
		x.b.WriteByte(x.cmd[i+1])
		return i + 1
	}
	if !x.mcp {
		x.trackQuote(ch)
	}
	if x.mayExpand(ch) {
		if n := hpFormTokenLen(x.cmd[i:], x.mcp); n > 0 {
			x.b.WriteString(x.home)
			return i + n - 1
		}
	}
	x.b.WriteByte(ch)
	return i
}

func (x *hpFormExpander) isEscape(ch byte, i int) bool {
	return !x.mcp && x.quote != '\'' && ch == '\\' && i+1 < len(x.cmd)
}

func (x *hpFormExpander) trackQuote(ch byte) {
	switch {
	case x.quote == 0 && (ch == '\'' || ch == '"'):
		x.quote = ch
	case x.quote != 0 && ch == x.quote:
		x.quote = 0
	}
}

func (x *hpFormExpander) mayExpand(ch byte) bool {
	return ch == '$' && x.quote != '\'' && (x.mcp || !x.spaced || x.quote == '"')
}

const CursorWrapperSHA256 = "1eb8923453021f411eae4b94c56597670189d18a59e7aac575bdb1033e52280a"

const hpWrapperMaxBytes = 8192

func CursorWrapperIsCanonical(path string) bool {
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return false
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil || !fi.Mode().IsRegular() || fi.Size() > hpWrapperMaxBytes {
		return false
	}
	body, err := io.ReadAll(io.LimitReader(f, hpWrapperMaxBytes+1))
	if err != nil || len(body) > hpWrapperMaxBytes {
		return false
	}
	sum := sha256.Sum256(body)
	return hex.EncodeToString(sum[:]) == CursorWrapperSHA256
}

var hpWrapperHomeParts = []string{".local/bin/ssg", ".sigmashake/bin/ssg"}

func hpWrapperTarget(home string) string {
	for _, part := range hpWrapperHomeParts {
		if p := filepath.Join(home, filepath.FromSlash(part)); hpIsExecutableFile(p) {
			return p
		}
	}
	return filepath.Join(home, filepath.FromSlash(hpWrapperHomeParts[0]))
}

var hpProgramPathOS = runtime.GOOS

func hpIsWindowsRelative(prog string) bool {
	if hpProgramPathOS != "windows" || !strings.ContainsAny(prog, `\/`) {
		return false
	}
	if prog[0] == '\\' || prog[0] == '/' {
		return false
	}
	if len(prog) >= 3 && prog[1] == ':' && (prog[2] == '\\' || prog[2] == '/') {
		return false
	}
	return true
}

func hpIsAbsoluteProgram(prog string) bool {
	if prog == "" {
		return false
	}
	if hpProgramPathOS == "windows" {
		return hpIsAbsoluteWindowsProgram(prog)
	}
	return prog[0] == '/'
}

func hpIsAbsoluteWindowsProgram(prog string) bool {
	if prog[0] == '\\' || prog[0] == '/' {
		return true
	}
	return hpIsASCIILetter(prog[0]) && len(prog) >= 3 && prog[1] == ':' && (prog[2] == '\\' || prog[2] == '/')
}

func hpIsRelativeProgramPath(prog string) bool {
	return strings.ContainsAny(prog, `/\`) && !hpIsAbsoluteProgram(prog)
}

func hpIsProjectRelative(prog string) bool {
	return strings.Contains(prog, "/") && !strings.HasPrefix(prog, "/") &&
		!strings.ContainsAny(prog, "\\:$[]*?{}~")
}

func hpHasParentSegment(prog string) bool {
	for _, seg := range strings.Split(prog, "/") {
		if seg == ".." {
			return true
		}
	}
	cleaned := path.Clean(prog)
	return cleaned == ".." || strings.HasPrefix(cleaned, "../")
}

func hpQuoteWord(w string) string {
	if w != "" && !strings.ContainsAny(w, " \t\n\"'\\") {
		return w
	}
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(w) + `"`
}

func hpResolveProgramForm(cmd string, env hpFormEnv) string {
	words := hpCommandWords(cmd)
	if len(words) == 0 || !(hpIsProjectRelative(words[0]) || hpIsWindowsRelative(words[0])) {
		return cmd
	}
	if env.Root == "" {
		return hpJoinWords(string(filepath.Separator)+"not-credited-no-project-root", words[1:])
	}
	return hpJoinWords(hpQuoteWord(hpCreditTarget(cmd, words, env)), words[1:])
}

func hpJoinWords(head string, rest []string) string {
	out := []string{head}
	for _, w := range rest {
		out = append(out, hpQuoteWord(w))
	}
	return strings.Join(out, " ")
}

func hpCreditTarget(cmd string, words []string, env hpFormEnv) string {
	target := filepath.Join(env.Root, filepath.FromSlash(words[0]))
	first := hpShellWords(cmd)
	switch {
	case hpIsWindowsRelative(words[0]):
		target = filepath.Join(env.Root, "not-credited")
	case hpHasParentSegment(words[0]):
		target = filepath.Join(env.Root, "not-credited")
	case len(first) > 0 && first[0] == words[0] &&
		runtime.GOOS != "windows" && hpIsExecutableFile(target) && CursorWrapperIsCanonical(target):
		target = hpWrapperTarget(env.Home)
	default:
		target = filepath.Join(target, "not-credited")
	}
	return target
}

func hpResolveUserPrograms(cmds []string, home string) []string {
	env := hpFormEnv{Home: home}
	out := make([]string, len(cmds))
	for i, c := range cmds {
		out[i] = hpResolveProgramForm(c, env)
	}
	return out
}

func hpResolveUserHookCommands(cmds []string, home string) []string {
	env := hpFormEnv{Home: home}
	out := make([]string, len(cmds))
	for i, c := range cmds {
		out[i] = hpResolveCommandForms(c, env, false)
	}
	return out
}

func hpResolveCommandForms(cmd string, env hpFormEnv, mcp bool) string {
	return hpResolveProgramForm(hpExpandForms(cmd, env.Home, mcp), env)
}

func hpResolveDocForms(v any, env hpFormEnv, mcp bool) {
	switch t := v.(type) {
	case map[string]any:
		for k, x := range t {
			if s, ok := x.(string); ok && k == "command" {
				t[k] = hpResolveCommandForms(s, env, mcp)
				continue
			}
			hpResolveDocForms(x, env, mcp)
		}
	case []any:
		for _, x := range t {
			hpResolveDocForms(x, env, mcp)
		}
	}
}

func hpResolveFormsInJSON(body string, env hpFormEnv, mcp bool) string {
	doc, ok := hpJSONObject(body)
	if !ok {
		return body
	}
	hpResolveDocForms(doc, env, mcp)
	out, err := json.Marshal(doc)
	if err != nil {
		return body
	}
	return string(out)
}

var hpEnvAllowed = map[string]bool{
	"SSG_CLIENT":          true,
	"SSG_NO_UPDATE_CHECK": true,
	"SSG_NO_TIP":          true,
}

func hpHasShellOperator(cmd string) bool {
	var quote byte
	wordStart := true
	for i := 0; i < len(cmd); i++ {
		ch := cmd[i]
		var next byte
		if i+1 < len(cmd) {
			next = cmd[i+1]
		}
		wasUnquoted := quote == 0
		var refused bool
		quote, refused = hpShellScanStep(quote, ch, next, wordStart, i > 0 && cmd[i-1] == '=')
		if refused {
			return true
		}
		if wasUnquoted {
			wordStart = ch == ' ' || ch == '\t'
		}
	}
	return quote != 0
}

func hpShellScanStep(quote, ch, next byte, wordStart, prevEq bool) (byte, bool) {
	switch quote {
	case '\'':
		if ch == '\'' {
			return 0, false
		}
		return quote, false
	case '"':
		if ch == '"' {
			return 0, false
		}
		return quote, hpDoubleQuotedRefused(ch, next)
	}
	return hpUnquotedStep(ch, wordStart, prevEq)
}

func hpUnquotedStep(ch byte, wordStart, prevEq bool) (byte, bool) {
	switch {
	case ch == '\'' || ch == '"':
		return ch, false
	case ch == '=' && (wordStart || prevEq):
		return 0, true
	case !hpUnquotedPlain(ch):
		return 0, true
	}
	return 0, false
}

func hpDoubleQuotedRefused(ch, next byte) bool {
	switch {
	case ch == '`':
		return true
	case ch == '$' && hpDollarExpands(next):
		return true
	case ch == '\\' && strings.IndexByte("$`\"\\\n", next) >= 0 && next != 0:
		return true
	}
	return false
}

func hpUnquotedPlain(ch byte) bool {
	switch {
	case ch >= 'a' && ch <= 'z', ch >= 'A' && ch <= 'Z', ch >= '0' && ch <= '9':
		return true
	}
	return strings.IndexByte("._/=:@+,- \t", ch) >= 0
}

func hpDollarExpands(next byte) bool {
	return strings.IndexByte("\"' \t", next) < 0
}

func hpCommandFormIsPlain(cmd string) bool {
	if hpHasShellOperator(cmd) {
		return false
	}
	for _, w := range hpShellWords(cmd) {
		if w == "env" {
			continue
		}
		if !hpEnvAssignRE().MatchString(w) {
			break
		}
		if !hpEnvAllowed[w[:strings.IndexByte(w, '=')]] {
			return false
		}
	}
	return true
}
