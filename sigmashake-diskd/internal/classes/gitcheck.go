package classes

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

const gitTimeout = 60 * time.Second

const reflogDepth = 200

var runGit = execGit

func execGit(dir, stdin string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), gitTimeout)
	defer cancel()
	full := append([]string{"-C", dir, "--no-optional-locks", "-c", "core.fsmonitor=false"}, args...)
	cmd := exec.CommandContext(ctx, "git", full...)
	ceiling := filepath.Dir(filepath.Clean(dir))
	if real, err := filepath.EvalSymlinks(ceiling); err == nil {
		ceiling = real
	}
	cmd.Env = GitEnv(os.Environ(), ceiling)
	cmd.WaitDelay = 5 * time.Second
	if stdin != "" {
		cmd.Stdin = strings.NewReader(stdin)
	}
	var out, errb bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &errb
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("git %s: %w: %s", args[0], err, strings.TrimSpace(errb.String()))
	}
	return out.String(), nil
}

func GitEnv(environ []string, ceiling string) []string {
	out := make([]string, 0, len(environ)+4)
	for _, kv := range environ {
		name, _, _ := strings.Cut(kv, "=")
		if !strings.HasPrefix(strings.ToUpper(name), "GIT_") {
			out = append(out, kv)
		}
	}
	out = append(out, "GIT_OPTIONAL_LOCKS=0", "GIT_TERMINAL_PROMPT=0", "GIT_NO_LAZY_FETCH=1")
	if ceiling != "" {
		out = append(out, "GIT_CEILING_DIRECTORIES="+ceiling)
	}
	return out
}

func statusClean(dir string) (bool, error) {
	out, err := runGit(dir, "", "status", "--porcelain", "--untracked-files=all")
	if err != nil {
		return false, err
	}
	return strings.TrimSpace(out) == "", nil
}

func ClonePushed(dir string) (bool, string) {
	if why := cloneIdle(dir); why != "" {
		return false, why
	}
	tips, why := cloneLocalTips(dir)
	if why != "" {
		return false, why
	}
	origin, why := cloneOriginTips(dir)
	if why != "" {
		return false, why
	}
	if why := cloneAddReflog(dir, tips); why != "" {
		return false, why
	}
	if why := cloneUnreached(dir, tips, origin); why != "" {
		return false, why
	}
	if why := cloneHiddenRepos(dir); why != "" {
		return false, why
	}
	return true, ""
}

func cloneHiddenRepos(dir string) string {
	if bare, err := findBareRepo(dir, dir); err != nil {
		return "cannot list the clone for a bare repo: " + err.Error()
	} else if bare != "" {
		return "a bare repo or git dir is inside the clone: " + bare
	}
	mods, err := findModuleRepos(filepath.Join(dir, ".git", "modules"))
	if err != nil {
		return "cannot list the submodule data: " + err.Error()
	}
	for _, m := range mods {
		out, err := runGit(m, "", "rev-list", "--max-count=1", "--all", "--reflog", "--not", "--remotes")
		if err != nil {
			return "submodule data " + m + ": rev-list failed: " + err.Error()
		}
		if sha := strings.TrimSpace(out); sha != "" {
			return "submodule data " + m + " has commit " + sha + " that is on no remote-tracking ref"
		}
	}
	return ""
}

func isRepoDir(entries []os.DirEntry) bool {
	var head, objects, refs bool
	for _, e := range entries {
		switch e.Name() {
		case "HEAD":
			head = !e.IsDir()
		case "objects":
			objects = e.IsDir()
		case "refs":
			refs = e.IsDir()
		}
	}
	return head && objects && refs
}

func findBareRepo(top, d string) (string, error) {
	entries, err := os.ReadDir(d)
	if err != nil {
		return "", err
	}
	if d != top && isRepoDir(entries) {
		return d, nil
	}
	for _, e := range entries {
		if !e.IsDir() || (d == top && e.Name() == ".git") {
			continue
		}
		if found, err := findBareRepo(top, filepath.Join(d, e.Name())); err != nil || found != "" {
			return found, err
		}
	}
	return "", nil
}

var moduleSkip = map[string]bool{"objects": true, "refs": true, "logs": true, "hooks": true, "info": true, "worktrees": true, "lfs": true}

func findModuleRepos(d string) ([]string, error) {
	entries, err := os.ReadDir(d)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []string
	isRepo := isRepoDir(entries)
	if isRepo {
		out = append(out, d)
	}
	for _, e := range entries {
		if !e.IsDir() || (isRepo && moduleSkip[e.Name()]) {
			continue
		}
		sub, err := findModuleRepos(filepath.Join(d, e.Name()))
		if err != nil {
			return nil, err
		}
		out = append(out, sub...)
	}
	return out, nil
}

func cloneIdle(dir string) string {
	clean, err := statusClean(dir)
	if err != nil {
		return "status failed: " + err.Error()
	}
	if !clean {
		return "the work tree has changes or untracked files"
	}
	out, err := runGit(dir, "", "stash", "list")
	if err != nil {
		return "stash list failed: " + err.Error()
	}
	if strings.TrimSpace(out) != "" {
		return "the stash is not empty"
	}
	out, err = runGit(dir, "", "worktree", "list", "--porcelain")
	if err != nil {
		return "worktree list failed: " + err.Error()
	}
	if countPrefix(out, "worktree ") != 1 {
		return "the clone has linked worktrees"
	}
	return ""
}

func cloneLocalTips(dir string) (tips map[string]bool, why string) {
	head, err := runGit(dir, "", "rev-parse", "--verify", "HEAD^{commit}")
	if err != nil {
		return nil, "HEAD is unknown: " + err.Error()
	}
	tips = map[string]bool{strings.TrimSpace(head): true}
	out, err := runGit(dir, "", "for-each-ref", "--format=%(refname)%09%(objecttype)%09%(objectname)%09%(*objecttype)%09%(*objectname)")
	if err != nil {
		return nil, "ref list failed: " + err.Error()
	}
	for _, line := range strings.Split(out, "\n") {
		if line == "" {
			continue
		}
		if why := addRefTip(tips, line); why != "" {
			return nil, why
		}
	}
	return tips, ""
}

func addRefTip(tips map[string]bool, line string) string {
	f := strings.Split(line, "\t")
	if len(f) != 5 {
		return "unknown ref line: " + line
	}
	if strings.HasPrefix(f[0], "refs/remotes/") {
		return ""
	}
	switch {
	case f[1] == "commit":
		tips[f[2]] = true
	case f[1] == "tag" && f[3] == "commit":
		tips[f[4]] = true
	default:
		return fmt.Sprintf("ref %s points to a %s, not to a commit", f[0], f[1])
	}
	return ""
}

func cloneOriginTips(dir string) (origin []string, why string) {
	out, err := runGit(dir, "", "for-each-ref", "--format=%(objectname)", "refs/remotes/origin/")
	if err != nil {
		return nil, "origin ref list failed: " + err.Error()
	}
	origin = strings.Fields(out)
	if len(origin) == 0 {
		return nil, "the clone has no remote-tracking ref of origin"
	}
	return origin, ""
}

func cloneAddReflog(dir string, tips map[string]bool) string {
	out, err := runGit(dir, "", "reflog", "show", "--format=%H", fmt.Sprintf("--max-count=%d", reflogDepth), "HEAD")
	if err != nil {
		return "reflog failed: " + err.Error()
	}
	for _, sha := range strings.Fields(out) {
		tips[sha] = true
	}
	return ""
}

func cloneUnreached(dir string, tips map[string]bool, origin []string) string {
	var in strings.Builder
	for sha := range tips {
		in.WriteString(sha + "\n")
	}
	for _, sha := range origin {
		in.WriteString("^" + sha + "\n")
	}
	out, err := runGit(dir, in.String(), "rev-list", "--max-count=1", "--stdin")
	if err != nil {
		return "rev-list failed: " + err.Error()
	}
	if sha := strings.TrimSpace(out); sha != "" {
		return "commit " + sha + " is in no remote-tracking ref of origin"
	}
	return ""
}

func countPrefix(s, prefix string) int {
	n := 0
	for _, line := range strings.Split(s, "\n") {
		if strings.HasPrefix(line, prefix) {
			n++
		}
	}
	return n
}

func bareBesideRepos(top string, repos []string) (string, error) {
	if fi, err := os.Lstat(top); err != nil {
		return "", err
	} else if !fi.IsDir() {
		return "", nil
	}
	isRepo := make(map[string]bool, len(repos))
	for _, r := range repos {
		isRepo[filepath.Clean(r)] = true
	}
	return findOutsideBare(filepath.Clean(top), isRepo)
}

func findOutsideBare(d string, isRepo map[string]bool) (string, error) {
	if isRepo[d] {
		return "", nil
	}
	entries, err := os.ReadDir(d)
	if err != nil {
		return "", err
	}
	if isRepoDir(entries) {
		return d, nil
	}
	for _, e := range entries {
		if !e.IsDir() || e.Name() == "node_modules" {
			continue
		}
		if found, err := findOutsideBare(filepath.Join(d, e.Name()), isRepo); err != nil || found != "" {
			return found, err
		}
	}
	return "", nil
}

func bareBesideWhy(unit string, repos []string) string {
	bare, err := bareBesideRepos(unit, repos)
	switch {
	case err != nil:
		return "cannot list the dirs of the unit for a bare repo: " + err.Error()
	case bare != "":
		return "a bare repo is in the unit outside every clone (it can be the origin of a clone here or in another unit, and it goes with the unit): " + bare
	}
	return ""
}
