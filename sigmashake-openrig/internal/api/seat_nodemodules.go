package api

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"sigmashake-openrig/internal/spec"
)

const gitPointerLimit = 4 << 10

func readPointer(path string) (string, bool) {
	f, err := os.Open(path)
	if err != nil {
		return "", false
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, gitPointerLimit))
	if err != nil {
		return "", false
	}
	line, _, _ := strings.Cut(string(raw), "\n")
	return strings.TrimSpace(strings.TrimSuffix(line, "\r")), true
}

func absFrom(base, p string) string {
	if !filepath.IsAbs(p) {
		p = filepath.Join(base, p)
	}
	return filepath.Clean(p)
}

func primaryCheckout(dir string) (string, bool) {
	gitFile := filepath.Join(dir, ".git")
	fi, err := os.Lstat(gitFile)
	if err != nil || !fi.Mode().IsRegular() {
		return "", false
	}
	line, ok := readPointer(gitFile)
	if !ok {
		return "", false
	}
	gitdirText, found := strings.CutPrefix(line, "gitdir:")
	if !found {
		return "", false
	}
	gitdir := absFrom(dir, strings.TrimSpace(gitdirText))
	common, ok := readPointer(filepath.Join(gitdir, "commondir"))
	if !ok || common == "" {
		return "", false
	}
	commonDir := absFrom(gitdir, common)
	if filepath.Base(commonDir) != ".git" {
		return "", false
	}
	primary := filepath.Dir(commonDir)
	if primary == filepath.Clean(dir) {
		return "", false
	}
	return primary, true
}

func ensureNodeModules(dir string) (string, error) {
	if !filepath.IsAbs(dir) {
		return "", nil
	}
	primary, ok := primaryCheckout(dir)
	if !ok {
		return "", nil
	}
	if fi, err := os.Stat(filepath.Join(dir, "package.json")); err != nil || !fi.Mode().IsRegular() {
		return "", nil
	}
	src := filepath.Join(primary, "node_modules")
	if fi, err := os.Stat(src); err != nil || !fi.IsDir() {
		return "", nil
	}
	dst := filepath.Join(dir, "node_modules")
	if _, err := os.Lstat(dst); !errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	if err := os.Symlink(src, dst); err != nil {
		return "", err
	}
	return src, nil
}

func (s *Server) linkNodeModules(rig string, m spec.Member, cwd string) {
	if m.Host != "" || runtime.GOOS == "windows" {
		return
	}
	linked, err := ensureNodeModules(cwd)
	if err != nil {
		s.d.Logf("seat %s: node_modules link in %s failed: %v", spec.Address(m.ID, rig), cwd, err)
		return
	}
	if linked != "" {
		s.d.Logf("seat %s: linked node_modules in %s to %s", spec.Address(m.ID, rig), cwd, linked)
	}
}
