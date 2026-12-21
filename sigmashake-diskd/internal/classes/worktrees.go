package classes

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/sigmashakeinc/diskd/internal/core"
	"github.com/sigmashakeinc/diskd/internal/guard"
	"github.com/sigmashakeinc/diskd/internal/proc"
)

const (
	wtClassName   = "worktrees"
	wtLandedAge   = 6 * time.Hour
	wtUnlandedAge = 96 * time.Hour
	wtLockStale   = 2 * time.Hour

	wtMainRef = "refs/remotes/origin/main"

	wtFetchTimeout  = 120 * time.Second
	wtGitTimeout    = 5 * time.Minute
	wtRemoveTimeout = 20 * time.Minute
	wtHelpTimeout   = 30 * time.Second
)

const wtWorkers = 16

var wtMaxRemovals = 60

var wtWindow = 64

type wtEnvKey struct{}

func wtWithEnv(ctx context.Context, env ...string) context.Context {
	return context.WithValue(ctx, wtEnvKey{}, env)
}

var wtRebuildable = map[string]bool{
	"node_modules": true, "dist": true, "build": true, ".cache": true, "coverage": true,
	"bin": true, "out": true, "target": true, ".next": true, ".turbo": true,
}

var wtOpNames = []string{"rebase-merge", "rebase-apply", "MERGE_HEAD", "CHERRY_PICK_HEAD", "REVERT_HEAD", "BISECT_LOG", "sequencer", "index.lock"}

var wtCountCutoff = time.Date(9999, time.January, 1, 0, 0, 0, 0, time.UTC)

var wtProbeRenames = wtDirInUseRenames

var errWtProbeStuck = errors.New("worktrees: rename probe could not restore the directory")

type WtCmdResult struct {
	Stdout []byte
	Stderr []byte
	Code   int
}

type WtRunner func(ctx context.Context, dir, name string, args ...string) (WtCmdResult, error)

func ExecWtRunner(ctx context.Context, dir, name string, args ...string) (WtCmdResult, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Dir = dir
	ceiling := filepath.Dir(filepath.Clean(dir))
	if real, err := filepath.EvalSymlinks(ceiling); err == nil {
		ceiling = real
	}
	cmd.Env = GitEnv(os.Environ(), ceiling)
	if extra, ok := ctx.Value(wtEnvKey{}).([]string); ok {
		cmd.Env = append(cmd.Env, extra...)
	}
	cmd.WaitDelay = 10 * time.Second
	var so, se bytes.Buffer
	cmd.Stdout, cmd.Stderr = &so, &se
	err := cmd.Run()
	res := WtCmdResult{Stdout: so.Bytes(), Stderr: se.Bytes()}
	var ee *exec.ExitError
	if errors.As(err, &ee) && ctx.Err() == nil {
		res.Code = ee.ExitCode()
		return res, nil
	}
	return res, err
}

type Worktrees struct {
	Runner    WtRunner
	WtBin     string
	DevkitBin string
	InUse     func(dir string) (bool, error)
	LockPath  string
}

func NewWorktrees() core.Class { return Worktrees{} }

func (Worktrees) Name() string { return wtClassName }

type wtEntry struct {
	path, head, branch string
	locked, prunable   bool
	lockReason         string
}

func wtParseList(out []byte) []wtEntry {
	var list []wtEntry
	var cur *wtEntry
	flush := func() {
		if cur != nil {
			list = append(list, *cur)
			cur = nil
		}
	}
	for _, line := range strings.Split(string(out), "\n") {
		line = strings.TrimSuffix(line, "\r")
		switch {
		case strings.HasPrefix(line, "worktree "):
			flush()
			cur = &wtEntry{path: strings.TrimPrefix(line, "worktree ")}
		case line == "":
			flush()
		case cur != nil:
			wtSetField(cur, line)
		}
	}
	flush()
	return list
}

func wtSetField(cur *wtEntry, line string) {
	switch {
	case strings.HasPrefix(line, "HEAD "):
		cur.head = strings.TrimPrefix(line, "HEAD ")
	case strings.HasPrefix(line, "branch refs/heads/"):
		cur.branch = strings.TrimPrefix(line, "branch refs/heads/")
	case wtIsFlag(line, "locked"):
		cur.locked = true
		cur.lockReason = strings.TrimSpace(strings.TrimPrefix(line, "locked"))
	case wtIsFlag(line, "prunable"):
		cur.prunable = true
	}
}

func wtIsFlag(line, name string) bool {
	return line == name || strings.HasPrefix(line, name+" ")
}

func wtLower(s string) string {
	if runtime.GOOS == "windows" {
		return strings.ToLower(s)
	}
	return s
}

func wtBelow(base, p string) ([]string, bool) {
	rel, err := filepath.Rel(wtLower(base), wtLower(p))
	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return nil, false
	}
	return strings.Split(rel, string(filepath.Separator)), true
}

func wtGlob(pattern, name string) bool {
	ok, err := filepath.Match(pattern, name)
	return err == nil && ok
}

func wtInRoots(path string, o core.Options) bool {
	forms := proc.Roots(path)
	p := forms[len(forms)-1]
	_, wsHead := wtIsWsHead(p, o.RunScratch)
	return wtIsMonoSibling(p, o.Mono) ||
		wtUnderRunDir(filepath.Join(o.Home, ".sigmashake"), p, true) ||
		wtUnderRunDir(filepath.Join(o.Home, ".cache"), p, false) ||
		wsHead
}

func wtIsMonoSibling(p, mono string) bool { return wtIsSiblingOf(p, mono, "sigmashake-mono.") }

func wtIsSiblingOf(p, repo, prefix string) bool {
	if !strings.HasPrefix(wtLower(filepath.Base(p)), wtLower(prefix)) {
		return false
	}
	for _, m := range proc.Roots(repo) {
		for _, par := range proc.Roots(filepath.Dir(m)) {
			if wtLower(filepath.Dir(p)) == wtLower(par) {
				return true
			}
		}
	}
	return false
}

func wtUnderRunDir(base, p string, govTest bool) bool {
	for _, b := range proc.Roots(base) {
		seg, ok := wtBelow(b, p)
		if !ok || len(seg) < 2 {
			continue
		}
		if wtGlob("mono-run-*", seg[0]) || (govTest && seg[0] == "mesh-gov-test") {
			return true
		}
	}
	return false
}

func wtResolveBin(configured, home string, lookPath func(string) (string, error)) string {
	if configured != "" {
		return configured
	}
	name := "wt"
	if runtime.GOOS == "windows" {
		name = "wt.exe"
	}
	p := filepath.Join(home, ".local", "bin", name)
	if fi, err := os.Stat(p); err == nil && fi.Mode().IsRegular() {
		return p
	}
	if p, err := lookPath("wt"); err == nil && p != "" {
		return p
	}
	return ""
}

func wtDevkitBinDir(configured, home string) string {
	if configured != "" {
		return configured
	}
	var data string
	switch {
	case os.Getenv("SIGMASHAKE_TEST_DIR") != "":
		data = filepath.Join(os.Getenv("SIGMASHAKE_TEST_DIR"), ".sigmashake")
	case os.Getenv("SIGMASHAKE_HOME") != "":
		abs, err := filepath.Abs(os.Getenv("SIGMASHAKE_HOME"))
		if err != nil {
			return ""
		}
		data = abs
	case home != "":
		data = filepath.Join(home, ".sigmashake")
	default:
		return ""
	}
	return filepath.Join(data, "devkit", "bin")
}

func wtCapCandidates(first, devkitDir, goos string) []string {
	list := []string{first}
	if devkitDir == "" {
		return list
	}
	name := "wt"
	if goos == "windows" {
		name = "wt.exe"
	}
	p := filepath.Join(devkitDir, name)
	fi, err := os.Stat(p)
	if err != nil || !fi.Mode().IsRegular() {
		return list
	}
	if filepath.Clean(p) == filepath.Clean(first) {
		return list
	}
	if fi0, err := os.Stat(first); err == nil && os.SameFile(fi0, fi) {
		return list
	}
	return append(list, p)
}

func wtVerifyHelp(text string) string {
	if !strings.Contains(text, "wt remove") || !strings.Contains(text, "wt narrow") {
		return "the help text has no wt remove and wt narrow"
	}
	return ""
}

func wtRenameProbe(dir string, rename func(oldPath, newPath string) error) (bool, error) {
	probe := dir + ".diskd-probe"
	if err := rename(dir, probe); err != nil {
		return true, nil
	}
	if err := rename(probe, dir); err != nil {
		return true, fmt.Errorf("%w: %s is now %s: %v", errWtProbeStuck, dir, probe, err)
	}
	return false, nil
}

func wtAdminDir(dir string) string {
	p := filepath.Join(dir, ".git")
	fi, err := os.Lstat(p)
	switch {
	case err != nil:
		return ""
	case fi.IsDir():
		return p
	case !fi.Mode().IsRegular() || fi.Size() > 4096:
		return ""
	}
	data, err := os.ReadFile(p)
	if err != nil {
		return ""
	}
	rest, ok := strings.CutPrefix(strings.TrimSpace(string(data)), "gitdir: ")
	if !ok || rest == "" {
		return ""
	}
	if !filepath.IsAbs(rest) {
		rest = filepath.Join(dir, rest)
	}
	return rest
}

func wtAdminMtime(admin string) (time.Time, error) {
	var newest time.Time
	for _, n := range []string{"HEAD", "index"} {
		fi, err := os.Lstat(filepath.Join(admin, n))
		if err != nil {
			if n == "index" && errors.Is(err, fs.ErrNotExist) {
				continue
			}
			return newest, err
		}
		if fi.ModTime().After(newest) {
			newest = fi.ModTime()
		}
	}
	return newest, nil
}

type wtLockBody struct {
	PID       *float64 `json:"pid"`
	StartedAt *float64 `json:"startedAt"`
}

func wtLockText(now time.Time) []byte {
	return []byte(fmt.Sprintf(`{"pid":%d,"startedAt":%d}`, os.Getpid(), now.UnixMilli()))
}

func wtCreateExclusive(path string, body []byte) (bool, error) {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		if errors.Is(err, fs.ErrExist) {
			return false, nil
		}
		return false, err
	}
	_, werr := f.Write(body)
	cerr := f.Close()
	if werr != nil {
		return false, werr
	}
	return cerr == nil, cerr
}

func wtReadLock(path string) (wtLockBody, bool) {
	var b wtLockBody
	data, err := os.ReadFile(path)
	if err != nil {
		return b, false
	}
	_ = json.Unmarshal(data, &b)
	return b, true
}

func wtLockDead(path string, now time.Time, alive func(int) bool) bool {
	b, ok := wtReadLock(path)
	if !ok {
		return true
	}
	var started time.Time
	if b.StartedAt != nil {
		started = time.UnixMilli(int64(*b.StartedAt))
	} else {
		fi, err := os.Stat(path)
		if err != nil {
			return true
		}
		started = fi.ModTime()
	}
	if now.Sub(started) >= wtLockStale {
		return true
	}
	if b.PID == nil || *b.PID < 1 || *b.PID != math.Trunc(*b.PID) || *b.PID > math.MaxInt32 {
		return false
	}
	pid := int(*b.PID)
	return pid == os.Getpid() || !alive(pid)
}

func wtAcquireLock(path string, now time.Time, alive func(int) bool) (bool, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return false, err
	}
	body := wtLockText(now)
	ok, err := wtCreateExclusive(path, body)
	if ok || err != nil {
		return ok, err
	}
	if !wtLockDead(path, now, alive) {
		return false, nil
	}
	_ = os.Remove(path)
	return wtCreateExclusive(path, body)
}

func wtOwnsLock(path string) bool {
	b, ok := wtReadLock(path)
	return ok && b.PID != nil && *b.PID == float64(os.Getpid())
}

func wtRenewLock(path string, now time.Time) {
	if !wtOwnsLock(path) {
		return
	}
	tmp := path + ".diskd-tmp"
	if err := os.WriteFile(tmp, wtLockText(now), 0o600); err != nil {
		return
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
	}
}

var wtHeldLocks sync.Map

func wtLockKey(path string) string { return wtLower(filepath.Clean(path)) }

func wtReleaseLock(path string) {
	wtHeldLocks.Delete(wtLockKey(path))
	if wtOwnsLock(path) {
		_ = os.Remove(path)
	}
}

func wtOpInProgress(admin string) string {
	for _, n := range wtOpNames {
		_, err := os.Lstat(filepath.Join(admin, n))
		switch {
		case err == nil:
			return "git operation in progress: " + n
		case !errors.Is(err, fs.ErrNotExist):
			return "git operation check failed: " + err.Error()
		}
	}
	return ""
}

type wtCand struct {
	path, head, branch, rule, admin string
	kind, unlock                    string
	newest                          time.Time
	idle, minIdle                   time.Duration
	dirt, busySkipped               bool
}

type wtTick struct {
	w        Worktrees
	g        *guard.Guard
	o        core.Options
	log      io.Writer
	run      WtRunner
	inUse    func(string) (bool, error)
	inUseNow func(string) (bool, error)
	lockPath string
	haveLock bool
	res      core.Result

	wtBin string
	done  int
	stale bool

	runSuffix string
	runTrees  []string

	orph wtOrphanState

	repos    []string
	r        *wtRepo
	workers  int
	cache    *wtCache
	liveOnce sync.Once
	claims   []string
	claimErr error
	units    []string
	unitsErr error
	cwdForms [][]string
	cwdErr   error
	snapOnce sync.Once
	snap     *proc.Snapshot
	snapErr  error

	unitsReported bool
}

type wtRepo struct {
	path       string
	mainOnce   sync.Once
	mainCommit string
	mainTree   string
	mainWhy    string
	proofOnce  sync.Once
	proofEnv   []string
	proofDir   string
	proofWhy   string
}

func (t *wtTick) logf(format string, args ...any) {
	fmt.Fprintf(t.log, "worktrees: "+format+"\n", args...)
}

func (t *wtTick) keep(path, reason string) {
	t.res.Kept = append(t.res.Kept, core.Item{Class: wtClassName, Path: path, Reason: reason})
	if t.o.Debug != nil {
		fmt.Fprintf(t.o.Debug, "worktrees: kept %s: %s\n", path, reason)
	}
}

func (t *wtTick) cmd(ctx context.Context, timeout time.Duration, dir, name string, args ...string) (WtCmdResult, error) {
	c, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	return t.run(c, dir, name, args...)
}

func (t *wtTick) git(ctx context.Context, dir string, args ...string) (WtCmdResult, error) {
	full := append([]string{"-C", dir, "--no-optional-locks", "-c", "core.fsmonitor=false"}, args...)
	return t.cmd(ctx, wtGitTimeout, dir, "git", full...)
}

func wtFailure(r WtCmdResult, err error) string {
	if err != nil {
		return err.Error()
	}
	if r.Code != 0 {
		return fmt.Sprintf("exit %d: %s", r.Code, wtFirstLine(r.Stderr))
	}
	return ""
}

func wtFirstLine(b []byte) string {
	s := strings.TrimSpace(string(b))
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = s[:i]
	}
	if len(s) > 200 {
		s = s[:200]
	}
	return s
}

func wtWarning(r WtCmdResult) string {
	if w := wtFirstLine(r.Stderr); w != "" {
		return "git status warned, so its answer is not complete: " + w
	}
	return ""
}

func (t *wtTick) dirty(ctx context.Context, dir string) string {
	r, err := t.git(ctx, dir, "status", "--porcelain", "-z", "--untracked-files=all")
	if f := wtFailure(r, err); f != "" {
		return "git status failed: " + f
	}
	if w := wtWarning(r); w != "" {
		return w
	}
	if len(bytes.TrimRight(r.Stdout, "\x00\r\n ")) > 0 {
		return wtDirtyWhy
	}
	return ""
}

func (t *wtTick) protectedIgnored(ctx context.Context, dir string) string {
	r, err := t.git(ctx, dir, "status", "--porcelain", "-z", "--ignored", "--untracked-files=normal")
	if f := wtFailure(r, err); f != "" {
		return "git status --ignored failed: " + f
	}
	if w := wtWarning(r); w != "" {
		return w
	}
	for _, ent := range bytes.Split(r.Stdout, []byte{0}) {
		if why := t.ignoredEntryProtected(dir, string(ent)); why != "" {
			return why
		}
	}
	return ""
}

func wtHasRebuildableSeg(rel string) bool {
	for _, seg := range strings.Split(rel, "/") {
		if wtRebuildable[seg] {
			return true
		}
	}
	return false
}

func (t *wtTick) ignoredEntryProtected(dir, ent string) string {
	rel, found := strings.CutPrefix(ent, "!! ")
	if !found {
		return ""
	}
	isDir := strings.HasSuffix(rel, "/")
	rel = strings.TrimSuffix(rel, "/")
	if wtHasRebuildableSeg(rel) {
		return ""
	}
	abs := filepath.Join(dir, filepath.FromSlash(rel))
	if cerr := t.g.Check(abs); cerr != nil {
		return fmt.Sprintf("ignored path %s is protected: %v", rel, cerr)
	}
	if !isDir {
		return ""
	}
	return t.dirProtected(abs, rel, "ignored", true)
}

func (t *wtTick) untrackedProtected(ctx context.Context, dir string) string {
	r, err := t.git(ctx, dir, "ls-files", "-z", "--others", "--exclude-standard")
	if f := wtFailure(r, err); f != "" {
		return "git ls-files failed: " + f
	}
	if w := wtWarning(r); w != "" {
		return w
	}
	for _, ent := range bytes.Split(r.Stdout, []byte{0}) {
		rel := string(ent)
		if rel == "" {
			continue
		}
		isDir := strings.HasSuffix(rel, "/")
		rel = strings.TrimSuffix(rel, "/")
		abs := filepath.Join(dir, filepath.FromSlash(rel))
		if cerr := t.g.Check(abs); cerr != nil {
			return fmt.Sprintf("untracked path %s is protected: %v", rel, cerr)
		}
		if isDir {
			if why := t.dirProtected(abs, rel, "untracked", false); why != "" {
				return why
			}
		}
	}
	return ""
}

func (t *wtTick) dirProtected(abs, rel, kind string, skipRebuildable bool) string {
	var hit error
	werr := filepath.WalkDir(abs, t.dirWalker(abs, &hit, skipRebuildable))
	if hit != nil {
		return fmt.Sprintf("%s path inside %s is protected: %v", kind, rel, hit)
	}
	if werr != nil {
		return fmt.Sprintf("%s directory %s is unreadable: %v", kind, rel, werr)
	}
	return ""
}

func (t *wtTick) dirWalker(abs string, hit *error, skipRebuildable bool) fs.WalkDirFunc {
	return func(p string, d fs.DirEntry, e error) error {
		if e != nil {
			return e
		}
		if p == abs {
			return nil
		}
		if skipRebuildable && d.IsDir() && wtRebuildable[d.Name()] {
			return filepath.SkipDir
		}
		if cerr := t.g.Check(p); cerr != nil {
			*hit = cerr
			return cerr
		}
		return nil
	}
}

func (t *wtTick) landed(ctx context.Context, dir string) (rule, reason string) {
	commit, _, why := t.origin(ctx)
	if why != "" {
		return "", why
	}
	r, err := t.git(ctx, dir, "merge-base", "--is-ancestor", "HEAD", commit)
	switch {
	case err != nil:
		return "", "ancestor check failed: " + err.Error()
	case r.Code == 0:
		return "ancestor", ""
	case r.Code != 1:
		return "", "ancestor check failed: " + wtFailure(r, nil)
	}
	return "", ""
}

func wtIsObjectID(s string) bool {
	if len(s) != 40 && len(s) != 64 {
		return false
	}
	for _, c := range s {
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}

func (t *wtTick) origin(ctx context.Context) (commit, tree, why string) {
	rp := t.r
	rp.mainOnce.Do(func() {
		id := func(rev string) (string, bool) {
			r, err := t.git(ctx, rp.path, "rev-parse", "--verify", rev)
			if f := wtFailure(r, err); f != "" {
				rp.mainWhy = "rev-parse of origin/main failed: " + f
				return "", false
			}
			v := strings.TrimSpace(string(r.Stdout))
			if !wtIsObjectID(v) {
				rp.mainWhy = "rev-parse of origin/main gave an unexpected answer"
				return "", false
			}
			return v, true
		}
		c, ok := id(wtMainRef + "^{commit}")
		if !ok {
			return
		}
		tr, ok := id(c + "^{tree}")
		if !ok {
			return
		}
		rp.mainCommit, rp.mainTree = c, tr
	})
	return rp.mainCommit, rp.mainTree, rp.mainWhy
}

func (t *wtTick) proofObjects(ctx context.Context) (env []string, why string) {
	rp := t.r
	rp.proofOnce.Do(func() {
		r, err := t.git(ctx, rp.path, "rev-parse", "--path-format=absolute", "--git-path", "objects")
		if f := wtFailure(r, err); f != "" {
			rp.proofWhy = "the object dir of the repo is unknown: " + f
			return
		}
		real := strings.TrimSpace(string(r.Stdout))
		if !filepath.IsAbs(real) || strings.ContainsAny(real, "\"") || strings.ContainsRune(real, os.PathListSeparator) {
			rp.proofWhy = "the object dir of the repo cannot be given to git as an alternate: " + real
			return
		}
		dir, err := os.MkdirTemp("", "diskd-wt-proof-")
		if err != nil {
			rp.proofWhy = "scratch object dir failed: " + err.Error()
			return
		}
		rp.proofDir = dir
		rp.proofEnv = []string{"GIT_OBJECT_DIRECTORY=" + dir, "GIT_ALTERNATE_OBJECT_DIRECTORIES=" + real}
	})
	return rp.proofEnv, rp.proofWhy
}

func (t *wtTick) cleanProof() {
	if t.r != nil && t.r.proofDir != "" {
		_ = os.RemoveAll(t.r.proofDir)
		t.r.proofDir = ""
	}
}

func (t *wtTick) contentLanded(ctx context.Context, dir string) (bool, string) {
	env, why := t.proofObjects(ctx)
	if why != "" {
		return false, "merge-tree failed: " + why
	}
	commit, tree, why := t.origin(ctx)
	if why != "" {
		return false, why
	}
	r, err := t.git(wtWithEnv(ctx, env...), dir, "merge-tree", "--write-tree", commit, "HEAD")
	if err != nil {
		return false, "merge-tree failed: " + err.Error()
	}
	if r.Code == 1 {
		return false, ""
	}
	if r.Code != 0 {
		return false, "merge-tree failed: " + wtFailure(r, nil)
	}
	merged := strings.TrimSpace(strings.SplitN(string(r.Stdout), "\n", 2)[0])
	return merged != "" && merged == tree, ""
}

func (t *wtTick) busy(dir string) (reason string, fatal error) { return wtBusyWith(t.inUse, dir) }

func (t *wtTick) busyNow(dir string) (reason string, fatal error) { return wtBusyWith(t.inUseNow, dir) }

func wtBusyWith(inUse func(string) (bool, error), dir string) (reason string, fatal error) {
	b, err := inUse(dir)
	switch {
	case errors.Is(err, errWtProbeStuck):
		return "", err
	case err != nil:
		return "process check failed: " + err.Error(), nil
	case b:
		return "a process has its cwd inside", nil
	}
	return "", nil
}

func (t *wtTick) screen(e wtEntry) string {
	if e.locked {
		return "locked"
	}
	if e.prunable {
		return "prunable"
	}
	if !t.inRoots(e.path) {
		return "outside the approved roots"
	}
	if fi, err := os.Lstat(e.path); err != nil || !fi.IsDir() {
		return "directory missing"
	}
	for _, f := range proc.Roots(e.path) {
		if err := t.g.Check(f); err != nil {
			return "guard: " + err.Error()
		}
	}
	return ""
}

func (t *wtTick) identify(ctx context.Context, path string) (head, admin, why string) {
	r, err := t.git(ctx, path, "rev-parse", "HEAD", "--absolute-git-dir")
	if f := wtFailure(r, err); f != "" {
		return "", "", "git rev-parse failed: " + f
	}
	lines := strings.Split(strings.TrimSpace(string(r.Stdout)), "\n")
	if len(lines) != 2 {
		return "", "", "git rev-parse gave an unexpected answer"
	}
	head, admin = strings.TrimSpace(lines[0]), strings.TrimSpace(lines[1])
	if why := wtOpInProgress(admin); why != "" {
		return "", "", why
	}
	return head, admin, ""
}

func (t *wtTick) preflight(ctx context.Context, c *wtCand) (string, error) {
	if why := wtOpInProgress(c.admin); why != "" {
		return why + " (before the removal)", nil
	}
	r, err := t.git(ctx, c.path, "rev-parse", "HEAD")
	if f := wtFailure(r, err); f != "" {
		return "git rev-parse failed before the removal: " + f, nil
	}
	if strings.TrimSpace(string(r.Stdout)) != c.head {
		return "HEAD moved before the removal", nil
	}
	return t.stillIdle(ctx, c, "before the removal")
}

func (t *wtTick) stillIdle(ctx context.Context, c *wtCand, when string) (string, error) {
	st, why := t.status(ctx, c.path)
	if why != "" {
		return why + " (" + when + ")", nil
	}
	if c.rule != "" && !c.dirt && st.dirty() {
		return wtDirtyWhy + " (" + when + ")", nil
	}
	newest, err := wtAdminMtime(c.admin)
	if err == nil {
		newest, err = wtClock(c.path, newest, st)
	}
	switch {
	case err != nil:
		return "mtime unreadable " + when + ": " + err.Error(), nil
	case t.o.Now.Sub(newest) < c.minIdle:
		return wtIdleWhy(c.minIdle) + " (" + when + ")", nil
	}
	why, fatal := t.busyNow(c.path)
	if why != "" {
		why += " (" + when + ")"
	}
	return why, fatal
}

type wtOutcome struct {
	Removed       bool   `json:"removed"`
	BranchOutcome string `json:"branch_outcome"`
	Error         string `json:"error"`
}

func (c *wtCand) reason() string {
	text := "work not landed, idle " + c.idle.Round(time.Hour).String()
	if c.rule != "" {
		text = "landed (" + c.rule + ")"
		if c.dirt {
			text += ", dirt covered by the proof"
		}
	}
	if c.kind != "" {
		text += ", " + c.kind
	}
	return text
}

func (t *wtTick) removeOne(ctx context.Context, c *wtCand, wtBin string) (done bool, fatal error) {
	size, err := core.DirSize(c.path)
	if err != nil {
		t.keep(c.path, "size unreadable: "+err.Error())
		return false, nil
	}
	reason := c.reason()
	if t.o.DryRun {
		return t.dryRemove(c, size, reason), nil
	}
	wtRenewLock(t.lockPath, time.Now())
	arch, stop, fatal := t.removeOneProve(ctx, c)
	if stop {
		return false, fatal
	}
	branch, ok := t.removeOneWt(ctx, c, wtBin, arch)
	if !ok {
		return false, nil
	}
	reason = removeOneReason(reason, c, branch, arch)
	if arch.label != "" {
		t.verifyArchiveAfter(ctx, c, arch)
	}
	t.res.Removed = append(t.res.Removed, core.Item{Class: wtClassName, Path: c.path, Reason: reason, Bytes: size, Archive: arch.label})
	t.res.FreedBytes += size
	t.logf("removed %s %d bytes (%s)", c.path, size, reason)
	return true, nil
}

func (t *wtTick) removeOneProve(ctx context.Context, c *wtCand) (arch wtArchived, stop bool, fatal error) {
	why, fatal := t.preflight(ctx, c)
	if fatal != nil || why != "" {
		if why != "" {
			t.keep(c.path, why)
		}
		return wtArchived{}, true, fatal
	}
	arch, why, fatal = t.archiveAndClean(ctx, c)
	if fatal != nil || why != "" {
		if why != "" {
			t.cache.note(c.path, t.r.mainCommit, c.head, c.newest)
			t.keep(c.path, why)
		}
		return wtArchived{}, true, fatal
	}
	return arch, false, nil
}

func (t *wtTick) removeOneWt(ctx context.Context, c *wtCand, wtBin string, arch wtArchived) (branch string, ok bool) {
	refused := t.unlockStaleClaude(ctx, c)
	if refused == "" {
		branch, refused = t.wtRemove(ctx, c, wtBin)
	}
	if refused != "" {
		switch {
		case arch.label != "" && !arch.dirty && arch.created:
			refused += " (" + t.dropRefOfRefusedTree(ctx, c, arch) + ")"
		case arch.label != "" && arch.dirty:
			refused += " (the work is kept on " + arch.label + wtSnapshotNote + ")"
		case arch.label != "":
			refused += " (the work is kept on " + arch.label + ")"
		}
		t.keep(c.path, refused)
		return "", false
	}
	if _, serr := os.Lstat(c.path); !errors.Is(serr, fs.ErrNotExist) {
		t.keep(c.path, "wt remove left the directory")
		t.res.Errors = append(t.res.Errors, "worktrees: wt remove reported success but "+c.path+" remains")
		return "", false
	}
	return branch, true
}

func (t *wtTick) dropRefOfRefusedTree(ctx context.Context, c *wtCand, arch wtArchived) string {
	_, serr := os.Lstat(c.path)
	head, why := "", ""
	if serr == nil {
		head, why = t.resolve(ctx, c.path, "HEAD")
	}
	if serr != nil || why != "" || head != arch.commit {
		t.res.Errors = append(t.res.Errors, "worktrees: wt remove refused for "+c.path+", and diskd cannot prove that the tree is still on the host, so the work is kept on "+arch.label)
		return "the tree may be gone, the work is kept on " + arch.label
	}
	return t.dropSnapshotRef(ctx, c, arch)
}

func removeOneReason(reason string, c *wtCand, branch string, arch wtArchived) string {
	if branch != "" {
		reason += ", branch " + branch
	}
	if arch.label == "" {
		return reason
	}
	if c.branch != "" && arch.label == c.branch {
		return reason + ", archived on branch " + arch.label + " (wt switch " + arch.label + " restores it)"
	}
	return reason + ", archived on " + arch.label
}

func (t *wtTick) archiveAndClean(ctx context.Context, c *wtCand) (arch wtArchived, why string, fatal error) {
	if c.dirt {
		return t.landedClean(ctx, c)
	}
	arch, why = t.archive(ctx, c)
	if why != "" {
		return wtArchived{}, why, nil
	}
	if arch.dirty {
		if why, fatal = t.stillIdle(ctx, c, "after the snapshot"); why != "" || fatal != nil {
			note := t.dropSnapshotRef(ctx, c, arch)
			if why != "" {
				why += " (" + note + ")"
			}
			return wtArchived{}, why, fatal
		}
		if why := t.cleanForRemoval(ctx, c); why != "" {
			return wtArchived{}, why + " (the snapshot is on " + arch.label + ")", nil
		}
		t.logf("archived the changes of %s on %s", c.path, arch.label)
	}
	return arch, "", nil
}

func (t *wtTick) verifyArchiveAfter(ctx context.Context, c *wtCand, arch wtArchived) {
	rev := arch.label
	if !strings.HasPrefix(rev, wtArchivePrefix) {
		rev = "refs/heads/" + rev
	}
	got, why := t.resolve(ctx, t.r.path, rev)
	switch {
	case why != "":
		t.res.Errors = append(t.res.Errors, fmt.Sprintf("worktrees: after the removal of %s the archive %s does not resolve: %s", c.path, arch.label, why))
	case !arch.dirty && got != c.head:
		t.res.Errors = append(t.res.Errors, fmt.Sprintf("worktrees: after the removal of %s the archive %s holds %s, not %s", c.path, arch.label, got, c.head))
	}
}

func (t *wtTick) dryRemove(c *wtCand, size int64, reason string) bool {
	if _, _, gerr := t.g.RemoveFilesOlder(c.path, 0, wtCountCutoff, nil); gerr != nil {
		t.keep(c.path, "guard: "+gerr.Error())
		return false
	}
	note := ""
	if c.busySkipped {
		note = "; busy check skipped (dry run)"
	}
	verb := "would remove"
	if c.rule == "" {
		verb = "would archive and remove"
	}
	t.res.Removed = append(t.res.Removed, core.Item{Class: wtClassName, Path: c.path, Reason: "dry run: " + verb + ", " + reason + note, Bytes: size})
	t.res.FreedBytes += size
	t.logf("would wt remove %s %d bytes (%s)", c.path, size, reason)
	return true
}

func wtRemoveArgs(c *wtCand) []string {
	args := []string{"remove", "--no-hooks", "--format", "json"}
	if c.branch != "" && c.rule != "ancestor" {
		args = append(args, "--no-delete-branch")
	}
	return append(args, c.path)
}

func (t *wtTick) wtRemove(ctx context.Context, c *wtCand, wtBin string) (branch, refused string) {
	r, err := t.cmd(ctx, wtRemoveTimeout, t.r.path, wtBin, wtRemoveArgs(c)...)
	var out []wtOutcome
	_ = json.Unmarshal(r.Stdout, &out)
	if why := wtRefusal(r, err, out); why != "" {
		return "", why
	}
	if len(out) == 1 {
		return out[0].BranchOutcome, ""
	}
	return "", ""
}

func wtRefusal(r WtCmdResult, err error, out []wtOutcome) string {
	one := len(out) == 1
	if err != nil || r.Code != 0 {
		msg := wtFailure(r, err)
		if one && out[0].Error != "" {
			msg = out[0].Error
		}
		return "wt remove refused: " + msg
	}
	if one && (out[0].Error != "" || !out[0].Removed) {
		msg := out[0].Error
		if msg == "" {
			msg = "wt did not remove the worktree"
		}
		return "wt remove refused: " + msg
	}
	return ""
}

func (w Worktrees) Run(ctx context.Context, g *guard.Guard, o core.Options, enough func() bool) (core.Result, error) {
	t := w.runNewTick(g, o)
	if err := t.runInit(); err != nil {
		return t.res, err
	}
	t.repos = wtRepos(o)
	if len(t.repos) == 0 {
		return t.res, errors.New("worktrees: Mono is empty")
	}
	t.workers = wtWorkerCount(o.MemFree)
	t.cache = loadWtCache(o.StateDir)
	err := t.tick(ctx, enough)
	if t.haveLock {
		wtReleaseLock(t.lockPath)
	}
	if !o.DryRun && o.RunID == "" {
		if serr := t.cache.save(); serr != nil {
			t.logf("the verdict cache was not saved: %v", serr)
		}
	}
	return t.res, err
}

func (w Worktrees) runNewTick(g *guard.Guard, o core.Options) *wtTick {
	t := &wtTick{w: w, g: g, o: o, log: o.Log, run: w.Runner, inUse: w.InUse, lockPath: w.LockPath, res: core.Result{Class: wtClassName}}
	if t.log == nil {
		t.log = io.Discard
	}
	if t.run == nil {
		t.run = ExecWtRunner
	}
	t.inUseNow = w.InUse
	if t.inUse == nil {
		t.inUse, t.inUseNow = wtDirInUse, wtDirInUse
		if !wtProbeRenames {
			t.inUse, t.inUseNow = t.snapInUse, t.freshInUse
		}
	}
	if t.o.Now.IsZero() {
		t.o.Now = time.Now()
	}
	if t.lockPath == "" {
		t.lockPath = filepath.Join(o.Home, ".sigmashake", "worktrees", "scan.lock")
	}
	return t
}

func wtRepos(o core.Options) []string {
	var out []string
	for _, r := range append([]string{o.Mono}, o.Repos...) {
		if r == "" {
			continue
		}
		dup := false
		for _, have := range out {
			dup = dup || wtLower(filepath.Clean(have)) == wtLower(filepath.Clean(r))
		}
		if !dup {
			out = append(out, r)
		}
	}
	return out
}

func wtIsPrimary(path string, primary []string) bool {
	for _, f := range proc.Roots(path) {
		for _, p := range primary {
			if wtLower(f) == wtLower(p) {
				return true
			}
		}
	}
	return false
}

func (t *wtTick) tick(ctx context.Context, enough func() bool) error {
	for _, repo := range t.repos {
		t.r = &wtRepo{path: repo}
		stop, err := t.tickRepo(ctx, enough)
		t.cleanProof()
		if stop || err != nil {
			return err
		}
	}
	return nil
}

func (t *wtTick) tickRepo(ctx context.Context, enough func() bool) (stop bool, err error) {
	t.fetchMain(ctx)
	todo, err := t.pending(ctx)
	if err != nil {
		return false, err
	}
	window := max(wtWindow, 1)
	for start := 0; start < len(todo); start += window {
		if err := ctx.Err(); err != nil {
			return true, err
		}
		if t.capped() {
			return true, nil
		}
		batch := todo[start:min(start+window, len(todo))]
		if stop, err := t.consume(ctx, batch, t.evaluateBatch(ctx, batch), enough); stop {
			return true, err
		}
	}
	return false, nil
}

func (t *wtTick) fetchMain(ctx context.Context) {
	if t.o.DryRun {
		t.logf("dry run: no git fetch, the tick uses the local origin/main")
		return
	}
	r, err := t.cmd(ctx, wtFetchTimeout, t.r.path, "git", "-C", t.r.path, "fetch", "origin", "main", "--quiet")
	if f := wtFailure(r, err); f != "" {
		t.logf("fetch failed, the tick uses the local origin/main: %s", f)
	}
}

func (t *wtTick) pending(ctx context.Context) ([]wtEntry, error) {
	r, err := t.git(ctx, t.r.path, "worktree", "list", "--porcelain")
	if f := wtFailure(r, err); f != "" {
		return nil, fmt.Errorf("worktrees: git worktree list failed: %s", f)
	}
	var todo []wtEntry
	for _, e := range wtWithoutPrimary(wtParseList(r.Stdout), t.r.path) {
		if t.o.InVolume(e.path) && (t.o.RunID == "" || t.wtRunMatch(e)) {
			todo = append(todo, e)
		}
	}
	return todo, nil
}

func (t *wtTick) evaluateBatch(ctx context.Context, batch []wtEntry) []wtVerdict {
	verdicts := make([]wtVerdict, len(batch))
	var next atomic.Int64
	var wg sync.WaitGroup
	for range min(max(t.workers, 1), len(batch)) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				i := int(next.Add(1)) - 1
				if i >= len(batch) {
					return
				}
				verdicts[i] = t.evaluate(ctx, batch[i])
			}
		}()
	}
	wg.Wait()
	return verdicts
}

func (t *wtTick) consume(ctx context.Context, batch []wtEntry, verdicts []wtVerdict, enough func() bool) (stop bool, err error) {
	t.stale = false
	if t.unitsErr != nil && !t.unitsReported {
		t.unitsReported = true
		t.res.Errors = append(t.res.Errors, "worktrees: the active systemd user units cannot be listed, so the class keeps every worktree: "+t.unitsErr.Error())
	}
	for i, e := range batch {
		if err := ctx.Err(); err != nil {
			return true, err
		}
		if t.capped() {
			break
		}
		if stop, err := t.handle(ctx, e, verdicts[i], enough); stop {
			return true, err
		}
	}
	return false, nil
}

func (t *wtTick) handle(ctx context.Context, e wtEntry, v wtVerdict, enough func() bool) (stop bool, err error) {
	c, err := t.admit(ctx, e, v)
	if err != nil {
		return true, err
	}
	if c == nil {
		return false, nil
	}
	if !t.o.DryRun {
		if ok, err := t.prepareApply(ctx); !ok {
			return true, err
		}
		t.stale = true
	}
	return t.removeStep(ctx, c, enough)
}

func (t *wtTick) admit(ctx context.Context, e wtEntry, v wtVerdict) (*wtCand, error) {
	if v.c != nil && t.stale {
		v = t.evaluate(ctx, e)
	}
	if v.fatal != nil {
		t.logf("stop: %v", v.fatal)
		return nil, v.fatal
	}
	if v.c == nil {
		t.keep(e.path, v.why)
	}
	return v.c, nil
}

func (t *wtTick) prepareApply(ctx context.Context) (ok bool, err error) {
	if t.wtBin == "" && !t.resolveWt(ctx) {
		return false, nil
	}
	return t.takeLock()
}

func (t *wtTick) resolveWt(ctx context.Context) bool {
	wtBin := wtResolveBin(t.w.WtBin, t.o.Home, exec.LookPath)
	if wtBin == "" {
		t.res.Errors = append(t.res.Errors, "worktrees: wt not found in ~/.local/bin or PATH")
		return false
	}
	h, herr := t.cmd(ctx, wtHelpTimeout, t.r.path, wtBin, "help")
	if f := wtFailure(h, herr); f != "" {
		t.res.Errors = append(t.res.Errors, "worktrees: "+wtBin+" help failed: "+f)
		return false
	}
	if f := wtVerifyHelp(string(h.Stdout) + "\n" + string(h.Stderr)); f != "" {
		t.res.Errors = append(t.res.Errors, "worktrees: "+wtBin+" is not the worktrunk wt: "+f)
		return false
	}
	t.wtBin = wtBin
	return true
}

func (t *wtTick) takeLock() (ok bool, err error) {
	if t.haveLock {
		return true, nil
	}
	key := wtLockKey(t.lockPath)
	if _, held := wtHeldLocks.LoadOrStore(key, struct{}{}); held {
		t.keep(t.lockPath, "scan lock of sigmashake-worktrees is busy: class skipped")
		return false, nil
	}
	ok, lerr := wtAcquireLock(t.lockPath, time.Now(), wtPidAlive)
	if lerr != nil {
		wtHeldLocks.Delete(key)
		return false, fmt.Errorf("worktrees: scan lock: %w", lerr)
	}
	if !ok {
		wtHeldLocks.Delete(key)
		t.keep(t.lockPath, "scan lock of sigmashake-worktrees is busy: class skipped")
		return false, nil
	}
	t.haveLock = true
	return true, nil
}

func (t *wtTick) removeStep(ctx context.Context, c *wtCand, enough func() bool) (stop bool, err error) {
	removed, fatal := t.removeOne(ctx, c, t.wtBin)
	if fatal != nil {
		t.logf("stop: %v", fatal)
		return true, fatal
	}
	if removed {
		t.done++
		if enough != nil && enough() {
			return true, nil
		}
	}
	return false, nil
}
