//go:build linux

package config

import (
	"fmt"
	"net"
	"os"
	"strconv"

	"golang.org/x/sys/unix"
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
	var cred *unix.Ucred
	var credErr error
	if ctlErr := raw.Control(func(fd uintptr) {
		cred, credErr = unix.GetsockoptUcred(int(fd), unix.SOL_SOCKET, unix.SO_PEERCRED)
	}); ctlErr != nil {
		return PeerProcess{}, ctlErr
	}
	if credErr != nil {
		return PeerProcess{}, credErr
	}
	if cred.Pid <= 0 {
		return PeerProcess{}, fmt.Errorf("the kernel reports process id %d for the peer", cred.Pid)
	}
	start, err := processStart(uint32(cred.Pid))
	if err != nil {
		return PeerProcess{}, err
	}
	return PeerProcess{PID: uint32(cred.Pid), UID: cred.Uid, Start: start}, nil
}

func peerIsSelf(p PeerProcess) bool { return p.UID == uint32(os.Geteuid()) }

func processStart(pid uint32) (uint64, error) {
	b, err := os.ReadFile("/proc/" + strconv.FormatUint(uint64(pid), 10) + "/stat")
	if err != nil {
		return 0, err
	}
	return parseProcStatStart(string(b))
}
