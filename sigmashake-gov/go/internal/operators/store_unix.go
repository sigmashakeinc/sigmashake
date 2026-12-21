//go:build !windows

package operators

import (
	"os"
	"path/filepath"

	"golang.org/x/sys/unix"
)

func protect(path string) error {
	return os.Chmod(path, 0o600)
}

func renameFile(oldpath, newpath string) error {
	return os.Rename(oldpath, newpath)
}

func fileBusy(error) bool { return false }

func syncDir(dir string) {
	if d, err := os.Open(dir); err == nil {
		_ = d.Sync()
		_ = d.Close()
	}
}

var flock = unix.Flock

func lockExclusive(path string) (release func(), err error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if err := flock(int(f.Fd()), unix.LOCK_EX); err != nil {
		_ = f.Close()
		return nil, err
	}
	return func() {
		_ = flock(int(f.Fd()), unix.LOCK_UN)
		_ = f.Close()
	}, nil
}
