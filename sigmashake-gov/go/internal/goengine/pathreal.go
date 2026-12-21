package goengine

import (
	"os"
	"path/filepath"
	"strings"
)

var realPathsHook func()

const maxGitAncestors = 64

const gitEntryName = ".git"

func realPaths(tool string, f *Fields, cwd string) map[string]string {
	_ = tool
	if realPathsHook != nil {
		realPathsHook()
	}
	if !pathRealOS {
		return nil
	}
	in := pathInputs(f)
	if len(in) == 0 {
		return nil
	}
	if !validCwd(cwd) {
		cwd = ""
	}
	var r pathResolver
	out := make(map[string]string, len(in))
	for _, p := range in {
		if _, done := out[p]; !done {
			out[p] = r.realPath(p, cwd)
		}
	}
	return out
}

func (r *pathResolver) realPath(p, cwd string) string {
	if p == "" {
		return ""
	}
	word, _ := symlinkVariantsAtWord(p, cwd)
	abs, ok := absForm(word)
	if !ok {
		return ""
	}
	if r.dotDotUnsure(abs) {
		return ""
	}
	res, err := r.resolve(abs)
	if err != nil {
		return ""
	}
	c := filepath.Clean(res)
	isDir, ok := r.realTargetOK(c)
	if !ok || r.gitAncestor(c, isDir) {
		return ""
	}
	return c
}

const maxDotDots = 64

func (r *pathResolver) dotDotUnsure(abs string) bool {
	comps := strings.FieldsFunc(abs, isSep)
	n := 0
	for i, c := range comps {
		if c != ".." {
			continue
		}
		if n++; n > maxDotDots {
			return true
		}
		res, err := r.resolve(string(filepath.Separator) + strings.Join(comps[:i], string(filepath.Separator)))
		if err != nil || !r.lstat(res).mode.IsDir() {
			return true
		}
	}
	return false
}

func (r *pathResolver) realTargetOK(c string) (isDir, ok bool) {
	st := r.lstat(c)
	switch {
	case st.err != nil:
		return false, isMissing(st.err)
	case st.mode.IsDir():
		return true, true
	case !st.mode.IsRegular():
		return false, false
	}
	fi, err := os.Lstat(c)
	if err != nil {
		return false, false
	}
	return false, linkCount(fi) <= 1
}

func (r *pathResolver) gitAncestor(c string, isDir bool) bool {
	d := c
	if !isDir {
		d = filepath.Dir(c)
	}
	for i := 0; i < maxGitAncestors; i++ {
		st := r.lstat(filepath.Join(d, gitEntryName))
		if st.err == nil || !isMissing(st.err) {
			return true
		}
		up := filepath.Dir(d)
		if up == d {
			return false
		}
		d = up
	}
	return true
}
