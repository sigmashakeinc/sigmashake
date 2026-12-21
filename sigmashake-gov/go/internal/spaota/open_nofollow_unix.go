//go:build linux || darwin || freebsd || netbsd || openbsd || dragonfly

package spaota

import (
	"os"
	"syscall"
)

func openSignedCopy(path string) (*os.File, error) {
	return os.OpenFile(path, syscall.O_RDONLY|syscall.O_NONBLOCK|syscall.O_NOFOLLOW, 0)
}
