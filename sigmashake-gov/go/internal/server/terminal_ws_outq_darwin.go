//go:build darwin

package server

import (
	"syscall"

	"golang.org/x/sys/unix"
)

func wsSendQueueEmpty(ws *wsServerConn) (empty, ok bool) {
	if ws == nil || ws.conn == nil {
		return false, false
	}
	sc, isSC := ws.conn.(syscall.Conn)
	if !isSC {
		return false, false
	}
	rc, err := sc.SyscallConn()
	if err != nil {
		return false, false
	}
	n, optErr := 0, error(nil)
	if cerr := rc.Control(func(fd uintptr) {
		n, optErr = unix.GetsockoptInt(int(fd), unix.SOL_SOCKET, unix.SO_NWRITE)
	}); cerr != nil || optErr != nil {
		return false, false
	}
	return n == 0, true
}
