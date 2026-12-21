package classes

import (
	"context"
	"errors"
	"slices"
	"strings"

	"github.com/sigmashakeinc/diskd/internal/proc"
)

type WtRemoveResult struct {
	Removed         bool   `json:"removed"`
	Archived        bool   `json:"archived"`
	ArchiveLocation string `json:"archive_location"`
	Detail          string `json:"detail"`
}

type WtRefusal struct {
	Reason string
}

func (e *WtRefusal) Error() string { return "worktrees: not removed: " + e.Reason }

func (t *wtTick) wtRefuse(it WtItem, why string) error {
	t.logf("remove-one kept %s: %s", it.Path, why)
	return &WtRefusal{Reason: why}
}

const wtBoardBlindWhy = "the message board cannot be read; a live claim cannot be ruled out"

func (op WtOperator) RemoveOne(ctx context.Context, it WtItem) (WtRemoveResult, error) {
	var res WtRemoveResult
	t, repo, err := op.removeOneOpen(it)
	if err != nil {
		return res, err
	}
	if err := t.lockForApply(ctx); err != nil {
		return res, err
	}
	defer wtReleaseLock(t.lockPath)
	defer t.cleanProof()
	c, err := t.removeOneJudge(ctx, repo, it)
	if err != nil {
		return res, err
	}
	return t.removeOneRun(ctx, it, repo, c)
}

func (op WtOperator) removeOneOpen(it WtItem) (t *wtOp, repo string, err error) {
	if op.O.DryRun {
		return nil, "", ErrWtDryRun
	}
	t, err = op.open()
	if err != nil {
		return nil, "", err
	}
	if it.Repo == "" || it.Path == "" || it.Head == "" {
		return nil, "", t.wtRefuse(it, "the call needs a repo, a path and a head")
	}
	for _, r := range t.repos {
		if wtSamePath(r, it.Repo) {
			repo = r
		}
	}
	if repo == "" {
		return nil, "", t.wtRefuse(it, "its repo is not set for the operator")
	}
	t.r = &wtRepo{path: repo}
	return t, repo, nil
}

func (t *wtOp) removeOneJudge(ctx context.Context, repo string, it WtItem) (*wtCand, error) {
	e, why := t.removeOneEntry(ctx, repo, it)
	if why != "" {
		return nil, t.wtRefuse(it, why)
	}
	unlock := ""
	if e.locked {
		unlock, e.locked = e.lockReason, false
	}
	a := t.assess(ctx, e, true)
	t.cleanProof()
	switch {
	case a.fatal != nil:
		return nil, a.fatal
	case a.why != "":
		return nil, t.wtRefuse(it, a.why)
	case t.claimErr != nil:
		return nil, t.wtRefuse(it, wtBoardBlindWhy)
	case a.cand.head != it.Head:
		return nil, t.wtRefuse(it, "HEAD moved since the view")
	}
	if why := t.argvNames(e.path); why != "" {
		return nil, t.wtRefuse(it, why)
	}
	c := a.cand
	c.unlock = unlock
	c.minIdle = 0
	return c, nil
}

func (t *wtOp) removeOneEntry(ctx context.Context, repo string, it WtItem) (wtEntry, string) {
	entries, err := t.openRepo(ctx, repo)
	if err != nil {
		return wtEntry{}, err.Error()
	}
	i := slices.IndexFunc(entries, func(e wtEntry) bool { return sameDir(e.path, it.Path) })
	switch {
	case i < 0:
		return wtEntry{}, "it is not a worktree of the repo any more"
	case t.isPrimary(i, entries[i], repo):
		return wtEntry{}, "it is the primary checkout"
	case entries[i].prunable:
		return wtEntry{}, "the directory is gone: git prune fixes it, no removal is needed"
	case entries[i].locked && !t.staleClaudeLockSettled(ctx, entries[i]):
		return wtEntry{}, "the worktree is locked"
	}
	return entries[i], ""
}

func (t *wtOp) argvNames(path string) string {
	argv, err := wtArgv()
	switch {
	case errors.Is(err, errors.ErrUnsupported):
		return ""
	case err != nil:
		return "the command lines of the processes cannot be read: " + err.Error()
	}
	for _, p := range proc.Roots(path) {
		if claimNames([]string{argv}, p) {
			return "a command line of a process names the worktree"
		}
	}
	return ""
}

func (t *wtOp) removeOneRun(ctx context.Context, it WtItem, repo string, c *wtCand) (WtRemoveResult, error) {
	var res WtRemoveResult
	before := len(t.res.Kept)
	done, fatal := t.removeOne(ctx, c, t.wtBin)
	t.cleanProof()
	if fatal != nil {
		return res, fatal
	}
	if !done {
		why := "the removal did not run"
		if len(t.res.Kept) > before {
			why = wtUnlockKeptPlain(t.res.Kept[len(t.res.Kept)-1].Reason)
		}
		return res, t.wtRefuse(it, why)
	}
	got := t.res.Removed[len(t.res.Removed)-1]
	res = WtRemoveResult{Removed: true, Archived: got.Archive != "", ArchiveLocation: got.Archive, Detail: got.Reason}
	if r, err := t.git(ctx, repo, "worktree", "prune"); wtFailure(r, err) != "" {
		res.Detail += "; git worktree prune failed: " + wtFailure(r, err)
	}
	if len(t.res.Errors) > 0 {
		res.Detail += "; " + strings.Join(t.res.Errors, "; ")
	}
	return res, nil
}
