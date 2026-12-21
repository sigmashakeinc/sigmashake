package appicon

import (
	"bytes"
	_ "embed"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
)

const Name = "SigmaShakeDesktop"

var themeRel = filepath.Join("icons", "hicolor", "256x256", "apps", Name+".png")

//go:embed SigmaShakeDesktop.png
var iconPNG []byte

var (
	goos         = runtime.GOOS
	getenv       = os.Getenv
	userHomeDir  = os.UserHomeDir
	flatpakInfo  = "/.flatpak-info"
	systemDirsFn = systemDataDirs
)

func PNG() []byte {
	return append([]byte(nil), iconPNG...)
}

func ThemePath(dataHome string) string {
	return filepath.Join(dataHome, themeRel)
}

func InstallTo(dataHome string) (path string, wrote bool, err error) {
	if dataHome == "" {
		return "", false, fmt.Errorf("appicon: empty data home")
	}
	path = ThemePath(dataHome)
	if cur, rerr := os.ReadFile(path); rerr == nil && bytes.Equal(cur, iconPNG) {
		return path, false, nil
	}
	dir := filepath.Dir(path)
	if err = os.MkdirAll(dir, 0o755); err != nil {
		return path, false, fmt.Errorf("appicon: create %s: %w", dir, err)
	}
	tmp, err := os.CreateTemp(dir, "."+Name+".*.tmp")
	if err != nil {
		return path, false, fmt.Errorf("appicon: temp file in %s: %w", dir, err)
	}
	tmpName := tmp.Name()
	_, werr := tmp.Write(iconPNG)
	cerr := tmp.Close()
	if werr == nil {
		werr = cerr
	}
	if werr == nil {
		werr = os.Chmod(tmpName, 0o644)
	}
	if werr == nil {
		werr = os.Rename(tmpName, path)
	}
	if werr != nil {
		_ = os.Remove(tmpName)
		return path, false, fmt.Errorf("appicon: write %s: %w", path, werr)
	}
	return path, true, nil
}

func EnsureInstalled() (path string, wrote bool, err error) {
	if goos != "linux" {
		return "", false, nil
	}
	if _, serr := os.Stat(flatpakInfo); serr == nil {
		return "", false, nil
	}
	for _, d := range systemDirsFn() {
		if _, serr := os.Stat(ThemePath(d)); serr == nil {
			return "", false, nil
		}
	}
	dataHome := getenv("XDG_DATA_HOME")
	if dataHome == "" {
		home, herr := userHomeDir()
		if herr != nil || home == "" {
			return "", false, fmt.Errorf("appicon: no data home: HOME is not set")
		}
		dataHome = filepath.Join(home, ".local", "share")
	}
	return InstallTo(dataHome)
}

func systemDataDirs() []string {
	raw := getenv("XDG_DATA_DIRS")
	if raw == "" {
		raw = "/usr/local/share:/usr/share"
	}
	var out []string
	for _, d := range filepath.SplitList(raw) {
		if d != "" {
			out = append(out, d)
		}
	}
	return out
}
