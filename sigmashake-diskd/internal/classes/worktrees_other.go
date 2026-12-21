//go:build !windows

package classes

import (
	"errors"
	"syscall"

	"github.com/sigmashakeinc/diskd/internal/proc"
)

const wtDirInUseRenames = false

func wtDirInUse(dir string) (bool, error) {
	return proc.CwdUnder(dir)
}

func wtPidAlive(pid int) bool {
	err := syscall.Kill(pid, 0)
	return err == nil || !errors.Is(err, syscall.ESRCH)
}
