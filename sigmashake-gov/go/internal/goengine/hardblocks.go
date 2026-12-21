package goengine

import (
	"encoding/json"
	"os"
	"path"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/sigmashakeinc/ssg-go/internal/rulesyncdeny"
)

type HardBlockCode int

const (
	HardBlockAllow         HardBlockCode = 0
	HardBlockTamperProtect HardBlockCode = 1
	HardBlockRuleProtect   HardBlockCode = 2
)

var protectedSuffixes = []string{
	"audit_log.db",
	"audit.db",
	"ssg.db",
	"evald.sock",
	"rules.db",
	"global.db",
	"keys/",
	"plan.json",
	"dashboard.token",
	".eval_counter",
	"desktop-open.stamp",
	"dashboard-auth.json",
	"operators.json",
	"operators.json.lock",
	"dashboard.token.dpapi",
	"token-store.json",
	"hook.key",
	"plugin-auth.key",
	"configguard/state.json",
	"memoryguard/state.json",
	"configguard-policy.json",
	"rules-inbox",
}

var tamperEnvPatterns = []string{
	"SSG_HOOK_FAIL_OPEN",
	"SSG_TRIGGERS_ENABLED",
	"SSG_DASHBOARD_TOKEN",
	"NODE_ENV",
	"SSG_TEST_PUBLIC_KEY",
	"SSG_MAS",
	"SSG_FAIL_CLOSED",
	"SSG_FAIL_OPEN",
	"SSG_RULE_WRITE_ENFORCEMENT",
	"SSG_GUARDRAILS_LEVEL",
	"SSG_DASHBOARD_ALLOW_NO_AUTH",
	"SSG_GUARD_ENABLED",
}

func IsTamperEnvName(name string) bool {
	for _, envVar := range tamperEnvPatterns {
		if strings.EqualFold(name, envVar) {
			return true
		}
	}
	return false
}

const (
	rulesDirSuffix = ".sigmashake/rules/"
	rulesExtension = ".rules"
	rulesDirName   = ".sigmashake/rules"
)

func isWriteTool(tool string) bool {
	switch tool {
	case "Write", "Edit", "MultiEdit", "apply_patch",
		"update_plan", "write_file", "write_to_file",
		"edit_file", "replace_file_content",
		"multi_replace_file_content", "create_file",
		"str_replace_editor", "patch",
		"CopyFromBox", "CopyToBox", "copy_file",
		"copy_from_box", "copy_to_box", "NotebookEdit":
		return true
	}
	return false
}

var destructivePrefixes = []string{
	"rm ",
	"mv ",
	"cp ",
	"tee ",
	"truncate",
	"chmod",
	"chown",
	"ssg rule sync",
	"ssg rule install",
	"ssg rule uninstall",
	"ssg hub pull",
	"ssg_write_rule",
}

var windowsWriterPrefixes = []string{
	"set-content",
	"add-content",
	"clear-content",
	"out-file",
	"copy-item",
	"move-item",
	"remove-item",
	"new-item",
	"rename-item",
	"set-itemproperty",
	"set-item",
	"clear-item",
	"ri ",
	"sc ",
	"ac ",
	"del ",
	"erase ",
	"copy ",
	"move ",
	"xcopy",
	"robocopy",
	"rmdir ",
	"rd ",
	"ren ",
	"rni ",
	"mi ",
	"cpi ",
	"ni ",
	"clc ",
	"cli ",
	"si ",
	"sp ",
}

func foldPath(s string) string {
	if !foldPathNeeds(s) {
		return s
	}
	b := make([]byte, 0, len(s))
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c == '\\' {
			c = '/'
		} else if c >= 'A' && c <= 'Z' {
			c += 'a' - 'A'
		}
		if c == '/' && len(b) > 0 && b[len(b)-1] == '/' {
			continue
		}
		b = append(b, c)
	}
	return string(b)
}

func foldPathNeeds(s string) bool {
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c == '\\' || (c >= 'A' && c <= 'Z') || (c == '/' && i+1 < len(s) && s[i+1] == '/') {
			return true
		}
	}
	return false
}

func canonPath(folded string, shell bool) string {
	s := collapseDotSegments(folded)
	s = stripNTFSStreams(s)
	s = stripComponentTails(s, shell)
	s = collapseDotSegments(s)
	s = expandShortName(s)
	if strings.IndexByte(s, '~') >= 0 {
		s = expandTilde(s, primaryHome())
	}
	return expandHomeEnvForms(s)
}

func cleanDotDot(s string, shell bool) string {
	if !strings.Contains(s, "..") {
		return s
	}
	if !shell {
		return cleanWord(s)
	}
	d := dotDotCleaner{s: s}
	var quote byte
	for i := 0; i < len(s); i++ {
		end, q := cleanDotDotStep(s[i], quote)
		quote = q
		if end {
			d.flush(i)
			d.start = i + 1
		}
	}
	d.flush(len(s))
	if d.b == nil {
		return s
	}
	return string(append(d.b, s[d.last:]...))
}

type dotDotCleaner struct {
	s           string
	b           []byte
	last, start int
}

func (d *dotDotCleaner) flush(end int) {
	w := d.s[d.start:end]
	if c := cleanWord(w); c != w {
		if d.b == nil {
			d.b = make([]byte, 0, len(d.s))
		}
		d.b = append(d.b, d.s[d.last:d.start]...)
		d.b = append(d.b, c...)
		d.last = end
	}
}

func cleanDotDotStep(c, quote byte) (bool, byte) {
	if quote != 0 {
		if c == quote {
			return true, 0
		}
		return false, quote
	}
	if c == '"' || c == '\'' {
		return true, c
	}
	return cleanDotDotBreak(c), 0
}

func cleanDotDotBreak(c byte) bool {
	switch c {
	case ' ', '\t', '\r', '\n', ';', '|', '&', '>', '<', '(', ')', '=', ',':
		return true
	}
	return false
}

func cleanWord(w string) string {
	if !hasDotDotSegment(w) {
		return w
	}
	c := path.Clean(w)
	if strings.HasSuffix(w, "/") && !strings.HasSuffix(c, "/") {
		c += "/"
	}
	return c
}

func hasDotDotSegment(w string) bool {
	for from := 0; from < len(w); {
		i := strings.Index(w[from:], "..")
		if i < 0 {
			return false
		}
		pos := from + i
		end := pos + 2
		if (pos == 0 || w[pos-1] == '/') && (end == len(w) || w[end] == '/') {
			return true
		}
		from = pos + 1
	}
	return false
}

func expandTilde(s, home string) string {
	if home == "" || strings.IndexByte(s, '~') < 0 {
		return s
	}
	var b []byte
	last := 0
	for i := 0; i < len(s); i++ {
		if s[i] != '~' || !expandTildeAt(s, i) {
			continue
		}
		b = append(b, s[last:i]...)
		b = append(b, home...)
		last = i + 1
	}
	if b == nil {
		return s
	}
	return string(append(b, s[last:]...))
}

func expandTildeAt(s string, i int) bool {
	if i > 0 {
		if p := s[i-1]; isIdentChar(p) || p == '/' || p == '~' || p == '.' {
			return false
		}
	}
	return i+1 >= len(s) || s[i+1] == '/'
}

func collapseDotSegments(s string) string {
	for {
		n := s
		if strings.Contains(n, "/./") {
			n = strings.ReplaceAll(n, "/./", "/")
		}
		if strings.Contains(n, "/?/") {
			n = strings.ReplaceAll(n, "/?/", "/")
		}
		if strings.Contains(n, "//") {
			n = strings.ReplaceAll(n, "//", "/")
		}
		if len(n) == len(s) {
			return s
		}
		s = n
	}
}

var ntfsStreamNames = []string{"$data", "$index_allocation"}

func stripNTFSStreams(s string) string {
	if !strings.Contains(s, ":$") {
		return s
	}
	var b []byte
	last := 0
	for from := 0; from < len(s); {
		i := strings.Index(s[from:], ":$")
		if i < 0 {
			break
		}
		pos := from + i
		from = pos + 2
		end := ntfsStreamEnd(s, pos)
		if end < 0 {
			continue
		}
		start := pos
		if start > last && s[start-1] == ':' {
			start--
		}
		if b == nil {
			b = make([]byte, 0, len(s))
		}
		b = append(b, s[last:start]...)
		last = end
		from = end
	}
	if b == nil {
		return s
	}
	return string(append(b, s[last:]...))
}

func ntfsStreamEnd(s string, pos int) int {
	for _, name := range ntfsStreamNames {
		end := pos + 1 + len(name)
		if end > len(s) || s[pos+1:end] != name || (end < len(s) && isIdentChar(s[end])) {
			continue
		}
		return end
	}
	return -1
}

func isTokenEnd(c byte) bool {
	switch c {
	case ' ', '\t', '\r', '\n', '/', '"', '\'', ';', '|', '&', '>', '<', ')':
		return true
	}
	return false
}

func stripComponentTails(s string, shell bool) string {
	n := len(s)
	var b []byte
	last := 0
	var quote byte
	for i := 0; i < n; {
		c := s[i]
		if isShellQuoteByte(c) {
			quote = toggleTailQuote(quote, c)
			i++
			continue
		}
		if !isTailByte(c) {
			i++
			continue
		}
		j := tailRunEnd(s, i)
		cut, ok := componentTailCut(s, i, j, quote, shell)
		if ok {
			if b == nil {
				b = make([]byte, 0, n)
			}
			b = append(b, s[last:i]...)
			last = cut
		}
		i = j
	}
	if b == nil {
		return s
	}
	return string(append(b, s[last:]...))
}

func isShellQuoteByte(c byte) bool { return c == '"' || c == '\'' }

func isTailByte(c byte) bool { return c == '.' || c == ' ' }

func toggleTailQuote(quote, c byte) byte {
	if quote == 0 {
		return c
	}
	if quote == c {
		return 0
	}
	return quote
}

func tailRunEnd(s string, i int) int {
	j := i
	for j < len(s) && isTailByte(s[j]) {
		j++
	}
	return j
}

func componentTailCut(s string, i, j int, quote byte, shell bool) (int, bool) {
	cut, ok := componentTailEnd(s, i, j, quote, shell)
	if ok && tailIsDotsWord(s, i, cut) {
		ok = false
	}
	return cut, ok
}

func componentTailEnd(s string, i, j int, quote byte, shell bool) (int, bool) {
	n := len(s)
	if !shell || quote != 0 {
		return j, j == n || s[j] == '/' || (quote != 0 && s[j] == quote)
	}
	d := i
	for d < n && s[d] == '.' {
		d++
	}
	return d, d > i && (d == n || isTokenEnd(s[d]))
}

func tailIsDotsWord(s string, i, cut int) bool {
	if s[i] != '.' {
		return false
	}
	if i > 0 {
		if p := s[i-1]; p != '/' && p != ' ' && p != '\t' && p != '"' && p != '\'' {
			return false
		}
	}
	return dotsOnlyUntil(s, i, cut)
}

func dotsOnlyUntil(s string, from, to int) bool {
	for k := from; k < to; k++ {
		if s[k] != '.' {
			return false
		}
	}
	return true
}

func expandShortName(s string) string {
	const key = "sigmas~"
	if !strings.Contains(s, key) {
		return s
	}
	var b []byte
	last := 0
	for from := 0; from < len(s); {
		i := strings.Index(s[from:], key)
		if i < 0 {
			break
		}
		pos := from + i
		from = pos + len(key)
		q, ok := shortNameEnd(s, pos, len(key))
		if !ok {
			continue
		}
		if b == nil {
			b = make([]byte, 0, len(s)+8)
		}
		b = append(b, s[last:pos]...)
		b = append(b, ".sigmashake"...)
		last = q
		from = q
	}
	if b == nil {
		return s
	}
	return string(append(b, s[last:]...))
}

func shortNameEnd(s string, pos, keyLen int) (int, bool) {
	p := pos + keyLen
	q := digitsEnd(s, p)
	if q == p || (q < len(s) && isIdentChar(s[q])) {
		return q, false
	}
	if pos > 0 {
		if prev := s[pos-1]; isIdentChar(prev) || prev == '.' || prev == '~' {
			return q, false
		}
	}
	return q, true
}

func digitsEnd(s string, p int) int {
	q := p
	for q < len(s) && s[q] >= '0' && s[q] <= '9' {
		q++
	}
	return q
}

var homeEnvForms = []string{
	"${env:home}", "$env:home", "${home}", "$home", "%home%",
}

var userProfileEnvForms = []string{
	"${env:userprofile}", "$env:userprofile", "${userprofile}", "$userprofile", "%userprofile%",
}

var sigmashakeHomeEnvForms = []string{
	"${env:sigmashake_home}", "$env:sigmashake_home", "${sigmashake_home}",
	"$sigmashake_home", "%sigmashake_home%",
}

func foldedHomeValue(v string) string {
	if v == "" {
		return ""
	}
	return foldPath(strings.TrimRight(v, `/\`))
}

func primaryHome() string {
	if h := posixFoldedHome(getHome()); h != "" {
		return h
	}
	return posixFoldedHome(os.Getenv("USERPROFILE"))
}

type posixHomeEntry struct {
	raw, folded string
	win         bool
}

var posixHomeLast atomic.Pointer[posixHomeEntry]

func posixFoldedHome(raw string) string {
	if raw == "" {
		return ""
	}
	win := readsWindowsPaths
	if e := posixHomeLast.Load(); e != nil && e.raw == raw && e.win == win {
		return e.folded
	}
	folded := cwdPosixAbs(foldedHomeValue(raw))
	posixHomeLast.Store(&posixHomeEntry{raw: raw, folded: folded, win: win})
	return folded
}

func expandHomeEnvForms(s string) string {
	if strings.IndexByte(s, '$') < 0 && strings.IndexByte(s, '%') < 0 {
		return s
	}
	home, profile := homeEnvValues()
	if home != "" {
		s = replaceEnvForms(s, homeEnvForms, home)
	}
	if profile != "" {
		s = replaceEnvForms(s, userProfileEnvForms, profile)
	}
	if sg := foldedHomeValue(os.Getenv("SIGMASHAKE_HOME")); sg != "" {
		s = replaceEnvForms(s, sigmashakeHomeEnvForms, sg)
	}
	return s
}

func homeEnvValues() (home, profile string) {
	home = foldedHomeValue(getHome())
	profile = foldedHomeValue(os.Getenv("USERPROFILE"))
	if home == "" {
		home = profile
	}
	if profile == "" {
		profile = home
	}
	return home, profile
}

func replaceEnvForms(s string, forms []string, val string) string {
	for _, form := range forms {
		s = replaceEnvForm(s, form, val)
	}
	return s
}

func replaceEnvForm(s, form, val string) string {
	if !strings.Contains(s, form) {
		return s
	}
	closed := strings.HasSuffix(form, "}") || strings.HasSuffix(form, "%")
	var b []byte
	last := 0
	for from := 0; from < len(s); {
		i := strings.Index(s[from:], form)
		if i < 0 {
			break
		}
		pos := from + i
		end := pos + len(form)
		from = end
		if !closed && end < len(s) && isIdentChar(s[end]) {
			continue
		}
		b = append(b, s[last:pos]...)
		b = append(b, val...)
		last = end
	}
	if b == nil {
		return s
	}
	return string(append(b, s[last:]...))
}

func containsAtWordStart(cmd, pat string) bool {
	stem := strings.TrimSuffix(pat, " ")
	needSep := len(stem) != len(pat)
	for idx := 0; idx <= len(cmd)-len(stem); {
		i := strings.Index(cmd[idx:], stem)
		if i < 0 {
			return false
		}
		pos := idx + i
		end := pos + len(stem)
		boundaryOK := pos == 0 || !isIdentChar(cmd[pos-1])
		sepOK := !needSep || (end < len(cmd) && (cmd[end] == ' ' || cmd[end] == '\t'))
		if boundaryOK && sepOK {
			return true
		}
		idx = pos + 1
	}
	return false
}

func containsAtCommandStart(cmd, pat string) bool {
	stem := strings.TrimSuffix(pat, " ")
	needSep := len(stem) != len(pat)
	for idx := 0; idx <= len(cmd)-len(stem); {
		i := strings.Index(cmd[idx:], stem)
		if i < 0 {
			return false
		}
		pos := idx + i
		end := pos + len(stem)
		sepOK := !needSep || (end < len(cmd) && (cmd[end] == ' ' || cmd[end] == '\t'))
		if sepOK && commandStartBefore(cmd, pos, needSep) {
			return true
		}
		idx = pos + 1
	}
	return false
}

func commandStartBefore(cmd string, pos int, needSep bool) bool {
	if pos == 0 {
		return true
	}
	switch cmd[pos-1] {
	case ' ', '\t', '\n', '\r', ';', '|', '&', '(', '{', '=', '"', '\'', '`':
		return true
	case '/':
		if needSep || pos < 2 {
			return false
		}
		switch cmd[pos-2] {
		case ' ', '\t', '\n', '\r', ';', '|', '&', '(', '{', '=', '"', '\'', '`':
			return false
		}
		return true
	}
	return false
}

func namesRulesDirBare(cmd string) bool {
	for idx := 0; idx < len(cmd); {
		i := strings.Index(cmd[idx:], rulesDirName)
		if i < 0 {
			return false
		}
		end := idx + i + len(rulesDirName)
		if end == len(cmd) {
			return true
		}
		switch cmd[end] {
		case ' ', '\t', '\n', '\r', '"', '\'', '`', ';', '|', '&', ')', '}':
			return true
		}
		idx += i + 1
	}
	return false
}

func containsSedInPlace(cmd string) bool {
	for idx := 0; ; {
		i := strings.Index(cmd[idx:], "sed")
		if i < 0 {
			return false
		}
		pos := idx + i
		idx = pos + 3
		if pos > 0 && isIdentChar(cmd[pos-1]) {
			continue
		}
		if sedInPlaceFlagAt(cmd, idx) {
			return true
		}
	}
}

func sedInPlaceFlagAt(cmd string, idx int) bool {
	j := idx
	for j < len(cmd) && (cmd[j] == ' ' || cmd[j] == '\t') {
		j++
	}
	return j > idx && j+1 < len(cmd) && cmd[j] == '-' && cmd[j+1] == 'i'
}

var (
	homeOnce sync.Once
	homeVal  string
)

func getHome() string {
	homeOnce.Do(func() { homeVal = os.Getenv("HOME") })
	return homeVal
}

func dataHomeAnchors() []string {
	anchors := appendDataHomeAnchors(make([]string, 0, 2))
	if len(anchors) == 0 {
		return nil
	}
	return anchors
}

func appendDataHomeAnchors(dst []string) []string {
	anchors := appendAnchors(dst, os.Getenv("SIGMASHAKE_HOME"), getHome(), os.Getenv("USERPROFILE"))
	if !readsWindowsPaths {
		return anchors
	}
	return withDriveSpellings(anchors)
}

func withDriveSpellings(anchors []string) []string {
	var extra []string
	for _, a := range anchors {
		for _, alt := range altDriveSpellings(a) {
			if !anchorListHas(anchors, alt) && !anchorListHas(extra, alt) {
				extra = append(extra, alt)
			}
		}
	}
	if extra == nil {
		return anchors
	}
	return append(anchors[:len(anchors):len(anchors)], extra...)
}

func anchorListHas(list []string, a string) bool {
	fa := foldPath(a)
	for _, b := range list {
		if foldPath(b) == fa {
			return true
		}
	}
	return false
}

func altDriveSpellings(a string) []string {
	if letter, rest, ok := splitDrivePath(a); ok {
		return []string{"/" + letter + "/" + rest, "/" + rest}
	}
	if letter, rest, ok := splitMsysDrivePath(a); ok {
		return []string{letter + ":/" + rest, "/" + rest}
	}
	return nil
}

func splitDrivePath(a string) (letter, rest string, ok bool) {
	if len(a) > 3 && isASCIILetter(a[0]) && a[1] == ':' && isPathSepByte(a[2]) {
		return strings.ToLower(a[:1]), a[3:], true
	}
	return "", "", false
}

func splitMsysDrivePath(a string) (letter, rest string, ok bool) {
	if len(a) > 3 && a[0] == '/' && isASCIILetter(a[1]) && isPathSepByte(a[2]) {
		return strings.ToLower(a[1:2]), a[3:], true
	}
	return "", "", false
}

func isPathSepByte(c byte) bool {
	return c == '/' || c == '\\'
}

func anchorsFor(sgHome, home, profile string) []string {
	out := appendAnchors(make([]string, 0, 2), sgHome, home, profile)
	if len(out) == 0 {
		return nil
	}
	return out
}

func appendAnchors(dst []string, sgHome, home, profile string) []string {
	if sgHome != "" {
		return append(dst, strings.TrimRight(sgHome, `/\`)+"/")
	}
	const dataDir = "/.sigmashake/"
	trimmedHome := ""
	if home != "" {
		trimmedHome = strings.TrimRight(home, `/\`)
		dst = append(dst, trimmedHome+dataDir)
	}
	if profile != "" {
		trimmedProfile := strings.TrimRight(profile, `/\`)
		if home == "" || foldPath(trimmedHome) != foldPath(trimmedProfile) {
			dst = append(dst, trimmedProfile+dataDir)
		}
	}
	return dst
}

var tildeTargets = sync.OnceValue(func() []string {
	out := make([]string, len(protectedSuffixes))
	for i, suffix := range protectedSuffixes {
		out[i] = "~/.sigmashake/" + suffix
	}
	return out
})

func CheckHardBlocks(tool, cmd, path string, ruleWriteEnforcement bool) HardBlockCode {
	code, _ := CheckHardBlocksDetail(tool, cmd, path, ruleWriteEnforcement)
	return code
}

const (
	TamperProtectReason  = "tamper protect: governance file access blocked"
	DashboardTokenReason = rulesyncdeny.DashboardDenyMessage
	RuleProtectReason    = "rule protect: governance rule modification blocked"
	RuleSyncFloorReason  = rulesyncdeny.DenyMessage
	ModeLowerReason      = rulesyncdeny.ModeLowerDenyMessage
)

func TamperReason(tool, cmd string) string {
	return TamperReasonCwd(tool, cmd, "")
}

func TamperReasonCwd(tool, cmd, cwd string) string {
	if secretStoreRuns(tool, cmd, cwd) {
		return SecretStoreReason
	}
	if isShellTool(tool) && textFloorBlocks(rulesyncdeny.DashboardTokenBlocks, cmd, cwd) {
		return DashboardTokenReason
	}
	return TamperProtectReason
}

func textFloorBlocks(f func(string) bool, cmd, cwd string) bool {
	return textFloorBlocksWith(f, cmd, cwd, true)
}

func ruleSyncFloorBlocks(cmd, cwd string) bool {
	return textFloorBlocksWith(rulesyncdeny.Blocks, cmd, cwd, false)
}

func textFloorBlocksWith(f func(string) bool, cmd, cwd string, patterns bool) bool {
	if !f(cmd) {
		return false
	}
	out, _ := stripDataHeredocsCwd(cmd, cwd)
	if out != cmd && !f(out) {
		return false
	}
	if !patterns {
		return true
	}
	if r := redactSearchPatterns(out); r != out && !f(r) && searchLineInert(out) {
		return false
	}
	return true
}

func searchLineInert(text string) bool {
	if restSplitUnsure(text) {
		return false
	}
	parsed := shellSplit(text, true)
	for _, w := range parsed {
		if w.rop != "" && !w.brk && dequoteShellWord(w.text) != "/dev/null" {
			return false
		}
	}
	for _, c := range splitCommands(parsed) {
		switch c.words[0].text {
		case "tee", "mkdir", "cat":
			return false
		}
	}
	vars, _ := lineSafeVarsW(parsed)
	return readOnlyLine(parsed, vars)
}

func hardBlockRank(code HardBlockCode, floorOnly bool) int {
	switch {
	case code == HardBlockRuleProtect && floorOnly:
		return 1
	case code == HardBlockTamperProtect:
		return 2
	case code == HardBlockRuleProtect:
		return 3
	}
	return 0
}

func CheckHardBlocksDetail(tool, cmd, path string, ruleWriteEnforcement bool) (HardBlockCode, bool) {
	return CheckHardBlocksDetailCwd(tool, cmd, path, "", ruleWriteEnforcement)
}

func CheckHardBlocksCwd(tool, cmd, path, cwd string, ruleWriteEnforcement bool) HardBlockCode {
	code, _ := CheckHardBlocksDetailCwd(tool, cmd, path, cwd, ruleWriteEnforcement)
	return code
}

func CheckHardBlocksDetailCwd(tool, cmd, path, cwd string, ruleWriteEnforcement bool) (HardBlockCode, bool) {
	return checkHardBlocksDetailCwdBudget(tool, cmd, path, cwd, ruleWriteEnforcement, &scanBudget{})
}

func checkHardBlocksDetailCwdBudget(tool, cmd, path, cwd string, ruleWriteEnforcement bool, b *scanBudget) (HardBlockCode, bool) {
	code, floorOnly, _ := psNestedLine(tool, cmd, path, cwd, ruleWriteEnforcement, b, &psNest{}, 0)
	return code, floorOnly
}

func checkHardBlocksDetailFloor(tool, cmd, path, cwd string, ruleWriteEnforcement bool, b *scanBudget) (HardBlockCode, bool) {
	code, floorOnly := checkHardBlocksDetailReadings(tool, cmd, path, cwd, ruleWriteEnforcement, b)
	if hardBlockRank(code, floorOnly) < 2 && secretStoreRuns(tool, cmd, cwd) {
		return HardBlockTamperProtect, false
	}
	return code, floorOnly
}

func checkHardBlocksDetailReadings(tool, cmd, path, cwd string, ruleWriteEnforcement bool, b *scanBudget) (HardBlockCode, bool) {
	if u := psUnescape(tool, cmd); u != cmd {
		if code, floorOnly := checkHardBlocksDetailText(tool, u, path, cwd, ruleWriteEnforcement, b); code != HardBlockAllow {
			return code, floorOnly
		}
	}
	code, floorOnly := checkHardBlocksDetailText(tool, cmd, path, cwd, ruleWriteEnforcement, b)
	if code != HardBlockAllow {
		return code, floorOnly
	}
	return checkHardBlocksPsAlt(tool, cmd, path, cwd, ruleWriteEnforcement, b)
}

func checkHardBlocksDetailText(tool, cmd, path, cwd string, ruleWriteEnforcement bool, b *scanBudget) (HardBlockCode, bool) {
	code, floorOnly := checkHardBlocksDetailTextOnce(tool, cmd, path, cwd, ruleWriteEnforcement, b)
	if code != HardBlockAllow || strings.IndexByte(cmd, '#') < 0 || !posixShellTool(tool) {
		return code, floorOnly
	}
	text := cmd
	if alt, ok := backtickCommentText(cmd); ok {
		if c2, f2 := checkHardBlocksDetailTextOnce(tool, alt, path, cwd, ruleWriteEnforcement, b); c2 != HardBlockAllow {
			return c2, f2
		}
		text = alt
	}
	if alt, ok := commentFreeText(text); ok {
		if c2, f2 := checkHardBlocksDetailTextOnce(tool, alt, path, cwd, ruleWriteEnforcement, b); c2 != HardBlockAllow {
			return c2, f2
		}
	}
	return code, floorOnly
}

func backtickCommentText(cmd string) (string, bool) {
	if strings.IndexByte(cmd, '`') < 0 {
		return "", false
	}
	if alt, ok := backticksToSubstBlank(cmd); ok {
		return alt, true
	}
	return "", false
}

func checkHardBlocksDetailTextOnce(tool, cmd, path, cwd string, ruleWriteEnforcement bool, b *scanBudget) (HardBlockCode, bool) {
	code, floorOnly := checkHardBlocksCore(tool, cmd, path, cwd, ruleWriteEnforcement, false, b)
	if code != HardBlockAllow || !posixShellTool(tool) {
		return code, floorOnly
	}
	if dec, ok := pipedEscapeText(cmd); ok {
		if c2, f2 := checkHardBlocksCore(tool, dec, path, cwd, ruleWriteEnforcement, false, b); c2 != HardBlockAllow {
			return c2, f2
		}
	}
	if strings.IndexByte(cmd, '$') >= 0 {
		if c2, f2, blocked := checkHardBlocksDollarReads(tool, cmd, path, cwd, ruleWriteEnforcement, b); blocked {
			return c2, f2
		}
	}
	if c2, f2, blocked := checkHardBlocksWideEscapes(tool, cmd, path, cwd, ruleWriteEnforcement, b); blocked {
		return c2, f2
	}
	return code, floorOnly
}

func checkHardBlocksDollarReads(tool, cmd, path, cwd string, ruleWriteEnforcement bool, b *scanBudget) (HardBlockCode, bool, bool) {
	if dec, ok := decodeAnsiCWords(cmd); ok {
		if c2, f2 := checkHardBlocksCore(tool, dec, path, cwd, ruleWriteEnforcement, false, b); c2 != HardBlockAllow {
			return c2, f2, true
		}
		cmd = dec
	}
	if sub, ok := substTaintedTails(cmd); ok {
		if c2, f2 := checkHardBlocksCore(tool, sub, path, cwd, ruleWriteEnforcement, true, b); c2 != HardBlockAllow {
			return c2, f2, true
		}
	}
	for _, sub := range substTaintedCdDirs(cmd) {
		if c2, f2 := checkHardBlocksCore(tool, sub, path, cwd, ruleWriteEnforcement, true, b); c2 != HardBlockAllow {
			return c2, f2, true
		}
	}
	return HardBlockAllow, false, false
}

func checkHardBlocksCore(tool, cmd, path, cwd string, ruleWriteEnforcement, tainted bool, b *scanBudget) (HardBlockCode, bool) {
	f := checkHardBlocksCoreMakeForms(path, cmd)
	if checkHardBlocksCoreStepNames(f) || checkHardBlocksCoreStepWrite(tool, cmd, path, f, tainted) ||
		checkHardBlocksCoreStepJoined(tool, cmd, path, cwd, tainted) ||
		checkHardBlocksCoreStepKnownVars(tool, cmd, f, tainted) {
		return HardBlockTamperProtect, false
	}

	if isShellTool(tool) && checkHardBlocksCoreStepShell(tool, cmd, cwd, f, ruleWriteEnforcement, tainted, b) {
		return HardBlockTamperProtect, false
	}
	if checkHardBlocksCoreStepPath(tool, path, f) || checkHardBlocksCoreStepEnv(cmd) {
		return HardBlockTamperProtect, false
	}

	if ruleWriteEnforcement {
		return checkHardBlocksCoreStepRules(tool, cmd, cwd, f, tainted)
	}
	return HardBlockAllow, false
}

type checkHardBlocksCoreForms struct {
	foldedPath, canonPath, cleanPath string
	foldedCmd, canonCmd, cleanCmd    string
	plainCmd                         string
	kv                               *knownVarMemo
}

func plainCommandText(cmd string) string {
	if !strings.ContainsAny(cmd, "\"'\\") && !strings.Contains(cmd, "${") {
		return ""
	}
	cmd = plainParamWords(plainDollarQuotes(cmd))
	cmd = strings.ReplaceAll(cmd, "\\\n", "")
	return foldPath(strings.Map(func(r rune) rune {
		if r == '"' || r == '\'' || r == '\\' {
			return -1
		}
		return r
	}, cmd))
}

func plainDollarQuotes(cmd string) string {
	if !strings.Contains(cmd, "$'") && !strings.Contains(cmd, "$\"") {
		return cmd
	}
	var b strings.Builder
	var q byte
	for i := 0; i < len(cmd); i++ {
		if q != 0 {
			i, q = dollarQuoteInside(&b, cmd, i, q)
			continue
		}
		i, q = dollarQuoteOutside(&b, cmd, i)
	}
	return b.String()
}

func dollarQuoteInside(b *strings.Builder, cmd string, i int, q byte) (int, byte) {
	c := cmd[i]
	b.WriteByte(c)
	if c == '\\' && q == '"' && i+1 < len(cmd) {
		b.WriteByte(cmd[i+1])
		return i + 1, q
	}
	if c == q {
		return i, 0
	}
	return i, q
}

func dollarQuoteOutside(b *strings.Builder, cmd string, i int) (int, byte) {
	c := cmd[i]
	next := byte(0)
	if i+1 < len(cmd) {
		next = cmd[i+1]
	}
	switch {
	case c == '\\' && next != 0:
		b.WriteString(cmd[i : i+2])
		return i + 1, 0
	case c == '$' && next == '"':
		return i, 0
	case c == '$' && next == '\'':
		text, end := ansiCSpan(cmd, i+2)
		b.WriteString(text)
		return end, 0
	case c == '"' || c == '\'':
		b.WriteByte(c)
		return i, c
	}
	b.WriteByte(c)
	return i, 0
}

func ansiCSpan(cmd string, from int) (string, int) {
	var b strings.Builder
	i := from
	for ; i < len(cmd) && cmd[i] != '\''; i++ {
		if cmd[i] != '\\' || i+1 >= len(cmd) {
			b.WriteByte(cmd[i])
			continue
		}
		i = ansiCEscape(&b, cmd, i+1)
	}
	return b.String(), i
}

const (
	ansiCLetters = "abeEfnrtv\\'\"?"
	ansiCValues  = "\a\b\x1b\x1b\f\n\r\t\v\\'\"?"
)

func ansiCEscape(b *strings.Builder, s string, i int) int {
	c := s[i]
	if k := strings.IndexByte(ansiCLetters, c); k >= 0 {
		b.WriteByte(ansiCValues[k])
		return i
	}
	switch {
	case c == 'x':
		return ansiCNumber(b, s, i, i+1, 16, 2, false)
	case c == 'u':
		return ansiCNumber(b, s, i, i+1, 16, 4, true)
	case c == 'U':
		return ansiCNumber(b, s, i, i+1, 16, 8, true)
	case c >= '0' && c <= '7':
		return ansiCNumber(b, s, i, i, 8, 3, false)
	case c == 'c' && i+1 < len(s):
		b.WriteByte(s[i+1] & 0x1f)
		return i + 1
	}
	b.WriteByte('\\')
	b.WriteByte(c)
	return i
}

func ansiCNumber(b *strings.Builder, s string, at, from, base, max int, asRune bool) int {
	v, j := 0, from
	for ; j < len(s) && j-from < max; j++ {
		d := strings.IndexByte("0123456789abcdef", s[j]|0x20)
		if d < 0 || d >= base {
			break
		}
		v = v*base + d
	}
	switch {
	case j == from:
		b.WriteByte('\\')
		b.WriteByte(s[at])
		return at
	case asRune:
		b.WriteRune(rune(v))
	default:
		b.WriteByte(byte(v))
	}
	return j - 1
}

func plainParamWords(cmd string) string {
	if !strings.Contains(cmd, "${") {
		return cmd
	}
	var b strings.Builder
	open := 0
	for i := 0; i < len(cmd); i++ {
		if cmd[i] == '$' && i+1 < len(cmd) && cmd[i+1] == '{' {
			if n := paramOpenLen(cmd, i+2); n > 0 {
				open++
				i += 1 + n
				continue
			}
		}
		if cmd[i] == '}' && open > 0 {
			open--
			continue
		}
		b.WriteByte(cmd[i])
	}
	return b.String()
}

func paramOpenLen(cmd string, from int) int {
	i := from
	for i < len(cmd) && isIdentChar(cmd[i]) {
		i++
	}
	if i == from || i >= len(cmd) {
		return 0
	}
	n := paramOperatorLen(cmd[i:])
	if n == 0 {
		return 0
	}
	return i - from + n
}

func paramOperatorLen(s string) int {
	switch {
	case strings.HasPrefix(s, ":-"), strings.HasPrefix(s, ":="), strings.HasPrefix(s, ":+"):
		return 2
	case s[0] == '-', s[0] == '=', s[0] == '+':
		return 1
	}
	return 0
}

func checkHardBlocksCoreMakeForms(path, cmd string) checkHardBlocksCoreForms {
	foldedPath := foldPath(path)
	foldedCmd := foldPath(cmd)
	canonPathStr := canonPath(foldedPath, false)
	canonCmd := canonPath(foldedCmd, true)
	return checkHardBlocksCoreForms{
		foldedPath: foldedPath, canonPath: canonPathStr, cleanPath: cleanDotDot(canonPathStr, false),
		foldedCmd: foldedCmd, canonCmd: canonCmd, cleanCmd: cleanDotDot(canonCmd, true),
		plainCmd: plainCommandText(cmd),
		kv:       &knownVarMemo{},
	}
}

func (f checkHardBlocksCoreForms) has(target string) bool {
	return contains3(f.foldedPath, f.canonPath, f.cleanPath, target) || contains3(f.foldedCmd, f.canonCmd, f.cleanCmd, target)
}

func checkHardBlocksCoreAny3(a, b, c string, fn func(string) bool) bool {
	return fn(a) || (b != a && fn(b)) || (c != b && fn(c))
}

func checkHardBlocksCoreStepNames(f checkHardBlocksCoreForms) bool {
	return checkHardBlocksCoreStepAnchors(f) || checkHardBlocksCoreStepTilde(f) || checkHardBlocksCoreStepSigmashake(f)
}

func checkHardBlocksCoreStepWrite(tool, cmd, path string, f checkHardBlocksCoreForms, tainted bool) bool {
	if (!tainted || f.namesStateFile()) && stateWriteBlocks(tool, cmd, path) {
		return true
	}
	if sortTempLineBlocks(tool, cmd, f.foldedCmd, tainted) {
		return true
	}
	if !tainted || f.namesStateFile() {
		if blocked, _ := linkBlocksCall(tool, cmd); blocked {
			return true
		}
	}
	if !tainted && hookConfigXargsBlocks(tool, cmd) {
		return true
	}
	return configWriteBlocks(tool, cmd, path)
}

func checkHardBlocksCoreStepAnchors(f checkHardBlocksCoreForms) bool {
	var anchorBuf [2]string
	for _, anchor := range appendDataHomeAnchors(anchorBuf[:0]) {
		if checkHardBlocksCoreAnchorHit(f, anchor) {
			return true
		}
	}
	return false
}

func checkHardBlocksCoreAnchorHit(f checkHardBlocksCoreForms, anchor string) bool {
	sgHome := foldPath(anchor)
	alt := ""
	if len(sgHome) > 2 && sgHome[1] == ':' && sgHome[2] == '/' {
		alt = sgHome[2:]
	}
	if f.hasAnyAfter(sgHome, protectedSuffixes) {
		return true
	}
	return alt != "" && f.hasAnyAfter(alt, protectedSuffixes)
}

func (f checkHardBlocksCoreForms) hasAnyAfter(prefix string, suffixes []string) bool {
	return containsAnyAfter3(f.foldedPath, f.canonPath, f.cleanPath, prefix, suffixes) ||
		containsAnyAfter3(f.foldedCmd, f.canonCmd, f.cleanCmd, prefix, suffixes)
}

func containsAnyAfter3(a, b, c, prefix string, suffixes []string) bool {
	return containsAnyAfter(a, prefix, suffixes) || (b != a && containsAnyAfter(b, prefix, suffixes)) ||
		(c != b && c != a && containsAnyAfter(c, prefix, suffixes))
}

func containsAnyAfter(text, prefix string, suffixes []string) bool {
	if prefix == "" {
		for _, suffix := range suffixes {
			if strings.Contains(text, suffix) {
				return true
			}
		}
		return false
	}
	for from := 0; from < len(text); {
		i := strings.Index(text[from:], prefix)
		if i < 0 {
			return false
		}
		tail := text[from+i+len(prefix):]
		for _, suffix := range suffixes {
			if strings.HasPrefix(tail, suffix) {
				return true
			}
		}
		from += i + 1
	}
	return false
}

func checkHardBlocksCoreStepTilde(f checkHardBlocksCoreForms) bool {
	if strings.IndexByte(f.foldedPath, '~') < 0 && strings.IndexByte(f.foldedCmd, '~') < 0 {
		return false
	}
	tildePath := cleanDotDot(f.foldedPath, false)
	tildeCmd := cleanDotDot(f.foldedCmd, true)
	for _, target := range tildeTargets() {
		if f.has(target) || strings.Contains(tildePath, target) || strings.Contains(tildeCmd, target) {
			return true
		}
	}
	return false
}

func checkHardBlocksCoreStepSigmashake(f checkHardBlocksCoreForms) bool {
	return namesProtectedUnderSigmashake(f.foldedPath) || namesProtectedUnderSigmashake(f.canonPath) || namesProtectedUnderSigmashake(f.cleanPath) ||
		namesProtectedUnderSigmashake(f.foldedCmd) || namesProtectedUnderSigmashake(f.canonCmd) || namesProtectedUnderSigmashake(f.cleanCmd) ||
		plainCommandNamesProtected(f.plainCmd) ||
		substTailNamesProtected(f.foldedCmd) || substTailNamesProtected(f.plainCmd)
}

func substTailNamesProtected(s string) bool {
	if !strings.Contains(s, ")/") && !strings.Contains(s, "`/") {
		return false
	}
	at := dataHomeNameIndex(s)
	if at < 0 {
		return false
	}
	for i := at; i+1 < len(s); i++ {
		if (s[i] == ')' || s[i] == '`') && s[i+1] == '/' &&
			(hasAnyPrefix(s[i+2:], protectedSuffixes) || hasAnyPrefix(s[i+2:], tokenSecretNames)) {
			return true
		}
	}
	return false
}

func dataHomeNameIndex(s string) int {
	best := -1
	names := []string{".sigmashake"}
	for _, a := range dataHomeAnchors() {
		base := strings.TrimRight(foldPath(a), "/")
		if base = base[strings.LastIndexByte(base, '/')+1:]; base != "" {
			names = append(names, base)
		}
	}
	for _, name := range names {
		if i := segmentIndex(s, name); i >= 0 && (best < 0 || i < best) {
			best = i
		}
	}
	return best
}

func segmentIndex(s, name string) int {
	for from := 0; from < len(s); {
		i := strings.Index(s[from:], name)
		if i < 0 {
			return -1
		}
		pos := from + i
		end := pos + len(name)
		if (pos == 0 || !isSegmentByte(s[pos-1])) && (end == len(s) || !isSegmentByte(s[end])) {
			return pos
		}
		from = pos + 1
	}
	return -1
}

func isSegmentByte(c byte) bool {
	return isIdentChar(c) || c == '.' || c == '-'
}

func plainCommandNamesProtected(plain string) bool {
	if plain == "" {
		return false
	}
	canon := canonPath(plain, true)
	clean := cleanDotDot(canon, true)
	if namesProtectedUnderSigmashake(plain) || namesProtectedUnderSigmashake(canon) || namesProtectedUnderSigmashake(clean) {
		return true
	}
	pf := checkHardBlocksCoreForms{foldedCmd: plain, canonCmd: canon, cleanCmd: clean}
	return checkHardBlocksCoreStepAnchors(pf) || checkHardBlocksCoreStepTilde(pf)
}

func checkHardBlocksCoreStepShell(tool, cmd, cwd string, f checkHardBlocksCoreForms, ruleWriteEnforcement, tainted bool, b *scanBudget) bool {
	if checkHardBlocksCoreShellReads(tool, cmd, cwd, f.foldedCmd, b) {
		return true
	}
	if checkHardBlocksCoreShellCwd(tool, cmd, cwd, f, ruleWriteEnforcement) {
		return true
	}
	if !tainted && cdCoarseBlocks(tool, cmd, cwd) {
		return true
	}
	return checkHardBlocksCoreShellGlob(tool, cmd, f, tainted)
}

func checkHardBlocksCoreShellReads(tool, cmd, cwd, foldedCmd string, b *scanBudget) bool {
	return textFloorBlocks(rulesyncdeny.DashboardTokenBlocks, cmd, cwd) ||
		shellReadsTokenEnv(foldPath(redactSearchPatterns(cmd))) || shellCwdReadsProcEnvironFrom(cmd, cwd) || shellGlobReadsProcEnviron(cmd) ||
		(namesBrowserTokenStore(foldedCmd) && !browserMetaOnly(cmd)) || shellSearchesDataHomeForCwdBudget(cmd, posixShellTool(tool), cwd, b) ||
		sedReadsExecDataHome(cmd)
}

func checkHardBlocksCoreShellCwd(tool, cmd, cwd string, f checkHardBlocksCoreForms, ruleWriteEnforcement bool) bool {
	seedRel, seeded := payloadCwdDataHomeRel(cwd)
	seedAbs := payloadCwdAbs(cwd)
	if cwdIsProtectedPath(cwd, ruleWriteEnforcement) || stateWriteBlocksCwd(tool, cmd, cwd) {
		return true
	}
	return shellCdsIntoDataHomeThenNamesSecretFrom(f.foldedCmd, seedRel, seeded, seedAbs) ||
		(f.canonCmd != f.foldedCmd && shellCdsIntoDataHomeThenNamesSecretFrom(f.canonCmd, seedRel, seeded, seedAbs)) ||
		(f.cleanCmd != f.canonCmd && shellCdsIntoDataHomeThenNamesSecretFrom(f.cleanCmd, seedRel, seeded, seedAbs))
}

func checkHardBlocksCoreGlobForms(tool, cmd string, f checkHardBlocksCoreForms) (string, string, string) {
	if !isGlobWord(f.foldedCmd) || !posixShellTool(tool) {
		return f.foldedCmd, f.canonCmd, f.cleanCmd
	}
	rc := resolveLineVarWords(cmd)
	if rc == cmd {
		return f.foldedCmd, f.canonCmd, f.cleanCmd
	}
	globCmd := foldPath(rc)
	globCanon := canonPath(globCmd, true)
	return globCmd, globCanon, cleanDotDot(globCanon, true)
}

func checkHardBlocksCoreTaintedSecretGlob(x string) bool {
	return globNamesSecret(nonListingStatements(x))
}

func checkHardBlocksCoreShellGlob(tool, cmd string, f checkHardBlocksCoreForms, tainted bool) bool {
	globCmd, globCanon, globClean := checkHardBlocksCoreGlobForms(tool, cmd, f)
	if tainted {
		return checkHardBlocksCoreAny3(globCmd, globCanon, globClean, checkHardBlocksCoreTaintedSecretGlob)
	}
	if isMetadataGlobLine(f.foldedCmd) {
		return false
	}
	if checkHardBlocksCoreAny3(globCmd, globCanon, globClean, globNamesSecretOrProtected) {
		return true
	}
	plain := f.plainCmd
	if globCmd != f.foldedCmd {
		plain = plainCommandText(globCmd)
	}
	if plain == "" {
		return false
	}
	canon := canonPath(plain, true)
	return checkHardBlocksCoreAny3(plain, canon, cleanDotDot(canon, true), globNamesSecretOrProtected)
}

func globNamesSecretOrProtected(s string) bool {
	ext := hasExtglobGroup(s)
	if ext {
		s = extglobToStar(s)
	}
	if !isGlobWord(s) {
		return false
	}
	return globNamesSecret(s) || globNamesProtectedFile(s, ext)
}

func hasExtglobGroup(s string) bool {
	for i := 0; i+1 < len(s); i++ {
		if s[i+1] == '(' && strings.IndexByte("@?+*!", s[i]) >= 0 {
			return true
		}
	}
	return false
}

func extglobToStar(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if i+1 < len(s) && s[i+1] == '(' && strings.IndexByte("@?+*!", s[i]) >= 0 {
			depth := 1
			j := i + 2
			for ; j < len(s) && depth > 0; j++ {
				if s[j] == '(' {
					depth++
				} else if s[j] == ')' {
					depth--
				}
			}
			b.WriteByte('*')
			i = j - 1
			continue
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

func globNamesProtectedFile(s string, ext bool) bool {
	pred := func(tok string) bool { return tokenNamesProtectedFile(tok, ext) }
	return globTokensAny(s, false, pred) || (strings.IndexByte(s, '{') >= 0 && globTokensAny(s, true, pred))
}

func tokenNamesProtectedFile(tok string, ext bool) bool {
	alts := []string{tok}
	if strings.IndexByte(tok, '{') >= 0 {
		alts, _ = expandBracesT(tok, 0)
	}
	for _, alt := range alts {
		slash := strings.LastIndexByte(alt, '/')
		if !isGlobWord(alt) || slash <= 0 || slash+1 >= len(alt) {
			continue
		}
		last := alt[slash+1:]
		if lastSegmentSpellsName(last, ext) && dirIsDataHome(alt[:slash]) && matchesProtectedFileName(last) {
			return true
		}
	}
	return false
}

func lastSegmentSpellsName(last string, ext bool) bool {
	return !isGlobWord(last) || ext || strings.IndexByte(last, '[') >= 0
}

func matchesProtectedFileName(word string) bool {
	for _, name := range protectedSuffixes {
		if strings.IndexByte(name, '/') >= 0 {
			continue
		}
		if ok, err := bashMatch(word, name); err == nil && ok {
			return true
		}
	}
	return false
}

func checkHardBlocksCoreStepPath(tool, path string, f checkHardBlocksCoreForms) bool {
	return globNamesSecret(f.foldedPath) || (f.canonPath != f.foldedPath && globNamesSecret(f.canonPath)) ||
		namesBrowserTokenStore(f.foldedPath) || searchCoversDataHome(tool, path)
}

func checkHardBlocksCoreStepEnv(cmd string) bool {
	return tamperEnvHit(cmd)
}

func checkHardBlocksCoreStepRules(tool, cmd, cwd string, f checkHardBlocksCoreForms, tainted bool) (HardBlockCode, bool) {
	if isWriteTool(tool) && checkHardBlocksCoreAny3(f.foldedPath, f.canonPath, f.cleanPath, isRulesFilePath) {
		return HardBlockRuleProtect, false
	}
	if isShellTool(tool) {
		if posixShellTool(tool) && posixEscapedRulesChain(cmd) {
			return HardBlockRuleProtect, false
		}
		return checkHardBlocksCoreRulesShell(cmd, cwd, f, tainted)
	}
	return HardBlockAllow, false
}

func checkHardBlocksCoreTaintedRulesGlob(x string) bool {
	return shellWritesRulesGlob(nonListingStatements(x))
}

func checkHardBlocksCoreRulesShell(cmd, cwd string, f checkHardBlocksCoreForms, tainted bool) (HardBlockCode, bool) {
	if strings.Contains(cmd, "ssg_write_rule") {
		return HardBlockRuleProtect, false
	}
	if checkHardBlocksCoreAny3(f.foldedCmd, f.canonCmd, f.cleanCmd, shellWritesRules) {
		return HardBlockRuleProtect, false
	}
	if rulesCaseSplitBlocks(cmd, f) {
		return HardBlockRuleProtect, false
	}
	rulesGlob := shellWritesRulesGlob
	if tainted {
		rulesGlob = checkHardBlocksCoreTaintedRulesGlob
	}
	if checkHardBlocksCoreAny3(f.foldedCmd, f.canonCmd, f.cleanCmd, rulesGlob) {
		return HardBlockRuleProtect, false
	}
	if !tainted && checkHardBlocksCoreKnownVarRulesF(cmd, f) {
		return HardBlockRuleProtect, false
	}
	if shellWritesRulesFromCwd(cwd, f.foldedCmd, f.canonCmd, f.cleanCmd) {
		return HardBlockRuleProtect, false
	}
	if ruleSyncFloorBlocks(cmd, cwd) {
		return HardBlockRuleProtect, true
	}
	return HardBlockAllow, false
}

func namesStateFile(foldedCmd string) bool {
	for _, n := range stateWriteNames {
		if strings.Contains(foldedCmd, n) {
			return true
		}
	}
	for _, n := range streamLiveWriteNames {
		if strings.Contains(foldedCmd, n) {
			return true
		}
	}
	return false
}

func (f checkHardBlocksCoreForms) namesStateFile() bool {
	return namesStateFile(f.foldedCmd) || (f.plainCmd != "" && namesStateFile(f.plainCmd)) ||
		namesSwitchFile(f.foldedCmd) || (f.plainCmd != "" && namesSwitchFile(f.plainCmd))
}

func namesSwitchFile(folded string) bool {
	for _, n := range switchWriteNames {
		if strings.Contains(folded, n[strings.LastIndexByte(n, '/')+1:]) {
			return true
		}
	}
	return false
}

func nonListingStatements(s string) string {
	var keep []string
	for _, p := range strings.FieldsFunc(s, isStatementBreak) {
		t := strings.TrimSpace(p)
		if t == "" || pureAssignStatement(t) || isMetadataGlobStatement(t) || isBareMetadataCmd(t) || isPlainCdStatement(t) {
			continue
		}
		keep = append(keep, p)
	}
	return strings.Join(keep, ";")
}

func pureAssignStatement(t string) bool {
	i := strings.IndexByte(t, '=')
	if i < 1 || !plainVarName(t[:i]) {
		return false
	}
	v := t[i+1:]
	if !strings.ContainsAny(v, " \t\r\n") {
		return true
	}
	if !strings.HasPrefix(v, "$(") {
		return false
	}
	depth := 0
	for k := 1; k < len(v); k++ {
		switch v[k] {
		case '(':
			depth++
		case ')':
			depth--
			if depth == 0 {
				return k == len(v)-1
			}
		}
	}
	return false
}

func contains3(a, b, c, target string) bool {
	return strings.Contains(a, target) || (b != a && strings.Contains(b, target)) ||
		(c != b && c != a && strings.Contains(c, target))
}

func isRulesFilePath(folded string) bool {
	return strings.Contains(folded, rulesDirSuffix) && strings.HasSuffix(folded, rulesExtension)
}

func shellWritesRules(foldedCmd string) bool {
	return rulesCdChainWrites(foldedCmd) || shellWritesRulesNoCd(foldedCmd) || dotNetRulesWrite(foldedCmd)
}

func shellWritesRulesNoCd(foldedCmd string) bool {
	hasDir := strings.Contains(foldedCmd, rulesDirSuffix)
	if !hasDir && !namesRulesDirBare(foldedCmd) {
		return false
	}
	if shellWritesRulesVerb(foldedCmd) || rulesWriterTriggers(foldedCmd, hasDir) {
		return true
	}
	if !hasDir {
		return false
	}
	if containsSedInPlace(foldedCmd) || containsRedirectToRules(foldedCmd) || sedWritesRules(foldedCmd) {
		return true
	}
	return shellWritesRulesToken(foldedCmd)
}

func shellWritesRulesVerb(foldedCmd string) bool {
	for _, pat := range destructivePrefixes {
		if containsAtWordStart(foldedCmd, pat) {
			return true
		}
	}
	for _, pat := range windowsWriterPrefixes {
		if containsAtCommandStart(foldedCmd, pat) {
			return true
		}
	}
	return false
}

func shellWritesRulesToken(foldedCmd string) bool {
	return strings.Contains(foldedCmd, "python") || strings.Contains(foldedCmd, "path.write_text") ||
		strings.Contains(foldedCmd, "writefile") || strings.Contains(foldedCmd, "copyfrombox") ||
		strings.Contains(foldedCmd, "copytobox")
}

func shellWritesRulesGlob(foldedCmd string) bool {
	if !isGlobWord(foldedCmd) {
		return false
	}
	anchors := foldedDataHomeAnchors()
	return shellWritesRulesGlobMode(foldedCmd, anchors, false) ||
		strings.IndexByte(foldedCmd, '{') >= 0 && shellWritesRulesGlobMode(foldedCmd, anchors, true)
}

func shellWritesRulesGlobMode(s string, anchors []string, wide bool) bool {
	var b strings.Builder
	last, found := 0, false
	start := -1
	bt := braceTracker{wide: wide}
	for i := 0; i <= len(s); i++ {
		if i < len(s) && bt.step(s, i) {
			if start < 0 {
				start = i
			}
			continue
		}
		if start < 0 {
			continue
		}
		if rep, ok := rulesDirGlobWord(s[start:i], anchors); ok {
			b.WriteString(s[last:start])
			b.WriteString(rep)
			last, found = i, true
		}
		start = -1
	}
	if !found {
		return false
	}
	b.WriteString(s[last:])
	return shellWritesRules(b.String())
}

func rulesDirGlobWord(tok string, anchors []string) (string, bool) {
	if !isGlobWord(tok) {
		return "", false
	}
	if rep, ok := rulesDirGlobAlt(tok, anchors, false); ok {
		return rep, true
	}
	if strings.IndexByte(tok, '{') >= 0 {
		alts, _ := expandBracesT(tok, 0)
		for _, alt := range alts {
			if alt == tok {
				continue
			}
			if rep, ok := rulesDirGlobAlt(alt, anchors, true); ok {
				return rep, true
			}
		}
	}
	return "", false
}

func rulesDirGlobAlt(w string, anchors []string, built bool) (string, bool) {
	prefixGlob := built
	start := 0
	for start <= len(w) {
		end := strings.IndexByte(w[start:], '/')
		if end < 0 {
			end = len(w)
		} else {
			end += start
		}
		seg := w[start:end]
		if start > 0 && (isGlobWord(seg) || prefixGlob) && dirIsDataHomeW(w[:start-1], w[:start], anchors) && rulesSegMatches(seg) {
			return rulesDirName + w[end:], true
		}
		if isGlobWord(seg) {
			prefixGlob = true
		}
		if end >= len(w) {
			break
		}
		start = end + 1
	}
	return "", false
}

func rulesSegMatches(seg string) bool {
	const name = "rules"
	alts := []string{seg}
	if strings.IndexByte(seg, '{') >= 0 {
		var truncated bool
		alts, truncated = expandBracesT(seg, 0)
		if truncated && braceTruncatedMayMatch(seg, []string{name}) {
			return true
		}
	}
	for _, alt := range alts {
		if ok, err := bashMatch(alt, name); err == nil && ok {
			return true
		}
	}
	return false
}

func payloadCwdInRulesDir(cwd string) bool {
	f := payloadCwdAbs(cwd)
	if f == "" {
		return false
	}
	f = strings.TrimRight(f, "/") + "/"
	if strings.Contains(f, rulesDirSuffix) {
		return true
	}
	for _, a := range foldedDataHomeAnchors() {
		if absFolded(a) && strings.HasPrefix(f, a+"rules/") {
			return true
		}
	}
	return false
}

func shellWritesRulesFromCwd(cwd, foldedCmd, canonCmd, cleanCmd string) bool {
	if cwd == "" || !payloadCwdInRulesDir(cwd) {
		return false
	}
	const prefix = rulesDirSuffix + " && "
	return shellWritesRules(prefix+foldedCmd) || (canonCmd != foldedCmd && shellWritesRules(prefix+canonCmd)) ||
		(cleanCmd != canonCmd && shellWritesRules(prefix+cleanCmd)) ||
		rulesLinkInCwd(foldedCmd, canonCmd)
}

func isShellTool(tool string) bool {
	var buf [toolNameBufLen]byte
	if lower, ok := lowerASCIIName(&buf, tool); ok {
		return shellToolLower(lower)
	}
	return shellToolLower([]byte(strings.ToLower(tool)))
}

const toolNameBufLen = 32

func lowerASCIIName(buf *[toolNameBufLen]byte, s string) ([]byte, bool) {
	if len(s) > len(buf) {
		return nil, false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c >= 0x80 {
			return nil, false
		}
		if c >= 'A' && c <= 'Z' {
			c += 'a' - 'A'
		}
		buf[i] = c
	}
	return buf[:len(s)], true
}

func shellToolLower(lower []byte) bool {
	switch string(lower) {
	case "bash", "shell", "awaitshell",
		"powershell", "pwsh",
		"shell_command", "local_shell", "unified_exec", "exec_command",
		"run_shell_command", "run_terminal_command", "run_terminal_cmd",
		"run_command", "shell_exec":
		return true
	default:
		return false
	}
}

func IsShellTool(tool string) bool {
	return isShellTool(tool)
}

func containsEnvAssignment(cmd, envVar string) bool {
	varLen := len(envVar)
	cmdLen := len(cmd)
	for i := 0; i+varLen < cmdLen; i++ {
		after := cmd[i+varLen]
		if after != '=' && !(after == '+' && i+varLen+1 < cmdLen && cmd[i+varLen+1] == '=') {
			continue
		}
		if !strings.EqualFold(cmd[i:i+varLen], envVar) {
			continue
		}
		if i == 0 || !isIdentChar(cmd[i-1]) {
			return true
		}
	}
	return false
}

func containsRedirectToRules(cmd string) bool {
	i := strings.IndexByte(cmd, '>')
	if i < 0 {
		return false
	}
	return strings.Contains(cmd[i:], rulesExtension)
}

func isIdentChar(c byte) bool {
	return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') ||
		(c >= '0' && c <= '9') || c == '_'
}

var tokenSecretNames = []string{
	"dashboard.token", "keys", "desktop-open.stamp", "operators.json", "operators.json.lock",
	"dashboard.token.dpapi", "token-store.json", "hook.key", "plugin-auth.key",
}

type protectedSubPath struct{ dir, rest string }

var protectedSubPaths = []protectedSubPath{
	{"rules-inbox", ""},
	{"keys", ""},
	{"configguard", "state.json"},
	{"memoryguard", "state.json"},
}

var dirSecretNames = []string{"rules-inbox"}

var secretNameList = append(append([]string{}, tokenSecretNames...), dirSecretNames...)

func secretNames() []string { return secretNameList }

const maxBraceAlternatives = 64

func matchesSecretName(word string) bool {
	alts := []string{word}
	if strings.IndexByte(word, '{') >= 0 {
		var truncated bool
		alts, truncated = expandBracesT(word, 0)
		if truncated && braceTruncatedMayMatch(word, secretNames()) {
			return true
		}
	}
	for _, alt := range alts {
		for _, name := range secretNames() {
			if ok, err := bashMatch(alt, name); err == nil && ok {
				return true
			}
		}
	}
	return false
}

const maxBraceCandidates = 64

const braceScanFactor = 8

const braceScanSlack = 1 << 14

func braceGobble(w string, open int) int {
	level, commas := 0, 0
	for k := open + 1; k < len(w); k++ {
		switch w[k] {
		case '\\':
			k++
		case '{':
			level++
		case '}':
			if level > 0 {
				level--
			} else if commas > 0 {
				return k
			}
		case ',', '.':
			if level == 0 && braceListSep(w, k) {
				commas++
			}
		}
	}
	return -1
}

func braceListSep(w string, k int) bool {
	return w[k] == ',' || braceDotSeq(w, k)
}

func braceDotSeq(w string, k int) bool {
	return k+2 < len(w) && w[k+1] == '.' && w[k+2] != '}'
}

func firstBraceList(w string) (open, closeIdx int, truncated bool) {
	if !braceListPossible(w) {
		return -1, -1, false
	}
	sc := braceScan{w: w, budget: braceScanFactor*len(w) + braceScanSlack}
	for k := 0; k < len(w); k++ {
		switch w[k] {
		case '\\':
			k++
		case '{':
			if braceAfterDollar(w, k) {
				continue
			}
			if o, c, tr, done := sc.tryOpen(k); done {
				return o, c, tr
			}
		}
	}
	return -1, -1, false
}

type braceScan struct {
	w                    string
	tried, spent, budget int
}

func (sc *braceScan) tryOpen(k int) (open, closeIdx int, truncated, done bool) {
	if sc.tried++; sc.tried > maxBraceCandidates {
		return -1, -1, true, true
	}
	if j := braceGobble(sc.w, k); j >= 0 {
		return k, j, false, true
	}
	if sc.spent += len(sc.w) - k; sc.spent > sc.budget {
		return -1, -1, true, true
	}
	return 0, 0, false, false
}

func braceListPossible(w string) bool {
	return strings.IndexByte(w, ',') >= 0 || strings.Contains(w, "..")
}

func braceAfterDollar(w string, k int) bool {
	return k > 0 && w[k-1] == '$'
}

func expandBracesT(w string, depth int) (out []string, truncated bool) {
	i, j, tr0 := firstBraceList(w)
	if i < 0 {
		return []string{w}, tr0
	}
	if depth > 3 {
		return []string{w}, true
	}
	parts := expandBracesTSplit(w, i, j)
	if len(parts) == 1 && !braceBodyHasComma(w[i+1:j]) {
		items, ok, tr := braceSeqItems(parts[0])
		if !ok {
			return expandLiteralBraceList(w, i, j, depth)
		}
		parts, truncated = items, tr
	}
	return expandBracesTJoin(w, i, j, parts, depth, truncated)
}

func expandBracesTSplit(w string, i, j int) []string {
	var parts []string
	level, start := 0, i+1
	for k := i + 1; k < j; k++ {
		switch w[k] {
		case '\\':
			k++
		case '{':
			level++
		case ',':
			if level == 0 {
				parts = append(parts, w[start:k])
				start = k + 1
			}
		case '}':
			if level > 0 {
				level--
			}
		}
	}
	return append(parts, w[start:j])
}

func expandBracesTJoin(w string, i, j int, parts []string, depth int, truncated bool) ([]string, bool) {
	var out []string
	for _, p := range parts {
		sub, tr := expandBracesT(w[:i]+p+w[j+1:], depth+1)
		if tr {
			truncated = true
		}
		for _, e := range sub {
			out = append(out, e)
			if len(out) >= maxBraceAlternatives {
				return out, true
			}
		}
	}
	return out, truncated
}

func braceBodyHasComma(body string) bool {
	for k := 0; k < len(body); k++ {
		switch body[k] {
		case '\\':
			k++
		case ',':
			return true
		}
	}
	return false
}

func expandLiteralBraceList(w string, i, j, depth int) ([]string, bool) {
	tail, truncated := expandBracesT(w[j+1:], depth+1)
	out := make([]string, 0, len(tail))
	for _, tl := range tail {
		if len(out) >= maxBraceAlternatives {
			return out, true
		}
		out = append(out, w[:j+1]+tl)
	}
	return out, truncated
}

const maxBraceIntDigits = 15

const minBraceInt64 = -1 << 63

func parseBraceInt(s string) (n int64, ok, big bool) {
	d := strings.TrimLeft(s, "+-")
	if len(s)-len(d) > 1 || d == "" {
		return 0, false, false
	}
	for k := 0; k < len(d); k++ {
		if d[k] < '0' || d[k] > '9' {
			return 0, false, false
		}
	}
	if len(d) > maxBraceIntDigits {
		return 0, true, true
	}
	n, err := strconv.ParseInt(d, 10, 64)
	if err != nil {
		return 0, false, false
	}
	if s[0] == '-' {
		n = -n
	}
	return n, true, false
}

func braceHasLeadingZero(s string) bool {
	d := strings.TrimLeft(s, "+-")
	return len(d) > 1 && d[0] == '0'
}

func isBraceLetter(s string) bool {
	return len(s) == 1 && (s[0] >= 'a' && s[0] <= 'z' || s[0] >= 'A' && s[0] <= 'Z')
}

func braceSeqItems(body string) (items []string, ok, truncated bool) {
	f := strings.Split(body, "..")
	if len(f) != 2 && len(f) != 3 {
		return nil, false, false
	}
	step, sok := braceSeqItemsStep(f)
	if !sok {
		return nil, false, false
	}
	x, xok, xbig := parseBraceInt(f[0])
	y, yok, ybig := parseBraceInt(f[1])
	switch {
	case xok && yok:
		if xbig || ybig {
			return []string{f[0]}, true, true
		}
		return braceSeqItemsInts(f, x, y, step)
	case isBraceLetter(f[0]) && isBraceLetter(f[1]):
		return braceSeqItemsLetters(f, step), true, false
	}
	return nil, false, false
}

func braceSeqItemsStep(f []string) (step int64, ok bool) {
	step = 1
	if len(f) == 3 {
		st, sok, sbig := parseBraceInt(f[2])
		if !sok {
			return 0, false
		}
		step = st
		if sbig {
			n, err := strconv.ParseInt(f[2], 10, 64)
			if err != nil || n == minBraceInt64 {
				return 0, false
			}
			step = n
		}
	}
	if step < 0 {
		step = -step
	}
	if step == 0 {
		step = 1
	}
	return step, true
}

func braceSeqItemsWidth(a, b string) int {
	if braceHasLeadingZero(a) || braceHasLeadingZero(b) {
		return max(len(a), len(b))
	}
	return 0
}

func braceSeqItemsPast(dir, next, y int64) bool {
	return (dir > 0 && next > y) || (dir < 0 && next < y)
}

func braceSeqItemsInts(f []string, x, y, step int64) (items []string, ok, truncated bool) {
	width := braceSeqItemsWidth(f[0], f[1])
	dir, span := int64(1), y-x
	if x > y {
		dir, span = -1, x-y
	}
	if step > span {
		step = span + 1
	}
	for n := x; ; n += dir * step {
		if len(items) >= maxBraceAlternatives {
			return items, true, true
		}
		items = append(items, formatBraceInt(n, width))
		if braceSeqItemsPast(dir, n+dir*step, y) {
			return items, true, false
		}
	}
}

func braceSeqItemsLetters(f []string, step int64) []string {
	var items []string
	a, b := int(f[0][0]), int(f[1][0])
	dir, span := 1, b-a
	if a > b {
		dir, span = -1, a-b
	}
	inc := span + 1
	if step <= int64(span) {
		inc = int(step)
	}
	for c := a; (dir > 0 && c <= b) || (dir < 0 && c >= b); c += dir * inc {
		items = append(items, string(rune(c)))
	}
	return items
}

func formatBraceInt(n int64, width int) string {
	s := strconv.FormatInt(n, 10)
	if len(s) >= width {
		return s
	}
	sign := ""
	if n < 0 {
		sign, s = "-", s[1:]
	}
	return sign + strings.Repeat("0", width-len(sign)-len(s)) + s
}

func braceAlternativeNamesProtected(alt string) bool {
	if namesProtectedUnderSigmashake(alt) {
		return true
	}
	clean := cleanDotDot(alt, true)
	for _, anchor := range dataHomeAnchors() {
		sgHome := foldPath(anchor)
		for _, suffix := range protectedSuffixes {
			if containsJoined(alt, sgHome, suffix) || containsJoined(clean, sgHome, suffix) {
				return true
			}
		}
	}
	if strings.IndexByte(alt, '~') >= 0 {
		for _, target := range tildeTargets() {
			if strings.Contains(alt, target) || strings.Contains(clean, target) {
				return true
			}
		}
	}
	return false
}

func containsJoined(s, a, b string) bool {
	for off := 0; off <= len(s); {
		i := strings.Index(s[off:], a)
		if i < 0 {
			return false
		}
		if strings.HasPrefix(s[off+i+len(a):], b) {
			return true
		}
		off += i + 1
	}
	return false
}

func braceTruncatedNamesProtected(tok string, inHome bool) bool {
	if inHome {
		return true
	}
	if r, ok := braceTameReach(tok); ok {
		return r.unk || r.home || r.proc
	}
	return strings.ContainsAny(tok, "/\\~$`%:")
}

const braceSlot = "\x00"

const maxBraceTemplateLists = 4 * maxBraceAlternatives

func braceTameTemplate(w string) (tmpl string, tame bool) {
	var b strings.Builder
	rest := w
	for n := 0; n < maxBraceTemplateLists; n++ {
		i, j, truncated := firstBraceList(rest)
		if truncated {
			return "", false
		}
		if i < 0 {
			b.WriteString(rest)
			return b.String(), true
		}
		body := rest[i+1 : j]
		if braceBodyHasComma(body) {
			return "", false
		}
		if _, ok, _ := braceSeqItems(body); !ok {
			return "", false
		}
		b.WriteString(rest[:i])
		b.WriteString(braceSlot)
		rest = rest[j+1:]
	}
	return "", false
}

func braceItemByte(c byte) bool {
	return c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c == '-'
}

func braceSlotMatch(t, s string) bool {
	if t == "" {
		return s == ""
	}
	if t[0] == braceSlot[0] {
		for n := 1; n <= len(s) && braceItemByte(s[n-1]); n++ {
			if braceSlotMatch(t[1:], s[n:]) {
				return true
			}
		}
		return false
	}
	return s != "" && s[0] == t[0] && braceSlotMatch(t[1:], s[1:])
}

func braceTruncatedMayMatch(word string, names []string) bool {
	tmpl, tame := braceTameTemplate(word)
	if !tame {
		return true
	}
	pat := strings.ReplaceAll(tmpl, braceSlot, "*")
	for _, n := range names {
		if ok, err := bashMatch(pat, n); err != nil || ok {
			return true
		}
	}
	return false
}

type braceReach struct{ home, homeUp, proc, unk, rel bool }

func braceTameReach(tok string) (r braceReach, ok bool) {
	if tok == "" {
		return r, false
	}
	x := expandHomeToken(tok)
	tmpl, tame := braceTameTemplate(x)
	if !tame || !strings.Contains(tmpl, braceSlot) {
		return r, false
	}
	switch {
	case tok[0] == '~' && x == tok, strings.ContainsAny(x, "\\$`%:"):
		r.unk = true
	case strings.Contains(tmpl, ".."):
		r.home, r.homeUp, r.proc = true, true, true
	case tmpl[0] != '/':
		r.rel = true
	default:
		r.home, r.homeUp, r.proc = braceTemplateRoots(tmpl)
	}
	return r, true
}

func braceTemplateRoots(tmpl string) (home, homeUp, proc bool) {
	slot := strings.Index(tmpl, braceSlot)
	prefix := tmpl[:slot]
	cut := strings.LastIndexByte(prefix, '/')
	dir := path.Clean(prefix[:cut+1])
	first := tmpl[cut+1:]
	if k := strings.IndexByte(first, '/'); k >= 0 {
		first = first[:k]
	}
	full := path.Join(dir, prefix[cut+1:])
	reaches := func(root string) (within, up bool) {
		if full == root || strings.HasPrefix(full, root+"/") {
			return true, false
		}
		below := strings.TrimSuffix(dir, "/") + "/"
		if !strings.HasPrefix(root, below) {
			return false, false
		}
		seg, _, _ := strings.Cut(root[len(below):], "/")
		m := braceSlotMatch(first, seg)
		return m, m
	}
	for _, root := range cwdDataHomeRoots() {
		w, u := reaches(root)
		home, homeUp = home || w, homeUp || u
	}
	pw, pu := reaches("/proc")
	return home, homeUp, pw || pu
}

func braceTruncatedHomeProc(tok string) (home, proc bool) {
	if r, ok := braceTameReach(tok); ok {
		return r.homeUp, r.proc
	}
	x := expandHomeToken(tok)
	if x != "" && (x[0] == '/' || x[0] == '~') {
		return true, true
	}
	return false, false
}

func isGlobWord(w string) bool { return strings.ContainsAny(w, "*?[{") }

func tokenDelimiter(c byte) bool {
	switch c {
	case ' ', '\t', '\r', '\n', '\'', '"', '`', ';', '|', '&', '<', '>', '(', ')', '=', ',', ':':
		return true
	}
	return false
}

type braceTracker struct {
	depth int
	br    bracketTracker
	wide  bool
	list  bool
	esc   bool
}

func bracketKeeps(c byte) bool { return c == ':' || c == '=' || c == ',' }

type bracketTracker struct {
	open  bool
	first bool
	neg   bool
	cons  byte
	skip  int
}

func (t *bracketTracker) inside() bool { return t.open }

func (t *bracketTracker) reset() { *t = bracketTracker{} }

func (t *bracketTracker) feed(s string, i int) {
	switch {
	case t.skip > 0:
		t.skip--
	case t.cons != 0:
		t.feedStepClassEnd(s, i)
	case !t.open:
		t.feedStepOutside(s[i])
	default:
		t.feedStepInside(s, i)
	}
}

func (t *bracketTracker) feedStepClassEnd(s string, i int) {
	if s[i] == t.cons && i+1 < len(s) && s[i+1] == ']' {
		t.cons = 0
		t.skip = 1
	}
}

func (t *bracketTracker) feedStepOutside(c byte) {
	if c == '[' {
		*t = bracketTracker{open: true, first: true}
	}
}

func feedStepClassStart(s string, i int) bool {
	return i+1 < len(s) && (s[i+1] == ':' || s[i+1] == '=' || s[i+1] == '.')
}

func (t *bracketTracker) feedStepInside(s string, i int) {
	c := s[i]
	switch {
	case c == '[' && feedStepClassStart(s, i):
		t.cons, t.skip, t.first = s[i+1], 1, false
	case c == ']' && !t.first:
		*t = bracketTracker{}
	case (c == '!' || c == '^') && t.first && !t.neg:
		t.neg = true
	default:
		t.first = false
	}
}

func (b *braceTracker) step(s string, i int) bool {
	c := s[i]
	if bracketKeeps(c) && b.br.inside() {
		if c == ',' && b.depth == 1 {
			b.list = true
		}
		b.esc = false
		b.br.feed(s, i)
		return true
	}
	if !b.stepBrace(s, i) {
		b.br.reset()
		return false
	}
	b.br.feed(s, i)
	return true
}

func (b *braceTracker) stepBrace(s string, i int) bool {
	c := s[i]
	if b.esc && !tokenDelimiter(c) {
		b.esc = false
		return true
	}
	if tokenDelimiter(c) {
		return b.stepBraceDelim(c)
	}
	switch c {
	case '\\':
		b.esc = b.wide
	case '{':
		b.stepBraceOpen()
	case '}':
		b.stepBraceClose()
	case '.':
		b.stepBraceDot(s, i)
	}
	return true
}

func (b *braceTracker) stepBraceDelim(c byte) bool {
	if b.depth > 0 && (c == ',' || b.wide && (c == '=' || c == ':')) {
		if c == ',' && b.depth == 1 {
			b.list = true
		}
		return true
	}
	b.depth, b.list, b.esc = 0, false, false
	return false
}

func (b *braceTracker) stepBraceOpen() {
	if b.depth++; b.depth == 1 {
		b.list = false
	}
}

func (b *braceTracker) stepBraceClose() {
	switch {
	case !b.wide || b.depth > 1:
		if b.depth > 0 {
			b.depth--
		}
	case b.depth == 1 && b.list:
		b.depth = 0
	}
}

func (b *braceTracker) stepBraceDot(s string, i int) {
	if b.wide && b.depth == 1 && i+2 < len(s) && s[i+1] == '.' && s[i+2] != '}' {
		b.list = true
	}
}

func globNamesSecret(s string) bool {
	if !isGlobWord(s) {
		return false
	}
	return globNamesSecretMode(s, false) || strings.IndexByte(s, '{') >= 0 && globNamesSecretMode(s, true)
}

func globNamesSecretMode(s string, wide bool) bool {
	return globTokensAny(s, wide, tokenNamesSecret)
}

func globTokensAny(s string, wide bool, pred func(string) bool) bool {
	start := -1
	bt := braceTracker{wide: wide}
	for i := 0; i <= len(s); i++ {
		if i < len(s) && bt.step(s, i) {
			if start < 0 {
				start = i
			}
			continue
		}
		if start >= 0 {
			if pred(s[start:i]) {
				return true
			}
			start = -1
		}
	}
	return false
}

func tokenNamesSecret(tok string) bool {
	if !isGlobWord(tok) {
		return false
	}
	if strings.IndexByte(tok, '{') >= 0 {
		alts, truncated := expandBracesT(tok, 0)
		for _, alt := range alts {
			if alt == tok {
				continue
			}
			if tokenNamesSecretNoWhole(alt) || braceAlternativeNamesProtected(alt) {
				return true
			}
		}
		if truncated && braceTruncatedNamesProtected(tok, false) {
			return true
		}
	}
	return tokenNamesSecretNoWhole(tok)
}

func tokenNamesSecretNoWhole(tok string) bool {
	if !isGlobWord(tok) {
		return false
	}
	slash := strings.LastIndexByte(tok, '/')
	if slash < 0 {
		return false
	}
	dir, last := tok[:slash], tok[slash+1:]
	if last == "" {
		i := strings.LastIndexByte(dir, '/')
		return i >= 0 && (isGlobWord(dir[i+1:]) || isGlobWord(dir[:i])) && dirIsDataHome(dir[:i]) && matchesProtectedDir(dir[i+1:])
	}
	if dirIsDataHome(dir) {
		return matchesSecretName(last)
	}
	return globDirSegmentNamesSecret(dir, last)
}

func matchesProtectedDir(word string) bool {
	alts := []string{word}
	if strings.IndexByte(word, '{') >= 0 {
		var truncated bool
		alts, truncated = expandBracesT(word, 0)
		if truncated && braceTruncatedMayMatch(word, protectedDirNames()) {
			return true
		}
	}
	for _, alt := range alts {
		for _, sp := range protectedSubPaths {
			if ok, err := bashMatch(alt, sp.dir); err == nil && ok {
				return true
			}
		}
	}
	return false
}

func protectedDirNames() []string {
	names := make([]string, len(protectedSubPaths))
	for i, sp := range protectedSubPaths {
		names[i] = sp.dir
	}
	return names
}

func globDirSegmentNamesSecret(dir, last string) bool {
	anchors := foldedDataHomeAnchors()
	lastBrace := strings.LastIndexByte(dir, '{')
	prefixGlob := false
	tailBudget := maxTailBuildBytes
	start := 0
	for start <= len(dir) {
		end := globDirSegmentEnd(dir, start)
		seg := dir[start:end]
		if start > 0 && (isGlobWord(seg) || prefixGlob) && dirIsDataHomeW(dir[:start-1], dir[:start], anchors) &&
			globSegmentNamesProtected(seg, dir, end, lastBrace, last, &tailBudget) {
			return true
		}
		prefixGlob = prefixGlob || isGlobWord(seg)
		if end >= len(dir) {
			break
		}
		start = end + 1
	}
	return false
}

func globDirSegmentEnd(dir string, start int) int {
	end := strings.IndexByte(dir[start:], '/')
	if end < 0 {
		return len(dir)
	}
	return end + start
}

const maxTailBuildBytes = 1 << 16

func globSegmentNamesProtected(seg, dir string, end, lastBrace int, last string, tailBudget *int) bool {
	dirs, hit := globSegmentNamesProtectedDirs(seg)
	if hit {
		return true
	}
	w := &globSegmentNamesProtectedWalk{dir: dir, last: last, end: end, lastBrace: lastBrace, tailBudget: tailBudget}
	for _, d := range dirs {
		if w.dirHit(d) {
			return true
		}
	}
	return false
}

func globSegmentNamesProtectedDirs(seg string) (dirs []string, hit bool) {
	if strings.IndexByte(seg, '{') < 0 {
		return []string{seg}, false
	}
	dirs, truncated := expandBracesT(seg, 0)
	return dirs, truncated && braceTruncatedMayMatch(seg, protectedDirNames())
}

type globSegmentNamesProtectedWalk struct {
	dir, last      string
	end, lastBrace int
	tailBudget     *int
	built          bool
	tails          []string
}

func (w *globSegmentNamesProtectedWalk) dirHit(d string) bool {
	for _, sp := range protectedSubPaths {
		if ok, err := bashMatch(d, sp.dir); err != nil || !ok {
			continue
		}
		if sp.rest == "" {
			return true
		}
		if w.buildTails() {
			return true
		}
		for _, t := range w.tails {
			if ok, err := bashMatch(t, sp.rest); err == nil && ok {
				return true
			}
		}
	}
	return false
}

func (w *globSegmentNamesProtectedWalk) buildTails() bool {
	if w.built {
		return false
	}
	w.built = true
	switch {
	case w.end >= len(w.dir):
		w.tails = []string{w.last}
	case w.lastBrace < w.end && strings.IndexByte(w.last, '{') < 0:
		w.tails = nil
	case *w.tailBudget < len(w.dir)-w.end+len(w.last):
		w.tails = nil
	default:
		return w.expandTail()
	}
	return false
}

func (w *globSegmentNamesProtectedWalk) expandTail() bool {
	*w.tailBudget -= len(w.dir) - w.end + len(w.last)
	tail := w.dir[w.end+1:] + "/" + w.last
	w.tails = []string{tail}
	if strings.IndexByte(tail, '{') < 0 {
		return false
	}
	var truncated bool
	w.tails, truncated = expandBracesT(tail, 0)
	return truncated
}

func dirIsDataHome(dir string) bool {
	return dirIsDataHomeW(dir, dir+"/", foldedDataHomeAnchors())
}

func foldedDataHomeAnchors() []string {
	anchors := dataHomeAnchors()
	out := make([]string, len(anchors))
	for i, a := range anchors {
		out[i] = foldPath(a)
	}
	return out
}

func dirIsDataHomeW(dir, withSlash string, anchors []string) bool {
	if dir == ".sigmashake" || strings.HasSuffix(dir, "/.sigmashake") {
		return true
	}
	seg := dir
	if i := strings.LastIndexByte(dir, '/'); i >= 0 {
		seg = dir[i+1:]
	}
	if dirIsDataHomeWDotGlob(seg) || dirIsDataHomeWAnchor(withSlash, anchors) {
		return true
	}
	return seg != "" && globAnchorCandidate(seg, dir) && globDirIsAnchor(dir)
}

func globAnchorCandidate(seg, dir string) bool {
	if seg[0] != '.' && isGlobWord(seg) {
		return true
	}
	return len(dir) <= maxGlobDirLen && isGlobWord(dir)
}

func dirIsDataHomeWDotGlob(seg string) bool {
	if seg != "" && seg[0] == '.' && isGlobWord(seg) {
		if ok, err := bashMatch(seg, ".sigmashake"); err == nil && ok {
			return true
		}
	}
	return false
}

func dirIsDataHomeWAnchor(withSlash string, anchors []string) bool {
	for _, anchor := range anchors {
		if strings.HasSuffix(withSlash, anchor) {
			return true
		}
	}
	return false
}

func globDirIsAnchor(dir string) bool {
	if dir == "" {
		return false
	}
	if len(dir) > maxGlobDirLen {
		return dir[0] == '/' || dir[0] == '~' || dir[0] == '$' || dir[1] == ':'
	}
	x := expandHomeToken(dir)
	if !absFolded(x) {
		return false
	}
	segs := strings.Split(cleanAbsFolded(x), "/")
	for _, anchor := range dataHomeAnchors() {
		if globDirIsAnchorMatch(segs, anchor) {
			return true
		}
	}
	return false
}

func globDirIsAnchorMatch(segs []string, anchor string) bool {
	target := strings.Split(strings.TrimRight(foldPath(anchor), "/"), "/")
	if len(target) != len(segs) {
		return false
	}
	for i := range segs {
		if !cwdGlob(segs[i], target[i]) {
			return false
		}
	}
	return true
}

const maxGlobDirLen = 512

var searchToolPrefixes = []string{"grep", "ripgrep", "rg", "search", "semantic_search"}

func isContentSearchTool(tool string) bool {
	if isASCIIText(tool) {
		for _, p := range searchToolPrefixes {
			if hasPrefixLowerASCII(tool, p) {
				return true
			}
		}
		return false
	}
	lower := strings.ToLower(tool)
	for _, p := range searchToolPrefixes {
		if strings.HasPrefix(lower, p) {
			return true
		}
	}
	return false
}

func isASCIIText(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= 0x80 {
			return false
		}
	}
	return true
}

func hasPrefixLowerASCII(s, lowerPrefix string) bool {
	if len(s) < len(lowerPrefix) {
		return false
	}
	for i := 0; i < len(lowerPrefix); i++ {
		c := s[i]
		if c >= 'A' && c <= 'Z' {
			c += 'a' - 'A'
		}
		if c != lowerPrefix[i] {
			return false
		}
	}
	return true
}

func searchCoversDataHome(tool, p string) bool {
	if p == "" || !isContentSearchTool(tool) {
		return false
	}
	folded := foldPath(p)
	canon := canonPath(folded, false)
	forms := [4]string{folded, canon, cleanDotDot(canon, false), path.Clean(canon)}
	for _, f := range forms {
		f = strings.TrimRight(f, "/")
		if f == "~" {
			f = primaryHome()
		}
		if f == "" {
			if strings.HasPrefix(forms[0], "/") {
				return true
			}
			continue
		}
		if formCoversDataHome(f) {
			return true
		}
	}
	return false
}

func formCoversDataHome(f string) bool {
	for _, anchor := range dataHomeAnchors() {
		a := strings.TrimRight(foldPath(anchor), "/")
		if f == a || strings.HasPrefix(a, f+"/") {
			return true
		}
	}
	return false
}

func isMetadataGlobCmd(s string) bool {
	s = strings.TrimSpace(s)
	if s == "" || strings.ContainsAny(s, ";&`<>\n\r'\"()") {
		return false
	}
	parts := strings.Split(s, "|")
	for _, p := range parts[1:] {
		if !isMetadataFilter(p) {
			return false
		}
	}
	f := strings.Fields(parts[0])
	if len(f) < 2 {
		return false
	}
	switch f[0] {
	case "ls", "du", "stat":
	default:
		return false
	}
	i := 1
	for i < len(f) && strings.HasPrefix(f[i], "-") {
		if !isOptionWord(f[i]) {
			return false
		}
		i++
	}
	return i == len(f)-1
}

func isMetadataGlobLine(s string) bool {
	if isMetadataGlobCmd(s) {
		return true
	}
	seen := false
	for _, p := range strings.FieldsFunc(s, isStatementBreak) {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		if !isMetadataGlobStatement(p) && !isBareMetadataCmd(p) && !isPlainCdStatement(p) {
			return false
		}
		seen = true
	}
	return seen
}

func isMetadataGlobStatement(p string) bool {
	f := strings.Fields(p)
	if len(f) == 0 || (f[0] != "ls" && f[0] != "stat") || !isMetadataGlobCmd(p) {
		return false
	}
	return metadataFilterWordsOK(strings.Split(p, "|")[1:])
}

func metadataFilterWordsOK(stages []string) bool {
	for _, stage := range stages {
		f := strings.Fields(stage)
		for i := 1; i < len(f); i++ {
			if f[i][0] != '-' && !countOperand(f[0], f[i-1], f[i]) {
				return false
			}
		}
	}
	return true
}

func isStatementBreak(r rune) bool {
	return r == ';' || r == '&' || r == '\n'
}

func isBareMetadataCmd(s string) bool {
	if strings.ContainsAny(s, "|`<>\r'\"()$") {
		return false
	}
	f := strings.Fields(s)
	if len(f) == 0 {
		return false
	}
	switch f[0] {
	case "ls", "stat", "pwd":
	default:
		return false
	}
	for _, w := range f[1:] {
		if !strings.HasPrefix(w, "-") || !isOptionWord(w) {
			return false
		}
	}
	return true
}

func isPlainCdStatement(s string) bool {
	f := strings.Fields(s)
	if len(f) != 2 || f[0] != "cd" || strings.HasPrefix(f[1], "-") {
		return false
	}
	for i := 0; i < len(f[1]); i++ {
		if !plainPathByte(f[1][i]) {
			return false
		}
	}
	return true
}

func plainPathByte(c byte) bool {
	return isIdentChar(c) || strings.IndexByte("./~-:", c) >= 0
}

func isOptionWord(w string) bool {
	for i := 0; i < len(w); i++ {
		c := w[i]
		if !(c == '-' || c == '=' || c == '_' || (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9')) {
			return false
		}
	}
	return true
}

func isMetadataFilter(s string) bool {
	f := strings.Fields(s)
	if len(f) == 0 {
		return false
	}
	switch f[0] {
	case "sort", "head", "tail":
	default:
		return false
	}
	for _, w := range f[1:] {
		if !isOptionWord(w) || (f[0] == "sort" && strings.IndexByte(w, 'o') >= 0) {
			return false
		}
	}
	return true
}

func namesProtectedUnderSigmashake(s string) bool {
	const seg = ".sigmashake/"
	for from := 0; from < len(s); {
		i := strings.Index(s[from:], seg)
		if i < 0 {
			return false
		}
		pos := from + i
		from = pos + 1
		if pos > 0 {
			if c := s[pos-1]; isIdentChar(c) || c == '.' || c == '-' {
				continue
			}
		}
		rest := s[pos+len(seg):]
		if hasAnyPrefix(rest, protectedSuffixes) || hasAnyPrefix(rest, tokenSecretNames) {
			return true
		}
	}
	return false
}

func hasAnyPrefix(s string, names []string) bool {
	for _, name := range names {
		if strings.HasPrefix(s, name) {
			return true
		}
	}
	return false
}

func shellCdsIntoDataHomeThenNamesSecret(s string) bool {
	return shellCdsIntoDataHomeThenNamesSecretFrom(s, "", false, "")
}

func shellCdsIntoDataHomeThenNamesSecretFrom(s, seedRel string, seeded bool, seedAbs string) bool {
	if !shellCdsIntoDataHomeThenNamesSecretFromNeeded(s, seeded, seedAbs) {
		return false
	}
	brace := strings.IndexByte(s, '{') >= 0
	if shellCdsIntoDataHomeThenNamesSecretFromModes(s, brace, seedRel, seeded, seedAbs, false) {
		return true
	}
	return strings.IndexByte(s, ':') >= 0 &&
		shellCdsIntoDataHomeThenNamesSecretFromModes(s, brace, seedRel, seeded, seedAbs, true)
}

func shellCdsIntoDataHomeThenNamesSecretFromNeeded(s string, seeded bool, seedAbs string) bool {
	if len(s) < 1 {
		return false
	}
	hasCd := len(s) >= 4 && cdVerbInText(s)
	return seeded || hasCd || (seedAbs != "" && (cwdInHome(seedAbs) || strings.Contains(s, "..")))
}

func shellCdsIntoDataHomeThenNamesSecretFromModes(s string, brace bool, seedRel string, seeded bool, seedAbs string, joinColon bool) bool {
	return shellCdsMode(s, false, seedRel, seeded, seedAbs, joinColon) ||
		brace && shellCdsMode(s, true, seedRel, seeded, seedAbs, joinColon)
}

func absFolded(f string) bool {
	if f == "" {
		return false
	}
	if f[0] == '/' {
		return true
	}
	return len(f) >= 3 && f[0] >= 'a' && f[0] <= 'z' && f[1] == ':' && f[2] == '/'
}

func cleanAbsFolded(f string) string {
	c := path.Clean(f)
	if len(c) == 2 && c[1] == ':' {
		c += "/"
	}
	return c
}

func payloadCwdAbs(cwd string) string {
	if cwd == "" {
		return ""
	}
	f := winLocalDriveForm(foldPath(cwd))
	if !absFolded(f) {
		return ""
	}
	return cleanAbsFolded(f)
}

func payloadCwdDataHomeRel(cwd string) (string, bool) {
	f := payloadCwdAbs(cwd)
	if f == "" {
		return "", false
	}
	return dataHomeRel(f)
}

func cwdIsProtectedPath(cwd string, ruleWriteEnforcement bool) bool {
	if payloadCwdAbs(cwd) == "" {
		return false
	}
	code, _ := CheckHardBlocksDetailCwd("Read", "", cwd, "", ruleWriteEnforcement)
	return code != HardBlockAllow
}

func shellCdsMode(s string, wide bool, seedRel string, seeded bool, seedAbs string, joinColon bool) bool {
	sc := newShellCdsModeScan(s, seedRel, seeded, seedAbs, joinColon)
	start := -1
	bt := braceTracker{wide: wide}
	for i := 0; i <= len(s); i++ {
		if i < len(s) && bt.step(s, i) {
			if start < 0 {
				start = i
			}
			continue
		}
		if start < 0 {
			continue
		}
		first := start
		start = -1
		if verdict, stop := sc.word(first, i); stop {
			return verdict
		}
	}
	return false
}

type shellCdsModeScan struct {
	s             string
	rel           string
	abs           string
	rest          int
	skipUntil     int
	old           cdsDir
	stack         []cdsDir
	verb          string
	assigned      map[string]struct{}
	assignedScans int
	joinColon     bool
	inHome        bool
	cdNext        bool
	assignedDone  bool
}

func newShellCdsModeScan(s, seedRel string, seeded bool, seedAbs string, joinColon bool) *shellCdsModeScan {
	sc := &shellCdsModeScan{s: s, joinColon: joinColon, abs: seedAbs}
	if len(sc.abs) > cwdAbsMaxLen {
		sc.abs = ""
	}
	if seeded {
		sc.inHome, sc.rel = true, seedRel
	}
	sc.old = sc.dir()
	return sc
}

func (sc *shellCdsModeScan) word(start, end int) (verdict, stop bool) {
	if start < sc.skipUntil {
		return false, false
	}
	tok := sc.s[start:end]
	if sc.cdNext {
		sc.cdWord(tok, end)
		return false, false
	}
	return sc.plainWord(tok, end)
}

func shellCdsModeRelativeTarget(tok string) bool {
	return tok[0] != '/' && tok[0] != '~' && tok[0] != '$'
}

func (sc *shellCdsModeScan) cdWord(tok string, end int) {
	if isCdOptionWord(tok) {
		return
	}
	sc.cdNext = false
	prev := sc.dir()
	defer sc.keepOld(prev)
	if sc.cdWordSpecial(tok, end) {
		return
	}
	if sc.joinColon && end < len(sc.s) && sc.s[end] == ':' {
		tok, end = sc.joinColonTarget(tok, end)
	}
	sc.abs = cdAbsAfter(sc.abs, tok)
	sc.rest = end
	if sc.inHome && shellCdsModeRelativeTarget(tok) {
		sc.relativeMove(tok)
		return
	}
	if r, ok := cdTargetDataHomeRel(tok); ok {
		sc.inHome, sc.rel = true, r
	} else {
		sc.inHome = false
	}
}

func (sc *shellCdsModeScan) joinColonTarget(tok string, end int) (string, int) {
	j := end
	for j < len(sc.s) && (sc.s[j] == ':' || !tokenDelimiter(sc.s[j])) {
		j++
	}
	sc.skipUntil = j
	return sc.s[end-len(tok) : j], j
}

func (sc *shellCdsModeScan) relativeMove(tok string) {
	switch next := path.Clean("r/" + sc.rel + "/" + tok); {
	case next == "r":
		sc.rel = ""
	case strings.HasPrefix(next, "r/"):
		sc.rel = next[2:]
	default:
		sc.inHome = false
	}
}

func shellCdsModeIsCdVerb(tok string) bool {
	return isCdVerb(shellCdsModeVerb(tok))
}

func shellCdsModeVerb(tok string) string {
	if k := strings.LastIndexByte(tok, '/'); k >= 0 {
		return tok[k+1:]
	}
	return tok
}

func (sc *shellCdsModeScan) plainWord(tok string, end int) (verdict, stop bool) {
	if shellCdsModeIsCdVerb(tok) {
		sc.verb = shellCdsModeVerb(tok)
		if sc.noTarget(end) {
			sc.bareCd()
		} else {
			sc.cdNext = true
		}
		return false, false
	}
	if isPopVerb(shellCdsModeVerb(tok)) {
		sc.pop()
		return false, false
	}
	if tok[0] == '-' || tok[0] == '~' || tok[0] == '$' || tok[0] == '/' {
		return false, false
	}
	if !sc.wordNamesSecret(tok) {
		return false, false
	}
	tail := strings.TrimLeft(sc.s[sc.rest:], " \t;&")
	return !isMetadataGlobLine(tail), true
}

func (sc *shellCdsModeScan) wordNamesSecret(tok string) bool {
	if sc.inHome && relativeWordNamesSecret(sc.rel, tok) {
		return true
	}
	return sc.abs != "" && relativeWordNamesSecretFrom(sc.abs, tok)
}

func cdAbsAfter(abs, tok string) string {
	if tok == "" {
		return ""
	}
	t := expandHomeToken(tok)
	if t == "" || strings.ContainsAny(t, "*?[{}$`\\~") {
		return ""
	}
	if !absFolded(t) {
		if abs == "" {
			return ""
		}
		t = abs + "/" + t
	}
	if len(t) > cwdAbsMaxLen {
		return ""
	}
	return cleanAbsFolded(t)
}

const cwdAbsMaxLen = 4096

func relativeWordNamesSecretFrom(abs, tok string) bool {
	alts := []string{tok}
	if strings.IndexByte(tok, '{') >= 0 {
		more, truncated := expandBracesT(tok, 0)
		alts = append(alts, more...)
		if truncated && (tokenIsDataHomeOrAncestor(abs) || tokenIsInDataHome(abs)) && truncatedFromMayReach(abs, tok) {
			return true
		}
	}
	for _, alt := range alts {
		if relativeWordNamesSecretFromAlt(abs, alt) {
			return true
		}
	}
	return false
}

func relativeWordNamesSecretFromAlt(abs, alt string) bool {
	if alt == "" || alt[0] == '/' || alt[0] == '~' || alt[0] == '$' || alt[0] == '-' || absFolded(alt) {
		return false
	}
	r, ok := dataHomeRel(cleanAbsFolded(abs + "/" + alt))
	return ok && r != "" && relativeWordCore("", r)
}

func truncatedFromMayReach(abs, tok string) bool {
	if _, tame := braceTameTemplate(tok); !tame {
		return true
	}
	r, ok := braceTameReach(path.Join(abs, tok))
	if !ok {
		return true
	}
	return r.home || r.proc || r.unk
}

func dataHomeRel(tok string) (string, bool) {
	f := strings.TrimRight(expandHomeToken(tok), "/")
	if f == "" {
		return "", false
	}
	anchors := foldedDataHomeAnchors()
	for end := 0; end <= len(f); {
		if end < len(f) && f[end] != '/' {
			end++
			continue
		}
		if end > 0 && dirIsDataHomeW(f[:end], dataHomeRelWithSlash(f, end), anchors) {
			if end >= len(f) {
				return "", true
			}
			return f[end+1:], true
		}
		end++
	}
	return "", false
}

func dataHomeRelWithSlash(f string, end int) string {
	if end < len(f) {
		return f[:end+1]
	}
	return f[:end] + "/"
}

func cdTargetDataHomeRel(tok string) (string, bool) {
	if r, ok := dataHomeRel(tok); ok {
		return r, true
	}
	if strings.IndexByte(tok, '{') < 0 {
		return "", false
	}
	alts, truncated := expandBracesT(tok, 0)
	for _, alt := range alts {
		if alt != tok {
			if r, ok := dataHomeRel(alt); ok {
				return r, true
			}
		}
	}
	if truncated {
		return "", true
	}
	return "", false
}

func relativeWordNamesSecret(rel, tok string) bool {
	if strings.IndexByte(tok, '{') >= 0 {
		alts, truncated := expandBracesT(tok, 0)
		for _, alt := range alts {
			if alt != tok && relativeWordCore(rel, alt) {
				return true
			}
		}
		if truncated && braceTruncatedNamesProtected(tok, true) {
			return true
		}
	}
	return relativeWordCore(rel, tok)
}

func relativeWordCore(rel, tok string) bool {
	joined := path.Clean("r/" + rel + "/" + tok)
	if !strings.HasPrefix(joined, "r/") {
		return false
	}
	joined = joined[2:]
	if i := strings.IndexByte(joined, '/'); i >= 0 {
		first, below := joined[:i], joined[i+1:]
		if relativePathNamesProtectedSubPath(first, below) {
			return true
		}
		joined = first
	}
	return matchesSecretName(joined)
}

func relativePathNamesProtectedSubPath(first, below string) bool {
	dirs := []string{first}
	truncated := false
	if strings.IndexByte(first, '{') >= 0 {
		dirs, truncated = expandBracesT(first, 0)
	}
	for _, sp := range protectedSubPaths {
		if !relativePathNamesProtectedSubPathDir(first, dirs, truncated, sp.dir) {
			continue
		}
		if relativePathNamesProtectedSubPathRest(below, sp.rest) {
			return true
		}
	}
	return false
}

func relativePathNamesProtectedSubPathDir(first string, dirs []string, truncated bool, dir string) bool {
	if truncated && braceTruncatedMayMatch(first, []string{dir}) {
		return true
	}
	for _, d := range dirs {
		if ok, err := bashMatch(d, dir); err == nil && ok {
			return true
		}
	}
	return false
}

func relativePathNamesProtectedSubPathRest(below, rest string) bool {
	if rest == "" || strings.HasPrefix(below, rest) {
		return true
	}
	ok, err := bashMatch(below, rest)
	return err == nil && ok
}

func stripProcRootPrefix(tok string) string {
	for procFirstSegment(tok) {
		n := procRootPrefixLen(tok)
		if n == 0 {
			return tok
		}
		if tok = tok[n:]; tok == "" {
			return "/"
		}
	}
	return tok
}

func procFirstSegment(tok string) bool {
	if len(tok) < 2 || tok[0] != '/' {
		return false
	}
	seg, _, _ := strings.Cut(tok[1:], "/")
	return seg == "proc" || (isGlobWord(seg) && cwdGlob(seg, "proc"))
}

func procRootPrefixLen(tok string) int {
	segs := strings.SplitN(tok[1:], "/", 6)
	k := 0
	switch {
	case len(segs) >= 3 && procPidSegment(segs[1]) && procNameSegment(segs[2], "root"):
		k = 3
	case len(segs) >= 5 && procPidSegment(segs[1]) && procNameSegment(segs[2], "task") && procPidSegment(segs[3]) && procNameSegment(segs[4], "root"):
		k = 5
	default:
		return 0
	}
	n := 1 + k - 1
	for _, seg := range segs[:k] {
		n += len(seg)
	}
	return n
}

func procNameSegment(seg, name string) bool {
	return seg == name || (isGlobWord(seg) && cwdGlob(seg, name))
}

func procPidSegment(seg string) bool {
	if seg == "self" || seg == "thread-self" {
		return true
	}
	if isGlobWord(seg) {
		return globPidSeg(seg)
	}
	for i := 0; i < len(seg); i++ {
		if seg[i] < '0' || seg[i] > '9' {
			return false
		}
	}
	return seg != ""
}

func tokenIsDataHomeOrAncestor(tok string) bool {
	tok = stripProcRootPrefix(cwdPosixAbs(tok))
	if tok[0] != '~' && tok[0] != '$' && tok[0] != '/' {
		return false
	}
	tok = expandHomeToken(tok)
	if tokenFormIsDataHomeOrAncestor(tok) {
		return true
	}
	if tok != "" && tok[0] == '/' {
		if c := path.Clean(tok); c != tok {
			return tokenFormIsDataHomeOrAncestor(c)
		}
	}
	return false
}

func tokenFormIsDataHomeOrAncestor(tok string) bool {
	f := strings.TrimRight(tok, "/")
	if f == "" {
		return tok != ""
	}
	for _, anchor := range dataHomeAnchors() {
		a := strings.TrimRight(foldPath(anchor), "/")
		if f == a || strings.HasPrefix(a, f+"/") {
			return true
		}
	}
	return false
}

func expandHomeToken(tok string) string {
	switch {
	case tok == "~" || strings.HasPrefix(tok, "~/"):
		return primaryHome() + tok[1:]
	case strings.HasPrefix(tok, "$home"):
		return primaryHome() + tok[len("$home"):]
	case strings.HasPrefix(tok, "${home}"):
		return primaryHome() + tok[len("${home}"):]
	}
	return winLocalDriveForm(tok)
}

func tokenIsInDataHome(tok string) bool {
	tok = stripProcRootPrefix(cwdPosixAbs(tok))
	if tok == "" || (tok[0] != '~' && tok[0] != '$' && tok[0] != '/') {
		return false
	}
	f := strings.TrimRight(expandHomeToken(tok), "/")
	for _, anchor := range dataHomeAnchors() {
		a := strings.TrimRight(foldPath(anchor), "/")
		if f == a || strings.HasPrefix(f, a+"/") {
			return true
		}
	}
	return false
}

const dashboardTokenEnv = "ssg_dashboard_token"

func shellReadsTokenEnv(s string) bool {
	if strings.Contains(s, "/environ") && strings.Contains(s, "/proc/") {
		return true
	}
	if !strings.Contains(s, dashboardTokenEnv) {
		return false
	}
	for _, w := range []string{"$" + dashboardTokenEnv, "${" + dashboardTokenEnv, "$env:" + dashboardTokenEnv,
		"printenv", "environ", "getenv", "getenvironmentvariable"} {
		if strings.Contains(s, w) {
			return true
		}
	}
	return false
}

var browserDirMarkers = []string{
	"google-chrome", "google/chrome", "chromium", "bravesoftware", "microsoft/edge", "microsoft-edge", "vivaldi",
}

func namesBrowserTokenStore(s string) bool {
	if strings.Contains(s, "cookies.sqlite") || strings.Contains(s, "places.sqlite") {
		return true
	}
	if !strings.Contains(s, "/cookies") && !strings.Contains(s, "/history") {
		return false
	}
	for _, m := range browserDirMarkers {
		if strings.Contains(s, m) {
			return true
		}
	}
	return false
}

func browserMetaOnly(cmd string) bool {
	if browserMetaHidesRun(cmd) {
		return false
	}
	words := shellSplit(strings.TrimRight(cmd, " \t\r\n"), true)
	if len(words) == 0 {
		return false
	}
	var stage []shWord
	first := true
	for _, w := range words {
		if !w.brk {
			stage = append(stage, w)
			continue
		}
		if !browserMetaStage(stage, first) {
			return false
		}
		stage = nil
		next, ok := browserMetaBreak(w.op)
		if !ok {
			return false
		}
		first = next
	}
	return browserMetaStage(stage, first)
}

func browserMetaHidesRun(cmd string) bool {
	return strings.ContainsAny(cmd, "$`\\") || strings.Contains(cmd, "<<") ||
		strings.Contains(cmd, "<(") || strings.Contains(cmd, ">(")
}

func browserMetaBreak(op string) (first, ok bool) {
	switch op {
	case ";", "&&", "||":
		return true, true
	case "|":
		return false, true
	}
	return false, false
}

func browserMetaStage(words []shWord, first bool) bool {
	args, ok := browserMetaArgs(words)
	if !ok {
		return false
	}
	head, rest := args[0], args[1:]
	if first {
		return head == "ls" || head == "stat"
	}
	switch head {
	case "head", "tail":
		return browserMetaCountFlags(rest, false)
	case "wc":
		return browserMetaCountFlags(rest, true)
	case "rg", "grep":
		return browserMetaSearchFlags(rest)
	}
	return false
}

func browserMetaArgs(words []shWord) ([]string, bool) {
	var args []string
	for _, w := range words {
		t := dequoteShellWord(w.text)
		if w.rop != "" {
			if browserMetaRedirectBad(w, t) {
				return nil, false
			}
			continue
		}
		if w.fd {
			continue
		}
		if browserMetaWordRuns(w, t) {
			return nil, false
		}
		args = append(args, t)
	}
	return args, len(args) > 0
}

func browserMetaRedirectBad(w shWord, t string) bool {
	return strings.Contains(w.rop, "<") || w.glob || strings.ContainsAny(t, "*?[{") ||
		namesBrowserTokenStore(foldPath(strings.ToLower(t)))
}

func browserMetaWordRuns(w shWord, t string) bool {
	return w.subst || w.dollar || w.bslash || t == "-exec" || t == "--exec"
}

func browserMetaCountFlags(rest []string, wc bool) bool {
	for i := 0; i < len(rest); i++ {
		if browserMetaCountFlag(rest[i], wc) {
			continue
		}
		if !wc && browserMetaCountValue(rest, i) {
			i++
			continue
		}
		return false
	}
	return true
}

func browserMetaCountFlag(a string, wc bool) bool {
	if len(a) < 2 || a[0] != '-' {
		return false
	}
	return allDigits(a[1:]) || (wc && strings.Trim(a[1:], "lwcmL") == "")
}

func browserMetaCountValue(rest []string, i int) bool {
	return (rest[i] == "-n" || rest[i] == "-c") && i+1 < len(rest) && allDigits(rest[i+1])
}

func browserMetaSearchFlags(rest []string) bool {
	plain := 0
	for _, a := range rest {
		if len(a) > 1 && a[0] == '-' {
			if strings.Trim(a[1:], "ivcEFwxnoql") != "" {
				return false
			}
			continue
		}
		plain++
	}
	return plain == 1
}

var searchGlobKeys = []string{"glob", "globs", "include", "includes", "file_pattern", "filepattern", "include_pattern", "includepattern"}

func SearchGlobNamesSecret(tool string, input json.RawMessage) bool {
	if len(input) == 0 || !isContentSearchTool(tool) {
		return false
	}
	var m map[string]json.RawMessage
	if json.Unmarshal(input, &m) != nil {
		return false
	}
	for k, raw := range m {
		if !isSearchGlobKey(strings.ToLower(k)) {
			continue
		}
		var v any
		if json.Unmarshal(raw, &v) != nil {
			continue
		}
		if searchGlobValueHits(tool, m, v) {
			return true
		}
	}
	return false
}

func isSearchGlobKey(lk string) bool {
	for _, g := range searchGlobKeys {
		if lk == g {
			return true
		}
	}
	return false
}

func searchGlobHit(tool string, m map[string]json.RawMessage, g string) bool {
	matched, strong := globWordNamesSecretFile(g)
	return matched && (strong || searchPathMayReachDataHome(tool, m))
}

func searchGlobValueHits(tool string, m map[string]json.RawMessage, v any) bool {
	switch x := v.(type) {
	case string:
		return searchGlobHit(tool, m, x)
	case []any:
		for _, e := range x {
			if es, ok := e.(string); ok && searchGlobHit(tool, m, es) {
				return true
			}
		}
	}
	return false
}

func searchPathMayReachDataHome(tool string, m map[string]json.RawMessage) bool {
	found := false
	for _, k := range pathKeys {
		raw, ok := m[k]
		if !ok {
			continue
		}
		var v any
		if json.Unmarshal(raw, &v) != nil {
			return true
		}
		p, isStr := v.(string)
		if !isStr {
			return true
		}
		if p == "" {
			continue
		}
		found = true
		if !isAbsolutePathLike(p) || searchCoversDataHome(tool, p) {
			return true
		}
	}
	return !found
}

func globWordNamesSecretFile(g string) (matched, strong bool) {
	g = strings.ToLower(strings.TrimSpace(foldPath(g)))
	g = strings.TrimPrefix(g, "!")
	alts := []string{g}
	truncated := false
	if strings.IndexByte(g, '{') >= 0 {
		alts, truncated = expandBracesT(g, 0)
	}
	matched = truncated && globWordNamesSecretFileDropped(g)
	for _, alt := range alts {
		m, s := globWordNamesSecretFileAlt(alt)
		matched = matched || m
		strong = strong || s
	}
	return matched, strong
}

func globWordNamesSecretFileDropped(g string) bool {
	_, tame := braceTameTemplate(g)
	return !tame || braceTruncatedMayMatch(g[strings.LastIndexByte(g, '/')+1:], tokenSecretNames)
}

func globWordNamesSecretFileAlt(alt string) (matched, strong bool) {
	last := alt
	if i := strings.LastIndexByte(alt, '/'); i >= 0 {
		last = alt[i+1:]
	}
	for _, name := range tokenSecretNames {
		if ok, err := bashMatch(last, name); err == nil && ok {
			matched = true
			if longestLiteralRun(last) >= 3 {
				strong = true
			}
		}
	}
	return matched, strong
}

func longestLiteralRun(g string) int {
	best, cur := 0, 0
	for i := 0; i < len(g); i++ {
		switch g[i] {
		case '*', '?', '[', ']', '{', '}', ',', '\\':
			cur = 0
		default:
			cur++
			if cur > best {
				best = cur
			}
		}
	}
	return best
}

func ResolveSearchPathFromPayload(tool string, input json.RawMessage, payload []byte) json.RawMessage {
	if len(input) == 0 || !isContentSearchTool(tool) {
		return input
	}
	cwd, ok := searchPayloadCwd(payload)
	if !ok {
		return input
	}
	var m map[string]json.RawMessage
	if json.Unmarshal(input, &m) != nil {
		return input
	}
	key, p, multi := searchInputPath(m)
	if multi {
		return input
	}
	resolved := p
	if p == "" {
		resolved = cwd
	} else if !isAbsolutePathLike(p) {
		resolved = strings.TrimRight(cwd, `/\`) + "/" + p
	}
	if resolved == p || !searchCoversDataHome(tool, resolved) {
		return input
	}
	resolved = path.Clean(strings.ReplaceAll(resolved, `\`, "/"))
	return searchInputWithPath(input, m, key, resolved)
}

func searchPayloadCwd(payload []byte) (string, bool) {
	var top map[string]json.RawMessage
	if json.Unmarshal(payload, &top) != nil {
		return "", false
	}
	var cwd string
	if raw, ok := top["cwd"]; !ok || json.Unmarshal(raw, &cwd) != nil || cwd == "" {
		return "", false
	}
	return cwd, true
}

func searchInputPath(m map[string]json.RawMessage) (key, p string, multi bool) {
	key = "path"
	for _, k := range pathKeys {
		raw, ok := m[k]
		if !ok {
			continue
		}
		var v any
		if json.Unmarshal(raw, &v) != nil {
			continue
		}
		x, isStr := v.(string)
		if !isStr {
			return key, p, true
		}
		if x != "" {
			key, p = k, x
		}
		if p != "" {
			break
		}
	}
	return key, p, false
}

func searchInputWithPath(input json.RawMessage, m map[string]json.RawMessage, key, resolved string) json.RawMessage {
	enc, err := json.Marshal(resolved)
	if err != nil {
		return input
	}
	m[key] = enc
	out, err := json.Marshal(m)
	if err != nil {
		return input
	}
	return out
}

func isAbsolutePathLike(p string) bool {
	if p == "" {
		return false
	}
	switch p[0] {
	case '/', '\\', '~', '$':
		return true
	}
	return len(p) >= 2 && p[1] == ':'
}
