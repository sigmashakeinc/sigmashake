package goengine

import (
	"path"
	"strings"
)

const cwdNpmBin = 1 << 20

var managedSettingsDirs = []string{"/etc/claude-code", "/library/application support/claudecode", "/programdata/claudecode"}

func managedSettingsDirHit(d string) bool {
	d = strings.TrimRight(d, "/")
	for _, m := range managedSettingsDirs {
		if d == m || strings.HasSuffix(d, m) && (len(d) == len(m) || d[len(d)-len(m)-1] == '/' || d[len(d)-len(m)-1] == ':') {
			return true
		}
	}
	return false
}

func npmSsgBinDirSegs(segs []string) bool {
	n := len(segs)
	if n < 3 || !segMayMatch(segs[n-1], "bin") {
		return false
	}
	pkg := segs[n-2]
	if !strings.HasPrefix(pkg, "ssg") && !hasGlobMeta(pkg) {
		return false
	}
	if segMayMatch(segs[n-3], "node_modules") {
		return true
	}
	return n >= 4 && (segMayMatch(segs[n-3], "@sigmashake") || strings.HasPrefix(segs[n-3], "@") && hasGlobMeta(segs[n-3])) &&
		segMayMatch(segs[n-4], "node_modules")
}

func npmSsgBinDirHit(d string) bool {
	if !strings.Contains(d, "node_modules") && !hasGlobMeta(d) {
		return false
	}
	return npmSsgBinDirSegs(strings.Split(strings.TrimRight(d, "/"), "/"))
}

func npmSsgBinName(b string) bool {
	return segMayMatch(b, "ssg") || segMayMatch(b, "ssg.exe")
}

func npmSsgBinHit(t string) bool {
	if !strings.Contains(t, "node_modules") && !hasGlobMeta(t) {
		return false
	}
	t = path.Clean(t)
	i := strings.LastIndexByte(t, '/')
	if i < 0 || !npmSsgBinName(t[i+1:]) {
		return false
	}
	return npmSsgBinDirSegs(strings.Split(t[:i], "/"))
}

const globBareMinRun = 6

func globLiteralRun(seg string) int {
	best, cur := 0, 0
	for i := 0; i < len(seg); i++ {
		if strings.IndexByte("*?[]{},", seg[i]) >= 0 {
			cur = 0
			continue
		}
		cur++
		best = max(best, cur)
	}
	return best
}

func globNamesHookFile(name string) bool {
	if !hasGlobMeta(name) {
		return false
	}
	long := globLiteralRun(name[strings.LastIndexByte(name, '/')+1:]) >= globBareMinRun
	for _, f := range hookConfigFiles {
		if (long || strings.Contains(f, "/")) && globNamesProtected(name, []string{f}) {
			return true
		}
	}
	return false
}
