//go:build !windows && !darwin

package server

import "golang.org/x/sys/unix"

func socketListens(fd int) bool {
	acc, err := unix.GetsockoptInt(fd, unix.SOL_SOCKET, unix.SO_ACCEPTCONN)
	return err != nil || acc != 0
}
