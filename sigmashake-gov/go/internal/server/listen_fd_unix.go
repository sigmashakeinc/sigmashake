//go:build !windows

package server

import (
	"fmt"
	"net"
	"os"
	"strconv"
	"strings"
	"syscall"

	"golang.org/x/sys/unix"
)

func adoptOrListen(addr string) (net.Listener, error) {
	fdStr := strings.TrimSpace(os.Getenv(envListenFD))
	if fdStr == "" {
		return net.Listen("tcp", addr)
	}
	fd, err := strconv.Atoi(fdStr)
	if err != nil || fd < 0 {
		_ = os.Unsetenv(envListenFD)
		return nil, fmt.Errorf("server: invalid %s=%q", envListenFD, fdStr)
	}
	f := os.NewFile(uintptr(fd), "ssg-listen")
	if f == nil {
		_ = os.Unsetenv(envListenFD)
		return nil, fmt.Errorf("server: %s=%d: NewFile failed", envListenFD, fd)
	}
	ln, err := net.FileListener(f)
	_ = f.Close()
	_ = os.Unsetenv(envListenFD)
	if err != nil {
		return nil, fmt.Errorf("server: adopt %s=%d: %w", envListenFD, fd, err)
	}
	return ln, nil
}

func (s *Server) prepareListenFDDup() (fd int, restore func(), err error) {
	restore = func() {}
	if s == nil || s.listener == nil {
		return -1, restore, fmt.Errorf("server: no listener to inherit")
	}
	sc, ok := s.listener.(interface {
		SyscallConn() (syscall.RawConn, error)
	})
	if !ok {
		return -1, restore, fmt.Errorf("server: listener type %T does not support SyscallConn()", s.listener)
	}
	rc, err := sc.SyscallConn()
	if err != nil {
		return -1, restore, fmt.Errorf("server: listener SyscallConn(): %w", err)
	}
	dupFD := -1
	var dupErr error
	if cerr := rc.Control(func(ofd uintptr) {
		dupFD, dupErr = unix.FcntlInt(ofd, unix.F_DUPFD_CLOEXEC, 3)
	}); cerr != nil {
		return -1, restore, fmt.Errorf("server: listener dup: %w", cerr)
	}
	if dupErr != nil {
		return -1, restore, fmt.Errorf("server: listener dup: %w", dupErr)
	}
	restore = func() { _ = unix.Close(dupFD) }
	return dupFD, restore, nil
}

func clearListenCloexec(fd int) error {
	if _, err := unix.FcntlInt(uintptr(fd), unix.F_SETFD, 0); err != nil {
		return fmt.Errorf("server: clear CLOEXEC on listen dup: %w", err)
	}
	return nil
}
