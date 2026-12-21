package configguard

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/config"
	"github.com/sigmashakeinc/ssg-go/internal/winhide"
)

const (
	gitFimUserName  = "SigmaShake Config Guard"
	gitFimUserEmail = "configguard@localhost"
)

const gitOpTimeout = 15 * time.Second

const gitDiffMaxBytes = 256 << 10

func (w *Watcher) SetGitFimRoot(dir string) { w.gitFimRoot = dir }

func (w *Watcher) gitFimDir() string {
	if w.gitFimRoot != "" {
		return w.gitFimRoot
	}
	if w.blobRoot != "" {
		return filepath.Join(filepath.Dir(w.blobRoot), "fim")
	}
	return config.Path(w.domainDir(), "fim")
}

func (w *Watcher) gitEnabled() bool {
	return w != nil && w.gitAvailable.Load() && w.gitReady.Load()
}

func (w *Watcher) ensureGitRepo() {
	w.gitInitOnce.Do(func() {
		if _, err := exec.LookPath("git"); err != nil {
			return
		}
		w.gitAvailable.Store(true)

		dir := w.gitFimDir()
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return
		}
		if isGitWorkTree(dir) {
			w.gitReady.Store(true)
			return
		}
		if err := runGit(dir, "init", "--quiet"); err != nil {
			return
		}
		if !isGitWorkTree(dir) {
			return
		}
		w.gitReady.Store(true)
	})
}

func isGitWorkTree(dir string) bool {
	out, err := runGitOut(dir, "rev-parse", "--is-inside-work-tree")
	if err != nil {
		return false
	}
	return strings.TrimSpace(out) == "true"
}

func sanitizeRelPath(abs string) (string, bool) {
	if abs == "" {
		return "", false
	}
	rel := filepath.ToSlash(abs)
	if len(rel) >= 2 && rel[1] == ':' {
		rel = rel[2:]
	}
	rel = strings.TrimLeft(rel, "/")
	if rel == "" {
		return "", false
	}
	clean := filepath.ToSlash(filepath.Clean(rel))
	if clean == ".." || strings.HasPrefix(clean, "../") || strings.Contains(clean, "/../") {
		return "", false
	}
	if clean == "." || clean == "" {
		return "", false
	}
	return clean, true
}

func (w *Watcher) mirrorWrite(rel string, data []byte) string {
	repo := w.gitFimDir()
	dst := filepath.Join(repo, filepath.FromSlash(rel))
	if !withinDir(repo, dst) {
		return ""
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o700); err != nil {
		return ""
	}
	if err := os.WriteFile(dst, data, 0o600); err != nil {
		return ""
	}
	return rel
}

func (w *Watcher) mirrorRemove(rel string) {
	repo := w.gitFimDir()
	dst := filepath.Join(repo, filepath.FromSlash(rel))
	if !withinDir(repo, dst) {
		return
	}
	_ = os.Remove(dst)
}

func withinDir(parent, child string) bool {
	rel, err := filepath.Rel(parent, child)
	if err != nil {
		return false
	}
	rel = filepath.ToSlash(rel)
	return rel != ".." && !strings.HasPrefix(rel, "../")
}

func (w *Watcher) gitBaselineCommit(present map[string][]byte) {
	if !w.gitEnabled() {
		return
	}
	repo := w.gitFimDir()
	mirrored := 0
	for abs, data := range present {
		rel, ok := sanitizeRelPath(abs)
		if !ok {
			continue
		}
		if w.mirrorWrite(rel, data) != "" {
			mirrored++
		}
	}
	if mirrored == 0 {
		return
	}
	if err := runGit(repo, "add", "-A"); err != nil {
		return
	}
	if !w.gitHasStagedChanges(repo) {
		return
	}
	_ = w.gitCommit(repo, fmt.Sprintf("baseline: %d files", mirrored))
}

func (w *Watcher) gitDriftCommit(abs string, kind DriftKind, sev Severity, data []byte, deleted bool) {
	if !w.gitEnabled() {
		return
	}
	rel, ok := sanitizeRelPath(abs)
	if !ok {
		return
	}
	repo := w.gitFimDir()
	if deleted {
		w.mirrorRemove(rel)
	} else {
		if w.mirrorWrite(rel, data) == "" {
			return
		}
	}
	if err := runGit(repo, "add", "-A"); err != nil {
		return
	}
	if !w.gitHasStagedChanges(repo) {
		return
	}
	_ = w.gitCommit(repo, fmt.Sprintf("drift(%s,%s): %s", kind, sev, rel))
}

func (w *Watcher) gitAcceptCommit(abs string, data []byte, deleted bool) {
	if !w.gitEnabled() {
		return
	}
	rel, ok := sanitizeRelPath(abs)
	if !ok {
		return
	}
	repo := w.gitFimDir()
	if deleted {
		w.mirrorRemove(rel)
	} else {
		if w.mirrorWrite(rel, data) == "" {
			return
		}
	}
	if err := runGit(repo, "add", "-A"); err != nil {
		return
	}
	if !w.gitHasStagedChanges(repo) {
		return
	}
	_ = w.gitCommit(repo, fmt.Sprintf("accept: %s", rel))
}

func (w *Watcher) gitHasStagedChanges(repo string) bool {
	err := runGit(repo, "diff", "--cached", "--quiet")
	return err != nil
}

func (w *Watcher) gitCommit(repo, subject string) error {
	return runGit(repo,
		"-c", "user.name="+gitFimUserName,
		"-c", "user.email="+gitFimUserEmail,
		"-c", "commit.gpgsign=false",
		"commit", "--quiet", "--allow-empty-message", "-m", subject,
	)
}

func (w *Watcher) gitLogForRel(rel string) []gitCommitMeta {
	if !w.gitEnabled() || rel == "" {
		return nil
	}
	repo := w.gitFimDir()
	out, err := runGitOut(repo,
		"log", "--max-count=200", "--pretty=format:%H\x1f%h\x1f%ct\x1f%s", "--", rel)
	if err != nil {
		return nil
	}
	var metas []gitCommitMeta
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimRight(line, "\r")
		if line == "" {
			continue
		}
		parts := strings.SplitN(line, "\x1f", 4)
		if len(parts) < 4 {
			continue
		}
		var ts int64
		fmt.Sscan(parts[2], &ts)
		metas = append(metas, gitCommitMeta{
			FullHash:  parts[0],
			ShortHash: parts[1],
			UnixTS:    ts,
			Subject:   parts[3],
		})
	}
	return metas
}

type gitCommitMeta struct {
	FullHash  string
	ShortHash string
	UnixTS    int64
	Subject   string
}

func (w *Watcher) gitShowBytes(ref, rel string) ([]byte, bool) {
	if !w.gitEnabled() || ref == "" || rel == "" {
		return nil, false
	}
	repo := w.gitFimDir()
	out, err := runGitOutBytes(repo, "show", ref+":"+rel)
	if err != nil {
		return nil, false
	}
	return out, true
}

func (w *Watcher) gitBytesForContentHash(path, contentHash string) ([]byte, bool) {
	if !w.gitEnabled() || contentHash == "" {
		return nil, false
	}
	rel, ok := sanitizeRelPath(path)
	if !ok {
		return nil, false
	}
	for _, gc := range w.gitLogForRel(rel) {
		data, ok := w.gitShowBytes(gc.FullHash, rel)
		if !ok {
			continue
		}
		if hashBytes(data) == contentHash {
			return data, true
		}
	}
	return nil, false
}

const emptyTreeSHA = "4b825dc642cb6eb9a060e54bf8d69288fbee4904"

func (w *Watcher) Diff(path, fromRef, toRef string) (string, error) {
	if w == nil {
		return "", ErrGitUnavailable
	}
	w.ensureGitRepo()
	if !w.gitEnabled() {
		return "", ErrGitUnavailable
	}
	rel, ok := sanitizeRelPath(path)
	if !ok {
		return "", fmt.Errorf("configguard: path cannot be mirrored")
	}
	if !isSafeGitRef(fromRef) || !isSafeGitRef(toRef) {
		return "", fmt.Errorf("configguard: invalid git ref")
	}
	repo := w.gitFimDir()

	args := w.diffArgs(repo, fromRef, toRef, rel)

	out, err := runGitOut(repo, args...)
	if err != nil {
		return "", fmt.Errorf("configguard: git diff: %w", err)
	}
	if len(out) > gitDiffMaxBytes {
		out = out[:gitDiffMaxBytes] + "\n... (diff truncated)\n"
	}
	return out, nil
}

func (w *Watcher) diffArgs(repo, fromRef, toRef, rel string) []string {
	args := []string{"diff"}
	switch {
	case fromRef != "":
		args = append(args, fromRef)
		if toRef != "" {
			args = append(args, toRef)
		}
	case toRef != "":
		left := w.resolveDiffLeft(repo, toRef)
		args = append(args, left, toRef)
	}
	return append(args, "--", rel)
}

func (w *Watcher) resolveDiffLeft(repo, toRef string) string {
	parent := toRef + "^"
	if !isSafeGitRef(parent) {
		return emptyTreeSHA
	}
	out, err := runGitOut(repo, "rev-parse", "--verify", "--quiet", parent)
	if err == nil && strings.TrimSpace(out) != "" {
		return parent
	}
	return emptyTreeSHA
}

var ErrGitUnavailable = fmt.Errorf("configguard: git change-tracking unavailable")

func isSafeGitRef(ref string) bool {
	if ref == "" {
		return true
	}
	if len(ref) > 128 {
		return false
	}
	if strings.HasPrefix(ref, "-") {
		return false
	}
	for _, r := range ref {
		if !gitRefRuneOK(r) {
			return false
		}
	}
	return true
}

func gitRefRuneOK(r rune) bool {
	return (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || strings.ContainsRune("_-./~^", r)
}

func runGit(repo string, args ...string) error {
	_, err := runGitOutBytes(repo, args...)
	return err
}

func runGitOut(repo string, args ...string) (string, error) {
	b, err := runGitOutBytes(repo, args...)
	if err != nil {
		return "", err
	}
	return string(b), nil
}

func runGitOutBytes(repo string, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), gitOpTimeout)
	defer cancel()
	full := append([]string{"-C", repo, "-c", "core.longpaths=true"}, args...)
	cmd := exec.CommandContext(ctx, "git", full...)
	winhide.Hide(cmd)
	cmd.Env = []string{
		"GIT_TERMINAL_PROMPT=0",
		"GIT_PAGER=cat",
		"GIT_CONFIG_NOSYSTEM=1",
		"HOME=" + repo,
		"PATH=" + os.Getenv("PATH"),
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(stderr.String())
		if len(msg) > 200 {
			msg = msg[:200]
		}
		if msg != "" {
			return stdout.Bytes(), fmt.Errorf("git %s: %v (%s)", args[0], err, msg)
		}
		return stdout.Bytes(), fmt.Errorf("git %s: %v", args[0], err)
	}
	return stdout.Bytes(), nil
}
