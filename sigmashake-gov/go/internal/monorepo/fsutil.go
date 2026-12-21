package monorepo

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"syscall"
	"time"
)

var (
	renameFile    = os.Rename
	renameGOOS    = runtime.GOOS
	renameBackoff = 100 * time.Millisecond
)

const renameTries = 5

const (
	winErrorAccessDenied     syscall.Errno = 5
	winErrorSharingViolation syscall.Errno = 32
	winErrorLockViolation    syscall.Errno = 33
)

func renameBusy(goos string, err error) bool {
	var errno syscall.Errno
	if goos != "windows" || !errors.As(err, &errno) {
		return false
	}
	return errno == winErrorAccessDenied || errno == winErrorSharingViolation || errno == winErrorLockViolation
}

func renameRetry(from, to string) error {
	err := renameFile(from, to)
	for try := 1; err != nil && try < renameTries && renameBusy(renameGOOS, err); try++ {
		time.Sleep(renameBackoff)
		err = renameFile(from, to)
	}
	return err
}

func pathExists(path string) bool {
	_, err := os.Lstat(path)
	return err == nil
}

func writeAtomic(path string, data []byte, mode fs.FileMode, overwrite bool) error {
	if !overwrite && pathExists(path) {
		return fmt.Errorf("refusing to overwrite existing file %s", path)
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, "."+filepath.Base(path)+".tmp-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	cleanup := func() { _ = os.Remove(tmpName) }
	if err := fsutilFillTemp(tmp, data, mode); err != nil {
		cleanup()
		return err
	}
	if !overwrite && pathExists(path) {
		cleanup()
		return fmt.Errorf("refusing to overwrite existing file %s", path)
	}
	if err := renameRetry(tmpName, path); err != nil {
		cleanup()
		return err
	}
	return nil
}

func fsutilFillTemp(tmp *os.File, data []byte, mode fs.FileMode) error {
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Chmod(tmp.Name(), mode)
}
