//go:build windows

package config

import (
	"errors"
	"fmt"
	"net"
	"unsafe"

	"golang.org/x/sys/windows"
)

const sioAFUnixGetPeerPID = windows.IOC_OUT | windows.IOC_VENDOR | 256

var peerPIDFn = realPeerPID

var peerUserSIDFn = realPeerUserSID

func init() { peerOSCheck = verifyPeerSID }

func verifyPeerSID(conn net.Conn) error {
	pid, err := peerPIDFn(conn)
	if err != nil {
		return fmt.Errorf("cannot read the process of the daemon socket peer: %w", err)
	}
	if pid == 0 {
		return errors.New("cannot read the process of the daemon socket peer: the process id is 0")
	}
	peerSID, err := peerUserSIDFn(pid)
	if err != nil {
		return fmt.Errorf("cannot read the user of the daemon socket peer: %w", err)
	}
	own, err := hardenFileACLTokenUser()
	if err != nil {
		return fmt.Errorf("cannot read the user of this process: %w", err)
	}
	if peerSID == nil || !peerSID.IsValid() || !peerSIDTrusted(peerSID.String(), own.User.Sid.String()) {
		return fmt.Errorf("%w (peer pid %d)", ErrDaemonPeerUID, pid)
	}
	return nil
}

func realPeerPID(conn net.Conn) (uint32, error) {
	uc, ok := conn.(*net.UnixConn)
	if !ok {
		return 0, errors.New("the conn is not a unix socket")
	}
	raw, err := uc.SyscallConn()
	if err != nil {
		return 0, err
	}
	var pid, returned uint32
	var ioErr error
	if ctlErr := raw.Control(func(fd uintptr) {
		ioErr = windows.WSAIoctl(windows.Handle(fd), sioAFUnixGetPeerPID,
			nil, 0, (*byte)(unsafe.Pointer(&pid)), uint32(unsafe.Sizeof(pid)), &returned, nil, 0)
	}); ctlErr != nil {
		return 0, ctlErr
	}
	if ioErr != nil {
		return 0, ioErr
	}
	return pid, nil
}

func realPeerUserSID(pid uint32) (*windows.SID, error) {
	proc, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		return nil, fmt.Errorf("open the peer process: %w", err)
	}
	defer windows.CloseHandle(proc)
	var token windows.Token
	if err := windows.OpenProcessToken(proc, windows.TOKEN_QUERY, &token); err != nil {
		return nil, fmt.Errorf("open the peer token: %w", err)
	}
	defer token.Close()
	tokenUser, err := token.GetTokenUser()
	if err != nil {
		return nil, fmt.Errorf("read the peer token user: %w", err)
	}
	return tokenUser.User.Sid.Copy()
}
