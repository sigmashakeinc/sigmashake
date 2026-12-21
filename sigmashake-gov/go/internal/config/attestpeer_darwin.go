//go:build darwin

package config

import (
	"errors"
	"fmt"
	"net"
	"os"

	"golang.org/x/sys/unix"
)

const (
	darwinSolLocal     = 0
	darwinLocalPeerPID = 2
)

func peerProcessOf(conn net.Conn) (PeerProcess, error) {
	uc, ok := conn.(*net.UnixConn)
	if !ok {
		return PeerProcess{}, ErrPeerUnsupported
	}
	raw, err := uc.SyscallConn()
	if err != nil {
		return PeerProcess{}, err
	}
	var uid uint32
	var pid int
	var credErr error
	if ctlErr := raw.Control(func(fd uintptr) {
		cred, e := unix.GetsockoptXucred(int(fd), unix.SOL_LOCAL, unix.LOCAL_PEERCRED)
		if e != nil {
			credErr = e
			return
		}
		uid = cred.Uid
		pid, credErr = unix.GetsockoptInt(int(fd), darwinSolLocal, darwinLocalPeerPID)
	}); ctlErr != nil {
		return PeerProcess{}, ctlErr
	}
	if credErr != nil {
		return PeerProcess{}, credErr
	}
	if pid <= 0 {
		return PeerProcess{}, fmt.Errorf("the kernel reports process id %d for the peer", pid)
	}
	start, err := processStart(uint32(pid))
	if err != nil {
		return PeerProcess{}, err
	}
	return PeerProcess{PID: uint32(pid), UID: uid, Start: start}, nil
}

func peerIsSelf(p PeerProcess) bool { return p.UID == uint32(os.Geteuid()) }

func processStart(pid uint32) (uint64, error) {
	kp, err := unix.SysctlKinfoProc("kern.proc.pid", int(pid))
	if err != nil {
		return 0, err
	}
	if uint32(kp.Proc.P_pid) != pid {
		return 0, errors.New("the process does not exist")
	}
	tv := kp.Proc.P_starttime
	if tv.Sec <= 0 {
		return 0, errors.New("the kernel reports no start time")
	}
	return uint64(tv.Sec)*1_000_000 + uint64(tv.Usec), nil
}
