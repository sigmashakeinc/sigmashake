//go:build windows

package operators

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"strings"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/winhide"
	"golang.org/x/sys/windows"
)

var currentUser = user.Current

func protect(path string) error {
	u, err := currentUser()
	if err != nil || u.Uid == "" {
		return errors.New("current user is unknown")
	}
	cmd := exec.Command("icacls", path, "/inheritance:r", "/grant:r", "*"+u.Uid+":F")
	winhide.Hide(cmd)
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("icacls: %w: %s", err, strings.TrimSpace(string(out)))
	}
	return nil
}

const (
	renameAttempts = 5
	renameWait     = 20 * time.Millisecond
)

func renameFile(oldpath, newpath string) error {
	err := os.Rename(oldpath, newpath)
	for i := 1; i < renameAttempts && renameBusy(err); i++ {
		time.Sleep(renameWait)
		err = os.Rename(oldpath, newpath)
	}
	return err
}

func renameBusy(err error) bool {
	return errors.Is(err, os.ErrPermission) || errors.Is(err, windows.ERROR_SHARING_VIOLATION)
}

func fileBusy(err error) bool { return renameBusy(err) }

func syncDir(string) {}

func lockExclusive(path string) (release func(), err error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	h := windows.Handle(f.Fd())
	if err := windows.LockFileEx(h, windows.LOCKFILE_EXCLUSIVE_LOCK, 0, 1, 0, new(windows.Overlapped)); err != nil {
		_ = f.Close()
		return nil, err
	}
	return func() {
		_ = windows.UnlockFileEx(h, 0, 1, 0, new(windows.Overlapped))
		_ = f.Close()
	}, nil
}
