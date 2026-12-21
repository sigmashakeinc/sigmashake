package goengine

import (
	"errors"
	"io/fs"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
)

const (
	maxSymlinkHops    = 40
	maxPathCandidates = 4096
)

const SymlinkUnresolvableReason = "tamper protect: a path of this call cannot be resolved through symlinks"

var (
	errSymlinkLoop      = errors.New("too many levels of symbolic links")
	errTooManyPathWords = errors.New("too many path words in one command")
)

type lstatResult struct {
	mode os.FileMode
	err  error
}

type pathResolver struct {
	cache     map[string]lstatResult
	hops      int
	noCdTrack bool
}

func (r *pathResolver) lstat(p string) lstatResult {
	if v, ok := r.cache[p]; ok {
		return v
	}
	if r.cache == nil {
		r.cache = make(map[string]lstatResult)
	}
	fi, err := os.Lstat(p)
	v := lstatResult{err: err}
	if err == nil {
		v.mode = fi.Mode()
	}
	r.cache[p] = v
	return v
}

func isMissing(err error) bool {
	return errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR)
}

func nameTooLong(err error) bool {
	return errors.Is(err, syscall.ENAMETOOLONG) || errors.Is(err, syscall.EINVAL) || windowsBadName(err)
}

func windowsBadName(err error) bool {
	if runtime.GOOS != "windows" {
		return false
	}
	for _, e := range [...]syscall.Errno{123, 161, 206} {
		if errors.Is(err, e) {
			return true
		}
	}
	return false
}

func remoteVolumePath(p string) bool {
	host, ok := uncHost(p)
	return ok && !uncHostIsLocal(host)
}

func uncHost(p string) (host string, ok bool) {
	if len(p) < 3 || !isPathSepByte(p[0]) || !isPathSepByte(p[1]) {
		return "", false
	}
	rest := p[2:]
	if len(rest) >= 2 && (rest[0] == '?' || rest[0] == '.') && isPathSepByte(rest[1]) {
		return uncDeviceHost(rest)
	}
	if isPathSepByte(rest[0]) {
		return "", false
	}
	return uncHostName(rest), true
}

func uncDeviceHost(rest string) (host string, ok bool) {
	if len(rest) >= 6 && strings.EqualFold(rest[2:5], "UNC") && isPathSepByte(rest[5]) {
		return uncHostName(rest[6:]), true
	}
	return "", false
}

func uncHostName(s string) string {
	if i := strings.IndexFunc(s, func(r rune) bool { return r < 128 && isPathSepByte(byte(r)) }); i >= 0 {
		return s[:i]
	}
	return s
}

func uncHostIsLocal(host string) bool {
	h := strings.ToLower(strings.Trim(strings.TrimSuffix(host, "."), "[]"))
	if h == "" {
		return host == "."
	}
	if h == "localhost" || h == "localhost.localdomain" {
		return true
	}
	if ip := uncHostIP(h); ip != nil && (ip.IsLoopback() || ip.IsUnspecified() || ownAddress(ip)) {
		return true
	}
	return ownComputerName(h)
}

func uncHostIP(h string) net.IP {
	if name, ok := strings.CutSuffix(h, ".ipv6-literal.net"); ok {
		addr := strings.ReplaceAll(name, "-", ":")
		if i := strings.IndexByte(addr, 's'); i >= 0 {
			addr = addr[:i]
		}
		return net.ParseIP(addr)
	}
	if ip := net.ParseIP(h); ip != nil {
		return ip
	}
	return legacyIPv4(h)
}

func legacyIPv4(h string) net.IP {
	parts := strings.Split(h, ".")
	if len(parts) > 4 {
		return nil
	}
	var addr uint64
	for i, p := range parts {
		v, ok := legacyIPv4Part(p)
		if !ok {
			return nil
		}
		if i < len(parts)-1 {
			if v > 255 {
				return nil
			}
			addr = addr<<8 | v
			continue
		}
		bits := 8 * uint(4-i)
		if v >= 1<<bits {
			return nil
		}
		addr = addr<<bits | v
	}
	return net.IPv4(byte(addr>>24), byte(addr>>16), byte(addr>>8), byte(addr))
}

func legacyIPv4Part(p string) (uint64, bool) {
	base := 10
	digits := p
	switch {
	case len(p) > 2 && (p[:2] == "0x" || p[:2] == "0X"):
		base, digits = 16, p[2:]
	case len(p) > 1 && p[0] == '0':
		base, digits = 8, p[1:]
	}
	for i := 0; i < len(digits); i++ {
		if !legacyDigit(digits[i], base) {
			return 0, false
		}
	}
	v, err := strconv.ParseUint(digits, base, 32)
	return v, err == nil
}

func legacyDigit(c byte, base int) bool {
	if c >= '0' && c <= '9' {
		return true
	}
	lower := c | 0x20
	return base == 16 && lower >= 'a' && lower <= 'f'
}

func ownAddress(ip net.IP) bool {
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		return false
	}
	for _, a := range addrs {
		if n, ok := a.(*net.IPNet); ok && n.IP.Equal(ip) {
			return true
		}
	}
	return false
}

func ownComputerName(h string) bool {
	if name, err := os.Hostname(); err == nil && name != "" && sameComputerName(name, h) {
		return true
	}
	name := os.Getenv("COMPUTERNAME")
	return name != "" && sameComputerName(name, h)
}

func sameComputerName(name, h string) bool {
	h = strings.TrimSuffix(h, ".")
	if strings.EqualFold(name, h) {
		return true
	}
	short, _, dotted := strings.Cut(name, ".")
	return dotted && h != "" && !strings.Contains(h, ".") && strings.EqualFold(short, h)
}

func isSep(r rune) bool { return r < 128 && os.IsPathSeparator(uint8(r)) }

func (r *pathResolver) resolve(p string) (string, error) {
	if runtime.GOOS == "windows" && remoteVolumePath(p) {
		return filepath.Clean(p), nil
	}
	w := resolveWalk{vol: filepath.VolumeName(p)}
	defer func() { r.hops = w.hops }()
	w.out = w.vol + string(filepath.Separator)
	w.comps = strings.FieldsFunc(p[len(w.vol):], isSep)
	for len(w.comps) > 0 {
		c := w.comps[0]
		w.comps = w.comps[1:]
		switch c {
		case ".":
			continue
		case "..":
			w.out = filepath.Dir(w.out)
			continue
		}
		if res, done, err := r.resolveStep(&w, c); done {
			return res, err
		}
	}
	return w.out, nil
}

type resolveWalk struct {
	vol   string
	out   string
	comps []string
	hops  int
}

func (r *pathResolver) resolveStep(w *resolveWalk, c string) (string, bool, error) {
	next := filepath.Join(w.out, c)
	st := r.lstat(next)
	switch {
	case st.err != nil:
		if !isMissing(st.err) {
			return "", true, st.err
		}
		return filepath.Join(append([]string{next}, w.comps...)...), true, nil
	case st.mode&(os.ModeSymlink|os.ModeIrregular) != 0:
		if err := w.follow(next); err != nil {
			return "", true, err
		}
	default:
		w.out = next
	}
	return "", false, nil
}

func (w *resolveWalk) follow(next string) error {
	w.hops++
	if w.hops > maxSymlinkHops {
		return errSymlinkLoop
	}
	tgt, err := os.Readlink(next)
	if err != nil {
		return err
	}
	if v := filepath.VolumeName(tgt); v != "" {
		w.vol = v
		w.out = w.vol + string(filepath.Separator)
		tgt = tgt[len(v):]
	}
	if tgt != "" && isSep(rune(tgt[0])) {
		w.out = w.vol + string(filepath.Separator)
	}
	w.comps = append(strings.FieldsFunc(tgt, isSep), w.comps...)
	return nil
}

func absForm(p string) (string, bool) {
	for _, f := range [...]string{"~", "$HOME", "${HOME}"} {
		if p == f || strings.HasPrefix(p, f+"/") {
			home := getHome()
			if home == "" {
				return "", false
			}
			return home + p[len(f):], true
		}
	}
	if filepath.IsAbs(p) {
		return p, true
	}
	return "", false
}

func (r *pathResolver) resolveWord(w string) (resolved string, changed bool, err error) {
	return r.resolveWordAbs(w, absForm)
}

func (r *pathResolver) resolveWordAbs(w string, absOf func(string) (string, bool)) (resolved string, changed bool, err error) {
	abs, ok := absOf(w)
	if !ok {
		return "", false, nil
	}
	res, err := r.resolve(abs)
	if err != nil {
		return "", false, err
	}
	if res == filepath.Clean(abs) {
		return "", false, nil
	}
	return res, true, nil
}

func pathWordEnd(s string, i int) int {
	for i < len(s) {
		switch s[i] {
		case ' ', '\t', '\r', '\n', '"', '\'', '`', ';', '|', '&', '<', '>', '(', ')':
			return i
		}
		i++
	}
	return i
}

func startsPathWord(s string, i int) bool { return startsPathWordForm(s, i, false) }

func startsPathWordForm(s string, i int, homeForms bool) bool {
	if i > 0 {
		switch s[i-1] {
		case ' ', '\t', '\r', '\n', '"', '\'', '`', '=', ';', '|', '&', '<', '>', '(', ':', ',', '{':
		default:
			return false
		}
	}
	switch s[i] {
	case '/':
		return true
	case '~', '$':
		return startsHomeSpelling(s[i:], homeForms)
	case '%':
		return homeForms && startsShellHome(s[i:])
	}
	return runtime.GOOS == "windows" && startsDriveWord(s, i)
}

func startsHomeSpelling(rest string, homeForms bool) bool {
	return strings.HasPrefix(rest, "~/") || strings.HasPrefix(rest, "$HOME/") || strings.HasPrefix(rest, "${HOME}/") ||
		(homeForms && startsShellHome(rest))
}

func startsDriveWord(s string, i int) bool {
	return i+2 < len(s) && isASCIILetter(s[i]) && s[i+1] == ':' && isPathSepByte(s[i+2])
}

func (r *pathResolver) resolveShellPaths(s, cwd string) ([]string, error) {
	withRel := cwd != "" || mayChangeDir(s)
	out, err := r.resolveShellPathsToks(s, cwd, scanShellTokens(s, withRel), nil)
	if err != nil {
		return nil, err
	}
	if hasNewHomeForm(s) {
		return r.resolveShellPathsToks(s, cwd, scanShellTokensHome(s, withRel), out)
	}
	return out, nil
}

func hasNewHomeForm(s string) bool {
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '~', '$', '%':
			if startsPathWordForm(s, i, true) && !startsPathWordForm(s, i, false) {
				return true
			}
		}
	}
	return false
}

func (r *pathResolver) resolveShellPathsToks(s, cwd string, toks []shellTok, out []string) ([]string, error) {
	if len(toks) == 0 {
		return out, nil
	}
	r.trackCd(s, toks)
	dirs, froms, err := r.shellDirsFrom(toks, cwd)
	if err != nil {
		return nil, err
	}
	abs, err := r.resolveShellPathsAbs(toks)
	if err != nil {
		return nil, err
	}
	if v, ok := buildShellVariant(s, toks, abs, nil); ok {
		out = addShellVariant(out, s, v)
	}
	relBudget := 0
	for i, d := range dirs {
		rel, err := r.resolveShellPathsRel(d, froms[i], toks, &relBudget)
		if err != nil {
			return nil, err
		}
		if v, ok := buildShellVariant(s, toks, abs, rel); ok {
			out = addShellVariant(out, s, v)
		}
	}
	return out, nil
}

func (r *pathResolver) trackCd(s string, toks []shellTok) {
	if hasCdOperand(toks) && !r.noCdTrack && cdRunsOncePerOperand(s, toks) {
		markCdOrdinals(toks)
	}
}

func (r *pathResolver) resolveShellPathsAbs(toks []shellTok) (map[string]string, error) {
	abs := make(map[string]string)
	for _, t := range toks {
		if t.kind != tokAbs {
			continue
		}
		if _, ok := abs[t.w]; ok {
			continue
		}
		if len(abs) >= maxPathCandidates {
			return nil, errTooManyPathWords
		}
		rep, err := r.resolveShellPathsWord(t.w)
		if err != nil {
			return nil, err
		}
		abs[t.w] = rep
	}
	return abs, nil
}

func (r *pathResolver) resolveShellPathsWord(w string) (string, error) {
	res, ch, rerr := r.resolveWordAbs(w, absFormShell)
	if rerr != nil && r.fatal(rerr) {
		return "", rerr
	}
	if !ch || rerr != nil {
		return "", nil
	}
	if strings.HasSuffix(w, "/") && !strings.HasSuffix(res, "/") {
		res += "/"
	}
	return res, nil
}

func (r *pathResolver) resolveShellPathsRel(d string, from int, toks []shellTok, budget *int) (map[string]string, error) {
	rel := make(map[string]string)
	zone := protectedZoneDir(d)
	for _, t := range toks {
		if t.kind == tokAbs || (t.cdOrd > 0 && t.cdOrd <= from) {
			continue
		}
		key := relKey(t)
		if _, ok := rel[key]; ok {
			continue
		}
		rep, rerr := r.relativeWord(d, zone, t)
		if rerr != nil {
			return nil, rerr
		}
		if *budget++; *budget > maxPathCandidates {
			return nil, errTooManyPathWords
		}
		rel[key] = rep
	}
	return rel, nil
}

func addShellVariant(out []string, s, v string) []string {
	if v == s {
		return out
	}
	for _, o := range out {
		if o == v {
			return out
		}
	}
	return append(out, v)
}

func mayChangeDir(s string) bool {
	return cdVerbInText(s)
}

func (r *pathResolver) fatal(err error) bool {
	return errors.Is(err, errSymlinkLoop) || (r.hops > 0 && nameTooLong(err))
}

func (r *pathResolver) relativeWord(d string, zone bool, t shellTok) (string, error) {
	var full string
	switch t.kind {
	case tokPwd:
		full = d + relativeWordPwd(t.w)
	default:
		if r.relativeWordSkip(d, zone, t) {
			return "", nil
		}
		full = d + string(filepath.Separator) + t.w
	}
	res, err := r.resolve(full)
	if err != nil {
		if r.fatal(err) {
			return "", err
		}
		return "", nil
	}
	if strings.HasSuffix(t.w, "/") && !strings.HasSuffix(res, "/") {
		res += "/"
	}
	return res, nil
}

func relativeWordPwd(w string) string {
	rest := strings.TrimPrefix(w, "${PWD}")
	if rest == w {
		rest = strings.TrimPrefix(w, "$PWD")
	}
	return rest
}

func (r *pathResolver) relativeWordSkip(d string, zone bool, t shellTok) bool {
	if strings.ContainsAny(t.w, `/\`) || t.w[0] == '.' {
		return false
	}
	if t.isProgram() {
		return true
	}
	if t.redir || zone {
		return false
	}
	return r.lstat(filepath.Join(d, t.w)).err != nil
}

func buildShellVariant(s string, toks []shellTok, abs, rel map[string]string) (string, bool) {
	var b strings.Builder
	last := 0
	changed := false
	for _, t := range toks {
		rep := ""
		if t.kind == tokAbs {
			rep = abs[t.w]
		} else if rel != nil {
			rep = rel[relKey(t)]
		}
		if rep == "" || rep == t.w {
			continue
		}
		b.WriteString(s[last:t.start])
		b.WriteString(shellPathForm(rep))
		last = t.end
		changed = true
	}
	if !changed {
		return "", false
	}
	b.WriteString(s[last:])
	return b.String(), true
}

func shellPathForm(p string) string {
	if runtime.GOOS != "windows" {
		return p
	}
	return msysPathForm(p)
}

func msysPathForm(p string) string {
	if strings.IndexByte(p, '\\') >= 0 {
		p = strings.ReplaceAll(p, `\`, "/")
	}
	if len(p) >= 3 && isASCIILetter(p[0]) && p[1] == ':' && p[2] == '/' {
		return "/" + strings.ToLower(p[:1]) + p[2:]
	}
	return p
}

func (r *pathResolver) shellDirs(toks []shellTok, cwd string) ([]string, error) {
	dirs, _, err := r.shellDirsFrom(toks, cwd)
	return dirs, err
}

func (r *pathResolver) shellDirsFrom(toks []shellTok, cwd string) (dirs []string, from []int, err error) {
	set := shellDirsSet{r: r}
	if cwd != "" {
		if err := set.add(cwd, 0); err != nil {
			return nil, nil, err
		}
	}
	for _, t := range toks {
		if !t.cdOperand {
			continue
		}
		if err := set.addCd(t); err != nil {
			return nil, nil, err
		}
	}
	return set.dirs, set.from, nil
}

func hasCdOperand(toks []shellTok) bool {
	for i := range toks {
		if toks[i].cdOperand {
			return true
		}
	}
	return false
}

func markCdOrdinals(toks []shellTok) {
	n := 0
	for i := range toks {
		if toks[i].cdOperand {
			n++
			toks[i].cdOrd = n
		}
	}
}

func relKey(t shellTok) string {
	key := t.w
	if t.redir {
		key += "\x00r"
	}
	if t.cdOrd > 0 {
		key += "\x00c" + strconv.Itoa(t.cdOrd)
	}
	return key
}

type shellDirsSet struct {
	r    *pathResolver
	dirs []string
	from []int
}

func (s *shellDirsSet) add(p string, from int) error {
	res, err := s.r.resolve(p)
	if err != nil {
		if s.r.fatal(err) {
			return err
		}
		return nil
	}
	for _, d := range s.dirs {
		if d == res {
			return nil
		}
	}
	if len(s.dirs) >= maxShellDirs {
		return errTooManyPathWords
	}
	s.dirs = append(s.dirs, res)
	s.from = append(s.from, from)
	return nil
}

func (s *shellDirsSet) addCd(t shellTok) error {
	switch t.kind {
	case tokAbs:
		if a, ok := absFormShell(t.w); ok {
			return s.add(a, t.cdOrd)
		}
	case tokRel:
		known := append([]string(nil), s.dirs...)
		for _, d := range known {
			if err := s.add(d+string(filepath.Separator)+t.w, t.cdOrd); err != nil {
				return err
			}
		}
	}
	return nil
}

const maxShellDirs = 32

func protectedZoneDir(d string) bool {
	f := foldPath(d)
	segs := strings.Split(strings.TrimRight(f, "/"), "/")
	for _, seg := range segs {
		if seg == ".sigmashake" {
			return true
		}
	}
	last := segs[len(segs)-1]
	for _, n := range agentConfigDirs {
		if last == n {
			return true
		}
	}
	for _, a := range dataHomeAnchors() {
		fa := strings.TrimRight(foldPath(a), "/")
		if f == fa || strings.HasPrefix(f, fa+"/") {
			return true
		}
	}
	return false
}

const (
	tokAbs byte = iota + 1
	tokPwd
	tokRel
)

type shellTok struct {
	start, end int
	w          string
	cdOrd      int
	kind       byte
	redir      bool
	cmdStart   bool
	cdOperand  bool
	prog       byte
}

const (
	progUnset byte = iota
	progYes
	progNo
)

func (t shellTok) isProgram() bool {
	switch t.prog {
	case progYes:
		return true
	case progNo:
		return false
	}
	return t.cmdStart
}

func isCdWord(w string) bool {
	return isCdVerb(w)
}

func boundaryBefore(b byte) bool {
	switch b {
	case ' ', '\t', '\r', '\n', '"', '\'', '`', '=', ';', '|', '&', '<', '>', '(', ':', ',', '{':
		return true
	}
	return false
}

func isWordBreak(b byte) bool {
	switch b {
	case ' ', '\t', '\r', '\n', '"', '\'', '`', ';', '|', '&', '<', '>', '(', ')':
		return true
	}
	return false
}

func scanShellTokens(s string, withRel bool) []shellTok {
	return scanShellTokensForm(s, withRel, false)
}

func scanShellTokensHome(s string, withRel bool) []shellTok {
	return scanShellTokensForm(s, withRel, true)
}

func scanShellTokensForm(s string, withRel, homeForms bool) []shellTok {
	var ends wordEndMemo
	return scanShellTokensMemo(s, withRel, homeForms, &ends)
}

func scanShellTokensMemo(s string, withRel, homeForms bool, ends *wordEndMemo) []shellTok {
	var toks []shellTok
	expectCd := false
	lastEnd := 0
	scripts := sedScriptSpansIf(s, withRel)
	prog := progCtx{s: s}
	for i := 0; i < len(s); {
		if (i > 0 && !boundaryBefore(s[i-1])) || isWordBreak(s[i]) {
			i++
			continue
		}
		if !withRel {
			toks, i = scanShellTokensAbs(toks, s, i, homeForms, ends)
			continue
		}
		t, ok := scanShellTokensWord(s, i, ends.at(s, i), homeForms)
		if !ok || relInSedScript(t, scripts, i) {
			i++
			continue
		}
		t.redir = followsRedirect(s, i)
		t.cmdStart = commandStart(s, i)
		t.prog = progNo
		if prog.start(i) {
			t.prog = progYes
		}
		expectCd = scanShellTokensCd(s, lastEnd, i, expectCd, &t)
		lastEnd = t.end
		toks = append(toks, t)
		i = t.end
		if i == t.start {
			i++
		}
	}
	return toks
}

func scanShellTokensAbs(toks []shellTok, s string, i int, homeForms bool, ends *wordEndMemo) ([]shellTok, int) {
	if startsPathWordForm(s, i, homeForms) {
		end := ends.at(s, i)
		if homeForms {
			end = newHomeFormEnd(s, i, end)
		}
		return append(toks, shellTok{start: i, end: end, w: s[i:end], kind: tokAbs}), end
	}
	return toks, i + 1
}

type wordEndMemo struct {
	from, end int
	read      int
}

func (m *wordEndMemo) at(s string, i int) int {
	if i >= m.from && i < m.end {
		return m.end
	}
	m.from, m.end = i, pathWordEnd(s, i)
	m.read += m.end - i
	return m.end
}

func scanShellTokensWord(s string, i, end int, homeForms bool) (t shellTok, ok bool) {
	t = shellTok{start: i, end: end, w: s[i:end]}
	switch {
	case startsPathWordForm(s, i, homeForms):
		t.kind = tokAbs
		if homeForms {
			t.end = newHomeFormEnd(s, i, end)
			t.w = s[i:t.end]
		}
	case t.w == "$PWD" || t.w == "${PWD}" || strings.HasPrefix(t.w, "$PWD/") || strings.HasPrefix(t.w, "${PWD}/"):
		t.kind = tokPwd
	default:
		if cut := strings.IndexAny(t.w, "=:,{"); cut >= 0 {
			t.end = i + cut
			t.w = t.w[:cut]
		}
		if t.w == "" || strings.IndexByte("-$~#%!", t.w[0]) >= 0 {
			return t, false
		}
		t.kind = tokRel
	}
	return t, true
}

func scanShellTokensCd(s string, lastEnd, i int, expectCd bool, t *shellTok) bool {
	if expectCd && !strings.ContainsAny(s[lastEnd:i], ";&|\n)") {
		if t.w[0] != '-' {
			t.cdOperand = true
			expectCd = false
		}
	} else {
		expectCd = false
	}
	return expectCd || (t.kind == tokRel && isCdWord(t.w) && t.cmdStart)
}

func commandStart(s string, i int) bool {
	for j := i - 1; j >= 0; j-- {
		switch s[j] {
		case ' ', '\t':
			continue
		case ';', '&', '|', '(', '\n', '{', '`', '"', '\'':
			return true
		}
		return false
	}
	return true
}

func programStart(s string, i int) bool {
	p := progCtx{s: s}
	return p.start(i)
}

func openingQuoteBefore(s string, i int) int {
	j := i - 1
	if j >= 0 && (s[j] == '"' || s[j] == '\'') {
		j--
	}
	return j
}

func skipBlanksBack(s string, j int) int {
	for j >= 0 && (s[j] == ' ' || s[j] == '\t') {
		j--
	}
	return j
}

func isShellName(s string) bool {
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c == '_' || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (i > 0 && c >= '0' && c <= '9') {
			continue
		}
		return false
	}
	return s != ""
}

func followsRedirect(s string, i int) bool {
	for j := i - 1; j >= 0; j-- {
		switch s[j] {
		case ' ', '\t':
			continue
		case '>':
			return true
		}
		return false
	}
	return false
}

func validCwd(s string) bool {
	if s == "" || len(s) > maxCwdLen {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < 0x20 || s[i] == 0x7f {
			return false
		}
	}
	return cwdIsRooted(s)
}

func cwdIsRooted(s string) bool {
	if filepath.IsAbs(s) || s[0] == '/' || startsDriveWord(s, 0) {
		return true
	}
	return runtime.GOOS == "windows" && s[0] == '\\'
}

const maxCwdLen = 4096

type symVariants struct {
	cmds  []string
	paths []string
	plain []string
}

func symlinkVariants(tool string, f *Fields) (cmds, paths []string, err error) {
	v, err := symlinkVariantsAt(tool, f, "")
	return v.cmds, v.paths, err
}

func readsPath(tool string) bool {
	c := ClassifyCapability(tool)
	return c == CapRead || c == CapSearch
}

func symlinkVariantsAt(tool string, f *Fields, cwd string) (symVariants, error) {
	var v symVariants
	if !validCwd(cwd) {
		cwd = ""
	}
	kind := symlinkVariantsAtKind(tool)
	if kind == 0 {
		return v, nil
	}
	var r pathResolver
	var err error
	if t := strings.ToLower(tool); t == "powershell" || t == "pwsh" {
		r.noCdTrack = true
	}
	if kind&(symKindWrite|symKindRead) != 0 {
		err = r.symlinkVariantsAtPaths(&v, f, cwd, kind&symKindRead != 0)
	}
	if err == nil && kind&symKindShell != 0 && f.Command != "" {
		v.cmds, err = r.resolveShellPaths(f.Command, cwd)
	}
	if err != nil {
		return symVariants{}, err
	}
	return v, nil
}

const (
	symKindWrite uint8 = 1 << iota
	symKindShell
	symKindRead
)

func symlinkVariantsAtKind(tool string) uint8 {
	var kind uint8
	write, shell := isWriteTool(tool), isShellTool(tool)
	if write {
		kind |= symKindWrite
	}
	if shell {
		kind |= symKindShell
	}
	if !write && !shell && readsPath(tool) {
		kind |= symKindRead
	}
	return kind
}

func (r *pathResolver) symlinkVariantsAtPaths(v *symVariants, f *Fields, cwd string, read bool) error {
	for _, p := range pathInputs(f) {
		word, rel := symlinkVariantsAtWord(p, cwd)
		res, changed, rerr := r.resolveWord(word)
		if rerr != nil {
			if r.symlinkVariantsAtSkip(read, rerr) {
				continue
			}
			return rerr
		}
		if changed {
			v.paths = append(v.paths, res)
		}
		if rel {
			v.plain = append(v.plain, word)
		}
	}
	return nil
}

func symlinkVariantsAtWord(p, cwd string) (word string, rel bool) {
	if cwd != "" && p != "" && !isAbsolutePathLike(p) {
		return cwd + string(filepath.Separator) + p, true
	}
	return p, false
}

func (r *pathResolver) symlinkVariantsAtSkip(read bool, err error) bool {
	return read && !(r.hops > 0 && nameTooLong(err))
}

func pathInputs(f *Fields) []string {
	if f.Path == "" {
		return f.PathValues
	}
	return append([]string{f.Path}, f.PathValues...)
}

func symlinkCalls(f *Fields, symCmds, symPaths []string) []hbCall {
	calls := make([]hbCall, 0, len(symPaths)+len(symCmds))
	for _, p := range symPaths {
		calls = append(calls, hbCall{f.Command, p})
	}
	for _, c := range symCmds {
		calls = append(calls, hbCall{c, f.Path})
	}
	return calls
}

func appendCopy(a, b []string) []string {
	if len(b) == 0 {
		return a
	}
	return append(append(make([]string, 0, len(a)+len(b)), a...), b...)
}
