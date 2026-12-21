//go:build windows

package enforce

import (
	"errors"
	"fmt"
	"syscall"
)

const prioProcess = 0

const processSetInformation = 0x0200

var procSetPriorityClass = syscall.NewLazyDLL("kernel32.dll").NewProc("SetPriorityClass")

func defaultSetpriority(which, who, prio int) error {
	if which != prioProcess {
		return errors.New("enforce: only process priority is supported on Windows")
	}
	if who <= 0 {
		return fmt.Errorf("enforce: refusing to change priority of PID %d", who)
	}
	h, err := syscall.OpenProcess(processSetInformation, false, uint32(who))
	if err != nil {
		return fmt.Errorf("OpenProcess: %w", err)
	}
	defer syscall.CloseHandle(h)
	r, _, callErr := procSetPriorityClass.Call(uintptr(h), uintptr(windowsPriorityClass(prio)))
	if r == 0 {
		return fmt.Errorf("SetPriorityClass: %w", callErr)
	}
	return nil
}
