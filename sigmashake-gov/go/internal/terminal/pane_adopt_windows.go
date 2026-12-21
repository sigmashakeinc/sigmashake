//go:build windows

package terminal

import (
	"fmt"
	"unsafe"

	"golang.org/x/sys/windows"
)

var paneWinMarks paneAdoptMarks

func (p *windowsConPTY) paneNeedsAdopt() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return !p.closed && p.job == 0 && p.pid != 0 && !paneWinMarks.done(p)
}

func (p *windowsConPTY) paneAdoptDone(string) { paneWinMarks.mark(p, p.done) }

func paneWinCreated(pid int) (uint64, bool) {
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
	if err != nil {
		return 0, false
	}
	defer windows.CloseHandle(h)
	return paneWinHandleCreated(h)
}

func paneWinHandleCreated(h windows.Handle) (uint64, bool) {
	var created, exited, kernel, user windows.Filetime
	if err := windows.GetProcessTimes(h, &created, &exited, &kernel, &user); err != nil {
		return 0, false
	}
	return uint64(created.HighDateTime)<<32 | uint64(created.LowDateTime), true
}

func paneWinCreatedCache() func(pid int) (uint64, bool) {
	type rec struct {
		t  uint64
		ok bool
	}
	seen := map[int]rec{}
	return func(pid int) (uint64, bool) {
		r, hit := seen[pid]
		if !hit {
			r.t, r.ok = paneWinCreated(pid)
			seen[pid] = r
		}
		return r.t, r.ok
	}
}

func (p *windowsConPTY) paneReaped() <-chan struct{} { return p.done }

func paneAdoptJobAssign(pids []int, policy paneJobPolicy, created func(int) (uint64, bool)) (assigned int, shellIn bool, first error) {
	job, err := paneAdoptJobMake(policy)
	if err != nil {
		return 0, false, err
	}
	defer windows.CloseHandle(job)
	for i, pid := range pids {
		if err := paneAdoptJobAdd(job, pid, created); err != nil {
			if first == nil {
				first = err
			}
			continue
		}
		assigned++
		shellIn = shellIn || i == 0
	}
	return assigned, shellIn, first
}

func paneAdoptJobMake(policy paneJobPolicy) (windows.Handle, error) {
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return 0, err
	}
	if policy.LimitFlags != 0 {
		info := jobLimitInfo(policy)
		if _, err := setInformationJobObject(job, windows.JobObjectExtendedLimitInformation,
			uintptr(unsafe.Pointer(&info)), uint32(unsafe.Sizeof(info))); err != nil {
			paneIsolationLogOnce("win-adopt-priority", "windows: adopt: job priority class limit refused (%v): the pane keeps its priority", err)
		}
	}
	applyJobCPURate(job, policy)
	return job, nil
}

func paneAdoptJobAdd(job windows.Handle, pid int, created func(int) (uint64, bool)) error {
	h, err := windows.OpenProcess(windows.PROCESS_SET_QUOTA|windows.PROCESS_TERMINATE|windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
	if err != nil {
		return err
	}
	defer windows.CloseHandle(h)
	cached, cachedOK := created(pid)
	now, nowOK := paneWinHandleCreated(h)
	if !paneAdoptSameProcess(cached, cachedOK, now, nowOK) {
		return fmt.Errorf("process %d is not the process that the walk saw (pid reused)", pid)
	}
	return windows.AssignProcessToJobObject(job, h)
}

func paneWinShellOK(sh paneAdoptShell, table map[int]winProc, self int, created func(int) (uint64, bool)) bool {
	sp, ok := table[sh.pid]
	if !ok || sh.pid <= 4 || sh.pid == self || sp.ppid != self || paneAdoptReaped(sh.pty.paneReaped()) {
		return false
	}
	st, ok1 := created(sh.pid)
	rt, ok2 := created(self)
	return ok1 && ok2 && st >= rt
}

func paneWinPids(root int, parent map[int]int, self int, created func(int) (uint64, bool)) []int {
	pids := []int{}
	for _, pid := range paneTreePidsVerified(root, parent, created) {
		if pid != self {
			pids = append(pids, pid)
		}
	}
	return pids
}

func paneAdoptWindows(shells []paneAdoptShell) int {
	table, err := readWindowsProcTable()
	if err != nil {
		paneIsolationLogOnce("adopt-proc-table", "adopt of existing panes: the process table is not readable (%v): the panes stay as they are", err)
		return 0
	}
	parent := make(map[int]int, len(table))
	for pid, p := range table {
		parent[pid] = p.ppid
	}
	self := paneAdoptSelfPid()
	policy := paneAdoptJobPolicy(paneJobPolicyFor(true))
	created := paneWinCreatedCache()
	adopted, skipped, failed := 0, 0, 0
	for _, sh := range shells {
		if !paneWinShellOK(sh, table, self, created) {
			skipped++
			continue
		}
		pids := paneWinPids(sh.pid, parent, self, created)
		_, shellIn, first := paneAdoptJobAssign(pids, policy, created)
		if first != nil {
			paneIsolationLogOnce("win-adopt-assign", "windows: adopt: a process could not join the pane job (%v): it keeps its priority", first)
		}
		if !shellIn {
			failed++
			continue
		}
		adopted++
		sh.pty.paneAdoptDone("")
	}
	if adopted+failed > 0 {
		paneIsolationLogOnce("adopt-summary", "adopted %d of %d existing panes into a pane job (%d skipped, %d failed)", adopted, len(shells), skipped, failed)
	}
	return adopted
}

func init() { paneAdoptBackend = paneAdoptWindows }
