//go:build windows

package procancestry

import (
	"fmt"
	"unsafe"

	"golang.org/x/sys/windows"
)

type hostSource struct{}

func (hostSource) Lookup(pid int) (int, string, bool) {
	ppid, ok := windowsParentPID(pid)
	if !ok {
		return 0, "", false
	}
	child, ok := windowsCreationTime(pid)
	if !ok {
		return 0, "", false
	}
	parent, parentOK := windowsCreationTime(ppid)
	if !parentPlausible(child, parent, parentOK) {
		ppid = 0
	}
	return ppid, creationToken(child), true
}

func windowsParentPID(pid int) (int, bool) {
	snap, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return 0, false
	}
	defer windows.CloseHandle(snap) //nolint:errcheck -- read-only snapshot
	var entry windows.ProcessEntry32
	entry.Size = uint32(unsafe.Sizeof(entry))
	if windows.Process32First(snap, &entry) != nil {
		return 0, false
	}
	for {
		if entry.ProcessID == uint32(pid) {
			return int(entry.ParentProcessID), true
		}
		if windows.Process32Next(snap, &entry) != nil {
			return 0, false
		}
	}
}

func windowsCreationTime(pid int) (uint64, bool) {
	if pid <= 0 {
		return 0, false
	}
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
	if err != nil {
		return 0, false
	}
	defer windows.CloseHandle(h) //nolint:errcheck -- read-only handle
	var created, exited, kernel, user windows.Filetime
	if windows.GetProcessTimes(h, &created, &exited, &kernel, &user) != nil {
		return 0, false
	}
	return uint64(created.HighDateTime)<<32 | uint64(created.LowDateTime), true
}

func creationToken(created uint64) string {
	return fmt.Sprintf("%016x", created)
}
