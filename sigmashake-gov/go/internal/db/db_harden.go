package db

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/sigmashakeinc/ssg-go/internal/config"
)

func (d *DB) HardenFiles() []error {
	if d == nil {
		return nil
	}
	mainFile := dsnFilePath(d.path)
	if mainFile == "" || mainFile == ":memory:" || strings.Contains(d.path, "mode=memory") {
		return nil
	}
	var errs []error
	for _, p := range []string{mainFile, mainFile + "-wal", mainFile + "-shm"} {
		if err := hardenOne(p); err != nil {
			errs = append(errs, err)
		}
	}
	return errs
}

func hardenOne(path string) error {
	base := filepath.Base(path)
	fi, err := os.Lstat(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return fmt.Errorf("db: harden %s: %v", base, config.ErrWithoutPath(err))
	}
	if !fi.Mode().IsRegular() {
		return fmt.Errorf("db: harden %s: skipped, not a regular file", base)
	}
	if runtime.GOOS == "windows" {
		if err := config.HardenFileACL(path); err != nil {
			return errors.New(config.HardenWarning(path, config.ErrWithoutPath(err)))
		}
		return nil
	}
	if fi.Mode().Perm()&0o077 == 0 {
		return nil
	}
	if err := os.Chmod(path, 0o600); err != nil {
		return fmt.Errorf("db: harden %s: %v", base, config.ErrWithoutPath(err))
	}
	return nil
}
