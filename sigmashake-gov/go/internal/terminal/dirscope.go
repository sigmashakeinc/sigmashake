package terminal

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

var (
	ErrOutsideRoot = errors.New("terminal: path is outside the allowed roots")
	ErrNotDir      = errors.New("terminal: path is not a directory")
	ErrBadPath     = errors.New("terminal: invalid path")
)

func ResolveUnderRoots(roots []string, raw string) (string, error) {
	if raw == "" || strings.IndexByte(raw, 0) >= 0 {
		return "", ErrBadPath
	}
	if hasParentElement(raw) {
		return "", ErrBadPath
	}
	expanded, err := expandHome(raw)
	if err != nil {
		return "", err
	}
	if !filepath.IsAbs(expanded) {
		return "", ErrBadPath
	}
	resolvedRoots := resolveRoots(roots)
	if len(resolvedRoots) == 0 {
		return "", ErrOutsideRoot
	}
	cleaned := filepath.Clean(expanded)
	resolved, evalErr := filepath.EvalSymlinks(cleaned)
	if evalErr != nil {
		return "", classifyMissing(resolvedRoots, cleaned, evalErr)
	}
	if !insideAny(resolvedRoots, resolved) {
		return "", ErrOutsideRoot
	}
	info, err := os.Stat(resolved)
	if err != nil {
		return "", err
	}
	if !info.IsDir() {
		return "", ErrNotDir
	}
	return resolved, nil
}

func classifyMissing(resolvedRoots []string, cleaned string, evalErr error) error {
	tail := ""
	cur := cleaned
	for {
		parent := filepath.Dir(cur)
		if parent == cur {
			return ErrOutsideRoot
		}
		tail = filepath.Join(filepath.Base(cur), tail)
		cur = parent
		anc, err := filepath.EvalSymlinks(cur)
		if err != nil {
			continue
		}
		if !insideAny(resolvedRoots, filepath.Join(anc, tail)) {
			return ErrOutsideRoot
		}
		return evalErr
	}
}

func hasParentElement(p string) bool {
	sep := func(r rune) bool {
		return r == '/' || (runtime.GOOS == "windows" && r == '\\')
	}
	for _, el := range strings.FieldsFunc(p, sep) {
		if el == ".." {
			return true
		}
	}
	return false
}

func expandHome(p string) (string, error) {
	if p != "~" && !strings.HasPrefix(p, "~/") && !(runtime.GOOS == "windows" && strings.HasPrefix(p, `~\`)) {
		return p, nil
	}
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return "", ErrBadPath
	}
	if p == "~" {
		return home, nil
	}
	return filepath.Join(home, p[2:]), nil
}

func resolveRoots(roots []string) []string {
	out := make([]string, 0, len(roots))
	for _, r := range roots {
		if r == "" || strings.IndexByte(r, 0) >= 0 || !filepath.IsAbs(r) {
			continue
		}
		res, err := filepath.EvalSymlinks(filepath.Clean(r))
		if err != nil {
			continue
		}
		out = append(out, res)
	}
	return out
}

func insideAny(resolvedRoots []string, p string) bool {
	for _, r := range resolvedRoots {
		if within(r, p) {
			return true
		}
	}
	return false
}

func within(root, p string) bool {
	if lexicalWithin(root, p) {
		return true
	}
	return runtime.GOOS == "darwin" && sameFileAncestor(root, p)
}

func lexicalWithin(root, p string) bool {
	rel, err := filepath.Rel(root, p)
	if err != nil {
		return false
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

func sameFileAncestor(root, p string) bool {
	rootInfo, err := os.Stat(root)
	if err != nil {
		return false
	}
	for cur := p; ; {
		if info, err := os.Stat(cur); err == nil && os.SameFile(rootInfo, info) {
			return true
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return false
		}
		cur = parent
	}
}

func samePath(a, b string) bool {
	if runtime.GOOS == "windows" {
		return strings.EqualFold(a, b)
	}
	return a == b
}

func IsRoot(roots []string, resolved string) bool {
	for _, r := range resolveRoots(roots) {
		if samePath(r, resolved) {
			return true
		}
		if runtime.GOOS == "darwin" {
			ri, rerr := os.Stat(r)
			pi, perr := os.Stat(resolved)
			if rerr == nil && perr == nil && os.SameFile(ri, pi) {
				return true
			}
		}
	}
	return false
}
