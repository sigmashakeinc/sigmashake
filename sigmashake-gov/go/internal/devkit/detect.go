package devkit

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const (
	sourceDevkit   = "devkit"
	sourceExternal = "external"
)

var (
	outVersionRe = regexp.MustCompile(`\d+\.\d+(?:\.\d+)?`)
	parseVerRe   = regexp.MustCompile(`^v?(\d+)(?:\.(\d+))?(?:\.(\d+))?`)
)

func extractVersion(out []byte) (string, bool) {
	v := outVersionRe.Find(out)
	return string(v), v != nil
}

func parseVersion(s string) ([3]int, bool) {
	var n [3]int
	m := parseVerRe.FindStringSubmatch(strings.TrimSpace(s))
	if m == nil {
		return n, false
	}
	for i := 0; i < 3; i++ {
		if m[i+1] != "" {
			n[i], _ = strconv.Atoi(m[i+1])
		}
	}
	return n, true
}

func atLeast(v, min string) bool {
	if min == "" {
		return true
	}
	a, okA := parseVersion(v)
	b, okB := parseVersion(min)
	if !okA || !okB {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return a[i] > b[i]
		}
	}
	return true
}

func (k *kit) exeExt() string {
	if k.o.GOOS == "windows" {
		return ".exe"
	}
	return ""
}

func (k *kit) shimExt() string {
	if k.o.GOOS == "windows" {
		return ".cmd"
	}
	return ""
}

func (k *kit) managedPath(t Tool) string {
	switch {
	case t.Bin == "":
		return ""
	case t.ID == IDNode || t.Method == MethodNPM:
		return filepath.Join(k.o.BinDir, t.Bin+k.shimExt())
	default:
		return filepath.Join(k.o.BinDir, t.Bin+k.exeExt())
	}
}

const probeLogPathEnv = "WRANGLER_LOG_PATH"

func (k *kit) versionOutput(ctx context.Context, path string, arg string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	var env []string
	if dir, err := os.MkdirTemp("", "ssg-probe-"); err == nil {
		defer os.RemoveAll(dir)
		env = []string{probeLogPathEnv + "=" + dir}
	}
	return k.o.Runner.Run(ctx, "", env, path, arg)
}

func (k *kit) runVersion(ctx context.Context, path string, arg string) (string, error) {
	out, err := k.versionOutput(ctx, path, arg)
	if err != nil {
		return "", err
	}
	v, ok := extractVersion(out)
	if !ok {
		return "", fmt.Errorf("no version in the output of %s", filepath.Base(path))
	}
	return v, nil
}

func (k *kit) isStoreAlias(p string) bool {
	if k.o.GOOS != "windows" {
		return false
	}
	q := strings.ToLower(strings.ReplaceAll(p, `\`, "/"))
	return strings.Contains(q, "/microsoft/windowsapps/")
}

func (k *kit) lookBin(name string) (string, bool) {
	p, err := k.o.LookPath(name)
	if err != nil || k.isStoreAlias(p) {
		return "", false
	}
	return p, true
}

func ownVersion(out []byte, tool string) (string, bool) {
	line, _, _ := strings.Cut(strings.TrimSpace(string(out)), "\n")
	f := strings.Fields(line)
	if len(f) != 2 || f[0] != tool {
		return "", false
	}
	if _, ok := parseVersion(f[1]); !ok {
		return "", false
	}
	return extractVersion([]byte(f[1]))
}

func (k *kit) npmPkgVersion(pkg string) (string, error) {
	b, err := os.ReadFile(filepath.Join(k.o.Root, "npm", "node_modules", filepath.FromSlash(pkg), "package.json"))
	if err != nil {
		return "", err
	}
	var p struct {
		Version string `json:"version"`
	}
	if err := json.Unmarshal(b, &p); err != nil || p.Version == "" {
		return "", fmt.Errorf("bad package.json for %s", pkg)
	}
	return p.Version, nil
}

func fileExists(p string) bool {
	fi, err := os.Stat(p)
	return err == nil && !fi.IsDir()
}

func (k *kit) detect(ctx context.Context, t Tool, st state) Detection {
	switch t.Method {
	case MethodArchive, MethodNPM, MethodRelease:
		return k.detectBin(ctx, t, st)
	case MethodService:
		return k.detectService(ctx, t, st)
	case MethodBrowser:
		return k.detectChromium(t, st)
	case MethodMCP:
		s, err := k.mcpServer()
		if err != nil {
			return Detection{}
		}
		return Detection{Found: true, Usable: true, Source: sourceDevkit, Path: s.Command, Version: t.Version}
	case MethodClaudePlugin:
		return k.detectPlugin(t, st)
	}
	return Detection{}
}

func (k *kit) detectBin(ctx context.Context, t Tool, st state) Detection {
	mp := k.managedPath(t)
	best := k.detectManaged(ctx, t, mp, st.Files)
	if best.Usable {
		return best
	}
	ext, ok := k.detectExternal(ctx, t, mp)
	if ok && (ext.Usable || !best.Found) {
		return ext
	}
	return best
}

func (k *kit) detectManaged(ctx context.Context, t Tool, mp string, files []string) Detection {
	if mp == "" || !fileExists(mp) || !listed(files, mp) {
		return Detection{}
	}
	var v string
	var err error
	if t.Method == MethodNPM {
		v, err = k.npmPkgVersion(t.Pkg)
	} else {
		v, err = k.runVersion(ctx, mp, t.VersionArg)
	}
	if err != nil {
		return Detection{}
	}
	need := t.Version
	if need == "" {
		need = t.MinVersion
	}
	return Detection{Found: true, Usable: atLeast(v, need), Source: sourceDevkit, Version: v, Path: mp}
}

func (k *kit) detectExternal(ctx context.Context, t Tool, mp string) (Detection, bool) {
	p, ok := k.lookBin(t.Bin)
	if !ok || (mp != "" && filepath.Clean(p) == filepath.Clean(mp)) {
		return Detection{}, false
	}
	out, err := k.versionOutput(ctx, p, t.VersionArg)
	if err != nil {
		return Detection{}, false
	}
	var v string
	if t.Method == MethodRelease {
		v, ok = ownVersion(out, t.Bin)
	} else {
		v, ok = extractVersion(out)
	}
	if !ok {
		return Detection{}, false
	}
	return Detection{Found: true, Usable: atLeast(v, t.MinVersion), Source: sourceExternal, Version: v, Path: p}, true
}

func (k *kit) browsersDir() string {
	if k.o.BrowsersDir != "" {
		return k.o.BrowsersDir
	}
	if d := os.Getenv("PLAYWRIGHT_BROWSERS_PATH"); d != "" && d != "0" {
		return d
	}
	c, err := os.UserCacheDir()
	if err != nil {
		return ""
	}
	return filepath.Join(c, "ms-playwright")
}

func (k *kit) detectChromium(t Tool, st state) Detection {
	dir := k.browsersDir()
	if dir == "" {
		return Detection{}
	}
	m, _ := filepath.Glob(filepath.Join(dir, "chromium-*"))
	prev := st.Tools[t.ID]
	if len(m) == 0 || prev.Version != t.Version || (prev.Status != StatusInstalled && prev.Status != StatusOK) {
		return Detection{}
	}
	return Detection{Found: true, Usable: true, Source: sourceDevkit, Version: t.Version, Path: dir}
}
