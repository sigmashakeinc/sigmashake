//go:build darwin

package terminal

import (
	"strconv"

	"golang.org/x/sys/unix"
)

func paneDarwinProcTable() (map[int]paneProc, error) {
	procs, err := unix.SysctlKinfoProcSlice("kern.proc.all")
	if err != nil {
		return nil, err
	}
	const szomb = 5
	table := make(map[int]paneProc, len(procs))
	for _, p := range procs {
		state := byte('S')
		if p.Proc.P_stat == szomb {
			state = 'Z'
		}
		table[int(p.Proc.P_pid)] = paneProc{ppid: int(p.Eproc.Ppid), state: state}
	}
	return table, nil
}

func paneAdoptDarwin(shells []paneAdoptShell) int {
	level, err := strconv.Atoi(paneNiceLevel)
	if err != nil {
		return 0
	}
	table, err := paneDarwinProcTable()
	if err != nil {
		paneIsolationLogOnce("adopt-proc-table", "adopt of existing panes: the process table is not readable (%v): the panes stay as they are", err)
		return 0
	}
	adopted, skipped, failed, descDenied, first := paneAdoptNicePanes(shells, table, unix.Getsid, paneAdoptSelfPid(), level)
	if first != nil {
		paneIsolationLogOnce("adopt-nice", "adopt of existing panes: setpriority failed for a process (%v): it keeps its priority", first)
	}
	if adopted+failed > 0 {
		paneIsolationLogOnce("adopt-summary", "adopted %d of %d existing panes to nice %d (%d skipped, %d failed, %d processes below a shell could not be changed: exited or not permitted)", adopted, len(shells), level, skipped, failed, descDenied)
	}
	return adopted
}

func init() { paneAdoptBackend = paneAdoptDarwin }
