//go:build windows

package voicesettings

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"golang.org/x/sys/windows"
)

func openLockFile(path string) (*os.File, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	pathPtr, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return nil, err
	}
	handle, err := windows.CreateFile(
		pathPtr,
		windows.GENERIC_READ|windows.GENERIC_WRITE,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE,
		nil,
		windows.OPEN_ALWAYS,
		windows.FILE_ATTRIBUTE_NORMAL,
		0,
	)
	if err != nil {
		return nil, err
	}
	return os.NewFile(uintptr(handle), path), nil
}

func lockExclusive(path string) (release func(), err error) {
	f, err := openLockFile(path)
	if err != nil {
		return nil, err
	}
	h := windows.Handle(f.Fd())
	ol := new(windows.Overlapped)
	if err := windows.LockFileEx(h, windows.LOCKFILE_EXCLUSIVE_LOCK, 0, 1, 0, ol); err != nil {
		_ = f.Close()
		return nil, err
	}
	return func() {
		unlockOl := new(windows.Overlapped)
		_ = windows.UnlockFileEx(h, 0, 1, 0, unlockOl)
		_ = f.Close()
	}, nil
}

func tryLockExclusive(path string) (release func(), acquired bool, err error) {
	f, err := openLockFile(path)
	if err != nil {
		return nil, false, err
	}
	h := windows.Handle(f.Fd())
	ol := new(windows.Overlapped)
	flags := uint32(windows.LOCKFILE_EXCLUSIVE_LOCK | windows.LOCKFILE_FAIL_IMMEDIATELY)
	if lockErr := windows.LockFileEx(h, flags, 0, 1, 0, ol); lockErr != nil {
		_ = f.Close()
		if errors.Is(lockErr, windows.ERROR_LOCK_VIOLATION) {
			return nil, false, nil
		}
		return nil, false, lockErr
	}
	return func() {
		unlockOl := new(windows.Overlapped)
		_ = windows.UnlockFileEx(h, 0, 1, 0, unlockOl)
		_ = f.Close()
	}, true, nil
}

type processState int

const (
	processStateUnknown processState = iota
	processStateAlive
	processStateDead
)

var processStateOf = func(pid int) processState {
	if pid <= 0 {
		return processStateDead
	}
	handle, err := windows.OpenProcess(windows.SYNCHRONIZE, false, uint32(pid))
	if err != nil {
		if errors.Is(err, windows.ERROR_INVALID_PARAMETER) {
			return processStateDead
		}
		return processStateUnknown
	}
	defer func() { _ = windows.CloseHandle(handle) }()
	status, err := windows.WaitForSingleObject(handle, 0)
	if err != nil {
		return processStateUnknown
	}
	switch status {
	case uint32(windows.WAIT_TIMEOUT):
		return processStateAlive
	case uint32(windows.WAIT_OBJECT_0):
		return processStateDead
	default:
		return processStateUnknown
	}
}

var processBirthToken = func(pid int) (string, bool) {
	handle, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
	if err != nil {
		return "", false
	}
	defer func() { _ = windows.CloseHandle(handle) }()
	var created, exited, kernel, user windows.Filetime
	if err := windows.GetProcessTimes(handle, &created, &exited, &kernel, &user); err != nil {
		return "", false
	}
	return fmt.Sprintf("%08x%08x", uint32(created.HighDateTime), created.LowDateTime), true
}
