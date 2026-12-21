//go:build windows

package config

import (
	"errors"
	"fmt"
	"net"

	"golang.org/x/sys/windows"
)

func peerProcessOf(conn net.Conn) (PeerProcess, error) {
	pid, err := peerPIDFn(conn)
	if err != nil {
		return PeerProcess{}, fmt.Errorf("cannot read the process of the socket peer: %w", err)
	}
	if pid == 0 {
		return PeerProcess{}, errors.New("the process id of the socket peer is 0")
	}
	sid, err := peerUserSIDFn(pid)
	if err != nil {
		return PeerProcess{}, fmt.Errorf("cannot read the user of the socket peer: %w", err)
	}
	if sid == nil || !sid.IsValid() {
		return PeerProcess{}, errors.New("the user SID of the socket peer is not valid")
	}
	start, err := processStart(pid)
	if err != nil {
		return PeerProcess{}, fmt.Errorf("cannot read the start time of the socket peer: %w", err)
	}
	return PeerProcess{PID: pid, SID: sid.String(), Start: start}, nil
}

func peerIsSelf(p PeerProcess) bool {
	own, err := hardenFileACLTokenUser()
	if err != nil || p.SID == "" {
		return false
	}
	return p.SID == own.User.Sid.String()
}

func processStart(pid uint32) (uint64, error) {
	proc, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		return 0, fmt.Errorf("open the process: %w", err)
	}
	defer windows.CloseHandle(proc)
	var creation, exit, kernel, user windows.Filetime
	if err := windows.GetProcessTimes(proc, &creation, &exit, &kernel, &user); err != nil {
		return 0, fmt.Errorf("read the process times: %w", err)
	}
	v := uint64(creation.HighDateTime)<<32 | uint64(creation.LowDateTime)
	if v == 0 {
		return 0, errors.New("the system reports no creation time")
	}
	return v, nil
}
