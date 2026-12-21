//go:build !windows

package terminal

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/unix"
)

type unixPty struct {
	master  *os.File
	cmd     *exec.Cmd
	proc    *os.Process
	scope   string
	reaped  <-chan struct{}
	adopted atomic.Pointer[string]
}

func (p *unixPty) PaneScope() string {
	if p.scope != "" {
		return p.scope
	}
	if u := p.adopted.Load(); u != nil {
		return *u
	}
	return ""
}

func newUnixPty(shell string, args []string, env []string, cols, rows uint16) (Pty, error) {
	return newUnixPtyInDir(shell, args, env, cols, rows, "")
}

func newUnixPtyInDir(shell string, args []string, env []string, cols, rows uint16, dir string) (Pty, error) {
	master, slave, err := openPtyPair()
	if err != nil {
		return nil, err
	}

	if werr := setWinsize(master, cols, rows); werr != nil {
		_ = slave.Close()
		_ = master.Close()
		return nil, fmt.Errorf("pty: setWinsize: %w", werr)
	}

	resetIgnoredPaneSignals()

	cmd, kind := paneCommand(shell, args, env, dir, slave, paneWrapEnabled())
	started := time.Now()
	serr := cmd.Start()
	var wrapFailed error
	if serr != nil && kind != paneKindDirect {
		wrapFailed = paneWrapStartFailed(kind, paneWrapName(cmd, kind), serr)
		_ = slave.Close()
		_ = master.Close()
		master, slave, err = openPtyPair()
		if err != nil {
			return nil, err
		}
		if werr := setWinsize(master, cols, rows); werr != nil {
			_ = slave.Close()
			_ = master.Close()
			return nil, fmt.Errorf("pty: setWinsize: %w", werr)
		}
		cmd, kind = paneCommand(shell, args, env, dir, slave, false)
		started = time.Now()
		serr = cmd.Start()
	}
	if serr != nil {
		_ = slave.Close()
		_ = master.Close()
		return nil, paneStartError(shell, dir, serr, wrapFailed)
	}

	_ = slave.Close()

	scope, reaped := paneTrack(cmd, kind, started)
	return &unixPty{master: master, cmd: cmd, scope: scope, reaped: reaped}, nil
}

func openPtyPair() (*os.File, *os.File, error) {
	master, err := os.OpenFile("/dev/ptmx", os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		return nil, nil, fmt.Errorf("pty: open /dev/ptmx: %w", err)
	}

	slavePath, err := prepareSlave(master)
	if err != nil {
		_ = master.Close()
		return nil, nil, err
	}

	slave, err := os.OpenFile(slavePath, os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		_ = master.Close()
		return nil, nil, fmt.Errorf("pty: open slave %s: %w", slavePath, err)
	}
	return master, slave, nil
}

func prepareSlave(master *os.File) (string, error) {
	if runtime.GOOS == "darwin" {
		if err := unlockSlave(master); err != nil {
			return "", fmt.Errorf("pty: unlock slave: %w", err)
		}
		name, err := ptsName(master)
		if err != nil {
			return "", fmt.Errorf("pty: ptsName: %w", err)
		}
		return name, nil
	}

	name, err := ptsName(master)
	if err != nil {
		return "", fmt.Errorf("pty: ptsName: %w", err)
	}
	if err := unlockSlave(master); err != nil {
		return "", fmt.Errorf("pty: unlock slave: %w", err)
	}
	return name, nil
}

func ptsName(master *os.File) (string, error) {
	switch runtime.GOOS {
	case "darwin":
		return ptsNameDarwin(master)
	case "linux":
		return ptsNameLinux(master)
	}
	return "", errors.New("ptsName: unsupported platform " + runtime.GOOS)
}

func ptsNameDarwin(master *os.File) (string, error) {
	var buf [128]byte
	var errno unix.Errno
	if err := ptyControl(master, func(fd uintptr) {
		_, _, errno = unix.Syscall(unix.SYS_IOCTL, fd, tiocptygnameDar, uintptr(unsafe.Pointer(&buf[0])))
	}); err != nil {
		return "", err
	}
	if errno != 0 {
		return "", errno
	}
	for i, c := range buf {
		if c == 0 {
			if i == 0 {
				return "", errors.New("ptsName: TIOCPTYGNAME returned an empty name")
			}
			return string(buf[:i]), nil
		}
	}
	return "", errors.New("ptsName: TIOCPTYGNAME name is not NUL-terminated")
}

func ptsNameLinux(master *os.File) (string, error) {
	var n uint32
	var errno unix.Errno
	if err := ptyControl(master, func(fd uintptr) {
		_, _, errno = unix.Syscall(unix.SYS_IOCTL, fd, tiocgptn, uintptr(unsafe.Pointer(&n)))
	}); err != nil {
		return "", err
	}
	if errno != 0 {
		return "", errno
	}
	return fmt.Sprintf("/dev/pts/%d", n), nil
}

func unlockSlave(master *os.File) error {
	switch runtime.GOOS {
	case "darwin":
		if err := ioctlVoid(master, tiocptygrantDar); err != nil {
			return fmt.Errorf("TIOCPTYGRANT: %w", err)
		}
		if err := ioctlVoid(master, tiocptyunlkDar); err != nil {
			return fmt.Errorf("TIOCPTYUNLK: %w", err)
		}
		return nil

	case "linux":
		lock := int32(0)
		var errno unix.Errno
		if err := ptyControl(master, func(fd uintptr) {
			_, _, errno = unix.Syscall(unix.SYS_IOCTL, fd, tiocsptlck, uintptr(unsafe.Pointer(&lock)))
		}); err != nil {
			return err
		}
		if errno != 0 {
			return errno
		}
		return nil

	default:
		return errors.New("unlockSlave: unsupported platform " + runtime.GOOS)
	}
}

func ioctlVoid(f *os.File, req uintptr) error {
	var errno unix.Errno
	if err := ptyControl(f, func(fd uintptr) {
		_, _, errno = unix.Syscall(unix.SYS_IOCTL, fd, req, 0)
	}); err != nil {
		return err
	}
	if errno != 0 {
		return errno
	}
	return nil
}

func ptyControl(f *os.File, fn func(fd uintptr)) error {
	rc, err := f.SyscallConn()
	if err != nil {
		return err
	}
	return rc.Control(fn)
}

func ptyIoctlPtr(f *os.File, req uintptr, arg unsafe.Pointer) error {
	var errno unix.Errno
	if err := ptyControl(f, func(fd uintptr) {
		_, _, errno = unix.Syscall(unix.SYS_IOCTL, fd, req, uintptr(arg))
	}); err != nil {
		return err
	}
	if errno != 0 {
		return errno
	}
	return nil
}

func setWinsize(f *os.File, cols, rows uint16) error {
	rc, err := f.SyscallConn()
	if err != nil {
		return err
	}
	ws := unix.Winsize{Row: rows, Col: cols}
	var ioErr error
	if err := rc.Control(func(fd uintptr) {
		ioErr = unix.IoctlSetWinsize(int(fd), unix.TIOCSWINSZ, &ws)
	}); err != nil {
		return err
	}
	return ioErr
}

func (p *unixPty) Pid() int {
	if p.cmd != nil && p.cmd.Process != nil {
		return p.cmd.Process.Pid
	}
	if p.proc != nil {
		return p.proc.Pid
	}
	return 0
}

func (p *unixPty) Read(b []byte) (int, error) { return p.master.Read(b) }

func (p *unixPty) InterruptRead() error {
	return p.master.SetReadDeadline(time.Unix(1, 0))
}

func (p *unixPty) ClearReadInterrupt() error {
	return p.master.SetReadDeadline(time.Time{})
}

func (p *unixPty) Write(b []byte) (int, error) { return p.master.Write(b) }

func (p *unixPty) Resize(cols, rows uint16) error {
	return setWinsize(p.master, cols, rows)
}

func (p *unixPty) Close() error {
	if p.cmd != nil && p.cmd.Process != nil {
		_ = p.cmd.Process.Signal(unix.SIGHUP)
	} else if p.proc != nil {
		_ = p.proc.Signal(unix.SIGHUP)
	}
	return p.master.Close()
}

func adoptUnixPty(masterFD, childPID int) (Pty, error) {
	if masterFD < 0 {
		return nil, fmt.Errorf("pty: adopt: invalid fd %d", masterFD)
	}
	unix.CloseOnExec(masterFD)
	master := os.NewFile(uintptr(masterFD), "ssg-pty-inherit")
	if master == nil {
		return nil, fmt.Errorf("pty: adopt: NewFile failed for fd %d", masterFD)
	}

	var proc *os.Process
	if childPID > 0 {
		p, err := os.FindProcess(childPID)
		if err != nil {
			_ = master.Close()
			return nil, fmt.Errorf("pty: adopt: FindProcess(%d): %w", childPID, err)
		}
		proc = p
	}
	scope := paneScopeOfPid(childPID)
	if scope == paneSelfScope() {
		scope = ""
	}
	paneKnownScopes.add(scope)
	reaped := paneWatchAdopted(proc, scope)
	return &unixPty{master: master, proc: proc, scope: scope, reaped: reaped}, nil
}
