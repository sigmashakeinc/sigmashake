//go:build !windows

package terminal

import (
	"errors"

	"golang.org/x/sys/unix"
)

type foregroundPgrper interface {
	ForegroundPgrp() (int, error)
}

func (p *unixPty) ForegroundPgrp() (int, error) {
	if p == nil || p.master == nil {
		return 0, errors.New("pty: no master fd")
	}
	rc, err := p.master.SyscallConn()
	if err != nil {
		return 0, err
	}
	var pgrp int32
	var ioerr error
	if err := rc.Control(func(fd uintptr) {
		v, e := unix.IoctlGetInt(int(fd), unix.TIOCGPGRP)
		pgrp, ioerr = int32(v), e
	}); err != nil {
		return 0, err
	}
	if ioerr != nil {
		return 0, ioerr
	}
	return int(pgrp), nil
}

func platformPtyForeground(s *Session) claudeFgState {
	s.mu.Lock()
	pty := s.pty
	s.mu.Unlock()
	fp, ok := pty.(foregroundPgrper)
	if !ok {
		return claudeFgUnknown
	}
	shell := s.ptyPid()
	if shell <= 0 {
		return claudeFgUnknown
	}
	shellPgrp, err := unix.Getpgid(shell)
	if err != nil || shellPgrp <= 0 {
		return claudeFgUnknown
	}
	fg, err := fp.ForegroundPgrp()
	if err != nil || fg <= 0 {
		return claudeFgUnknown
	}
	if fg == shellPgrp {
		return claudeFgShell
	}
	return claudeFgJob
}
