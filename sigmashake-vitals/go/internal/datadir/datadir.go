package datadir

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
)

func Path() (string, error) {
	if v := os.Getenv("SIGMASHAKE_VITALS_DIR"); v != "" {
		return v, nil
	}

	base, err := os.UserConfigDir()
	if err != nil {
		home, herr := os.UserHomeDir()
		if herr != nil {
			return os.TempDir(), err
		}
		base = filepath.Join(home, ".config")
	}
	return filepath.Join(base, "sigmashake-vitals"), nil
}

func Resolve() (string, error) {
	dir, err := Path()
	if err != nil {
		return dir, err
	}
	if err := EnsurePrivate(dir); err != nil {
		return dir, err
	}
	return dir, nil
}

func EnsurePrivate(dir string) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	if runtime.GOOS == "windows" {
		return nil
	}
	fi, err := os.Lstat(dir)
	if err != nil {
		return err
	}
	if fi.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("datadir: %s is a symbolic link: refused", dir)
	}
	if !fi.IsDir() {
		return fmt.Errorf("datadir: %s is not a directory", dir)
	}
	perm := fi.Mode().Perm()
	if perm&0o002 != 0 {
		return fmt.Errorf("datadir: %s is writable by any user (mode %04o): refused", dir, perm)
	}
	if perm != 0o700 {
		if err := os.Chmod(dir, 0o700); err != nil {
			return fmt.Errorf("datadir: cannot set mode 0700 on %s (mode %04o): %w", dir, perm, err)
		}
	}
	return nil
}
