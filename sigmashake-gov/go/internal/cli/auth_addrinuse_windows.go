//go:build windows

package cli

import (
	"errors"

	"golang.org/x/sys/windows"
)

func authAddrInUse(err error) bool {
	return errors.Is(err, windows.WSAEADDRINUSE)
}
