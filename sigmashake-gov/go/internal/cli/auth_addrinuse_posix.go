//go:build !windows

package cli

import (
	"errors"
	"syscall"
)

func authAddrInUse(err error) bool {
	return errors.Is(err, syscall.EADDRINUSE)
}
