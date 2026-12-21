//go:build darwin

package config

import (
	"net"

	"golang.org/x/sys/unix"
)

func realPeerUID(conn net.Conn) (uid uint32, supported bool, err error) {
	uc, ok := conn.(*net.UnixConn)
	if !ok {
		return 0, false, nil
	}
	raw, err := uc.SyscallConn()
	if err != nil {
		return 0, true, err
	}
	var credErr error
	if ctlErr := raw.Control(func(fd uintptr) {
		cred, e := unix.GetsockoptXucred(int(fd), unix.SOL_LOCAL, unix.LOCAL_PEERCRED)
		if e != nil {
			credErr = e
			return
		}
		uid = cred.Uid
	}); ctlErr != nil {
		return 0, true, ctlErr
	}
	return uid, true, credErr
}
