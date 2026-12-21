//go:build darwin

package server

import "golang.org/x/sys/unix"

const tcpsListen = 1

func socketListens(fd int) bool {
	if acc, err := unix.GetsockoptInt(fd, unix.SOL_SOCKET, unix.SO_ACCEPTCONN); err == nil {
		return acc != 0
	}
	if ci, err := unix.GetsockoptTCPConnectionInfo(fd, unix.IPPROTO_TCP, unix.TCP_CONNECTION_INFO); err == nil {
		return ci.State == tcpsListen
	}
	_, err := unix.Getpeername(fd)
	return err != nil
}
