//go:build windows

package classes

import (
	"os"
	"syscall"
)

const (
	wtProcessQueryLimitedInformation = 0x1000
	wtStillActive                    = 259
	wtErrorInvalidParameter          = syscall.Errno(87)
)

const wtDirInUseRenames = true

func wtDirInUse(dir string) (bool, error) {
	return wtRenameProbe(dir, os.Rename)
}

func wtPidAlive(pid int) bool {
	h, err := syscall.OpenProcess(wtProcessQueryLimitedInformation, false, uint32(pid))
	if err != nil {
		return err != wtErrorInvalidParameter
	}
	defer syscall.CloseHandle(h)
	var code uint32
	if err := syscall.GetExitCodeProcess(h, &code); err != nil {
		return true
	}
	return code == wtStillActive
}
