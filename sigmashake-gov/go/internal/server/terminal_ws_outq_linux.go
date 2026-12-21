//go:build linux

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
	n, ioErr := 0, error(nil)
	if cerr := rc.Control(func(fd uintptr) {
		n, ioErr = unix.IoctlGetInt(int(fd), unix.SIOCOUTQ)
	}); cerr != nil || ioErr != nil {
		return false, false
	}
	return n == 0, true
}
