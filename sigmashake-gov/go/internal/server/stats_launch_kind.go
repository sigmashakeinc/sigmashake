package server

import (
	"encoding/json"
	"strings"

	"github.com/sigmashakeinc/ssg-go/internal/goengine"
)

const (
	statsLaunchPushMain = "push_main"
	statsLaunchPublish  = "publish"
	statsLaunchTest     = "test"
	statsLaunchBuild    = "build"
)

const LaunchKindTest = statsLaunchTest

func LaunchKindOf(tool, rawInput string) string { return statsLaunchKind(tool, rawInput) }

const statsLaunchMaxInput = 32 * 1024

const statsLaunchMaxDepth = 2

func statsLaunchKind(tool, rawInput string) string {
	if !goengine.IsShellTool(tool) {
		return ""
	}
	if len(rawInput) == 0 || len(rawInput) > statsLaunchMaxInput {
		return ""
	}
	if !statsLaunchMayMatch(rawInput) {
		return ""
	}
	var obj map[string]any
	if err := json.Unmarshal([]byte(rawInput), &obj); err != nil {
		return ""
	}
	cmd := statsLaunchCommandText(obj)
	if cmd == "" {
		return ""
	}
	return statsLaunchClassify(cmd, 0)
}

func statsLaunchMayMatch(s string) bool {
	for _, w := range [...]string{"push", "publish", "deploy", "release", "test",
		"cover", "jest", "e2e", "build", "tsc"} {
		if strings.Contains(s, w) {
			return true
		}
	}
	return false
}

func statsLaunchCommandText(obj map[string]any) string {
	for _, key := range []string{"command", "cmd"} {
		if text, done := statsLaunchCommandValue(obj[key]); done {
			return text
		}
	}
	return ""
}

func statsLaunchCommandValue(v any) (text string, done bool) {
	switch v := v.(type) {
	case string:
		return v, strings.TrimSpace(v) != ""
	case []any:
		return statsLaunchArgvText(v)
	}
	return "", false
}

func statsLaunchArgvText(argv []any) (text string, done bool) {
	parts := make([]string, 0, len(argv))
	for _, p := range argv {
		s, ok := p.(string)
		if !ok {
			return "", true
		}
		parts = append(parts, shQuoteWord(s))
	}
	if len(parts) == 0 {
		return "", false
	}
	return strings.Join(parts, " "), true
}

func shQuoteWord(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

func statsLaunchClassify(cmd string, depth int) string {
	best := ""
	for _, seg := range shSplitSegments(cmd) {
		seg = shDropLeadingNoise(seg)
		if len(seg) == 0 || !shLeadingAllowed(seg[0].s) {
			continue
		}
		k := statsLaunchClassifySegment(seg, depth)
		if k == statsLaunchPushMain {
			return k
		}
		best = statsLaunchHigher(best, k)
	}
	return best
}

func statsLaunchRank(kind string) int {
	switch kind {
	case statsLaunchPushMain:
		return 4
	case statsLaunchPublish:
		return 3
	case statsLaunchTest:
		return 2
	case statsLaunchBuild:
		return 1
	}
	return 0
}

func statsLaunchHigher(a, b string) string {
	if statsLaunchRank(b) > statsLaunchRank(a) {
		return b
	}
	return a
}

func shSegmentKind(seg []shTok) string {
	switch {
	case shSegmentPushesMain(seg):
		return statsLaunchPushMain
	case shSegmentPublishes(seg):
		return statsLaunchPublish
	case shSegmentRunsTests(seg):
		return statsLaunchTest
	case shSegmentBuilds(seg):
		return statsLaunchBuild
	}
	return ""
}

func statsLaunchClassifySegment(seg []shTok, depth int) string {
	nested := ""
	if depth < statsLaunchMaxDepth {
		nested = statsLaunchClassifyNested(seg, depth)
	}
	return statsLaunchHigher(nested, shSegmentKind(seg))
}

func statsLaunchClassifyNested(seg []shTok, depth int) string {
	found := ""
	for i := 0; i+2 < len(seg); i++ {
		if !shIsShell(seg[i].s) || !shIsDashC(seg[i+1].s) {
			continue
		}
		k := statsLaunchClassify(seg[i+2].s, depth+1)
		if k == statsLaunchPushMain {
			return k
		}
		found = statsLaunchHigher(found, k)
	}
	return found
}

type shTok struct {
	s      string
	quoted bool
}

type shScanner struct {
	cmd         string
	i           int
	segs        [][]shTok
	seg         []shTok
	cur         strings.Builder
	has         bool
	quoted      bool
	heredocs    []string
	heredocNext bool
}

var shScanTable = [256]func(*shScanner){
	'\\': (*shScanner).escape,
	'\'': (*shScanner).singleQuote,
	'"':  (*shScanner).doubleQuote,
	'$':  (*shScanner).dollar,
	'`':  (*shScanner).backtick,
	' ':  (*shScanner).flushTok,
	'\t': (*shScanner).flushTok,
	'\r': (*shScanner).flushTok,
	'#':  (*shScanner).hash,
	'\n': (*shScanner).newline,
	';':  (*shScanner).flushSeg,
	'|':  (*shScanner).flushSeg,
	'(':  (*shScanner).flushSeg,
	')':  (*shScanner).flushSeg,
	'&':  (*shScanner).ampersand,
}

func shSplitSegments(cmd string) [][]shTok {
	s := shScanner{cmd: cmd}
	for ; s.i < len(cmd); s.i++ {
		s.step()
	}
	s.flushSeg()
	return s.segs
}

func (s *shScanner) step() {
	if f := shScanTable[s.cmd[s.i]]; f != nil {
		f(s)
		return
	}
	s.literal()
}

func (s *shScanner) literal() {
	s.cur.WriteByte(s.cmd[s.i])
	s.has = true
}

func (s *shScanner) mark() {
	s.has, s.quoted = true, true
}

func (s *shScanner) flushTok() {
	if s.has {
		s.addWord(s.cur.String())
	}
	s.cur.Reset()
	s.has = false
	s.quoted = false
}

func (s *shScanner) addWord(word string) {
	switch {
	case s.heredocNext:
		s.heredocs = append(s.heredocs, word)
		s.heredocNext = false
	case shIsHeredocOp(word):
		s.startHeredoc(word)
	default:
		s.seg = append(s.seg, shTok{s: word, quoted: s.quoted})
	}
}

func (s *shScanner) startHeredoc(word string) {
	op := strings.TrimLeft(strings.TrimLeft(word, "0123456789")[2:], "-")
	if op == "" {
		s.heredocNext = true
		return
	}
	s.heredocs = append(s.heredocs, op)
}

func (s *shScanner) flushSeg() {
	s.flushTok()
	if len(s.seg) > 0 {
		s.segs = append(s.segs, shStripRedirects(s.seg))
	}
	s.seg = nil
}

func (s *shScanner) escape() {
	if s.i+1 >= len(s.cmd) {
		return
	}
	s.i++
	if s.cmd[s.i] == '\n' {
		return
	}
	s.cur.WriteByte(s.cmd[s.i])
	s.mark()
}

func (s *shScanner) singleQuote() {
	s.mark()
	rest := s.cmd[s.i+1:]
	end := strings.IndexByte(rest, '\'')
	if end < 0 {
		s.cur.WriteString(rest)
		s.i = len(s.cmd)
		return
	}
	s.cur.WriteString(rest[:end])
	s.i += end + 1
}

func (s *shScanner) doubleQuote() {
	s.mark()
	s.i++
	for s.i < len(s.cmd) && s.cmd[s.i] != '"' {
		s.doubleQuotedByte()
	}
}

func (s *shScanner) doubleQuotedByte() {
	if s.cmd[s.i] == '\\' && s.i+1 < len(s.cmd) && shIsDoubleQuoteEscape(s.cmd[s.i+1]) {
		s.i++
	}
	s.cur.WriteByte(s.cmd[s.i])
	s.i++
}

func shIsDoubleQuoteEscape(c byte) bool {
	return strings.IndexByte("\"\\$`", c) >= 0
}

func (s *shScanner) dollar() {
	if s.i+1 < len(s.cmd) && s.cmd[s.i+1] == '(' {
		s.substitution()
		return
	}
	s.literal()
}

func (s *shScanner) substitution() {
	s.mark()
	depth := 0
	for ; s.i < len(s.cmd); s.i++ {
		c := s.cmd[s.i]
		s.cur.WriteByte(c)
		depth += shParenDelta(c)
		if c == ')' && depth == 0 {
			return
		}
	}
}

func shParenDelta(c byte) int {
	switch c {
	case '(':
		return 1
	case ')':
		return -1
	}
	return 0
}

func (s *shScanner) backtick() {
	s.mark()
	s.cur.WriteByte('`')
	s.i++
	for s.i < len(s.cmd) && s.cmd[s.i] != '`' {
		s.cur.WriteByte(s.cmd[s.i])
		s.i++
	}
	if s.i < len(s.cmd) {
		s.cur.WriteByte('`')
	}
}

func (s *shScanner) hash() {
	if s.has {
		s.literal()
		return
	}
	end := strings.IndexByte(s.cmd[s.i+1:], '\n')
	if end < 0 {
		s.i = len(s.cmd) - 1
		return
	}
	s.i += end
}

func (s *shScanner) newline() {
	s.flushSeg()
	if len(s.heredocs) == 0 {
		return
	}
	s.i = shSkipHeredocBodies(s.cmd, s.i+1, s.heredocs) - 1
	s.heredocs = s.heredocs[:0]
}

func (s *shScanner) ampersand() {
	if s.ampersandIsRedirect() {
		s.literal()
		return
	}
	s.flushSeg()
}

func (s *shScanner) ampersandIsRedirect() bool {
	if !s.has {
		return s.i+1 < len(s.cmd) && s.cmd[s.i+1] == '>'
	}
	w := s.cur.String()
	return len(w) > 0 && (w[len(w)-1] == '>' || w[len(w)-1] == '<')
}

func shIsHeredocOp(w string) bool {
	rest := strings.TrimLeft(w, "0123456789")
	return strings.HasPrefix(rest, "<<") && !strings.HasPrefix(rest, "<<<")
}

func shSkipHeredocBodies(cmd string, from int, delims []string) int {
	n := len(cmd)
	i := from
	for _, d := range delims {
		for i < n {
			end := strings.IndexByte(cmd[i:], '\n')
			var line string
			if end < 0 {
				line = cmd[i:]
				i = n
			} else {
				line = cmd[i : i+end]
				i += end + 1
			}
			if strings.TrimLeft(strings.TrimSuffix(line, "\r"), "\t") == d {
				break
			}
		}
	}
	return i
}

func shStripRedirects(seg []shTok) []shTok {
	out := make([]shTok, 0, len(seg))
	for i := 0; i < len(seg); i++ {
		t := seg[i]
		if !t.quoted {
			rest := strings.TrimLeft(t.s, "0123456789")
			if strings.HasPrefix(rest, ">") || strings.HasPrefix(rest, "<") || strings.HasPrefix(t.s, "&>") {
				if strings.Trim(rest, "<>") == "" {
					i++
				}
				continue
			}
		}
		out = append(out, t)
	}
	return out
}

func shDropLeadingNoise(seg []shTok) []shTok {
	for len(seg) > 0 {
		t := seg[0]
		if !(shIsKeyword(t) || shIsEnvAssign(t.s)) {
			break
		}
		seg = seg[1:]
	}
	return seg
}

func shIsKeyword(t shTok) bool {
	if t.quoted {
		return false
	}
	switch t.s {
	case "{", "}", "!", "then", "do", "else", "if", "while", "until":
		return true
	}
	return false
}

func shIsEnvAssign(s string) bool {
	eq := strings.IndexByte(s, '=')
	if eq <= 0 {
		return false
	}
	for i := 0; i < eq; i++ {
		if !shIsEnvNameByte(s[i], i > 0) {
			return false
		}
	}
	return true
}

func shIsEnvNameByte(c byte, notFirst bool) bool {
	return c == '_' || shIsLetter(c) || (notFirst && shIsDigit(c))
}

func shIsLetter(c byte) bool {
	return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
}

func shIsDigit(c byte) bool {
	return c >= '0' && c <= '9'
}

func shBase(s string) string {
	if i := strings.LastIndexAny(s, `/\`); i >= 0 {
		s = s[i+1:]
	}
	return strings.TrimSuffix(strings.ToLower(s), ".exe")
}

func shLeadingAllowed(first string) bool {
	switch shBase(first) {
	case "git", "gh", "bun", "bunx", "npm", "npx", "pnpm", "wrangler",
		"env", "sudo", "nice", "ionice", "time", "timeout", "nohup", "command",
		"exec", "stdbuf", "board", "sh", "bash", "zsh", "dash",
		"go", "make", "pytest", "vitest", "jest", "mix", "mise", "cargo", "zig",
		"yarn", "python", "python3", "tsc", "vite", "taskset",
		"build-gate.sh", "power-gated.sh", "go-gate-shim.sh",
		"docker-build-gate.sh", "docker-go-test.sh":
		return true
	}
	return false
}

func shIsShell(s string) bool {
	switch shBase(s) {
	case "sh", "bash", "zsh", "dash":
		return true
	}
	return false
}

func shIsDashC(s string) bool {
	if len(s) < 2 || s[0] != '-' || s[1] == '-' {
		return false
	}
	return strings.Contains(s[1:], "c")
}

func shGitGlobalOptWithValue(s string) bool {
	switch s {
	case "-C", "-c", "--git-dir", "--work-tree", "--namespace", "--exec-path", "--super-prefix":
		return true
	}
	return false
}

func shSegmentPushesMain(seg []shTok) bool {
	for i, t := range seg {
		if shBase(t.s) != "git" {
			continue
		}
		j := i + 1
		for j < len(seg) && strings.HasPrefix(seg[j].s, "-") {
			if shGitGlobalOptWithValue(seg[j].s) {
				j++
			}
			j++
		}
		if j < len(seg) && seg[j].s == "push" && shPushArgsTargetMain(seg[j+1:]) {
			return true
		}
	}
	return false
}

func shPushArgsTargetMain(args []shTok) bool {
	var pos []string
	endOpts := false
	for k := 0; k < len(args); k++ {
		t := args[k].s
		switch {
		case endOpts || shIsPushPositional(t):
			pos = append(pos, t)
		case t == "--":
			endOpts = true
		default:
			skip, abort := shPushOption(t)
			if abort {
				return false
			}
			k += skip
		}
	}
	return shPushPositionalsHitMain(pos)
}

func shIsPushPositional(t string) bool {
	return len(t) < 2 || t[0] != '-'
}

func shPushOption(t string) (skip int, abort bool) {
	if strings.HasPrefix(t, "--") {
		return shPushLongOption(t)
	}
	return shPushShortCluster(t)
}

func shDryRunOn(hasVal bool, val string) bool {
	return !hasVal || (val != "false" && val != "0")
}

func shPushLongOption(t string) (skip int, abort bool) {
	name, val, hasVal := strings.Cut(t, "=")
	switch name {
	case "--dry-run":
		return 0, shDryRunOn(hasVal, val)
	case "--delete", "--mirror":
		return 0, true
	case "--repo", "--receive-pack", "--exec", "--push-option":
		if !hasVal {
			return 1, false
		}
	}
	return 0, false
}

func shPushShortCluster(t string) (skip int, abort bool) {
	for ci := 1; ci < len(t); ci++ {
		switch t[ci] {
		case 'n', 'd':
			return 0, true
		case 'o':
			if ci == len(t)-1 {
				return 1, false
			}
			return 0, false
		}
	}
	return 0, false
}

func shPushPositionalsHitMain(pos []string) bool {
	if len(pos) < 2 || pos[0] != "origin" {
		return false
	}
	for _, r := range pos[1:] {
		if shRefspecIsMain(r) {
			return true
		}
	}
	return false
}

func shRefspecIsMain(r string) bool {
	r = strings.TrimPrefix(r, "+")
	if i := strings.LastIndexByte(r, ':'); i >= 0 {
		if i == 0 {
			return false
		}
		r = r[i+1:]
	}
	return r == "main" || r == "refs/heads/main"
}

func shNextNonOpt(seg []shTok, from int) int {
	for i := from; i < len(seg); i++ {
		if !strings.HasPrefix(seg[i].s, "-") {
			return i
		}
	}
	return -1
}

func shSegmentPublishes(seg []shTok) bool {
	if shSegmentDryRun(seg) {
		return false
	}
	for i := range seg {
		if shPublishAt(seg, i) {
			return true
		}
	}
	return false
}

func shSegmentDryRun(seg []shTok) bool {
	for _, t := range seg {
		if name, val, hasVal := strings.Cut(t.s, "="); name == "--dry-run" && shDryRunOn(hasVal, val) {
			return true
		}
	}
	return false
}

func shPublishAt(seg []shTok, i int) bool {
	base := shBase(seg[i].s)
	switch base {
	case "pnpm", "npm", "bun":
		return shPackagePublishAt(seg, i, base == "bun")
	case "gh":
		return shReleaseCreateAt(seg, i)
	case "wrangler":
		return shWranglerPublishAt(seg, i)
	}
	return false
}

func shPackagePublishAt(seg []shTok, i int, isBun bool) bool {
	j := shNextNonOpt(seg, i+1)
	if j < 0 {
		return false
	}
	switch seg[j].s {
	case "publish":
		return true
	case "run":
		if !isBun {
			return false
		}
		k := shNextNonOpt(seg, j+1)
		return k >= 0 && shIsPublishScript(seg[k].s)
	}
	return false
}

func shReleaseCreateAt(seg []shTok, i int) bool {
	j := shNextNonOpt(seg, i+1)
	if j < 0 || seg[j].s != "release" {
		return false
	}
	k := shNextNonOpt(seg, j+1)
	return k >= 0 && seg[k].s == "create"
}

func shWranglerPublishAt(seg []shTok, i int) bool {
	j := shNextNonOpt(seg, i+1)
	return j >= 0 && (seg[j].s == "deploy" || seg[j].s == "publish")
}

func shIsPublishScript(s string) bool {
	if s == "publish" {
		return true
	}
	if strings.HasPrefix(s, "release:") && len(s) > len("release:") {
		return true
	}
	return (strings.HasSuffix(s, ":deploy") && len(s) > len(":deploy")) ||
		(strings.HasSuffix(s, ":publish") && len(s) > len(":publish"))
}

func shWordAt(seg []shTok, j int) string {
	if j < 0 || j >= len(seg) {
		return ""
	}
	return seg[j].s
}

func shSubWord(seg []shTok, i int) string {
	for j := i + 1; j < len(seg); j++ {
		if s := seg[j].s; !strings.HasPrefix(s, "-") && !strings.HasPrefix(s, "+") {
			return s
		}
	}
	return ""
}

func shHasWord(seg []shTok, words ...string) bool {
	for _, t := range seg {
		for _, w := range words {
			if t.s == w {
				return true
			}
		}
	}
	return false
}

func shHasInstallVerb(seg []shTok) bool {
	for i, t := range seg {
		if shIsPackageManager(t.s) && shInstallVerbAfter(seg, i) {
			return true
		}
	}
	return false
}

func shIsPackageManager(s string) bool {
	switch shBase(s) {
	case "npm", "pnpm", "yarn", "bun", "bunx", "npx":
		return true
	}
	return false
}

func shInstallVerbAfter(seg []shTok, i int) bool {
	for _, t := range seg[i+1:] {
		switch t.s {
		case "install", "i", "add", "remove", "uninstall", "update", "upgrade",
			"info", "view", "why", "link":
			return true
		case "vitest", "jest", "pytest", "tsc":
			return false
		}
	}
	return false
}

func shSegmentSkipsTestBuild(seg []shTok) bool {
	switch shBase(seg[0].s) {
	case "git", "gh":
		return true
	}
	return shSegmentDryRun(seg) || shHasWord(seg, "--help", "-h")
}

func shSegmentRunsTests(seg []shTok) bool {
	if shSegmentSkipsTestBuild(seg) {
		return false
	}
	for i := range seg {
		if shTestAt(seg, i) {
			return true
		}
	}
	return false
}

func shSegmentBuilds(seg []shTok) bool {
	if shSegmentSkipsTestBuild(seg) {
		return false
	}
	for i := range seg {
		if shBuildAt(seg, i) {
			return true
		}
	}
	return false
}

func shIsGateScript(s string) bool {
	return s == "gate" || strings.HasPrefix(s, "gate:")
}

func shIsTestScript(s string) bool {
	if shIsGateScript(s) {
		return false
	}
	return s == "test" || s == "cover" || strings.HasPrefix(s, "test:") ||
		strings.HasPrefix(s, "coverage") || strings.HasSuffix(s, ":test") ||
		strings.HasSuffix(s, ":cover") || shBase(s) == "test-isolated.ts"
}

func shIsBuildScript(s string) bool {
	if shIsGateScript(s) {
		return false
	}
	return s == "build" || strings.HasPrefix(s, "build:") || strings.HasSuffix(s, ":build")
}

func shPkgScript(seg []shTok, i int) (script string, viaRun bool) {
	j := shNextNonOpt(seg, i+1)
	if j < 0 {
		return "", false
	}
	if seg[j].s != "run" {
		return seg[j].s, false
	}
	if k := shNextNonOpt(seg, j+1); k >= 0 {
		return seg[k].s, true
	}
	return "", true
}

func shGoSub(seg []shTok, i int) (sub string, argsFrom int) {
	j := i + 1
	if shWordAt(seg, j) == "-C" {
		j += 2
	}
	return shWordAt(seg, j), j + 1
}

func shTestAt(seg []shTok, i int) bool {
	switch shBase(seg[i].s) {
	case "go":
		sub, from := shGoSub(seg, i)
		return sub == "test" && from <= len(seg) && !shGoTestExcluded(seg[from:])
	case "bun", "npm", "pnpm", "yarn":
		return shPkgTestAt(seg, i)
	case "vitest", "jest", "pytest":
		return !shHasInstallVerb(seg)
	case "python", "python3":
		return shWordAt(seg, i+1) == "-m" && shWordAt(seg, i+2) == "pytest"
	}
	return shTestAtOther(seg, i)
}

func shPkgTestAt(seg []shTok, i int) bool {
	script, viaRun := shPkgScript(seg, i)
	switch {
	case !viaRun:
		return script == "test"
	case shBase(seg[i].s) == "bun":
		return shIsTestScript(script)
	}
	return script == "test" || strings.HasPrefix(script, "test:")
}

func shGoTestExcluded(args []shTok) bool {
	for _, t := range args {
		if t.s == "-c" || t.s == "-list" || strings.HasPrefix(t.s, "-list=") {
			return true
		}
	}
	return false
}

func shTestAtOther(seg []shTok, i int) bool {
	switch shBase(seg[i].s) {
	case "cargo":
		sub := shSubWord(seg, i)
		return sub == "test" || (sub == "nextest" && shHasWord(seg[i+1:], "run"))
	case "mix":
		return shSubWord(seg, i) == "test"
	case "make":
		return shMakeHasTarget(seg[i+1:], shIsMakeTestTarget)
	case "docker-go-test.sh":
		sub := shSubWord(seg, i)
		return sub != "" && sub != "list"
	}
	return false
}

func shIsMakeTestTarget(s string) bool {
	return s == "test" || s == "cover" || s == "e2e" || strings.HasPrefix(s, "cover-")
}

func shMakeOptWithValue(s string) bool {
	switch s {
	case "-C", "-f", "-I", "-o", "-W", "--directory", "--file", "--include-dir":
		return true
	}
	return false
}

func shMakeHasTarget(args []shTok, is func(string) bool) bool {
	for i := 0; i < len(args); i++ {
		s := args[i].s
		switch {
		case shMakeOptWithValue(s):
			i++
		case strings.HasPrefix(s, "-") || strings.Contains(s, "="):
		case is(s):
			return true
		}
	}
	return false
}

func shGoBuildAt(seg []shTok, i int) bool {
	sub, from := shGoSub(seg, i)
	return sub == "build" && from <= len(seg) && !shHasWord(seg[from:], "-n")
}

func shBuildAt(seg []shTok, i int) bool {
	switch shBase(seg[i].s) {
	case "go":
		return shGoBuildAt(seg, i)
	case "bun", "npm", "pnpm", "yarn":
		script, viaRun := shPkgScript(seg, i)
		return viaRun && shIsBuildScript(script)
	case "tsc":
		return !shHasInstallVerb(seg) && !shHasWord(seg, "--version", "-v")
	case "cargo", "zig", "vite":
		return shSubWord(seg, i) == "build"
	case "make":
		return shMakeHasTarget(seg[i+1:], func(s string) bool { return s == "build" })
	}
	return false
}
