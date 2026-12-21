//go:build unix

package cli

import (
	"os"
	"syscall"
)

func profileOpenSummary(ref string) (*os.File, error) {
	return os.OpenFile(ref, os.O_RDONLY|syscall.O_NONBLOCK, 0)
}
