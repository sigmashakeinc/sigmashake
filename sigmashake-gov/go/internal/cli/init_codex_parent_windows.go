//go:build windows

package cli

import (
	"errors"
	"os"
	"path/filepath"

	"golang.org/x/sys/windows"
)

func codexBindParent(targetPath string) (*os.File, error) {
	dir := filepath.Dir(targetPath)
	dirPtr, err := windows.UTF16PtrFromString(dir)
	if err != nil {
		return nil, err
	}
	attrs, err := windows.GetFileAttributes(dirPtr)
	if err != nil {
		return nil, err
	}
	if attrs&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 {
		return nil, errors.New("Codex transaction parent is a reparse point")
	}
	h, err := windows.CreateFile(
		dirPtr,
		windows.FILE_READ_ATTRIBUTES,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE,
		nil,
		windows.OPEN_EXISTING,
		windows.FILE_FLAG_BACKUP_SEMANTICS|windows.FILE_FLAG_OPEN_REPARSE_POINT,
		0,
	)
	if err != nil {
		return nil, err
	}
	return os.NewFile(uintptr(h), dir), nil
}

func codexParentStillBound(parent *os.File, targetPath string) error {
	if parent == nil {
		return errors.New("Codex transaction parent is not bound")
	}
	return nil
}
