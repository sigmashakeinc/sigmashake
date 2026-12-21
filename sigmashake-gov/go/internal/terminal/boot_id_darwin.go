//go:build darwin

package terminal

import (
	"strings"

	"golang.org/x/sys/unix"
)

func hostBootID() string {
	s, err := unix.Sysctl("kern.bootsessionuuid")
	if err != nil {
		return ""
	}
	return strings.TrimSpace(s)
}
