package daemon

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

var underTestBinary = testing.Testing

var realConfigRoots = captureRealConfigRoots(os.UserHomeDir, os.Getenv("XDG_CONFIG_HOME"))

func captureRealConfigRoots(userHome func() (string, error), xdg string) []string {
	var raw []string
	if home, err := userHome(); err == nil && home != "" {
		raw = append(raw, filepath.Join(home, ".config"))
	}
	if xdg != "" && filepath.IsAbs(xdg) {
		raw = append(raw, xdg)
	}
	var roots []string
	if len(raw) > 0 {
		roots = make([]string, 0, 2*len(raw))
	}
	for _, r := range raw {
		roots = append(roots, filepath.Clean(r))
		if res := resolveExistingPrefix(r); res != "" {
			roots = append(roots, res)
		}
	}
	return roots
}

func pathInsideRealConfig(p string) bool {
	cands := []string{filepath.Clean(p)}
	if r := resolveExistingPrefix(p); r != "" {
		cands = append(cands, r)
	}
	for _, c := range cands {
		for _, root := range realConfigRoots {
			if c == root || strings.HasPrefix(c, root+string(filepath.Separator)) {
				return true
			}
		}
	}
	return false
}

func pathInsideTempDir(p string) bool {
	tmp := os.TempDir()
	roots := []string{filepath.Clean(tmp)}
	if r, err := filepath.EvalSymlinks(tmp); err == nil {
		roots = append(roots, filepath.Clean(r))
	}
	cands := []string{filepath.Clean(p)}
	if r := resolveExistingPrefix(p); r != "" {
		cands = append(cands, r)
	}
	for _, c := range cands {
		for _, root := range roots {
			if c == root || strings.HasPrefix(c, root+string(filepath.Separator)) {
				return true
			}
		}
	}
	return false
}

func resolveExistingPrefix(p string) string {
	p = filepath.Clean(p)
	rest := ""
	for cur := p; ; cur = filepath.Dir(cur) {
		if r, err := filepath.EvalSymlinks(cur); err == nil {
			return filepath.Join(r, rest)
		}
		rest = filepath.Join(filepath.Base(cur), rest)
		if filepath.Dir(cur) == cur {
			return ""
		}
	}
}

func guardAutostartPath(p string) error {
	if !underTestBinary() {
		return nil
	}
	if pathInsideRealConfig(p) {
		return fmt.Errorf("autostart: refusing to change %q from a go test binary; it is inside the real user config dir; set HOME or XDG_CONFIG_HOME to t.TempDir()", p)
	}
	if pathInsideTempDir(p) {
		return nil
	}
	return fmt.Errorf("autostart: refusing to change %q from a go test binary; set HOME or XDG_CONFIG_HOME to t.TempDir()", p)
}

func guardAutostartGlobal(what string) error {
	if !underTestBinary() {
		return nil
	}
	return fmt.Errorf("autostart: refusing %s from a go test binary", what)
}
