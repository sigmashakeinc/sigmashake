package server

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
)

const (
	hpDetInstalled    = "installed"
	hpDetNotInstalled = "not-installed"
	hpDetInconclusive = "inconclusive"
)

type hpLocation struct {
	Path   string
	Kind   string
	Reason string
}

type hpDetection struct {
	State   string
	Loc     hpLocation
	Reason  string
	Signals []string
}

type hpSystemRoots struct {
	BinDirs       []string
	AppDirs       []string
	VSCodeExtDirs []string
}

var hpSystemPaths = hpSystemRoots{
	BinDirs: []string{"/usr/local/bin", "/opt/homebrew/bin"},
	AppDirs: []string{"/Applications"},
	VSCodeExtDirs: []string{
		"/usr/share/code/resources/app/extensions",
		"/usr/lib/code/resources/app/extensions",
		"/snap/code/current/usr/share/code/resources/app/extensions",
		"/Applications/Visual Studio Code.app/Contents/Resources/app/extensions",
	},
}

type hpLocEnv struct {
	Home         string
	Path         string
	AppData      string
	LocalAppData string
	UserProfile  string
}

func hpCurrentLocEnv() hpLocEnv {
	return hpLocEnv{
		Home:         miscHome(),
		Path:         os.Getenv("PATH"),
		AppData:      os.Getenv("APPDATA"),
		LocalAppData: os.Getenv("LOCALAPPDATA"),
		UserProfile:  os.Getenv("USERPROFILE"),
	}
}

func hpIsExecutableFile(path string) bool {
	fi, err := os.Stat(path)
	if err != nil || !fi.Mode().IsRegular() {
		return false
	}
	return runtime.GOOS == "windows" || fi.Mode().Perm()&0o111 != 0
}

func hpIsDir(path string) bool {
	fi, err := os.Stat(path)
	return err == nil && fi.IsDir()
}

func hpNvmBinDirs(home string) []string {
	root := filepath.Join(home, ".nvm", "versions", "node")
	entries, err := os.ReadDir(root)
	if err != nil {
		return nil
	}
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		if e.IsDir() {
			names = append(names, e.Name())
		}
	}
	sort.Slice(names, func(i, j int) bool { return hpVersionLess(names[j], names[i]) })
	out := make([]string, 0, len(names))
	for _, n := range names {
		out = append(out, filepath.Join(root, n, "bin"))
	}
	return out
}

func hpVersionLess(a, b string) bool {
	pa := strings.Split(strings.TrimPrefix(a, "v"), ".")
	pb := strings.Split(strings.TrimPrefix(b, "v"), ".")
	for i := 0; i < len(pa) && i < len(pb); i++ {
		if pa[i] == pb[i] {
			continue
		}
		na, ea := strconv.Atoi(pa[i])
		nb, eb := strconv.Atoi(pb[i])
		if ea == nil && eb == nil {
			return na < nb
		}
		return pa[i] < pb[i]
	}
	return len(pa) < len(pb)
}

func hpNpmrcPrefix(home string) string {
	data, err := os.ReadFile(filepath.Join(home, ".npmrc"))
	if err != nil {
		return ""
	}
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		k, v, ok := strings.Cut(line, "=")
		if !ok || strings.HasPrefix(line, "#") || strings.HasPrefix(line, ";") || strings.TrimSpace(k) != "prefix" {
			continue
		}
		v = strings.Trim(strings.TrimSpace(v), `"'`)
		if strings.HasPrefix(v, "~/") {
			v = filepath.Join(home, v[2:])
		}
		return v
	}
	return ""
}

func hpHomeBinDirs(home string) []string {
	if home == "" {
		return nil
	}
	dirs := make([]string, 0, 6)
	for _, rel := range []string{
		".local/bin", ".bun/bin", ".opencode/bin", ".claude/local",
		".npm-global/bin", ".local/share/pnpm",
	} {
		dirs = append(dirs, filepath.Join(home, filepath.FromSlash(rel)))
	}
	dirs = append(dirs, hpNvmBinDirs(home)...)
	if prefix := hpNpmrcPrefix(home); prefix != "" {
		dirs = append(dirs, hpNpmBinDir(prefix))
	}
	return dirs
}

func hpNpmBinDir(prefix string) string {
	if runtime.GOOS == "windows" {
		return prefix
	}
	return filepath.Join(prefix, "bin")
}

func hpWindowsBinDirs(e hpLocEnv) []string {
	var dirs []string
	if e.AppData != "" {
		dirs = append(dirs, filepath.Join(e.AppData, "npm"))
	}
	profile := e.UserProfile
	if profile == "" {
		profile = e.Home
	}
	if profile != "" && runtime.GOOS == "windows" {
		dirs = append(dirs, filepath.Join(profile, "scoop", "shims"))
	}
	if e.LocalAppData != "" {
		dirs = append(dirs, filepath.Join(e.LocalAppData, "Microsoft", "WinGet", "Links"))
		matches, _ := filepath.Glob(filepath.Join(e.LocalAppData, "Programs", "*"))
		dirs = append(dirs, matches...)
	}
	return dirs
}

func hpSearchDirs(e hpLocEnv) []string {
	var all []string
	all = append(all, filepath.SplitList(e.Path)...)
	all = append(all, hpHomeBinDirs(e.Home)...)
	all = append(all, hpSystemPaths.BinDirs...)
	all = append(all, hpWindowsBinDirs(e)...)
	dirs := make([]string, 0, len(all))
	for _, d := range all {
		if d != "" {
			dirs = append(dirs, d)
		}
	}
	return dirs
}

func hpFindBinary(name string, dirs []string) (string, string) {
	names := []string{name}
	if runtime.GOOS == "windows" {
		names = append(names, name+".exe", name+".cmd", name+".bat")
	}
	for _, d := range dirs {
		for _, n := range names {
			p := filepath.Join(d, n)
			if hpIsExecutableFile(p) {
				return p, d
			}
		}
	}
	return "", ""
}

type hpLocSpec struct {
	bins []string
	apps func(e hpLocEnv) []string
	copi bool
}

func hpMacApps(name string) []string {
	out := make([]string, 0, len(hpSystemPaths.AppDirs))
	for _, d := range hpSystemPaths.AppDirs {
		out = append(out, filepath.Join(d, name))
	}
	return out
}

func hpCodexApps(e hpLocEnv) []string {
	out := hpMacApps("Codex.app")
	if e.LocalAppData != "" {
		out = append(out,
			filepath.Join(e.LocalAppData, "Programs", "Codex"),
			filepath.Join(e.LocalAppData, "Programs", "codex"))
	}
	return out
}

func hpAntigravityApps(e hpLocEnv) []string {
	var out []string
	if e.Home != "" {
		out = append(out,
			filepath.Join(e.Home, ".local", "share", "antigravity-ide", "antigravity-ide"),
			filepath.Join(e.Home, ".local", "share", "antigravity-ide", "bin", "antigravity-ide"))
	}
	out = append(out, hpMacApps("Antigravity.app")...)
	if e.LocalAppData != "" {
		out = append(out, filepath.Join(e.LocalAppData, "Programs", "Antigravity"))
	}
	return out
}

func hpAppSpecs() map[string]hpLocSpec {
	return map[string]hpLocSpec{
		"claude-code": {bins: []string{"claude"}},
		"codex":       {bins: []string{"codex"}, apps: hpCodexApps},
		"cursor": {bins: []string{"cursor-agent", "cursor"}, apps: func(hpLocEnv) []string {
			return hpMacApps("Cursor.app")
		}},
		"copilot":     {bins: []string{"copilot"}, copi: true},
		"opencode":    {bins: []string{"opencode"}},
		"antigravity": {bins: []string{"antigravity-ide"}, apps: hpAntigravityApps},
		"agy":         {bins: []string{"agy"}},
		"grok":        {bins: []string{"grok"}},
	}
}

func hpVSCodeExtDirs(e hpLocEnv) []string {
	dirs := append([]string{}, hpSystemPaths.VSCodeExtDirs...)
	if e.LocalAppData != "" {
		dirs = append(dirs, filepath.Join(e.LocalAppData, "Programs", "Microsoft VS Code", "resources", "app", "extensions"))
	}
	return dirs
}

func hpLocateCLI(spec hpLocSpec, e hpLocEnv) (hpLocation, bool) {
	dirs := hpSearchDirs(e)
	for _, bin := range spec.bins {
		if p, dir := hpFindBinary(bin, dirs); p != "" {
			return hpLocation{Path: p, Kind: "cli", Reason: "binary " + bin + " in " + dir}, true
		}
	}
	return hpLocation{}, false
}

func hpLocateApp(spec hpLocSpec, e hpLocEnv) (hpLocation, bool) {
	if spec.apps == nil {
		return hpLocation{}, false
	}
	for _, p := range spec.apps(e) {
		if hpIsExecutableFile(p) {
			return hpLocation{Path: p, Kind: "gui-app", Reason: "app executable " + p}, true
		}
		if hpIsDir(p) {
			return hpLocation{Path: p, Kind: "gui-app", Reason: "app dir " + p}, true
		}
	}
	return hpLocation{}, false
}

func hpLocateCopilotExt(e hpLocEnv) (hpLocation, bool) {
	for _, extDir := range hpVSCodeExtDirs(e) {
		if p := filepath.Join(extDir, "copilot"); hpIsDir(p) {
			return hpLocation{Path: p, Kind: "vscode-builtin", Reason: "VS Code built-in extension " + p}, true
		}
	}
	if e.Home == "" {
		return hpLocation{}, false
	}
	matches, _ := filepath.Glob(filepath.Join(e.Home, ".vscode*", "extensions", "github.copilot*"))
	sort.Strings(matches)
	for i := len(matches) - 1; i >= 0; i-- {
		if hpIsDir(matches[i]) {
			return hpLocation{Path: matches[i], Kind: "vscode-user", Reason: "VS Code user extension " + matches[i]}, true
		}
	}
	return hpLocation{}, false
}

func hpLocate(id string, e hpLocEnv) (hpLocation, bool) {
	spec, ok := hpAppSpecs()[id]
	if !ok {
		return hpLocation{}, false
	}
	if loc, ok := hpLocateCLI(spec, e); ok {
		return loc, true
	}
	if loc, ok := hpLocateApp(spec, e); ok {
		return loc, true
	}
	if spec.copi {
		return hpLocateCopilotExt(e)
	}
	return hpLocation{}, false
}

func hpAppVersionFiles(loc hpLocation) []string {
	if loc.Kind != "gui-app" {
		return []string{filepath.Join(loc.Path, "package.json")}
	}
	base := loc.Path
	if !hpIsDir(base) {
		base = filepath.Dir(base)
	}
	files := make([]string, 0, 12)
	for _, up := range []string{".", "..", filepath.Join("..", "..")} {
		root := filepath.Join(base, up)
		files = append(files,
			filepath.Join(root, "resources", "app", "product.json"),
			filepath.Join(root, "Contents", "Resources", "app", "product.json"),
			filepath.Join(root, "resources", "app", "package.json"),
			filepath.Join(root, "Contents", "Resources", "app", "package.json"))
	}
	return files
}

func hpLocVersion(loc hpLocation) string {
	for _, c := range hpAppVersionFiles(loc) {
		data, err := os.ReadFile(c)
		if err != nil {
			continue
		}
		var doc struct {
			Version string `json:"version"`
		}
		if json.Unmarshal(data, &doc) == nil && doc.Version != "" {
			return doc.Version
		}
	}
	return ""
}

func hpClientSet(hid string) []string {
	switch hid {
	case "codex":
		return []string{"codex", "codex-desktop"}
	case "antigravity", "agy":
		return []string{"antigravity"}
	case "generic-mcp":
		return nil
	default:
		return []string{hid}
	}
}

var hpSsgMentionRE = lazyRe(`(?i)ssg-governance|(^|[^a-z0-9_])ssg(-go|-hookw)?(\.exe)?([^a-z0-9_]|$)`)

func hpMentionsSsg(body string) bool { return hpSsgMentionRE().MatchString(body) }

func hpEnvDir(name string) string { return strings.TrimSpace(os.Getenv(name)) }

var hpUserDirCandidates = map[string]func(home string, e hpLocEnv) []string{
	"claude-code": func(home string, _ hpLocEnv) []string {
		return []string{hpEnvDir("CLAUDE_CONFIG_DIR"), filepath.Join(home, ".claude")}
	},
	"codex": func(home string, _ hpLocEnv) []string {
		return []string{hpEnvDir("CODEX_HOME"), filepath.Join(home, ".codex")}
	},
	"cursor": func(home string, e hpLocEnv) []string {
		dirs := []string{
			filepath.Join(home, ".cursor"),
			filepath.Join(home, ".config", "Cursor"),
			filepath.Join(home, "Library", "Application Support", "Cursor"),
		}
		return hpWithAppData(dirs, e.AppData, "Cursor")
	},
	"copilot": func(home string, e hpLocEnv) []string {
		store := []string{"Code", "User", "globalStorage", "github.copilot-chat"}
		dirs := []string{
			filepath.Join(home, ".copilot"),
			filepath.Join(append([]string{home, ".config"}, store...)...),
			filepath.Join(append([]string{home, "Library", "Application Support"}, store...)...),
		}
		return hpWithAppData(dirs, e.AppData, filepath.Join(store...))
	},
	"opencode": func(home string, _ hpLocEnv) []string {
		return []string{
			hpOpenCodeGlobalConfigDir(),
			filepath.Join(home, ".config", "opencode"),
			filepath.Join(home, ".local", "share", "opencode"),
		}
	},
	"antigravity": func(home string, e hpLocEnv) []string {
		dirs := []string{
			filepath.Join(home, ".gemini", "antigravity-ide"),
			filepath.Join(home, ".config", "Antigravity"),
			filepath.Join(home, "Library", "Application Support", "Antigravity"),
		}
		dirs = hpWithAppData(dirs, e.AppData, "Antigravity")
		dirs = hpWithAppData(dirs, e.AppData, filepath.Join("Google", "Antigravity"))
		return hpWithAppData(dirs, e.LocalAppData, filepath.Join("Google", "Antigravity"))
	},
	"agy": func(home string, _ hpLocEnv) []string {
		return []string{filepath.Join(home, ".gemini", "antigravity")}
	},
	"grok": func(home string, _ hpLocEnv) []string {
		return []string{hpEnvDir("GROK_HOME"), filepath.Join(home, ".grok")}
	},
}

func hpWithAppData(dirs []string, base, rel string) []string {
	if base == "" {
		return dirs
	}
	return append(dirs, filepath.Join(base, rel))
}

func hpUserDirSignals(id string, e hpLocEnv) []string {
	candidates := hpUserDirCandidates[id]
	if candidates == nil || e.Home == "" {
		return nil
	}
	var hits []string
	seen := map[string]bool{}
	for _, c := range candidates(e.Home, e) {
		if c == "" || seen[c] {
			continue
		}
		seen[c] = true
		if hpPathExists(c) {
			hits = append(hits, c)
		}
	}
	if id == "grok" {
		hits = append(hits, hpGrokEnvSignals()...)
	}
	return hits
}

func hpGrokEnvSignals() []string {
	var hits []string
	for _, name := range []string{"GROK_SESSION_ID", "GROK_HOOK_EVENT"} {
		if os.Getenv(name) != "" {
			hits = append(hits, "env "+name)
		}
	}
	return hits
}

func hpSharedGeminiDir(e hpLocEnv) string {
	if e.Home == "" {
		return ""
	}
	d := filepath.Join(e.Home, ".gemini", "config")
	if hpPathExists(d) {
		return d
	}
	return ""
}

func hpGlobFiles(pattern string) []string {
	matches, _ := filepath.Glob(pattern)
	return matches
}

var hpUserConfigFiles = map[string]func(home string, e hpLocEnv) []string{
	"claude-code": func(home string, _ hpLocEnv) []string {
		p, _ := hpClaudeSettingsPath(home)
		return []string{p, filepath.Join(home, ".claude.json")}
	},
	"codex": func(home string, _ hpLocEnv) []string {
		return []string{filepath.Join(home, ".codex", "config.toml"), filepath.Join(home, ".codex", "hooks.json")}
	},
	"cursor": func(home string, _ hpLocEnv) []string {
		return []string{filepath.Join(home, ".cursor", "mcp.json"), filepath.Join(home, ".cursor", "hooks.json")}
	},
	"copilot": func(home string, e hpLocEnv) []string {
		files := hpGlobFiles(filepath.Join(home, ".copilot", "hooks", "*.json"))
		return append(files, hpVSCodeUserMcpPaths(e)...)
	},
	"opencode": func(string, hpLocEnv) []string {
		d := hpOpenCodeGlobalConfigDir()
		return []string{filepath.Join(d, "opencode.jsonc"), filepath.Join(d, "opencode.json")}
	},
	"grok": func(home string, _ hpLocEnv) []string {
		g := filepath.Join(home, ".grok")
		if d := hpEnvDir("GROK_HOME"); d != "" {
			g = d
		}
		return append([]string{filepath.Join(g, "config.toml")}, hpGlobFiles(filepath.Join(g, "hooks", "*.json"))...)
	},
}

func hpUserConfigSsgEntries(id string, e hpLocEnv) []string {
	files := hpUserConfigFiles[id]
	if files == nil || e.Home == "" {
		return nil
	}
	var hits []string
	for _, f := range files(e.Home, e) {
		if body := hpUserConfigRead(f); body != "" && hpMentionsSsg(body) {
			hits = append(hits, f)
		}
	}
	return hits
}

func hpVSCodeUserMcpPaths(e hpLocEnv) []string {
	out := make([]string, 0, 8)
	if e.Home != "" {
		for _, flavor := range []string{"Code", "Code - Insiders"} {
			out = append(out,
				filepath.Join(e.Home, ".config", flavor, "User", "mcp.json"),
				filepath.Join(e.Home, "Library", "Application Support", flavor, "User", "mcp.json"))
		}
		out = append(out,
			filepath.Join(e.Home, "snap", "code", "current", ".config", "Code", "User", "mcp.json"),
			filepath.Join(e.Home, ".var", "app", "com.visualstudio.code", "config", "Code", "User", "mcp.json"))
	}
	if e.AppData != "" {
		out = append(out,
			filepath.Join(e.AppData, "Code", "User", "mcp.json"),
			filepath.Join(e.AppData, "Code - Insiders", "User", "mcp.json"))
	}
	return out
}

func hpOtherSharedClient(hid string) string {
	switch hid {
	case "agy":
		return "antigravity"
	case "antigravity":
		return "agy"
	}
	return ""
}

func hpLocateAll(e hpLocEnv) map[string]hpLocation {
	located := map[string]hpLocation{}
	for _, hid := range hpHarnessOrder {
		if hid == "generic-mcp" {
			continue
		}
		if loc, ok := hpLocate(hid, e); ok {
			located[hid] = loc
		}
	}
	return located
}

func hpUseSignals(hid string, e hpLocEnv, otherLocated bool, labelRows func(string) bool) []string {
	var signals []string
	for _, d := range hpUserDirSignals(hid, e) {
		signals = append(signals, "user dir "+d)
	}
	for _, f := range hpUserConfigSsgEntries(hid, e) {
		signals = append(signals, "SSG entry in user config "+f)
	}
	shared := hpOtherSharedClient(hid) != ""
	if shared && !otherLocated {
		signals = append(signals, hpSharedGeminiSignals(e)...)
	}
	if labelRows != nil && !(shared && otherLocated) && labelRows(hid) {
		signals = append(signals, "audit rows labelled "+strings.Join(hpClientSet(hid), "/")+" in 7 d")
	}
	return signals
}

func hpSharedGeminiSignals(e hpLocEnv) []string {
	dir := hpSharedGeminiDir(e)
	if dir == "" {
		return nil
	}
	signals := []string{"shared user dir " + dir}
	mcp := filepath.Join(dir, "mcp_config.json")
	if hpMentionsSsg(hpReadFile(mcp)) {
		signals = append(signals, "SSG entry in shared user config "+mcp)
	}
	return signals
}

func hpDetectOne(hid string, loc hpLocation, found bool, e hpLocEnv, otherLocated bool, labelRows func(string) bool) hpDetection {
	if found {
		return hpDetection{State: hpDetInstalled, Loc: loc, Reason: "located: " + loc.Reason}
	}
	label := hpHarnessLabel(hid)
	signals := hpUseSignals(hid, e, otherLocated, labelRows)
	if len(signals) > 0 {
		return hpDetection{
			State:   hpDetInconclusive,
			Signals: signals,
			Reason:  fmt.Sprintf("detection inconclusive: %s without a runnable %s", signals[0], label),
		}
	}
	return hpDetection{
		State: hpDetNotInstalled,
		Reason: fmt.Sprintf("no %s binary on PATH or in the well-known dirs, no %s user dir, no SSG entry in a %s user config, and no audit rows labelled with its client in 7 d",
			label, label, label),
	}
}

func hpDetectAll(e hpLocEnv, labelRows func(hid string) bool) map[string]hpDetection {
	out := map[string]hpDetection{}
	located := hpLocateAll(e)
	for _, hid := range hpHarnessOrder {
		if hid == "generic-mcp" {
			continue
		}
		loc, found := located[hid]
		_, otherLocated := located[hpOtherSharedClient(hid)]
		out[hid] = hpDetectOne(hid, loc, found, e, otherLocated, labelRows)
	}
	return out
}
