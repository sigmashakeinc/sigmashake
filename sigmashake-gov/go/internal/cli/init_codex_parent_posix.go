//go:build !windows

package cli

import (
	"errors"
	"os"
	"path/filepath"

	"golang.org/x/sys/unix"
)

func codexBindParent(targetPath string) (*os.File, error) {
	dir := filepath.Dir(targetPath)
	fd, err := unix.Open(dir, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW, 0)
	if err != nil {
		return nil, err
	}
	f := os.NewFile(uintptr(fd), dir)
	if f == nil {
		_ = unix.Close(fd)
		return nil, errors.New("create Codex parent directory handle")
	}
	if err := codexParentStillBound(f, targetPath); err != nil {
		_ = f.Close()
		return nil, err
	}
	return f, nil
}

func codexParentStillBound(parent *os.File, targetPath string) error {
	opened, err := parent.Stat()
	if err != nil {
		return err
	}
	live, err := os.Lstat(filepath.Dir(targetPath))
	if err != nil {
		return err
	}
	if live.Mode()&os.ModeSymlink != 0 || !opened.IsDir() || !os.SameFile(opened, live) {
		return errors.New("Codex transaction parent changed while bound")
	}
	return nil
}
