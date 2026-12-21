package rulesync

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
)

const maxFollowDepth = 40

func ResolveFollowingLinks(p string) (real string, ok bool) {
	return followLinks(cleanAbs(p), 0)
}

func followLinks(abs string, depth int) (string, bool) {
	rest := ""
	for cur := abs; ; cur = filepath.Dir(cur) {
		if r, err := filepath.EvalSymlinks(cur); err == nil {
			return filepath.Join(r, rest), true
		}
		fi, lerr := os.Lstat(cur)
		switch {
		case lerr == nil && fi.Mode()&os.ModeSymlink != 0:
			r, ok := followDanglingLink(cur, depth)
			if !ok {
				return "", false
			}
			return filepath.Join(r, rest), true
		case lerr == nil:
			return "", false
		case !errors.Is(lerr, fs.ErrNotExist) && !errors.Is(lerr, syscall.ENOTDIR):
			return "", false
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return abs, true
		}
		rest = filepath.Join(filepath.Base(cur), rest)
	}
}

func followDanglingLink(path string, depth int) (string, bool) {
	if depth >= maxFollowDepth {
		return "", false
	}
	target, err := os.Readlink(path)
	if err != nil || target == "" {
		return "", false
	}
	if !filepath.IsAbs(target) {
		parent, ok := followLinks(filepath.Dir(path), depth+1)
		if !ok {
			return "", false
		}
		trimmed := target
		sep := string(filepath.Separator)
		for strings.HasPrefix(trimmed, ".."+sep) {
			trimmed = strings.TrimPrefix(trimmed, ".."+sep)
		}
		if hasDotDotElement(trimmed) {
			return "", false
		}
		target = filepath.Join(parent, target)
	} else if hasDotDotElement(target) {
		return "", false
	}
	return followLinks(filepath.Clean(target), depth+1)
}
