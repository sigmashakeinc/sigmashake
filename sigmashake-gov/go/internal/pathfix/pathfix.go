package pathfix

import (
	"os"
	"os/exec"
	posixpath "path"
	"path/filepath"
	"runtime"
	"strings"
)

func ChildEnv() []string {
	return MergeDarwinPath(runtime.GOOS, os.Environ(), DirExists)
}

func ChildEnvWithBunDir(bunPath string) []string {
	if !filepath.IsAbs(bunPath) {
		return ChildEnv()
	}
	return PrependPathDir(runtime.GOOS, ChildEnv(), filepath.Dir(bunPath))
}

func PrependPathDir(goos string, environ []string, dir string) []string {
	out := append([]string(nil), environ...)
	if dir == "" {
		return out
	}
	sep, key := ":", "PATH="
	if goos == "windows" {
		sep = ";"
	}
	idx := lastPathIndex(goos, out, key)
	if idx < 0 {
		if goos == "windows" {
			return append(out, "Path="+dir)
		}
		return append(out, "PATH="+dir+sep+"/usr/local/bin"+sep+"/usr/bin"+sep+"/bin")
	}
	name := out[idx][:len(key)]
	cur := out[idx][len(key):]
	out[idx] = name + strings.Join(pathPartsWithFirst(cur, sep, dir), sep)
	return out
}

func lastPathIndex(goos string, environ []string, key string) int {
	idx := -1
	for i, kv := range environ {
		if len(kv) >= len(key) && (kv[:len(key)] == key || (goos == "windows" && strings.EqualFold(kv[:len(key)], key))) {
			idx = i
		}
	}
	return idx
}

func pathPartsWithFirst(cur, sep, dir string) []string {
	parts := []string{dir}
	if cur != "" {
		for _, p := range strings.Split(cur, sep) {
			if p == "" || p == dir || filepath.Clean(p) == filepath.Clean(dir) {
				continue
			}
			parts = append(parts, p)
		}
	}
	return parts
}

var darwinExtraPathDirs = []string{
	"/opt/homebrew/bin",
	"/opt/homebrew/sbin",
	"/usr/local/bin",
}

func DirExists(path string) bool {
	fi, err := os.Stat(path)
	return err == nil && fi.IsDir()
}

func MergeDarwinPath(goos string, environ []string, exists func(string) bool) []string {
	out := append([]string(nil), environ...)
	if goos != "darwin" {
		return out
	}
	idx := -1
	for i, kv := range out {
		if strings.HasPrefix(kv, "PATH=") {
			idx = i
		}
	}
	if idx < 0 {
		return out
	}
	cur := strings.TrimPrefix(out[idx], "PATH=")
	have := map[string]bool{}
	var parts []string
	if cur != "" {
		parts = strings.Split(cur, ":")
	}
	for _, d := range parts {
		have[posixpath.Clean(d)] = true
	}
	for _, d := range darwinExtraPathDirs {
		if have[d] || !exists(d) {
			continue
		}
		have[d] = true
		parts = append(parts, d)
	}
	out[idx] = "PATH=" + strings.Join(parts, ":")
	return out
}

func LookPath(name string) (string, error) {
	return LookPathWith(runtime.GOOS, name, exec.LookPath, IsExecFile)
}

func LookPathHomeFirst(name string) (string, error) {
	home, _ := os.UserHomeDir()
	return LookPathHomeFirstWith(runtime.GOOS, home, name, exec.LookPath, IsExecFile)
}

func LookPathHomeFirstWith(goos, home, name string, lookPath func(string) (string, error), isExec func(string) bool) (string, error) {
	if goos == "darwin" && home != "" && !strings.ContainsRune(name, '/') {
		if cand := posixpath.Join(home, ".local", "bin", name); isExec(cand) {
			return cand, nil
		}
	}
	return LookPathWith(goos, name, lookPath, isExec)
}

func IsExecFile(path string) bool {
	fi, err := os.Stat(path)
	if err != nil || !fi.Mode().IsRegular() {
		return false
	}
	if runtime.GOOS == "windows" {
		return windowsExecExt(path)
	}
	return fi.Mode().Perm()&0o111 != 0
}

func windowsExecExt(path string) bool {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".exe", ".com", ".bat", ".cmd":
		return true
	}
	return false
}

func LookPathWith(goos, name string, lookPath func(string) (string, error), isExec func(string) bool) (string, error) {
	p, err := lookPath(name)
	if err == nil || goos != "darwin" || strings.ContainsRune(name, '/') {
		return p, err
	}
	for _, d := range darwinExtraPathDirs {
		cand := posixpath.Join(d, name)
		if isExec(cand) {
			return cand, nil
		}
	}
	return p, err
}

func Resolve(name string) string {
	return ResolveWith(runtime.GOOS, name, exec.LookPath, IsExecFile)
}

func ResolveWith(goos, name string, lookPath func(string) (string, error), isExec func(string) bool) string {
	if goos != "darwin" {
		return name
	}
	if p, err := LookPathWith(goos, name, lookPath, isExec); err == nil {
		return p
	}
	return name
}

func ApplyChildEnv(cmd *exec.Cmd) {
	if runtime.GOOS != "darwin" || cmd.Env != nil {
		return
	}
	cmd.Env = ChildEnv()
}
