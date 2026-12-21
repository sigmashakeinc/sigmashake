package terminal

import (
	"errors"
	"fmt"
	"time"
)

func winClaudeExitTarget(shell int, table map[int]winProc, startOf func(int) (time.Time, bool), argvOf func(int) ([]string, bool)) (int, time.Time, error) {
	if err := winExitInputsErr(shell, table, startOf, argvOf); err != nil {
		return 0, time.Time{}, err
	}
	children, comm := winTreeAccessors(table)
	found, err := winInteractiveClaudes(winClaudeCandidates(shell, children, comm), argvOf)
	if err != nil {
		return 0, time.Time{}, err
	}
	switch len(found) {
	case 0:
		return 0, time.Time{}, ErrClaudeSigtermNoClaude
	case 1:
		start, ok := winChainOK(found[0], shell, table, startOf)
		if !ok {
			return 0, time.Time{}, fmt.Errorf("%w: the parent chain of claude is not intact", ErrClaudeSigtermIdentity)
		}
		return found[0], start, nil
	}
	return 0, time.Time{}, fmt.Errorf("%w: %d interactive claude processes run below the pane shell", ErrClaudeSigtermIdentity, len(found))
}

func winExitInputsErr(shell int, table map[int]winProc, startOf func(int) (time.Time, bool), argvOf func(int) ([]string, bool)) error {
	if shell <= 0 || len(table) == 0 || startOf == nil || argvOf == nil {
		return fmt.Errorf("%w: the process table is not available", ErrClaudeSigtermIdentity)
	}
	if _, in := table[shell]; !in {
		return fmt.Errorf("%w: the pane shell is not in the process table", ErrClaudeSigtermIdentity)
	}
	return nil
}

func winInteractiveClaudes(candidates []int, argvOf func(int) ([]string, bool)) ([]int, error) {
	var found []int
	for _, pid := range candidates {
		argv, ok := argvOf(pid)
		if !ok || len(argv) == 0 {
			return nil, fmt.Errorf("%w: the command line of claude is not readable", ErrClaudeSigtermIdentity)
		}
		if _, interactive := sanitizeClaudeArgs(argv[1:]); interactive {
			found = append(found, pid)
		}
	}
	return found, nil
}

func winClaudeGone(shell, pid int, readTable func() (map[int]winProc, error), startOf func(int) (time.Time, bool), argvOf func(int) ([]string, bool)) error {
	table, err := readTable()
	if err != nil {
		return fmt.Errorf("%w: the process table is not readable again: %v", ErrClaudeSigtermRemains, err)
	}
	other, _, err := winClaudeExitTarget(shell, table, startOf, argvOf)
	switch {
	case errors.Is(err, ErrClaudeSigtermNoClaude), err == nil && other == pid:
		return nil
	case err == nil:
		return ErrClaudeSigtermRemains
	}
	return fmt.Errorf("%w: %v", ErrClaudeSigtermRemains, err)
}

func winClaudeCandidates(root int, children func(int) []int, comm func(int) string) []int {
	type queued struct{ pid, depth int }
	var out []int
	queue := []queued{{root, 0}}
	for visited := 0; len(queue) > 0 && visited < liveAgentMaxNodes; visited++ {
		cur := queue[0]
		queue = queue[1:]
		if _, isClaude := liveAgentMatchComm(comm(cur.pid), claudeCommOnly); isClaude && cur.pid != root {
			out = append(out, cur.pid)
			continue
		}
		if cur.depth >= liveAgentMaxDepth {
			continue
		}
		for _, child := range children(cur.pid) {
			queue = append(queue, queued{child, cur.depth + 1})
		}
	}
	return out
}
