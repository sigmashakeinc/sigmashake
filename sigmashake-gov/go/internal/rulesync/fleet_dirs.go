package rulesync

import (
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"github.com/sigmashakeinc/ssg-go/internal/config"
	"github.com/sigmashakeinc/ssg-go/internal/pathx"
)

const (
	fleetRulesetPrefix   = "rs_"
	fleetPolicyDirName   = "_policy"
	fleetActiveFile      = "active"
	fleetPointerMaxBytes = 256
)

func FleetRulesRoot() string {
	return config.Path("policy", "fleet")
}

func FleetActiveDirs() []string {
	root := FleetRulesRoot()
	entries, err := os.ReadDir(root)
	if err != nil {
		return nil
	}
	var out []string
	for _, e := range entries {
		if dir, ok := fleetRulesetActiveDir(root, e); ok {
			out = append(out, dir)
		}
	}
	if dir, ok := fleetPolicyActiveDir(root); ok {
		out = append(out, dir)
	}
	return out
}

func fleetRulesetActiveDir(root string, e os.DirEntry) (string, bool) {
	name := e.Name()
	if !e.IsDir() || !strings.HasPrefix(name, fleetRulesetPrefix) || !validFleetName(name) {
		return "", false
	}
	ptr, ok := readFleetPointer(filepath.Join(root, name, fleetActiveFile))
	if !ok || !validFleetVersionDir(ptr) {
		return "", false
	}
	dir := filepath.Join(root, name, ptr)
	return dir, isRealDir(dir)
}

func fleetPolicyActiveDir(root string) (string, bool) {
	policyRoot := filepath.Join(root, fleetPolicyDirName)
	ptr, ok := readFleetPointer(filepath.Join(policyRoot, fleetActiveFile))
	if !ok || !validFleetName(ptr) {
		return "", false
	}
	dir := filepath.Join(policyRoot, ptr)
	return dir, isRealDir(dir)
}

func DefaultLoadDirs() []string {
	dirs := []string{PolicyUserRulesDir(), ProjectRulesDir()}
	return append(dirs, FleetActiveDirs()...)
}

func DefaultPruneScope() []string {
	return []string{PolicyUserRulesDir(), ProjectRulesDir(), FleetRulesRoot()}
}

func underDir(path, dir string) bool { return underDirMode(path, dir, false) }

var foldsCase = runtime.GOOS == "darwin" || runtime.GOOS == "windows"

func underDirMode(path, dir string, fold bool) bool {
	if path == "" || dir == "" {
		return false
	}
	p, dd := cleanAbs(path), cleanAbs(dir)
	if fold {
		p, dd = strings.ToLower(p), strings.ToLower(dd)
	}
	return p == dd || strings.HasPrefix(p, dd+string(filepath.Separator))
}

func cleanAbs(p string) string {
	abs, err := filepath.Abs(p)
	if err != nil {
		abs = p
	}
	return filepath.Clean(abs)
}

func underFleetRoot(path string) bool { return underDir(path, FleetRulesRoot()) }

func underFleetRootResolved(path string) bool {
	return newFleetRootResolver().under(path)
}

type fleetRootResolver struct {
	under func(path string) bool
}

var newFleetRootResolver = makeFleetRootResolver

func makeFleetRootResolver() *fleetRootResolver {
	rawRoot := FleetRulesRoot()
	root, ok := resolveFleetRoot(rawRoot)
	info, err := os.Stat(root)
	r := &fleetResolved{raw: rawRoot, root: root, info: info, statErr: err, unknown: !ok}
	return &fleetRootResolver{under: r.underResolved}
}

type fleetResolved struct {
	raw, root string
	info      os.FileInfo
	statErr   error
	unknown   bool
}

func (f *fleetResolved) underResolved(path string) bool {
	if path == "" {
		return false
	}
	if f.unknown || underDir(path, f.raw) {
		return true
	}
	real, ok := resolveForFleetCheck(path)
	if !ok {
		return false
	}
	if underDirMode(real, f.root, foldsCase) {
		return true
	}
	return f.statErr == nil && f.sameAsAnAncestor(real)
}

func (f *fleetResolved) sameAsAnAncestor(real string) bool {
	for _, a := range ancestorsOf(real) {
		if info, err := os.Stat(a); err == nil && os.SameFile(f.info, info) {
			return true
		}
	}
	return false
}

func resolveForFleetCheck(path string) (real string, ok bool) {
	if r, err := filepath.EvalSymlinks(path); err == nil {
		return r, true
	}
	if hasDotDotElement(path) {
		return "", false
	}
	return ResolveFollowingLinks(path)
}

func resolveFleetRoot(rawRoot string) (root string, ok bool) {
	return ResolveFollowingLinks(rawRoot)
}

func touchesFleetRoot(dirs []string) bool {
	root := FleetRulesRoot()
	for _, d := range dirs {
		if underDir(d, root) || underDir(root, d) {
			return true
		}
	}
	return false
}

func TouchesFleetRoot(dirs ...string) bool { return touchesFleetRoot(dirs) }

func TouchesFleetRootResolved(dirs ...string) bool {
	if touchesFleetRoot(dirs) {
		return true
	}
	rawRoot := FleetRulesRoot()
	root, ok := resolveFleetRoot(rawRoot)
	rootInfo, rootErr := os.Stat(root)
	ref := &fleetResolved{raw: rawRoot, root: root, info: rootInfo, statErr: rootErr, unknown: !ok}
	for _, d := range dirs {
		if ref.touchedBy(d) {
			return true
		}
	}
	return false
}

func (f *fleetResolved) touchedBy(d string) bool {
	if f.unknown || hasDotDotElement(d) {
		return true
	}
	resolved, ok := ResolveFollowingLinks(d)
	if !ok {
		return true
	}
	if underDir(resolved, f.root) || underDir(f.root, resolved) {
		return true
	}
	if foldsCase && f.sameTextFolded(resolved, d) {
		return true
	}
	if f.statErr == nil && f.sameAsAnAncestor(resolved) {
		return true
	}
	return sameAsAncestor(resolved, f.root)
}

func (f *fleetResolved) sameTextFolded(resolved, d string) bool {
	for _, p := range []string{resolved, d} {
		for _, r := range []string{f.root, f.raw} {
			if underDirMode(p, r, true) || underDirMode(r, p, true) {
				return true
			}
		}
	}
	return false
}

func sameAsAncestor(dir, p string) bool {
	dirInfo, err := os.Stat(dir)
	if err != nil {
		return false
	}
	for _, a := range ancestorsOf(p) {
		if info, err := os.Stat(a); err == nil && os.SameFile(dirInfo, info) {
			return true
		}
	}
	return false
}

func hasDotDotElement(p string) bool {
	return slices.Contains(strings.FieldsFunc(p, func(r rune) bool { return r == '/' || r == '\\' }), "..")
}

func ancestorsOf(p string) []string {
	var out []string
	for cur := cleanAbs(p); ; cur = filepath.Dir(cur) {
		out = append(out, cur)
		if filepath.Dir(cur) == cur {
			return out
		}
	}
}

func resolveReal(p string) (string, error) {
	return pathx.ResolveExistingPrefix(cleanAbs(p))
}

func readFleetPointer(path string) (string, bool) {
	fi, err := os.Lstat(path)
	if err != nil || !fi.Mode().IsRegular() {
		return "", false
	}
	f, err := os.Open(path)
	if err != nil {
		return "", false
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, fleetPointerMaxBytes+1))
	if err != nil || len(data) > fleetPointerMaxBytes {
		return "", false
	}
	line := strings.TrimSpace(strings.SplitN(string(data), "\n", 2)[0])
	return line, line != ""
}

func validFleetVersionDir(s string) bool {
	if len(s) < 2 || len(s) > 20 || s[0] != 'v' {
		return false
	}
	for _, c := range s[1:] {
		if c < '0' || c > '9' {
			return false
		}
	}
	return true
}

func validFleetName(s string) bool {
	if s == "" || len(s) > 128 || strings.Contains(s, "..") {
		return false
	}
	for i, c := range s {
		if !validFleetNameRune(c, i) {
			return false
		}
	}
	return true
}

func validFleetNameRune(c rune, i int) bool {
	if isFleetNameAlnum(c) || c == '_' {
		return true
	}
	return (c == '-' || c == '.') && i > 0
}

func isFleetNameAlnum(c rune) bool {
	return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9')
}

func isRealDir(path string) bool {
	fi, err := os.Lstat(path)
	return err == nil && fi.IsDir()
}
