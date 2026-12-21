//go:build linux

package terminal

import (
	"os"
	"strconv"
	"strings"
	"sync"
)

func detectLiveAgent(s *Session) string {
	pid := s.ptyPid()
	if pid <= 0 {
		return ""
	}

	children, comm := procTreeAccessors()
	return liveAgentFromTree(pid, children, comm, liveAgentComm)
}

func detectClaudePid(s *Session) int {
	shell := s.ptyPid()
	if shell <= 0 {
		return 0
	}
	children, comm := procTreeAccessors()
	_, pid := liveAgentPidFromTree(shell, children, comm, claudeCommOnly)
	return pid
}

func detectToolBusy(s *Session) bool {
	return toolBusyAt("/proc", s.ptyPid())
}

func toolBusyAt(root string, shell int) bool {
	if shell <= 0 {
		return false
	}
	children, comm := procTreeAccessorsAt(root)
	_, cpid := liveAgentPidFromTree(shell, children, comm, claudeCommOnly)
	if cpid == 0 {
		return false
	}
	cmdline := func(pid int) string {
		b, err := readCapped(procPathAt(root, pid, "cmdline"))
		if err != nil {
			return ""
		}
		return string(b)
	}
	return treeHasCmdlineMarker(cpid, children, cmdline, claudeToolShellMarker)
}

func procTreeAccessors() (children func(int) []int, comm func(int) string) {
	return procTreeAccessorsAt("/proc")
}

func procTreeAccessorsAt(root string) (children func(int) []int, comm func(int) string) {
	var (
		once    sync.Once
		ppidMap map[int][]int
	)
	fallbackChildren := func(pid int) []int {
		once.Do(func() {
			ppidMap = scanProcPPIDsAt(root)
		})
		return ppidMap[pid]
	}
	children = func(pid int) []int {
		if kids, ok := readProcChildrenFileAt(root, pid); ok {
			return kids
		}
		return fallbackChildren(pid)
	}
	comm = func(pid int) string { return readProcCommAt(root, pid) }
	return children, comm
}

func readProcChildrenFile(pid int) ([]int, bool) {
	return readProcChildrenFileAt("/proc", pid)
}

func readProcChildrenFileAt(root string, pid int) ([]int, bool) {
	tasks, err := os.ReadDir(procPathAt(root, pid, "task"))
	if err != nil {
		return nil, false
	}
	out := make([]int, 0, 4)
	anyReadable := false
	for _, task := range tasks {
		data, err := os.ReadFile(procPathAt(root, pid, "task/"+task.Name()+"/children"))
		if err != nil {
			continue
		}
		anyReadable = true
		for _, f := range strings.Fields(string(data)) {
			if n, err := strconv.Atoi(f); err == nil {
				out = append(out, n)
			}
		}
	}
	if !anyReadable {
		return nil, false
	}
	return out, true
}

func scanProcPPIDs() map[int][]int {
	return scanProcPPIDsAt("/proc")
}

func scanProcPPIDsAt(root string) map[int][]int {
	out := make(map[int][]int)
	entries, err := os.ReadDir(root)
	if err != nil {
		return out
	}
	for _, e := range entries {
		pid, err := strconv.Atoi(e.Name())
		if err != nil {
			continue
		}
		data, err := os.ReadFile(procPathAt(root, pid, "stat"))
		if err != nil {
			continue
		}
		ppid, ok := parseStatPPID(string(data))
		if !ok {
			continue
		}
		out[ppid] = append(out[ppid], pid)
	}
	return out
}

func parseStatPPID(stat string) (int, bool) {
	i := strings.LastIndexByte(stat, ')')
	if i < 0 || i+2 >= len(stat) {
		return 0, false
	}
	fields := strings.Fields(stat[i+2:])
	if len(fields) < 2 {
		return 0, false
	}
	ppid, err := strconv.Atoi(fields[1])
	if err != nil {
		return 0, false
	}
	return ppid, true
}

func readProcComm(pid int) string {
	return readProcCommAt("/proc", pid)
}

func readProcCommAt(root string, pid int) string {
	data, err := os.ReadFile(procPathAt(root, pid, "comm"))
	if err != nil {
		return ""
	}
	return strings.TrimSuffix(string(data), "\n")
}
