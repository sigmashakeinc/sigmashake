//go:build windows

package terminal

import (
	"fmt"
	"os"
	"time"

	"golang.org/x/sys/windows"
)

const winClaudeExitWait = 3 * time.Second

func platformClaudeMenuProcessExit(s *Session) (bool, error) {
	return endWinClaude(acceptWindowsShellPid(s), windowsProcTable, windowsProcStart, windowsProcArgv)
}

func endWinClaude(shell int, readTable func() (map[int]winProc, error), startOf func(int) (time.Time, bool), argvOf func(int) ([]string, bool)) (bool, error) {
	table, err := readTable()
	if err != nil {
		return false, fmt.Errorf("%w: the process table is not readable: %v", ErrClaudeSigtermIdentity, err)
	}
	pid, start, err := winClaudeExitTarget(shell, table, startOf, argvOf)
	if err != nil {
		return false, err
	}
	if pid == os.Getpid() {
		return false, ErrClaudeSigtermIdentity
	}
	if err := terminateWinProcessAt(pid, start); err != nil {
		return false, err
	}
	if err := winClaudeGone(shell, pid, readTable, startOf, argvOf); err != nil {
		return false, claudeSigtermSentError{err: err}
	}
	return true, nil
}

func terminateWinProcessAt(pid int, start time.Time) error {
	h, err := windows.OpenProcess(windows.PROCESS_TERMINATE|windows.PROCESS_QUERY_LIMITED_INFORMATION|windows.SYNCHRONIZE, false, uint32(pid))
	if err != nil {
		return fmt.Errorf("open the claude process: %w", err)
	}
	defer windows.CloseHandle(h)
	var creation, exit, kernel, user windows.Filetime
	if err := windows.GetProcessTimes(h, &creation, &exit, &kernel, &user); err != nil || !time.Unix(0, creation.Nanoseconds()).Equal(start) {
		return ErrClaudeSigtermIdentity
	}
	if err := windows.TerminateProcess(h, 1); err != nil {
		return fmt.Errorf("terminate the claude process: %w", err)
	}
	ev, err := windows.WaitForSingleObject(h, uint32(winClaudeExitWait/time.Millisecond))
	if err != nil || ev != windows.WAIT_OBJECT_0 {
		return claudeSigtermSentError{err: fmt.Errorf("claude did not exit within %s of the terminate", winClaudeExitWait)}
	}
	return nil
}
