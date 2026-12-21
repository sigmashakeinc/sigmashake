//go:build !windows

package terminal

import (
	"path/filepath"
	"strings"
	"syscall"
)

const sigtermMaxAncestors = 32

type sigtermProcReader struct {
	findClaudes func(shell int) []int
	cmdline     func(pid int) (string, bool)
	environ     func(pid int) ([]byte, bool)
	parent      func(pid int) (int, bool)
	alive       func(pid int) bool
}

var sigtermReader func() sigtermProcReader

func platformClaudeSigtermSupported() bool { return sigtermReader != nil }

func platformClaudeSigtermOps(s *Session) (claudeSigtermOps, error) {
	if sigtermReader == nil {
		return unsupportedClaudeSigtermOps(s)
	}
	r := sigtermReader()
	ops := baseClaudeSigtermOps(s)
	ops.shellPid = s.ptyPid
	ops.claudePids = r.findClaudes
	ops.headless = func(pid int) bool {
		if r.cmdline == nil {
			return false
		}
		cl, ok := r.cmdline(pid)
		return ok && claudeCmdlineIsHeadless(cl)
	}
	ops.verify = func(pid, shell int, paneID string) bool {
		return verifyClaudeSigtermIdentity(r, pid, shell, paneID)
	}
	ops.signal = func(pid int, sig syscall.Signal) error { return syscall.Kill(pid, sig) }
	ops.alive = r.alive
	return ops, nil
}

func killAlive(pid int) bool {
	if pid <= 0 {
		return false
	}
	err := syscall.Kill(pid, 0)
	return err == nil || err == syscall.EPERM
}

func platformPidAlive(pid int) bool { return killAlive(pid) }

func verifyClaudeSigtermIdentity(r sigtermProcReader, pid, shell int, paneID string) bool {
	if !sigtermIdentityInputsOK(r, pid, shell, paneID) {
		return false
	}
	cl, ok := r.cmdline(pid)
	if !ok || !claudeCmdlineIsClaude(cl) {
		return false
	}
	if r.environ != nil {
		env, ok := r.environ(pid)
		if !ok {
			return false
		}
		if v, set := lookupEnviron(env, EnvTerminalSessionID); set {
			return v == paneID
		}
	}
	return sigtermIsDescendant(r.parent, pid, shell)
}

func sigtermIdentityInputsOK(r sigtermProcReader, pid, shell int, paneID string) bool {
	return pid > 1 && shell > 0 && paneID != "" && r.cmdline != nil && r.parent != nil
}

func sigtermIsDescendant(parent func(int) (int, bool), pid, shell int) bool {
	cur := pid
	for i := 0; i < sigtermMaxAncestors; i++ {
		if cur == shell {
			return true
		}
		pp, ok := parent(cur)
		if !ok || pp <= 1 {
			return false
		}
		cur = pp
	}
	return false
}

func claudePidsFromTree(root int, children func(int) []int, comm func(int) string) []int {
	if root <= 0 || children == nil || comm == nil {
		return nil
	}
	type queued struct{ pid, depth int }
	queue := []queued{{root, 0}}
	visited := 0
	var found []int
	for len(queue) > 0 && visited < liveAgentMaxNodes {
		cur := queue[0]
		queue = queue[1:]
		visited++
		if name := comm(cur.pid); name != "" && claudeCommMatches(name) {
			found = append(found, cur.pid)
			continue
		}
		if cur.depth >= liveAgentMaxDepth {
			continue
		}
		for _, child := range children(cur.pid) {
			queue = append(queue, queued{child, cur.depth + 1})
		}
	}
	return found
}

func claudeCommMatches(name string) bool {
	for _, bin := range claudeCommOnly {
		if commMatches(name, bin) {
			return true
		}
	}
	return false
}

func claudeCmdlineIsHeadless(cmdline string) bool {
	argv := strings.Split(strings.TrimRight(cmdline, "\x00"), "\x00")
	for _, a := range argv[1:] {
		if a == "--" {
			return false
		}
		if a == "-p" || a == "--print" || strings.HasPrefix(a, "--print=") {
			return true
		}
	}
	return false
}

func claudeCmdlineIsClaude(cmdline string) bool {
	argv := strings.Split(strings.TrimRight(cmdline, "\x00"), "\x00")
	if len(argv) == 0 || argv[0] == "" {
		return false
	}
	prog := filepath.Base(argv[0])
	if prog == claudeAgentID || strings.Contains(argv[0], "/claude/versions/") {
		return true
	}
	if (prog == "node" || prog == "bun") && len(argv) > 1 {
		return filepath.Base(argv[1]) == claudeAgentID || strings.Contains(argv[1], "@anthropic-ai/claude-code")
	}
	return false
}
