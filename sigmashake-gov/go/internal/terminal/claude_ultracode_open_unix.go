//go:build !windows

package terminal

import (
	"os"
	"syscall"
)

func openSettingsFile(path string) (*os.File, error) {
	return os.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK|syscall.O_NOFOLLOW, 0)
}
