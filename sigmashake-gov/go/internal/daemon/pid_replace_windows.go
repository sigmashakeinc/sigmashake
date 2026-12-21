//go:build windows

package daemon

import (
	"fmt"

	"golang.org/x/sys/windows"
)

func daemonAtomicReplacePIDFile(tempPath, targetPath string) error {
	temp, err := windows.UTF16PtrFromString(tempPath)
	if err != nil {
		return err
	}
	target, err := windows.UTF16PtrFromString(targetPath)
	if err != nil {
		return err
	}
	const moveFileReplaceExisting = 0x1
	const moveFileWriteThrough = 0x8
	if err := windows.MoveFileEx(temp, target, moveFileReplaceExisting|moveFileWriteThrough); err != nil {
		return fmt.Errorf("atomically replace daemon PID file: %w", err)
	}
	return nil
}
