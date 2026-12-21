//go:build linux || darwin || freebsd || netbsd || openbsd || dragonfly

package run

import (
	"errors"

	"github.com/sigmashakeinc/diskd/internal/classes"
)

func acquire(path string) (func(), error) {
	release, err := classes.TryLockFile(path)
	if errors.Is(err, classes.ErrLockBusy) {
		return nil, ErrBusy
	}
	return release, err
}
