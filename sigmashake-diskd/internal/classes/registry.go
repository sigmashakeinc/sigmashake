package classes

import "github.com/sigmashakeinc/diskd/internal/core"

func Ordered() []core.Class {
	return []core.Class{
		Rebuildable{},
		NewRunSandboxes(false),
		NewScratchRuns(),
		NewScratchLogs(),
		NewVarTmpClones(),
		NewVarTmpScratch(),
		NewTmpScratch(),
		NewWorktrees(),
		NewWorktreeOrphans(),
		NewMedia(),
		NewClaudeTranscripts(),
	}
}

func Sweep() core.Class {
	return NewRunSandboxes(true)
}

func SweepExtra() []core.Class {
	return []core.Class{NewScratchRuns()}
}

var OptInClasses = []string{ClassVarTmpScratch, ClassTmpScratch, ClassClaudeTranscripts}

var MonoFreeClasses = []string{"rebuildable", "worktrees", ClassTmpScratch, ClassClaudeTranscripts}
