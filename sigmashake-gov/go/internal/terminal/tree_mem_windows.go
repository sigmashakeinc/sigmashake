//go:build windows

package terminal

import (
	"unsafe"

	"golang.org/x/sys/windows"
)

type winMemCounters struct {
	cb                         uint32
	pageFaultCount             uint32
	peakWorkingSetSize         uintptr
	workingSetSize             uintptr
	quotaPeakPagedPoolUsage    uintptr
	quotaPagedPoolUsage        uintptr
	quotaPeakNonPagedPoolUsage uintptr
	quotaNonPagedPoolUsage     uintptr
	pagefileUsage              uintptr
	peakPagefileUsage          uintptr
}

var procK32GetProcessMemoryInfo = windows.NewLazySystemDLL("kernel32.dll").NewProc("K32GetProcessMemoryInfo")

type winProcInfo struct {
	rss        uint64
	created    uint64
	haveCreate bool
}

func readSnapshotTable() *procTable {
	procs, err := readWindowsProcTable()
	if err != nil {
		return newProcTable(nil)
	}
	rows := make([]procRow, 0, len(procs))
	for _, p := range procs {
		rows = append(rows, procRow{pid: p.pid, ppid: p.ppid})
	}
	return newProcTable(rows)
}

var snapshotTableCache = newProcTableCache(readSnapshotTable)

func sessionTreeMem(s *Session) (HibernateMem, bool) {
	pid := s.RootPID()
	if pid <= 0 {
		return HibernateMem{}, false
	}
	r := sampleTreesFrom(snapshotTableCache.get(), []int{pid})[pid]
	return r.mem, r.ok
}

func sampleTrees(roots []int) map[int]treeReading {
	return sampleTreesFrom(readSnapshotTable(), roots)
}

func sampleTreesFrom(base *procTable, roots []int) map[int]treeReading {
	infos := map[int]winProcInfo{}
	info := func(pid int) winProcInfo {
		i, seen := infos[pid]
		if !seen {
			i = readWinProcInfo(pid)
			infos[pid] = i
		}
		return i
	}
	children := freshChildren(
		func(pid int) []int { return base.kids[pid] },
		func(pid int) (uint64, bool) { i := info(pid); return i.created, i.haveCreate },
	)
	out := make(map[int]treeReading, len(roots))
	for _, root := range roots {
		if _, known := base.rows[root]; !known {
			out[root] = treeReading{}
			continue
		}
		r := treeReading{ok: true}
		walkTree(root, children, func(pid int) {
			r.mem.RSSBytes += info(pid).rss
			r.procs++
		})
		out[root] = r
	}
	return out
}

func readWinProcInfo(pid int) winProcInfo {
	var info winProcInfo
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
	if err != nil {
		return info
	}
	defer windows.CloseHandle(h) //nolint:errcheck -- read-only handle
	var created, exited, kernel, user windows.Filetime
	if windows.GetProcessTimes(h, &created, &exited, &kernel, &user) == nil {
		info.created = uint64(created.HighDateTime)<<32 | uint64(created.LowDateTime)
		info.haveCreate = true
	}
	var pmc winMemCounters
	pmc.cb = uint32(unsafe.Sizeof(pmc))
	ok, _, _ := procK32GetProcessMemoryInfo.Call(uintptr(h), uintptr(unsafe.Pointer(&pmc)), uintptr(pmc.cb))
	if ok != 0 {
		info.rss = uint64(pmc.workingSetSize)
	}
	return info
}
