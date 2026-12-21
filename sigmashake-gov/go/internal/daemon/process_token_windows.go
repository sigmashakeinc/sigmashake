//go:build windows

package daemon

import (
	"errors"
	"fmt"

	"golang.org/x/sys/windows"
)

func processBirthToken(pid int) (string, bool) {
	handle, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
	if err != nil {
		return "", false
	}
	defer windows.CloseHandle(handle) //nolint:errcheck -- token already captured
	var created, exited, kernel, user windows.Filetime
	if err := windows.GetProcessTimes(handle, &created, &exited, &kernel, &user); err != nil {
		return "", false
	}
	return fmt.Sprintf("%08x%08x", uint32(created.HighDateTime), created.LowDateTime), true
}

var processPIDStatus = func(pid int) processLiveness {
	if pid <= 0 {
		return processDead
	}
	handle, err := windows.OpenProcess(windows.SYNCHRONIZE, false, uint32(pid))
	if err != nil {
		if errors.Is(err, windows.ERROR_INVALID_PARAMETER) {
			return processDead
		}
		return processUnknown
	}
	defer windows.CloseHandle(handle) //nolint:errcheck -- liveness probe only
	status, err := windows.WaitForSingleObject(handle, 0)
	if err != nil {
		return processUnknown
	}
	if status == uint32(windows.WAIT_TIMEOUT) {
		return processAlive
	}
	if status == uint32(windows.WAIT_OBJECT_0) {
		return processDead
	}
	return processUnknown
}

func processIsZombie(int) bool { return false }
