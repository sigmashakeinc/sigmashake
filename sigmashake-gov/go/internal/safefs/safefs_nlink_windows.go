//go:build windows

package safefs

import (
	"os"
	"syscall"
)

func handleLinkCount(f *os.File) (uint64, bool, error) {
	rc, err := f.SyscallConn()
	if err != nil {
		return 0, false, err
	}
	var info syscall.ByHandleFileInformation
	var infoErr error
	if err = rc.Control(func(fd uintptr) {
		infoErr = syscall.GetFileInformationByHandle(syscall.Handle(fd), &info)
	}); err != nil {
		return 0, false, err
	}
	if infoErr != nil {
		return 0, false, infoErr
	}
	return uint64(info.NumberOfLinks), true, nil
}
