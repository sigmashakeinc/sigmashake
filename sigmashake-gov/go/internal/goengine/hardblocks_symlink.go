package goengine

import (
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync"
)

const LinkCreateReason = "tamper protect: a link into the ssg state or rules, or over an agent hook config or the ssg binary, is blocked; " +
	"a human can make it in a real terminal"

var hookConfigFiles = []string{
	".claude/settings.json",
	".claude/settings.local.json",
	".codex/hooks.json",
	".codex/config.toml",
	".gemini/settings.json",
	".cursor/hooks.json",
	".windsurf/hooks.json",
	"managed-settings.json",
}

var agentConfigDirs = []string{".claude", ".codex", ".gemini", ".cursor", ".windsurf"}

func namesAgentConfigDir(folded string) bool {
	for _, d := range agentConfigDirs {
		if strings.Contains(folded, d) {
			return true
		}
	}
	return false
}

var bareHookConfigNames = []string{"settings.json", "settings.local.json", "hooks.json", "config.toml", "managed-settings.json"}

const cwdAgentConfig = 4

func hasGlobMeta(s string) bool { return strings.ContainsAny(s, "*?[{") }

func segMayMatch(seg, lit string) bool {
	if !hasGlobMeta(seg) {
		return seg == lit
	}
	alts, truncated := expandBracesT(seg, 0)
	if truncated {
		return true
	}
	for _, alt := range alts {
		if segMayMatchAlt(alt, lit) {
			return true
		}
	}
	return false
}

func segMayMatchAlt(alt, lit string) bool {
	if !strings.ContainsAny(alt, "*?[") {
		return alt == lit
	}
	if strings.HasPrefix(lit, ".") && alt != "" && alt[0] != '.' && alt[0] != '[' {
		return false
	}
	ok, err := path.Match(alt, lit)
	return err != nil || ok
}

func globNamesProtected(name string, protected []string) bool {
	if !hasGlobMeta(name) {
		return false
	}
	segs := strings.Split(name, "/")
	for _, p := range protected {
		psegs := strings.Split(p, "/")
		if len(segs) < len(psegs) {
			continue
		}
		tail := segs[len(segs)-len(psegs):]
		ok := true
		for i := range psegs {
			if !segMayMatch(tail[i], psegs[i]) {
				ok = false
				break
			}
		}
		if ok {
			return true
		}
	}
	return false
}

func hookNameHit(name string) bool {
	for _, f := range hookConfigFiles {
		if strings.Contains(name, f) {
			return true
		}
	}
	for _, d := range agentConfigDirs {
		if dirEnds(name, d) {
			return true
		}
	}
	return false
}

func (c *swCtx) linkNameHit(name string) bool {
	clean := path.Clean(name)
	for _, n := range [2]string{name, clean} {
		if hookNameHit(n) {
			return true
		}
	}
	if c.cwd == cwdAgentConfig {
		for _, b := range bareHookConfigNames {
			if clean == b {
				return true
			}
		}
	}
	return globNamesHookFile(clean) || globNamesProtected(clean, agentConfigDirs)
}

func (c *swCtx) sigmashakeSegment(t string) bool {
	const seg = ".sigmashake"
	if hasGlobMeta(t) && sigmashakeSegmentGlob(t, seg) {
		return true
	}
	return sigmashakeSegmentText(t, seg) || c.sigmashakeSegmentAnchor(t)
}

func sigmashakeSegmentGlob(t, seg string) bool {
	for sg := range strings.SplitSeq(t, "/") {
		if hasGlobMeta(sg) && segMayMatch(sg, seg) {
			return true
		}
	}
	return false
}

func sigmashakeSegmentText(t, seg string) bool {
	for from := 0; from < len(t); {
		j := strings.Index(t[from:], seg)
		if j < 0 {
			break
		}
		j += from
		if sigmashakeSegmentBounds(t, j, j+len(seg)) {
			return true
		}
		from = j + 1
	}
	return false
}

func sigmashakeSegmentBounds(t string, j, end int) bool {
	return (j == 0 || t[j-1] == '/' || t[j-1] == '~' || t[j-1] == ':') && (end == len(t) || t[end] == '/')
}

func (c *swCtx) sigmashakeSegmentAnchor(t string) bool {
	for _, a := range c.anchors {
		if t == a || strings.HasPrefix(t, a+"/") {
			return true
		}
	}
	return false
}

func isLinkVerb(h string, rest []swWord) bool {
	switch h {
	case "ln", "link":
		return true
	case "cp", "gcp":
		return hasFlag(rest, 's', "--symbolic-link") || hasFlag(rest, 'l', "--link")
	}
	return false
}

func psLinkKind(h string, rest []swWord) (link, hard bool) {
	if h != "new-item" && h != "ni" {
		return false, false
	}
	for _, w := range rest {
		t := w.text
		if i := strings.IndexByte(t, ':'); i > 0 && t[0] == '-' {
			t = t[i+1:]
		}
		switch t {
		case "symboliclink", "junction":
			link = true
		case "hardlink":
			link, hard = true, true
		}
	}
	return link, hard
}

func psColonValues(rest []swWord) []string {
	var out []string
	for _, w := range rest {
		t := w.text
		if len(t) > 1 && t[0] == '-' {
			if i := strings.IndexByte(t, ':'); i > 0 && i+1 < len(t) {
				out = append(out, t[i+1:])
			}
		}
	}
	return out
}

func targetDirs(rest []swWord) []string {
	var out []string
	for i, w := range rest {
		t := w.text
		switch {
		case strings.HasPrefix(t, "--target-directory="):
			out = append(out, t[len("--target-directory="):])
		case t == "--target-directory":
			out = targetDirsNext(out, rest, i)
		case len(t) > 1 && t[0] == '-' && t[1] != '-':
			out = targetDirsShort(out, rest, i)
		}
	}
	return out
}

func targetDirsNext(out []string, rest []swWord, i int) []string {
	if i+1 < len(rest) {
		out = append(out, rest[i+1].text)
	}
	return out
}

func targetDirsShort(out []string, rest []swWord, i int) []string {
	t := rest[i].text
	j := strings.IndexByte(t, 't')
	switch {
	case j < 0:
		return out
	case j == len(t)-1:
		return targetDirsNext(out, rest, i)
	}
	return append(out, t[j+1:])
}

func dropValues(ops, values []string) []string {
	out := append([]string(nil), ops...)
	for _, v := range values {
		for i, o := range out {
			if o == v {
				out = append(out[:i], out[i+1:]...)
				break
			}
		}
	}
	return out
}

func linkNames(rest []swWord, ops []string, nameFirst bool) []string {
	names := []string{ops[len(ops)-1]}
	if nameFirst {
		names = []string{ops[0]}
	}
	dirs := targetDirs(rest)
	if len(dirs) == 0 {
		return names
	}
	srcs := dropValues(ops, dirs)
	for _, d := range dirs {
		for _, src := range srcs {
			names = append(names, strings.TrimRight(d, "/")+"/"+path.Base(src))
		}
	}
	return names
}

func (c *swCtx) linkBlocks(h string, rest []swWord, nameFirst bool) bool {
	ops := operands(rest)
	psNew, _ := psLinkKind(h, rest)
	if psNew {
		ops = append(ops, psColonValues(rest)...)
	}
	if len(ops) == 0 {
		return false
	}
	names := ops
	if !psNew {
		names = linkNames(rest, ops, nameFirst)
	}
	if c.linkBlocksHit(names, ops) {
		return true
	}
	srcs := ops
	if !psNew {
		srcs = linkBlocksSources(rest, ops, names)
	}
	return c.linkBlocksSsg(h, rest, srcs, names)
}

func (c *swCtx) linkBlocksHit(names, ops []string) bool {
	for _, n := range names {
		if c.linkNameHit(n) {
			return true
		}
	}
	for _, t := range ops {
		if c.target(t) || c.sigmashakeSegment(t) {
			return true
		}
	}
	return false
}

func linkBlocksSources(rest []swWord, ops, names []string) []string {
	dirs := targetDirs(rest)
	if len(dirs) == 0 {
		return dropValues(ops, names[:1])
	}
	return dropValues(ops, dirs)
}

func (c *swCtx) linkBlocksSsg(h string, rest []swWord, srcs, names []string) bool {
	for _, t := range srcs {
		if !ssgBinarySource(t) {
			continue
		}
		if isHardLink(h, rest) {
			return true
		}
		for _, n := range names {
			c.madeLinks = append(c.madeLinks, path.Clean(n))
		}
		break
	}
	return false
}

func (c *swCtx) throughMadeLink(t string) bool {
	t = path.Clean(t)
	for _, n := range c.madeLinks {
		if t == n || strings.HasPrefix(t, n+"/") {
			return true
		}
	}
	return false
}

func isHardLink(h string, rest []swWord) bool {
	switch h {
	case "link":
		return true
	case "ln":
		return !hasFlag(rest, 's', "--symbolic")
	case "cp", "gcp":
		return hasFlag(rest, 'l', "--link") && !hasFlag(rest, 's', "--symbolic-link")
	case "mklink":
		for _, w := range rest {
			if w.text == "/h" {
				return true
			}
		}
	case "new-item", "ni":
		_, hard := psLinkKind(h, rest)
		return hard
	}
	return false
}

var ssgBinPaths = []string{".local/bin/ssg", "/usr/local/bin/ssg", "/usr/bin/ssg", "/opt/homebrew/bin/ssg"}

var ssgExecutable = sync.OnceValue(func() string {
	exe, err := os.Executable()
	if err != nil {
		return ""
	}
	if real, rerr := filepath.EvalSymlinks(exe); rerr == nil {
		exe = real
	}
	if progBase(foldPath(exe)) != "ssg" {
		return ""
	}
	return foldPath(exe)
})

func ssgBinarySource(t string) bool {
	t = path.Clean(t)
	if exe := ssgExecutable(); exe != "" && (t == exe || t == exe+".exe") {
		return true
	}
	for _, p := range ssgBinPaths {
		if strings.HasSuffix(t, p) || strings.HasSuffix(t, p+".exe") {
			return true
		}
	}
	return false
}

func (c *swCtx) applyCdLinks(ops []string) {
	if len(ops) == 0 {
		return
	}
	d := path.Clean(ops[0])
	for _, n := range agentConfigDirs {
		if dirEnds(d, n) {
			c.cwd = cwdAgentConfig
			return
		}
	}
	if managedSettingsDirHit(d) {
		c.cwd = cwdAgentConfig
		return
	}
	if c.hookCfg && npmSsgBinDirHit(d) {
		c.cwd = cwdNpmBin
	}
}

const ssgBinSentinel = "/.sigmashake/bin/ssg"

var ssgLookupVerbs = []string{"which", "command -v", "type -p"}

func replaceSsgLookup(s string) string {
	if !strings.Contains(s, "ssg") {
		return s
	}
	var b strings.Builder
	last := 0
	for i := 0; i < len(s); i++ {
		open := 0
		switch {
		case s[i] == '`':
			open = 1
		case s[i] == '$' && i+1 < len(s) && s[i+1] == '(':
			open = 2
		default:
			continue
		}
		end, ok := ssgLookupEnd(s, i+open, open == 1)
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

func skipSpaces(s string, i int) int {
	for i < len(s) && (s[i] == ' ' || s[i] == '\t') {
		i++
	}
	return i
}

func skipQuotes(s string, i int) int {
	for i < len(s) && (s[i] == '"' || s[i] == '\'') {
		i++
	}
	return i
}

func ssgLookupEnd(s string, i int, backtick bool) (int, bool) {
	i, ok := ssgLookupVerbEnd(s, skipSpaces(s, i))
	if !ok {
		return 0, false
	}
	i = ssgLookupOptionsEnd(s, i)
	if !strings.HasPrefix(s[i:], "ssg") {
		return 0, false
	}
	i = ssgLookupNameEnd(s, i+len("ssg"))
	closer := byte(')')
	if backtick {
		closer = '`'
	}
	if i < len(s) && s[i] == closer {
		return i + 1, true
	}
	return 0, false
}

func ssgLookupVerbEnd(s string, i int) (int, bool) {
	for _, v := range ssgLookupVerbs {
		if strings.HasPrefix(s[i:], v) {
			j := skipSpaces(s, i+len(v))
			return j, j != i+len(v)
		}
	}
	return 0, false
}

func ssgLookupOptionsEnd(s string, i int) int {
	for i < len(s) && s[i] == '-' {
		for i < len(s) && s[i] != ' ' && s[i] != '\t' {
			i++
		}
		i = skipSpaces(s, i)
	}
	return skipQuotes(s, i)
}

func ssgLookupNameEnd(s string, i int) int {
	if strings.HasPrefix(s[i:], "-hook-fast") {
		i += len("-hook-fast")
	}
	if strings.HasPrefix(s[i:], ".exe") {
		i += len(".exe")
	}
	return skipSpaces(s, skipQuotes(s, i))
}

func mayNameLink(folded string) bool {
	return namesAgentConfigDir(folded) || strings.Contains(folded, ".sigmashake") || os.Getenv("SIGMASHAKE_HOME") != "" ||
		mayNameLinkSsg(folded) ||
		(hasGlobMeta(folded) && mayNameLinkVerb(folded)) ||
		mayNameLinkPsGlobLookup(folded)
}

func mayNameLinkSsg(folded string) bool {
	return strings.Contains(folded, "ssg") &&
		(strings.Contains(folded, "$(") || strings.Contains(folded, "`") || mayNameLinkVerb(folded) || mayNameLinkPsLookup(folded))
}

func mayNameLinkPsLookup(folded string) bool {
	return strings.Contains(folded, "get-command") || strings.Contains(folded, "gcm") || strings.Contains(folded, "where")
}

func mayNameLinkVerb(folded string) bool {
	return strings.Contains(folded, "ln ") || strings.Contains(folded, "link") || strings.Contains(folded, "cp ") ||
		strings.Contains(folded, "junction")
}

func unescapePosix(s string) string {
	if !strings.Contains(s, "\\") {
		return s
	}
	b := make([]byte, 0, len(s))
	var q byte
	for i := 0; i < len(s); i++ {
		var c byte
		c, i, q = unescapePosixStep(s, i, q)
		b = append(b, c)
	}
	return string(b)
}

func unescapePosixStep(s string, i int, q byte) (byte, int, byte) {
	c := s[i]
	switch {
	case q == '\'':
		if c == '\'' {
			q = 0
		}
	case unescapePosixEscape(s, i, q):
		i++
		c = s[i]
	case c == '\'' && q == 0, c == '"':
		q = unescapePosixQuote(q, c)
	}
	return c, i, q
}

func unescapePosixEscape(s string, i int, q byte) bool {
	return s[i] == '\\' && i+1 < len(s) && (q == 0 || strings.IndexByte("$`\"\\", s[i+1]) >= 0)
}

func unescapePosixQuote(q, c byte) byte {
	if q == 0 {
		return c
	}
	if q == c {
		return 0
	}
	return q
}

func shellForms(tool, cmd string) []string {
	forms := []string{foldPath(cmd)}
	if posixShellTool(tool) {
		if u := unescapePosix(cmd); u != cmd {
			forms = append(forms, foldPath(u))
		}
		if j := dropLineContinuations(cmd); j != cmd {
			forms = append(forms, foldPath(j))
		}
	}
	return forms
}

func linkBlocksCall(tool, cmd string) (blocked, link bool) {
	if !isShellTool(tool) {
		return false, false
	}
	for _, fc := range shellForms(tool, cmd) {
		if !mayNameLink(stripQuotes(fc)) {
			continue
		}
		c := newSwCtx(stateWriteNames)
		c.plainQuotes = plainQuotes(cmd)
		c.links = true
		if c.shellHit(fc) {
			return true, c.link
		}
	}
	return false, false
}

func linkReason(tool, cmd string) string {
	blocked, link := linkBlocksCall(tool, cmd)
	switch {
	case !blocked:
		return ""
	case link:
		return LinkCreateReason
	}
	return StateWriteReason
}
