package server

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/sigmashakeinc/ssg-go/internal/winhide"
)

const (
	terminalGitDiffCap     = 256 << 10
	terminalGitListCap     = 1 << 20
	terminalGitMaxFiles    = 2000
	terminalGitTimeout     = 8 * time.Second
	terminalGitEmptyTree   = "4b825dc642cb6eb9a060e54bf8d69288fbee4904"
	terminalBranchTTL      = 5 * time.Second
	terminalBranchCacheMax = 512
)

func (r *Router) registerTerminalGit() {
	r.mux.HandleFunc("GET /api/terminal/sessions/{id}/git", r.handleTerminalGit)
}

type terminalGitFile struct {
	Path string `json:"path"`
	X    string `json:"x"`
	Y    string `json:"y"`
}

type terminalGitNumstat struct {
	Path   string `json:"path"`
	Add    int    `json:"add"`
	Del    int    `json:"del"`
	Binary bool   `json:"binary"`
}

type terminalGitJSON struct { //goperf:ignore GP001 wire key order
	Repo            bool                 `json:"repo"`
	Branch          *string              `json:"branch"`
	Ahead           int                  `json:"ahead"`
	Behind          int                  `json:"behind"`
	Status          []terminalGitFile    `json:"status"`
	StatusTruncated bool                 `json:"statusTruncated,omitempty"`
	Numstat         []terminalGitNumstat `json:"numstat"`
	Diff            string               `json:"diff"`
	Truncated       bool                 `json:"truncated"`
	HeadSha         string               `json:"headSha"`
}

func (r *Router) handleTerminalGit(w http.ResponseWriter, req *http.Request) {
	id := strings.TrimSpace(req.PathValue("id"))
	sess := r.termHub.Get(id)
	if sess == nil {
		writeTerminalError(w, http.StatusNotFound, errCodeTermNotFound, "session not found")
		return
	}
	dir, ok := validGitCwd(sess.Cwd())
	if !ok {
		writeJSON(w, http.StatusOK, map[string]bool{"repo": false})
		return
	}
	ctx, cancel := context.WithTimeout(req.Context(), terminalGitTimeout)
	defer cancel()
	out, err := collectTerminalGit(ctx, dir)
	switch {
	case err == nil:
		writeJSON(w, http.StatusOK, out)
	case errors.Is(err, errTerminalGitNotRepo):
		writeJSON(w, http.StatusOK, map[string]bool{"repo": false})
	case errors.Is(err, exec.ErrNotFound):
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "git_unavailable"})
	default:
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "git_failed"})
	}
}

var errTerminalGitNotRepo = errors.New("not a git repository")

func validGitCwd(cwd string) (string, bool) {
	if cwd == "" || strings.ContainsRune(cwd, 0) || !filepath.IsAbs(cwd) {
		return "", false
	}
	resolved, err := filepath.EvalSymlinks(filepath.Clean(cwd))
	if err != nil {
		return "", false
	}
	fi, err := os.Stat(resolved)
	if err != nil || !fi.IsDir() {
		return "", false
	}
	return resolved, true
}

func collectTerminalGit(ctx context.Context, dir string) (terminalGitJSON, error) {
	res := terminalGitJSON{Repo: true, Status: []terminalGitFile{}, Numstat: []terminalGitNumstat{}}
	raw, _, err := runGitCapped(ctx, dir, terminalGitListCap, "status", "--porcelain=v2", "--branch", "-z")
	if err != nil {
		return res, err
	}
	head := parseGitStatusV2(raw)
	res.Branch, res.Ahead, res.Behind = head.branch, head.ahead, head.behind
	res.Status, res.StatusTruncated = head.files, head.truncated
	if res.Status == nil {
		res.Status = []terminalGitFile{}
	}
	base := terminalGitEmptyTree
	if head.sha != "" {
		base = head.sha
		res.HeadSha = head.sha
	}
	raw, _, err = runGitCapped(ctx, dir, terminalGitListCap, "diff", "--numstat", "-z", "--no-renames", "--no-ext-diff", "--no-textconv", base)
	if err != nil {
		return res, err
	}
	res.Numstat = parseGitNumstat(raw)
	raw, cut, err := runGitCapped(ctx, dir, terminalGitDiffCap, "diff", "--no-color", "--no-renames", "--no-ext-diff", "--no-textconv", base)
	if err != nil {
		return res, err
	}
	res.Diff, res.Truncated = trimToUTF8(raw), cut
	return res, nil
}

func trimToUTF8(b []byte) string {
	for i := 0; i < utf8.UTFMax && len(b) > 0; i++ {
		r, size := utf8.DecodeLastRune(b)
		if r != utf8.RuneError || size != 1 {
			break
		}
		b = b[:len(b)-1]
	}
	return string(b)
}

func gitEnv() []string {
	env := make([]string, 0, 32)
	for _, kv := range os.Environ() {
		if !strings.HasPrefix(kv, "GIT_") {
			env = append(env, kv)
		}
	}
	return append(env, "GIT_TERMINAL_PROMPT=0", "GIT_OPTIONAL_LOCKS=0")
}

func runGitCapped(ctx context.Context, dir string, limit int, args ...string) (out []byte, cut bool, err error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	full := append([]string{"--no-optional-locks", "-c", "core.fsmonitor=false"}, args...)
	cmd := exec.CommandContext(ctx, "git", full...)
	cmd.Dir = dir
	cmd.Env = gitEnv()
	cmd.Stderr = io.Discard
	cmd.WaitDelay = 2 * time.Second
	winhide.Hide(cmd)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, false, err
	}
	if err := cmd.Start(); err != nil {
		return nil, false, err
	}
	buf, readErr := io.ReadAll(io.LimitReader(stdout, int64(limit)+1))
	if len(buf) > limit {
		buf, cut = buf[:limit], true
		cancel()
	}
	waitErr := cmd.Wait()
	if cut {
		return buf, true, nil
	}
	if readErr != nil {
		return nil, false, readErr
	}
	if waitErr != nil {
		var ee *exec.ExitError
		if errors.As(waitErr, &ee) && ee.ExitCode() == 128 && ctx.Err() == nil {
			return nil, false, errTerminalGitNotRepo
		}
		return nil, false, waitErr
	}
	return buf, false, nil
}

type gitStatusHead struct {
	branch        *string
	sha           string
	ahead, behind int
	files         []terminalGitFile
	truncated     bool
}

func parseGitStatusV2(raw []byte) gitStatusHead {
	var h gitStatusHead
	recs := strings.Split(string(raw), "\x00")
	for i := 0; i < len(recs); i++ {
		rec := recs[i]
		if rec == "" {
			continue
		}
		switch rec[0] {
		case '#':
			parseGitStatusHeader(&h, rec)
		case '1':
			h.addFile(rec, 9, 8)
		case '2':
			h.addFile(rec, 10, 9)
			i++
		case 'u':
			h.addFile(rec, 11, 10)
		case '?':
			if len(rec) > 2 {
				h.push(terminalGitFile{Path: rec[2:], X: "?", Y: "?"})
			}
		}
	}
	return h
}

func parseGitStatusHeader(h *gitStatusHead, rec string) {
	f := strings.Fields(rec)
	if len(f) < 3 {
		return
	}
	switch f[1] {
	case "branch.oid":
		if f[2] != "(initial)" {
			h.sha = f[2]
		}
	case "branch.head":
		if f[2] != "(detached)" {
			name := strings.TrimPrefix(rec, "# branch.head ")
			h.branch = &name
		}
	case "branch.ab":
		if len(f) >= 4 {
			h.ahead, _ = strconv.Atoi(strings.TrimPrefix(f[2], "+"))
			h.behind, _ = strconv.Atoi(strings.TrimPrefix(f[3], "-"))
		}
	}
}

func (h *gitStatusHead) addFile(rec string, n, p int) {
	f := strings.SplitN(rec, " ", n)
	if len(f) != n || len(f[1]) != 2 {
		return
	}
	h.push(terminalGitFile{Path: f[p], X: gitStateChar(f[1][0]), Y: gitStateChar(f[1][1])})
}

func (h *gitStatusHead) push(f terminalGitFile) {
	if len(h.files) >= terminalGitMaxFiles {
		h.truncated = true
		return
	}
	h.files = append(h.files, f)
}

func gitStateChar(c byte) string {
	if c == '.' {
		return " "
	}
	return string(c)
}

func parseGitNumstat(raw []byte) []terminalGitNumstat {
	out := []terminalGitNumstat{}
	for _, rec := range bytes.Split(raw, []byte{0}) {
		f := strings.SplitN(string(rec), "\t", 3)
		if len(f) != 3 || f[2] == "" {
			continue
		}
		if len(out) >= terminalGitMaxFiles {
			break
		}
		e := terminalGitNumstat{Path: f[2]}
		if f[0] == "-" || f[1] == "-" {
			e.Binary = true
		} else {
			e.Add, _ = strconv.Atoi(f[0])
			e.Del, _ = strconv.Atoi(f[1])
		}
		out = append(out, e)
	}
	return out
}

var terminalGitNow = time.Now

type branchCacheEntry struct {
	branch *string
	at     time.Time
}

var (
	branchCacheMu sync.Mutex
	branchCache   = map[string]branchCacheEntry{}
)

func terminalBranch(cwd string) *string {
	if cwd == "" || !filepath.IsAbs(cwd) {
		return nil
	}
	now := terminalGitNow()
	branchCacheMu.Lock()
	if e, ok := branchCache[cwd]; ok && now.Sub(e.at) < terminalBranchTTL {
		branchCacheMu.Unlock()
		return e.branch
	}
	branchCacheMu.Unlock()

	b := readGitBranch(cwd)

	branchCacheMu.Lock()
	defer branchCacheMu.Unlock()
	if len(branchCache) >= terminalBranchCacheMax {
		for k, e := range branchCache {
			if now.Sub(e.at) >= terminalBranchTTL {
				delete(branchCache, k)
			}
		}
	}
	branchCache[cwd] = branchCacheEntry{branch: b, at: now}
	return b
}

func readGitBranch(cwd string) *string {
	dir := filepath.Clean(cwd)
	for i := 0; i < 64; i++ {
		gitPath := filepath.Join(dir, ".git")
		if fi, err := os.Stat(gitPath); err == nil {
			gitDir, ok := resolveGitDir(dir, gitPath, fi.IsDir())
			if !ok {
				return nil
			}
			return parseGitHead(readSmallFile(filepath.Join(gitDir, "HEAD")))
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return nil
		}
		dir = parent
	}
	return nil
}

func resolveGitDir(dir, gitPath string, isDir bool) (string, bool) {
	if isDir {
		return gitPath, true
	}
	rest, ok := strings.CutPrefix(readSmallFile(gitPath), "gitdir:")
	if !ok {
		return "", false
	}
	gitDir := strings.TrimSpace(rest)
	if !filepath.IsAbs(gitDir) {
		gitDir = filepath.Join(dir, gitDir)
	}
	return gitDir, true
}

func parseGitHead(head string) *string {
	ref, ok := strings.CutPrefix(head, "ref:")
	if !ok {
		return nil
	}
	name := strings.TrimPrefix(strings.TrimSpace(ref), "refs/heads/")
	if name == "" {
		return nil
	}
	return &name
}

func readSmallFile(path string) string {
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	b, _ := io.ReadAll(io.LimitReader(f, 1024))
	line, _, _ := strings.Cut(string(b), "\n")
	return strings.TrimSpace(line)
}
