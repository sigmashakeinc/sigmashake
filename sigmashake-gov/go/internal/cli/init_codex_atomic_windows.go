//go:build windows

package cli

import (
	"fmt"
	"os"
	"path/filepath"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	codexMoveFileWriteThrough = 0x8
	codexReplaceFlags         = 0
)

var codexReplaceFileW = windows.NewLazySystemDLL("kernel32.dll").NewProc("ReplaceFileW")

func codexAtomicBackupPath(tempPath, candidatePath string) string { return candidatePath }

func codexUTF16Ptr(path string) (*uint16, error) {
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return nil, fmt.Errorf("encode Windows path %q: %w", path, err)
	}
	return p, nil
}

func codexAtomicMoveNoReplace(from, to string) error {
	parent, err := codexBindParent(from)
	if err != nil {
		return err
	}
	defer parent.Close()
	return codexAtomicMoveNoReplaceIn(parent, from, to)
}

func codexAtomicMoveNoReplaceIn(parent *os.File, from, to string) error {
	if filepath.Dir(from) != filepath.Dir(to) {
		return fmt.Errorf("atomic move crosses bound parent: %s -> %s", from, to)
	}
	if err := codexParentStillBound(parent, from); err != nil {
		return err
	}
	fromPtr, err := codexUTF16Ptr(from)
	if err != nil {
		return err
	}
	toPtr, err := codexUTF16Ptr(to)
	if err != nil {
		return err
	}
	if err := windows.MoveFileEx(fromPtr, toPtr, codexMoveFileWriteThrough); err != nil {
		return fmt.Errorf("atomic no-replace move %s -> %s: %w", from, to, err)
	}
	return nil
}

func codexWindowsReplace(targetPath, replacementPath, backupPath string, _ bool) error {
	targetPtr, err := codexUTF16Ptr(targetPath)
	if err != nil {
		return err
	}
	replacementPtr, err := codexUTF16Ptr(replacementPath)
	if err != nil {
		return err
	}
	backupPtr, err := codexUTF16Ptr(backupPath)
	if err != nil {
		return err
	}
	r1, _, callErr := codexReplaceFileW.Call(
		uintptr(unsafe.Pointer(targetPtr)),
		uintptr(unsafe.Pointer(replacementPtr)),
		uintptr(unsafe.Pointer(backupPtr)),
		uintptr(codexReplaceFlags),
		0,
		0,
	)
	if r1 == 0 {
		if callErr == syscall.Errno(0) {
			callErr = syscall.EINVAL
		}
		replaceErr := fmt.Errorf("ReplaceFileW %s <- %s: %w", targetPath, replacementPath, callErr)
		return replaceErr
	}
	return nil
}

func codexAtomicInstall(parent *os.File, tempPath, targetPath, backupPath string, targetExists bool) error {
	if !targetExists {
		return codexAtomicMoveNoReplaceIn(parent, tempPath, targetPath)
	}
	if err := codexParentStillBound(parent, targetPath); err != nil {
		return err
	}
	return codexWindowsReplace(targetPath, tempPath, backupPath, false)
}

func codexAtomicRestoreBackup(targetPath, backupPath, quarantinePath string, targetExists bool) (string, error) {
	parent, err := codexBindParent(targetPath)
	if err != nil {
		return "", err
	}
	defer parent.Close()
	return codexAtomicRestoreBackupIn(parent, targetPath, backupPath, quarantinePath, targetExists)
}

func codexAtomicRestoreBackupIn(parent *os.File, targetPath, backupPath, quarantinePath string, targetExists bool) (string, error) {
	if !targetExists {
		return "", codexAtomicMoveNoReplaceIn(parent, backupPath, targetPath)
	}
	if err := codexAtomicMoveNoReplaceIn(parent, targetPath, quarantinePath); err != nil {
		return "", err
	}
	if err := codexAtomicMoveNoReplaceIn(parent, backupPath, targetPath); err != nil {
		restoreErr := codexAtomicMoveNoReplaceIn(parent, quarantinePath, targetPath)
		if restoreErr != nil {
			return "", fmt.Errorf("Windows rollback retained original at %s and displaced target at %s: %w; restore: %v", backupPath, quarantinePath, err, restoreErr)
		}
		return "", err
	}
	return quarantinePath, nil
}
