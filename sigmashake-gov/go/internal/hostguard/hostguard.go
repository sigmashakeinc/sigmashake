package hostguard

import (
	"fmt"
	"io"
	"os"
	"os/user"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
)

const maxViolations = 200

const (
	panicPrefix    = "hostguard: test touched the real host account store: "
	resourcePrefix = "hostguard: test touched a real host resource: "
)

type TB interface {
	Helper()
	Fatal(args ...any)
	Fatalf(format string, args ...any)
}

var inheritedEnv = []string{"CLAUDE_CONFIG_DIR", "SIGMASHAKE_HOME"}

var state struct {
	sync.Mutex
	armed      bool
	roots      []string
	resolved   []string
	violations []string
}

func Arm(roots ...string) {
	var clean, resolved []string
	for _, r := range roots {
		c, ok := normalize(r)
		if !ok {
			continue
		}
		clean = append(clean, c)
		if real, ok := resolveRoot(c); ok && real != c {
			resolved = append(resolved, real)
		}
	}
	state.Lock()
	defer state.Unlock()
	state.armed = true
	state.roots = clean
	state.resolved = resolved
	state.violations = nil
}

func Disarm() {
	state.Lock()
	defer state.Unlock()
	state.armed = false
	state.roots = nil
	state.resolved = nil
	state.violations = nil
}

func Armed() bool {
	state.Lock()
	defer state.Unlock()
	return state.armed
}

func HostRoots() []string {
	inTestHome := os.Getenv("SIGMASHAKE_TEST_DIR") != ""
	var roots []string
	for _, h := range hostHomes(inTestHome) {
		roots = append(roots,
			filepath.Join(h, ".sigmashake"),
			filepath.Join(h, ".claude"),
			filepath.Join(h, ".claude.json"))
	}
	roots = append(roots, envRoots(inTestHome)...)
	return dedupe(roots)
}

func hostHomes(inTestHome bool) []string {
	var homes []string
	if h, err := os.UserHomeDir(); err == nil && !inTestHome {
		homes = append(homes, h)
	}
	if u, err := user.Current(); err == nil {
		homes = append(homes, u.HomeDir)
	}
	if runtime.GOOS == "windows" && !inTestHome {
		homes = append(homes, os.Getenv("USERPROFILE"))
	}
	var out []string
	for _, h := range homes {
		if h != "" {
			out = append(out, h)
		}
	}
	return out
}

func envRoots(inTestHome bool) []string {
	var roots []string
	for _, k := range inheritedEnv {
		if inTestHome && k == "SIGMASHAKE_HOME" {
			continue
		}
		if v := os.Getenv(k); v != "" {
			roots = append(roots, v)
		}
	}
	return roots
}

func ArmHost() []string {
	roots := HostRoots()
	Arm(roots...)
	for _, k := range inheritedEnv {
		_ = os.Unsetenv(k)
	}
	return roots
}

func Check(path string) {
	state.Lock()
	if !state.armed {
		state.Unlock()
		return
	}
	root, hit := match(path, state.roots, state.resolved)
	if hit {
		record(fmt.Sprintf("path=%s root=%s caller=%s", path, root, callerOutside()))
	}
	state.Unlock()
	if hit {
		panic(panicPrefix + path)
	}
}

func Forbid(what string) {
	state.Lock()
	if !state.armed {
		state.Unlock()
		return
	}
	record(fmt.Sprintf("resource=%s caller=%s", what, callerOutside()))
	state.Unlock()
	panic(resourcePrefix + what)
}

func Roots() []string {
	state.Lock()
	defer state.Unlock()
	return append([]string(nil), state.roots...)
}

func Matches(path string) bool {
	state.Lock()
	defer state.Unlock()
	if !state.armed {
		return false
	}
	_, hit := match(path, state.roots, state.resolved)
	return hit
}

func ExpectHit(fn func()) (hit bool) {
	state.Lock()
	before := len(state.violations)
	state.Unlock()
	defer func() {
		r := recover()
		if r == nil {
			return
		}
		msg, _ := r.(string)
		var key string
		switch {
		case strings.HasPrefix(msg, panicPrefix):
			key = "path=" + strings.TrimPrefix(msg, panicPrefix) + " "
		case strings.HasPrefix(msg, resourcePrefix):
			key = "resource=" + strings.TrimPrefix(msg, resourcePrefix) + " "
		default:
			panic(r)
		}
		state.Lock()
		defer state.Unlock()
		for i := before; i < len(state.violations); i++ {
			if strings.HasPrefix(state.violations[i], key) {
				state.violations = append(state.violations[:i], state.violations[i+1:]...)
				break
			}
		}
		hit = true
	}()
	fn()
	return false
}

func RequireArmed(t TB) {
	t.Helper()
	if !Armed() {
		t.Fatal("the host guard is off in this test binary; TestMain must call hostguard.ArmHost first")
	}
	if len(Roots()) == 0 {
		t.Fatal("the host guard has no roots")
	}
	for _, k := range inheritedEnv {
		if v, ok := os.LookupEnv(k); ok {
			t.Fatalf("%s is set to %q; ArmHost must unset it", k, v)
		}
	}
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatalf("no home dir: %v", err)
	}
	for _, name := range []string{".sigmashake", ".claude", ".claude.json"} {
		if p := filepath.Join(home, name); Matches(p) {
			t.Fatalf("HOME is %q and %s is a host root; TestMain must override HOME after ArmHost", home, p)
		}
	}
}

func Violations() []string {
	state.Lock()
	defer state.Unlock()
	return append([]string(nil), state.violations...)
}

func Finish(code int) int {
	return finish(code, os.Stderr)
}

func finish(code int, w io.Writer) int {
	v := Violations()
	if len(v) == 0 {
		return code
	}
	_, _ = fmt.Fprintf(w, "hostguard: %d hit(s): the test binary touched the real host account store\n", len(v))
	for _, line := range v {
		_, _ = fmt.Fprintln(w, "hostguard: "+line)
	}
	return 1
}

func record(line string) {
	if len(state.violations) < maxViolations {
		state.violations = append(state.violations, line)
	}
}

func callerOutside() string {
	pcs := make([]uintptr, 16)
	n := runtime.Callers(2, pcs)
	frames := runtime.CallersFrames(pcs[:n])
	for {
		f, more := frames.Next()
		if filepath.Base(f.File) != "hostguard.go" {
			return fmt.Sprintf("%s:%d", f.File, f.Line)
		}
		if !more {
			return "unknown"
		}
	}
}

func normalize(p string) (string, bool) {
	if p == "" {
		return "", false
	}
	if abs, err := filepath.Abs(p); err == nil {
		p = abs
	}
	return filepath.Clean(p), true
}

func match(path string, roots, resolved []string) (string, bool) {
	p, ok := normalize(path)
	if !ok {
		return "", false
	}
	if r, hit := within(p, roots); hit {
		return r, true
	}
	if r, hit := within(p, resolved); hit {
		return r, true
	}
	if real, err := filepath.EvalSymlinks(p); err == nil && real != p {
		if r, hit := within(real, roots); hit {
			return r, true
		}
		return within(real, resolved)
	}
	return "", false
}

func resolveRoot(root string) (string, bool) {
	rest := ""
	for p := root; ; {
		if real, err := filepath.EvalSymlinks(p); err == nil {
			return filepath.Join(real, rest), true
		}
		parent := filepath.Dir(p)
		if parent == p {
			return "", false
		}
		rest = filepath.Join(filepath.Base(p), rest)
		p = parent
	}
}

func within(p string, roots []string) (string, bool) {
	for _, r := range roots {
		rel, err := filepath.Rel(r, p)
		if err != nil {
			continue
		}
		if rel == "." || (rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))) {
			return r, true
		}
	}
	return "", false
}

func dedupe(in []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, s := range in {
		c, ok := normalize(s)
		if !ok || seen[c] {
			continue
		}
		seen[c] = true
		out = append(out, c)
	}
	return out
}
