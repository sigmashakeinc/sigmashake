//go:build windows

package run

import (
	"errors"
	"os"
	"syscall"
)

const errNoProcess = syscall.Errno(87)

func acquire(path string) (func(), error) {
	return tryExclLock(path, pidAlive)
}

func pidAlive(pid int) bool {
	p, err := os.FindProcess(pid)
	if err == nil {
		_ = p.Release()
	}
	return pidVerdict(err, func(e error) bool { return errors.Is(e, errNoProcess) })
}
