//go:build !windows

package server

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"syscall"
)

var handoffOwnerUID = func() uint32 { return uint32(os.Geteuid()) }

func handoffPrivate(fi os.FileInfo) bool {
	st, ok := fi.Sys().(*syscall.Stat_t)
	return ok && st.Uid == handoffOwnerUID() && fi.Mode()&os.ModeSymlink == 0
}

func handoffDirOK(fi os.FileInfo) bool {
	return fi.IsDir() && handoffPrivate(fi) && fi.Mode().Perm()&0o077 == 0
}

func ensureHandoffDir(dir string) error {
	if err := os.Mkdir(dir, 0o700); err != nil && !errors.Is(err, os.ErrExist) {
		return err
	}
	fi, err := os.Lstat(dir)
	if err != nil {
		return err
	}
	if !handoffDirOK(fi) {
		return errHandoffUnsafe
	}
	return nil
}

func writeSessionHandoff(dir string, data []byte) error {
	if err := ensureHandoffDir(dir); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".sessions-*.tmp")
	if err != nil {
		return err
	}
	name := tmp.Name()
	fail := func(err error) error {
		_ = tmp.Close()
		_ = os.Remove(name)
		return err
	}
	if err := tmp.Chmod(0o600); err != nil {
		return fail(err)
	}
	if _, err := tmp.Write(data); err != nil {
		return fail(err)
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(name)
		return err
	}
	if err := os.Rename(name, sessionHandoffFilePath(dir)); err != nil {
		_ = os.Remove(name)
		return err
	}
	return nil
}

func takeSessionHandoff(dir string) ([]byte, error) {
	di, err := os.Lstat(dir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, errHandoffNone
		}
		return nil, err
	}
	if !handoffDirOK(di) {
		return nil, errHandoffUnsafe
	}
	path := sessionHandoffFilePath(dir)
	defer func() { _ = os.Remove(path) }()
	fi, err := os.Lstat(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, errHandoffNone
		}
		return nil, err
	}
	if !fi.Mode().IsRegular() || fi.Mode().Perm() != 0o600 || !handoffPrivate(fi) || fi.Size() > sessionHandoffMaxBytes {
		return nil, errHandoffUnsafe
	}
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", errHandoffUnsafe, err)
	}
	defer f.Close()
	if of, err := f.Stat(); err != nil || !os.SameFile(fi, of) {
		return nil, errHandoffUnsafe
	}
	raw, err := io.ReadAll(io.LimitReader(f, sessionHandoffMaxBytes+1))
	if err != nil {
		return nil, err
	}
	if len(raw) > sessionHandoffMaxBytes {
		return nil, errHandoffUnsafe
	}
	return raw, nil
}

func sessionHandoffDirOf(home string) string {
	return filepath.Join(home, sessionHandoffDirName)
}
