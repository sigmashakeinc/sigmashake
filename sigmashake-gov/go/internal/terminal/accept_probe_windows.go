//go:build windows

package terminal

import (
	"errors"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

const acceptProbeImplemented = true

var windowsProcTable = readWindowsProcTable

var windowsProcStart = readWindowsProcStart

var windowsProcArgv = readWindowsProcArgv

const winMaxCmdlineBytes = 1 << 16

func probeAcceptClaudePid(s *Session, _, home string) int {
	shell := acceptWindowsShellPid(s)
	if shell <= 0 {
		return 0
	}
	table, err := windowsProcTable()
	if err != nil {
		return 0
	}
	cpid, _, _, ok := winClaudeProcess(shell, table, windowsProcStart, windowsProcArgv, home)
	if !ok {
		return 0
	}
	return cpid
}

func probeAcceptSession(s *Session, _, home string) acceptProbe {
	shell := acceptWindowsShellPid(s)
	if shell <= 0 {
		return acceptProbe{}
	}
	table, err := windowsProcTable()
	if err != nil {
		return acceptProbe{}
	}
	return probeAcceptWindows(shell, table, windowsProcStart, windowsProcArgv, home)
}

func acceptWindowsShellPid(s *Session) int {
	s.mu.Lock()
	pty := s.pty
	s.mu.Unlock()
	p, ok := pty.(interface{ Pid() int })
	if !ok {
		return 0
	}
	if pid := p.Pid(); pid > 0 {
		return pid
	}
	return 0
}

func readWindowsProcTable() (map[int]winProc, error) {
	snap, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return nil, err
	}
	defer windows.CloseHandle(snap)

	var e windows.ProcessEntry32
	e.Size = uint32(unsafe.Sizeof(e))
	if err := windows.Process32First(snap, &e); err != nil {
		return nil, err
	}
	out := make(map[int]winProc)
	for {
		pid := int(e.ProcessID)
		out[pid] = winProc{
			pid:  pid,
			ppid: int(e.ParentProcessID),
			exe:  windows.UTF16ToString(e.ExeFile[:]),
		}
		if err := windows.Process32Next(snap, &e); err != nil {
			if err == windows.ERROR_NO_MORE_FILES {
				return out, nil
			}
			return nil, err
		}
	}
}

func readWindowsProcStart(pid int) (time.Time, bool) {
	if pid <= 0 {
		return time.Time{}, false
	}
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
	if err != nil {
		return time.Time{}, false
	}
	defer windows.CloseHandle(h)
	var creation, exit, kernel, user windows.Filetime
	if err := windows.GetProcessTimes(h, &creation, &exit, &kernel, &user); err != nil {
		return time.Time{}, false
	}
	return time.Unix(0, creation.Nanoseconds()), true
}

func winCmdlineSizeStatus(err error) bool {
	return errors.Is(err, windows.STATUS_INFO_LENGTH_MISMATCH) ||
		errors.Is(err, windows.STATUS_BUFFER_OVERFLOW) ||
		errors.Is(err, windows.STATUS_BUFFER_TOO_SMALL)
}

func winCmdlineSizeOK(need uint32) bool {
	return need >= uint32(unsafe.Sizeof(windows.NTUnicodeString{})) && need <= winMaxCmdlineBytes
}

func winCmdlineTextInside(buf unsafe.Pointer, need uint32, us *windows.NTUnicodeString) bool {
	if us.Length == 0 || us.Length%2 != 0 || us.Buffer == nil {
		return false
	}
	lo, hi := uintptr(buf), uintptr(buf)+uintptr(need)
	text, end := uintptr(unsafe.Pointer(us.Buffer)), uintptr(unsafe.Pointer(us.Buffer))+uintptr(us.Length)
	return text >= lo && end <= hi && end >= text
}

func readWindowsProcArgv(pid int) ([]string, bool) {
	if pid <= 0 {
		return nil, false
	}
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
	if err != nil {
		return nil, false
	}
	defer windows.CloseHandle(h)

	var need uint32
	err = windows.NtQueryInformationProcess(h, windows.ProcessCommandLineInformation, nil, 0, &need)
	if !winCmdlineSizeStatus(err) || !winCmdlineSizeOK(need) {
		return nil, false
	}
	words := make([]uintptr, (int(need)+int(unsafe.Sizeof(uintptr(0)))-1)/int(unsafe.Sizeof(uintptr(0))))
	buf := unsafe.Pointer(&words[0])
	var got uint32
	if err := windows.NtQueryInformationProcess(h, windows.ProcessCommandLineInformation, buf, need, &got); err != nil {
		return nil, false
	}
	us := (*windows.NTUnicodeString)(buf)
	if !winCmdlineTextInside(buf, need, us) {
		return nil, false
	}
	argv, err := windows.DecomposeCommandLine(us.String())
	if err != nil || len(argv) == 0 {
		return nil, false
	}
	return argv, true
}
