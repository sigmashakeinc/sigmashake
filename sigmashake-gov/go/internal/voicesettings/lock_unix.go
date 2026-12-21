//go:build !windows

package voicesettings

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"

	"golang.org/x/sys/unix"
)

func openLockFile(path string) (*os.File, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	return os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
}

func lockExclusive(path string) (release func(), err error) {
	f, err := openLockFile(path)
	if err != nil {
		return nil, err
	}
	if err := unix.Flock(int(f.Fd()), unix.LOCK_EX); err != nil {
		_ = f.Close()
		return nil, err
	}
	return func() {
		_ = unix.Flock(int(f.Fd()), unix.LOCK_UN)
		_ = f.Close()
	}, nil
}

func tryLockExclusive(path string) (release func(), acquired bool, err error) {
	f, err := openLockFile(path)
	if err != nil {
		return nil, false, err
	}
	if flockErr := unix.Flock(int(f.Fd()), unix.LOCK_EX|unix.LOCK_NB); flockErr != nil {
		_ = f.Close()
		if errors.Is(flockErr, unix.EWOULDBLOCK) {
			return nil, false, nil
		}
		return nil, false, flockErr
	}
	return func() {
		_ = unix.Flock(int(f.Fd()), unix.LOCK_UN)
		_ = f.Close()
	}, true, nil
}

type processState int

const (
	processStateUnknown processState = iota
	processStateAlive
	processStateDead
)

var processStateOf = func(pid int) processState {
	if pid <= 0 {
		return processStateDead
	}
	process, err := os.FindProcess(pid)
	if err != nil {
		return processStateDead
	}
	err = process.Signal(syscall.Signal(0))
	if err == nil {
		return processStateAlive
	}
	if errors.Is(err, syscall.ESRCH) {
		return processStateDead
	}
	return processStateUnknown
}

var processBirthToken = func(pid int) (string, bool) {
	if runtime.GOOS == "linux" {
		data, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
		if err != nil {
			return "", false
		}
		text := string(data)
		closeParen := strings.LastIndex(text, ")")
		if closeParen < 0 {
			return "", false
		}
		fields := strings.Fields(text[closeParen+1:])
		if len(fields) <= 19 {
			return "", false
		}
		if _, err := strconv.ParseUint(fields[19], 10, 64); err != nil {
			return "", false
		}
		return fields[19], true
	}
	out, err := exec.Command("ps", "-p", strconv.Itoa(pid), "-o", "lstart=").Output()
	if err != nil {
		return "", false
	}
	token := strings.TrimSpace(string(out))
	return token, token != ""
}
