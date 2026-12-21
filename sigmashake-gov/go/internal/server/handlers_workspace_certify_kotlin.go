package server

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

const (
	wscertGradleScanMaxBytes = 256 * 1024
	wscertGradleMaxFiles     = 400
	wscertSpotlessPluginID   = "com.diffplug.spotless"
)

var (
	wscertGradleDeclareOnly = lazyRe(`\bapply\s+false\b|\bapply\s*\(\s*false\s*\)`)
	wscertKtlintStep        = lazyRe(`\bktlint\s*\(`)

	wscertKtOffTokens = lazyValue("wscertKtOffTokens", func() []*regexp.Regexp {
		return []*regexp.Regexp{
			regexp.MustCompile(`(?i)enforce[_.\-]?check`),
			regexp.MustCompile(`(?i)excluded[_.\-]?tasks?(?:[_.\-]?names?)?`),
			regexp.MustCompile(`\bstartParameter\b|\btaskGraph\b`),
			regexp.MustCompile(`(?i)\b(?:set)?actions\b`),
			regexp.MustCompile(`(?i)\b(?:set)?onlyIf\b`),
			regexp.MustCompile(`(?i)\b(?:is|set)?enabled\b`),
			regexp.MustCompile(`(?i)\b(?:set)?dependsOn\b|\btaskDependencies\b`),
			regexp.MustCompile(`(?i)\bexclude\b|\btarget_?exclude\b`),
			regexp.MustCompile(`(?i)ignore(?:lint|format)?failures`),
			regexp.MustCompile(`\bprojectDir\b|\bbuildFileName\b`),
			regexp.MustCompile(`(?m)(?:^|[\s"'(,=])-x(?:[\s"'),]|$)`),
			regexp.MustCompile(`(?i)stop(?:execution|action)exception`),
			regexp.MustCompile(`(?i)\b(?:set)?do(?:first|last)\b`),
			regexp.MustCompile(`(?i)editor[_.\-]?config[_.\-]?(?:override|path)`),
		}
	})
	wscertKtEditorConfigOff = lazyValue("wscertKtEditorConfigOff", func() []*regexp.Regexp {
		return []*regexp.Regexp{
			regexp.MustCompile(`(?i)(?:^|[\r\n])[ \t]*ktlint_[^=:\r\n]*[=:][ \t]*disabled\b`),
			regexp.MustCompile(`(?i)(?:^|[\r\n])[ \t]*(?:ktlint_)?disabled_rules[ \t]*[=:][ \t]*[^\s#;]`),
		}
	})
	wscertKtAllowedTargetExclude = lazyRe(`\btargetExclude\s*\(\s*"\*\*/build/\*\*"\s*\)`)
	wscertApplyFrom              = lazyRe(`\bapply\s*\(?\s*(?:from\s*[=:]|mapOf\b)`)
	wscertIncludeBuildWord       = lazyRe(`\bincludeBuild\b`)
	wscertIncludeBuildLit        = lazyRe(`\bincludeBuild\s*(\()?\s*("[ ]*"|'[ ]*')`)
	wscertIncludeWord            = lazyRe(`\binclude\b`)
	wscertSettingsInclude        = lazyRe(`\binclude\s*(\()?\s*((?:(?:"[ ]*"|'[ ]*')[\s,]*)+)`)
	wscertQuotedString           = lazyRe(`["']([^"'\n]*)["']`)
)

func wscertGradleCopyString(b *strings.Builder, src string, i int, kts, blank bool) int {
	sc, open := newWscertStrScan(b, src, i, kts, blank)
	i += open
	for i < len(src) {
		if end, done := sc.end(i); done {
			return end
		}
		c := src[i]
		if sc.escapeAt(i) {
			sc.emit(c)
			sc.emit(src[i+1])
			i += 2
			continue
		}
		if sc.templateAt(i) {
			b.WriteByte(0)
		}
		sc.emit(c)
		i++
	}
	return i
}

type wscertStrScan struct {
	b      *strings.Builder
	src    string
	q      byte
	triple bool
	esc    bool
	blank  bool
}

func newWscertStrScan(b *strings.Builder, src string, i int, kts, blank bool) (*wscertStrScan, int) {
	n := len(src)
	q := src[i]
	triple := i+2 < n && src[i+1] == q && src[i+2] == q
	open := 1
	if triple {
		open = 3
	}
	b.WriteString(strings.Repeat(string(q), open))
	return &wscertStrScan{b: b, src: src, q: q, triple: triple, esc: !(triple && kts), blank: blank}, open
}

func (sc *wscertStrScan) emit(c byte) {
	if sc.blank && c != '\n' {
		c = ' '
	}
	sc.b.WriteByte(c)
}

func (sc *wscertStrScan) end(i int) (int, bool) {
	src, q := sc.src, sc.q
	c := src[i]
	if sc.triple {
		if c == q && i+2 < len(src) && src[i+1] == q && src[i+2] == q {
			sc.b.WriteString(strings.Repeat(string(q), 3))
			return i + 3, true
		}
		return 0, false
	}
	if c == q {
		sc.b.WriteByte(q)
		return i + 1, true
	}
	if c == '\n' {
		return i, true
	}
	return 0, false
}

func (sc *wscertStrScan) escapeAt(i int) bool {
	return sc.esc && sc.src[i] == '\\' && i+1 < len(sc.src) && sc.src[i+1] != '\n'
}

func (sc *wscertStrScan) templateAt(i int) bool {
	src := sc.src
	return sc.q == '"' && src[i] == '$' && i+1 < len(src) && src[i+1] == '{' && wscertTemplateUnsafe(src, i+2, sc.triple)
}

func wscertTemplateUnsafe(src string, j int, multiline bool) bool {
	depth := 1
	for ; j < len(src); j++ {
		switch src[j] {
		case '"', '\'':
			return true
		case '\n':
			if !multiline {
				return true
			}
		case '{':
			depth++
		case '}':
			depth--
			if depth == 0 {
				return false
			}
		}
	}
	return true
}

func wscertGradleClean(src string, kts, blank bool) string {
	var b strings.Builder
	n := len(src)
	for i := 0; i < n; {
		c := src[i]
		switch {
		case wscertHasPair(src, i, '/', '/'):
			i = wscertSkipLineComment(src, i)
		case wscertHasPair(src, i, '/', '*'):
			i = wscertSkipBlockComment(src, i+2, kts)
			b.WriteByte(' ')
		case c == '"' || c == '\'':
			i = wscertGradleCopyString(&b, src, i, kts, blank)
		default:
			b.WriteByte(c)
			i++
		}
	}
	return b.String()
}

func wscertHasPair(src string, i int, x, y byte) bool {
	return src[i] == x && i+1 < len(src) && src[i+1] == y
}

func wscertSkipLineComment(src string, i int) int {
	for i < len(src) && src[i] != '\n' {
		i++
	}
	return i
}

func wscertSkipBlockComment(src string, i int, kts bool) int {
	depth := 1
	for i < len(src) && depth > 0 {
		switch {
		case wscertHasPair(src, i, '*', '/'):
			depth--
			i += 2
		case kts && wscertHasPair(src, i, '/', '*'):
			depth++
			i += 2
		default:
			i++
		}
	}
	return i
}

type wscertGradleFile struct {
	code   string
	masked string
}

func wscertStripPropertyComments(text string) string {
	lines := strings.Split(text, "\n")
	kept := lines[:0]
	for _, l := range lines {
		t := strings.TrimSpace(l)
		if strings.HasPrefix(t, "#") || strings.HasPrefix(t, "!") {
			continue
		}
		kept = append(kept, l)
	}
	return strings.Join(kept, "\n")
}

func wscertKtLoad(p, raw string) wscertGradleFile {
	ext := strings.ToLower(filepath.Ext(p))
	if ext == ".properties" {
		t := wscertStripPropertyComments(raw)
		return wscertGradleFile{code: t, masked: t}
	}
	kts := ext == ".kts" || ext == ".kt"
	return wscertGradleFile{
		code:   wscertGradleClean(raw, kts, false),
		masked: wscertGradleClean(raw, kts, true),
	}
}

func wscertArgEndsHere(masked string, i int, paren bool) bool {
	for i < len(masked) && (masked[i] == ' ' || masked[i] == '\t') {
		i++
	}
	if paren {
		return i < len(masked) && masked[i] == ')'
	}
	return i >= len(masked) || masked[i] == '\n' || masked[i] == '\r' || masked[i] == ';' || masked[i] == '}'
}

func wscertSettingsModules(dir string, f wscertGradleFile) (mods []string, unsure bool) {
	words := len(wscertIncludeWord().FindAllStringIndex(f.masked, -1))
	locs := wscertSettingsInclude().FindAllStringSubmatchIndex(f.masked, -1)
	if words != len(locs) {
		unsure = true
	}
	for _, loc := range locs {
		args := f.code[loc[4]:loc[5]]
		if wscertIncludeArgsUnsure(f, loc, args) {
			unsure = true
		}
		for _, m := range wscertQuotedString().FindAllStringSubmatch(args, -1) {
			segs, ok := wscertModuleSegments(m[1])
			if !ok {
				unsure = true
				continue
			}
			mods = append(mods, filepath.Join(append([]string{dir}, segs...)...))
		}
	}
	return mods, unsure
}

func wscertIncludeArgsUnsure(f wscertGradleFile, loc []int, args string) bool {
	if loc[2] >= 0 {
		return !wscertArgEndsHere(f.masked, loc[1], true)
	}
	return strings.HasSuffix(strings.TrimRight(args, " \t\r\n"), ",")
}

func wscertModuleSegments(path string) ([]string, bool) {
	var segs []string
	for _, s := range strings.Split(path, ":") {
		if s == "" {
			continue
		}
		if s == "." || s == ".." || strings.ContainsAny(s, `/\$`) {
			return nil, false
		}
		segs = append(segs, s)
	}
	return segs, len(segs) != 0
}

func wscertIncludedBuilds(dir string, f wscertGradleFile) (dirs []string, unsure bool) {
	words := len(wscertIncludeBuildWord().FindAllStringIndex(f.masked, -1))
	lits := wscertIncludeBuildLit().FindAllStringSubmatchIndex(f.masked, -1)
	if words != len(lits) {
		unsure = true
	}
	for _, loc := range lits {
		if !wscertArgEndsHere(f.masked, loc[1], loc[2] >= 0) {
			unsure = true
			continue
		}
		p, ok := wscertIncludedBuildDir(dir, f.code[loc[4]:loc[5]])
		if !ok {
			unsure = true
			continue
		}
		dirs = append(dirs, p)
	}
	return dirs, unsure
}

func wscertIncludedBuildDir(dir, lit string) (string, bool) {
	rel := lit[1 : len(lit)-1]
	if rel == "" || filepath.IsAbs(rel) || strings.HasPrefix(rel, "/") || strings.Contains(rel, "$") {
		return "", false
	}
	p := filepath.Join(dir, filepath.FromSlash(rel))
	r, err := filepath.Rel(dir, p)
	if err != nil || r == "." || r == ".." || strings.HasPrefix(r, ".."+string(filepath.Separator)) {
		return "", false
	}
	return p, true
}

func wscertGradlePluginApplied(code, id string) bool {
	re := regexp.MustCompile(`(?:\bid\s*\(?\s*|\bapply\s*\(?\s*plugin\s*[=:]\s*)["']` +
		regexp.QuoteMeta(id) + `["']([^\n]*)`)
	for _, m := range re.FindAllStringSubmatch(code, -1) {
		if !wscertGradleDeclareOnly().MatchString(m[1]) {
			return true
		}
	}
	return false
}

func wscertGradleBlockSpans(src string, names []string) [][2]int {
	re := regexp.MustCompile(`\b(?:` + strings.Join(names, "|") + `)\s*\{`)
	var spans [][2]int
	for _, loc := range re.FindAllStringIndex(src, -1) {
		start := loc[1]
		depth := 1
		i := start
		for i < len(src) && depth > 0 {
			switch src[i] {
			case '{':
				depth++
			case '}':
				depth--
			}
			i++
		}
		end := i
		if depth == 0 {
			end = i - 1
		}
		spans = append(spans, [2]int{start, end})
	}
	return spans
}

func wscertGradleTopScope(f wscertGradleFile) wscertGradleFile {
	spans := wscertGradleBlockSpans(f.masked, []string{"allprojects", "subprojects"})
	inBody := make([]bool, len(f.masked))
	for _, sp := range spans {
		for i := sp[0]; i < sp[1]; i++ {
			inBody[i] = true
		}
	}
	var code, masked strings.Builder
	for i := 0; i < len(f.masked); i++ {
		if !inBody[i] {
			code.WriteByte(f.code[i])
			masked.WriteByte(f.masked[i])
		}
	}
	return wscertGradleFile{code: code.String(), masked: masked.String()}
}

func wscertSpotlessBlockRunsKtlint(masked string) bool {
	for _, sp := range wscertGradleBlockSpans(masked, []string{"spotless"}) {
		body := masked[sp[0]:sp[1]]
		for _, kp := range wscertGradleBlockSpans(body, []string{"kotlin"}) {
			if wscertKtlintStep().MatchString(body[kp[0]:kp[1]]) {
				return true
			}
		}
	}
	return false
}

func wscertKtTokensRed(f wscertGradleFile, nested bool) bool {
	if strings.IndexByte(f.code, 0) >= 0 || strings.IndexByte(f.masked, 0) >= 0 {
		return true
	}
	code := wscertKtAllowedTargetExclude().ReplaceAllString(f.code, " ")
	for _, re := range wscertKtOffTokens() {
		if re.MatchString(code) {
			return true
		}
	}
	if wscertApplyFrom().MatchString(f.masked) {
		return true
	}
	return nested && wscertIncludeBuildWord().MatchString(f.masked)
}

type wscertKtSource struct {
	file   wscertGradleFile
	nested bool
}

type wscertKtScan struct {
	srcs       []wscertKtSource
	rootBuilds []wscertGradleFile
	count      int
	red        bool
}

func (s *wscertKtScan) lstat(p string) (os.FileInfo, bool) {
	fi, err := os.Lstat(p)
	if err != nil {
		if !os.IsNotExist(err) {
			s.red = true
		}
		return nil, false
	}
	return fi, true
}

func (s *wscertKtScan) readFile(p string, size int64, nested bool) (wscertGradleFile, bool) {
	s.count++
	if s.count > wscertGradleMaxFiles || size > wscertGradleScanMaxBytes {
		s.red = true
		return wscertGradleFile{}, false
	}
	b, err := os.ReadFile(p)
	if err != nil || len(b) > wscertGradleScanMaxBytes {
		s.red = true
		return wscertGradleFile{}, false
	}
	f := wscertKtLoad(p, string(b))
	s.srcs = append(s.srcs, wscertKtSource{file: f, nested: nested})
	return f, true
}

func (s *wscertKtScan) editorConfig(p string, size int64) {
	s.count++
	if s.count > wscertGradleMaxFiles || size > wscertGradleScanMaxBytes {
		s.red = true
		return
	}
	b, err := os.ReadFile(p)
	if err != nil || len(b) > wscertGradleScanMaxBytes {
		s.red = true
		return
	}
	for _, re := range wscertKtEditorConfigOff() {
		if re.Match(b) {
			s.red = true
			return
		}
	}
}

func (s *wscertKtScan) loadEditorConfig(dir string) {
	p := filepath.Join(dir, ".editorconfig")
	fi, ok := s.lstat(p)
	if !ok {
		return
	}
	if !fi.Mode().IsRegular() {
		s.red = true
		return
	}
	s.editorConfig(p, fi.Size())
}

func (s *wscertKtScan) loadRegular(p string, nested bool) (wscertGradleFile, bool) {
	fi, ok := s.lstat(p)
	if !ok {
		return wscertGradleFile{}, false
	}
	if !fi.Mode().IsRegular() {
		s.red = true
		return wscertGradleFile{}, false
	}
	return s.readFile(p, fi.Size(), nested)
}

func (s *wscertKtScan) realDir(root, p string) bool {
	rel, err := filepath.Rel(root, p)
	if err != nil {
		s.red = true
		return false
	}
	cur := root
	found := false
	for _, seg := range strings.Split(rel, string(filepath.Separator)) {
		if seg == "" || seg == "." {
			continue
		}
		cur = filepath.Join(cur, seg)
		fi, ok := s.lstat(cur)
		if !ok {
			return false
		}
		if fi.Mode()&os.ModeSymlink != 0 || !fi.IsDir() {
			s.red = true
			return false
		}
		found = true
	}
	return found
}

func (s *wscertKtScan) walk(d string) {
	entries, err := os.ReadDir(d)
	if err != nil {
		s.red = true
		return
	}
	for _, e := range entries {
		if s.red {
			return
		}
		s.walkEntry(d, e)
	}
}

func (s *wscertKtScan) walkEntry(d string, e os.DirEntry) {
	p := filepath.Join(d, e.Name())
	t := e.Type()
	switch {
	case t&os.ModeSymlink != 0:
		s.red = true
	case t.IsDir():
		if !wscertKtSkipDir(e.Name()) {
			s.walk(p)
		}
	case t.IsRegular():
		s.walkRegular(p, e)
	default:
		s.red = true
	}
}

func wscertKtSkipDir(name string) bool {
	switch name {
	case "build", ".gradle", ".git", "node_modules", ".idea":
		return true
	}
	return false
}

func (s *wscertKtScan) walkRegular(p string, e os.DirEntry) {
	fi, err := e.Info()
	if err != nil {
		s.red = true
		return
	}
	if e.Name() == ".editorconfig" {
		s.editorConfig(p, fi.Size())
		return
	}
	switch strings.ToLower(filepath.Ext(p)) {
	case ".kts", ".kt", ".gradle", ".java", ".groovy", ".properties":
		s.readFile(p, fi.Size(), true)
	default:
		s.count++
		if s.count > wscertGradleMaxFiles {
			s.red = true
		}
	}
}

func wscertKtCollect(dir string) *wscertKtScan {
	s := &wscertKtScan{}
	s.loadRootBuilds(dir)
	if s.red {
		return s
	}
	s.loadRegular(filepath.Join(dir, "gradle.properties"), false)
	s.loadEditorConfig(dir)
	walkDirs := []string{filepath.Join(dir, "buildSrc"), filepath.Join(dir, "build-logic"), filepath.Join(dir, "gradle")}
	modules, builds := s.loadSettings(dir)
	walkDirs = append(walkDirs, builds...)
	s.loadModules(dir, modules)
	s.walkDirs(dir, walkDirs)
	for _, src := range s.srcs {
		if wscertKtTokensRed(src.file, src.nested) {
			s.red = true
			break
		}
	}
	return s
}

func (s *wscertKtScan) loadRootBuilds(dir string) {
	for _, name := range []string{"build.gradle.kts", "build.gradle"} {
		if f, ok := s.loadRegular(filepath.Join(dir, name), false); ok {
			s.rootBuilds = append(s.rootBuilds, f)
		}
	}
	if len(s.rootBuilds) == 0 {
		s.red = true
	}
}

func (s *wscertKtScan) loadSettings(dir string) (modules, builds []string) {
	for _, name := range []string{"settings.gradle.kts", "settings.gradle"} {
		f, ok := s.loadRegular(filepath.Join(dir, name), false)
		if !ok {
			continue
		}
		mods, unsureMods := wscertSettingsModules(dir, f)
		incl, unsureBuilds := wscertIncludedBuilds(dir, f)
		if unsureMods || unsureBuilds {
			s.red = true
		}
		modules = append(modules, mods...)
		builds = append(builds, incl...)
	}
	return modules, builds
}

func (s *wscertKtScan) loadModules(dir string, modules []string) {
	seenModule := map[string]bool{}
	for _, m := range modules {
		if s.red {
			break
		}
		if seenModule[m] {
			continue
		}
		seenModule[m] = true
		if !s.realDir(dir, m) {
			continue
		}
		for _, n := range []string{"build.gradle.kts", "build.gradle", "gradle.properties"} {
			s.loadRegular(filepath.Join(m, n), false)
		}
		s.loadEditorConfig(m)
	}
}

func (s *wscertKtScan) walkDirs(dir string, walkDirs []string) {
	seenWalk := map[string]bool{}
	for _, d := range walkDirs {
		if s.red {
			break
		}
		if seenWalk[d] {
			continue
		}
		seenWalk[d] = true
		if s.realDir(dir, d) {
			s.walk(d)
		}
	}
}

func wscertKotlinFormatter(dir string) string {
	s := wscertKtCollect(dir)
	if s.red {
		return ""
	}
	for _, f := range s.rootBuilds {
		top := wscertGradleTopScope(f)
		if wscertGradlePluginApplied(top.code, wscertSpotlessPluginID) && wscertSpotlessBlockRunsKtlint(top.masked) {
			return "spotless (ktlint)"
		}
	}
	return ""
}
