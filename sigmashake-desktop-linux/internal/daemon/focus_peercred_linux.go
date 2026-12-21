//go:build linux

package daemon

import (
	"net"
	"os"
	"syscall"
)

func peerIsSameUser(conn net.Conn) bool {
	uc, ok := conn.(*net.UnixConn)
	if !ok {
		return false
	}
	raw, err := uc.SyscallConn()
	if err != nil {
		return false
	}
	var cred *syscall.Ucred
	var credErr error
	if ctlErr := raw.Control(func(fd uintptr) {
		cred, credErr = syscall.GetsockoptUcred(int(fd), syscall.SOL_SOCKET, syscall.SO_PEERCRED)
	}); ctlErr != nil || credErr != nil || cred == nil {
		return false
	}
	return cred.Uid == uint32(os.Getuid())
}
