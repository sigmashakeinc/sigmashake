//go:build !windows

package terminal

import (
	"fmt"

	"golang.org/x/sys/unix"
)

type paneProc struct {
	ppid  int
	sid   int
	state byte
}

func (p *unixPty) paneNeedsAdopt() bool {
	return p.scope == "" && p.adopted.Load() == nil
}

func (p *unixPty) paneAdoptDone(unit string) {
	if unit != "" {
		p.adopted.Store(&unit)
		return
	}
	p.adopted.CompareAndSwap(nil, &unit)
}

func (p *unixPty) paneReaped() <-chan struct{} { return p.reaped }

var (
	paneGetPriority = func(pid int) (int, error) { return unix.Getpriority(unix.PRIO_PROCESS, pid) }
	paneSetPriority = func(pid, nice int) error { return unix.Setpriority(unix.PRIO_PROCESS, pid, nice) }
)

func paneAdoptNicePanes(shells []paneAdoptShell, table map[int]paneProc, sidOf func(int) (int, error), self, level int) (adopted, skipped, failed, descDenied int, first error) {
	parent := paneParentMap(table)
	for _, sh := range shells {
		if !paneNiceShellOK(sh, table, sidOf, self) {
			skipped++
			continue
		}
		res := paneAdoptNice(paneLivePids(sh.pid, parent, table, self), level)
		if first == nil {
			first = res.first
		}
		if !res.shellDone {
			failed++
			continue
		}
		descDenied += res.failed
		adopted++
		sh.pty.paneAdoptDone("")
	}
	return adopted, skipped, failed, descDenied, first
}

func paneNiceShellOK(sh paneAdoptShell, table map[int]paneProc, sidOf func(int) (int, error), self int) bool {
	sp, ok := table[sh.pid]
	if !ok || sh.pid <= 1 || sh.pid == self || sp.ppid != self || sp.state == 'Z' || paneAdoptReaped(sh.pty.paneReaped()) {
		return false
	}
	sid, err := sidOf(sh.pid)
	return err == nil && sid == sh.pid
}

func paneLivePids(root int, parent map[int]int, table map[int]paneProc, self int) []int {
	var pids []int
	for _, pid := range paneTreePids(root, parent) {
		if pid != self && table[pid].state != 'Z' {
			pids = append(pids, pid)
		}
	}
	return pids
}

func paneParentMap(table map[int]paneProc) map[int]int {
	parent := make(map[int]int, len(table))
	for pid, p := range table {
		parent[pid] = p.ppid
	}
	return parent
}

func paneAdoptNice(pids []int, level int) paneNiceResult {
	var res paneNiceResult
	fail := func(err error) {
		res.failed++
		if res.first == nil {
			res.first = err
		}
	}
	for i, pid := range pids {
		cur, err := paneGetPriority(pid)
		if err != nil {
			fail(fmt.Errorf("getpriority %d: %w", pid, err))
			continue
		}
		if cur >= level {
			res.shellDone = res.shellDone || i == 0
			continue
		}
		if err := paneSetPriority(pid, level); err != nil {
			fail(fmt.Errorf("setpriority %d: %w", pid, err))
			continue
		}
		res.changed++
		res.shellDone = res.shellDone || i == 0
	}
	return res
}

type paneNiceResult struct {
	changed   int
	failed    int
	first     error
	shellDone bool
}
