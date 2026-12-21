//go:build windows

package terminal

import (
	"errors"
	"time"
)

func RunOnPty(dir string, env []string, timeout time.Duration, name string, args ...string) (string, int, error) {
	return "", -1, errors.New("RunOnPty: not supported on windows")
}
