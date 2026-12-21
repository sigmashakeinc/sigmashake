package terminal

import (
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"time"
)

type winPassCache struct {
	mu    sync.Mutex
	depth int
	have  bool
	table map[int]winProc
	err   error
}

func (c *winPassCache) begin() func() {
	c.mu.Lock()
	c.depth++
	c.mu.Unlock()
	return func() {
		c.mu.Lock()
		defer c.mu.Unlock()
		if c.depth > 0 {
			c.depth--
		}
		if c.depth == 0 {
			c.have, c.table, c.err = false, nil, nil
		}
	}
}

func (c *winPassCache) get(read func() (map[int]winProc, error)) (map[int]winProc, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.depth == 0 {
		return read()
	}
	if !c.have {
		c.table, c.err = read()
		c.have = true
	}
	return c.table, c.err
}

func probeClaudeWindowsPass(c *winPassCache, read func() (map[int]winProc, error), shell int, startOf func(int) (time.Time, bool), argvOf func(int) ([]string, bool), home string) claudeProbe {
	table, err := c.get(read)
	if err != nil {
		return claudeProbe{}
	}
	return probeClaudeWindows(shell, table, startOf, argvOf, home)
}

func probeClaudeWindows(shell int, table map[int]winProc, startOf func(int) (time.Time, bool), argvOf func(int) ([]string, bool), home string) claudeProbe {
	cpid, start, args, ok := winClaudeProcess(shell, table, startOf, argvOf, home)
	if !ok {
		return claudeProbe{}
	}
	sid, state, _, ok := winReadSession(home, cpid, start)
	if !ok {
		return claudeProbe{}
	}
	return claudeProbe{status: claudeProbeFound, sessionID: sid, busy: state == "busy", state: state, args: args, pid: cpid}
}

func winReadSession(home string, pid int, start time.Time) (sid, state string, mod time.Time, ok bool) {
	path := filepath.Join(home, ".claude", "sessions", strconv.Itoa(pid)+".json")
	fi, err := os.Stat(path)
	if err != nil || fi.ModTime().Before(start) {
		return "", "", time.Time{}, false
	}
	sid, state, ok = readClaudeSessionFile(path, pid, winProcStartForms(start)...)
	if !ok {
		return "", "", time.Time{}, false
	}
	return sid, state, fi.ModTime(), true
}

func winClaudeProcess(shell int, table map[int]winProc, startOf func(int) (time.Time, bool), argvOf func(int) ([]string, bool), home string) (pid int, start time.Time, args []string, ok bool) {
	if !winProbeInputsOK(shell, table, startOf, argvOf, home) {
		return 0, time.Time{}, nil, false
	}
	children, comm := winTreeAccessors(table)
	_, pid = liveAgentPidFromTree(shell, children, comm, claudeCommOnly)
	if pid == 0 {
		return 0, time.Time{}, nil, false
	}
	if start, ok = winChainOK(pid, shell, table, startOf); !ok {
		return 0, time.Time{}, nil, false
	}
	argv, got := argvOf(pid)
	if !got || len(argv) == 0 {
		return 0, time.Time{}, nil, false
	}
	args, interactive := sanitizeClaudeArgs(argv[1:])
	if !interactive {
		return 0, time.Time{}, nil, false
	}
	return pid, start, args, true
}

func winProbeInputsOK(shell int, table map[int]winProc, startOf func(int) (time.Time, bool), argvOf func(int) ([]string, bool), home string) bool {
	if shell <= 0 || len(table) == 0 || startOf == nil || argvOf == nil || home == "" {
		return false
	}
	_, in := table[shell]
	return in
}
