package config

import (
	"os"
	"path/filepath"
	"strings"
)

func PathInsideRoot(root, target string) bool {
	rootReal, ok := resolveForContainment(root)
	if !ok {
		return false
	}
	targetReal, ok := resolveForContainment(target)
	if !ok {
		return false
	}
	rel, err := filepath.Rel(rootReal, targetReal)
	if err != nil {
		return false
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel)
}

func resolveForContainment(p string) (string, bool) {
	rest := ""
	for cur := filepath.Clean(p); ; cur = filepath.Dir(cur) {
		if r, err := filepath.EvalSymlinks(cur); err == nil {
			return filepath.Join(r, rest), true
		}
		if _, err := os.Lstat(cur); err == nil {
			return "", false
		}
		rest = filepath.Join(filepath.Base(cur), rest)
		if filepath.Dir(cur) == cur {
			return "", false
		}
	}
}
