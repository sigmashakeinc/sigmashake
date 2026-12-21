package dupinstall

import (
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

type Kind string

const (
	KindBinary  Kind = "program"
	KindFlatpak Kind = "flatpak"
)

const (
	flatpakID = "com.sigmashake.Desktop"
)

var programNames = []string{"SigmaShakeDesktop", "sigmashake-desktop"}

var launcherNames = []string{"SigmaShakeDesktop.desktop", "sigmashake-desktop.desktop", flatpakID + ".desktop"}

type Found struct {
	Path string
	Kind Kind
}

type Env struct {
	Exe          string
	InFlatpak    bool
	BinDirs      []string
	AppDirs      []string
	FlatpakRoots []string
}

func DefaultEnv() Env {
	home, _ := os.UserHomeDir()
	exe, _ := os.Executable()
	_, flatpakErr := os.Stat("/.flatpak-info")

	dataHome := os.Getenv("XDG_DATA_HOME")
	if dataHome == "" {
		dataHome = filepath.Join(home, ".local", "share")
	}
	dataDirs := []string{dataHome}
	xdg := os.Getenv("XDG_DATA_DIRS")
	if xdg == "" {
		xdg = "/usr/local/share:/usr/share"
	}
	dataDirs = append(dataDirs, filepath.SplitList(xdg)...)
	appDirs := make([]string, 0, len(dataDirs)+2)
	for _, d := range dataDirs {
		appDirs = append(appDirs, filepath.Join(d, "applications"))
	}
	appDirs = append(appDirs,
		filepath.Join(dataHome, "flatpak", "exports", "share", "applications"),
		"/var/lib/flatpak/exports/share/applications")

	return Env{
		Exe:       exe,
		InFlatpak: flatpakErr == nil,
		BinDirs: []string{
			filepath.Join(home, ".local", "bin"), "/usr/local/bin", "/usr/bin",
			"/opt/SigmaShakeDesktop", "/opt/sigmashake-desktop",
		},
		AppDirs:      appDirs,
		FlatpakRoots: []string{filepath.Join(dataHome, "flatpak"), "/var/lib/flatpak"},
	}
}

func Scan(env Env) []Found {
	c := &collector{self: identity(env.Exe), seen: map[string]bool{}}
	c.addBinDirs(env.BinDirs)
	c.addLaunchers(env.AppDirs)
	if !env.InFlatpak {
		c.addFlatpak(env.FlatpakRoots)
	}
	sort.Slice(c.out, func(i, j int) bool { return c.out[i].Path < c.out[j].Path })
	return c.out
}

type collector struct {
	self string
	seen map[string]bool
	out  []Found
}

func (c *collector) add(f Found, id string) {
	if id == "" || (id == c.self && f.Kind == KindBinary) || c.seen[id] {
		return
	}
	c.seen[id] = true
	c.out = append(c.out, f)
}

func (c *collector) addBinDirs(dirs []string) {
	for _, dir := range dirs {
		for _, name := range programNames {
			if p := filepath.Join(dir, name); isProgram(p) {
				c.add(Found{Path: p, Kind: KindBinary}, identity(p))
			}
		}
	}
}

func (c *collector) addLaunchers(dirs []string) {
	for _, dir := range dirs {
		for _, name := range launcherNames {
			if exec := launcherProgram(filepath.Join(dir, name)); exec != "" {
				c.add(Found{Path: exec, Kind: KindBinary}, identity(exec))
			}
		}
	}
}

func (c *collector) addFlatpak(roots []string) {
	for _, root := range roots {
		app := filepath.Join(root, "app", flatpakID)
		if st, err := os.Stat(filepath.Join(app, "current")); err == nil && st.IsDir() {
			c.add(Found{Path: app, Kind: KindFlatpak}, "flatpak:"+app)
		}
	}
}

func launcherProgram(path string) string {
	raw, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	exec := execTarget(string(raw))
	if exec == "" || filepath.Base(exec) == "flatpak" || !isProgram(exec) {
		return ""
	}
	return exec
}

func isProgram(path string) bool {
	st, err := os.Stat(path)
	return err == nil && st.Mode().IsRegular() && st.Mode().Perm()&0o111 != 0
}

func identity(path string) string {
	if path == "" {
		return ""
	}
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		return ""
	}
	return resolved
}

func execTarget(desktop string) string {
	for _, line := range strings.Split(desktop, "\n") {
		rest, ok := strings.CutPrefix(strings.TrimSpace(line), "Exec=")
		if !ok {
			continue
		}
		rest = strings.TrimSpace(rest)
		if strings.HasPrefix(rest, `"`) {
			if end := strings.Index(rest[1:], `"`); end >= 0 {
				return rest[1 : 1+end]
			}
			return ""
		}
		if fields := strings.Fields(rest); len(fields) > 0 {
			return fields[0]
		}
		return ""
	}
	return ""
}

func NoticeBody(found []Found) string {
	parts := make([]string, 0, len(found))
	for _, f := range found {
		parts = append(parts, string(f.Kind)+" at "+f.Path)
	}
	noun := "installs"
	if len(found) == 1 {
		noun = "install"
	}
	return "Found " + strconv.Itoa(len(found)) + " other SigmaShake Desktop " + noun + ": " + strings.Join(parts, "; ") +
		". Two copies can disagree about the ssg version, and each one updates its own files. Remove the extra copies and keep one."
}

func Fingerprint(found []Found) string {
	paths := make([]string, len(found))
	for i, f := range found {
		paths[i] = string(f.Kind) + ":" + f.Path
	}
	sort.Strings(paths)
	return strings.Join(paths, "\n")
}

const markerName = "desktop-duplicate-installs.txt"

func ShouldNotify(dir string, found []Found) bool {
	if len(found) == 0 {
		return false
	}
	key := Fingerprint(found)
	path := filepath.Join(dir, markerName)
	if raw, err := os.ReadFile(path); err == nil && string(raw) == key {
		return false
	}
	_ = os.MkdirAll(dir, 0o700)
	_ = os.WriteFile(path, []byte(key), 0o600)
	return true
}
