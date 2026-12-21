package classes

import (
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/sigmashakeinc/diskd/internal/core"
	"github.com/sigmashakeinc/diskd/internal/guard"
	"github.com/sigmashakeinc/diskd/internal/proc"
)

const (
	wtStPrimary   = "primary"
	wtStClean     = "clean"
	wtStDirty     = "dirty"
	wtStUntracked = "untracked"
	wtStUnpushed  = "unpushed"
	wtStUnmerged  = "unmerged"
	wtStLocked    = "locked"
	wtStInUse     = "in_use"
	wtStLiveRun   = "live_run"
	wtStStale     = "stale"
	wtStActive    = "active"
	wtStPrunable  = "prunable"
	wtStProtected = "protected"
)

var (
	ErrWtNoDenylist = errors.New("worktrees operator: no denylist, so nothing can be judged")
	ErrWtNoRepo     = errors.New("worktrees operator: no repo is set")
	ErrWtBusy       = errors.New("worktrees operator: the worktrees lock is held by another run")
	ErrWtDryRun     = errors.New("worktrees operator: apply needs options with no DryRun")
	ErrWtTooMany    = errors.New("worktrees operator: more items than the limit of one run")
)

type WtRow struct {
	//goperf:ignore GP001 the serialized field order is fixed
	Path          string   `json:"path"`
	Branch        string   `json:"branch"`
	Head          string   `json:"head"`
	IdleSeconds   int64    `json:"idle_seconds"`
	States        []string `json:"states"`
	Removable     bool     `json:"removable"`
	Reason        string   `json:"reason"`
	DeleteAt      int64    `json:"delete_at"`
	DeleteRule    string   `json:"delete_rule"`
	KeptReason    string   `json:"kept_reason"`
	ArchiveFirst  bool     `json:"archive_first"`
	LockReason    string   `json:"lock_reason,omitempty"`
	LockClaudePid int      `json:"lock_claude_pid,omitempty"`
	LockStale     bool     `json:"lock_stale,omitempty"`
}

type WtRepoView struct {
	Repo   string  `json:"repo"`
	Linked int     `json:"linked"`
	Error  string  `json:"error,omitempty"`
	Rows   []WtRow `json:"rows"`
}

type WtCap struct {
	MaxWorktrees     int    `json:"max_worktrees"`
	Default          int    `json:"default"`
	Min              int    `json:"min"`
	Max              int    `json:"max"`
	Source           string `json:"source"`
	File             string `json:"file"`
	FileError        string `json:"file_error,omitempty"`
	MinFreeGiB       int    `json:"min_free_gib"`
	TickRemovalLimit int    `json:"tick_removal_limit"`

	Bin   string   `json:"bin,omitempty"`
	Tried []string `json:"tried,omitempty"`
}

type WtView struct {
	Repos    []WtRepoView `json:"repos"`
	Cap      *WtCap       `json:"cap"`
	CapError string       `json:"cap_error,omitempty"`
}

type WtItem struct {
	Repo   string `json:"repo"`
	Path   string `json:"path"`
	Head   string `json:"head"`
	Reason string `json:"reason"`
}

type WtKept struct {
	Repo   string   `json:"repo"`
	Path   string   `json:"path"`
	States []string `json:"states"`
	Reason string   `json:"reason"`
}

type WtPlan struct {
	PlanID string   `json:"plan_id"`
	Items  []WtItem `json:"items"`
	Kept   []WtKept `json:"kept"`
	Limit  int      `json:"limit"`
	Errors []string `json:"errors"`
}

type WtApplyKept struct {
	Path   string `json:"path"`
	Reason string `json:"reason"`
}

type WtApplyResult struct {
	Removed []WtItem      `json:"removed"`
	Kept    []WtApplyKept `json:"kept"`
	Errors  []string      `json:"errors"`
}

type WtCapError struct {
	Code int
	Text string
}

func (e *WtCapError) Error() string {
	return fmt.Sprintf("wt limits refused with exit %d: %s", e.Code, e.Text)
}

func (e *WtCapError) Refused() bool { return e.Code == 2 }

type WtOperator struct {
	W    Worktrees
	Deny *guard.Denylist
	O    core.Options
}

type wtOp struct {
	*wtTick
	deny      *guard.Denylist
	deadlines bool
	lrOnce    sync.Once
	lrNames   *liveRunNames
	lrErr     error
}

func (op WtOperator) open() (*wtOp, error) {
	if op.Deny == nil {
		return nil, ErrWtNoDenylist
	}
	t := op.W.runNewTick(nil, op.O)
	t.repos = wtRepos(op.O)
	if len(t.repos) == 0 {
		return nil, ErrWtNoRepo
	}
	t.workers = wtWorkerCount(op.O.MemFree)
	return &wtOp{wtTick: t, deny: op.Deny}, nil
}

func (t *wtOp) openRepo(ctx context.Context, repo string) ([]wtEntry, error) {
	t.r = &wtRepo{path: repo}
	r, err := t.git(ctx, repo, "worktree", "list", "--porcelain")
	if f := wtFailure(r, err); f != "" {
		return nil, fmt.Errorf("git worktree list failed: %s", f)
	}
	entries := wtParseList(r.Stdout)
	roots := make([]string, 0, len(entries))
	for _, e := range entries {
		roots = append(roots, e.path)
	}
	t.g = guard.New(t.deny, roots, true, nil)
	return entries, nil
}

func (t *wtOp) isPrimary(i int, e wtEntry, repo string) bool {
	return i == 0 || wtIsPrimary(e.path, proc.Roots(repo))
}

type wtAcc struct {
	states, why []string
	ok          string
	deferBusy   bool
}

func (a *wtAcc) note(state string) { a.states = append(a.states, state) }

func (a *wtAcc) block(state, why string) {
	a.states = append(a.states, state)
	a.why = append(a.why, why)
}

func (t *wtOp) judge(ctx context.Context, e wtEntry, fresh bool) (WtRow, error) {
	row := WtRow{Path: e.path, Branch: e.branch, Head: e.head, States: []string{}}
	if e.prunable {
		row.States = []string{wtStPrunable}
		row.Reason = "the directory is gone: git worktree prune fixes it"
		row.KeptReason = row.Reason
		return row, nil
	}
	var a wtAcc
	if e.locked {
		a.block(wtStLocked, "locked")
		row.LockReason = e.lockReason
		if l, ok := wtParseClaudeLock(e.lockReason); ok {
			row.LockClaudePid, row.LockStale = l.pid, wtClaudeLockStale(l)
		}
	}
	fatal := t.judgeGit(ctx, e, &row, &a, fresh)
	row.States = append(row.States, a.states...)
	switch {
	case fatal != nil:
		row.Reason = fatal.Error()
	case len(a.why) > 0:
		row.Reason = strings.Join(a.why, "; ")
	default:
		row.Removable = true
		row.Reason = a.ok
		if a.deferBusy {
			row.Reason += "; the process check runs at apply"
		}
	}
	return row, fatal
}

func (t *wtOp) judgeGit(ctx context.Context, e wtEntry, row *WtRow, a *wtAcc, fresh bool) error {
	if why := t.screen(wtEntry{path: e.path}); why != "" {
		a.block(wtStProtected, why)
		return nil
	}
	if why := wtSeatWhy(e.path, e.branch); why != "" {
		a.block(wtStProtected, why)
		return nil
	}
	head, admin, why := t.identify(ctx, e.path)
	if why != "" {
		state := wtStProtected
		if strings.HasPrefix(why, "git operation") {
			state = wtStActive
		}
		a.block(state, why)
		return nil
	}
	row.Head = head
	idle := t.judgeIdle(ctx, e.path, admin, row, a)
	clean := t.judgeStatus(ctx, e.path, a)
	t.judgePushed(ctx, e.path, a)
	rule := t.judgeLanded(ctx, e.path, clean, a)
	if err := t.judgeBusy(e.path, fresh, a); err != nil {
		return err
	}
	t.judgeLive(ctx, e.path, a)
	if len(a.why) == 0 {
		if why := t.protectedIgnored(ctx, e.path); why != "" {
			a.block(wtStProtected, why)
		}
	}
	a.ok = fmt.Sprintf("landed (%s), on a remote branch, clean, idle %s", rule, idle.Round(time.Hour))
	return nil
}

func (t *wtOp) judgeIdle(ctx context.Context, path, admin string, row *WtRow, a *wtAcc) time.Duration {
	age, _ := t.ages(ctx)
	newest, young, err := wtOpTreeMtime(path, t.o.Now, age)
	if err == nil {
		var adm time.Time
		if adm, err = wtAdminMtime(admin); adm.After(newest) {
			newest = adm
		}
	}
	if err != nil {
		a.block(wtStActive, "mtime unreadable: "+err.Error())
		return 0
	}
	idle := max(t.o.Now.Sub(newest), 0)
	row.IdleSeconds = int64(idle / time.Second)
	if young || idle < age {
		a.block(wtStActive, wtIdleWhy(age))
	} else {
		a.note(wtStStale)
	}
	return idle
}

func (t *wtOp) judgeStatus(ctx context.Context, path string, a *wtAcc) (clean bool) {
	r, err := t.git(ctx, path, "status", "--porcelain", "-z", "--untracked-files=all")
	if f := wtFailure(r, err); f != "" {
		a.block(wtStDirty, "git status failed: "+f)
		return false
	}
	if w := wtWarning(r); w != "" {
		a.block(wtStDirty, w)
		return false
	}
	tracked, untracked := wtPorcelainKinds(r.Stdout)
	if tracked {
		a.block(wtStDirty, "uncommitted changes")
	}
	if untracked {
		a.block(wtStUntracked, "untracked files that .gitignore does not hide")
	}
	clean = !tracked && !untracked
	if clean {
		a.note(wtStClean)
	}
	return clean
}

func wtPorcelainKinds(out []byte) (tracked, untracked bool) {
	for _, f := range bytes.Split(out, []byte{0}) {
		switch {
		case len(f) < 3:
		case f[0] == '?' && f[1] == '?':
			untracked = true
		default:
			tracked = true
		}
	}
	return tracked, untracked
}

func (t *wtOp) judgePushed(ctx context.Context, path string, a *wtAcc) {
	r, err := t.git(ctx, path, "for-each-ref", "--contains", "HEAD", "--count=1", "--format=%(refname)", "refs/remotes/")
	if f := wtFailure(r, err); f != "" {
		a.block(wtStUnpushed, "the remote branch check failed: "+f)
		return
	}
	if strings.TrimSpace(string(r.Stdout)) == "" {
		a.block(wtStUnpushed, "HEAD is on no remote branch")
	}
}

func (t *wtOp) judgeLanded(ctx context.Context, path string, clean bool, a *wtAcc) string {
	rule, why := t.landed(ctx, path)
	if why == "" && rule == "" && clean {
		rule, _, why = t.classifyPatch(ctx, path)
	}
	switch {
	case why != "":
		a.block(wtStUnmerged, why)
	case rule == "":
		a.block(wtStUnmerged, "HEAD is not in origin/main")
	}
	return rule
}

func (t *wtOp) judgeBusy(path string, fresh bool, a *wtAcc) error {
	if wtProbeRenames && !fresh {
		a.deferBusy = true
		return nil
	}
	check := t.busy
	if fresh {
		check = t.busyNow
	}
	why, fatal := check(path)
	if fatal != nil {
		return fatal
	}
	if why != "" {
		a.block(wtStInUse, why)
	}
	return nil
}

func (t *wtOp) judgeLive(ctx context.Context, path string, a *wtAcc) {
	if why := t.liveWhy(ctx, path); why != "" {
		a.block(wtStLiveRun, why)
		return
	}
	t.lrOnce.Do(func() { t.lrNames, t.lrErr = loadLiveRunNames(t.o.Home, t.o.Now) })
	if t.lrErr != nil {
		a.block(wtStLiveRun, "the state files of the live runs cannot be read: "+t.lrErr.Error())
		return
	}
	if file := t.lrNames.namedBy(path); file != "" {
		a.block(wtStLiveRun, "a live run names it: "+file)
	}
}

func (t *wtOp) repoRows(ctx context.Context, repo string, fresh bool) ([]WtRow, error) {
	entries, err := t.openRepo(ctx, repo)
	if err != nil {
		return nil, err
	}
	rows := make([]WtRow, len(entries))
	fatals := make([]error, len(entries))
	var next atomic.Int64
	var wg sync.WaitGroup
	for range min(max(t.workers, 1), len(entries)) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				i := int(next.Add(1)) - 1
				if i >= len(entries) {
					return
				}
				rows[i], fatals[i] = t.rowOf(ctx, repo, i, entries[i], fresh)
			}
		}()
	}
	wg.Wait()
	t.cleanProof()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return rows, errors.Join(fatals...)
}

func (t *wtOp) rowOf(ctx context.Context, repo string, i int, e wtEntry, fresh bool) (WtRow, error) {
	if err := ctx.Err(); err != nil {
		return WtRow{}, err
	}
	if t.isPrimary(i, e, repo) {
		return WtRow{Path: e.path, Branch: e.branch, Head: e.head, States: []string{wtStPrimary}, Reason: "primary checkout", KeptReason: "primary checkout"}, nil
	}
	row, err := t.judge(ctx, e, fresh)
	if err == nil && t.deadlines && !e.prunable {
		t.rowDeadline(ctx, e, &row)
	}
	return row, err
}

func (t *wtOp) rowDeadline(ctx context.Context, e wtEntry, row *WtRow) {
	d := t.deadline(ctx, e)
	if !d.DeleteAt.IsZero() {
		row.DeleteAt = d.DeleteAt.UnixMilli()
	}
	row.DeleteRule, row.KeptReason, row.ArchiveFirst = d.Rule, d.KeptReason, d.ArchiveFirst
}

func wtRowHas(r WtRow, state string) bool { return slices.Contains(r.States, state) }

func (op WtOperator) View(ctx context.Context) (WtView, error) {
	t, err := op.open()
	if err != nil {
		return WtView{}, err
	}
	view := WtView{Repos: []WtRepoView{}}
	t.deadlines = true
	t.run = wtMemoRunner(t.run)
	for _, repo := range t.repos {
		rows, rerr := t.repoRows(ctx, repo, false)
		if cerr := ctx.Err(); cerr != nil {
			return view, cerr
		}
		rv := WtRepoView{Repo: repo, Rows: []WtRow{}}
		if rerr != nil {
			rv.Error = rerr.Error()
		}
		for _, r := range rows {
			rv.Rows = append(rv.Rows, r)
			if !wtRowHas(r, wtStPrimary) && !wtRowHas(r, wtStPrunable) {
				rv.Linked++
			}
		}
		view.Repos = append(view.Repos, rv)
	}
	if c, cerr := op.Cap(ctx); cerr != nil {
		view.CapError = cerr.Error()
	} else {
		view.Cap = &c
	}
	return view, nil
}

func (op WtOperator) Plan(ctx context.Context) (WtPlan, error) {
	plan := WtPlan{Items: []WtItem{}, Kept: []WtKept{}, Errors: []string{}, Limit: wtMaxRemovals}
	t, err := op.open()
	if err != nil {
		return plan, err
	}
	for _, repo := range t.repos {
		rows, rerr := t.repoRows(ctx, repo, false)
		if cerr := ctx.Err(); cerr != nil {
			return plan, cerr
		}
		if rerr != nil {
			plan.Errors = append(plan.Errors, repo+": "+rerr.Error())
		}
		for _, r := range rows {
			switch {
			case wtRowHas(r, wtStPrimary):
			case r.Removable:
				plan.Items = append(plan.Items, WtItem{Repo: repo, Path: r.Path, Head: r.Head, Reason: r.Reason})
			default:
				plan.Kept = append(plan.Kept, WtKept{Repo: repo, Path: r.Path, States: r.States, Reason: r.Reason})
			}
		}
	}
	slices.SortFunc(plan.Items, func(a, b WtItem) int {
		return cmp.Or(cmp.Compare(a.Repo, b.Repo), cmp.Compare(a.Path, b.Path), cmp.Compare(a.Head, b.Head))
	})
	if len(plan.Items) > plan.Limit {
		for _, it := range plan.Items[plan.Limit:] {
			plan.Kept = append(plan.Kept, WtKept{Repo: it.Repo, Path: it.Path, States: []string{wtStClean, wtStStale},
				Reason: fmt.Sprintf("it can go, but one run removes at most %d worktrees: plan again after this run", plan.Limit)})
		}
		plan.Items = plan.Items[:plan.Limit]
	}
	plan.PlanID = wtPlanID(plan.Items)
	return plan, nil
}

func wtPlanID(items []WtItem) string {
	h := sha256.New()
	for _, it := range items {
		fmt.Fprintf(h, "%s\x00%s\x00%s\n", it.Repo, it.Path, it.Head)
	}
	return hex.EncodeToString(h.Sum(nil))
}

func (op WtOperator) Apply(ctx context.Context, items []WtItem) (WtApplyResult, error) {
	res := WtApplyResult{Removed: []WtItem{}, Kept: []WtApplyKept{}, Errors: []string{}}
	if err := op.applyGuard(len(items)); err != nil {
		return res, err
	}
	t, err := op.open()
	if err != nil || len(items) == 0 {
		return res, err
	}
	t.r = &wtRepo{path: t.repos[0]}
	if err := t.lockForApply(ctx); err != nil {
		return res, err
	}
	defer wtReleaseLock(t.lockPath)
	for _, repo := range t.repos {
		if err := t.applyRepo(ctx, repo, items, &res); err != nil {
			return res, err
		}
	}
	t.keepUnknownRepos(items, &res)
	return res, nil
}

func (op WtOperator) applyGuard(count int) error {
	switch {
	case op.O.DryRun:
		return ErrWtDryRun
	case count > wtMaxRemovals:
		return fmt.Errorf("%w: %d items, the limit is %d", ErrWtTooMany, count, wtMaxRemovals)
	}
	return nil
}

func (t *wtOp) lockForApply(ctx context.Context) error {
	ok, perr := t.prepareApply(ctx)
	switch {
	case ok:
		return nil
	case perr != nil:
		return perr
	case len(t.res.Errors) > 0:
		return errors.New(t.res.Errors[0])
	}
	return ErrWtBusy
}

func (t *wtOp) keepUnknownRepos(items []WtItem, res *WtApplyResult) {
	for _, it := range items {
		if !slices.ContainsFunc(t.repos, func(r string) bool { return wtSamePath(r, it.Repo) }) {
			res.Kept = append(res.Kept, WtApplyKept{Path: it.Path, Reason: "its repo is not set for the operator"})
		}
	}
}

func wtSamePath(a, b string) bool { return wtLower(filepath.Clean(a)) == wtLower(filepath.Clean(b)) }

func (t *wtOp) applyRepo(ctx context.Context, repo string, items []WtItem, res *WtApplyResult) error {
	attempted := false
	for _, it := range items {
		if !wtSamePath(repo, it.Repo) {
			continue
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		ran, err := t.applyOne(ctx, it, res)
		attempted = attempted || ran
		if err != nil {
			res.Errors = append(res.Errors, err.Error())
			return err
		}
	}
	t.cleanProof()
	if attempted {
		r, err := t.git(ctx, repo, "worktree", "prune")
		if f := wtFailure(r, err); f != "" {
			res.Errors = append(res.Errors, "git worktree prune failed: "+f)
		}
	}
	return nil
}

func (t *wtOp) applyOne(ctx context.Context, it WtItem, res *WtApplyResult) (ran bool, fatal error) {
	keep := func(why string) { res.Kept = append(res.Kept, WtApplyKept{Path: it.Path, Reason: why}) }
	entries, err := t.openRepo(ctx, it.Repo)
	if err != nil {
		keep(err.Error())
		return false, nil
	}
	i := slices.IndexFunc(entries, func(e wtEntry) bool { return sameDir(e.path, it.Path) })
	if i < 0 {
		keep("it is not a worktree of the repo any more")
		return false, nil
	}
	if t.isPrimary(i, entries[i], it.Repo) {
		keep("primary checkout")
		return false, nil
	}
	row, fatal := t.judge(ctx, entries[i], true)
	t.cleanProof()
	switch {
	case fatal != nil:
		return false, fatal
	case !row.Removable:
		keep(row.Reason)
		return false, nil
	case row.Head != it.Head:
		keep("HEAD moved since the plan")
		return false, nil
	}
	wtRenewLock(t.lockPath, time.Now())
	if why := t.removeWorktree(ctx, entries[i].path); why != "" {
		keep(why)
		return true, nil
	}
	res.Removed = append(res.Removed, it)
	return true, nil
}

func (t *wtOp) removeWorktree(ctx context.Context, path string) string {
	args := []string{"remove", "--no-hooks", "--format", "json", "--no-delete-branch", path}
	r, err := t.cmd(ctx, wtRemoveTimeout, t.r.path, t.wtBin, args...)
	var out []wtOutcome
	_ = json.Unmarshal(r.Stdout, &out)
	if why := wtRefusal(r, err, out); why != "" {
		return why
	}
	if _, serr := os.Lstat(path); serr == nil {
		return "wt reported the removal, but the directory is still there"
	}
	return ""
}

func (op WtOperator) Cap(ctx context.Context) (WtCap, error) {
	return op.capRun(ctx, 0, false)
}

func (op WtOperator) SetCap(ctx context.Context, n int) (WtCap, error) {
	return op.capRun(ctx, n, true)
}

var wtAgentMarkersOff = []string{"CLAUDECODE=", "CLAUDE_CODE_ENTRYPOINT=", "WT_REQUIRE_SCOPE="}

func (op WtOperator) capRun(ctx context.Context, n int, set bool) (WtCap, error) {
	var zero WtCap
	t, err := op.open()
	if err != nil {
		return zero, err
	}
	t.r = &wtRepo{path: t.repos[0]}
	if t.wtBin == "" && !t.resolveWt(ctx) {
		return zero, errors.New(t.res.Errors[len(t.res.Errors)-1])
	}
	cands := wtCapCandidates(t.wtBin, wtDevkitBinDir(op.W.DevkitBin, op.O.Home), runtime.GOOS)
	setArgs := []string{"limits", "set", "--max-worktrees", strconv.Itoa(n), "--json"}
	if set && len(cands) == 1 {
		c, _, err := t.capExec(ctx, cands[0], wtAgentMarkersOff, setArgs...)
		if err != nil {
			return zero, err
		}
		c.Bin, c.Tried = cands[0], []string{cands[0]}
		return c, nil
	}
	read, err := t.capRead(ctx, cands)
	if err != nil || !set {
		return read, err
	}
	c, _, err := t.capExec(ctx, read.Bin, wtAgentMarkersOff, setArgs...)
	if err != nil {
		return zero, err
	}
	c.Bin, c.Tried = read.Bin, read.Tried
	return c, nil
}

func (t *wtOp) capRead(ctx context.Context, cands []string) (WtCap, error) {
	var first error
	var tried []string
	for _, bin := range cands {
		tried = append(tried, bin)
		c, badJSON, err := t.capExec(ctx, bin, nil, "limits", "--json")
		if err == nil {
			c.Bin, c.Tried = bin, slices.Clone(tried)
			return c, nil
		}
		if first == nil {
			first = err
		}
		if badJSON || ctx.Err() != nil {
			break
		}
	}
	return WtCap{}, first
}

func (t *wtOp) capExec(ctx context.Context, bin string, env []string, args ...string) (c WtCap, badJSON bool, err error) {
	r, err := t.cmd(wtWithEnv(ctx, env...), wtHelpTimeout, t.r.path, bin, args...)
	if err != nil {
		return c, false, err
	}
	if r.Code != 0 {
		text := wtFirstLine(r.Stderr)
		if text == "" {
			text = wtFirstLine(r.Stdout)
		}
		return c, false, &WtCapError{Code: r.Code, Text: text}
	}
	if err := json.Unmarshal(r.Stdout, &c); err != nil {
		return WtCap{}, true, fmt.Errorf("worktrees: wt limits gave an answer that is not JSON: %w", err)
	}
	return c, false, nil
}

func wtOpTreeMtime(dir string, now time.Time, young time.Duration) (newest time.Time, isYoung bool, err error) {
	err = filepath.WalkDir(dir, func(p string, d fs.DirEntry, werr error) error {
		if werr != nil {
			return werr
		}
		if p != dir && (d.Name() == ".git" || d.Name() == "node_modules") {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		fi, ierr := d.Info()
		if ierr != nil {
			return ierr
		}
		if fi.ModTime().After(newest) {
			newest = fi.ModTime()
		}
		if now.Sub(fi.ModTime()) < young {
			isYoung = true
			return filepath.SkipAll
		}
		return nil
	})
	return newest, isYoung, err
}
