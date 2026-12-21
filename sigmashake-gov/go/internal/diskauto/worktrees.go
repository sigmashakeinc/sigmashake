package diskauto

import (
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const WorktreeBudget = 250 * time.Millisecond

const gitFileLimit = 4096

func LinkedWorktrees(repos []string, budget time.Duration) (int, bool) {
	deadline := time.Now().Add(budget)
	seen := map[string]bool{}
	count, known := 0, false
	for _, repo := range repos {
		if time.Now().After(deadline) {
			return 0, false
		}
		common := gitCommonDir(repo)
		if common == "" || seen[common] {
			continue
		}
		seen[common] = true
		entries, err := os.ReadDir(filepath.Join(common, "worktrees"))
		switch {
		case errors.Is(err, fs.ErrNotExist):
		case err != nil:
			return 0, false
		default:
			for _, e := range entries {
				if e.IsDir() {
					count++
				}
			}
		}
		known = true
	}
	if !known {
		return 0, false
	}
	return count, true
}

func gitCommonDir(top string) string {
	dotGit := filepath.Join(top, ".git")
	fi, err := os.Lstat(dotGit)
	if err != nil {
		return ""
	}
	if fi.IsDir() {
		return dotGit
	}
	target, ok := strings.CutPrefix(readLine(dotGit), "gitdir:")
	if !ok {
		return ""
	}
	gitDir := strings.TrimSpace(target)
	if !filepath.IsAbs(gitDir) {
		gitDir = filepath.Join(top, gitDir)
	}
	gitDir = filepath.Clean(gitDir)
	rel := readLine(filepath.Join(gitDir, "commondir"))
	if rel == "" {
		return gitDir
	}
	if filepath.IsAbs(rel) {
		return filepath.Clean(rel)
	}
	return filepath.Join(gitDir, rel)
}

func readLine(path string) string {
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, gitFileLimit))
	if err != nil {
		return ""
	}
	line, _, _ := strings.Cut(string(data), "\n")
	return strings.TrimSpace(line)
}
