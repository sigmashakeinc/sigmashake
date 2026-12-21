package terminal

import (
	"strconv"
	"strings"
	"time"
)

const winLstartLayout = "Mon Jan _2 15:04:05 2006"

const filetimeUnixEpochTicks = 116444736000000000

type winProc struct {
	pid, ppid int
	exe       string
}

func winProcComm(exe string) string {
	if i := strings.LastIndexAny(exe, `\/`); i >= 0 {
		exe = exe[i+1:]
	}
	return strings.TrimSuffix(strings.ToLower(exe), ".exe")
}

func winTreeAccessors(table map[int]winProc) (children func(int) []int, comm func(int) string) {
	kids := make(map[int][]int, len(table))
	for pid, p := range table {
		if pid != p.ppid {
			kids[p.ppid] = append(kids[p.ppid], pid)
		}
	}
	children = func(pid int) []int { return kids[pid] }
	comm = func(pid int) string { return winProcComm(table[pid].exe) }
	return children, comm
}

func winProcStartForms(start time.Time) []string {
	return []string{
		start.UTC().Format(winLstartLayout),
		start.In(time.Local).Format(winLstartLayout),
		strconv.FormatInt(start.Unix(), 10),
		strconv.FormatInt(start.UnixMilli(), 10),
		strconv.FormatUint(uint64(start.UnixNano()/100)+filetimeUnixEpochTicks, 10),
	}
}

func winChainOK(claude, shell int, table map[int]winProc, startOf func(int) (time.Time, bool)) (time.Time, bool) {
	childStart, ok := startOf(claude)
	if !ok {
		return time.Time{}, false
	}
	claudeStart := childStart
	cur := claude
	for step := 0; step <= liveAgentMaxDepth; step++ {
		if cur == shell {
			return claudeStart, true
		}
		p, ok := table[cur]
		if !ok || p.ppid <= 0 || p.ppid == cur {
			return time.Time{}, false
		}
		parentStart, ok := startOf(p.ppid)
		if !ok || childStart.Before(parentStart) {
			return time.Time{}, false
		}
		cur, childStart = p.ppid, parentStart
	}
	return time.Time{}, false
}

func probeAcceptWindows(shell int, table map[int]winProc, startOf func(int) (time.Time, bool), argvOf func(int) ([]string, bool), home string) acceptProbe {
	cpid, start, _, ok := winClaudeProcess(shell, table, startOf, argvOf, home)
	if !ok {
		return acceptProbe{}
	}
	sid, state, mod, ok := winReadSession(home, cpid, start)
	if !ok {
		return acceptProbe{}
	}
	return acceptProbe{
		state:     state,
		sessionID: sid,
		key:       acceptProbeKey(state, sid, cpid, mod.UnixNano()),
	}
}
