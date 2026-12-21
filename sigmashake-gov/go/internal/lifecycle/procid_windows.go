//go:build windows

package lifecycle

import (
	"errors"
	"fmt"

	"golang.org/x/sys/windows"
)

type processStatusKind int

const (
	processUnknownKind processStatusKind = iota
	processAliveKind
	processDeadKind
)

func processStatus(pid int) processStatusKind {
	if pid <= 0 {
		return processDeadKind
	}
	handle, err := windows.OpenProcess(windows.SYNCHRONIZE, false, uint32(pid))
	if err != nil {
		if errors.Is(err, windows.ERROR_INVALID_PARAMETER) {
			return processDeadKind
		}
		return processUnknownKind
	}
	defer windows.CloseHandle(handle) //nolint:errcheck -- liveness probe only
	status, err := windows.WaitForSingleObject(handle, 0)
	if err != nil {
		return processUnknownKind
	}
	switch status {
	case uint32(windows.WAIT_TIMEOUT):
		return processAliveKind
	case uint32(windows.WAIT_OBJECT_0):
		return processDeadKind
	default:
		return processUnknownKind
	}
}

func processStartToken(pid int) (string, bool) {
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

func processExecutablePath(pid int) (string, bool) {
	handle, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
	if err != nil {
		return "", false
	}
	defer windows.CloseHandle(handle) //nolint:errcheck -- read-only query
	buf := make([]uint16, windows.MAX_PATH)
	size := uint32(len(buf))
	if err := windows.QueryFullProcessImageName(handle, 0, &buf[0], &size); err != nil {
		return "", false
	}
	return windows.UTF16ToString(buf[:size]), true
}
