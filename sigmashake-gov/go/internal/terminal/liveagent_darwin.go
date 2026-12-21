//go:build darwin

package terminal

import (
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/sys/unix"
)

type darwinProc struct {
	pid, ppid int
	comm      string
	start     time.Time
	zombie    bool
}

var darwinProcTable = readDarwinProcTable

func readDarwinProcTable() (map[int]darwinProc, error) {
	kps, err := unix.SysctlKinfoProcSlice("kern.proc.all")
	if err != nil {
		return nil, err
	}
	out := make(map[int]darwinProc, len(kps))
	for i := range kps {
		kp := &kps[i]
		comm := kp.Proc.P_comm[:]
		for j, c := range comm {
			if c == 0 {
				comm = comm[:j]
				break
			}
		}
		pid := int(kp.Proc.P_pid)
		out[pid] = darwinProc{
			pid:    pid,
			ppid:   int(kp.Eproc.Ppid),
			comm:   string(comm),
			start:  time.Unix(int64(kp.Proc.P_starttime.Sec), int64(kp.Proc.P_starttime.Usec)*1000),
			zombie: kp.Proc.P_stat == 5,
		}
	}
	return out, nil
}

func darwinTreeAccessors(table map[int]darwinProc) (children func(int) []int, comm func(int) string) {
	kids := make(map[int][]int, len(table))
	for pid, p := range table {
		if pid != p.ppid {
			kids[p.ppid] = append(kids[p.ppid], pid)
		}
	}
	children = func(pid int) []int { return kids[pid] }
	comm = func(pid int) string {
		name := table[pid].comm
		if isKnownAgentComm(name) {
			return name
		}
		if base := darwinArgv0Base(pid); base != "" {
			return base
		}
		return name
	}
	return children, comm
}

func isKnownAgentComm(name string) bool {
	for _, bin := range liveAgentComm {
		if commMatches(name, bin) {
			return true
		}
	}
	return false
}

func darwinArgv0Base(pid int) string {
	blob, err := darwinProcArgs(pid)
	if err != nil {
		return ""
	}
	argv, _, ok := parseProcArgs2(blob)
	if !ok || argv[0] == "" {
		return ""
	}
	return filepath.Base(argv[0])
}

func detectLiveAgent(s *Session) string {
	pid := s.ptyPid()
	if pid <= 0 {
		return ""
	}
	table, err := darwinProcTable()
	if err != nil {
		return ""
	}
	children, comm := darwinTreeAccessors(table)
	return liveAgentFromTree(pid, children, comm, liveAgentComm)
}

func detectClaudePid(s *Session) int {
	shell := s.ptyPid()
	if shell <= 0 {
		return 0
	}
	table, err := darwinProcTable()
	if err != nil {
		return 0
	}
	children, comm := darwinTreeAccessors(table)
	_, pid := liveAgentPidFromTree(shell, children, comm, claudeCommOnly)
	return pid
}

func detectToolBusy(s *Session) bool {
	shell := s.ptyPid()
	if shell <= 0 {
		return false
	}
	table, err := darwinProcTable()
	if err != nil {
		return false
	}
	children, comm := darwinTreeAccessors(table)
	_, cpid := liveAgentPidFromTree(shell, children, comm, claudeCommOnly)
	if cpid == 0 {
		return false
	}
	return treeHasCmdlineMarker(cpid, children, darwinCmdline, claudeToolShellMarker)
}

func darwinCmdline(pid int) string {
	blob, err := darwinProcArgs(pid)
	if err != nil {
		return ""
	}
	argv, _, ok := parseProcArgs2(blob)
	if !ok {
		return ""
	}
	return strings.Join(argv, "\x00")
}
