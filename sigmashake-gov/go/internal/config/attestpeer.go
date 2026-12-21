package config

import (
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
)

var ErrPeerUnsupported = errors.New("the kernel process identity of the peer is not available on this system")

type PeerProcess struct {
	PID   uint32
	UID   uint32
	SID   string
	Start uint64
}

func PeerProcessOf(conn net.Conn) (PeerProcess, error) {
	p, err := peerProcessOf(conn)
	if err != nil {
		return PeerProcess{}, err
	}
	if p.PID == 0 {
		return PeerProcess{}, errors.New("the kernel reports no process id for the peer")
	}
	return p, nil
}

func (p PeerProcess) IsSelf() bool { return peerIsSelf(p) }

func ProcessStart(pid uint32) (uint64, error) { return processStart(pid) }

func parseProcStatStart(stat string) (uint64, error) {
	end := strings.LastIndexByte(stat, ')')
	if end < 0 {
		return 0, errors.New("the stat line has no command field")
	}
	fields := strings.Fields(stat[end+1:])
	const startIndex = 22 - 3
	if len(fields) <= startIndex {
		return 0, errors.New("the stat line is too short")
	}
	v, err := strconv.ParseUint(fields[startIndex], 10, 64)
	if err != nil {
		return 0, fmt.Errorf("the start time field is not a number: %w", err)
	}
	return v, nil
}

const AttestSocketEnv = "SSG_ATTEST_SOCKET"

const attestSocketName = "attest.sock"

func attestSocketLong() string {
	if p := os.Getenv(AttestSocketEnv); p != "" {
		return p
	}
	return Path("run", attestSocketName)
}

func AttestSocketPath() string {
	long := attestSocketLong()
	if os.Getenv(AttestSocketEnv) != "" || !socketPathTooLong(long) {
		return long
	}
	fb, ok := attestSocketFallback(long)
	if !ok {
		return long
	}
	if exists, safe := ownedSocketDir(filepath.Dir(fb)); exists && !safe {
		return long
	}
	return fb
}

func attestSocketFallback(long string) (string, bool) {
	fb, ok := fallbackSocketPath(long)
	if !ok {
		return "", false
	}
	p := filepath.Join(filepath.Dir(fb), attestSocketName)
	if socketPathTooLong(p) {
		return "", false
	}
	return p, true
}

func EnsureAttestSocketDir(sock string) error {
	if socketPathTooLong(sock) {
		return fmt.Errorf("attest socket path %s is %d bytes; the limit is %d bytes; set %s to a shorter path", sock, len(sock), socketPathLimit(), AttestSocketEnv)
	}
	dir := filepath.Dir(sock)
	if runtime.GOOS != "windows" {
		if fb, ok := attestSocketFallback(attestSocketLong()); ok && sock == fb && fb != attestSocketLong() {
			if err := os.Mkdir(dir, 0o700); err != nil && !os.IsExist(err) {
				return err
			}
			if _, safe := ownedSocketDir(dir); !safe {
				return fmt.Errorf("attest socket directory %s is not a private directory owned by this user", dir)
			}
			_ = os.Chmod(dir, 0o700)
			return nil
		}
	}
	return os.MkdirAll(dir, 0o700)
}
