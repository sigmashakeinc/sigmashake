package diskauto

import (
	"runtime"
	"time"

	"github.com/sigmashakeinc/diskd/engine"
)

type Switch = engine.Switch

type Report = engine.Report

type Options = engine.Options

var ErrLocked = engine.ErrLocked

type (
	WorktreeView         = engine.WorktreeView
	WorktreeRepoView     = engine.WorktreeRepoView
	WorktreeRow          = engine.WorktreeRow
	WorktreeCap          = engine.WorktreeCap
	WorktreeCapError     = engine.WorktreeCapError
	WorktreePlan         = engine.WorktreePlan
	WorktreeItem         = engine.WorktreeItem
	WorktreeKept         = engine.WorktreeKept
	WorktreeApplyResult  = engine.WorktreeApplyResult
	WorktreeRemoveResult = engine.WorktreeRemoveResult
	WorktreeCreator      = engine.WorktreeCreator
	WorktreeRefusal      = engine.WorktreeRefusal
)

var (
	ErrWorktreesBusy    = engine.ErrWorktreesBusy
	ErrWorktreesTooMany = engine.ErrWorktreesTooMany
	ErrWorktreesNoRepo  = engine.ErrWorktreesNoRepo
	ErrWorktreesDryRun  = engine.ErrWorktreesDryRun
)

type Hold = engine.WorktreeHold

var (
	engineTick = engine.Tick
	engineRun  = engine.Run
)

var (
	SwitchPath    = engine.SwitchPath
	ReadSwitch    = engine.ReadSwitch
	WriteSwitch   = engine.WriteSwitch
	Tick          = tickWithHolds
	Run           = runWithHolds
	LastReport    = engine.LastReport
	NextRoutineAt = engine.NextRoutineAt
	LowSpace      = engine.LowSpace
	Version       = engine.Version

	WorktreesView      = engine.WorktreesView
	WorktreesPlan      = engine.WorktreesPlan
	WorktreesApply     = engine.WorktreesApply
	WorktreesRemoveOne = engine.WorktreesRemoveOne
	SetWorktreeCap     = engine.SetWorktreeCap
	WorktreeCreators   = engine.WorktreeCreators
)

var goos = runtime.GOOS

var Supported = func() bool {
	switch goos {
	case "linux", "darwin", "windows":
		return true
	}
	return false
}

type LastRun struct {
	At           time.Time        `json:"at"`
	Mode         string           `json:"mode"`
	FreedBytes   int64            `json:"freedBytes"`
	Removed      int              `json:"removed"`
	Archived     int              `json:"archived"`
	Kept         int              `json:"kept"`
	Errors       int              `json:"errors"`
	DurationMs   int64            `json:"durationMs"`
	FreedByClass map[string]int64 `json:"freedByClass"`
}

type Status struct { //goperf:ignore GP001 wire key order
	Enabled   bool       `json:"enabled"`
	Supported bool       `json:"supported"`
	Running   bool       `json:"running"`
	Version   string     `json:"version"`
	LastRun   *LastRun   `json:"lastRun"`
	NextRunAt *time.Time `json:"nextRunAt"`
	LowSpace  bool       `json:"lowSpace"`
	Suggest   bool       `json:"suggest"`
	Worktrees *int       `json:"worktrees"`
}

type StatusInput struct {
	Home     string
	Running  bool
	LowSpace bool
	Now      time.Time
}

func BuildStatus(in StatusInput) Status {
	now := in.Now
	if now.IsZero() {
		now = time.Now()
	}
	sw, err := ReadSwitch(in.Home)
	enabled := err == nil && sw.Enabled
	st := Status{
		Enabled:   enabled,
		Supported: Supported(),
		Running:   in.Running,
		Version:   Version(),
		LowSpace:  in.LowSpace,
		Suggest:   in.LowSpace && !enabled,
	}
	if rep, err := LastReport(in.Home); err == nil && rep != nil {
		st.LastRun = &LastRun{
			At: rep.StartedAt, Mode: rep.Mode, FreedBytes: rep.FreedBytes,
			Removed: rep.Removed, Archived: rep.Archived, Kept: rep.Kept, Errors: rep.Errors,
			DurationMs: rep.DurationMs,
		}
		if rep.FreedByClass != nil {
			st.LastRun.FreedByClass = make(map[string]int64, len(rep.FreedByClass))
			for name, n := range rep.FreedByClass {
				st.LastRun.FreedByClass[name] = max(n, 0)
			}
		}
	}
	if enabled {
		next := now
		if at, ok := NextRoutineAt(in.Home); ok {
			next = at
		}
		next = next.UTC()
		st.NextRunAt = &next
	}
	return st
}
