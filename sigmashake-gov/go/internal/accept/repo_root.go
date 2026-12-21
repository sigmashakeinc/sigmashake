package accept

import (
	"os"
	"path/filepath"
	"strings"
)

const (
	repoRootMaxUp  = 8
	gitFileMax     = 4096
	worktreeMarker = "/.git/worktrees/"
)

func mainCheckout(cwd string) string {
	if cwd == "" || !filepath.IsAbs(cwd) {
		return ""
	}
	return findMainCheckout(cwd)
}

func findMainCheckout(cwd string) string {
	dir := filepath.Clean(cwd)
	for i := 0; i <= repoRootMaxUp; i++ {
		g := filepath.Join(dir, ".git")
		if st, err := os.Lstat(g); err == nil {
			if st.IsDir() {
				return dir
			}
			if st.Mode().IsRegular() {
				return checkoutOfGitFile(dir, readSmallFile(g))
			}
			return ""
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return ""
		}
		dir = parent
	}
	return ""
}

func readSmallFile(path string) string {
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	buf := make([]byte, gitFileMax)
	n, _ := f.Read(buf)
	return string(buf[:n])
}

func checkoutOfGitFile(dir, content string) string {
	main, name, ok := parseWorktreeGitdir(dir, content)
	if !ok {
		return ""
	}
	mainGit := filepath.Join(main, ".git")
	st, err := os.Lstat(mainGit)
	if err != nil || !st.IsDir() {
		return ""
	}
	back := strings.TrimSpace(readSmallFile(filepath.Join(mainGit, "worktrees", name, "gitdir")))
	if back == "" || !sameFile(back, filepath.Join(dir, ".git")) {
		return ""
	}
	return main
}

func parseWorktreeGitdir(dir, content string) (main, name string, ok bool) {
	line, _, _ := strings.Cut(content, "\n")
	line = strings.TrimRight(line, "\r \t")
	rest, found := strings.CutPrefix(line, "gitdir:")
	gitdir := strings.TrimSpace(rest)
	if !found || gitdir == "" {
		return "", "", false
	}
	if !filepath.IsAbs(gitdir) && !strings.HasPrefix(filepath.ToSlash(gitdir), "/") {
		gitdir = filepath.Join(dir, gitdir)
	}
	g := filepath.ToSlash(filepath.Clean(gitdir))
	at := strings.LastIndex(g, worktreeMarker)
	if at <= 0 {
		return "", "", false
	}
	name = g[at+len(worktreeMarker):]
	if name == "" || strings.Contains(name, "/") {
		return "", "", false
	}
	return filepath.FromSlash(g[:at]), name, true
}

func sameFile(back, own string) bool {
	b := filepath.Clean(back)
	if b == filepath.Clean(own) {
		return true
	}
	r, err := filepath.EvalSymlinks(own)
	return err == nil && b == r
}
