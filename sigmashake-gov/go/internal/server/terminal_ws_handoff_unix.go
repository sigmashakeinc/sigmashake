//go:build !windows

package server

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

func wsConnHasFD(ws *wsServerConn) bool {
	if ws == nil || ws.conn == nil {
		return false
	}
	_, ok := ws.conn.(syscall.Conn)
	return ok
}

func wsDupFD(ws *wsServerConn) (int, error) {
	sc, ok := ws.conn.(syscall.Conn)
	if !ok {
		return -1, errors.New("server: ws conn has no raw fd")
	}
	rc, err := sc.SyscallConn()
	if err != nil {
		return -1, err
	}
	dup := -1
	var dupErr error
	if cerr := rc.Control(func(fd uintptr) {
		dup, dupErr = unix.FcntlInt(fd, unix.F_DUPFD_CLOEXEC, 3)
	}); cerr != nil {
		return -1, cerr
	}
	if dupErr != nil {
		return -1, dupErr
	}
	return dup, nil
}

func wsCloseFD(fd int) { _ = unix.Close(fd) }

func wsSetFDCloexec(fd int, on bool) error {
	flags := 0
	if on {
		flags = unix.FD_CLOEXEC
	}
	if _, err := unix.FcntlInt(uintptr(fd), unix.F_SETFD, flags); err != nil {
		return fmt.Errorf("server: ws hand-off fd %d: set FD_CLOEXEC=%v: %w", fd, on, err)
	}
	return nil
}

var reexecWSFDs []int

func init() {
	raw := os.Getenv(envReexecWSFDs)
	if raw == "" {
		return
	}
	_ = os.Unsetenv(envReexecWSFDs)
	reexecWSFDs = claimHandedOffFDs(raw)
}

func claimHandedOffFDs(raw string) []int {
	var own []int
	for _, fd := range parseHandedOffFDs(raw, nil) {
		unix.CloseOnExec(fd)
		if isClientStreamSocket(fd) {
			own = append(own, fd)
		}
	}
	return own
}

func parseHandedOffFDs(raw string, ok func(int) bool) []int {
	var fds []int
	seen := make(map[int]struct{})
	for _, part := range strings.Split(raw, ",") {
		fd, err := strconv.Atoi(strings.TrimSpace(part))
		if err != nil || fd < 3 {
			continue
		}
		if _, dup := seen[fd]; dup {
			continue
		}
		if ok != nil && !ok(fd) {
			continue
		}
		seen[fd] = struct{}{}
		fds = append(fds, fd)
	}
	return fds
}

func isClientStreamSocket(fd int) bool {
	typ, err := unix.GetsockoptInt(fd, unix.SOL_SOCKET, unix.SO_TYPE)
	if err != nil || typ != unix.SOCK_STREAM {
		return false
	}
	return !socketListens(fd)
}

var reexecWSFDsMu sync.Mutex

func takeReexecWSFDs() []int {
	reexecWSFDsMu.Lock()
	defer reexecWSFDsMu.Unlock()
	fds := reexecWSFDs
	reexecWSFDs = nil
	return fds
}

func adoptReexecWS() {
	fds := takeReexecWSFDs()
	if len(fds) == 0 {
		return
	}
	adoptHandedOffWS(fds, terminalWSAdoptWait, reexecLogOut)
}

type wsAdoptResult struct {
	Adopted, Answered, TimedOut int
	Elapsed                     time.Duration
}

func adoptHandedOffWS(fds []int, wait time.Duration, out io.Writer) wsAdoptResult {
	start := time.Now()
	var (
		mu  sync.Mutex
		res wsAdoptResult
		wg  sync.WaitGroup
	)
	for _, fd := range fds {
		f := os.NewFile(uintptr(fd), "ssg-ws-handoff")
		if f == nil {
			continue
		}
		c, err := net.FileConn(f)
		_ = f.Close()
		if err != nil {
			continue
		}
		mu.Lock()
		res.Adopted++
		mu.Unlock()
		wg.Add(1)
		go func(c net.Conn) {
			defer wg.Done()
			answered := awaitHandedOffClose(c, wait)
			mu.Lock()
			if answered {
				res.Answered++
			} else {
				res.TimedOut++
			}
			mu.Unlock()
		}(c)
	}
	wg.Wait()
	res.Elapsed = time.Since(start)
	if out != nil {
		fmt.Fprintf(out, "serve: adopted %d ws from predecessor, answered %d, timed out %d, elapsed %d ms\n",
			res.Adopted, res.Answered, res.TimedOut, res.Elapsed.Milliseconds())
	}
	return res
}

func awaitHandedOffClose(c net.Conn, wait time.Duration) bool {
	defer c.Close()
	ws := &wsServerConn{conn: c, br: bufio.NewReader(c)}
	ws.closeSent = true
	ws.awaitPeerClose(wait)
	return ws.peerClosed.Load()
}
