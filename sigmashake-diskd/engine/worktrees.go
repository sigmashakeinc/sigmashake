package engine

import (
	"context"
	"path/filepath"

	"github.com/sigmashakeinc/diskd/internal/classes"
	"github.com/sigmashakeinc/diskd/internal/core"
	"github.com/sigmashakeinc/diskd/internal/guard"
)

type (
	WorktreeView         = classes.WtView
	WorktreeRepoView     = classes.WtRepoView
	WorktreeRow          = classes.WtRow
	WorktreeCap          = classes.WtCap
	WorktreeCapError     = classes.WtCapError
	WorktreePlan         = classes.WtPlan
	WorktreeItem         = classes.WtItem
	WorktreeKept         = classes.WtKept
	WorktreeApplyResult  = classes.WtApplyResult
	WorktreeHold         = core.Hold
	WorktreeRemoveResult = classes.WtRemoveResult
	WorktreeRefusal      = classes.WtRefusal
	WorktreeDeadline     = classes.WtDeadline
	WorktreeFacts        = classes.WtFacts
)

type WorktreeCreator = classes.WtCreator

func WorktreeCreators(home string) ([]WorktreeCreator, bool) { return classes.WtLoadCreators(home) }

var WorktreeDeadlineOf = classes.WtDeadlineOf

var (
	ErrWorktreesBusy    = classes.ErrWtBusy
	ErrWorktreesTooMany = classes.ErrWtTooMany
	ErrWorktreesNoRepo  = classes.ErrWtNoRepo
	ErrWorktreesDryRun  = classes.ErrWtDryRun
)

var (
	worktreesRunner classes.WtRunner
	worktreesWtBin  string
	worktreesInUse  func(string) (bool, error)
)

func (o Options) operator(dry bool) (classes.WtOperator, error) {
	cfg, err := o.config(true)
	if err != nil {
		return classes.WtOperator{}, err
	}
	deny := cfg.Deny
	if deny == nil {
		if deny, err = guard.LoadDenylist(filepath.Join(o.Mono, "scripts", "lib", "disk-guard.denylist")); err != nil {
			return classes.WtOperator{}, err
		}
	}
	co := core.Options{DryRun: dry, Now: o.now(), Home: o.Home, Mono: o.Mono, Repos: o.Repos, Log: o.Log, Debug: o.Debug, Holds: o.Holds}
	w := classes.Worktrees{Runner: worktreesRunner, WtBin: worktreesWtBin, InUse: worktreesInUse}
	return classes.WtOperator{W: w, Deny: deny, O: co}, nil
}

func WorktreesView(ctx context.Context, o Options) (WorktreeView, error) {
	op, err := o.operator(true)
	if err != nil {
		return WorktreeView{}, err
	}
	return op.View(ctx)
}

func WorktreesPlan(ctx context.Context, o Options) (WorktreePlan, error) {
	op, err := o.operator(true)
	if err != nil {
		return WorktreePlan{}, err
	}
	return op.Plan(ctx)
}

func WorktreesApply(ctx context.Context, o Options, items []WorktreeItem) (WorktreeApplyResult, error) {
	op, err := o.operator(false)
	if err != nil {
		return WorktreeApplyResult{}, err
	}
	return op.Apply(ctx, items)
}

func WorktreesRemoveOne(ctx context.Context, o Options, it WorktreeItem) (WorktreeRemoveResult, error) {
	op, err := o.operator(false)
	if err != nil {
		return WorktreeRemoveResult{}, err
	}
	return op.RemoveOne(ctx, it)
}

func SetWorktreeCap(ctx context.Context, o Options, n int) (WorktreeCap, error) {
	op, err := o.operator(true)
	if err != nil {
		return WorktreeCap{}, err
	}
	return op.SetCap(ctx, n)
}
