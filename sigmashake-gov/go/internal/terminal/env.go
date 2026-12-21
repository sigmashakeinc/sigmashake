package terminal

import (
	"bytes"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/config"
	"github.com/sigmashakeinc/ssg-go/internal/pathfix"
)

type displayDirs struct {
	runtimeDir string
	x11UnixDir string
}

func buildSessionEnv(extraEnv []string) []string {
	if runtime.GOOS == "windows" {
		return buildSessionEnvWindows(extraEnv)
	}
	env := normalizeTermEnv(scrubInheritedSessionEnv(pathfix.ChildEnv()), extraEnv)
	return normalizeLocaleEnv(mergeDisplayEnv(env, defaultDisplayDirs()), runtime.GOOS)
}

func isUTF8Locale(v string) bool {
	v = strings.ToLower(v)
	return strings.Contains(v, "utf-8") || strings.Contains(v, "utf8")
}

var localeInstalled = localeExists

var localeDirs = func() []string {
	var dirs []string
	for _, d := range strings.Split(os.Getenv("LOCPATH"), ":") {
		if d != "" {
			dirs = append(dirs, d)
		}
	}
	return append(dirs, "/usr/lib/locale", "/usr/share/locale")
}

func localeFileNames(name string) []string {
	names := []string{name}
	if i := strings.IndexByte(name, '.'); i >= 0 {
		n := name[:i+1] + strings.ReplaceAll(strings.ToLower(name[i+1:]), "-", "")
		if n != name {
			names = append(names, n)
		}
	}
	return names
}

var localeMuslLoaders = func() []string {
	m, _ := filepath.Glob("/lib/ld-musl-*")
	return m
}

const localeCacheTTL = 10 * time.Minute

var localeCache = struct {
	sync.Mutex
	m map[string]localeCacheEntry
}{m: map[string]localeCacheEntry{}}

type localeCacheEntry struct {
	ok bool
	at time.Time
}

func resetLocaleCache() {
	localeCache.Lock()
	localeCache.m = map[string]localeCacheEntry{}
	localeCache.Unlock()
}

func localeExists(name string) bool {
	key := name + "\x00" + strings.Join(localeDirs(), ":")
	localeCache.Lock()
	e, hit := localeCache.m[key]
	localeCache.Unlock()
	if hit && (e.ok || time.Since(e.at) < localeCacheTTL) {
		return e.ok
	}
	ok := localeScan(name)
	localeCache.Lock()
	localeCache.m[key] = localeCacheEntry{ok: ok, at: time.Now()}
	localeCache.Unlock()
	return ok
}

func localeScan(name string) bool {
	if name == "C.UTF-8" && len(localeMuslLoaders()) > 0 {
		return true
	}
	names := localeFileNames(name)
	for _, dir := range localeDirs() {
		for _, n := range names {
			if fi, err := os.Stat(filepath.Join(dir, n)); err == nil && fi.IsDir() {
				return true
			}
		}
		if archiveHasLocale(filepath.Join(dir, "locale-archive"), names) {
			return true
		}
	}
	return false
}

func archiveHasLocale(path string, names []string) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	needles := make([][]byte, len(names))
	keep := 0
	for i, n := range names {
		needles[i] = []byte("\x00" + n + "\x00")
		if len(needles[i]) > keep {
			keep = len(needles[i])
		}
	}
	buf := make([]byte, 1<<20)
	carry := 0
	for {
		n, rerr := f.Read(buf[carry:])
		end := carry + n
		for _, nd := range needles {
			if bytes.Contains(buf[:end], nd) {
				return true
			}
		}
		if rerr != nil {
			return false
		}
		carry = keep - 1
		if carry > end {
			carry = end
		}
		copy(buf, buf[end-carry:end])
	}
}

func normalizeLocaleEnv(env []string, goos string) []string {
	all, ctype, lang := localeEnvValues(env)
	if isUTF8Locale(effectiveLocale(all, ctype, lang)) {
		return env
	}
	want := installedUTF8Locale(goos)
	if want == "" {
		return env
	}
	return forceLocaleEnv(env, want, all != "")
}

func localeEnvValues(env []string) (all, ctype, lang string) {
	for _, kv := range env {
		switch {
		case strings.HasPrefix(kv, "LC_ALL="):
			all = strings.TrimPrefix(kv, "LC_ALL=")
		case strings.HasPrefix(kv, "LC_CTYPE="):
			ctype = strings.TrimPrefix(kv, "LC_CTYPE=")
		case strings.HasPrefix(kv, "LANG="):
			lang = strings.TrimPrefix(kv, "LANG=")
		}
	}
	return all, ctype, lang
}

func effectiveLocale(all, ctype, lang string) string {
	for _, v := range []string{all, ctype, lang} {
		if v != "" {
			return v
		}
	}
	return ""
}

func installedUTF8Locale(goos string) string {
	candidates := []string{"C.UTF-8", "en_US.UTF-8"}
	if goos == "darwin" {
		candidates = []string{"en_US.UTF-8"}
	}
	for _, c := range candidates {
		if localeInstalled(c) {
			return c
		}
	}
	return ""
}

func forceLocaleEnv(env []string, want string, setAll bool) []string {
	out := make([]string, 0, len(env)+2)
	for _, kv := range env {
		if strings.HasPrefix(kv, "LC_CTYPE=") || strings.HasPrefix(kv, "LC_ALL=") {
			continue
		}
		out = append(out, kv)
	}
	out = append(out, "LC_CTYPE="+want)
	if setAll {
		out = append(out, "LC_ALL="+want)
	}
	return out
}

func defaultDisplayDirs() displayDirs {
	runtimeDir := os.Getenv("XDG_RUNTIME_DIR")
	if runtimeDir == "" {
		runtimeDir = "/run/user/" + strconv.Itoa(os.Getuid())
	}
	return displayDirs{
		runtimeDir: runtimeDir,
		x11UnixDir: "/tmp/.X11-unix",
	}
}

func buildSessionEnvWindows(extraEnv []string) []string {
	return append(scrubInheritedSessionEnv(os.Environ()), extraEnv...)
}

func scrubInheritedSessionEnv(base []string) []string {
	return scrubInheritedPluginAuthOffKey(scrubInheritedDashboardToken(
		scrubInheritedPaneID(scrubInheritedAgentDetectionEnv(scrubInheritedGuardFlag(base)))))
}

const envPluginAuthOffKey = "SSG_PLUGIN_AUTHOFF_KEY"

func scrubInheritedPluginAuthOffKey(base []string) []string {
	const key = envPluginAuthOffKey + "="
	out := make([]string, 0, len(base))
	for _, kv := range base {
		if len(kv) >= len(key) && strings.EqualFold(kv[:len(key)], key) {
			continue
		}
		out = append(out, kv)
	}
	return out
}

func scrubInheritedDashboardToken(base []string) []string {
	const key = "SSG_DASHBOARD_TOKEN="
	out := make([]string, 0, len(base))
	for _, kv := range base {
		if len(kv) >= len(key) && strings.EqualFold(kv[:len(key)], key) && kv[len(key):] != "disable" {
			continue
		}
		out = append(out, kv)
	}
	return out
}

func scrubInheritedPaneID(base []string) []string {
	drop := []string{EnvTerminalSessionID + "=", EnvTerminalHookKey + "="}
	if claudeServePort.Load() > 0 {
		drop = append(drop, EnvServePort+"=")
	}
	out := make([]string, 0, len(base))
next:
	for _, kv := range base {
		for _, key := range drop {
			if len(kv) >= len(key) && strings.EqualFold(kv[:len(key)], key) {
				continue next
			}
		}
		out = append(out, kv)
	}
	return out
}

func withPaneEnv(extra []string, id string) []string {
	out := make([]string, 0, len(extra)+3)
	out = append(out, extra...)
	if id == "" {
		return out
	}
	out = append(out, EnvTerminalSessionID+"="+id)
	if key := ClaudeHookPaneKey(id); key != "" {
		out = append(out, EnvTerminalHookKey+"="+key)
	}
	if port := claudeServePort.Load(); port > 0 {
		out = append(out, EnvServePort+"="+strconv.FormatInt(port, 10))
	}
	return out
}

var agentDetectionEnvPrefixes = []string{"GROK_", "CURSOR_", "CLAUDE_"}

func scrubInheritedAgentDetectionEnv(base []string) []string {
	out := make([]string, 0, len(base))
	for _, kv := range base {
		key, _, ok := strings.Cut(kv, "=")
		if !ok {
			out = append(out, kv)
			continue
		}
		if shouldScrubAgentDetectionKey(key) {
			continue
		}
		out = append(out, kv)
	}
	return out
}

func shouldScrubAgentDetectionKey(key string) bool {
	for _, k := range config.AgentDetectionEnvKeys {
		if strings.EqualFold(key, k) {
			return true
		}
	}
	upper := strings.ToUpper(key)
	for _, p := range agentDetectionEnvPrefixes {
		if strings.HasPrefix(upper, p) {
			return true
		}
	}
	return false
}

func scrubInheritedGuardFlag(base []string) []string {
	const key = "SSG_GUARD_ENABLED="
	out := make([]string, 0, len(base))
	for _, kv := range base {
		if len(kv) >= len(key) && strings.EqualFold(kv[:len(key)], key) {
			continue
		}
		out = append(out, kv)
	}
	return out
}

func normalizeTermEnv(base, extraEnv []string) []string {
	term := ""
	for _, kv := range extraEnv {
		if strings.HasPrefix(kv, "TERM=") {
			term = strings.TrimPrefix(kv, "TERM=")
		}
	}
	if term == "" {
		term = "xterm-256color"
	}

	env := make([]string, 0, len(base)+len(extraEnv)+1)
	for _, kv := range base {
		if strings.HasPrefix(kv, "TERM=") {
			continue
		}
		env = append(env, kv)
	}
	for _, kv := range extraEnv {
		if strings.HasPrefix(kv, "TERM=") {
			continue
		}
		env = append(env, kv)
	}
	env = append(env, "TERM="+term)
	return env
}

func mergeDisplayEnv(env []string, dirs displayDirs) []string {
	hasWayland := envHasKey(env, "WAYLAND_DISPLAY")
	hasDisplay := envHasKey(env, "DISPLAY")

	wayland := ""
	if !hasWayland {
		wayland = discoverWaylandDisplay(dirs.runtimeDir)
		hasWayland = wayland != ""
	}

	display := ""
	if !hasDisplay {
		display = discoverX11Display(dirs.x11UnixDir, hasWayland)
		hasDisplay = display != ""
	}

	env, injected := appendDisplayVars(env, wayland, display)
	if injected && !envHasKey(env, "XDG_SESSION_TYPE") {
		sessionType := "x11"
		if hasWayland {
			sessionType = "wayland"
		}
		env = append(env, "XDG_SESSION_TYPE="+sessionType)
	}
	if hasDisplay || hasWayland {
		env = appendXAuthority(env)
	}
	return env
}

func appendDisplayVars(env []string, wayland, display string) (out []string, injected bool) {
	if wayland != "" {
		env = append(env, "WAYLAND_DISPLAY="+wayland)
		injected = true
	}
	if display != "" {
		env = append(env, "DISPLAY="+display)
		injected = true
	}
	return env, injected
}

func appendXAuthority(env []string) []string {
	if envHasKey(env, "XAUTHORITY") {
		return env
	}
	if path := resolveXAuthority(env); path != "" {
		env = append(env, "XAUTHORITY="+path)
	}
	return env
}

func envHasKey(env []string, key string) bool {
	prefix := key + "="
	for _, kv := range env {
		if strings.HasPrefix(kv, prefix) {
			return true
		}
	}
	return false
}

func discoverWaylandDisplay(runtimeDir string) string {
	entries, err := os.ReadDir(runtimeDir)
	if err != nil {
		return ""
	}
	found := make([]string, 0, len(entries))
	for _, e := range entries {
		name := e.Name()
		if isWaylandSocketName(name) {
			found = append(found, name)
		}
	}
	return preferWaylandName(found)
}

func isWaylandSocketName(name string) bool {
	const prefix = "wayland-"
	if !strings.HasPrefix(name, prefix) {
		return false
	}
	n := name[len(prefix):]
	if n == "" {
		return false
	}
	for _, c := range n {
		if c < '0' || c > '9' {
			return false
		}
	}
	return true
}

func preferWaylandName(names []string) string {
	has1, has0 := false, false
	others := make([]string, 0, len(names))
	for _, n := range names {
		switch n {
		case "wayland-1":
			has1 = true
		case "wayland-0":
			has0 = true
		default:
			others = append(others, n)
		}
	}
	if has1 {
		return "wayland-1"
	}
	if has0 {
		return "wayland-0"
	}
	if len(others) == 0 {
		return ""
	}
	sort.Slice(others, func(i, j int) bool {
		return waylandSuffix(others[i]) < waylandSuffix(others[j])
	})
	return others[0]
}

func waylandSuffix(name string) int {
	n, _ := strconv.Atoi(strings.TrimPrefix(name, "wayland-"))
	return n
}

func discoverX11Display(x11UnixDir string, hasWayland bool) string {
	entries, err := os.ReadDir(x11UnixDir)
	if err != nil {
		return ""
	}
	nums := make([]int, 0, len(entries))
	has0, has1 := false, false
	for _, e := range entries {
		n, ok := x11SocketNumber(e.Name())
		if !ok {
			continue
		}
		nums = append(nums, n)
		if n == 0 {
			has0 = true
		}
		if n == 1 {
			has1 = true
		}
	}
	if len(nums) == 0 {
		return ""
	}
	if hasWayland && has0 && has1 {
		return ":1"
	}
	sort.Ints(nums)
	return ":" + strconv.Itoa(nums[0])
}

func x11SocketNumber(name string) (int, bool) {
	if !strings.HasPrefix(name, "X") || len(name) < 2 {
		return 0, false
	}
	n := name[1:]
	for _, c := range n {
		if c < '0' || c > '9' {
			return 0, false
		}
	}
	v, err := strconv.Atoi(n)
	if err != nil {
		return 0, false
	}
	return v, true
}

func resolveXAuthority(env []string) string {
	home := ""
	for _, kv := range env {
		if strings.HasPrefix(kv, "HOME=") {
			home = strings.TrimPrefix(kv, "HOME=")
		}
	}
	if home == "" {
		home = os.Getenv("HOME")
	}
	if home == "" {
		return ""
	}
	path := filepath.Join(home, ".Xauthority")
	fi, err := os.Stat(path)
	if err != nil || fi.IsDir() {
		return ""
	}
	return path
}
